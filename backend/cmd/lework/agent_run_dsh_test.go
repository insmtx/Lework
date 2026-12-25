package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/insmtx/lework/backend/internal/agentd/codex"
	agentdconfig "github.com/insmtx/lework/backend/internal/agentd/config"
	"github.com/insmtx/lework/backend/internal/agentd/dsh"
	"github.com/insmtx/lework/backend/internal/agentd/engine"
	"github.com/insmtx/lework/backend/internal/agentd/handler"
	"github.com/insmtx/lework/backend/internal/agentd/opencode"
	"github.com/insmtx/lework/backend/internal/agentd/servicefile"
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

func TestMergeEnginesOpenCodeOnly(t *testing.T) {
	a := &agentRuntime{client: opencode.New("http://127.0.0.1:1", nil)}

	engines, events := a.mergeEngines()
	if len(engines) != 1 || engines[0] != engine.OpenCode {
		t.Fatalf("engines = %v, want [opencode]", engines)
	}
	if _, ok := events.(*engine.TimingNormalizer); !ok {
		t.Fatalf("events = %T, want *engine.TimingNormalizer", events)
	}
}

func TestMergeEnginesIncludesDsh(t *testing.T) {
	a := &agentRuntime{
		client:     opencode.New("http://127.0.0.1:1", nil),
		dshBackend: &dsh.Backend{},
	}

	engines, events := a.mergeEngines()
	if len(engines) != 2 || engines[0] != engine.OpenCode || engines[1] != engine.DSH {
		t.Fatalf("engines = %v, want [opencode dsh]", engines)
	}
	if _, ok := events.(*engine.Merger); !ok {
		t.Fatalf("events = %T, want *engine.Merger", events)
	}
}

func TestMergeEnginesOrderDshBeforeCodex(t *testing.T) {
	a := &agentRuntime{
		client:       opencode.New("http://127.0.0.1:1", nil),
		dshBackend:   &dsh.Backend{},
		codexBackend: &codex.Backend{},
	}

	engines, _ := a.mergeEngines()
	want := []string{engine.OpenCode, engine.DSH, engine.Codex}
	if len(engines) != len(want) {
		t.Fatalf("engines = %v, want %v", engines, want)
	}
	for i := range want {
		if engines[i] != want[i] {
			t.Fatalf("engines = %v, want %v", engines, want)
		}
	}
}

func TestStartDshFailureLeavesOpenCode(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	client := opencode.New("http://127.0.0.1:1", nil)
	a := &agentRuntime{
		cfg:     &agentdconfig.Config{},
		client:  client,
		handler: handler.New(client, nil),
		dsh: &dshRuntime{supervisor: dsh.NewSupervisor(dsh.SupervisorConfig{
			Binary: filepath.Join(t.TempDir(), "missing-dsh"),
		})},
	}

	a.startDsh(context.Background())

	if a.dshBackend != nil {
		t.Fatal("dshBackend set after a failed start")
	}
	engines, events := a.mergeEngines()
	if len(engines) != 1 || engines[0] != engine.OpenCode {
		t.Fatalf("engines = %v, want [opencode]", engines)
	}
	if _, ok := events.(*engine.TimingNormalizer); !ok {
		t.Fatalf("events = %T, want *engine.TimingNormalizer", events)
	}
}

func TestStopDshIsIdempotent(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	// The published PID is the dsh child's, never the test process: cleanup must
	// not depend on it matching os.Getpid().
	if err := servicefile.WriteDsh(servicefile.DshInfo{
		URL:   "http://127.0.0.1:4098",
		Token: "t",
		Port:  4098,
		PID:   999999,
	}); err != nil {
		t.Fatalf("WriteDsh() error = %v", err)
	}

	a := &agentRuntime{
		cfg: &agentdconfig.Config{},
		dsh: &dshRuntime{supervisor: dsh.NewSupervisor(dsh.SupervisorConfig{
			Binary: filepath.Join(t.TempDir(), "missing-dsh"),
			Port:   4098,
			Home:   t.TempDir(),
		})},
	}

	a.stopDsh()
	if a.dshBackend != nil || a.dshClient != nil {
		t.Fatalf("backend/client not cleared: %v/%v", a.dshBackend, a.dshClient)
	}
	if _, err := servicefile.ReadDsh(); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("ReadDsh() after stopDsh error = %v, want fs.ErrNotExist", err)
	}
	a.stopDsh()
}

// TestUnpublishDshRemovesFile exercises the fallback path without a supervisor:
// supervisor.Stop normally deletes the file first, so only this call proves the
// cleanup no longer depends on the published PID matching the agent.
func TestUnpublishDshRemovesFile(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if err := servicefile.WriteDsh(servicefile.DshInfo{
		URL:   "http://127.0.0.1:4098",
		Token: "t",
		Port:  4098,
		PID:   999999,
	}); err != nil {
		t.Fatalf("WriteDsh() error = %v", err)
	}

	a := &agentRuntime{cfg: &agentdconfig.Config{}}
	a.unpublishDsh()

	if _, err := servicefile.ReadDsh(); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("ReadDsh() after unpublishDsh error = %v, want fs.ErrNotExist", err)
	}
}
