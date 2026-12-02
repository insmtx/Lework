package handler

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/insmtx/lework/backend/internal/agentd/dsh"
	"github.com/insmtx/lework/backend/internal/agentd/engine"
	"github.com/insmtx/lework/backend/internal/agentd/opencode"
	"github.com/insmtx/lework/backend/internal/agentd/supervisor"
)

// The handler's DSH child listing relies on this 2-arg shape; keep the link
// explicit so a signature drift fails at compile time.
var _ ChildSessionLister = (*dsh.Backend)(nil)

// The form hooks are optional interfaces; DSH must keep satisfying them.
var _ FormLister = (*dsh.Backend)(nil)
var _ GlobalFormLister = (*dsh.Backend)(nil)
var _ FormReplier = (*dsh.Backend)(nil)

// Terminal routing relies on both the real DSH backend and the test double
// implementing the engine-facing terminal contract.
var _ opencode.TerminalBackend = (*dsh.Backend)(nil)
var _ opencode.TerminalBackend = (*fakeBackend)(nil)

// fakeBackend embeds the interface so a test only has to override the methods
// it exercises; an unexpected call panics on the nil embedded value.
type fakeBackend struct {
	engine.SessionBackend

	childCalls    int
	childParentID string
	children      []opencode.Session

	createCalls      int
	createdDirectory string
	created          opencode.Session

	forms            []opencode.FormInfo
	formsErr         error
	globalForms      []opencode.FormInfo
	globalFormsErr   error
	globalDirectory  string
	replyCalls       int
	repliedSessionID string
	repliedFormID    string
	repliedDirectory string
	repliedAnswer    map[string]any

	// terminal receives terminal lifecycle calls so pty routing can be asserted.
	terminal *fakeTerminalBackend
}

func (f *fakeBackend) CreateTerminal(
	ctx context.Context,
	sessionID string,
	req opencode.CreateTerminalRequest,
) (opencode.PersistentTerminal, error) {
	if f.terminal == nil {
		return opencode.PersistentTerminal{}, errors.New("fakeBackend: no terminal backend")
	}
	return f.terminal.CreateTerminal(ctx, sessionID, req)
}

func (f *fakeBackend) AttachTerminal(
	ctx context.Context,
	sessionID, terminalID string,
) (opencode.TerminalAttachment, error) {
	if f.terminal == nil {
		return nil, errors.New("fakeBackend: no terminal backend")
	}
	return f.terminal.AttachTerminal(ctx, sessionID, terminalID)
}

func (f *fakeBackend) CloseTerminal(ctx context.Context, sessionID, terminalID string) error {
	if f.terminal == nil {
		return errors.New("fakeBackend: no terminal backend")
	}
	return f.terminal.CloseTerminal(ctx, sessionID, terminalID)
}

func (f *fakeBackend) ListChildSessions(_ context.Context, parentID string) ([]opencode.Session, error) {
	f.childCalls++
	f.childParentID = parentID
	return f.children, nil
}

func (f *fakeBackend) CreateSession(_ context.Context, directory string) (opencode.Session, error) {
	f.createCalls++
	f.createdDirectory = directory
	return f.created, nil
}

func (f *fakeBackend) ListForms(_ context.Context, _ string) ([]opencode.FormInfo, error) {
	return f.forms, f.formsErr
}

func (f *fakeBackend) ListGlobalForms(_ context.Context, directory string) ([]opencode.FormInfo, error) {
	f.globalDirectory = directory
	return f.globalForms, f.globalFormsErr
}

func (f *fakeBackend) ReplyForm(
	_ context.Context,
	sessionID, formID, directory string,
	answer map[string]any,
) error {
	f.replyCalls++
	f.repliedSessionID = sessionID
	f.repliedFormID = formID
	f.repliedDirectory = directory
	f.repliedAnswer = answer
	return nil
}

func TestSessionEngineNameDshPrefix(t *testing.T) {
	h := New(&fakeOpenCode{}, fakeSupervisor{})
	h.AddEngine(engine.DSH, &fakeBackend{}, fakeSupervisor{})

	if got := h.sessionEngineName("session-abc"); got != engine.DSH {
		t.Fatalf("engine = %q, want %q", got, engine.DSH)
	}
	if got := h.sessionEngineName("ses_1"); got != engine.OpenCode {
		t.Fatalf("ses_ engine = %q, want %q", got, engine.OpenCode)
	}
}

func TestSessionEngineNameDshUnregistered(t *testing.T) {
	h := New(&fakeOpenCode{}, fakeSupervisor{})
	h.AddEngine(engine.Codex, &fakeBackend{}, fakeSupervisor{})

	// Without a DSH backend the prefix must not steal an OpenCode-shaped id.
	if got := h.sessionEngineName("session-abc"); got != engine.OpenCode {
		t.Fatalf("engine = %q, want %q", got, engine.OpenCode)
	}
}

