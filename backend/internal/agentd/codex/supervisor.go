package codex

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/supervisor"
)

// Defaults for the app-server command and its startup polling. The intervals
// are struct fields so tests can shorten them instead of sleeping.
const (
	defaultBinary      = "codex"
	appServerHost      = "127.0.0.1"
	healthPollInterval = 200 * time.Millisecond
	healthTimeout      = 30 * time.Second
)

// Status.Mode values: "managed" means the tracked child is serving, while
// "attached" means an app-server the supervisor does not own answered.
const (
	modeAttached = "attached"
	modeManaged  = "managed"
)

// SupervisorConfig describes the codex app-server the supervisor may launch.
type SupervisorConfig struct {
	// Binary is the codex executable name or absolute path.
	Binary string
	// Port is the loopback port app-server listens on.
	Port int
	// TokenFile is where app-server stores its capability token. The probe
	// reads it; the child also receives it via --ws-token-file.
	TokenFile string
	// Env holds extra child environment variables as KEY=VALUE. The child
	// inherits the agent environment, including CODEX_HOME.
	Env []string
	// Probe checks whether an app-server answers at url using token. A nil
	// value selects the built-in WebSocket dial + initialize handshake.
	Probe func(ctx context.Context, url, token string) error
}

// Status is a snapshot of the supervisor's view of app-server. Error carries
// the most recent failure so /engines can show why a node is unusable.
type Status struct {
	Running bool   `json:"running"`
	Mode    string `json:"mode"`
	BaseURL string `json:"base_url,omitempty"`
	Error   string `json:"error,omitempty"`
}

// Supervisor serializes app-server startup. Every operation takes the same
// lock, so concurrent Ensure calls can never race into two spawns.
type Supervisor struct {
	mu sync.Mutex

	spawner supervisor.Spawner
	cfg     SupervisorConfig
	baseURL string

	proc   supervisor.Process
	status Status

	pollInterval   time.Duration
	startupTimeout time.Duration
}

// NewSupervisor builds a supervisor for the app-server at cfg.Port. A nil
// spawner selects the production exec spawner.
func NewSupervisor(cfg SupervisorConfig, spawner supervisor.Spawner) *Supervisor {
	if cfg.Binary == "" {
		cfg.Binary = defaultBinary
	}
	if len(cfg.Env) > 0 {
		cfg.Env = append([]string(nil), cfg.Env...)
	}
	if cfg.Probe == nil {
		cfg.Probe = probeAppServer
	}
	if spawner == nil {
		spawner = supervisor.ExecSpawner{}
	}

	baseURL := fmt.Sprintf("ws://%s:%d", appServerHost, cfg.Port)
	return &Supervisor{
		spawner:        spawner,
		cfg:            cfg,
		baseURL:        baseURL,
		status:         Status{BaseURL: baseURL},
		pollInterval:   healthPollInterval,
		startupTimeout: healthTimeout,
	}
}

// Ensure makes app-server available and returns its status. It attaches when
// the port already answers, otherwise it spawns and waits for startup. It
// never starts a second process while one is tracked.
//
// ctx bounds spawning and health polling only. The service outlives ctx; use
// Stop to terminate it.
func (s *Supervisor) Ensure(ctx context.Context) (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ensureLocked(ctx)
}

// Restart stops the tracked process, if any, and ensures app-server again.
func (s *Supervisor) Restart(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.stopLocked(ctx); err != nil {
		return err
	}
	_, err := s.ensureLocked(ctx)
	return err
}

// Stop terminates the tracked process and clears the running status. A foreign
// app-server the supervisor only attached to is left running.
func (s *Supervisor) Stop(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopLocked(ctx)
}

// Status returns the last observed state without touching app-server.
func (s *Supervisor) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// ensureLocked implements Ensure while the caller holds s.mu.
func (s *Supervisor) ensureLocked(ctx context.Context) (Status, error) {
	// One deadline bounds the initial probe and every poll from it. Without
	// this, a probe whose handshake never completes would hang Ensure while
	// holding the lock, blocking Status/Stop/Restart indefinitely.
	timeout := s.probeTimeout()
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	probeErr := s.probe(probeCtx)
	if probeErr == nil {
		if s.proc != nil {
			return s.setStatus(true, modeManaged), nil
		}
		return s.setStatus(true, modeAttached), nil
	}

	// A tracked child that is not answering yet (booting) or died must not be
	// duplicated on the same port. Wait for it instead.
	if s.proc != nil {
		if err := s.waitHealthy(probeCtx, timeout); err != nil {
			return s.abandon(ctx, s.proc, err)
		}
		return s.setStatus(true, modeManaged), nil
	}

	// Only a refused connection proves nothing occupies the port. Anything
	// else (handshake rejection, foreign protocol) means another app-server is
	// listening: binding a second one on the same CODEX_HOME would corrupt the
	// shared state, so fail closed instead of picking another port.
	if !errors.Is(probeErr, syscall.ECONNREFUSED) {
		err := fmt.Errorf("codex app-server at %s is not usable: %w", s.baseURL, probeErr)
		return s.fail(err), err
	}

	proc, err := s.spawner.Spawn(ctx, s.spec())
	if err != nil {
		err = fmt.Errorf("agentd: spawn codex app-server: %w", err)
		return s.fail(err), err
	}
	if proc == nil {
		err := errors.New("agentd: spawner returned no process")
		return s.fail(err), err
	}
	// The service must outlive the call that started it: ctx only bounds
	// spawning and polling. A request-scoped Ensure must not kill it later.
	serviceCtx := context.WithoutCancel(ctx)
	if err := proc.Start(serviceCtx); err != nil {
		err = fmt.Errorf("agentd: start codex app-server: %w", err)
		return s.fail(err), err
	}
	s.proc = proc

	if err := s.waitHealthy(probeCtx, timeout); err != nil {
		return s.abandon(ctx, proc, err)
	}
	return s.setStatus(true, modeManaged), nil
}

