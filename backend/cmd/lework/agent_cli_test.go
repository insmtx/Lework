package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRootCommandHasAgent(t *testing.T) {
	cmd := newRootCommand()
	agentCmd, _, err := cmd.Find([]string{"agent"})
	if err != nil || agentCmd == nil || agentCmd.Name() != "agent" {
		t.Fatalf("agent command missing: %v", err)
	}
}

func TestAgentCommandIsRunnable(t *testing.T) {
	cmd := newAgentCommand()
	if cmd.Use != "agent" {
		t.Fatalf("agent command Use = %q, want agent", cmd.Use)
	}
	if cmd.RunE == nil {
		t.Fatal("agent command must start the daemon when invoked without a subcommand")
	}
}

func TestAgentCommandHasVersionSubcommand(t *testing.T) {
	cmd := newAgentCommand()
	versionCmd, _, err := cmd.Find([]string{"version"})
	if err != nil || versionCmd == nil || versionCmd.Name() != "version" {
		t.Fatalf("version command missing: %v", err)
	}
}

func TestAgentVersionCommandPrintsVersion(t *testing.T) {
	cmd := newAgentCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"version"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute version: %v", err)
	}
	if want := "lework agent " + version + "\n"; out.String() != want {
		t.Fatalf("version output = %q, want %q", out.String(), want)
	}
}

func TestAgentVersionFlagUsesUnifiedName(t *testing.T) {
	cmd := newAgentCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--version"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute --version: %v", err)
	}
	if want := "lework agent " + version + "\n"; out.String() != want {
		t.Fatalf("version flag output = %q, want %q", out.String(), want)
	}
}

func TestRootVersionFlagUsesUnifiedName(t *testing.T) {
	cmd := newRootCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--version"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute --version: %v", err)
	}
	if want := "lework " + version + "\n"; out.String() != want {
		t.Fatalf("version flag output = %q, want %q", out.String(), want)
	}
}

func TestAgentRejectsMissingExplicitConfig(t *testing.T) {
	cmd := newAgentCommand()
	cmd.SetArgs([]string{"--config", filepath.Join(t.TempDir(), "absent.yaml")})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "read config") {
		t.Fatalf("err = %v, want a read config error", err)
	}
}

func TestAgentRejectsInvalidConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.yaml")
	if err := os.WriteFile(path, []byte("control_plane_url: http://x\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cmd := newAgentCommand()
	cmd.SetArgs([]string{"--config", path})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "scheme") {
		t.Fatalf("err = %v, want a scheme validation error", err)
	}
}

func TestAgentConfigFlagDefaultsToPlatformPath(t *testing.T) {
	flag := newAgentCommand().Flags().Lookup("config")
	if flag == nil {
		t.Fatal("--config flag missing")
	}
	if flag.DefValue != resolveConfigPath() {
		t.Fatalf("--config default = %q, want %q", flag.DefValue, resolveConfigPath())
	}
}

func TestRootAgentConfigFlagIsAgentConfig(t *testing.T) {
	agentCmd, _, err := newRootCommand().Find([]string{"agent"})
	if err != nil || agentCmd == nil {
		t.Fatalf("find agent: %v", err)
	}
	flag := agentCmd.Flags().Lookup("config")
	if flag == nil {
		t.Fatal("agent --config flag missing")
	}
	if flag.Usage != "path to lework.yaml or agent.yaml; a missing default file falls back to built-in defaults" {
		t.Fatalf("agent --config usage = %q, want agent config, not legacy CLI config", flag.Usage)
	}
}
