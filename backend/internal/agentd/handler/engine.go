package handler

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/insmtx/lework/backend/internal/agentd/engine"
	"github.com/insmtx/lework/backend/internal/agentd/opencode"
)

// engineOrder fixes the merge order for list results and node.info, so the
// browser sees a stable opencode-then-dsh-then-pi-then-codex sequence.
var engineOrder = []string{engine.OpenCode, engine.DSH, engine.PI, engine.Codex}

// maxOwnerEntries bounds the session-to-engine cache. Session ids are not
// reused, so an unbounded cache would leak one string pair per session.
const maxOwnerEntries = 4096

// ErrEngineUnsupported reports a method the addressed engine cannot serve.
// It is a sentinel so the control plane can hide engine-specific UI.
var ErrEngineUnsupported = errors.New("agentd: method not supported for this engine")

// ErrEngineNotRunning reports a create against an engine that is stopped. It
// is a sentinel so the control plane can tell "start the engine" apart from
// other create failures.
var ErrEngineNotRunning = errors.New("agentd: engine not running")

// EngineStatus is the JSON-tagged wire projection of supervisor.Status.
type EngineStatus struct {
	Running bool   `json:"running"`
	Mode    string `json:"mode"`
	BaseURL string `json:"base_url,omitempty"`
	Error   string `json:"error,omitempty"`
}

// EngineParams addresses one engine for status and lifecycle RPCs.
type EngineParams struct {
	Engine string `json:"engine"`
}

// WithEngine replaces the session backend registered for name. The OpenCode
// engine is registered by New; this is mainly a test seam and a way to swap a
// backend before serving.
func WithEngine(name string, backend engine.SessionBackend) Option {
	return func(h *Handler) {
		h.engines[name] = backend
	}
}

// WithEngineSupervisor replaces the supervisor registered for name. The
// OpenCode and Codex supervisors share SupervisorAPI through supervisor.Status.
func WithEngineSupervisor(name string, sup SupervisorAPI) Option {
	return func(h *Handler) {
		h.engineSupers[name] = sup
	}
}

// AddEngine registers an engine backend and its supervisor. It is called before
// the handler starts serving, so it takes no lock.
func (h *Handler) AddEngine(name string, backend engine.SessionBackend, sup SupervisorAPI) {
	h.engines[name] = backend
	h.engineSupers[name] = sup
}

// ownerCache remembers which engine owns a session id. OpenCode ids start with
// "ses_" and Codex ids are UUIDs, but neither shape is contractual, so a
// successful list/create is the authoritative source.
type ownerCache struct {
	mu      sync.Mutex
	limit   int
	entries map[string]string
	order   []string
}

func newOwnerCache(limit int) *ownerCache {
	return &ownerCache{limit: limit, entries: make(map[string]string)}
}

func (c *ownerCache) get(sessionID string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	name, ok := c.entries[sessionID]
	return name, ok
}

// put records a session owner and drops the oldest insertion over the limit.
func (c *ownerCache) put(sessionID, name string) {
	if sessionID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.entries[sessionID]; !ok {
		c.order = append(c.order, sessionID)
	}
	c.entries[sessionID] = name
	for c.limit > 0 && len(c.order) > c.limit {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, oldest)
	}
}

// sessionEngineName resolves the engine for a session id: a cached owner wins,
// then the OpenCode "ses_" prefix, then the DSH "session-" prefix when DSH is
// registered, then the UUID shape (Codex before PI).
func (h *Handler) sessionEngineName(sessionID string) string {
	if name, ok := h.owners.get(sessionID); ok {
		if _, registered := h.engines[name]; registered {
			return name
		}
	}
	if strings.HasPrefix(sessionID, "ses_") {
		return engine.OpenCode
	}
	// DSH ids are "session-<uuid>"; only claim them when the engine exists so
	// an OpenCode-only node keeps its previous routing.
	if strings.HasPrefix(sessionID, "session-") {
		if _, ok := h.engines[engine.DSH]; ok {
			return engine.DSH
		}
	}
	if isSessionUUID(sessionID) {
		// PI and Codex both use UUIDs. The owner cache populated by list/create
		// is authoritative; an uncached UUID keeps Codex first, then PI.
		if _, ok := h.engines[engine.Codex]; ok {
			return engine.Codex
		}
		if _, ok := h.engines[engine.PI]; ok {
			return engine.PI
		}
	}
	return engine.OpenCode
}

