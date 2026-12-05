package handler

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/modelconfig"
	"github.com/insmtx/lework/backend/internal/agentd/opencode"
	"github.com/insmtx/lework/backend/internal/agentd/supervisor"
)

func mustJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// newModelWriteHandler builds a handler with a saved overlay, a healthy fake
// OpenCode, and millisecond polling so timeout tests stay fast.
func newModelWriteHandler(t *testing.T, openCode *fakeOpenCode, cfg modelconfig.Config, attachOnly bool) (*Handler, *modelconfig.Store) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "opencode-managed.json")
	store := modelconfig.New(path)
	if err := store.Save(cfg); err != nil {
		t.Fatal(err)
	}
	openCode.configEntries = []opencode.ConfigEntry{{Type: "document", Path: path}}
	h := New(openCode, &fakeSupervisor{status: supervisor.Status{Running: true, Mode: "managed"}},
		WithModelConfig(path, true, attachOnly))
	h.modelPollInterval = time.Millisecond
	h.modelPollTimeout = 30 * time.Millisecond
	return h, store
}

func TestModelDefaultSetWritesOverlay(t *testing.T) {
	openCode := &fakeOpenCode{}
	openCode.onReload = func() {
		openCode.defaultModel = &opencode.Model{ID: "p/m", ModelID: "m", ProviderID: "p", Name: "M"}
	}
	h, store := newModelWriteHandler(t, openCode, modelconfig.Config{}, false)

	if _, err := h.Handle(context.Background(), "model.default.set", mustJSON(t, DefaultModelParams{Model: strPtr("p/m")})); err != nil {
		t.Fatalf("model.default.set error = %v", err)
	}
	cfg, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Model != "p/m" {
		t.Fatalf("overlay model = %q, want p/m", cfg.Model)
	}

	openCode.onReload = func() { openCode.defaultModel = nil }
	if _, err := h.Handle(context.Background(), "model.default.set", mustJSON(t, DefaultModelParams{Model: nil})); err != nil {
		t.Fatalf("clear default error = %v", err)
	}
	cfg, err = store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Model != "" {
		t.Fatalf("overlay model = %q, want cleared", cfg.Model)
	}
}

func TestModelDefaultSetRejectsInvalidModel(t *testing.T) {
	h, store := newModelWriteHandler(t, &fakeOpenCode{}, modelconfig.Config{}, false)

	if _, err := h.Handle(context.Background(), "model.default.set", mustJSON(t, DefaultModelParams{Model: strPtr("no-slash")})); err == nil {
		t.Fatal("want invalid model error")
	}
	cfg, _ := store.Load()
	if cfg.Model != "" {
		t.Fatalf("invalid model was written: %q", cfg.Model)
	}
}

func TestProviderSaveRequiresOverlay(t *testing.T) {
	openCode := &fakeOpenCode{}
	h, store := newModelWriteHandler(t, openCode, modelconfig.Config{}, false)
	openCode.configEntries = nil

	_, err := h.Handle(context.Background(), "provider.save", mustJSON(t, ProviderSaveParams{
		ID: "p", Name: "P", BaseURL: "https://x/v1", ModelID: "m", ModelName: "M",
	}))
	if err == nil || !strings.Contains(err.Error(), "overlay_inactive") {
		t.Fatalf("error = %v, want overlay_inactive", err)
	}
	cfg, _ := store.Load()
	if len(cfg.Providers) != 0 {
		t.Fatalf("overlay changed: %+v", cfg)
	}
	if openCode.reloadCalls != 0 {
		t.Fatalf("reload called %d times for a rejected write", openCode.reloadCalls)
	}
}

func TestProviderSaveRejectsAttachOnly(t *testing.T) {
	h, _ := newModelWriteHandler(t, &fakeOpenCode{}, modelconfig.Config{}, true)

	_, err := h.Handle(context.Background(), "provider.save", mustJSON(t, ProviderSaveParams{
		ID: "p", Name: "P", BaseURL: "https://x/v1", ModelID: "m", ModelName: "M",
	}))
	if err == nil || !strings.Contains(err.Error(), "overlay_inactive") {
		t.Fatalf("error = %v, want overlay_inactive", err)
	}
}

