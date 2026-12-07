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
