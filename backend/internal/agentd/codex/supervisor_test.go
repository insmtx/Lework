package codex

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/insmtx/lework/backend/internal/agentd/supervisor"
)

// fakeProbe stands in for the WebSocket handshake probe so tests can drive the
// healthy/unhealthy transition without a real app-server.
type fakeProbe struct {
	mu    sync.Mutex
	err   error
	calls int
}

func (p *fakeProbe) probe(context.Context, string, string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	return p.err
}

func (p *fakeProbe) set(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.err = err
}

type fakeProcess struct {
	mu      sync.Mutex
	started bool
	stopped bool
	onStop  func()
}

func (p *fakeProcess) Start(context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.started = true
	return nil
}

func (p *fakeProcess) Stop(context.Context) error {
	p.mu.Lock()
	p.stopped = true
	onStop := p.onStop
	p.mu.Unlock()
	if onStop != nil {
		onStop()
	}
	return nil
}

func (p *fakeProcess) Wait() error { return nil }

func (p *fakeProcess) isStopped() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stopped
}

type fakeSpawner struct {
	mu      sync.Mutex
	calls   int
	spec    supervisor.Spec
	proc    supervisor.Process
	onSpawn func()
}

func (s *fakeSpawner) Spawn(_ context.Context, spec supervisor.Spec) (supervisor.Process, error) {
	s.mu.Lock()
	s.calls++
	s.spec = spec
	proc := s.proc
	onSpawn := s.onSpawn
	s.mu.Unlock()
	if onSpawn != nil {
		onSpawn()
	}
	return proc, nil
}

func (s *fakeSpawner) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func (s *fakeSpawner) lastSpec() supervisor.Spec {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.spec
}

func newTestSupervisor(probe *fakeProbe, spawner *fakeSpawner, cfg SupervisorConfig) *Supervisor {
	cfg.Probe = probe.probe
	sup := NewSupervisor(cfg, spawner)
	sup.pollInterval = time.Millisecond
	sup.startupTimeout = 100 * time.Millisecond
	return sup
}

func TestSupervisorEnsureSpawnsWithAppServerArgs(t *testing.T) {
	probe := &fakeProbe{err: fmt.Errorf("dial: %w", syscall.ECONNREFUSED)}
	proc := &fakeProcess{}
	spawner := &fakeSpawner{proc: proc}
	// Once spawned, the fake service starts answering the probe.
	spawner.onSpawn = func() { probe.set(nil) }

	cfg := SupervisorConfig{
		Binary:    "/usr/local/bin/codex",
		Port:      4300,
		TokenFile: "/run/codex/token",
		Env:       []string{"CODEX_HOME=/srv/codex"},
	}
	sup := newTestSupervisor(probe, spawner, cfg)

	status, err := sup.Ensure(context.Background())
	if err != nil {
		t.Fatalf("Ensure() error = %v, want nil", err)
	}
	if spawner.callCount() != 1 {
		t.Fatalf("spawner calls = %d, want 1", spawner.callCount())
	}
	if !proc.started {
		t.Fatal("process was not started")
	}

	wantArgs := []string{
		"app-server",
		"--listen", "ws://127.0.0.1:4300",
		"--ws-auth", "capability-token",
		"--ws-token-file", "/run/codex/token",
	}
	spec := spawner.lastSpec()
	if spec.Binary != cfg.Binary {
		t.Fatalf("spec.Binary = %q, want %q", spec.Binary, cfg.Binary)
	}
	if len(spec.Args) != len(wantArgs) {
		t.Fatalf("spec.Args = %v, want %v", spec.Args, wantArgs)
	}
	for i := range wantArgs {
		if spec.Args[i] != wantArgs[i] {
			t.Fatalf("spec.Args = %v, want %v", spec.Args, wantArgs)
		}
	}
	if len(spec.Env) != 1 || spec.Env[0] != cfg.Env[0] {
		t.Fatalf("spec.Env = %v, want %v", spec.Env, cfg.Env)
	}

	if !status.Running || status.Mode != "managed" {
		t.Fatalf("status = %+v, want running managed", status)
	}
	if status.BaseURL != "ws://127.0.0.1:4300" {
		t.Fatalf("status.BaseURL = %q, want ws://127.0.0.1:4300", status.BaseURL)
	}
	if status.Error != "" {
		t.Fatalf("status.Error = %q, want empty", status.Error)
	}

	// A second Ensure attaches to the tracked child instead of spawning again.
	status, err = sup.Ensure(context.Background())
	if err != nil {
		t.Fatalf("second Ensure() error = %v, want nil", err)
	}
	if spawner.callCount() != 1 {
		t.Fatalf("spawner calls = %d after second Ensure, want 1", spawner.callCount())
	}
	if status.Mode != "managed" {
		t.Fatalf("second Ensure() mode = %q, want managed", status.Mode)
	}
}

