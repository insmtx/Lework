package pi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/engine"
	"github.com/insmtx/lework/backend/internal/agentd/opencode"
)

const (
	// eventBuffer bounds each control-plane subscriber. Slow consumers drop
	// events instead of stalling a PI stdout reader.
	eventBuffer = 256
	// maxProcesses caps concurrently live PI RPC children. Idle sessions are
	// evicted LRU and respawned lazily from their JSONL session path.
	maxProcesses = 8
	// messagePageLimit caps one Messages page. PI has no server-side cursor,
	// so the JSONL history is sliced locally.
	messagePageLimit = 200
)

// Config describes the local PI installation used by a Backend.
type Config struct {
	Binary        string
	SessionDir    string
	ExtensionPath string
	Env           []string
}

type eventSub struct {
	mu     sync.Mutex
	closed bool
	ch     chan opencode.Event
}

func (s *eventSub) send(ev opencode.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	select {
	case s.ch <- ev:
	default:
		// Slow consumer: drop rather than stall the reader goroutine.
	}
}

func (s *eventSub) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	close(s.ch)
}

type ordinalStream struct {
	nextOrdinal    int
	currentOrdinal int
	text           string
}

type piSession struct {
	spawnMu sync.Mutex
	// eventMu guards streaming buffers and part ordinals: streaming events are
	// delivered on this session's single reader goroutine, but Close/replies
	// may run on other goroutines.
	eventMu        sync.Mutex
	streamText     map[string]string
	textStream     map[string]*ordinalStream
	streamThinking map[string]*ordinalStream

	id               string
	path             string
	directory        string
	title            string
	model            *opencode.ModelRef
	client           *Client
	running          bool
	startedPublished bool
	lastUsed         time.Time
}

type pendingPermission struct {
	SessionID string
	Session   *piSession
	UIID      string
	UIRaw     json.RawMessage
	Request   opencode.PermissionRequest
}

type pendingForm struct {
	SessionID string
	Session   *piSession
	UIID      string
	UIRaw     json.RawMessage
	Form      opencode.FormInfo
}

type repliedData struct {
	ID        string `json:"id"`
	SessionID string `json:"sessionID"`
}

type formEventData struct {
	Form opencode.FormInfo `json:"form"`
}

// Backend implements engine.SessionBackend and engine.EventSource over PI's
// JSONL RPC mode. Each active session owns one child process; metadata and
// message history come from PI's JSONL session files.
type Backend struct {
	cfg Config

	mu                 sync.Mutex
	closed             bool
	sessions           map[string]*piSession
	subs               map[uint64]*eventSub
	nextSub            uint64
	pendingPermissions map[string]pendingPermission
	pendingForms       map[string]pendingForm
}

var _ engine.SessionBackend = (*Backend)(nil)
var _ engine.EventSource = (*Backend)(nil)

// NewBackend builds a PI backend. The approval extension is part of the
// security boundary, so a missing extension path is generated here rather than
// silently running PI without an approval hook.
func NewBackend(cfg Config) (*Backend, error) {
	if cfg.Binary == "" {
		cfg.Binary = "pi"
	}
	if cfg.SessionDir == "" {
		dir, err := DefaultSessionDir()
		if err != nil {
			return nil, err
		}
		cfg.SessionDir = dir
	}
	if cfg.ExtensionPath == "" {
		path, err := EnsureExtension()
		if err != nil {
			return nil, err
		}
		cfg.ExtensionPath = path
	}
	cfg.Env = append([]string(nil), cfg.Env...)
	return &Backend{
		cfg:                cfg,
		sessions:           make(map[string]*piSession),
		subs:               make(map[uint64]*eventSub),
		pendingPermissions: make(map[string]pendingPermission),
		pendingForms:       make(map[string]pendingForm),
	}, nil
}

// Close stops every child process and closes subscriber channels. It is safe to
// call more than once.
func (b *Backend) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	clients := make([]*Client, 0)
	for _, state := range b.sessions {
		if state.client != nil {
			clients = append(clients, state.client)
			state.client = nil
		}
	}
	subs := make([]*eventSub, 0, len(b.subs))
	for id, sub := range b.subs {
		subs = append(subs, sub)
		delete(b.subs, id)
	}
	b.pendingPermissions = make(map[string]pendingPermission)
	b.pendingForms = make(map[string]pendingForm)
	b.mu.Unlock()

	for _, client := range clients {
		_ = client.Close()
	}
	for _, sub := range subs {
		sub.close()
	}
	return nil
}

// SubscribeEvents registers a subscriber for all sessions' mapped events.
func (b *Backend) SubscribeEvents(ctx context.Context) (<-chan opencode.Event, error) {
	sub := &eventSub{ch: make(chan opencode.Event, eventBuffer)}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil, errors.New("pi: backend closed")
	}
	b.nextSub++
	gen := b.nextSub
	b.subs[gen] = sub
	b.mu.Unlock()

	go func() {
		<-ctx.Done()
		b.removeSub(gen, sub)
	}()
	return sub.ch, nil
}

