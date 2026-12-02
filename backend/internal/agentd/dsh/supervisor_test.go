//go:build !windows

package dsh

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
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

// countStarts 统计假 dsh 追加的启动次数。
func countStarts(t *testing.T, marker string) int {
	t.Helper()
	data, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	return len(strings.Fields(string(data)))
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
	if starts := countStarts(t, marker); starts != 1 {
		t.Fatalf("fake dsh started %d times, want 1", starts)
	}
}

func TestSupervisorSpawnArgsAndHome(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	argsFile := filepath.Join(t.TempDir(), "args.log")
	bin := writeFakeDsh(t, `#!/bin/sh
{
  echo "$@"
  echo "DSH_HOME=$DSH_HOME"
} > "`+argsFile+`"
echo "dsh web: http://127.0.0.1:4098/?token=secret"
sleep 5
`)
	home := t.TempDir()
	sup := NewSupervisor(SupervisorConfig{Binary: bin, Port: 4011, Home: home})
	t.Cleanup(func() { _ = sup.Stop(context.Background()) })

	if _, err := sup.Ensure(context.Background()); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	if !strings.Contains(got, "web --no-open --host 127.0.0.1 --port 4011") {
		t.Fatalf("argv = %q", got)
	}
	if !strings.Contains(got, "DSH_HOME="+home) {
		t.Fatalf("child env missing DSH_HOME: %q", got)
	}
}

// TestSupervisorRepairsDeadProcess 覆盖就绪后进程退出：下一次 Ensure 必须清掉
// 陈旧状态并用新 PID 发布新的 service file。
func TestSupervisorRepairsDeadProcess(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	stateDir := t.TempDir()
	t.Setenv("DSH_TEST_STATE", stateDir)
	bin := writeFakeDsh(t, `#!/bin/sh
if [ -f "$DSH_TEST_STATE/first" ]; then
  echo "dsh web: http://127.0.0.1:4098/?token=secret"
  sleep 5
else
  : > "$DSH_TEST_STATE/first"
  echo "dsh web: http://127.0.0.1:4098/?token=old"
  while [ ! -f "$DSH_TEST_STATE/died" ]; do sleep 0.02; done
  exit 0
fi
`)
	sup := NewSupervisor(SupervisorConfig{Binary: bin, Port: 4098, Home: t.TempDir()})
	t.Cleanup(func() { _ = sup.Stop(context.Background()) })

	if _, err := sup.Ensure(context.Background()); err != nil {
		t.Fatal(err)
	}
	first, err := servicefile.ReadDsh()
	if err != nil || first.Token != "old" {
		t.Fatalf("first info = %+v, err = %v", first, err)
	}

	if err := os.WriteFile(filepath.Join(stateDir, "died"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := syscall.Kill(first.PID, 0)
		if errors.Is(err, syscall.ESRCH) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("old dsh %d did not exit, err = %v", first.PID, err)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 退出通知可能比回收稍晚到达，重试几次直到 Ensure 重新拉起。
	for {
		status, ensureErr := sup.Ensure(context.Background())
		if ensureErr == nil && status.Running {
			info, readErr := servicefile.ReadDsh()
			if readErr == nil && info.Token == "secret" && info.PID != first.PID {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("ensure did not repair dead process: status = %+v, err = %v", status, ensureErr)
		}
		time.Sleep(20 * time.Millisecond)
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

func TestSupervisorRestart(t *testing.T) {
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
	if err := sup.Restart(context.Background()); err != nil {
		t.Fatalf("restart: %v", err)
	}
	if !sup.Status().Running {
		t.Fatalf("status after restart = %+v", sup.Status())
	}
	if starts := countStarts(t, marker); starts != 2 {
		t.Fatalf("fake dsh started %d times after restart, want 2", starts)
	}

	if err := sup.Stop(context.Background()); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if sup.Status().Running {
		t.Fatalf("status after stop = %+v", sup.Status())
	}
	if _, err := sup.Ensure(context.Background()); err != nil {
		t.Fatalf("ensure after stop: %v", err)
	}
	if starts := countStarts(t, marker); starts != 3 {
		t.Fatalf("fake dsh started %d times after ensure, want 3", starts)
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