func TestSupervisorStopClearsTrackedProcess(t *testing.T) {
	probe := &fakeProbe{err: fmt.Errorf("dial: %w", syscall.ECONNREFUSED)}
	proc := &fakeProcess{}
	spawner := &fakeSpawner{proc: proc}
	spawner.onSpawn = func() { probe.set(nil) }
	// Stopping the child makes the port refuse again, so Ensure must spawn.
	proc.onStop = func() { probe.set(fmt.Errorf("dial: %w", syscall.ECONNREFUSED)) }

	sup := newTestSupervisor(probe, spawner, SupervisorConfig{Binary: "codex", Port: 4300})

	if _, err := sup.Ensure(context.Background()); err != nil {
		t.Fatalf("first Ensure() error = %v, want nil", err)
	}
	if err := sup.Stop(context.Background()); err != nil {
		t.Fatalf("Stop() error = %v, want nil", err)
	}
	if !proc.isStopped() {
		t.Fatal("Stop() did not stop the tracked process")
	}
	if got := sup.Status(); got.Running {
		t.Fatalf("Status().Running = true after Stop(), want false")
	}

	if _, err := sup.Ensure(context.Background()); err != nil {
		t.Fatalf("Ensure() after Stop() error = %v, want nil", err)
	}
	if spawner.callCount() != 2 {
		t.Fatalf("spawner calls = %d, want 2 (Stop must clear the tracked process)", spawner.callCount())
	}
}

func TestSupervisorRejectsHandshakeWithoutSpawning(t *testing.T) {
	probe := &fakeProbe{err: fmt.Errorf("dial: %w", websocket.ErrBadHandshake)}
	spawner := &fakeSpawner{proc: &fakeProcess{}}
	sup := newTestSupervisor(probe, spawner, SupervisorConfig{Binary: "codex", Port: 4300})

	_, err := sup.Ensure(context.Background())
	if err == nil {
		t.Fatal("Ensure() error = nil, want a handshake rejection")
	}
	if !errors.Is(err, websocket.ErrBadHandshake) {
		t.Fatalf("Ensure() error = %v, want wrapped ErrBadHandshake", err)
	}
	if spawner.callCount() != 0 {
		t.Fatalf("spawner calls = %d, want 0 for a rejected handshake", spawner.callCount())
	}
	status := sup.Status()
	if status.Running {
		t.Fatal("Status().Running = true, want false")
	}
	if status.Error == "" {
		t.Fatal("Status().Error is empty, want the probe failure")
	}
}

func TestSupervisorDoesNotSpawnOnForeignProtocolError(t *testing.T) {
	probe := &fakeProbe{err: errors.New("codex initialize: unexpected method")}
	spawner := &fakeSpawner{proc: &fakeProcess{}}
	sup := newTestSupervisor(probe, spawner, SupervisorConfig{Binary: "codex", Port: 4300})

	if _, err := sup.Ensure(context.Background()); err == nil {
		t.Fatal("Ensure() error = nil, want a foreign-protocol error")
	}
	if spawner.callCount() != 0 {
		t.Fatalf("spawner calls = %d, want 0 when something else answers", spawner.callCount())
	}
	if sup.Status().Error == "" {
		t.Fatal("Status().Error is empty, want the probe failure")
	}
}

func TestSupervisorSpawnsOnlyOnConnectionRefused(t *testing.T) {
	probe := &fakeProbe{err: fmt.Errorf("dial codex app-server: %w", syscall.ECONNREFUSED)}
	spawner := &fakeSpawner{proc: &fakeProcess{}}
	spawner.onSpawn = func() { probe.set(nil) }
	sup := newTestSupervisor(probe, spawner, SupervisorConfig{Binary: "codex", Port: 4300})

	if _, err := sup.Ensure(context.Background()); err != nil {
		t.Fatalf("Ensure() error = %v, want nil", err)
	}
	if spawner.callCount() != 1 {
		t.Fatalf("spawner calls = %d, want 1 on ECONNREFUSED", spawner.callCount())
	}
}

