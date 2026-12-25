package pi

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/engine"
	"github.com/insmtx/lework/backend/internal/agentd/opencode"
)

func TestMain(m *testing.M) {
	if os.Getenv("LEWORK_PI_FAKE") == "1" {
		runFakePI()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type fakeCommand struct {
	ID      json.RawMessage `json:"id"`
	Type    string          `json:"type"`
	Message string          `json:"message"`
	Name    string          `json:"name"`
}

type fakeResponse struct {
	Type    string          `json:"type"`
	ID      json.RawMessage `json:"id,omitempty"`
	Command string          `json:"command"`
	Success bool            `json:"success"`
	Data    any             `json:"data,omitempty"`
	Error   string          `json:"error,omitempty"`
}

func fakeWrite(v any) {
	encoded, _ := json.Marshal(v)
	_, _ = os.Stdout.Write(append(encoded, '\n'))
}

func fakeRespond(cmd fakeCommand, data any) {
	fakeWrite(fakeResponse{Type: "response", ID: cmd.ID, Command: cmd.Type, Success: true, Data: data})
}

func fakeEvent(kind string, fields map[string]any) {
	payload := map[string]any{"type": kind}
	for key, value := range fields {
		payload[key] = value
	}
	fakeWrite(payload)
}

func fakeLogUI(raw json.RawMessage) {
	path := os.Getenv("LEWORK_PI_UI_LOG")
	if path == "" {
		return
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	_, _ = file.Write(append(append([]byte(nil), raw...), '\n'))
}

func fakeAppendSession(path string, entries ...map[string]any) {
	if path == "" {
		return
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	for _, entry := range entries {
		encoded, _ := json.Marshal(entry)
		_, _ = file.Write(append(encoded, '\n'))
	}
}

func runFakePI() {
	var sessionDir, sessionFile string
	for i := 1; i < len(os.Args); i++ {
		switch os.Args[i] {
		case "--session-dir":
			if i+1 < len(os.Args) {
				sessionDir = os.Args[i+1]
				i++
			}
		case "--session":
			if i+1 < len(os.Args) {
				sessionFile = os.Args[i+1]
				i++
			}
		}
	}
	sessionID := ""
	noSession := false
	for _, arg := range os.Args[1:] {
		if arg == "--no-session" {
			noSession = true
		}
	}
	if sessionFile != "" {
		data, err := os.ReadFile(sessionFile)
		if err == nil {
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			if len(lines) > 0 {
				var header jsonlHeader
				if json.Unmarshal([]byte(lines[0]), &header) == nil {
					sessionID = header.ID
				}
			}
		}
	}
	if sessionID == "" && !noSession {
		sessionID = "pi-session-" + strings.TrimSpace(strings.ReplaceAll(time.Now().Format("150405.000000"), ".", ""))
		sessionID += "-" + itoa(os.Getpid())
		if sessionDir != "" {
			sessionFile = filepath.Join(sessionDir, sessionID+".jsonl")
		}
		fakeAppendSession(sessionFile, map[string]any{
			"type":      "session",
			"version":   3,
			"id":        sessionID,
			"timestamp": time.Now().UTC().Format(time.RFC3339Nano),
			"cwd":       "/tmp",
		})
	}

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var peek struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal([]byte(line), &peek); err != nil {
			continue
		}
		if peek.Type == "extension_ui_response" {
			fakeLogUI(json.RawMessage(line))
			fakeEvent("agent_end", map[string]any{
				"messages": []map[string]any{{"role": "assistant", "stopReason": "stop"}},
			})
			continue
		}
		var cmd fakeCommand
		if err := json.Unmarshal([]byte(line), &cmd); err != nil {
			continue
		}
		switch cmd.Type {
		case "get_state":
			fakeRespond(cmd, map[string]any{
				"sessionFile": sessionFile,
				"sessionId":   sessionID,
				"sessionName": "",
				"isStreaming": false,
				"model":       map[string]any{"id": "m1", "name": "Model 1", "provider": "p1"},
			})
		case "get_available_models":
			fakeRespond(cmd, map[string]any{
				"models": []map[string]any{{"id": "m1", "name": "Model 1", "provider": "p1"}},
			})
		case "set_model":
			fakeRespond(cmd, map[string]any{})
		case "set_session_name":
			fakeAppendSession(sessionFile, map[string]any{
				"type":      "session_info",
				"id":        "name-1",
				"timestamp": time.Now().UTC().Format(time.RFC3339Nano),
				"name":      cmd.Name,
			})
			fakeRespond(cmd, map[string]any{})
		case "prompt":
			fakeRespond(cmd, map[string]any{"disposition": "accepted"})
			fakeEvent("agent_start", nil)
			fakeEvent("turn_start", nil)
			switch {
			case strings.Contains(cmd.Message, "confirm"):
				fakeWrite(map[string]any{
					"type":    "extension_ui_request",
					"id":      "ui-1",
					"method":  "confirm",
					"title":   "Approve bash",
					"message": `{"command":"ls"}`,
				})
			case strings.Contains(cmd.Message, "select"):
				fakeWrite(map[string]any{
					"type":    "extension_ui_request",
					"id":      "ui-2",
					"method":  "select",
					"title":   "Pick one",
					"options": []string{"a", "b"},
				})
			default:
				assistant := map[string]any{
					"role":      "assistant",
					"timestamp": int64(1700000000001),
				}
				fakeEvent("message_update", map[string]any{
					"message":               assistant,
					"assistantMessageEvent": map[string]any{"type": "text_start"},
				})
				fakeEvent("message_update", map[string]any{
					"message":               assistant,
					"assistantMessageEvent": map[string]any{"type": "text_delta", "delta": "he"},
				})
				fakeEvent("message_update", map[string]any{
					"message":               assistant,
					"assistantMessageEvent": map[string]any{"type": "text_delta", "delta": "llo"},
				})
				fakeEvent("message_update", map[string]any{
					"message":               assistant,
					"assistantMessageEvent": map[string]any{"type": "text_end", "content": "hello"},
				})
				fakeEvent("tool_execution_start", map[string]any{"toolCallId": "tc1", "toolName": "bash"})
				fakeEvent("tool_execution_update", map[string]any{"toolCallId": "tc1", "toolName": "bash"})
				fakeEvent("tool_execution_end", map[string]any{"toolCallId": "tc1", "toolName": "bash"})
				fakeAppendSession(sessionFile,
					map[string]any{
						"type":      "message",
						"id":        "m-user",
						"timestamp": time.Now().UTC().Format(time.RFC3339Nano),
						"message": map[string]any{
							"role":      "user",
							"content":   cmd.Message,
							"timestamp": int64(1700000000000),
						},
					},
					map[string]any{
						"type":      "message",
						"id":        "m-assistant",
						"timestamp": time.Now().UTC().Format(time.RFC3339Nano),
						"message": map[string]any{
							"role":       "assistant",
							"content":    []map[string]any{{"type": "text", "text": "hello"}},
							"provider":   "p1",
							"model":      "m1",
							"stopReason": "stop",
							"timestamp":  int64(1700000000001),
						},
					},
				)
				fakeEvent("agent_end", map[string]any{
					"messages": []map[string]any{{"role": "assistant", "stopReason": "stop"}},
				})
			}
		case "abort":
			fakeRespond(cmd, map[string]any{})
		}
	}
}

func itoa(n int) string {
	encoded, _ := json.Marshal(n)
	return string(encoded)
}

func newTestBackend(t *testing.T) (*Backend, string) {
	t.Helper()
	extension := filepath.Join(t.TempDir(), "approval.ts")
	if err := os.WriteFile(extension, []byte("export default function () {}"), 0o600); err != nil {
		t.Fatalf("write extension: %v", err)
	}
	uiLog := filepath.Join(t.TempDir(), "ui.log")
	backend, err := NewBackend(Config{
		Binary:        os.Args[0],
		SessionDir:    t.TempDir(),
		ExtensionPath: extension,
		Env:           []string{"LEWORK_PI_FAKE=1", "LEWORK_PI_UI_LOG=" + uiLog},
	})
	if err != nil {
		t.Fatalf("NewBackend: %v", err)
	}
	t.Cleanup(func() { _ = backend.Close() })
	return backend, uiLog
}

func subscribe(t *testing.T, backend *Backend) (<-chan opencode.Event, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ch, err := backend.SubscribeEvents(ctx)
	if err != nil {
		t.Fatalf("SubscribeEvents: %v", err)
	}
	return ch, cancel
}

func waitEvent(t *testing.T, ch <-chan opencode.Event, match func(opencode.Event) bool) opencode.Event {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatal("事件通道意外关闭")
			}
			if match(ev) {
				return ev
			}
		case <-deadline:
			t.Fatal("等待事件超时")
		}
	}
}

