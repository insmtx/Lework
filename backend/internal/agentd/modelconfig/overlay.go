// Package modelconfig reads and writes the OpenCode overlay the lework agent
// injects through OPENCODE_CONFIG. The file only carries fields lework manages
// (default model and custom providers); API keys live in OpenCode's own
// credential store, never here.
package modelconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// aiProviderPackage is the OpenCode package that speaks the OpenAI-compatible
// wire protocol; every provider created here uses it.
const aiProviderPackage = "@opencode/ai/providers/openai-compatible"

const (
	maxProviderIDLen = 64
)

// providerIDPattern keeps ids usable as map keys and URL path segments. A
// leading digit is fine; uppercase, underscore and dash-leading ids are not.
var providerIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// Config is the overlay document. Unknown fields OpenCode may add are ignored
// on read and dropped on the next write; this file belongs to lework.
type Config struct {
	Model     string              `json:"model,omitempty"`
	Providers map[string]Provider `json:"providers,omitempty"`
}

// Provider declares one OpenAI-compatible provider.
type Provider struct {
	Name     string           `json:"name"`
	Package  string           `json:"package"`
	Settings Settings         `json:"settings"`
	Models   map[string]Model `json:"models"`
}

// Settings holds the provider endpoint. Only baseURL is managed today.
type Settings struct {
	BaseURL string `json:"baseURL,omitempty"`
}

// Model is one selectable model under a provider.
type Model struct {
	ModelID string `json:"modelID"`
	Name    string `json:"name"`
}

// Store is an overlay file at a fixed path.
type Store struct {
	path string
}

// New returns a store for path. The file is created lazily by Ensure or Save.
func New(path string) *Store {
	return &Store{path: path}
}

// Path returns the overlay path, useful for detecting whether OpenCode loaded
// the document through GET /api/config.
func (s *Store) Path() string {
	return s.path
}

// Ensure creates an empty overlay when none exists. A read failure other than
// fs.ErrNotExist is returned: recreating a corrupt or unreadable file would
// silently discard the user's managed providers.
func (s *Store) Ensure() error {
	if _, err := os.Stat(s.path); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("stat overlay %s: %w", s.path, err)
	}
	if err := s.Save(Config{}); err != nil {
		return fmt.Errorf("create overlay %s: %w", s.path, err)
	}
	return nil
}

// Load reads the overlay. A missing file is an empty config, not an error.
func (s *Store) Load() (Config, error) {
	var cfg Config
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Config{}, nil
		}
		return Config{}, fmt.Errorf("read overlay %s: %w", s.path, err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("decode overlay %s: %w", s.path, err)
	}
	return cfg, nil
}

// Save replaces the overlay atomically. The temp file is created 0600 in the
// destination directory, so a concurrent reader never sees a partial document
// and the state directory stays private.
func (s *Store) Save(cfg Config) error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create overlay directory %s: %w", dir, err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode overlay: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, "."+filepath.Base(s.path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("create overlay temp file: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write overlay temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close overlay temp file: %w", err)
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		return fmt.Errorf("replace overlay %s: %w", s.path, err)
	}
	return nil
}

// NewProvider builds a provider entry for an OpenAI-compatible endpoint.
func NewProvider(_, name, baseURL, modelID, modelName string) Provider {
	return Provider{
		Name:     name,
		Package:  aiProviderPackage,
		Settings: Settings{BaseURL: baseURL},
		Models: map[string]Model{
			modelID: {ModelID: modelID, Name: modelName},
		},
	}
}

// ValidateProviderID rejects ids that cannot be used as a path segment or that
// could shadow a built-in provider with a different spelling.
func ValidateProviderID(id string) error {
	if id == "" {
		return errors.New("provider id is required")
	}
	if len(id) > maxProviderIDLen {
		return fmt.Errorf("provider id is longer than %d characters", maxProviderIDLen)
	}
	if !providerIDPattern.MatchString(id) {
		return errors.New("provider id must match [a-z0-9][a-z0-9-]*")
	}
	return nil
}

// ValidateBaseURL accepts only http(s) URLs with a host. Other schemes would be
// rejected by OpenCode later, after the overlay was already rewritten.
func ValidateBaseURL(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return errors.New("base url is required")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("base url is invalid: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("base url must use http or https")
	}
	if u.Host == "" {
		return errors.New("base url must include a host")
	}
	return nil
}
