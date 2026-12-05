package handler

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/insmtx/lework/backend/internal/agentd/modelconfig"
	"github.com/insmtx/lework/backend/internal/agentd/opencode"
	"github.com/insmtx/lework/backend/internal/agentd/supervisor"
)

func (f *fakeOpenCode) Health(context.Context) error {
	f.healthCalls++
	return f.healthErr
}

func (f *fakeOpenCode) ListProviders(_ context.Context, directory string) ([]opencode.Provider, error) {
	f.providersCalls++
	f.providersDirectory = directory
	return f.providers, f.providersErr
}

func (f *fakeOpenCode) ListModels(_ context.Context, directory string) ([]opencode.Model, error) {
	f.modelsCalls++
	f.modelsDirectory = directory
	return f.models, f.modelsErr
}

func (f *fakeOpenCode) DefaultModel(_ context.Context, directory string) (*opencode.Model, error) {
	f.defaultModelCalls++
	f.defaultModelDirectory = directory
	return f.defaultModel, f.defaultModelErr
}

func (f *fakeOpenCode) ListSessionModels(_ context.Context, directory string) (opencode.ModelCatalog, error) {
	f.modelsCalls++
	f.modelsDirectory = directory
	return f.modelCatalog, f.modelsErr
}

func (f *fakeOpenCode) SelectSessionModel(_ context.Context, sessionID, providerID, modelID string) error {
	f.selectModelCalls++
	f.selectModelSessionID, f.selectModelProvider, f.selectModelID = sessionID, providerID, modelID
	return f.selectModelErr
}

func (f *fakeOpenCode) ListCredentials(context.Context) ([]opencode.Credential, error) {
	f.credentialsCalls++
	return f.credentials, f.credentialsErr
}

func (f *fakeOpenCode) CreateCredential(_ context.Context, in opencode.CredentialInput) (opencode.Credential, error) {
	f.createCredentialCalls++
	f.createCredentialInput = in
	return f.createCredentialValue, f.createCredentialErr
}

func (f *fakeOpenCode) DeleteCredential(_ context.Context, id string) error {
	f.deletedCredentials = append(f.deletedCredentials, id)
	if f.deleteCredentialErr != nil {
		return f.deleteCredentialErr
	}
	kept := make([]opencode.Credential, 0, len(f.credentials))
	for _, credential := range f.credentials {
		if credential.ID != id {
			kept = append(kept, credential)
		}
	}
	f.credentials = kept
	return nil
}

func (f *fakeOpenCode) ListIntegrations(_ context.Context, directory string) ([]opencode.Integration, error) {
	f.integrationsCalls++
	f.integrationsDirectory = directory
	return f.integrations, f.integrationsErr
}

func (f *fakeOpenCode) ConfigEntries(_ context.Context, directory string) ([]opencode.ConfigEntry, error) {
	f.configEntriesCalls++
	f.configEntriesDirectory = directory
	return f.configEntries, f.configEntriesErr
}

func (f *fakeOpenCode) Reload(context.Context) error {
	f.reloadCalls++
	if f.onReload != nil {
		f.onReload()
	}
	return f.reloadErr
}

func TestModelSnapshotFiltersCredentialKeys(t *testing.T) {
	overlayPath := filepath.Join(t.TempDir(), "opencode-managed.json")
	openCode := &fakeOpenCode{
		credentials:   []opencode.Credential{{ID: "c1", IntegrationID: "deepseek", Label: "lework", Active: true}},
		configEntries: []opencode.ConfigEntry{{Type: "document", Path: overlayPath}},
	}
	h := New(openCode, &fakeSupervisor{status: supervisor.Status{Running: true, Mode: "managed"}},
		WithModelConfig(overlayPath, true, false))

	got, err := h.Handle(context.Background(), "model.snapshot", nil)
	if err != nil {
		t.Fatalf("model.snapshot error = %v", err)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "sk-") || strings.Contains(string(raw), `"value"`) {
		t.Fatalf("snapshot leaked credential payload: %s", raw)
	}
}

