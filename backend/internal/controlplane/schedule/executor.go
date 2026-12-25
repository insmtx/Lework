package schedule

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ygpkg/yg-go/logs"

	"github.com/insmtx/lework/backend/internal/controlplane/authz"
	"github.com/insmtx/lework/backend/internal/controlplane/projectkey"
	"github.com/insmtx/lework/backend/internal/controlplane/projectpref"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

// 零值配置的默认值。心跳超时比 agent 的上报间隔宽一些，避免一次抖动就把
// 节点判成离线；其余是控制面其他模块已在用的取值。
const (
	defaultHeartbeatTimeout = 35 * time.Second
	defaultRequestTimeout   = 30 * time.Second
	defaultLeaseTTL         = 10 * time.Minute
	defaultGrace            = 5 * time.Minute
	defaultTick             = 30 * time.Second
)

// RequestRouter 是调度器访问节点上 OpenCode 的入口。
//
// 只暴露一个方法，是为了让 Executor 不依赖 agent 网关的具体类型：测试里可以
// 换成返回固定结果的假实现，生产侧由网关满足同一契约。
type RequestRouter interface {
	Request(ctx context.Context, nodeID, method string, params json.RawMessage) (json.RawMessage, error)
}

// FailureNotifier 把一次触发失败推送给用户，不参与控制流。
type FailureNotifier interface {
	NotifyScheduleFailure(ctx context.Context, nodeID, name, message string)
}

// Config 是调度器的可调参数；零值由 NewExecutor 回落到默认值。
type Config struct {
	HeartbeatTimeout time.Duration
	RequestTimeout   time.Duration
	LeaseTTL         time.Duration
	Grace            time.Duration
	Tick             time.Duration
	Owner            string
	Now              func() time.Time
	Failures         FailureNotifier
}

// ErrNoTarget 表示该项目当前没有任何在线且可见的节点可以执行。
var ErrNoTarget = errors.New("schedule: no online node has this project")

// target 是一次触发要投递到的节点与工作目录。
type target struct {
	NodeID    string
	Directory string
}

// Executor 在到点时为项目计划选择节点并下发 prompt。
type Executor struct {
	st     *store.Store
	router RequestRouter
	cfg    Config
}