func TestBackendCreatePromptMessagesAndEvents(t *testing.T) {
	backend, _ := newTestBackend(t)
	ctx := context.Background()
	directory := t.TempDir()

	created, err := backend.CreateSession(ctx, directory)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if created.Engine != engine.PI || !created.StateKnown {
		t.Fatalf("created = %+v", created)
	}
	if !strings.HasPrefix(created.ID, "pi-session-") {
		t.Fatalf("id = %q", created.ID)
	}

	events, _ := subscribe(t, backend)
	if _, err := backend.Prompt(ctx, created.ID, "hi", nil); err != nil {
		t.Fatalf("Prompt: %v", err)
	}

	var deltas []string
	var ended opencode.Event
	var called, progress bool
	for {
		ev := waitEvent(t, events, func(opencode.Event) bool { return true })
		switch ev.Type {
		case "session.text.delta":
			var data textDeltaData
			if err := json.Unmarshal(ev.Data, &data); err != nil {
				t.Fatalf("decode delta: %v", err)
			}
			deltas = append(deltas, data.Delta)
			if data.AssistantMessageID != created.ID+":a:1700000000001" {
				t.Fatalf("assistantMessageID = %q", data.AssistantMessageID)
			}
		case "session.text.ended":
			ended = ev
		case "session.tool.called":
			called = true
		case "session.tool.progress":
			progress = true
		case "session.execution.succeeded":
			goto finished
		}
	}
finished:
	if len(deltas) < 2 || deltas[0] != "" || deltas[1] != "he" || deltas[2] != "llo" {
		t.Fatalf("deltas = %#v", deltas)
	}
	if len(ended.Data) == 0 {
		t.Fatal("缺少 session.text.ended")
	}
	if !called || !progress {
		t.Fatalf("called=%v progress=%v", called, progress)
	}

	page, err := backend.Messages(ctx, created.ID, 50, "")
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	if len(page.Messages) != 2 {
		t.Fatalf("messages = %+v", page.Messages)
	}
	if page.Messages[0].Role != "user" || page.Messages[0].Text != "hi" {
		t.Fatalf("user message = %+v", page.Messages[0])
	}
	if page.Messages[1].Role != "assistant" || page.Messages[1].Text != "hello" {
		t.Fatalf("assistant message = %+v", page.Messages[1])
	}
	if page.Messages[1].ID != created.ID+":a:1700000000001" {
		t.Fatalf("assistant id = %q", page.Messages[1].ID)
	}

	if err := backend.RenameSession(ctx, created.ID, "Renamed"); err != nil {
		t.Fatalf("RenameSession: %v", err)
	}
	sessions, err := backend.ListSessions(ctx, "")
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(sessions) != 1 || sessions[0].Title != "Renamed" || sessions[0].Engine != engine.PI {
		t.Fatalf("sessions = %+v", sessions)
	}
	if err := backend.DeleteSession(ctx, created.ID); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	sessions, err = backend.ListSessions(ctx, "")
	if err != nil {
		t.Fatalf("ListSessions after delete: %v", err)
	}
	if len(sessions) != 0 {
		t.Fatalf("sessions after delete = %+v", sessions)
	}
}

