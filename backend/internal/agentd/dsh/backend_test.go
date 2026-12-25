package dsh

import (
	"context"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/engine"
	"github.com/insmtx/lework/backend/internal/agentd/opencode"
	"github.com/insmtx/lework/backend/pkg/messaging"
)

// fakeClient 实现完整的 rpcClient；未用到的终端方法留空桩。
type fakeClient struct {
	// mu 保护 streams/calls：重连后多个 runGlobal 会并发 OpenStream。
	mu    sync.Mutex
	items []SessionListItem
	calls []string

	createItem SessionListItem
	summary    ChangesSummary
	summaryErr error
	diffs      []ChangesDiff
	catalog    ModelCatalog

	pageRaw json.RawMessage
	pageErr error

	stream    EventStream
	streamErr error
	// streams 按 endpoint 分派脚本化流；没有条目时回退到 stream。
	streams map[string][]EventStream

	// PostEventsResult 的回执与最后一次调用参数。
	postErr      error
	lastClientID string
	lastEventID  string
	lastOutcome  any
	lastAnswers  []formAnswer

	lastMethod string
	lastArgKey string
	lastArgs   any

	// 终端桩：terminalID 是 create 的返回 id，terminalStream 脚本化 follow 帧；
	// 其余字段记录最后一次调用，便于断言附件 id 与参数被正确转发。
	terminalID         string
	terminalCols       int
	terminalRows       int
	terminalStream     EventStream
	followedAttachment string
	lastStreamEndpoint string
	lastStreamArgs     any
	writtenAttachment  string
	writtenData        string
	resizedAttachment  string
	resizedCols        int
	resizedRows        int
	closedTerminal     string
}

func (f *fakeClient) ListSessionItems(context.Context) ([]SessionListItem, error) {
	return f.items, nil
}

func (f *fakeClient) CreateSession(_ context.Context, cwd string) (SessionListItem, error) {
	f.calls = append(f.calls, "create:"+cwd)
	return f.createItem, nil
}

func (f *fakeClient) RenameSession(_ context.Context, sessionID, title string) error {
	f.calls = append(f.calls, "rename:"+sessionID+":"+title)
	return nil
}

func (f *fakeClient) ArchiveSession(_ context.Context, sessionID string) error {
	f.calls = append(f.calls, "archive:"+sessionID)
	return nil
}

func (f *fakeClient) Prompt(_ context.Context, sessionID, _ string) error {
	f.calls = append(f.calls, "prompt:"+sessionID)
	return nil
}

func (f *fakeClient) CancelSession(_ context.Context, sessionID string) error {
	f.calls = append(f.calls, "cancel:"+sessionID)
	return nil
}

func (f *fakeClient) ChangesSummary(_ context.Context, _ string, seq int) (ChangesSummary, error) {
	f.calls = append(f.calls, "summary")
	f.lastArgs = seq
	return f.summary, f.summaryErr
}

func (f *fakeClient) ChangesDiff(_ context.Context, _ string, _, index int) (ChangesDiff, error) {
	f.calls = append(f.calls, "diff")
	f.lastArgs = index
	if index < len(f.diffs) {
		return f.diffs[index], nil
	}
	return ChangesDiff{}, ErrNoChanges
}

func (f *fakeClient) CreateTerminal(_ context.Context, sessionID string, cols, rows int) (TerminalInfo, error) {
	f.calls = append(f.calls, "createTerminal:"+sessionID)
	f.terminalCols, f.terminalRows = cols, rows
	return TerminalInfo{ID: f.terminalID}, nil
}

func (f *fakeClient) WriteTerminal(_ context.Context, _, terminalID, attachmentID string, data []byte) error {
	f.calls = append(f.calls, "writeTerminal:"+terminalID)
	f.writtenAttachment = attachmentID
	f.writtenData = string(data)
	return nil
}

func (f *fakeClient) ResizeTerminal(_ context.Context, _, terminalID, attachmentID string, cols, rows int) error {
	f.calls = append(f.calls, "resizeTerminal:"+terminalID)
	f.resizedAttachment = attachmentID
	f.resizedCols, f.resizedRows = cols, rows
	return nil
}

func (f *fakeClient) CloseTerminal(_ context.Context, _, terminalID string) error {
	f.calls = append(f.calls, "closeTerminal:"+terminalID)
	f.closedTerminal = terminalID
	return nil
}

func (f *fakeClient) FollowTerminal(_ context.Context, _, terminalID, attachmentID string) (EventStream, error) {
	f.calls = append(f.calls, "followTerminal:"+terminalID)
	f.followedAttachment = attachmentID
	if f.terminalStream != nil {
		return f.terminalStream, nil
	}
	return f.stream, f.streamErr
}

func (f *fakeClient) OpenStream(_ context.Context, endpoint string, args any) (EventStream, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "stream:"+endpoint)
	f.lastStreamEndpoint = endpoint
	f.lastStreamArgs = args
	if queued := f.streams[endpoint]; len(queued) > 0 {
		f.streams[endpoint] = queued[1:]
		return queued[0], nil
	}
	return f.stream, f.streamErr
}

func (f *fakeClient) PostEventsResult(_ context.Context, clientID, eventID string, outcome any) error {
	f.lastClientID = clientID
	f.lastEventID = eventID
	f.lastOutcome = outcome
	if forms, ok := outcome.(formOutcome); ok {
		f.lastAnswers = forms.Answers
	}
	return f.postErr
}

func (f *fakeClient) CallKey(_ context.Context, method, argKey string, args any) (json.RawMessage, error) {
	f.lastMethod = method
	f.lastArgKey = argKey
	f.lastArgs = args
	return f.pageRaw, f.pageErr
}

func (f *fakeClient) ModelCatalog(context.Context) (ModelCatalog, error) {
	return f.catalog, nil
}

