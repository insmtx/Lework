package opencode

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/insmtx/lework/backend/pkg/messaging"
)

func TestSessionUnmarshalProjectsModel(t *testing.T) {
	raw := []byte(`{"id":"ses_1","model":{"providerID":"yygullm","id":"deepseek-flash"},
		"location":{"directory":"/w"},"time":{}}`)
	var got Session
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if got.Model == nil || got.Model.ProviderID != "yygullm" || got.Model.ID != "deepseek-flash" {
		t.Fatalf("Model = %+v", got.Model)
	}
}

func TestSessionUnmarshalWithoutModelLeavesNil(t *testing.T) {
	var got Session
	if err := json.Unmarshal([]byte(`{"id":"ses_1","location":{},"time":{}}`), &got); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if got.Model != nil {
		t.Fatalf("Model = %+v, want nil", got.Model)
	}
}

func TestSessionUnmarshalUsage(t *testing.T) {
	raw := []byte(`{"id":"ses_1","location":{"directory":"/w"},"time":{},
		"cost":{"amount":0.012,"currency":"USD"},
		"tokens":{"input":1200,"output":340,"reasoning":7,"cache":{"read":11,"write":5}}}`)
	var got Session
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if got.Cost == nil || got.Cost.Amount != 0.012 || got.Cost.Currency != "USD" {
		t.Fatalf("Cost = %+v", got.Cost)
	}
	if got.Tokens == nil || got.Tokens.Input != 1200 || got.Tokens.Output != 340 ||
		got.Tokens.Reasoning != 7 || got.Tokens.CacheRead != 11 || got.Tokens.CacheWrite != 5 {
		t.Fatalf("Tokens = %+v", got.Tokens)
	}
}

// OpenCode v2.5.1 的 cost 是裸数字（实测 "cost":0），文档里的 {amount,currency}
// 并不是它实际返回的形状；两种都要能解，否则整个会话列表都解码失败。
func TestMoneyUnmarshalAcceptsNumberAndObject(t *testing.T) {
	var number Session
	if err := json.Unmarshal([]byte(`{"id":"ses_1","location":{},"time":{},"cost":0.25}`), &number); err != nil {
		t.Fatalf("number: Unmarshal() error = %v", err)
	}
	if number.Cost == nil || number.Cost.Amount != 0.25 {
		t.Fatalf("number: Cost = %+v", number.Cost)
	}

	var object Session
	if err := json.Unmarshal([]byte(`{"id":"ses_2","location":{},"time":{},"cost":{"amount":0.5,"currency":"USD"}}`), &object); err != nil {
		t.Fatalf("object: Unmarshal() error = %v", err)
	}
	if object.Cost == nil || object.Cost.Amount != 0.5 || object.Cost.Currency != "USD" {
		t.Fatalf("object: Cost = %+v", object.Cost)
	}

	var message Message
	if err := json.Unmarshal([]byte(`{"id":"msg_1","type":"assistant","cost":1.5}`), &message); err != nil {
		t.Fatalf("message: Unmarshal() error = %v", err)
	}
	if message.Cost == nil || message.Cost.Amount != 1.5 {
		t.Fatalf("message: Cost = %+v", message.Cost)
	}
}

func TestMessageUnmarshalUsage(t *testing.T) {
	raw := []byte(`{"id":"msg_1","type":"assistant","content":[{"type":"text","text":"hi"}],
		"finish":"stop",
		"time":{"created":1000,"streamed":1500,"completed":2000},
		"cost":{"amount":0.5,"currency":"USD"},
		"tokens":{"input":1,"output":2,"reasoning":3,"cache":{"read":4,"write":5}},
		"model":{"providerID":"p","id":"m"}}`)
	var got Message
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if got.Time == nil || got.Time.Created != 1000 || got.Time.Streamed != 1500 || got.Time.Completed != 2000 {
		t.Fatalf("Time = %+v", got.Time)
	}
	if got.Cost == nil || got.Cost.Amount != 0.5 || got.Cost.Currency != "USD" {
		t.Fatalf("Cost = %+v", got.Cost)
	}
	if got.Tokens == nil || got.Tokens.Input != 1 || got.Tokens.Output != 2 ||
		got.Tokens.Reasoning != 3 || got.Tokens.CacheRead != 4 || got.Tokens.CacheWrite != 5 {
		t.Fatalf("Tokens = %+v", got.Tokens)
	}
	if got.Model == nil || got.Model.ProviderID != "p" || got.Model.ID != "m" {
		t.Fatalf("Model = %+v", got.Model)
	}
}