func TestSessionEngineNameCodexStillWins(t *testing.T) {
	h := New(&fakeOpenCode{}, fakeSupervisor{})
	h.AddEngine(engine.DSH, &fakeBackend{}, fakeSupervisor{})
	h.AddEngine(engine.Codex, &fakeBackend{}, fakeSupervisor{})

	// A UUID has no "session-" prefix, so the Codex branch still wins.
	if got := h.sessionEngineName(testCodexSessionID); got != engine.Codex {
		t.Fatalf("engine = %q, want %q", got, engine.Codex)
	}
}

func TestSessionEngineNameOwnerCacheBeatsDshPrefix(t *testing.T) {
	h := New(&fakeOpenCode{}, fakeSupervisor{})
	h.AddEngine(engine.DSH, &fakeBackend{}, fakeSupervisor{})
	h.AddEngine(engine.Codex, &fakeBackend{}, fakeSupervisor{})
	h.owners.put("session-abc", engine.Codex)

	if got := h.sessionEngineName("session-abc"); got != engine.Codex {
		t.Fatalf("engine = %q, want cached %q", got, engine.Codex)
	}
}

func TestSessionChildrenUsesChildLister(t *testing.T) {
	oc := &fakeOpenCode{}
	dsh := &fakeBackend{children: []opencode.Session{{ID: "session-child"}}}
	h := New(oc, fakeSupervisor{})
	h.AddEngine(engine.DSH, dsh, fakeSupervisor{})

	result, err := h.Handle(context.Background(), "session.children",
		json.RawMessage(`{"session_id":"session-abc","directory":""}`))
	if err != nil {
		t.Fatal(err)
	}
	if dsh.childCalls != 1 || dsh.childParentID != "session-abc" {
		t.Fatalf("child calls = %d/%q, want 1/session-abc", dsh.childCalls, dsh.childParentID)
	}
	if oc.childrenCalls != 0 {
		t.Fatalf("opencode children calls = %d, want 0", oc.childrenCalls)
	}
	sessions, ok := result.([]opencode.Session)
	if !ok || len(sessions) != 1 || sessions[0].ID != "session-child" {
		t.Fatalf("result = %#v, want one session-child", result)
	}
}

func TestSessionChildrenConfinesDirectory(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	oc := &fakeOpenCode{}
	dsh := &fakeBackend{}
	h := New(oc, fakeSupervisor{}, WithWorkspaceRoots(root))
	h.AddEngine(engine.DSH, dsh, fakeSupervisor{})

	params, _ := json.Marshal(SessionChildrenParams{SessionID: "session-abc", Directory: outside})
	_, err := h.Handle(context.Background(), "session.children", params)
	if err == nil || !strings.Contains(err.Error(), "outside workspace_roots") {
		t.Fatalf("err = %v, want outside workspace_roots", err)
	}
	if dsh.childCalls != 0 {
		t.Fatalf("dsh child calls = %d, want 0", dsh.childCalls)
	}
	if oc.childrenCalls != 0 {
		t.Fatalf("opencode children calls = %d, want 0", oc.childrenCalls)
	}
}

func TestSessionCreateAllowsDsh(t *testing.T) {
	oc := &fakeOpenCode{}
	dsh := &fakeBackend{created: opencode.Session{ID: "session-new"}}
	h := New(oc, fakeSupervisor{})
	h.AddEngine(engine.DSH, dsh, fakeSupervisor{status: supervisor.Status{Running: true}})

	result, err := h.Handle(context.Background(), "session.create",
		json.RawMessage(`{"directory":"/work","engine":"dsh"}`))
	if err != nil {
		t.Fatal(err)
	}
	if dsh.createCalls != 1 || dsh.createdDirectory != "/work" {
		t.Fatalf("create = %d/%q, want 1//work", dsh.createCalls, dsh.createdDirectory)
	}
	session, ok := result.(opencode.Session)
	if !ok || session.ID != "session-new" || session.Engine != engine.DSH {
		t.Fatalf("result = %#v, want session-new tagged dsh", result)
	}
	if got := h.sessionEngineName("session-new"); got != engine.DSH {
		t.Fatalf("owner engine = %q, want %q", got, engine.DSH)
	}
}

