package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"sync"

	"github.com/insmtx/lework/backend/internal/agentd/opencode"
)

// threadListLimit asks ThreadList for the largest page app-server accepts; the
// backend follows nextCursor until it is exhausted.
const threadListLimit = 100

// eventBuffer bounds a control-plane subscriber channel. A slow consumer drops
// events instead of stalling the notification pump.
const eventBuffer = 256

// messagePageLimit caps a single Messages page. Codex has no native cursor, so
// the page is sliced out of the fully-read thread below.
const messagePageLimit = 200

// threadListParams is the thread/list request body. cwd and cursor are omitted
// when empty so app-server falls back to its own default directory and to the
// first page.
type threadListParams struct {
	Cwd    string `json:"cwd,omitempty"`
	Limit  int    `json:"limit"`
	Cursor string `json:"cursor,omitempty"`
}

// threadStartParams is the thread/start request body.
type threadStartParams struct {
	Cwd string `json:"cwd,omitempty"`
}

// threadReadParams is the thread/read request body. Turns carry the timeline.
type threadReadParams struct {
	ThreadID     string `json:"threadId"`
	IncludeTurns bool   `json:"includeTurns"`
}

// turnInterruptParams is the turn/interrupt request body. app-server addresses
// a running turn by both thread and turn id.
type turnInterruptParams struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
}

// permissionEventData is the permission.asked payload the control plane renders
// as an approval card.
type permissionEventData struct {
	ID        string   `json:"id"`
	Action    string   `json:"action"`
	Resources []string `json:"resources"`
	Message   string   `json:"message,omitempty"`
}

// permissionIDData is the payload for permission.replied/resolved; only the id
// is needed to clear a pending card.
type permissionIDData struct {
	ID string `json:"id"`
}

// serverRequestResolved is the serverRequest/resolved notification. requestId
// keeps its raw JSON form because app-server may use a number or a string.
type serverRequestResolved struct {
	RequestID json.RawMessage `json:"requestId"`
	ThreadID  string          `json:"threadId"`
}

// eventSub is one control-plane subscriber. mu guards closed and the channel
// together so a publisher and the pump closing the channel can never race into
// a send on a closed channel.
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
		// Slow consumer: drop rather than stall the pump.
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

// Backend implements engine.SessionBackend and engine.EventSource on
// app-server.
//
// It caches only what the control plane cannot reread cheaply: the running turn
// per thread (Interrupt addresses turns by id), pending approvals, the latest
// turn diff, and the threads seen so far for reconnect replay. Everything else
// lives in Codex.
//
// RPC errors are returned unchanged: Client.Call already prefixes them with
// "codex <method>", so wrapping again would double the prefix.
type Backend struct {
	client *Client

	// pumpMu serializes starting the single notification pump; mu guards the
	// maps and the subscriber registry.
	pumpMu  sync.Mutex
	pumping bool

	mu             sync.Mutex
	activeTurns    map[string]string
	pending        map[string]ServerRequest
	diffs          map[string]string
	knownThreads   map[string]struct{}
	selectedModels map[string]string
	subs           map[uint64]*eventSub
	nextSub        uint64
}

// NewBackend wraps a connected client. The client must already have completed
// Initialize; Backend does not own the connection. It registers the approval
// callback and the reconnect replay hook so a server restart does not lose
// pending cards.
func NewBackend(c *Client) *Backend {
	b := &Backend{
		client:         c,
		activeTurns:    make(map[string]string),
		pending:        make(map[string]ServerRequest),
		diffs:          make(map[string]string),
		knownThreads:   make(map[string]struct{}),
		selectedModels: make(map[string]string),
		subs:           make(map[uint64]*eventSub),
	}
	c.OnServerRequest(b.handleServerRequest)
	c.OnReconnect(b.replayAfterReconnect)
	return b
}

