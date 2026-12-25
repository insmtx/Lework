package dsh

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/insmtx/lework/backend/internal/agentd/opencode"
	"github.com/insmtx/lework/backend/pkg/messaging"
)

func TestPageRecordsMapsTimesUsageAndModel(t *testing.T) {
	records := []json.RawMessage{
		json.RawMessage(`{"type":"event","event":{"type":"turn/start","seq":1,"time":900,"data":{"turn":1}}}`),
		json.RawMessage(`{"type":"event","event":{"type":"user/message","seq":2,"time":1000,"data":{"id":"u1","content":[{"type":"text","text":"hi"}]}}}`),
		json.RawMessage(`{"type":"event","event":{"type":"assistant/message","seq":3,"time":5000,"data":{` +
			`"turn":1,"step":1,"message":{"id":"a1","source":{"kind":"model","provider":"p","model":"m"},"content":[{"type":"text","text":"ok"}]},` +
			`"stream":[{"type":"chunk","time":2000},{"type":"reasoning-chunks","time0":2100,"dt":[0]}],` +
			`"usage":{"inputTokens":12,"outputTokens":3,"reasoningTokens":2,"cacheReadTokens":4,"cacheWriteTokens":5}}}}`),
	}
	page, err := PageRecords("s", records, 100)
	if err != nil || len(page.Messages) != 2 {
		t.Fatalf("page = %+v, err = %v", page, err)
	}
	user := page.Messages[0]
	if user.Time == nil || user.Time.Created != 1000 {
		t.Fatalf("user time = %+v", user.Time)
	}
	assistant := page.Messages[1]
	if assistant.Time == nil || assistant.Time.Created != 2000 || assistant.Time.Completed != 5000 {
		t.Fatalf("assistant time = %+v", assistant.Time)
	}
	if assistant.Tokens == nil || assistant.Tokens.Input != 12 || assistant.Tokens.Output != 3 ||
		assistant.Tokens.Reasoning != 2 || assistant.Tokens.CacheRead != 4 || assistant.Tokens.CacheWrite != 5 {
		t.Fatalf("assistant tokens = %+v", assistant.Tokens)
	}
	if assistant.Model == nil || assistant.Model.ProviderID != "p" || assistant.Model.ID != "m" {
		t.Fatalf("assistant model = %+v", assistant.Model)
	}
}

func TestPageRecordsFallsBackToStepStartAndLeavesTokensUnknown(t *testing.T) {
	records := []json.RawMessage{
		json.RawMessage(`{"type":"event","event":{"type":"step/start","seq":1,"time":1500,"data":{"turn":1,"step":1}}}`),
		json.RawMessage(`{"type":"event","event":{"type":"assistant/message","seq":2,"time":4000,"data":{` +
			`"turn":1,"step":1,"message":{"id":"a1","content":[{"type":"text","text":"ok"}]}}}}`),
	}
	page, err := PageRecords("s", records, 100)
	if err != nil || len(page.Messages) != 1 {
		t.Fatalf("page = %+v, err = %v", page, err)
	}
	msg := page.Messages[0]
	if msg.Time == nil || msg.Time.Created != 1500 || msg.Time.Completed != 4000 {
		t.Fatalf("time = %+v", msg.Time)
	}
	if msg.Tokens != nil {
		t.Fatalf("tokens = %+v, want nil", msg.Tokens)
	}
}

func TestPageRecordsSkipsUsageForInterruptedAssistant(t *testing.T) {
	records := []json.RawMessage{
		json.RawMessage(`{"type":"event","event":{"type":"assistant/message","seq":1,"time":4000,"data":{` +
			`"turn":1,"step":1,"interrupted":true,"message":{"id":"a1","content":[{"type":"text","text":"partial"}]},` +
			`"usage":{"inputTokens":10,"outputTokens":2}}}}`),
	}
	page, err := PageRecords("s", records, 100)
	if err != nil || len(page.Messages) != 1 {
		t.Fatalf("page = %+v, err = %v", page, err)
	}
	if page.Messages[0].Time != nil {
		t.Fatalf("time = %+v, want nil for interrupted turn", page.Messages[0].Time)
	}
}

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

