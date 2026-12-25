package messaging

import (
	"fmt"
	"strings"
)

// TimingKind identifies the type of span described by an EventTiming.
type TimingKind string

const (
	TimingKindExecution TimingKind = "execution"
	TimingKindTurn      TimingKind = "turn"
	TimingKindStep      TimingKind = "step"
	TimingKindTool      TimingKind = "tool"
	TimingKindReasoning TimingKind = "reasoning"
	TimingKindText      TimingKind = "text"
	TimingKindApproval  TimingKind = "approval"
	TimingKindQuestion  TimingKind = "question"
)

// TimingSource records where timing values came from.
type TimingSource string

const (
	TimingSourceEngine  TimingSource = "engine"
	TimingSourceDerived TimingSource = "derived"
)

// EventTiming is the shared span contract consumed by engines, control plane and UI.
type EventTiming struct {
	Kind        TimingKind   `json:"kind"`
	ID          string       `json:"id,omitempty"`
	ParentID    string       `json:"parent_id,omitempty"`
	Category    string       `json:"category,omitempty"`
	StartedAt   int64        `json:"started_at,omitempty"`
	CompletedAt int64        `json:"completed_at,omitempty"`
	DurationMS  int64        `json:"duration_ms,omitempty"`
	Status      string       `json:"status,omitempty"`
	Source      TimingSource `json:"source,omitempty"`
}

const (
	TimingStatusRunning     = "running"
	TimingStatusCompleted   = "completed"
	TimingStatusFailed      = "failed"
	TimingStatusInterrupted = "interrupted"
	TimingStatusUnknown     = "unknown"
)

// ToolCategory maps engine tool names to the stable UI category set.
func ToolCategory(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "read", "read_file":
		return "read"
	case "write", "write_file":
		return "write"
	case "edit", "patch", "apply_patch", "filechange":
		return "edit"
	case "bash", "shell", "commandexecution":
		return "shell"
	case "grep", "glob", "websearch", "webfetch":
		return "search"
	case "task", "subagent", "skill":
		return "agent"
	default:
		return "other"
	}
}

// SecondsToMillis converts engine timestamps in seconds to Unix milliseconds.
func SecondsToMillis(seconds int64) int64 {
	if seconds <= 0 {
		return 0
	}
	return seconds * 1000
}

// NormalizeTiming derives DurationMS from start/end times and drops invalid durations.
func NormalizeTiming(t EventTiming) EventTiming {
	if t.DurationMS < 0 {
		t.DurationMS = 0
	}
	if t.StartedAt > 0 && t.CompletedAt > 0 {
		if t.CompletedAt < t.StartedAt {
			// 保留原始时间便于排查，但倒置区间不产生耗时。
			t.DurationMS = 0
		} else if t.DurationMS == 0 {
			t.DurationMS = t.CompletedAt - t.StartedAt
		}
	}
	return t
}

// PartTimingID builds the stable ID for a reasoning/text part within an assistant message.
func PartTimingID(messageID string, kind TimingKind, ordinal int) string {
	return fmt.Sprintf("%s:%s:%d", messageID, kind, ordinal)
}
