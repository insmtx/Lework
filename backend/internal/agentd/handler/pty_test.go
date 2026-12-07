package handler

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/insmtx/lework/backend/internal/agentd/engine"
	"github.com/insmtx/lework/backend/internal/agentd/opencode"
	"github.com/insmtx/lework/backend/internal/agentd/protocol"
)

// fakeTerminalConn is a deterministic stand-in for the OpenCode terminal
// websocket. The handler only needs byte output, input, resize, and close.
type fakeTerminalConn struct {
	mu      sync.Mutex
	chunks  chan []byte
	readErr chan error
	written []byte
	size    opencode.TerminalSize
	closed  bool
}

func newFakeTerminalConn() *fakeTerminalConn {
	return &fakeTerminalConn{
		chunks:  make(chan []byte, 8),
		readErr: make(chan error, 1),
	}
}

func (f *fakeTerminalConn) Read(ctx context.Context) (int, []byte, error) {
	select {
	case data := <-f.chunks:
		return websocket.BinaryMessage, data, nil
	case err := <-f.readErr:
		return 0, nil, err
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}
}

func (f *fakeTerminalConn) WriteInput(_ context.Context, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.written = append(f.written, data...)
	return nil
}

func (f *fakeTerminalConn) Resize(_ context.Context, size opencode.TerminalSize) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.size = size
	return nil
}

func (f *fakeTerminalConn) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

// fakeTerminalBackend records terminal lifecycle calls so tests can assert that
// a session's terminal is created, attached and closed by its owning engine.
type fakeTerminalBackend struct {
	created       opencode.PersistentTerminal
	createErr     error
	createCalls   int
	createSession string
	createReq     opencode.CreateTerminalRequest

	attachment    opencode.TerminalAttachment
	attachErr     error
	attachCalls   int
	attachID      string
	attachSession string

	closedIDs    []string
	closeErr     error
	closeCalls   int
	closeSession string
}

var _ opencode.TerminalBackend = (*fakeTerminalBackend)(nil)

func (f *fakeTerminalBackend) CreateTerminal(
	_ context.Context,
	sessionID string,
	req opencode.CreateTerminalRequest,
) (opencode.PersistentTerminal, error) {
	f.createCalls++
	f.createSession = sessionID
	f.createReq = req
	return f.created, f.createErr
}

func (f *fakeTerminalBackend) AttachTerminal(
	_ context.Context,
	sessionID, terminalID string,
) (opencode.TerminalAttachment, error) {
	f.attachCalls++
	f.attachSession = sessionID
	f.attachID = terminalID
	return f.attachment, f.attachErr
}

func (f *fakeTerminalBackend) CloseTerminal(_ context.Context, sessionID, terminalID string) error {
	f.closeCalls++
	f.closeSession = sessionID
	f.closedIDs = append(f.closedIDs, terminalID)
	return f.closeErr
}

func TestPTYPumpEmitsOutputAndExit(t *testing.T) {
	manager := newPTYManager(make(chan protocol.Event, ptyEventBuffer))
	conn := newFakeTerminalConn()
	backend := &fakeTerminalBackend{}
	session := &terminalSession{id: "pty_1", sessionID: "ses_1", conn: conn, backend: backend}
	manager.add(session)

	ctx, cancel := context.WithCancel(context.Background())
	go manager.pump(ctx, session)

	conn.chunks <- []byte("hello")
	event := receivePTYEvent(t, manager.events)
	if event.Type != "pty.output" || event.SessionID != "ses_1" {
		t.Fatalf("event = %#v", event)
	}
	var output struct {
		PTYID string `json:"pty_id"`
		Data  string `json:"data"`
	}
	if err := json.Unmarshal(event.Data, &output); err != nil {
		t.Fatal(err)
	}
	decoded, err := base64.StdEncoding.DecodeString(output.Data)
	if err != nil || string(decoded) != "hello" || output.PTYID != "pty_1" {
		t.Fatalf("output = %#v err=%v", output, err)
	}

	cancel()
	exit := receivePTYEvent(t, manager.events)
	if exit.Type != "pty.exit" {
		t.Fatalf("exit event = %#v", exit)
	}
	if !conn.closed || backend.closeCalls != 1 {
		t.Fatalf("closed=%v closeCalls=%d", conn.closed, backend.closeCalls)
	}
}

func TestPTYEventsBufferFullClosesTerminal(t *testing.T) {
	manager := newPTYManager(make(chan protocol.Event, ptyEventBuffer))
	manager.events = make(chan protocol.Event)
	conn := newFakeTerminalConn()
	backend := &fakeTerminalBackend{}
	session := &terminalSession{id: "pty_1", sessionID: "ses_1", conn: conn, backend: backend}
	manager.add(session)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go manager.pump(ctx, session)

	conn.chunks <- []byte("hello")
	// A full queue must not block the pump; the terminal is closed instead.
	if !eventually(t, func() bool {
		manager.mu.Lock()
		_, ok := manager.terminals["pty_1"]
		manager.mu.Unlock()
		return !ok
	}) {
		t.Fatal("terminal was not closed after the event buffer filled")
	}
}