// NewExecutor 构造调度器并补全零值配置。
func NewExecutor(st *store.Store, router RequestRouter, cfg Config) *Executor {
	if cfg.HeartbeatTimeout <= 0 {
		cfg.HeartbeatTimeout = defaultHeartbeatTimeout
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = defaultRequestTimeout
	}
	if cfg.LeaseTTL <= 0 {
		cfg.LeaseTTL = defaultLeaseTTL
	}
	if cfg.Grace <= 0 {
		cfg.Grace = defaultGrace
	}
	if cfg.Tick <= 0 {
		cfg.Tick = defaultTick
	}
	if cfg.Owner == "" {
		cfg.Owner = randomOwner()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Executor{st: st, router: router, cfg: cfg}
}

// randomOwner 生成租约归属标识。它只用于「同一实例」的比较，不承担安全性，
// 因此随机源不可用时退回时间戳而不是让构造失败。
func randomOwner() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("owner-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// resolveTarget 选出本次触发要用的节点与目录。
//
// 候选必须同时满足「账号可见」「心跳未超时」「该项目在该节点上」三者；优先级
// 是用户设置的主节点，其次按节点名排序后的第一个。顺序固定，避免同一份数据
// 在不同轮次落到不同节点上。
func (e *Executor) resolveTarget(ctx context.Context, sch store.Schedule) (target, error) {
	principal := authz.Principal{Kind: authz.KindUser, UserID: sch.UserID}
	if strings.TrimSpace(sch.UserID) == "" {
		principal = authz.Principal{Kind: authz.KindLocal}
	}
	visible, err := authz.VisibleNodeIDs(ctx, e.st, principal)
	if err != nil {
		return target{}, fmt.Errorf("visible nodes: %w", err)
	}

	nodes, err := e.st.ListNodes(ctx)
	if err != nil {
		return target{}, fmt.Errorf("list nodes: %w", err)
	}
	now := e.cfg.Now()
	online := make([]store.Node, 0, len(nodes))
	for _, n := range nodes {
		if _, ok := visible[n.ID]; !ok {
			continue
		}
		if n.LastSeen.IsZero() || now.Sub(n.LastSeen) > e.cfg.HeartbeatTimeout {
			continue
		}
		online = append(online, n)
	}
	if len(online) == 0 {
		return target{}, ErrNoTarget
	}
	sort.SliceStable(online, func(i, j int) bool {
		if online[i].Name != online[j].Name {
			return online[i].Name < online[j].Name
		}
		return online[i].ID < online[j].ID
	})

	index, err := e.st.ListProjectIndexByKey(ctx, sch.ProjectKey)
	if err != nil {
		return target{}, fmt.Errorf("list project index %q: %w", sch.ProjectKey, err)
	}
	dirs := make(map[string]string, len(index))
	for _, row := range index {
		dirs[row.NodeID] = row.Canonical
	}

	candidates := make([]target, 0, len(online))
	for _, n := range online {
		if dir, ok := dirs[n.ID]; ok {
			candidates = append(candidates, target{NodeID: n.ID, Directory: dir})
		}
	}
	// 索引里没有任何在线候选时才去问节点：正常路径不该为一次触发唤醒所有节点。
	if len(candidates) == 0 {
		candidates = e.discoverTargets(ctx, online, sch.ProjectKey)
	}
	if len(candidates) == 0 {
		return target{}, ErrNoTarget
	}

	prefs, err := e.st.ListProjectPreferencesFor(ctx, sch.UserID)
	if err != nil {
		return target{}, fmt.Errorf("list project preferences: %w", err)
	}
	for _, p := range prefs {
		if p.ProjectKey != sch.ProjectKey || p.PrimaryNodeID == "" {
			continue
		}
		for _, c := range candidates {
			if c.NodeID == p.PrimaryNodeID {
				return c, nil
			}
		}
		break
	}
	return candidates[0], nil
}

// projectEntry 是 project.list 返回的最小字段集。
type projectEntry struct {
	ID        string `json:"id"`
	Canonical string `json:"canonical"`
}

// discoverTargets 并发询问每台在线节点，找出包含目的项目的节点。
//
// 结果按传入顺序（已按名字、ID 排好）回填，因此顺序确定；单个节点出错只跳过
// 该节点，一台掉线不应让整个计划失败。
func (e *Executor) discoverTargets(ctx context.Context, nodes []store.Node, key string) []target {
	canonicals := make([]string, len(nodes))
	found := make([]bool, len(nodes))

	var wg sync.WaitGroup
	for i, n := range nodes {
		wg.Add(1)
		go func(i int, nodeID string) {
			defer wg.Done()
			projects, err := e.listProjects(ctx, nodeID)
			if err != nil {
				return
			}
			for _, p := range projects {
				if projectkey.Key(p.ID, p.Canonical) == key {
					canonicals[i], found[i] = p.Canonical, true
					return
				}
			}
		}(i, n.ID)
	}
	wg.Wait()

	out := make([]target, 0, len(nodes))
	for i, n := range nodes {
		if found[i] {
			out = append(out, target{NodeID: n.ID, Directory: canonicals[i]})
		}
	}
	return out
}

// listProjects 读取一台节点上的全部项目。
func (e *Executor) listProjects(ctx context.Context, nodeID string) ([]projectEntry, error) {
	raw, err := e.call(ctx, nodeID, "project.list", nil)
	if err != nil {
		return nil, err
	}
	var rows []projectEntry
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, fmt.Errorf("decode project.list on node %q: %w", nodeID, err)
	}
	return rows, nil
}

// 触发来源。手动执行不推进计划的 next_run_at / last_run_at，也不受过期窗口限制。
const (
	triggerScheduled = "scheduled"
	triggerManual    = "manual"
)

// 触发记录里的错误码。skipped 的两种会展示给用户，其余用于定位失败环节。
const (
	errCodeNoTarget = "no_target"
	errCodeOverdue  = "overdue"
	errCodeSession  = "session"
	errCodePrompt   = "prompt"
)

// failureMessageLimit 是推送摘要的字符上限，够放下错误原因又不会撑爆通知。
const failureMessageLimit = 160

// ErrScheduleNotFound 表示按账号查不到这条计划。
var ErrScheduleNotFound = errors.New("schedule: not found")

// ErrProjectArchived 表示计划所属项目已归档，当前不允许手动触发或新建计划。
var ErrProjectArchived = errors.New("schedule: project archived")

// Run 在每个 tick 处理一次到期计划，直到 ctx 结束。
//
// 单轮失败只记录不退出：一过性存储故障下一轮还能补上，调度器不该因此停机。
func (e *Executor) Run(ctx context.Context) {
	ticker := time.NewTicker(e.cfg.Tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := e.RunDue(ctx); err != nil {
				logs.Warnf("schedule: run due: %v", err)
			}
		}
	}
}

