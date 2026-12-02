package dsh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/insmtx/lework/backend/internal/agentd/engine"
	"github.com/insmtx/lework/backend/internal/agentd/opencode"
)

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
}

// followState 是常驻 follow 的读游标；Task 12 的流循环会持续更新它。
type followState struct {
	Cursor int
}

// changePoint 指向会话最后一次 workspace/changes 事件。
type changePoint struct {
	Seq  int
	Turn int
}

// Backend 实现 engine.SessionBackend；事件源部分在 Task 12 补齐。
type Backend struct {
	client rpcClient

	mu       sync.Mutex
	titles   map[string]string
	archived map[string]struct{}
	follows  map[string]*followState
	changes  map[string]changePoint
}

// 编译期确认会话操作集合完整；事件源由 Task 12 追加。
var _ engine.SessionBackend = (*Backend)(nil)

// NewBackend 包装一个已连接的 RPC 客户端；Backend 不拥有连接生命周期。
func NewBackend(client rpcClient) *Backend {
	return &Backend{
		client:   client,
		titles:   make(map[string]string),
		archived: make(map[string]struct{}),
		follows:  make(map[string]*followState),
		changes:  make(map[string]changePoint),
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
		if prefix != "" && !strings.HasPrefix(item.Cwd, prefix) {
			continue
		}
		session := SessionItemToSession(item)
		if title, ok := b.titles[item.ID]; ok {
			session.Title = title
		}
		session.Engine = engine.DSH
		sessions = append(sessions, session)
	}
	b.mu.Unlock()

	sort.SliceStable(sessions, func(i, j int) bool {
		return sessions[i].UpdatedAt.After(sessions[j].UpdatedAt)
	})
	return sessions, nil
}

// CreateSession 先补工作区再建会话，并缓存标题。
func (b *Backend) CreateSession(ctx context.Context, directory string) (opencode.Session, error) {
	item, err := b.client.CreateSession(ctx, directory)
	if err != nil {
		return opencode.Session{}, err
	}
	session := SessionItemToSession(item)
	session.Engine = engine.DSH
	if item.Title != "" {
		b.mu.Lock()
		b.titles[item.ID] = item.Title
		b.mu.Unlock()
	}
	return session, nil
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
func (b *Backend) Prompt(ctx context.Context, sessionID, text string) (string, error) {
	if err := b.client.Prompt(ctx, sessionID, text); err != nil {
		return "", err
	}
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
	Cursor  int               `json:"cursor"`
	Records []json.RawMessage `json:"records"`
	HasMore bool              `json:"hasMore"`
}

// followOpenArgs 是 session/follow 的打开参数；assistantStream 可省略。
type followOpenArgs struct {
	Request followOpenRequest `json:"request"`
}

type followOpenRequest struct {
	Address sessionAddress `json:"address"`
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

// ReplyPermission 暂无审批状态；审批回复在 Task 12 与常驻流一起接入。
func (b *Backend) ReplyPermission(context.Context, string, string, string, string) error {
	return nil
}

// ListPermissions 暂无审批状态。
func (b *Backend) ListPermissions(context.Context) ([]opencode.PermissionRequest, error) {
	return []opencode.PermissionRequest{}, nil
}
