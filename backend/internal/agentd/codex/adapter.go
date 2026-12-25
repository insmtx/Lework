package codex

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/engine"
	"github.com/insmtx/lework/backend/internal/agentd/opencode"
	"github.com/insmtx/lework/backend/pkg/messaging"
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

// fileChangeState is the minimal tool state the control plane needs to render
// one Codex fileChange item.
type fileChangeState struct {
	Status  string       `json:"status,omitempty"`
	Changes []FileChange `json:"changes,omitempty"`
}

// textDeltaData, textStartedData, textEndedData and reasoningEndedData mirror
// the OpenCode streaming payloads the control plane already consumes. Codex
// has no per-message ordinal, so every item reports ordinal 0.
type textDeltaData struct {
	AssistantMessageID string `json:"assistantMessageID"`
	Ordinal            int    `json:"ordinal"`
	Delta              string `json:"delta"`
}

type textStartedData struct {
	AssistantMessageID string `json:"assistantMessageID"`
	Ordinal            int    `json:"ordinal"`
}

type textEndedData struct {
	AssistantMessageID string `json:"assistantMessageID"`
	Ordinal            int    `json:"ordinal"`
	Text               string `json:"text"`
}

type reasoningEndedData struct {
	AssistantMessageID string `json:"assistantMessageID"`
	Ordinal            int    `json:"ordinal"`
	Text               string `json:"text"`
}

type toolEventData struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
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
// mcp, plan and unknown items are intentionally skipped until the frontend can
// render them. An empty thread returns an empty (non-nil) slice so MessagePage
// serializes `[]`, not `null`.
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
					ID:   item.ID,
					Role: "assistant",
					Text: item.Text,
					Parts: []opencode.ContentPart{{
						Type:   "text",
						Text:   item.Text,
						Timing: partTiming(item.ID, messaging.TimingKindText),
					}},
				})
				lastAgent = len(messages) - 1
			case "commandExecution":
				part := opencode.ContentPart{
					Type:   "tool",
					Tool:   "commandExecution",
					CallID: item.ID,
					Name:   item.Command,
					Timing: toolPartTiming(item, "commandExecution"),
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
			case "reasoning":
				messages = append(messages, opencode.Message{
					ID:   item.ID,
					Role: "assistant",
					Parts: []opencode.ContentPart{{
						Type:   "reasoning",
						Text:   reasoningText(item),
						Timing: partTiming(item.ID, messaging.TimingKindReasoning),
					}},
				})
			case "fileChange":
				part := opencode.ContentPart{
					Type:   "tool",
					Tool:   "fileChange",
					CallID: item.ID,
					Timing: toolPartTiming(item, "fileChange"),
				}
				state := fileChangeState{Status: item.Status, Changes: item.Changes}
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

// reasoningText joins Codex's summary and raw reasoning content; the wire has
// no per-item timestamps, so both strings belong to the same reasoning part.
func reasoningText(item ThreadItem) string {
	parts := make([]string, 0, len(item.Summary)+len(item.Reasoning))
	parts = append(parts, item.Summary...)
	parts = append(parts, item.Reasoning...)
	return strings.Join(parts, "\n")
}

// partTiming builds the unknown-timed skeleton for one reasoning/text part.
func partTiming(messageID string, kind messaging.TimingKind) *messaging.EventTiming {
	timing := messaging.NormalizeTiming(messaging.EventTiming{
		Kind:     kind,
		ID:       messaging.PartTimingID(messageID, kind, 0),
		ParentID: messageID,
		Status:   messaging.TimingStatusUnknown,
	})
	return &timing
}

// toolPartTiming projects one historical Codex tool item. DurationMs is the only
// time Codex history exposes, so it stays duration-only without fabricated
// start/end timestamps.
func toolPartTiming(item ThreadItem, name string) *messaging.EventTiming {
	timing := messaging.EventTiming{
		Kind:     messaging.TimingKindTool,
		ID:       item.ID,
		ParentID: item.ID,
		Category: messaging.ToolCategory(name),
		Status:   toolTimingStatus(item.Status, item.ExitCode),
	}
	if item.DurationMs != nil {
		timing.DurationMS = *item.DurationMs
		if *item.DurationMs > 0 {
			timing.Source = messaging.TimingSourceEngine
		}
	}
	normalized := messaging.NormalizeTiming(timing)
	return &normalized
}

// toolTimingStatus maps Codex item status/exitCode to the shared timing status.
func toolTimingStatus(status string, exitCode *int) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed", "success", "succeeded":
		if exitCode != nil && *exitCode != 0 {
			return messaging.TimingStatusFailed
		}
		return messaging.TimingStatusCompleted
	case "failed", "error", "declined":
		return messaging.TimingStatusFailed
	case "interrupted", "cancelled", "canceled", "aborted":
		return messaging.TimingStatusInterrupted
	case "inprogress", "in_progress", "running", "pending", "started":
		return messaging.TimingStatusRunning
	case "":
		if exitCode != nil {
			if *exitCode == 0 {
				return messaging.TimingStatusCompleted
			}
			return messaging.TimingStatusFailed
		}
		return messaging.TimingStatusUnknown
	default:
		return messaging.TimingStatusUnknown
	}
}

