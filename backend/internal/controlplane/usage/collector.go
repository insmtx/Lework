// Package usage 采集已结束的执行轮次，形成控制面唯一的只读用量事实。
//
// 采集器不复制 OpenCode 的会话状态：每次同步只读 agent 的 session.list /
// session.children / session.messages，按 (node_id, session_id, turn_id) 幂等
// 写入轮次。轮次与聚合都由这里派生，OpenCode 仍是运行的唯一事实来源。
package usage

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/ygpkg/yg-go/logs"

	"github.com/insmtx/lework/backend/internal/controlplane/event"
	"github.com/insmtx/lework/backend/internal/controlplane/projectindex"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

const (
	// defaultSyncPages 是首次同步单个会话的翻页上限，防止异常节点拖死采集器。
	defaultSyncPages = 200
	// messagePageLimit 是单次 session.messages 请求的页大小。
	messagePageLimit = 50
	// dailyRecheck 让没有新消息的会话每天轻量复查一次标题、删除与漂移。
	dailyRecheck = 24 * time.Hour
	// nudgeQueueSize 是事件加速队列上限；满了丢最旧，漏掉的由周期扫描补。
	nudgeQueueSize = 1024
	// nudgeEventBuffer 是 Hub 订阅缓冲；Hub 淘汰慢订阅者后由本端重订阅。
	nudgeEventBuffer = 64
)

// LeaseName 是全局采集租约的固定行名。
const LeaseName = "collector"

// nudgeRetryDelay 是终止事件早于消息落盘时的单次重试间隔；测试可缩短。
var nudgeRetryDelay = 5 * time.Second

// EventSource 是事件中心的订阅面，由 controlplane 的 Hub 适配器满足。
type EventSource interface {
	Subscribe(buffer int) (<-chan event.Event, func())
}

// nudgeEventTypes 是触发单会话同步的终止事件；不订阅 started，避免多读。
var nudgeEventTypes = map[string]struct{}{
	"session.execution.succeeded":   {},
	"session.execution.failed":      {},
	"session.execution.interrupted": {},
}

// RequestRouter 向节点发起方法调用，由 controlplane/node.Router 满足。
type RequestRouter interface {
	Request(ctx context.Context, nodeID, method string, params json.RawMessage) (json.RawMessage, error)
}

// Config 是采集器的可调参数；零值由 NewCollector 回落到默认值。
//
// Events 与 NudgeDebounce 同时非零才启用事件加速：Hub 的终止事件会把
// 对应会话提前同步一次，数字仍全部来自周期扫描同一条 syncSession。
type Config struct {
	HeartbeatTimeout time.Duration
	SyncInterval     time.Duration
	SyncPages        int
	RequestTimeout   time.Duration
	Events           EventSource
	NudgeDebounce    time.Duration
	Owner            string
	Now              func() time.Time
}

// nudge 是一次「该同步这个会话了」的事件；sessionID 为空表示退化到节点扫描。
type nudge struct {
	nodeID    string
	sessionID string
}

// Collector 周期性地把在线节点的会话同步进控制面存储。
type Collector struct {
	st     *store.Store
	router RequestRouter
	cfg    Config
	nudges chan nudge
}

