package handler

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/insmtx/lework/backend/internal/agentd/engine"
	"github.com/insmtx/lework/backend/internal/agentd/opencode"
	"github.com/insmtx/lework/backend/internal/agentd/supervisor"
)

// testCodexSessionID is UUID-shaped: no "ses_" prefix and hyphens at
// 8/13/18/23, which is how the handler classifies an unknown Codex thread.
const testCodexSessionID = "123e4567-e89b-12d3-a456-426614174000"

func rawJSON(s string) json.RawMessage { return json.RawMessage(s) }

func TestEngineSessionListMergesInFixedOrder(t *testing.T) {
	oc := &fakeOpenCode{sessions: []opencode.Session{{ID: "ses_1"}}}
	cx := &fakeOpenCode{sessions: []opencode.Session{{ID: testCodexSessionID, Engine: ""}}}
	h := New(oc, fakeSupervisor{})
	h.AddEngine(engine.Codex, cx, fakeSupervisor{})

	result, err := h.Handle(context.Background(), "session.list", nil)
	if err != nil {
		t.Fatal(err)
	}
	sessions, ok := result.([]opencode.Session)
	if !ok {
		t.Fatalf("result type = %T, want []opencode.Session", result)
	}
	if len(sessions) != 2 {
		t.Fatalf("sessions = %#v, want 2", sessions)
	}
	if sessions[0].ID != "ses_1" || sessions[0].Engine != engine.OpenCode {
		t.Fatalf("first session = %#v, want ses_1 tagged opencode", sessions[0])
	}
	if sessions[1].ID != testCodexSessionID || sessions[1].Engine != engine.Codex {
		t.Fatalf("second session = %#v, want %s tagged codex", sessions[1], testCodexSessionID)
	}
}

func TestEngineSessionListRequiresEveryEngineToFail(t *testing.T) {
	ocErr := errors.New("opencode down")
	cxErr := errors.New("codex down")
	oc := &fakeOpenCode{sessions: []opencode.Session{{ID: "ses_1"}}}
	cx := &fakeOpenCode{listErr: cxErr}
	h := New(oc, fakeSupervisor{})
	h.AddEngine(engine.Codex, cx, fakeSupervisor{})

	result, err := h.Handle(context.Background(), "session.list", nil)
	if err != nil {
		t.Fatalf("partial failure returned error: %v", err)
	}
	if sessions := result.([]opencode.Session); len(sessions) != 1 || sessions[0].ID != "ses_1" {
		t.Fatalf("sessions = %#v, want only the opencode result", result)
	}

	oc.listErr = ocErr
	result, err = h.Handle(context.Background(), "session.list", nil)
	if !errors.Is(err, ocErr) || !errors.Is(err, cxErr) {
		t.Fatalf("err = %v, want both engine failures joined", err)
	}
	if sessions, ok := result.([]opencode.Session); ok && len(sessions) != 0 {
		t.Fatalf("result = %#v, want no sessions when every engine fails", sessions)
	}
}

