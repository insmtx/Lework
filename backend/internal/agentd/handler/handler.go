// Package handler dispatches control-plane requests to the local opencode
// client and the shared service supervisor. It is the boundary between the
// wire protocol and the concrete OpenCode API, so it validates request params
// and owns prompt idempotency while the runner only moves frames.
package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/insmtx/lework/backend/internal/agentd/engine"
	"github.com/insmtx/lework/backend/internal/agentd/modelconfig"
	"github.com/insmtx/lework/backend/internal/agentd/opencode"
	"github.com/insmtx/lework/backend/internal/agentd/protocol"
	"github.com/insmtx/lework/backend/internal/agentd/supervisor"
	"github.com/insmtx/lework/backend/pkg/messaging"
)

// AgentVersion is reported by node.info. It is a constant in I0 because the
// agent has no build-version injection yet.
const AgentVersion = "0.1.0"

// OpenCodeAPI is the subset of opencode.Client the handler drives. Keeping it
// narrow lets tests replace the HTTP client without a server.
type OpenCodeAPI interface {
	ListSessions(ctx context.Context, directory string) ([]opencode.Session, error)
	ListChildSessions(ctx context.Context, parentID, directory string) ([]opencode.Session, error)
	ListProjects(ctx context.Context) ([]opencode.Project, error)
	ResolveLocation(ctx context.Context, directory string) (opencode.Location, error)
	CreateSession(ctx context.Context, directory string) (opencode.Session, error)
	RenameSession(ctx context.Context, sessionID, title string) error
	DeleteSession(ctx context.Context, sessionID string) error
	Prompt(ctx context.Context, sessionID, text string, skills []opencode.SkillRef) (string, error)
	Command(ctx context.Context, sessionID, name, text string) error
	ListSkills(ctx context.Context, directory string) ([]opencode.Skill, error)
	ListCommands(ctx context.Context, directory string) ([]opencode.Command, error)
	Messages(ctx context.Context, sessionID string, limit int, cursor string) (opencode.MessagePage, error)
	Wait(ctx context.Context, sessionID string) error
	ReplyPermission(ctx context.Context, sessionID, permissionID, decision, message string) error
	ListPermissions(ctx context.Context) ([]opencode.PermissionRequest, error)
	ListForms(ctx context.Context, sessionID string) ([]opencode.FormInfo, error)
	ListLocationForms(ctx context.Context, directory string) ([]opencode.FormInfo, error)
	ReplyForm(ctx context.Context, sessionID, formID, directory string, answer map[string]any) error
	CancelForm(ctx context.Context, sessionID, formID, directory, message string) error

	SessionDiff(ctx context.Context, sessionID, from, to string, context int) ([]opencode.FileDiff, error)
	Interrupt(ctx context.Context, sessionID string, resume bool) (opencode.InterruptResult, error)
	ListFiles(ctx context.Context, directory, path string) ([]opencode.FileInfo, error)
	ReadFile(ctx context.Context, directory, path string, offset, maxBytes int64) (opencode.FileContent, error)

	CreatePersistentTerminal(ctx context.Context, sessionID string, req opencode.CreateTerminalRequest) (opencode.PersistentTerminal, error)
	ConnectPersistentTerminal(ctx context.Context, ptyID string) (*opencode.TerminalConn, error)
	ResizePersistentTerminal(ctx context.Context, ptyID string, size opencode.TerminalSize) error
	ClosePersistentTerminal(ctx context.Context, ptyID string) error

	Health(ctx context.Context) error
	ListProviders(ctx context.Context, directory string) ([]opencode.Provider, error)
	ListModels(ctx context.Context, directory string) ([]opencode.Model, error)
	DefaultModel(ctx context.Context, directory string) (*opencode.Model, error)
	ListSessionModels(ctx context.Context, directory string) (opencode.ModelCatalog, error)
	SelectSessionModel(ctx context.Context, sessionID, providerID, modelID string) error
	ListCredentials(ctx context.Context) ([]opencode.Credential, error)
	CreateCredential(ctx context.Context, in opencode.CredentialInput) (opencode.Credential, error)
	DeleteCredential(ctx context.Context, id string) error
	ListIntegrations(ctx context.Context, directory string) ([]opencode.Integration, error)
	ConfigEntries(ctx context.Context, directory string) ([]opencode.ConfigEntry, error)
	Reload(ctx context.Context) error
}

// SupervisorAPI is the subset of supervisor.Supervisor the handler drives.
type SupervisorAPI interface {
	Ensure(ctx context.Context) (supervisor.Status, error)
	Restart(ctx context.Context) error
	Stop(ctx context.Context) error
	Status() supervisor.Status
}

// SessionListParams are the parameters for session.list. Directory is an
// optional location filter; an empty value lists every session on the node.
// All asks for the collector's wider backfill window; engines that cannot
// page further ignore it and keep the default window.
type SessionListParams struct {
	Directory string `json:"directory"`
	All       bool   `json:"all,omitempty"`
}

// SessionListResult is the session.list response when All is set. Truncated
// reports that the engine still had history after the page bound, so the
// collector can mark its numbers as incomplete.
type SessionListResult struct {
	Sessions  []opencode.Session `json:"sessions"`
	Truncated bool               `json:"truncated"`
}

// SessionChildrenParams are the parameters for session.children. SessionID is
// the parent session whose subagent child sessions are being listed.
type SessionChildrenParams struct {
	SessionID string `json:"session_id"`
	Directory string `json:"directory,omitempty"`
}

// SessionCreateParams are the parameters for session.create. Engine selects
// the backend; empty means OpenCode so existing callers keep working.
type SessionCreateParams struct {
	Directory string `json:"directory"`
	Engine    string `json:"engine,omitempty"`
	// Model 指定新会话的初始模型；为空时沿用引擎默认。
	Model *ModelRefParams `json:"model,omitempty"`
}

// ModelRefParams addresses one model by provider and id.
type ModelRefParams struct {
	ProviderID string `json:"provider_id,omitempty"`
	ModelID    string `json:"model_id"`
}

// ModelListParams are the parameters for model.list. Directory is required so
// the catalog matches the project the new session will run in.
type ModelListParams struct {
	Engine    string `json:"engine,omitempty"`
	Directory string `json:"directory"`
}

// SessionModelParams are the parameters for session.model. The model ref is
// embedded so the wire fields stay flat.
type SessionModelParams struct {
	SessionID string `json:"session_id"`
	ModelRefParams
}

// SessionRenameParams are the parameters for session.rename.
type SessionRenameParams struct {
	SessionID string `json:"session_id"`
	Title     string `json:"title"`
}

// SessionDeleteParams are the parameters for session.delete.
type SessionDeleteParams struct {
	SessionID string `json:"session_id"`
}

// SessionForkParams are the parameters for session.fork. Before is the message
// the new session stops before; empty copies the whole history.
type SessionForkParams struct {
	SessionID string `json:"session_id"`
	Before    string `json:"before,omitempty"`
}

// SessionPromptParams are the parameters for session.prompt. IdempotencyKey is
// mandatory so a control-plane retry cannot submit the same prompt twice.
type SessionPromptParams struct {
	SessionID      string              `json:"session_id"`
	Text           string              `json:"text"`
	IdempotencyKey string              `json:"idempotency_key"`
	Skills         []opencode.SkillRef `json:"skills,omitempty"`
}

// SessionMessagesParams are the parameters for session.messages. Limit is an
// explicit page request passed straight to the engine; zero leaves the paging
// choice to the engine. Cursor points at older history.
type SessionMessagesParams struct {
	SessionID string `json:"session_id"`
	Limit     int    `json:"limit,omitempty"`
	Cursor    string `json:"cursor,omitempty"`
}

