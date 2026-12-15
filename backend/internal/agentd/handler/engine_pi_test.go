package handler

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/insmtx/lework/backend/internal/agentd/engine"
	"github.com/insmtx/lework/backend/internal/agentd/opencode"
	"github.com/insmtx/lework/backend/internal/agentd/supervisor"
)

const testPiSessionID = "223e4567-e89b-12d3-a456-426614174111"

type piListBackend struct {
	engine.SessionBackend
	sessions []opencode.Session
}

func (b *piListBackend) ListSessions(context.Context, string) ([]opencode.Session, error) {
	return b.sessions, nil
}

func TestSessionEngineNamePiUUIDOwnership(t *testing.T) {
	h := New(&fakeOpenCode{}, fakeSupervisor{})
	h.AddEngine(engine.PI, &fakeBackend{}, fakeSupervisor{status: supervisor.Status{Running: true}})

	// Only PI registered: an unknown UUID routes to PI.
	if got := h.sessionEngineName(testPiSessionID); got != engine.PI {
		t.Fatalf("engine = %q, want %q", got, engine.PI)
	}

	// With Codex also registered, the owner cache decides PI UUIDs; an
	// uncached UUID keeps the historical Codex fallback.
	h.AddEngine(engine.Codex, &fakeBackend{}, fakeSupervisor{})
	if got := h.sessionEngineName(testPiSessionID); got != engine.Codex {
		t.Fatalf("uncached UUID engine = %q, want %q", got, engine.Codex)
	}
	h.owners.put(testPiSessionID, engine.PI)
	if got := h.sessionEngineName(testPiSessionID); got != engine.PI {
		t.Fatalf("cached PI engine = %q, want %q", got, engine.PI)
	}
}

func TestSessionListCachesPiUUIDOwner(t *testing.T) {
	oc := &fakeOpenCode{}
	piBackend := &piListBackend{sessions: []opencode.Session{{
		ID:     testPiSessionID,
		Engine: engine.PI,
	}}}
	h := New(oc, fakeSupervisor{})
	h.AddEngine(engine.Codex, &piListBackend{}, fakeSupervisor{})
	h.AddEngine(engine.PI, piBackend, fakeSupervisor{})

	if _, err := h.Handle(context.Background(), "session.list", nil); err != nil {
		t.Fatal(err)
	}
	if got := h.sessionEngineName(testPiSessionID); got != engine.PI {
		t.Fatalf("engine = %q, want cached PI", got)
	}
}

func TestSessionCreateAllowsPi(t *testing.T) {
	oc := &fakeOpenCode{}
	piBackend := &fakeBackend{created: opencode.Session{ID: testPiSessionID}}
	h := New(oc, fakeSupervisor{})
	h.AddEngine(engine.PI, piBackend, fakeSupervisor{status: supervisor.Status{Running: true}})

	result, err := h.Handle(context.Background(), "session.create",
		json.RawMessage(`{"directory":"/work","engine":"pi"}`))
	if err != nil {
		t.Fatal(err)
	}
	if piBackend.createCalls != 1 || piBackend.createdDirectory != "/work" {
		t.Fatalf("create = %d/%q, want 1//work", piBackend.createCalls, piBackend.createdDirectory)
	}
	session, ok := result.(opencode.Session)
	if !ok || session.ID != testPiSessionID || session.Engine != engine.PI {
		t.Fatalf("result = %#v, want PI session", result)
	}
	if got := h.sessionEngineName(testPiSessionID); got != engine.PI {
		t.Fatalf("owner engine = %q, want PI", got)
	}
}

func TestPiFormListUsesBackendAndCancelUnsupported(t *testing.T) {
	oc := &fakeOpenCode{}
	piBackend := &fakeBackend{forms: []opencode.FormInfo{{ID: testPiSessionID + ":f1", SessionID: testPiSessionID}}}
	h := New(oc, fakeSupervisor{})
	h.AddEngine(engine.PI, piBackend, fakeSupervisor{})
	h.owners.put(testPiSessionID, engine.PI)

	result, err := h.Handle(context.Background(), "form.list",
		json.RawMessage(`{"session_id":"`+testPiSessionID+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if forms, ok := result.([]opencode.FormInfo); !ok || len(forms) != 1 {
		t.Fatalf("forms = %#v, want one PI form", result)
	}
	if oc.listFormsCalls != 0 {
		t.Fatalf("opencode form calls = %d, want 0", oc.listFormsCalls)
	}

	_, err = h.Handle(context.Background(), "form.cancel",
		json.RawMessage(`{"session_id":"`+testPiSessionID+`","form_id":"f1"}`))
	if !errors.Is(err, ErrEngineUnsupported) {
		t.Fatalf("err = %v, want ErrEngineUnsupported", err)
	}
}
