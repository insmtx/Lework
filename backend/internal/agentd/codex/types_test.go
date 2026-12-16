package codex

import (
	"encoding/json"
	"os"
	"testing"
)

// readFixture loads a recorded app-server payload from testdata.
func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return data
}

func TestUnmarshalThreadListResponse(t *testing.T) {
	var got ThreadListResponse
	if err := json.Unmarshal(readFixture(t, "thread_list_response.json"), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(got.Data) != 2 {
		t.Fatalf("data len = %d, want 2", len(got.Data))
	}
	first := got.Data[0]
	if first.ID != "th_1" || first.Cwd != "/work/proj" || first.Name != "First thread" {
		t.Errorf("first thread identity = %+v", first)
	}
	if first.Preview != "hello there" || first.ProjectID != "proj_1" {
		t.Errorf("first thread meta = %+v", first)
	}
	if first.UpdatedAt != 1733000000 || first.Status.Type != "idle" {
		t.Errorf("first thread status = %+v", first)
	}
	if first.ParentThreadID != "" {
		t.Errorf("first ParentThreadID = %q, want empty", first.ParentThreadID)
	}
	second := got.Data[1]
	if second.ParentThreadID != "th_1" || second.Status.Type != "active" {
		t.Errorf("second thread = %+v", second)
	}
	if got.NextCursor == nil || *got.NextCursor != "cursor_2" {
		t.Errorf("NextCursor = %v, want cursor_2", got.NextCursor)
	}
}

func TestUnmarshalThreadReadResponse(t *testing.T) {
	var got ThreadReadResponse
	if err := json.Unmarshal(readFixture(t, "thread_read_response.json"), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	thread := got.Thread
	if thread.ID != "th_1" || thread.Status.Type != "active" {
		t.Fatalf("thread = %+v", thread)
	}
	if len(thread.Turns) != 1 {
		t.Fatalf("turns len = %d, want 1", len(thread.Turns))
	}
	turn := thread.Turns[0]
	if turn.ID != "tu_1" || turn.Status != "completed" {
		t.Errorf("turn = %+v", turn)
	}
	if turn.StartedAt != 1733000000 || turn.CompletedAt != 1733000005 {
		t.Errorf("turn times = %d..%d", turn.StartedAt, turn.CompletedAt)
	}
	if len(turn.Items) != 6 {
		t.Fatalf("items len = %d, want 6", len(turn.Items))
	}

	user := turn.Items[0]
	if user.Type != "userMessage" || len(user.Content) != 2 {
		t.Fatalf("user item = %+v", user)
	}
	if user.Content[0].Type != "text" || user.Content[0].Text != "list files" {
		t.Errorf("user content[0] = %+v", user.Content[0])
	}

	agent := turn.Items[1]
	if agent.Type != "agentMessage" || agent.Text != "Running ls" {
		t.Errorf("agent item = %+v", agent)
	}

	cmd := turn.Items[2]
	if cmd.Command != "ls -la" || cmd.Cwd != "/work/proj" || cmd.Status != "completed" {
		t.Errorf("command item = %+v", cmd)
	}
	if cmd.AggregatedOutput != "a.txt\nb.txt\n" {
		t.Errorf("aggregated output = %q", cmd.AggregatedOutput)
	}
	if cmd.ExitCode == nil || *cmd.ExitCode != 0 {
		t.Errorf("exit code = %v, want 0", cmd.ExitCode)
	}
	if cmd.DurationMs == nil || *cmd.DurationMs != 42 {
		t.Errorf("duration = %v, want 42", cmd.DurationMs)
	}

	reasoning := turn.Items[3]
	if reasoning.Type != "reasoning" || len(reasoning.Summary) != 1 || reasoning.Summary[0] != "thinking about it" {
		t.Errorf("reasoning item = %+v", reasoning)
	}
	if len(reasoning.Reasoning) != 1 || reasoning.Reasoning[0] != "raw chain of thought" {
		t.Errorf("reasoning content = %+v, want raw chain of thought", reasoning.Reasoning)
	}
	// reasoning.content is []string, not []UserInput; it must not leak into Content.
	if len(reasoning.Content) != 0 {
		t.Errorf("reasoning Content = %+v, want empty", reasoning.Content)
	}

	fileChange := turn.Items[4]
	if fileChange.Status != "completed" || len(fileChange.Changes) != 2 {
		t.Fatalf("fileChange item = %+v", fileChange)
	}
	if fileChange.Changes[0].Path != "main.go" || fileChange.Changes[0].Kind != "update" {
		t.Errorf("change[0] = %+v", fileChange.Changes[0])
	}
	if fileChange.Changes[0].Diff == "" {
		t.Error("change[0].Diff is empty")
	}
	if fileChange.Changes[1].Kind != "delete" {
		t.Errorf("change[1].Kind = %q, want delete", fileChange.Changes[1].Kind)
	}

	// Unknown item types are kept by id/type and must not fail the whole turn.
	unknown := turn.Items[5]
	if unknown.ID != "it_6" || unknown.Type != "webSearch" {
		t.Errorf("unknown item = %+v", unknown)
	}
}

func TestUnmarshalReasoningItemKeepsSummaryAndContent(t *testing.T) {
	var item ThreadItem
	raw := `{"id":"it_r","type":"reasoning","summary":["summary one","summary two"],"content":["content one"]}`
	if err := json.Unmarshal([]byte(raw), &item); err != nil {
		t.Fatalf("unmarshal reasoning: %v", err)
	}
	if item.ID != "it_r" || item.Type != "reasoning" {
		t.Fatalf("reasoning identity = %+v", item)
	}
	if len(item.Summary) != 2 || item.Summary[0] != "summary one" || item.Summary[1] != "summary two" {
		t.Errorf("Summary = %+v, want both summary entries", item.Summary)
	}
	if len(item.Reasoning) != 1 || item.Reasoning[0] != "content one" {
		t.Errorf("Reasoning = %+v, want content one", item.Reasoning)
	}
}

func TestUnmarshalFileChangeKindTaggedAndString(t *testing.T) {
	var item ThreadItem
	raw := `{"id":"it_f","type":"fileChange","status":"completed","changes":[` +
		`{"path":"a.go","kind":{"type":"add"},"diff":"+"},` +
		`{"path":"b.go","kind":"delete","diff":"-"}]}`
	if err := json.Unmarshal([]byte(raw), &item); err != nil {
		t.Fatalf("unmarshal fileChange: %v", err)
	}
	if len(item.Changes) != 2 {
		t.Fatalf("changes = %+v, want 2", item.Changes)
	}
	if item.Changes[0].Path != "a.go" || item.Changes[0].Kind != "add" {
		t.Errorf("tagged change = %+v, want a.go add", item.Changes[0])
	}
	if item.Changes[1].Path != "b.go" || item.Changes[1].Kind != "delete" {
		t.Errorf("string change = %+v, want b.go delete", item.Changes[1])
	}
}

func TestUnmarshalNotifications(t *testing.T) {
	var delta AgentMessageDelta
	if err := json.Unmarshal(readFixture(t, "agent_message_delta.json"), &delta); err != nil {
		t.Fatalf("delta: %v", err)
	}
	if delta.ThreadID != "th_1" || delta.TurnID != "tu_1" || delta.ItemID != "it_2" || delta.Delta != "Hello" {
		t.Errorf("delta = %+v", delta)
	}

	var completed TurnEvent
	if err := json.Unmarshal(readFixture(t, "turn_completed.json"), &completed); err != nil {
		t.Fatalf("turn completed: %v", err)
	}
	if completed.ThreadID != "th_1" || completed.Turn.ID != "tu_1" || completed.Turn.Status != "completed" {
		t.Errorf("turn completed = %+v", completed)
	}
	if len(completed.Turn.Items) != 1 || completed.Turn.Items[0].Text != "Done" {
		t.Errorf("turn items = %+v", completed.Turn.Items)
	}

	var started ItemEvent
	if err := json.Unmarshal(readFixture(t, "item_started.json"), &started); err != nil {
		t.Fatalf("item started: %v", err)
	}
	if started.ThreadID != "th_1" || started.Item.ID != "it_2" || started.StartedAtMs != 1733000000123 {
		t.Errorf("item started = %+v", started)
	}
	if started.CompletedAtMs != 0 {
		t.Errorf("completedAtMs = %d, want 0", started.CompletedAtMs)
	}

	var itemDone ItemEvent
	if err := json.Unmarshal(readFixture(t, "item_completed.json"), &itemDone); err != nil {
		t.Fatalf("item completed: %v", err)
	}
	if itemDone.Item.Text != "Done" || itemDone.CompletedAtMs != 1733000001123 {
		t.Errorf("item completed = %+v", itemDone)
	}

	var threadStarted ThreadEvent
	if err := json.Unmarshal(readFixture(t, "thread_started.json"), &threadStarted); err != nil {
		t.Fatalf("thread started: %v", err)
	}
	if threadStarted.Thread.ID != "th_9" || threadStarted.Thread.Status.Type != "notLoaded" {
		t.Errorf("thread started = %+v", threadStarted.Thread)
	}
	if threadStarted.Thread.Name != "" {
		t.Errorf("null name = %q, want empty", threadStarted.Thread.Name)
	}

	var nameUpdated ThreadNameUpdated
	if err := json.Unmarshal(readFixture(t, "thread_name_updated.json"), &nameUpdated); err != nil {
		t.Fatalf("thread name updated: %v", err)
	}
	if nameUpdated.ThreadID != "th_1" || nameUpdated.ThreadName != "Renamed thread" {
		t.Errorf("name updated = %+v", nameUpdated)
	}

	var diff TurnDiffUpdated
	if err := json.Unmarshal(readFixture(t, "turn_diff_updated.json"), &diff); err != nil {
		t.Fatalf("turn diff updated: %v", err)
	}
	if diff.ThreadID != "th_1" || diff.TurnID != "tu_1" || diff.Diff == "" {
		t.Errorf("diff updated = %+v", diff)
	}
}

func TestUnmarshalApprovals(t *testing.T) {
	var command CommandApprovalParams
	if err := json.Unmarshal(readFixture(t, "command_execution_approval.json"), &command); err != nil {
		t.Fatalf("command approval: %v", err)
	}
	if command.ItemID != "it_3" || command.ThreadID != "th_1" || command.TurnID != "tu_1" {
		t.Errorf("command approval ids = %+v", command)
	}
	if command.Command != "rm -rf build" || command.Cwd != "/work/proj" {
		t.Errorf("command approval body = %+v", command)
	}
	if command.Reason != "cleaning the build directory" {
		t.Errorf("command approval reason = %q", command.Reason)
	}

	var fileChange FileChangeApprovalParams
	if err := json.Unmarshal(readFixture(t, "file_change_approval.json"), &fileChange); err != nil {
		t.Fatalf("file change approval: %v", err)
	}
	if fileChange.ItemID != "it_5" || fileChange.GrantRoot != "/work/proj" {
		t.Errorf("file change approval = %+v", fileChange)
	}
	if fileChange.Reason != "needs to edit main.go" {
		t.Errorf("file change reason = %q", fileChange.Reason)
	}

	var perms PermissionsApprovalParams
	if err := json.Unmarshal(readFixture(t, "permissions_approval.json"), &perms); err != nil {
		t.Fatalf("permissions approval: %v", err)
	}
	if perms.ItemID != "it_7" || perms.Cwd != "/work/proj" {
		t.Errorf("permissions approval = %+v", perms)
	}
	if perms.Reason != "needs network access" {
		t.Errorf("permissions reason = %q", perms.Reason)
	}
}

func TestUnmarshalRPCEnvelope(t *testing.T) {
	var resp rpcResponse
	if err := json.Unmarshal(readFixture(t, "rpc_response.json"), &resp); err != nil {
		t.Fatalf("rpc response: %v", err)
	}
	if string(resp.ID) != "7" || resp.Error != nil {
		t.Fatalf("rpc response = %+v", resp)
	}
	var result TurnStartResponse
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		t.Fatalf("decode result: %v", err)
	}
	if result.Turn.ID != "tu_9" || result.Turn.Status != "inProgress" {
		t.Errorf("turn = %+v", result.Turn)
	}

	var note Notification
	if err := json.Unmarshal(readFixture(t, "notification_envelope.json"), &note); err != nil {
		t.Fatalf("notification: %v", err)
	}
	if note.Method != "item/agentMessage/delta" || len(note.Params) == 0 {
		t.Errorf("notification = %+v", note)
	}
	var fromNotification AgentMessageDelta
	if err := json.Unmarshal(note.Params, &fromNotification); err != nil {
		t.Fatalf("notification params: %v", err)
	}
	if fromNotification.Delta != "Hello" {
		t.Errorf("notification delta = %q", fromNotification.Delta)
	}
}