// NewCollector 构造采集器并补全零值配置。
func NewCollector(st *store.Store, router RequestRouter, cfg Config) *Collector {
	if cfg.HeartbeatTimeout <= 0 {
		cfg.HeartbeatTimeout = 35 * time.Second
	}
	if cfg.SyncInterval < 0 {
		cfg.SyncInterval = 0
	}
	if cfg.SyncPages <= 0 {
		cfg.SyncPages = defaultSyncPages
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = 30 * time.Second
	}
	if cfg.Owner == "" {
		cfg.Owner = randomOwner()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Collector{st: st, router: router, cfg: cfg, nudges: make(chan nudge, nudgeQueueSize)}
}

// eventsEnabled 报告是否启用事件加速；0 去抖表示关闭，只靠周期扫描。
func (c *Collector) eventsEnabled() bool {
	return c.cfg.Events != nil && c.cfg.NudgeDebounce > 0
}

// randomOwner 生成租约归属标识。它只用于「同一实例」比较，不承担安全性。
func randomOwner() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("owner-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// Run 启动即同步一轮，之后按周期同步并消费事件加速，直到 ctx 取消。
// 周期为 0 且未启用事件加速时只跑启动这一轮。
//
// 租约每个周期或每批 nudge 续一次；TTL 取 2×周期 + 单个请求超时，因此
// 空闲不会掉租约，只有进程真的退出才会在 TTL 后由别的实例接手。
func (c *Collector) Run(ctx context.Context) {
	if c.eventsEnabled() {
		go c.drain(ctx)
	}
	c.runCycle(ctx)
	if c.cfg.SyncInterval <= 0 && !c.eventsEnabled() {
		return
	}
	var ticks <-chan time.Time
	if c.cfg.SyncInterval > 0 {
		ticker := time.NewTicker(c.cfg.SyncInterval)
		defer ticker.Stop()
		ticks = ticker.C
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks:
			c.runCycle(ctx)
		case first := <-c.nudges:
			c.runNudges(ctx, c.gatherNudges(ctx, first))
		}
	}
}

// drain 订阅终止事件并转成 nudge。Hub 淘汰慢订阅者会关闭通道，因此必须
// 重订阅，否则一次跟不上就再也收不到事件。
func (c *Collector) drain(ctx context.Context) {
	for ctx.Err() == nil {
		events, cancel := c.cfg.Events.Subscribe(nudgeEventBuffer)
		c.consumeEvents(ctx, events)
		cancel()
	}
}

func (c *Collector) consumeEvents(ctx context.Context, events <-chan event.Event) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			if _, wanted := nudgeEventTypes[ev.Type]; !wanted || ev.NodeID == "" {
				continue
			}
			c.pushNudge(nudge{nodeID: ev.NodeID, sessionID: ev.SessionID})
		}
	}
}

// pushNudge 非阻塞入队；队列满时丢最旧，保证事件流不会卡住 Hub。
func (c *Collector) pushNudge(n nudge) {
	select {
	case c.nudges <- n:
		return
	default:
	}
	select {
	case <-c.nudges:
	default:
	}
	select {
	case c.nudges <- n:
	default:
	}
}

// gatherNudges 在去抖窗口内合并同一 (node, session) 的重复 nudge。
// 重复键不会延长窗口，避免持续事件把同步无限推后。
func (c *Collector) gatherNudges(ctx context.Context, first nudge) []nudge {
	batch := []nudge{first}
	if c.cfg.NudgeDebounce <= 0 {
		return batch
	}
	seen := map[nudge]struct{}{first: {}}
	timer := time.NewTimer(c.cfg.NudgeDebounce)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return batch
		case <-timer.C:
			return batch
		case n := <-c.nudges:
			if _, ok := seen[n]; ok {
				continue
			}
			seen[n] = struct{}{}
			batch = append(batch, n)
		}
	}
}

// runNudges 在持有租约时同步一批事件指向的会话；元数据缺失时退化为节点扫描。
func (c *Collector) runNudges(ctx context.Context, batch []nudge) {
	if len(batch) == 0 || c.st == nil || c.router == nil {
		return
	}
	if !c.holdLease(ctx) {
		return
	}
	now := c.cfg.Now()
	fallback := make(map[string]struct{})
	for _, n := range batch {
		if n.sessionID == "" {
			fallback[n.nodeID] = struct{}{}
			continue
		}
		stored, ok, err := c.st.GetUsageSession(ctx, n.nodeID, n.sessionID)
		if err != nil || !ok {
			fallback[n.nodeID] = struct{}{}
			continue
		}
		_, pending, err := c.syncSession(ctx, n.nodeID, sessionFromStored(stored), stored.ProjectKey, now)
		if err != nil {
			logs.Warnf("usage: nudge session %s/%s: %v", n.nodeID, n.sessionID, err)
			continue
		}
		if pending {
			c.retryPending(ctx, n, stored.ProjectKey)
		}
	}
	for nodeID := range fallback {
		if _, err := c.scanNode(ctx, nodeID, now); err != nil {
			logs.Warnf("usage: nudge node %s: %v", nodeID, err)
		}
	}
}