// RunDue 处理当前全部到期计划。
//
// 每条计划先抢租约再执行，抢不到说明别的实例在处理，直接跳过。返回错误只
// 代表存储或基础设施故障；单次触发的失败已经写进 run，不影响其他计划。
func (e *Executor) RunDue(ctx context.Context) error {
	now := e.cfg.Now()
	due, err := e.st.ListDueSchedules(ctx, now)
	if err != nil {
		return fmt.Errorf("list due schedules: %w", err)
	}
	for _, sch := range due {
		if sch.NextRunAt == nil {
			continue
		}
		scheduledAt := *sch.NextRunAt
		// 同一次到点的唯一键就是它的 Unix 秒：重复 tick 与崩溃接手都落回同一行。
		key := strconv.FormatInt(scheduledAt.Unix(), 10)

		claimed, err := e.st.ClaimSchedule(ctx, sch.ID, e.cfg.Owner, now.Add(e.cfg.LeaseTTL))
		if err != nil {
			return fmt.Errorf("claim schedule %q: %w", sch.ID, err)
		}
		if !claimed {
			continue
		}
		var procErr error
		if e.projectArchived(ctx, sch) {
			// 项目归档期间到点直接跳过并推进下一次时间，不写触发记录、不补跑。
			next := e.nextOccurrenceAfter(sch, scheduledAt)
			_, procErr = e.st.AdvanceScheduleSkipped(ctx, sch.ID, e.cfg.Owner, next)
		} else {
			_, procErr = e.process(ctx, sch, key, triggerScheduled, scheduledAt)
		}
		// 提前返回（例如存储错误）时租约仍在自己手里，必须显式归还，否则计划要
		// 等 LeaseTTL 过期；AdvanceSchedule 已清空租约时这是一次空操作。
		if relErr := e.st.ReleaseScheduleLease(ctx, sch.ID, e.cfg.Owner); relErr != nil && procErr == nil {
			procErr = relErr
		}
		if procErr != nil {
			return fmt.Errorf("process schedule %q: %w", sch.ID, procErr)
		}
	}
	return nil
}

// RunNow 立即执行一次计划，不改变它的下一次触发时间。
func (e *Executor) RunNow(ctx context.Context, userID, id string) (store.ScheduleRun, error) {
	sch, ok, err := e.st.GetScheduleFor(ctx, userID, id)
	if err != nil {
		return store.ScheduleRun{}, err
	}
	if !ok {
		return store.ScheduleRun{}, ErrScheduleNotFound
	}
	archived, err := projectpref.Archived(ctx, e.st, userID, sch.ProjectKey)
	if err != nil {
		return store.ScheduleRun{}, fmt.Errorf("check project archived: %w", err)
	}
	if archived {
		return store.ScheduleRun{}, ErrProjectArchived
	}
	key, err := newOccurrenceKey()
	if err != nil {
		return store.ScheduleRun{}, err
	}
	return e.process(ctx, sch, key, triggerManual, e.cfg.Now())
}

// newOccurrenceKey 给手动触发做唯一键：用随机值而不是时钟，注入固定时钟的
// 场景里连点两次也不会撞到同一行。
func newOccurrenceKey() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate occurrence key: %w", err)
	}
	return "manual-" + hex.EncodeToString(b[:]), nil
}