func (b *Backend) removeSub(gen uint64, sub *eventSub) {
	b.mu.Lock()
	if current, ok := b.subs[gen]; ok && current == sub {
		delete(b.subs, gen)
	}
	b.mu.Unlock()
	sub.close()
}

func (b *Backend) publish(ev opencode.Event) {
	b.mu.Lock()
	subs := make([]*eventSub, 0, len(b.subs))
	for _, sub := range b.subs {
		subs = append(subs, sub)
	}
	b.mu.Unlock()
	for _, sub := range subs {
		sub.send(ev)
	}
}

// ListSessions scans PI's JSONL session files, filters by directory, and
// overlays the running flag from live RPC children.
func (b *Backend) ListSessions(_ context.Context, directory string) ([]opencode.Session, error) {
	files, err := scanSessionFiles(b.cfg.SessionDir)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	seen := make(map[string]struct{}, len(files))
	sessions := make([]opencode.Session, 0, len(files))
	for _, file := range files {
		if directory != "" && !sessionMatchesDirectory(file.Info.Directory, directory) {
			continue
		}
		seen[file.Info.ID] = struct{}{}
		info := file.Info
		if state := b.sessions[file.Info.ID]; state != nil {
			state.path = file.Path
			state.directory = info.Directory
			if state.running {
				info.Running = true
			}
			if state.model != nil {
				info.Model = state.model
			}
			if state.title != "" {
				info.Title = state.title
			}
		}
		sessions = append(sessions, info)
	}
	// A freshly created session may not have flushed its JSONL header yet.
	for id, state := range b.sessions {
		if _, ok := seen[id]; ok {
			continue
		}
		if directory != "" && !sessionMatchesDirectory(state.directory, directory) {
			continue
		}
		info := opencode.Session{
			ID:         id,
			Directory:  state.directory,
			Title:      state.title,
			Engine:     engine.PI,
			Model:      state.model,
			Running:    state.running,
			StateKnown: true,
		}
		if !state.lastUsed.IsZero() {
			info.UpdatedAt = state.lastUsed
			info.CreatedAt = state.lastUsed
		}
		sessions = append(sessions, info)
	}
	sort.SliceStable(sessions, func(i, j int) bool {
		if sessions[i].UpdatedAt.Equal(sessions[j].UpdatedAt) {
			return sessions[i].ID < sessions[j].ID
		}
		return sessions[i].UpdatedAt.After(sessions[j].UpdatedAt)
	})
	return sessions, nil
}

type getStateResult struct {
	SessionFile string `json:"sessionFile"`
	SessionID   string `json:"sessionId"`
	SessionName string `json:"sessionName"`
	IsStreaming bool   `json:"isStreaming"`
	Model       *struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Provider string `json:"provider"`
	} `json:"model"`
}

// CreateSession starts a fresh PI RPC process and registers the session id PI
// assigns to it.
func (b *Backend) CreateSession(ctx context.Context, directory string) (opencode.Session, error) {
	state := &piSession{directory: directory, streamText: make(map[string]string)}
	client, err := b.ensureProcess(ctx, state)
	if err != nil {
		return opencode.Session{}, err
	}
	var result getStateResult
	if err := client.Call(ctx, command{Type: "get_state"}, &result); err != nil {
		b.dropProcess(state, client)
		return opencode.Session{}, err
	}
	if result.SessionID == "" {
		b.dropProcess(state, client)
		return opencode.Session{}, errors.New("pi: get_state returned no session id")
	}

	now := time.Now().UTC()
	var model *opencode.ModelRef
	if result.Model != nil && result.Model.ID != "" {
		model = &opencode.ModelRef{ProviderID: result.Model.Provider, ID: result.Model.ID}
	}
	b.mu.Lock()
	state.id = result.SessionID
	state.path = result.SessionFile
	if state.directory == "" {
		state.directory = directory
	}
	state.title = result.SessionName
	state.model = model
	state.running = result.IsStreaming
	state.lastUsed = now
	b.sessions[state.id] = state
	b.mu.Unlock()

	return opencode.Session{
		ID:         state.id,
		Directory:  state.directory,
		Title:      state.title,
		CreatedAt:  now,
		UpdatedAt:  now,
		Engine:     engine.PI,
		Model:      model,
		Running:    state.running,
		StateKnown: true,
	}, nil
}

// RenameSession sets PI's persistent session name.
func (b *Backend) RenameSession(ctx context.Context, sessionID, title string) error {
	state, err := b.ensureSession(sessionID)
	if err != nil {
		return err
	}
	client, err := b.ensureProcess(ctx, state)
	if err != nil {
		return err
	}
	if err := client.Call(ctx, command{Type: "set_session_name", Name: title}, nil); err != nil {
		return err
	}
	b.mu.Lock()
	state.title = title
	b.mu.Unlock()
	return nil
}