// retryPending 等一笔落盘后重试一次；仍不完整就交给周期扫描，绝不拿事件时间推算。
func (c *Collector) retryPending(ctx context.Context, n nudge, projectKey string) {
	timer := time.NewTimer(nudgeRetryDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
	}
	stored, ok, err := c.st.GetUsageSession(ctx, n.nodeID, n.sessionID)
	if err != nil || !ok {
		return
	}
	if _, _, err := c.syncSession(ctx, n.nodeID, sessionFromStored(stored), projectKey, c.cfg.Now()); err != nil {
		logs.Warnf("usage: nudge retry %s/%s: %v", n.nodeID, n.sessionID, err)
	}
}

// sessionFromStored 把已存维度还原成同步输入，事件路径不必再列一次会话。
func sessionFromStored(row store.UsageSession) sessionInfo {
	info := sessionInfo{
		ID:        row.SessionID,
		Directory: row.Directory,
		ProjectID: row.ProjectID,
		ParentID:  row.ParentID,
		Title:     row.Title,
		Engine:    row.Engine,
		CreatedAt: row.SourceCreatedAt,
		UpdatedAt: row.SourceUpdatedAt,
	}
	if row.ModelProvider != "" || row.ModelID != "" {
		info.Model = &modelRef{ProviderID: row.ModelProvider, ID: row.ModelID}
	}
	if row.ForkedFrom != "" {
		info.Fork = &forkInfo{
			SessionID: row.ForkedFrom,
			Boundary:  forkBoundary{Type: row.ForkBoundaryType, MessageID: row.ForkBoundaryMessageID},
		}
	}
	return info
}

// runCycle 在持有租约时跑一轮全量扫描；非 leader 实例直接跳过。
func (c *Collector) runCycle(ctx context.Context) {
	if c.st == nil || c.router == nil {
		return
	}
	if !c.holdLease(ctx) {
		return
	}

	started := c.cfg.Now()
	nodes, turns, err := c.fullScan(ctx)
	if err != nil {
		logs.Warnf("usage: sync round failed: %v", err)
		return
	}
	logs.Infof("usage: synced %d nodes, %d turns in %s", nodes, turns, c.cfg.Now().Sub(started).Round(time.Millisecond))
}

// holdLease 续租或抢占全局采集租约；只有 leader 才会读写节点。
func (c *Collector) holdLease(ctx context.Context) bool {
	window := c.cfg.SyncInterval
	if window <= 0 {
		window = time.Minute
	}
	until := c.cfg.Now().Add(2*window + c.cfg.RequestTimeout)
	held, err := c.st.RenewUsageLease(ctx, LeaseName, c.cfg.Owner, until)
	if err == nil && !held {
		held, err = c.st.AcquireUsageLease(ctx, LeaseName, c.cfg.Owner, until)
	}
	if err != nil {
		logs.Warnf("usage: acquire lease: %v", err)
		return false
	}
	return held
}

// fullScan 遍历在线节点，返回扫描的节点数与写入的轮次数。
func (c *Collector) fullScan(ctx context.Context) (int, int, error) {
	nodes, err := c.st.ListNodes(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("list nodes: %w", err)
	}
	now := c.cfg.Now()
	scanned, turns := 0, 0
	for _, n := range nodes {
		if n.LastSeen.IsZero() || now.Sub(n.LastSeen) > c.cfg.HeartbeatTimeout {
			continue
		}
		count, err := c.scanNode(ctx, n.ID, now)
		if err != nil {
			logs.Warnf("usage: node %s: %v", n.ID, err)
			continue
		}
		scanned++
		turns += count
	}
	return scanned, turns, nil
}

