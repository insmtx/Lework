package api

import (
	"net/http"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

func TestNodeCommandListSaveDeleteForward(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, agent, conn := env.addNodeWithCapabilities("dev-box",
		[]string{"command.list", "command.save", "command.delete"})

	got := replyOK(t, agent, conn, `{"commands":[{"name":"review","description":"Review","scope":"global","source":"custom","editable":true}]}`)
	httpRec := env.do(http.MethodGet, "/api/nodes/"+rec.ID+"/commands?engine=pi&scope=global", "")
	requireStatus(t, httpRec, http.StatusOK)
	if body := httpRec.Body.String(); body != `{"commands":[{"name":"review","description":"Review","scope":"global","source":"custom","editable":true}]}`+"\n" {
		t.Fatalf("body = %q", body)
	}
	frame := waitFrame(t, got)
	if frame.Method != "command.list" {
		t.Fatalf("method = %q, want command.list", frame.Method)
	}
	params := decodeParams(t, frame)
	if params["engine"] != "pi" || params["scope"] != "global" || params["directory"] != "" {
		t.Fatalf("list params = %v", params)
	}

	got = replyOK(t, agent, conn, `{"name":"fix-it","description":"Fix","scope":"project","source":"custom","editable":true}`)
	httpRec = env.do(http.MethodPut, "/api/nodes/"+rec.ID+"/commands/fix-it",
		`{"engine":"pi","scope":"project","directory":"/work","description":"Fix","prompt":"Fix it"}`)
	requireStatus(t, httpRec, http.StatusOK)
	frame = waitFrame(t, got)
	if frame.Method != "command.save" {
		t.Fatalf("method = %q, want command.save", frame.Method)
	}
	params = decodeParams(t, frame)
	if params["engine"] != "pi" || params["scope"] != "project" || params["directory"] != "/work" ||
		params["name"] != "fix-it" || params["description"] != "Fix" || params["prompt"] != "Fix it" {
		t.Fatalf("save params = %v", params)
	}

	// 缺省 engine 由控制面补成 opencode，name 始终取路径参数。
	got = replyOK(t, agent, conn, `{"name":"plain","scope":"global","source":"custom","editable":true}`)
	httpRec = env.do(http.MethodPut, "/api/nodes/"+rec.ID+"/commands/plain",
		`{"scope":"global","description":"","prompt":"Body"}`)
	requireStatus(t, httpRec, http.StatusOK)
	frame = waitFrame(t, got)
	params = decodeParams(t, frame)
	if params["engine"] != "opencode" || params["scope"] != "global" || params["name"] != "plain" {
		t.Fatalf("default-engine save params = %v", params)
	}

	got = replyOK(t, agent, conn, `{"name":"plain","description":"Updated","scope":"global","source":"custom","editable":true}`)
	httpRec = env.do(http.MethodPut, "/api/nodes/"+rec.ID+"/commands/plain",
		`{"scope":"global","description":"Updated","prompt":"Body 2","overwrite":true}`)
	requireStatus(t, httpRec, http.StatusOK)
	frame = waitFrame(t, got)
	overwriteParams := decodeParamsInto[struct {
		Engine      string `json:"engine"`
		Scope       string `json:"scope"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Prompt      string `json:"prompt"`
		Overwrite   bool   `json:"overwrite"`
	}](t, frame)
	if !overwriteParams.Overwrite || overwriteParams.Engine != "opencode" ||
		overwriteParams.Name != "plain" || overwriteParams.Description != "Updated" ||
		overwriteParams.Prompt != "Body 2" {
		t.Fatalf("overwrite save params = %+v", overwriteParams)
	}

	got = replyOK(t, agent, conn, `{"name":"fix-it","scope":"project"}`)
	httpRec = env.do(http.MethodDelete,
		"/api/nodes/"+rec.ID+"/commands/fix-it?engine=pi&scope=project&directory=%2Fwork", "")
	requireStatus(t, httpRec, http.StatusOK)
	frame = waitFrame(t, got)
	if frame.Method != "command.delete" {
		t.Fatalf("method = %q, want command.delete", frame.Method)
	}
	params = decodeParams(t, frame)
	if params["engine"] != "pi" || params["scope"] != "project" || params["directory"] != "/work" || params["name"] != "fix-it" {
		t.Fatalf("delete params = %v", params)
	}
}

func TestNodeCommandValidationAndCapabilityGate(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, agent, _ := env.addNodeWithCapabilities("old-box", []string{"catalog.list"})

	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/nodes/" + rec.ID + "/commands?scope=global", ""},
		{http.MethodPut, "/api/nodes/" + rec.ID + "/commands/x", `{"scope":"global","description":"d","prompt":"p"}`},
		{http.MethodDelete, "/api/nodes/" + rec.ID + "/commands/x?scope=global", ""},
	} {
		httpRec := env.do(tc.method, tc.path, tc.body)
		requireErrorCode(t, httpRec, http.StatusConflict, "capability_unavailable")
	}
	if len(agent.frames) != 0 {
		t.Fatalf("agent received %d frames for unsupported nodes", len(agent.frames))
	}

	env2 := newTestEnv(t, time.Second)
	rec2, agent2, _ := env2.addNodeWithCapabilities("new-box",
		[]string{"command.list", "command.save", "command.delete"})

	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/nodes/" + rec2.ID + "/commands", ""},
		{http.MethodGet, "/api/nodes/" + rec2.ID + "/commands?scope=weird", ""},
		{http.MethodGet, "/api/nodes/" + rec2.ID + "/commands?scope=project", ""},
		{http.MethodGet, "/api/nodes/" + rec2.ID + "/commands?engine=other&scope=global", ""},
		{http.MethodPut, "/api/nodes/" + rec2.ID + "/commands/x", `{"scope":"weird","description":"d","prompt":"p"}`},
		{http.MethodPut, "/api/nodes/" + rec2.ID + "/commands/x", `{"scope":"project","description":"d","prompt":"p"}`},
		{http.MethodPut, "/api/nodes/" + rec2.ID + "/commands/x", `{"scope":"global","description":"d","prompt":"  "}`},
		{http.MethodPut, "/api/nodes/" + rec2.ID + "/commands/bad%20name", `{"scope":"global","description":"d","prompt":"p"}`},
		{http.MethodDelete, "/api/nodes/" + rec2.ID + "/commands/bad%20name?scope=global", ""},
		{http.MethodDelete, "/api/nodes/" + rec2.ID + "/commands/x", ""},
		{http.MethodDelete, "/api/nodes/" + rec2.ID + "/commands/x?scope=project", ""},
	} {
		httpRec := env2.do(tc.method, tc.path, tc.body)
		requireErrorCode(t, httpRec, http.StatusBadRequest, "invalid_request")
	}
	if len(agent2.frames) != 0 {
		t.Fatalf("agent received %d frames for invalid params", len(agent2.frames))
	}
}

func TestNodeCommandAgentErrorMapping(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, agent, conn := env.addNodeWithCapabilities("dev-box",
		[]string{"command.list", "command.save", "command.delete"})

	cases := []struct {
		remoteCode string
		wantStatus int
		wantCode   string
	}{
		{"command_exists", http.StatusConflict, "command_exists"},
		{"command_not_found", http.StatusNotFound, "not_found"},
		{"engine_unsupported", http.StatusConflict, "capability_unavailable"},
		{"internal_error", http.StatusBadGateway, "agent_error"},
	}
	for _, tc := range cases {
		replyErr(t, agent, conn, tc.remoteCode, "boom")
		httpRec := env.do(http.MethodGet, "/api/nodes/"+rec.ID+"/commands?scope=global", "")
		requireErrorCode(t, httpRec, tc.wantStatus, tc.wantCode)
	}
}

func TestNodeCommandHidesForeignNode(t *testing.T) {
	env := newTestEnv(t, time.Second)
	owner := createTestUser(t, env, "commands-owner@x.c", testLoginPassword, "user", "active")
	stranger := createTestUser(t, env, "commands-stranger@x.c", testLoginPassword, "user", "active")
	rec, _, _ := env.addNodeWithCapabilities("owned-box",
		[]string{"command.list", "command.save", "command.delete"})
	mustAddMember(t, env, rec.ID, owner.ID, store.NodeRoleOwner)

	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/nodes/" + rec.ID + "/commands?scope=global", ""},
		{http.MethodPut, "/api/nodes/" + rec.ID + "/commands/x", `{"scope":"global","description":"d","prompt":"p"}`},
		{http.MethodDelete, "/api/nodes/" + rec.ID + "/commands/x?scope=global", ""},
	} {
		httpRec := doJSONAs(t, env, stranger.ID, tc.method, tc.path, tc.body)
		requireStatus(t, httpRec, http.StatusNotFound)
		if httpRec.Body.String() != foreignNotFoundBody {
			t.Fatalf("foreign body = %q, want %q", httpRec.Body.String(), foreignNotFoundBody)
		}
	}
}
