package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/authn"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
	"github.com/insmtx/lework/backend/pkg/ctlapi"
)

// claimNodeForUser 写入一条可认证的节点：凭证 + 可选的 owner 成员行。
//
// userID 为空时只写凭证，用来构造「凭证有效但节点未认领」的场景，这是
// 401 与 node_unclaimed 的区别所在。
func (e *testEnv) claimNodeForUser(name, userID string) (store.Node, string) {
	e.t.Helper()

	node, _, _ := e.addNode(name)
	raw, hash, err := authn.NewToken()
	if err != nil {
		e.t.Fatalf("new token: %v", err)
	}
	if err := e.store.SetNodeCredential(context.Background(), node.ID, hash); err != nil {
		e.t.Fatalf("set node credential: %v", err)
	}
	if userID != "" {
		if err := e.store.AddNodeMember(context.Background(), store.NodeMember{
			NodeID: node.ID,
			UserID: userID,
			Role:   store.NodeRoleOwner,
		}); err != nil {
			e.t.Fatalf("add node owner: %v", err)
		}
	}
	return node, raw
}

// decodeCtlEnvelope 解析统一信封，调用方再按用例解析可选的 data/error。
func decodeCtlEnvelope(t *testing.T, raw []byte) ctlapi.Envelope {
	t.Helper()

	var env ctlapi.Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("decode envelope: %v body = %s", err, raw)
	}
	return env
}

func TestCtlProjectsSkipsAliasRows(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	node, raw := env.claimNodeForUser("n1", "u1")
	now := time.Now()
	if err := env.store.UpsertProjectIndex(context.Background(), []store.ProjectIndex{
		{ProjectKey: "new", NodeID: node.ID, ProjectID: "new", Canonical: "/w/repo", CardKey: "new", LastSeen: now},
		{ProjectKey: "old", NodeID: node.ID, ProjectID: "old", Canonical: "/w/repo", CardKey: "new", LastSeen: now},
	}); err != nil {
		t.Fatal(err)
	}

	resp := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/projects", "")
	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", resp.Code, resp.Body.String())
	}
	envelope := decodeCtlEnvelope(t, resp.Body.Bytes())
	if !envelope.OK {
		t.Fatalf("envelope = %+v", envelope)
	}
	var projects []ctlapi.Project
	if err := json.Unmarshal(envelope.Data, &projects); err != nil {
		t.Fatalf("decode projects: %v", err)
	}
	if len(projects) != 1 || projects[0].Key != "new" {
		t.Fatalf("projects = %#v, want only the representative row", projects)
	}
}

func TestSetPrimaryNodeRejectsAliasKey(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, agent, conn := env.addNode("node-a")
	replyProjectListAndSessions(t, agent, conn, `[{"id":"new","canonical":"/w/repo"}]`, `[]`)
	if httpRec := env.do(http.MethodGet, "/api/projects", ""); httpRec.Code != http.StatusOK {
		t.Fatalf("prime projects: %d %s", httpRec.Code, httpRec.Body.String())
	}
	now := time.Now()
	if err := env.store.UpsertProjectIndex(context.Background(), []store.ProjectIndex{
		{ProjectKey: "new", NodeID: rec.ID, ProjectID: "new", Canonical: "/w/repo", CardKey: "new", LastSeen: now},
		{ProjectKey: "old", NodeID: rec.ID, ProjectID: "old", Canonical: "/w/repo", CardKey: "new", LastSeen: now},
	}); err != nil {
		t.Fatal(err)
	}

	alias := env.do(http.MethodPut, "/api/projects/old/primary-node", `{"node_id":"`+rec.ID+`"}`)
	requireErrorCode(t, alias, http.StatusNotFound, "not_found")

	real := env.do(http.MethodPut, "/api/projects/new/primary-node", `{"node_id":"`+rec.ID+`"}`)
	requireStatus(t, real, http.StatusNoContent)
}

func TestCtlMetaRequiresNodeCredential(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	resp := env.serveWith("127.0.0.1:1", "", "GET", "/api/ctl/v1/meta", "")
	if resp.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", resp.Code)
	}
	if env := decodeCtlEnvelope(t, resp.Body.Bytes()); env.Schema != ctlapi.APIVersion || env.OK {
		t.Fatalf("envelope = %+v", env)
	}
}

func TestCtlMetaReturnsNodeAndFeatures(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	env.api.authCfg.ServerVersion = "9.9.9-test"
	node, raw := env.claimNodeForUser("n1", "u1")

	resp := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/meta", "")
	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", resp.Code, resp.Body.String())
	}
	envelope := decodeCtlEnvelope(t, resp.Body.Bytes())
	if envelope.Schema != ctlapi.APIVersion || !envelope.OK {
		t.Fatalf("envelope = %+v", envelope)
	}
	var meta ctlapi.Meta
	if err := json.Unmarshal(envelope.Data, &meta); err != nil {
		t.Fatalf("decode meta: %v", err)
	}
	if meta.APIVersion != ctlapi.APIVersion || meta.NodeID != node.ID || meta.Owner != "u1" {
		t.Fatalf("meta = %+v", meta)
	}
	if meta.ServerVersion != "9.9.9-test" {
		t.Fatalf("server_version = %q", meta.ServerVersion)
	}
	if !slices.Contains(meta.Features, ctlapi.FeatureSchedules) {
		t.Fatalf("features = %v", meta.Features)
	}
}