// DeleteSession stops the child process and removes PI's JSONL session file.
func (b *Backend) DeleteSession(ctx context.Context, sessionID string) error {
	state, err := b.ensureSession(sessionID)
	if err != nil {
		return err
	}
	b.mu.Lock()
	client := state.client
	state.client = nil
	delete(b.sessions, sessionID)
	resolved, cancelled := b.takePendingForSessionLocked(state)
	path := state.path
	b.mu.Unlock()

	if client != nil {
		_ = client.Close()
	}
	b.publishPendingCleanup(resolved, cancelled)
	if path != "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("pi: delete session file: %w", err)
		}
	}
	return nil
}

// ListSessionModels returns PI's available model catalog. PI exposes this only
// from a running process, so this uses a short-lived --no-session child.
func (b *Backend) ListSessionModels(ctx context.Context, directory string) (opencode.ModelCatalog, error) {
	client, err := Spawn(ctx, SpawnConfig{
		Binary:        b.cfg.Binary,
		SessionDir:    b.cfg.SessionDir,
		Directory:     directory,
		ExtensionPath: b.cfg.ExtensionPath,
		Env:           b.cfg.Env,
		NoSession:     true,
	}, Callbacks{})
	if err != nil {
		return opencode.ModelCatalog{}, err
	}
	defer func() { _ = client.Close() }()

	var result struct {
		Models []struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			Provider string `json:"provider"`
		} `json:"models"`
	}
	if err := client.Call(ctx, command{Type: "get_available_models"}, &result); err != nil {
		return opencode.ModelCatalog{}, err
	}
	models := make([]opencode.ModelOption, 0, len(result.Models))
	for _, item := range result.Models {
		if item.ID == "" {
			continue
		}
		name := item.Name
		if name == "" {
			name = item.ID
		}
		models = append(models, opencode.ModelOption{
			ProviderID: item.Provider,
			ID:         item.ID,
			Name:       name,
		})
	}
	return opencode.ModelCatalog{Models: models}, nil
}

// SelectSessionModel switches the model for subsequent turns through set_model.
func (b *Backend) SelectSessionModel(ctx context.Context, sessionID, providerID, modelID string) error {
	if modelID == "" {
		return errors.New("pi: select session model: model id is required")
	}
	state, err := b.ensureSession(sessionID)
	if err != nil {
		return err
	}
	client, err := b.ensureProcess(ctx, state)
	if err != nil {
		return err
	}
	if err := client.Call(ctx, command{
		Type:     "set_model",
		Provider: providerID,
		ModelID:  modelID,
	}, nil); err != nil {
		return err
	}
	b.mu.Lock()
	state.model = &opencode.ModelRef{ProviderID: providerID, ID: modelID}
	b.mu.Unlock()
	return nil
}

// Prompt submits a user prompt. PI's prompt response only acknowledges
// admission; the turn ends when agent_end/agent_settled arrives.
func (b *Backend) Prompt(ctx context.Context, sessionID, text string, _ []opencode.SkillRef) (string, error) {
	state, err := b.ensureSession(sessionID)
	if err != nil {
		return "", err
	}
	client, err := b.ensureProcess(ctx, state)
	if err != nil {
		return "", err
	}
	// Mark the turn running before sending the command: PI writes the prompt
	// response and the first turn events back-to-back, so the reader goroutine
	// can see agent_end before Call returns.
	b.mu.Lock()
	prevRunning := state.running
	prevStarted := state.startedPublished
	state.running = true
	state.startedPublished = false
	state.lastUsed = time.Now()
	b.mu.Unlock()
	if err := client.Call(ctx, command{Type: "prompt", Message: text}, nil); err != nil {
		b.mu.Lock()
		if !state.startedPublished {
			state.running = prevRunning
			state.startedPublished = prevStarted
		}
		b.mu.Unlock()
		return "", err
	}
	return "", nil
}

// Messages reads the JSONL session file and returns the newest page, with
// Next pointing at older history.
func (b *Backend) Messages(_ context.Context, sessionID string, limit int, cursor string) (opencode.MessagePage, error) {
	state, err := b.ensureSession(sessionID)
	if err != nil {
		return opencode.MessagePage{}, err
	}
	b.mu.Lock()
	path := state.path
	b.mu.Unlock()
	if path == "" {
		if refreshed, refreshErr := findSessionFile(b.cfg.SessionDir, sessionID); refreshErr == nil && refreshed != "" {
			path = refreshed
			b.mu.Lock()
			state.path = refreshed
			b.mu.Unlock()
		}
	}
	if path == "" {
		return opencode.MessagePage{Messages: []opencode.Message{}}, nil
	}
	_, entries, err := parseSession(path)
	if err != nil {
		return opencode.MessagePage{}, err
	}
	all := toMessages(sessionID, entries)

	if limit <= 0 || limit > messagePageLimit {
		limit = messagePageLimit
	}
	end := len(all)
	if cursor != "" {
		if parsed, parseErr := strconv.Atoi(cursor); parseErr == nil {
			end = parsed
		}
	}
	if end < 0 {
		end = 0
	}
	if end > len(all) {
		end = len(all)
	}
	start := end - limit
	if start < 0 {
		start = 0
	}
	page := append([]opencode.Message(nil), all[start:end]...)
	if page == nil {
		page = []opencode.Message{}
	}
	next := ""
	if start > 0 {
		next = strconv.Itoa(start)
	}
	previous := ""
	if end < len(all) {
		newer := end + limit
		if newer > len(all) {
			newer = len(all)
		}
		previous = strconv.Itoa(newer)
	}
	return opencode.MessagePage{Messages: page, Next: next, Previous: previous}, nil
}