// CatalogParams are the parameters for catalog.list. Directory is required:
// skills and commands are Location-scoped and a missing directory would let the
// caller see a different set than the session they are composing for.
type CatalogParams struct {
	Directory string `json:"directory"`
}

// Catalog is the picker payload. Skill bodies are intentionally absent: the
// selector only needs metadata, and forwarding whole skill markdown to the
// browser would be large and unnecessary.
type Catalog struct {
	Skills   []opencode.Skill   `json:"skills"`
	Commands []opencode.Command `json:"commands"`
}

// SessionCommandParams are the parameters for session.command. Text is the
// command argument string and may be empty.
type SessionCommandParams struct {
	SessionID string `json:"session_id"`
	Name      string `json:"name"`
	Text      string `json:"text"`
}

// CommandRunner is implemented by engines that can execute slash commands.
type CommandRunner interface {
	Command(ctx context.Context, sessionID, name, text string) error
}

// PermissionReplyParams are the parameters for permission.reply.
type PermissionReplyParams struct {
	SessionID    string `json:"session_id"`
	PermissionID string `json:"permission_id"`
	Decision     string `json:"decision"`
	Message      string `json:"message"`
}

// PermissionListParams are the parameters for permission.list. An empty
// SessionID means every pending request on the node.
type PermissionListParams struct {
	SessionID string `json:"session_id,omitempty"`
}

// FormListParams are the parameters for form.list.
type FormListParams struct {
	SessionID string `json:"session_id"`
}

// FormGlobalListParams are the parameters for form.global_list. An empty
// Directory enumerates the configured workspace roots and known projects.
type FormGlobalListParams struct {
	Directory string `json:"directory,omitempty"`
}

// FormReplyParams submit one whole form. Directory is only set for global forms.
type FormReplyParams struct {
	SessionID string         `json:"session_id"`
	FormID    string         `json:"form_id"`
	Directory string         `json:"directory,omitempty"`
	Answer    map[string]any `json:"answer"`
}

// FormCancelParams cancel one whole form. Message is optional user feedback.
type FormCancelParams struct {
	SessionID string `json:"session_id"`
	FormID    string `json:"form_id"`
	Directory string `json:"directory,omitempty"`
	Message   string `json:"message,omitempty"`
}

// SessionDiffParams are the parameters for session.diff. Directory is the
// session working directory and is required so the agent can confine the
// request before touching OpenCode.
type SessionDiffParams struct {
	SessionID string `json:"session_id"`
	Directory string `json:"directory"`
	From      string `json:"from,omitempty"`
	To        string `json:"to,omitempty"`
	Context   int    `json:"context,omitempty"`
}

// SessionInterruptParams are the parameters for session.interrupt.
type SessionInterruptParams struct {
	SessionID string `json:"session_id"`
}

// FileListParams are the parameters for file.list. Path is relative to
// Directory and may be empty for the root. Returned entries are relative to
// Path, not to Directory.
type FileListParams struct {
	Directory string `json:"directory"`
	Path      string `json:"path"`
}

// FileReadParams are the parameters for file.read. MaxBytes is capped by the
// handler; callers cannot request an unbounded file body. Offset lets the
// control plane stream large files in chunks.
type FileReadParams struct {
	Directory string `json:"directory"`
	Path      string `json:"path"`
	MaxBytes  int64  `json:"max_bytes,omitempty"`
	Offset    int64  `json:"offset,omitempty"`
}

// maxFileWriteChunkBytes 限制单次 file.write 的解码后大小，控制面按更小的
// 块发送，避免单个请求占用过多内存。
const maxFileWriteChunkBytes = 1 << 20

// FileWriteParams are the parameters for file.write. Path is a single file
// name in the directory root; attachments always land in the project root.
type FileWriteParams struct {
	Directory string `json:"directory"`
	Path      string `json:"path"`
	Offset    int64  `json:"offset"`
	Data      string `json:"data"`
}

// FileWriteResult reports the final name (renamed on collision) and the file
// length written so far, so later chunks reuse the same path.
type FileWriteResult struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// ProjectCreateParams are the parameters for project.create. Name is a single
// directory segment under the node's first workspace root.
type ProjectCreateParams struct {
	Name string `json:"name"`
}

// ProjectCreateResult reports the absolute directory created for a new project.
type ProjectCreateResult struct {
	Canonical string `json:"canonical"`
}

// FileReadResult is the browser-safe projection of a file read. Content is
// text for UTF-8 files and base64 for binary files; Path is always relative.
type FileReadResult struct {
	Path      string `json:"path"`
	Encoding  string `json:"encoding"`
	Content   string `json:"content"`
	Size      int64  `json:"size"`
	Truncated bool   `json:"truncated"`
}

// PTYCreateParams are the parameters for pty.create.
type PTYCreateParams struct {
	SessionID string            `json:"session_id"`
	Directory string            `json:"directory"`
	Cols      int               `json:"cols"`
	Rows      int               `json:"rows"`
	Command   string            `json:"command,omitempty"`
	Args      []string          `json:"args,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
}

// PTYIDParams are the parameters shared by pty.attach and pty.close.
type PTYIDParams struct {
	PTYID string `json:"pty_id"`
}

// PTYWriteParams are the parameters for pty.write. Data is base64 so the
// JSON protocol can carry arbitrary terminal bytes.
type PTYWriteParams struct {
	PTYID string `json:"pty_id"`
	Data  string `json:"data"`
}

// PTYResizeParams are the parameters for pty.resize.
type PTYResizeParams struct {
	PTYID string `json:"pty_id"`
	Cols  int    `json:"cols"`
	Rows  int    `json:"rows"`
}

// NodeInfo is the payload returned by node.info.
type NodeInfo struct {
	NodeName     string `json:"node_name"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	AgentVersion string `json:"agent_version"`
	// WorkspaceRoots are the absolute directories this agent offers as the
	// default workspace. Directories of existing OpenCode projects are also
	// accepted, so a user can pick a project that lives outside these roots.
	WorkspaceRoots []string `json:"workspace_roots"`
	// Engines lists the session backends this node can route to.
	Engines []string `json:"engines"`
}

// ErrUnknownMethod reports a method the handler does not implement. It is a
// sentinel so the runner can map the failure to a stable method_not_found wire
// code without matching message text.
var ErrUnknownMethod = errors.New("agentd: unknown method")

// Handler dispatches one request at a time to the OpenCode API or supervisor.
// It never logs params, so prompt text stays out of agent logs.
type Handler struct {
	opencode OpenCodeAPI
	// openCodeTerminals wraps opencode so terminal callers never touch the raw
	// client and every engine is reached through the same interface.
	openCodeTerminals opencode.TerminalBackend
	supervisor        SupervisorAPI
	idempotency       *idempotencyStore
	pty               *ptyManager
	// stream is the single event pipe shared by PTY and tunnel managers; the
	// runner forwards it to the control plane.
	stream  chan protocol.Event
	tunnels *tunnelManager
	// workspaceRoots confines session.create and file/PTY access when non-empty.
	// Roots come from config.Config.WorkspaceRoots, which Validate already
	// required to be absolute.
	workspaceRoots []string
	// unrestrictedWorkspace disables the workspaceRoots boundary while keeping
	// the roots as defaults for the browser.
	unrestrictedWorkspace bool
	// engines and engineSupers are populated before serving; they need no lock.
	engines      map[string]engine.SessionBackend
	engineSupers map[string]SupervisorAPI
	owners       *ownerCache
	// projectDirs caches the directories OpenCode already serves. A user may
	// explicitly target one of those projects, so they are valid session roots
	// even when they sit outside workspaceRoots.
	projectMu   sync.RWMutex
	projectDirs map[string]struct{}
	// routerSessions tracks the hidden sessions used by task.route so their
	// events and listings never reach the control plane.
	routerMu       sync.Mutex
	routerSessions map[string]struct{}
	// modelStore is the lework-managed OpenCode overlay. managedConfig and
	// attachOnly describe how the agent launched OpenCode: whether it injected
	// OPENCODE_CONFIG, and whether it is borrowing an external instance.
	modelStore        *modelconfig.Store
	managedConfig     bool
	attachOnly        bool
	modelPollInterval time.Duration
	modelPollTimeout  time.Duration
	// modelMu serializes read-modify-write of the overlay. The runner already
	// dispatches one request at a time; the lock keeps a future concurrent
	// caller from interleaving two writes.
	modelMu sync.Mutex
}

