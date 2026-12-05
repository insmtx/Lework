package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/modelconfig"
	"github.com/insmtx/lework/backend/internal/agentd/opencode"
)

const (
	maxProviderNameLen  = 128
	maxModelNameLen     = 128
	maxModelIDLen       = 128
	maxCredentialKeyLen = 512
)

// Stable error prefixes the control plane and app match on; the rest of the
// message is for the user and never contains a key.
var (
	errOpenCodeStopped = errors.New("opencode_stopped: OpenCode 未运行，请先启动")
	errOverlayInactive = errors.New("overlay_inactive: lework 未接管这台电脑的 OpenCode 配置")
	errProviderExists  = errors.New("provider_exists: 该 Provider ID 已被现有 Provider 占用")
	errReloadTimeout   = errors.New("reload_timeout: OpenCode 未在限定时间内应用配置")
)

// DefaultModelParams sets the overlay model; nil clears it.
type DefaultModelParams struct {
	Model *string `json:"model"`
}

// ProviderSaveParams creates or replaces one OpenAI-compatible provider. Key is
// optional so editing a provider does not require re-entering the secret.
type ProviderSaveParams struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	BaseURL   string `json:"base_url"`
	ModelID   string `json:"model_id"`
	ModelName string `json:"model_name"`
	Key       string `json:"key"`
}

// ProviderDeleteParams removes a managed provider.
type ProviderDeleteParams struct {
	ID string `json:"id"`
}

// CredentialSaveParams stores a new active API key for a provider.
type CredentialSaveParams struct {
	ProviderID string `json:"provider_id"`
	Key        string `json:"key"`
}

// CredentialDeleteParams removes one credential by id.
type CredentialDeleteParams struct {
	CredentialID string `json:"credential_id"`
}

// modelDefaultSet writes the default model to the overlay, reloads, and waits
// for OpenCode to report it. A stale default is rolled back.
func (h *Handler) modelDefaultSet(ctx context.Context, params json.RawMessage) (any, error) {
	var in DefaultModelParams
	if err := decodeParams("model.default.set", params, &in); err != nil {
		return nil, err
	}
	model := ""
	if in.Model != nil {
		trimmed, err := normalizeModel(*in.Model)
		if err != nil {
			return nil, err
		}
		model = trimmed
	}

	h.modelMu.Lock()
	defer h.modelMu.Unlock()

	directory, err := h.requireModelWrite(ctx, true)
	if err != nil {
		return nil, err
	}
	cfg, err := h.modelStore.Load()
	if err != nil {
		return nil, err
	}
	old := cfg
	cfg.Model = model
	if err := h.modelStore.Save(cfg); err != nil {
		return nil, err
	}

	ok := func() bool {
		if model == "" {
			// Dropping the overlay key deterministically falls back to the other
			// config layers; there is no single "cleared" value to observe, so
			// a successful reload is the acceptance criterion.
			return true
		}
		current, err := h.opencode.DefaultModel(ctx, directory)
		if err != nil {
			return false
		}
		providerID, modelID, _ := strings.Cut(model, "/")
		return current != nil && current.ProviderID == providerID && current.ModelID == modelID
	}
	if err := h.applyAndWait(ctx, ok); err != nil {
		h.restoreOverlay(ctx, old)
		return nil, err
	}
	return h.modelSnapshot(ctx)
}

