package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/protocol"
	"github.com/insmtx/lework/backend/internal/controlplane/authz"
	"github.com/insmtx/lework/backend/internal/controlplane/node"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

func TestListProjectsMergesSameIDAcrossNodes(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	_, agent1, conn1 := env.addNode("node-a")
	_, agent2, conn2 := env.addNode("node-b")

	first := replyProjectListAndSessions(t, agent1, conn1, `[{"id":"abc","canonical":"/w/repo","vcs":"git"}]`, `[]`)
	second := replyProjectListAndSessions(t, agent2, conn2, `[{"id":"abc","canonical":"/w/repo","vcs":"git"}]`, `[]`)

	rec := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, rec, http.StatusOK)

	if frame := waitFrame(t, first); frame.Method != "project.list" {
		t.Fatalf("method = %q, want project.list", frame.Method)
	}
	if frame := waitFrame(t, second); frame.Method != "project.list" {
		t.Fatalf("method = %q, want project.list", frame.Method)
	}

	body := decodeBody[projectListResponse](t, rec)
	if len(body.Projects) != 1 {
		t.Fatalf("projects = %#v, want one merged project", body.Projects)
	}
	project := body.Projects[0]
	if project.Key != "abc" || project.Canonical != "/w/repo" {
		t.Fatalf("project = %#v", project)
	}
	if len(project.Nodes) != 2 {
		t.Fatalf("nodes = %#v, want two entries", project.Nodes)
	}
	for _, node := range project.Nodes {
		if !node.Online {
			t.Fatalf("node = %#v, want online", node)
		}
	}
}

// TestListProjectsAppliesProjectMergePreference 固化手动合并：两个节点上的
// 不同 projectID 按偏好归到同一张项目卡，并把源索引行的 card_key 指向目标卡。
func TestListProjectsAppliesProjectMergePreference(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	win, winAgent, winConn := env.addNode("node-win")
	_, linuxAgent, linuxConn := env.addNode("node-linux")
	if err := env.store.SetPreference(context.Background(), "project.merge.src-win", "dst-linux"); err != nil {
		t.Fatalf("set merge preference: %v", err)
	}

	replyProjectListAndSessions(t, winAgent, winConn,
		`[{"id":"src-win","canonical":"C:\\Work\\repo"}]`,
		`[{"id":"s1","projectID":"src-win","directory":"C:\\Work\\repo","title":"Win","updatedAt":"2026-12-05T08:00:00Z"}]`)
	replyProjectListAndSessions(t, linuxAgent, linuxConn,
		`[{"id":"dst-linux","canonical":"/w/repo","vcs":"git"}]`,
		`[{"id":"s2","projectID":"dst-linux","directory":"/w/repo","title":"Linux","updatedAt":"2026-12-05T09:00:00Z"}]`)

	rec := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, rec, http.StatusOK)
	body := decodeBody[projectListResponse](t, rec)
	if len(body.Projects) != 1 {
		t.Fatalf("projects = %#v, want one merged card", body.Projects)
	}
	project := body.Projects[0]
	if project.Key != "dst-linux" || len(project.Nodes) != 2 {
		t.Fatalf("project = %#v, want dst-linux with both nodes", project)
	}
	if project.Activity == nil || project.Activity.SessionCount != 2 || project.Activity.RecentTitle != "Linux" {
		t.Fatalf("activity = %#v, want sessions from both nodes", project.Activity)
	}

	rows, err := env.store.ListProjectIndexByNode(context.Background(), win.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ProjectKey != "src-win" || rows[0].CardKey != "dst-linux" {
		t.Fatalf("source index rows = %#v, want card_key dst-linux", rows)
	}
}

func TestResolveProjectMerge(t *testing.T) {
	merges := map[string]string{"a": "b", "b": "c", "x": "y", "y": "x"}
	if got := resolveProjectMerge(merges, "a"); got != "c" {
		t.Fatalf("chain = %q, want c", got)
	}
	if got := resolveProjectMerge(merges, "x"); got != "x" {
		t.Fatalf("cycle = %q, want x", got)
	}
	if got := resolveProjectMerge(merges, "none"); got != "none" {
		t.Fatalf("unmapped = %q, want none", got)
	}
}

// TestProjectArchiveSortsLastAndSurvivesUnknownRejection 固化归档列表语义：
// 已归档项沉底并带 archived 字段，取消归档后按原排序恢复；未知项目回 404。
func TestProjectArchiveSortsLastAndSurvivesUnknownRejection(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	rec, _, _ := env.addNode("node-a")
	now := time.Now()
	if err := env.store.UpsertProjectIndex(context.Background(), []store.ProjectIndex{
		{ProjectKey: "p1", NodeID: rec.ID, ProjectID: "p1", Canonical: "/w/p1", CardKey: "p1", LastSeen: now},
		{ProjectKey: "p2", NodeID: rec.ID, ProjectID: "p2", Canonical: "/w/p2", CardKey: "p2", LastSeen: now.Add(-time.Hour)},
	}); err != nil {
		t.Fatal(err)
	}
	env.markNodeOffline(rec.ID)

	unknown := env.do(http.MethodPut, "/api/projects/nope/archived", `{"archived":true}`)
	requireErrorCode(t, unknown, http.StatusNotFound, "not_found")

	archived := env.do(http.MethodPut, "/api/projects/p1/archived", `{"archived":true}`)
	requireStatus(t, archived, http.StatusNoContent)

	list := decodeBody[projectListResponse](t, env.do(http.MethodGet, "/api/projects", ""))
	if len(list.Projects) != 2 || list.Projects[0].Key != "p2" || list.Projects[0].Archived {
		t.Fatalf("projects = %#v, want active p2 first", list.Projects)
	}
	if list.Projects[1].Key != "p1" || !list.Projects[1].Archived {
		t.Fatalf("projects = %#v, want archived p1 last", list.Projects)
	}

	unarchived := env.do(http.MethodPut, "/api/projects/p1/archived", `{"archived":false}`)
	requireStatus(t, unarchived, http.StatusNoContent)
	list = decodeBody[projectListResponse](t, env.do(http.MethodGet, "/api/projects", ""))
	if len(list.Projects) != 2 || list.Projects[0].Key != "p1" || list.Projects[0].Archived {
		t.Fatalf("projects = %#v, want p1 restored to first", list.Projects)
	}
}

