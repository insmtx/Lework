package codex

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/opencode"
	"github.com/insmtx/lework/backend/pkg/messaging"
)

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	return raw
}

func note(t *testing.T, method string, params any) Notification {
	t.Helper()
	return Notification{Method: method, Params: mustJSON(t, params)}
}

func TestAdapterToSession(t *testing.T) {
	thread := Thread{
		ID:             "th_1",
		Cwd:            "/work/proj",
		Name:           "First thread",
		Preview:        "list files",
		ParentThreadID: "th_parent",
		ProjectID:      "proj_1",
		UpdatedAt:      1733000010,
		Status:         ThreadStatus{Type: "active"},
	}

	got := toSession(thread)
	if got.ID != "th_1" {
		t.Fatalf("ID = %q, want th_1", got.ID)
	}
	if got.Engine != "codex" {
		t.Fatalf("Engine = %q, want codex", got.Engine)
	}
	if got.Directory != "/work/proj" {
		t.Fatalf("Directory = %q, want /work/proj", got.Directory)
	}
	if got.Title != "First thread" {
		t.Fatalf("Title = %q, want First thread", got.Title)
	}
	if got.ParentID != "th_parent" {
		t.Fatalf("ParentID = %q, want th_parent", got.ParentID)
	}
	if !got.Running {
		t.Fatal("Running = false, want true for active thread")
	}
	if want := time.Unix(1733000010, 0).UTC(); !got.UpdatedAt.Equal(want) {
		t.Fatalf("UpdatedAt = %v, want %v", got.UpdatedAt, want)
	}
}

func TestAdapterToSessionFallbacks(t *testing.T) {
	got := toSession(Thread{ID: "th_2", Preview: "fallback title", Status: ThreadStatus{Type: "idle"}})
	if got.Title != "fallback title" {
		t.Fatalf("Title = %q, want preview fallback", got.Title)
	}
	if got.Running {
		t.Fatal("Running = true, want false for idle thread")
	}
	if !got.UpdatedAt.IsZero() {
		t.Fatalf("UpdatedAt = %v, want zero when updatedAt is absent", got.UpdatedAt)
	}
}

func TestAdapterToMessagesTagsTurnUsageOnce(t *testing.T) {
	thread := Thread{
		ID: "th_1",
		Turns: []Turn{{
			ID:          "tu_1",
			StartedAt:   100,
			CompletedAt: 160,
			Items: []ThreadItem{
				{ID: "it_1", Type: "userMessage", Content: []UserInput{{Type: "text", Text: "go"}}},
				{ID: "it_2", Type: "agentMessage", Text: "first"},
				{ID: "it_3", Type: "commandExecution", Command: "ls"},
				{ID: "it_4", Type: "agentMessage", Text: "done"},
			},
		}},
	}

	got := toMessages(thread)
	byID := make(map[string]opencode.Message, len(got))
	for _, msg := range got {
		byID[msg.ID] = msg
	}
	last := byID["it_4"]
	if last.TurnID != "tu_1" || last.Time == nil {
		t.Fatalf("last agent message = %+v, want TurnID tu_1 with Time", last)
	}
	if last.Time.Created != 100000 || last.Time.Completed != 160000 {
		t.Fatalf("Time = %+v, want seconds converted to milliseconds", last.Time)
	}
	for _, id := range []string{"it_2", "it_3"} {
		if msg := byID[id]; msg.Time != nil || msg.TurnID != "" {
			t.Fatalf("%s = %+v, want no duplicated turn timing", id, msg)
		}
	}
}

func TestAdapterToMessagesLeavesTimeOffWhenTurnHasNoTimestamps(t *testing.T) {
	got := toMessages(Thread{ID: "th_1", Turns: []Turn{{
		ID:    "tu_1",
		Items: []ThreadItem{{ID: "it_1", Type: "agentMessage", Text: "hi"}},
	}}})
	if len(got) != 1 || got[0].Time != nil {
		t.Fatalf("messages = %+v, want one message without Time", got)
	}
}

func TestAdapterToMessagesTimesTurnWithoutID(t *testing.T) {
	got := toMessages(Thread{ID: "th_1", Turns: []Turn{{
		StartedAt:   100,
		CompletedAt: 160,
		Items:       []ThreadItem{{ID: "it_1", Type: "agentMessage", Text: "hi"}},
	}}})
	if len(got) != 1 || got[0].Time == nil || got[0].Time.Completed != 160000 {
		t.Fatalf("messages = %+v, want timing even when the turn has no id", got)
	}
	if got[0].TurnID != "" {
		t.Fatalf("TurnID = %q, want empty so the collector falls back to message id", got[0].TurnID)
	}
}

