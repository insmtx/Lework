package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/protocol"
	"github.com/insmtx/lework/backend/internal/controlplane/authn"
	"github.com/insmtx/lework/backend/internal/controlplane/node"
	"github.com/insmtx/lework/backend/internal/controlplane/schedule"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
	"github.com/insmtx/lework/backend/pkg/ctlapi"
)

// claimNodeForUser 写入一条可认证的节点：凭证 + 可选的 owner 成员行。
//
// userID 为空时只写凭证，用来构造「凭证有效但节点未认领」的场景，这是
// 401 与 node_unclaimed 的区别所在。
func (e *testEnv) claimNodeForUser(name, userID string) (store.Node, string) {
	e.t.Helper()

	node, _, _, raw := e.claimNodeForUserWithAgent(name, userID)
	return node, raw
}

// claimNodeForUserWithAgent 与 claimNodeForUser 相同，但把假 agent 与连接交给
// 调用方，供需要模拟 agent 应答的用例使用。
func (e *testEnv) claimNodeForUserWithAgent(name, userID string) (store.Node, *fakeAgent, *node.Connection, string) {
	e.t.Helper()

	node, agent, conn := e.addNode(name)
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
	return node, agent, conn, raw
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

func TestCtlProjectsMarksArchivedAndSortsLast(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	node, raw := env.claimNodeForUser("n1", "u1")
	ctx := context.Background()
	now := time.Now()
	if err := env.store.UpsertProjectIndex(ctx, []store.ProjectIndex{
		{ProjectKey: "p1", NodeID: node.ID, ProjectID: "p1", Canonical: "/w/p1", CardKey: "p1", LastSeen: now},
		{ProjectKey: "p2", NodeID: node.ID, ProjectID: "p2", Canonical: "/w/p2", CardKey: "p2", LastSeen: now.Add(-time.Hour)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := env.store.SetProjectArchivedFor(ctx, "u1", "p1", true); err != nil {
		t.Fatal(err)
	}

	resp := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/projects", "")
	requireStatus(t, resp, http.StatusOK)
	var projects []ctlapi.Project
	if err := json.Unmarshal(decodeCtlEnvelope(t, resp.Body.Bytes()).Data, &projects); err != nil {
		t.Fatalf("decode projects: %v", err)
	}
	if len(projects) != 2 || projects[0].Key != "p2" || projects[0].Archived {
		t.Fatalf("projects = %+v, want active p2 first", projects)
	}
	if projects[1].Key != "p1" || !projects[1].Archived {
		t.Fatalf("projects = %+v, want archived p1 last", projects)
	}
}

func TestCtlProjectArchivedSetsOwnerPreference(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	node, raw := env.claimNodeForUser("n1", "u1")
	other, _ := env.claimNodeForUser("n2", "u1")
	ctx := context.Background()
	now := time.Now()
	if err := env.store.UpsertProjectIndex(ctx, []store.ProjectIndex{
		{ProjectKey: "p1", NodeID: node.ID, ProjectID: "p1", Canonical: "/w/p1", CardKey: "p1", LastSeen: now},
		{ProjectKey: "p2", NodeID: other.ID, ProjectID: "p2", Canonical: "/w/p2", CardKey: "p2", LastSeen: now},
	}); err != nil {
		t.Fatal(err)
	}

	for _, archived := range []bool{true, false} {
		body := fmt.Sprintf(`{"archived":%t}`, archived)
		resp := env.serveWith("127.0.0.1:1", raw, "PUT", "/api/ctl/v1/projects/p1/archived", body)
		requireStatus(t, resp, http.StatusNoContent)
		prefs, err := env.store.ListProjectPreferencesFor(ctx, "u1")
		if err != nil {
			t.Fatal(err)
		}
		if len(prefs) != 1 || prefs[0].ProjectKey != "p1" || prefs[0].Archived != archived {
			t.Fatalf("archived=%t prefs=%+v", archived, prefs)
		}
	}

	missing := env.serveWith("127.0.0.1:1", raw, "PUT", "/api/ctl/v1/projects/p_missing/archived", `{"archived":true}`)
	requireStatus(t, missing, http.StatusNotFound)
	foreign := env.serveWith("127.0.0.1:1", raw, "PUT", "/api/ctl/v1/projects/p2/archived", `{"archived":true}`)
	requireStatus(t, foreign, http.StatusNotFound)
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
	if !slices.Contains(meta.Features, ctlapi.FeatureTasks) {
		t.Fatalf("features = %v, want %s", meta.Features, ctlapi.FeatureTasks)
	}
	if !slices.Contains(meta.Features, ctlapi.FeatureProjectArchive) {
		t.Fatalf("features = %v, want %s", meta.Features, ctlapi.FeatureProjectArchive)
	}
	if !slices.Contains(meta.Features, ctlapi.FeatureNodes) {
		t.Fatalf("features = %v, want %s", meta.Features, ctlapi.FeatureNodes)
	}
}

func TestCtlNodesListsOwnerNodesOnly(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	first, raw := env.claimNodeForUser("n1", "u1")
	second, _ := env.claimNodeForUser("n2", "u1")
	foreign, foreignRaw := env.claimNodeForUser("foreign", "u2")

	resp := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/nodes", "")
	requireStatus(t, resp, http.StatusOK)
	body := resp.Body.String()
	if strings.Contains(body, foreign.ID) || strings.Contains(body, foreignRaw) || strings.Contains(body, raw) {
		t.Fatalf("nodes leaked foreign node or credentials: %s", body)
	}
	var nodes []ctlapi.Node
	if err := json.Unmarshal(decodeCtlEnvelope(t, resp.Body.Bytes()).Data, &nodes); err != nil {
		t.Fatalf("decode nodes: %v", err)
	}
	if len(nodes) != 2 || nodes[0].ID != first.ID || nodes[1].ID != second.ID {
		t.Fatalf("nodes = %+v, want only owner's two nodes", nodes)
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

// seedCtlSchedule 写入一条可被 ctl 看到的计划：节点上有项目索引，计划属于 owner。
func seedCtlSchedule(t *testing.T, env *testEnv, nodeID string) store.Schedule {
	t.Helper()

	if err := env.store.UpsertProjectIndex(context.Background(), []store.ProjectIndex{{
		ProjectKey: "p1", NodeID: nodeID, ProjectID: "p1",
		Canonical: "/w/p1", CardKey: "p1", LastSeen: time.Now(),
	}}); err != nil {
		t.Fatalf("seed project index: %v", err)
	}
	sch, err := env.store.CreateSchedule(context.Background(), store.Schedule{
		ID: "sch_1", UserID: "u1", ProjectKey: "p1", Name: "日报",
		Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai", Hour: 21, Enabled: true,
	})
	if err != nil {
		t.Fatalf("seed schedule: %v", err)
	}
	return sch
}

// replyNextAgentRequest 对下一条 agent 请求回固定结果。
func replyNextAgentRequest(agent *fakeAgent, conn *node.Connection, result string) {
	go func() {
		select {
		case frame := <-agent.frames:
			conn.Deliver(protocol.Frame{Type: protocol.FrameResponse, ID: frame.ID, Result: json.RawMessage(result)})
		case <-time.After(5 * time.Second):
		}
	}()
}

func TestCtlScheduleRunsReturnsNewestFirst(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	rec, raw := env.claimNodeForUser("n1", "u1")
	seedCtlSchedule(t, env, rec.ID)

	base := time.Date(2026, 12, 5, 21, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		if _, err := env.store.UpsertScheduleRun(context.Background(), store.ScheduleRun{
			ScheduleID: "sch_1", OccurrenceKey: fmt.Sprintf("k%d", i), Trigger: "scheduled",
			UserID: "u1", ProjectKey: "p1", NodeID: rec.ID, Status: store.ScheduleRunSent,
			ScheduledAt: base.Add(time.Duration(i) * time.Hour),
		}); err != nil {
			t.Fatalf("seed run %d: %v", i, err)
		}
	}

	resp := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/schedules/sch_1/runs?limit=2", "")
	requireStatus(t, resp, http.StatusOK)
	envelope := decodeCtlEnvelope(t, resp.Body.Bytes())
	var runs []ctlapi.Run
	if err := json.Unmarshal(envelope.Data, &runs); err != nil {
		t.Fatalf("decode runs: %v", err)
	}
	if len(runs) != 2 {
		t.Fatalf("runs = %d, want 2", len(runs))
	}
	if !runs[0].At.After(runs[1].At) {
		t.Fatalf("runs not newest first: %+v", runs)
	}
	if runs[0].Trigger != "scheduled" || runs[0].Status != store.ScheduleRunSent || runs[0].ID == 0 {
		t.Fatalf("run = %+v", runs[0])
	}

	bad := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/schedules/sch_1/runs?limit=999", "")
	requireStatus(t, bad, http.StatusBadRequest)
	if env := decodeCtlEnvelope(t, bad.Body.Bytes()); env.Error == nil || env.Error.Code != ctlapi.CodeInvalidArgument {
		t.Fatalf("envelope = %+v", env)
	}
}

func TestCtlScheduleOutputReturnsLastReply(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	rec, agent, conn, raw := env.claimNodeForUserWithAgent("n1", "u1")
	seedCtlSchedule(t, env, rec.ID)

	run, err := env.store.UpsertScheduleRun(context.Background(), store.ScheduleRun{
		ScheduleID: "sch_1", OccurrenceKey: "k1", Trigger: "scheduled",
		UserID: "u1", ProjectKey: "p1", NodeID: rec.ID, SessionID: "s1",
		Status: store.ScheduleRunSent, ScheduledAt: time.Now(),
	})
	if err != nil {
		t.Fatalf("seed run: %v", err)
	}
	replyNextAgentRequest(agent, conn, `{"messages":[
		{"role":"user","text":"生成日报"},
		{"role":"assistant","parts":[{"type":"text","text":"# 日报\n"},{"type":"text","text":"- 完成 A"}]}
	]}`)

	resp := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/schedules/sch_1/output", "")
	requireStatus(t, resp, http.StatusOK)
	envelope := decodeCtlEnvelope(t, resp.Body.Bytes())
	var out ctlapi.ScheduleOutput
	if err := json.Unmarshal(envelope.Data, &out); err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if out.RunID != run.ID || out.SessionID != "s1" || out.Status != store.ScheduleRunSent {
		t.Fatalf("output = %+v", out)
	}
	if out.Reply != "# 日报\n- 完成 A" {
		t.Fatalf("reply = %q, want newlines preserved", out.Reply)
	}
}

func TestCtlScheduleOutputRejectsRunFromAnotherNode(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	rec, raw := env.claimNodeForUser("n1", "u1")
	seedCtlSchedule(t, env, rec.ID)

	if _, err := env.store.UpsertScheduleRun(context.Background(), store.ScheduleRun{
		ScheduleID: "sch_1", OccurrenceKey: "k1", Trigger: "scheduled",
		UserID: "u1", ProjectKey: "p1", NodeID: "other-node", SessionID: "s1",
		Status: store.ScheduleRunSent, ScheduledAt: time.Now(),
	}); err != nil {
		t.Fatalf("seed run: %v", err)
	}

	resp := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/schedules/sch_1/output", "")
	requireStatus(t, resp, http.StatusForbidden)
}

func TestCtlTasksFiltersAndSorts(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	rec, agent, conn, raw := env.claimNodeForUserWithAgent("n1", "u1")
	now := time.Now()
	if err := env.store.UpsertProjectIndex(context.Background(), []store.ProjectIndex{
		{ProjectKey: "p1", NodeID: rec.ID, ProjectID: "p1", Canonical: "/w/p1", CardKey: "p1", LastSeen: now},
		{ProjectKey: "p2", NodeID: rec.ID, ProjectID: "p2", Canonical: "/w/p2", CardKey: "p2", LastSeen: now},
	}); err != nil {
		t.Fatalf("seed project index: %v", err)
	}
	const sessions = `[
		{"id":"old","title":"昨天的","projectID":"p1","outcome":"succeeded",
		 "directory":"/w/p1","updatedAt":"2026-12-06T10:00:17.959Z"},
		{"id":"new-a","title":"今天 A","projectID":"p1","outcome":"failed",
		 "directory":"/w/p1","createdAt":"2026-12-07T11:16:08.967Z","updatedAt":"2026-12-07T11:54:11.284Z"},
		{"id":"new-b","title":"今天 B","projectID":"p2","outcome":"succeeded",
		 "directory":"/w/p2","createdAt":"2026-12-07T10:40:00Z","updatedAt":"2026-12-07T10:41:40Z"},
		{"id":"child","title":"子代理","projectID":"p1","parentID":"new-a",
		 "directory":"/w/p1","updatedAt":"2026-12-07T11:55:00Z"},
		{"id":"notime","title":"没有时间","projectID":"p1","directory":"/w/p1"}
	]`

	replyNextAgentRequest(agent, conn, sessions)
	resp := env.serveWith("127.0.0.1:1", raw, "GET",
		"/api/ctl/v1/tasks?since=2026-12-07T00:00:00%2B08:00&until=2026-12-08T00:00:00%2B08:00", "")
	requireStatus(t, resp, http.StatusOK)
	var tasks []ctlapi.Task
	if err := json.Unmarshal(decodeCtlEnvelope(t, resp.Body.Bytes()).Data, &tasks); err != nil {
		t.Fatalf("decode tasks: %v", err)
	}
	if len(tasks) != 2 || tasks[0].ID != "new-a" || tasks[1].ID != "new-b" {
		t.Fatalf("tasks = %+v", tasks)
	}
	if tasks[0].ProjectKey != "p1" || tasks[0].Outcome != "failed" || tasks[0].CreatedAt.IsZero() {
		t.Fatalf("task = %+v", tasks[0])
	}

	replyNextAgentRequest(agent, conn, sessions)
	filtered := env.serveWith("127.0.0.1:1", raw, "GET",
		"/api/ctl/v1/tasks?since=2026-12-07T00:00:00%2B08:00&until=2026-12-08T00:00:00%2B08:00&project=p1", "")
	requireStatus(t, filtered, http.StatusOK)
	var only []ctlapi.Task
	if err := json.Unmarshal(decodeCtlEnvelope(t, filtered.Body.Bytes()).Data, &only); err != nil {
		t.Fatalf("decode filtered: %v", err)
	}
	if len(only) != 1 || only[0].ID != "new-a" {
		t.Fatalf("filtered = %+v", only)
	}
}

// TestCtlTasksHidesArchivedProjectUnlessExplicit 固化日常任务默认过滤归档项目，
// 但显式 --project 仍可查看历史任务作为参考。
func TestCtlTasksHidesArchivedProjectUnlessExplicit(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	rec, agent, conn, raw := env.claimNodeForUserWithAgent("n1", "u1")
	now := time.Now()
	if err := env.store.UpsertProjectIndex(context.Background(), []store.ProjectIndex{
		{ProjectKey: "p1", NodeID: rec.ID, ProjectID: "p1", Canonical: "/w/p1", CardKey: "p1", LastSeen: now},
		{ProjectKey: "p2", NodeID: rec.ID, ProjectID: "p2", Canonical: "/w/p2", CardKey: "p2", LastSeen: now},
	}); err != nil {
		t.Fatal(err)
	}
	if err := env.store.SetProjectArchivedFor(context.Background(), "u1", "p1", true); err != nil {
		t.Fatal(err)
	}
	const sessions = `[
		{"id":"task-p1","title":"归档项目","projectID":"p1","directory":"/w/p1","updatedAt":"2026-12-07T11:00:00Z"},
		{"id":"task-p2","title":"活跃项目","projectID":"p2","directory":"/w/p2","updatedAt":"2026-12-07T10:00:00Z"}
	]`
	window := "since=2026-12-07T00:00:00%2B08:00&until=2026-12-08T00:00:00%2B08:00"

	replyNextAgentRequest(agent, conn, sessions)
	resp := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/tasks?"+window, "")
	requireStatus(t, resp, http.StatusOK)
	var tasks []ctlapi.Task
	if err := json.Unmarshal(decodeCtlEnvelope(t, resp.Body.Bytes()).Data, &tasks); err != nil {
		t.Fatalf("decode tasks: %v", err)
	}
	if len(tasks) != 1 || tasks[0].ID != "task-p2" {
		t.Fatalf("tasks = %+v, want only active project task", tasks)
	}

	replyNextAgentRequest(agent, conn, sessions)
	explicit := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/tasks?"+window+"&project=p1", "")
	requireStatus(t, explicit, http.StatusOK)
	tasks = nil
	if err := json.Unmarshal(decodeCtlEnvelope(t, explicit.Body.Bytes()).Data, &tasks); err != nil {
		t.Fatalf("decode explicit tasks: %v", err)
	}
	if len(tasks) != 1 || tasks[0].ID != "task-p1" {
		t.Fatalf("tasks = %+v, want archived project task on explicit query", tasks)
	}
}

func TestCtlArchivedProjectRejectsNewAndManualRun(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	node, raw := env.claimNodeForUser("n1", "u1")
	ctx := context.Background()
	if err := env.store.UpsertProjectIndex(ctx, []store.ProjectIndex{{
		ProjectKey: "p1", NodeID: node.ID, ProjectID: "p1", Canonical: "/w/p1", CardKey: "p1", LastSeen: time.Now(),
	}}); err != nil {
		t.Fatal(err)
	}
	if err := env.store.SetProjectArchivedFor(ctx, "u1", "p1", true); err != nil {
		t.Fatal(err)
	}

	create := env.serveWith("127.0.0.1:1", raw, "POST", "/api/ctl/v1/schedules",
		`{"project_key":"p1","name":"巡检","instruction":"检查","cadence":"interval","interval_minutes":120}`)
	requireStatus(t, create, http.StatusConflict)
	if envelope := decodeCtlEnvelope(t, create.Body.Bytes()); envelope.Error == nil || envelope.Error.Code != ctlapi.CodeProjectArchived {
		t.Fatalf("envelope = %+v", envelope)
	}

	sch, err := env.store.CreateSchedule(ctx, store.Schedule{
		ID: "sch_1", UserID: "u1", ProjectKey: "p1", Name: "日报", Instruction: "检查",
		Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai", Hour: 21, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	env.api.schedules = fakeScheduleRunner{err: schedule.ErrProjectArchived}
	run := env.serveWith("127.0.0.1:1", raw, "POST", "/api/ctl/v1/schedules/"+sch.ID+"/run", "")
	requireStatus(t, run, http.StatusConflict)
	if envelope := decodeCtlEnvelope(t, run.Body.Bytes()); envelope.Error == nil || envelope.Error.Code != ctlapi.CodeProjectArchived {
		t.Fatalf("envelope = %+v", envelope)
	}
}

func TestCtlTasksAllNodesAggregatesOwnerNodes(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	n1, agent1, conn1, raw := env.claimNodeForUserWithAgent("n1", "u1")
	n2, agent2, conn2, _ := env.claimNodeForUserWithAgent("n2", "u1")
	now := time.Now()
	foreign, err := env.store.UpsertLegacyNode(context.Background(), store.Node{Name: "foreign", LastSeen: now})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.store.AddNodeMember(context.Background(), store.NodeMember{
		NodeID: foreign.ID, UserID: "u2", Role: store.NodeRoleOwner,
	}); err != nil {
		t.Fatal(err)
	}
	if err := env.store.UpsertProjectIndex(context.Background(), []store.ProjectIndex{
		{ProjectKey: "p1", NodeID: n1.ID, ProjectID: "p1", Canonical: "/w/p1", CardKey: "p1", LastSeen: now},
		{ProjectKey: "p2", NodeID: n2.ID, ProjectID: "p2", Canonical: "/w/p2", CardKey: "p2", LastSeen: now},
	}); err != nil {
		t.Fatal(err)
	}
	replyNextAgentRequest(agent1, conn1, `[
		{"id":"task-a","title":"节点一","projectID":"p1","directory":"/w/p1","updatedAt":"2026-12-07T10:00:00Z"},
		{"id":"task-old","title":"昨天","projectID":"p1","directory":"/w/p1","updatedAt":"2026-12-06T10:00:00Z"}
	]`)
	replyNextAgentRequest(agent2, conn2, `[
		{"id":"task-b","title":"节点二","projectID":"p2","directory":"/w/p2","updatedAt":"2026-12-07T11:00:00Z"}
	]`)
	window := "since=2026-12-07T00:00:00%2B08:00&until=2026-12-08T00:00:00%2B08:00"

	resp := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/tasks?"+window+"&all_nodes=true", "")
	requireStatus(t, resp, http.StatusOK)
	var tasks []ctlapi.Task
	if err := json.Unmarshal(decodeCtlEnvelope(t, resp.Body.Bytes()).Data, &tasks); err != nil {
		t.Fatalf("decode tasks: %v", err)
	}
	if len(tasks) != 2 || tasks[0].ID != "task-b" || tasks[0].NodeID != n2.ID ||
		tasks[1].ID != "task-a" || tasks[1].NodeID != n1.ID {
		t.Fatalf("tasks = %+v, want both owner nodes newest first", tasks)
	}

	replyNextAgentRequest(agent1, conn1, `[
		{"id":"task-a","title":"节点一","projectID":"p1","directory":"/w/p1","updatedAt":"2026-12-07T10:00:00Z"}
	]`)
	replyNextAgentRequest(agent2, conn2, `[
		{"id":"task-b","title":"节点二","projectID":"p2","directory":"/w/p2","updatedAt":"2026-12-07T11:00:00Z"}
	]`)
	filtered := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/tasks?"+window+"&all_nodes=true&project=p2", "")
	requireStatus(t, filtered, http.StatusOK)
	tasks = nil
	if err := json.Unmarshal(decodeCtlEnvelope(t, filtered.Body.Bytes()).Data, &tasks); err != nil {
		t.Fatalf("decode filtered: %v", err)
	}
	if len(tasks) != 1 || tasks[0].ID != "task-b" || tasks[0].NodeID != n2.ID {
		t.Fatalf("filtered = %+v, want only p2 task", tasks)
	}

	bad := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/tasks?all_nodes=maybe", "")
	requireStatus(t, bad, http.StatusBadRequest)
}

func TestCtlTasksRejectsBadWindowAndProject(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	_, raw := env.claimNodeForUser("n1", "u1")

	bad := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/tasks?since=yesterday", "")
	requireStatus(t, bad, http.StatusBadRequest)

	missing := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/tasks?project=nope", "")
	requireStatus(t, missing, http.StatusNotFound)
}
