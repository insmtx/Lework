package dsh

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/engine"
)

// fakeClient 实现完整的 rpcClient；未用到的终端方法留空桩。
type fakeClient struct {
	items []SessionListItem
	calls []string

	createItem SessionListItem
	summary    ChangesSummary
	summaryErr error
	diffs      []ChangesDiff

	pageRaw json.RawMessage
	pageErr error

	stream    EventStream
	streamErr error

	lastMethod string
	lastArgKey string
	lastArgs   any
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

func (f *fakeClient) CreateTerminal(context.Context, string, int, int) (TerminalInfo, error) {
	return TerminalInfo{}, nil
}

func (f *fakeClient) WriteTerminal(context.Context, string, string, string, []byte) error {
	return nil
}

func (f *fakeClient) ResizeTerminal(context.Context, string, string, string, int, int) error {
	return nil
}

func (f *fakeClient) CloseTerminal(context.Context, string, string) error {
	return nil
}

func (f *fakeClient) FollowTerminal(context.Context, string, string, string) (EventStream, error) {
	return f.stream, f.streamErr
}

func (f *fakeClient) OpenStream(_ context.Context, endpoint string, _ any) (EventStream, error) {
	f.calls = append(f.calls, "stream:"+endpoint)
	return f.stream, f.streamErr
}

func (f *fakeClient) PostEventsResult(context.Context, string, string, any) error {
	return nil
}

func (f *fakeClient) CallKey(_ context.Context, method, argKey string, args any) (json.RawMessage, error) {
	f.lastMethod = method
	f.lastArgKey = argKey
	f.lastArgs = args
	return f.pageRaw, f.pageErr
}

// fakeStream 按顺序吐出注入的帧，记录是否被关闭。
type fakeStream struct {
	frames []json.RawMessage
	index  int
	closed bool
}

func (s *fakeStream) Next(context.Context) (json.RawMessage, error) {
	if s.index >= len(s.frames) {
		return nil, io.EOF
	}
	frame := s.frames[s.index]
	s.index++
	return frame, nil
}

func (s *fakeStream) Close() error {
	s.closed = true
	return nil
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
	receipt, err := b.Prompt(context.Background(), "session-1", "hi")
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
	if !stream.closed {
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
	if !stream.closed {
		t.Fatal("stream was not closed")
	}
}

// 确保 Backend 实现 engine.SessionBackend；Task 12 补事件源。
var _ engine.SessionBackend = (*Backend)(nil)
