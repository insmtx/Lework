package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// fakeCodexServer is an in-process app-server. It accepts sequential
// connections so a test can drop one and observe the client reconnecting
// without tearing down the listener.
type fakeCodexServer struct {
	t     *testing.T
	token string
	srv   *httptest.Server

	connectedCh chan int
	initCh      chan json.RawMessage
	replyCh     chan fakeReply

	mu         sync.Mutex
	nextConnID int
	active     *websocket.Conn
	conns      map[*websocket.Conn]struct{}
	initDelay  time.Duration
	initCounts map[int]int
	initDone   map[int]bool
	violations []string
	writeM     sync.Mutex
}

type fakeReply struct {
	ID     json.RawMessage
	Result json.RawMessage
}

type testFrame struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params any             `json:"params,omitempty"`
	Result any             `json:"result,omitempty"`
}

func newFakeCodexServer(t *testing.T, token string) *fakeCodexServer {
	fs := &fakeCodexServer{
		t:           t,
		token:       token,
		connectedCh: make(chan int, 16),
		initCh:      make(chan json.RawMessage, 16),
		replyCh:     make(chan fakeReply, 16),
		conns:       make(map[*websocket.Conn]struct{}),
		initCounts:  make(map[int]int),
		initDone:    make(map[int]bool),
	}
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	fs.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token != "" && r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		fs.mu.Lock()
		fs.nextConnID++
		id := fs.nextConnID
		fs.active = conn
		fs.conns[conn] = struct{}{}
		fs.mu.Unlock()
		select {
		case fs.connectedCh <- id:
		default:
		}
		go fs.serve(conn, id)
	}))
	t.Cleanup(func() {
		fs.mu.Lock()
		for conn := range fs.conns {
			_ = conn.Close()
		}
		fs.mu.Unlock()
		fs.srv.Close()
	})
	return fs
}

func (fs *fakeCodexServer) URL() string {
	return "ws" + strings.TrimPrefix(fs.srv.URL, "http")
}

func (fs *fakeCodexServer) setInitDelay(d time.Duration) {
	fs.mu.Lock()
	fs.initDelay = d
	fs.mu.Unlock()
}

func (fs *fakeCodexServer) initCount(connID int) int {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return fs.initCounts[connID]
}

func (fs *fakeCodexServer) firstViolation() string {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.violations) == 0 {
		return ""
	}
	return fs.violations[0]
}

func (fs *fakeCodexServer) serve(conn *websocket.Conn, connID int) {
	defer func() {
		fs.mu.Lock()
		delete(fs.conns, conn)
		if fs.active == conn {
			fs.active = nil
		}
		fs.mu.Unlock()
		_ = conn.Close()
	}()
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
		switch msg.Method {
		case "initialize":
			fs.mu.Lock()
			fs.initCounts[connID]++
			delay := fs.initDelay
			fs.mu.Unlock()
			select {
			case fs.initCh <- msg.ID:
			default:
			}
			// Respond asynchronously so the read loop keeps processing frames
			// while the handshake is still pending; that is what lets a test
			// detect a request that overtakes initialize.
			go fs.completeInitialize(conn, connID, msg.ID, delay)
		case "echo":
			fs.noteRequest(connID, msg.Method)
			var params struct {
				Value string `json:"value"`
			}
			_ = json.Unmarshal(msg.Params, &params)
			fs.write(conn, testFrame{ID: msg.ID, Result: params})
		case "":
			fs.replyCh <- fakeReply{ID: msg.ID, Result: msg.Result}
		default:
			fs.noteRequest(connID, msg.Method)
		}
	}
}

func (fs *fakeCodexServer) completeInitialize(
	conn *websocket.Conn, connID int, id json.RawMessage, delay time.Duration,
) {
	if delay > 0 {
		time.Sleep(delay)
	}
	// Mark the handshake complete before the response is readable: anything
	// the client sends after receiving it is legitimate.
	fs.mu.Lock()
	fs.initDone[connID] = true
	fs.mu.Unlock()
	fs.write(conn, testFrame{ID: id, Result: struct{}{}})
}

func (fs *fakeCodexServer) noteRequest(connID int, method string) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if !fs.initDone[connID] {
		fs.violations = append(fs.violations,
			fmt.Sprintf("%s on conn %d before initialize response", method, connID))
	}
}

func (fs *fakeCodexServer) write(conn *websocket.Conn, frame testFrame) {
	fs.writeM.Lock()
	defer fs.writeM.Unlock()
	_ = conn.WriteJSON(frame)
}

// send writes a frame on the active connection. Tests call it after the
// initial client request has been acknowledged, so active is set.
func (fs *fakeCodexServer) send(frame testFrame) {
	fs.mu.Lock()
	conn := fs.active
	fs.mu.Unlock()
	if conn != nil {
		fs.write(conn, frame)
	}
}

