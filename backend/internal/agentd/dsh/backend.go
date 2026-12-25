package dsh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/engine"
	"github.com/insmtx/lework/backend/internal/agentd/opencode"
)

// eventBuffer 是单个订阅者的缓冲；慢消费者在这之后丢事件而不是阻塞读取循环。
const eventBuffer = 256

// followLimit 是常驻 follow 的上限，超出按最近使用时间淘汰。
const followLimit = 32

// baselineReadTimeout 限制首帧/基线读取，避免静默流把 Start 永久卡住。
const baselineReadTimeout = 10 * time.Second

// eventSub 是一个控制面订阅者。锁同时保护 closed 与通道，避免广播与关闭竞争。
type eventSub struct {
	mu     sync.Mutex
	closed bool
	ch     chan opencode.Event
}

func (s *eventSub) send(ev opencode.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	select {
	case s.ch <- ev:
	default:
		// 慢消费者：丢弃而不是拖住读取循环。
	}
}

func (s *eventSub) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	close(s.ch)
}

// pendingPermission 是尚未回复的审批，ID 即 $events 的 eventId。
type pendingPermission struct {
	SessionID string
	Request   opencode.PermissionRequest
}

// pendingForm 是尚未回复的问答；Questions 保留原始选项与多选标记。
type pendingForm struct {
	SessionID string
	Questions []question
	Form      opencode.FormInfo
}

// repliedData 是审批/表单已回复事件的载荷，控制面据此清掉待办卡片。
type repliedData struct {
	ID        string `json:"id"`
	SessionID string `json:"sessionID"`
}

// formAnswer 是问答结果的一项；selected 保持数组，custom 只带自由文本。
type formAnswer struct {
	ID       string   `json:"id"`
	Selected []string `json:"selected"`
	Custom   string   `json:"custom,omitempty"`
}

// formOutcome 是问答事件的 result.value。
type formOutcome struct {
	Answers []formAnswer `json:"answers"`
}

// rpcClient 收起 Backend 需要的一元 RPC 与流入口，*Client 是生产实现；
// 抽成接口让测试不必起 WebSocket。
type rpcClient interface {
	ListSessionItems(ctx context.Context) ([]SessionListItem, error)
	CreateSession(ctx context.Context, cwd string) (SessionListItem, error)
	RenameSession(ctx context.Context, sessionID, title string) error
	ArchiveSession(ctx context.Context, sessionID string) error
	Prompt(ctx context.Context, sessionID, text string) error
	CancelSession(ctx context.Context, sessionID string) error
	ChangesSummary(ctx context.Context, sessionID string, seq int) (ChangesSummary, error)
	ChangesDiff(ctx context.Context, sessionID string, seq, index int) (ChangesDiff, error)
	CreateTerminal(ctx context.Context, sessionID string, cols, rows int) (TerminalInfo, error)
	WriteTerminal(ctx context.Context, sessionID, terminalID, attachmentID string, data []byte) error
	ResizeTerminal(ctx context.Context, sessionID, terminalID, attachmentID string, cols, rows int) error
	CloseTerminal(ctx context.Context, sessionID, terminalID string) error
	FollowTerminal(ctx context.Context, sessionID, terminalID, attachmentID string) (EventStream, error)
	OpenStream(ctx context.Context, endpoint string, args any) (EventStream, error)
	PostEventsResult(ctx context.Context, clientID, eventID string, outcome any) error
	CallKey(ctx context.Context, method, argKey string, args any) (json.RawMessage, error)
	ModelCatalog(ctx context.Context) (ModelCatalog, error)
	SelectModel(ctx context.Context, sessionID, provider, model string) error
}

// followState 是常驻 follow 的读游标与流；lastUsed 供 LRU 淘汰。
type followState struct {
	Cursor   int
	Stream   EventStream
	lastUsed time.Time
}

// changePoint 指向会话最后一次 workspace/changes 事件。
type changePoint struct {
	Seq  int
	Turn int
}

// executionState 是能从 DSH 事件流得出的最近执行态；Outcome 在 turn/start
// 时清空，避免把上一轮结果误用到新轮次。
type executionState struct {
	Running bool
	Outcome string
}

// Backend 实现 engine.SessionBackend 与 engine.EventSource。
type Backend struct {
	client rpcClient

	// startMu 串行 Start/Close；started/ctx/streams 只由它保护。
	startMu sync.Mutex
	started bool
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	streams []EventStream

	// retryDelay 是全局流断线后的重连间隔；测试可调小。
	retryDelay time.Duration

	mu                 sync.Mutex
	titles             map[string]string
	archived           map[string]struct{}
	follows            map[string]*followState
	changes            map[string]changePoint
	exec               map[string]executionState
	cwds               map[string]string
	subs               map[uint64]*eventSub
	nextSub            uint64
	clientID           string
	pendingPermissions map[string]pendingPermission
	pendingForms       map[string]pendingForm
	terminals          map[string]terminalState
	frameTranslator    *FrameTranslator
}

// 编译期确认会话操作与事件源都完整。
var _ engine.SessionBackend = (*Backend)(nil)
var _ engine.EventSource = (*Backend)(nil)

// NewBackend 包装一个已连接的 RPC 客户端；Backend 不拥有连接生命周期。
func NewBackend(client rpcClient) *Backend {
	return &Backend{
		client:             client,
		titles:             make(map[string]string),
		archived:           make(map[string]struct{}),
		follows:            make(map[string]*followState),
		changes:            make(map[string]changePoint),
		exec:               make(map[string]executionState),
		cwds:               make(map[string]string),
		subs:               make(map[uint64]*eventSub),
		pendingPermissions: make(map[string]pendingPermission),
		pendingForms:       make(map[string]pendingForm),
		terminals:          make(map[string]terminalState),
		frameTranslator:    NewFrameTranslator(),
		retryDelay:         time.Second,
	}
}

// ListSessions 过滤子会话与已归档会话，按更新时间倒序返回。
// directory 非空时只保留该目录及其子目录下的会话。
func (b *Backend) ListSessions(ctx context.Context, directory string) ([]opencode.Session, error) {
	items, err := b.client.ListSessionItems(ctx)
	if err != nil {
		return nil, err
	}

	prefix := ""
	if directory != "" {
		prefix = filepath.Clean(directory)
	}

	b.mu.Lock()
	sessions := make([]opencode.Session, 0, len(items))
	for _, item := range items {
		if item.ParentID != "" {
			continue
		}
		if _, ok := b.archived[item.ID]; ok {
			continue
		}
		if prefix != "" && !underDirectory(item.Cwd, prefix) {
			continue
		}
		session := SessionItemToSession(item)
		if title, ok := b.titles[item.ID]; ok {
			session.Title = title
		}
		if item.Cwd != "" {
			b.cwds[item.ID] = item.Cwd
		}
		b.applySessionState(&session, item)
		session.Engine = engine.DSH
		sessions = append(sessions, session)
	}
	b.mu.Unlock()

	sort.SliceStable(sessions, func(i, j int) bool {
		return sessions[i].UpdatedAt.After(sessions[j].UpdatedAt)
	})
	return sessions, nil
}