func TestBackendApprovalAndFormRoundTrip(t *testing.T) {
	backend, uiLog := newTestBackend(t)
	ctx := context.Background()
	created, err := backend.CreateSession(ctx, t.TempDir())
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	events, _ := subscribe(t, backend)

	if _, err := backend.Prompt(ctx, created.ID, "please confirm", nil); err != nil {
		t.Fatalf("Prompt confirm: %v", err)
	}
	asked := waitEvent(t, events, func(ev opencode.Event) bool { return ev.Type == "permission.asked" })
	var permission opencode.PermissionRequest
	if err := json.Unmarshal(asked.Data, &permission); err != nil {
		t.Fatalf("decode permission: %v", err)
	}
	if permission.ID != created.ID+":ui-1" || permission.Action != "Approve bash" {
		t.Fatalf("permission = %+v", permission)
	}
	pending, err := backend.ListPermissions(ctx)
	if err != nil || len(pending) != 1 {
		t.Fatalf("ListPermissions = %+v, %v", pending, err)
	}
	if err := backend.ReplyPermission(ctx, created.ID, permission.ID, "reject", ""); err != nil {
		t.Fatalf("ReplyPermission: %v", err)
	}
	waitEvent(t, events, func(ev opencode.Event) bool { return ev.Type == "session.execution.succeeded" })
	waitForFileContains(t, uiLog, `"confirmed":false`)

	if _, err := backend.Prompt(ctx, created.ID, "please select", nil); err != nil {
		t.Fatalf("Prompt select: %v", err)
	}
	formEvent := waitEvent(t, events, func(ev opencode.Event) bool { return ev.Type == "form.created" })
	var formPayload formEventData
	if err := json.Unmarshal(formEvent.Data, &formPayload); err != nil {
		t.Fatalf("decode form: %v", err)
	}
	if formPayload.Form.ID != created.ID+":ui-2" || len(formPayload.Form.Fields) != 1 {
		t.Fatalf("form = %+v", formPayload.Form)
	}
	field := formPayload.Form.Fields[0]
	if len(field.Options) != 2 || field.Options[1].Value != "b" {
		t.Fatalf("field = %+v", field)
	}
	if err := backend.ReplyForm(ctx, created.ID, formPayload.Form.ID, "", map[string]any{"value": "b"}); err != nil {
		t.Fatalf("ReplyForm: %v", err)
	}
	waitEvent(t, events, func(ev opencode.Event) bool { return ev.Type == "session.execution.succeeded" })
	waitForFileContains(t, uiLog, `"value":"b"`)
}

