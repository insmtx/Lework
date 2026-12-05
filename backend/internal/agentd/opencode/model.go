package opencode

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Provider is the subset of Provider.Info the model settings page needs.
type Provider struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Activation    string `json:"activation"`
	IntegrationID string `json:"integrationID"`
	Package       string `json:"package"`
}

// Model is the subset of Model.Info the model settings page needs.
type Model struct {
	ID         string `json:"id"`
	ModelID    string `json:"modelID"`
	ProviderID string `json:"providerID"`
	Name       string `json:"name"`
	// Enabled is a pointer because fixtures and older servers may omit it; a
	// missing value must not hide every model.
	Enabled *bool `json:"enabled"`
}

// Credential deliberately omits the plaintext key: nothing above this layer may
// see or forward it. Method keeps value.type (key/oauth/external) so an
// explicit key removal can leave OAuth/external logins alone.
type Credential struct {
	ID            string `json:"id"`
	IntegrationID string `json:"integrationID"`
	Label         string `json:"label"`
	Active        bool   `json:"active"`
	Method        string `json:"-"`
}

// UnmarshalJSON reads value.type without retaining any other part of the
// credential payload, and keeps the marshalled shape free of `value`.
func (c *Credential) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID            string `json:"id"`
		IntegrationID string `json:"integrationID"`
		Label         string `json:"label"`
		Active        bool   `json:"active"`
		Value         struct {
			Type string `json:"type"`
		} `json:"value"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	c.ID = raw.ID
	c.IntegrationID = raw.IntegrationID
	c.Label = raw.Label
	c.Active = raw.Active
	c.Method = raw.Value.Type
	return nil
}

// CredentialInput is the create payload. Value carries the key only on the way
// in; the response is decoded into Credential, which cannot hold it.
type CredentialInput struct {
	IntegrationID string          `json:"integrationID"`
	Label         string          `json:"label"`
	Value         CredentialValue `json:"value"`
	Activate      bool            `json:"activate"`
}

// CredentialValue is the secret itself.
type CredentialValue struct {
	Type string `json:"type"`
	Key  string `json:"key"`
}

// Integration is a provider's connectable integration; only key methods can be
// offered as an API-key form.
type Integration struct {
	ID      string              `json:"id"`
	Name    string              `json:"name"`
	Methods []IntegrationMethod `json:"methods"`
}

// IntegrationMethod is one way to connect an integration.
type IntegrationMethod struct {
	Type string `json:"type"`
}

// ConfigEntry is one loaded config document or directory.
type ConfigEntry struct {
	Type string `json:"type"`
	Path string `json:"path"`
}

// locationQuery builds the location[directory] deepObject query used by the
// location-scoped endpoints. doJSONAt's directory header is not equivalent.
func locationQuery(directory string) string {
	if directory == "" {
		return ""
	}
	return "?" + url.Values{"location[directory]": {directory}}.Encode()
}

// ListProviders returns the providers visible in directory.
func (c *Client) ListProviders(ctx context.Context, directory string) ([]Provider, error) {
	var providers []Provider
	if err := c.doData(ctx, http.MethodGet, "/api/provider"+locationQuery(directory), nil, &providers); err != nil {
		return nil, err
	}
	return providers, nil
}

// ListModels returns the chat models visible in directory.
func (c *Client) ListModels(ctx context.Context, directory string) ([]Model, error) {
	var models []Model
	if err := c.doData(ctx, http.MethodGet, "/api/model"+locationQuery(directory), nil, &models); err != nil {
		return nil, err
	}
	return models, nil
}

// DefaultModel returns the default model for directory, or nil when none is
// configured. doData rejects null, so this decodes the envelope by hand.
func (c *Client) DefaultModel(ctx context.Context, directory string) (*Model, error) {
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/model/default"+locationQuery(directory), nil, &envelope); err != nil {
		return nil, err
	}
	if len(envelope.Data) == 0 || strings.TrimSpace(string(envelope.Data)) == "null" {
		return nil, nil
	}
	var model Model
	if err := json.Unmarshal(envelope.Data, &model); err != nil {
		return nil, err
	}
	return &model, nil
}

// ListSessionModels returns the models a session in directory can use, plus the
// engine default. The model id is the provider-local id OpenCode accepts on the
// session model endpoint; it is not a provider/model composite.
func (c *Client) ListSessionModels(ctx context.Context, directory string) (ModelCatalog, error) {
	models, err := c.ListModels(ctx, directory)
	if err != nil {
		return ModelCatalog{}, err
	}
	def, err := c.DefaultModel(ctx, directory)
	if err != nil {
		return ModelCatalog{}, err
	}
	options := make([]ModelOption, 0, len(models))
	for _, m := range models {
		options = append(options, ModelOption{ProviderID: m.ProviderID, ID: m.ID, Name: m.Name})
	}
	catalog := ModelCatalog{Models: options}
	if def != nil {
		catalog.Default = &ModelRef{ProviderID: def.ProviderID, ID: def.ID}
	}
	return catalog, nil
}

// SelectSessionModel switches the session to the given provider-local model.
// OpenCode answers 204 even for ids it does not know, so callers must pass an
// id copied from ListSessionModels.
func (c *Client) SelectSessionModel(ctx context.Context, sessionID, providerID, modelID string) error {
	if modelID == "" {
		return fmt.Errorf("select session model: model id is required")
	}
	body := struct {
		Model ModelRef `json:"model"`
	}{Model: ModelRef{ProviderID: providerID, ID: modelID}}
	return c.doJSON(ctx, http.MethodPost, "/api/session/"+url.PathEscape(sessionID)+"/model", body, nil)
}

// ListCredentials returns credential metadata. Keys never leave OpenCode.
func (c *Client) ListCredentials(ctx context.Context) ([]Credential, error) {
	var credentials []Credential
	if err := c.doData(ctx, http.MethodGet, "/api/credential", nil, &credentials); err != nil {
		return nil, err
	}
	return credentials, nil
}

// CreateCredential stores a key and optionally makes it the active credential.
func (c *Client) CreateCredential(ctx context.Context, in CredentialInput) (Credential, error) {
	var credential Credential
	if err := c.doData(ctx, http.MethodPost, "/api/credential", in, &credential); err != nil {
		return Credential{}, err
	}
	return credential, nil
}

// DeleteCredential removes one credential. Deleting the active credential makes
// OpenCode fall back to the previous one, which is why replacing a key keeps the
// old entry instead of deleting it first.
func (c *Client) DeleteCredential(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/credential/"+url.PathEscape(id), nil, nil)
}

// ListIntegrations returns the provider integrations visible in directory.
func (c *Client) ListIntegrations(ctx context.Context, directory string) ([]Integration, error) {
	var integrations []Integration
	if err := c.doData(ctx, http.MethodGet, "/api/integration"+locationQuery(directory), nil, &integrations); err != nil {
		return nil, err
	}
	return integrations, nil
}

// ConfigEntries lists the loaded config documents and directories. The overlay
// is active when its path appears here.
func (c *Client) ConfigEntries(ctx context.Context, directory string) ([]ConfigEntry, error) {
	var entries []ConfigEntry
	if err := c.doJSON(ctx, http.MethodGet, "/api/config"+locationQuery(directory), nil, &entries); err != nil {
		return nil, err
	}
	return entries, nil
}

// Reload asks OpenCode to reload configuration from disk. It returns 204.
func (c *Client) Reload(ctx context.Context) error {
	return c.doJSON(ctx, http.MethodPost, "/api/location/reload", nil, nil)
}
