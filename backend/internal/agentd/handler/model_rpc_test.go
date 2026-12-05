package handler

import (
	"context"
	"errors"
	"testing"

	"github.com/insmtx/lework/backend/internal/agentd/engine"
	"github.com/insmtx/lework/backend/internal/agentd/opencode"
	"github.com/insmtx/lework/backend/internal/agentd/supervisor"
)

// modelFakeBackend 只实现模型与创建相关方法；其余方法由嵌入接口兜底。
type modelFakeBackend struct {
	engine.SessionBackend

	listDirectory string
	catalog       opencode.ModelCatalog
	listErr       error

	selectCalls       int
	selectedSessionID string
	selectedProvider  string
	selectedModel     string
	selectErr         error

	createSession opencode.Session
}

func (f *modelFakeBackend) ListSessionModels(_ context.Context, directory string) (opencode.ModelCatalog, error) {
	f.listDirectory = directory
	return f.catalog, f.listErr
}

func (f *modelFakeBackend) SelectSessionModel(_ context.Context, sessionID, providerID, modelID string) error {
	f.selectCalls++
	f.selectedSessionID, f.selectedProvider, f.selectedModel = sessionID, providerID, modelID
	return f.selectErr
}

func (f *modelFakeBackend) CreateSession(_ context.Context, _ string) (opencode.Session, error) {
	return f.createSession, nil
}

func TestModelListRoutesToEngine(t *testing.T) {
	backend := &modelFakeBackend{catalog: opencode.ModelCatalog{
		Models: []opencode.ModelOption{{ProviderID: "p", ID: "m", Name: "M"}},
	}}
	h := New(&fakeOpenCode{}, fakeSupervisor{})
	h.AddEngine(engine.DSH, backend, fakeSupervisor{status: supervisor.Status{Running: true}})

	result, err := h.Handle(context.Background(), "model.list",
		rawJSON(`{"engine":"dsh","directory":"/work"}`))
	if err != nil {
		t.Fatal(err)
	}
	if backend.listDirectory != "/work" {
		t.Fatalf("directory = %q, want /work", backend.listDirectory)
	}
	catalog, ok := result.(opencode.ModelCatalog)
	if !ok {
		t.Fatalf("result type = %T, want opencode.ModelCatalog", result)
	}
	if catalog.Models == nil || len(catalog.Models) != 1 || catalog.Models[0].ID != "m" {
		t.Fatalf("Models = %+v", catalog.Models)
	}
}

func TestModelListRejectsMissingDirectory(t *testing.T) {
	h := New(&fakeOpenCode{}, fakeSupervisor{})

	if _, err := h.Handle(context.Background(), "model.list",
		rawJSON(`{"engine":"opencode"}`)); err == nil {
		t.Fatal("model.list error = nil, want directory error")
	}
}

func TestModelListRejectsNonRunningEngine(t *testing.T) {
	h := New(&fakeOpenCode{}, fakeSupervisor{})
	h.AddEngine(engine.DSH, &modelFakeBackend{}, fakeSupervisor{status: supervisor.Status{Running: false}})

	_, err := h.Handle(context.Background(), "model.list",
		rawJSON(`{"engine":"dsh","directory":"/work"}`))
	if !errors.Is(err, ErrEngineNotRunning) {
		t.Fatalf("error = %v, want ErrEngineNotRunning", err)
	}
}

func TestSessionModelRoutesToOwner(t *testing.T) {
	backend := &modelFakeBackend{}
	h := New(&fakeOpenCode{}, fakeSupervisor{})
	h.AddEngine(engine.DSH, backend, fakeSupervisor{status: supervisor.Status{Running: true}})

	result, err := h.Handle(context.Background(), "session.model",
		rawJSON(`{"session_id":"session-abc","provider_id":"p","model_id":"m"}`))
	if err != nil {
		t.Fatal(err)
	}
	if backend.selectCalls != 1 || backend.selectedSessionID != "session-abc" ||
		backend.selectedProvider != "p" || backend.selectedModel != "m" {
		t.Fatalf("select = %d %q %q %q", backend.selectCalls,
			backend.selectedSessionID, backend.selectedProvider, backend.selectedModel)
	}
	ref, ok := result.(opencode.ModelRef)
	if !ok || ref.ProviderID != "p" || ref.ID != "m" {
		t.Fatalf("result = %#v, want ModelRef{p,m}", result)
	}
}

func TestSessionCreateSelectsModel(t *testing.T) {
	backend := &modelFakeBackend{createSession: opencode.Session{ID: "ses_1"}}
	h := New(&fakeOpenCode{}, fakeSupervisor{})
	h.AddEngine(engine.OpenCode, backend, fakeSupervisor{})

	result, err := h.Handle(context.Background(), "session.create",
		rawJSON(`{"engine":"opencode","directory":"/work","model":{"provider_id":"p","model_id":"m"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if backend.selectCalls != 1 || backend.selectedSessionID != "ses_1" ||
		backend.selectedProvider != "p" || backend.selectedModel != "m" {
		t.Fatalf("select = %d %q %q %q", backend.selectCalls,
			backend.selectedSessionID, backend.selectedProvider, backend.selectedModel)
	}
	session, ok := result.(opencode.Session)
	if !ok {
		t.Fatalf("result type = %T, want opencode.Session", result)
	}
	if session.Model == nil || session.Model.ProviderID != "p" || session.Model.ID != "m" {
		t.Fatalf("Session.Model = %+v", session.Model)
	}
}
