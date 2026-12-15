package codex

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/engine"
	"github.com/insmtx/lework/backend/internal/agentd/opencode"
)

// commandInput is the tool-part state slice the control plane renders as a
// command card. Only command and cwd are projected; Codex keeps the rest.
type commandInput struct {
	Command string `json:"command,omitempty"`
	Cwd     string `json:"cwd,omitempty"`
}

// commandState is the raw state of a commandExecution tool part. Empty fields
// are omitted so the browser sees the same shape as an OpenCode tool part.
type commandState struct {
	Status     string        `json:"status,omitempty"`
	Input      *commandInput `json:"input,omitempty"`
	Output     string        `json:"output,omitempty"`
	Error      string        `json:"error,omitempty"`
	ExitCode   *int          `json:"exitCode,omitempty"`
	DurationMs *int64        `json:"durationMs,omitempty"`
}

// textDeltaData and textEndedData mirror the OpenCode streaming payloads the
// control plane already consumes. Codex has no per-message ordinal, so every
// item reports ordinal 0.
type textDeltaData struct {
	AssistantMessageID string `json:"assistantMessageID"`
	Ordinal            int    `json:"ordinal"`
	Delta              string `json:"delta"`
}

type textEndedData struct {
	AssistantMessageID string `json:"assistantMessageID"`
	Ordinal            int    `json:"ordinal"`
	Text               string `json:"text"`
}

type toolEventData struct {
	ID string `json:"id"`
}

type sessionEventData struct {
	SessionID string `json:"sessionID,omitempty"`
}

// sessionTitleData always carries title, even when empty, because an empty
// title means the server cleared the thread name.
type sessionTitleData struct {
	SessionID string `json:"sessionID"`
	Title     string `json:"title"`
}

// toSession projects a Codex thread onto the control-plane session shape.
func toSession(thread Thread) opencode.Session {
	session := opencode.Session{
		ID:         thread.ID,
		Directory:  thread.Cwd,
		ProjectID:  thread.ProjectID,
		ParentID:   thread.ParentThreadID,
		Engine:     engine.Codex,
		Running:    thread.Status.Type == "active",
		Outcome:    lastTurnOutcome(thread.Turns),
		StateKnown: true,
	}
	session.Title = thread.Name
	if session.Title == "" {
		session.Title = thread.Preview
	}
	if thread.UpdatedAt > 0 {
		session.UpdatedAt = time.Unix(thread.UpdatedAt, 0).UTC()
	}
	// ProviderID 固定为空：Codex 的模型选项也没有 provider，选择器按 id 匹配。
	if thread.Model != "" {
		session.Model = &opencode.ModelRef{ID: thread.Model}
	}
	return session
}

// lastTurnOutcome 把 Codex 最近一轮状态映射成控制面的 outcome 口径。
func lastTurnOutcome(turns []Turn) string {
	if len(turns) == 0 {
		return ""
	}
	switch turns[len(turns)-1].Status {
	case "completed":
		return "succeeded"
	case "failed":
		return "failed"
	case "interrupted":
		return "interrupted"
	default:
		return ""
	}
}

// toMessages flattens the P0 Codex item set into control-plane messages.
// reasoning, fileChange, mcp, plan and unknown items are intentionally
// skipped until the frontend can render them. An empty thread returns an
// empty (non-nil) slice so MessagePage serializes `[]`, not `null`.
func toMessages(thread Thread) []opencode.Message {
	messages := make([]opencode.Message, 0)
	for _, turn := range thread.Turns {
		lastAgent := -1
		for _, item := range turn.Items {
			switch item.Type {
			case "userMessage":
				messages = append(messages, opencode.Message{
					ID:   item.ID,
					Role: "user",
					Text: userInputText(item.Content),
				})
			case "agentMessage":
				messages = append(messages, opencode.Message{
					ID:    item.ID,
					Role:  "assistant",
					Text:  item.Text,
					Parts: []opencode.ContentPart{{Type: "text", Text: item.Text}},
				})
				lastAgent = len(messages) - 1
			case "commandExecution":
				part := opencode.ContentPart{
					Type:   "tool",
					Tool:   "commandExecution",
					CallID: item.ID,
					Name:   item.Command,
				}
				state := commandState{
					Status:     item.Status,
					Output:     item.AggregatedOutput,
					ExitCode:   item.ExitCode,
					DurationMs: item.DurationMs,
				}
				if item.Command != "" || item.Cwd != "" {
					state.Input = &commandInput{Command: item.Command, Cwd: item.Cwd}
				}
				if encoded, err := json.Marshal(state); err == nil {
					part.State = encoded
				}
				messages = append(messages, opencode.Message{
					ID:    item.ID,
					Role:  "assistant",
					Parts: []opencode.ContentPart{part},
				})
			}
		}
		// One Codex turn owns several item messages; only the last agentMessage
		// carries the turn timing so usage stays one row per turn. A missing
		// turn id is fine: the collector falls back to the message id.
		if lastAgent >= 0 && turn.StartedAt > 0 && turn.CompletedAt > 0 {
			messages[lastAgent].TurnID = turn.ID
			messages[lastAgent].Time = &opencode.MessageTime{
				Created:   turn.StartedAt * 1000,
				Completed: turn.CompletedAt * 1000,
			}
		}
	}
	return messages
}