// Option customizes a Handler. It exists so workspace confinement could be
// added without changing the two-argument New signature every caller uses.
type Option func(*Handler)

// WithWorkspaceRoots sets the directories the agent offers by default. Existing
// OpenCode projects are still accepted as session roots. An empty list
// preserves the previous pass-through behavior.
func WithWorkspaceRoots(roots ...string) Option {
	return func(h *Handler) {
		h.workspaceRoots = append([]string(nil), roots...)
	}
}

// WithModelConfig attaches the overlay the agent injected via OPENCODE_CONFIG.
// managedConfig and attachOnly tell the settings page whether config writes can
// work at all.
// WithUnrestrictedWorkspace disables workspace_roots confinement; any absolute
// directory is accepted while the roots remain available as UI defaults.
func WithUnrestrictedWorkspace() Option {
	return func(h *Handler) {
		h.unrestrictedWorkspace = true
	}
}

func WithModelConfig(path string, managedConfig, attachOnly bool) Option {
	return func(h *Handler) {
		h.modelStore = modelconfig.New(path)
		h.managedConfig = managedConfig
		h.attachOnly = attachOnly
	}
}

// New builds a handler around the OpenCode client and service supervisor. The
// OpenCode engine is registered by default so existing callers are unchanged.
func New(openCode OpenCodeAPI, service SupervisorAPI, opts ...Option) *Handler {
	stream := make(chan protocol.Event, ptyEventBuffer)
	h := &Handler{
		opencode:          openCode,
		openCodeTerminals: opencode.NewTerminalBackend(openCode),
		supervisor:        service,
		idempotency:       newIdempotencyStore(idempotencyTTL),
		pty:               newPTYManager(stream),
		stream:            stream,
		tunnels:           newTunnelManager(stream),
		engines:           map[string]engine.SessionBackend{engine.OpenCode: openCode},
		engineSupers:      map[string]SupervisorAPI{engine.OpenCode: service},
		owners:            newOwnerCache(maxOwnerEntries),
		routerSessions:    make(map[string]struct{}),
		modelPollInterval: 400 * time.Millisecond,
		modelPollTimeout:  5 * time.Second,
	}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

// StreamEvents returns the terminal output and tunnel byte stream owned by the
// handler. The channel is intentionally never closed: a reconnect reuses the
// same handler, and the runner's context ends the forwarding goroutine.
func (h *Handler) StreamEvents() <-chan protocol.Event {
	return h.stream
}

// ClosePTYs terminates every terminal owned by this handler. It is called when
// the control-plane connection ends so a dropped agent cannot leave shell
// processes behind.
func (h *Handler) ClosePTYs() {
	h.pty.closeAll()
}

// CloseTunnels terminates every preview tunnel, for the same reason as
// ClosePTYs: a dropped control-plane connection must not keep page sockets open.
func (h *Handler) CloseTunnels() {
	h.tunnels.closeAll()
}

// terminalBackend resolves the terminal owner for a session; OpenCode always
// routes through the wrapper so callers never touch the raw client.
func (h *Handler) terminalBackend(sessionID string) (opencode.TerminalBackend, bool) {
	name := h.sessionEngineName(sessionID)
	if name == engine.OpenCode {
		return h.openCodeTerminals, true
	}
	tb, ok := h.engines[name].(opencode.TerminalBackend)
	return tb, ok
}

// Handle executes method with params and returns the value the runner should
// encode as the response result. An unknown method or malformed params yield a
// descriptive error; no prompt text or params are included in error strings.
func (h *Handler) Handle(ctx context.Context, method string, params json.RawMessage) (any, error) {
	switch method {
	case "node.info":
		return h.nodeInfo(), nil

	case "model.snapshot":
		return h.modelSnapshot(ctx)

	case "model.default.set":
		return h.modelDefaultSet(ctx, params)

	case "provider.save":
		return h.providerSave(ctx, params)

	case "provider.delete":
		return h.providerDelete(ctx, params)

	case "credential.save":
		return h.credentialSave(ctx, params)

	case "credential.delete":
		return h.credentialDelete(ctx, params)

	case "opencode.status":
		return h.supervisor.Status(), nil
	case "opencode.start":
		return h.supervisor.Ensure(ctx)
	case "opencode.restart":
		return nil, h.supervisor.Restart(ctx)
	case "opencode.stop":
		return nil, h.supervisor.Stop(ctx)

	case "engine.list":
		return h.listEngineStatuses(), nil
	case "engine.status":
		var p EngineParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		return h.engineStatus(p.Engine)
	case "engine.start":
		var p EngineParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		return h.startEngine(ctx, p.Engine)
	case "engine.restart":
		var p EngineParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		return nil, h.restartEngine(ctx, p.Engine)
	case "engine.stop":
		var p EngineParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		return nil, h.stopEngine(ctx, p.Engine)

	case "project.list":
		projects, err := h.opencode.ListProjects(ctx)
		if err != nil {
			return nil, err
		}
		// 路由用临时目录也会被 OpenCode 记成项目，它不属于用户的项目列表。
		projects = filterRouteCandidates(projects, h.routerDirectory())
		h.rememberProjects(projects)
		return projects, nil

	case "project.create":
		var p ProjectCreateParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		return h.createProject(p)

	case "task.route":
		var p TaskRouteParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		return h.routeTask(ctx, p), nil

	case "session.list":
		var p SessionListParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		if p.Directory != "" {
			if err := h.confineDirectory(ctx, p.Directory); err != nil {
				return nil, err
			}
		}
		sessions, truncated, err := h.listSessionsMerged(ctx, p.Directory, p.All)
		if err != nil {
			return nil, err
		}
		if !p.All {
			return sessions, nil
		}
		return SessionListResult{Sessions: sessions, Truncated: truncated}, nil

	case "session.children":
		var p SessionChildrenParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		parentID := strings.TrimSpace(p.SessionID)
		if parentID == "" {
			return nil, errors.New("session.children: session_id is required")
		}
		// Codex and PI have no child-session tree; return [] instead of an
		// OpenCode call that would 404 on a foreign id.
		if name := h.sessionEngineName(parentID); name == engine.Codex || name == engine.PI {
			return []opencode.Session{}, nil
		}
		if p.Directory != "" {
			if err := h.confineDirectory(ctx, p.Directory); err != nil {
				return nil, err
			}
		}
		if lister, ok := h.sessionEngine(parentID).(ChildSessionLister); ok {
			return lister.ListChildSessions(ctx, parentID)
		}
		return h.opencode.ListChildSessions(ctx, parentID, p.Directory)

	case "session.create":
		var p SessionCreateParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		name := p.Engine
		if name == "" {
			name = engine.OpenCode
		}
		if name != engine.OpenCode && name != engine.DSH && name != engine.PI && name != engine.Codex {
			return nil, fmt.Errorf("session.create: unknown engine %q", name)
		}
		backend, ok := h.engines[name]
		if !ok {
			return nil, fmt.Errorf("session.create: engine %q is not available", name)
		}
		if name != engine.OpenCode && !h.engineRunning(name) {
			return nil, fmt.Errorf("session.create: engine %q is not running: %w", name, ErrEngineNotRunning)
		}
		if err := h.confineDirectory(ctx, p.Directory); err != nil {
			return nil, err
		}
		session, err := backend.CreateSession(ctx, p.Directory)
		if err != nil {
			return nil, err
		}
		if session.Engine == "" {
			session.Engine = name
		}
		h.owners.put(session.ID, name)
		if p.Model != nil && p.Model.ModelID != "" {
			if err := backend.SelectSessionModel(ctx, session.ID, p.Model.ProviderID, p.Model.ModelID); err != nil {
				return nil, fmt.Errorf("session.create: select model: %w", err)
			}
			session.Model = &opencode.ModelRef{ProviderID: p.Model.ProviderID, ID: p.Model.ModelID}
		}
		return session, nil

	case "session.model":
		var p SessionModelParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		if p.SessionID == "" {
			return nil, errors.New("session.model: session_id is required")
		}
		if p.ModelID == "" {
			return nil, errors.New("session.model: model_id is required")
		}
		if err := h.sessionEngine(p.SessionID).SelectSessionModel(ctx, p.SessionID, p.ProviderID, p.ModelID); err != nil {
			return nil, err
		}
		return opencode.ModelRef{ProviderID: p.ProviderID, ID: p.ModelID}, nil

	case "session.rename":
		var p SessionRenameParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		title := strings.TrimSpace(p.Title)
		if p.SessionID == "" {
			return nil, errors.New("session.rename: session_id is required")
		}
		if title == "" {
			return nil, errors.New("session.rename: title is required")
		}
		return nil, h.sessionEngine(p.SessionID).RenameSession(ctx, p.SessionID, title)

	case "session.delete":
		var p SessionDeleteParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		if p.SessionID == "" {
			return nil, errors.New("session.delete: session_id is required")
		}
		return nil, h.sessionEngine(p.SessionID).DeleteSession(ctx, p.SessionID)

	case "session.fork":
		var p SessionForkParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		if p.SessionID == "" {
			return nil, errors.New("session.fork: session_id is required")
		}
		// 只有 OpenCode 有分叉能力；dsh/pi/codex 显式拒绝，避免调用到错的引擎。
		if h.sessionEngineName(p.SessionID) != engine.OpenCode {
			return nil, errors.New("session.fork: engine does not support fork")
		}
		forker, ok := h.sessionEngine(p.SessionID).(SessionForker)
		if !ok {
			return nil, errors.New("session.fork: engine does not support fork")
		}
		session, err := forker.ForkSession(ctx, p.SessionID, strings.TrimSpace(p.Before))
		if err != nil {
			return nil, err
		}
		if session.Engine == "" {
			session.Engine = engine.OpenCode
		}
		h.owners.put(session.ID, engine.OpenCode)
		return session, nil

	case "session.prompt":
		return h.prompt(ctx, params)

	case "catalog.list":
		var p CatalogParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		if strings.TrimSpace(p.Directory) == "" {
			return nil, errors.New("catalog.list: directory is required")
		}
		if err := h.confineDirectory(ctx, p.Directory); err != nil {
			return nil, err
		}
		return h.listCatalog(ctx, p.Directory)

	case "command.list":
		var p CommandListParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		return h.commandList(ctx, p)
	case "command.save":
		var p CommandSaveParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		return h.commandSave(ctx, p)
	case "command.delete":
		var p CommandDeleteParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		return h.commandDelete(ctx, p)

	case "model.list":
		var p ModelListParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		if strings.TrimSpace(p.Directory) == "" {
			return nil, errors.New("model.list: directory is required")
		}
		name := p.Engine
		if name == "" {
			name = engine.OpenCode
		}
		backend, ok := h.engines[name]
		if !ok {
			return nil, fmt.Errorf("model.list: engine %q is not available", name)
		}
		if name != engine.OpenCode && !h.engineRunning(name) {
			return nil, fmt.Errorf("model.list: engine %q is not running: %w", name, ErrEngineNotRunning)
		}
		// 只有 OpenCode 按目录读取配置；codex/dsh 的模型目录与目录无关，
		// 再按 workspace_roots 拒绝一次只会挡住可用的模型列表。
		if name == engine.OpenCode {
			if err := h.confineDirectory(ctx, p.Directory); err != nil {
				return nil, err
			}
		}
		return backend.ListSessionModels(ctx, p.Directory)

	case "session.command":
		var p SessionCommandParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		if strings.TrimSpace(p.SessionID) == "" || strings.TrimSpace(p.Name) == "" {
			return nil, errors.New("session.command: session_id and name are required")
		}
		if runner, ok := h.sessionEngine(p.SessionID).(CommandRunner); ok {
			return nil, runner.Command(ctx, p.SessionID, p.Name, p.Text)
		}
		return nil, errors.New("session.command: engine does not support commands")

	case "session.messages":
		var p SessionMessagesParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		if p.Limit <= 0 {
			p.Limit = messaging.SessionMessageDefaultLimit
		}
		return h.sessionEngine(p.SessionID).Messages(ctx, p.SessionID, p.Limit, p.Cursor)

	case "session.diff":
		return h.sessionDiff(ctx, params)
	case "session.interrupt":
		var p SessionInterruptParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		if p.SessionID == "" {
			return nil, errors.New("session.interrupt: session_id is required")
		}
		return h.sessionEngine(p.SessionID).Interrupt(ctx, p.SessionID, false)

	case "file.list":
		return h.listFiles(ctx, params)
	case "file.read":
		return h.readFile(ctx, params)
	case "file.write":
		return h.writeFile(ctx, params)

	case "pty.create":
		return h.createPTY(ctx, params)
	case "pty.attach":
		return h.attachPTY(params)
	case "pty.write":
		return h.writePTY(ctx, params)
	case "pty.resize":
		return h.resizePTY(ctx, params)
	case "pty.close":
		return h.closePTY(params)

	case "tunnel.open":
		return h.openTunnel(params)
	case "tunnel.write":
		return h.writeTunnel(params)
	case "tunnel.close":
		return h.closeTunnel(params)

	case "form.list":
		var p FormListParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		if p.SessionID == "" {
			return nil, errors.New("form.list: session_id is required")
		}
		if h.sessionEngineName(p.SessionID) == engine.Codex {
			return []opencode.FormInfo{}, nil
		}
		if lister, ok := h.sessionEngine(p.SessionID).(FormLister); ok {
			return lister.ListForms(ctx, p.SessionID)
		}
		return h.opencode.ListForms(ctx, p.SessionID)

	case "form.global_list":
		var p FormGlobalListParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		forms, err := h.listGlobalFormsMerged(ctx, p.Directory)
		if err != nil {
			return nil, err
		}
		return forms, nil

	case "form.reply":
		var p FormReplyParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		if p.SessionID == "" || p.FormID == "" {
			return nil, errors.New("form.reply: session_id and form_id are required")
		}
		if err := validateFormAnswer(p.Answer); err != nil {
			return nil, err
		}
		if replier, ok := h.sessionEngine(p.SessionID).(FormReplier); ok {
			return nil, replier.ReplyForm(ctx, p.SessionID, p.FormID, p.Directory, p.Answer)
		}
		return nil, h.opencode.ReplyForm(ctx, p.SessionID, p.FormID, p.Directory, p.Answer)

	case "form.cancel":
		var p FormCancelParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		if p.SessionID == "" || p.FormID == "" {
			return nil, errors.New("form.cancel: session_id and form_id are required")
		}
		if h.sessionEngineName(p.SessionID) != engine.OpenCode {
			return nil, ErrEngineUnsupported
		}
		return nil, h.opencode.CancelForm(ctx, p.SessionID, p.FormID, p.Directory, p.Message)

	case "permission.reply":
		var p PermissionReplyParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		if err := validatePermissionDecision(p.Decision); err != nil {
			return nil, err
		}
		return nil, h.sessionEngine(p.SessionID).ReplyPermission(
			ctx, p.SessionID, p.PermissionID, p.Decision, p.Message)

	case "permission.list":
		var p PermissionListParams
		if err := decodeParams(method, params, &p); err != nil {
			return nil, err
		}
		return h.listPermissions(ctx, p.SessionID)

	default:
		return nil, fmt.Errorf("%w %q", ErrUnknownMethod, method)
	}
}

// listPermissions filters the node-wide snapshot by session so the browser
// can reconcile one session without seeing approvals from other worktrees.
func (h *Handler) listPermissions(ctx context.Context, sessionID string) ([]opencode.PermissionRequest, error) {
	return h.listPermissionsMerged(ctx, sessionID)
}

// validatePermissionDecision keeps the OpenCode enum at the protocol edge;
// forwarding an unknown value would surface as an opaque 400 from the server.
func validatePermissionDecision(decision string) error {
	switch decision {
	case "once", "always", "reject":
		return nil
	default:
		return fmt.Errorf("permission.reply: decision must be once, always or reject")
	}
}

// prompt admits text idempotently: a retry with the same session and
// idempotency key returns the first receipt without calling opencode again,
// and concurrent retries share one in-flight admission.
func (h *Handler) prompt(ctx context.Context, params json.RawMessage) (any, error) {
	var p SessionPromptParams
	if err := decodeParams("session.prompt", params, &p); err != nil {
		return nil, err
	}
	if p.IdempotencyKey == "" {
		return nil, errors.New("idempotency_key is required")
	}

	key := p.SessionID + "\x00" + p.IdempotencyKey
	backend := h.sessionEngine(p.SessionID)
	receipt, err := h.idempotency.do(ctx, key, func(admitCtx context.Context) (string, error) {
		return backend.Prompt(admitCtx, p.SessionID, p.Text, p.Skills)
	})
	if err != nil {
		// Failures are deliberately not cached: the control plane may retry
		// the same key, and only a successful admission is safe to replay.
		return nil, err
	}
	return receipt, nil
}

// sessionDiff returns the OpenCode turn diff after enforcing the workspace
// boundary. OpenCode itself does not accept a directory for this endpoint, so
// Directory is validated here rather than forwarded.
func (h *Handler) sessionDiff(ctx context.Context, params json.RawMessage) (any, error) {
	var p SessionDiffParams
	if err := decodeParams("session.diff", params, &p); err != nil {
		return nil, err
	}
	if p.SessionID == "" {
		return nil, errors.New("session.diff: session_id is required")
	}
	if p.Directory == "" {
		return nil, errors.New("session.diff: directory is required")
	}
	if err := h.confineDirectory(ctx, p.Directory); err != nil {
		return nil, err
	}
	return h.sessionEngine(p.SessionID).SessionDiff(ctx, p.SessionID, p.From, p.To, p.Context)
}

// listFiles confines the requested directory/path and returns direct children.
func (h *Handler) listFiles(ctx context.Context, params json.RawMessage) (any, error) {
	var p FileListParams
	if err := decodeParams("file.list", params, &p); err != nil {
		return nil, err
	}
	if p.Directory == "" {
		return nil, errors.New("file.list: directory is required")
	}
	if err := h.confineDirectory(ctx, p.Directory); err != nil {
		return nil, err
	}
	root, err := filepath.Abs(p.Directory)
	if err != nil {
		return nil, fmt.Errorf("file.list: resolve directory: %w", err)
	}
	target, err := h.confinePath(ctx, root, p.Path)
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return nil, fmt.Errorf("file.list: resolve relative path: %w", err)
	}
	if rel == "." {
		rel = ""
	}
	files, err := h.opencode.ListFiles(ctx, root, filepath.ToSlash(rel))
	if err != nil {
		return nil, err
	}
	// OpenCode 返回的条目路径相对 location 根，而不是相对本次请求的 path；
	// 转成相对 path，客户端才能直接把它拼到当前目录后面。Windows 节点上
	// OpenCode 用反斜杠返回路径和目录尾分隔符，必须统一成 / 后再裁剪。
	prefix := filepath.ToSlash(rel)
	if prefix != "" {
		prefix += "/"
	}
	for i := range files {
		files[i].Path = strings.ReplaceAll(files[i].Path, "\\", "/")
		files[i].Path = strings.TrimPrefix(files[i].Path, prefix)
	}
	return files, nil
}

