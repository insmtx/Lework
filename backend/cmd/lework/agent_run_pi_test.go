package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/insmtx/lework/backend/internal/agentd/codex"
	agentdconfig "github.com/insmtx/lework/backend/internal/agentd/config"
	"github.com/insmtx/lework/backend/internal/agentd/engine"
	"github.com/insmtx/lework/backend/internal/agentd/opencode"
	"github.com/insmtx/lework/backend/internal/agentd/pi"
)

func writeFakePi(t *testing.T, version string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pi")
	script := "#!/bin/sh\necho '" + version + "'\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake pi: %v", err)
	}
	return path
}

func TestBuildPiRuntime(t *testing.T) {
	ctx := context.Background()

	t.Run("disabled returns nil", func(t *testing.T) {
		t.Setenv("XDG_STATE_HOME", t.TempDir())
		cfg := &agentdconfig.Config{Pi: agentdconfig.PiConfig{Enabled: boolPtr(false)}}

		got, err := buildPiRuntime(ctx, cfg, func(string) (string, error) {
			t.Fatal("lookPath must not be called when pi is disabled")
			return "", nil
		})
		if err != nil || got != nil {
			t.Fatalf("buildPiRuntime() = %#v, %v; want nil, nil", got, err)
		}
	})

	t.Run("auto missing binary returns nil", func(t *testing.T) {
		t.Setenv("XDG_STATE_HOME", t.TempDir())
		cfg := &agentdconfig.Config{Pi: agentdconfig.PiConfig{}}

		got, err := buildPiRuntime(ctx, cfg, func(string) (string, error) {
			return "", errors.New("not found")
		})
		if err != nil || got != nil {
			t.Fatalf("buildPiRuntime() = %#v, %v; want nil, nil", got, err)
		}
	})

	t.Run("explicit missing binary returns wrapped error", func(t *testing.T) {
		t.Setenv("XDG_STATE_HOME", t.TempDir())
		cfg := &agentdconfig.Config{Pi: agentdconfig.PiConfig{Enabled: boolPtr(true)}}
		lookErr := errors.New("pi not found")

		got, err := buildPiRuntime(ctx, cfg, func(string) (string, error) {
			return "", lookErr
		})
		if !errors.Is(err, lookErr) || got != nil {
			t.Fatalf("buildPiRuntime() = %#v, %v; want wrapped lookup error", got, err)
		}
	})

	t.Run("auto compatible builds backend and supervisor", func(t *testing.T) {
		state := t.TempDir()
		t.Setenv("XDG_STATE_HOME", state)
		binary := writeFakePi(t, "pi 1.2.3")
		cfg := &agentdconfig.Config{
			Pi: agentdconfig.PiConfig{SessionDir: t.TempDir()},
		}

		got, err := buildPiRuntime(ctx, cfg, func(string) (string, error) {
			return binary, nil
		})
		if err != nil {
			t.Fatalf("buildPiRuntime() error = %v", err)
		}
		if got == nil || got.backend == nil || got.supervisor == nil {
			t.Fatalf("buildPiRuntime() = %#v, want backend and supervisor", got)
		}
		if _, err := os.Stat(filepath.Join(state, "lework", "pi-approval-extension.ts")); err != nil {
			t.Fatalf("approval extension missing: %v", err)
		}
		if !got.supervisor.Status().Running {
			t.Fatal("supervisor status = stopped, want running")
		}
		got.backend.Close()
	})

	t.Run("auto incompatible version returns nil", func(t *testing.T) {
		t.Setenv("XDG_STATE_HOME", t.TempDir())
		binary := writeFakePi(t, "0.9.0")
		cfg := &agentdconfig.Config{Pi: agentdconfig.PiConfig{SessionDir: t.TempDir()}}

		got, err := buildPiRuntime(ctx, cfg, func(string) (string, error) {
			return binary, nil
		})
		if err != nil || got != nil {
			t.Fatalf("buildPiRuntime() = %#v, %v; want nil, nil", got, err)
		}
	})

	t.Run("explicit incompatible version errors", func(t *testing.T) {
		t.Setenv("XDG_STATE_HOME", t.TempDir())
		binary := writeFakePi(t, "0.9.0")
		cfg := &agentdconfig.Config{Pi: agentdconfig.PiConfig{
			Enabled:    boolPtr(true),
			SessionDir: t.TempDir(),
		}}

		got, err := buildPiRuntime(ctx, cfg, func(string) (string, error) {
			return binary, nil
		})
		if err == nil || got != nil {
			t.Fatalf("buildPiRuntime() = %#v, %v; want error for explicit incompatible pi", got, err)
		}
	})
}

func TestMergeEnginesOrderPiBeforeCodex(t *testing.T) {
	a := &agentRuntime{
		client:       opencode.New("http://127.0.0.1:1", nil),
		dshBackend:   nil,
		pi:           &piRuntime{backend: &pi.Backend{}},
		codexBackend: &codex.Backend{},
	}

	engines, _ := a.mergeEngines()
	want := []string{engine.OpenCode, engine.PI, engine.Codex}
	if len(engines) != len(want) {
		t.Fatalf("engines = %v, want %v", engines, want)
	}
	for i := range want {
		if engines[i] != want[i] {
			t.Fatalf("engines = %v, want %v", engines, want)
		}
	}
}