// storeFailure 包住一次存储写入失败，用来把它和节点/会话故障区分开：前者让
// 这次触发留在 pending，下一个 tick 重试；后者才记成终态并通知用户。
type storeFailure struct{ err error }

func (f storeFailure) Error() string { return f.err.Error() }

func (f storeFailure) Unwrap() error { return f.err }

// runResult 是一次触发的结论，字段直接落进 ScheduleRun。
type runResult struct {
	Status string
	Code   string
	Msg    string
}

// process 执行一次触发并把结果写进 run。
//
// 返回的 error 只表示存储故障；会话与 prompt 失败会记成 failed 并返回 nil，
// 由调用方渲染状态。同一个 occurrenceKey 重复进来只会复用已有 run。
func (e *Executor) process(ctx context.Context, sch store.Schedule, occurrenceKey, trigger string, scheduledAt time.Time) (store.ScheduleRun, error) {
	now := e.cfg.Now()
	run, err := e.st.UpsertScheduleRun(ctx, store.ScheduleRun{
		ScheduleID:    sch.ID,
		OccurrenceKey: occurrenceKey,
		Trigger:       trigger,
		UserID:        sch.UserID,
		ProjectKey:    sch.ProjectKey,
		Status:        store.ScheduleRunPending,
		ScheduledAt:   scheduledAt,
	})
	if err != nil {
		return store.ScheduleRun{}, err
	}
	// 已经下发过（或已判失败/跳过）的同一次触发只复用记录，不重发 prompt。
	if run.Status != store.ScheduleRunPending {
		if err := e.advance(ctx, sch, trigger, scheduledAt); err != nil {
			return store.ScheduleRun{}, err
		}
		return run, nil
	}

	// 过期判断必须早于选节点：错过窗口的触发不该因为恰好没在线节点被记成 no_target。
	if trigger == triggerScheduled && now.Sub(scheduledAt) > e.cfg.Grace {
		return e.finish(ctx, sch, run, trigger, scheduledAt, runResult{Status: store.ScheduleRunSkipped, Code: errCodeOverdue})
	}

	if run.NodeID == "" {
		t, err := e.resolveTarget(ctx, sch)
		if errors.Is(err, ErrNoTarget) {
			return e.finish(ctx, sch, run, trigger, scheduledAt, runResult{Status: store.ScheduleRunSkipped, Code: errCodeNoTarget})
		}
		if err != nil {
			return store.ScheduleRun{}, err
		}
		run.NodeID, run.Directory = t.NodeID, t.Directory
		// 计划上次复用的会话只在同一节点上才有意义。
		if sch.NodeID == run.NodeID {
			run.SessionID = sch.SessionID
		}
		// 立刻落盘：即使随后会话列表失败，run 仍留着选中的节点与目录。
		if err := e.st.SetScheduleRunSession(ctx, run.ID, run.NodeID, run.SessionID, run.Directory); err != nil {
			return store.ScheduleRun{}, err
		}
	}

	run, err = e.ensureSession(ctx, sch, run)
	if err != nil {
		// 存储写入失败不是这次触发的结论：保持 pending，下个 tick 重试。
		var sf storeFailure
		if errors.As(err, &sf) {
			return run, sf.err
		}
		return e.fail(ctx, sch, run, trigger, scheduledAt, errCodeSession, err)
	}

	if err := e.sendPrompt(ctx, sch, run, occurrenceKey); err != nil {
		return e.fail(ctx, sch, run, trigger, scheduledAt, errCodePrompt, err)
	}
	return e.finish(ctx, sch, run, trigger, scheduledAt, runResult{Status: store.ScheduleRunSent})
}

// finish 记录结论并推进计划；推进失败才返回错误。
func (e *Executor) finish(ctx context.Context, sch store.Schedule, run store.ScheduleRun, trigger string, scheduledAt time.Time, res runResult) (store.ScheduleRun, error) {
	if err := e.st.MarkScheduleRun(ctx, run.ID, res.Status, res.Code, res.Msg); err != nil {
		return store.ScheduleRun{}, err
	}
	run.Status, run.ErrorCode, run.ErrorMsg = res.Status, res.Code, res.Msg
	if err := e.advance(ctx, sch, trigger, scheduledAt); err != nil {
		return store.ScheduleRun{}, err
	}
	return run, nil
}