// readFile confines the requested file and projects it into a JSON-safe result.
// The cap bounds one read response; callers page through larger files.
func (h *Handler) readFile(ctx context.Context, params json.RawMessage) (any, error) {
	var p FileReadParams
	if err := decodeParams("file.read", params, &p); err != nil {
		return nil, err
	}
	if p.Directory == "" {
		return nil, errors.New("file.read: directory is required")
	}
	if err := h.confineDirectory(ctx, p.Directory); err != nil {
		return nil, err
	}
	if strings.TrimSpace(p.Path) == "" {
		return nil, errors.New("file.read: path is required")
	}
	if p.Offset < 0 {
		return nil, errors.New("file.read: offset must not be negative")
	}

	root, err := filepath.Abs(p.Directory)
	if err != nil {
		return nil, fmt.Errorf("file.read: resolve directory: %w", err)
	}
	target, err := h.confinePath(ctx, root, p.Path)
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return nil, fmt.Errorf("file.read: resolve relative path: %w", err)
	}

	const maxFileBytes = 1 << 20
	maxBytes := p.MaxBytes
	if maxBytes <= 0 || maxBytes > maxFileBytes {
		maxBytes = maxFileBytes
	}

	content, err := h.opencode.ReadFile(ctx, root, filepath.ToSlash(rel), p.Offset, maxBytes)
	if err != nil {
		return nil, err
	}

	// 截断点可能落在多字节字符中间：末尾最多 3 个不完整字节只影响编码判断，
	// 去掉后仍按文本展示，否则中文文档会被误判成二进制。
	data := content.Data
	if content.Truncated {
		data = trimPartialRune(data)
	}
	encoding := "base64"
	encoded := base64.StdEncoding.EncodeToString(content.Data)
	if utf8.Valid(data) && !bytes.ContainsRune(data, '\x00') {
		encoding = "utf-8"
		encoded = string(data)
	}
	return FileReadResult{
		Path:      filepath.ToSlash(rel),
		Encoding:  encoding,
		Content:   encoded,
		Size:      content.Size,
		Truncated: content.Truncated,
	}, nil
}

