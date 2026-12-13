package opencode

import (
	"encoding/json"
	"testing"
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