// TestProjectArchiveAppliesToMergedCard 固化合并项目按最终项目卡归档：
// 传来源 key 也会落到目标卡，列表只返回一张已归档卡。
func TestProjectArchiveAppliesToMergedCard(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	win, _, _ := env.addNode("node-win")
	linux, _, _ := env.addNode("node-linux")
	if err := env.store.SetPreference(context.Background(), "project.merge.src-win", "dst-linux"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := env.store.UpsertProjectIndex(context.Background(), []store.ProjectIndex{
		{ProjectKey: "src-win", NodeID: win.ID, ProjectID: "src-win", Canonical: "C:\\Work\\repo", CardKey: "dst-linux", LastSeen: now},
		{ProjectKey: "dst-linux", NodeID: linux.ID, ProjectID: "dst-linux", Canonical: "/w/repo", CardKey: "dst-linux", LastSeen: now},
	}); err != nil {
		t.Fatal(err)
	}
	env.markNodeOffline(win.ID)
	env.markNodeOffline(linux.ID)

	archived := env.do(http.MethodPut, "/api/projects/src-win/archived", `{"archived":true}`)
	requireStatus(t, archived, http.StatusNoContent)

	list := decodeBody[projectListResponse](t, env.do(http.MethodGet, "/api/projects", ""))
	if len(list.Projects) != 1 || list.Projects[0].Key != "dst-linux" || !list.Projects[0].Archived {
		t.Fatalf("projects = %#v, want merged card archived", list.Projects)
	}
}

// TestProjectArchiveViaAliasKeyArchivesCard 固化传项目别名 key 时归到代表卡，
// 列表按代表卡展示归档状态。
func TestProjectArchiveViaAliasKeyArchivesCard(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	rec, _, _ := env.addNode("node-a")
	now := time.Now()
	if err := env.store.UpsertProjectIndex(context.Background(), []store.ProjectIndex{
		{ProjectKey: "new", NodeID: rec.ID, ProjectID: "new", Canonical: "/w/repo", CardKey: "new", LastSeen: now},
		{ProjectKey: "old", NodeID: rec.ID, ProjectID: "old", Canonical: "/w/repo", CardKey: "new", LastSeen: now},
	}); err != nil {
		t.Fatal(err)
	}
	env.markNodeOffline(rec.ID)

	archived := env.do(http.MethodPut, "/api/projects/old/archived", `{"archived":true}`)
	requireStatus(t, archived, http.StatusNoContent)

	list := decodeBody[projectListResponse](t, env.do(http.MethodGet, "/api/projects", ""))
	if len(list.Projects) != 1 || list.Projects[0].Key != "new" || !list.Projects[0].Archived {
		t.Fatalf("projects = %#v, want representative card archived", list.Projects)
	}
}

func TestListProjectsSeparatesGlobalSentinel(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	_, agent, conn := env.addNode("node-a")

	replyProjectListAndSessions(t, agent, conn, `[
		{"id":"global","canonical":"/w/one"},
		{"id":"global","canonical":"/w/two"}
	]`, `[]`)

	rec := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, rec, http.StatusOK)

	body := decodeBody[projectListResponse](t, rec)
	if len(body.Projects) != 2 {
		t.Fatalf("projects = %#v, want two entries for two uncommitted repos", body.Projects)
	}
	keys := map[string]bool{}
	for _, project := range body.Projects {
		keys[project.Key] = true
	}
	if !keys["global:/w/one"] || !keys["global:/w/two"] {
		t.Fatalf("keys = %#v, want canonical-qualified global keys", keys)
	}
}

// TestListProjectsDedupesSameDirectoryOnNode 固化：OpenCode 为同一目录保留多个
// project id（仓库重建 / 根提交被改写）时，同一节点只显示一张项目卡，并保留
// 最近活跃的那个 id。
func TestListProjectsDedupesSameDirectoryOnNode(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	_, agent, conn := env.addNode("node-a")

	replyProjectListAndSessions(t, agent, conn, `[
		{"id":"new","canonical":"/w/repo","vcs":"git","time":{"active":200}},
		{"id":"old","canonical":"/w/repo","vcs":"git","time":{"active":100}}
	]`, `[]`)

	rec := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, rec, http.StatusOK)

	body := decodeBody[projectListResponse](t, rec)
	if len(body.Projects) != 1 {
		t.Fatalf("projects = %#v, want one card per directory", body.Projects)
	}
	if project := body.Projects[0]; project.Key != "new" || project.ID != "new" {
		t.Fatalf("project = %#v, want the most recently active id", project)
	}
}

// TestListProjectsDedupesSameDirectoryBySessionOwner 固化「重复 project 记录
// 时保留真正承载会话的那条」：另一条可能因为 worktree 子会话等原因拿到更新的
// time_active，按它去重会让项目卡匹配不到任何会话并从侧边栏消失。
func TestListProjectsDedupesSameDirectoryBySessionOwner(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	_, agent, conn := env.addNode("node-a")

	replyProjectListAndSessions(t, agent, conn, `[
		{"id":"empty","canonical":"/w/repo","vcs":"git","time":{"active":200}},
		{"id":"real","canonical":"/w/repo","vcs":"git","time":{"active":100}}
	]`, `[
		{"id":"s1","projectID":"real","directory":"/w/repo","title":"真实会话","updatedAt":"2026-12-05T08:00:00Z"}
	]`)

	rec := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, rec, http.StatusOK)

	body := decodeBody[projectListResponse](t, rec)
	if len(body.Projects) != 1 {
		t.Fatalf("projects = %#v, want one card per directory", body.Projects)
	}
	project := body.Projects[0]
	if project.Key != "real" {
		t.Fatalf("project = %#v, want the id that owns sessions", project)
	}
	if project.Activity == nil || project.Activity.SessionCount != 1 {
		t.Fatalf("activity = %#v, want the session counted under the real id", project.Activity)
	}
}