// writeFile writes one chunk at offset. The first chunk creates the file and
// resolves a name collision instead of overwriting an existing project file.
func (h *Handler) writeFile(ctx context.Context, params json.RawMessage) (any, error) {
	var p FileWriteParams
	if err := decodeParams("file.write", params, &p); err != nil {
		return nil, err
	}
	if p.Directory == "" {
		return nil, errors.New("file.write: directory is required")
	}
	if err := h.confineDirectory(ctx, p.Directory); err != nil {
		return nil, err
	}
	if err := validateFileName(p.Path); err != nil {
		return nil, fmt.Errorf("file.write: %w", err)
	}
	if p.Offset < 0 {
		return nil, errors.New("file.write: offset must not be negative")
	}
	data, err := base64.StdEncoding.DecodeString(p.Data)
	if err != nil {
		return nil, fmt.Errorf("file.write: decode data: %w", err)
	}
	if len(data) > maxFileWriteChunkBytes {
		return nil, fmt.Errorf("file.write: chunk exceeds %d bytes", maxFileWriteChunkBytes)
	}
	root, err := filepath.Abs(p.Directory)
	if err != nil {
		return nil, fmt.Errorf("file.write: resolve directory: %w", err)
	}

	if p.Offset == 0 {
		f, name, err := createFileNoClobber(root, p.Path)
		if err != nil {
			return nil, err
		}
		if _, err := f.Write(data); err != nil {
			_ = f.Close()
			return nil, fmt.Errorf("file.write: write %s: %w", name, err)
		}
		if err := f.Truncate(int64(len(data))); err != nil {
			_ = f.Close()
			return nil, fmt.Errorf("file.write: truncate %s: %w", name, err)
		}
		if err := f.Close(); err != nil {
			return nil, fmt.Errorf("file.write: close %s: %w", name, err)
		}
		return FileWriteResult{Path: name, Size: int64(len(data))}, nil
	}

	target := filepath.Join(root, p.Path)
	info, err := os.Lstat(target)
	if err != nil {
		return nil, fmt.Errorf("file.write: %w", err)
	}
	// 追加块只写已由首块创建的文件；目标被换成符号链接时拒绝，避免写到工作区外。
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("file.write: refusing to write through a symlink")
	}
	f, err := os.OpenFile(target, os.O_WRONLY, 0)
	if err != nil {
		return nil, fmt.Errorf("file.write: open %s: %w", p.Path, err)
	}
	defer f.Close()
	if _, err := f.Seek(p.Offset, io.SeekStart); err != nil {
		return nil, fmt.Errorf("file.write: seek %s: %w", p.Path, err)
	}
	if _, err := f.Write(data); err != nil {
		return nil, fmt.Errorf("file.write: write %s: %w", p.Path, err)
	}
	// 重传更长的旧文件时截掉尾部，文件长度始终等于已发送的字节数。
	if err := f.Truncate(p.Offset + int64(len(data))); err != nil {
		return nil, fmt.Errorf("file.write: truncate %s: %w", p.Path, err)
	}
	return FileWriteResult{Path: filepath.ToSlash(p.Path), Size: p.Offset + int64(len(data))}, nil
}

