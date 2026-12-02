package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	agentdconfig "github.com/insmtx/lework/backend/internal/agentd/config"
)

// dshVersionScript 写一个可执行的假 dsh，只回应 `--version`。测试不依赖开发机
// 上的真实 dsh，也不起任何进程。
func dshVersionScript(t *testing.T, output string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "dsh")
	script := "#!/bin/sh\necho '" + output + "'\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write dsh version script: %v", err)
	}
	return path
}

func TestBuildDshRuntimeAutoCompatibleBuildsSupervisor(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	cfg := agentdconfig.Default()
	cfg.Dsh.Enabled = nil
	cfg.Dsh.Port = 0
	cfg.Dsh.Home = ""
	binary := dshVersionScript(t, "dsh 0.2.0")

	rt, err := buildDshRuntime(context.Background(), &cfg, func(string) (string, error) {
		return binary, nil
	})
	if err != nil {
		t.Fatalf("buildDshRuntime() error = %v, want nil", err)
	}
	if rt == nil || rt.supervisor == nil {
		t.Fatalf("rt = %+v, want a supervisor", rt)
	}
	if rt.url != "http://127.0.0.1:4098" {
		t.Fatalf("url = %q, want http://127.0.0.1:4098", rt.url)
	}
}

func TestBuildDshRuntimeAutoProbeErrorIsNil(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	cfg := agentdconfig.Default()
	cfg.Dsh.Enabled = nil
	path := filepath.Join(t.TempDir(), "dsh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatalf("write failing dsh script: %v", err)
	}

	rt, err := buildDshRuntime(context.Background(), &cfg, func(string) (string, error) {
		return path, nil
	})
	if err != nil || rt != nil {
		t.Fatalf("rt = %+v, err = %v", rt, err)
	}
}

func TestBuildDshRuntimeDisabledByExplicitFalse(t *testing.T) {
	cfg := agentdconfig.Default()
	cfg.Dsh.Enabled = boolPtr(false)

	rt, err := buildDshRuntime(context.Background(), &cfg, func(string) (string, error) {
		t.Fatal("lookPath must not be called when dsh is explicitly disabled")
		return "", nil
	})
	if err != nil || rt != nil {
		t.Fatalf("rt = %+v, err = %v", rt, err)
	}
}

func TestBuildDshRuntimeMissingBinaryWithEnabledErrors(t *testing.T) {
	cfg := agentdconfig.Default()
	cfg.Dsh.Enabled = boolPtr(true)

	_, err := buildDshRuntime(context.Background(), &cfg, func(string) (string, error) {
		return "", errors.New("missing")
	})
	if err == nil {
		t.Fatal("explicit enabled + missing binary must error")
	}
}

func TestBuildDshRuntimeAutoMissingBinaryIsNil(t *testing.T) {
	cfg := agentdconfig.Default()
	cfg.Dsh.Enabled = nil

	rt, err := buildDshRuntime(context.Background(), &cfg, func(string) (string, error) {
		return "", errors.New("missing")
	})
	if err != nil || rt != nil {
		t.Fatalf("rt = %+v, err = %v", rt, err)
	}
}

func TestBuildDshRuntimeIncompatibleVersionIsDisabledAuto(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	cfg := agentdconfig.Default()
	cfg.Dsh.Enabled = nil
	binary := dshVersionScript(t, "dsh 0.1.0")

	rt, err := buildDshRuntime(context.Background(), &cfg, func(string) (string, error) {
		return binary, nil
	})
	if err != nil || rt != nil {
		t.Fatalf("rt = %+v, err = %v", rt, err)
	}
}

func TestBuildDshRuntimeExplicitIncompatibleVersionErrors(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	cfg := agentdconfig.Default()
	cfg.Dsh.Enabled = boolPtr(true)
	binary := dshVersionScript(t, "dsh 0.1.0")

	if _, err := buildDshRuntime(context.Background(), &cfg, func(string) (string, error) {
		return binary, nil
	}); err == nil {
		t.Fatal("explicit enabled + incompatible version must error")
	}
}

func TestBuildDshRuntimeCompatibleVersionBuildsSupervisor(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	cfg := agentdconfig.Default()
	cfg.Dsh.Enabled = boolPtr(true)
	cfg.Dsh.Port = 4123
	cfg.Dsh.Home = t.TempDir()
	binary := dshVersionScript(t, "dsh 0.2.0")

	rt, err := buildDshRuntime(context.Background(), &cfg, func(string) (string, error) {
		return binary, nil
	})
	if err != nil {
		t.Fatalf("buildDshRuntime() error = %v, want nil", err)
	}
	if rt == nil || rt.supervisor == nil {
		t.Fatalf("rt = %+v, want a supervisor", rt)
	}
	if rt.url != "http://127.0.0.1:4123" {
		t.Fatalf("url = %q, want http://127.0.0.1:4123", rt.url)
	}
}