// TestListProjectsDedupesSameDirectoryInIndex 固化离线兜底同样按目录去重：
// 历史遗留的多行索引不能把重复项目卡复活。
func TestListProjectsDedupesSameDirectoryInIndex(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	rec, _, _ := env.addNode("node-a")

	now := time.Now()
	if err := env.store.UpsertProjectIndex(context.Background(), []store.ProjectIndex{
		{ProjectKey: "new", NodeID: rec.ID, ProjectID: "new", Canonical: "/w/repo", LastSeen: now},
		{ProjectKey: "old", NodeID: rec.ID, ProjectID: "old", Canonical: "/w/repo", LastSeen: now.Add(-time.Hour)},
	}); err != nil {
		t.Fatal(err)
	}
	env.markNodeOffline(rec.ID)

	httpRec := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, httpRec, http.StatusOK)

	body := decodeBody[projectListResponse](t, httpRec)
	if len(body.Projects) != 1 || body.Projects[0].Key != "new" {
		t.Fatalf("projects = %#v, want the most recently seen row", body.Projects)
	}
}

// TestListProjectsKeepsCanonicalPerNode 固化「同一 git 项目在不同机器上
// 检出路径不同」：客户端新建会话必须用目标节点自己的 canonical。
func TestListProjectsKeepsCanonicalPerNode(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	recA, agentA, connA := env.addNode("node-a")
	recB, agentB, connB := env.addNode("node-b")

	first := replyProjectListAndSessions(t, agentA, connA, `[{"id":"abc","canonical":"/home/me/repo","vcs":"git"}]`, `[]`)
	second := replyProjectListAndSessions(t, agentB, connB, `[{"id":"abc","canonical":"/srv/repo","vcs":"git"}]`, `[]`)

	rec := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, rec, http.StatusOK)
	waitFrame(t, first)
	waitFrame(t, second)

	body := decodeBody[projectListResponse](t, rec)
	if len(body.Projects) != 1 {
		t.Fatalf("projects = %#v, want one aggregated project", body.Projects)
	}
	canonicalByNode := map[string]string{}
	for _, node := range body.Projects[0].Nodes {
		canonicalByNode[node.NodeID] = node.Canonical
	}
	if canonicalByNode[recA.ID] != "/home/me/repo" {
		t.Fatalf("node-a canonical = %q, want /home/me/repo", canonicalByNode[recA.ID])
	}
	if canonicalByNode[recB.ID] != "/srv/repo" {
		t.Fatalf("node-b canonical = %q, want /srv/repo", canonicalByNode[recB.ID])
	}
}

// 索引兜底同样要保留每个节点自己的路径，否则离线时又退回跨节点单值。
func TestListProjectsIndexKeepsCanonicalPerNode(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	recA, _, _ := env.addNode("node-a")
	recB, _, _ := env.addNode("node-b")

	if err := env.store.UpsertProjectIndex(context.Background(), []store.ProjectIndex{
		{ProjectKey: "abc", NodeID: recA.ID, ProjectID: "abc", Canonical: "/home/me/repo", LastSeen: time.Now()},
		{ProjectKey: "abc", NodeID: recB.ID, ProjectID: "abc", Canonical: "/srv/repo", LastSeen: time.Now()},
	}); err != nil {
		t.Fatal(err)
	}
	env.markNodeOffline(recA.ID)
	env.markNodeOffline(recB.ID)

	rec := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, rec, http.StatusOK)

	body := decodeBody[projectListResponse](t, rec)
	if len(body.Projects) != 1 || len(body.Projects[0].Nodes) != 2 {
		t.Fatalf("projects = %#v, want one project on two offline nodes", body.Projects)
	}
	canonicalByNode := map[string]string{}
	for _, node := range body.Projects[0].Nodes {
		canonicalByNode[node.NodeID] = node.Canonical
	}
	if canonicalByNode[recA.ID] != "/home/me/repo" || canonicalByNode[recB.ID] != "/srv/repo" {
		t.Fatalf("canonical by node = %#v", canonicalByNode)
	}
}

func TestListProjectsKeepsOfflineFromIndex(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	rec, _, _ := env.addNode("node-a")

	if err := env.store.UpsertProjectIndex(context.Background(), []store.ProjectIndex{{
		ProjectKey: "abc",
		NodeID:     rec.ID,
		ProjectID:  "abc",
		Canonical:  "/w/repo",
		VCS:        "git",
		LastSeen:   time.Now(),
	}}); err != nil {
		t.Fatal(err)
	}
	env.markNodeOffline(rec.ID)

	httpRec := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, httpRec, http.StatusOK)

	body := decodeBody[projectListResponse](t, httpRec)
	if len(body.Projects) != 1 {
		t.Fatalf("projects = %#v, want the indexed project", body.Projects)
	}
	project := body.Projects[0]
	if project.Key != "abc" || project.Canonical != "/w/repo" {
		t.Fatalf("project = %#v", project)
	}
	if len(project.Nodes) != 1 || project.Nodes[0].Online {
		t.Fatalf("nodes = %#v, want one offline entry", project.Nodes)
	}
	if project.Nodes[0].Canonical != "/w/repo" {
		t.Fatalf("canonical = %q, want the indexed path", project.Nodes[0].Canonical)
	}
	if project.Activity != nil {
		t.Fatalf("activity = %#v, want none for an offline node", project.Activity)
	}
}

func TestListProjectsSurvivesOneNodeFailure(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	_, agent1, conn1 := env.addNode("node-a")
	_, agent2, conn2 := env.addNode("node-b")

	replyErr(t, agent1, conn1, "internal", "boom")
	replyProjectListAndSessions(t, agent2, conn2, `[{"id":"abc","canonical":"/w/repo"}]`, `[]`)

	rec := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, rec, http.StatusOK)

	body := decodeBody[projectListResponse](t, rec)
	if len(body.Projects) != 1 || body.Projects[0].Key != "abc" {
		t.Fatalf("projects = %#v, want the healthy node's project", body.Projects)
	}
}

func TestSetPrimaryNodeRejectsUnknownNode(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	rec, agent, conn := env.addNode("node-a")
	replyProjectListAndSessions(t, agent, conn, `[{"id":"abc","canonical":"/w/repo"}]`, `[]`)

	// 先做一次聚合，让项目进入索引。
	if httpRec := env.do(http.MethodGet, "/api/projects", ""); httpRec.Code != http.StatusOK {
		t.Fatalf("prime projects: %d %s", httpRec.Code, httpRec.Body.String())
	}

	unknownNode := env.do(http.MethodPut, "/api/projects/abc/primary-node", `{"node_id":"node_missing"}`)
	requireErrorCode(t, unknownNode, http.StatusNotFound, "not_found")

	unknownProject := env.do(http.MethodPut, "/api/projects/nope/primary-node",
		`{"node_id":"`+rec.ID+`"}`)
	requireErrorCode(t, unknownProject, http.StatusNotFound, "not_found")

	ok := env.do(http.MethodPut, "/api/projects/abc/primary-node", `{"node_id":"`+rec.ID+`"}`)
	requireStatus(t, ok, http.StatusNoContent)
}