// fail 把一次执行失败写进 run 并推送通知，不拼 instruction 也不带回复内容。
func (e *Executor) fail(ctx context.Context, sch store.Schedule, run store.ScheduleRun, trigger string, scheduledAt time.Time, code string, cause error) (store.ScheduleRun, error) {
	msg := truncateRunes(code+": "+cause.Error(), failureMessageLimit)
	if e.cfg.Failures != nil {
		e.cfg.Failures.NotifyScheduleFailure(ctx, run.NodeID, sch.Name, msg)
	}
	return e.finish(ctx, sch, run, trigger, scheduledAt, runResult{
		Status: store.ScheduleRunFailed,
		Code:   code,
		Msg:    msg,
	})
}

// advance 推进下一次触发时间；手动运行不改计划时间。
func (e *Executor) advance(ctx context.Context, sch store.Schedule, trigger string, scheduledAt time.Time) error {
	if trigger != triggerScheduled {
		return nil
	}
	now := e.cfg.Now()
	next := e.nextOccurrenceAfter(sch, scheduledAt)
	// 返回 false 表示租约已被别的实例接手，推进交给它，这里忽略即可。
	if _, err := e.st.AdvanceSchedule(ctx, sch.ID, e.cfg.Owner, next, now); err != nil {
		return err
	}
	return nil
}

// nextOccurrenceAfter 从一次到点之后计算下一次触发时间。
//
// 这次执行已经晚了，下一次不能还是它；规则表达式算不出下一次时退回 24 小时后，
// 避免计划永远卡在同一时刻反复触发。
func (e *Executor) nextOccurrenceAfter(sch store.Schedule, scheduledAt time.Time) time.Time {
	now := e.cfg.Now()
	after := scheduledAt.Add(time.Second)
	if after.Before(now) {
		after = now
	}
	next, err := NextOccurrence(sch, after)
	if err != nil {
		return now.Add(24 * time.Hour)
	}
	return next
}

// projectArchived 判断计划所属项目是否已归档；读偏好失败按未归档处理，
// 一次偏好查询失败不该阻断全部定时计划。
func (e *Executor) projectArchived(ctx context.Context, sch store.Schedule) bool {
	archived, err := projectpref.Archived(ctx, e.st, sch.UserID, sch.ProjectKey)
	if err != nil {
		logs.Warnf("schedule: check archived project %q: %v", sch.ProjectKey, err)
		return false
	}
	return archived
}

// sessionArchivedPrefix 与前端 frontend/packages/api/src/archive.ts 的
// SESSION_ARCHIVED_PREFIX 保持一致。归档只是写在用户偏好里的逻辑标记，
// OpenCode 的会话列表不会告诉我们，调度器只能按同一组键去查。
const sessionArchivedPrefix = "session.archived."

// sessionArchived 判断目标会话是否被该账号归档。读不到偏好按未归档处理：
// 一次偏好查询失败不该阻断触发，也不该凭空新建会话。
func (e *Executor) sessionArchived(ctx context.Context, sch store.Schedule, nodeID, sessionID string) bool {
	if sch.UserID == "" || sessionID == "" {
		return false
	}
	value, ok, err := e.st.GetPreferenceFor(ctx, sch.UserID, sessionArchivedPrefix+nodeID+"."+sessionID)
	if err != nil {
		logs.Warnf("schedule: read archived preference for %q: %v", sessionID, err)
		return false
	}
	return ok && strings.TrimSpace(value) != ""
}