func TestFormListUsesFormLister(t *testing.T) {
	oc := &fakeOpenCode{}
	backend := &fakeBackend{forms: []opencode.FormInfo{{ID: "f1", SessionID: "session-1"}}}
	h := New(oc, fakeSupervisor{})
	h.AddEngine(engine.DSH, backend, fakeSupervisor{})

	result, err := h.Handle(context.Background(), "form.list",
		json.RawMessage(`{"session_id":"session-1"}`))
	if err != nil {
		t.Fatal(err)
	}
	if oc.listFormsCalls != 0 {
		t.Fatalf("opencode list forms calls = %d, want 0", oc.listFormsCalls)
	}
	forms, ok := result.([]opencode.FormInfo)
	if !ok || len(forms) != 1 || forms[0].ID != "f1" {
		t.Fatalf("result = %#v, want one dsh form", result)
	}
}

func TestFormReplyUsesReplier(t *testing.T) {
	oc := &fakeOpenCode{}
	backend := &fakeBackend{}
	h := New(oc, fakeSupervisor{})
	h.AddEngine(engine.DSH, backend, fakeSupervisor{})

	_, err := h.Handle(context.Background(), "form.reply",
		json.RawMessage(`{"session_id":"session-1","form_id":"f1","directory":"/work/foo","answer":{"q0":"a"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if backend.replyCalls != 1 || backend.repliedSessionID != "session-1" ||
		backend.repliedFormID != "f1" || backend.repliedDirectory != "/work/foo" ||
		backend.repliedAnswer["q0"] != "a" {
		t.Fatalf("dsh reply = %d/%q/%q/%q/%#v, want forwarded args",
			backend.replyCalls, backend.repliedSessionID, backend.repliedFormID,
			backend.repliedDirectory, backend.repliedAnswer)
	}
	if oc.replyFormCalls != 0 {
		t.Fatalf("opencode reply calls = %d, want 0", oc.replyFormCalls)
	}
}

func TestFormGlobalListMergesDshWhenOpencodeFails(t *testing.T) {
	directory := t.TempDir()
	oc := &fakeOpenCode{locationFormsErr: errors.New("boom")}
	backend := &fakeBackend{globalForms: []opencode.FormInfo{{ID: "dsh-form", SessionID: "global"}}}
	h := New(oc, fakeSupervisor{})
	h.AddEngine(engine.DSH, backend, fakeSupervisor{})

	params, _ := json.Marshal(map[string]string{"directory": directory})
	result, err := h.Handle(context.Background(), "form.global_list", params)
	if err != nil {
		t.Fatal(err)
	}
	if want := resolvePath(directory); backend.globalDirectory != want {
		t.Fatalf("dsh directory = %q, want resolved %q", backend.globalDirectory, want)
	}
	forms, ok := result.([]opencode.FormInfo)
	if !ok || len(forms) != 1 || forms[0].ID != "dsh-form" {
		t.Fatalf("result = %#v, want one dsh global form", result)
	}
}

func TestFormGlobalListEmptyAndAllFail(t *testing.T) {
	errDshList := errors.New("dsh down")
	oc := &fakeOpenCode{locationFormsErr: errors.New("boom")}
	backend := &fakeBackend{globalFormsErr: errDshList}
	h := New(oc, fakeSupervisor{})
	h.AddEngine(engine.DSH, backend, fakeSupervisor{})

	result, err := h.Handle(context.Background(), "form.global_list", json.RawMessage(`{}`))
	if result != nil {
		t.Fatalf("result = %#v, want nil", result)
	}
	if !errors.Is(err, errDshList) {
		t.Fatalf("err = %v, want wrapping %v", err, errDshList)
	}
}

func TestFormGlobalListPartialListerSuccess(t *testing.T) {
	// 一个引擎返回空、另一个失败时不算全失败，不应整体报错。
	oc := &fakeOpenCode{locationFormsErr: errors.New("boom")}
	backend := &fakeBackend{}
	failing := &fakeBackend{globalFormsErr: errors.New("codex down")}
	h := New(oc, fakeSupervisor{})
	h.AddEngine(engine.DSH, backend, fakeSupervisor{})
	h.AddEngine(engine.Codex, failing, fakeSupervisor{})

	result, err := h.Handle(context.Background(), "form.global_list", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	forms, ok := result.([]opencode.FormInfo)
	if !ok || len(forms) != 0 {
		t.Fatalf("result = %#v, want empty slice", result)
	}
}

func TestFormCancelForDshIsUnsupported(t *testing.T) {
	oc := &fakeOpenCode{}
	h := New(oc, fakeSupervisor{})
	h.AddEngine(engine.DSH, &fakeBackend{}, fakeSupervisor{})

	_, err := h.Handle(context.Background(), "form.cancel",
		json.RawMessage(`{"session_id":"session-1","form_id":"f1"}`))
	if !errors.Is(err, ErrEngineUnsupported) {
		t.Fatalf("err = %v, want ErrEngineUnsupported", err)
	}
	if oc.cancelFormCalls != 0 {
		t.Fatalf("opencode cancel calls = %d, want 0", oc.cancelFormCalls)
	}
}