func TestModelSnapshotStoppedWhenHealthFails(t *testing.T) {
	overlayPath := filepath.Join(t.TempDir(), "opencode-managed.json")
	openCode := &fakeOpenCode{healthErr: errors.New("connection refused")}
	h := New(openCode, &fakeSupervisor{status: supervisor.Status{Mode: "managed"}},
		WithModelConfig(overlayPath, true, false))

	got, err := h.Handle(context.Background(), "model.snapshot", nil)
	if err != nil {
		t.Fatalf("model.snapshot error = %v", err)
	}
	snapshot := got.(ModelSnapshot)
	if snapshot.Service.Running {
		t.Fatal("running = true, want false")
	}
	if openCode.providersCalls != 0 || openCode.modelsCalls != 0 || openCode.credentialsCalls != 0 {
		t.Fatalf("stopped snapshot still queried OpenCode: %+v", openCode)
	}
}

func TestModelSnapshotMarksManagedKeysAndOverlay(t *testing.T) {
	overlayPath := filepath.Join(t.TempDir(), "opencode-managed.json")
	store := modelconfig.New(overlayPath)
	if err := store.Save(modelconfig.Config{
		Model:     "proxy/m",
		Providers: map[string]modelconfig.Provider{"proxy": modelconfig.NewProvider("proxy", "Proxy", "https://x/v1", "m", "M")},
	}); err != nil {
		t.Fatal(err)
	}

	openCode := &fakeOpenCode{
		providers: []opencode.Provider{
			{ID: "deepseek", Name: "DeepSeek", Activation: "auto"},
			{ID: "proxy", Name: "Proxy", Activation: "enabled"},
		},
		models:       []opencode.Model{{ID: "proxy/m", ModelID: "m", ProviderID: "proxy", Name: "M"}},
		defaultModel: &opencode.Model{ID: "proxy/m", ModelID: "m", ProviderID: "proxy", Name: "M"},
		credentials: []opencode.Credential{
			{ID: "c1", IntegrationID: "deepseek", Label: "lework", Active: true},
			{ID: "c2", IntegrationID: "proxy", Label: "lework", Active: true},
		},
		integrations: []opencode.Integration{
			{ID: "deepseek", Name: "DeepSeek", Methods: []opencode.IntegrationMethod{{Type: "key"}}},
			{ID: "oauth-only", Name: "OAuth Only", Methods: []opencode.IntegrationMethod{{Type: "oauth"}}},
		},
		configEntries: []opencode.ConfigEntry{{Type: "document", Path: overlayPath}},
	}
	h := New(openCode, &fakeSupervisor{status: supervisor.Status{Running: true, Mode: "managed"}},
		WithModelConfig(overlayPath, true, false))

	got, err := h.Handle(context.Background(), "model.snapshot", nil)
	if err != nil {
		t.Fatalf("model.snapshot error = %v", err)
	}
	snapshot := got.(ModelSnapshot)

	if !snapshot.Service.OverlayActive || !snapshot.Service.ManagedConfig || snapshot.Service.AttachOnly {
		t.Fatalf("service = %+v", snapshot.Service)
	}
	if got, want := openCode.providersDirectory, filepath.Dir(overlayPath); got != want {
		t.Fatalf("provider directory = %q, want %q", got, want)
	}
	if len(snapshot.Providers) != 2 {
		t.Fatalf("providers = %+v", snapshot.Providers)
	}
	proxy := providerViewByID(t, snapshot.Providers, "proxy")
	if !proxy.Managed || !proxy.HasKey {
		t.Fatalf("overlay provider flags = %+v", proxy)
	}
	if proxy.BaseURL != "https://x/v1" || proxy.ModelID != "m" || proxy.ModelName != "M" {
		t.Fatalf("overlay provider prefill = %+v", proxy)
	}
	deepseek := providerViewByID(t, snapshot.Providers, "deepseek")
	if !deepseek.HasKey || deepseek.Managed {
		t.Fatalf("builtin provider flags = %+v", deepseek)
	}
	if deepseek.BaseURL != "" || deepseek.ModelID != "" {
		t.Fatalf("builtin provider prefill should stay empty: %+v", deepseek)
	}
	if snapshot.Default == nil || snapshot.Default.ProviderID != "proxy" || snapshot.Default.ModelID != "m" {
		t.Fatalf("default = %+v", snapshot.Default)
	}
	if len(snapshot.Integrations) != 1 || snapshot.Integrations[0].ID != "deepseek" {
		t.Fatalf("integrations = %+v", snapshot.Integrations)
	}
}