func TestPreferencesRoundTrip(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)

	put := env.do(http.MethodPut, "/api/preferences/"+url.PathEscape("inbox.dir.node_1"),
		`{"value":"/w/inbox"}`)
	requireStatus(t, put, http.StatusNoContent)

	rec := env.do(http.MethodGet, "/api/preferences", "")
	requireStatus(t, rec, http.StatusOK)

	body := decodeBody[preferencesResponse](t, rec)
	if body.Values["inbox.dir.node_1"] != "/w/inbox" {
		t.Fatalf("values = %#v", body.Values)
	}
}

// TestPreferencesAreIsolatedPerAccount 固化 /api/preferences 的账号隔离：
// 一个账号写入的偏好不会出现在另一个账号的同步包，也不会落进本机管理员的
// 历史命名空间。
func TestPreferencesAreIsolatedPerAccount(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	alice := createTestUser(t, env, "alice@x.c", testLoginPassword, "user", "active")
	bob := createTestUser(t, env, "bob@x.c", testLoginPassword, "user", "active")

	put := doJSONAs(t, env, alice.ID, http.MethodPut, "/api/preferences/last_dir", `{"value":"/a"}`)
	requireStatus(t, put, http.StatusNoContent)

	aliceBody := decodeBody[preferencesResponse](t,
		doJSONAs(t, env, alice.ID, http.MethodGet, "/api/preferences", ""))
	if aliceBody.Values["last_dir"] != "/a" {
		t.Fatalf("alice preferences = %#v", aliceBody.Values)
	}

	bobBody := decodeBody[preferencesResponse](t,
		doJSONAs(t, env, bob.ID, http.MethodGet, "/api/preferences", ""))
	if _, ok := bobBody.Values["last_dir"]; ok {
		t.Fatalf("bob saw alice's preference: %#v", bobBody.Values)
	}

	// local 身份使用未加前缀的历史命名空间，账号偏好不属于它。
	deployment := decodeBody[preferencesResponse](t, env.do(http.MethodGet, "/api/preferences", ""))
	if len(deployment.Values) != 0 {
		t.Fatalf("deployment preferences = %#v, want none", deployment.Values)
	}
}

// TestListProjectsHidesInvisibleIndexRows 固化 R7：项目索引是全局派生缓存，
// 但投影必须按成员过滤——别人的节点行既不能出现，也不能被这次请求改写。
func TestListProjectsHidesInvisibleIndexRows(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	alice := createTestUser(t, env, "alice@x.c", testLoginPassword, "user", "active")
	theirs := createTestUser(t, env, "theirs@x.c", testLoginPassword, "user", "active")

	mine, _, _ := env.addNode("a-mine")
	foreign, _, _ := env.addNode("b-foreign")
	mustAddMember(t, env, mine.ID, alice.ID, store.NodeRoleOwner)
	mustAddMember(t, env, foreign.ID, theirs.ID, store.NodeRoleOwner)

	// 两台节点都离线：投影完全来自索引，避免实时拉取引入时序噪声。
	env.markNodeOffline(mine.ID)
	env.markNodeOffline(foreign.ID)

	ctx := context.Background()
	rows := []store.ProjectIndex{
		{ProjectKey: "mine-proj", NodeID: mine.ID, ProjectID: "mine-proj", Canonical: "/w/mine"},
		{ProjectKey: "foreign-proj", NodeID: foreign.ID, ProjectID: "foreign-proj", Canonical: "/w/foreign"},
	}
	if err := env.store.UpsertProjectIndex(ctx, rows); err != nil {
		t.Fatalf("prime index: %v", err)
	}

	rec := doJSONAs(t, env, alice.ID, http.MethodGet, "/api/projects", "")
	requireStatus(t, rec, http.StatusOK)
	body := decodeBody[projectListResponse](t, rec)
	if len(body.Projects) != 1 || body.Projects[0].Key != "mine-proj" {
		t.Fatalf("projects = %#v, want only the visible node's project", body.Projects)
	}
	if len(body.Projects[0].Nodes) != 1 || body.Projects[0].Nodes[0].NodeID != mine.ID {
		t.Fatalf("nodes = %#v, want %s", body.Projects[0].Nodes, mine.ID)
	}

	// 全局缓存里别人的行必须原样保留：可见性在读取时施加，不能顺手删数据。
	index, err := env.store.ListProjectIndex(ctx)
	if err != nil {
		t.Fatalf("list index: %v", err)
	}
	if len(index) != 2 {
		t.Fatalf("index rows = %d, want both rows kept", len(index))
	}

	// 部署级身份（local / admin_token）仍能看到全部节点的索引。
	for _, principal := range []authz.Principal{
		{Kind: authz.KindLocal, Role: roleAdmin},
		{Kind: authz.KindAdminToken, Role: roleAdmin},
	} {
		all := decodeBody[projectListResponse](t,
			doJSONAsRole(t, env, principal, http.MethodGet, "/api/projects", ""))
		keys := map[string]bool{}
		for _, project := range all.Projects {
			keys[project.Key] = true
		}
		if !keys["mine-proj"] || !keys["foreign-proj"] {
			t.Fatalf("%s projects = %#v, want both keys", principal.Kind, all.Projects)
		}
	}
}

