package schedule

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/authz"
	"github.com/insmtx/lework/backend/internal/controlplane/projectkey"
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
	raw, err := e.router.Request(ctx, nodeID, "project.list", nil)
	if err != nil {
		return nil, fmt.Errorf("project.list on node %q: %w", nodeID, err)
	}
	var rows []projectEntry
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, fmt.Errorf("decode project.list on node %q: %w", nodeID, err)
	}
	return rows, nil
}
