package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agent.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadConfigDefaults(t *testing.T) {
	path := writeConfig(t, `
control_plane_url: ws://127.0.0.1:7443/api/agent/connect
node_name: dev
workspace_roots:
  - /tmp/work
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.OpenCode.Port != 4096 {
		t.Fatalf("port = %d, want 4096", cfg.OpenCode.Port)
	}
	if cfg.OpenCode.ServiceMode != "shared" {
		t.Fatalf("service_mode = %q, want shared", cfg.OpenCode.ServiceMode)
	}
	if cfg.NodeName != "dev" {
		t.Fatalf("node_name = %q, want dev", cfg.NodeName)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil for a complete config", err)
	}
}

func TestDefaultFillsDocumentedValues(t *testing.T) {
	cfg := Default()
	if cfg.OpenCode.Binary != "opencode" {
		t.Errorf("binary = %q", cfg.OpenCode.Binary)
	}
	if cfg.OpenCode.Port != 4096 {
		t.Errorf("port = %d", cfg.OpenCode.Port)
	}
	if cfg.OpenCode.ServiceMode != "shared" {
		t.Errorf("service_mode = %q", cfg.OpenCode.ServiceMode)
	}
	if !filepath.IsAbs(cfg.WorktreeRoot) || !filepath.IsAbs(cfg.RepoCacheRoot) {
		t.Errorf("worktree/cache roots must be absolute: %q %q", cfg.WorktreeRoot, cfg.RepoCacheRoot)
	}
}

func TestValidateAllowsUnrestrictedWorkspaceWithoutRoots(t *testing.T) {
	cfg := Config{
		ControlPlaneURL:       "ws://127.0.0.1:8787/api/agent/connect",
		NodeName:              "host",
		WorkspaceUnrestricted: true,
		OpenCode:              OpenCodeConfig{Port: 4096, ServiceMode: "shared"},
		Codex:                 CodexConfig{Port: 4097},
		Dsh:                   DshConfig{Port: 4098},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil for unrestricted workspace", err)
	}
}

func TestLoadParsesUnrestrictedWorkspace(t *testing.T) {
	path := writeConfig(t, `
control_plane_url: ws://127.0.0.1:7443/api/agent/connect
node_name: dev
workspace_unrestricted: true
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.WorkspaceUnrestricted {
		t.Fatal("workspace_unrestricted = false, want true")
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
}

func TestDefaultBecomesValidAfterConnectionFields(t *testing.T) {
	cfg := Default()
	cfg.ControlPlaneURL = "ws://127.0.0.1:8787/api/agent/connect"
	cfg.NodeName = "host"
	cfg.WorkspaceRoots = []string{"/tmp"}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
}

func TestConfigValidateRejectsBadInput(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
		want string
	}{
		{"missing url", Config{}, "control_plane_url"},
		{"bad scheme", Config{ControlPlaneURL: "http://x"}, "ws or wss"},
		{"missing node name", Config{ControlPlaneURL: "ws://x", WorkspaceRoots: []string{"/tmp/work"}, OpenCode: OpenCodeConfig{Port: 4096, ServiceMode: "shared"}}, "node_name"},
		{"no roots", Config{ControlPlaneURL: "ws://x", NodeName: "dev", OpenCode: OpenCodeConfig{Port: 4096}}, "workspace_roots"},
		{"relative root", Config{ControlPlaneURL: "ws://x", NodeName: "dev", WorkspaceRoots: []string{"rel"}, OpenCode: OpenCodeConfig{Port: 4096}}, "absolute"},
		{"relative credential file", validConfigWithCredentialFile("relative/node.credential"), "credential_file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.Validate()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want substring %q", err, tt.want)
			}
		})
	}
}

// validConfigWithCredentialFile 返回除 credential_file 外全部合法的配置。
func validConfigWithCredentialFile(path string) Config {
	return Config{
		ControlPlaneURL: "ws://x",
		NodeName:        "dev",
		WorkspaceRoots:  []string{"/tmp/work"},
		CredentialFile:  path,
		OpenCode:        OpenCodeConfig{Port: 4096, ServiceMode: "shared"},
		Codex:           CodexConfig{Port: 4097},
		Dsh:             DshConfig{Port: 4098},
	}
}

// TestValidateAcceptsCredentialFilePath 不要求凭证文件已存在：它只在配对成功后
// 才出现，启动时校验存在性会让首次加入永远失败。
func TestValidateAcceptsCredentialFilePath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "does", "not", "exist", "node.credential")
	cfg := validConfigWithCredentialFile(path)
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil for an absolute path that is not created yet", err)
	}
}