// TestSetPrimaryNodeRejectsForeignNode 固化节点存在性不泄漏：给别人的节点设置
// 主节点，与设置一个不存在的节点必须得到逐字节相同的 404。
func TestSetPrimaryNodeRejectsForeignNode(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	owner := createTestUser(t, env, "owner@x.c", testLoginPassword, "user", "active")
	stranger := createTestUser(t, env, "stranger@x.c", testLoginPassword, "user", "active")

	mine, _, _ := env.addNode("a-mine")
	foreign, _, _ := env.addNode("b-foreign")
	mustAddMember(t, env, mine.ID, owner.ID, store.NodeRoleOwner)
	mustAddMember(t, env, foreign.ID, stranger.ID, store.NodeRoleOwner)

	// 项目索引必须对调用方可见，否则拒绝原因会退化成「项目不存在」而测不到节点授权。
	ctx := context.Background()
	if err := env.store.UpsertProjectIndex(ctx, []store.ProjectIndex{{
		ProjectKey: "abc",
		NodeID:     mine.ID,
		ProjectID:  "abc",
		Canonical:  "/w/repo",
	}}); err != nil {
		t.Fatalf("prime index: %v", err)
	}

	foreignRec := doJSONAs(t, env, owner.ID, http.MethodPut, "/api/projects/abc/primary-node",
		`{"node_id":"`+foreign.ID+`"}`)
	requireStatus(t, foreignRec, http.StatusNotFound)
	if got := foreignRec.Body.String(); got != foreignNotFoundBody {
		t.Fatalf("foreign node body = %q, want %q", got, foreignNotFoundBody)
	}

	missingRec := doJSONAs(t, env, owner.ID, http.MethodPut, "/api/projects/abc/primary-node",
		`{"node_id":"node_missing"}`)
	requireStatus(t, missingRec, http.StatusNotFound)
	if missingRec.Body.String() != foreignRec.Body.String() {
		t.Fatalf("missing node body %q differs from foreign node body %q",
			missingRec.Body.String(), foreignRec.Body.String())
	}

	// 被拒绝的写入不能留下任何偏好行。
	if prefs, err := env.store.ListProjectPreferencesFor(ctx, owner.ID); err != nil || len(prefs) != 0 {
		t.Fatalf("preferences after rejection = %#v, %v", prefs, err)
	}
}

// TestSetPrimaryNodePersistsPerAccount 固化主节点偏好写进调用方自己的命名空间，
// 另一个账号的同名项目偏好不受影响。
func TestSetPrimaryNodePersistsPerAccount(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	alice := createTestUser(t, env, "alice@x.c", testLoginPassword, "user", "active")
	bob := createTestUser(t, env, "bob@x.c", testLoginPassword, "user", "active")

	node, _, _ := env.addNode("shared")
	mustAddMember(t, env, node.ID, alice.ID, store.NodeRoleOwner)
	mustAddMember(t, env, node.ID, bob.ID, store.NodeRoleMember)

	ctx := context.Background()
	if err := env.store.UpsertProjectIndex(ctx, []store.ProjectIndex{{
		ProjectKey: "abc",
		NodeID:     node.ID,
		ProjectID:  "abc",
		Canonical:  "/w/repo",
	}}); err != nil {
		t.Fatalf("prime index: %v", err)
	}

	rec := doJSONAs(t, env, alice.ID, http.MethodPut, "/api/projects/abc/primary-node",
		`{"node_id":"`+node.ID+`"}`)
	requireStatus(t, rec, http.StatusNoContent)

	alicePrefs, err := env.store.ListProjectPreferencesFor(ctx, alice.ID)
	if err != nil {
		t.Fatalf("list alice preferences: %v", err)
	}
	if len(alicePrefs) != 1 || alicePrefs[0].ProjectKey != "abc" || alicePrefs[0].PrimaryNodeID != node.ID {
		t.Fatalf("alice preferences = %#v", alicePrefs)
	}

	bobPrefs, err := env.store.ListProjectPreferencesFor(ctx, bob.ID)
	if err != nil {
		t.Fatalf("list bob preferences: %v", err)
	}
	if len(bobPrefs) != 0 {
		t.Fatalf("bob preferences = %#v, want none", bobPrefs)
	}

	// local 的历史命名空间也不能被这次写入污染。
	legacy, err := env.store.ListProjectPreferences(ctx)
	if err != nil {
		t.Fatalf("list legacy preferences: %v", err)
	}
	if len(legacy) != 0 {
		t.Fatalf("legacy preferences = %#v, want none", legacy)
	}

	// 读路径同样按账号取偏好：bob 的聚合里不应出现 alice 设置的主节点。
	env.markNodeOffline(node.ID)
	bobView := decodeBody[projectListResponse](t,
		doJSONAs(t, env, bob.ID, http.MethodGet, "/api/projects", ""))
	if len(bobView.Projects) != 1 {
		t.Fatalf("bob projects = %#v, want one project", bobView.Projects)
	}
	if bobView.Projects[0].PrimaryNodeID != "" {
		t.Fatalf("bob saw a foreign primary node: %#v", bobView.Projects[0])
	}
}

func TestCreateProjectForwardsTrimmedName(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	node, agent, conn := env.addNode("node-a")
	reply := replyOK(t, agent, conn, `{"canonical":"/w/新项目"}`)

	rec := env.do(http.MethodPost, "/api/nodes/"+node.ID+"/projects", `{"name":"  新项目  "}`)
	requireStatus(t, rec, http.StatusOK)

	frame := waitFrame(t, reply)
	if frame.Method != "project.create" {
		t.Fatalf("method = %q, want project.create", frame.Method)
	}
	var params struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(frame.Params, &params); err != nil {
		t.Fatalf("decode params: %v", err)
	}
	if params.Name != "新项目" {
		t.Fatalf("name = %q, want trimmed", params.Name)
	}

	body := decodeBody[struct {
		Canonical string `json:"canonical"`
	}](t, rec)
	if body.Canonical != "/w/新项目" {
		t.Fatalf("canonical = %q", body.Canonical)
	}
}

func TestCreateProjectRejectsEmptyName(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	node, agent, _ := env.addNode("node-a")

	rec := env.do(http.MethodPost, "/api/nodes/"+node.ID+"/projects", `{"name":"   "}`)
	requireStatus(t, rec, http.StatusBadRequest)
	if len(agent.frames) != 0 {
		t.Fatalf("agent received %d requests, want none", len(agent.frames))
	}
}

func TestCreateProjectMapsAgentError(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	node, agent, conn := env.addNode("node-a")
	reply := replyErr(t, agent, conn, "invalid_params", "project.create: directory already exists")

	rec := env.do(http.MethodPost, "/api/nodes/"+node.ID+"/projects", `{"name":"demo"}`)
	requireStatus(t, rec, http.StatusBadGateway)
	waitFrame(t, reply)

	body := decodeBody[apiError](t, rec)
	if body.Code != "agent_error" || body.Message != "project.create: directory already exists" {
		t.Fatalf("error = %#v", body)
	}
}