// validateFileName keeps uploads in the directory root: a single segment means
// the parent is always the confined directory, never a symlinked subdirectory.
func validateFileName(name string) error {
	if name == "" {
		return errors.New("path is required")
	}
	if name == "." || name == ".." {
		return errors.New("path must be a file name")
	}
	if strings.ContainsAny(name, "/\\\x00") || filepath.Base(name) != name {
		return errors.New("path must not contain separators")
	}
	return nil
}

// createFileNoClobber creates name or the first free "stem (n)ext" variant.
func createFileNoClobber(root, name string) (*os.File, string, error) {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for n := 0; n < 100; n++ {
		candidate := name
		if n > 0 {
			candidate = fmt.Sprintf("%s (%d)%s", stem, n, ext)
		}
		f, err := os.OpenFile(filepath.Join(root, candidate), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			return f, filepath.ToSlash(candidate), nil
		}
		if !os.IsExist(err) {
			return nil, "", fmt.Errorf("file.write: create %s: %w", candidate, err)
		}
	}
	return nil, "", errors.New("file.write: too many files with the same name")
}

// trimPartialRune 去掉末尾不完整的 UTF-8 字符，最多 4 个字节。
func trimPartialRune(data []byte) []byte {
	for i := 1; i <= utf8.UTFMax && i <= len(data); i++ {
		if utf8.RuneStart(data[len(data)-i]) {
			if !utf8.FullRune(data[len(data)-i:]) {
				return data[:len(data)-i]
			}
			return data
		}
	}
	return data
}

// createPTY starts a session-scoped terminal. Cwd is the session directory, so
// it must be inside workspace_roots before any process is spawned.
func (h *Handler) createPTY(ctx context.Context, params json.RawMessage) (any, error) {
	var p PTYCreateParams
	if err := decodeParams("pty.create", params, &p); err != nil {
		return nil, err
	}
	if p.SessionID == "" {
		return nil, errors.New("pty.create: session_id is required")
	}
	// Resolve the owner before confinement touches OpenCode. Codex has no
	// TerminalBackend, so it and any engine without one fail here.
	backend, ok := h.terminalBackend(p.SessionID)
	if !ok {
		return nil, ErrEngineUnsupported
	}
	if p.Directory == "" {
		return nil, errors.New("pty.create: directory is required")
	}
	if err := h.confineDirectory(ctx, p.Directory); err != nil {
		return nil, err
	}
	cwd, err := filepath.Abs(p.Directory)
	if err != nil {
		return nil, fmt.Errorf("pty.create: resolve directory: %w", err)
	}

	if p.Cols <= 0 {
		p.Cols = 80
	}
	if p.Rows <= 0 {
		p.Rows = 24
	}
	if err := validatePTYSize(p.Cols, p.Rows); err != nil {
		return nil, err
	}
	command := p.Command
	if command == "" {
		command = os.Getenv("SHELL")
		if command == "" {
			command = "/bin/sh"
		}
	}
	args := p.Args
	if args == nil {
		args = []string{}
	}
	env := p.Env
	if env == nil {
		env = map[string]string{}
	}

	terminal, err := backend.CreateTerminal(ctx, p.SessionID, opencode.CreateTerminalRequest{
		Command: command,
		Args:    args,
		Cwd:     cwd,
		Title:   "Lework Terminal",
		Env:     env,
		Size:    opencode.TerminalSize{Cols: p.Cols, Rows: p.Rows},
	})
	if err != nil {
		return nil, err
	}
	if terminal.ID == "" {
		return nil, errors.New("pty.create: backend returned an empty terminal id")
	}
	h.pty.add(&terminalSession{
		id:        terminal.ID,
		sessionID: p.SessionID,
		cols:      p.Cols,
		rows:      p.Rows,
		backend:   backend,
	})
	return terminal, nil
}

// attachPTY starts the output pump once. Attaching an already-running terminal
// is idempotent so a reconnect can subscribe to the same output stream.
func (h *Handler) attachPTY(params json.RawMessage) (any, error) {
	var p PTYIDParams
	if err := decodeParams("pty.attach", params, &p); err != nil {
		return nil, err
	}
	if p.PTYID == "" {
		return nil, errors.New("pty.attach: pty_id is required")
	}
	if err := h.pty.attach(p.PTYID); err != nil {
		return nil, err
	}
	return struct {
		Attached bool `json:"attached"`
	}{Attached: true}, nil
}

// writePTY decodes base64 terminal input and forwards it to the owning backend.
func (h *Handler) writePTY(ctx context.Context, params json.RawMessage) (any, error) {
	var p PTYWriteParams
	if err := decodeParams("pty.write", params, &p); err != nil {
		return nil, err
	}
	if p.PTYID == "" {
		return nil, errors.New("pty.write: pty_id is required")
	}
	data, err := base64.StdEncoding.DecodeString(p.Data)
	if err != nil {
		return nil, fmt.Errorf("pty.write: decode data: %w", err)
	}
	if len(data) > 64<<10 {
		return nil, errors.New("pty.write: data exceeds 64 KiB")
	}
	if err := h.pty.write(ctx, p.PTYID, data); err != nil {
		return nil, err
	}
	return nil, nil
}

// resizePTY validates and forwards a terminal viewport change.
func (h *Handler) resizePTY(ctx context.Context, params json.RawMessage) (any, error) {
	var p PTYResizeParams
	if err := decodeParams("pty.resize", params, &p); err != nil {
		return nil, err
	}
	if p.PTYID == "" {
		return nil, errors.New("pty.resize: pty_id is required")
	}
	if err := validatePTYSize(p.Cols, p.Rows); err != nil {
		return nil, err
	}
	if err := h.pty.resize(ctx, p.PTYID, p.Cols, p.Rows); err != nil {
		return nil, err
	}
	return nil, nil
}

