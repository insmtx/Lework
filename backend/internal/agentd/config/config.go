// Package config loads and validates the lework-agent daemon configuration
// from agent.yaml. Defaults are filled in by Load so that a config file only
// needs to carry deployment-specific values.
package config

import (
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Defaults applied by Load when a field is left empty.
const (
	defaultOpenCodeBinary = "opencode"
	defaultOpenCodePort   = 4096
	defaultServiceMode    = "shared"
	defaultCodexBinary    = "codex"
	defaultCodexPort      = 4097
	defaultDshBinary      = "dsh"
	defaultDshPort        = 4098
	defaultPiBinary       = "pi"
)

// Config is the agent daemon configuration read from agent.yaml.
type Config struct {
	// ControlPlaneURL is the WebSocket endpoint of the control plane.
	ControlPlaneURL string `yaml:"control_plane_url"`
	// EnrollmentToken authenticates the node on first registration.
	EnrollmentToken string `yaml:"enrollment_token"`
	// NodeName is the human-readable label of this node, shown in the browser.
	// It is not the node's identity: the control plane assigns the ID and the
	// credential names the node on reconnect.
	NodeName string `yaml:"node_name"`
	// TLSFingerprint pins the control-plane certificate when the URL is wss.
	TLSFingerprint string `yaml:"tls_fingerprint"`
	// CredentialFile is the 0600 file holding the node credential issued by the
	// control plane. Blank means the process entry point derives it: a standalone
	// `lework agent` uses the agent.yaml directory, while the combined (bare
	// `lework`) process has no agent.yaml and uses the platform config directory
	// (Lework/node.credential). This package has no config path to derive it from.
	// The file may not exist yet: it appears only after the node is paired or
	// claimed.
	CredentialFile string `yaml:"credential_file"`
	// WorkspaceRoots lists the absolute directories the agent may serve.
	// session.create rejects an empty or out-of-root directory when it is set.
	WorkspaceRoots []string `yaml:"workspace_roots"`
	// WorkspaceUnrestricted disables the workspace_roots boundary so any
	// absolute directory can be used. WorkspaceRoots may still be set to give
	// the browser a default directory.
	WorkspaceUnrestricted bool `yaml:"workspace_unrestricted"`
	// OpenCode configures the local opencode process.
	OpenCode OpenCodeConfig `yaml:"opencode"`
	// Codex configures the optional local codex app-server.
	Codex CodexConfig `yaml:"codex"`
	// Dsh configures the optional local dsh engine.
	Dsh DshConfig `yaml:"dsh"`
	// Pi configures the optional local PI coding agent.
	Pi PiConfig `yaml:"pi"`
	// WorktreeRoot is where git worktrees are created.
	WorktreeRoot string `yaml:"worktree_root"`
	// RepoCacheRoot is where cloned repositories are cached.
	RepoCacheRoot string `yaml:"repo_cache_root"`
}

// OpenCodeConfig controls how the agent launches and reaches opencode.
type OpenCodeConfig struct {
	// Binary is the opencode executable name or absolute path.
	Binary string `yaml:"binary"`
	// Port is the local HTTP port opencode listens on.
	Port int `yaml:"port"`
	// ServiceMode is "shared" (one process for all projects) or
	// "per-project" (one process per project).
	ServiceMode string `yaml:"service_mode"`
	// Env holds extra environment variables for the opencode process.
	Env map[string]string `yaml:"env"`
}

// CodexConfig controls the optional local codex app-server.
type CodexConfig struct {
	// Enabled forces the engine on/off. Nil defers to binary discovery.
	Enabled *bool `yaml:"enabled"`
	// Binary is the codex executable name or absolute path.
	Binary string `yaml:"binary"`
	// Port is the local app-server port.
	Port int `yaml:"port"`
	// Env holds extra environment variables for the codex process.
	Env map[string]string `yaml:"env"`
}

// PiConfig controls the optional local PI coding agent.
type PiConfig struct {
	// Enabled forces the engine on/off. Nil defers to binary discovery.
	Enabled *bool `yaml:"enabled"`
	// Binary is the pi executable name or absolute path.
	Binary string `yaml:"binary"`
	// SessionDir is PI's session directory; defaults to
	// $PI_CODING_AGENT_DIR/sessions or ~/.pi/agent/sessions.
	SessionDir string `yaml:"session_dir"`
	// Env holds extra environment variables for pi processes.
	Env map[string]string `yaml:"env"`
}

// DshConfig controls the optional local dsh engine.
type DshConfig struct {
	// Enabled forces the engine on/off. Nil defers to binary discovery.
	Enabled *bool `yaml:"enabled"`
	// Binary is the dsh executable name or absolute path.
	Binary string `yaml:"binary"`
	// Port is the local dsh port.
	Port int `yaml:"port"`
	// Home overrides the dsh state directory.
	Home string `yaml:"home"`
	// SeedFrom is an optional directory copied into Home on first start.
	SeedFrom string `yaml:"seed_from"`
}

// Load reads agent.yaml from path, applies defaults, and returns the config.
// It does not call Validate: callers decide when a config is complete enough
// to be checked, which keeps partially-specified test configs usable.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read agent config %s: %w", path, err)
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse agent config %s: %w", path, err)
	}
	cfg.applyDefaults()
	return &cfg, nil
}