// SessionDiff returns no diff: PI does not expose per-turn diffs.
func (b *Backend) SessionDiff(context.Context, string, string, string, int) ([]opencode.FileDiff, error) {
	return []opencode.FileDiff{}, nil
}

// Interrupt aborts the active turn; an idle session reports false.
func (b *Backend) Interrupt(ctx context.Context, sessionID string, _ bool) (opencode.InterruptResult, error) {
	state, err := b.ensureSession(sessionID)
	if err != nil {
		return opencode.InterruptResult{}, err
	}
	b.mu.Lock()
	client := state.client
	running := state.running
	b.mu.Unlock()
	if client == nil || !running {
		return opencode.InterruptResult{Interrupted: false}, nil
	}
	if err := client.Call(ctx, command{Type: "abort"}, nil); err != nil {
		return opencode.InterruptResult{}, err
	}
	return opencode.InterruptResult{Interrupted: true}, nil
}

// ReplyPermission answers PI's confirm dialog. PI's extension UI only has a
// boolean result, so once and always both confirm; reject declines.
func (b *Backend) ReplyPermission(_ context.Context, sessionID, permissionID, decision, _ string) error {
	var confirmed bool
	switch decision {
	case "once", "always":
		confirmed = true
	case "reject", "decline":
		confirmed = false
	default:
		return fmt.Errorf("pi: unsupported permission decision %q", decision)
	}

	b.mu.Lock()
	pending, ok := b.pendingPermissions[permissionID]
	if !ok {
		b.mu.Unlock()
		return nil
	}
	client := pending.Session.client
	b.mu.Unlock()
	if client == nil {
		return fmt.Errorf("pi: permission %q has no live session process", permissionID)
	}
	rawID := pending.UIRaw
	if len(rawID) == 0 {
		rawID, _ = json.Marshal(pending.UIID)
	}
	if err := client.RespondUI(uiResponse{ID: rawID, Confirmed: &confirmed}); err != nil {
		return err
	}
	b.mu.Lock()
	delete(b.pendingPermissions, permissionID)
	b.mu.Unlock()

	if sessionID == "" {
		sessionID = pending.SessionID
	}
	b.publishEvent("permission.replied", sessionID, repliedData{ID: permissionID, SessionID: sessionID})
	return nil
}

// ListPermissions returns pending confirmations sorted by id.
func (b *Backend) ListPermissions(context.Context) ([]opencode.PermissionRequest, error) {
	b.mu.Lock()
	permissions := make([]opencode.PermissionRequest, 0, len(b.pendingPermissions))
	for _, pending := range b.pendingPermissions {
		permissions = append(permissions, pending.Request)
	}
	b.mu.Unlock()
	sort.Slice(permissions, func(i, j int) bool { return permissions[i].ID < permissions[j].ID })
	return permissions, nil
}

// ListForms returns pending extension dialogs for one session.
func (b *Backend) ListForms(_ context.Context, sessionID string) ([]opencode.FormInfo, error) {
	b.mu.Lock()
	forms := make([]opencode.FormInfo, 0)
	for _, pending := range b.pendingForms {
		if pending.SessionID == sessionID {
			forms = append(forms, pending.Form)
		}
	}
	b.mu.Unlock()
	sort.Slice(forms, func(i, j int) bool { return forms[i].ID < forms[j].ID })
	return forms, nil
}

// ListGlobalForms returns pending extension dialogs filtered by directory.
func (b *Backend) ListGlobalForms(_ context.Context, directory string) ([]opencode.FormInfo, error) {
	b.mu.Lock()
	forms := make([]opencode.FormInfo, 0)
	for _, pending := range b.pendingForms {
		stateDir := ""
		if pending.Session != nil {
			stateDir = pending.Session.directory
		}
		if directory != "" && !sessionMatchesDirectory(stateDir, directory) {
			continue
		}
		form := pending.Form
		form.Directory = stateDir
		forms = append(forms, form)
	}
	b.mu.Unlock()
	sort.Slice(forms, func(i, j int) bool {
		if forms[i].SessionID == forms[j].SessionID {
			return forms[i].ID < forms[j].ID
		}
		return forms[i].SessionID < forms[j].SessionID
	})
	return forms, nil
}