func TestMessageUnmarshalWithoutUsageLeavesNil(t *testing.T) {
	var got Message
	if err := json.Unmarshal([]byte(`{"id":"msg_1","type":"user","text":"hi"}`), &got); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if got.Time != nil || got.Cost != nil || got.Tokens != nil || got.Model != nil {
		t.Fatalf("usage fields = %+v %+v %+v %+v, want nil", got.Time, got.Cost, got.Tokens, got.Model)
	}
}

func TestTokenUsageUnmarshalAcceptsNestedAndFlat(t *testing.T) {
	var nested TokenUsage
	if err := json.Unmarshal([]byte(`{"input":1,"output":2,"reasoning":3,"cache":{"read":4,"write":5}}`), &nested); err != nil {
		t.Fatalf("nested: %v", err)
	}
	if nested.CacheRead != 4 || nested.CacheWrite != 5 {
		t.Fatalf("nested = %+v", nested)
	}

	var flat TokenUsage
	if err := json.Unmarshal([]byte(`{"input":1,"output":2,"reasoning":3,"cacheRead":4,"cacheWrite":5}`), &flat); err != nil {
		t.Fatalf("flat: %v", err)
	}
	if flat.CacheRead != 4 || flat.CacheWrite != 5 {
		t.Fatalf("flat = %+v", flat)
	}
}

func TestMessageUsageRoundTrip(t *testing.T) {
	src := Message{
		ID: "msg_1", Role: "assistant",
		Time:   &MessageTime{Created: 1, Completed: 2},
		Cost:   &Money{Amount: 0.5, Currency: "USD"},
		Tokens: &TokenUsage{Input: 1, Output: 2, Reasoning: 3, CacheRead: 4, CacheWrite: 5},
		TurnID: "tu_1",
	}
	data, err := json.Marshal(src)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	var got Message
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if got.Tokens == nil || got.Tokens.CacheRead != 4 || got.Tokens.CacheWrite != 5 {
		t.Fatalf("Tokens = %+v, want cache preserved", got.Tokens)
	}
	if got.Time == nil || got.Time.Completed != 2 || got.TurnID != "tu_1" {
		t.Fatalf("usage fields = %+v %q", got.Time, got.TurnID)
	}
}

func TestContentPartTimingRoundTrip(t *testing.T) {
	src := ContentPart{
		Type:   "tool",
		Tool:   "bash",
		CallID: "call_1",
		Timing: &messaging.EventTiming{
			Kind:       messaging.TimingKindTool,
			ID:         "call_1",
			Category:   "shell",
			DurationMS: 42,
			Status:     messaging.TimingStatusCompleted,
			Source:     messaging.TimingSourceEngine,
		},
	}
	data, err := json.Marshal(src)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	if !strings.Contains(string(data), `"timing":`) {
		t.Fatalf("JSON = %s, want timing field", data)
	}
	var got ContentPart
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if got.Timing == nil {
		t.Fatal("Timing = nil, want preserved")
	}
	if *got.Timing != *src.Timing {
		t.Fatalf("Timing = %+v, want %+v", *got.Timing, *src.Timing)
	}
}