// closePTY terminates a terminal. A missing ID is a successful no-op.
func (h *Handler) closePTY(params json.RawMessage) (any, error) {
	var p PTYIDParams
	if err := decodeParams("pty.close", params, &p); err != nil {
		return nil, err
	}
	if p.PTYID == "" {
		return nil, errors.New("pty.close: pty_id is required")
	}
	h.pty.close(p.PTYID)
	return nil, nil
}

// validatePTYSize keeps column/row values inside the two-byte protocol range
// used by OpenCode's input_protocol=1 frames.
func validatePTYSize(cols, rows int) error {
	if cols < 1 || cols > 1000 || rows < 1 || rows > 1000 {
		return fmt.Errorf("invalid terminal size %dx%d", cols, rows)
	}
	return nil
}

// createProject makes a new empty directory under the first workspace root.
//
// A project is just a directory in this system: OpenCode registers it on the
// first session, so this handler only creates the folder and never asks
// OpenCode to do anything. Creating under the root (instead of an arbitrary
// parent) keeps nested directories from silently joining an existing repo.
func (h *Handler) createProject(p ProjectCreateParams) (ProjectCreateResult, error) {
	name := strings.TrimSpace(p.Name)
	if err := validateProjectName(name); err != nil {
		return ProjectCreateResult{}, err
	}
	if len(h.workspaceRoots) == 0 {
		return ProjectCreateResult{}, errors.New("project.create: no workspace root configured")
	}

	root, err := filepath.Abs(h.workspaceRoots[0])
	if err != nil {
		return ProjectCreateResult{}, fmt.Errorf("project.create: resolve workspace root: %w", err)
	}
	target := filepath.Join(root, name)
	if !pathWithin(root, target) {
		return ProjectCreateResult{}, errors.New("project.create: name escapes the workspace root")
	}
	if err := os.Mkdir(target, 0o755); err != nil {
		if errors.Is(err, os.ErrExist) {
			return ProjectCreateResult{}, errors.New("project.create: directory already exists")
		}
		return ProjectCreateResult{}, fmt.Errorf("project.create: create directory: %w", err)
	}
	return ProjectCreateResult{Canonical: target}, nil
}

