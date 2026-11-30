package codex

import (
	"context"
	"fmt"
	"sync"

	"github.com/insmtx/lework/backend/internal/agentd/opencode"
)

// threadListLimit asks ThreadList for the largest page app-server accepts; the
// backend follows nextCursor until it is exhausted.
const threadListLimit = 100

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

// Backend implements the write half of engine.SessionBackend on app-server.
//
// It holds no session state of its own: threads live in Codex, and the only
// cached value is the running turn per thread, which Interrupt needs because
// turn/interrupt addresses turns by id.
type Backend struct {
	client *Client

	mu          sync.Mutex
	activeTurns map[string]string
}

// NewBackend wraps a connected client. The client must already have completed
// Initialize; Backend does not own the connection.
func NewBackend(c *Client) *Backend {
	return &Backend{client: c, activeTurns: make(map[string]string)}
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
			return nil, fmt.Errorf("codex %s: %w", method, err)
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
	for _, thread := range threads {
		sessions = append(sessions, toSession(thread))
	}
	return sessions, nil
}

// CreateSession starts a thread rooted at directory.
func (b *Backend) CreateSession(ctx context.Context, directory string) (opencode.Session, error) {
	const method = "thread/start"
	params := threadStartParams{Cwd: directory}
	var resp ThreadStartResponse
	if err := b.client.Call(ctx, method, params, &resp); err != nil {
		return opencode.Session{}, fmt.Errorf("codex %s: %w", method, err)
	}
	return toSession(resp.Thread), nil
}

// RenameSession sets the thread title the control plane displays.
func (b *Backend) RenameSession(ctx context.Context, sessionID, title string) error {
	const method = "thread/name/set"
	params := ThreadSetNameParams{ThreadID: sessionID, Name: title}
	if err := b.client.Call(ctx, method, params, nil); err != nil {
		return fmt.Errorf("codex %s: %w", method, err)
	}
	return nil
}

// DeleteSession removes a thread and everything it holds.
func (b *Backend) DeleteSession(ctx context.Context, sessionID string) error {
	const method = "thread/delete"
	params := ThreadDeleteParams{ThreadID: sessionID}
	if err := b.client.Call(ctx, method, params, nil); err != nil {
		return fmt.Errorf("codex %s: %w", method, err)
	}
	return nil
}

// Prompt starts a text turn and returns its id. The turn is remembered only
// after app-server accepts it, so a rejected prompt never leaves a stale id for
// Interrupt to target.
func (b *Backend) Prompt(ctx context.Context, sessionID, text string) (string, error) {
	const method = "turn/start"
	params := TurnStartParams{
		ThreadID: sessionID,
		Input:    []UserInput{{Type: "text", Text: text}},
	}
	var resp TurnStartResponse
	if err := b.client.Call(ctx, method, params, &resp); err != nil {
		return "", fmt.Errorf("codex %s: %w", method, err)
	}

	b.mu.Lock()
	b.activeTurns[sessionID] = resp.Turn.ID
	b.mu.Unlock()
	return resp.Turn.ID, nil
}