func TestProviderSaveRollsBackOnReloadTimeout(t *testing.T) {
	openCode := &fakeOpenCode{createCredentialValue: opencode.Credential{ID: "c-new", IntegrationID: "p", Active: true}}
	h, store := newModelWriteHandler(t, openCode, modelconfig.Config{
		Providers: map[string]modelconfig.Provider{"keep": modelconfig.NewProvider("keep", "Keep", "https://keep/v1", "k", "K")},
	}, false)

	_, err := h.Handle(context.Background(), "provider.save", mustJSON(t, ProviderSaveParams{
		ID: "p", Name: "P", BaseURL: "https://x/v1", ModelID: "m", ModelName: "M", Key: "sk-x",
	}))
	if err == nil {
		t.Fatal("want reload timeout")
	}
	cfg, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.Providers["p"]; ok {
		t.Fatalf("overlay not rolled back: %+v", cfg.Providers)
	}
	if _, ok := cfg.Providers["keep"]; !ok {
		t.Fatalf("existing provider was lost: %+v", cfg.Providers)
	}
	if len(openCode.deletedCredentials) != 1 {
		t.Fatalf("new credential not removed: %v", openCode.deletedCredentials)
	}
}

func TestProviderSaveWritesOverlayAndCredential(t *testing.T) {
	openCode := &fakeOpenCode{createCredentialValue: opencode.Credential{ID: "c-new", IntegrationID: "p", Label: "lework", Active: true}}
	openCode.onReload = func() {
		openCode.providers = []opencode.Provider{{ID: "p", Name: "P", Activation: "auto"}}
		openCode.models = []opencode.Model{{ID: "p/m", ModelID: "m", ProviderID: "p", Name: "M"}}
		openCode.credentials = []opencode.Credential{{ID: "c-new", IntegrationID: "p", Label: "lework", Active: true}}
	}
	h, store := newModelWriteHandler(t, openCode, modelconfig.Config{}, false)

	got, err := h.Handle(context.Background(), "provider.save", mustJSON(t, ProviderSaveParams{
		ID: "p", Name: "P", BaseURL: "https://x/v1", ModelID: "m", ModelName: "M", Key: "sk-x",
	}))
	if err != nil {
		t.Fatalf("provider.save error = %v", err)
	}
	cfg, _ := store.Load()
	if cfg.Providers["p"].Settings.BaseURL != "https://x/v1" {
		t.Fatalf("overlay = %+v", cfg)
	}
	if openCode.createCredentialInput.IntegrationID != "p" || openCode.createCredentialInput.Value.Key != "sk-x" || !openCode.createCredentialInput.Activate {
		t.Fatalf("credential input = %+v", openCode.createCredentialInput)
	}
	snapshot := got.(ModelSnapshot)
	proxy := providerViewByID(t, snapshot.Providers, "p")
	if !proxy.Managed || !proxy.HasKey {
		t.Fatalf("snapshot provider = %+v", proxy)
	}
}

func TestProviderSaveRejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name string
		in   ProviderSaveParams
	}{
		{"id", ProviderSaveParams{ID: "A", Name: "P", BaseURL: "https://x/v1", ModelID: "m", ModelName: "M"}},
		{"url", ProviderSaveParams{ID: "p", Name: "P", BaseURL: "file:///x", ModelID: "m", ModelName: "M"}},
		{"model", ProviderSaveParams{ID: "p", Name: "P", BaseURL: "https://x/v1", ModelName: "M"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, store := newModelWriteHandler(t, &fakeOpenCode{}, modelconfig.Config{}, false)
			if _, err := h.Handle(context.Background(), "provider.save", mustJSON(t, tt.in)); err == nil {
				t.Fatal("want validation error")
			}
			cfg, _ := store.Load()
			if len(cfg.Providers) != 0 {
				t.Fatalf("invalid input was written: %+v", cfg)
			}
		})
	}
}