// commandExecutionFailed matches the live event mapping where a non-zero exit
// code fails an item even if Codex left the status as completed.
func commandExecutionFailed(item ThreadItem) bool {
	switch strings.ToLower(strings.TrimSpace(item.Status)) {
	case "failed", "error", "declined", "interrupted", "cancelled", "canceled", "aborted":
		return true
	}
	return item.ExitCode != nil && *item.ExitCode != 0
}

func fileChangeFailed(item ThreadItem) bool {
	switch strings.ToLower(strings.TrimSpace(item.Status)) {
	case "failed", "error", "declined", "interrupted", "cancelled", "canceled", "aborted":
		return true
	}
	return false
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
		ev, timing, ok := itemEvent(n.Method, p)
		if !ok {
			return opencode.Event{}, false
		}
		ev.Timing = engineTimingHint(timing)
		return ev, true

	case "turn/started":
		var p TurnEvent
		if err := json.Unmarshal(n.Params, &p); err != nil {
			return opencode.Event{}, false
		}
		ev, ok := newEvent("session.execution.started", p.ThreadID, struct{}{})
		if !ok {
			return opencode.Event{}, false
		}
		ev.Timing = engineTimingHint(messaging.EventTiming{
			Kind:        messaging.TimingKindExecution,
			ID:          p.ThreadID,
			StartedAt:   messaging.SecondsToMillis(p.Turn.StartedAt),
			CompletedAt: messaging.SecondsToMillis(p.Turn.CompletedAt),
			Status:      messaging.TimingStatusRunning,
		})
		return ev, true

	case "turn/completed":
		var p TurnEvent
		if err := json.Unmarshal(n.Params, &p); err != nil {
			return opencode.Event{}, false
		}
		var kind string
		var status string
		switch p.Turn.Status {
		case "completed":
			kind = "session.execution.succeeded"
			status = messaging.TimingStatusCompleted
		case "failed":
			kind = "session.execution.failed"
			status = messaging.TimingStatusFailed
		case "interrupted":
			kind = "session.execution.interrupted"
			status = messaging.TimingStatusInterrupted
		default:
			return opencode.Event{}, false
		}
		ev, ok := newEvent(kind, p.ThreadID, struct{}{})
		if !ok {
			return opencode.Event{}, false
		}
		ev.Timing = engineTimingHint(messaging.EventTiming{
			Kind:        messaging.TimingKindExecution,
			ID:          p.ThreadID,
			StartedAt:   messaging.SecondsToMillis(p.Turn.StartedAt),
			CompletedAt: messaging.SecondsToMillis(p.Turn.CompletedAt),
			Status:      status,
		})
		return ev, true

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

// itemEvent maps item/started/completed onto the control-plane vocabulary and
// returns the engine timing hint to attach. Codex has no per-message ordinal,
// so every reasoning/text item uses ordinal 0, matching historical part IDs.
func itemEvent(method string, p ItemEvent) (opencode.Event, messaging.EventTiming, bool) {
	item := p.Item
	completed := method == "item/completed"
	switch item.Type {
	case "agentMessage":
		timing := messaging.EventTiming{
			Kind:        messaging.TimingKindText,
			ID:          messaging.PartTimingID(item.ID, messaging.TimingKindText, 0),
			ParentID:    item.ID,
			StartedAt:   p.StartedAtMs,
			CompletedAt: p.CompletedAtMs,
			Status:      messaging.TimingStatusRunning,
		}
		if !completed {
			ev, ok := newEvent("session.text.started", p.ThreadID, textStartedData{
				AssistantMessageID: item.ID,
			})
			return ev, timing, ok
		}
		timing.Status = messaging.TimingStatusCompleted
		ev, ok := newEvent("session.text.ended", p.ThreadID, textEndedData{
			AssistantMessageID: item.ID,
			Text:               item.Text,
		})
		return ev, timing, ok

	case "commandExecution":
		timing := itemTiming(item, p, "commandExecution")
		timing.Status = messaging.TimingStatusRunning
		if !completed {
			ev, ok := newEvent("session.tool.called", p.ThreadID, toolEventData{
				ID:   item.ID,
				Name: "commandExecution",
			})
			return ev, timing, ok
		}
		kind := "session.tool.success"
		timing.Status = messaging.TimingStatusCompleted
		if commandExecutionFailed(item) {
			kind = "session.tool.failed"
			timing.Status = messaging.TimingStatusFailed
		}
		ev, ok := newEvent(kind, p.ThreadID, toolEventData{ID: item.ID, Name: "commandExecution"})
		return ev, timing, ok

	case "reasoning":
		timing := messaging.EventTiming{
			Kind:        messaging.TimingKindReasoning,
			ID:          messaging.PartTimingID(item.ID, messaging.TimingKindReasoning, 0),
			ParentID:    item.ID,
			StartedAt:   p.StartedAtMs,
			CompletedAt: p.CompletedAtMs,
			Status:      messaging.TimingStatusRunning,
		}
		if !completed {
			ev, ok := newEvent("session.reasoning.started", p.ThreadID, textStartedData{
				AssistantMessageID: item.ID,
			})
			return ev, timing, ok
		}
		timing.Status = messaging.TimingStatusCompleted
		ev, ok := newEvent("session.reasoning.ended", p.ThreadID, reasoningEndedData{
			AssistantMessageID: item.ID,
			Text:               reasoningText(item),
		})
		return ev, timing, ok

	case "fileChange":
		timing := itemTiming(item, p, "fileChange")
		timing.Status = messaging.TimingStatusRunning
		if !completed {
			ev, ok := newEvent("session.tool.called", p.ThreadID, toolEventData{
				ID:   item.ID,
				Name: "fileChange",
			})
			return ev, timing, ok
		}
		kind := "session.tool.success"
		timing.Status = messaging.TimingStatusCompleted
		if fileChangeFailed(item) {
			kind = "session.tool.failed"
			timing.Status = messaging.TimingStatusFailed
		}
		ev, ok := newEvent(kind, p.ThreadID, toolEventData{ID: item.ID, Name: "fileChange"})
		return ev, timing, ok
	}
	return opencode.Event{}, messaging.EventTiming{}, false
}

func itemTiming(item ThreadItem, p ItemEvent, name string) messaging.EventTiming {
	timing := messaging.EventTiming{
		Kind:        messaging.TimingKindTool,
		ID:          item.ID,
		ParentID:    item.ID,
		Category:    messaging.ToolCategory(name),
		StartedAt:   p.StartedAtMs,
		CompletedAt: p.CompletedAtMs,
	}
	if item.DurationMs != nil {
		timing.DurationMS = *item.DurationMs
	}
	return timing
}

// engineTimingHint normalizes one engine hint; items without any timestamp or
// duration return nil so the timing normalizer falls back to derived arrival
// times instead of marking arrival time as engine-provided.
func engineTimingHint(timing messaging.EventTiming) *messaging.EventTiming {
	if timing.StartedAt <= 0 && timing.CompletedAt <= 0 && timing.DurationMS <= 0 {
		return nil
	}
	timing.Source = messaging.TimingSourceEngine
	normalized := messaging.NormalizeTiming(timing)
	return &normalized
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