func TestAdapterToMessages(t *testing.T) {
	exitCode := 0
	durationMs := int64(42)
	thread := Thread{
		ID: "th_1",
		Turns: []Turn{{
			ID: "tu_1",
			Items: []ThreadItem{
				{
					ID:   "it_1",
					Type: "userMessage",
					Content: []UserInput{
						{Type: "text", Text: "list "},
						{Type: "text", Text: "files"},
						{Type: "image"},
					},
				},
				{ID: "it_2", Type: "agentMessage", Text: "Running ls"},
				{
					ID:               "it_3",
					Type:             "commandExecution",
					Command:          "ls -la",
					Cwd:              "/work/proj",
					Status:           "completed",
					AggregatedOutput: "a.txt\nb.txt\n",
					ExitCode:         &exitCode,
					DurationMs:       &durationMs,
				},
				{ID: "it_4", Type: "reasoning", Summary: []string{"thinking"}},
				{ID: "it_5", Type: "fileChange", Status: "completed"},
				{ID: "it_6", Type: "webSearch"},
			},
		}},
	}

	got := toMessages(thread)
	if len(got) != 5 {
		t.Fatalf("messages = %d, want 5 (user, agent, command, reasoning, fileChange)", len(got))
	}

	if got[0].ID != "it_1" || got[0].Role != "user" || got[0].Text != "list files" {
		t.Fatalf("user message = %+v, want id it_1 role user text %q", got[0], "list files")
	}

	if got[1].ID != "it_2" || got[1].Role != "assistant" || got[1].Text != "Running ls" {
		t.Fatalf("agent message = %+v, want id it_2 assistant text Running ls", got[1])
	}
	if len(got[1].Parts) != 1 || got[1].Parts[0].Type != "text" || got[1].Parts[0].Text != "Running ls" {
		t.Fatalf("agent parts = %+v, want one text part", got[1].Parts)
	}

	tool := got[2]
	if tool.ID != "it_3" || tool.Role != "assistant" || len(tool.Parts) != 1 {
		t.Fatalf("command message = %+v, want assistant with one tool part", tool)
	}
	part := tool.Parts[0]
	if part.Type != "tool" || part.Tool != "commandExecution" || part.CallID != "it_3" || part.Name != "ls -la" {
		t.Fatalf("tool part = %+v, want tool commandExecution callID it_3 name ls -la", part)
	}
	wantState := `{"status":"completed","input":{"command":"ls -la","cwd":"/work/proj"},` +
		`"output":"a.txt\nb.txt\n","exitCode":0,"durationMs":42}`
	if string(part.State) != wantState {
		t.Fatalf("tool state = %s, want %s", part.State, wantState)
	}

	reasoning := got[3]
	if reasoning.ID != "it_4" || reasoning.Role != "assistant" || len(reasoning.Parts) != 1 {
		t.Fatalf("reasoning message = %+v, want assistant with one reasoning part", reasoning)
	}
	if reasoning.Parts[0].Type != "reasoning" || reasoning.Parts[0].Text != "thinking" {
		t.Fatalf("reasoning part = %+v, want reasoning text thinking", reasoning.Parts[0])
	}

	fileChange := got[4]
	if fileChange.ID != "it_5" || fileChange.Role != "assistant" || len(fileChange.Parts) != 1 {
		t.Fatalf("fileChange message = %+v, want assistant with one tool part", fileChange)
	}
	if fileChange.Parts[0].Type != "tool" || fileChange.Parts[0].Tool != "fileChange" {
		t.Fatalf("fileChange part = %+v, want tool fileChange", fileChange.Parts[0])
	}
}

