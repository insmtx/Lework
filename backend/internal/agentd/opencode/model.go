package opencode

import (
	"context"
	"encoding/json"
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
}

// Credential deliberately omits value: the server returns the plaintext key in
// it, and nothing above this layer may see or forward that value.
type Credential struct {
	ID            string `json:"id"`
	IntegrationID string `json:"integrationID"`
	Label         string `json:"label"`
	Active        bool   `json:"active"`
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
