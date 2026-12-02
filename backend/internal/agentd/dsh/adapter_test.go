package dsh

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPageRecordsMapsUserAndAssistant(t *testing.T) {
	records := []json.RawMessage{
		json.RawMessage(`{"type":"event","event":{"type":"user/message","seq":1,"data":{"message":{"id":"m1","content":[{"type":"text","text":"hi"}]}}}}`),
		json.RawMessage(`{"type":"event","event":{"type":"assistant/message","seq":2,"data":{"message":{"id":"m2","content":[{"type":"text","text":"hello"}]}}}}`),
	}
	page, err := PageRecords("session-1", records, 100)
	if err != nil || len(page.Messages) != 2 {
		t.Fatalf("page = %+v, err = %v", page, err)
	}
	if page.Messages[0].Role != "user" || page.Messages[0].Text != "hi" {
		t.Fatalf("user = %+v", page.Messages[0])
	}
	if page.Messages[1].Role != "assistant" || page.Messages[1].Text != "hello" {
		t.Fatalf("assistant = %+v", page.Messages[1])
	}
}

func TestPageRecordsMergesToolCallAndResult(t *testing.T) {
	records := []json.RawMessage{
		json.RawMessage(`{"type":"event","event":{"type":"assistant/message","seq":1,"data":{"turn":1,"step":1,"message":{"id":"a1","content":[{"type":"text","text":"hello"}]}}}}`),
		json.RawMessage(`{"type":"event","event":{"type":"tool/call","seq":2,"data":{"turn":1,"step":1,"callId":"c1","name":"bash","arguments":"{\"command\":\"ls\"}"}}}`),
		json.RawMessage(`{"type":"event","event":{"type":"tool/result","seq":3,"data":{"turn":1,"step":1,"callId":"c1","error":null,"message":{"content":[{"type":"text","text":"out"}]}}}}`),
	}
	page, err := PageRecords("s", records, 100)
	if err != nil || len(page.Messages) != 1 {
		t.Fatalf("page = %+v, err = %v", page, err)
	}
	parts := page.Messages[0].Parts
	if len(parts) != 2 || parts[0].Type != "text" || parts[1].Type != "tool" {
		t.Fatalf("parts = %+v", parts)
	}
	part := parts[1]
	if part.Tool != "bash" || part.Name != "bash" || part.CallID != "c1" {
		t.Fatalf("tool part = %+v", part)
	}
	var state struct {
		Status string            `json:"status"`
		Input  map[string]string `json:"input"`
		Output string            `json:"output"`
		Error  string            `json:"error"`
	}
	if err := json.Unmarshal(part.State, &state); err != nil {
		t.Fatalf("state = %s: %v", part.State, err)
	}
	if state.Status != "completed" || state.Input["command"] != "ls" || state.Output != "out" || state.Error != "" {
		t.Fatalf("state = %+v", state)
	}
}

func TestPageRecordsMarksToolCallRunning(t *testing.T) {
	records := []json.RawMessage{
		json.RawMessage(`{"type":"event","event":{"type":"assistant/message","seq":1,"data":{"turn":1,"step":1,"message":{"id":"a1","content":[]}}}}`),
		json.RawMessage(`{"type":"event","event":{"type":"tool/call","seq":2,"data":{"turn":1,"step":1,"callId":"c1","name":"bash","arguments":"{}"}}}`),
	}
	page, err := PageRecords("s", records, 100)
	if err != nil || len(page.Messages) != 1 || len(page.Messages[0].Parts) != 1 {
		t.Fatalf("page = %+v, err = %v", page, err)
	}
	var state struct {
		Status string `json:"status"`
		Output string `json:"output"`
	}
	if err := json.Unmarshal(page.Messages[0].Parts[0].State, &state); err != nil {
		t.Fatal(err)
	}
	if state.Status != "running" || state.Output != "" {
		t.Fatalf("state = %+v", state)
	}
}

