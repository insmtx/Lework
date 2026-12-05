package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	agentdconfig "github.com/insmtx/lework/backend/internal/agentd/config"
)

func TestResolveAgentEndpointInjectsManagedConfig(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("OPENCODE_CONFIG", "")

	cfg := &agentdconfig.Config{OpenCode: agentdconfig.OpenCodeConfig{Port: 4599}}
	ep, err := resolveAgentEndpoint(context.Background(), cfg)
	if err != nil {
		t.Fatalf("resolveAgentEndpoint() error = %v", err)
	}
	if !ep.ManagedConfig {
		t.Fatal("overlay was not injected")
	}
	wantPath := filepath.Join(stateHome, "lework", "opencode-managed.json")
	if !containsEnv(ep.Env, "OPENCODE_CONFIG="+wantPath) {
		t.Fatalf("env = %v, want OPENCODE_CONFIG=%s", ep.Env, wantPath)
	}
	if _, err := os.Stat(wantPath); err != nil {
		t.Fatalf("overlay not created: %v", err)
	}
}

func TestResolveAgentEndpointRespectsUserConfig(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("OPENCODE_CONFIG", "/user/opencode.json")

	cfg := &agentdconfig.Config{OpenCode: agentdconfig.OpenCodeConfig{Port: 4599}}
	ep, err := resolveAgentEndpoint(context.Background(), cfg)
	if err != nil {
		t.Fatalf("resolveAgentEndpoint() error = %v", err)
	}
	if ep.ManagedConfig {
		t.Fatal("user OPENCODE_CONFIG was overridden")
	}
	wantPath := filepath.Join(stateHome, "lework", "opencode-managed.json")
	if containsEnv(ep.Env, "OPENCODE_CONFIG="+wantPath) {
		t.Fatalf("env = %v, want no lework overlay", ep.Env)
	}
}

func TestResolveAgentEndpointRespectsConfiguredEnv(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("OPENCODE_CONFIG", "")

	cfg := &agentdconfig.Config{OpenCode: agentdconfig.OpenCodeConfig{
		Port: 4599,
		Env:  map[string]string{"OPENCODE_CONFIG": "/from/yaml.json"},
	}}
	ep, err := resolveAgentEndpoint(context.Background(), cfg)
	if err != nil {
		t.Fatalf("resolveAgentEndpoint() error = %v", err)
	}
	if ep.ManagedConfig {
		t.Fatal("configured OPENCODE_CONFIG was overridden")
	}
	if !containsEnv(ep.Env, "OPENCODE_CONFIG=/from/yaml.json") {
		t.Fatalf("env = %v, want the configured file preserved", ep.Env)
	}
}