// ReplyForm answers a select/input/editor extension dialog with its string value.
func (b *Backend) ReplyForm(_ context.Context, sessionID, formID, _ string, answer map[string]any) error {
	b.mu.Lock()
	pending, ok := b.pendingForms[formID]
	if !ok {
		b.mu.Unlock()
		return fmt.Errorf("pi: form %q is not pending", formID)
	}
	client := pending.Session.client
	b.mu.Unlock()
	if client == nil {
		return fmt.Errorf("pi: form %q has no live session process", formID)
	}
	value := formAnswerString(answer)
	rawID := pending.UIRaw
	if len(rawID) == 0 {
		rawID, _ = json.Marshal(pending.UIID)
	}
	if err := client.RespondUI(uiResponse{ID: rawID, Value: &value}); err != nil {
		return err
	}
	b.mu.Lock()
	delete(b.pendingForms, formID)
	b.mu.Unlock()
	if sessionID == "" {
		sessionID = pending.SessionID
	}
	b.publishEvent("form.replied", sessionID, repliedData{ID: formID, SessionID: sessionID})
	return nil
}

func formAnswerString(answer map[string]any) string {
	value, ok := answer["value"]
	if !ok {
		return ""
	}
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case []any:
		if len(typed) == 0 {
			return ""
		}
		return fmt.Sprint(typed[0])
	default:
		return fmt.Sprint(typed)
	}
}

func (b *Backend) ensureSession(sessionID string) (*piSession, error) {
	if sessionID == "" {
		return nil, errors.New("pi: session id is required")
	}
	b.mu.Lock()
	if state := b.sessions[sessionID]; state != nil {
		state.lastUsed = time.Now()
		b.mu.Unlock()
		return state, nil
	}
	b.mu.Unlock()

	files, err := scanSessionFiles(b.cfg.SessionDir)
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		if file.Info.ID != sessionID {
			continue
		}
		state := &piSession{
			id:         file.Info.ID,
			path:       file.Path,
			directory:  file.Info.Directory,
			title:      file.Info.Title,
			model:      file.Info.Model,
			streamText: make(map[string]string),
			lastUsed:   time.Now(),
		}
		b.mu.Lock()
		if existing := b.sessions[sessionID]; existing != nil {
			existing.lastUsed = time.Now()
			b.mu.Unlock()
			return existing, nil
		}
		b.sessions[sessionID] = state
		b.mu.Unlock()
		return state, nil
	}
	return nil, fmt.Errorf("pi: session %q not found", sessionID)
}

func findSessionFile(sessionDir, sessionID string) (string, error) {
	files, err := scanSessionFiles(sessionDir)
	if err != nil {
		return "", err
	}
	for _, file := range files {
		if file.Info.ID == sessionID {
			return file.Path, nil
		}
	}
	return "", nil
}

func (b *Backend) ensureProcess(ctx context.Context, state *piSession) (*Client, error) {
	state.spawnMu.Lock()
	defer state.spawnMu.Unlock()

	b.mu.Lock()
	if state.client != nil {
		select {
		case <-state.client.Done():
			state.client = nil
		default:
			client := state.client
			state.lastUsed = time.Now()
			b.mu.Unlock()
			return client, nil
		}
	}
	path := state.path
	directory := state.directory
	b.mu.Unlock()

	client, err := Spawn(ctx, SpawnConfig{
		Binary:        b.cfg.Binary,
		SessionDir:    b.cfg.SessionDir,
		SessionPath:   path,
		Directory:     directory,
		ExtensionPath: b.cfg.ExtensionPath,
		Env:           b.cfg.Env,
	}, Callbacks{
		OnEvent: func(raw json.RawMessage) { b.handleEvent(state, raw) },
		OnUI:    func(raw json.RawMessage) { b.handleUI(state, raw) },
	})
	if err != nil {
		return nil, err
	}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		_ = client.Close()
		return nil, errors.New("pi: backend closed")
	}
	state.client = client
	state.lastUsed = time.Now()
	evicted := b.evictIdleLocked(state)
	b.mu.Unlock()
	for _, old := range evicted {
		_ = old.Close()
	}
	go b.watchProcess(state, client)
	return client, nil
}

