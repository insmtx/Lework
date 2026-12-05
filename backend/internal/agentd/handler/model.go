package handler

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/modelconfig"
	"github.com/insmtx/lework/backend/internal/agentd/opencode"
)

// modelHealthTimeout keeps a stopped OpenCode from stalling the settings page;
// a healthy local server answers /api/info immediately.
const modelHealthTimeout = 2 * time.Second

// ModelSnapshot is the node's model settings view. It never carries a secret.
type ModelSnapshot struct {
	Service      ModelServiceState `json:"service"`
	Default      *ModelRef         `json:"default"`
	Providers    []ProviderView    `json:"providers"`
	Models       []ModelOption     `json:"models"`
	Credentials  []CredentialView  `json:"credentials"`
	Integrations []IntegrationView `json:"integrations"`
}

// ModelServiceState tells the page whether OpenCode is reachable and whether
// lework can write the config it reads.
type ModelServiceState struct {
	Running       bool   `json:"running"`
	Mode          string `json:"mode"`
	OverlayActive bool   `json:"overlayActive"`
	ManagedConfig bool   `json:"managedConfig"`
	AttachOnly    bool   `json:"attachOnly"`
}

// ModelRef is the default model; ModelID is the provider-local model id.
type ModelRef struct {
	ProviderID string `json:"providerID"`
	ModelID    string `json:"modelID"`
}

// ProviderView is one selectable provider. Managed means the overlay declares
// it; HasKey means an active credential exists for it. The endpoint and model
// fields are filled for managed providers only, so the edit form can prefill
// without asking the user to retype them.
type ProviderView struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Activation string `json:"activation"`
	Managed    bool   `json:"managed"`
	HasKey     bool   `json:"hasKey"`
	BaseURL    string `json:"baseURL,omitempty"`
	ModelID    string `json:"modelID,omitempty"`
	ModelName  string `json:"modelName,omitempty"`
}

// ModelOption is one selectable model.
type ModelOption struct {
	ID         string `json:"id"`
	ProviderID string `json:"providerID"`
	Name       string `json:"name"`
}

// CredentialView is credential metadata without the key.
type CredentialView struct {
	ID            string `json:"id"`
	IntegrationID string `json:"integrationID"`
	Label         string `json:"label"`
	Active        bool   `json:"active"`
}

// IntegrationView is a provider that accepts an API key.
type IntegrationView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// modelSnapshot collects the current model settings. A stopped OpenCode is not
// an error: the page shows a start button instead of an empty failure.
func (h *Handler) modelSnapshot(ctx context.Context) (ModelSnapshot, error) {
	state := ModelServiceState{
		Mode:          h.supervisor.Status().Mode,
		ManagedConfig: h.managedConfig,
		AttachOnly:    h.attachOnly,
	}

	healthCtx, cancel := context.WithTimeout(ctx, modelHealthTimeout)
	defer cancel()
	if err := h.opencode.Health(healthCtx); err != nil {
		// Empty slices keep the JSON contract (arrays, not null) while the
		// page only shows the start/open guidance.
		return ModelSnapshot{
			Service:      state,
			Providers:    []ProviderView{},
			Models:       []ModelOption{},
			Credentials:  []CredentialView{},
			Integrations: []IntegrationView{},
		}, nil
	}
	state.Running = true

	directory := ""
	if h.modelStore != nil {
		directory = filepath.Dir(h.modelStore.Path())
		if entries, err := h.opencode.ConfigEntries(ctx, directory); err == nil {
			for _, entry := range entries {
				if entry.Type == "document" && entry.Path == h.modelStore.Path() {
					state.OverlayActive = true
				}
			}
		}
	}

	providers, err := h.opencode.ListProviders(ctx, directory)
	if err != nil {
		return ModelSnapshot{}, fmt.Errorf("list providers: %w", err)
	}
	models, err := h.opencode.ListModels(ctx, directory)
	if err != nil {
		return ModelSnapshot{}, fmt.Errorf("list models: %w", err)
	}
	defaultModel, err := h.opencode.DefaultModel(ctx, directory)
	if err != nil {
		return ModelSnapshot{}, fmt.Errorf("read default model: %w", err)
	}
	credentials, err := h.opencode.ListCredentials(ctx)
	if err != nil {
		return ModelSnapshot{}, fmt.Errorf("list credentials: %w", err)
	}
	integrations, err := h.opencode.ListIntegrations(ctx, directory)
	if err != nil {
		return ModelSnapshot{}, fmt.Errorf("list integrations: %w", err)
	}

	var managed map[string]modelconfig.Provider
	if state.OverlayActive {
		managed = h.overlayProviders()
	}

	snapshot := ModelSnapshot{
		Service:      state,
		Providers:    mergeProviders(providers, credentials, managed),
		Models:       toModelOptions(models),
		Credentials:  toCredentialViews(credentials),
		Integrations: keyIntegrations(integrations),
	}
	if defaultModel != nil {
		snapshot.Default = &ModelRef{ProviderID: defaultModel.ProviderID, ModelID: defaultModel.ModelID}
	}
	return snapshot, nil
}