// applySessionState 合并列表里的实时 running 与事件流记录的 outcome；
// 正在运行时旧 outcome 已不适用，必须清空。调用方需持有 b.mu。
func (b *Backend) applySessionState(session *opencode.Session, item SessionListItem) {
	state := b.exec[item.ID]
	session.StateKnown = true
	session.Running = item.Running || state.Running
	session.Outcome = state.Outcome
	if session.Running {
		session.Outcome = ""
	}
}

// CreateSession 先补工作区再建会话，并缓存标题。
func (b *Backend) CreateSession(ctx context.Context, directory string) (opencode.Session, error) {
	item, err := b.client.CreateSession(ctx, directory)
	if err != nil {
		return opencode.Session{}, err
	}
	session := SessionItemToSession(item)
	session.Engine = engine.DSH
	b.mu.Lock()
	if item.Title != "" {
		b.titles[item.ID] = item.Title
	}
	if item.Cwd != "" {
		b.cwds[item.ID] = item.Cwd
	}
	b.mu.Unlock()
	_ = b.ensureFollow(item.ID)
	return session, nil
}

// ListSessionModels 返回 DSH 模型目录并映射成跨引擎条目。
func (b *Backend) ListSessionModels(ctx context.Context, _ string) (opencode.ModelCatalog, error) {
	catalog, err := b.client.ModelCatalog(ctx)
	if err != nil {
		return opencode.ModelCatalog{}, err
	}
	models := make([]opencode.ModelOption, 0)
	for _, group := range catalog.Groups {
		for _, model := range group.Models {
			name := model.Name
			if name == "" {
				name = model.ID
			}
			models = append(models, opencode.ModelOption{
				ProviderID: group.ID,
				ID:         model.ID,
				Name:       name,
			})
		}
	}
	result := opencode.ModelCatalog{Models: models}
	if catalog.Default.Model != "" {
		result.Default = &opencode.ModelRef{ProviderID: catalog.Default.Provider, ID: catalog.Default.Model}
	}
	return result, nil
}

// SelectSessionModel 切换会话下一轮使用的模型；模型 id 为空时直接报错。
func (b *Backend) SelectSessionModel(ctx context.Context, sessionID, providerID, modelID string) error {
	if modelID == "" {
		return fmt.Errorf("dsh: select session model: model id is required")
	}
	return b.client.SelectModel(ctx, sessionID, providerID, modelID)
}

// RenameSession 修改标题并同步缓存，列表接口的标题可能滞后。
func (b *Backend) RenameSession(ctx context.Context, sessionID, title string) error {
	if err := b.client.RenameSession(ctx, sessionID, title); err != nil {
		return err
	}
	b.mu.Lock()
	b.titles[sessionID] = title
	b.mu.Unlock()
	return nil
}

// DeleteSession 归档会话并在本地隐藏；DSH 没有硬删除。
func (b *Backend) DeleteSession(ctx context.Context, sessionID string) error {
	if err := b.client.ArchiveSession(ctx, sessionID); err != nil {
		return err
	}
	b.markArchived(sessionID)
	return nil
}

// markArchived 供删除路径与测试标记归档。
func (b *Backend) markArchived(id string) {
	b.mu.Lock()
	b.archived[id] = struct{}{}
	b.mu.Unlock()
}

// Prompt 把文本消息排入会话；DSH 不回 message id，回执有意留空。
func (b *Backend) Prompt(
	ctx context.Context,
	sessionID, text string,
	_ []opencode.SkillRef,
) (string, error) {
	if err := b.client.Prompt(ctx, sessionID, text); err != nil {
		return "", err
	}
	_ = b.ensureFollow(sessionID)
	return "", nil
}

// Interrupt 取消会话当前一轮；DSH 不区分是否真的有活动执行。
func (b *Backend) Interrupt(ctx context.Context, sessionID string, _ bool) (opencode.InterruptResult, error) {
	if err := b.client.CancelSession(ctx, sessionID); err != nil {
		return opencode.InterruptResult{}, err
	}
	return opencode.InterruptResult{Interrupted: true}, nil
}

// sessionAddress 是 DSH 定位会话的统一地址。
type sessionAddress struct {
	Kind      string `json:"kind"`
	SessionID string `json:"sessionId"`
}

// sessionPageRequest 是 session/page 的参数；beforeSeq 是排他上界。
type sessionPageRequest struct {
	Address     sessionAddress `json:"address"`
	ThroughSeq  int            `json:"throughSeq"`
	BeforeSeq   *int           `json:"beforeSeq,omitempty"`
	MaxMessages int            `json:"maxMessages,omitempty"`
}

// sessionPageResponse 是 session/page 的结果；records 按升序返回最新窗口。
type sessionPageResponse struct {
	Records []json.RawMessage `json:"records"`
	HasMore bool              `json:"hasMore"`
}

// Messages 读取一页消息，Next 指向更旧的一页。
func (b *Backend) Messages(ctx context.Context, sessionID string, limit int, cursor string) (opencode.MessagePage, error) {
	throughSeq, err := b.sessionCursor(ctx, sessionID)
	if err != nil {
		return opencode.MessagePage{}, err
	}

	args := sessionPageRequest{
		Address:     sessionAddress{Kind: "session", SessionID: sessionID},
		ThroughSeq:  throughSeq,
		MaxMessages: limit,
	}
	if cursor != "" {
		before, err := strconv.Atoi(cursor)
		if err != nil {
			return opencode.MessagePage{}, fmt.Errorf("parse dsh message cursor %q: %w", cursor, err)
		}
		args.BeforeSeq = &before
	}

	raw, err := b.client.CallKey(ctx, "session/page", "request", args)
	if err != nil {
		return opencode.MessagePage{}, err
	}
	var page sessionPageResponse
	if err := json.Unmarshal(raw, &page); err != nil {
		return opencode.MessagePage{}, fmt.Errorf("decode dsh session/page result: %w", err)
	}

	messages, err := PageRecords(sessionID, page.Records, limit)
	if err != nil {
		return opencode.MessagePage{}, err
	}
	// Next 取最旧一条 event 记录；非 event 记录没有 seq，跳过以免产出 "0"。
	if page.HasMore {
		for _, raw := range page.Records {
			var oldest pageRecord
			if err := json.Unmarshal(raw, &oldest); err != nil {
				continue
			}
			if oldest.Type != "event" {
				continue
			}
			messages.Next = strconv.Itoa(oldest.Event.Seq)
			break
		}
	}
	_ = b.ensureFollow(sessionID)
	return messages, nil
}