func TestSupervisorPollsUntilHealthy(t *testing.T) {
	var mu sync.Mutex
	remaining := 2 // fail twice after the spawn, then become healthy
	probeFunc := func(ctx context.Context, url, token string) error {
		mu.Lock()
		defer mu.Unlock()
		if remaining > 0 {
			remaining--
			return fmt.Errorf("dial: %w", syscall.ECONNREFUSED)
		}
		return nil
	}
	spawner := &fakeSpawner{proc: &fakeProcess{}}
	sup := NewSupervisor(SupervisorConfig{
		Binary: "codex",
		Port:   4300,
		Probe:  probeFunc,
	}, spawner)
	sup.pollInterval = time.Millisecond
	sup.startupTimeout = 500 * time.Millisecond

	status, err := sup.Ensure(context.Background())
	if err != nil {
		t.Fatalf("Ensure() error = %v, want nil", err)
	}
	if spawner.callCount() != 1 {
		t.Fatalf("spawner calls = %d, want 1", spawner.callCount())
	}
	if !status.Running || status.Mode != "managed" {
		t.Fatalf("status = %+v, want running managed", status)
	}
}

func TestSupervisorStatusErrorClearedOnSuccess(t *testing.T) {
	probe := &fakeProbe{err: fmt.Errorf("dial: %w", websocket.ErrBadHandshake)}
	spawner := &fakeSpawner{proc: &fakeProcess{}}
	sup := newTestSupervisor(probe, spawner, SupervisorConfig{Binary: "codex", Port: 4300})

	if _, err := sup.Ensure(context.Background()); err == nil {
		t.Fatal("Ensure() error = nil, want a failure")
	}
	if sup.Status().Error == "" {
		t.Fatal("Status().Error is empty after a failure")
	}

	probe.set(nil)
	status, err := sup.Ensure(context.Background())
	if err != nil {
		t.Fatalf("Ensure() after recovery error = %v, want nil", err)
	}
	if status.Error != "" {
		t.Fatalf("status.Error = %q, want cleared", status.Error)
	}
	if !status.Running {
		t.Fatal("status.Running = false, want true")
	}
	// Nothing was tracked, so a healthy service is a foreign one.
	if status.Mode != "attached" {
		t.Fatalf("status.Mode = %q, want attached", status.Mode)
	}
}

func TestSupervisorRestartSpawnsFreshProcess(t *testing.T) {
	probe := &fakeProbe{err: fmt.Errorf("dial: %w", syscall.ECONNREFUSED)}
	proc := &fakeProcess{}
	spawner := &fakeSpawner{proc: proc}
	spawner.onSpawn = func() { probe.set(nil) }
	proc.onStop = func() { probe.set(fmt.Errorf("dial: %w", syscall.ECONNREFUSED)) }
	sup := newTestSupervisor(probe, spawner, SupervisorConfig{Binary: "codex", Port: 4300})

	if _, err := sup.Ensure(context.Background()); err != nil {
		t.Fatalf("Ensure() error = %v, want nil", err)
	}
	if err := sup.Restart(context.Background()); err != nil {
		t.Fatalf("Restart() error = %v, want nil", err)
	}
	if spawner.callCount() != 2 {
		t.Fatalf("spawner calls = %d, want 2", spawner.callCount())
	}
	if got := sup.Status(); !got.Running || got.Mode != "managed" {
		t.Fatalf("Status() = %+v, want running managed", got)
	}
}