// evictIdleLocked clears the oldest idle processes over maxProcesses and
// returns them for closing outside b.mu. Running or interactive sessions are
// never evicted.
func (b *Backend) evictIdleLocked(keep *piSession) []*Client {
	type candidate struct {
		state  *piSession
		client *Client
	}
	live := make([]candidate, 0, len(b.sessions))
	for _, state := range b.sessions {
		if state == keep || state.client == nil {
			continue
		}
		live = append(live, candidate{state: state, client: state.client})
	}
	excess := len(live) + 1 - maxProcesses
	if excess <= 0 {
		return nil
	}
	sort.SliceStable(live, func(i, j int) bool {
		return live[i].state.lastUsed.Before(live[j].state.lastUsed)
	})
	evicted := make([]*Client, 0, excess)
	for _, item := range live {
		if len(evicted) >= excess {
			break
		}
		if item.state.running {
			continue
		}
		if b.hasPendingForSessionLocked(item.state) {
			continue
		}
		item.state.client = nil
		evicted = append(evicted, item.client)
	}
	return evicted
}

func (b *Backend) hasPendingForSessionLocked(state *piSession) bool {
	for _, pending := range b.pendingPermissions {
		if pending.Session == state {
			return true
		}
	}
	for _, pending := range b.pendingForms {
		if pending.Session == state {
			return true
		}
	}
	return false
}

func (b *Backend) dropProcess(state *piSession, client *Client) {
	b.mu.Lock()
	if state.client == client {
		state.client = nil
	}
	b.mu.Unlock()
	_ = client.Close()
}

func (b *Backend) watchProcess(state *piSession, client *Client) {
	<-client.Done()
	var (
		sessionID  string
		wasRunning bool
		resolved   []repliedData
		cancelled  []repliedData
	)
	b.mu.Lock()
	if state.client == client {
		state.client = nil
		wasRunning = state.running
		state.running = false
		state.startedPublished = false
		sessionID = state.id
		resolved, cancelled = b.takePendingForSessionLocked(state)
	}
	b.mu.Unlock()
	if sessionID != "" && wasRunning {
		b.publishEvent("session.execution.failed", sessionID, sessionEventData{SessionID: sessionID})
	}
	b.publishPendingCleanup(resolved, cancelled)
}

func (b *Backend) takePendingForSessionLocked(state *piSession) (resolved, cancelled []repliedData) {
	for id, pending := range b.pendingPermissions {
		if pending.Session == state {
			resolved = append(resolved, repliedData{ID: id, SessionID: state.id})
			delete(b.pendingPermissions, id)
		}
	}
	for id, pending := range b.pendingForms {
		if pending.Session == state {
			cancelled = append(cancelled, repliedData{ID: id, SessionID: state.id})
			delete(b.pendingForms, id)
		}
	}
	return resolved, cancelled
}

func (b *Backend) publishPendingCleanup(resolved, cancelled []repliedData) {
	for _, item := range resolved {
		b.publishEvent("permission.resolved", item.SessionID, item)
	}
	for _, item := range cancelled {
		b.publishEvent("form.cancelled", item.SessionID, item)
	}
}

func (b *Backend) publishEvent(kind, sessionID string, data any) {
	if ev, ok := newEvent(kind, sessionID, data); ok {
		b.publish(ev)
	}
}

func (b *Backend) sessionID(state *piSession) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return state.id
}

// uiRequest is the subset of PI extension_ui_request the backend understands.
type uiRequest struct {
	Type        string            `json:"type"`
	ID          json.RawMessage   `json:"id"`
	Method      string            `json:"method"`
	Title       string            `json:"title"`
	Message     string            `json:"message"`
	Options     []json.RawMessage `json:"options"`
	Placeholder string            `json:"placeholder"`
	Prefill     string            `json:"prefill"`
	Default     string            `json:"defaultValue"`
}

func (b *Backend) handleUI(state *piSession, raw json.RawMessage) {
	var req uiRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return
	}
	sessionID := b.sessionID(state)
	if sessionID == "" {
		return
	}
	uiID := rawIDString(req.ID)
	if uiID == "" {
		return
	}
	uiRaw := append(json.RawMessage(nil), req.ID...)

	switch req.Method {
	case "confirm":
		title := strings.TrimSpace(req.Title)
		if title == "" {
			title = "confirm"
		}
		permissionID := sessionID + ":" + uiID
		permission := opencode.PermissionRequest{
			ID:        permissionID,
			SessionID: sessionID,
			Action:    title,
			Message:   req.Message,
		}
		b.mu.Lock()
		b.pendingPermissions[permissionID] = pendingPermission{
			SessionID: sessionID,
			Session:   state,
			UIID:      uiID,
			UIRaw:     uiRaw,
			Request:   permission,
		}
		b.mu.Unlock()
		b.publishEvent("permission.asked", sessionID, permission)

	case "select", "input", "editor":
		formID := sessionID + ":" + uiID
		options := parseUIStrings(req.Options)
		field := opencode.FormField{
			Key:         "value",
			Type:        "string",
			Title:       req.Title,
			Description: req.Message,
			Placeholder: req.Placeholder,
		}
		if len(options) > 0 {
			field.Options = make([]opencode.FormOption, 0, len(options))
			for _, option := range options {
				field.Options = append(field.Options, opencode.FormOption{Value: option, Label: option})
			}
		}
		if prefill := req.Prefill; prefill != "" {
			field.Default = prefill
		} else if req.Default != "" {
			field.Default = req.Default
		}
		title := strings.TrimSpace(req.Title)
		if title == "" {
			title = "PI"
		}
		form := opencode.FormInfo{
			ID:        formID,
			SessionID: sessionID,
			Title:     title,
			Fields:    []opencode.FormField{field},
		}
		b.mu.Lock()
		b.pendingForms[formID] = pendingForm{
			SessionID: sessionID,
			Session:   state,
			UIID:      uiID,
			UIRaw:     uiRaw,
			Form:      form,
		}
		b.mu.Unlock()
		b.publishEvent("form.created", sessionID, formEventData{Form: form})

	case "notify", "setStatus", "setWidget", "setTitle", "set_editor_text", "set_editor_component":
		// Fire-and-forget UI hints need no response.
	default:
		// Unknown interactive request: cancel it so the extension does not hang.
		client := b.clientFor(state)
		if client != nil {
			_ = client.RespondUI(uiResponse{ID: uiRaw, Cancelled: true})
		}
	}
}