func TestToMessagesTiming(t *testing.T) {
	exitZero := 0
	durationMs := int64(1500)
	thread := Thread{
		ID: "th_1",
		Turns: []Turn{{
			ID:          "tu_1",
			StartedAt:   100,
			CompletedAt: 160,
			Items: []ThreadItem{
				{ID: "it_agent", Type: "agentMessage", Text: "hello"},
				{
					ID:         "it_cmd",
					Type:       "commandExecution",
					Command:    "ls",
					Status:     "completed",
					ExitCode:   &exitZero,
					DurationMs: &durationMs,
				},
				{
					ID:      "it_cmd_nodur",
					Type:    "commandExecution",
					Command: "pwd",
					Status:  "completed",
				},
				{
					ID:        "it_reason",
					Type:      "reasoning",
					Summary:   []string{"summary line"},
					Reasoning: []string{"content line"},
				},
				{
					ID:     "it_file",
					Type:   "fileChange",
					Status: "completed",
					Changes: []FileChange{{
						Path: "main.go",
						Kind: "update",
						Diff: "@@ -1 +1 @@\n-old\n+new\n",
					}},
				},
			},
		}},
	}

	got := toMessages(thread)
	if len(got) != 5 {
		t.Fatalf("messages = %d, want 5", len(got))
	}
	byID := make(map[string]opencode.Message, len(got))
	for _, msg := range got {
		byID[msg.ID] = msg
	}

	agent := byID["it_agent"]
	if len(agent.Parts) != 1 || agent.Parts[0].Timing == nil {
		t.Fatalf("agent parts = %+v, want text part with timing", agent.Parts)
	}
	textTiming := agent.Parts[0].Timing
	if textTiming.Kind != messaging.TimingKindText ||
		textTiming.ID != "it_agent:text:0" ||
		textTiming.ParentID != "it_agent" ||
		textTiming.StartedAt != 0 || textTiming.CompletedAt != 0 {
		t.Fatalf("text timing = %+v, want it_agent:text:0 with no times", textTiming)
	}

	cmd := byID["it_cmd"]
	if len(cmd.Parts) != 1 || cmd.Parts[0].Timing == nil {
		t.Fatalf("command parts = %+v, want tool part with timing", cmd.Parts)
	}
	cmdTiming := cmd.Parts[0].Timing
	if cmdTiming.Kind != messaging.TimingKindTool ||
		cmdTiming.ID != "it_cmd" ||
		cmdTiming.ParentID != "it_cmd" ||
		cmdTiming.Category != "shell" ||
		cmdTiming.DurationMS != 1500 ||
		cmdTiming.Status != messaging.TimingStatusCompleted ||
		cmdTiming.Source != messaging.TimingSourceEngine ||
		cmdTiming.StartedAt != 0 ||
		cmdTiming.CompletedAt != 0 {
		t.Fatalf("command duration-only timing = %+v", cmdTiming)
	}

	cmdNoDur := byID["it_cmd_nodur"]
	if len(cmdNoDur.Parts) != 1 || cmdNoDur.Parts[0].Timing == nil {
		t.Fatalf("command without duration parts = %+v, want skeleton timing", cmdNoDur.Parts)
	}
	noDurTiming := cmdNoDur.Parts[0].Timing
	if noDurTiming.Kind != messaging.TimingKindTool ||
		noDurTiming.ID != "it_cmd_nodur" ||
		noDurTiming.Category != "shell" ||
		noDurTiming.DurationMS != 0 ||
		noDurTiming.StartedAt != 0 ||
		noDurTiming.CompletedAt != 0 ||
		noDurTiming.Status != messaging.TimingStatusCompleted {
		t.Fatalf("command no-duration timing = %+v", noDurTiming)
	}

	reason := byID["it_reason"]
	if reason.Role != "assistant" || len(reason.Parts) != 1 {
		t.Fatalf("reasoning message = %+v, want assistant with one part", reason)
	}
	if reason.Parts[0].Type != "reasoning" || reason.Parts[0].Text != "summary line\ncontent line" {
		t.Fatalf("reasoning part = %+v, want summary and content text", reason.Parts[0])
	}
	reasonTiming := reason.Parts[0].Timing
	if reasonTiming == nil ||
		reasonTiming.Kind != messaging.TimingKindReasoning ||
		reasonTiming.ID != "it_reason:reasoning:0" ||
		reasonTiming.ParentID != "it_reason" ||
		reasonTiming.StartedAt != 0 ||
		reasonTiming.CompletedAt != 0 ||
		reasonTiming.DurationMS != 0 {
		t.Fatalf("reasoning timing = %+v", reasonTiming)
	}

	file := byID["it_file"]
	if file.Role != "assistant" || len(file.Parts) != 1 {
		t.Fatalf("fileChange message = %+v, want assistant with one tool part", file)
	}
	filePart := file.Parts[0]
	if filePart.Type != "tool" || filePart.Tool != "fileChange" || filePart.CallID != "it_file" {
		t.Fatalf("fileChange part = %+v, want tool fileChange callID it_file", filePart)
	}
	fileTiming := filePart.Timing
	if fileTiming == nil ||
		fileTiming.Kind != messaging.TimingKindTool ||
		fileTiming.ID != "it_file" ||
		fileTiming.ParentID != "it_file" ||
		fileTiming.Category != "edit" ||
		fileTiming.DurationMS != 0 ||
		fileTiming.StartedAt != 0 ||
		fileTiming.CompletedAt != 0 {
		t.Fatalf("fileChange timing = %+v", fileTiming)
	}
	var state struct {
		Status  string       `json:"status"`
		Changes []FileChange `json:"changes"`
	}
	if err := json.Unmarshal(filePart.State, &state); err != nil {
		t.Fatalf("decode fileChange state %s: %v", filePart.State, err)
	}
	if state.Status != "completed" || len(state.Changes) != 1 || state.Changes[0].Path != "main.go" {
		t.Fatalf("fileChange state = %+v, want status completed with main.go", state)
	}

	if agent.Time == nil || agent.TurnID != "tu_1" {
		t.Fatalf("agent turn = %+v / %q, want tu_1 with Time", agent.Time, agent.TurnID)
	}
	if agent.Time.Created != 100000 || agent.Time.Completed != 160000 {
		t.Fatalf("agent Turn Time = %+v, want seconds converted to milliseconds", agent.Time)
	}
}

func TestAdapterToMessagesEmptyThread(t *testing.T) {
	got := toMessages(Thread{ID: "th_empty"})
	if got == nil {
		t.Fatal("messages = nil, want non-nil empty slice")
	}
	if len(got) != 0 {
		t.Fatalf("messages = %d, want 0", len(got))
	}
	encoded, err := json.Marshal(opencode.MessagePage{Messages: got})
	if err != nil {
		t.Fatalf("marshal page: %v", err)
	}
	if string(encoded) != `{"messages":[]}` {
		t.Fatalf("page = %s, want {\"messages\":[]} rather than null", encoded)
	}
}