func TestValidateAcceptsBlankCredentialFile(t *testing.T) {
	cfg := validConfigWithCredentialFile("")
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil when credential_file is blank", err)
	}
}

func TestCodexDefaultsBinaryAndPort(t *testing.T) {
	cfg := Default()
	if cfg.Codex.Binary != "codex" {
		t.Errorf("binary = %q, want codex", cfg.Codex.Binary)
	}
	if cfg.Codex.Port != 4097 {
		t.Errorf("port = %d, want 4097", cfg.Codex.Port)
	}
	if cfg.Codex.Enabled != nil {
		t.Errorf("enabled = %v, want nil (defer to PATH)", *cfg.Codex.Enabled)
	}
}

func TestCodexEnabledExplicitTrue(t *testing.T) {
	path := writeConfig(t, `
control_plane_url: ws://127.0.0.1:7443/api/agent/connect
node_name: dev
workspace_roots:
  - /tmp/work
codex:
  enabled: true
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Codex.Enabled == nil || !*cfg.Codex.Enabled {
		t.Fatalf("enabled = %v, want true", cfg.Codex.Enabled)
	}
	// enabled: true 必须强制开启，即便二进制不存在。
	cfg.Codex.Binary = filepath.Join(t.TempDir(), "codex-absent")
	if !cfg.CodexEnabled() {
		t.Fatal("CodexEnabled() = false, want true when enabled: true forces it on")
	}
}

func TestCodexEnabledExplicitFalse(t *testing.T) {
	path := writeConfig(t, `
control_plane_url: ws://127.0.0.1:7443/api/agent/connect
node_name: dev
workspace_roots:
  - /tmp/work
codex:
  enabled: false
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Codex.Enabled == nil || *cfg.Codex.Enabled {
		t.Fatalf("enabled = %v, want false", cfg.Codex.Enabled)
	}
	if cfg.CodexEnabled() {
		t.Fatal("CodexEnabled() = true, want false when enabled: false forces it off")
	}
}

func TestCodexEnabledDefersToPath(t *testing.T) {
	dir := t.TempDir()
	present := filepath.Join(dir, "codex-present")
	if err := os.WriteFile(present, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	absent := filepath.Join(dir, "codex-absent")

	t.Run("explicit binary present", func(t *testing.T) {
		cfg := Config{Codex: CodexConfig{Binary: present}}
		if !cfg.CodexEnabled() {
			t.Fatalf("CodexEnabled() = false, want true for %s", present)
		}
	})
	t.Run("explicit binary missing", func(t *testing.T) {
		cfg := Config{Codex: CodexConfig{Binary: absent}}
		if cfg.CodexEnabled() {
			t.Fatalf("CodexEnabled() = true, want false for %s", absent)
		}
	})
}

func TestCodexEnabledDefaultsToPathLookup(t *testing.T) {
	binDir := t.TempDir()
	codex := filepath.Join(binDir, "codex")
	if err := os.WriteFile(codex, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	if !(&Config{}).CodexEnabled() {
		t.Fatal("CodexEnabled() = false, want true when the default codex is on PATH")
	}

	t.Setenv("PATH", t.TempDir())
	if (&Config{}).CodexEnabled() {
		t.Fatal("CodexEnabled() = true, want false when the default codex is not on PATH")
	}
}

func TestDshConfigDefaults(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfg := Default()
	if cfg.Dsh.Binary != "dsh" || cfg.Dsh.Port != 4098 {
		t.Fatalf("dsh defaults = %+v", cfg.Dsh)
	}
	if cfg.Dsh.SeedFrom != filepath.Join(home, ".dsh") {
		t.Fatalf("seed_from = %q, want ~/.dsh expanded", cfg.Dsh.SeedFrom)
	}
	if cfg.Dsh.Enabled != nil {
		t.Fatalf("dsh enabled must default to nil (binary discovery)")
	}
}

func TestDshConfigExpandsHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfg := Default()
	cfg.Dsh.Home = "~/dsh-home"
	cfg.ApplyDefaults()
	if !filepath.IsAbs(cfg.Dsh.Home) || strings.Contains(cfg.Dsh.Home, "~") {
		t.Fatalf("home = %q", cfg.Dsh.Home)
	}
}

// TestDshConfigMakesRelativeHomeAbsolute 相对 home 若不转绝对，会在运行时
// 按 agent 的 cwd 解析，把状态目录指向不可预料的位置。
func TestDshConfigMakesRelativeHomeAbsolute(t *testing.T) {
	cfg := Default()
	cfg.Dsh.Home = "dsh-home"
	cfg.ApplyDefaults()
	if !filepath.IsAbs(cfg.Dsh.Home) {
		t.Fatalf("home = %q, want absolute", cfg.Dsh.Home)
	}
	if filepath.Base(cfg.Dsh.Home) != "dsh-home" {
		t.Fatalf("home = %q, want to keep the dsh-home tail", cfg.Dsh.Home)
	}

	// 拿不到 home 目录时 applyDefaults 会提前返回，相对路径仍须转绝对。
	t.Setenv("HOME", "")
	cfg = Default()
	cfg.Dsh.Home = "dsh-home"
	cfg.ApplyDefaults()
	if !filepath.IsAbs(cfg.Dsh.Home) {
		t.Fatalf("home = %q, want absolute when HOME is unset", cfg.Dsh.Home)
	}
}

func TestDshEnabledFollowsConfigAndDiscovery(t *testing.T) {
	off := false
	cfg := Default()
	cfg.Dsh.Enabled = &off
	if cfg.DshEnabled() {
		t.Fatal("explicit false must disable dsh")
	}
}

// TestDshEnabledDefersToBinary 确认未显式配置时按二进制是否存在决定，
// 用例用临时文件代替真实 dsh，不依赖宿主机安装。
func TestDshEnabledDefersToBinary(t *testing.T) {
	dir := t.TempDir()
	present := filepath.Join(dir, "dsh-present")
	if err := os.WriteFile(present, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	absent := filepath.Join(dir, "dsh-absent")

	if cfg := (Config{Dsh: DshConfig{Binary: present}}); !cfg.DshEnabled() {
		t.Fatalf("DshEnabled() = false, want true for %s", present)
	}
	if cfg := (Config{Dsh: DshConfig{Binary: absent}}); cfg.DshEnabled() {
		t.Fatalf("DshEnabled() = true, want false for %s", absent)
	}
}

func TestValidateRejectsBadDshPort(t *testing.T) {
	for _, port := range []int{-1, 0, 70000} {
		cfg := validConfigWithCredentialFile("")
		cfg.Dsh.Port = port
		err := cfg.Validate()
		if err == nil || !strings.Contains(err.Error(), "dsh.port") {
			t.Fatalf("port %d: err = %v, want dsh.port error", port, err)
		}
	}
}

func TestValidateRejectsBadCodexPort(t *testing.T) {
	for _, port := range []int{-1, 0, 65536} {
		cfg := validConfigWithCredentialFile("")
		cfg.Codex.Port = port
		err := cfg.Validate()
		if err == nil || !strings.Contains(err.Error(), "codex.port") {
			t.Fatalf("port %d: err = %v, want codex.port error", port, err)
		}
	}
}

func TestPiConfigDefaults(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PI_CODING_AGENT_DIR", "")
	cfg := Default()
	if cfg.Pi.Binary != "pi" {
		t.Fatalf("pi binary = %q, want pi", cfg.Pi.Binary)
	}
	if cfg.Pi.SessionDir != filepath.Join(home, ".pi", "agent", "sessions") {
		t.Fatalf("pi session_dir = %q, want ~/.pi/agent/sessions expanded", cfg.Pi.SessionDir)
	}
	if cfg.Pi.Enabled != nil {
		t.Fatalf("pi enabled must default to nil (binary discovery)")
	}

	t.Setenv("PI_CODING_AGENT_DIR", "/custom/pi-agent")
	if got := Default().Pi.SessionDir; got != filepath.Join("/custom/pi-agent", "sessions") {
		t.Fatalf("pi session_dir = %q, want PI_CODING_AGENT_DIR/sessions", got)
	}
}

func TestPiEnabledFollowsConfigAndDiscovery(t *testing.T) {
	off := false
	cfg := Default()
	cfg.Pi.Enabled = &off
	if cfg.PiEnabled() {
		t.Fatal("explicit false must disable pi")
	}

	dir := t.TempDir()
	present := filepath.Join(dir, "pi-present")
	if err := os.WriteFile(present, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	absent := filepath.Join(dir, "pi-absent")
	if cfg := (Config{Pi: PiConfig{Binary: present}}); !cfg.PiEnabled() {
		t.Fatalf("PiEnabled() = false, want true for %s", present)
	}
	if cfg := (Config{Pi: PiConfig{Binary: absent}}); cfg.PiEnabled() {
		t.Fatalf("PiEnabled() = true, want false for %s", absent)
	}
}