// validateProjectName enforces the single-segment rule the browser also checks.
// The agent repeats it because a browser is not a trust boundary.
func validateProjectName(name string) error {
	switch {
	case name == "":
		return errors.New("project.create: name is required")
	case name == "." || name == "..":
		return errors.New("project.create: name must not be . or ..")
	case strings.HasPrefix(name, "."):
		return errors.New("project.create: name must not start with .")
	case strings.ContainsAny(name, `/\`):
		return errors.New("project.create: name must not contain path separators")
	case utf8.RuneCountInString(name) > 64:
		return errors.New("project.create: name is too long")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return errors.New("project.create: name must not contain control characters")
		}
	}
	return nil
}

// confineDirectory enforces the directory boundary. It returns no error when no
// roots are configured, preserving the I0 pass-through behavior.
func (h *Handler) confineDirectory(ctx context.Context, directory string) error {
	if h.unrestrictedWorkspace || len(h.workspaceRoots) == 0 {
		return nil
	}
	if directory == "" {
		return errors.New("directory is required when workspace_roots is configured")
	}
	_, err := h.resolveWorkspaceDirectory(ctx, directory)
	return err
}

// resolveWorkspaceDirectory resolves directory and verifies it is inside one
// configured root or is an existing OpenCode project. Symlinks are compared
// after EvalSymlinks so a link inside a root cannot redirect a file or PTY
// operation outside it.
func (h *Handler) resolveWorkspaceDirectory(ctx context.Context, directory string) (string, error) {
	abs, err := filepath.Abs(directory)
	if err != nil {
		return "", fmt.Errorf("resolve directory: %w", err)
	}
	if h.unrestrictedWorkspace || len(h.workspaceRoots) == 0 {
		return abs, nil
	}
	if h.insideWorkspaceRoot(abs) || h.insideKnownProject(abs) {
		return abs, nil
	}

	// The cache may predate this project (e.g. it was created after the last
	// project.list), so refresh once before rejecting an explicit selection.
	if projects, listErr := h.opencode.ListProjects(ctx); listErr == nil {
		h.rememberProjects(projects)
		if h.insideKnownProject(abs) {
			return abs, nil
		}
	}

	// 既不在 roots 也不是已知项目时，让 OpenCode 解析目录属于哪个项目：
	// git worktree 会解析回主仓库，因此同项目的 worktree 也放行。
	if location, locErr := h.opencode.ResolveLocation(ctx, abs); locErr == nil {
		canonical := location.Project.Canonical
		if h.insideWorkspaceRoot(canonical) || h.insideKnownProject(canonical) {
			h.rememberProjectDir(abs)
			return abs, nil
		}
	}
	return "", errors.New("directory is outside workspace_roots")
}

// insideWorkspaceRoot reports whether abs is one of the configured roots or a
// descendant of one.
func (h *Handler) insideWorkspaceRoot(abs string) bool {
	resolvedTarget := resolvePath(abs)
	for _, root := range h.workspaceRoots {
		if pathWithin(resolvePath(root), resolvedTarget) {
			return true
		}
	}
	return false
}

// rememberProjects refreshes the directories OpenCode already serves. Their
// subdirectories are accepted too, so sessions created below a project root
// keep working; the project's parent is never opened.
func (h *Handler) rememberProjects(projects []opencode.Project) {
	dirs := make(map[string]struct{}, len(projects))
	for _, project := range projects {
		if project.Canonical == "" {
			continue
		}
		dirs[resolvePath(project.Canonical)] = struct{}{}
	}
	h.projectMu.Lock()
	h.projectDirs = dirs
	h.projectMu.Unlock()
}

// rememberProjectDir caches a directory OpenCode resolved to an authorized
// project (a worktree, for example) so later file and PTY calls skip the lookup.
func (h *Handler) rememberProjectDir(directory string) {
	h.projectMu.Lock()
	h.projectDirs[resolvePath(directory)] = struct{}{}
	h.projectMu.Unlock()
}

// insideKnownProject reports whether abs is a cached OpenCode project or a path
// below one. OpenCode creates sessions in project subdirectories, so descendants
// must stay valid; access never widens to the project's parent.
func (h *Handler) insideKnownProject(abs string) bool {
	resolved := resolvePath(abs)
	h.projectMu.RLock()
	defer h.projectMu.RUnlock()
	for dir := range h.projectDirs {
		if pathWithin(dir, resolved) {
			return true
		}
	}
	return false
}

// resolvePath returns an absolute, symlink-resolved path. It falls back to the
// lexical value when the path does not exist yet.
func resolvePath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	if evaluated, evalErr := filepath.EvalSymlinks(abs); evalErr == nil {
		return evaluated
	}
	return abs
}

// confinePath resolves path relative to root and rejects lexical escapes and
// symlinks whose target resolves outside root.
func (h *Handler) confinePath(ctx context.Context, root, path string) (string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolve root: %w", err)
	}
	if !h.unrestrictedWorkspace && len(h.workspaceRoots) > 0 {
		if _, err := h.resolveWorkspaceDirectory(ctx, absRoot); err != nil {
			return "", err
		}
	}

	target := filepath.Clean(path)
	if !filepath.IsAbs(target) {
		target = filepath.Join(absRoot, target)
	}
	if !pathWithin(absRoot, target) {
		return "", errors.New("path is outside the workspace directory")
	}

	resolvedRoot := absRoot
	if evaluated, evalErr := filepath.EvalSymlinks(absRoot); evalErr == nil {
		resolvedRoot = evaluated
	}
	if evaluated, evalErr := filepath.EvalSymlinks(target); evalErr == nil {
		if !pathWithin(resolvedRoot, evaluated) {
			return "", errors.New("path resolves outside the workspace directory")
		}
	}
	return target, nil
}

// pathWithin reports whether target is root or a descendant of root.
func pathWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || !escapesRoot(rel)
}

// escapesRoot reports whether a filepath.Rel result points above the root. Rel
// returns ".." or a "../..." prefix for a parent, and an absolute path only on
// platforms where the two paths cannot be expressed relatively.
func escapesRoot(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel)
}

// catalogSettleInterval/Attempts bound the wait for OpenCode's asynchronous
// location registration: a directory opened for the first time (a new worktree,
// a project subdirectory, a fresh clone) reports only part of its catalog on the
// first read and fills in shortly after. Two identical reads mean it settled.
const (
	catalogSettleInterval = 150 * time.Millisecond
	catalogSettleAttempts = 4
)

// listCatalog reads skills and commands until two consecutive reads agree.
func (h *Handler) listCatalog(ctx context.Context, directory string) (Catalog, error) {
	var previous, current Catalog
	for attempt := 0; attempt < catalogSettleAttempts; attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(catalogSettleInterval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return current, nil
			case <-timer.C:
			}
		}
		// 两个目录接口互不依赖：旧服务缺其中一个时仍让另一组可用。
		skills, skillErr := h.opencode.ListSkills(ctx, directory)
		commands, commandErr := h.opencode.ListCommands(ctx, directory)
		if skillErr != nil && commandErr != nil {
			return Catalog{}, fmt.Errorf("catalog.list: %w", commandErr)
		}
		// 显式给空切片：nil 会被编码成 JSON null，而浏览器与移动端按数组处理。
		if skills == nil {
			skills = []opencode.Skill{}
		}
		if commands == nil {
			commands = []opencode.Command{}
		}
		current = Catalog{Skills: skills, Commands: commands}
		if attempt > 0 &&
			slices.Equal(previous.Skills, current.Skills) &&
			slices.Equal(previous.Commands, current.Commands) {
			return current, nil
		}
		previous = current
	}
	return current, nil
}

// nodeInfo reports the static node identity used during registration.
func (h *Handler) nodeInfo() NodeInfo {
	roots := append([]string{}, h.workspaceRoots...)
	return NodeInfo{
		NodeName:       nodeName(),
		OS:             runtime.GOOS,
		Arch:           runtime.GOARCH,
		AgentVersion:   AgentVersion,
		WorkspaceRoots: roots,
		Engines:        h.engineNames(),
	}
}

// nodeName falls back to "unknown" so node.info cannot fail on a host without
// a resolvable hostname.
func nodeName() string {
	name, err := os.Hostname()
	if err != nil || name == "" {
		return "unknown"
	}
	return name
}

// decodeParams unmarshals params into out. An absent body is accepted so
// parameterless methods can omit it; the method name is included in the error
// while the raw params are not.
func decodeParams(method string, params json.RawMessage, out any) error {
	if len(params) == 0 {
		return nil
	}
	if err := json.Unmarshal(params, out); err != nil {
		return fmt.Errorf("decode %s params: %w", method, err)
	}
	return nil
}

// validateFormAnswer 只放行 JSON 标量与字符串数组；answer 会原样转给
// OpenCode，不能让任意嵌套对象穿过协议边界。
func validateFormAnswer(answer map[string]any) error {
	if len(answer) == 0 {
		return errors.New("form.reply: answer is required")
	}
	for key, value := range answer {
		switch typed := value.(type) {
		case string, bool, float64, json.Number:
		case []any:
			for _, item := range typed {
				if _, ok := item.(string); !ok {
					return fmt.Errorf("form.reply: answer %q must be a string, boolean, number or string array", key)
				}
			}
		default:
			return fmt.Errorf("form.reply: answer %q must be a string, boolean, number or string array", key)
		}
	}
	return nil
}

// listGlobalForms 按目录枚举位置级表单。明确的 directory 先做边界校验；
// 未指定时枚举 workspace roots 与已知项目目录，单个目录失败只跳过。
func (h *Handler) listGlobalForms(ctx context.Context, directory string) ([]opencode.FormInfo, error) {
	if directory != "" {
		if err := h.confineDirectory(ctx, directory); err != nil {
			return nil, err
		}
		return h.listGlobalFormsIn(ctx, []string{resolvePath(directory)}), nil
	}
	return h.listGlobalFormsIn(ctx, h.formDirectories()), nil
}

// listGlobalFormsMerged 先取 OpenCode 的基础列表，再叠加其他引擎的位置级表单。
// 单个引擎失败只跳过它；只有全部失败且结果为空时才返回合并错误，
// 避免 dsh 的表单因为 OpenCode 故障被丢弃。
func (h *Handler) listGlobalFormsMerged(ctx context.Context, directory string) ([]opencode.FormInfo, error) {
	base, err := h.listGlobalForms(ctx, directory)
	if err != nil {
		return nil, err
	}
	// 与 OpenCode 基础列表使用同一份解析后的目录；空目录保留“列出全部”语义。
	resolved := ""
	if directory != "" {
		resolved = resolvePath(directory)
	}
	out := base
	seen := make(map[string]struct{}, len(base))
	for _, form := range base {
		seen[formKey(resolved, form)] = struct{}{}
	}

	var errs []error
	attempted := 0
	for _, name := range engineOrder {
		if name == engine.OpenCode {
			continue
		}
		backend, ok := h.engines[name]
		if !ok {
			continue
		}
		lister, ok := backend.(GlobalFormLister)
		if !ok {
			continue
		}
		attempted++
		forms, err := lister.ListGlobalForms(ctx, resolved)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		for _, form := range forms {
			key := formKey(resolved, form)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, form)
		}
	}
	if len(out) == 0 && attempted > 0 && len(errs) == attempted {
		return nil, errors.Join(errs...)
	}
	return out, nil
}

// formKey 用目录和 id 定位一张表单；未带目录的结果回退到请求目录，
// 这样不同来源的同一张表单只出现一次。
func formKey(requested string, form opencode.FormInfo) string {
	directory := form.Directory
	if directory == "" {
		directory = requested
	}
	return directory + "\x00" + form.ID
}

func (h *Handler) listGlobalFormsIn(ctx context.Context, directories []string) []opencode.FormInfo {
	seen := make(map[string]struct{})
	out := make([]opencode.FormInfo, 0)
	for _, directory := range directories {
		forms, err := h.opencode.ListLocationForms(ctx, directory)
		if err != nil {
			continue
		}
		for _, form := range forms {
			if form.SessionID != "global" {
				continue
			}
			key := directory + "\x00" + form.ID
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			form.Directory = directory
			out = append(out, form)
		}
	}
	return out
}

// formDirectories 返回 workspace roots 与已缓存项目目录的并集。
func (h *Handler) formDirectories() []string {
	seen := make(map[string]struct{})
	out := make([]string, 0, len(h.workspaceRoots))
	add := func(directory string) {
		directory = resolvePath(directory)
		if directory == "" {
			return
		}
		if _, ok := seen[directory]; ok {
			return
		}
		seen[directory] = struct{}{}
		out = append(out, directory)
	}
	for _, root := range h.workspaceRoots {
		add(root)
	}
	h.projectMu.RLock()
	for directory := range h.projectDirs {
		add(directory)
	}
	h.projectMu.RUnlock()
	return out
}