func TestAdapterToMessagesUserInputWithoutText(t *testing.T) {
	got := toMessages(Thread{Turns: []Turn{{Items: []ThreadItem{
		{ID: "it_1", Type: "userMessage", Content: []UserInput{{Type: "image"}}},
	}}}})
	if len(got) != 1 || got[0].Text != "" {
		t.Fatalf("messages = %+v, want one user message with empty text", got)
	}
}

func TestAdapterToEvent(t *testing.T) {
	type eventData struct {
		AssistantMessageID string  `json:"assistantMessageID"`
		Ordinal            *int    `json:"ordinal"`
		Delta              string  `json:"delta"`
		Text               string  `json:"text"`
		ID                 string  `json:"id"`
		Name               string  `json:"name"`
		SessionID          string  `json:"sessionID"`
		Title              *string `json:"title"`
	}

	zero := 0
	title := "First thread"

	tests := []struct {
		name        string
		params      Notification
		wantOK      bool
		wantType    string
		wantSession string
		wantRaw     string
		wantData    eventData
	}{
		{
			name:        "agent delta",
			params:      note(t, "item/agentMessage/delta", AgentMessageDelta{ThreadID: "th_1", ItemID: "it_2", Delta: "lo"}),
			wantOK:      true,
			wantType:    "session.text.delta",
			wantSession: "th_1",
			wantData:    eventData{AssistantMessageID: "it_2", Ordinal: &zero, Delta: "lo"},
		},
		{
			name: "agent completed",
			params: note(t, "item/completed", ItemEvent{
				ThreadID: "th_1",
				Item:     ThreadItem{ID: "it_2", Type: "agentMessage", Text: "hello"},
			}),
			wantOK:      true,
			wantType:    "session.text.ended",
			wantSession: "th_1",
			wantData:    eventData{AssistantMessageID: "it_2", Ordinal: &zero, Text: "hello"},
		},
		{
			name: "command started",
			params: note(t, "item/started", ItemEvent{
				ThreadID: "th_1",
				Item:     ThreadItem{ID: "it_3", Type: "commandExecution", Command: "ls"},
			}),
			wantOK:      true,
			wantType:    "session.tool.called",
			wantSession: "th_1",
			wantData:    eventData{ID: "it_3", Name: "commandExecution"},
		},
		{
			name: "command completed",
			params: note(t, "item/completed", ItemEvent{
				ThreadID: "th_1",
				Item:     ThreadItem{ID: "it_3", Type: "commandExecution", Command: "ls"},
			}),
			wantOK:      true,
			wantType:    "session.tool.success",
			wantSession: "th_1",
			wantData:    eventData{ID: "it_3", Name: "commandExecution"},
		},
		{
			name:        "turn started",
			params:      note(t, "turn/started", TurnEvent{ThreadID: "th_1"}),
			wantOK:      true,
			wantType:    "session.execution.started",
			wantSession: "th_1",
			wantRaw:     "{}",
		},
		{
			name:        "turn completed",
			params:      note(t, "turn/completed", TurnEvent{ThreadID: "th_1", Turn: Turn{Status: "completed"}}),
			wantOK:      true,
			wantType:    "session.execution.succeeded",
			wantSession: "th_1",
			wantRaw:     "{}",
		},
		{
			name:        "turn failed",
			params:      note(t, "turn/completed", TurnEvent{ThreadID: "th_1", Turn: Turn{Status: "failed"}}),
			wantOK:      true,
			wantType:    "session.execution.failed",
			wantSession: "th_1",
			wantRaw:     "{}",
		},
		{
			name:        "turn interrupted",
			params:      note(t, "turn/completed", TurnEvent{ThreadID: "th_1", Turn: Turn{Status: "interrupted"}}),
			wantOK:      true,
			wantType:    "session.execution.interrupted",
			wantSession: "th_1",
			wantRaw:     "{}",
		},
		{
			name:   "turn in progress is not terminal",
			params: note(t, "turn/completed", TurnEvent{ThreadID: "th_1", Turn: Turn{Status: "inProgress"}}),
			wantOK: false,
		},
		{
			name:   "turn missing status",
			params: note(t, "turn/completed", TurnEvent{ThreadID: "th_1"}),
			wantOK: false,
		},
		{
			name:        "thread renamed",
			params:      note(t, "thread/name/updated", ThreadNameUpdated{ThreadID: "th_1", ThreadName: "First thread"}),
			wantOK:      true,
			wantType:    "session.updated",
			wantSession: "th_1",
			wantData:    eventData{SessionID: "th_1", Title: &title},
		},
		{
			name: "thread status changed",
			params: note(t, "thread/status/changed", ThreadStatusChanged{
				ThreadID: "th_1",
				Status:   ThreadStatus{Type: "idle"},
			}),
			wantOK:      true,
			wantType:    "session.updated",
			wantSession: "th_1",
			wantData:    eventData{SessionID: "th_1"},
		},
		{
			name:   "thread started is cached elsewhere",
			params: note(t, "thread/started", ThreadEvent{Thread: Thread{ID: "th_1"}}),
			wantOK: false,
		},
		{
			name:   "turn diff is cached elsewhere",
			params: note(t, "turn/diff/updated", TurnDiffUpdated{ThreadID: "th_1", Diff: "diff --git a/x b/x\n"}),
			wantOK: false,
		},
		{
			name:   "unknown item type",
			params: note(t, "item/completed", ItemEvent{ThreadID: "th_1", Item: ThreadItem{ID: "it_9", Type: "plan"}}),
			wantOK: false,
		},
		{
			name:   "unknown notification",
			params: note(t, "item/reasoning/delta", struct{}{}),
			wantOK: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := toEvent(tt.params)
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if !ok {
				return
			}
			if got.Type != tt.wantType {
				t.Fatalf("type = %q, want %q", got.Type, tt.wantType)
			}
			if got.SessionID != tt.wantSession {
				t.Fatalf("sessionID = %q, want %q", got.SessionID, tt.wantSession)
			}
			if tt.wantRaw != "" {
				if string(got.Data) != tt.wantRaw {
					t.Fatalf("data = %s, want %s", got.Data, tt.wantRaw)
				}
				return
			}
			var data eventData
			if err := json.Unmarshal(got.Data, &data); err != nil {
				t.Fatalf("decode data %s: %v", got.Data, err)
			}
			if !reflect.DeepEqual(data, tt.wantData) {
				t.Fatalf("data = %+v, want %+v", data, tt.wantData)
			}
		})
	}
}