func (b *Backend) clientFor(state *piSession) *Client {
	b.mu.Lock()
	defer b.mu.Unlock()
	return state.client
}

func rawIDString(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text
	}
	return trimmed
}

func parseUIStrings(raws []json.RawMessage) []string {
	out := make([]string, 0, len(raws))
	for _, raw := range raws {
		var text string
		if err := json.Unmarshal(raw, &text); err == nil {
			if text != "" {
				out = append(out, text)
			}
			continue
		}
		var option struct {
			Label string `json:"label"`
			Value string `json:"value"`
		}
		if err := json.Unmarshal(raw, &option); err == nil {
			if option.Value == "" {
				option.Value = option.Label
			}
			if option.Value != "" {
				out = append(out, option.Value)
			}
		}
	}
	return out
}

func (b *Backend) handleEvent(state *piSession, raw json.RawMessage) {
	var frame struct {
		Type                  string          `json:"type"`
		Message               json.RawMessage `json:"message"`
		AssistantMessageEvent json.RawMessage `json:"assistantMessageEvent"`
		ToolCallID            string          `json:"toolCallId"`
		ToolName              string          `json:"toolName"`
		Name                  string          `json:"name"`
		IsError               bool            `json:"isError"`
		Aborted               bool            `json:"aborted"`
		WillRetry             bool            `json:"willRetry"`
		ErrorMessage          string          `json:"errorMessage"`
		Error                 *struct {
			Message string `json:"message"`
		} `json:"error"`
		Messages []piMessage `json:"messages"`
	}
	if err := json.Unmarshal(raw, &frame); err != nil {
		return
	}
	sessionID := b.sessionID(state)
	if sessionID == "" {
		return
	}

	switch frame.Type {
	case "message_update":
		b.handleMessageUpdate(state, sessionID, frame.Message, frame.AssistantMessageEvent)
	case "tool_execution_start":
		b.publishEvent("session.tool.called", sessionID, toolEventData{ID: frame.ToolCallID, Name: toolFrameName(frame.ToolName, frame.Name)})
	case "tool_execution_update":
		b.publishEvent("session.tool.progress", sessionID, toolEventData{ID: frame.ToolCallID, Name: toolFrameName(frame.ToolName, frame.Name)})
	case "tool_execution_end":
		kind := "session.tool.success"
		if frame.IsError || frame.Error != nil {
			kind = "session.tool.failed"
		}
		b.publishEvent(kind, sessionID, toolEventData{ID: frame.ToolCallID, Name: toolFrameName(frame.ToolName, frame.Name)})
	case "agent_start", "turn_start":
		b.handleExecutionStarted(state, sessionID)
	case "agent_end":
		if frame.WillRetry {
			return
		}
		b.finishExecution(state, sessionID, endOutcome(frame.Aborted, frame.ErrorMessage, frame.Error, frame.Messages))
	case "agent_settled":
		b.finishExecution(state, sessionID, endOutcome(frame.Aborted, frame.ErrorMessage, frame.Error, nil))
	case "session_info_changed":
		b.mu.Lock()
		state.title = frame.Name
		b.mu.Unlock()
		b.publishEvent("session.updated", sessionID, sessionTitleData{SessionID: sessionID, Title: frame.Name})
	}
}

func toolFrameName(toolName, name string) string {
	if toolName != "" {
		return toolName
	}
	return name
}

