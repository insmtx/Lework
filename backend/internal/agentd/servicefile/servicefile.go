// Package servicefile publishes the local OpenCode service endpoint owned by
// the lework agent so a same-user TUI can attach to it, and reads the endpoint
// OpenCode itself registered so the agent can attach to the user's service.
//
// The file carries the HTTP basic-auth password, so it is written 0600 and its
// directory 0700. Passwords must never be logged or echoed in errors; callers
// only pass the value into the child environment.
package servicefile

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// fileName is fixed so every lework process on the node agrees on the location
// without additional discovery.
const fileName = "opencode-service.json"

// serviceFileName is the registration name OpenCode itself uses under
// $XDG_STATE_HOME/opencode.
const serviceFileName = "service.json"

// passwordFileName persists a generated password across agent restarts. A
// running TUI keeps the password from its own environment, so a fresh value
// would leave it retrying forever with "Authentication required".
const passwordFileName = "opencode-password"

// codexFileName and codexTokenFileName live in the lework state directory next
// to the OpenCode endpoint so `lework codex` finds them by the same rules.
const (
	codexFileName      = "codex-service.json"
	codexTokenFileName = "codex-ws-token"
)

// dshFileName lives next to the OpenCode/Codex endpoints so `lework dsh` finds
// it by the same rules.
const dshFileName = "dsh-service.json"

// managedConfigFileName is the OpenCode overlay the agent injects through
// OPENCODE_CONFIG. It sits beside the published endpoint so both follow the
// same per-user state rules.
const managedConfigFileName = "opencode-managed.json"

// controlPlaneFileName publishes the control plane base URL so a zero-argument
// `lework ctl` can find the server this node registered with.
const controlPlaneFileName = "control-plane.json"

// Info is the published endpoint and credential of the agent-owned OpenCode
// service. PID identifies the agent process that wrote it, so a second agent
// does not remove another instance's file on shutdown.
type Info struct {
	URL      string    `json:"url"`
	Password string    `json:"password"`
	Port     int       `json:"port"`
	PID      int       `json:"pid"`
	Updated  time.Time `json:"updated"`
}

// Path returns the per-user state file path. XDG_STATE_HOME wins when set;
// otherwise the XDG default under the home directory is used. A node without a
// resolvable home directory cannot publish or read the endpoint.
func Path() (string, error) {
	return statePath(fileName)
}

// ManagedConfigPath returns the overlay file the agent passes to OpenCode via
// OPENCODE_CONFIG. It sits next to the published endpoint so both follow the
// same per-user state rules.
func ManagedConfigPath() (string, error) {
	return statePath(managedConfigFileName)
}

// statePath resolves a file under the per-user lework state directory. XDG
// wins when set; otherwise the XDG default under the home directory is used.
func statePath(name string) (string, error) {
	if dir := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); dir != "" {
		return filepath.Join(dir, "lework", name), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory for lework state file: %w", err)
	}
	return filepath.Join(home, ".local", "state", "lework", name), nil
}

// Write publishes info atomically: the temporary file is created 0600 in the
// destination directory and renamed over the previous file, so a concurrent
// reader never observes a half-written endpoint.
func Write(info Info) error {
	if strings.TrimSpace(info.URL) == "" {
		return errors.New("servicefile: url is required")
	}
	if info.Password == "" {
		return errors.New("servicefile: password is required")
	}
	if info.Updated.IsZero() {
		info.Updated = time.Now().UTC()
	}

	path, err := Path()
	if err != nil {
		return err
	}

	data, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return fmt.Errorf("encode service file: %w", err)
	}
	data = append(data, '\n')

	if err := writeAtomic(path, data); err != nil {
		return fmt.Errorf("write service file %s: %w", path, err)
	}
	return nil
}

