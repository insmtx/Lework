package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRouteTaskForwardsToAgent(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, agent, conn := env.addNodeWithCapabilities("dev-box", []string{"task.route"})

	got := replyOK(t, agent, conn, `{"target":"project","directory":"/w/a","name":"a"}`)
	httpRec := env.do(http.MethodPost, "/api/tasks/route",
		`{"node_id":"`+rec.ID+`","directory":"/w","text":"补退款接口"}`)
	requireStatus(t, httpRec, http.StatusOK)

	assertRouteResult(t, httpRec, map[string]string{
		"target": "project", "directory": "/w/a", "name": "a",
	})

	frame := waitFrame(t, got)
	if frame.Method != "task.route" {
		t.Fatalf("method = %q, want task.route", frame.Method)
	}
	params := decodeParams(t, frame)
	if params["directory"] != "/w" || params["text"] != "补退款接口" {
		t.Fatalf("params = %v", params)
	}
}

func TestRouteTaskRejectsRelativeDirectory(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, agent, _ := env.addNodeWithCapabilities("dev-box", []string{"task.route"})

	httpRec := env.do(http.MethodPost, "/api/tasks/route",
		`{"node_id":"`+rec.ID+`","directory":"w","text":"x"}`)
	requireErrorCode(t, httpRec, http.StatusBadRequest, "invalid_request")
	if len(agent.frames) != 0 {
		t.Fatalf("agent received %d requests, want none", len(agent.frames))
	}
}

func TestRouteTaskRequiresCapability(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, _, _ := env.addNodeWithCapabilities("old-box", []string{"session.create"})

	httpRec := env.do(http.MethodPost, "/api/tasks/route",
		`{"node_id":"`+rec.ID+`","directory":"/w","text":"x"}`)
	requireErrorCode(t, httpRec, http.StatusConflict, "capability_unavailable")
}

func TestRouteTaskRequiresText(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, _, _ := env.addNodeWithCapabilities("dev-box", []string{"task.route"})

	httpRec := env.do(http.MethodPost, "/api/tasks/route",
		`{"node_id":"`+rec.ID+`","directory":"/w","text":"  "}`)
	requireErrorCode(t, httpRec, http.StatusBadRequest, "invalid_request")
}

func assertRouteResult(t *testing.T, rec *httptest.ResponseRecorder, want map[string]string) {
	t.Helper()
	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	for key, value := range want {
		if got[key] != value {
			t.Fatalf("%s = %q, want %q (body %s)", key, got[key], value, rec.Body.String())
		}
	}
}