func TestPageRecordsMarksToolError(t *testing.T) {
	records := []json.RawMessage{
		json.RawMessage(`{"type":"event","event":{"type":"assistant/message","seq":1,"data":{"turn":1,"step":1,"message":{"id":"a1","content":[]}}}}`),
		json.RawMessage(`{"type":"event","event":{"type":"tool/call","seq":2,"data":{"turn":1,"step":1,"callId":"c1","name":"bash","arguments":"{}"}}}`),
		json.RawMessage(`{"type":"event","event":{"type":"tool/result","seq":3,"data":{"turn":1,"step":1,"callId":"c1","message":{"content":[{"type":"text","text":"failed"}],"isError":true},"error":{"name":"tool_error","code":"E","reason":"boom"}}}}`),
	}
	page, err := PageRecords("s", records, 100)
	if err != nil || len(page.Messages) != 1 || len(page.Messages[0].Parts) != 1 {
		t.Fatalf("page = %+v, err = %v", page, err)
	}
	var state struct {
		Status string `json:"status"`
		Output string `json:"output"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(page.Messages[0].Parts[0].State, &state); err != nil {
		t.Fatal(err)
	}
	if state.Status != "error" || state.Output != "failed" || state.Error != "boom" {
		t.Fatalf("state = %+v", state)
	}
}

func TestPageRecordsIgnoresUnrelatedEvents(t *testing.T) {
	records := []json.RawMessage{
		json.RawMessage(`{"type":"event","event":{"type":"turn/start","seq":1,"data":{"turn":1}}}`),
		json.RawMessage(`{"type":"event","event":{"type":"assistant/attempt","seq":2,"data":{"turn":1,"step":1}}}`),
		json.RawMessage(`{"type":"event","event":{"type":"step/start","seq":3,"data":{"turn":1,"step":1}}}`),
	}
	page, err := PageRecords("s", records, 100)
	if err != nil {
		t.Fatal(err)
	}
	if page.Messages == nil || len(page.Messages) != 0 {
		t.Fatalf("messages = %+v", page.Messages)
	}
}

func TestPageRecordsAcceptsDirectUserContent(t *testing.T) {
	// 真实 DSH 的 user/message 载荷就是消息本身，不再包一层 message。
	records := []json.RawMessage{
		json.RawMessage(`{"type":"event","event":{"type":"user/message","seq":5,"data":{"id":"u1","role":"user","content":[{"type":"text","text":"direct"}]}}}`),
	}
	page, err := PageRecords("s", records, 100)
	if err != nil || len(page.Messages) != 1 {
		t.Fatalf("page = %+v, err = %v", page, err)
	}
	if page.Messages[0].ID != "u1" || page.Messages[0].Text != "direct" {
		t.Fatalf("message = %+v", page.Messages[0])
	}
}

func TestPageRecordsFallsBackToEventID(t *testing.T) {
	records := []json.RawMessage{
		json.RawMessage(`{"type":"event","event":{"type":"user/message","seq":7,"data":{"content":[{"type":"text","text":"hi"}]}}}`),
	}
	page, err := PageRecords("session-1", records, 100)
	if err != nil || len(page.Messages) != 1 {
		t.Fatalf("page = %+v, err = %v", page, err)
	}
	if page.Messages[0].ID != "session-1:7" {
		t.Fatalf("id = %q", page.Messages[0].ID)
	}
}

func TestPageRecordsAttachesToolWithoutTurnStep(t *testing.T) {
	records := []json.RawMessage{
		json.RawMessage(`{"type":"event","event":{"type":"assistant/message","seq":1,"data":{"turn":2,"step":1,"message":{"id":"a1","content":[{"type":"text","text":"hello"}]}}}}`),
		json.RawMessage(`{"type":"event","event":{"type":"tool/call","seq":2,"data":{"callId":"c1","name":"bash","arguments":"{}"}}}`),
		json.RawMessage(`{"type":"event","event":{"type":"tool/result","seq":3,"data":{"callId":"c1","message":{"content":[{"type":"text","text":"out"}]}}}}`),
	}
	page, err := PageRecords("s", records, 100)
	if err != nil || len(page.Messages) != 1 || len(page.Messages[0].Parts) != 2 {
		t.Fatalf("page = %+v, err = %v", page, err)
	}
	part := page.Messages[0].Parts[1]
	if part.Type != "tool" || part.CallID != "c1" {
		t.Fatalf("part = %+v", part)
	}
	var state struct {
		Status string `json:"status"`
		Output string `json:"output"`
	}
	if err := json.Unmarshal(part.State, &state); err != nil {
		t.Fatal(err)
	}
	if state.Status != "completed" || state.Output != "out" {
		t.Fatalf("state = %+v", state)
	}
}

func TestPageRecordsLimitKeepsNewestInOrder(t *testing.T) {
	records := []json.RawMessage{
		json.RawMessage(`{"type":"event","event":{"type":"user/message","seq":1,"data":{"id":"m1","content":[{"type":"text","text":"one"}]}}}`),
		json.RawMessage(`{"type":"event","event":{"type":"user/message","seq":2,"data":{"id":"m2","content":[{"type":"text","text":"two"}]}}}`),
		json.RawMessage(`{"type":"event","event":{"type":"user/message","seq":3,"data":{"id":"m3","content":[{"type":"text","text":"three"}]}}}`),
	}
	page, err := PageRecords("s", records, 2)
	if err != nil || len(page.Messages) != 2 {
		t.Fatalf("page = %+v, err = %v", page, err)
	}
	if page.Messages[0].ID != "m2" || page.Messages[1].ID != "m3" {
		t.Fatalf("messages = %+v", page.Messages)
	}
	if page.Messages[0].Text != "two" || page.Messages[1].Text != "three" {
		t.Fatalf("text order = %+v", page.Messages)
	}
}

func TestHasToolError(t *testing.T) {
	cases := []struct {
		raw  string
		want bool
	}{
		{`null`, false},
		{`""`, false},
		{`{}`, false},
		{`"boom"`, true},
		{`{"reason":"boom"}`, true},
	}
	for _, c := range cases {
		if got := hasToolError(json.RawMessage(c.raw)); got != c.want {
			t.Fatalf("hasToolError(%s) = %v, want %v", c.raw, got, c.want)
		}
	}
}

func TestBuildFileDiffsTextAndBinary(t *testing.T) {
	summary := ChangesSummary{Files: []ChangesFile{
		{Path: "a.go", Display: "a.go", Added: 1, Deleted: 1},
		{Path: "b.bin", Display: "b.bin", Binary: true},
	}}
	diffs := []ChangesDiff{
		{Kind: "text", Hunks: []DiffHunk{{OldStart: 1, OldLines: 1, NewStart: 1, NewLines: 1, Lines: []string{"-old", "+new"}}}},
		{Kind: "binary"},
	}
	out := BuildFileDiffs(summary, diffs)
	if len(out) != 2 || !strings.Contains(out[0].Patch, "@@ -1,1 +1,1 @@") {
		t.Fatalf("out = %+v", out)
	}
	if !strings.Contains(out[0].Patch, "--- a/a.go\n") || !strings.Contains(out[0].Patch, "+++ b/a.go\n") {
		t.Fatalf("patch headers = %q", out[0].Patch)
	}
	if out[1].Patch != "" {
		t.Fatalf("binary patch = %q", out[1].Patch)
	}
}

func TestBuildFileDiffsStatusesAndDisplayFallback(t *testing.T) {
	summary := ChangesSummary{Files: []ChangesFile{
		{Path: "a.go", Display: "a.go", Added: 2},
		{Path: "b.go", Display: "b.go", Deleted: 3},
		{Path: "c.go", Display: "c.go", Added: 1, Deleted: 1},
		{Path: "dir/d.go", Added: 1},
	}}
	diffs := make([]ChangesDiff, len(summary.Files))
	out := BuildFileDiffs(summary, diffs)
	if len(out) != 4 {
		t.Fatalf("out = %+v", out)
	}
	want := []struct {
		file    string
		status  string
		added   int
		deleted int
	}{
		{"a.go", "added", 2, 0},
		{"b.go", "deleted", 0, 3},
		{"c.go", "modified", 1, 1},
		{"dir/d.go", "added", 1, 0},
	}
	for i, w := range want {
		got := out[i]
		if got.File != w.file || got.Status != w.status || got.Additions != w.added || got.Deletions != w.deleted {
			t.Fatalf("out[%d] = %+v, want %+v", i, got, w)
		}
	}
}