// scanNode 同步一个节点上的顶层会话与它们的子会话，并记录同步状态。
func (c *Collector) scanNode(ctx context.Context, nodeID string, now time.Time) (int, error) {
	state := store.UsageSyncState{NodeID: nodeID, LastStartedAt: now}
	finish := func() {
		finished := c.cfg.Now()
		state.LastFinishedAt = &finished
		if err := c.st.SaveUsageSyncState(ctx, state); err != nil {
			logs.Warnf("usage: save sync state for %s: %v", nodeID, err)
		}
	}
	defer finish()

	raw, err := c.request(ctx, nodeID, "session.list", sessionListParams{All: true})
	if err != nil {
		state.LastError = err.Error()
		return 0, fmt.Errorf("list sessions: %w", err)
	}
	sessions, truncated, err := decodeSessionList(raw)
	if err != nil {
		state.LastError = err.Error()
		return 0, err
	}
	state.ListTruncated = truncated

	index, err := c.st.ListProjectIndexByNode(ctx, nodeID)
	if err != nil {
		// 索引读不到只影响项目归属，不该丢掉整轮用量。
		state.LastError = err.Error()
		index = nil
	}
	projects := projectindex.New(projectindex.Seed{}, index)

	turns := 0
	for _, parent := range sessions {
		entries := c.sessionTree(ctx, nodeID, parent, &state)
		state.SessionsSeen += len(entries)
		parentKey := resolveProjectKey(projects, parent.ProjectID, parent.Directory)
		for _, s := range entries {
			if !c.shouldSync(ctx, nodeID, s, now) {
				continue
			}
			key := resolveProjectKey(projects, s.ProjectID, s.Directory)
			if key == "" {
				key = parentKey
			}
			count, _, syncErr := c.syncSession(ctx, nodeID, s, key, now)
			if syncErr != nil {
				state.SessionsFailed++
				state.LastError = syncErr.Error()
				logs.Warnf("usage: sync session %s/%s: %v", nodeID, s.ID, syncErr)
				continue
			}
			turns += count
		}
	}
	return turns, nil
}

// sessionTree 广度优先展开一个顶层会话的全部后代；visited 防止异常数据成环。
func (c *Collector) sessionTree(ctx context.Context, nodeID string, root sessionInfo, state *store.UsageSyncState) []sessionInfo {
	entries := []sessionInfo{root}
	visited := map[string]struct{}{root.ID: {}}
	queue := []sessionInfo{root}
	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		children, err := c.children(ctx, nodeID, parent)
		if err != nil {
			state.LastError = err.Error()
			continue
		}
		for _, child := range children {
			if child.ID == "" {
				continue
			}
			if _, ok := visited[child.ID]; ok {
				continue
			}
			visited[child.ID] = struct{}{}
			entry := inheritSession(parent, child)
			entries = append(entries, entry)
			queue = append(queue, entry)
		}
	}
	return entries
}

// resolveProjectKey 优先用共享解析表；解析不到时保留非 global 的原始 project
// id，查询侧再按目录兜底。global 不能当项目键，否则会并掉无提交仓库。
func resolveProjectKey(projects *projectindex.Resolver, projectID, directory string) string {
	if key, ok := projects.Key(projectID, directory); ok {
		return key
	}
	if projectID != "" && projectID != "global" {
		return projectID
	}
	return ""
}

// shouldSync 只跳过「没有任何变化」的会话：有 watermark 之后，未变化的会话
// 每天仍复查一次，用于发现被删除、改名或历史漂移。
func (c *Collector) shouldSync(ctx context.Context, nodeID string, s sessionInfo, now time.Time) bool {
	stored, ok, err := c.st.GetUsageSession(ctx, nodeID, s.ID)
	if err != nil || !ok {
		return true
	}
	if s.UpdatedAt.IsZero() || s.UpdatedAt.After(stored.LastSeenAt) {
		return true
	}
	return now.Sub(stored.SyncedAt) >= dailyRecheck
}

