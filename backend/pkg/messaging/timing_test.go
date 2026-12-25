package messaging

import (
	"encoding/json"
	"testing"
)

func TestToolCategory(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"read", "read"},
		{"read_file", "read"},
		{"Read", "read"},
		{"write", "write"},
		{"write_file", "write"},
		{"Write", "write"},
		{"edit", "edit"},
		{"patch", "edit"},
		{"apply_patch", "edit"},
		{"fileChange", "edit"},
		{"bash", "shell"},
		{"shell", "shell"},
		{"commandExecution", "shell"},
		{"grep", "search"},
		{"glob", "search"},
		{"websearch", "search"},
		{"webfetch", "search"},
		{"task", "agent"},
		{"subagent", "agent"},
		{"skill", "agent"},
		{"unknown_tool", "other"},
		{"", "other"},
		{"  Read  ", "read"},
	}
	for _, tc := range cases {
		if got := ToolCategory(tc.name); got != tc.want {
			t.Errorf("ToolCategory(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestNormalizeTiming(t *testing.T) {
	t.Run("computes duration from times", func(t *testing.T) {
		got := NormalizeTiming(EventTiming{
			Kind:        TimingKindTool,
			StartedAt:   1000,
			CompletedAt: 2500,
		})
		if got.DurationMS != 1500 {
			t.Fatalf("DurationMS = %d, want 1500", got.DurationMS)
		}
	})

	t.Run("keeps explicit duration without filling times", func(t *testing.T) {
		got := NormalizeTiming(EventTiming{
			Kind:       TimingKindTool,
			DurationMS: 800,
		})
		if got.DurationMS != 800 {
			t.Fatalf("DurationMS = %d, want 800", got.DurationMS)
		}
		if got.StartedAt != 0 || got.CompletedAt != 0 {
			t.Fatalf("times = (%d,%d), want (0,0)", got.StartedAt, got.CompletedAt)
		}
	})

	t.Run("missing times yields zero duration", func(t *testing.T) {
		got := NormalizeTiming(EventTiming{Kind: TimingKindTool})
		if got.DurationMS != 0 {
			t.Fatalf("DurationMS = %d, want 0", got.DurationMS)
		}
	})

	t.Run("reverse times clears duration but keeps times", func(t *testing.T) {
		got := NormalizeTiming(EventTiming{
			Kind:        TimingKindTool,
			StartedAt:   2500,
			CompletedAt: 1000,
			DurationMS:  500,
		})
		if got.DurationMS != 0 {
			t.Fatalf("DurationMS = %d, want 0", got.DurationMS)
		}
		if got.StartedAt != 2500 || got.CompletedAt != 1000 {
			t.Fatalf("times = (%d,%d), want (2500,1000)", got.StartedAt, got.CompletedAt)
		}
	})

	t.Run("negative duration cleared", func(t *testing.T) {
		got := NormalizeTiming(EventTiming{
			Kind:       TimingKindTool,
			DurationMS: -1,
		})
		if got.DurationMS != 0 {
			t.Fatalf("DurationMS = %d, want 0", got.DurationMS)
		}
	})

	t.Run("equal times yields valid zero duration", func(t *testing.T) {
		got := NormalizeTiming(EventTiming{
			Kind:        TimingKindTool,
			StartedAt:   1500,
			CompletedAt: 1500,
		})
		if got.DurationMS != 0 {
			t.Fatalf("DurationMS = %d, want 0", got.DurationMS)
		}
		if got.StartedAt != 1500 || got.CompletedAt != 1500 {
			t.Fatalf("times = (%d,%d), want (1500,1500)", got.StartedAt, got.CompletedAt)
		}
	})
}

func TestSecondsToMillis(t *testing.T) {
	if got := SecondsToMillis(2); got != 2000 {
		t.Errorf("SecondsToMillis(2) = %d, want 2000", got)
	}
	if got := SecondsToMillis(0); got != 0 {
		t.Errorf("SecondsToMillis(0) = %d, want 0", got)
	}
	if got := SecondsToMillis(-3); got != 0 {
		t.Errorf("SecondsToMillis(-3) = %d, want 0", got)
	}
}

func TestPartTimingID(t *testing.T) {
	if got := PartTimingID("m1", TimingKindReasoning, 2); got != "m1:reasoning:2" {
		t.Fatalf("PartTimingID = %q, want %q", got, "m1:reasoning:2")
	}
}

func TestEventTimingJSONRoundTrip(t *testing.T) {
	in := EventTiming{
		Kind:        TimingKindTool,
		ID:          "call_1",
		ParentID:    "msg_1",
		Category:    "read",
		StartedAt:   1000,
		CompletedAt: 2500,
		DurationMS:  1500,
		Status:      TimingStatusCompleted,
		Source:      TimingSourceEngine,
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("unmarshal map: %v", err)
	}
	wantFields := map[string]string{
		"kind":         `"tool"`,
		"id":           `"call_1"`,
		"parent_id":    `"msg_1"`,
		"category":     `"read"`,
		"status":       `"completed"`,
		"source":       `"engine"`,
		"duration_ms":  "1500",
		"started_at":   "1000",
		"completed_at": "2500",
	}
	for key, want := range wantFields {
		got, ok := fields[key]
		if !ok {
			t.Errorf("missing JSON field %q", key)
			continue
		}
		if string(got) != want {
			t.Errorf("field %q = %s, want %s", key, got, want)
		}
	}
	var out EventTiming
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if out != in {
		t.Fatalf("round trip = %+v, want %+v", out, in)
	}

	zeroRaw, err := json.Marshal(EventTiming{Kind: TimingKindTool})
	if err != nil {
		t.Fatalf("marshal zero: %v", err)
	}
	var zeroFields map[string]json.RawMessage
	if err := json.Unmarshal(zeroRaw, &zeroFields); err != nil {
		t.Fatalf("unmarshal zero map: %v", err)
	}
	if _, ok := zeroFields["duration_ms"]; ok {
		t.Errorf("zero duration_ms should be omitted, got %s", zeroRaw)
	}
	for _, key := range []string{"id", "parent_id", "category", "started_at", "completed_at", "status", "source"} {
		if _, ok := zeroFields[key]; ok {
			t.Errorf("empty field %q should be omitted, got %s", key, zeroRaw)
		}
	}
	if string(zeroFields["kind"]) != `"tool"` {
		t.Errorf("kind = %s, want %q", zeroFields["kind"], "tool")
	}
}