func TestSupervisorTrackedProcessTimeoutStopsWithoutRespawn(t *testing.T) {
	probe := &fakeProbe{err: fmt.Errorf("dial: %w", syscall.ECONNREFUSED)}
	proc := &fakeProcess{}
	spawner := &fakeSpawner{proc: proc}
	spawner.onSpawn = func() { probe.set(nil) }
	sup := newTestSupervisor(probe, spawner, SupervisorConfig{Binary: "codex", Port: 4300})
	sup.pollInterval = time.Millisecond
	sup.startupTimeout = 10 * time.Millisecond

	if _, err := sup.Ensure(context.Background()); err != nil {
		t.Fatalf("Ensure() error = %v, want nil", err)
	}

	// The tracked child stops answering. Ensure must wait for it and reap it
	// on timeout instead of spawning a duplicate on the same CODEX_HOME.
	probe.set(fmt.Errorf("dial: %w", syscall.ECONNREFUSED))
	_, err := sup.Ensure(context.Background())
	if err == nil {
		t.Fatal("Ensure() error = nil, want a startup timeout")
	}
	if spawner.callCount() != 1 {
		t.Fatalf("spawner calls = %d, want 1 (no duplicate spawn)", spawner.callCount())
	}
	if !proc.isStopped() {
		t.Fatal("unhealthy tracked process was not stopped")
	}
	status := sup.Status()
	if status.Running {
		t.Fatal("Status().Running = true, want false")
	}
	if status.Error == "" {
		t.Fatal("Status().Error is empty, want the timeout")
	}
}

func TestSupervisorBlockedProbeIsBoundedAndChildStopped(t *testing.T) {
	calls := 0
	probe := func(ctx context.Context, _, _ string) error {
		calls++
		if calls == 1 {
			// Let Ensure spawn; every following probe hangs mid-handshake.
			return fmt.Errorf("dial: %w", syscall.ECONNREFUSED)
		}
		<-ctx.Done()
		return ctx.Err()
	}
	proc := &fakeProcess{}
	spawner := &fakeSpawner{proc: proc}
	sup := NewSupervisor(SupervisorConfig{Binary: "codex", Port: 4300, Probe: probe}, spawner)
	sup.pollInterval = time.Millisecond
	sup.startupTimeout = 20 * time.Millisecond

	done := make(chan error, 1)
	start := time.Now()
	go func() {
		_, err := sup.Ensure(context.Background())
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Ensure() error = nil, want a probe timeout")
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("Ensure() took %s, want it bounded by the startup timeout", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Ensure() did not return; a blocked probe was not bounded")
	}

	if spawner.callCount() != 1 {
		t.Fatalf("spawner calls = %d, want 1", spawner.callCount())
	}
	if !proc.isStopped() {
		t.Fatal("child was not stopped after the probe deadline")
	}
	status := sup.Status()
	if status.Running {
		t.Fatal("Status().Running = true, want false")
	}
	if status.Error == "" {
		t.Fatal("Status().Error is empty, want the probe timeout")
	}
}

func TestSupervisorBlockedInitialProbeIsBounded(t *testing.T) {
	probe := func(ctx context.Context, _, _ string) error {
		<-ctx.Done()
		return ctx.Err()
	}
	spawner := &fakeSpawner{proc: &fakeProcess{}}
	sup := NewSupervisor(SupervisorConfig{Binary: "codex", Port: 4300, Probe: probe}, spawner)
	sup.startupTimeout = 20 * time.Millisecond

	done := make(chan error, 1)
	go func() {
		_, err := sup.Ensure(context.Background())
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Ensure() error = nil, want a probe timeout")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Ensure() did not return; the initial probe was not bounded")
	}
	if spawner.callCount() != 0 {
		t.Fatalf("spawner calls = %d, want 0 when the initial probe hangs", spawner.callCount())
	}
	if sup.Status().Error == "" {
		t.Fatal("Status().Error is empty, want the probe timeout")
	}
}

func TestSupervisorStopLeavesAttachedServiceRunning(t *testing.T) {
	probe := &fakeProbe{} // healthy foreign service
	spawner := &fakeSpawner{proc: &fakeProcess{}}
	sup := newTestSupervisor(probe, spawner, SupervisorConfig{Binary: "codex", Port: 4300})

	if _, err := sup.Ensure(context.Background()); err != nil {
		t.Fatalf("Ensure() error = %v, want nil", err)
	}
	if spawner.callCount() != 0 {
		t.Fatalf("spawner calls = %d, want 0 for a healthy foreign service", spawner.callCount())
	}
	if err := sup.Stop(context.Background()); err != nil {
		t.Fatalf("Stop() error = %v, want nil", err)
	}
	if got := sup.Status(); got.Running {
		t.Fatalf("Status().Running = true after Stop(), want false")
	}
}
