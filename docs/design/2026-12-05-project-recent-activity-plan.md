# 项目列表「最近动态」实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 `/api/projects` 返回每个项目的最近动态，并让手机与网页项目列表显示「最近会话标题 · 会话数 · 时间」。

**Architecture:** 控制面在现有按节点拉取 `project.list` 的流程后，补一次 `session.list`，按项目聚合会话数、最近标题与时间；结果按节点缓存 15 秒，失败只丢动态。客户端只渲染新增的可选 `activity` 字段。

**Tech Stack:** Go 1.25、`golang.org/x/sync/singleflight`、React Native、Next.js、pnpm。

**Spec:** `docs/design/2026-12-05-project-recent-activity-design.md`

## Global Constraints

- 每次 `session.list` 用独立 5 秒超时，不能把默认 30 秒的请求超时传递给它。
- 动态缓存 TTL 固定 15 秒，按节点缓存，只在进程内存里。
- 接口字段名固定为 `activity`、`session_count`、`recent_title`、`recent_at`。
- `activity` 只在至少有一条匹配会话时出现；离线节点不产生动态。
- 不新增数据库表或列，不调用模型。
- 业务代码禁止 `panic`；错误用 `error` 返回并 `%w` 包装。
- Go 提交前 `gofmt -s`；commit message 用中文，格式 `type(scope): subject`。

## Review Focus

- 会话在项目子目录里时，必须计入该项目，不能漏掉或算到父级。Task 1 的测试覆盖。
- 两个无提交仓库路径前缀重叠（`/w/repo` 与 `/w/repository`）时不能串项目。Task 1 测试覆盖。
- 最新会话没有标题时，不能用空串顶掉更早的有标题会话。Task 1 测试覆盖。
- `session.list` 失败或超时，项目列表仍要 200 且项目数据完整。Task 2 测试覆盖。
- 缓存命中时不能再次请求节点，TTL 到期后必须重新拉取。Task 2 测试覆盖。
- 离线节点索引兜底不应带出动态。Task 1 修改现有离线用例时补断言。

---

### Task 1: 后端返回单节点项目动态

**Files:**
- Modify: `backend/internal/controlplane/api/projects.go`
- Test: `backend/internal/controlplane/api/projects_test.go`

**Interfaces:**
- Produces:
  - `type projectActivity struct { SessionCount int; RecentTitle string; RecentAt *time.Time }`
  - `type sessionRecord struct { ID, Directory, ProjectID, Title string; UpdatedAt time.Time }`
  - `func aggregateProjectActivity(projects []projectRecord, sessions []sessionRecord) map[string]projectActivity`
  - `func (a *API) listProjectActivity(ctx context.Context, nodeID string, projects []projectRecord) map[string]projectActivity`
  - `projectView.Activity *projectActivity`
- Consumes: 现有 `projectRecord`、`dedupeNodeProjects`、`projectkey.Key`、`callAgent`。

- [ ] **Step 1: 写失败测试**

在 `projects_test.go` 末尾加入测试辅助函数和用例。辅助函数先回复 `project.list`，再回复 `session.list`，因为控制面顺序发出这两个请求：

```go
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
```

用例：

```go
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
```

再写这些用例，断言内容写清：