func (f *fakeClient) SelectModel(_ context.Context, sessionID, provider, model string) error {
	f.calls = append(f.calls, "selectModel:"+sessionID+":"+provider+":"+model)
	return nil
}

// fakeStream 按顺序吐出注入的帧，记录是否被关闭。
type fakeStream struct {
	mu     sync.Mutex
	frames []json.RawMessage
	index  int
	closed bool
	// err 是帧耗尽后的返回值，默认 io.EOF；全局流用它模拟断线。
	err error
	// block 非空时，帧耗尽后阻塞到它关闭或 ctx 结束；用于保持流存活。
	block chan struct{}
}

func (s *fakeStream) Next(ctx context.Context) (json.RawMessage, error) {
	if s.index >= len(s.frames) {
		if s.err != nil {
			return nil, s.err
		}
		if s.block != nil {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-s.block:
				return nil, io.EOF
			}
		}
		return nil, io.EOF
	}
	frame := s.frames[s.index]
	s.index++
	return frame, nil
}

func (s *fakeStream) Close() error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	return nil
}

// isClosed 读关闭标记；后台读取循环可能并发关闭，必须走锁。
func (s *fakeStream) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func TestListSessionsFiltersChildrenAndArchived(t *testing.T) {
	now := time.Now()
	f := &fakeClient{items: []SessionListItem{
		{ID: "session-1", Cwd: "/work", Title: "one", UpdatedAt: now},
		{ID: "session-2", Cwd: "/work", ParentID: "session-1", UpdatedAt: now},
		{ID: "session-3", Cwd: "/work", UpdatedAt: now},
	}}
	b := NewBackend(f)
	b.markArchived("session-3")
	got, err := b.ListSessions(context.Background(), "/work")
	if err != nil || len(got) != 1 || got[0].ID != "session-1" {
		t.Fatalf("got = %+v, err = %v", got, err)
	}
}

func TestListSessionsReportsExecutionState(t *testing.T) {
	f := &fakeClient{items: []SessionListItem{
		{ID: "running", Cwd: "/work", Running: true},
		{ID: "idle", Cwd: "/work"},
	}}
	b := NewBackend(f)
	b.exec["idle"] = executionState{Outcome: "succeeded"}

	got, err := b.ListSessions(context.Background(), "/work")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got = %+v", got)
	}
	byID := make(map[string]opencode.Session, len(got))
	for _, session := range got {
		byID[session.ID] = session
	}
	running := byID["running"]
	if !running.StateKnown || !running.Running {
		t.Fatalf("running = %+v", running)
	}
	idle := byID["idle"]
	if !idle.StateKnown || idle.Running || idle.Outcome != "succeeded" {
		t.Fatalf("idle = %+v", idle)
	}
}

func TestFollowTracksExecutionState(t *testing.T) {
	follow := &fakeStream{
		frames: []json.RawMessage{
			json.RawMessage(`{"header":{"cwd":"/work"},"cursor":2,"records":[` +
				`{"type":"event","event":{"type":"turn/start","seq":1,"data":{"turn":1}}},` +
				`{"type":"event","event":{"type":"turn/end","seq":2,"data":{"turn":1,"reason":{"kind":"completed"}}}}` +
				`],"hasMore":false}`),
			json.RawMessage(`{"type":"event","event":{"type":"turn/start","seq":3,"data":{"turn":2}}}`),
		},
		block: make(chan struct{}),
	}
	f := globalClient(readyStream("client-1"))
	f.items = []SessionListItem{{ID: "session-1", Cwd: "/work"}}
	f.streams["session/follow"] = []EventStream{follow}
	b := NewBackend(f)
	if err := b.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()

	if err := b.ensureFollow("session-1"); err != nil {
		t.Fatal(err)
	}
	// 快照里的 turn/end 立即给出最后一次执行结果，不必等 live 事件。
	list, err := b.ListSessions(context.Background(), "")
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, err = %v", list, err)
	}
	if !list[0].StateKnown || list[0].Outcome != "succeeded" {
		t.Fatalf("after snapshot = %+v", list[0])
	}

	// turn/start 必须清掉上一轮 outcome，避免崩溃后仍被误判为成功。
	waitFor(t, 2*time.Second, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		state := b.exec["session-1"]
		return state.Running && state.Outcome == ""
	})
	list, _ = b.ListSessions(context.Background(), "")
	if list[0].Outcome != "" || !list[0].Running {
		t.Fatalf("after turn/start = %+v", list[0])
	}
}

func TestFollowRecordsTurnEndFailure(t *testing.T) {
	follow := &fakeStream{
		frames: []json.RawMessage{
			json.RawMessage(`{"header":{"cwd":"/work"},"cursor":1,"records":[],"hasMore":false}`),
			json.RawMessage(`{"type":"event","event":{"type":"turn/end","seq":2,"data":{"turn":1,"reason":{"kind":"error"}}}}`),
		},
		block: make(chan struct{}),
	}
	f := globalClient(readyStream("client-1"))
	f.items = []SessionListItem{{ID: "session-1", Cwd: "/work"}}
	f.streams["session/follow"] = []EventStream{follow}
	b := NewBackend(f)
	if err := b.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()

	if err := b.ensureFollow("session-1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 2*time.Second, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		state := b.exec["session-1"]
		return !state.Running && state.Outcome == "failed"
	})
	list, err := b.ListSessions(context.Background(), "")
	if err != nil || len(list) != 1 || list[0].Outcome != "failed" {
		t.Fatalf("list = %+v, err = %v", list, err)
	}
}