func TestEventTimingRoundTrip(t *testing.T) {
	raw := []byte(`{"id":"evt_1","type":"message.part.updated","sessionID":"ses_1",
		"timing":{"kind":"tool","id":"call_1","duration_ms":42},
		"data":{"sessionID":"ses_1","text":"hi"}}`)
	var got Event
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if got.SessionID != "ses_1" {
		t.Fatalf("SessionID = %q, want ses_1", got.SessionID)
	}
	if got.Timing == nil || got.Timing.Kind != messaging.TimingKindTool ||
		got.Timing.ID != "call_1" || got.Timing.DurationMS != 42 {
		t.Fatalf("Timing = %+v, want tool timing", got.Timing)
	}

	data, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	var roundTrip Event
	if err := json.Unmarshal(data, &roundTrip); err != nil {
		t.Fatalf("round-trip Unmarshal() error = %v", err)
	}
	if roundTrip.Timing == nil || *roundTrip.Timing != *got.Timing {
		t.Fatalf("round-trip Timing = %+v, want %+v", roundTrip.Timing, got.Timing)
	}
}

func TestMessageUnmarshalContentPartTiming(t *testing.T) {
	raw, err := os.ReadFile("testdata/messages_timing.json")
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	var got Message
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if len(got.Parts) != 4 {
		t.Fatalf("Parts len = %d, want 4", len(got.Parts))
	}

	reasoning := got.Parts[0]
	wantReasoning := messaging.EventTiming{
		Kind:        messaging.TimingKindReasoning,
		ID:          "m1:reasoning:0",
		ParentID:    "m1",
		StartedAt:   1000,
		CompletedAt: 1800,
		DurationMS:  800,
		Status:      messaging.TimingStatusCompleted,
		Source:      messaging.TimingSourceEngine,
	}
	if reasoning.Timing == nil || *reasoning.Timing != wantReasoning {
		t.Fatalf("reasoning timing = %+v, want %+v", reasoning.Timing, wantReasoning)
	}
	if reasoning.Timing.Category != "" {
		t.Fatalf("reasoning category = %q, want empty", reasoning.Timing.Category)
	}

	toolCompleted := got.Parts[1]
	wantTool := messaging.EventTiming{
		Kind:        messaging.TimingKindTool,
		ID:          "call_1",
		ParentID:    "m1",
		Category:    "shell",
		StartedAt:   1200,
		CompletedAt: 1600,
		DurationMS:  400,
		Status:      messaging.TimingStatusCompleted,
		Source:      messaging.TimingSourceEngine,
	}
	if toolCompleted.Timing == nil || *toolCompleted.Timing != wantTool {
		t.Fatalf("completed tool timing = %+v, want %+v", toolCompleted.Timing, wantTool)
	}
	const completedToolState = `{"status":"completed","input":{"command":"ls"},"output":"a.txt","time":{"start":1200,"end":1600}}`
	if string(toolCompleted.State) != completedToolState {
		t.Fatalf("completed tool state = %s, want %s", toolCompleted.State, completedToolState)
	}
	var completedState struct {
		Status string `json:"status"`
		Output string `json:"output"`
		Time   struct {
			Start int64 `json:"start"`
			End   int64 `json:"end"`
		} `json:"time"`
	}
	if err := json.Unmarshal(toolCompleted.State, &completedState); err != nil {
		t.Fatalf("completed tool state Unmarshal() error = %v", err)
	}
	if completedState.Status != "completed" || completedState.Output != "a.txt" ||
		completedState.Time.Start != 1200 || completedState.Time.End != 1600 {
		t.Fatalf("completed tool state = %+v", completedState)
	}

	toolRunning := got.Parts[2]
	wantRunning := messaging.EventTiming{
		Kind:      messaging.TimingKindTool,
		ID:        "call_2",
		ParentID:  "m1",
		Category:  "read",
		StartedAt: 2000,
		Status:    messaging.TimingStatusRunning,
		Source:    messaging.TimingSourceEngine,
	}
	if toolRunning.Timing == nil || *toolRunning.Timing != wantRunning {
		t.Fatalf("running tool timing = %+v, want %+v", toolRunning.Timing, wantRunning)
	}
	const runningToolState = `{"status":"running","input":{"path":"a.txt"}}`
	if string(toolRunning.State) != runningToolState {
		t.Fatalf("running tool state = %s, want %s", toolRunning.State, runningToolState)
	}

	text := got.Parts[3]
	wantText := messaging.EventTiming{
		Kind:     messaging.TimingKindText,
		ID:       "m1:text:0",
		ParentID: "m1",
		Status:   messaging.TimingStatusUnknown,
		Source:   messaging.TimingSourceEngine,
	}
	if text.Timing == nil || *text.Timing != wantText {
		t.Fatalf("text timing = %+v, want %+v", text.Timing, wantText)
	}
}