// Default returns a Config with the documented defaults applied, the same
// values Load fills for a config file. The combined-process startup uses it
// when no agent.yaml exists, so OpenCode defaults stay in this package.
func Default() Config {
	var cfg Config
	cfg.applyDefaults()
	return cfg
}

// ApplyDefaults fills empty fields with the documented defaults.
//
// Load already applies them for agent.yaml; the unified config loader decodes the
// agent section itself, so it calls this instead of duplicating the defaults.
func (c *Config) ApplyDefaults() {
	c.applyDefaults()
}

// applyDefaults fills empty fields with the documented defaults. Home-relative
// defaults are skipped when the home directory cannot be determined; Validate
// still accepts an explicit path in that case.
func (c *Config) applyDefaults() {
	if c.OpenCode.Binary == "" {
		c.OpenCode.Binary = defaultOpenCodeBinary
	}
	if c.OpenCode.Port == 0 {
		c.OpenCode.Port = defaultOpenCodePort
	}
	if c.OpenCode.ServiceMode == "" {
		c.OpenCode.ServiceMode = defaultServiceMode
	}
	if c.Codex.Binary == "" {
		c.Codex.Binary = defaultCodexBinary
	}
	if c.Codex.Port == 0 {
		c.Codex.Port = defaultCodexPort
	}
	if c.Dsh.Binary == "" {
		c.Dsh.Binary = defaultDshBinary
	}
	if c.Dsh.Port == 0 {
		c.Dsh.Port = defaultDshPort
	}
	if c.Pi.Binary == "" {
		c.Pi.Binary = defaultPiBinary
	}
	home, err := os.UserHomeDir()
	if err == nil {
		c.Dsh.Home = expandHomePath(c.Dsh.Home, home)
		if c.Dsh.SeedFrom == "" {
			c.Dsh.SeedFrom = filepath.Join(home, ".dsh")
		} else {
			c.Dsh.SeedFrom = expandHomePath(c.Dsh.SeedFrom, home)
		}
	}
	// 相对 home 会在运行时按 cwd 解析，这里转绝对避免状态目录漂移；
	// 即使拿不到 home 也要转，否则配置里的相对路径仍会漂。
	if c.Dsh.Home != "" && !filepath.IsAbs(c.Dsh.Home) {
		if abs, absErr := filepath.Abs(c.Dsh.Home); absErr == nil {
			c.Dsh.Home = abs
		}
	}
	if c.Pi.SessionDir == "" {
		if dir := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR")); dir != "" {
			c.Pi.SessionDir = filepath.Join(dir, "sessions")
		} else if err == nil {
			c.Pi.SessionDir = filepath.Join(home, ".pi", "agent", "sessions")
		}
	}
	if c.Pi.SessionDir != "" && !filepath.IsAbs(c.Pi.SessionDir) {
		if abs, absErr := filepath.Abs(c.Pi.SessionDir); absErr == nil {
			c.Pi.SessionDir = abs
		}
	}
	if err != nil {
		return
	}
	if c.WorktreeRoot == "" {
		c.WorktreeRoot = filepath.Join(home, ".lework", "worktrees")
	}
	if c.RepoCacheRoot == "" {
		c.RepoCacheRoot = filepath.Join(home, ".lework", "cache", "repos")
	}
}