func TestStatusEmitUpdatesExecutionState(t *testing.T) {
	b := NewBackend(&fakeClient{})
	b.handleEventFrame(json.RawMessage(`{"type":"emit","event":"api-session/status","args":["session-1",true]}`))
	b.mu.Lock()
	state := b.exec["session-1"]
	b.mu.Unlock()
	if !state.Running || state.Outcome != "" {
		t.Fatalf("running state = %+v", state)
	}

	b.exec["session-1"] = executionState{Running: true, Outcome: "succeeded"}
	b.handleEventFrame(json.RawMessage(`{"type":"emit","event":"api-session/status","args":["session-1",false]}`))
	b.mu.Lock()
	state = b.exec["session-1"]
	b.mu.Unlock()
	if state.Running || state.Outcome != "succeeded" {
		t.Fatalf("idle state = %+v", state)
	}
}

func TestDeleteSessionArchivesAndHides(t *testing.T) {
	f := &fakeClient{items: []SessionListItem{{ID: "session-1", Cwd: "/work"}}}
	b := NewBackend(f)
	if err := b.DeleteSession(context.Background(), "session-1"); err != nil {
		t.Fatal(err)
	}
	got, _ := b.ListSessions(context.Background(), "")
	if len(got) != 0 {
		t.Fatalf("archived session still listed: %+v", got)
	}
	if len(f.calls) != 1 || f.calls[0] != "archive:session-1" {
		t.Fatalf("calls = %v", f.calls)
	}
}

func TestListSessionsSetsEngineSortsAndFiltersDirectory(t *testing.T) {
	now := time.Now()
	f := &fakeClient{items: []SessionListItem{
		{ID: "old", Cwd: "/work/sub", UpdatedAt: now.Add(-time.Hour)},
		{ID: "new", Cwd: "/work", UpdatedAt: now},
		{ID: "sibling", Cwd: "/workshop", UpdatedAt: now},
		{ID: "suffix", Cwd: "/work-old", UpdatedAt: now},
		{ID: "elsewhere", Cwd: "/other", UpdatedAt: now.Add(time.Hour)},
	}}
	b := NewBackend(f)
	got, err := b.ListSessions(context.Background(), "/work")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "new" || got[1].ID != "old" {
		t.Fatalf("got = %+v", got)
	}
	for _, session := range got {
		if session.Engine != engine.DSH {
			t.Fatalf("session %s engine = %q", session.ID, session.Engine)
		}
	}
}

func TestCreateSessionSetsEngineAndCachesTitle(t *testing.T) {
	f := &fakeClient{createItem: SessionListItem{ID: "session-1", Cwd: "/work", Title: "新会话"}}
	b := NewBackend(f)
	got, err := b.CreateSession(context.Background(), "/work")
	if err != nil {
		t.Fatal(err)
	}
	if got.Engine != engine.DSH || got.Title != "新会话" {
		t.Fatalf("got = %+v", got)
	}

	// 列表项标题过时，缓存应覆盖它。
	f.items = []SessionListItem{{ID: "session-1", Cwd: "/work", Title: ""}}
	list, _ := b.ListSessions(context.Background(), "")
	if len(list) != 1 || list[0].Title != "新会话" {
		t.Fatalf("list = %+v", list)
	}
}

func TestRenameSessionUpdatesCachedTitle(t *testing.T) {
	f := &fakeClient{items: []SessionListItem{{ID: "session-1", Cwd: "/work", Title: "旧标题"}}}
	b := NewBackend(f)
	if err := b.RenameSession(context.Background(), "session-1", "新标题"); err != nil {
		t.Fatal(err)
	}
	list, _ := b.ListSessions(context.Background(), "")
	if len(list) != 1 || list[0].Title != "新标题" {
		t.Fatalf("list = %+v", list)
	}
}

func TestMessagesPagesThroughSessionPage(t *testing.T) {
	records := []json.RawMessage{
		json.RawMessage(`{"type":"event","event":{"type":"user/message","seq":8,"data":{"id":"m8","content":[{"type":"text","text":"hi"}]}}}`),
		json.RawMessage(`{"type":"event","event":{"type":"assistant/message","seq":10,"data":{"message":{"id":"m10","content":[{"type":"text","text":"hello"}]}}}}`),
	}
	page, err := json.Marshal(sessionPageResponse{Records: records, HasMore: true})
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeClient{pageRaw: page}
	b := NewBackend(f)
	b.follows["session-1"] = &followState{Cursor: 10}

	got, err := b.Messages(context.Background(), "session-1", 20, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Messages) != 2 || got.Messages[0].Role != "user" || got.Messages[1].Role != "assistant" {
		t.Fatalf("messages = %+v", got.Messages)
	}
	if got.Next != "8" {
		t.Fatalf("next = %q, want oldest seq 8", got.Next)
	}
	if f.lastMethod != "session/page" || f.lastArgKey != "request" {
		t.Fatalf("method = %q argKey = %q", f.lastMethod, f.lastArgKey)
	}
	args, ok := f.lastArgs.(sessionPageRequest)
	if !ok {
		t.Fatalf("args type = %T", f.lastArgs)
	}
	if args.ThroughSeq != 10 || args.BeforeSeq != nil {
		t.Fatalf("args = %+v", args)
	}
}

func TestMessagesNextSkipsNonEventRecord(t *testing.T) {
	records := []json.RawMessage{
		json.RawMessage(`{"type":"other","event":{"type":"step/start","seq":4}}`),
		json.RawMessage(`{"type":"event","event":{"type":"user/message","seq":5,"data":{"id":"m5","content":[{"type":"text","text":"hi"}]}}}`),
	}
	page, err := json.Marshal(sessionPageResponse{Records: records, HasMore: true})
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeClient{pageRaw: page}
	b := NewBackend(f)
	b.follows["session-1"] = &followState{Cursor: 10}

	got, err := b.Messages(context.Background(), "session-1", 20, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Messages) != 1 || got.Messages[0].Text != "hi" {
		t.Fatalf("messages = %+v", got.Messages)
	}
	if got.Next != "5" {
		t.Fatalf("next = %q, want oldest event seq 5", got.Next)
	}
}