// replyProjectListAndSessions 先回复项目列表，再回复会话列表。
//
// 控制面顺序发出这两个请求；只回第一个会让用例等到请求超时。
func TestListProjectsWritesAliasCardKeys(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	rec, agent, conn := env.addNode("node-a")

	replyProjectListAndSessions(t, agent, conn,
		`[{"id":"new","canonical":"/w/repo"},{"id":"old","canonical":"/w/repo"}]`,
		`[{"id":"s1","projectID":"old","directory":"/w/repo","title":"旧会话","updatedAt":"2026-12-05T08:00:00Z"}]`)

	httpRec := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, httpRec, http.StatusOK)
	body := decodeBody[projectListResponse](t, httpRec)
	if len(body.Projects) != 1 || body.Projects[0].Activity == nil || body.Projects[0].Activity.SessionCount != 1 {
		t.Fatalf("projects = %#v, want one card owning the session", body.Projects)
	}
	cardKey := body.Projects[0].Key

	rows, err := env.store.ListProjectIndexByNode(context.Background(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %#v, want alias and representative rows", rows)
	}
	for _, row := range rows {
		if row.CardKey != cardKey {
			t.Fatalf("row %#v card_key = %q, want %q", row, row.CardKey, cardKey)
		}
	}
}

func TestListProjectsResurrectsIndexedProjectWithSessions(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	rec, agent, conn := env.addNode("node-a")

	if err := env.store.UpsertProjectIndex(context.Background(), []store.ProjectIndex{{
		ProjectKey: "gone", NodeID: rec.ID, ProjectID: "gone", Canonical: "/w/gone", CardKey: "gone",
	}}); err != nil {
		t.Fatal(err)
	}
	replyProjectListAndSessions(t, agent, conn,
		`[]`,
		`[{"id":"s1","projectID":"gone","directory":"/w/gone","title":"残留会话","updatedAt":"2026-12-05T08:00:00Z"}]`)

	httpRec := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, httpRec, http.StatusOK)
	body := decodeBody[projectListResponse](t, httpRec)
	if len(body.Projects) != 1 {
		t.Fatalf("projects = %#v, want the indexed project resurrected", body.Projects)
	}
	project := body.Projects[0]
	if project.Key != "gone" || project.Activity == nil || project.Activity.SessionCount != 1 {
		t.Fatalf("project = %#v, want gone with one session", project)
	}
	if len(project.Nodes) != 1 || !project.Nodes[0].Online {
		t.Fatalf("nodes = %#v, want one online entry", project.Nodes)
	}
}

func TestListProjectsOfflineIndexSkipsAliasRows(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	rec, _, _ := env.addNode("node-a")

	now := time.Now()
	if err := env.store.UpsertProjectIndex(context.Background(), []store.ProjectIndex{
		{ProjectKey: "new", NodeID: rec.ID, ProjectID: "new", Canonical: "/w/repo", CardKey: "new", LastSeen: now},
		{ProjectKey: "old", NodeID: rec.ID, ProjectID: "old", Canonical: "/w/repo", CardKey: "new", LastSeen: now},
	}); err != nil {
		t.Fatal(err)
	}
	env.markNodeOffline(rec.ID)

	httpRec := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, httpRec, http.StatusOK)
	body := decodeBody[projectListResponse](t, httpRec)
	if len(body.Projects) != 1 || body.Projects[0].Key != "new" {
		t.Fatalf("projects = %#v, want one representative card", body.Projects)
	}
}

func TestListProjectsOfflineDedupesCanonicalAfterCardFlip(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	rec, _, _ := env.addNode("node-a")
	old := time.Now().Add(-time.Hour)
	now := time.Now()

	if err := env.store.UpsertProjectIndex(context.Background(), []store.ProjectIndex{
		// 代表卡翻转后，旧代表行仍是 ProjectKey==CardKey，但 canonical 已属于新卡。
		{ProjectKey: "old", NodeID: rec.ID, ProjectID: "old", Canonical: "/w/repo", CardKey: "old", LastSeen: old},
		{ProjectKey: "new", NodeID: rec.ID, ProjectID: "new", Canonical: "/w/repo", CardKey: "new", LastSeen: now},
		// 改造前的遗留行与改造后的新代表行也不能在同一目录出两张卡。
		{ProjectKey: "legacy", NodeID: rec.ID, ProjectID: "legacy", Canonical: "/w/x", LastSeen: old},
		{ProjectKey: "fresh", NodeID: rec.ID, ProjectID: "fresh", Canonical: "/w/x", CardKey: "fresh", LastSeen: now},
	}); err != nil {
		t.Fatal(err)
	}
	env.markNodeOffline(rec.ID)

	httpRec := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, httpRec, http.StatusOK)
	body := decodeBody[projectListResponse](t, httpRec)
	if len(body.Projects) != 2 {
		t.Fatalf("projects = %#v, want one card per canonical", body.Projects)
	}
	keys := map[string]bool{}
	for _, project := range body.Projects {
		keys[project.Key] = true
	}
	if !keys["new"] || !keys["fresh"] {
		t.Fatalf("projects = %#v, want new and fresh", body.Projects)
	}
}