func TestToEventTiming(t *testing.T) {
	type eventPayload struct {
		AssistantMessageID string `json:"assistantMessageID"`
		Ordinal            int    `json:"ordinal"`
		Delta              string `json:"delta"`
		Text               string `json:"text"`
		ID                 string `json:"id"`
		Name               string `json:"name"`
	}

	exitZero := 0
	exitOne := 1
	tests := []struct {
		name        string
		params      Notification
		wantType    string
		wantRaw     string
		wantPayload eventPayload
		wantTiming  messaging.EventTiming
	}{
		{
			name: "agent started",
			params: note(t, "item/started", ItemEvent{
				ThreadID:    "th_1",
				Item:        ThreadItem{ID: "it_2", Type: "agentMessage"},
				StartedAtMs: 1733000000123,
			}),
			wantType:    "session.text.started",
			wantPayload: eventPayload{AssistantMessageID: "it_2"},
			wantTiming: messaging.EventTiming{
				Kind:      messaging.TimingKindText,
				ID:        "it_2:text:0",
				ParentID:  "it_2",
				StartedAt: 1733000000123,
				Status:    messaging.TimingStatusRunning,
				Source:    messaging.TimingSourceEngine,
			},
		},
		{
			name: "agent completed",
			params: note(t, "item/completed", ItemEvent{
				ThreadID:      "th_1",
				Item:          ThreadItem{ID: "it_2", Type: "agentMessage", Text: "hello"},
				CompletedAtMs: 1733000001123,
			}),
			wantType:    "session.text.ended",
			wantPayload: eventPayload{AssistantMessageID: "it_2", Text: "hello"},
			wantTiming: messaging.EventTiming{
				Kind:        messaging.TimingKindText,
				ID:          "it_2:text:0",
				ParentID:    "it_2",
				CompletedAt: 1733000001123,
				Status:      messaging.TimingStatusCompleted,
				Source:      messaging.TimingSourceEngine,
			},
		},
		{
			name: "command started",
			params: note(t, "item/started", ItemEvent{
				ThreadID:    "th_1",
				Item:        ThreadItem{ID: "it_3", Type: "commandExecution", Command: "ls", Status: "inProgress"},
				StartedAtMs: 2000,
			}),
			wantType:    "session.tool.called",
			wantPayload: eventPayload{ID: "it_3", Name: "commandExecution"},
			wantTiming: messaging.EventTiming{
				Kind:      messaging.TimingKindTool,
				ID:        "it_3",
				ParentID:  "it_3",
				Category:  "shell",
				StartedAt: 2000,
				Status:    messaging.TimingStatusRunning,
				Source:    messaging.TimingSourceEngine,
			},
		},
		{
			name: "command completed success",
			params: note(t, "item/completed", ItemEvent{
				ThreadID:      "th_1",
				Item:          ThreadItem{ID: "it_3", Type: "commandExecution", Command: "ls", Status: "completed", ExitCode: &exitZero},
				CompletedAtMs: 3500,
			}),
			wantType:    "session.tool.success",
			wantPayload: eventPayload{ID: "it_3", Name: "commandExecution"},
			wantTiming: messaging.EventTiming{
				Kind:        messaging.TimingKindTool,
				ID:          "it_3",
				ParentID:    "it_3",
				Category:    "shell",
				CompletedAt: 3500,
				Status:      messaging.TimingStatusCompleted,
				Source:      messaging.TimingSourceEngine,
			},
		},
		{
			name: "command completed failed by exit code",
			params: note(t, "item/completed", ItemEvent{
				ThreadID:      "th_1",
				Item:          ThreadItem{ID: "it_3", Type: "commandExecution", Command: "false", Status: "completed", ExitCode: &exitOne},
				CompletedAtMs: 3600,
			}),
			wantType:    "session.tool.failed",
			wantPayload: eventPayload{ID: "it_3", Name: "commandExecution"},
			wantTiming: messaging.EventTiming{
				Kind:        messaging.TimingKindTool,
				ID:          "it_3",
				ParentID:    "it_3",
				Category:    "shell",
				CompletedAt: 3600,
				Status:      messaging.TimingStatusFailed,
				Source:      messaging.TimingSourceEngine,
			},
		},
		{
			name: "command completed failed by status",
			params: note(t, "item/completed", ItemEvent{
				ThreadID:      "th_1",
				Item:          ThreadItem{ID: "it_3", Type: "commandExecution", Command: "false", Status: "failed"},
				CompletedAtMs: 3700,
			}),
			wantType:    "session.tool.failed",
			wantPayload: eventPayload{ID: "it_3", Name: "commandExecution"},
			wantTiming: messaging.EventTiming{
				Kind:        messaging.TimingKindTool,
				ID:          "it_3",
				ParentID:    "it_3",
				Category:    "shell",
				CompletedAt: 3700,
				Status:      messaging.TimingStatusFailed,
				Source:      messaging.TimingSourceEngine,
			},
		},
		{
			name: "reasoning started",
			params: note(t, "item/started", ItemEvent{
				ThreadID:    "th_1",
				Item:        ThreadItem{ID: "it_4", Type: "reasoning"},
				StartedAtMs: 4000,
			}),
			wantType:    "session.reasoning.started",
			wantPayload: eventPayload{AssistantMessageID: "it_4"},
			wantTiming: messaging.EventTiming{
				Kind:      messaging.TimingKindReasoning,
				ID:        "it_4:reasoning:0",
				ParentID:  "it_4",
				StartedAt: 4000,
				Status:    messaging.TimingStatusRunning,
				Source:    messaging.TimingSourceEngine,
			},
		},
		{
			name: "reasoning completed",
			params: Notification{
				Method: "item/completed",
				Params: json.RawMessage(`{"threadId":"th_1","item":{"id":"it_4","type":"reasoning",` +
					`"summary":["summary"],"content":["raw"]},"completedAtMs":5000}`),
			},
			wantType:    "session.reasoning.ended",
			wantPayload: eventPayload{AssistantMessageID: "it_4", Text: "summary\nraw"},
			wantTiming: messaging.EventTiming{
				Kind:        messaging.TimingKindReasoning,
				ID:          "it_4:reasoning:0",
				ParentID:    "it_4",
				CompletedAt: 5000,
				Status:      messaging.TimingStatusCompleted,
				Source:      messaging.TimingSourceEngine,
			},
		},
		{
			name: "fileChange started",
			params: note(t, "item/started", ItemEvent{
				ThreadID:    "th_1",
				Item:        ThreadItem{ID: "it_5", Type: "fileChange"},
				StartedAtMs: 6000,
			}),
			wantType:    "session.tool.called",
			wantPayload: eventPayload{ID: "it_5", Name: "fileChange"},
			wantTiming: messaging.EventTiming{
				Kind:      messaging.TimingKindTool,
				ID:        "it_5",
				ParentID:  "it_5",
				Category:  "edit",
				StartedAt: 6000,
				Status:    messaging.TimingStatusRunning,
				Source:    messaging.TimingSourceEngine,
			},
		},
		{
			name: "fileChange completed success",
			params: note(t, "item/completed", ItemEvent{
				ThreadID:      "th_1",
				Item:          ThreadItem{ID: "it_5", Type: "fileChange", Status: "completed"},
				CompletedAtMs: 7000,
			}),
			wantType:    "session.tool.success",
			wantPayload: eventPayload{ID: "it_5", Name: "fileChange"},
			wantTiming: messaging.EventTiming{
				Kind:        messaging.TimingKindTool,
				ID:          "it_5",
				ParentID:    "it_5",
				Category:    "edit",
				CompletedAt: 7000,
				Status:      messaging.TimingStatusCompleted,
				Source:      messaging.TimingSourceEngine,
			},
		},
		{
			name: "fileChange completed failed",
			params: note(t, "item/completed", ItemEvent{
				ThreadID:      "th_1",
				Item:          ThreadItem{ID: "it_5", Type: "fileChange", Status: "failed"},
				CompletedAtMs: 7100,
			}),
			wantType:    "session.tool.failed",
			wantPayload: eventPayload{ID: "it_5", Name: "fileChange"},
			wantTiming: messaging.EventTiming{
				Kind:        messaging.TimingKindTool,
				ID:          "it_5",
				ParentID:    "it_5",
				Category:    "edit",
				CompletedAt: 7100,
				Status:      messaging.TimingStatusFailed,
				Source:      messaging.TimingSourceEngine,
			},
		},
		{
			name: "turn started uses milliseconds",
			params: note(t, "turn/started", TurnEvent{
				ThreadID: "th_1",
				Turn:     Turn{ID: "tu_1", Status: "inProgress", StartedAt: 100},
			}),
			wantType: "session.execution.started",
			wantRaw:  "{}",
			wantTiming: messaging.EventTiming{
				Kind:      messaging.TimingKindExecution,
				ID:        "th_1",
				StartedAt: 100000,
				Status:    messaging.TimingStatusRunning,
				Source:    messaging.TimingSourceEngine,
			},
		},
		{
			name: "turn completed uses milliseconds",
			params: note(t, "turn/completed", TurnEvent{
				ThreadID: "th_1",
				Turn:     Turn{ID: "tu_1", Status: "completed", StartedAt: 100, CompletedAt: 160},
			}),
			wantType: "session.execution.succeeded",
			wantRaw:  "{}",
			wantTiming: messaging.EventTiming{
				Kind:        messaging.TimingKindExecution,
				ID:          "th_1",
				StartedAt:   100000,
				CompletedAt: 160000,
				DurationMS:  60000,
				Status:      messaging.TimingStatusCompleted,
				Source:      messaging.TimingSourceEngine,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := toEvent(tt.params)
			if !ok {
				t.Fatalf("ok = false, want event %s", tt.wantType)
			}
			if got.Type != tt.wantType || got.SessionID != "th_1" {
				t.Fatalf("event = %+v, want %s on th_1", got, tt.wantType)
			}
			if tt.wantRaw != "" {
				if string(got.Data) != tt.wantRaw {
					t.Fatalf("data = %s, want %s", got.Data, tt.wantRaw)
				}
			} else {
				var payload eventPayload
				if err := json.Unmarshal(got.Data, &payload); err != nil {
					t.Fatalf("decode payload %s: %v", got.Data, err)
				}
				if payload != tt.wantPayload {
					t.Fatalf("payload = %+v, want %+v", payload, tt.wantPayload)
				}
			}
			if got.Timing == nil {
				t.Fatal("Timing = nil, want engine hint")
			}
			if *got.Timing != tt.wantTiming {
				t.Fatalf("Timing = %+v, want %+v", *got.Timing, tt.wantTiming)
			}
		})
	}
}