func TestMessagesCursorBecomesBeforeSeq(t *testing.T) {
	f := &fakeClient{pageRaw: json.RawMessage(`{"records":[],"hasMore":false}`)}
	b := NewBackend(f)
	b.follows["session-1"] = &followState{Cursor: 10}
	if _, err := b.Messages(context.Background(), "session-1", 20, "8"); err != nil {
		t.Fatal(err)
	}
	args, ok := f.lastArgs.(sessionPageRequest)
	if !ok || args.BeforeSeq == nil || *args.BeforeSeq != 8 {
		t.Fatalf("args = %+v", f.lastArgs)
	}
}

func TestSessionDiffBuildsFileDiffs(t *testing.T) {
	f := &fakeClient{
		summary: ChangesSummary{
			Turn:  2,
			Files: []ChangesFile{{Path: "main.go", Display: "main.go", Added: 3, Deleted: 1}},
		},
		diffs: []ChangesDiff{{
			Kind: "text",
			Hunks: []DiffHunk{{
				OldStart: 1,
				OldLines: 1,
				NewStart: 1,
				NewLines: 3,
				Lines:    []string{"+a", "+b", "-c"},
			}},
		}},
	}
	b := NewBackend(f)
	b.changes["session-1"] = changePoint{Seq: 7, Turn: 2}

	got, err := b.SessionDiff(context.Background(), "session-1", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("diffs = %+v", got)
	}
	diff := got[0]
	if diff.File != "main.go" || diff.Additions != 3 || diff.Deletions != 1 {
		t.Fatalf("diff = %+v", diff)
	}
	if !strings.Contains(diff.Patch, "--- a/") || !strings.Contains(diff.Patch, "@@") {
		t.Fatalf("patch = %q", diff.Patch)
	}
}

func TestSessionDiffNoChangesReturnsEmpty(t *testing.T) {
	f := &fakeClient{summaryErr: ErrNoChanges}
	b := NewBackend(f)
	b.changes["session-1"] = changePoint{Seq: 7, Turn: 2}

	got, err := b.SessionDiff(context.Background(), "session-1", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("diffs = %+v", got)
	}
}

