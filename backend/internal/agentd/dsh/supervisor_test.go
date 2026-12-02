package dsh

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/servicefile"
)

// writeFakeDsh 在临时目录写一个 0755 的假 dsh，测试绝不能真的拉起引擎。
func writeFakeDsh(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "dsh")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake dsh: %v", err)
	}
	return path
}

func TestSupervisorStartsAndPublishes(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	bin := writeFakeDsh(t, `#!/bin/sh
echo "dsh web: http://127.0.0.1:4098/?token=secret"
sleep 5
`)
	sup := NewSupervisor(SupervisorConfig{Binary: bin, Port: 4098, Home: t.TempDir()})
	t.Cleanup(func() { _ = sup.Stop(context.Background()) })

	status, err := sup.Ensure(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !status.Running || !strings.Contains(status.BaseURL, "token=secret") {
		t.Fatalf("status = %+v", status)
	}
	info, err := servicefile.ReadDsh()
	if err != nil || info.Token != "secret" {
		t.Fatalf("info = %+v, err = %v", info, err)
	}

	if err := sup.Stop(context.Background()); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if _, err := servicefile.ReadDsh(); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("service file must be removed, err = %v", err)
	}
}

func TestSupervisorEnsureIsIdempotent(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	marker := filepath.Join(t.TempDir(), "starts.log")
	bin := writeFakeDsh(t, `#!/bin/sh
echo started >> "`+marker+`"
echo "dsh web: http://127.0.0.1:4098/?token=secret"
sleep 5
`)
	sup := NewSupervisor(SupervisorConfig{Binary: bin, Port: 4098, Home: t.TempDir()})
	t.Cleanup(func() { _ = sup.Stop(context.Background()) })

	if _, err := sup.Ensure(context.Background()); err != nil {
		t.Fatal(err)
	}
	status, err := sup.Ensure(context.Background())
	if err != nil || !status.Running {
		t.Fatalf("second ensure: status = %+v, err = %v", status, err)
	}

	data, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	if starts := len(strings.Fields(string(data))); starts != 1 {
		t.Fatalf("fake dsh started %d times, want 1", starts)
	}
}

func TestSupervisorEarlyExitFails(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	bin := writeFakeDsh(t, `#!/bin/sh
echo "boom" >&2
exit 3
`)
	sup := NewSupervisor(SupervisorConfig{Binary: bin, Port: 4098, Home: t.TempDir()})

	if _, err := sup.Ensure(context.Background()); err == nil {
		t.Fatal("expected an error")
	}
	if sup.Status().Error == "" {
		t.Fatal("status must carry the error")
	}
	if _, err := servicefile.ReadDsh(); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("service file must not exist, err = %v", err)
	}
}

func TestSupervisorTimeoutFails(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	bin := writeFakeDsh(t, `#!/bin/sh
sleep 5
`)
	sup := NewSupervisor(SupervisorConfig{Binary: bin, Port: 4098, Home: t.TempDir()})
	sup.readinessTimeout = 100 * time.Millisecond

	started := time.Now()
	if _, err := sup.Ensure(context.Background()); err == nil {
		t.Fatal("expected an error")
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("Ensure waited %s, want the shortened timeout", elapsed)
	}
	if sup.Status().Error == "" {
		t.Fatal("status must carry the error")
	}
	if _, err := servicefile.ReadDsh(); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("service file must not exist, err = %v", err)
	}
}

func TestSupervisorStopIsIdempotent(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	sup := NewSupervisor(SupervisorConfig{Binary: "dsh", Port: 4098, Home: t.TempDir()})
	if err := sup.Stop(context.Background()); err != nil {
		t.Fatalf("stop without process: %v", err)
	}
	if err := sup.Stop(context.Background()); err != nil {
		t.Fatalf("second stop: %v", err)
	}
}