// ensureSession 选出一个能下发 prompt 的会话：空闲则复用，忙、已删除或已被
// 用户归档则新建。
//
// 归档会话在侧栏里被降级，继续往里写等于让提醒静默消失，所以宁可换一条新的；
// 总是先列会话是为了确认它还在、而且当前没有任务在跑，列表失败说明节点不可
// 达，当作这次触发失败，而不是盲目新建会话。
func (e *Executor) ensureSession(ctx context.Context, sch store.Schedule, run store.ScheduleRun) (store.ScheduleRun, error) {
	sessions, err := e.listSessions(ctx, run.NodeID, run.Directory)
	if err != nil {
		return run, err
	}

	reusable := ""
	if run.SessionID != "" && !e.sessionArchived(ctx, sch, run.NodeID, run.SessionID) {
		for _, s := range sessions {
			if s.ID == run.SessionID && !s.Running {
				reusable = run.SessionID
				break
			}
		}
	}
	if reusable == "" {
		id, err := e.createSession(ctx, run.NodeID, run.Directory)
		if err != nil {
			return run, err
		}
		if err := e.renameSession(ctx, run.NodeID, id, sch.Name); err != nil {
			// 改名只影响会话列表里的可读性，失败不阻断下发。
			logs.Warnf("schedule: rename session %q on node %q: %v", id, run.NodeID, err)
		}
		run.SessionID = id
		if err := e.st.SetScheduleSession(ctx, sch.ID, run.NodeID, id); err != nil {
			return run, storeFailure{err}
		}
	} else {
		run.SessionID = reusable
	}

	if err := e.st.SetScheduleRunSession(ctx, run.ID, run.NodeID, run.SessionID, run.Directory); err != nil {
		return run, storeFailure{err}
	}
	return run, nil
}

// agentSession 是 session.list 返回项里调度器关心的字段。
type agentSession struct {
	ID      string `json:"id"`
	Running bool   `json:"running"`
}

// directoryParams 是 session.list / session.create 的公共参数。
type directoryParams struct {
	Directory string `json:"directory"`
}

// call 向节点发一次请求并统一套上请求超时。
func (e *Executor) call(ctx context.Context, nodeID, method string, params any) (json.RawMessage, error) {
	var raw json.RawMessage
	if params != nil {
		encoded, err := json.Marshal(params)
		if err != nil {
			return nil, fmt.Errorf("encode %s params: %w", method, err)
		}
		raw = encoded
	}
	reqCtx, cancel := context.WithTimeout(ctx, e.cfg.RequestTimeout)
	defer cancel()
	out, err := e.router.Request(reqCtx, nodeID, method, raw)
	if err != nil {
		return nil, fmt.Errorf("%s on node %q: %w", method, nodeID, err)
	}
	return out, nil
}

func (e *Executor) listSessions(ctx context.Context, nodeID, directory string) ([]agentSession, error) {
	raw, err := e.call(ctx, nodeID, "session.list", directoryParams{Directory: directory})
	if err != nil {
		return nil, err
	}
	var rows []agentSession
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, fmt.Errorf("decode session.list on node %q: %w", nodeID, err)
	}
	return rows, nil
}

func (e *Executor) createSession(ctx context.Context, nodeID, directory string) (string, error) {
	raw, err := e.call(ctx, nodeID, "session.create", directoryParams{Directory: directory})
	if err != nil {
		return "", err
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("decode session.create on node %q: %w", nodeID, err)
	}
	if out.ID == "" {
		return "", fmt.Errorf("session.create on node %q: empty session id", nodeID)
	}
	return out.ID, nil
}

func (e *Executor) renameSession(ctx context.Context, nodeID, sessionID, title string) error {
	_, err := e.call(ctx, nodeID, "session.rename", struct {
		SessionID string `json:"session_id"`
		Title     string `json:"title"`
	}{SessionID: sessionID, Title: title})
	return err
}

// sendPrompt 把 instruction 作为 prompt 投递到会话。
//
// 幂等键由计划与到点唯一确定：同一到点重复调用时节点只会入队一次。
func (e *Executor) sendPrompt(ctx context.Context, sch store.Schedule, run store.ScheduleRun, occurrenceKey string) error {
	_, err := e.call(ctx, run.NodeID, "session.prompt", struct {
		SessionID      string `json:"session_id"`
		Text           string `json:"text"`
		IdempotencyKey string `json:"idempotency_key"`
	}{
		SessionID:      run.SessionID,
		Text:           sch.Instruction,
		IdempotencyKey: sch.ID + "/" + occurrenceKey,
	})
	return err
}

// truncateRunes 按字符截断摘要，避免切断多字节字符。
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
