package codex

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// fakeBackendServer is a minimal app-server: it answers initialize and delegates
// every other request to one handler, recording the outbound method and params.
type fakeBackendServer struct {
	t      *testing.T
	srv    *httptest.Server
	handle func(method string, params json.RawMessage) (any, error)

	mu    sync.Mutex
	conn  *websocket.Conn
	calls []fakeBackendCall
}

type fakeBackendCall struct {
	method string
	params json.RawMessage
}

type fakeBackendFrame struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Result any             `json:"result,omitempty"`
	Error  *fakeBackendErr `json:"error,omitempty"`
}

type fakeBackendErr struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func newFakeBackendServer(t *testing.T, handle func(string, json.RawMessage) (any, error)) *fakeBackendServer {
	t.Helper()
	fs := &fakeBackendServer{t: t, handle: handle}
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	fs.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		fs.mu.Lock()
		fs.conn = conn
		fs.mu.Unlock()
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
		}
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		if msg.Method == "initialize" {
			_ = conn.WriteJSON(fakeBackendFrame{ID: msg.ID, Result: struct{}{}})
			continue
		}

		fs.mu.Lock()
		fs.calls = append(fs.calls, fakeBackendCall{method: msg.Method, params: msg.Params})
		handler := fs.handle
		fs.mu.Unlock()

		result, err := handler(msg.Method, msg.Params)
		if err != nil {
			_ = conn.WriteJSON(fakeBackendFrame{
				ID:    msg.ID,
				Error: &fakeBackendErr{Code: -32000, Message: err.Error()},
			})
			continue
		}
		_ = conn.WriteJSON(fakeBackendFrame{ID: msg.ID, Result: result})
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
	return NewBackend(c), ctx, fs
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

	turnID, err := backend.Prompt(ctx, "th_1", "hello")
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

	turnID, err := backend.Prompt(ctx, "th_1", "hello")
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