// LoadOrCreatePassword returns the persisted generated password, storing
// candidate on first use. It exists so a restarted agent keeps the same
// credential and an attached TUI can reconnect without being relaunched.
func LoadOrCreatePassword(candidate string) (string, error) {
	if candidate == "" {
		return "", errors.New("servicefile: password is required")
	}
	path, err := Path()
	if err != nil {
		return "", err
	}
	passwordPath := filepath.Join(filepath.Dir(path), passwordFileName)

	data, err := os.ReadFile(passwordPath)
	if err == nil {
		if saved := strings.TrimSpace(string(data)); saved != "" {
			return saved, nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("read opencode password %s: %w", passwordPath, err)
	}

	if err := writeAtomic(passwordPath, []byte(candidate+"\n")); err != nil {
		return "", fmt.Errorf("store opencode password %s: %w", passwordPath, err)
	}
	return candidate, nil
}

// writeAtomic replaces path with data through a 0600 temp file in the same
// directory, so a concurrent reader never observes a partial value.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create state directory %s: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary file: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temporary file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temporary file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}

// Read loads the published endpoint. A missing file is reported as
// fs.ErrNotExist so callers can tell "agent not running" from a broken file.
func Read() (Info, error) {
	path, err := Path()
	if err != nil {
		return Info{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Info{}, fmt.Errorf("read service file %s: %w", path, err)
	}

	var info Info
	if err := json.Unmarshal(data, &info); err != nil {
		return Info{}, fmt.Errorf("decode service file %s: %w", path, err)
	}
	if strings.TrimSpace(info.URL) == "" || info.Password == "" {
		return Info{}, fmt.Errorf("decode service file %s: invalid service file", path)
	}
	return info, nil
}

// OpenCodeEndpoint is the shared OpenCode service registered by
// `opencode serve --service`. It is the same endpoint a user TUI talks to;
// attaching to it is the only way to see that TUI's live session state,
// because OpenCode's event stream is process-local and never replayed.
type OpenCodeEndpoint struct {
	URL      string `json:"url"`
	Password string `json:"password"`
	PID      int    `json:"pid"`
}

// OpenCodePath returns OpenCode's own service registration path. It follows
// OpenCode's XDG state layout rather than the lework directory so the agent
// never writes next to the user's service credentials.
func OpenCodePath() (string, error) {
	if dir := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); dir != "" {
		return filepath.Join(dir, "opencode", serviceFileName), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory for shared opencode service file: %w", err)
	}
	return filepath.Join(home, ".local", "state", "opencode", serviceFileName), nil
}

// ReadOpenCode loads the user's registered service endpoint. A missing file is
// reported as fs.ErrNotExist so the caller can fall back to a private service
// without treating "no shared service" as an error.
func ReadOpenCode() (OpenCodeEndpoint, error) {
	path, err := OpenCodePath()
	if err != nil {
		return OpenCodeEndpoint{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return OpenCodeEndpoint{}, fmt.Errorf("read shared opencode service file %s: %w", path, err)
	}

	var endpoint OpenCodeEndpoint
	if err := json.Unmarshal(data, &endpoint); err != nil {
		return OpenCodeEndpoint{}, fmt.Errorf("decode shared opencode service file %s: %w", path, err)
	}
	if strings.TrimSpace(endpoint.URL) == "" || endpoint.Password == "" {
		return OpenCodeEndpoint{}, fmt.Errorf("decode shared opencode service file %s: missing url or password", path)
	}
	return endpoint, nil
}

// Remove deletes the published endpoint. It is safe to call when the file is
// already gone, which keeps agent shutdown idempotent.
func Remove() error {
	path, err := Path()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove service file %s: %w", path, err)
	}
	return nil
}

// CodexInfo is the published endpoint and credential of the agent-owned Codex
// app-server. PID identifies the agent process that wrote it, so a second agent
// does not remove another instance's file on shutdown.
type CodexInfo struct {
	URL     string    `json:"url"`
	Token   string    `json:"token"`
	PID     int       `json:"pid"`
	Updated time.Time `json:"updated"`
}

// CodexTokenPath returns the path that persists the Codex WebSocket token.
func CodexTokenPath() (string, error) {
	return statePath(codexTokenFileName)
}

// WriteCodex publishes info atomically, like Write, so a concurrent reader
// never observes a half-written endpoint.
func WriteCodex(info CodexInfo) error {
	if strings.TrimSpace(info.URL) == "" {
		return errors.New("servicefile: url is required")
	}
	if info.Token == "" {
		return errors.New("servicefile: token is required")
	}
	if info.Updated.IsZero() {
		info.Updated = time.Now().UTC()
	}

	path, err := statePath(codexFileName)
	if err != nil {
		return err
	}

	data, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return fmt.Errorf("encode codex service file: %w", err)
	}
	data = append(data, '\n')

	if err := writeAtomic(path, data); err != nil {
		return fmt.Errorf("write codex service file %s: %w", path, err)
	}
	return nil
}

// LoadOrCreateCodexToken returns the persisted token, storing candidate on
// first use, so a restarted agent keeps the credential a TUI already holds.
func LoadOrCreateCodexToken(candidate string) (string, error) {
	if candidate == "" {
		return "", errors.New("servicefile: token is required")
	}
	tokenPath, err := CodexTokenPath()
	if err != nil {
		return "", err
	}

	data, err := os.ReadFile(tokenPath)
	if err == nil {
		if saved := strings.TrimSpace(string(data)); saved != "" {
			return saved, nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("read codex token %s: %w", tokenPath, err)
	}

	if err := writeAtomic(tokenPath, []byte(candidate+"\n")); err != nil {
		return "", fmt.Errorf("store codex token %s: %w", tokenPath, err)
	}
	return candidate, nil
}

// ReadCodex loads the published Codex endpoint. A missing file is reported as
// fs.ErrNotExist so callers can tell "agent not running" from a broken file.
func ReadCodex() (CodexInfo, error) {
	path, err := statePath(codexFileName)
	if err != nil {
		return CodexInfo{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return CodexInfo{}, fmt.Errorf("read codex service file %s: %w", path, err)
	}

	var info CodexInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return CodexInfo{}, fmt.Errorf("decode codex service file %s: %w", path, err)
	}
	if strings.TrimSpace(info.URL) == "" || info.Token == "" {
		return CodexInfo{}, fmt.Errorf("decode codex service file %s: invalid codex service file", path)
	}
	return info, nil
}

// RemoveCodex deletes the published Codex endpoint, idempotently like Remove.
func RemoveCodex() error {
	path, err := statePath(codexFileName)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove codex service file %s: %w", path, err)
	}
	return nil
}