// probe reads the capability token and asks cfg.Probe whether app-server
// answers. A missing token file is not fatal: before the child starts there is
// nothing to read, and the dial fails with ECONNREFUSED as expected.
func (s *Supervisor) probe(ctx context.Context) error {
	token, err := s.readToken()
	if err != nil {
		return err
	}
	return s.cfg.Probe(ctx, s.baseURL, token)
}

func (s *Supervisor) readToken() (string, error) {
	if s.cfg.TokenFile == "" {
		return "", nil
	}
	data, err := os.ReadFile(s.cfg.TokenFile)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("agentd: read codex token file: %w", err)
	}
	return strings.TrimSpace(string(data)), nil
}

// probeAppServer is the default health check: a full WebSocket handshake. A
// probe client is closed immediately so polling does not leak connections.
func probeAppServer(ctx context.Context, url, token string) error {
	client, err := Dial(ctx, url, token)
	if err != nil {
		return err
	}
	defer client.Close()
	return client.Initialize(ctx)
}

// abandon stops a process that failed to become healthy, clearing the tracked
// state so a later Ensure may spawn cleanly.
func (s *Supervisor) abandon(ctx context.Context, proc supervisor.Process, cause error) (Status, error) {
	s.proc = nil
	err := fmt.Errorf("agentd: codex app-server did not become healthy: %w", cause)
	if stopErr := proc.Stop(ctx); stopErr != nil {
		err = errors.Join(err, fmt.Errorf("stop codex app-server: %w", stopErr))
	}
	return s.fail(err), err
}

// stopLocked clears the tracked process before stopping it so a failed stop
// cannot leave a half-dead process recorded as running.
func (s *Supervisor) stopLocked(ctx context.Context) error {
	proc := s.proc
	s.proc = nil
	s.setStatus(false, "")
	if proc == nil {
		return nil
	}
	if err := proc.Stop(ctx); err != nil {
		return fmt.Errorf("agentd: stop codex app-server: %w", err)
	}
	return nil
}

// probeTimeout is the Ensure-wide probe budget. It is also the startup poll
// deadline; tests shrink startupTimeout to avoid sleeping.
func (s *Supervisor) probeTimeout() time.Duration {
	if s.startupTimeout <= 0 {
		return healthTimeout
	}
	return s.startupTimeout
}

// waitHealthy polls until app-server answers or ctx ends. ctx carries the
// Ensure deadline, so every probe is bounded: a handshake that never completes
// unwinds at the deadline instead of holding the supervisor lock forever. The
// first probe runs immediately.
func (s *Supervisor) waitHealthy(ctx context.Context, timeout time.Duration) error {
	interval := s.pollInterval
	if interval <= 0 {
		interval = healthPollInterval
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	var lastErr error
	for {
		lastErr = s.probe(ctx)
		if lastErr == nil {
			return nil
		}

		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return fmt.Errorf("codex app-server not healthy after %s: %w", timeout, lastErr)
			}
			return fmt.Errorf("wait for codex app-server: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

// setStatus records and returns a fresh snapshot. BaseURL is retained when the
// service stops so callers can still report where it used to listen.
func (s *Supervisor) setStatus(running bool, mode string) Status {
	s.status = Status{Running: running, Mode: mode, BaseURL: s.baseURL}
	return s.status
}

// fail records an error and returns the snapshot so both Ensure's return value
// and Status() agree.
func (s *Supervisor) fail(err error) Status {
	s.status = Status{BaseURL: s.baseURL, Error: err.Error()}
	return s.status
}

// spec builds the app-server command. The token travels through the file, not
// argv, so it does not appear in the process table.
func (s *Supervisor) spec() supervisor.Spec {
	return supervisor.Spec{
		Binary: s.cfg.Binary,
		Args: []string{
			"app-server",
			"--listen", s.baseURL,
			"--ws-auth", "capability-token",
			"--ws-token-file", s.cfg.TokenFile,
		},
		Env: append([]string(nil), s.cfg.Env...),
	}
}