func TestProviderSaveRejectsNonManagedConflict(t *testing.T) {
	openCode := &fakeOpenCode{providers: []opencode.Provider{{ID: "p", Name: "P", Activation: "auto"}}}
	h, store := newModelWriteHandler(t, openCode, modelconfig.Config{}, false)

	_, err := h.Handle(context.Background(), "provider.save", mustJSON(t, ProviderSaveParams{
		ID: "p", Name: "P", BaseURL: "https://x/v1", ModelID: "m", ModelName: "M",
	}))
	if err == nil || !strings.Contains(err.Error(), "provider_exists") {
		t.Fatalf("error = %v, want provider_exists", err)
	}
	cfg, _ := store.Load()
	if len(cfg.Providers) != 0 {
		t.Fatalf("overlay changed: %+v", cfg)
	}
}

func TestProviderDeleteClearsDefaultModel(t *testing.T) {
	openCode := &fakeOpenCode{
		providers:   []opencode.Provider{{ID: "p", Name: "P", Activation: "auto"}},
		models:      []opencode.Model{{ID: "p/m", ModelID: "m", ProviderID: "p", Name: "M"}},
		credentials: []opencode.Credential{{ID: "c1", IntegrationID: "p", Label: "lework", Active: true}},
	}
	openCode.onReload = func() {
		openCode.providers = nil
		openCode.models = nil
	}
	h, store := newModelWriteHandler(t, openCode, modelconfig.Config{
		Model:     "p/m",
		Providers: map[string]modelconfig.Provider{"p": modelconfig.NewProvider("p", "P", "https://x/v1", "m", "M")},
	}, false)

	if _, err := h.Handle(context.Background(), "provider.delete", mustJSON(t, ProviderDeleteParams{ID: "p"})); err != nil {
		t.Fatalf("provider.delete error = %v", err)
	}
	cfg, _ := store.Load()
	if _, ok := cfg.Providers["p"]; ok {
		t.Fatalf("provider still in overlay: %+v", cfg.Providers)
	}
	if cfg.Model != "" {
		t.Fatalf("default model = %q, want cleared", cfg.Model)
	}
	if len(openCode.deletedCredentials) != 1 || openCode.deletedCredentials[0] != "c1" {
		t.Fatalf("credentials not cleaned up: %v", openCode.deletedCredentials)
	}
}

func TestProviderDeleteRestoresOverlayOnTimeout(t *testing.T) {
	openCode := &fakeOpenCode{providers: []opencode.Provider{{ID: "p", Name: "P", Activation: "auto"}}}
	h, store := newModelWriteHandler(t, openCode, modelconfig.Config{
		Providers: map[string]modelconfig.Provider{"p": modelconfig.NewProvider("p", "P", "https://x/v1", "m", "M")},
	}, false)

	if _, err := h.Handle(context.Background(), "provider.delete", mustJSON(t, ProviderDeleteParams{ID: "p"})); err == nil {
		t.Fatal("want reload timeout")
	}
	cfg, _ := store.Load()
	if _, ok := cfg.Providers["p"]; !ok {
		t.Fatalf("overlay not restored: %+v", cfg.Providers)
	}
}

func TestCredentialSaveRollsBackOnTimeout(t *testing.T) {
	openCode := &fakeOpenCode{createCredentialValue: opencode.Credential{ID: "c-new", IntegrationID: "p", Active: true}}
	h, _ := newModelWriteHandler(t, openCode, modelconfig.Config{}, false)

	_, err := h.Handle(context.Background(), "credential.save", mustJSON(t, CredentialSaveParams{ProviderID: "p", Key: "sk-x"}))
	if err == nil {
		t.Fatal("want reload timeout")
	}
	if len(openCode.deletedCredentials) != 1 || openCode.deletedCredentials[0] != "c-new" {
		t.Fatalf("new credential not removed: %v", openCode.deletedCredentials)
	}
}