func TestPTYCloseAll(t *testing.T) {
	manager := newPTYManager(make(chan protocol.Event, ptyEventBuffer))
	conn := newFakeTerminalConn()
	backend := &fakeTerminalBackend{}
	manager.add(&terminalSession{id: "pty_1", sessionID: "ses_1", conn: conn, backend: backend})
	manager.add(&terminalSession{id: "pty_2", sessionID: "ses_2", conn: newFakeTerminalConn(), backend: backend})

	manager.closeAll()
	if !conn.closed || backend.closeCalls != 2 {
		t.Fatalf("closed=%v closeCalls=%d", conn.closed, backend.closeCalls)
	}
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if len(manager.terminals) != 0 {
		t.Fatalf("terminals = %d", len(manager.terminals))
	}
}

func TestPtyWriteRoutesToOwningBackend(t *testing.T) {
	root := t.TempDir()
	ocTB := &fakeTerminalBackend{}
	dshConn := newFakeTerminalConn()
	dshTB := &fakeTerminalBackend{
		created:    opencode.PersistentTerminal{ID: "pty_dsh"},
		attachment: dshConn,
	}
	h := New(&fakeOpenCode{}, fakeSupervisor{}, WithWorkspaceRoots(root))
	h.openCodeTerminals = ocTB
	h.AddEngine(engine.DSH, &fakeBackend{terminal: dshTB}, fakeSupervisor{})

	createParams, _ := json.Marshal(PTYCreateParams{SessionID: "session-abc", Directory: root})
	result, err := h.Handle(context.Background(), "pty.create", createParams)
	if err != nil {
		t.Fatal(err)
	}
	terminal, ok := result.(opencode.PersistentTerminal)
	if !ok || terminal.ID != "pty_dsh" {
		t.Fatalf("result = %#v", result)
	}
	if dshTB.createCalls != 1 || dshTB.createSession != "session-abc" {
		t.Fatalf("dsh create = %d/%q, want 1/session-abc", dshTB.createCalls, dshTB.createSession)
	}

	attachParams, _ := json.Marshal(PTYIDParams{PTYID: "pty_dsh"})
	if _, err := h.Handle(context.Background(), "pty.attach", attachParams); err != nil {
		t.Fatal(err)
	}

	writeParams, _ := json.Marshal(PTYWriteParams{
		PTYID: "pty_dsh",
		Data:  base64.StdEncoding.EncodeToString([]byte("hi")),
	})
	if _, err := h.Handle(context.Background(), "pty.write", writeParams); err != nil {
		t.Fatal(err)
	}
	if string(dshConn.written) != "hi" {
		t.Fatalf("dsh written = %q", dshConn.written)
	}
	if ocTB.createCalls != 0 || ocTB.attachCalls != 0 {
		t.Fatalf("opencode create/attach = %d/%d, want 0/0", ocTB.createCalls, ocTB.attachCalls)
	}
	h.ClosePTYs()
}

func TestPtyCloseUsesOwningBackend(t *testing.T) {
	root := t.TempDir()
	ocTB := &fakeTerminalBackend{}
	dshTB := &fakeTerminalBackend{
		created:    opencode.PersistentTerminal{ID: "pty_dsh"},
		attachment: newFakeTerminalConn(),
	}
	h := New(&fakeOpenCode{}, fakeSupervisor{}, WithWorkspaceRoots(root))
	h.openCodeTerminals = ocTB
	h.AddEngine(engine.DSH, &fakeBackend{terminal: dshTB}, fakeSupervisor{})

	createParams, _ := json.Marshal(PTYCreateParams{SessionID: "session-abc", Directory: root})
	if _, err := h.Handle(context.Background(), "pty.create", createParams); err != nil {
		t.Fatal(err)
	}
	attachParams, _ := json.Marshal(PTYIDParams{PTYID: "pty_dsh"})
	if _, err := h.Handle(context.Background(), "pty.attach", attachParams); err != nil {
		t.Fatal(err)
	}
	if dshTB.attachSession != "session-abc" {
		t.Fatalf("dsh attach session = %q, want session-abc", dshTB.attachSession)
	}

	closeParams, _ := json.Marshal(PTYIDParams{PTYID: "pty_dsh"})
	if _, err := h.Handle(context.Background(), "pty.close", closeParams); err != nil {
		t.Fatal(err)
	}
	if len(dshTB.closedIDs) != 1 || dshTB.closedIDs[0] != "pty_dsh" {
		t.Fatalf("dsh closed = %#v, want pty_dsh", dshTB.closedIDs)
	}
	if dshTB.closeSession != "session-abc" {
		t.Fatalf("dsh close session = %q, want session-abc", dshTB.closeSession)
	}
	if ocTB.closeCalls != 0 {
		t.Fatalf("opencode closeCalls = %d, want 0", ocTB.closeCalls)
	}
}

func receivePTYEvent(t *testing.T, events <-chan protocol.Event) protocol.Event {
	t.Helper()
	select {
	case event := <-events:
		return event
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for PTY event")
		return protocol.Event{}
	}
}

func eventually(t *testing.T, condition func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}
