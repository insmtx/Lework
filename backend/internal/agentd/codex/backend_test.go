package codex

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/insmtx/lework/backend/internal/agentd/opencode"
	"github.com/insmtx/lework/backend/pkg/messaging"
)

// fakeBackendServer is a minimal app-server: it answers initialize and delegates
// every other request to one handler, recording the outbound method and params.
// It also drives server-initiated requests/notifications so approval and event
// paths can be exercised without a real app-server.
type fakeBackendServer struct {
	t      *testing.T
	srv    *httptest.Server
	handle func(method string, params json.RawMessage) (any, error)

	connectedCh chan struct{}
	replies     chan fakeBackendReply

	mu     sync.Mutex
	conn   *websocket.Conn
	calls  []fakeBackendCall
	writeM sync.Mutex
}

type fakeBackendCall struct {
	method string
	params json.RawMessage
}

type fakeBackendReply struct {
	id     json.RawMessage
	result json.RawMessage
}

type fakeBackendFrame struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params any             `json:"params,omitempty"`
	Result any             `json:"result,omitempty"`
	Error  *fakeBackendErr `json:"error,omitempty"`
}

type fakeBackendErr struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func newFakeBackendServer(t *testing.T, handle func(string, json.RawMessage) (any, error)) *fakeBackendServer {
	t.Helper()
	fs := &fakeBackendServer{
		t:           t,
		handle:      handle,
		connectedCh: make(chan struct{}, 8),
		replies:     make(chan fakeBackendReply, 8),
	}
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	fs.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		fs.mu.Lock()
		fs.conn = conn
		fs.mu.Unlock()
		select {
		case fs.connectedCh <- struct{}{}:
		default:
		}
		go fs.serve(conn)
	}))
	t.Cleanup(func() {
		fs.mu.Lock()
		conn := fs.conn
		fs.mu.Unlock()
		if conn != nil {
			_ = conn.Close()
		}
		fs.srv.Close()
	})
	return fs
}

func (fs *fakeBackendServer) URL() string {
	return "ws" + strings.TrimPrefix(fs.srv.URL, "http")
}

func (fs *fakeBackendServer) serve(conn *websocket.Conn) {
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		switch {
		case msg.Method == "initialize":
			fs.writeOn(conn, fakeBackendFrame{ID: msg.ID, Result: struct{}{}})
		case msg.Method == "":
			// A client reply to a server-initiated request.
			select {
			case fs.replies <- fakeBackendReply{id: msg.ID, result: msg.Result}:
			default:
			}
		default:
			fs.mu.Lock()
			fs.calls = append(fs.calls, fakeBackendCall{method: msg.Method, params: msg.Params})
			handler := fs.handle
			fs.mu.Unlock()

			result, err := handler(msg.Method, msg.Params)
			if err != nil {
				fs.writeOn(conn, fakeBackendFrame{
					ID:    msg.ID,
					Error: &fakeBackendErr{Code: -32000, Message: err.Error()},
				})
				continue
			}
			fs.writeOn(conn, fakeBackendFrame{ID: msg.ID, Result: result})
		}
	}
}

func (fs *fakeBackendServer) writeOn(conn *websocket.Conn, frame fakeBackendFrame) {
	fs.writeM.Lock()
	defer fs.writeM.Unlock()
	_ = conn.WriteJSON(frame)
}

// write sends a frame on the active connection after a client request has
// established it.
func (fs *fakeBackendServer) write(frame fakeBackendFrame) {
	fs.mu.Lock()
	conn := fs.conn
	fs.mu.Unlock()
	if conn != nil {
		fs.writeOn(conn, frame)
	}
}

func (fs *fakeBackendServer) sendServerRequest(id int, method string, params any) {
	fs.write(fakeBackendFrame{ID: json.RawMessage(strconv.Itoa(id)), Method: method, Params: params})
}

func (fs *fakeBackendServer) sendNotification(method string, params any) {
	fs.write(fakeBackendFrame{Method: method, Params: params})
}

func (fs *fakeBackendServer) dropActive() {
	fs.mu.Lock()
	conn := fs.conn
	fs.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
}

func (fs *fakeBackendServer) awaitConnected(t *testing.T, timeout time.Duration) {
	t.Helper()
	select {
	case <-fs.connectedCh:
	case <-time.After(timeout):
		t.Fatal("timed out waiting for a connection")
	}
}

func (fs *fakeBackendServer) callsFor(method string) []json.RawMessage {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	var out []json.RawMessage
	for _, call := range fs.calls {
		if call.method == method {
			out = append(out, call.params)
		}
	}
	return out
}

func newBackendForTest(
	t *testing.T, handle func(string, json.RawMessage) (any, error),
) (*Backend, context.Context, *fakeBackendServer) {
	t.Helper()
	backend, _, ctx, fs := newBackendConnForTest(t, handle)
	return backend, ctx, fs
}

// newBackendConnForTest also returns the client so reconnect tests can shorten
// the backoff.
func newBackendConnForTest(
	t *testing.T, handle func(string, json.RawMessage) (any, error),
) (*Backend, *Client, context.Context, *fakeBackendServer) {
	t.Helper()
	fs := newFakeBackendServer(t, handle)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)

	c, err := Dial(ctx, fs.URL(), "")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Initialize(ctx); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	return NewBackend(c), c, ctx, fs
}