func TestCtlMetaRejectsUnclaimedNode(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	_, raw := env.claimNodeForUser("n1", "")
	resp := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/meta", "")
	if resp.Code != http.StatusUnauthorized || !strings.Contains(resp.Body.String(), ctlapi.CodeNodeUnclaimed) {
		t.Fatalf("status = %d body = %s", resp.Code, resp.Body.String())
	}
	envelope := decodeCtlEnvelope(t, resp.Body.Bytes())
	if envelope.Schema != ctlapi.APIVersion || envelope.OK ||
		envelope.Error == nil || envelope.Error.Code != ctlapi.CodeNodeUnclaimed {
		t.Fatalf("envelope = %+v", envelope)
	}
}

func TestCtlSchedulesAreScopedToOwnerOnThatNode(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	node, raw := env.claimNodeForUser("n1", "u1")
	if err := env.store.UpsertProjectIndex(context.Background(), []store.ProjectIndex{{
		ProjectKey: "p1", NodeID: node.ID, ProjectID: "p1", Canonical: "/w/p1", LastSeen: time.Now(),
	}}); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	_, _ = env.store.CreateSchedule(context.Background(), store.Schedule{
		ID: "sch_mine", UserID: "u1", ProjectKey: "p1", Name: "mine", Instruction: "x",
		Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai",
	})
	_, _ = env.store.CreateSchedule(context.Background(), store.Schedule{
		ID: "sch_other", UserID: "u2", ProjectKey: "p1", Name: "other", Instruction: "x",
		Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai",
	})
	_, _ = env.store.CreateSchedule(context.Background(), store.Schedule{
		ID: "sch_other_node", UserID: "u1", ProjectKey: "p2", Name: "elsewhere", Instruction: "x",
		Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai",
	})
	resp := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/schedules", "")
	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d", resp.Code)
	}
	body := resp.Body.String()
	if !strings.Contains(body, "sch_mine") || strings.Contains(body, "sch_other") || strings.Contains(body, "sch_other_node") {
		t.Fatalf("list leaked a schedule: %s", body)
	}

	for _, id := range []string{"sch_other", "sch_other_node"} {
		if got := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/schedules/"+id, ""); got.Code != http.StatusNotFound {
			t.Fatalf("foreign get %s status = %d", id, got.Code)
		}
	}

	if got := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/node", ""); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), node.ID) {
		t.Fatalf("node status = %d body = %s", got.Code, got.Body.String())
	}
}

func TestCtlCreateRequiresProjectOnOwnNode(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	_, raw := env.claimNodeForUser("n1", "u1")
	body := `{"project_key":"p_unknown","name":"x","instruction":"y","cadence":"interval","interval_minutes":120}`

	if resp := env.serveWith("127.0.0.1:1", raw, "POST", "/api/ctl/v1/schedules", body); resp.Code != http.StatusNotFound {
		t.Fatalf("status = %d body = %s", resp.Code, resp.Body.String())
	}
}

func TestCtlCreateRunAndDeleteSchedule(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	node, raw := env.claimNodeForUser("n1", "u1")
	if err := env.store.UpsertProjectIndex(context.Background(), []store.ProjectIndex{{
		ProjectKey: "p1", NodeID: node.ID, ProjectID: "p1", Canonical: "/w/p1", LastSeen: time.Now(),
	}}); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	env.api.schedules = fakeScheduleRunner{run: store.ScheduleRun{Status: store.ScheduleRunSent, NodeID: node.ID, SessionID: "s1"}}

	resp := env.serveWith("127.0.0.1:1", raw, "POST", "/api/ctl/v1/schedules", `{"project_key":"p1","name":"巡检","instruction":"检查","cadence":"interval","interval_minutes":120}`)
	if resp.Code != http.StatusOK {
		t.Fatalf("create status = %d body = %s", resp.Code, resp.Body.String())
	}
	var created struct {
		Data ctlapi.Schedule `json:"data"`
	}
	_ = json.Unmarshal(resp.Body.Bytes(), &created)
	if created.Data.Cadence != "interval" || created.Data.IntervalMinutes != 120 {
		t.Fatalf("created = %+v", created.Data)
	}

	if got := env.serveWith("127.0.0.1:1", raw, "PATCH", "/api/ctl/v1/schedules/"+created.Data.ID, `{"name":"改名"}`); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "改名") {
		t.Fatalf("update status = %d body = %s", got.Code, got.Body.String())
	}
	if got := env.serveWith("127.0.0.1:1", raw, "POST", "/api/ctl/v1/schedules/"+created.Data.ID+"/run", ""); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "sent") {
		t.Fatalf("run status = %d body = %s", got.Code, got.Body.String())
	}
	if got := env.serveWith("127.0.0.1:1", raw, "DELETE", "/api/ctl/v1/schedules/"+created.Data.ID, ""); got.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d", got.Code)
	}
}

func TestCtlMetaRejectsInvalidCredential(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	resp := env.serveWith("127.0.0.1:1", "definitely-not-a-node-token", "GET", "/api/ctl/v1/meta", "")
	if resp.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d body = %s", resp.Code, resp.Body.String())
	}
	envelope := decodeCtlEnvelope(t, resp.Body.Bytes())
	if envelope.Schema != ctlapi.APIVersion || envelope.OK ||
		envelope.Error == nil || envelope.Error.Code != ctlapi.CodeUnauthenticated {
		t.Fatalf("envelope = %+v", envelope)
	}
}