- `TestListProjectsMapsGlobalSessionsByDirectory`：项目 `/w/repo` 与 `/w/repository`，会话目录 `/w/repository/app` 没有 `projectID`；断言 `global:/w/repository` 有 1 条、`global:/w/repo` 没有动态。
- `TestListProjectsMatchesSessionsWithoutProjectID`：项目 `abc`，会话没有 `projectID`、目录 `/w/repo/app`；断言归到 `abc`。
- `TestListProjectsKeepsLatestTitledSession`：同一项目先有 `title:"旧任务"`（08:00），后有 `title:""`（09:00）；断言 `recent_title` 仍是「旧任务」，`recent_at` 是 08:00。
- `TestListProjectsAggregatesActivityAcrossNodes`：两个节点同一项目 `abc`，会话数 2 和 3，最近标题时间分别为 08:00 与 09:00；断言 `session_count == 5`、标题取 09:00 那条。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./backend/internal/controlplane/api -run 'TestListProjects.*Activity|TestListProjectsMapsGlobalSessionsByDirectory|TestListProjectsMatchesSessionsWithoutProjectID|TestListProjectsKeepsLatestTitledSession' -count=1`

Expected: FAIL，编译错误 `undefined: projectActivity` 或断言失败。

- [ ] **Step 3: 实现响应结构与聚合**

在 `projects.go` 增加类型：

```go
type projectActivity struct {
	SessionCount int        `json:"session_count"`
	RecentTitle  string     `json:"recent_title,omitempty"`
	RecentAt     *time.Time `json:"recent_at,omitempty"`
}

type sessionRecord struct {
	ID        string    `json:"id"`
	Directory string    `json:"directory,omitempty"`
	ProjectID string    `json:"projectID,omitempty"`
	Title     string    `json:"title,omitempty"`
	UpdatedAt time.Time `json:"updatedAt,omitempty"`
}
```

`projectView` 增加 `Activity *projectActivity `json:"activity,omitempty"``。

增加常量与辅助函数：

```go
const projectActivityTimeout = 5 * time.Second

func canonicalContains(root, dir string) bool {
	root = strings.TrimRight(root, "/")
	dir = strings.TrimRight(dir, "/")
	if root == "" || dir == "" {
		return false
	}
	return dir == root || strings.HasPrefix(dir, root+"/")
}
```

`sessionProjectKey` 的规则：`ProjectID` 非空且不是 `"global"` 时在同节点项目里找同 ID；否则按 `canonicalContains` 取最长前缀。匹配不到返回 `false`。

`aggregateProjectActivity` 遍历会话：匹配到键就 `SessionCount++`；只有 `Title != ""` 且时间晚于当前 `RecentAt` 时才更新标题与时间（这样空标题不会顶掉已有标题）。

`listProjectActivity`：项目为空直接返回 `nil`；用 `context.WithTimeout(ctx, projectActivityTimeout)` 调 `a.callAgent(callCtx, nodeID, "session.list", sessionListParams{})`；空结果、`null`、解码失败或调用失败都返回 `nil`；否则返回聚合结果。

- [ ] **Step 4: 接进 `handleListProjects`**

`nodeResult` 增加 `activity map[string]projectActivity`。节点 goroutine 里先算一次 `deduped := dedupeNodeProjects(projects)`，把 `results[i].projects` 设为 `deduped`，并设置 `results[i].activity = a.listProjectActivity(ctx, view.ID, deduped)`。

在写入 `aggregated` 的循环里，对每个节点的 `activity` 逐个项目键调用 `addProjectActivity(view, activity)`。该函数在 `view.Activity == nil` 时创建对象，累加 `SessionCount`，并在时间更晚时替换标题与时间。

- [ ] **Step 5: 适配现有项目列表用例**

把 `TestListProjectsMergesSameIDAcrossNodes`、`TestListProjectsSeparatesGlobalSentinel`、`TestListProjectsDedupesSameDirectoryOnNode`、`TestListProjectsKeepsCanonicalPerNode`、`TestListProjectsSurvivesOneNodeFailure`、`TestSetPrimaryNodeRejectsUnknownNode` 里的项目列表回复改成 `replyProjectListAndSessions(..., `[]`)`。失败的节点仍用 `replyErr`，因为 `project.list` 失败后不会请求会话。

在 `TestListProjectsKeepsOfflineFromIndex` 增加断言：`project.Activity == nil`。

- [ ] **Step 6: 运行后端测试确认通过**

Run: `go test ./backend/internal/controlplane/api -count=1`

Expected: PASS。

- [ ] **Step 7: 提交**

```bash
git add backend/internal/controlplane/api/projects.go backend/internal/controlplane/api/projects_test.go
git commit -m "feat(controlplane): 项目列表返回最近会话动态"
```

---

### Task 2: 缓存、超时与失败降级

**Files:**
- Modify: `backend/internal/controlplane/api/api.go`
- Modify: `backend/internal/controlplane/api/projects.go`
- Test: `backend/internal/controlplane/api/projects_test.go`

**Interfaces:**
- Consumes: Task 1 的 `projectActivity`、`aggregateProjectActivity`、`listProjectActivity`。
- Produces: `API.projectActivity *activityCache`，测试可直接改 `env.api.projectActivity.ttl`。

- [ ] **Step 1: 写失败测试**

新增辅助函数：先回复 `project.list`，再向 `session.list` 投递错误。

```go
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
```

用例：

- `TestListProjectsCachesActivityPerNode`：第一次请求用 `replyProjectListAndSessions` 返回 1 条会话；第二次只回复 `project.list`（`replyOK`）。第二次响应仍带 activity；请求返回后 100ms 内 `agent.frames` 不能出现新帧。
- `TestListProjectsRefetchesActivityAfterTTL`：第一次请求后设置 `env.api.projectActivity.ttl = 0`；第二次请求再次用 `replyProjectListAndSessions` 返回新标题；断言第二次标题已更新。
- `TestListProjectsSkipsActivityWhenSessionListFails`：用 `replyProjectListAndSessionError`；断言响应 200、项目存在、`Activity == nil`。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./backend/internal/controlplane/api -run 'TestListProjectsCachesActivityPerNode|TestListProjectsRefetchesActivityAfterTTL|TestListProjectsSkipsActivityWhenSessionListFails' -count=1`