func (fs *fakeCodexServer) dropActive() {
	fs.mu.Lock()
	conn := fs.active
	fs.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
}

func TestClientRPCNotifyApproveReconnect(t *testing.T) {
	fs := newFakeCodexServer(t, "secret")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	c, err := Dial(ctx, fs.URL(), "secret")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	c.reconnectInitial.Store(int64(10 * time.Millisecond))

	notes, err := c.Subscribe(ctx)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	requests := make(chan ServerRequest, 4)
	c.OnServerRequest(func(req ServerRequest) { requests <- req })

	if err := c.Initialize(ctx); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	select {
	case <-fs.initCh:
	case <-time.After(time.Second):
		t.Fatal("server never received initialize")
	}

	var echo struct {
		Value string `json:"value"`
	}
	if err := c.Call(ctx, "echo", struct {
		Value string `json:"value"`
	}{Value: "hello"}, &echo); err != nil {
		t.Fatalf("call echo: %v", err)
	}
	if echo.Value != "hello" {
		t.Fatalf("echo value = %q, want hello", echo.Value)
	}

	fs.send(testFrame{Method: "turn/started", Params: map[string]string{"threadId": "t1"}})
	select {
	case note := <-notes:
		if note.Method != "turn/started" {
			t.Fatalf("notification method = %q, want turn/started", note.Method)
		}
	case <-time.After(time.Second):
		t.Fatal("subscriber did not receive notification")
	}

	fs.send(testFrame{
		ID:     json.RawMessage("4242"),
		Method: "item/commandExecution/requestApproval",
		Params: map[string]string{"threadId": "t1", "command": "ls"},
	})
	var req ServerRequest
	select {
	case req = <-requests:
	case <-time.After(time.Second):
		t.Fatal("server request callback did not fire")
	}
	if req.ID != "4242" {
		t.Fatalf("server request id = %q, want 4242", req.ID)
	}
	if err := req.Reply(map[string]string{"decision": "accept"}); err != nil {
		t.Fatalf("reply: %v", err)
	}
	select {
	case reply := <-fs.replyCh:
		// A numeric id must stay numeric: a quoted string would serialize as
		// `"4242"` and app-server would not match the pending request.
		if string(reply.ID) != "4242" {
			t.Fatalf("reply id = %s, want numeric 4242", reply.ID)
		}
	case <-time.After(time.Second):
		t.Fatal("server never received the reply")
	}

	fs.dropActive()
	select {
	case <-fs.initCh:
	case <-time.After(time.Second):
		t.Fatal("client did not reconnect and re-initialize within 1s")
	}
	if err := c.Call(ctx, "echo", struct {
		Value string `json:"value"`
	}{Value: "again"}, &echo); err != nil {
		t.Fatalf("call after reconnect: %v", err)
	}
	if echo.Value != "again" {
		t.Fatalf("echo after reconnect = %q, want again", echo.Value)
	}
}