func TestCredentialSaveWaitsForActiveCredential(t *testing.T) {
	openCode := &fakeOpenCode{createCredentialValue: opencode.Credential{ID: "c-new", IntegrationID: "p", Active: true}}
	openCode.onReload = func() {
		openCode.credentials = []opencode.Credential{{ID: "c-new", IntegrationID: "p", Label: "lework", Active: true}}
	}
	h, _ := newModelWriteHandler(t, openCode, modelconfig.Config{}, false)

	if _, err := h.Handle(context.Background(), "credential.save", mustJSON(t, CredentialSaveParams{ProviderID: "p", Key: "sk-x"})); err != nil {
		t.Fatalf("credential.save error = %v", err)
	}
}

func TestCredentialDeleteFailureReturnsErrorWithoutReload(t *testing.T) {
	openCode := &fakeOpenCode{deleteCredentialErr: errors.New("boom")}
	h, _ := newModelWriteHandler(t, openCode, modelconfig.Config{}, false)

	if _, err := h.Handle(context.Background(), "credential.delete", mustJSON(t, CredentialDeleteParams{CredentialID: "c1"})); err == nil {
		t.Fatal("want delete error")
	}
	if openCode.reloadCalls != 0 {
		t.Fatalf("reload called after failed delete: %d", openCode.reloadCalls)
	}
}

func TestProviderSaveRequiresRunningOpenCode(t *testing.T) {
	openCode := &fakeOpenCode{healthErr: errors.New("refused")}
	h, store := newModelWriteHandler(t, openCode, modelconfig.Config{}, false)

	_, err := h.Handle(context.Background(), "provider.save", mustJSON(t, ProviderSaveParams{
		ID: "p", Name: "P", BaseURL: "https://x/v1", ModelID: "m", ModelName: "M",
	}))
	if err == nil || !strings.Contains(err.Error(), "opencode_stopped") {
		t.Fatalf("error = %v, want opencode_stopped", err)
	}
	cfg, _ := store.Load()
	if len(cfg.Providers) != 0 {
		t.Fatalf("overlay changed while stopped: %+v", cfg)
	}
}

func strPtr(value string) *string { return &value }

func TestCredentialDeleteRemovesAllKeysForIntegration(t *testing.T) {
	openCode := &fakeOpenCode{credentials: []opencode.Credential{
		{ID: "old", IntegrationID: "p", Active: false, Method: "key"},
		{ID: "new", IntegrationID: "p", Active: true, Method: "key"},
		{ID: "oauth", IntegrationID: "p", Active: true, Method: "oauth"},
		{ID: "other", IntegrationID: "q", Active: true, Method: "key"},
	}}
	h, _ := newModelWriteHandler(t, openCode, modelconfig.Config{}, false)

	if _, err := h.Handle(context.Background(), "credential.delete", mustJSON(t, CredentialDeleteParams{CredentialID: "new"})); err != nil {
		t.Fatalf("credential.delete error = %v", err)
	}
	remaining := map[string]bool{}
	for _, credential := range openCode.credentials {
		remaining[credential.ID] = true
	}
	if len(remaining) != 2 || !remaining["oauth"] || !remaining["other"] {
		t.Fatalf("remaining credentials = %+v, want oauth and other", openCode.credentials)
	}
}

func TestProviderSaveClearsDefaultForChangedModel(t *testing.T) {
	cfg := modelconfig.Config{
		Model: "proxy/old",
		Providers: map[string]modelconfig.Provider{
			"proxy": modelconfig.NewProvider("proxy", "Proxy", "https://x/v1", "old", "Old"),
		},
	}
	openCode := &fakeOpenCode{
		providers: []opencode.Provider{{ID: "proxy", Name: "Proxy", Activation: "enabled"}},
		models:    []opencode.Model{{ID: "new", ModelID: "new", ProviderID: "proxy", Name: "New"}},
	}
	h, store := newModelWriteHandler(t, openCode, cfg, false)

	if _, err := h.Handle(context.Background(), "provider.save", mustJSON(t, ProviderSaveParams{
		ID: "proxy", Name: "Proxy", BaseURL: "https://x/v1", ModelID: "new", ModelName: "New",
	})); err != nil {
		t.Fatalf("provider.save error = %v", err)
	}
	loaded, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Model != "" {
		t.Fatalf("default model = %q, want cleared", loaded.Model)
	}
}