Expected: FAIL（缓存未实现，第二次请求会再次发出 `session.list`）。

- [ ] **Step 3: 实现缓存**

`api.go` 的 `API` 增加 `projectActivity *activityCache`，`New` 返回的 struct 里初始化 `newActivityCache(projectActivityTTL)`。

`projects.go`：

```go
const projectActivityTTL = 15 * time.Second

type activityEntry struct {
	expires time.Time
	byKey   map[string]projectActivity
}

type activityCache struct {
	ttl     time.Duration
	mu      sync.Mutex
	entries map[string]activityEntry
	flight  singleflight.Group
}
```

`get(nodeID, now)` 在过期时返回 `false`；`put(nodeID, byKey, now)` 写入 `now.Add(c.ttl)`。

把 Task 1 的直接拉取改名为 `fetchProjectActivity`。`listProjectActivity` 改为：

1. 项目为空或 `a.projectActivity == nil` 时返回 `nil`。
2. 先查缓存。
3. 未命中用 `flight.Do(nodeID, ...)`；闭包里再查一次缓存，仍未命中才 `fetchProjectActivity`，成功与否都写缓存（失败写空 map）。
4. `fetchProjectActivity` 内部用 `context.WithTimeout(context.WithoutCancel(ctx), projectActivityTimeout)`，避免第一个客户端取消后把空结果缓存 15 秒。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./backend/internal/controlplane/api -count=1`

Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add backend/internal/controlplane/api/api.go backend/internal/controlplane/api/projects.go backend/internal/controlplane/api/projects_test.go
git commit -m "perf(controlplane): 缓存项目最近动态并限制拉取超时"
```

---

### Task 3: 前端类型与手机端项目卡

**Files:**
- Modify: `frontend/packages/api/src/types.ts`
- Modify: `frontend/apps/mobile/app/projects.tsx`

**Interfaces:**
- Produces: `ProjectActivity { session_count: number; recent_title?: string; recent_at?: string }`，以及 `ProjectSummary.activity?: ProjectActivity`。
- Consumes: 后端 Task 1/2 的 `activity` 字段。

