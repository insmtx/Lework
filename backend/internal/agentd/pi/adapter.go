package pi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/opencode"
	"github.com/insmtx/lework/backend/pkg/messaging"
)

// imagePlaceholder is the textual stand-in for images, which this first
// integration does not render but must not silently drop.
const imagePlaceholder = "[图片]"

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
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

type sessionEventData struct {
	SessionID string `json:"sessionID,omitempty"`
}

type sessionTitleData struct {
	SessionID string `json:"sessionID"`
	Title     string `json:"title"`
}

func newEvent(kind, sessionID string, data any) (opencode.Event, bool) {
	encoded, err := json.Marshal(data)
	if err != nil {
		return opencode.Event{}, false
	}
	return opencode.Event{Type: kind, SessionID: sessionID, Data: encoded}, true
}

type piContentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// liveAssistantID is deterministic from the assistant message timestamp so
// streaming events and JSONL snapshots agree on the message id.
func liveAssistantID(sessionID string, timestamp int64) string {
	if timestamp > 0 {
		return fmt.Sprintf("%s:a:%d", sessionID, timestamp)
	}
	return sessionID + ":a:live"
}

func storedMessageID(sessionID, role string, timestamp int64, fallback string) string {
	if timestamp > 0 {
		prefix := "m"
		switch role {
		case "user":
			prefix = "u"
		case "assistant":
			prefix = "a"
		}
		return fmt.Sprintf("%s:%s:%d", sessionID, prefix, timestamp)
	}
	return fallback
}

type piUsage struct {
	Input       int64 `json:"input"`
	Output      int64 `json:"output"`
	CacheRead   int64 `json:"cacheRead"`
	CacheWrite  int64 `json:"cacheWrite"`
	TotalTokens int64 `json:"totalTokens"`
	Cost        *struct {
		Total float64 `json:"total"`
	} `json:"cost"`
}

type piMessage struct {
	Role         string          `json:"role"`
	Content      json.RawMessage `json:"content"`
	Timestamp    int64           `json:"timestamp"`
	Provider     string          `json:"provider"`
	Model        string          `json:"model"`
	StopReason   string          `json:"stopReason"`
	ErrorMessage string          `json:"errorMessage"`
	Usage        *piUsage        `json:"usage"`
	ToolCallID   string          `json:"toolCallId"`
	ToolName     string          `json:"toolName"`
	IsError      bool            `json:"isError"`
	Command      string          `json:"command"`
	Output       string          `json:"output"`
	ExitCode     *int            `json:"exitCode"`
	Cancelled    bool            `json:"cancelled"`
	Summary      string          `json:"summary"`
}

type toolState struct {
	Status string          `json:"status,omitempty"`
	Input  json.RawMessage `json:"input,omitempty"`
	Output string          `json:"output,omitempty"`
	Error  string          `json:"error,omitempty"`
	Time   *toolTime       `json:"time,omitempty"`
}

type toolTime struct {
	Start int64 `json:"start,omitempty"`
	End   int64 `json:"end,omitempty"`
}

// parseContent decodes PI message content, which is either a bare string or
// an array of text/image/thinking/toolCall blocks.
func parseContent(raw json.RawMessage) []piContentBlock {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil
	}
	if trimmed[0] == '"' {
		var text string
		if err := json.Unmarshal(trimmed, &text); err == nil {
			return []piContentBlock{{Type: "text", Text: text}}
		}
		return nil
	}
	var blocks []piContentBlock
	if err := json.Unmarshal(trimmed, &blocks); err != nil {
		return nil
	}
	return blocks
}

// contentText concatenates textual blocks in order. Images become a placeholder.
func contentText(blocks []piContentBlock) string {
	var b strings.Builder
	for _, block := range blocks {
		switch block.Type {
		case "text":
			b.WriteString(block.Text)
		case "image":
			b.WriteString(imagePlaceholder)
		}
	}
	return b.String()
}

// textParts keeps order and replaces image blocks with a visible placeholder.
func textParts(blocks []piContentBlock) []opencode.ContentPart {
	parts := make([]opencode.ContentPart, 0, len(blocks))
	for _, block := range blocks {
		switch {
		case block.Type == "text" && block.Text != "":
			parts = append(parts, opencode.ContentPart{Type: "text", Text: block.Text})
		case block.Type == "image":
			parts = append(parts, opencode.ContentPart{Type: "text", Text: imagePlaceholder})
		}
	}
	return parts
}