func TestMessageUnmarshalTimingMissingFields(t *testing.T) {
	raw := []byte(`{"id":"m1","type":"assistant","content":[
		{"type":"reasoning","text":"a"},
		{"type":"text","text":"b"},
		{"type":"tool","id":"call_x","name":"grep","state":{"status":"completed","input":{"pattern":"x"}}},
		{"type":"reasoning","text":"c"},
		{"type":"text","text":"d"}
	]}`)
	var got Message
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if len(got.Parts) != 5 {
		t.Fatalf("Parts len = %d, want 5", len(got.Parts))
	}
	reasoning0 := got.Parts[0]
	if reasoning0.Timing == nil || reasoning0.Timing.Kind != messaging.TimingKindReasoning ||
		reasoning0.Timing.ID != "m1:reasoning:0" || reasoning0.Timing.ParentID != "m1" {
		t.Fatalf("reasoning0 timing = %+v", reasoning0.Timing)
	}
	if reasoning0.Timing.StartedAt != 0 || reasoning0.Timing.CompletedAt != 0 ||
		reasoning0.Timing.DurationMS != 0 {
		t.Fatalf("reasoning0 timing = %+v, want missing times", reasoning0.Timing)
	}
	if reasoning0.Timing.Status != messaging.TimingStatusUnknown ||
		reasoning0.Timing.Source != messaging.TimingSourceEngine {
		t.Fatalf("reasoning0 timing = %+v, want unknown engine timing", reasoning0.Timing)
	}
	text0 := got.Parts[1]
	if text0.Timing == nil || text0.Timing.ID != "m1:text:0" ||
		text0.Timing.StartedAt != 0 || text0.Timing.CompletedAt != 0 || text0.Timing.DurationMS != 0 ||
		text0.Timing.Status != messaging.TimingStatusUnknown {
		t.Fatalf("text0 timing = %+v", text0.Timing)
	}
	tool := got.Parts[2]
	if tool.Timing == nil || tool.Timing.Kind != messaging.TimingKindTool ||
		tool.Timing.ID != "call_x" || tool.Timing.Category != "search" ||
		tool.Timing.StartedAt != 0 || tool.Timing.CompletedAt != 0 || tool.Timing.DurationMS != 0 {
		t.Fatalf("tool timing = %+v", tool.Timing)
	}
	if tool.Timing.Status != messaging.TimingStatusCompleted {
		t.Fatalf("tool timing status = %q, want completed", tool.Timing.Status)
	}
	const toolState = `{"status":"completed","input":{"pattern":"x"}}`
	if string(tool.State) != toolState {
		t.Fatalf("tool state = %s, want %s", tool.State, toolState)
	}
	reasoning1 := got.Parts[3]
	if reasoning1.Timing == nil || reasoning1.Timing.ID != "m1:reasoning:1" {
		t.Fatalf("reasoning1 timing = %+v, want independent reasoning ordinal", reasoning1.Timing)
	}
	text1 := got.Parts[4]
	if text1.Timing == nil || text1.Timing.ID != "m1:text:1" {
		t.Fatalf("text1 timing = %+v, want independent text ordinal", text1.Timing)
	}
	// 缺失时间字段序列化时不应伪造 0 值。
	data, err := json.Marshal(reasoning0.Timing)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	for _, field := range []string{"started_at", "completed_at", "duration_ms"} {
		if strings.Contains(string(data), `"`+field+`"`) {
			t.Fatalf("missing times marshaled %s in %s", field, data)
		}
	}

	raw = []byte(`{"type":"assistant","content":[
		{"type":"reasoning","text":"a"},
		{"type":"text","text":"b"},
		{"type":"tool","id":"call_empty","name":"edit","state":{"status":"completed"}}
	]}`)
	var empty Message
	if err := json.Unmarshal(raw, &empty); err != nil {
		t.Fatalf("empty id Unmarshal() error = %v", err)
	}
	if empty.Parts[0].Timing == nil || empty.Parts[0].Timing.ID != ":reasoning:0" ||
		empty.Parts[0].Timing.ParentID != "" {
		t.Fatalf("empty reasoning timing = %+v", empty.Parts[0].Timing)
	}
	if empty.Parts[1].Timing == nil || empty.Parts[1].Timing.ID != ":text:0" ||
		empty.Parts[1].Timing.ParentID != "" {
		t.Fatalf("empty text timing = %+v", empty.Parts[1].Timing)
	}
	if empty.Parts[2].Timing == nil || empty.Parts[2].Timing.ID != "call_empty" ||
		empty.Parts[2].Timing.Category != "edit" {
		t.Fatalf("empty tool timing = %+v", empty.Parts[2].Timing)
	}
}