// sessionEngine returns the backend for a session, falling back to OpenCode so
// a missing registration cannot nil-panic a session method.
func (h *Handler) sessionEngine(sessionID string) engine.SessionBackend {
	name := h.sessionEngineName(sessionID)
	if backend, ok := h.engines[name]; ok {
		return backend
	}
	return h.engines[engine.OpenCode]
}

// ChildSessionLister is implemented by backends that expose a child-session
// tree without an OpenCode-style directory argument.
type ChildSessionLister interface {
	ListChildSessions(ctx context.Context, parentID string) ([]opencode.Session, error)
}

// AllSessionLister is implemented by backends that can page beyond the default
// session window. Only OpenCode has a server-side window today; other engines
// already return everything and ignore the all flag.
type AllSessionLister interface {
	ListAllSessions(ctx context.Context, directory string) ([]opencode.Session, bool, error)
}

// SessionForker is implemented by backends that can fork a session's history.
// Only OpenCode supports it today; dsh, pi and codex stay off the shared
// SessionBackend interface so they do not have to stub it.
type SessionForker interface {
	ForkSession(ctx context.Context, sessionID, before string) (opencode.Session, error)
}

// FormLister is implemented by backends that expose pending forms for a
// session; form.list prefers it over the OpenCode client.
type FormLister interface {
	ListForms(ctx context.Context, sessionID string) ([]opencode.FormInfo, error)
}

// GlobalFormLister is implemented by backends that expose location-level
// forms; form.global_list merges it with the OpenCode base list.
type GlobalFormLister interface {
	ListGlobalForms(ctx context.Context, directory string) ([]opencode.FormInfo, error)
}

// FormReplier is implemented by backends that answer a pending form; form.reply
// prefers it over the OpenCode client.
type FormReplier interface {
	ReplyForm(ctx context.Context, sessionID, formID, directory string, answer map[string]any) error
}

// isSessionUUID reports the 8-4-4-4-12 shape only; the handler does not need to
// validate the hex digits to tell a Codex thread from an OpenCode session.
func isSessionUUID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i := 0; i < len(id); i++ {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if id[i] != '-' {
				return false
			}
			continue
		}
		if id[i] == '-' {
			return false
		}
	}
	return true
}

// engineNames lists registered engines in the fixed wire order.
func (h *Handler) engineNames() []string {
	names := make([]string, 0, len(h.engines))
	for _, name := range engineOrder {
		if _, ok := h.engines[name]; ok {
			names = append(names, name)
		}
	}
	return names
}

// engineStatusOf projects the shared supervisor snapshot onto the wire shape.
func engineStatusOf(sup SupervisorAPI) EngineStatus {
	if sup == nil {
		return EngineStatus{}
	}
	status := sup.Status()
	return EngineStatus{
		Running: status.Running,
		Mode:    status.Mode,
		BaseURL: status.BaseURL,
		Error:   status.Error,
	}
}

// resolveSupervisor returns the supervisor for a named engine or a stable
// error for an empty/unknown name or an engine registered without one.
func (h *Handler) resolveSupervisor(name string) (SupervisorAPI, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("engine: engine is required")
	}
	if _, ok := h.engines[name]; !ok {
		return nil, fmt.Errorf("engine: unknown engine %q", name)
	}
	sup := h.engineSupers[name]
	if sup == nil {
		return nil, fmt.Errorf("engine: no supervisor for %q", name)
	}
	return sup, nil
}