// ListSessions lists every thread, following nextCursor to exhaustion. An empty
// directory lists all threads. The returned slice is never nil so the control
// plane serializes [] instead of null.
func (b *Backend) ListSessions(ctx context.Context, directory string) ([]opencode.Session, error) {
	const method = "thread/list"
	threads := make([]Thread, 0)
	cursor := ""
	for {
		var resp ThreadListResponse
		params := threadListParams{Cwd: directory, Limit: threadListLimit, Cursor: cursor}
		if err := b.client.Call(ctx, method, params, &resp); err != nil {
			return nil, err
		}
		threads = append(threads, resp.Data...)
		// Stop on a repeated cursor or an empty page as well as on the end, so
		// a buggy server cannot spin the loop forever.
		if resp.NextCursor == nil || *resp.NextCursor == "" || *resp.NextCursor == cursor || len(resp.Data) == 0 {
			break
		}
		cursor = *resp.NextCursor
	}

	sessions := make([]opencode.Session, 0, len(threads))
	b.mu.Lock()
	for _, thread := range threads {
		session := toSession(thread)
		// 尚未在下一轮生效的选择也要显示出来，否则刷新后模型会跳回旧值。
		if model, ok := b.selectedModels[thread.ID]; ok {
			session.Model = &opencode.ModelRef{ID: model}
		}
		sessions = append(sessions, session)
		b.knownThreads[thread.ID] = struct{}{}
	}
	b.mu.Unlock()
	return sessions, nil
}

// CreateSession starts a thread rooted at directory.
func (b *Backend) CreateSession(ctx context.Context, directory string) (opencode.Session, error) {
	const method = "thread/start"
	params := threadStartParams{Cwd: directory}
	var resp ThreadStartResponse
	if err := b.client.Call(ctx, method, params, &resp); err != nil {
		return opencode.Session{}, err
	}
	b.mu.Lock()
	b.knownThreads[resp.Thread.ID] = struct{}{}
	session := toSession(resp.Thread)
	if model, ok := b.selectedModels[resp.Thread.ID]; ok {
		session.Model = &opencode.ModelRef{ID: model}
	}
	b.mu.Unlock()
	return session, nil
}

// ListSessionModels returns model/list entries, skipping hidden ones. The
// displayed name falls back to the model id when displayName is empty.
func (b *Backend) ListSessionModels(ctx context.Context, _ string) (opencode.ModelCatalog, error) {
	const method = "model/list"
	var resp ModelListResponse
	if err := b.client.Call(ctx, method, struct{}{}, &resp); err != nil {
		return opencode.ModelCatalog{}, err
	}
	models := make([]opencode.ModelOption, 0, len(resp.Data))
	defaultModel := ""
	for _, model := range resp.Data {
		if model.Hidden {
			continue
		}
		id := model.Model
		if id == "" {
			id = model.ID
		}
		name := model.DisplayName
		if name == "" {
			name = id
		}
		models = append(models, opencode.ModelOption{ID: id, Name: name})
		if model.IsDefault && defaultModel == "" {
			defaultModel = id
		}
	}
	catalog := opencode.ModelCatalog{Models: models}
	if defaultModel != "" {
		catalog.Default = &opencode.ModelRef{ID: defaultModel}
	}
	return catalog, nil
}

// SelectSessionModel records the model for the next turn; Codex applies it when
// the turn starts, so the switch is not immediate.
func (b *Backend) SelectSessionModel(_ context.Context, sessionID, providerID, modelID string) error {
	_ = providerID
	if modelID == "" {
		return fmt.Errorf("codex: select session model: model id is required")
	}
	b.mu.Lock()
	b.selectedModels[sessionID] = modelID
	b.mu.Unlock()
	return nil
}

// RenameSession sets the thread title the control plane displays.
func (b *Backend) RenameSession(ctx context.Context, sessionID, title string) error {
	const method = "thread/name/set"
	params := ThreadSetNameParams{ThreadID: sessionID, Name: title}
	return b.client.Call(ctx, method, params, nil)
}