// children 读取子代理会话；失败不影响父会话同步。
func (c *Collector) children(ctx context.Context, nodeID string, parent sessionInfo) ([]sessionInfo, error) {
	raw, err := c.request(ctx, nodeID, "session.children", childrenParams{
		SessionID: parent.ID,
		Directory: parent.Directory,
	})
	if err != nil {
		return nil, fmt.Errorf("list children of %s: %w", parent.ID, err)
	}
	var children []sessionInfo
	if err := json.Unmarshal(raw, &children); err != nil {
		return nil, fmt.Errorf("decode children of %s: %w", parent.ID, err)
	}
	return children, nil
}

// inheritSession 用父会话补齐子会话缺失的身份字段，避免子会话的维度落空。
func inheritSession(parent, child sessionInfo) sessionInfo {
	if child.ParentID == "" {
		child.ParentID = parent.ID
	}
	if child.Engine == "" {
		child.Engine = parent.Engine
	}
	if child.Directory == "" {
		child.Directory = parent.Directory
	}
	if child.ProjectID == "" {
		child.ProjectID = parent.ProjectID
	}
	return child
}

// syncSession 增量同步一个会话：只读不写 OpenCode，写入全部幂等。
// pending 表示最新一条 assistant 消息还没有 completed，事件路径据此重试一次。
func (c *Collector) syncSession(ctx context.Context, nodeID string, s sessionInfo, projectKey string, now time.Time) (int, bool, error) {
	stored, ok, err := c.st.GetUsageSession(ctx, nodeID, s.ID)
	if err != nil {
		return 0, false, err
	}
	messages, err := c.collectMessages(ctx, nodeID, s.ID, stored)
	if err != nil {
		return 0, false, err
	}
	turns, promptID, promptAt, lastMessageAt := buildTurns(nodeID, s, projectKey, stored, messages)
	if err := c.st.UpsertUsageTurns(ctx, turns); err != nil {
		return 0, false, err
	}
	row := buildSessionRow(stored, ok, nodeID, s, projectKey, turns, promptID, promptAt, lastMessageAt, now)
	if err := c.st.UpsertUsageSession(ctx, row); err != nil {
		return 0, false, err
	}
	return len(turns), latestAssistantPending(messages), nil
}

// latestAssistantPending 报告最新一条带时间的 assistant 消息是否仍未完成。
func latestAssistantPending(messages []messageInfo) bool {
	var newest *messageInfo
	for i := range messages {
		msg := &messages[i]
		if msg.Role != "assistant" || msg.Time == nil {
			continue
		}
		if newest == nil || msg.Time.Created >= newest.Time.Created {
			newest = msg
		}
	}
	return newest != nil && newest.Time.Completed <= 0
}

// collectMessages 从最新页向更旧翻页，直到覆盖 watermark、没有更旧的页或
// 到达页数上限。首次同步没有 watermark，会一直翻到最早或上限。
//
// 不能因为「本页出现过 user 消息」就停：一次扫描间隔内超过一页消息时，
// watermark 还在更旧的页里，提前停会把中间整段轮次永久漏掉。
func (c *Collector) collectMessages(
	ctx context.Context,
	nodeID, sessionID string,
	stored store.UsageSession,
) ([]messageInfo, error) {
	var all []messageInfo
	cursor := ""
	capped := true
	for page := 0; page < c.cfg.SyncPages; page++ {
		raw, err := c.request(ctx, nodeID, "session.messages", messagesParams{
			SessionID: sessionID,
			Limit:     messagePageLimit,
			Cursor:    cursor,
		})
		if err != nil {
			return nil, fmt.Errorf("read messages of %s: %w", sessionID, err)
		}
		var pageData messagePage
		if err := json.Unmarshal(raw, &pageData); err != nil {
			return nil, fmt.Errorf("decode messages of %s: %w", sessionID, err)
		}
		// 每页是从旧到新的顺序，往前拼即可保持整体时间顺序。
		all = append(pageData.Messages, all...)
		if stored.LastMessageAt != nil && reachesWatermark(pageData.Messages, *stored.LastMessageAt) {
			capped = false
			break
		}
		if pageData.Next == "" || pageData.Next == cursor {
			capped = false
			break
		}
		cursor = pageData.Next
	}
	if capped {
		// 页数上限被撞到时历史会留洞且不会自愈；至少留痕，方便核对时解释缺失。
		logs.Warnf("usage: session %s hit the %d-page sync cap; older turns are missing", sessionID, c.cfg.SyncPages)
	}
	return all, nil
}