func (b *Backend) handleMessageUpdate(state *piSession, sessionID string, rawMessage, rawUpdate json.RawMessage) {
	var update struct {
		Type    string `json:"type"`
		Delta   string `json:"delta"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(rawUpdate, &update); err != nil {
		return
	}
	var message piMessage
	_ = json.Unmarshal(rawMessage, &message)
	messageID := liveAssistantID(sessionID, message.Timestamp)

	state.eventMu.Lock()
	if state.streamText == nil {
		state.streamText = make(map[string]string)
	}
	if state.textStream == nil {
		state.textStream = make(map[string]*ordinalStream)
	}
	if state.streamThinking == nil {
		state.streamThinking = make(map[string]*ordinalStream)
	}
	switch update.Type {
	case "text_start":
		stream := state.textStream[messageID]
		if stream == nil {
			stream = &ordinalStream{}
			state.textStream[messageID] = stream
		}
		stream.currentOrdinal = stream.nextOrdinal
		stream.nextOrdinal++
		stream.text = ""
		ordinal := stream.currentOrdinal
		state.streamText[messageID] = ""
		state.eventMu.Unlock()
		b.publishEvent("session.text.delta", sessionID, textDeltaData{
			AssistantMessageID: messageID,
			Ordinal:            ordinal,
			Delta:              update.Delta,
		})
	case "text_delta":
		stream := state.textStream[messageID]
		if stream == nil {
			stream = &ordinalStream{}
			state.textStream[messageID] = stream
		}
		stream.text += update.Delta
		state.streamText[messageID] += update.Delta
		ordinal := stream.currentOrdinal
		state.eventMu.Unlock()
		b.publishEvent("session.text.delta", sessionID, textDeltaData{
			AssistantMessageID: messageID,
			Ordinal:            ordinal,
			Delta:              update.Delta,
		})
	case "text_end":
		stream := state.textStream[messageID]
		if stream == nil {
			stream = &ordinalStream{}
			state.textStream[messageID] = stream
		}
		text := update.Content
		if text == "" {
			text = state.streamText[messageID]
		}
		ordinal := stream.currentOrdinal
		stream.text = ""
		delete(state.streamText, messageID)
		state.eventMu.Unlock()
		b.publishEvent("session.text.ended", sessionID, textEndedData{
			AssistantMessageID: messageID,
			Ordinal:            ordinal,
			Text:               text,
		})
	case "thinking_start":
		stream := state.streamThinking[messageID]
		if stream == nil {
			stream = &ordinalStream{}
			state.streamThinking[messageID] = stream
		}
		stream.currentOrdinal = stream.nextOrdinal
		stream.nextOrdinal++
		stream.text = ""
		ordinal := stream.currentOrdinal
		state.eventMu.Unlock()
		b.publishEvent("session.reasoning.started", sessionID, textDeltaData{
			AssistantMessageID: messageID,
			Ordinal:            ordinal,
		})
	case "thinking_delta":
		stream := state.streamThinking[messageID]
		if stream == nil {
			stream = &ordinalStream{}
			state.streamThinking[messageID] = stream
		}
		stream.text += update.Delta
		ordinal := stream.currentOrdinal
		state.eventMu.Unlock()
		b.publishEvent("session.reasoning.delta", sessionID, textDeltaData{
			AssistantMessageID: messageID,
			Ordinal:            ordinal,
			Delta:              update.Delta,
		})
	case "thinking_end":
		stream := state.streamThinking[messageID]
		if stream == nil {
			stream = &ordinalStream{}
			state.streamThinking[messageID] = stream
		}
		text := update.Content
		if text == "" {
			text = stream.text
		}
		ordinal := stream.currentOrdinal
		stream.text = ""
		state.eventMu.Unlock()
		b.publishEvent("session.reasoning.ended", sessionID, textEndedData{
			AssistantMessageID: messageID,
			Ordinal:            ordinal,
			Text:               text,
		})
	default:
		state.eventMu.Unlock()
	}
}

func (b *Backend) handleExecutionStarted(state *piSession, sessionID string) {
	b.mu.Lock()
	state.running = true
	if state.startedPublished {
		b.mu.Unlock()
		return
	}
	state.startedPublished = true
	b.mu.Unlock()
	b.publishEvent("session.execution.started", sessionID, sessionEventData{SessionID: sessionID})
}

func (b *Backend) finishExecution(state *piSession, sessionID, outcome string) {
	b.mu.Lock()
	if !state.running {
		b.mu.Unlock()
		return
	}
	state.running = false
	state.startedPublished = false
	b.mu.Unlock()
	b.publishEvent("session.execution."+outcome, sessionID, sessionEventData{SessionID: sessionID})
}

func endOutcome(aborted bool, errorMessage string, errInfo *struct {
	Message string `json:"message"`
}, messages []piMessage) string {
	if aborted {
		return "interrupted"
	}
	if strings.TrimSpace(errorMessage) != "" || (errInfo != nil && strings.TrimSpace(errInfo.Message) != "") {
		return "failed"
	}
	for i := len(messages) - 1; i >= 0; i-- {
		stopReason := messages[i].StopReason
		if stopReason == "" {
			continue
		}
		switch stopReason {
		case "aborted":
			return "interrupted"
		case "error":
			return "failed"
		default:
			return "succeeded"
		}
	}
	return "succeeded"
}