func TestEventFromFrameMapsOuterFrames(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"title", `{"type":"item","value":{"type":"event","event":{"type":"session/title","seq":1,"data":{"title":"T"}}}}`, "session.updated"},
		{"approval", `{"type":"waterfall","event":"approval/request","eventId":"e1","agentId":"s1","request":{"toolName":"bash","callId":"c1","reason":"r"}}`, "permission.asked"},
		{"questions", `{"type":"waterfall","event":"user-questions/request","eventId":"e2","agentId":"s1","request":{"questions":[{"id":"q1","question":"Q?"}]}}`, "form.created"},
		{"removed", `{"type":"emit","event":"api-session/removed","args":["s1"]}`, "session.deleted"},
		{"added", `{"type":"emit","event":"api-session/added","args":[{"sessionId":"s1","parentSessionId":"p1","projections":{"values":{"title":"T"}}}]}`, "session.created"},
		{"status", `{"type":"emit","event":"api-session/status","args":["s1",true]}`, "session.updated"},
		{"activity", `{"type":"emit","event":"api-session/activity","args":["s1",123]}`, "session.updated"},
		{"tool-call", `{"type":"item","value":{"type":"event","event":{"type":"tool/call","seq":2,"data":{"callId":"c1"}}}}`, "session.tool.called"},
		{"tool-result", `{"type":"item","value":{"type":"event","event":{"type":"tool/result","seq":3,"data":{"turn":1,"step":1,"message":{"toolCallId":"c1","content":[{"type":"text","text":"out"}]}}}}}`, "session.tool.success"},
		{"changes", `{"type":"item","value":{"type":"event","event":{"type":"workspace/changes","seq":9,"data":{"turn":2}}}}`, "session.updated"},
		{"assistant-message", `{"type":"item","value":{"type":"event","event":{"type":"assistant/message","seq":4,"data":{}}}}`, "session.updated"},
		{"turn-start", `{"type":"item","value":{"type":"event","event":{"type":"turn/start","seq":5,"data":{}}}}`, "session.execution.started"},
		{"stream-start", `{"type":"item","value":{"type":"assistant-stream","frame":{"type":"start","attemptId":"a1","index":0},"ordinal":1}}`, "session.execution.started"},
	}
	for _, c := range cases {
		got := EventFromFrame(json.RawMessage(c.in))
		if got == nil || got.Type != c.want {
			t.Errorf("%s => %+v, want %s", c.name, got, c.want)
		}
	}
}

func TestEventFromFrameStreamDeltas(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			"text",
			`{"type":"item","value":{"type":"assistant-stream","frame":{"type":"chunk","attemptId":"a1","index":2,"chunk":{"type":"text-delta","index":0,"text":"hi"}},"ordinal":1}}`,
			"session.text.delta",
		},
		{
			"reasoning",
			`{"type":"item","value":{"type":"assistant-stream","frame":{"type":"chunk","attemptId":"a1","index":2,"chunk":{"type":"reasoning-delta","index":1,"text":"think"}},"ordinal":1}}`,
			"session.reasoning.delta",
		},
		{
			"other-chunk",
			`{"type":"item","value":{"type":"assistant-stream","frame":{"type":"chunk","attemptId":"a1","index":2,"chunk":{"type":"tool-call","index":1}}}}`,
			"",
		},
	}
	for _, c := range cases {
		got := EventFromFrame(json.RawMessage(c.in))
		if c.want == "" {
			if got != nil {
				t.Errorf("%s => %+v, want nil", c.name, got)
			}
			continue
		}
		if got == nil || got.Type != c.want {
			t.Fatalf("%s => %+v, want %s", c.name, got, c.want)
		}
		var data struct {
			AssistantMessageID string `json:"assistantMessageID"`
			Ordinal            int    `json:"ordinal"`
			Delta              string `json:"delta"`
		}
		if err := json.Unmarshal(got.Data, &data); err != nil {
			t.Fatal(err)
		}
		if data.AssistantMessageID != "a1" || data.Ordinal != 0 || data.Delta == "" {
			t.Errorf("%s data = %+v", c.name, data)
		}
	}
}