// userInputText concatenates the text variants of one user message; other
// input variants (image, audio, file) carry no text.
func userInputText(inputs []UserInput) string {
	var b strings.Builder
	for _, input := range inputs {
		b.WriteString(input.Text)
	}
	return b.String()
}

// toEvent maps a Codex notification onto the OpenCode event vocabulary the
// control plane already routes. It returns false for notifications the backend
// caches itself (thread lifecycle, turn diffs) and for unknown methods.
func toEvent(n Notification) (opencode.Event, bool) {
	switch n.Method {
	case "item/agentMessage/delta":
		var p AgentMessageDelta
		if err := json.Unmarshal(n.Params, &p); err != nil {
			return opencode.Event{}, false
		}
		return newEvent("session.text.delta", p.ThreadID, textDeltaData{
			AssistantMessageID: p.ItemID,
			Delta:              p.Delta,
		})

	case "item/started", "item/completed":
		var p ItemEvent
		if err := json.Unmarshal(n.Params, &p); err != nil {
			return opencode.Event{}, false
		}
		switch p.Item.Type {
		case "agentMessage":
			if n.Method != "item/completed" {
				return opencode.Event{}, false
			}
			return newEvent("session.text.ended", p.ThreadID, textEndedData{
				AssistantMessageID: p.Item.ID,
				Text:               p.Item.Text,
			})
		case "commandExecution":
			kind := "session.tool.called"
			if n.Method == "item/completed" {
				kind = "session.tool.progress"
			}
			return newEvent(kind, p.ThreadID, toolEventData{ID: p.Item.ID})
		}
		return opencode.Event{}, false

	case "turn/started":
		var p TurnEvent
		if err := json.Unmarshal(n.Params, &p); err != nil {
			return opencode.Event{}, false
		}
		return newEvent("session.execution.started", p.ThreadID, struct{}{})

	case "turn/completed":
		var p TurnEvent
		if err := json.Unmarshal(n.Params, &p); err != nil {
			return opencode.Event{}, false
		}
		var kind string
		switch p.Turn.Status {
		case "completed":
			kind = "session.execution.succeeded"
		case "failed":
			kind = "session.execution.failed"
		case "interrupted":
			kind = "session.execution.interrupted"
		default:
			return opencode.Event{}, false
		}
		return newEvent(kind, p.ThreadID, struct{}{})

	case "thread/name/updated":
		var p ThreadNameUpdated
		if err := json.Unmarshal(n.Params, &p); err != nil {
			return opencode.Event{}, false
		}
		return newEvent("session.updated", p.ThreadID, sessionTitleData{
			SessionID: p.ThreadID,
			Title:     p.ThreadName,
		})

	case "thread/status/changed":
		var p ThreadStatusChanged
		if err := json.Unmarshal(n.Params, &p); err != nil {
			return opencode.Event{}, false
		}
		return newEvent("session.updated", p.ThreadID, sessionEventData{SessionID: p.ThreadID})
	}
	return opencode.Event{}, false
}

// newEvent encodes the event payload; the payloads are closed structs, so a
// marshal failure only happens on a programming error.
func newEvent(kind, sessionID string, data any) (opencode.Event, bool) {
	encoded, err := json.Marshal(data)
	if err != nil {
		return opencode.Event{}, false
	}
	return opencode.Event{Type: kind, SessionID: sessionID, Data: encoded}, true
}