func TestBackendListSessionModels(t *testing.T) {
	backend, _ := newTestBackend(t)
	catalog, err := backend.ListSessionModels(context.Background(), t.TempDir())
	if err != nil {
		t.Fatalf("ListSessionModels: %v", err)
	}
	if len(catalog.Models) != 1 || catalog.Models[0].ProviderID != "p1" || catalog.Models[0].ID != "m1" {
		t.Fatalf("catalog = %+v", catalog)
	}
}

func TestBackendEvictsIdleProcesses(t *testing.T) {
	backend, _ := newTestBackend(t)
	ctx := context.Background()
	directory := t.TempDir()
	id := ""
	for i := 0; i < maxProcesses+1; i++ {
		session, err := backend.CreateSession(ctx, directory)
		if err != nil {
			t.Fatalf("CreateSession %d: %v", i, err)
		}
		id = session.ID
	}
	backend.mu.Lock()
	live := 0
	for _, state := range backend.sessions {
		if state.client != nil {
			live++
		}
	}
	backend.mu.Unlock()
	if live > maxProcesses {
		t.Fatalf("live processes = %d, want <= %d", live, maxProcesses)
	}
	if _, err := backend.Prompt(ctx, id, "hi", nil); err != nil {
		t.Fatalf("Prompt after eviction: %v", err)
	}
}