// nextEvent reads one control-plane event or fails the test.
func nextEvent(t *testing.T, events <-chan opencode.Event) opencode.Event {
	t.Helper()
	select {
	case ev := <-events:
		return ev
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for an event")
		return opencode.Event{}
	}
}

func TestBackendListSessionsPaginates(t *testing.T) {
	backend, ctx, fs := newBackendForTest(t, func(method string, params json.RawMessage) (any, error) {
		if method != "thread/list" {
			return struct{}{}, nil
		}
		var p struct {
			Cursor string `json:"cursor"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		if p.Cursor == "" {
			next := "c2"
			return ThreadListResponse{
				Data: []Thread{
					{ID: "th_1", Cwd: "/work/proj", Name: "first", UpdatedAt: 1733000010},
					{ID: "th_2", Cwd: "/work/proj", UpdatedAt: 1733000020},
				},
				NextCursor: &next,
			}, nil
		}
		return ThreadListResponse{
			Data: []Thread{{ID: "th_3", Cwd: "/work/proj", Name: "third"}},
		}, nil
	})

	sessions, err := backend.ListSessions(ctx, "/work/proj")
	if err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	if len(sessions) != 3 {
		t.Fatalf("got %d sessions, want 3", len(sessions))
	}
	for _, session := range sessions {
		if session.Engine != "codex" {
			t.Fatalf("session %q engine = %q, want codex", session.ID, session.Engine)
		}
	}
	if want := time.Unix(1733000010, 0).UTC(); !sessions[0].UpdatedAt.Equal(want) {
		t.Fatalf("UpdatedAt = %v, want %v", sessions[0].UpdatedAt, want)
	}

	calls := fs.callsFor("thread/list")
	if len(calls) != 2 {
		t.Fatalf("thread/list calls = %d, want 2", len(calls))
	}
	var first struct {
		Cwd    *string `json:"cwd"`
		Limit  int     `json:"limit"`
		Cursor *string `json:"cursor"`
	}
	if err := json.Unmarshal(calls[0], &first); err != nil {
		t.Fatalf("decode first params: %v", err)
	}
	if first.Cwd == nil || *first.Cwd != "/work/proj" {
		t.Fatalf("first cwd = %v, want /work/proj", first.Cwd)
	}
	if first.Limit != 100 {
		t.Fatalf("first limit = %d, want 100", first.Limit)
	}
	if first.Cursor != nil && *first.Cursor != "" {
		t.Fatalf("first cursor = %q, want empty", *first.Cursor)
	}
	var second struct {
		Cursor string `json:"cursor"`
	}
	if err := json.Unmarshal(calls[1], &second); err != nil {
		t.Fatalf("decode second params: %v", err)
	}
	if second.Cursor != "c2" {
		t.Fatalf("second cursor = %q, want c2", second.Cursor)
	}
}

func TestBackendListSessionsEmpty(t *testing.T) {
	backend, ctx, _ := newBackendForTest(t, func(string, json.RawMessage) (any, error) {
		return ThreadListResponse{}, nil
	})

	sessions, err := backend.ListSessions(ctx, "")
	if err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	if sessions == nil {
		t.Fatal("sessions = nil, want non-nil empty slice")
	}
	if len(sessions) != 0 {
		t.Fatalf("got %d sessions, want 0", len(sessions))
	}
}

func TestBackendListSessionsOmitsEmptyDirectory(t *testing.T) {
	backend, ctx, fs := newBackendForTest(t, func(string, json.RawMessage) (any, error) {
		return ThreadListResponse{}, nil
	})

	if _, err := backend.ListSessions(ctx, ""); err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	calls := fs.callsFor("thread/list")
	if len(calls) != 1 {
		t.Fatalf("thread/list calls = %d, want 1", len(calls))
	}
	var params struct {
		Cwd *string `json:"cwd"`
	}
	if err := json.Unmarshal(calls[0], &params); err != nil {
		t.Fatalf("decode params: %v", err)
	}
	if params.Cwd != nil {
		t.Fatalf("cwd = %q, want omitted", *params.Cwd)
	}
}

func TestBackendListSessionsStopsOnRepeatedCursor(t *testing.T) {
	next := "same"
	backend, ctx, fs := newBackendForTest(t, func(string, json.RawMessage) (any, error) {
		return ThreadListResponse{
			Data:       []Thread{{ID: "th_1"}},
			NextCursor: &next,
		}, nil
	})

	sessions, err := backend.ListSessions(ctx, "/work")
	if err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	// Page one yields the cursor; page two repeats it, so the loop must stop.
	if len(sessions) != 2 {
		t.Fatalf("got %d sessions, want 2 before giving up", len(sessions))
	}
	if calls := fs.callsFor("thread/list"); len(calls) != 2 {
		t.Fatalf("thread/list calls = %d, want 2", len(calls))
	}
}

func TestBackendCreateSession(t *testing.T) {
	backend, ctx, fs := newBackendForTest(t, func(method string, _ json.RawMessage) (any, error) {
		if method != "thread/start" {
			return struct{}{}, nil
		}
		return ThreadStartResponse{
			Thread: Thread{ID: "th_new", Cwd: "/work/proj", Name: "new thread", UpdatedAt: 1733000030},
		}, nil
	})

	session, err := backend.CreateSession(ctx, "/work/proj")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if session.ID != "th_new" || session.Engine != "codex" || session.Directory != "/work/proj" {
		t.Fatalf("session = %+v, want th_new/codex//work/proj", session)
	}

	calls := fs.callsFor("thread/start")
	if len(calls) != 1 {
		t.Fatalf("thread/start calls = %d, want 1", len(calls))
	}
	var params struct {
		Cwd string `json:"cwd"`
	}
	if err := json.Unmarshal(calls[0], &params); err != nil {
		t.Fatalf("decode params: %v", err)
	}
	if params.Cwd != "/work/proj" {
		t.Fatalf("cwd = %q, want /work/proj", params.Cwd)
	}
}

func TestBackendRenameSession(t *testing.T) {
	backend, ctx, fs := newBackendForTest(t, func(string, json.RawMessage) (any, error) {
		return struct{}{}, nil
	})

	if err := backend.RenameSession(ctx, "th_1", "renamed"); err != nil {
		t.Fatalf("rename session: %v", err)
	}

	calls := fs.callsFor("thread/name/set")
	if len(calls) != 1 {
		t.Fatalf("thread/name/set calls = %d, want 1", len(calls))
	}
	var params struct {
		ThreadID string `json:"threadId"`
		Name     string `json:"name"`
	}
	if err := json.Unmarshal(calls[0], &params); err != nil {
		t.Fatalf("decode params: %v", err)
	}
	if params.ThreadID != "th_1" || params.Name != "renamed" {
		t.Fatalf("params = %+v, want th_1/renamed", params)
	}
}

func TestBackendDeleteSession(t *testing.T) {
	backend, ctx, fs := newBackendForTest(t, func(string, json.RawMessage) (any, error) {
		return struct{}{}, nil
	})

	if err := backend.DeleteSession(ctx, "th_1"); err != nil {
		t.Fatalf("delete session: %v", err)
	}

	calls := fs.callsFor("thread/delete")
	if len(calls) != 1 {
		t.Fatalf("thread/delete calls = %d, want 1", len(calls))
	}
	var params struct {
		ThreadID string `json:"threadId"`
	}
	if err := json.Unmarshal(calls[0], &params); err != nil {
		t.Fatalf("decode params: %v", err)
	}
	if params.ThreadID != "th_1" {
		t.Fatalf("threadId = %q, want th_1", params.ThreadID)
	}
}

func TestBackendPrompt(t *testing.T) {
	backend, ctx, fs := newBackendForTest(t, func(method string, _ json.RawMessage) (any, error) {
		if method != "turn/start" {
			return struct{}{}, nil
		}
		return TurnStartResponse{Turn: Turn{ID: "turn_1", Status: "inProgress"}}, nil
	})

	turnID, err := backend.Prompt(ctx, "th_1", "hello", nil)
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	if turnID != "turn_1" {
		t.Fatalf("turn id = %q, want turn_1", turnID)
	}
	if got := backend.activeTurns["th_1"]; got != "turn_1" {
		t.Fatalf("activeTurns[th_1] = %q, want turn_1", got)
	}

	calls := fs.callsFor("turn/start")
	if len(calls) != 1 {
		t.Fatalf("turn/start calls = %d, want 1", len(calls))
	}
	var params struct {
		ThreadID string `json:"threadId"`
		Input    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"input"`
	}
	if err := json.Unmarshal(calls[0], &params); err != nil {
		t.Fatalf("decode params: %v", err)
	}
	if params.ThreadID != "th_1" {
		t.Fatalf("threadId = %q, want th_1", params.ThreadID)
	}
	if len(params.Input) != 1 || params.Input[0].Type != "text" || params.Input[0].Text != "hello" {
		t.Fatalf("input = %+v, want one text part hello", params.Input)
	}
}

func TestBackendPromptErrorSkipsActiveTurn(t *testing.T) {
	backend, ctx, _ := newBackendForTest(t, func(method string, _ json.RawMessage) (any, error) {
		if method == "turn/start" {
			return nil, errors.New("turn rejected")
		}
		return struct{}{}, nil
	})

	turnID, err := backend.Prompt(ctx, "th_1", "hello", nil)
	if err == nil {
		t.Fatal("prompt error = nil, want failure")
	}
	if got := strings.Count(err.Error(), "codex turn/start:"); got != 1 {
		t.Fatalf("error = %v, want exactly one codex turn/start: prefix", err)
	}
	if turnID != "" {
		t.Fatalf("turn id = %q, want empty on failure", turnID)
	}
	if got, ok := backend.activeTurns["th_1"]; ok {
		t.Fatalf("activeTurns[th_1] = %q, want no entry after failure", got)
	}
}

func TestBackendMessagesOrderAndPagination(t *testing.T) {
	backend, ctx, fs := newBackendForTest(t, func(method string, _ json.RawMessage) (any, error) {
		if method != "thread/read" {
			return struct{}{}, nil
		}
		return ThreadReadResponse{Thread: Thread{
			ID: "th_1",
			Turns: []Turn{
				{
					ID:        "turn_late",
					StartedAt: 200,
					Items:     []ThreadItem{{ID: "i3", Type: "agentMessage", Text: "third"}},
				},
				{
					ID:        "turn_early",
					StartedAt: 100,
					Items: []ThreadItem{
						{ID: "i1", Type: "userMessage", Content: []UserInput{{Type: "text", Text: "hello"}}},
						{ID: "i2", Type: "agentMessage", Text: "world"},
					},
				},
			},
		}}, nil
	})

	page, err := backend.Messages(ctx, "th_1", 0, "")
	if err != nil {
		t.Fatalf("messages: %v", err)
	}
	wantIDs := []string{"i1", "i2", "i3"}
	if len(page.Messages) != len(wantIDs) {
		t.Fatalf("got %d messages, want %d", len(page.Messages), len(wantIDs))
	}
	for i, id := range wantIDs {
		if page.Messages[i].ID != id {
			t.Fatalf("message[%d].ID = %q, want %q", i, page.Messages[i].ID, id)
		}
	}
	if page.Next != "" || page.Previous != "" {
		t.Fatalf("first page next/previous = %q/%q, want empty", page.Next, page.Previous)
	}

	calls := fs.callsFor("thread/read")
	if len(calls) != 1 {
		t.Fatalf("thread/read calls = %d, want 1", len(calls))
	}
	var params struct {
		ThreadID     string `json:"threadId"`
		IncludeTurns bool   `json:"includeTurns"`
	}
	if err := json.Unmarshal(calls[0], &params); err != nil {
		t.Fatalf("decode params: %v", err)
	}
	if params.ThreadID != "th_1" || !params.IncludeTurns {
		t.Fatalf("params = %+v, want th_1/includeTurns true", params)
	}

	newest, err := backend.Messages(ctx, "th_1", 2, "")
	if err != nil {
		t.Fatalf("messages newest page: %v", err)
	}
	if len(newest.Messages) != 2 || newest.Messages[0].ID != "i2" || newest.Messages[1].ID != "i3" {
		t.Fatalf("newest page = %+v, want i2,i3", newest.Messages)
	}
	if newest.Next != "1" || newest.Previous != "" {
		t.Fatalf("newest next/previous = %q/%q, want 1/empty", newest.Next, newest.Previous)
	}

	older, err := backend.Messages(ctx, "th_1", 2, newest.Next)
	if err != nil {
		t.Fatalf("messages older page: %v", err)
	}
	if len(older.Messages) != 1 || older.Messages[0].ID != "i1" {
		t.Fatalf("older page = %+v, want i1", older.Messages)
	}
	if older.Next != "" || older.Previous != "3" {
		t.Fatalf("older next/previous = %q/%q, want empty/3", older.Next, older.Previous)
	}

	// Following Previous must return to the newer page, not repeat this one.
	back, err := backend.Messages(ctx, "th_1", 2, older.Previous)
	if err != nil {
		t.Fatalf("messages previous page: %v", err)
	}
	if len(back.Messages) != 2 || back.Messages[0].ID != "i2" || back.Messages[1].ID != "i3" {
		t.Fatalf("previous page = %+v, want i2,i3", back.Messages)
	}
	if back.Next != "1" || back.Previous != "" {
		t.Fatalf("previous next/previous = %q/%q, want 1/empty", back.Next, back.Previous)
	}
}

func TestBackendMessagesEmpty(t *testing.T) {
	backend, ctx, _ := newBackendForTest(t, func(string, json.RawMessage) (any, error) {
		return ThreadReadResponse{}, nil
	})

	page, err := backend.Messages(ctx, "th_1", 0, "")
	if err != nil {
		t.Fatalf("messages: %v", err)
	}
	if page.Messages == nil {
		t.Fatal("messages = nil, want non-nil empty slice")
	}
	if len(page.Messages) != 0 {
		t.Fatalf("got %d messages, want 0", len(page.Messages))
	}
}

func TestBackendSessionDiffCachesTurnDiff(t *testing.T) {
	backend, ctx, fs := newBackendForTest(t, func(string, json.RawMessage) (any, error) {
		return struct{}{}, nil
	})

	empty, err := backend.SessionDiff(ctx, "th_1", "", "", 0)
	if err != nil {
		t.Fatalf("session diff: %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("empty diff = %#v, want non-nil empty slice", empty)
	}

	events, err := backend.SubscribeEvents(ctx)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	_ = events

	diff := "diff --git a/a.txt b/a.txt\n" +
		"index 000..111 100644\n" +
		"--- a/a.txt\n" +
		"+++ b/a.txt\n" +
		"@@ -1 +1 @@\n" +
		"-old\n" +
		"+new\n"
	fs.sendNotification("turn/diff/updated", TurnDiffUpdated{ThreadID: "th_1", Diff: diff})

	deadline := time.Now().Add(2 * time.Second)
	for {
		diffs, err := backend.SessionDiff(ctx, "th_1", "ignored", "ignored", 99)
		if err != nil {
			t.Fatalf("session diff: %v", err)
		}
		if len(diffs) == 1 {
			if diffs[0].File != "a.txt" || diffs[0].Additions != 1 || diffs[0].Deletions != 1 {
				t.Fatalf("diff = %+v, want a.txt +1 -1", diffs[0])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("cached diff never appeared")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestBackendInterruptIdle(t *testing.T) {
	backend, ctx, fs := newBackendForTest(t, func(string, json.RawMessage) (any, error) {
		return struct{}{}, nil
	})

	result, err := backend.Interrupt(ctx, "th_1", false)
	if err != nil {
		t.Fatalf("interrupt: %v", err)
	}
	if result.Interrupted {
		t.Fatal("Interrupted = true, want false without an active turn")
	}
	if calls := fs.callsFor("turn/interrupt"); len(calls) != 0 {
		t.Fatalf("turn/interrupt calls = %d, want 0", len(calls))
	}
}

func TestBackendInterruptActive(t *testing.T) {
	backend, ctx, fs := newBackendForTest(t, func(method string, _ json.RawMessage) (any, error) {
		if method == "turn/start" {
			return TurnStartResponse{Turn: Turn{ID: "turn_1", Status: "inProgress"}}, nil
		}
		return struct{}{}, nil
	})

	if _, err := backend.Prompt(ctx, "th_1", "hello", nil); err != nil {
		t.Fatalf("prompt: %v", err)
	}

	result, err := backend.Interrupt(ctx, "th_1", false)
	if err != nil {
		t.Fatalf("interrupt: %v", err)
	}
	if !result.Interrupted {
		t.Fatal("Interrupted = false, want true")
	}

	calls := fs.callsFor("turn/interrupt")
	if len(calls) != 1 {
		t.Fatalf("turn/interrupt calls = %d, want 1", len(calls))
	}
	var params struct {
		ThreadID string `json:"threadId"`
		TurnID   string `json:"turnId"`
	}
	if err := json.Unmarshal(calls[0], &params); err != nil {
		t.Fatalf("decode params: %v", err)
	}
	if params.ThreadID != "th_1" || params.TurnID != "turn_1" {
		t.Fatalf("params = %+v, want th_1/turn_1", params)
	}

	backend.mu.Lock()
	_, ok := backend.activeTurns["th_1"]
	backend.mu.Unlock()
	if ok {
		t.Fatal("activeTurns[th_1] still set after interrupt")
	}
}

// waitPermissions polls ListPermissions until it holds want entries.
func waitPermissions(t *testing.T, backend *Backend, want int) []opencode.PermissionRequest {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		perms, err := backend.ListPermissions(context.Background())
		if err != nil {
			t.Fatalf("list permissions: %v", err)
		}
		if len(perms) == want {
			return perms
		}
		if time.Now().After(deadline) {
			t.Fatalf("permissions = %d, want %d", len(perms), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestBackendApprovalRequestPublishesPermissionAsked(t *testing.T) {
	backend, ctx, fs := newBackendForTest(t, func(string, json.RawMessage) (any, error) {
		return struct{}{}, nil
	})
	events, err := backend.SubscribeEvents(ctx)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	fs.sendServerRequest(7, "item/commandExecution/requestApproval", CommandApprovalParams{
		ThreadID: "th_1",
		Command:  "ls -la",
		Reason:   "needs review",
	})

	ev := nextEvent(t, events)
	if ev.Type != "permission.asked" || ev.SessionID != "th_1" {
		t.Fatalf("event = %+v, want permission.asked for th_1", ev)
	}
	var data struct {
		ID        string   `json:"id"`
		Action    string   `json:"action"`
		Resources []string `json:"resources"`
		Message   string   `json:"message"`
	}
	if err := json.Unmarshal(ev.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data.ID != "7" || data.Action != "command" || data.Message != "needs review" {
		t.Fatalf("data = %+v, want id 7/command/needs review", data)
	}
	if len(data.Resources) != 1 || data.Resources[0] != "ls -la" {
		t.Fatalf("resources = %v, want [ls -la]", data.Resources)
	}

	perms := waitPermissions(t, backend, 1)
	if perms[0].ID != "7" || perms[0].SessionID != "th_1" {
		t.Fatalf("permission = %+v, want id 7 on th_1", perms[0])
	}
}

func TestBackendReplyPermissionSendsDecision(t *testing.T) {
	backend, ctx, fs := newBackendForTest(t, func(string, json.RawMessage) (any, error) {
		return struct{}{}, nil
	})

	fs.sendServerRequest(7, "item/commandExecution/requestApproval", CommandApprovalParams{
		ThreadID: "th_1",
		Command:  "ls",
	})
	waitPermissions(t, backend, 1)

	events, err := backend.SubscribeEvents(ctx)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	// Pass a wrong session on purpose: the replied event must be routed by the
	// stored request's thread so the overview clears the right card.
	if err := backend.ReplyPermission(ctx, "wrong_sid", "7", "once", ""); err != nil {
		t.Fatalf("reply permission: %v", err)
	}

	select {
	case reply := <-fs.replies:
		if string(reply.id) != "7" {
			t.Fatalf("reply id = %s, want 7", reply.id)
		}
		var result struct {
			Decision string `json:"decision"`
		}
		if err := json.Unmarshal(reply.result, &result); err != nil {
			t.Fatalf("decode reply result: %v", err)
		}
		if result.Decision != "accept" {
			t.Fatalf("decision = %q, want accept", result.Decision)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server never received the approval reply")
	}

	ev := nextEvent(t, events)
	if ev.Type != "permission.replied" {
		t.Fatalf("event type = %q, want permission.replied", ev.Type)
	}
	if ev.SessionID != "th_1" {
		t.Fatalf("replied session = %q, want stored thread th_1", ev.SessionID)
	}
	if perms := waitPermissions(t, backend, 0); len(perms) != 0 {
		t.Fatalf("permissions after reply = %d, want 0", len(perms))
	}

	// Replying twice is idempotent: the id is gone, so it is a no-op.
	if err := backend.ReplyPermission(ctx, "th_1", "7", "once", ""); err != nil {
		t.Fatalf("second reply: %v", err)
	}
}

func TestBackendServerRequestResolvedClearsPending(t *testing.T) {
	backend, ctx, fs := newBackendForTest(t, func(string, json.RawMessage) (any, error) {
		return struct{}{}, nil
	})

	fs.sendServerRequest(11, "item/fileChange/requestApproval", FileChangeApprovalParams{
		ThreadID:  "th_1",
		GrantRoot: "/work",
	})
	waitPermissions(t, backend, 1)

	events, err := backend.SubscribeEvents(ctx)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	type resolvedParams struct {
		RequestID json.RawMessage `json:"requestId"`
		ThreadID  string          `json:"threadId"`
	}
	fs.sendNotification("serverRequest/resolved", resolvedParams{
		RequestID: json.RawMessage("11"),
		ThreadID:  "th_1",
	})

	ev := nextEvent(t, events)
	if ev.Type != "permission.resolved" || ev.SessionID != "th_1" {
		t.Fatalf("event = %+v, want permission.resolved for th_1", ev)
	}
	var data struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(ev.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data.ID != "11" {
		t.Fatalf("resolved id = %q, want 11", data.ID)
	}

	waitPermissions(t, backend, 0)
}

func TestBackendSubscribeEventsMapsNotification(t *testing.T) {
	backend, ctx, fs := newBackendForTest(t, func(string, json.RawMessage) (any, error) {
		return struct{}{}, nil
	})
	events, err := backend.SubscribeEvents(ctx)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	fs.sendNotification("turn/started", TurnEvent{
		ThreadID: "th_1",
		Turn:     Turn{ID: "turn_1", Status: "inProgress"},
	})

	ev := nextEvent(t, events)
	if ev.Type != "session.execution.started" || ev.SessionID != "th_1" {
		t.Fatalf("event = %+v, want session.execution.started for th_1", ev)
	}
}

func TestBackendSubscribeEventsReasoningAndToolTiming(t *testing.T) {
	backend, ctx, fs := newBackendForTest(t, func(string, json.RawMessage) (any, error) {
		return struct{}{}, nil
	})
	events, err := backend.SubscribeEvents(ctx)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	type payload struct {
		AssistantMessageID string `json:"assistantMessageID"`
		Ordinal            int    `json:"ordinal"`
		Text               string `json:"text"`
		ID                 string `json:"id"`
		Name               string `json:"name"`
	}

	fs.sendNotification("item/started", ItemEvent{
		ThreadID:    "th_1",
		Item:        ThreadItem{ID: "it_r", Type: "reasoning"},
		StartedAtMs: 1000,
	})
	started := nextEvent(t, events)
	if started.Type != "session.reasoning.started" || started.SessionID != "th_1" {
		t.Fatalf("started event = %+v, want session.reasoning.started on th_1", started)
	}
	var startedData payload
	if err := json.Unmarshal(started.Data, &startedData); err != nil {
		t.Fatalf("decode started data: %v", err)
	}
	if startedData.AssistantMessageID != "it_r" || startedData.Ordinal != 0 {
		t.Fatalf("started data = %+v, want it_r ordinal 0", startedData)
	}
	if started.Timing == nil ||
		started.Timing.Kind != messaging.TimingKindReasoning ||
		started.Timing.ID != "it_r:reasoning:0" ||
		started.Timing.ParentID != "it_r" ||
		started.Timing.StartedAt != 1000 ||
		started.Timing.Status != messaging.TimingStatusRunning ||
		started.Timing.Source != messaging.TimingSourceEngine {
		t.Fatalf("started timing = %+v", started.Timing)
	}

	fs.sendNotification("item/completed", json.RawMessage(`{"threadId":"th_1",`+
		`"item":{"id":"it_r","type":"reasoning","summary":["thinking"],"content":["raw"]},`+
		`"completedAtMs":2500}`))
	ended := nextEvent(t, events)
	if ended.Type != "session.reasoning.ended" || ended.SessionID != "th_1" {
		t.Fatalf("ended event = %+v, want session.reasoning.ended on th_1", ended)
	}
	var endedData payload
	if err := json.Unmarshal(ended.Data, &endedData); err != nil {
		t.Fatalf("decode ended data: %v", err)
	}
	if endedData.AssistantMessageID != "it_r" || endedData.Ordinal != 0 || endedData.Text != "thinking\nraw" {
		t.Fatalf("ended data = %+v, want it_r ordinal 0 with text", endedData)
	}
	if ended.Timing == nil ||
		ended.Timing.Kind != messaging.TimingKindReasoning ||
		ended.Timing.ID != "it_r:reasoning:0" ||
		ended.Timing.CompletedAt != 2500 ||
		ended.Timing.Status != messaging.TimingStatusCompleted ||
		ended.Timing.Source != messaging.TimingSourceEngine {
		t.Fatalf("ended timing = %+v", ended.Timing)
	}

	fs.sendNotification("item/completed", ItemEvent{
		ThreadID: "th_1",
		Item: ThreadItem{
			ID:      "it_c",
			Type:    "commandExecution",
			Command: "false",
			Status:  "failed",
		},
		CompletedAtMs: 3500,
	})
	toolFailed := nextEvent(t, events)
	if toolFailed.Type != "session.tool.failed" || toolFailed.SessionID != "th_1" {
		t.Fatalf("tool event = %+v, want session.tool.failed on th_1", toolFailed)
	}
	var toolData payload
	if err := json.Unmarshal(toolFailed.Data, &toolData); err != nil {
		t.Fatalf("decode tool data: %v", err)
	}
	if toolData.ID != "it_c" || toolData.Name != "commandExecution" {
		t.Fatalf("tool data = %+v, want it_c/commandExecution", toolData)
	}
	if toolFailed.Timing == nil ||
		toolFailed.Timing.Kind != messaging.TimingKindTool ||
		toolFailed.Timing.Category != "shell" ||
		toolFailed.Timing.CompletedAt != 3500 ||
		toolFailed.Timing.Status != messaging.TimingStatusFailed ||
		toolFailed.Timing.Source != messaging.TimingSourceEngine {
		t.Fatalf("tool timing = %+v", toolFailed.Timing)
	}
}

func TestBackendReconnectReplaysPendingApprovalAndThread(t *testing.T) {
	backend, client, ctx, fs := newBackendConnForTest(t, func(method string, _ json.RawMessage) (any, error) {
		if method == "turn/start" {
			return TurnStartResponse{Turn: Turn{ID: "turn_1", Status: "inProgress"}}, nil
		}
		return struct{}{}, nil
	})
	client.reconnectInitial.Store(int64(10 * time.Millisecond))
	fs.awaitConnected(t, 2*time.Second) // drain the initial connection signal

	if _, err := backend.Prompt(ctx, "th_2", "hi", nil); err != nil {
		t.Fatalf("prompt: %v", err)
	}

	events, err := backend.SubscribeEvents(ctx)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	fs.sendServerRequest(9, "item/commandExecution/requestApproval", CommandApprovalParams{
		ThreadID: "th_1",
		Command:  "ls",
	})
	waitPermissions(t, backend, 1)
	if ev := nextEvent(t, events); ev.Type != "permission.asked" {
		t.Fatalf("first event = %q, want permission.asked", ev.Type)
	}

	fs.dropActive()
	fs.awaitConnected(t, 2*time.Second)
	// The client reconnects and re-initializes before the backend replays;
	// nextEvent waits for the replay events to arrive.

	var replayedAsked, replayedSession bool
	for !replayedAsked || !replayedSession {
		ev := nextEvent(t, events)
		switch ev.Type {
		case "permission.asked":
			var data struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(ev.Data, &data); err != nil {
				t.Fatalf("decode permission data: %v", err)
			}
			if data.ID == "9" && ev.SessionID == "th_1" {
				replayedAsked = true
			}
		case "session.updated":
			if ev.SessionID == "th_2" {
				replayedSession = true
			}
		}
	}
}

func TestBackendTurnCompletedClearsActiveTurn(t *testing.T) {
	backend, ctx, fs := newBackendForTest(t, func(method string, _ json.RawMessage) (any, error) {
		if method == "turn/start" {
			return TurnStartResponse{Turn: Turn{ID: "turn_1", Status: "inProgress"}}, nil
		}
		return struct{}{}, nil
	})
	events, err := backend.SubscribeEvents(ctx)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	if _, err := backend.Prompt(ctx, "th_1", "hello", nil); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	fs.sendNotification("turn/completed", TurnEvent{
		ThreadID: "th_1",
		Turn:     Turn{ID: "turn_1", Status: "completed"},
	})

	// Receiving the mapped event means handleNotification already cleared the
	// turn, because the cache is updated before the event is published.
	if ev := nextEvent(t, events); ev.Type != "session.execution.succeeded" {
		t.Fatalf("event type = %q, want session.execution.succeeded", ev.Type)
	}

	result, err := backend.Interrupt(ctx, "th_1", false)
	if err != nil {
		t.Fatalf("interrupt: %v", err)
	}
	if result.Interrupted {
		t.Fatal("Interrupted = true, want false after the turn completed")
	}
	if calls := fs.callsFor("turn/interrupt"); len(calls) != 0 {
		t.Fatalf("turn/interrupt calls = %d, want 0", len(calls))
	}
}

func TestBackendTurnStartedTracksActiveTurn(t *testing.T) {
	backend, ctx, fs := newBackendForTest(t, func(string, json.RawMessage) (any, error) {
		return struct{}{}, nil
	})
	events, err := backend.SubscribeEvents(ctx)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	// A turn started by the TUI or another client must still be interruptible.
	fs.sendNotification("turn/started", TurnEvent{
		ThreadID: "th_1",
		Turn:     Turn{ID: "turn_9", Status: "inProgress"},
	})
	if ev := nextEvent(t, events); ev.Type != "session.execution.started" {
		t.Fatalf("event type = %q, want session.execution.started", ev.Type)
	}

	result, err := backend.Interrupt(ctx, "th_1", false)
	if err != nil {
		t.Fatalf("interrupt: %v", err)
	}
	if !result.Interrupted {
		t.Fatal("Interrupted = false, want true for the externally started turn")
	}
	calls := fs.callsFor("turn/interrupt")
	if len(calls) != 1 {
		t.Fatalf("turn/interrupt calls = %d, want 1", len(calls))
	}
	var params struct {
		ThreadID string `json:"threadId"`
		TurnID   string `json:"turnId"`
	}
	if err := json.Unmarshal(calls[0], &params); err != nil {
		t.Fatalf("decode params: %v", err)
	}
	if params.ThreadID != "th_1" || params.TurnID != "turn_9" {
		t.Fatalf("params = %+v, want th_1/turn_9", params)
	}
}

func TestBackendTwoSubscribersSeeEachEventOnce(t *testing.T) {
	backend, ctx, fs := newBackendForTest(t, func(string, json.RawMessage) (any, error) {
		return struct{}{}, nil
	})
	first, err := backend.SubscribeEvents(ctx)
	if err != nil {
		t.Fatalf("subscribe first: %v", err)
	}
	second, err := backend.SubscribeEvents(ctx)
	if err != nil {
		t.Fatalf("subscribe second: %v", err)
	}

	fs.sendNotification("turn/started", TurnEvent{
		ThreadID: "th_1",
		Turn:     Turn{ID: "turn_1", Status: "inProgress"},
	})

	subscribers := []struct {
		name   string
		events <-chan opencode.Event
	}{{"first", first}, {"second", second}}
	for _, sub := range subscribers {
		if ev := nextEvent(t, sub.events); ev.Type != "session.execution.started" {
			t.Fatalf("%s event type = %q, want session.execution.started", sub.name, ev.Type)
		}
		select {
		case dup := <-sub.events:
			t.Fatalf("%s received a duplicate event %+v", sub.name, dup)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func TestListSessionModelsMapsDefaultAndSkipsHidden(t *testing.T) {
	backend, ctx, _ := newBackendForTest(t, func(method string, _ json.RawMessage) (any, error) {
		if method != "model/list" {
			return struct{}{}, nil
		}
		return ModelListResponse{Data: []Model{
			{ID: "x", Model: "gpt-x", DisplayName: "GPT X", IsDefault: true},
			{ID: "h", Model: "hidden", DisplayName: "Hidden", Hidden: true},
		}}, nil
	})

	catalog, err := backend.ListSessionModels(ctx, "/work")
	if err != nil {
		t.Fatalf("list models: %v", err)
	}
	if len(catalog.Models) != 1 {
		t.Fatalf("Models = %+v, want one entry", catalog.Models)
	}
	if catalog.Models[0].ID != "gpt-x" || catalog.Models[0].Name != "GPT X" || catalog.Models[0].ProviderID != "" {
		t.Fatalf("Models[0] = %+v", catalog.Models[0])
	}
	if catalog.Default == nil || catalog.Default.ID != "gpt-x" {
		t.Fatalf("Default = %+v", catalog.Default)
	}
}

func TestSelectSessionModelMakesNextTurnUseModel(t *testing.T) {
	backend, ctx, fs := newBackendForTest(t, func(method string, _ json.RawMessage) (any, error) {
		if method == "turn/start" {
			return TurnStartResponse{Turn: Turn{ID: "turn_1"}}, nil
		}
		return struct{}{}, nil
	})

	if err := backend.SelectSessionModel(ctx, "th-1", "", "gpt-x"); err != nil {
		t.Fatalf("select model: %v", err)
	}
	if _, err := backend.Prompt(ctx, "th-1", "hi", nil); err != nil {
		t.Fatalf("prompt: %v", err)
	}

	calls := fs.callsFor("turn/start")
	if len(calls) != 1 {
		t.Fatalf("turn/start calls = %d, want 1", len(calls))
	}
	var params struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(calls[0], &params); err != nil {
		t.Fatalf("decode params: %v", err)
	}
	if params.Model != "gpt-x" {
		t.Fatalf("model = %q, want gpt-x", params.Model)
	}
}

func TestListSessionsShowsPendingCodexModel(t *testing.T) {
	backend, ctx, _ := newBackendForTest(t, func(method string, _ json.RawMessage) (any, error) {
		if method == "thread/list" {
			return ThreadListResponse{Data: []Thread{{ID: "th-1"}}}, nil
		}
		return struct{}{}, nil
	})

	if err := backend.SelectSessionModel(ctx, "th-1", "", "gpt-x"); err != nil {
		t.Fatalf("select model: %v", err)
	}
	sessions, err := backend.ListSessions(ctx, "")
	if err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	if len(sessions) != 1 || sessions[0].Model == nil || sessions[0].Model.ID != "gpt-x" {
		t.Fatalf("sessions = %+v, want pending model gpt-x", sessions)
	}
}

func TestThreadModelProjectsCurrentModel(t *testing.T) {
	backend, ctx, _ := newBackendForTest(t, func(method string, _ json.RawMessage) (any, error) {
		if method == "thread/list" {
			return ThreadListResponse{Data: []Thread{{ID: "th-1", Model: "gpt-y", ModelProvider: "openai"}}}, nil
		}
		return struct{}{}, nil
	})

	sessions, err := backend.ListSessions(ctx, "")
	if err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	if len(sessions) != 1 || sessions[0].Model == nil {
		t.Fatalf("sessions = %+v", sessions)
	}
	if sessions[0].Model.ID != "gpt-y" || sessions[0].Model.ProviderID != "" {
		t.Fatalf("Model = %+v, want id gpt-y and empty provider", sessions[0].Model)
	}
}
