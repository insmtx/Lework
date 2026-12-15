package pi

import (
	"context"
	"sync"

	"github.com/insmtx/lework/backend/internal/agentd/supervisor"
)

// Supervisor exposes PI's lifecycle to the shared engine status/lifecycle RPCs.
// PI has no daemon: sessions spawn children on demand, so the status only
// records whether the engine is enabled for new sessions.
type Supervisor struct {
	mu     sync.Mutex
	status supervisor.Status
}

// NewSupervisor returns a running PI supervisor; the binary was already probed
// before the engine was registered.
func NewSupervisor() *Supervisor {
	return &Supervisor{status: supervisor.Status{Running: true, Mode: "managed"}}
}

// Ensure enables PI and reports it running.
func (s *Supervisor) Ensure(context.Context) (supervisor.Status, error) {
	s.mu.Lock()
	s.status.Running = true
	status := s.status
	s.mu.Unlock()
	return status, nil
}

// Restart re-enables PI; existing child processes are unaffected.
func (s *Supervisor) Restart(context.Context) error {
	_, err := s.Ensure(context.Background())
	return err
}

// Stop disables new PI sessions until the next Ensure/Restart.
func (s *Supervisor) Stop(context.Context) error {
	s.mu.Lock()
	s.status.Running = false
	s.mu.Unlock()
	return nil
}

// Status returns the last observed engine state.
func (s *Supervisor) Status() supervisor.Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}