// Validate reports whether the configuration can be used to run the agent.
// Errors name the offending field so operators can fix agent.yaml directly.
func (c *Config) Validate() error {
	if c.ControlPlaneURL == "" {
		return fmt.Errorf("config: control_plane_url is required")
	}
	u, err := url.Parse(c.ControlPlaneURL)
	if err != nil {
		return fmt.Errorf("config: control_plane_url is invalid: %w", err)
	}
	if u.Scheme != "ws" && u.Scheme != "wss" {
		return fmt.Errorf("config: control_plane_url scheme must be ws or wss, got %q", u.Scheme)
	}
	if u.Host == "" {
		return fmt.Errorf("config: control_plane_url must include a host")
	}
	if strings.TrimSpace(c.NodeName) == "" {
		return fmt.Errorf("config: node_name is required")
	}
	if len(c.WorkspaceRoots) == 0 && !c.WorkspaceUnrestricted {
		return fmt.Errorf("config: workspace_roots must list at least one directory")
	}
	for _, root := range c.WorkspaceRoots {
		if !filepath.IsAbs(root) {
			return fmt.Errorf("config: workspace root %q must be absolute", root)
		}
	}
	// 只校验形状不校验存在性：凭证文件在配对成功后才出现，要求它已存在会让
	// 首次加入永远启动不了。
	if c.CredentialFile != "" && !filepath.IsAbs(c.CredentialFile) {
		return fmt.Errorf("config: credential_file must be an absolute path, got %q", c.CredentialFile)
	}
	switch c.OpenCode.ServiceMode {
	case "shared", "per-project":
	default:
		return fmt.Errorf("config: opencode.service_mode must be shared or per-project, got %q", c.OpenCode.ServiceMode)
	}
	if c.OpenCode.Port < 1 || c.OpenCode.Port > 65535 {
		return fmt.Errorf("config: opencode.port %d must be between 1 and 65535", c.OpenCode.Port)
	}
	if c.Codex.Port < 1 || c.Codex.Port > 65535 {
		return fmt.Errorf("config: codex.port %d must be between 1 and 65535", c.Codex.Port)
	}
	if c.Dsh.Port < 1 || c.Dsh.Port > 65535 {
		return fmt.Errorf("config: dsh.port %d must be between 1 and 65535", c.Dsh.Port)
	}
	return nil
}

// CodexEnabled reports whether the codex engine should be wired. An explicit
// enabled value wins; otherwise the binary must be discoverable on PATH so a
// missing codex never stops the agent from starting.
func (c *Config) CodexEnabled() bool {
	if c.Codex.Enabled != nil {
		return *c.Codex.Enabled
	}
	binary := c.Codex.Binary
	if binary == "" {
		binary = defaultCodexBinary
	}
	_, err := exec.LookPath(binary)
	return err == nil
}

// DshEnabled reports whether the dsh engine should be wired. An explicit enabled
// value wins; otherwise the binary must be discoverable on PATH so a missing dsh
// never stops the agent from starting.
func (c *Config) DshEnabled() bool {
	if c.Dsh.Enabled != nil {
		return *c.Dsh.Enabled
	}
	binary := c.Dsh.Binary
	if binary == "" {
		binary = defaultDshBinary
	}
	_, err := exec.LookPath(binary)
	return err == nil
}

// PiEnabled reports whether the PI engine should be wired. An explicit enabled
// value wins; otherwise the binary must be discoverable on PATH so a missing pi
// never stops the agent from starting.
func (c *Config) PiEnabled() bool {
	if c.Pi.Enabled != nil {
		return *c.Pi.Enabled
	}
	binary := c.Pi.Binary
	if binary == "" {
		binary = defaultPiBinary
	}
	_, err := exec.LookPath(binary)
	return err == nil
}

// expandHomePath 展开开头的 ~；空路径与相对路径原样返回，由运行时解析。
func expandHomePath(path, home string) string {
	if path == "~" {
		return home
	}
	if strings.HasPrefix(path, "~/") {
		return filepath.Join(home, path[2:])
	}
	return path
}