func TestMessageUnmarshalTimingStatusMapping(t *testing.T) {
	cases := []struct {
		stateStatus string
		want        string
	}{
		{"completed", messaging.TimingStatusCompleted},
		{"done", messaging.TimingStatusCompleted},
		{"error", messaging.TimingStatusFailed},
		{"running", messaging.TimingStatusRunning},
		{"streaming", messaging.TimingStatusRunning},
		{"pending", messaging.TimingStatusRunning},
		{"cancelled", messaging.TimingStatusUnknown},
		{"aborted", messaging.TimingStatusUnknown},
	}
	for _, tc := range cases {
		raw := []byte(`{"id":"m1","type":"assistant","content":[{"type":"tool","id":"call_1","name":"bash","state":{"status":"` + tc.stateStatus + `"}}]}`)
		var got Message
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("%s: Unmarshal() error = %v", tc.stateStatus, err)
		}
		timing := got.Parts[0].Timing
		if timing == nil || timing.Status != tc.want {
			t.Fatalf("%s: timing = %+v, want status %q", tc.stateStatus, timing, tc.want)
		}
	}
}

func TestMessageUnmarshalTimingSkewDropsDuration(t *testing.T) {
	raw := []byte(`{"id":"m2","type":"assistant","content":[
		{"type":"reasoning","text":"r","time":{"created":1800,"completed":1000}},
		{"type":"tool","id":"call_skew","name":"bash","state":{"status":"completed","time":{"start":1600,"end":1200}}}
	]}`)
	var got Message
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	reasoning := got.Parts[0].Timing
	if reasoning == nil || reasoning.StartedAt != 1800 || reasoning.CompletedAt != 1000 ||
		reasoning.DurationMS != 0 || reasoning.Status != messaging.TimingStatusCompleted {
		t.Fatalf("reasoning timing = %+v, want retained times without duration", reasoning)
	}
	tool := got.Parts[1].Timing
	if tool == nil || tool.StartedAt != 1600 || tool.CompletedAt != 1200 ||
		tool.DurationMS != 0 || tool.Status != messaging.TimingStatusCompleted {
		t.Fatalf("tool timing = %+v, want retained times without duration", tool)
	}
}

func TestSessionUnmarshalCreatedAndOutcome(t *testing.T) {
	raw := []byte(`{"id":"ses_1","outcome":"succeeded",
		"location":{"directory":"/w"},"time":{"created":1796642168967,"updated":1796644451284}}`)
	var got Session
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if got.Outcome != "succeeded" {
		t.Fatalf("Outcome = %q", got.Outcome)
	}
	if got.CreatedAt.UnixMilli() != 1796642168967 {
		t.Fatalf("CreatedAt = %v", got.CreatedAt)
	}
}