// sessionCursor 返回会话最后一个 seq：已有常驻 follow 时直接读游标，
// 否则临时打开一次 snapshot。
func (b *Backend) sessionCursor(ctx context.Context, sessionID string) (int, error) {
	b.mu.Lock()
	state, ok := b.follows[sessionID]
	cursor := 0
	if ok {
		cursor = state.Cursor
	}
	b.mu.Unlock()
	if ok {
		return cursor, nil
	}

	snapshot, err := b.openSnapshot(ctx, sessionID)
	if err != nil {
		return 0, err
	}
	return snapshot.Cursor, nil
}

// SessionDiff 返回会话最后一轮的改动。from/to/contextLines 被忽略，
// DSH 只能读最近一次 workspace/changes 对应的轮次。
func (b *Backend) SessionDiff(ctx context.Context, sessionID, _, _ string, _ int) ([]opencode.FileDiff, error) {
	point, ok, err := b.changePointFor(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return []opencode.FileDiff{}, nil
	}

	summary, err := b.client.ChangesSummary(ctx, sessionID, point.Seq)
	if errors.Is(err, ErrNoChanges) {
		return []opencode.FileDiff{}, nil
	}
	if err != nil {
		return nil, err
	}

	diffs := make([]ChangesDiff, 0, len(summary.Files))
	for index := range summary.Files {
		diff, err := b.client.ChangesDiff(ctx, sessionID, point.Seq, index)
		if errors.Is(err, ErrNoChanges) {
			// 缺文件 diff 时留零值，BuildFileDiffs 会跳过 patch 但保留条目。
			diffs = append(diffs, ChangesDiff{})
			continue
		}
		if err != nil {
			return nil, err
		}
		diffs = append(diffs, diff)
	}
	return BuildFileDiffs(summary, diffs), nil
}

// changePointFor 取缓存的轮次；没有则临时读 snapshot 找最后一条改动事件。
func (b *Backend) changePointFor(ctx context.Context, sessionID string) (changePoint, bool, error) {
	b.mu.Lock()
	point, ok := b.changes[sessionID]
	b.mu.Unlock()
	if ok {
		return point, true, nil
	}

	snapshot, err := b.openSnapshot(ctx, sessionID)
	if err != nil {
		return changePoint{}, false, err
	}
	point, ok = lastChangePoint(snapshot.Records)
	if !ok {
		return changePoint{}, false, nil
	}
	b.mu.Lock()
	b.changes[sessionID] = point
	b.mu.Unlock()
	return point, true, nil
}

// lastChangePoint 从升序记录里取最后一条 workspace/changes。
func lastChangePoint(records []json.RawMessage) (changePoint, bool) {
	var (
		point changePoint
		found bool
	)
	for _, raw := range records {
		if next, ok := changePointFromRecord(raw); ok {
			point, found = next, true
		}
	}
	return point, found
}

// changePointFromRecord 解析一条 workspace/changes 记录；其它记录返回 false。
func changePointFromRecord(raw json.RawMessage) (changePoint, bool) {
	var rec pageRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return changePoint{}, false
	}
	if rec.Type != "event" || rec.Event.Type != "workspace/changes" {
		return changePoint{}, false
	}
	var data struct {
		Turn int `json:"turn"`
	}
	if err := json.Unmarshal(rec.Event.Data, &data); err != nil {
		return changePoint{}, false
	}
	return changePoint{Seq: rec.Event.Seq, Turn: data.Turn}, true
}

// followSnapshot 是 session/follow 的首帧，用于一次性读取游标与记录。
type followSnapshot struct {
	Header struct {
		Cwd string `json:"cwd"`
	} `json:"header"`
	Cursor  int               `json:"cursor"`
	Records []json.RawMessage `json:"records"`
	HasMore bool              `json:"hasMore"`
	// Projections 携带会话级标题投影，可选。
	Projections struct {
		Values struct {
			Title string `json:"title"`
		} `json:"values"`
	} `json:"projections"`
}

// followOpenArgs 是 session/follow 的打开参数；assistantStream 可省略。
type followOpenArgs struct {
	Request followOpenRequest `json:"request"`
}

type followOpenRequest struct {
	Address sessionAddress `json:"address"`
	// AssistantStream 请求逐块增量；不置 true 时 DSH 只发最终 assistant/message。
	AssistantStream bool `json:"assistantStream,omitempty"`
}

// openSnapshot 开一条临时 follow，读首帧后立即关闭，不留下常驻流。
func (b *Backend) openSnapshot(ctx context.Context, sessionID string) (followSnapshot, error) {
	stream, err := b.client.OpenStream(ctx, "session/follow", followOpenArgs{
		Request: followOpenRequest{Address: sessionAddress{Kind: "session", SessionID: sessionID}},
	})
	if err != nil {
		return followSnapshot{}, fmt.Errorf("open dsh session snapshot: %w", err)
	}
	raw, readErr := stream.Next(ctx)
	closeErr := stream.Close()
	if readErr != nil {
		return followSnapshot{}, fmt.Errorf("read dsh session snapshot: %w", readErr)
	}
	if closeErr != nil {
		return followSnapshot{}, fmt.Errorf("close dsh session snapshot: %w", closeErr)
	}
	return decodeSnapshot(raw)
}