func TestAdapterToPermission(t *testing.T) {
	tests := []struct {
		name       string
		req        ServerRequest
		wantOK     bool
		wantAction string
		wantRes    []string
		wantMsg    string
	}{
		{
			name: "command approval",
			req: ServerRequest{
				ID:     "4242",
				Method: "item/commandExecution/requestApproval",
				Params: mustJSON(t, CommandApprovalParams{
					ThreadID: "th_1",
					Command:  "rm -rf build",
					Reason:   "cleaning the build directory",
				}),
			},
			wantOK:     true,
			wantAction: "command",
			wantRes:    []string{"rm -rf build"},
			wantMsg:    "cleaning the build directory",
		},
		{
			name: "command approval without command",
			req: ServerRequest{
				ID:     "7",
				Method: "item/commandExecution/requestApproval",
				Params: mustJSON(t, CommandApprovalParams{ThreadID: "th_1"}),
			},
			wantOK:     true,
			wantAction: "command",
		},
		{
			name: "file change approval uses grant root",
			req: ServerRequest{
				ID:     "8",
				Method: "item/fileChange/requestApproval",
				Params: mustJSON(t, FileChangeApprovalParams{
					ThreadID:  "th_1",
					GrantRoot: "/work/proj",
					Reason:    "needs to edit main.go",
				}),
			},
			wantOK:     true,
			wantAction: "file_write",
			wantRes:    []string{"/work/proj"},
			wantMsg:    "needs to edit main.go",
		},
		{
			name: "file change approval falls back to cwd",
			req: ServerRequest{
				ID:     "9",
				Method: "item/fileChange/requestApproval",
				Params: mustJSON(t, struct {
					ThreadID string `json:"threadId"`
					Cwd      string `json:"cwd"`
					Reason   string `json:"reason"`
				}{ThreadID: "th_1", Cwd: "/work/other", Reason: "needs edit"}),
			},
			wantOK:     true,
			wantAction: "file_write",
			wantRes:    []string{"/work/other"},
			wantMsg:    "needs edit",
		},
		{
			name: "file change approval without any path",
			req: ServerRequest{
				ID:     "10",
				Method: "item/fileChange/requestApproval",
				Params: mustJSON(t, FileChangeApprovalParams{ThreadID: "th_1"}),
			},
			wantOK:     true,
			wantAction: "file_write",
		},
		{
			name: "permissions approval",
			req: ServerRequest{
				ID:     "11",
				Method: "item/permissions/requestApproval",
				Params: mustJSON(t, PermissionsApprovalParams{
					ThreadID: "th_1",
					Cwd:      "/work/proj",
					Reason:   "needs network access",
				}),
			},
			wantOK:     true,
			wantAction: "permissions",
			wantMsg:    "needs network access",
		},
		{
			name: "unknown method",
			req: ServerRequest{
				ID:     "12",
				Method: "item/unknown/requestApproval",
				Params: json.RawMessage(`{}`),
			},
			wantOK: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := toPermission(tt.req)
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if !ok {
				return
			}
			if got.ID != tt.req.ID {
				t.Fatalf("ID = %q, want rpc id %q", got.ID, tt.req.ID)
			}
			if got.SessionID != "th_1" {
				t.Fatalf("SessionID = %q, want th_1", got.SessionID)
			}
			if got.Action != tt.wantAction {
				t.Fatalf("Action = %q, want %q", got.Action, tt.wantAction)
			}
			if !reflect.DeepEqual(got.Resources, tt.wantRes) {
				t.Fatalf("Resources = %v, want %v", got.Resources, tt.wantRes)
			}
			if got.Message != tt.wantMsg {
				t.Fatalf("Message = %q, want %q", got.Message, tt.wantMsg)
			}
		})
	}
}