// reachesWatermark 报告这一页是否已经覆盖到 watermark 之前。
func reachesWatermark(page []messageInfo, watermark time.Time) bool {
	for _, msg := range page {
		if msg.Time == nil || msg.Time.Created <= 0 {
			continue
		}
		if !time.UnixMilli(msg.Time.Created).After(watermark) {
			return true
		}
	}
	return false
}

// buildTurns 顺序扫描消息并派生轮次，同时给出最新的 prompt 与 watermark。
//
// prompt 只能按时间顺序配对：消息模型没有 parent 字段，页首 assistant 先
// 用库里保存的 last_prompt_* 兜底；该 prompt 晚于本轮开始时说明它属于后
// 一轮对话，不能拿来配对，此时留空交给 upsert 保留旧值。
// shortcut: watermark 只认消息时间。从不报时间的引擎在会话更新时每次都要
// 翻到页数上限；需要支持时改成按消息数/ID 记 watermark。
func buildTurns(
	nodeID string,
	s sessionInfo,
	projectKey string,
	stored store.UsageSession,
	messages []messageInfo,
) ([]store.UsageTurn, *string, *time.Time, *time.Time) {
	promptID := stored.LastPromptMessageID
	promptAt := stored.LastPromptAt
	lastMessageAt := stored.LastMessageAt
	boundary := -1
	if s.Fork != nil && s.Fork.Boundary.MessageID != "" {
		for i, msg := range messages {
			if msg.ID == s.Fork.Boundary.MessageID {
				boundary = i
				break
			}
		}
	}
	copied := func(i int) bool {
		if s.Fork == nil || boundary < 0 {
			return false
		}
		if s.Fork.Boundary.Type == "through" {
			return i <= boundary
		}
		return i < boundary
	}

	turns := make([]store.UsageTurn, 0)
	for i, msg := range messages {
		if msg.Time != nil && msg.Time.Created > 0 {
			created := time.UnixMilli(msg.Time.Created)
			if lastMessageAt == nil || created.After(*lastMessageAt) {
				lastMessageAt = &created
			}
		}
		if msg.Role == "user" && msg.ID != "" {
			id := msg.ID
			promptID = &id
			promptAt = nil
			if msg.Time != nil && msg.Time.Created > 0 {
				at := time.UnixMilli(msg.Time.Created)
				promptAt = &at
			}
		}
		if msg.Role != "assistant" || msg.Time == nil {
			continue
		}
		// 没有完成时间或开始时间不可用的轮次不入账；宁缺不猜。
		if msg.Time.Completed <= 0 || msg.Time.Created <= 0 {
			continue
		}
		started := time.UnixMilli(msg.Time.Created)
		completed := time.UnixMilli(msg.Time.Completed)
		if completed.Before(started) {
			continue
		}
		turnID := msg.TurnID
		if turnID == "" {
			turnID = msg.ID
		}
		if turnID == "" {
			continue
		}
		model := msg.Model
		if model == nil {
			model = s.Model
		}
		turnPromptID, turnPromptAt := promptID, promptAt
		if turnPromptAt != nil && turnPromptAt.After(started) {
			turnPromptID, turnPromptAt = nil, nil
		}
		turn := store.UsageTurn{
			NodeID:          nodeID,
			SessionID:       s.ID,
			TurnID:          turnID,
			MessageID:       msg.ID,
			ParentID:        s.ParentID,
			ProjectKey:      projectKey,
			PromptMessageID: turnPromptID,
			PromptAt:        turnPromptAt,
			StartedAt:       started,
			CompletedAt:     completed,
			DurationMS:      completed.Sub(started).Milliseconds(),
			Copied:          copied(i),
			Engine:          s.Engine,
			Finish:          msg.Finish,
			Outcome:         msg.Outcome,
		}
		if model != nil {
			turn.ModelProvider = model.ProviderID
			turn.ModelID = model.ID
		}
		turn.InputTokens, turn.OutputTokens, turn.ReasoningTokens,
			turn.CacheReadTokens, turn.CacheWriteTokens = tokenPtrs(msg.Tokens)
		turn.CostMicros, turn.CostCurrency = moneyPtr(msg.Cost)
		turns = append(turns, turn)
	}
	return turns, promptID, promptAt, lastMessageAt
}