// toPermission projects an app-server approval request onto the permission
// shape the browser already renders.
func toPermission(req ServerRequest) (opencode.PermissionRequest, bool) {
	switch req.Method {
	case "item/commandExecution/requestApproval":
		var p CommandApprovalParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return opencode.PermissionRequest{}, false
		}
		perm := opencode.PermissionRequest{
			ID:        req.ID,
			SessionID: p.ThreadID,
			Action:    "command",
			Message:   p.Reason,
		}
		if p.Command != "" {
			perm.Resources = []string{p.Command}
		}
		return perm, true

	case "item/fileChange/requestApproval":
		// FileChangeApprovalParams has no cwd, but older/newer app-server
		// snapshots may send one, so decode it locally.
		var p struct {
			ThreadID  string `json:"threadId"`
			GrantRoot string `json:"grantRoot"`
			Cwd       string `json:"cwd"`
			Reason    string `json:"reason"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return opencode.PermissionRequest{}, false
		}
		perm := opencode.PermissionRequest{
			ID:        req.ID,
			SessionID: p.ThreadID,
			Action:    "file_write",
			Message:   p.Reason,
		}
		switch {
		case p.GrantRoot != "":
			perm.Resources = []string{p.GrantRoot}
		case p.Cwd != "":
			perm.Resources = []string{p.Cwd}
		}
		return perm, true

	case "item/permissions/requestApproval":
		var p PermissionsApprovalParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return opencode.PermissionRequest{}, false
		}
		return opencode.PermissionRequest{
			ID:        req.ID,
			SessionID: p.ThreadID,
			Action:    "permissions",
			Message:   p.Reason,
		}, true
	}
	return opencode.PermissionRequest{}, false
}

// toFileDiff splits Codex's aggregated turn diff into per-file control-plane
// diffs. sessionID is part of the engine-facing signature but FileDiff carries
// no session field.
func toFileDiff(_ string, diff string) []opencode.FileDiff {
	if strings.TrimSpace(diff) == "" {
		return nil
	}
	var chunks [][]string
	for _, line := range strings.Split(diff, "\n") {
		if strings.HasPrefix(line, "diff --git ") {
			chunks = append(chunks, nil)
		}
		if len(chunks) == 0 {
			continue
		}
		chunks[len(chunks)-1] = append(chunks[len(chunks)-1], line)
	}
	diffs := make([]opencode.FileDiff, 0, len(chunks))
	for _, lines := range chunks {
		diffs = append(diffs, parseFileChunk(lines))
	}
	return diffs
}

// parseFileChunk reads the file path, status and line counts from one chunk.
func parseFileChunk(lines []string) opencode.FileDiff {
	diff := opencode.FileDiff{Status: "modified"}
	var plusPath, minusPath string
	added, deleted := false, false
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "+++ "):
			if strings.TrimSpace(line) == "+++ /dev/null" {
				deleted = true
			} else {
				plusPath = strings.TrimPrefix(line, "+++ ")
			}
		case strings.HasPrefix(line, "--- "):
			if strings.TrimSpace(line) == "--- /dev/null" {
				added = true
			} else {
				minusPath = strings.TrimPrefix(line, "--- ")
			}
		case strings.HasPrefix(line, "new file mode"):
			added = true
		case strings.HasPrefix(line, "deleted file mode"):
			deleted = true
		case strings.HasPrefix(line, "+"):
			diff.Additions++
		case strings.HasPrefix(line, "-"):
			diff.Deletions++
		}
	}
	diff.File = stripDiffPath(plusPath)
	if diff.File == "" {
		diff.File = stripDiffPath(minusPath)
	}
	if added {
		diff.Status = "added"
	} else if deleted {
		diff.Status = "deleted"
	}
	// 分块后中间段会丢掉换行，统一补回，保证 Patch 是可独立应用的 diff。
	diff.Patch = strings.TrimSuffix(strings.Join(lines, "\n"), "\n") + "\n"
	return diff
}

// stripDiffPath removes exactly one a/ or b/ prefix of a unified-diff path.
func stripDiffPath(path string) string {
	if strings.HasPrefix(path, "a/") || strings.HasPrefix(path, "b/") {
		return path[2:]
	}
	return path
}

// approvalResult is the single place that translates a control-plane decision
// into the Codex approval wire value; a later spike may need to adjust it.
func approvalResult(decision string) map[string]string {
	switch decision {
	case "once":
		return map[string]string{"decision": "accept"}
	case "always":
		return map[string]string{"decision": "acceptForSession"}
	default:
		return map[string]string{"decision": "decline"}
	}
}