// engineRunning reports whether a registered supervisor has a running engine.
// A missing supervisor means unknown state, treated as running so legacy
// registrations keep their behavior.
func (h *Handler) engineRunning(name string) bool {
	sup := h.engineSupers[name]
	return sup == nil || sup.Status().Running
}

// listEngineStatuses covers every configured engine, including stopped ones.
func (h *Handler) listEngineStatuses() map[string]EngineStatus {
	out := make(map[string]EngineStatus, len(h.engines))
	for name := range h.engines {
		out[name] = engineStatusOf(h.engineSupers[name])
	}
	return out
}

func (h *Handler) engineStatus(name string) (EngineStatus, error) {
	sup, err := h.resolveSupervisor(name)
	if err != nil {
		return EngineStatus{}, err
	}
	return engineStatusOf(sup), nil
}

func (h *Handler) startEngine(ctx context.Context, name string) (EngineStatus, error) {
	sup, err := h.resolveSupervisor(name)
	if err != nil {
		return EngineStatus{}, err
	}
	status, err := sup.Ensure(ctx)
	return EngineStatus{
		Running: status.Running,
		Mode:    status.Mode,
		BaseURL: status.BaseURL,
		Error:   status.Error,
	}, err
}

func (h *Handler) restartEngine(ctx context.Context, name string) error {
	sup, err := h.resolveSupervisor(name)
	if err != nil {
		return err
	}
	return sup.Restart(ctx)
}

func (h *Handler) stopEngine(ctx context.Context, name string) error {
	sup, err := h.resolveSupervisor(name)
	if err != nil {
		return err
	}
	return sup.Stop(ctx)
}

// listSessionsMerged reads every engine and tolerance-fails: one stopped engine
// must not hide the other engine's sessions. It only errors when all fail.
// all asks backends that support it for the wider collector window.
func (h *Handler) listSessionsMerged(ctx context.Context, directory string, all bool) ([]opencode.Session, bool, error) {
	sessions := make([]opencode.Session, 0)
	truncated := false
	var errs []error
	attempted := 0
	for _, name := range engineOrder {
		backend, ok := h.engines[name]
		if !ok {
			continue
		}
		attempted++
		listed := []opencode.Session(nil)
		listTruncated := false
		if lister, ok := backend.(AllSessionLister); ok && all {
			var err error
			listed, listTruncated, err = lister.ListAllSessions(ctx, directory)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", name, err))
				continue
			}
			truncated = truncated || listTruncated
		} else {
			var err error
			listed, err = backend.ListSessions(ctx, directory)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", name, err))
				continue
			}
		}
		for _, session := range listed {
			if session.Directory != "" && filepath.Clean(session.Directory) == filepath.Clean(h.routerDirectory()) {
				continue
			}
			if session.Engine == "" {
				session.Engine = name
			}
			h.owners.put(session.ID, name)
			sessions = append(sessions, session)
		}
	}
	if attempted > 0 && len(errs) == attempted {
		return nil, false, errors.Join(errs...)
	}
	return sessions, truncated, nil
}

// listPermissionsMerged merges pending approvals from every engine, then
// filters by session. Partial success mirrors session.list.
func (h *Handler) listPermissionsMerged(ctx context.Context, sessionID string) ([]opencode.PermissionRequest, error) {
	permissions := make([]opencode.PermissionRequest, 0)
	var errs []error
	attempted := 0
	for _, name := range engineOrder {
		backend, ok := h.engines[name]
		if !ok {
			continue
		}
		attempted++
		pending, err := backend.ListPermissions(ctx)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		permissions = append(permissions, pending...)
	}
	if attempted > 0 && len(errs) == attempted {
		return nil, errors.Join(errs...)
	}
	if sessionID == "" {
		return permissions, nil
	}
	filtered := make([]opencode.PermissionRequest, 0, len(permissions))
	for _, permission := range permissions {
		if permission.SessionID == sessionID {
			filtered = append(filtered, permission)
		}
	}
	return filtered, nil
}