func TestFrameTranslatorAlignsTimingIDsWithHistory(t *testing.T) {
	raw, err := os.ReadFile("testdata/page_records_timing.json")
	if err != nil {
		t.Fatal(err)
	}
	var records []json.RawMessage
	if err := json.Unmarshal(raw, &records); err != nil {
		t.Fatal(err)
	}
	page, err := PageRecords("s", records, 100)
	if err != nil {
		t.Fatal(err)
	}
	historyIDs := make(map[string]string)
	for _, msg := range page.Messages {
		if msg.ID != "a1" {
			continue
		}
		for _, part := range msg.Parts {
			if part.Timing == nil {
				continue
			}
			if part.Type == "reasoning" || part.Type == "text" {
				historyIDs[part.Type] = part.Timing.ID
			}
		}
	}
	if historyIDs["reasoning"] == "" || historyIDs["text"] == "" {
		t.Fatalf("fixture missing a1 timing IDs: %+v", historyIDs)
	}

	translator := NewFrameTranslator()
	frames := []string{
		`{"type":"item","value":{"type":"assistant-stream","frame":{"type":"start","attemptId":"a1","index":0},"ordinal":1}}`,
		`{"type":"item","value":{"type":"assistant-stream","frame":{"type":"chunk","attemptId":"a1","index":2,"chunk":{"type":"text-delta","index":0,"text":"检查完成"}},"ordinal":2}}`,
		`{"type":"item","value":{"type":"assistant-stream","frame":{"type":"chunk","attemptId":"a1","index":3,"chunk":{"type":"reasoning-delta","index":1,"text":"先分析"}},"ordinal":3}}`,
		`{"type":"item","value":{"type":"assistant-stream","frame":{"type":"end","attemptId":"a1","index":4,"outcome":{"kind":"committed","eventType":"assistant/message","seq":3}},"ordinal":4}}`,
	}
	var events []opencode.Event
	for _, frame := range frames {
		events = append(events, translator.Translate(json.RawMessage(frame))...)
	}

	deltaOrdinals := make(map[string]int)
	for _, ev := range events {
		var kind string
		switch ev.Type {
		case "session.text.delta":
			kind = "text"
		case "session.reasoning.delta":
			kind = "reasoning"
		default:
			continue
		}
		data := decodeTextDelta(t, ev)
		if got := messaging.PartTimingID(data.AssistantMessageID, messaging.TimingKind(kind), data.Ordinal); got != historyIDs[kind] {
			t.Fatalf("%s delta timing id = %s, want %s", kind, got, historyIDs[kind])
		}
		deltaOrdinals[kind] = data.Ordinal
	}
	if len(deltaOrdinals) != 2 {
		t.Fatalf("delta events = %+v, want text and reasoning", events)
	}

	endedOrdinals := make(map[string]int)
	for _, ev := range events {
		var kind string
		switch ev.Type {
		case "session.text.ended":
			kind = "text"
		case "session.reasoning.ended":
			kind = "reasoning"
		default:
			continue
		}
		data := decodeTextEnded(t, ev)
		if data.AssistantMessageID != "a1" || data.Ordinal != deltaOrdinals[kind] {
			t.Fatalf("%s ended = %+v, want ordinal %d", kind, data, deltaOrdinals[kind])
		}
		endedOrdinals[kind] = data.Ordinal
	}
	if len(endedOrdinals) != 2 {
		t.Fatalf("ended events = %+v, want text and reasoning", events)
	}
}

func TestFrameTranslatorOrdinalsMultipleParts(t *testing.T) {
	translator := NewFrameTranslator()
	translator.Translate(json.RawMessage(`{"type":"item","value":{"type":"assistant-stream","frame":{"type":"start","attemptId":"a1","index":0}}}`))

	cases := []struct {
		frame string
		want  int
	}{
		{`{"type":"item","value":{"type":"assistant-stream","frame":{"type":"chunk","attemptId":"a1","index":1,"chunk":{"type":"text-delta","index":0,"text":"a"}}}}`, 0},
		{`{"type":"item","value":{"type":"assistant-stream","frame":{"type":"chunk","attemptId":"a1","index":2,"chunk":{"type":"reasoning-delta","index":1,"text":"r"}}}}`, 0},
		{`{"type":"item","value":{"type":"assistant-stream","frame":{"type":"chunk","attemptId":"a1","index":3,"chunk":{"type":"text-delta","index":2,"text":"b"}}}}`, 1},
		{`{"type":"item","value":{"type":"assistant-stream","frame":{"type":"chunk","attemptId":"a1","index":4,"chunk":{"type":"text-delta","text":"c"}}}}`, 2},
	}
	for i, c := range cases {
		events := translator.Translate(json.RawMessage(c.frame))
		if len(events) != 1 {
			t.Fatalf("case %d events = %+v", i, events)
		}
		data := decodeTextDelta(t, events[0])
		if data.AssistantMessageID != "a1" || data.Ordinal != c.want {
			t.Fatalf("case %d data = %+v, want ordinal %d", i, data, c.want)
		}
	}
}

func decodeTextDelta(t *testing.T, ev opencode.Event) textDeltaData {
	t.Helper()
	var data textDeltaData
	if err := json.Unmarshal(ev.Data, &data); err != nil {
		t.Fatal(err)
	}
	return data
}

func decodeTextEnded(t *testing.T, ev opencode.Event) textEndedData {
	t.Helper()
	var data textEndedData
	if err := json.Unmarshal(ev.Data, &data); err != nil {
		t.Fatal(err)
	}
	return data
}