func partTiming(messageID string, kind messaging.TimingKind, ordinal int) *messaging.EventTiming {
	return &messaging.EventTiming{
		Kind:     kind,
		ID:       messaging.PartTimingID(messageID, kind, ordinal),
		ParentID: messageID,
		Status:   messaging.TimingStatusUnknown,
	}
}

func toolTiming(parentID, callID, name string, startedAt, completedAt int64, status string) *messaging.EventTiming {
	timing := messaging.EventTiming{
		Kind:        messaging.TimingKindTool,
		ID:          callID,
		ParentID:    parentID,
		Category:    messaging.ToolCategory(name),
		StartedAt:   startedAt,
		CompletedAt: completedAt,
		Status:      status,
	}
	if startedAt > 0 || completedAt > 0 {
		timing.Source = messaging.TimingSourceEngine
	}
	normalized := messaging.NormalizeTiming(timing)
	return &normalized
}

func toolTimingStatus(stateStatus string) string {
	switch stateStatus {
	case "completed":
		return messaging.TimingStatusCompleted
	case "error":
		return messaging.TimingStatusFailed
	case "running":
		return messaging.TimingStatusRunning
	default:
		return messaging.TimingStatusUnknown
	}
}

func encodeToolState(state toolState) json.RawMessage {
	encoded, err := json.Marshal(state)
	if err != nil {
		return nil
	}
	return encoded
}

func usageFields(usage *piUsage) (*opencode.TokenUsage, *opencode.Money) {
	if usage == nil {
		return nil, nil
	}
	var tokens *opencode.TokenUsage
	if usage.Input != 0 || usage.Output != 0 || usage.CacheRead != 0 || usage.CacheWrite != 0 || usage.TotalTokens != 0 {
		tokens = &opencode.TokenUsage{
			Input:      usage.Input,
			Output:     usage.Output,
			CacheRead:  usage.CacheRead,
			CacheWrite: usage.CacheWrite,
		}
	}
	var cost *opencode.Money
	if usage.Cost != nil && usage.Cost.Total != 0 {
		cost = &opencode.Money{Amount: usage.Cost.Total}
	}
	return tokens, cost
}

type callLocation struct {
	messageIndex int
	partIndex    int
	input        json.RawMessage
	start        int64
}

// storedEntry is one decoded session JSONL message entry.
type storedEntry struct {
	id  string
	msg piMessage
}