const aggregatedDiff = `diff --git a/new.txt b/new.txt
new file mode 100644
index 0000000..e69de29
--- /dev/null
+++ b/new.txt
@@ -0,0 +1,2 @@
+hello
+world
diff --git a/gone.txt b/gone.txt
deleted file mode 100644
index e69de29..0000000
--- a/gone.txt
+++ /dev/null
@@ -1,1 +0,0 @@
-bye
diff --git a/main.go b/main.go
index 1111111..2222222 100644
--- a/main.go
+++ b/main.go
@@ -1,2 +1,2 @@
-old
+new
 same
`

func TestAdapterToFileDiff(t *testing.T) {
	got := toFileDiff("th_1", aggregatedDiff)
	if len(got) != 3 {
		t.Fatalf("diffs = %d, want 3", len(got))
	}

	added := got[0]
	if added.File != "new.txt" || added.Status != "added" || added.Additions != 2 || added.Deletions != 0 {
		t.Fatalf("added = %+v, want new.txt added +2 -0", added)
	}
	if !strings.HasPrefix(added.Patch, "diff --git a/new.txt b/new.txt\n") ||
		!strings.Contains(added.Patch, "+hello\n") || strings.Contains(added.Patch, "gone.txt") {
		t.Fatalf("added patch = %q, want only the new.txt chunk", added.Patch)
	}

	deleted := got[1]
	if deleted.File != "gone.txt" || deleted.Status != "deleted" || deleted.Additions != 0 || deleted.Deletions != 1 {
		t.Fatalf("deleted = %+v, want gone.txt deleted +0 -1", deleted)
	}
	if !strings.Contains(deleted.Patch, "-bye\n") {
		t.Fatalf("deleted patch = %q, want the gone.txt chunk", deleted.Patch)
	}

	modified := got[2]
	if modified.File != "main.go" || modified.Status != "modified" || modified.Additions != 1 || modified.Deletions != 1 {
		t.Fatalf("modified = %+v, want main.go modified +1 -1", modified)
	}
	if !strings.Contains(modified.Patch, " same\n") {
		t.Fatalf("modified patch = %q, want the main.go chunk", modified.Patch)
	}
}