// decodeSnapshot 校验首帧确实是 snapshot；普通事件帧会解出零值游标。
func decodeSnapshot(raw json.RawMessage) (followSnapshot, error) {
	var probe struct {
		Cursor  *int            `json:"cursor"`
		Records json.RawMessage `json:"records"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return followSnapshot{}, fmt.Errorf("decode dsh session snapshot: %w", err)
	}
	if probe.Cursor == nil || probe.Records == nil {
		return followSnapshot{}, fmt.Errorf("dsh session/follow first frame is not a snapshot")
	}
	var snapshot followSnapshot
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return followSnapshot{}, fmt.Errorf("decode dsh session snapshot: %w", err)
	}
	return snapshot, nil
}

// Start 建立 $events、workspace/follow、session/control 三条全局流并起读取循环。
// 幂等：已启动时直接返回；任一步失败会关闭已开的流并允许稍后重试。
func (b *Backend) Start(_ context.Context) error {
	b.startMu.Lock()
	defer b.startMu.Unlock()
	if b.started {
		return nil
	}

	// 全局流不跟随调用方 ctx：请求级订阅者取消时不能顺带关掉后端流。
	b.ctx, b.cancel = context.WithCancel(context.Background())

	// 重启时清掉上一轮的 clientId 与待办，避免回执打到旧事件。
	b.mu.Lock()
	b.clientID = ""
	b.pendingPermissions = make(map[string]pendingPermission)
	b.pendingForms = make(map[string]pendingForm)
	b.exec = make(map[string]executionState)
	b.mu.Unlock()

	// 三条流共用一个启动预算，让 Close 最多等 baselineReadTimeout。
	openCtx, openCancel := context.WithTimeout(b.ctx, baselineReadTimeout)
	defer openCancel()

	cleanup := func() {
		b.cancel()
		for _, stream := range b.streams {
			_ = stream.Close()
		}
		b.streams = nil
		b.ctx, b.cancel = nil, nil
	}

	events, err := b.openEvents(openCtx)
	if err != nil {
		cleanup()
		return err
	}
	b.streams = append(b.streams, events)

	workspace, err := b.openWorkspace(openCtx)
	if err != nil {
		cleanup()
		return err
	}
	b.streams = append(b.streams, workspace)

	control, err := b.openControl(openCtx)
	if err != nil {
		cleanup()
		return err
	}
	b.streams = append(b.streams, control)

	b.started = true
	base := b.ctx
	b.wg.Add(3)
	go b.runGlobal(base, events, b.openEvents, b.handleEventFrame)
	go b.runGlobal(base, workspace, b.openWorkspace, b.handleWorkspaceFrame)
	go b.runGlobal(base, control, b.openControl, b.handleControlFrame)
	return nil
}

// Close 停止三条全局流、所有 follow 与订阅者；可以重复调用。
func (b *Backend) Close() error {
	b.startMu.Lock()
	if !b.started {
		b.startMu.Unlock()
		return nil
	}
	b.started = false
	cancel := b.cancel
	streams := b.streams
	b.streams = nil
	b.startMu.Unlock()

	if cancel != nil {
		cancel()
	}
	var errs []error
	for _, stream := range streams {
		if err := stream.Close(); err != nil {
			errs = append(errs, err)
		}
	}

	b.mu.Lock()
	followStreams := make([]EventStream, 0, len(b.follows))
	for id, state := range b.follows {
		if state.Stream != nil {
			followStreams = append(followStreams, state.Stream)
		}
		delete(b.follows, id)
	}
	subs := make([]*eventSub, 0, len(b.subs))
	for _, sub := range b.subs {
		subs = append(subs, sub)
	}
	b.subs = make(map[uint64]*eventSub)
	b.mu.Unlock()

	for _, stream := range followStreams {
		_ = stream.Close()
	}
	b.wg.Wait()
	for _, sub := range subs {
		sub.close()
	}
	return errors.Join(errs...)
}

// SubscribeEvents 惰性启动全局流并注册一个订阅者；ctx 结束或 Close 时注销。
func (b *Backend) SubscribeEvents(ctx context.Context) (<-chan opencode.Event, error) {
	if err := b.Start(ctx); err != nil {
		return nil, err
	}
	b.startMu.Lock()
	backendCtx := b.ctx
	b.startMu.Unlock()
	if backendCtx == nil {
		return nil, fmt.Errorf("dsh events stream is not started")
	}

	sub := &eventSub{ch: make(chan opencode.Event, eventBuffer)}
	b.mu.Lock()
	b.nextSub++
	gen := b.nextSub
	b.subs[gen] = sub
	b.mu.Unlock()

	go b.awaitCancel(ctx, backendCtx, gen, sub)
	return sub.ch, nil
}

// awaitCancel 在调用方 ctx 或后端关闭时移除一个订阅者。
func (b *Backend) awaitCancel(ctx, backendCtx context.Context, gen uint64, sub *eventSub) {
	select {
	case <-ctx.Done():
	case <-backendCtx.Done():
	}
	b.removeSub(gen, sub)
}

// removeSub 只在表里仍是同一个订阅者时删除并关闭通道。
func (b *Backend) removeSub(gen uint64, sub *eventSub) {
	b.mu.Lock()
	current, ok := b.subs[gen]
	if ok && current == sub {
		delete(b.subs, gen)
	} else {
		sub = nil
	}
	b.mu.Unlock()

	if sub != nil {
		sub.close()
	}
}

// publish 在不持有 b.mu 的情况下广播；每个订阅者自己防并发关闭。
func (b *Backend) publish(ev opencode.Event) {
	b.mu.Lock()
	subs := make([]*eventSub, 0, len(b.subs))
	for _, sub := range b.subs {
		subs = append(subs, sub)
	}
	b.mu.Unlock()

	for _, sub := range subs {
		sub.send(ev)
	}
}

// openEvents 打开 $events 并同步读掉 ready 帧，返回可直接消费的流。
func (b *Backend) openEvents(ctx context.Context) (EventStream, error) {
	stream, err := b.openGlobalStream(ctx, "$events", map[string]any{})
	if err != nil {
		return nil, err
	}
	if err := b.applyEventsReady(ctx, stream); err != nil {
		_ = stream.Close()
		return nil, err
	}
	return stream, nil
}

// openWorkspace 打开 workspace/follow 并应用归档 baseline。
func (b *Backend) openWorkspace(ctx context.Context) (EventStream, error) {
	stream, err := b.openGlobalStream(ctx, "workspace/follow", map[string]any{})
	if err != nil {
		return nil, err
	}
	if err := b.applyWorkspaceBaseline(ctx, stream); err != nil {
		_ = stream.Close()
		return nil, err
	}
	return stream, nil
}

// openControl 打开 session/control 并应用标题 baseline。
func (b *Backend) openControl(ctx context.Context) (EventStream, error) {
	stream, err := b.openGlobalStream(ctx, "session/control", map[string]any{})
	if err != nil {
		return nil, err
	}
	if err := b.applyControlBaseline(ctx, stream); err != nil {
		_ = stream.Close()
		return nil, err
	}
	return stream, nil
}

// openGlobalStream 统一校验空流，避免后续 Next 空指针。
func (b *Backend) openGlobalStream(ctx context.Context, endpoint string, args any) (EventStream, error) {
	stream, err := b.client.OpenStream(ctx, endpoint, args)
	if err != nil {
		return nil, fmt.Errorf("open dsh %s stream: %w", endpoint, err)
	}
	if stream == nil {
		return nil, fmt.Errorf("open dsh %s stream: nil stream", endpoint)
	}
	return stream, nil
}

// runGlobal 持续消费一条全局流；断线后按 retryDelay 重开并重新应用 baseline。
func (b *Backend) runGlobal(ctx context.Context, stream EventStream, open func(context.Context) (EventStream, error), handle func(json.RawMessage)) {
	defer b.wg.Done()
	for ctx.Err() == nil {
		if stream == nil {
			opened, err := open(ctx)
			if err != nil {
				if !sleepCtx(ctx, b.reconnectDelay()) {
					return
				}
				continue
			}
			stream = opened
		}

		for {
			frame, err := stream.Next(ctx)
			if err != nil {
				_ = stream.Close()
				stream = nil
				break
			}
			handle(frame)
		}

		if ctx.Err() != nil {
			return
		}
		if !sleepCtx(ctx, b.reconnectDelay()) {
			return
		}
	}
}

// reconnectDelay 保证重连间隔非零，避免流刚建好就断时热循环。
func (b *Backend) reconnectDelay() time.Duration {
	if b.retryDelay > 0 {
		return b.retryDelay
	}
	return time.Second
}

// sleepCtx 等待 delay，ctx 结束时返回 false。
func sleepCtx(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		delay = time.Second
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// applyEventsReady 同步读掉 $events 的 ready 帧并保存 clientId。
func (b *Backend) applyEventsReady(ctx context.Context, stream EventStream) error {
	readCtx, cancel := context.WithTimeout(ctx, baselineReadTimeout)
	defer cancel()

	raw, err := stream.Next(readCtx)
	if err != nil {
		return fmt.Errorf("read dsh $events ready frame: %w", err)
	}
	var ready struct {
		Type     string `json:"type"`
		ClientID string `json:"clientId"`
	}
	if err := json.Unmarshal(raw, &ready); err != nil {
		return fmt.Errorf("decode dsh $events ready frame: %w", err)
	}
	if ready.Type != "ready" {
		return fmt.Errorf("dsh $events first frame is not ready")
	}
	b.mu.Lock()
	b.clientID = ready.ClientID
	b.mu.Unlock()
	return nil
}

// applyWorkspaceBaseline 应用 workspace/follow 的归档集合 baseline。
func (b *Backend) applyWorkspaceBaseline(ctx context.Context, stream EventStream) error {
	readCtx, cancel := context.WithTimeout(ctx, baselineReadTimeout)
	defer cancel()

	raw, err := stream.Next(readCtx)
	if err != nil {
		return fmt.Errorf("read dsh workspace/follow baseline: %w", err)
	}
	var frame struct {
		Type  string          `json:"type"`
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(raw, &frame); err != nil {
		return fmt.Errorf("decode dsh workspace/follow baseline: %w", err)
	}
	if frame.Type != "baseline" {
		return fmt.Errorf("dsh workspace/follow first frame is not baseline")
	}
	var baseline struct {
		ArchivedSessionIDs []string `json:"archivedSessionIds"`
	}
	if err := json.Unmarshal(frame.Value, &baseline); err != nil {
		return fmt.Errorf("decode dsh workspace/follow baseline value: %w", err)
	}
	b.replaceArchived(baseline.ArchivedSessionIDs)
	return nil
}

// applyControlBaseline 用 session/control baseline 里的标题填充缓存。
func (b *Backend) applyControlBaseline(ctx context.Context, stream EventStream) error {
	readCtx, cancel := context.WithTimeout(ctx, baselineReadTimeout)
	defer cancel()

	raw, err := stream.Next(readCtx)
	if err != nil {
		return fmt.Errorf("read dsh session/control baseline: %w", err)
	}
	var frame struct {
		Type  string          `json:"type"`
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(raw, &frame); err != nil {
		return fmt.Errorf("decode dsh session/control baseline: %w", err)
	}
	if frame.Type != "baseline" {
		return fmt.Errorf("dsh session/control first frame is not baseline")
	}
	var baseline struct {
		Projections map[string]struct {
			Values struct {
				Title string `json:"title"`
			} `json:"values"`
		} `json:"projections"`
	}
	if err := json.Unmarshal(frame.Value, &baseline); err != nil {
		return fmt.Errorf("decode dsh session/control baseline value: %w", err)
	}

	b.mu.Lock()
	for id, projection := range baseline.Projections {
		if projection.Values.Title != "" {
			b.titles[id] = projection.Values.Title
		}
	}
	b.mu.Unlock()
	return nil
}

// handleEventFrame 处理 $events 的一帧：ready、cancel 之外的帧翻译成控制面事件。
func (b *Backend) handleEventFrame(frame json.RawMessage) {
	var envelope frameEnvelope
	if err := json.Unmarshal(frame, &envelope); err != nil {
		return
	}
	switch envelope.Type {
	case "ready":
		var ready struct {
			ClientID string `json:"clientId"`
		}
		if json.Unmarshal(frame, &ready) == nil {
			b.mu.Lock()
			b.clientID = ready.ClientID
			b.mu.Unlock()
		}
		return
	case "cancel":
		// 按 eventId 清缓存即可，无需阻塞后续帧。
		var cancel struct {
			EventID string `json:"eventId"`
		}
		if json.Unmarshal(frame, &cancel) == nil && cancel.EventID != "" {
			b.mu.Lock()
			delete(b.pendingPermissions, cancel.EventID)
			delete(b.pendingForms, cancel.EventID)
			b.mu.Unlock()
		}
		return
	}

	b.applyExecutionEmit(frame)
	for _, ev := range b.frameTranslator.Translate(frame) {
		b.cacheEvent(ev, frame)
		b.publish(ev)
	}
}

// applyExecutionEmit 消费 $events 的 api-session/status；running=false 时
// 保留已有 outcome，只有观察到 turn/end 才能断言上一轮结果。
func (b *Backend) applyExecutionEmit(frame json.RawMessage) {
	var emit emitFrame
	if json.Unmarshal(frame, &emit) != nil || emit.Event != "api-session/status" || len(emit.Args) < 2 {
		return
	}
	sessionID := sessionIDFromArgs(emit.Args)
	var running bool
	if sessionID == "" || json.Unmarshal(emit.Args[1], &running) != nil {
		return
	}
	b.mu.Lock()
	state := b.exec[sessionID]
	state.Running = running
	if running {
		state.Outcome = ""
	}
	b.exec[sessionID] = state
	b.mu.Unlock()
}

// applyExecutionEvent 用持久事件更新执行态；未知的 turn/end 原因只清运行标记。
func applyExecutionEvent(state executionState, eventType string, data json.RawMessage) executionState {
	switch eventType {
	case "turn/start":
		return executionState{Running: true}
	case "turn/end":
		var payload struct {
			Reason struct {
				Kind string `json:"kind"`
			} `json:"reason"`
		}
		_ = json.Unmarshal(data, &payload)
		return executionState{Outcome: outcomeForTurnEnd(payload.Reason.Kind)}
	default:
		return state
	}
}

// replayExecutionState 按序回放快照里的持久事件；没有执行事件时返回 false，
// 不覆盖已知状态。
func replayExecutionState(records []json.RawMessage) (executionState, bool) {
	var state executionState
	seen := false
	for _, raw := range records {
		var record pageRecord
		if json.Unmarshal(raw, &record) != nil || record.Type != "event" {
			continue
		}
		switch record.Event.Type {
		case "turn/start", "turn/end":
			state = applyExecutionEvent(state, record.Event.Type, record.Event.Data)
			seen = true
		}
	}
	return state, seen
}

// outcomeForTurnEnd 把 turn/end 原因映射成控制面可判断的结果。
func outcomeForTurnEnd(kind string) string {
	switch kind {
	case "completed", "forked":
		return "succeeded"
	case "aborted", "interrupted":
		return "interrupted"
	case "error", "blocked", "max-tokens":
		return "failed"
	default:
		return ""
	}
}

// handleWorkspaceFrame 处理 workspace/follow：归档集合变化时广播会话刷新。
func (b *Backend) handleWorkspaceFrame(frame json.RawMessage) {
	var envelope struct {
		Type               string          `json:"type"`
		Value              json.RawMessage `json:"value"`
		ArchivedSessionIDs []string        `json:"archivedSessionIds"`
	}
	if err := json.Unmarshal(frame, &envelope); err != nil {
		return
	}
	switch envelope.Type {
	case "baseline":
		var baseline struct {
			ArchivedSessionIDs []string `json:"archivedSessionIds"`
		}
		if json.Unmarshal(envelope.Value, &baseline) == nil {
			b.replaceArchived(baseline.ArchivedSessionIDs)
		}
	case "archived":
		b.replaceArchived(envelope.ArchivedSessionIDs)
	case "upsert", "remove", "order", "pinned":
		// 这些帧暂不下发，控制面按 session/list 刷新即可。
	}
}

// handleControlFrame 处理 session/control：标题投影变化时缓存并广播。
func (b *Backend) handleControlFrame(frame json.RawMessage) {
	var envelope struct {
		Type      string          `json:"type"`
		Value     json.RawMessage `json:"value"`
		SessionID string          `json:"sessionId"`
		Key       string          `json:"key"`
	}
	if err := json.Unmarshal(frame, &envelope); err != nil {
		return
	}
	switch envelope.Type {
	case "baseline":
		var baseline struct {
			Projections map[string]struct {
				Values struct {
					Title string `json:"title"`
				} `json:"values"`
			} `json:"projections"`
		}
		if json.Unmarshal(envelope.Value, &baseline) != nil {
			return
		}
		b.mu.Lock()
		for id, projection := range baseline.Projections {
			if projection.Values.Title != "" {
				b.titles[id] = projection.Values.Title
			}
		}
		b.mu.Unlock()
	case "projection":
		if envelope.Key != "title" || envelope.SessionID == "" {
			return
		}
		var title string
		if json.Unmarshal(envelope.Value, &title) != nil {
			return
		}
		b.mu.Lock()
		b.titles[envelope.SessionID] = title
		b.mu.Unlock()
		b.publish(*newEvent("session.updated", envelope.SessionID, sessionTitleData{SessionID: envelope.SessionID, Title: title}))
	}
}

// replaceArchived 整体替换归档集合并广播对称差里的会话。
func (b *Backend) replaceArchived(ids []string) {
	next := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		next[id] = struct{}{}
	}

	b.mu.Lock()
	prev := b.archived
	b.archived = next
	changed := make([]string, 0)
	for id := range next {
		if _, ok := prev[id]; !ok {
			changed = append(changed, id)
		}
	}
	for id := range prev {
		if _, ok := next[id]; !ok {
			changed = append(changed, id)
		}
	}
	b.mu.Unlock()

	for _, id := range changed {
		b.publish(*newEvent("session.updated", id, sessionEventData{SessionID: id}))
	}
}

// cacheEvent 在广播前缓存审批/问答/标题/删除状态，供快照接口使用。
func (b *Backend) cacheEvent(ev opencode.Event, frame json.RawMessage) {
	switch ev.Type {
	case "permission.asked":
		var request opencode.PermissionRequest
		if err := json.Unmarshal(ev.Data, &request); err != nil || request.ID == "" {
			return
		}
		if request.SessionID == "" {
			request.SessionID = ev.SessionID
		}
		b.mu.Lock()
		b.pendingPermissions[request.ID] = pendingPermission{SessionID: ev.SessionID, Request: request}
		b.mu.Unlock()

	case "form.created":
		var data formEventData
		if err := json.Unmarshal(ev.Data, &data); err != nil || data.Form.ID == "" {
			return
		}
		var questions []question
		var waterfall waterfallFrame
		if json.Unmarshal(frame, &waterfall) == nil {
			var request questionRequest
			if json.Unmarshal(waterfall.Request, &request) == nil {
				questions = request.Questions
			}
		}
		b.mu.Lock()
		b.pendingForms[data.Form.ID] = pendingForm{SessionID: data.Form.SessionID, Questions: questions, Form: data.Form}
		b.mu.Unlock()

	case "session.created":
		var data sessionCreatedData
		if err := json.Unmarshal(ev.Data, &data); err != nil || data.SessionID == "" {
			return
		}
		b.mu.Lock()
		if data.Title != "" {
			b.titles[data.SessionID] = data.Title
		}
		b.mu.Unlock()

	case "session.deleted":
		b.forgetSession(ev.SessionID)
	}
}

// forgetSession 清掉会话的标题/改动/follow 与待办；归档集合由 workspace/follow 决定。
func (b *Backend) forgetSession(sessionID string) {
	if sessionID == "" {
		return
	}
	b.mu.Lock()
	delete(b.titles, sessionID)
	delete(b.changes, sessionID)
	delete(b.cwds, sessionID)
	delete(b.exec, sessionID)
	state := b.follows[sessionID]
	delete(b.follows, sessionID)
	for id, pending := range b.pendingPermissions {
		if pending.SessionID == sessionID {
			delete(b.pendingPermissions, id)
		}
	}
	for id, pending := range b.pendingForms {
		if pending.SessionID == sessionID {
			delete(b.pendingForms, id)
		}
	}
	b.mu.Unlock()

	if state != nil && state.Stream != nil {
		_ = state.Stream.Close()
	}
}

// ensureFollow 为会话建立常驻 follow；未启动或已有 follow 时只是 touch。
func (b *Backend) ensureFollow(sessionID string) error {
	b.startMu.Lock()
	started, baseCtx := b.started, b.ctx
	b.startMu.Unlock()
	if !started || baseCtx == nil {
		return nil
	}

	b.mu.Lock()
	if state, ok := b.follows[sessionID]; ok {
		state.lastUsed = time.Now()
		b.mu.Unlock()
		return nil
	}
	b.mu.Unlock()

	stream, err := b.client.OpenStream(baseCtx, "session/follow", followOpenArgs{
		Request: followOpenRequest{
			Address:         sessionAddress{Kind: "session", SessionID: sessionID},
			AssistantStream: true,
		},
	})
	if err != nil {
		return fmt.Errorf("open dsh session follow: %w", err)
	}
	if stream == nil {
		return fmt.Errorf("open dsh session follow: nil stream")
	}
	raw, err := stream.Next(baseCtx)
	if err != nil {
		_ = stream.Close()
		return fmt.Errorf("read dsh session follow snapshot: %w", err)
	}
	snapshot, err := decodeSnapshot(raw)
	if err != nil {
		_ = stream.Close()
		return err
	}
	point, changed := lastChangePoint(snapshot.Records)
	snapshotState, hasSnapshotState := replayExecutionState(snapshot.Records)

	b.mu.Lock()
	if existing, ok := b.follows[sessionID]; ok {
		// 并发调用已经建好了 follow，丢弃这条重复的流。
		existing.lastUsed = time.Now()
		b.mu.Unlock()
		_ = stream.Close()
		return nil
	}
	if snapshot.Header.Cwd != "" {
		b.cwds[sessionID] = snapshot.Header.Cwd
	}
	if title := snapshot.Projections.Values.Title; title != "" {
		b.titles[sessionID] = title
	}
	b.follows[sessionID] = &followState{Cursor: snapshot.Cursor, Stream: stream, lastUsed: time.Now()}
	if hasSnapshotState {
		b.exec[sessionID] = snapshotState
	}
	if changed {
		b.changes[sessionID] = point
	}
	evicted := b.evictFollows()
	b.mu.Unlock()

	for _, old := range evicted {
		_ = old.Close()
	}

	// 在 startMu 下登记 goroutine，保证 Close 的 wg.Wait 不会与 Add 竞争。
	b.startMu.Lock()
	if !b.started {
		b.startMu.Unlock()
		b.mu.Lock()
		if state, ok := b.follows[sessionID]; ok && state.Stream == stream {
			delete(b.follows, sessionID)
		}
		b.mu.Unlock()
		_ = stream.Close()
		return nil
	}
	b.wg.Add(1)
	b.startMu.Unlock()

	go b.readFollow(baseCtx, sessionID, stream)
	return nil
}

// evictFollows 在超过上限时按最近使用时间淘汰；调用方需持有 b.mu。
func (b *Backend) evictFollows() []EventStream {
	var evicted []EventStream
	for len(b.follows) > followLimit {
		var oldestID string
		var oldest time.Time
		for id, state := range b.follows {
			if oldestID == "" || state.lastUsed.Before(oldest) {
				oldestID, oldest = id, state.lastUsed
			}
		}
		state := b.follows[oldestID]
		delete(b.follows, oldestID)
		if state.Stream != nil {
			evicted = append(evicted, state.Stream)
		}
	}
	return evicted
}

// readFollow 消费一条常驻 follow；游标和缓存随事件推进，断线时重新打开。
func (b *Backend) readFollow(ctx context.Context, sessionID string, stream EventStream) {
	defer b.wg.Done()
	for {
		frame, err := stream.Next(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}

			b.mu.Lock()
			state, ok := b.follows[sessionID]
			current := ok && state.Stream == stream
			if current {
				delete(b.follows, sessionID)
			}
			b.mu.Unlock()
			if !current {
				return
			}

			_ = stream.Close()
			// 协议 end/EOF 是终态：只移除状态，等下一次 ensureFollow 重新取快照。
			if errors.Is(err, io.EOF) {
				return
			}
			if !sleepCtx(ctx, time.Second) {
				return
			}
			if err := b.ensureFollow(sessionID); err != nil {
				return
			}
			// 断线期间错过的 assistant/message 不会重放；让客户端重取消息，
			// 否则在空档里结束的 turn 会一直显示运行中。
			b.publish(*newEvent("session.updated", sessionID, sessionEventData{SessionID: sessionID}))
			return
		}
		b.applyFollowFrame(sessionID, frame)
	}
}

// applyFollowFrame 更新游标与缓存，并广播翻译后的事件。
func (b *Backend) applyFollowFrame(sessionID string, frame json.RawMessage) {
	var record pageRecord
	_ = json.Unmarshal(frame, &record)

	events := b.frameTranslator.Translate(frame)
	if len(events) == 0 {
		return
	}

	if record.Type == "event" {
		b.mu.Lock()
		if state, ok := b.follows[sessionID]; ok && record.Event.Seq > state.Cursor {
			state.Cursor = record.Event.Seq
		}
		b.mu.Unlock()

		switch record.Event.Type {
		case "turn/start", "turn/end":
			b.mu.Lock()
			b.exec[sessionID] = applyExecutionEvent(b.exec[sessionID], record.Event.Type, record.Event.Data)
			b.mu.Unlock()
		case "workspace/changes":
			if point, ok := changePointFromRecord(frame); ok {
				b.mu.Lock()
				b.changes[sessionID] = point
				b.mu.Unlock()
			}
		case "session/title":
			var data struct {
				Title string `json:"title"`
			}
			if json.Unmarshal(record.Event.Data, &data) == nil && data.Title != "" {
				b.mu.Lock()
				b.titles[sessionID] = data.Title
				b.mu.Unlock()
			}
		}
	}
	for _, ev := range events {
		if ev.SessionID == "" {
			ev.SessionID = sessionID
		}
		b.publish(ev)
	}
}

// ReplyPermission 把审批决定作为裸字符串回传；once/always 都映射到 allowed-once。
func (b *Backend) ReplyPermission(ctx context.Context, sessionID, permissionID, decision, _ string) error {
	var outcome string
	switch decision {
	case "once", "always":
		outcome = "allowed-once"
	case "reject", "decline":
		outcome = "rejected"
	default:
		return fmt.Errorf("dsh: unsupported permission decision %q", decision)
	}

	b.mu.Lock()
	pending, ok := b.pendingPermissions[permissionID]
	clientID := b.clientID
	b.mu.Unlock()
	if !ok {
		return fmt.Errorf("dsh: permission %q is not pending", permissionID)
	}
	if clientID == "" {
		return fmt.Errorf("dsh: dsh events client is not ready")
	}

	if err := b.client.PostEventsResult(ctx, clientID, permissionID, outcome); err != nil {
		return err
	}
	b.mu.Lock()
	delete(b.pendingPermissions, permissionID)
	b.mu.Unlock()
	if sessionID == "" {
		sessionID = pending.SessionID
	}
	b.publish(*newEvent("permission.replied", sessionID, repliedData{ID: permissionID, SessionID: sessionID}))
	return nil
}

// ListPermissions 返回全部待审批，按 id 排序保证快照稳定。
func (b *Backend) ListPermissions(context.Context) ([]opencode.PermissionRequest, error) {
	b.mu.Lock()
	permissions := make([]opencode.PermissionRequest, 0, len(b.pendingPermissions))
	for _, pending := range b.pendingPermissions {
		permissions = append(permissions, pending.Request)
	}
	b.mu.Unlock()

	sort.Slice(permissions, func(i, j int) bool {
		return permissions[i].ID < permissions[j].ID
	})
	return permissions, nil
}

// ReplyForm 按原始问题顺序组装 answers，selected 保持数组、custom 只在有值时出现。
func (b *Backend) ReplyForm(ctx context.Context, sessionID, formID, _ string, answer map[string]any) error {
	b.mu.Lock()
	pending, ok := b.pendingForms[formID]
	clientID := b.clientID
	b.mu.Unlock()
	if !ok {
		return fmt.Errorf("dsh: form %q is not pending", formID)
	}
	if len(pending.Questions) == 0 {
		return fmt.Errorf("dsh: form %q has no questions", formID)
	}
	if clientID == "" {
		return fmt.Errorf("dsh: dsh events client is not ready")
	}

	answers := make([]formAnswer, 0, len(pending.Questions))
	for _, item := range pending.Questions {
		entry := formAnswer{ID: item.ID, Selected: selectedValues(answer[item.ID])}
		if custom, ok := answer[item.ID+"__custom"].(string); ok {
			entry.Custom = custom
		}
		answers = append(answers, entry)
	}

	if err := b.client.PostEventsResult(ctx, clientID, formID, formOutcome{Answers: answers}); err != nil {
		return err
	}
	b.mu.Lock()
	delete(b.pendingForms, formID)
	b.mu.Unlock()
	if sessionID == "" {
		sessionID = pending.SessionID
	}
	b.publish(*newEvent("form.replied", sessionID, repliedData{ID: formID, SessionID: sessionID}))
	return nil
}

// selectedValues 把表单答案归一化成字符串数组：字符串、[]any 与标量都接受。
func selectedValues(value any) []string {
	switch typed := value.(type) {
	case nil:
		return []string{}
	case string:
		if typed == "" {
			return []string{}
		}
		return []string{typed}
	case []string:
		return typed
	case []any:
		selected := make([]string, 0, len(typed))
		for _, item := range typed {
			selected = append(selected, fmt.Sprint(item))
		}
		return selected
	default:
		return []string{fmt.Sprint(typed)}
	}
}

// ListForms 返回会话的待办表单，按 id 排序。
func (b *Backend) ListForms(_ context.Context, sessionID string) ([]opencode.FormInfo, error) {
	b.mu.Lock()
	forms := make([]opencode.FormInfo, 0, len(b.pendingForms))
	for _, pending := range b.pendingForms {
		if pending.SessionID == sessionID {
			forms = append(forms, pending.Form)
		}
	}
	b.mu.Unlock()

	sort.Slice(forms, func(i, j int) bool {
		return forms[i].ID < forms[j].ID
	})
	return forms, nil
}

// ListGlobalForms 返回按目录过滤的表单，Directory 由会话 cwd 补齐。
// directory 非空时跳过 cwd 未知或不在该目录下的表单。
func (b *Backend) ListGlobalForms(_ context.Context, directory string) ([]opencode.FormInfo, error) {
	prefix := ""
	if directory != "" {
		prefix = filepath.Clean(directory)
	}

	b.mu.Lock()
	forms := make([]opencode.FormInfo, 0, len(b.pendingForms))
	for _, pending := range b.pendingForms {
		cwd, known := b.cwds[pending.SessionID]
		if prefix != "" && (!known || !underDirectory(cwd, prefix)) {
			continue
		}
		form := pending.Form
		form.Directory = cwd
		forms = append(forms, form)
	}
	b.mu.Unlock()

	sort.Slice(forms, func(i, j int) bool {
		if forms[i].SessionID == forms[j].SessionID {
			return forms[i].ID < forms[j].ID
		}
		return forms[i].SessionID < forms[j].SessionID
	})
	return forms, nil
}

// underDirectory 判断 cwd 是否等于或在 prefix 下；避免 /work 误匹配 /workshop。
func underDirectory(cwd, prefix string) bool {
	cwd = filepath.Clean(cwd)
	return cwd == prefix || strings.HasPrefix(cwd, prefix+string(filepath.Separator))
}

// ListChildSessions 返回某个父会话创建的子会话；标题用缓存覆盖。
func (b *Backend) ListChildSessions(ctx context.Context, parentID string) ([]opencode.Session, error) {
	items, err := b.client.ListSessionItems(ctx)
	if err != nil {
		return nil, err
	}

	b.mu.Lock()
	sessions := make([]opencode.Session, 0)
	for _, item := range items {
		if item.ParentID != parentID {
			continue
		}
		if _, ok := b.archived[item.ID]; ok {
			continue
		}
		session := SessionItemToSession(item)
		if title, ok := b.titles[item.ID]; ok {
			session.Title = title
		}
		if item.Cwd != "" {
			b.cwds[item.ID] = item.Cwd
		}
		b.applySessionState(&session, item)
		session.Engine = engine.DSH
		sessions = append(sessions, session)
	}
	b.mu.Unlock()
	return sessions, nil
}