func TestBuildProjectAlias(t *testing.T) {
	t.Run("aliases share the representative card", func(t *testing.T) {
		live := []projectRecord{
			{ID: "new", Canonical: "/w/repo"},
			{ID: "old", Canonical: "/w/repo"},
		}
		reps := []projectRecord{{ID: "new", Canonical: "/w/repo"}}
		alias := buildProjectAlias(live, reps, nil)
		for _, projectID := range []string{"new", "old"} {
			key, ok := alias.keyFor(sessionRecord{ProjectID: projectID})
			if !ok || key != "new" {
				t.Fatalf("projectID %q -> %q,%v want new,true", projectID, key, ok)
			}
		}
	})

	t.Run("index-only canonical keeps its card", func(t *testing.T) {
		index := []store.ProjectIndex{
			{ProjectKey: "gone", ProjectID: "gone", Canonical: "/w/gone", CardKey: "gone"},
			{ProjectKey: "gone-old", ProjectID: "gone-old", Canonical: "/w/gone", CardKey: "gone"},
		}
		alias := buildProjectAlias(nil, nil, index)
		for _, projectID := range []string{"gone", "gone-old"} {
			key, ok := alias.keyFor(sessionRecord{ProjectID: projectID})
			if !ok || key != "gone" {
				t.Fatalf("projectID %q -> %q,%v want gone,true", projectID, key, ok)
			}
		}
	})

	t.Run("legacy row without card_key is its own card", func(t *testing.T) {
		index := []store.ProjectIndex{{ProjectKey: "solo", ProjectID: "solo", Canonical: "/w/solo"}}
		alias := buildProjectAlias(nil, nil, index)
		if key, ok := alias.keyFor(sessionRecord{ProjectID: "solo"}); !ok || key != "solo" {
			t.Fatalf("got %q,%v want solo,true", key, ok)
		}
	})

	t.Run("global uses the longest canonical prefix", func(t *testing.T) {
		reps := []projectRecord{
			{ID: "outer", Canonical: "/w/repo"},
			{ID: "nested", Canonical: "/w/repo/sub"},
		}
		alias := buildProjectAlias(reps, reps, nil)
		key, ok := alias.keyFor(sessionRecord{ProjectID: "global", Directory: "/w/repo/sub/x"})
		if !ok || key != "nested" {
			t.Fatalf("got %q,%v want nested,true", key, ok)
		}
	})

	t.Run("sibling path is not a prefix", func(t *testing.T) {
		reps := []projectRecord{{ID: "repo", Canonical: "/w/repository"}}
		alias := buildProjectAlias(reps, reps, nil)
		if _, ok := alias.keyFor(sessionRecord{ProjectID: "global", Directory: "/w/repo/sub"}); ok {
			t.Fatal("want unresolved for sibling path")
		}
	})

	t.Run("empty projectID falls back to directory", func(t *testing.T) {
		reps := []projectRecord{{ID: "a", Canonical: "/w/repo"}}
		alias := buildProjectAlias(reps, reps, nil)
		key, ok := alias.keyFor(sessionRecord{Directory: "/w/repo/sub"})
		if !ok || key != "a" {
			t.Fatalf("got %q,%v want a,true", key, ok)
		}
	})

	t.Run("unknown projectID falls back to directory", func(t *testing.T) {
		reps := []projectRecord{{ID: "repo", Canonical: "/w/repo"}}
		alias := buildProjectAlias(reps, reps, nil)
		key, ok := alias.keyFor(sessionRecord{ProjectID: "proj_codex", Directory: "/w/repo/sub"})
		if !ok || key != "repo" {
			t.Fatalf("got %q,%v want repo,true", key, ok)
		}
	})

	t.Run("unknown projectID is unresolved", func(t *testing.T) {
		alias := buildProjectAlias(nil, nil, nil)
		if _, ok := alias.keyFor(sessionRecord{ProjectID: "nope"}); ok {
			t.Fatal("want unresolved")
		}
	})
}

func replyProjectListAndSessions(
	t *testing.T,
	agent *fakeAgent,
	conn *node.Connection,
	projects string,
	sessions string,
) <-chan protocol.Frame {
	t.Helper()

	got := make(chan protocol.Frame, 1)
	go func() {
		select {
		case frame := <-agent.frames:
			got <- frame
			conn.Deliver(protocol.Frame{
				Type:   protocol.FrameResponse,
				ID:     frame.ID,
				Result: json.RawMessage(projects),
			})
		case <-time.After(5 * time.Second):
			return
		}
		select {
		case frame := <-agent.frames:
			conn.Deliver(protocol.Frame{
				Type:   protocol.FrameResponse,
				ID:     frame.ID,
				Result: json.RawMessage(sessions),
			})
		case <-time.After(5 * time.Second):
		}
	}()
	return got
}

func TestListProjectsIncludesActivity(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	_, agent, conn := env.addNode("node-a")
	replyProjectListAndSessions(t, agent, conn,
		`[{"id":"abc","canonical":"/w/repo","vcs":"git"}]`,
		`[
			{"id":"s1","projectID":"abc","directory":"/w/repo","title":"修复登录鉴权","updatedAt":"2026-12-05T08:00:00Z"},
			{"id":"s2","projectID":"abc","directory":"/w/repo/sub","title":"补测试","updatedAt":"2026-12-04T08:00:00Z"}
		]`)

	rec := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, rec, http.StatusOK)
	body := decodeBody[projectListResponse](t, rec)
	if len(body.Projects) != 1 || body.Projects[0].Activity == nil {
		t.Fatalf("projects = %#v, want activity", body.Projects)
	}
	activity := body.Projects[0].Activity
	if activity.SessionCount != 2 || activity.RecentTitle != "修复登录鉴权" {
		t.Fatalf("activity = %#v", activity)
	}
	if activity.RecentAt == nil || !activity.RecentAt.Equal(time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("recent_at = %#v", activity.RecentAt)
	}
}

func TestListProjectsMapsGlobalSessionsByDirectory(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	_, agent, conn := env.addNode("node-a")
	replyProjectListAndSessions(t, agent, conn,
		`[{"id":"global","canonical":"/w/repo"},{"id":"global","canonical":"/w/repository"}]`,
		`[{"id":"s1","directory":"/w/repository/app","title":"仓库任务","updatedAt":"2026-12-05T08:00:00Z"}]`)

	rec := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, rec, http.StatusOK)
	body := decodeBody[projectListResponse](t, rec)
	byKey := map[string]*projectView{}
	for i := range body.Projects {
		byKey[body.Projects[i].Key] = &body.Projects[i]
	}
	if repo := byKey["global:/w/repo"]; repo == nil || repo.Activity != nil {
		t.Fatalf("short prefix project = %#v, want no activity", repo)
	}
	nested := byKey["global:/w/repository"]
	if nested == nil || nested.Activity == nil || nested.Activity.SessionCount != 1 {
		t.Fatalf("repository project = %#v, want one session", nested)
	}
}

func TestListProjectsMatchesSessionsWithoutProjectID(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	_, agent, conn := env.addNode("node-a")
	replyProjectListAndSessions(t, agent, conn,
		`[{"id":"abc","canonical":"/w/repo"}]`,
		`[{"id":"s1","directory":"/w/repo/app","title":"目录匹配","updatedAt":"2026-12-05T08:00:00Z"}]`)

	rec := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, rec, http.StatusOK)
	body := decodeBody[projectListResponse](t, rec)
	if len(body.Projects) != 1 || body.Projects[0].Activity == nil {
		t.Fatalf("projects = %#v, want directory-matched activity", body.Projects)
	}
	if got := body.Projects[0].Activity.SessionCount; got != 1 {
		t.Fatalf("session_count = %d, want 1", got)
	}
}