func TestEngineSessionListReturnsNonNilSlice(t *testing.T) {
	h := New(&fakeOpenCode{}, fakeSupervisor{})
	result, err := h.Handle(context.Background(), "session.list", nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.([]opencode.Session) == nil {
		t.Fatal("session.list must serialize as [] rather than null")
	}
}

func TestEngineSessionShapeRouting(t *testing.T) {
	ctx := context.Background()
	oc := &fakeOpenCode{}
	cx := &fakeOpenCode{}
	h := New(oc, fakeSupervisor{})
	h.AddEngine(engine.Codex, cx, fakeSupervisor{})

	if _, err := h.Handle(ctx, "session.prompt",
		rawJSON(`{"session_id":"ses_1","text":"hi","idempotency_key":"k1"}`)); err != nil {
		t.Fatal(err)
	}
	if oc.prompts != 1 || cx.prompts != 0 {
		t.Fatalf("ses_ prompt = %d/%d, want 1/0", oc.prompts, cx.prompts)
	}

	if _, err := h.Handle(ctx, "session.prompt",
		rawJSON(`{"session_id":"`+testCodexSessionID+`","text":"hi","idempotency_key":"k2"}`)); err != nil {
		t.Fatal(err)
	}
	if cx.prompts != 1 || oc.prompts != 1 {
		t.Fatalf("uuid prompt = %d/%d, want 1/1", oc.prompts, cx.prompts)
	}

	if _, err := h.Handle(ctx, "session.messages",
		rawJSON(`{"session_id":"`+testCodexSessionID+`"}`)); err != nil {
		t.Fatal(err)
	}
	if cx.messagesCalls != 1 || oc.messagesCalls != 0 {
		t.Fatalf("messages = %d/%d, want 1/0", cx.messagesCalls, oc.messagesCalls)
	}

	if _, err := h.Handle(ctx, "session.rename",
		rawJSON(`{"session_id":"`+testCodexSessionID+`","title":"t"}`)); err != nil {
		t.Fatal(err)
	}
	if cx.renameCalls != 1 || oc.renameCalls != 0 {
		t.Fatalf("rename = %d/%d, want 1/0", cx.renameCalls, oc.renameCalls)
	}

	if _, err := h.Handle(ctx, "session.delete",
		rawJSON(`{"session_id":"`+testCodexSessionID+`"}`)); err != nil {
		t.Fatal(err)
	}
	if cx.deleteCalls != 1 || oc.deleteCalls != 0 {
		t.Fatalf("delete = %d/%d, want 1/0", cx.deleteCalls, oc.deleteCalls)
	}

	if _, err := h.Handle(ctx, "session.interrupt",
		rawJSON(`{"session_id":"`+testCodexSessionID+`"}`)); err != nil {
		t.Fatal(err)
	}
	if cx.interruptCalls != 1 || oc.interruptCalls != 0 {
		t.Fatalf("interrupt = %d/%d, want 1/0", cx.interruptCalls, oc.interruptCalls)
	}

	diff, _ := json.Marshal(SessionDiffParams{SessionID: testCodexSessionID, Directory: "/work"})
	if _, err := h.Handle(ctx, "session.diff", diff); err != nil {
		t.Fatal(err)
	}
	if cx.diffCalls != 1 || oc.diffCalls != 0 {
		t.Fatalf("diff = %d/%d, want 1/0", cx.diffCalls, oc.diffCalls)
	}
}

func TestEngineOwnersCacheOverridesShape(t *testing.T) {
	ctx := context.Background()
	oc := &fakeOpenCode{}
	cx := &fakeOpenCode{sessions: []opencode.Session{{ID: "ses_codex"}}}
	h := New(oc, fakeSupervisor{})
	h.AddEngine(engine.Codex, cx, fakeSupervisor{})

	if _, err := h.Handle(ctx, "session.list", nil); err != nil {
		t.Fatal(err)
	}
	// "ses_codex" looks like OpenCode by shape, but session.list remembered it
	// as a Codex thread, and the owners cache wins.
	if _, err := h.Handle(ctx, "session.prompt",
		rawJSON(`{"session_id":"ses_codex","text":"hi","idempotency_key":"k1"}`)); err != nil {
		t.Fatal(err)
	}
	if cx.prompts != 1 || oc.prompts != 0 {
		t.Fatalf("prompt = %d/%d, want codex 1 / opencode 0", oc.prompts, cx.prompts)
	}
}

func TestEngineSessionCreateRoutesEngine(t *testing.T) {
	ctx := context.Background()
	oc := &fakeOpenCode{createSession: opencode.Session{ID: "ses_new"}}
	cx := &fakeOpenCode{createSession: opencode.Session{ID: "thread-new"}}
	h := New(oc, fakeSupervisor{})
	h.AddEngine(engine.Codex, cx, fakeSupervisor{status: supervisor.Status{Running: true}})

	if _, err := h.Handle(ctx, "session.create", rawJSON(`{"directory":"/work"}`)); err != nil {
		t.Fatal(err)
	}
	if oc.createCalls != 1 || cx.createCalls != 0 {
		t.Fatalf("default create = %d/%d, want 1/0", oc.createCalls, cx.createCalls)
	}

	result, err := h.Handle(ctx, "session.create", rawJSON(`{"directory":"/work"}`))
	if err != nil {
		t.Fatal(err)
	}
	if session := result.(opencode.Session); session.Engine != engine.OpenCode {
		t.Fatalf("created session engine = %q, want opencode", session.Engine)
	}

	if _, err := h.Handle(ctx, "session.create",
		rawJSON(`{"directory":"/work","engine":"opencode"}`)); err != nil {
		t.Fatal(err)
	}
	if oc.createCalls != 3 || cx.createCalls != 0 {
		t.Fatalf("opencode create = %d/%d, want 3/0", oc.createCalls, cx.createCalls)
	}

	result, err = h.Handle(ctx, "session.create",
		rawJSON(`{"directory":"/work","engine":"codex"}`))
	if err != nil {
		t.Fatal(err)
	}
	if cx.createCalls != 1 || oc.createCalls != 3 {
		t.Fatalf("codex create = %d/%d, want 1/3", cx.createCalls, oc.createCalls)
	}
	if session := result.(opencode.Session); session.ID != "thread-new" || session.Engine != engine.Codex {
		t.Fatalf("result = %#v, want thread-new tagged codex", result)
	}

	// The created thread is remembered even though its id is neither ses_ nor
	// UUID-shaped.
	if _, err := h.Handle(ctx, "session.prompt",
		rawJSON(`{"session_id":"thread-new","text":"hi","idempotency_key":"k1"}`)); err != nil {
		t.Fatal(err)
	}
	if cx.prompts != 1 || oc.prompts != 0 {
		t.Fatalf("created thread routed to %d/%d, want codex", oc.prompts, cx.prompts)
	}

	if _, err := h.Handle(ctx, "session.create",
		rawJSON(`{"directory":"/work","engine":"bogus"}`)); err == nil {
		t.Fatal("unknown engine was accepted")
	}

	noCodex := New(&fakeOpenCode{}, fakeSupervisor{})
	if _, err := noCodex.Handle(ctx, "session.create",
		rawJSON(`{"directory":"/work","engine":"codex"}`)); err == nil {
		t.Fatal("codex create was accepted without a codex backend")
	}
}

func TestEngineSessionCreateRejectsStoppedEngine(t *testing.T) {
	ctx := context.Background()
	oc := &fakeOpenCode{createSession: opencode.Session{ID: "ses_new"}}
	cx := &fakeOpenCode{createSession: opencode.Session{ID: "thread-new"}}
	h := New(oc, fakeSupervisor{})
	h.AddEngine(engine.Codex, cx, fakeSupervisor{})

	_, err := h.Handle(ctx, "session.create", rawJSON(`{"directory":"/work","engine":"codex"}`))
	if !errors.Is(err, ErrEngineNotRunning) {
		t.Fatalf("err = %v, want ErrEngineNotRunning", err)
	}
	if cx.createCalls != 0 {
		t.Fatalf("codex create calls = %d, want 0", cx.createCalls)
	}

	// OpenCode keeps the legacy behavior: create is attempted even when its
	// supervisor is not running.
	if _, err := h.Handle(ctx, "session.create",
		rawJSON(`{"directory":"/work","engine":"opencode"}`)); err != nil {
		t.Fatalf("opencode create with stopped supervisor: %v", err)
	}
	if oc.createCalls != 1 {
		t.Fatalf("opencode create calls = %d, want 1", oc.createCalls)
	}
}

func TestEnginePTYCreateRejectsCodex(t *testing.T) {
	oc := &fakeOpenCode{}
	cx := &fakeOpenCode{}
	h := New(oc, fakeSupervisor{})
	h.AddEngine(engine.Codex, cx, fakeSupervisor{})

	params, _ := json.Marshal(PTYCreateParams{SessionID: testCodexSessionID, Directory: "/work"})
	if _, err := h.Handle(context.Background(), "pty.create", params); !errors.Is(err, ErrEngineUnsupported) {
		t.Fatalf("err = %v, want ErrEngineUnsupported", err)
	}
	if oc.createTerminalCalls != 0 {
		t.Fatalf("opencode terminal calls = %d, want 0", oc.createTerminalCalls)
	}
}

func TestEngineFormListAndChildrenRejectCodex(t *testing.T) {
	ctx := context.Background()
	oc := &fakeOpenCode{}
	h := New(oc, fakeSupervisor{})
	h.AddEngine(engine.Codex, &fakeOpenCode{}, fakeSupervisor{})

	forms, err := h.Handle(ctx, "form.list",
		rawJSON(`{"session_id":"`+testCodexSessionID+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if list := forms.([]opencode.FormInfo); list == nil || len(list) != 0 {
		t.Fatalf("forms = %#v, want non-nil empty", forms)
	}
	if oc.listFormsCalls != 0 {
		t.Fatalf("opencode form calls = %d, want 0", oc.listFormsCalls)
	}

	children, err := h.Handle(ctx, "session.children",
		rawJSON(`{"session_id":"`+testCodexSessionID+`","directory":"/work"}`))
	if err != nil {
		t.Fatal(err)
	}
	if list := children.([]opencode.Session); list == nil || len(list) != 0 {
		t.Fatalf("children = %#v, want non-nil empty", children)
	}
	if oc.childrenCalls != 0 {
		t.Fatalf("opencode children calls = %d, want 0", oc.childrenCalls)
	}
}

func TestEnginePermissionListMergesEngines(t *testing.T) {
	ctx := context.Background()
	oc := &fakeOpenCode{permissions: []opencode.PermissionRequest{
		{ID: "per_1", SessionID: "ses_1"},
	}}
	cx := &fakeOpenCode{permissions: []opencode.PermissionRequest{
		{ID: "per_2", SessionID: testCodexSessionID},
	}}
	h := New(oc, fakeSupervisor{})
	h.AddEngine(engine.Codex, cx, fakeSupervisor{})

	all, err := h.Handle(ctx, "permission.list", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := all.([]opencode.PermissionRequest); len(got) != 2 {
		t.Fatalf("permissions = %#v, want both engines", got)
	}

	filtered, err := h.Handle(ctx, "permission.list", rawJSON(`{"session_id":"ses_1"}`))
	if err != nil {
		t.Fatal(err)
	}
	got := filtered.([]opencode.PermissionRequest)
	if len(got) != 1 || got[0].ID != "per_1" {
		t.Fatalf("filtered = %#v, want only per_1", got)
	}

	// One failing engine does not hide the other's approvals.
	cx.permissionsErr = errors.New("codex down")
	if _, err := h.Handle(ctx, "permission.list", nil); err != nil {
		t.Fatalf("partial failure returned error: %v", err)
	}
}

func TestEngineLifecycleAndList(t *testing.T) {
	ctx := context.Background()
	ocCalls := &fakeSupervisorCalls{}
	cxCalls := &fakeSupervisorCalls{}
	ocSup := fakeSupervisor{
		status: supervisor.Status{Running: true, Mode: "managed", BaseURL: "http://127.0.0.1:4096"},
		calls:  ocCalls,
	}
	cxSup := fakeSupervisor{
		status: supervisor.Status{Running: false, Mode: "attached", BaseURL: "ws://127.0.0.1:4097", Error: "last failure"},
		calls:  cxCalls,
	}
	h := New(&fakeOpenCode{}, ocSup)
	h.AddEngine(engine.Codex, &fakeOpenCode{}, cxSup)

	result, err := h.Handle(ctx, "engine.list", nil)
	if err != nil {
		t.Fatal(err)
	}
	list, ok := result.(map[string]EngineStatus)
	if !ok {
		t.Fatalf("result type = %T, want map[string]EngineStatus", result)
	}
	if len(list) != 2 {
		t.Fatalf("engine.list = %#v, want two engines", list)
	}
	if got := list[engine.OpenCode]; !got.Running || got.BaseURL != "http://127.0.0.1:4096" {
		t.Fatalf("opencode status = %#v", got)
	}
	if got := list[engine.Codex]; got.Running || got.Error != "last failure" {
		t.Fatalf("codex status = %#v, want stopped with error", got)
	}

	result, err = h.Handle(ctx, "engine.status", rawJSON(`{"engine":"codex"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := result.(EngineStatus); got.Running || got.Error != "last failure" || got.BaseURL != "ws://127.0.0.1:4097" {
		t.Fatalf("codex engine.status = %#v", got)
	}

	result, err = h.Handle(ctx, "engine.start", rawJSON(`{"engine":"codex"}`))
	if err != nil {
		t.Fatal(err)
	}
	if cxCalls.ensure != 1 || result.(EngineStatus).Running {
		t.Fatalf("engine.start = %#v calls=%d", result, cxCalls.ensure)
	}

	if _, err := h.Handle(ctx, "engine.restart", rawJSON(`{"engine":"codex"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Handle(ctx, "engine.stop", rawJSON(`{"engine":"codex"}`)); err != nil {
		t.Fatal(err)
	}
	if cxCalls.restart != 1 || cxCalls.stop != 1 {
		t.Fatalf("codex calls = %#v, want restart+stop", cxCalls)
	}
	if ocCalls.ensure != 0 || ocCalls.restart != 0 || ocCalls.stop != 0 {
		t.Fatalf("opencode calls touched: %#v", ocCalls)
	}

	for _, method := range []string{"engine.status", "engine.start", "engine.restart", "engine.stop"} {
		if _, err := h.Handle(ctx, method, rawJSON(`{"engine":"nope"}`)); err == nil {
			t.Fatalf("%s accepted an unknown engine", method)
		}
		if _, err := h.Handle(ctx, method, nil); err == nil {
			t.Fatalf("%s accepted an empty engine", method)
		}
	}
}

func TestEngineOpenCodeAliasesRemain(t *testing.T) {
	ctx := context.Background()
	calls := &fakeSupervisorCalls{}
	status := supervisor.Status{Running: true, Mode: "managed", BaseURL: "http://127.0.0.1:4096"}
	h := New(&fakeOpenCode{}, fakeSupervisor{status: status, calls: calls})
	cxCalls := &fakeSupervisorCalls{}
	h.AddEngine(engine.Codex, &fakeOpenCode{}, fakeSupervisor{calls: cxCalls})

	result, err := h.Handle(ctx, "opencode.status", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := result.(supervisor.Status); !ok || got != status {
		t.Fatalf("opencode.status = %#v", result)
	}
	result, err = h.Handle(ctx, "opencode.start", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := result.(supervisor.Status); !ok || got != status {
		t.Fatalf("opencode.start = %#v", result)
	}
	if calls.ensure != 1 {
		t.Fatalf("opencode ensure = %d, want 1", calls.ensure)
	}
	if cxCalls.ensure != 0 {
		t.Fatalf("codex supervisor was touched: %#v", cxCalls)
	}
}

func TestEngineNodeInfoReportsEngines(t *testing.T) {
	h := New(&fakeOpenCode{}, fakeSupervisor{})
	info := h.nodeInfo()
	if len(info.Engines) != 1 || info.Engines[0] != engine.OpenCode {
		t.Fatalf("engines = %#v, want [opencode]", info.Engines)
	}

	h.AddEngine(engine.Codex, &fakeOpenCode{}, fakeSupervisor{})
	info = h.nodeInfo()
	if len(info.Engines) != 2 || info.Engines[0] != engine.OpenCode || info.Engines[1] != engine.Codex {
		t.Fatalf("engines = %#v, want [opencode codex]", info.Engines)
	}
	encoded, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"engines"`) {
		t.Fatalf("node.info JSON %s missing engines", encoded)
	}
}

func TestEngineLifecycleRequiresSupervisor(t *testing.T) {
	ctx := context.Background()
	h := New(&fakeOpenCode{}, fakeSupervisor{})
	h.AddEngine(engine.Codex, &fakeOpenCode{}, nil)

	for _, method := range []string{"engine.start", "engine.restart", "engine.stop"} {
		if _, err := h.Handle(ctx, method, rawJSON(`{"engine":"codex"}`)); err == nil {
			t.Fatalf("%s accepted an engine without a supervisor", method)
		}
	}
}

func TestEngineOwnersCacheDropsOldest(t *testing.T) {
	cache := newOwnerCache(4)
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		cache.put(id, engine.Codex)
	}
	if len(cache.entries) != 4 {
		t.Fatalf("entries = %d, want 4", len(cache.entries))
	}
	if _, ok := cache.get("a"); ok {
		t.Fatal("oldest owner was not dropped")
	}
	if name, ok := cache.get("e"); !ok || name != engine.Codex {
		t.Fatalf("newest owner = %q/%v, want codex/true", name, ok)
	}
}