// DeleteSession removes a thread and everything it holds.
func (b *Backend) DeleteSession(ctx context.Context, sessionID string) error {
	const method = "thread/delete"
	params := ThreadDeleteParams{ThreadID: sessionID}
	return b.client.Call(ctx, method, params, nil)
}

// Prompt starts a text turn and returns its id. The turn is remembered only
// after app-server accepts it, so a rejected prompt never leaves a stale id for
// Interrupt to target.
func (b *Backend) Prompt(
	ctx context.Context,
	sessionID, text string,
	_ []opencode.SkillRef,
) (string, error) {
	const method = "turn/start"
	b.mu.Lock()
	model := b.selectedModels[sessionID]
	b.mu.Unlock()
	params := TurnStartParams{
		ThreadID: sessionID,
		Input:    []UserInput{{Type: "text", Text: text}},
		Model:    model,
	}
	var resp TurnStartResponse
	if err := b.client.Call(ctx, method, params, &resp); err != nil {
		return "", err
	}

	b.mu.Lock()
	b.activeTurns[sessionID] = resp.Turn.ID
	b.knownThreads[sessionID] = struct{}{}
	b.mu.Unlock()
	return resp.Turn.ID, nil
}

// Messages reads the whole thread and paginates locally in newest-first page
// order. Turns are ordered by startedAt; item order inside a turn is preserved.
//
// shortcut: full thread read per page, switch to items/list cursors in P1
func (b *Backend) Messages(ctx context.Context, sessionID string, limit int, cursor string) (opencode.MessagePage, error) {
	const method = "thread/read"
	var resp ThreadReadResponse
	params := threadReadParams{ThreadID: sessionID, IncludeTurns: true}
	if err := b.client.Call(ctx, method, params, &resp); err != nil {
		return opencode.MessagePage{}, err
	}

	thread := resp.Thread
	ordered := make([]Turn, len(thread.Turns))
	copy(ordered, thread.Turns)
	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].StartedAt < ordered[j].StartedAt
	})
	thread.Turns = ordered
	all := toMessages(thread)

	if limit <= 0 || limit > messagePageLimit {
		limit = messagePageLimit
	}

	end := len(all)
	if cursor != "" {
		if parsed, err := strconv.Atoi(cursor); err == nil {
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

	page := all[start:end]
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

// SessionDiff returns the aggregated diff cached from turn/diff/updated. from,
// to and contextLines are ignored because Codex has no per-turn selector; the
// control plane always reads the thread's latest diff.
func (b *Backend) SessionDiff(_ context.Context, sessionID, _, _ string, _ int) ([]opencode.FileDiff, error) {
	b.mu.Lock()
	diff := b.diffs[sessionID]
	b.mu.Unlock()

	diffs := toFileDiff(sessionID, diff)
	if diffs == nil {
		diffs = []opencode.FileDiff{}
	}
	return diffs, nil
}

// Interrupt stops the running turn. An idle session returns Interrupted=false
// rather than an error, matching the engine contract.
func (b *Backend) Interrupt(ctx context.Context, sessionID string, _ bool) (opencode.InterruptResult, error) {
	b.mu.Lock()
	turnID := b.activeTurns[sessionID]
	b.mu.Unlock()
	if turnID == "" {
		return opencode.InterruptResult{Interrupted: false}, nil
	}

	const method = "turn/interrupt"
	params := turnInterruptParams{ThreadID: sessionID, TurnID: turnID}
	if err := b.client.Call(ctx, method, params, nil); err != nil {
		return opencode.InterruptResult{}, err
	}

	b.mu.Lock()
	if b.activeTurns[sessionID] == turnID {
		// Only clear the turn we interrupted; a newer Prompt may have replaced
		// it while the interrupt RPC was in flight.
		delete(b.activeTurns, sessionID)
	}
	b.mu.Unlock()
	return opencode.InterruptResult{Interrupted: true}, nil
}

// handleServerRequest registers an approval request and publishes it. Unknown
// methods are ignored: app-server may add request types this daemon cannot
// render, and silently auto-replying would be worse than leaving them open.
func (b *Backend) handleServerRequest(req ServerRequest) {
	perm, ok := toPermission(req)
	if !ok {
		return
	}
	b.mu.Lock()
	b.pending[perm.ID] = req
	b.mu.Unlock()

	if ev, ok := permissionAskedEvent(perm); ok {
		b.publish(ev)
	}
}

// ReplyPermission answers a pending approval. A missing id is treated as a
// no-op so a duplicate click after an event gap stays idempotent.
func (b *Backend) ReplyPermission(_ context.Context, _, permissionID, decision, _ string) error {
	b.mu.Lock()
	req, ok := b.pending[permissionID]
	b.mu.Unlock()
	if !ok {
		return nil
	}
	// Route the replied event by the stored request's session, not the caller's
	// argument: the control plane clears the card using this session.
	perm, _ := toPermission(req)

	// Never hold b.mu while writing to the client: Reply may block on the
	// socket, and a blocked lock would freeze every other approval.
	if err := req.Reply(approvalResult(decision)); err != nil {
		return err
	}

	b.mu.Lock()
	delete(b.pending, permissionID)
	b.mu.Unlock()

	if ev, ok := newEvent("permission.replied", perm.SessionID, permissionIDData{ID: permissionID}); ok {
		b.publish(ev)
	}
	return nil
}

// ListPermissions returns the unconsumed approvals, sorted by id so a snapshot
// is stable across calls.
func (b *Backend) ListPermissions(_ context.Context) ([]opencode.PermissionRequest, error) {
	b.mu.Lock()
	requests := make([]ServerRequest, 0, len(b.pending))
	for _, req := range b.pending {
		requests = append(requests, req)
	}
	b.mu.Unlock()

	permissions := make([]opencode.PermissionRequest, 0, len(requests))
	for _, req := range requests {
		if perm, ok := toPermission(req); ok {
			permissions = append(permissions, perm)
		}
	}
	sort.Slice(permissions, func(i, j int) bool {
		return permissions[i].ID < permissions[j].ID
	})
	return permissions, nil
}

// SubscribeEvents registers a subscriber for the shared notification stream.
// The returned channel is closed when ctx is canceled.
func (b *Backend) SubscribeEvents(ctx context.Context) (<-chan opencode.Event, error) {
	sub := &eventSub{ch: make(chan opencode.Event, eventBuffer)}

	b.mu.Lock()
	b.nextSub++
	gen := b.nextSub
	b.subs[gen] = sub
	b.mu.Unlock()

	if err := b.ensurePump(); err != nil {
		b.removeSub(gen, sub)
		return nil, err
	}

	go b.awaitCancel(ctx, gen, sub)
	return sub.ch, nil
}

// ensurePump starts the one always-on notification pump lazily. A failed
// subscribe leaves pumping false so a later call can retry.
func (b *Backend) ensurePump() error {
	b.pumpMu.Lock()
	defer b.pumpMu.Unlock()

	b.mu.Lock()
	running := b.pumping
	b.mu.Unlock()
	if running {
		return nil
	}

	// The pump outlives any single subscriber, so it is not tied to a caller's
	// context: subscribers unregister individually instead.
	notes, err := b.client.Subscribe(context.Background())
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.pumping = true
	b.mu.Unlock()
	go b.pump(notes)
	return nil
}

func (b *Backend) pump(notes <-chan Notification) {
	for note := range notes {
		b.handleNotification(note)
	}
}

// awaitCancel unregisters one subscriber when its ctx ends or the client shuts
// down. Other subscribers and the shared pump keep running.
func (b *Backend) awaitCancel(ctx context.Context, gen uint64, sub *eventSub) {
	select {
	case <-ctx.Done():
	case <-b.client.done:
	}
	b.removeSub(gen, sub)
}

// handleNotification turns one app-server notification into cached state or a
// control-plane event.
func (b *Backend) handleNotification(note Notification) {
	switch note.Method {
	case "serverRequest/resolved":
		var p serverRequestResolved
		if err := json.Unmarshal(note.Params, &p); err != nil {
			return
		}
		id := normalizeRequestID(p.RequestID)
		if id == "" {
			return
		}
		b.mu.Lock()
		delete(b.pending, id)
		b.mu.Unlock()
		if ev, ok := newEvent("permission.resolved", p.ThreadID, permissionIDData{ID: id}); ok {
			b.publish(ev)
		}
		return

	case "turn/diff/updated":
		var p TurnDiffUpdated
		if err := json.Unmarshal(note.Params, &p); err != nil {
			return
		}
		b.mu.Lock()
		b.diffs[p.ThreadID] = p.Diff
		b.mu.Unlock()
		return

	case "turn/started":
		// Track turns started anywhere (control plane, TUI, another client) so
		// Interrupt always targets the current turn.
		var p TurnEvent
		if err := json.Unmarshal(note.Params, &p); err == nil && p.Turn.ID != "" {
			b.mu.Lock()
			b.activeTurns[p.ThreadID] = p.Turn.ID
			b.mu.Unlock()
		}

	case "turn/completed":
		// Clear only the turn that completed; a newer turn may already be live.
		var p TurnEvent
		if err := json.Unmarshal(note.Params, &p); err == nil && p.Turn.ID != "" {
			b.mu.Lock()
			if b.activeTurns[p.ThreadID] == p.Turn.ID {
				delete(b.activeTurns, p.ThreadID)
			}
			b.mu.Unlock()
		}
	}

	ev, ok := toEvent(note)
	if !ok {
		return
	}
	if ev.SessionID != "" {
		b.mu.Lock()
		b.knownThreads[ev.SessionID] = struct{}{}
		b.mu.Unlock()
	}
	b.publish(ev)
}

// replayAfterReconnect republishes pending approvals and known sessions after
// the client has re-initialized a fresh connection. It runs on the client
// supervisor goroutine, so it only snapshots and sends non-blocking events.
func (b *Backend) replayAfterReconnect() {
	b.mu.Lock()
	permissions := make([]opencode.PermissionRequest, 0, len(b.pending))
	for _, req := range b.pending {
		if perm, ok := toPermission(req); ok {
			permissions = append(permissions, perm)
		}
	}
	threads := make([]string, 0, len(b.knownThreads))
	for sessionID := range b.knownThreads {
		threads = append(threads, sessionID)
	}
	b.mu.Unlock()

	for _, perm := range permissions {
		if ev, ok := permissionAskedEvent(perm); ok {
			b.publish(ev)
		}
	}
	for _, sessionID := range threads {
		if ev, ok := newEvent("session.updated", sessionID, sessionEventData{SessionID: sessionID}); ok {
			b.publish(ev)
		}
	}
}

// publish fans an event out to every subscriber without holding b.mu. Each
// subscriber guards its own channel, so a concurrent unsubscribe cannot turn a
// send into a send-on-closed panic.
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

func (b *Backend) removeSub(gen uint64, sub *eventSub) {
	b.mu.Lock()
	current, ok := b.subs[gen]
	if ok && current == sub {
		delete(b.subs, gen)
	} else {
		sub = nil
	}
	b.mu.Unlock()

	if sub != nil {
		sub.close()
	}
}

// permissionAskedEvent builds the permission.asked frame; SessionID is lifted
// to the top level so the control plane can route it without decoding Data.
func permissionAskedEvent(perm opencode.PermissionRequest) (opencode.Event, bool) {
	return newEvent("permission.asked", perm.SessionID, permissionEventData{
		ID:        perm.ID,
		Action:    perm.Action,
		Resources: perm.Resources,
		Message:   perm.Message,
	})
}