func TestInterruptAndPrompt(t *testing.T) {
	f := &fakeClient{}
	b := NewBackend(f)

	result, err := b.Interrupt(context.Background(), "session-1", false)
	if err != nil || !result.Interrupted {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	receipt, err := b.Prompt(context.Background(), "session-1", "hi", nil)
	if err != nil || receipt != "" {
		t.Fatalf("receipt = %q, err = %v", receipt, err)
	}
	if len(f.calls) != 2 || f.calls[0] != "cancel:session-1" || f.calls[1] != "prompt:session-1" {
		t.Fatalf("calls = %v", f.calls)
	}
}

func TestOpenSnapshotReadsFirstFrameAndCloses(t *testing.T) {
	stream := &fakeStream{frames: []json.RawMessage{
		json.RawMessage(`{"cursor":10,"records":[{"type":"event"}],"hasMore":false}`),
	}}
	f := &fakeClient{stream: stream}
	b := NewBackend(f)

	snapshot, err := b.openSnapshot(context.Background(), "session-1")
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Cursor != 10 || len(snapshot.Records) != 1 {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if !stream.isClosed() {
		t.Fatal("stream was not closed")
	}
	if len(f.calls) != 1 || f.calls[0] != "stream:session/follow" {
		t.Fatalf("calls = %v", f.calls)
	}
}

func TestOpenSnapshotRejectsNonSnapshotAndCloses(t *testing.T) {
	stream := &fakeStream{frames: []json.RawMessage{
		json.RawMessage(`{"type":"event","event":{"seq":1}}`),
	}}
	f := &fakeClient{stream: stream}
	b := NewBackend(f)

	if _, err := b.openSnapshot(context.Background(), "session-1"); err == nil {
		t.Fatal("want error for non-snapshot frame")
	}
	if !stream.isClosed() {
		t.Fatal("stream was not closed")
	}
}

// readyStream 是 $events 的首帧脚本；clientId 由 Start 保存。
func readyStream(clientID string) *fakeStream {
	return &fakeStream{frames: []json.RawMessage{
		json.RawMessage(`{"type":"ready","clientId":"` + clientID + `"}`),
	}}
}

// emptyArchivedStream 是 workspace/follow 的空 baseline。
func emptyArchivedStream() *fakeStream {
	return &fakeStream{frames: []json.RawMessage{
		json.RawMessage(`{"type":"baseline","value":{"items":[],"archivedSessionIds":[],"pinnedSessionIds":[]}}`),
	}}
}

// emptyTitlesStream 是 session/control 的空 baseline。
func emptyTitlesStream() *fakeStream {
	return &fakeStream{frames: []json.RawMessage{
		json.RawMessage(`{"type":"baseline","value":{"projections":{}}}`),
	}}
}

// globalClient 备好三条全局流，调用方可按 endpoint 替换。
func globalClient(events EventStream) *fakeClient {
	return &fakeClient{streams: map[string][]EventStream{
		"$events":          {events},
		"workspace/follow": {emptyArchivedStream()},
		"session/control":  {emptyTitlesStream()},
	}}
}

func TestStartReadsBaselines(t *testing.T) {
	f := globalClient(readyStream("client-9"))
	f.streams["workspace/follow"] = []EventStream{&fakeStream{frames: []json.RawMessage{
		json.RawMessage(`{"type":"baseline","value":{"items":[],"archivedSessionIds":["session-old"],"pinnedSessionIds":[]}}`),
	}}}
	f.streams["session/control"] = []EventStream{&fakeStream{frames: []json.RawMessage{
		json.RawMessage(`{"type":"baseline","value":{"projections":{"session-1":{"asOfSeq":3,"values":{"title":"标题"}}}}}`),
	}}}

	b := NewBackend(f)
	if err := b.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()

	if b.clientID != "client-9" {
		t.Fatalf("clientID = %q", b.clientID)
	}
	b.mu.Lock()
	_, archived := b.archived["session-old"]
	title := b.titles["session-1"]
	b.mu.Unlock()
	if !archived {
		t.Fatal("archived baseline not applied")
	}
	if title != "标题" {
		t.Fatalf("title = %q", title)
	}
}

func TestSubscribeEventsPublishesEmit(t *testing.T) {
	events := &fakeStream{frames: []json.RawMessage{
		json.RawMessage(`{"type":"ready","clientId":"client-1"}`),
		json.RawMessage(`{"type":"emit","event":"api-session/status","args":["session-1"]}`),
	}}
	b := NewBackend(globalClient(events))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := b.SubscribeEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()

	select {
	case ev := <-ch:
		if ev.Type != "session.updated" || ev.SessionID != "session-1" {
			t.Fatalf("event = %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no event published")
	}
}

func TestReplyPermissionMapsAlwaysToAllowedOnce(t *testing.T) {
	f := &fakeClient{}
	b := NewBackend(f)
	b.clientID = "client-1"
	b.pendingPermissions["e1"] = pendingPermission{SessionID: "session-1", Request: opencode.PermissionRequest{ID: "e1"}}
	if err := b.ReplyPermission(context.Background(), "session-1", "e1", "always", ""); err != nil {
		t.Fatal(err)
	}
	if got := f.lastOutcome; got != "allowed-once" {
		t.Fatalf("outcome = %q", got)
	}
}

func TestReplyPermissionMapsDecisionsAndClearsCache(t *testing.T) {
	for _, tc := range []struct{ decision, want string }{
		{"once", "allowed-once"},
		{"always", "allowed-once"},
		{"reject", "rejected"},
		{"decline", "rejected"},
	} {
		t.Run(tc.decision, func(t *testing.T) {
			f := &fakeClient{}
			b := NewBackend(f)
			b.clientID = "client-1"
			b.pendingPermissions["e1"] = pendingPermission{SessionID: "session-1", Request: opencode.PermissionRequest{ID: "e1"}}

			if err := b.ReplyPermission(context.Background(), "session-1", "e1", tc.decision, ""); err != nil {
				t.Fatal(err)
			}
			if f.lastOutcome != tc.want {
				t.Fatalf("outcome = %v, want %q", f.lastOutcome, tc.want)
			}
			if f.lastClientID != "client-1" || f.lastEventID != "e1" {
				t.Fatalf("posted client = %q event = %q", f.lastClientID, f.lastEventID)
			}
			if _, ok := b.pendingPermissions["e1"]; ok {
				t.Fatal("permission cache not cleared")
			}
		})
	}
}

func TestReplyPermissionRejectsUnknownAndNotReady(t *testing.T) {
	b := NewBackend(&fakeClient{})
	b.clientID = "client-1"
	if err := b.ReplyPermission(context.Background(), "session-1", "missing", "once", ""); err == nil {
		t.Fatal("want error for unknown permission")
	}

	b = NewBackend(&fakeClient{})
	b.pendingPermissions["e1"] = pendingPermission{SessionID: "session-1", Request: opencode.PermissionRequest{ID: "e1"}}
	if err := b.ReplyPermission(context.Background(), "session-1", "e1", "once", ""); err == nil {
		t.Fatal("want error before $events is ready")
	}

	b = NewBackend(&fakeClient{})
	b.clientID = "client-1"
	b.pendingPermissions["e1"] = pendingPermission{SessionID: "session-1", Request: opencode.PermissionRequest{ID: "e1"}}
	if err := b.ReplyPermission(context.Background(), "session-1", "e1", "maybe", ""); err == nil {
		t.Fatal("want error for unsupported decision")
	}
}

func TestReplyFormBuildsAnswers(t *testing.T) {
	f := &fakeClient{}
	b := NewBackend(f)
	b.clientID = "client-1"
	b.pendingForms["e2"] = pendingForm{
		SessionID: "session-1",
		Questions: []question{{ID: "q1"}, {ID: "q2"}},
		Form:      opencode.FormInfo{ID: "e2", SessionID: "session-1"},
	}
	err := b.ReplyForm(context.Background(), "session-1", "e2", "/work", map[string]any{
		"q1": "A", "q2__custom": "free",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.lastAnswers) != 2 || f.lastAnswers[0].ID != "q1" || f.lastAnswers[1].Custom != "free" {
		t.Fatalf("answers = %+v", f.lastAnswers)
	}
	if f.lastClientID != "client-1" || f.lastEventID != "e2" {
		t.Fatalf("posted client = %q event = %q", f.lastClientID, f.lastEventID)
	}
	if _, ok := b.pendingForms["e2"]; ok {
		t.Fatal("form cache not cleared")
	}
}

func TestReplyFormMultiSelectAndCustom(t *testing.T) {
	f := &fakeClient{}
	b := NewBackend(f)
	b.clientID = "client-1"
	b.pendingForms["e3"] = pendingForm{
		SessionID: "session-1",
		Questions: []question{{ID: "q1"}, {ID: "q2"}},
		Form:      opencode.FormInfo{ID: "e3", SessionID: "session-1"},
	}
	err := b.ReplyForm(context.Background(), "session-1", "e3", "/work", map[string]any{
		"q2": []any{"A", "B"}, "q2__custom": "额外",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.lastAnswers) != 2 {
		t.Fatalf("answers = %+v", f.lastAnswers)
	}
	second := f.lastAnswers[1]
	if len(second.Selected) != 2 || second.Selected[0] != "A" || second.Selected[1] != "B" || second.Custom != "额外" {
		t.Fatalf("second answer = %+v", second)
	}
}

func TestReplyFormRejectsUnknown(t *testing.T) {
	b := NewBackend(&fakeClient{})
	b.clientID = "client-1"
	if err := b.ReplyForm(context.Background(), "session-1", "missing", "/work", nil); err == nil {
		t.Fatal("want error for unknown form")
	}
}

func TestListChildSessionsFiltersParent(t *testing.T) {
	f := &fakeClient{items: []SessionListItem{
		{ID: "child", ParentID: "parent-1", Cwd: "/work", Running: true},
		{ID: "other", ParentID: "parent-2", Cwd: "/work"},
	}}
	b := NewBackend(f)
	b.titles["child"] = "子会话"
	b.exec["child"] = executionState{Outcome: "interrupted"}

	got, err := b.ListChildSessions(context.Background(), "parent-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "child" || got[0].Engine != engine.DSH || got[0].Title != "子会话" {
		t.Fatalf("got = %+v", got)
	}
	if !got[0].StateKnown || !got[0].Running || got[0].Outcome != "" {
		t.Fatalf("state = %+v", got[0])
	}
}

func TestListGlobalFormsFillsDirectoryAndFilters(t *testing.T) {
	b := NewBackend(&fakeClient{})
	b.cwds["session-1"] = "/work"
	b.cwds["session-2"] = "/other"
	b.pendingForms["f1"] = pendingForm{SessionID: "session-1", Form: opencode.FormInfo{ID: "f1", SessionID: "session-1"}}
	b.pendingForms["f2"] = pendingForm{SessionID: "session-2", Form: opencode.FormInfo{ID: "f2", SessionID: "session-2"}}
	b.pendingForms["f3"] = pendingForm{SessionID: "session-3", Form: opencode.FormInfo{ID: "f3", SessionID: "session-3"}}

	got, err := b.ListGlobalForms(context.Background(), "/work")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "f1" || got[0].Directory != "/work" {
		t.Fatalf("got = %+v", got)
	}

	all, err := b.ListGlobalForms(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("all = %+v", all)
	}
}

func TestEnsureFollowReadsSnapshotAndCaches(t *testing.T) {
	follow := &fakeStream{
		frames: []json.RawMessage{
			json.RawMessage(`{"header":{"cwd":"/work"},"cursor":12,"records":[{"type":"event","event":{"type":"workspace/changes","seq":9,"data":{"turn":2}}}],"hasMore":false,"projections":{"values":{"title":"快照标题"}}}`),
		},
		block: make(chan struct{}),
	}
	f := globalClient(readyStream("client-1"))
	f.streams["session/follow"] = []EventStream{follow}
	b := NewBackend(f)
	if err := b.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()

	if err := b.ensureFollow("session-1"); err != nil {
		t.Fatal(err)
	}

	b.mu.Lock()
	state := b.follows["session-1"]
	cwd := b.cwds["session-1"]
	title := b.titles["session-1"]
	point, changed := b.changes["session-1"]
	b.mu.Unlock()

	if state == nil || state.Cursor != 12 || state.Stream != EventStream(follow) {
		t.Fatalf("follow = %+v", state)
	}
	open, ok := f.lastStreamArgs.(followOpenArgs)
	if !ok || !open.Request.AssistantStream {
		t.Fatalf("follow args = %#v, want assistantStream=true", f.lastStreamArgs)
	}
	if cwd != "/work" {
		t.Fatalf("cwd = %q", cwd)
	}
	if title != "快照标题" {
		t.Fatalf("title = %q", title)
	}
	if !changed || point != (changePoint{Seq: 9, Turn: 2}) {
		t.Fatalf("change = %+v changed = %v", point, changed)
	}
}

func TestEvictFollowsDropsLeastRecentlyUsed(t *testing.T) {
	f := globalClient(readyStream("client-1"))
	f.streams["session/follow"] = []EventStream{&fakeStream{
		frames: []json.RawMessage{
			json.RawMessage(`{"header":{"cwd":"/work"},"cursor":1,"records":[],"hasMore":false}`),
		},
		block: make(chan struct{}),
	}}
	b := NewBackend(f)
	b.retryDelay = 5 * time.Millisecond
	if err := b.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()

	now := time.Now()
	streams := make([]*fakeStream, followLimit)
	for i := 0; i < followLimit; i++ {
		streams[i] = &fakeStream{block: make(chan struct{})}
		b.follows[strconv.Itoa(i)] = &followState{
			Stream:   streams[i],
			lastUsed: now.Add(time.Duration(i) * time.Millisecond),
		}
	}

	if err := b.ensureFollow("session-new"); err != nil {
		t.Fatal(err)
	}

	b.mu.Lock()
	_, kept := b.follows["session-new"]
	_, oldestKept := b.follows["0"]
	b.mu.Unlock()
	if !kept || oldestKept {
		t.Fatalf("follows = %d kept = %v oldestKept = %v", len(b.follows), kept, oldestKept)
	}
	if !streams[0].isClosed() {
		t.Fatal("evicted stream was not closed")
	}
}

// waitFor 轮询直到 check 为真；用于等待后台 goroutine 落状态。
func waitFor(t *testing.T, timeout time.Duration, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}

func TestCacheEventStoresPermissionAndForm(t *testing.T) {
	t.Run("permission", func(t *testing.T) {
		f := &fakeClient{}
		b := NewBackend(f)
		b.clientID = "client-1"
		frame := json.RawMessage(`{"type":"waterfall","event":"approval/request","eventId":"e1","agentId":"session-1","request":{"toolName":"bash","reason":"run"}}`)
		ev := EventFromFrame(frame)
		if ev == nil {
			t.Fatal("EventFromFrame returned nil")
		}
		b.cacheEvent(*ev, frame)

		permissions, err := b.ListPermissions(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(permissions) != 1 || permissions[0].ID != "e1" || permissions[0].SessionID != "session-1" {
			t.Fatalf("permissions = %+v", permissions)
		}
		if err := b.ReplyPermission(context.Background(), "session-1", "e1", "once", ""); err != nil {
			t.Fatal(err)
		}
		if f.lastOutcome != "allowed-once" || f.lastEventID != "e1" {
			t.Fatalf("outcome = %v event = %q", f.lastOutcome, f.lastEventID)
		}
	})

	t.Run("form", func(t *testing.T) {
		f := &fakeClient{}
		b := NewBackend(f)
		b.clientID = "client-1"
		b.cwds["session-1"] = "/work"
		frame := json.RawMessage(`{"type":"waterfall","event":"user-questions/request","eventId":"e2","agentId":"session-1","request":{"questions":[{"id":"q1","question":"选一个","options":[{"label":"A"}]},{"id":"q2","question":"补充"}]}}`)
		ev := EventFromFrame(frame)
		if ev == nil {
			t.Fatal("EventFromFrame returned nil")
		}
		b.cacheEvent(*ev, frame)

		forms, err := b.ListForms(context.Background(), "session-1")
		if err != nil {
			t.Fatal(err)
		}
		if len(forms) != 1 || forms[0].ID != "e2" {
			t.Fatalf("forms = %+v", forms)
		}
		globals, err := b.ListGlobalForms(context.Background(), "/work")
		if err != nil {
			t.Fatal(err)
		}
		if len(globals) != 1 || globals[0].Directory != "/work" {
			t.Fatalf("globals = %+v", globals)
		}

		if err := b.ReplyForm(context.Background(), "session-1", "e2", "/work", map[string]any{
			"q1": "A", "q2__custom": "free",
		}); err != nil {
			t.Fatal(err)
		}
		if len(f.lastAnswers) != 2 || f.lastAnswers[0].ID != "q1" || f.lastAnswers[1].ID != "q2" || f.lastAnswers[1].Custom != "free" {
			t.Fatalf("answers = %+v", f.lastAnswers)
		}
	})
}

func TestReadFollowFillsSessionIDAndUpdatesState(t *testing.T) {
	follow := &fakeStream{
		frames: []json.RawMessage{
			json.RawMessage(`{"header":{"cwd":"/work"},"cursor":5,"records":[{"type":"event","event":{"type":"workspace/changes","seq":4,"data":{"turn":1}}}],"hasMore":false}`),
			json.RawMessage(`{"type":"event","event":{"type":"assistant/message","seq":7,"data":{"turn":1,"step":0,"message":{"id":"m7","content":[{"type":"text","text":"hi"}]}}}}`),
			json.RawMessage(`{"type":"event","event":{"type":"workspace/changes","seq":9,"data":{"turn":2}}}`),
			json.RawMessage(`{"type":"event","event":{"type":"session/title","seq":10,"data":{"title":"新标题"}}}`),
		},
		block: make(chan struct{}),
	}
	f := globalClient(readyStream("client-1"))
	f.streams["session/follow"] = []EventStream{follow}
	b := NewBackend(f)
	if err := b.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := b.SubscribeEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()

	if err := b.ensureFollow("session-1"); err != nil {
		t.Fatal(err)
	}

	select {
	case ev := <-ch:
		if ev.SessionID != "session-1" || ev.Type != "session.updated" {
			t.Fatalf("event = %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no follow event published")
	}

	waitFor(t, 2*time.Second, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		state := b.follows["session-1"]
		return state != nil && state.Cursor == 10 && b.titles["session-1"] == "新标题"
	})

	b.mu.Lock()
	point := b.changes["session-1"]
	cwd := b.cwds["session-1"]
	b.mu.Unlock()
	if point != (changePoint{Seq: 9, Turn: 2}) {
		t.Fatalf("change = %+v", point)
	}
	if cwd != "/work" {
		t.Fatalf("cwd = %q", cwd)
	}
}

func TestReadFollowEOFForgetsFollow(t *testing.T) {
	follow := &fakeStream{frames: []json.RawMessage{
		json.RawMessage(`{"header":{"cwd":"/work"},"cursor":3,"records":[],"hasMore":false}`),
	}}
	f := globalClient(readyStream("client-1"))
	f.streams["session/follow"] = []EventStream{follow}
	b := NewBackend(f)
	if err := b.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()

	if err := b.ensureFollow("session-1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 2*time.Second, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		_, ok := b.follows["session-1"]
		return !ok
	})
	if !follow.isClosed() {
		t.Fatal("exhausted follow stream was not closed")
	}
}

func TestGlobalReaderReconnects(t *testing.T) {
	first := &fakeStream{
		frames: []json.RawMessage{json.RawMessage(`{"type":"ready","clientId":"client-1"}`)},
		err:    io.ErrUnexpectedEOF,
	}
	second := &fakeStream{frames: []json.RawMessage{
		json.RawMessage(`{"type":"ready","clientId":"client-1"}`),
		json.RawMessage(`{"type":"emit","event":"api-session/status","args":["session-1"]}`),
	}, block: make(chan struct{})}
	f := globalClient(first)
	f.streams["$events"] = []EventStream{first, second}

	b := NewBackend(f)
	b.retryDelay = 20 * time.Millisecond
	if err := b.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := b.SubscribeEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()

	select {
	case ev := <-ch:
		if ev.Type != "session.updated" || ev.SessionID != "session-1" {
			t.Fatalf("event = %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no event after reconnect")
	}
	if !first.isClosed() {
		t.Fatal("broken stream was not closed")
	}
}

// 确保 Backend 同时实现会话后端与事件源；Task 12 补齐事件源。
var _ engine.SessionBackend = (*Backend)(nil)
var _ engine.EventSource = (*Backend)(nil)

func TestApplyFollowFrameBroadcastsToolOutcomeTiming(t *testing.T) {
	b := NewBackend(&fakeClient{})
	sub := &eventSub{ch: make(chan opencode.Event, 8)}
	b.mu.Lock()
	b.subs[1] = sub
	b.mu.Unlock()

	frames := []json.RawMessage{
		json.RawMessage(`{"type":"event","event":{"type":"tool/call","seq":1,"time":2100,"data":{"callId":"c1","name":"bash"}}}`),
		json.RawMessage(`{"type":"event","event":{"type":"tool/result","seq":2,"time":2600,"data":{"message":{"toolCallId":"c1","content":[{"type":"text","text":"ok"}],"isError":false}}}}`),
		json.RawMessage(`{"type":"event","event":{"type":"tool/result","seq":3,"time":2800,"data":{"message":{"toolCallId":"c2","content":[{"type":"text","text":"boom"}],"isError":true}}}}`),
	}
	for _, frame := range frames {
		b.applyFollowFrame("session-1", frame)
	}

	want := []struct {
		eventType   string
		id          string
		name        string
		status      string
		startedAt   int64
		completedAt int64
	}{
		{"session.tool.called", "c1", "bash", messaging.TimingStatusRunning, 2100, 0},
		{"session.tool.success", "c1", "", messaging.TimingStatusCompleted, 0, 2600},
		{"session.tool.failed", "c2", "", messaging.TimingStatusFailed, 0, 2800},
	}
	for i, w := range want {
		var ev opencode.Event
		select {
		case ev = <-sub.ch:
		default:
			t.Fatalf("event %d not broadcast", i)
		}
		if ev.Type != w.eventType || ev.SessionID != "session-1" {
			t.Fatalf("event %d = %+v, want %s", i, ev, w.eventType)
		}
		var data toolEventData
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			t.Fatalf("event %d data: %v", i, err)
		}
		if data.ID != w.id || data.Name != w.name {
			t.Fatalf("event %d data = %+v, want id=%q name=%q", i, data, w.id, w.name)
		}
		if ev.Timing == nil ||
			ev.Timing.Kind != messaging.TimingKindTool ||
			ev.Timing.ID != w.id ||
			ev.Timing.Status != w.status ||
			ev.Timing.StartedAt != w.startedAt ||
			ev.Timing.CompletedAt != w.completedAt ||
			ev.Timing.Source != messaging.TimingSourceEngine {
			t.Fatalf("event %d timing = %+v", i, ev.Timing)
		}
	}
}

func TestApplyFollowFrameBroadcastsAllAssistantStreamEndEvents(t *testing.T) {
	b := NewBackend(&fakeClient{})
	sub := &eventSub{ch: make(chan opencode.Event, 8)}
	b.mu.Lock()
	b.subs[1] = sub
	b.follows["session-1"] = &followState{}
	b.mu.Unlock()

	frames := []json.RawMessage{
		json.RawMessage(`{"type":"event","event":{"type":"turn/start","seq":1,"data":{}}}`),
		json.RawMessage(`{"type":"assistant-stream","frame":{"type":"start","attemptId":"a1","index":0}}`),
		json.RawMessage(`{"type":"assistant-stream","frame":{"type":"chunk","attemptId":"a1","index":2,"chunk":{"type":"text-delta","index":0,"text":"hi"}}}`),
		json.RawMessage(`{"type":"assistant-stream","frame":{"type":"chunk","attemptId":"a1","index":3,"chunk":{"type":"reasoning-delta","index":1,"text":"think"}}}`),
		json.RawMessage(`{"type":"assistant-stream","frame":{"type":"end","attemptId":"a1","index":4,"outcome":{"kind":"committed","eventType":"assistant/message","seq":3}}}`),
	}
	for _, frame := range frames {
		b.applyFollowFrame("session-1", frame)
	}

	want := []string{
		"session.execution.started",
		"session.execution.started",
		"session.text.delta",
		"session.reasoning.delta",
		"session.text.ended",
		"session.reasoning.ended",
	}
	for i, eventType := range want {
		select {
		case ev := <-sub.ch:
			if ev.Type != eventType || ev.SessionID != "session-1" {
				t.Fatalf("event %d = %+v, want %s on session-1", i, ev, eventType)
			}
		default:
			t.Fatalf("event %d (%s) not broadcast", i, eventType)
		}
	}
}

func TestBackendListSessionModelsMapsGroupsAndDefault(t *testing.T) {
	fake := &fakeClient{catalog: ModelCatalog{
		Default: ModelSelection{Provider: "p", Model: "m"},
		Groups: []ModelGroup{{
			ID:     "p",
			Name:   "Provider P",
			Models: []ModelEntry{{ID: "m", Name: "Model M"}},
		}},
	}}
	backend := NewBackend(fake)

	catalog, err := backend.ListSessionModels(context.Background(), "/work")
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Models) != 1 || catalog.Models[0].ProviderID != "p" ||
		catalog.Models[0].ID != "m" || catalog.Models[0].Name != "Model M" {
		t.Fatalf("Models = %+v", catalog.Models)
	}
	if catalog.Default == nil || catalog.Default.ProviderID != "p" || catalog.Default.ID != "m" {
		t.Fatalf("Default = %+v", catalog.Default)
	}
}
