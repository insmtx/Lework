package codex

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/opencode"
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
	if len(got) != 3 {
		t.Fatalf("messages = %d, want 3 (user, agent, command)", len(got))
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
			wantData:    eventData{ID: "it_3"},
		},
		{
			name: "command completed",
			params: note(t, "item/completed", ItemEvent{
				ThreadID: "th_1",
				Item:     ThreadItem{ID: "it_3", Type: "commandExecution", Command: "ls"},
			}),
			wantOK:      true,
			wantType:    "session.tool.progress",
			wantSession: "th_1",
			wantData:    eventData{ID: "it_3"},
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