// toMessages converts stored PI message entries into control-plane messages.
// Tool results are folded into their originating assistant tool part; results
// without a matching call become their own assistant message.
func toMessages(sessionID string, entries []storedEntry) []opencode.Message {
	messages := make([]opencode.Message, 0, len(entries))
	calls := make(map[string]callLocation)

	for _, entry := range entries {
		msg := entry.msg
		blocks := parseContent(msg.Content)
		id := storedMessageID(sessionID, msg.Role, msg.Timestamp, entry.id)

		switch msg.Role {
		case "user":
			text := contentText(blocks)
			messages = append(messages, opencode.Message{
				ID:    id,
				Role:  "user",
				Text:  text,
				Parts: textParts(blocks),
				Time:  messageTime(msg.Timestamp),
			})

		case "assistant":
			text := contentText(blocks)
			parts := make([]opencode.ContentPart, 0, len(blocks))
			reasoningOrdinal, textOrdinal := 0, 0
			for _, block := range blocks {
				switch block.Type {
				case "text":
					if block.Text != "" {
						parts = append(parts, opencode.ContentPart{
							Type:   "text",
							Text:   block.Text,
							Timing: partTiming(id, messaging.TimingKindText, textOrdinal),
						})
						textOrdinal++
					}
				case "thinking":
					thinking := block.Thinking
					if thinking == "" {
						thinking = block.Text
					}
					if thinking != "" {
						parts = append(parts, opencode.ContentPart{
							Type:   "reasoning",
							Text:   thinking,
							Timing: partTiming(id, messaging.TimingKindReasoning, reasoningOrdinal),
						})
						reasoningOrdinal++
					}
				case "toolCall":
					part := opencode.ContentPart{
						Type:   "tool",
						Tool:   block.Name,
						Name:   block.Name,
						CallID: block.ID,
						State: encodeToolState(toolState{
							Status: "running",
							Input:  normalizeArguments(block.Arguments),
							Time:   &toolTime{Start: msg.Timestamp},
						}),
						Timing: toolTiming(
							id,
							block.ID,
							block.Name,
							msg.Timestamp,
							0,
							messaging.TimingStatusRunning,
						),
					}
					partIndex := len(parts)
					parts = append(parts, part)
					if block.ID != "" {
						calls[block.ID] = callLocation{
							messageIndex: len(messages),
							partIndex:    partIndex,
							input:        normalizeArguments(block.Arguments),
							start:        msg.Timestamp,
						}
					}
				}
			}
			message := opencode.Message{
				ID:     id,
				Role:   "assistant",
				Text:   text,
				Parts:  parts,
				Finish: msg.StopReason,
				Time:   messageTime(msg.Timestamp),
			}
			if msg.Provider != "" || msg.Model != "" {
				message.Model = &opencode.ModelRef{ProviderID: msg.Provider, ID: msg.Model}
			}
			message.Tokens, message.Cost = usageFields(msg.Usage)
			if msg.StopReason == "error" {
				message.Outcome = "error"
				message.Error = &opencode.MessageError{Type: "error", Message: msg.ErrorMessage}
			} else if msg.StopReason == "aborted" {
				message.Outcome = "interrupted"
			}
			messages = append(messages, message)

		case "toolResult":
			text := contentText(blocks)
			state := toolState{
				Status: "completed",
				Output: text,
				Time:   &toolTime{End: msg.Timestamp},
			}
			if msg.IsError {
				state.Status = "error"
				state.Error = text
			}
			location, ok := calls[msg.ToolCallID]
			if ok && location.messageIndex < len(messages) && location.partIndex < len(messages[location.messageIndex].Parts) {
				state.Input = location.input
				state.Time.Start = location.start
				part := &messages[location.messageIndex].Parts[location.partIndex]
				part.State = encodeToolState(state)
				name := part.Tool
				if name == "" {
					name = msg.ToolName
				}
				part.Timing = toolTiming(
					messages[location.messageIndex].ID,
					msg.ToolCallID,
					name,
					location.start,
					msg.Timestamp,
					toolTimingStatus(state.Status),
				)
				delete(calls, msg.ToolCallID)
				continue
			}
			standaloneID := storedMessageID(sessionID, "toolResult", msg.Timestamp, entry.id)
			part := opencode.ContentPart{
				Type:   "tool",
				Tool:   msg.ToolName,
				Name:   msg.ToolName,
				CallID: msg.ToolCallID,
				State:  encodeToolState(state),
				Timing: toolTiming(
					standaloneID,
					msg.ToolCallID,
					msg.ToolName,
					0,
					msg.Timestamp,
					toolTimingStatus(state.Status),
				),
			}
			messages = append(messages, opencode.Message{
				ID:    standaloneID,
				Role:  "assistant",
				Parts: []opencode.ContentPart{part},
			})

		case "bashExecution":
			state := toolState{
				Status: "completed",
				Output: msg.Output,
				Time:   &toolTime{Start: msg.Timestamp},
			}
			if msg.Cancelled || (msg.ExitCode != nil && *msg.ExitCode != 0) {
				state.Status = "error"
				state.Error = msg.Output
			}
			if encoded, err := json.Marshal(struct {
				Command string `json:"command"`
			}{Command: msg.Command}); err == nil {
				state.Input = encoded
			}
			bashID := storedMessageID(sessionID, "bash", msg.Timestamp, entry.id)
			part := opencode.ContentPart{
				Type:   "tool",
				Tool:   "bash",
				Name:   msg.Command,
				CallID: bashID,
				State:  encodeToolState(state),
				Timing: toolTiming(
					bashID,
					bashID,
					"bash",
					msg.Timestamp,
					0,
					toolTimingStatus(state.Status),
				),
			}
			messages = append(messages, opencode.Message{
				ID:    bashID,
				Role:  "assistant",
				Parts: []opencode.ContentPart{part},
			})
		}
	}
	return messages
}

func messageTime(timestamp int64) *opencode.MessageTime {
	if timestamp <= 0 {
		return nil
	}
	return &opencode.MessageTime{Created: timestamp}
}

func normalizeArguments(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil
	}
	return append(json.RawMessage(nil), trimmed...)
}

func parseEntryTime(value string) time.Time {
	if value == "" {
		return time.Time{}
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}
	}
	return parsed.UTC()
}

func messageTimestamp(msg piMessage) time.Time {
	if msg.Timestamp <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(msg.Timestamp).UTC()
}