// TestClientRequestsWaitForInitializeAfterReconnect proves that a Call issued
// right after the socket is re-established is not written until initialize has
// completed. The fake delays the initialize response, so an ungated request
// would be processed (and recorded as a violation) during that window.
func TestClientRequestsWaitForInitializeAfterReconnect(t *testing.T) {
	fs := newFakeCodexServer(t, "")
	fs.setInitDelay(150 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	c, err := Dial(ctx, fs.URL(), "")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	c.reconnectInitial.Store(int64(10 * time.Millisecond))

	if err := c.Initialize(ctx); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	// Dial and Initialize each complete one connection; drain its id.
	select {
	case <-fs.connectedCh:
	case <-time.After(time.Second):
		t.Fatal("no initial connection")
	}

	fs.dropActive()
	select {
	case <-fs.connectedCh:
	case <-time.After(time.Second):
		t.Fatal("client did not reconnect")
	}

	var echo struct {
		Value string `json:"value"`
	}
	if err := c.Call(ctx, "echo", struct {
		Value string `json:"value"`
	}{Value: "gated"}, &echo); err != nil {
		t.Fatalf("call after reconnect: %v", err)
	}
	if echo.Value != "gated" {
		t.Fatalf("echo after reconnect = %q, want gated", echo.Value)
	}
	if violation := fs.firstViolation(); violation != "" {
		t.Fatalf("request overtook initialize: %s", violation)
	}
}

// TestClientInitializeOncePerConnection covers the startup race: the first
// socket dies before the owner calls Initialize, so the supervisor handshakes
// on the replacement while the owner's late Initialize also arrives. Exactly
// one initialize must reach the new connection.
func TestClientInitializeOncePerConnection(t *testing.T) {
	fs := newFakeCodexServer(t, "")
	fs.setInitDelay(100 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	c, err := Dial(ctx, fs.URL(), "")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	c.reconnectInitial.Store(int64(10 * time.Millisecond))

	select {
	case <-fs.connectedCh:
	case <-time.After(time.Second):
		t.Fatal("no initial connection")
	}

	// Drop before the owner ever calls Initialize.
	fs.dropActive()

	// This races the supervisor's automatic handshake on the new socket.
	if err := c.Initialize(ctx); err != nil {
		t.Fatalf("initialize: %v", err)
	}

	var connID int
	select {
	case connID = <-fs.connectedCh:
	case <-time.After(time.Second):
		t.Fatal("client did not reconnect")
	}
	if got := fs.initCount(connID); got != 1 {
		t.Fatalf("initialize count on reconnected conn = %d, want 1", got)
	}

	if err := c.Initialize(ctx); err != nil {
		t.Fatalf("second initialize: %v", err)
	}
	if got := fs.initCount(connID); got != 1 {
		t.Fatalf("initialize count after repeat Initialize = %d, want 1", got)
	}
}

func TestClientConcurrentCalls(t *testing.T) {
	fs := newFakeCodexServer(t, "")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	c, err := Dial(ctx, fs.URL(), "")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	if err := c.Initialize(ctx); err != nil {
		t.Fatalf("initialize: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			var echo struct {
				Value string `json:"value"`
			}
			want := string(rune('a' + i))
			if err := c.Call(ctx, "echo", struct {
				Value string `json:"value"`
			}{Value: want}, &echo); err != nil {
				t.Errorf("call %d: %v", i, err)
				return
			}
			if echo.Value != want {
				t.Errorf("call %d echo = %q, want %q", i, echo.Value, want)
			}
		}(i)
	}
	wg.Wait()
}

func TestClientSubscribeKeepsNewerSubscriber(t *testing.T) {
	fs := newFakeCodexServer(t, "")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	c, err := Dial(ctx, fs.URL(), "")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()

	oldCtx, oldCancel := context.WithCancel(ctx)
	defer oldCancel()
	newCtx, newCancel := context.WithCancel(ctx)
	defer newCancel()

	oldNotes, err := c.Subscribe(oldCtx)
	if err != nil {
		t.Fatalf("subscribe old: %v", err)
	}
	_ = oldNotes
	newNotes, err := c.Subscribe(newCtx)
	if err != nil {
		t.Fatalf("subscribe new: %v", err)
	}

	oldCancel()
	// Give the generation-guarded cleanup a chance to run; cancellation must
	// not take the newer subscriber with it either way.
	time.Sleep(20 * time.Millisecond)

	fs.send(testFrame{Method: "turn/completed", Params: map[string]string{"threadId": "t1"}})
	select {
	case note := <-newNotes:
		if note.Method != "turn/completed" {
			t.Fatalf("notification method = %q, want turn/completed", note.Method)
		}
	case <-time.After(time.Second):
		t.Fatal("newer subscriber was removed when the older one was canceled")
	}
}

// TestCallNotReadyFailsFast proves a request made before the handshake finishes
// gives up after readinessTimeout instead of blocking the serial handler.
func TestCallNotReadyFailsFast(t *testing.T) {
	old := readinessTimeout
	readinessTimeout = 50 * time.Millisecond
	t.Cleanup(func() { readinessTimeout = old })

	fs := newFakeCodexServer(t, "")
	fs.setInitDelay(5 * time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	c, err := Dial(ctx, fs.URL(), "")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()

	start := time.Now()
	err = c.Call(ctx, "echo", struct {
		Value string `json:"value"`
	}{Value: "x"}, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("call err = %v, want deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("call took %v, want fast failure", elapsed)
	}
}

// TestReplyNotReadyFailsFastKeepsID proves a reply that cannot be written keeps
// its server id, so it can be retried once the engine is back.
func TestReplyNotReadyFailsFastKeepsID(t *testing.T) {
	old := readinessTimeout
	readinessTimeout = 50 * time.Millisecond
	t.Cleanup(func() { readinessTimeout = old })

	fs := newFakeCodexServer(t, "")
	fs.setInitDelay(5 * time.Second)

	c, err := Dial(context.Background(), fs.URL(), "")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()

	c.serverIDs["1"] = json.RawMessage("1")
	err = c.Reply("1", map[string]string{"decision": "accept"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("reply err = %v, want deadline exceeded", err)
	}
	if _, ok := c.serverIDs["1"]; !ok {
		t.Fatal("server id was deleted after a failed write")
	}
}