func TestHandleEventToolAndReasoningTiming(t *testing.T) {
	backend, _ := newTestBackend(t)
	state := &piSession{id: "ses-live", streamText: make(map[string]string)}
	backend.mu.Lock()
	backend.sessions[state.id] = state
	backend.mu.Unlock()
	events, _ := subscribe(t, backend)

	handle := func(payload map[string]any) {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal payload: %v", err)
		}
		backend.handleEvent(state, raw)
	}
	expectTool := func(eventType, id, name string) {
		t.Helper()
		ev := waitEvent(t, events, func(ev opencode.Event) bool { return ev.Type == eventType })
		var data toolEventData
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			t.Fatalf("decode %s: %v", eventType, err)
		}
		if data.ID != id || data.Name != name {
			t.Fatalf("%s data = %+v, want id=%q name=%q", eventType, data, id, name)
		}
	}

	handle(map[string]any{"type": "tool_execution_start", "toolCallId": "tc1", "toolName": "bash"})
	expectTool("session.tool.called", "tc1", "bash")

	handle(map[string]any{"type": "tool_execution_update", "toolCallId": "tc1", "toolName": "bash"})
	expectTool("session.tool.progress", "tc1", "bash")

	handle(map[string]any{"type": "tool_execution_end", "toolCallId": "tc1", "toolName": "bash"})
	expectTool("session.tool.success", "tc1", "bash")

	handle(map[string]any{"type": "tool_execution_end", "toolCallId": "tc2", "toolName": "bash", "isError": true})
	expectTool("session.tool.failed", "tc2", "bash")

	handle(map[string]any{
		"type":       "tool_execution_end",
		"toolCallId": "tc3",
		"toolName":   "bash",
		"error":      map[string]any{"message": "boom"},
	})
	expectTool("session.tool.failed", "tc3", "bash")

	assistantMessageID := "ses-live:a:1700000000001"
	handleMessageAt := func(timestamp int64, update map[string]any) {
		handle(map[string]any{
			"type":                  "message_update",
			"message":               map[string]any{"role": "assistant", "timestamp": timestamp},
			"assistantMessageEvent": update,
		})
	}
	handleMessage := func(update map[string]any) {
		handleMessageAt(1700000000001, update)
	}
	expectReasoning := func(eventType string, ordinal int, wantDelta, wantText string) {
		t.Helper()
		ev := waitEvent(t, events, func(ev opencode.Event) bool { return ev.Type == eventType })
		var data struct {
			AssistantMessageID string `json:"assistantMessageID"`
			Ordinal            int    `json:"ordinal"`
			Delta              string `json:"delta"`
			Text               string `json:"text"`
		}
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			t.Fatalf("decode %s: %v", eventType, err)
		}
		if data.AssistantMessageID != assistantMessageID || data.Ordinal != ordinal {
			t.Fatalf("%s data = %+v, want message=%q ordinal=%d", eventType, data, assistantMessageID, ordinal)
		}
		if wantDelta != "" && data.Delta != wantDelta {
			t.Fatalf("%s delta = %q, want %q", eventType, data.Delta, wantDelta)
		}
		if wantText != "" && data.Text != wantText {
			t.Fatalf("%s text = %q, want %q", eventType, data.Text, wantText)
		}
	}

	handleMessage(map[string]any{"type": "thinking_start"})
	expectReasoning("session.reasoning.started", 0, "", "")
	handleMessage(map[string]any{"type": "thinking_delta", "delta": "step "})
	expectReasoning("session.reasoning.delta", 0, "step ", "")
	handleMessage(map[string]any{"type": "thinking_delta", "delta": "two"})
	expectReasoning("session.reasoning.delta", 0, "two", "")
	handleMessage(map[string]any{"type": "thinking_end"})
	expectReasoning("session.reasoning.ended", 0, "", "step two")

	handleMessage(map[string]any{"type": "thinking_start"})
	expectReasoning("session.reasoning.started", 1, "", "")
	handleMessage(map[string]any{"type": "thinking_delta", "delta": "more"})
	expectReasoning("session.reasoning.delta", 1, "more", "")
	handleMessage(map[string]any{"type": "thinking_end", "content": "more"})
	expectReasoning("session.reasoning.ended", 1, "", "more")

	expectText := func(eventType, wantMessageID string, ordinal int, wantDelta, wantText string) {
		t.Helper()
		ev := waitEvent(t, events, func(ev opencode.Event) bool { return ev.Type == eventType })
		var data struct {
			AssistantMessageID string `json:"assistantMessageID"`
			Ordinal            int    `json:"ordinal"`
			Delta              string `json:"delta"`
			Text               string `json:"text"`
		}
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			t.Fatalf("decode %s: %v", eventType, err)
		}
		if data.AssistantMessageID != wantMessageID || data.Ordinal != ordinal {
			t.Fatalf("%s data = %+v, want message=%q ordinal=%d", eventType, data, wantMessageID, ordinal)
		}
		if wantDelta != "" && data.Delta != wantDelta {
			t.Fatalf("%s delta = %q, want %q", eventType, data.Delta, wantDelta)
		}
		if wantText != "" && data.Text != wantText {
			t.Fatalf("%s text = %q, want %q", eventType, data.Text, wantText)
		}
	}

	handleMessage(map[string]any{"type": "text_start"})
	expectText("session.text.delta", assistantMessageID, 0, "", "")
	handleMessage(map[string]any{"type": "text_delta", "delta": "he"})
	expectText("session.text.delta", assistantMessageID, 0, "he", "")
	handleMessage(map[string]any{"type": "text_delta", "delta": "llo"})
	expectText("session.text.delta", assistantMessageID, 0, "llo", "")
	handleMessage(map[string]any{"type": "text_end"})
	expectText("session.text.ended", assistantMessageID, 0, "", "hello")

	handleMessage(map[string]any{"type": "text_start"})
	expectText("session.text.delta", assistantMessageID, 1, "", "")
	handleMessage(map[string]any{"type": "text_delta", "delta": "bye"})
	expectText("session.text.delta", assistantMessageID, 1, "bye", "")
	handleMessage(map[string]any{"type": "text_end", "content": "bye"})
	expectText("session.text.ended", assistantMessageID, 1, "", "bye")

	secondMessageID := "ses-live:a:1700000000002"
	handleMessageAt(1700000000002, map[string]any{"type": "text_start"})
	expectText("session.text.delta", secondMessageID, 0, "", "")
	handleMessageAt(1700000000002, map[string]any{"type": "text_delta", "delta": "new"})
	expectText("session.text.delta", secondMessageID, 0, "new", "")
	handleMessageAt(1700000000002, map[string]any{"type": "text_end"})
	expectText("session.text.ended", secondMessageID, 0, "", "new")

	history := toMessages("ses-live", []storedEntry{{
		id: "a1",
		msg: piMessage{
			Role: "assistant",
			Content: []byte(`[
				{"type":"thinking","thinking":"step two"},
				{"type":"text","text":"hello"},
				{"type":"text","text":"bye"}
			]`),
			Timestamp: 1700000000001,
		},
	}})
	if len(history[0].Parts) != 3 {
		t.Fatalf("history parts = %+v, want 3", history[0].Parts)
	}
	historyReasoningID := history[0].Parts[0].Timing.ID
	if historyReasoningID != assistantMessageID+":reasoning:0" {
		t.Fatalf("history reasoning id = %q, want %q", historyReasoningID, assistantMessageID+":reasoning:0")
	}
	if history[0].Parts[1].Timing.ID != assistantMessageID+":text:0" ||
		history[0].Parts[2].Timing.ID != assistantMessageID+":text:1" {
		t.Fatalf("history text ids = %q, %q", history[0].Parts[1].Timing.ID, history[0].Parts[2].Timing.ID)
	}

	handle(map[string]any{"type": "agent_start"})
	ev := waitEvent(t, events, func(ev opencode.Event) bool { return ev.Type == "session.execution.started" })
	if ev.SessionID != "ses-live" {
		t.Fatalf("execution started event = %+v", ev)
	}
	handle(map[string]any{
		"type":     "agent_end",
		"messages": []map[string]any{{"role": "assistant", "stopReason": "stop"}},
	})
	ev = waitEvent(t, events, func(ev opencode.Event) bool { return ev.Type == "session.execution.succeeded" })
	if ev.SessionID != "ses-live" {
		t.Fatalf("execution succeeded event = %+v", ev)
	}
}

func waitForFileContains(t *testing.T, path, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(data), want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	data, _ := os.ReadFile(path)
	t.Fatalf("file %s does not contain %q: %s", path, want, string(data))
}
