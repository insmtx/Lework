package pi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/engine"
)

func TestParseVersionAndCompatible(t *testing.T) {
	major, minor, patch, ok := ParseVersion("pi 1.2.3")
	if !ok || major != 1 || minor != 2 || patch != 3 {
		t.Fatalf("ParseVersion() = %d.%d.%d, %v", major, minor, patch, ok)
	}
	if _, _, _, ok := ParseVersion("no version here"); ok {
		t.Fatal("ParseVersion() accepted output without a version")
	}
	if ok, reason := Compatible("pi 1.0.0"); !ok || reason != "" {
		t.Fatalf("Compatible(1.0.0) = %v, %q", ok, reason)
	}
	if ok, reason := Compatible("pi 0.9.9"); ok || reason == "" {
		t.Fatalf("Compatible(0.9.9) = %v, %q; want rejected", ok, reason)
	}
}

func TestParseSessionSkipsBadLinesAndDerivesMetadata(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	content := `{"type":"session","version":3,"id":"pi-uuid","timestamp":"2026-01-01T00:00:00Z","cwd":"/work"}
not json
{"type":"message","id":"u1","timestamp":"2026-01-01T00:00:01Z","message":{"role":"user","content":"fix the build","timestamp":1767225601000}}
{"type":"message","id":"a1","timestamp":"2026-01-01T00:00:02Z","message":{"role":"assistant","content":[{"type":"text","text":"done"}],"provider":"p1","model":"m1","stopReason":"stop","timestamp":1767225602000}}
{"type":"session_info","name":"Build fix"}
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	file, entries, err := parseSession(path)
	if err != nil {
		t.Fatalf("parseSession: %v", err)
	}
	if file.Info.ID != "pi-uuid" || file.Info.Engine != engine.PI || file.Info.Directory != "/work" {
		t.Fatalf("info = %+v", file.Info)
	}
	if file.Info.Title != "Build fix" || file.Info.Outcome != "succeeded" {
		t.Fatalf("title/outcome = %q/%q", file.Info.Title, file.Info.Outcome)
	}
	if file.Info.Model == nil || file.Info.Model.ProviderID != "p1" || file.Info.Model.ID != "m1" {
		t.Fatalf("model = %+v", file.Info.Model)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	if !file.Info.UpdatedAt.Equal(time.UnixMilli(1767225602000)) {
		t.Fatalf("updated = %v", file.Info.UpdatedAt)
	}
}

func TestToMessagesFoldsToolResultIntoAssistantPart(t *testing.T) {
	entries := []storedEntry{
		{id: "u1", msg: piMessage{Role: "user", Content: []byte(`"run ls"`), Timestamp: 1000}},
		{id: "a1", msg: piMessage{
			Role:      "assistant",
			Content:   []byte(`[{"type":"text","text":"checking"},{"type":"toolCall","id":"tc1","name":"bash","arguments":{"command":"ls"}}]`),
			Provider:  "p1",
			Model:     "m1",
			Timestamp: 2000,
		}},
		{id: "r1", msg: piMessage{
			Role:       "toolResult",
			ToolCallID: "tc1",
			ToolName:   "bash",
			Content:    []byte(`[{"type":"text","text":"ok"}]`),
			Timestamp:  3000,
		}},
	}
	messages := toMessages("ses-1", entries)
	if len(messages) != 2 {
		t.Fatalf("messages = %+v, want two", messages)
	}
	tool := messages[1].Parts[1]
	if tool.Type != "tool" || tool.CallID != "tc1" || tool.Tool != "bash" {
		t.Fatalf("tool part = %+v", tool)
	}
	var state toolState
	if err := json.Unmarshal(tool.State, &state); err != nil {
		t.Fatalf("tool state: %v", err)
	}
	if state.Status != "completed" || state.Output != "ok" {
		t.Fatalf("tool state = %+v", state)
	}
	if messages[0].Role != "user" || messages[0].Text != "run ls" {
		t.Fatalf("user message = %+v", messages[0])
	}
}

func TestSpawnRequiresApprovalExtension(t *testing.T) {
	if _, err := Spawn(t.Context(), SpawnConfig{Binary: "/nonexistent/pi"}, Callbacks{}); err == nil {
		t.Fatal("Spawn accepted a missing approval extension")
	}
	missing := filepath.Join(t.TempDir(), "missing.ts")
	if _, err := Spawn(t.Context(), SpawnConfig{Binary: "/nonexistent/pi", ExtensionPath: missing}, Callbacks{}); err == nil {
		t.Fatal("Spawn accepted a nonexistent approval extension")
	}
}