func TestEventFromFrameStreamEnd(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{`{"type":"item","value":{"type":"assistant-stream","frame":{"type":"end","attemptId":"a1","index":1,"outcome":{"kind":"committed","eventType":"assistant/message","seq":3}}}}`, "session.text.ended"},
		{`{"type":"item","value":{"type":"assistant-stream","frame":{"type":"end","attemptId":"a1","index":1,"outcome":{"kind":"committed","eventType":"assistant/attempt","seq":3}}}}`, ""},
		{`{"type":"item","value":{"type":"assistant-stream","frame":{"type":"end","attemptId":"a1","index":1,"outcome":{"kind":"abandoned"}}}}`, "session.execution.failed"},
	}
	for _, c := range cases {
		got := EventFromFrame(json.RawMessage(c.in))
		if c.want == "" && got != nil {
			t.Errorf("%s => %+v, want nil", c.in, got)
		}
		if c.want != "" && (got == nil || got.Type != c.want) {
			t.Errorf("%s => %+v, want %s", c.in, got, c.want)
		}
	}
}

func TestEventFromFrameTurnEndKinds(t *testing.T) {
	cases := []struct {
		kind string
		want string
	}{
		{"completed", "session.execution.succeeded"},
		{"forked", "session.execution.succeeded"},
		{"aborted", "session.execution.interrupted"},
		{"interrupted", "session.execution.interrupted"},
		{"error", "session.execution.failed"},
		{"blocked", "session.execution.failed"},
		{"max-tokens", "session.execution.failed"},
		{"unknown", ""},
	}
	for _, c := range cases {
		in := `{"type":"item","value":{"type":"event","event":{"type":"turn/end","seq":1,"data":{"turn":1,"reason":{"kind":"` + c.kind + `"}}}}}`
		got := EventFromFrame(json.RawMessage(in))
		if c.want == "" && got != nil {
			t.Errorf("%s => %+v, want nil", c.kind, got)
		}
		if c.want != "" && (got == nil || got.Type != c.want) {
			t.Errorf("%s => %+v, want %s", c.kind, got, c.want)
		}
	}
}

func TestEventFromFrameSkipsInternalEvents(t *testing.T) {
	cases := []string{
		`{"type":"item","value":{"type":"event","event":{"type":"step/start","seq":1,"data":{}}}}`,
		`{"type":"item","value":{"type":"event","event":{"type":"step/end","seq":2,"data":{}}}}`,
		`{"type":"item","value":{"type":"event","event":{"type":"assistant/attempt","seq":3,"data":{}}}}`,
		`{"type":"ready"}`,
		`not json`,
	}
	for _, in := range cases {
		if got := EventFromFrame(json.RawMessage(in)); got != nil {
			t.Errorf("%s => %+v, want nil", in, got)
		}
	}
}

func TestEventFromFrameMapsPayloadFields(t *testing.T) {
	ev := EventFromFrame(json.RawMessage(`{"type":"item","value":{"type":"event","event":{"type":"workspace/changes","seq":9,"data":{"turn":2}}}}`))
	var changes struct {
		Seq  int `json:"seq"`
		Turn int `json:"turn"`
	}
	if ev == nil || json.Unmarshal(ev.Data, &changes) != nil || changes.Seq != 9 || changes.Turn != 2 {
		t.Fatalf("changes = %+v, ev = %+v", changes, ev)
	}

	ev = EventFromFrame(json.RawMessage(`{"type":"item","value":{"type":"event","event":{"type":"tool/call","seq":2,"data":{"callId":"c1"}}}}`))
	var tool struct {
		ID string `json:"id"`
	}
	if ev == nil || json.Unmarshal(ev.Data, &tool) != nil || tool.ID != "c1" {
		t.Fatalf("tool = %+v, ev = %+v", tool, ev)
	}

	// 真实 tool/result 把 callId 放在 message.toolCallId。
	ev = EventFromFrame(json.RawMessage(`{"type":"item","value":{"type":"event","event":{"type":"tool/result","seq":3,"data":{"turn":1,"step":1,"message":{"toolCallId":"c2","content":[{"type":"text","text":"out"}]}}}}}`))
	if ev == nil || json.Unmarshal(ev.Data, &tool) != nil || tool.ID != "c2" {
		t.Fatalf("tool result = %+v, ev = %+v", tool, ev)
	}

	ev = EventFromFrame(json.RawMessage(`{"type":"item","value":{"type":"event","event":{"type":"session/title","seq":1,"data":{"title":"T"}}}}`))
	var title struct {
		Title string `json:"title"`
	}
	if ev == nil || json.Unmarshal(ev.Data, &title) != nil || title.Title != "T" {
		t.Fatalf("title = %+v, ev = %+v", title, ev)
	}

	// follow 事件本身没有会话 id，SessionID 留给 Backend 按所属 follow 填。
	if ev.SessionID != "" {
		t.Fatalf("SessionID = %q, want empty", ev.SessionID)
	}
}