// providerSave writes the provider into the overlay, stores its key when one
// was supplied, and reloads once. Any failure restores both the overlay and the
// credential so half a provider is never left behind.
func (h *Handler) providerSave(ctx context.Context, params json.RawMessage) (any, error) {
	var in ProviderSaveParams
	if err := decodeParams("provider.save", params, &in); err != nil {
		return nil, err
	}
	in.ID = strings.TrimSpace(in.ID)
	in.Name = strings.TrimSpace(in.Name)
	in.BaseURL = strings.TrimSpace(in.BaseURL)
	if err := validateProvider(in); err != nil {
		return nil, err
	}

	h.modelMu.Lock()
	defer h.modelMu.Unlock()

	directory, err := h.requireModelWrite(ctx, true)
	if err != nil {
		return nil, err
	}
	cfg, err := h.modelStore.Load()
	if err != nil {
		return nil, err
	}
	old := cfg
	_, managed := cfg.Providers[in.ID]
	if !managed {
		exists, err := h.providerIDExists(ctx, directory, in.ID)
		if err != nil {
			return nil, err
		}
		if exists {
			return nil, errProviderExists
		}
	}

	cfg.Providers = cloneProviders(cfg.Providers)
	cfg.Providers[in.ID] = modelconfig.NewProvider(in.ID, in.Name, in.BaseURL, in.ModelID, in.ModelName)
	// Replacing the model under a provider leaves a default that points at the
	// old id dangling; clear it so the snapshot matches what the user sees.
	if providerID, modelID, found := strings.Cut(cfg.Model, "/"); found && providerID == in.ID && modelID != in.ModelID {
		cfg.Model = ""
	}
	if err := h.modelStore.Save(cfg); err != nil {
		return nil, err
	}

	credentialID := ""
	if in.Key != "" {
		credential, err := h.opencode.CreateCredential(ctx, opencode.CredentialInput{
			IntegrationID: in.ID,
			Label:         "lework",
			Value:         opencode.CredentialValue{Type: "key", Key: in.Key},
			Activate:      true,
		})
		if err != nil {
			h.restoreOverlay(ctx, old)
			return nil, fmt.Errorf("save provider credential: %w", err)
		}
		credentialID = credential.ID
	}

	ok := func() bool {
		providers, err := h.opencode.ListProviders(ctx, directory)
		if err != nil {
			return false
		}
		applied := false
		for _, provider := range providers {
			if provider.ID == in.ID && provider.Activation != "disabled" {
				applied = true
				break
			}
		}
		if !applied || in.Key == "" {
			return applied
		}
		models, err := h.opencode.ListModels(ctx, directory)
		if err != nil {
			return false
		}
		for _, model := range models {
			if model.ProviderID == in.ID {
				return true
			}
		}
		return false
	}
	if err := h.applyAndWait(ctx, ok); err != nil {
		h.restoreOverlay(ctx, old)
		if credentialID != "" {
			_ = h.opencode.DeleteCredential(ctx, credentialID)
			_ = h.opencode.Reload(ctx)
		}
		return nil, err
	}
	return h.modelSnapshot(ctx)
}

// providerDelete removes the overlay entry, clears a default that pointed at it,
// waits for the provider to disappear, then deletes its credentials on a
// best-effort basis.
func (h *Handler) providerDelete(ctx context.Context, params json.RawMessage) (any, error) {
	var in ProviderDeleteParams
	if err := decodeParams("provider.delete", params, &in); err != nil {
		return nil, err
	}
	in.ID = strings.TrimSpace(in.ID)
	if in.ID == "" {
		return nil, errors.New("provider.delete: id is required")
	}

	h.modelMu.Lock()
	defer h.modelMu.Unlock()

	directory, err := h.requireModelWrite(ctx, true)
	if err != nil {
		return nil, err
	}
	cfg, err := h.modelStore.Load()
	if err != nil {
		return nil, err
	}
	if _, ok := cfg.Providers[in.ID]; !ok {
		return h.modelSnapshot(ctx)
	}
	old := cfg

	providers := cloneProviders(cfg.Providers)
	delete(providers, in.ID)
	cfg.Providers = providers
	if cfg.Model != "" {
		if providerID, _, found := strings.Cut(cfg.Model, "/"); found && providerID == in.ID {
			cfg.Model = ""
		}
	}
	if err := h.modelStore.Save(cfg); err != nil {
		return nil, err
	}

	ok := func() bool {
		listed, err := h.opencode.ListProviders(ctx, directory)
		if err != nil {
			return false
		}
		for _, provider := range listed {
			if provider.ID == in.ID {
				return false
			}
		}
		return true
	}
	if err := h.applyAndWait(ctx, ok); err != nil {
		h.restoreOverlay(ctx, old)
		return nil, err
	}

	if credentials, err := h.opencode.ListCredentials(ctx); err == nil {
		deleted := false
		for _, credential := range credentials {
			if credential.IntegrationID == in.ID {
				if err := h.opencode.DeleteCredential(ctx, credential.ID); err == nil {
					deleted = true
				}
			}
		}
		if deleted {
			// The provider is already gone from the overlay; refresh once so the
			// returned snapshot does not keep the deleted credentials.
			_ = h.opencode.Reload(ctx)
		}
	}
	return h.modelSnapshot(ctx)
}