func TestAdapterToFileDiffPrefersPlusPath(t *testing.T) {
	diff := "diff --git a/old.txt b/renamed.txt\nsimilarity index 100%\n" +
		"rename from old.txt\nrename to renamed.txt\n--- a/old.txt\n+++ b/renamed.txt\n"
	got := toFileDiff("th_1", diff)
	if len(got) != 1 || got[0].File != "renamed.txt" || got[0].Status != "modified" {
		t.Fatalf("diffs = %+v, want one renamed.txt modified", got)
	}
}

func TestAdapterToFileDiffStripsOnlyOnePrefix(t *testing.T) {
	diff := "diff --git a/a/x b/a/x\n--- a/a/x\n+++ b/a/x\n@@ -0,0 +1 @@\n+x\n"
	got := toFileDiff("th_1", diff)
	if len(got) != 1 || got[0].File != "a/x" {
		t.Fatalf("diffs = %+v, want one file a/x", got)
	}
}

func TestAdapterToFileDiffEmpty(t *testing.T) {
	if got := toFileDiff("th_1", ""); got != nil {
		t.Fatalf("diffs = %+v, want nil", got)
	}
	if got := toFileDiff("th_1", "  \n\t\n"); got != nil {
		t.Fatalf("diffs = %+v, want nil for blank input", got)
	}
}

func TestAdapterApprovalResult(t *testing.T) {
	tests := []struct {
		decision string
		want     string
	}{
		{"once", "accept"},
		{"always", "acceptForSession"},
		{"reject", "decline"},
		{"unknown", "decline"},
		{"", "decline"},
	}
	for _, tt := range tests {
		got := approvalResult(tt.decision)
		if got["decision"] != tt.want {
			t.Fatalf("approvalResult(%q) = %v, want decision %q", tt.decision, got, tt.want)
		}
	}
}