// buildSessionRow 用已存行做读-改-写，保留本轮没有覆盖的维度与对账字段。
func buildSessionRow(
	stored store.UsageSession,
	found bool,
	nodeID string,
	s sessionInfo,
	projectKey string,
	turns []store.UsageTurn,
	promptID *string,
	promptAt *time.Time,
	lastMessageAt *time.Time,
	now time.Time,
) store.UsageSession {
	row := stored
	if !found {
		row = store.UsageSession{NodeID: nodeID, SessionID: s.ID}
	}
	row.NodeID = nodeID
	row.SessionID = s.ID
	if s.ParentID != "" {
		row.ParentID = s.ParentID
	}
	if s.ProjectID != "" {
		row.ProjectID = s.ProjectID
	}
	if projectKey != "" {
		row.ProjectKey = projectKey
	}
	if s.Directory != "" {
		row.Directory = s.Directory
	}
	if s.Title != "" {
		row.Title = s.Title
	}
	if s.Engine != "" {
		row.Engine = s.Engine
	}
	if s.Model != nil {
		row.ModelProvider = s.Model.ProviderID
		row.ModelID = s.Model.ID
	}
	if !s.CreatedAt.IsZero() {
		row.SourceCreatedAt = s.CreatedAt
	}
	if !s.UpdatedAt.IsZero() {
		row.SourceUpdatedAt = s.UpdatedAt
	}
	for _, turn := range turns {
		if row.FirstTurnAt == nil || turn.StartedAt.Before(*row.FirstTurnAt) {
			first := turn.StartedAt
			row.FirstTurnAt = &first
		}
		if row.LastTurnAt == nil || turn.CompletedAt.After(*row.LastTurnAt) {
			last := turn.CompletedAt
			row.LastTurnAt = &last
		}
	}
	row.LastMessageAt = lastMessageAt
	row.LastPromptMessageID = promptID
	row.LastPromptAt = promptAt
	if s.Fork != nil {
		row.ForkedFrom = s.Fork.SessionID
		row.ForkBoundaryType = s.Fork.Boundary.Type
		row.ForkBoundaryMessageID = s.Fork.Boundary.MessageID
	}
	row.LastSeenAt = now
	row.SyncedAt = now
	if s.Cost != nil {
		row.ReportedCostMicros, row.ReportedCostCurrency = moneyPtr(s.Cost)
	}
	if s.Tokens != nil {
		row.ReportedInputTokens, row.ReportedOutputTokens, row.ReportedReasoningTokens,
			row.ReportedCacheReadTokens, row.ReportedCacheWriteTokens = tokenPtrs(s.Tokens)
	}
	return row
}

// tokenPtrs 把可选 token 汇总转成可空列：nil 表示引擎没上报，绝不能当成 0。
func tokenPtrs(tokens *tokenUsage) (*int64, *int64, *int64, *int64, *int64) {
	if tokens == nil {
		return nil, nil, nil, nil, nil
	}
	input, output := tokens.Input, tokens.Output
	reasoning, cacheRead, cacheWrite := tokens.Reasoning, tokens.CacheRead, tokens.CacheWrite
	return &input, &output, &reasoning, &cacheRead, &cacheWrite
}

// moneyPtr 把 {amount,currency} 换成微单位整数，保留币种而不换汇。
func moneyPtr(m *money) (*int64, string) {
	if m == nil {
		return nil, ""
	}
	micros := int64(math.Round(m.Amount * 1e6))
	return &micros, m.Currency
}