// DshInfo is the published endpoint and credential of the agent-owned DSH
// engine. Port and PID identify it so a same-user TUI can attach without
// additional discovery.
type DshInfo struct {
	URL     string    `json:"url"`
	Token   string    `json:"token"`
	Port    int       `json:"port"`
	PID     int       `json:"pid"`
	Updated time.Time `json:"updated"`
}

// WriteDsh publishes info atomically, like WriteCodex, so a concurrent reader
// never observes a half-written endpoint.
func WriteDsh(info DshInfo) error {
	if strings.TrimSpace(info.URL) == "" {
		return errors.New("servicefile: url is required")
	}
	if info.Token == "" {
		return errors.New("servicefile: token is required")
	}
	if info.Updated.IsZero() {
		info.Updated = time.Now().UTC()
	}

	path, err := statePath(dshFileName)
	if err != nil {
		return err
	}

	data, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return fmt.Errorf("encode dsh service file: %w", err)
	}
	data = append(data, '\n')

	if err := writeAtomic(path, data); err != nil {
		return fmt.Errorf("write dsh service file %s: %w", path, err)
	}
	return nil
}

// ReadDsh loads the published DSH endpoint. A missing file is reported as
// fs.ErrNotExist so callers can tell "engine not running" from a broken file.
func ReadDsh() (DshInfo, error) {
	path, err := statePath(dshFileName)
	if err != nil {
		return DshInfo{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return DshInfo{}, fmt.Errorf("read dsh service file %s: %w", path, err)
	}

	var info DshInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return DshInfo{}, fmt.Errorf("decode dsh service file %s: %w", path, err)
	}
	if strings.TrimSpace(info.URL) == "" || info.Token == "" {
		return DshInfo{}, fmt.Errorf("decode dsh service file %s: invalid dsh service file", path)
	}
	return info, nil
}

// RemoveDsh deletes the published DSH endpoint, idempotently like Remove.
func RemoveDsh() error {
	path, err := statePath(dshFileName)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove dsh service file %s: %w", path, err)
	}
	return nil
}

// ControlPlaneInfo is the published control plane base URL.
type ControlPlaneInfo struct {
	URL string `json:"url"`
}

// NormalizeControlPlaneURL turns the agent's websocket endpoint into the HTTP(S)
// base URL a CLI dials. The path and query identify the agent channel rather
// than the server, so they are dropped.
func NormalizeControlPlaneURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("servicefile: control plane url is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("parse control plane url %q: %w", raw, err)
	}
	switch u.Scheme {
	case "ws":
		u.Scheme = "http"
	case "wss":
		u.Scheme = "https"
	case "http", "https":
	default:
		return "", fmt.Errorf("servicefile: unsupported control plane url scheme %q", u.Scheme)
	}
	if u.Host == "" {
		return "", fmt.Errorf("servicefile: control plane url %q has no host", raw)
	}
	u.Path = ""
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

// WriteControlPlane publishes the normalized control plane base URL atomically,
// so a concurrent CLI never reads a half-written address.
func WriteControlPlane(raw string) error {
	normalized, err := NormalizeControlPlaneURL(raw)
	if err != nil {
		return err
	}
	path, err := statePath(controlPlaneFileName)
	if err != nil {
		return err
	}

	data, err := json.MarshalIndent(ControlPlaneInfo{URL: normalized}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode control plane file: %w", err)
	}
	data = append(data, '\n')

	if err := writeAtomic(path, data); err != nil {
		return fmt.Errorf("write control plane file %s: %w", path, err)
	}
	return nil
}

// ReadControlPlane returns the published control plane base URL. A missing file
// is reported as fs.ErrNotExist so callers can tell "agent not running" from a
// broken file.
func ReadControlPlane() (string, error) {
	path, err := statePath(controlPlaneFileName)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read control plane file %s: %w", path, err)
	}

	var info ControlPlaneInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return "", fmt.Errorf("decode control plane file %s: %w", path, err)
	}
	normalized, err := NormalizeControlPlaneURL(info.URL)
	if err != nil {
		return "", fmt.Errorf("decode control plane file %s: %w", path, err)
	}
	return normalized, nil
}
