package pi

import (
	"encoding/json"
	"testing"

	"github.com/insmtx/lework/backend/internal/agentd/opencode"
	"github.com/insmtx/lework/backend/pkg/messaging"
)

func decodeToolState(t *testing.T, part opencode.ContentPart) toolState {
	t.Helper()
	var state toolState
	if err := json.Unmarshal(part.State, &state); err != nil {
		t.Fatalf("decode tool state: %v", err)
	}
	return state
}

func TestToMessagesToolAndReasoningTiming(t *testing.T) {
	t.Run("assistant parts and folded tool result", func(t *testing.T) {
		entries := []storedEntry{
			{id: "a1", msg: piMessage{
				Role: "assistant",
				Content: []byte(`[
					{"type":"thinking","thinking":"plan"},
					{"type":"toolCall","id":"c1","name":"bash","arguments":{"command":"ls"}},
					{"type":"text","text":"done"}
				]`),
				Timestamp: 1000,
			}},
		}
		messages := toMessages("ses-1", entries)
		if len(messages) != 1 {
			t.Fatalf("messages = %d, want 1", len(messages))
		}
		msg := messages[0]
		msgID := "ses-1:a:1000"
		if msg.ID != msgID {
			t.Fatalf("message id = %q, want %q", msg.ID, msgID)
		}
		if len(msg.Parts) != 3 {
			t.Fatalf("parts = %+v, want 3", msg.Parts)
		}

		thinking := msg.Parts[0]
		if thinking.Type != "reasoning" || thinking.Timing == nil {
			t.Fatalf("thinking part = %+v", thinking)
		}
		if thinking.Timing.ID != msgID+":reasoning:0" {
			t.Fatalf("thinking timing id = %q", thinking.Timing.ID)
		}
		if thinking.Timing.Kind != messaging.TimingKindReasoning ||
			thinking.Timing.ParentID != msgID ||
			thinking.Timing.Status != messaging.TimingStatusUnknown ||
			thinking.Timing.Source != "" ||
			thinking.Timing.StartedAt != 0 || thinking.Timing.CompletedAt != 0 || thinking.Timing.DurationMS != 0 {
			t.Fatalf("thinking timing = %+v", thinking.Timing)
		}

		tool := msg.Parts[1]
		if tool.Type != "tool" || tool.Timing == nil {
			t.Fatalf("tool part = %+v", tool)
		}
		if tool.Timing.Kind != messaging.TimingKindTool ||
			tool.Timing.ID != "c1" ||
			tool.Timing.ParentID != msgID ||
			tool.Timing.Category != "shell" ||
			tool.Timing.StartedAt != 1000 ||
			tool.Timing.CompletedAt != 0 ||
			tool.Timing.DurationMS != 0 ||
			tool.Timing.Status != messaging.TimingStatusRunning ||
			tool.Timing.Source != messaging.TimingSourceEngine {
			t.Fatalf("tool timing = %+v", tool.Timing)
		}

		text := msg.Parts[2]
		if text.Type != "text" || text.Timing == nil {
			t.Fatalf("text part = %+v", text)
		}
		if text.Timing.Kind != messaging.TimingKindText ||
			text.Timing.ID != msgID+":text:0" ||
			text.Timing.ParentID != msgID ||
			text.Timing.Status != messaging.TimingStatusUnknown ||
			text.Timing.Source != "" ||
			text.Timing.StartedAt != 0 || text.Timing.CompletedAt != 0 {
			t.Fatalf("text timing = %+v", text.Timing)
		}

		entries = append(entries, storedEntry{id: "r1", msg: piMessage{
			Role:       "toolResult",
			ToolCallID: "c1",
			ToolName:   "bash",
			Content:    []byte(`[{"type":"text","text":"ok"}]`),
			Timestamp:  1600,
		}})
		messages = toMessages("ses-1", entries)
		if len(messages) != 1 {
			t.Fatalf("messages after toolResult = %d, want 1", len(messages))
		}
		tool = messages[0].Parts[1]
		if tool.Timing == nil {
			t.Fatal("folded tool missing timing")
		}
		if tool.Timing.CompletedAt != 1600 ||
			tool.Timing.DurationMS != 600 ||
			tool.Timing.Status != messaging.TimingStatusCompleted ||
			tool.Timing.Source != messaging.TimingSourceEngine ||
			tool.Timing.StartedAt != 1000 {
			t.Fatalf("folded tool timing = %+v", tool.Timing)
		}
		state := decodeToolState(t, tool)
		if state.Time == nil || state.Time.Start != 1000 || state.Time.End != 1600 {
			t.Fatalf("folded tool state time = %+v", state.Time)
		}
	})

	t.Run("error tool result", func(t *testing.T) {
		entries := []storedEntry{
			{id: "a1", msg: piMessage{
				Role:      "assistant",
				Content:   []byte(`[{"type":"toolCall","id":"c2","name":"bash","arguments":{"command":"false"}}]`),
				Timestamp: 1000,
			}},
			{id: "r1", msg: piMessage{
				Role:       "toolResult",
				ToolCallID: "c2",
				ToolName:   "bash",
				Content:    []byte(`[{"type":"text","text":"boom"}]`),
				IsError:    true,
				Timestamp:  1600,
			}},
		}
		messages := toMessages("ses-2", entries)
		if len(messages) != 1 {
			t.Fatalf("messages = %d, want 1", len(messages))
		}
		timing := messages[0].Parts[0].Timing
		if timing == nil {
			t.Fatal("tool missing timing")
		}
		if timing.Status != messaging.TimingStatusFailed ||
			timing.StartedAt != 1000 ||
			timing.CompletedAt != 1600 ||
			timing.DurationMS != 600 {
			t.Fatalf("error tool timing = %+v", timing)
		}
	})

	t.Run("standalone tool result has no fake start", func(t *testing.T) {
		entries := []storedEntry{
			{id: "r1", msg: piMessage{
				Role:       "toolResult",
				ToolCallID: "ghost",
				ToolName:   "read",
				Content:    []byte(`[{"type":"text","text":"x"}]`),
				Timestamp:  2600,
			}},
		}
		messages := toMessages("ses-3", entries)
		if len(messages) != 1 {
			t.Fatalf("messages = %d, want 1", len(messages))
		}
		timing := messages[0].Parts[0].Timing
		if timing == nil {
			t.Fatal("standalone tool missing timing")
		}
		if timing.StartedAt != 0 ||
			timing.CompletedAt != 2600 ||
			timing.DurationMS != 0 ||
			timing.Status != messaging.TimingStatusCompleted ||
			timing.Category != "read" ||
			timing.ID != "ghost" {
			t.Fatalf("standalone tool timing = %+v", timing)
		}
	})

	t.Run("bash execution", func(t *testing.T) {
		exitZero := 0
		entries := []storedEntry{
			{id: "b1", msg: piMessage{
				Role:      "bashExecution",
				Command:   "make",
				Output:    "ok",
				ExitCode:  &exitZero,
				Timestamp: 3000,
			}},
		}
		messages := toMessages("ses-4", entries)
		if len(messages) != 1 {
			t.Fatalf("messages = %d, want 1", len(messages))
		}
		timing := messages[0].Parts[0].Timing
		if timing == nil {
			t.Fatal("bash execution missing timing")
		}
		if timing.Category != "shell" ||
			timing.StartedAt != 3000 ||
			timing.CompletedAt != 0 ||
			timing.DurationMS != 0 ||
			timing.Status != messaging.TimingStatusCompleted ||
			timing.Source != messaging.TimingSourceEngine {
			t.Fatalf("bash timing = %+v", timing)
		}

		cancelled := toMessages("ses-4", []storedEntry{{
			id: "b2",
			msg: piMessage{
				Role:      "bashExecution",
				Command:   "sleep 10",
				Output:    "stopped",
				Cancelled: true,
				Timestamp: 3000,
			},
		}})
		if cancelled[0].Parts[0].Timing == nil ||
			cancelled[0].Parts[0].Timing.Status != messaging.TimingStatusFailed {
			t.Fatalf("cancelled bash timing = %+v", cancelled[0].Parts[0].Timing)
		}

		exitCode := 2
		failed := toMessages("ses-4", []storedEntry{{
			id: "b3",
			msg: piMessage{
				Role:      "bashExecution",
				Command:   "false",
				Output:    "err",
				ExitCode:  &exitCode,
				Timestamp: 3000,
			},
		}})
		if failed[0].Parts[0].Timing == nil ||
			failed[0].Parts[0].Timing.Status != messaging.TimingStatusFailed {
			t.Fatalf("non-zero bash timing = %+v", failed[0].Parts[0].Timing)
		}
	})
}