// request 统一把参数编码成 JSON，并按单次请求超时调用节点。
func (c *Collector) request(ctx context.Context, nodeID, method string, params any) (json.RawMessage, error) {
	return callJSON(ctx, c.router, c.cfg.RequestTimeout, nodeID, method, params)
}

// callJSON 是采集与核对共用的节点调用：编码参数、限定单次超时。
func callJSON(
	ctx context.Context,
	router RequestRouter,
	timeout time.Duration,
	nodeID, method string,
	params any,
) (json.RawMessage, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("encode %s params: %w", method, err)
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return router.Request(reqCtx, nodeID, method, raw)
}

type sessionListParams struct {
	All bool `json:"all"`
}

type childrenParams struct {
	SessionID string `json:"session_id"`
	Directory string `json:"directory,omitempty"`
}

type messagesParams struct {
	SessionID string `json:"session_id"`
	Limit     int    `json:"limit"`
	Cursor    string `json:"cursor,omitempty"`
}

// sessionListResult 是 all=true 时的 agent 应答；旧 agent 仍返回裸数组。
type sessionListResult struct {
	Sessions  []sessionInfo `json:"sessions"`
	Truncated bool          `json:"truncated"`
}

// decodeSessionList 同时接受新对象与旧数组两种应答，升级期间不挑 agent 版本。
// 旧 agent 的默认窗口只有最近 100 个会话，因此裸数组一律视为可能截断。
func decodeSessionList(raw []byte) ([]sessionInfo, bool, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		var sessions []sessionInfo
		if err := json.Unmarshal(trimmed, &sessions); err != nil {
			return nil, false, fmt.Errorf("decode session list: %w", err)
		}
		return sessions, true, nil
	}
	var result sessionListResult
	if err := json.Unmarshal(trimmed, &result); err != nil {
		return nil, false, fmt.Errorf("decode session list: %w", err)
	}
	return result.Sessions, result.Truncated, nil
}

// The types below mirror what the agent emits after re-encoding its own
// session/message projections: flat camelCase fields, not OpenCode's nested
// v2 wire shape. Decoding agent output must use this shape; the nested shape
// only exists inside the agent before it sends anything.
type sessionInfo struct {
	ID        string      `json:"id"`
	Directory string      `json:"directory"`
	ProjectID string      `json:"projectID"`
	ParentID  string      `json:"parentID"`
	Title     string      `json:"title"`
	Engine    string      `json:"engine"`
	CreatedAt time.Time   `json:"createdAt"`
	UpdatedAt time.Time   `json:"updatedAt"`
	Model     *modelRef   `json:"model"`
	Cost      *money      `json:"cost"`
	Tokens    *tokenUsage `json:"tokens"`
	Fork      *forkInfo   `json:"fork"`
}

type modelRef struct {
	ProviderID string `json:"providerID"`
	ID         string `json:"id"`
}

type money struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
}

type tokenUsage struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	Reasoning  int64 `json:"reasoning"`
	CacheRead  int64 `json:"cacheRead"`
	CacheWrite int64 `json:"cacheWrite"`
}

type forkInfo struct {
	SessionID string       `json:"sessionID"`
	Boundary  forkBoundary `json:"boundary"`
}

type forkBoundary struct {
	Type      string `json:"type"`
	MessageID string `json:"messageID"`
}

type messageInfo struct {
	ID      string       `json:"id"`
	Role    string       `json:"role"`
	Finish  string       `json:"finish"`
	Outcome string       `json:"outcome"`
	Time    *messageTime `json:"time"`
	Cost    *money       `json:"cost"`
	Tokens  *tokenUsage  `json:"tokens"`
	Model   *modelRef    `json:"model"`
	TurnID  string       `json:"turnID"`
}

type messageTime struct {
	Created   int64 `json:"created"`
	Streamed  int64 `json:"streamed"`
	Completed int64 `json:"completed"`
}

type messagePage struct {
	Messages []messageInfo `json:"messages"`
	Next     string        `json:"next"`
}