// credentialSave adds an active key and waits until the provider becomes usable.
// A timeout deletes the new credential so the previous key stays active.
func (h *Handler) credentialSave(ctx context.Context, params json.RawMessage) (any, error) {
	var in CredentialSaveParams
	if err := decodeParams("credential.save", params, &in); err != nil {
		return nil, err
	}
	in.ProviderID = strings.TrimSpace(in.ProviderID)
	if in.ProviderID == "" {
		return nil, errors.New("credential.save: provider_id is required")
	}
	if err := validateKey(in.Key); err != nil {
		return nil, err
	}

	h.modelMu.Lock()
	defer h.modelMu.Unlock()

	directory, err := h.requireModelWrite(ctx, false)
	if err != nil {
		return nil, err
	}
	credential, err := h.opencode.CreateCredential(ctx, opencode.CredentialInput{
		IntegrationID: in.ProviderID,
		Label:         "lework",
		Value:         opencode.CredentialValue{Type: "key", Key: in.Key},
		Activate:      true,
	})
	if err != nil {
		return nil, fmt.Errorf("save credential: %w", err)
	}

	ok := func() bool {
		credentials, err := h.opencode.ListCredentials(ctx)
		if err == nil {
			for _, item := range credentials {
				if item.IntegrationID == in.ProviderID && item.Active {
					return true
				}
			}
		}
		models, err := h.opencode.ListModels(ctx, directory)
		if err != nil {
			return false
		}
		for _, model := range models {
			if model.ProviderID == in.ProviderID {
				return true
			}
		}
		return false
	}
	if err := h.applyAndWait(ctx, ok); err != nil {
		if credential.ID != "" {
			_ = h.opencode.DeleteCredential(ctx, credential.ID)
			_ = h.opencode.Reload(ctx)
		}
		return nil, err
	}
	return h.modelSnapshot(ctx)
}

// credentialDelete removes the keys of one integration and waits for the list
// to drop them. Deleting only the active credential would let OpenCode
// reactivate an older one, so the user's "remove key" would silently do
// nothing; every credential of that integration goes.
func (h *Handler) credentialDelete(ctx context.Context, params json.RawMessage) (any, error) {
	var in CredentialDeleteParams
	if err := decodeParams("credential.delete", params, &in); err != nil {
		return nil, err
	}
	in.CredentialID = strings.TrimSpace(in.CredentialID)
	if in.CredentialID == "" {
		return nil, errors.New("credential.delete: credential_id is required")
	}

	h.modelMu.Lock()
	defer h.modelMu.Unlock()

	if _, err := h.requireModelWrite(ctx, false); err != nil {
		return nil, err
	}

	credentials, err := h.opencode.ListCredentials(ctx)
	if err != nil {
		return nil, fmt.Errorf("list credentials: %w", err)
	}
	integrationID := ""
	for _, credential := range credentials {
		if credential.ID == in.CredentialID {
			integrationID = credential.IntegrationID
			break
		}
	}
	targets := []string{in.CredentialID}
	if integrationID != "" {
		targets = targets[:0]
		for _, credential := range credentials {
			if credential.IntegrationID != integrationID {
				continue
			}
			// Only API keys are removed here; OAuth/external entries are not the
			// "密钥" the page shows and may back the user's own login.
			if credential.Method == "key" || credential.ID == in.CredentialID {
				targets = append(targets, credential.ID)
			}
		}
	}
	for _, id := range targets {
		if err := h.opencode.DeleteCredential(ctx, id); err != nil {
			return nil, fmt.Errorf("delete credential: %w", err)
		}
	}

	ok := func() bool {
		credentials, err := h.opencode.ListCredentials(ctx)
		if err != nil {
			return false
		}
		for _, credential := range credentials {
			for _, id := range targets {
				if credential.ID == id {
					return false
				}
			}
			if integrationID != "" && credential.IntegrationID == integrationID && credential.Method == "key" {
				return false
			}
		}
		return true
	}
	if err := h.applyAndWait(ctx, ok); err != nil {
		return nil, err
	}
	return h.modelSnapshot(ctx)
}