func TestEventFromFrameApproval(t *testing.T) {
	in := `{"type":"waterfall","event":"approval/request","eventId":"e1","agentId":"s1","request":{"toolName":"bash","callId":"c1","reason":"r"}}`
	ev := EventFromFrame(json.RawMessage(in))
	if ev == nil || ev.Type != "permission.asked" || ev.SessionID != "s1" {
		t.Fatalf("ev = %+v", ev)
	}
	var perm opencode.PermissionRequest
	if err := json.Unmarshal(ev.Data, &perm); err != nil {
		t.Fatal(err)
	}
	if perm.ID != "e1" || perm.SessionID != "s1" || perm.Action != "bash" || perm.Message != "r" {
		t.Fatalf("perm = %+v", perm)
	}
	if len(perm.Resources) != 1 || perm.Resources[0] != "c1" {
		t.Fatalf("resources = %+v", perm.Resources)
	}

	ev = EventFromFrame(json.RawMessage(`{"type":"waterfall","event":"approval/request","eventId":"e1","agentId":"s1","request":{"toolName":"bash","reason":"why"}}`))
	if err := json.Unmarshal(ev.Data, &perm); err != nil {
		t.Fatal(err)
	}
	if len(perm.Resources) != 1 || perm.Resources[0] != "why" {
		t.Fatalf("fallback resources = %+v", perm.Resources)
	}

	// displayReason 是 locale 映射，优先英文展示；Resources 仍是 callId。
	in = `{"type":"waterfall","event":"approval/request","eventId":"e4","agentId":"s1","request":{"toolName":"bash","callId":"c1","reason":"r","displayReason":{"en":"Run bash","zh":"运行 bash"}}}`
	ev = EventFromFrame(json.RawMessage(in))
	if err := json.Unmarshal(ev.Data, &perm); err != nil {
		t.Fatal(err)
	}
	if perm.Message != "Run bash" || len(perm.Resources) != 1 || perm.Resources[0] != "c1" {
		t.Fatalf("display perm = %+v", perm)
	}

	// 没有 en 时取任意非空语言，再回退 reason。
	ev = EventFromFrame(json.RawMessage(`{"type":"waterfall","event":"approval/request","eventId":"e5","agentId":"s1","request":{"toolName":"bash","reason":"r","displayReason":{"zh":"运行 bash"}}}`))
	if err := json.Unmarshal(ev.Data, &perm); err != nil {
		t.Fatal(err)
	}
	if perm.Message != "运行 bash" || len(perm.Resources) != 1 || perm.Resources[0] != "运行 bash" {
		t.Fatalf("zh perm = %+v", perm)
	}
}