// overlayProviders returns the managed providers, or nil when the overlay is
// unreadable. A corrupt overlay still lets the page show built-in providers
// and keys; the config writes will report the decode error instead.
func (h *Handler) overlayProviders() map[string]modelconfig.Provider {
	if h.modelStore == nil {
		return nil
	}
	cfg, err := h.modelStore.Load()
	if err != nil {
		return nil
	}
	return cfg.Providers
}

// mergeProviders unions the server's providers with managed ids and credential
// integrations, so a provider stays visible even when OpenCode has not listed
// it (yet, or because its credential is inactive).
func mergeProviders(
	providers []opencode.Provider,
	credentials []opencode.Credential,
	managed map[string]modelconfig.Provider,
) []ProviderView {
	views := make(map[string]ProviderView, len(providers)+len(managed)+len(credentials))
	for _, provider := range providers {
		views[provider.ID] = ProviderView{
			ID:         provider.ID,
			Name:       provider.Name,
			Activation: provider.Activation,
		}
	}
	for id, provider := range managed {
		view, ok := views[id]
		if !ok {
			view = ProviderView{ID: id, Name: provider.Name}
		} else if provider.Name != "" {
			view.Name = provider.Name
		}
		view.Managed = true
		view.BaseURL = provider.Settings.BaseURL
		// The form manages exactly one model per custom provider; a hand-edited
		// overlay with several picks the smallest id so the view stays stable.
		var modelIDs []string
		for modelID := range provider.Models {
			modelIDs = append(modelIDs, modelID)
		}
		sort.Strings(modelIDs)
		if len(modelIDs) > 0 {
			model := provider.Models[modelIDs[0]]
			view.ModelID = model.ModelID
			view.ModelName = model.Name
		}
		views[id] = view
	}
	for _, credential := range credentials {
		view, ok := views[credential.IntegrationID]
		if !ok {
			view = ProviderView{ID: credential.IntegrationID, Name: credential.IntegrationID}
		}
		if credential.Active {
			view.HasKey = true
		}
		views[credential.IntegrationID] = view
	}

	merged := make([]ProviderView, 0, len(views))
	for _, view := range views {
		merged = append(merged, view)
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i].ID < merged[j].ID })
	return merged
}

func toModelOptions(models []opencode.Model) []ModelOption {
	options := make([]ModelOption, 0, len(models))
	for _, model := range models {
		if model.Enabled != nil && !*model.Enabled {
			continue
		}
		modelID := model.ModelID
		if modelID == "" {
			modelID = model.ID
		}
		// ID is the wire value model.default.set accepts; OpenCode reports
		// ProviderID and the provider-local ModelID separately.
		id := model.ProviderID + "/" + modelID
		if model.ProviderID == "" {
			id = model.ID
		}
		options = append(options, ModelOption{
			ID:         id,
			ProviderID: model.ProviderID,
			Name:       model.Name,
		})
	}
	return options
}

func toCredentialViews(credentials []opencode.Credential) []CredentialView {
	views := make([]CredentialView, 0, len(credentials))
	for _, credential := range credentials {
		views = append(views, CredentialView{
			ID:            credential.ID,
			IntegrationID: credential.IntegrationID,
			Label:         credential.Label,
			Active:        credential.Active,
		})
	}
	return views
}

// keyIntegrations drops integrations that cannot accept an API key, so the add
// form never offers a provider the agent cannot complete.
func keyIntegrations(integrations []opencode.Integration) []IntegrationView {
	views := make([]IntegrationView, 0, len(integrations))
	for _, integration := range integrations {
		for _, method := range integration.Methods {
			if method.Type == "key" {
				views = append(views, IntegrationView{ID: integration.ID, Name: integration.Name})
				break
			}
		}
	}
	return views
}