func TestModelOptionsUseProviderQualifiedID(t *testing.T) {
	// Real OpenCode reports the provider-local model id in both id and modelID;
	// the option value must be the "provider/model" string the write RPC takes.
	enabled, disabled := true, false
	got := toModelOptions([]opencode.Model{
		{ID: "m", ModelID: "m", ProviderID: "p", Name: "M", Enabled: &enabled},
		{ID: "off", ModelID: "off", ProviderID: "p", Name: "Off", Enabled: &disabled},
		{ID: "legacy", ModelID: "legacy", ProviderID: "p", Name: "Legacy"},
	})
	if len(got) != 2 {
		t.Fatalf("options = %+v, want disabled models filtered", got)
	}
	if got[0].ID != "p/m" || got[0].ProviderID != "p" {
		t.Fatalf("options = %+v, want id p/m", got)
	}
	if got[1].ID != "p/legacy" {
		t.Fatalf("missing enabled flag should keep the model: %+v", got[1])
	}
}

func TestModelSnapshotStoppedReturnsEmptySlices(t *testing.T) {
	openCode := &fakeOpenCode{healthErr: errors.New("connection refused")}
	h := New(openCode, &fakeSupervisor{status: supervisor.Status{Mode: "managed"}},
		WithModelConfig(filepath.Join(t.TempDir(), "opencode-managed.json"), true, false))

	got, err := h.Handle(context.Background(), "model.snapshot", nil)
	if err != nil {
		t.Fatalf("model.snapshot error = %v", err)
	}
	snapshot := got.(ModelSnapshot)
	if snapshot.Providers == nil || snapshot.Models == nil || snapshot.Credentials == nil || snapshot.Integrations == nil {
		t.Fatalf("stopped snapshot has nil slices: %+v", snapshot)
	}
}

func TestModelSnapshotIgnoresInactiveOverlay(t *testing.T) {
	overlayPath := filepath.Join(t.TempDir(), "opencode-managed.json")
	store := modelconfig.New(overlayPath)
	if err := store.Save(modelconfig.Config{
		Model:     "proxy/m",
		Providers: map[string]modelconfig.Provider{"proxy": modelconfig.NewProvider("proxy", "Proxy", "https://x/v1", "m", "M")},
	}); err != nil {
		t.Fatal(err)
	}

	// The running server loaded a different config document, so the overlay is
	// not in effect and its providers must not be presented as managed.
	openCode := &fakeOpenCode{configEntries: []opencode.ConfigEntry{{Type: "document", Path: "/other/config.json"}}}
	h := New(openCode, &fakeSupervisor{status: supervisor.Status{Running: true, Mode: "managed"}},
		WithModelConfig(overlayPath, true, false))

	got, err := h.Handle(context.Background(), "model.snapshot", nil)
	if err != nil {
		t.Fatalf("model.snapshot error = %v", err)
	}
	snapshot := got.(ModelSnapshot)
	if snapshot.Service.OverlayActive {
		t.Fatal("overlayActive = true, want false")
	}
	if len(snapshot.Providers) != 0 {
		t.Fatalf("inactive overlay providers leaked into snapshot: %+v", snapshot.Providers)
	}
}

func providerViewByID(t *testing.T, providers []ProviderView, id string) ProviderView {
	t.Helper()
	for _, provider := range providers {
		if provider.ID == id {
			return provider
		}
	}
	t.Fatalf("provider %q missing from %+v", id, providers)
	return ProviderView{}
}