// requireModelWrite gates every write on a live, writable OpenCode. Config
// writes additionally need the overlay to be loaded; credential writes work on
// an attached instance too because they do not touch the file.
func (h *Handler) requireModelWrite(ctx context.Context, overlay bool) (string, error) {
	if h.modelStore == nil {
		return "", errOverlayInactive
	}
	healthCtx, cancel := context.WithTimeout(ctx, modelHealthTimeout)
	defer cancel()
	if err := h.opencode.Health(healthCtx); err != nil {
		return "", errOpenCodeStopped
	}
	directory := filepath.Dir(h.modelStore.Path())
	if !overlay {
		return directory, nil
	}
	if h.attachOnly {
		return "", errOverlayInactive
	}
	entries, err := h.opencode.ConfigEntries(ctx, directory)
	if err != nil {
		return "", errOverlayInactive
	}
	for _, entry := range entries {
		if entry.Type == "document" && entry.Path == h.modelStore.Path() {
			return directory, nil
		}
	}
	return "", errOverlayInactive
}

// applyAndWait reloads OpenCode and polls until ok reports success. Query errors
// are treated as "not yet": a reload briefly makes the server unavailable.
func (h *Handler) applyAndWait(ctx context.Context, ok func() bool) error {
	if err := h.opencode.Reload(ctx); err != nil {
		return fmt.Errorf("reload opencode config: %w", err)
	}
	if err := h.waitFor(ctx, ok); err != nil {
		return err
	}
	return nil
}

func (h *Handler) waitFor(ctx context.Context, ok func() bool) error {
	if ok() {
		return nil
	}
	deadline := time.After(h.modelPollTimeout)
	ticker := time.NewTicker(h.modelPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline:
			return errReloadTimeout
		case <-ticker.C:
			if ok() {
				return nil
			}
		}
	}
}

// restoreOverlay puts the previous document back and reloads; the reload error
// is ignored because the caller is already returning the original failure.
func (h *Handler) restoreOverlay(ctx context.Context, cfg modelconfig.Config) {
	if h.modelStore == nil {
		return
	}
	if err := h.modelStore.Save(cfg); err != nil {
		return
	}
	_ = h.opencode.Reload(ctx)
}

func (h *Handler) providerIDExists(ctx context.Context, directory, id string) (bool, error) {
	providers, err := h.opencode.ListProviders(ctx, directory)
	if err != nil {
		return false, fmt.Errorf("list providers: %w", err)
	}
	for _, provider := range providers {
		if provider.ID == id {
			return true, nil
		}
	}
	integrations, err := h.opencode.ListIntegrations(ctx, directory)
	if err != nil {
		return false, fmt.Errorf("list integrations: %w", err)
	}
	for _, integration := range integrations {
		if integration.ID == id {
			return true, nil
		}
	}
	return false, nil
}

func validateProvider(in ProviderSaveParams) error {
	if err := modelconfig.ValidateProviderID(in.ID); err != nil {
		return fmt.Errorf("provider.save: %w", err)
	}
	if in.Name == "" {
		return errors.New("provider.save: name is required")
	}
	if len(in.Name) > maxProviderNameLen {
		return fmt.Errorf("provider.save: name is longer than %d characters", maxProviderNameLen)
	}
	if err := modelconfig.ValidateBaseURL(in.BaseURL); err != nil {
		return fmt.Errorf("provider.save: %w", err)
	}
	if in.ModelID == "" {
		return errors.New("provider.save: model_id is required")
	}
	if len(in.ModelID) > maxModelIDLen {
		return fmt.Errorf("provider.save: model_id is longer than %d characters", maxModelIDLen)
	}
	if in.ModelName == "" {
		return errors.New("provider.save: model_name is required")
	}
	if len(in.ModelName) > maxModelNameLen {
		return fmt.Errorf("provider.save: model_name is longer than %d characters", maxModelNameLen)
	}
	if in.Key != "" {
		if err := validateKey(in.Key); err != nil {
			return err
		}
	}
	return nil
}

func validateKey(key string) error {
	if strings.TrimSpace(key) == "" {
		return errors.New("api key is required")
	}
	if len(key) > maxCredentialKeyLen {
		return fmt.Errorf("api key is longer than %d characters", maxCredentialKeyLen)
	}
	return nil
}

func normalizeModel(model string) (string, error) {
	model = strings.TrimSpace(model)
	providerID, modelID, found := strings.Cut(model, "/")
	if !found || providerID == "" || modelID == "" {
		return "", errors.New("model.default.set: model must be provider/model")
	}
	return model, nil
}

func cloneProviders(providers map[string]modelconfig.Provider) map[string]modelconfig.Provider {
	cloned := make(map[string]modelconfig.Provider, len(providers)+1)
	for id, provider := range providers {
		cloned[id] = provider
	}
	return cloned
}