func TestListProjectsKeepsLatestTitledSession(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	_, agent, conn := env.addNode("node-a")
	replyProjectListAndSessions(t, agent, conn,
		`[{"id":"abc","canonical":"/w/repo"}]`,
		`[
			{"id":"s1","projectID":"abc","directory":"/w/repo","title":"旧任务","updatedAt":"2026-12-05T08:00:00Z"},
			{"id":"s2","projectID":"abc","directory":"/w/repo","title":"","updatedAt":"2026-12-05T09:00:00Z"}
		]`)

	rec := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, rec, http.StatusOK)
	body := decodeBody[projectListResponse](t, rec)
	activity := body.Projects[0].Activity
	if activity == nil || activity.RecentTitle != "旧任务" {
		t.Fatalf("activity = %#v, want the titled session kept", activity)
	}
	if activity.RecentAt == nil || !activity.RecentAt.Equal(time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("recent_at = %#v, want the titled session time", activity.RecentAt)
	}
}

func TestListProjectsAggregatesActivityAcrossNodes(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	_, agentA, connA := env.addNode("node-a")
	_, agentB, connB := env.addNode("node-b")
	replyProjectListAndSessions(t, agentA, connA,
		`[{"id":"abc","canonical":"/w/a"}]`,
		`[
			{"id":"s1","projectID":"abc","directory":"/w/a","title":"旧","updatedAt":"2026-12-05T07:00:00Z"},
			{"id":"s2","projectID":"abc","directory":"/w/a","title":"","updatedAt":"2026-12-05T08:00:00Z"}
		]`)
	replyProjectListAndSessions(t, agentB, connB,
		`[{"id":"abc","canonical":"/w/b"}]`,
		`[
			{"id":"s3","projectID":"abc","directory":"/w/b","title":"新","updatedAt":"2026-12-05T09:00:00Z"},
			{"id":"s4","projectID":"abc","directory":"/w/b","title":"","updatedAt":"2026-12-05T06:00:00Z"},
			{"id":"s5","projectID":"abc","directory":"/w/b","title":"","updatedAt":"2026-12-05T05:00:00Z"}
		]`)

	rec := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, rec, http.StatusOK)
	body := decodeBody[projectListResponse](t, rec)
	if len(body.Projects) != 1 || body.Projects[0].Activity == nil {
		t.Fatalf("projects = %#v, want merged activity", body.Projects)
	}
	activity := body.Projects[0].Activity
	if activity.SessionCount != 5 || activity.RecentTitle != "新" {
		t.Fatalf("activity = %#v", activity)
	}
	if activity.RecentAt == nil || !activity.RecentAt.Equal(time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("recent_at = %#v", activity.RecentAt)
	}
}

func replyProjectListAndSessionError(t *testing.T, agent *fakeAgent, conn *node.Connection, projects string) {
	t.Helper()

	go func() {
		select {
		case frame := <-agent.frames:
			conn.Deliver(protocol.Frame{
				Type:   protocol.FrameResponse,
				ID:     frame.ID,
				Result: json.RawMessage(projects),
			})
		case <-time.After(5 * time.Second):
			return
		}
		select {
		case frame := <-agent.frames:
			conn.Deliver(protocol.Frame{
				Type:  protocol.FrameResponse,
				ID:    frame.ID,
				Error: &protocol.FrameError{Code: "internal", Message: "session.list failed"},
			})
		case <-time.After(5 * time.Second):
		}
	}()
}

func TestListProjectsCachesActivityPerNode(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	_, agent, conn := env.addNode("node-a")
	replyProjectListAndSessions(t, agent, conn, `[{"id":"abc","canonical":"/w/repo"}]`,
		`[{"id":"s1","projectID":"abc","directory":"/w/repo","title":"缓存命中","updatedAt":"2026-12-05T08:00:00Z"}]`)

	first := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, first, http.StatusOK)
	if got := decodeBody[projectListResponse](t, first).Projects[0].Activity; got == nil || got.RecentTitle != "缓存命中" {
		t.Fatalf("first activity = %#v", got)
	}

	secondReply := replyOK(t, agent, conn, `[{"id":"abc","canonical":"/w/repo"}]`)
	second := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, second, http.StatusOK)
	waitFrame(t, secondReply)
	if got := decodeBody[projectListResponse](t, second).Projects[0].Activity; got == nil || got.RecentTitle != "缓存命中" {
		t.Fatalf("second activity = %#v, want cached value", got)
	}
	select {
	case frame := <-agent.frames:
		t.Fatalf("unexpected agent call %s within cache TTL", frame.Method)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestListProjectsRefetchesActivityAfterTTL(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	_, agent, conn := env.addNode("node-a")
	// TTL 在写入时就盖了过期时间；用负值让每个请求都视为已过期。
	env.api.sessionCache.ttl = -time.Second
	replyProjectListAndSessions(t, agent, conn, `[{"id":"abc","canonical":"/w/repo"}]`,
		`[{"id":"s1","projectID":"abc","directory":"/w/repo","title":"旧标题","updatedAt":"2026-12-05T08:00:00Z"}]`)

	first := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, first, http.StatusOK)

	replyProjectListAndSessions(t, agent, conn, `[{"id":"abc","canonical":"/w/repo"}]`,
		`[{"id":"s2","projectID":"abc","directory":"/w/repo","title":"新标题","updatedAt":"2026-12-05T09:00:00Z"}]`)
	second := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, second, http.StatusOK)
	if got := decodeBody[projectListResponse](t, second).Projects[0].Activity; got == nil || got.RecentTitle != "新标题" {
		t.Fatalf("second activity = %#v, want refetched value", got)
	}
}

func TestListProjectsSkipsActivityWhenSessionListFails(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	_, agent, conn := env.addNode("node-a")
	replyProjectListAndSessionError(t, agent, conn, `[{"id":"abc","canonical":"/w/repo"}]`)

	rec := env.do(http.MethodGet, "/api/projects", "")
	requireStatus(t, rec, http.StatusOK)
	body := decodeBody[projectListResponse](t, rec)
	if len(body.Projects) != 1 || body.Projects[0].Key != "abc" {
		t.Fatalf("projects = %#v, want the project without activity", body.Projects)
	}
	if body.Projects[0].Activity != nil {
		t.Fatalf("activity = %#v, want none after session.list failure", body.Projects[0].Activity)
	}
}