func TestEventFromFrameQuestions(t *testing.T) {
	in := `{"type":"waterfall","event":"user-questions/request","eventId":"e2","agentId":"s1","request":{"questions":[` +
		`{"id":"q1","question":"Pick","detail":"d","header":"Header","options":[{"label":"A"},{"label":"B","description":"bd"}]},` +
		`{"id":"q2","question":"Free"},` +
		`{"id":"q3","question":"Many","multiSelect":true,"options":[{"label":"X"}]}]}}`
	ev := EventFromFrame(json.RawMessage(in))
	if ev == nil || ev.Type != "form.created" || ev.SessionID != "s1" {
		t.Fatalf("ev = %+v", ev)
	}
	var payload struct {
		Form opencode.FormInfo `json:"form"`
	}
	if err := json.Unmarshal(ev.Data, &payload); err != nil {
		t.Fatal(err)
	}
	form := payload.Form
	if form.ID != "e2" || form.SessionID != "s1" || form.Title != "Header" {
		t.Fatalf("form = %+v", form)
	}
	want := []struct {
		key, kind, title string
		options          int
	}{
		{"q1", "select", "Pick", 2},
		{"q1__custom", "text", "其他", 0},
		{"q2", "text", "Free", 0},
		{"q3", "multiselect", "Many", 1},
		{"q3__custom", "text", "其他", 0},
	}
	if len(form.Fields) != len(want) {
		t.Fatalf("fields = %+v", form.Fields)
	}
	for i, w := range want {
		field := form.Fields[i]
		if field.Key != w.key || field.Type != w.kind || field.Title != w.title || len(field.Options) != w.options {
			t.Fatalf("field[%d] = %+v, want %+v", i, field, w)
		}
	}
	if form.Fields[0].Description != "d" || form.Fields[0].Options[0].Value != "A" || form.Fields[0].Options[0].Label != "A" {
		t.Fatalf("q1 = %+v", form.Fields[0])
	}
	if form.Fields[0].Options[1].Description != "bd" {
		t.Fatalf("q1 option = %+v", form.Fields[0].Options[1])
	}

	// 没有 header 时使用兜底标题。
	ev = EventFromFrame(json.RawMessage(`{"type":"waterfall","event":"user-questions/request","eventId":"e3","agentId":"s1","request":{"questions":[{"id":"q1","question":"Q"}]}}`))
	if err := json.Unmarshal(ev.Data, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Form.Title != "需要你的回答" {
		t.Fatalf("title = %q", payload.Form.Title)
	}
}

func TestPageRecordsTiming(t *testing.T) {
	raw, err := os.ReadFile("testdata/page_records_timing.json")
	if err != nil {
		t.Fatal(err)
	}
	var records []json.RawMessage
	if err := json.Unmarshal(raw, &records); err != nil {
		t.Fatal(err)
	}
	page, err := PageRecords("s", records, 100)
	if err != nil || len(page.Messages) != 3 {
		t.Fatalf("page = %+v, err = %v", page, err)
	}

	findMessage := func(id string) opencode.Message {
		t.Helper()
		for _, msg := range page.Messages {
			if msg.ID == id {
				return msg
			}
		}
		t.Fatalf("message %q not found", id)
		return opencode.Message{}
	}
	findPart := func(msg opencode.Message, partType string) opencode.ContentPart {
		t.Helper()
		for _, part := range msg.Parts {
			if part.Type == partType {
				return part
			}
		}
		t.Fatalf("message %q missing %s part: %+v", msg.ID, partType, msg.Parts)
		return opencode.ContentPart{}
	}
	findTool := func(msg opencode.Message, callID string) opencode.ContentPart {
		t.Helper()
		for _, part := range msg.Parts {
			if part.Type == "tool" && part.CallID == callID {
				return part
			}
		}
		t.Fatalf("message %q missing tool %q: %+v", msg.ID, callID, msg.Parts)
		return opencode.ContentPart{}
	}

	assistant := findMessage("a1")
	if len(assistant.Parts) != 3 {
		t.Fatalf("assistant parts = %+v", assistant.Parts)
	}
	reasoning := findPart(assistant, "reasoning")
	if reasoning.Text != "先分析" || reasoning.Timing == nil {
		t.Fatalf("reasoning part = %+v", reasoning)
	}
	if reasoning.Timing.Kind != messaging.TimingKindReasoning ||
		reasoning.Timing.ID != "a1:reasoning:0" ||
		reasoning.Timing.ParentID != "a1" ||
		reasoning.Timing.StartedAt != 2000 ||
		reasoning.Timing.CompletedAt != 5000 ||
		reasoning.Timing.DurationMS != 3000 ||
		reasoning.Timing.Status != messaging.TimingStatusCompleted ||
		reasoning.Timing.Source != messaging.TimingSourceEngine {
		t.Fatalf("reasoning timing = %+v", reasoning.Timing)
	}

	text := findPart(assistant, "text")
	if text.Timing == nil {
		t.Fatalf("text part = %+v", text)
	}
	if text.Timing.Kind != messaging.TimingKindText ||
		text.Timing.ID != "a1:text:0" ||
		text.Timing.ParentID != "a1" ||
		text.Timing.StartedAt != 2000 ||
		text.Timing.CompletedAt != 5000 ||
		text.Timing.DurationMS != 3000 {
		t.Fatalf("text timing = %+v", text.Timing)
	}

	tool := findTool(assistant, "c1")
	if tool.Timing == nil {
		t.Fatalf("tool part = %+v", tool)
	}
	if tool.Timing.Kind != messaging.TimingKindTool ||
		tool.Timing.ID != "c1" ||
		tool.Timing.ParentID != "a1" ||
		tool.Timing.Category != "shell" ||
		tool.Timing.StartedAt != 2100 ||
		tool.Timing.CompletedAt != 2600 ||
		tool.Timing.DurationMS != 500 ||
		tool.Timing.Status != messaging.TimingStatusCompleted ||
		tool.Timing.Source != messaging.TimingSourceEngine {
		t.Fatalf("tool timing = %+v", tool.Timing)
	}
	var state struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(tool.State, &state); err != nil || state.Status != "completed" {
		t.Fatalf("tool state = %s, err = %v", tool.State, err)
	}

	// 缺少 result 的调用保持 running，没有结束时间与时长。
	second := findMessage("a2")
	if len(second.Parts) != 1 {
		t.Fatalf("second message parts = %+v", second.Parts)
	}
	running := findTool(second, "c2")
	if running.Timing == nil {
		t.Fatalf("running tool part = %+v", running)
	}
	if running.Timing.Status != messaging.TimingStatusRunning ||
		running.Timing.StartedAt != 5300 ||
		running.Timing.CompletedAt != 0 ||
		running.Timing.DurationMS != 0 ||
		running.Timing.Category != "read" ||
		running.Timing.Source != messaging.TimingSourceEngine {
		t.Fatalf("running tool timing = %+v", running.Timing)
	}

	// 找不到 call 的 result 不生成 part，也不伪造开始时间。
	for _, msg := range page.Messages {
		for _, part := range msg.Parts {
			if part.CallID == "ghost" || (part.Timing != nil && part.Timing.ID == "ghost") {
				t.Fatalf("orphan tool result produced part: %+v", part)
			}
		}
	}
}

func TestEventFromFollowTimingAndOutcome(t *testing.T) {
	t.Run("tool call carries name and engine start", func(t *testing.T) {
		ev := EventFromFrame(json.RawMessage(
			`{"type":"item","value":{"type":"event","event":{"type":"tool/call","seq":1,"time":2100,"data":{"callId":"c1","name":"bash"}}}}`,
		))
		if ev == nil || ev.Type != "session.tool.called" {
			t.Fatalf("ev = %+v", ev)
		}
		var data struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			t.Fatal(err)
		}
		if data.ID != "c1" || data.Name != "bash" {
			t.Fatalf("tool data = %+v", data)
		}
		if ev.Timing == nil {
			t.Fatal("tool call missing timing hint")
		}
		if ev.Timing.Kind != messaging.TimingKindTool ||
			ev.Timing.ID != "c1" ||
			ev.Timing.Category != "shell" ||
			ev.Timing.StartedAt != 2100 ||
			ev.Timing.CompletedAt != 0 ||
			ev.Timing.DurationMS != 0 ||
			ev.Timing.Status != messaging.TimingStatusRunning ||
			ev.Timing.Source != messaging.TimingSourceEngine {
			t.Fatalf("tool call timing = %+v", ev.Timing)
		}
	})

	t.Run("tool result maps success and failed", func(t *testing.T) {
		success := EventFromFrame(json.RawMessage(
			`{"type":"item","value":{"type":"event","event":{"type":"tool/result","seq":2,"time":2600,"data":{"message":{"toolCallId":"c1","content":[{"type":"text","text":"ok"}],"isError":false}}}}}`,
		))
		if success == nil || success.Type != "session.tool.success" {
			t.Fatalf("success = %+v", success)
		}
		var data struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(success.Data, &data); err != nil || data.ID != "c1" {
			t.Fatalf("success data = %+v, err = %v", data, err)
		}
		if success.Timing == nil ||
			success.Timing.Kind != messaging.TimingKindTool ||
			success.Timing.ID != "c1" ||
			success.Timing.StartedAt != 0 ||
			success.Timing.CompletedAt != 2600 ||
			success.Timing.Status != messaging.TimingStatusCompleted ||
			success.Timing.Source != messaging.TimingSourceEngine {
			t.Fatalf("success timing = %+v", success.Timing)
		}

		failedCases := []struct {
			name string
			data string
		}{
			{
				name: "isError",
				data: `{"message":{"toolCallId":"c2","content":[{"type":"text","text":"boom"}],"isError":true}}`,
			},
			{
				name: "error",
				data: `{"message":{"toolCallId":"c2","content":[{"type":"text","text":"boom"}]},"error":"exploded"}`,
			},
		}
		for _, tc := range failedCases {
			t.Run(tc.name, func(t *testing.T) {
				ev := EventFromFrame(json.RawMessage(
					`{"type":"item","value":{"type":"event","event":{"type":"tool/result","seq":3,"time":2700,"data":` + tc.data + `}}}`,
				))
				if ev == nil || ev.Type != "session.tool.failed" {
					t.Fatalf("ev = %+v", ev)
				}
				if err := json.Unmarshal(ev.Data, &data); err != nil || data.ID != "c2" {
					t.Fatalf("failed data = %+v, err = %v", data, err)
				}
				if ev.Timing == nil ||
					ev.Timing.Kind != messaging.TimingKindTool ||
					ev.Timing.ID != "c2" ||
					ev.Timing.CompletedAt != 2700 ||
					ev.Timing.Status != messaging.TimingStatusFailed ||
					ev.Timing.Source != messaging.TimingSourceEngine {
					t.Fatalf("failed timing = %+v", ev.Timing)
				}
			})
		}
	})

	t.Run("turn start and end timing hints", func(t *testing.T) {
		start := EventFromFrame(json.RawMessage(
			`{"type":"item","value":{"type":"event","event":{"type":"turn/start","seq":1,"time":900,"data":{}}}}`,
		))
		if start == nil || start.Type != "session.execution.started" {
			t.Fatalf("start = %+v", start)
		}
		if start.Timing == nil ||
			start.Timing.Kind != messaging.TimingKindExecution ||
			start.Timing.StartedAt != 900 ||
			start.Timing.CompletedAt != 0 ||
			start.Timing.Status != messaging.TimingStatusRunning ||
			start.Timing.Source != messaging.TimingSourceEngine {
			t.Fatalf("start timing = %+v", start.Timing)
		}

		cases := []struct {
			kind      string
			eventType string
			status    string
		}{
			{"completed", "session.execution.succeeded", messaging.TimingStatusCompleted},
			{"forked", "session.execution.succeeded", messaging.TimingStatusCompleted},
			{"aborted", "session.execution.interrupted", messaging.TimingStatusInterrupted},
			{"interrupted", "session.execution.interrupted", messaging.TimingStatusInterrupted},
			{"error", "session.execution.failed", messaging.TimingStatusFailed},
			{"blocked", "session.execution.failed", messaging.TimingStatusFailed},
			{"max-tokens", "session.execution.failed", messaging.TimingStatusFailed},
		}
		for _, tc := range cases {
			ev := EventFromFrame(json.RawMessage(
				`{"type":"item","value":{"type":"event","event":{"type":"turn/end","seq":2,"time":5000,"data":{"reason":{"kind":"` + tc.kind + `"}}}}}`,
			))
			if ev == nil || ev.Type != tc.eventType {
				t.Fatalf("%s ev = %+v, want %s", tc.kind, ev, tc.eventType)
			}
			if ev.Timing == nil ||
				ev.Timing.Kind != messaging.TimingKindExecution ||
				ev.Timing.StartedAt != 0 ||
				ev.Timing.CompletedAt != 5000 ||
				ev.Timing.Status != tc.status ||
				ev.Timing.Source != messaging.TimingSourceEngine {
				t.Fatalf("%s timing = %+v", tc.kind, ev.Timing)
			}
		}
	})

	t.Run("missing time does not fabricate hint", func(t *testing.T) {
		frames := []struct {
			name string
			in   string
			want string
		}{
			{
				"tool-call",
				`{"type":"item","value":{"type":"event","event":{"type":"tool/call","seq":1,"data":{"callId":"c1","name":"bash"}}}}`,
				"session.tool.called",
			},
			{
				"tool-result",
				`{"type":"item","value":{"type":"event","event":{"type":"tool/result","seq":2,"data":{"message":{"toolCallId":"c1","content":[{"type":"text","text":"ok"}]}}}}}`,
				"session.tool.success",
			},
			{
				"turn-start",
				`{"type":"item","value":{"type":"event","event":{"type":"turn/start","seq":3,"data":{}}}}`,
				"session.execution.started",
			},
			{
				"turn-end",
				`{"type":"item","value":{"type":"event","event":{"type":"turn/end","seq":4,"data":{"reason":{"kind":"completed"}}}}}`,
				"session.execution.succeeded",
			},
		}
		for _, tc := range frames {
			ev := EventFromFrame(json.RawMessage(tc.in))
			if ev == nil || ev.Type != tc.want {
				t.Fatalf("%s ev = %+v, want %s", tc.name, ev, tc.want)
			}
			if ev.Timing != nil {
				t.Fatalf("%s timing = %+v, want nil without event time", tc.name, ev.Timing)
			}
		}
	})
}

func TestTextPartsRendersImagePlaceholder(t *testing.T) {
	parts := textParts([]contentBlock{{Type: "text", Text: "看图"}, {Type: "image"}})
	if len(parts) != 2 || parts[1].Type != "text" || parts[1].Text != imagePlaceholder {
		t.Fatalf("parts = %+v", parts)
	}
	if got := joinText([]contentBlock{{Type: "image"}}); got != imagePlaceholder {
		t.Fatalf("joinText = %q", got)
	}
}
