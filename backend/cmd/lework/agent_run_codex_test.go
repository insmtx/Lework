package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	agentdconfig "github.com/insmtx/lework/backend/internal/agentd/config"
	"github.com/insmtx/lework/backend/internal/agentd/servicefile"
)

func boolPtr(v bool) *bool { return &v }

func TestBuildCodexRuntime(t *testing.T) {
	ctx := context.Background()

	t.Run("disabled returns nil", func(t *testing.T) {
		t.Setenv("XDG_STATE_HOME", t.TempDir())
		cfg := &agentdconfig.Config{Codex: agentdconfig.CodexConfig{Enabled: boolPtr(false)}}

		got, err := buildCodexRuntime(ctx, cfg, func(string) (string, error) {
			t.Fatal("lookPath must not be called when codex is disabled")
			return "", nil
		})
		if err != nil {
			t.Fatalf("buildCodexRuntime() error = %v, want nil", err)
		}
		if got != nil {
			t.Fatalf("buildCodexRuntime() = %#v, want nil", got)
		}
	})

	t.Run("lookpath failure returns error", func(t *testing.T) {
		t.Setenv("XDG_STATE_HOME", t.TempDir())
		cfg := &agentdconfig.Config{Codex: agentdconfig.CodexConfig{Enabled: boolPtr(true)}}
		lookErr := errors.New("codex not found")

		got, err := buildCodexRuntime(ctx, cfg, func(string) (string, error) {
			return "", lookErr
		})
		if err == nil {
			t.Fatal("buildCodexRuntime() error = nil, want a lookup failure")
		}
		if !errors.Is(err, lookErr) {
			t.Fatalf("buildCodexRuntime() error = %v, want wrapped %v", err, lookErr)
		}
		if got != nil {
			t.Fatalf("buildCodexRuntime() = %#v, want nil on error", got)
		}
	})

	t.Run("enabled builds supervisor and token", func(t *testing.T) {
		t.Setenv("XDG_STATE_HOME", t.TempDir())
		cfg := &agentdconfig.Config{Codex: agentdconfig.CodexConfig{Enabled: boolPtr(true)}}
		lookPath := func(string) (string, error) { return "/usr/bin/codex", nil }

		got, err := buildCodexRuntime(ctx, cfg, lookPath)
		if err != nil {
			t.Fatalf("buildCodexRuntime() error = %v, want nil", err)
		}
		if got == nil || got.supervisor == nil {
			t.Fatalf("buildCodexRuntime() = %#v, want a supervisor", got)
		}
		if got.url != "ws://127.0.0.1:4097" {
			t.Fatalf("url = %q, want ws://127.0.0.1:4097", got.url)
		}
		if got.token == "" {
			t.Fatal("token is empty, want a generated token")
		}

		tokenPath, err := servicefile.CodexTokenPath()
		if err != nil {
			t.Fatalf("CodexTokenPath() error = %v", err)
		}
		data, err := os.ReadFile(tokenPath)
		if err != nil {
			t.Fatalf("read token file: %v", err)
		}
		if strings.TrimSpace(string(data)) != got.token {
			t.Fatalf("persisted token = %q, want %q", strings.TrimSpace(string(data)), got.token)
		}
		info, err := os.Stat(tokenPath)
		if err != nil {
			t.Fatalf("stat token file: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("token file mode = %o, want 600", perm)
		}

		again, err := buildCodexRuntime(ctx, cfg, lookPath)
		if err != nil {
			t.Fatalf("second buildCodexRuntime() error = %v, want nil", err)
		}
		if again.token != got.token {
			t.Fatalf("second token = %q, want the persisted %q", again.token, got.token)
		}
	})

	t.Run("custom port", func(t *testing.T) {
		t.Setenv("XDG_STATE_HOME", t.TempDir())
		cfg := &agentdconfig.Config{Codex: agentdconfig.CodexConfig{
			Enabled: boolPtr(true),
			Port:    5099,
		}}

		got, err := buildCodexRuntime(ctx, cfg, func(string) (string, error) {
			return "/usr/bin/codex", nil
		})
		if err != nil {
			t.Fatalf("buildCodexRuntime() error = %v, want nil", err)
		}
		if got.url != "ws://127.0.0.1:5099" {
			t.Fatalf("url = %q, want ws://127.0.0.1:5099", got.url)
		}
	})

	t.Run("nil enabled auto-detects via lookpath", func(t *testing.T) {
		t.Setenv("XDG_STATE_HOME", t.TempDir())
		cfg := &agentdconfig.Config{Codex: agentdconfig.CodexConfig{}}
		var looked string

		got, err := buildCodexRuntime(ctx, cfg, func(name string) (string, error) {
			looked = name
			return "/usr/bin/codex", nil
		})
		if err != nil {
			t.Fatalf("buildCodexRuntime() error = %v, want nil", err)
		}
		if looked != "codex" {
			t.Fatalf("lookPath called with %q, want codex", looked)
		}
		if got == nil || got.supervisor == nil {
			t.Fatalf("buildCodexRuntime() = %#v, want a supervisor", got)
		}
	})

	t.Run("nil enabled absent binary returns nil", func(t *testing.T) {
		t.Setenv("XDG_STATE_HOME", t.TempDir())
		cfg := &agentdconfig.Config{Codex: agentdconfig.CodexConfig{}}

		got, err := buildCodexRuntime(ctx, cfg, func(string) (string, error) {
			return "", errors.New("not found")
		})
		if err != nil {
			t.Fatalf("buildCodexRuntime() error = %v, want nil for auto-detection", err)
		}
		if got != nil {
			t.Fatalf("buildCodexRuntime() = %#v, want nil when codex is absent", got)
		}
	})
}