- [ ] **Step 1: 增加共享类型**

在 `types.ts` 的 `ProjectSummary` 之前加入：

```ts
/** ProjectActivity 是项目最近动态的展示提示；控制面取不到时不返回。 */
export interface ProjectActivity {
	session_count: number;
	recent_title?: string;
	recent_at?: string;
}
```

`ProjectSummary` 增加 `activity?: ProjectActivity;`。

- [ ] **Step 2: 手机端渲染动态行**

`projects.tsx` 的 `ProjectCard` 内计算：

```tsx
const activity = project.activity;
const activitySummary = [
	activity?.recent_title?.trim(),
	activity ? `${activity.session_count} 个会话` : "",
	formatRelativeTime(activity?.recent_at),
]
	.filter(Boolean)
	.join(" · ");
```

在路径 `meta` 与状态之间渲染：

```tsx
{activitySummary ? (
	<Text style={styles.recent} numberOfLines={2}>
		{activitySummary}
	</Text>
) : null}
```

`createStyles` 增加 `recent: { fontSize: 13, color: colors.text }`。

- [ ] **Step 3: 类型检查**

Run: `cd frontend && pnpm --filter @lework/mobile typecheck`

Expected: PASS。

- [ ] **Step 4: 提交**

```bash
git add frontend/packages/api/src/types.ts frontend/apps/mobile/app/projects.tsx
git commit -m "feat(mobile): 项目列表显示最近动态"
```

---

### Task 4: 网页项目页

**Files:**
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/workspaces-view.tsx`

**Interfaces:**
- Consumes: Task 3 的 `ProjectSummary.activity`。
- Produces: 网页项目卡上的同一行动态。

- [ ] **Step 1: 渲染动态行**

在文件顶部从 `../../sidebar/model` 导入 `formatRelativeTime`。在项目卡 `map` 内计算 `activitySummary`（与手机端相同的数组过滤拼接）。

在路径 `<code>` 之后渲染：

```tsx
{activitySummary ? (
	<p className="mt-0.5 truncate lework-text-caption text-[var(--lework-text-muted)]">
		{activitySummary}
	</p>
) : null}
```

- [ ] **Step 2: 类型检查与测试**

Run: `cd frontend && pnpm --filter @lework/control-ui typecheck && pnpm --filter @lework/control-ui test`

Expected: PASS。

- [ ] **Step 3: 提交**

```bash
git add frontend/packages/control-ui/src/console-app/control-plane/workspaces-view.tsx
git commit -m "feat(control-ui): 项目页显示最近动态"
```

---

### Task 5: 全量校验

**Files:** 无新增文件。

- [ ] **Step 1: Go 格式与静态检查**

Run: `gofmt -s -w . && go vet ./... && go build ./...`

Expected: 命令退出码 0，`gofmt` 后 `git diff` 只包含本计划改动。

- [ ] **Step 2: 串行后端测试**

Run: `go test -p 1 ./...`

Expected: PASS。

- [ ] **Step 3: 前端整体检查**

Run: `cd frontend && pnpm -r typecheck && pnpm -r test`

Expected: PASS。

- [ ] **Step 4: 检查工作区**

Run: `git status --short`

Expected: 只有本计划涉及的文件被修改；没有 `bundles/`、`docs/superpowers`、`webui/dist/` 等被忽略文件进入暂存区。

---

## Self-Review

- Spec 覆盖：接口字段、单节点聚合、多节点合并、缓存、超时、失败降级、两端渲染、测试均有对应任务。
- 类型一致：Go 端 `projectActivity` 与 TS 端 `ProjectActivity` 字段名一致；`recent_at` 在 Go 是 `*time.Time`（UTC RFC3339），在 TS 是可选字符串。
- 无占位步骤；每个测试步骤都给出用例名与断言。
- 明确不做：手动简介、模型摘要、数据库持久化、离线动态。
