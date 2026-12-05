package api

import (
	"net/http"
	"testing"
	"time"
)

func TestNodeModelConfigRequiresCapability(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, _, _ := env.addNodeWithCapabilities("old", []string{"session.list"})

	got := env.do(http.MethodGet, "/api/nodes/"+rec.ID+"/model-config", "")
	requireErrorCode(t, got, http.StatusConflict, "capability_unavailable")
}

func TestNodeModelConfigOffline(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, _, _ := env.addNodeWithCapabilities("box", []string{"model.snapshot"})
	env.registry.CloseAll()

	got := env.do(http.MethodGet, "/api/nodes/"+rec.ID+"/model-config", "")
	requireErrorCode(t, got, http.StatusConflict, "node_offline")
}

func TestNodeModelConfigUnknownNode(t *testing.T) {
	env := newTestEnv(t, time.Second)
	got := env.do(http.MethodGet, "/api/nodes/node_missing/model-config", "")
	requireErrorCode(t, got, http.StatusNotFound, "not_found")
}

func TestNodeModelConfigSnapshotForwarding(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, agent, conn := env.addNodeWithCapabilities("box", []string{"model.snapshot"})

	result := `{"service":{"running":true},"providers":[]}`
	got := replyOK(t, agent, conn, result)
	httpRec := env.do(http.MethodGet, "/api/nodes/"+rec.ID+"/model-config", "")
	requireStatus(t, httpRec, http.StatusOK)
	if body := httpRec.Body.String(); body != result+"\n" {
		t.Fatalf("body = %q", body)
	}
	frame := waitFrame(t, got)
	if frame.Method != "model.snapshot" {
		t.Fatalf("method = %q, want model.snapshot", frame.Method)
	}
	if string(frame.Params) != "" && string(frame.Params) != "null" {
		t.Fatalf("params = %s, want empty", frame.Params)
	}
}

func TestNodeModelDefaultForwarding(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, agent, conn := env.addNodeWithCapabilities("box", []string{"model.snapshot"})

	got := replyOK(t, agent, conn, `{}`)
	httpRec := env.do(http.MethodPut, "/api/nodes/"+rec.ID+"/model-config/default", `{"model":"p/m"}`)
	requireStatus(t, httpRec, http.StatusOK)
	frame := waitFrame(t, got)
	if frame.Method != "model.default.set" {
		t.Fatalf("method = %q", frame.Method)
	}
	params := decodeParamsInto[struct {
		Model *string `json:"model"`
	}](t, frame)
	if params.Model == nil || *params.Model != "p/m" {
		t.Fatalf("params = %+v", params)
	}

	got = replyOK(t, agent, conn, `{}`)
	httpRec = env.do(http.MethodPut, "/api/nodes/"+rec.ID+"/model-config/default", `{"model":null}`)
	requireStatus(t, httpRec, http.StatusOK)
	frame = waitFrame(t, got)
	params = decodeParamsInto[struct {
		Model *string `json:"model"`
	}](t, frame)
	if params.Model != nil {
		t.Fatalf("model = %v, want null", params.Model)
	}
}

func TestNodeProviderForwarding(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, agent, conn := env.addNodeWithCapabilities("box", []string{"model.snapshot"})

	got := replyOK(t, agent, conn, `{}`)
	httpRec := env.do(http.MethodPut, "/api/nodes/"+rec.ID+"/model-config/providers/proxy",
		`{"name":"Proxy","base_url":"https://x/v1","model_id":"m","model_name":"M","key":"sk-x"}`)
	requireStatus(t, httpRec, http.StatusOK)
	frame := waitFrame(t, got)
	if frame.Method != "provider.save" {
		t.Fatalf("method = %q", frame.Method)
	}
	params := decodeParams(t, frame)
	if params["id"] != "proxy" || params["name"] != "Proxy" || params["base_url"] != "https://x/v1" ||
		params["model_id"] != "m" || params["model_name"] != "M" || params["key"] != "sk-x" {
		t.Fatalf("params = %v", params)
	}

	got = replyOK(t, agent, conn, `{}`)
	httpRec = env.do(http.MethodDelete, "/api/nodes/"+rec.ID+"/model-config/providers/proxy", "")
	requireStatus(t, httpRec, http.StatusOK)
	frame = waitFrame(t, got)
	if frame.Method != "provider.delete" || decodeParams(t, frame)["id"] != "proxy" {
		t.Fatalf("frame = %s %v", frame.Method, decodeParams(t, frame))
	}
}

func TestNodeCredentialForwarding(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, agent, conn := env.addNodeWithCapabilities("box", []string{"model.snapshot"})

	got := replyOK(t, agent, conn, `{}`)
	httpRec := env.do(http.MethodPost, "/api/nodes/"+rec.ID+"/model-config/credentials",
		`{"provider_id":"deepseek","key":"sk-x"}`)
	requireStatus(t, httpRec, http.StatusOK)
	frame := waitFrame(t, got)
	if frame.Method != "credential.save" {
		t.Fatalf("method = %q", frame.Method)
	}
	if params := decodeParams(t, frame); params["provider_id"] != "deepseek" || params["key"] != "sk-x" {
		t.Fatalf("params = %v", params)
	}

	got = replyOK(t, agent, conn, `{}`)
	httpRec = env.do(http.MethodDelete, "/api/nodes/"+rec.ID+"/model-config/credentials/cred_1", "")
	requireStatus(t, httpRec, http.StatusOK)
	frame = waitFrame(t, got)
	if frame.Method != "credential.delete" || decodeParams(t, frame)["credential_id"] != "cred_1" {
		t.Fatalf("frame = %s %v", frame.Method, decodeParams(t, frame))
	}
}

func TestNodeModelConfigRejectsMalformedBody(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, agent, _ := env.addNodeWithCapabilities("box", []string{"model.snapshot"})

	httpRec := env.do(http.MethodPut, "/api/nodes/"+rec.ID+"/model-config/default", `{`)
	requireErrorCode(t, httpRec, http.StatusBadRequest, "invalid_request")
	if len(agent.frames) != 0 {
		t.Fatalf("agent received %d requests, want none", len(agent.frames))
	}
}
