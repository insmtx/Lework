# 任务自动归项目 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 从「我的目录」发新任务时，用节点上的 opencode 判断留在默认目录、并入已有项目还是新建项目，只有需要动项目时才让用户确认。

**Architecture:** agent 新增 `task.route` 方法，在一个隐藏的临时 opencode 会话里做一次性 JSON 判断；控制面新增 `POST /api/tasks/route` 转发；移动端在发送前调用，`inbox` 直接发，其余弹确认层。内部会话在 agent 侧从事件、会话列表、项目列表中隐藏。

**Tech Stack:** Go 1.25（agentd / controlplane）、TypeScript + React Native（Expo）、pnpm + Vitest。

**Spec:** `docs/design/2026-12-04-task-routing-design.md`

## Global Constraints

- 库代码与业务代码禁止 `panic`；错误用 `error` 向上传递。
- 业务数据禁止用 `map[string]interface{}` 跨函数签名传递。
- Go import 分三组：标准库 → 第三方 → `github.com/insmtx/lework/...`。
- 单行 <120 字符；提交前 `gofmt -s -w .`。
- commit message 用中文，约定式 `type(scope): subject`。
- 不新增数据库表，不新增模型/API Key 配置。
- 判断失败、超时、opencode 不可用一律返回 `inbox`，不阻断发送。
- 显式选中具体项目、dsh/codex 引擎、斜杠命令、只有附件、空文本都不判断。
- `docs/superpowers` 被 gitignore；本计划与设计文档都放 `docs/design/`。

## Review Focus

- 模型返回不在候选列表的目录：必须回退 `inbox`，绝不能把会话建到任意路径。
- 一轮回复以 `idle` 结尾：必须从后往前找到 assistant 文本；`idle.outcome` 失败时回退。
- 用户显式选了项目、且它的目录正好等于「我的目录」：必须不判断，按用户选择发。
- 内部判断会话：不得出现在手机端会话列表、项目列表或事件流里。
- `createProject` 成功但建会话失败：重试必须发往刚建的目录，不能重复创建或留孤儿目录。

---

### Task 1: 路由判断的纯函数

**Files:**
- Create: `backend/internal/agentd/handler/route.go`
- Test: `backend/internal/agentd/handler/route_test.go`

**Interfaces:**
- Produces:
  - `type TaskRouteParams struct { Directory string; Text string }`（json: `directory`, `text`）
  - `type TaskRouteResult struct { Target string; Directory string; Name string }`（json: `target`, `directory,omitempty`, `name,omitempty`）
  - `func filterRouteCandidates(projects []opencode.Project, excluded ...string) []opencode.Project`
  - `func parseRouteDecision(reply string, candidates []opencode.Project) TaskRouteResult`
  - `func lastAssistantText(messages []opencode.Message) (string, bool)`
  - `func routePrompt(text, inboxDir string, candidates []opencode.Project) string`

- [ ] **Step 1: 写失败测试**

`route_test.go`：

```go
func TestParseRouteDecision(t *testing.T) {
	candidates := []opencode.Project{
		{ID: "p1", Canonical: "/w/billing"},
		{ID: "p2", Canonical: "/w/blog"},
	}
	cases := []struct {
		name  string
		reply string
		want  TaskRouteResult
	}{
		{"inbox", `{"target":"inbox"}`, TaskRouteResult{Target: "inbox"}},
		{"project", `{"target":"project","directory":"/w/billing"}`, TaskRouteResult{Target: "project", Directory: "/w/billing", Name: "billing"}},
		{"package 里包了 markdown", "```json\n{\"target\":\"new\",\"name\":\"payments\"}\n```", TaskRouteResult{Target: "new", Name: "payments"}},
		{"目录不在候选", `{"target":"project","directory":"/etc"}`, TaskRouteResult{Target: "inbox"}},
		{"非法名字", `{"target":"new","name":"../x"}`, TaskRouteResult{Target: "inbox"}},
		{"坏 JSON", `not json`, TaskRouteResult{Target: "inbox"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseRouteDecision(tc.reply, candidates); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestLastAssistantText(t *testing.T) {
	ok := []opencode.Message{
		{Role: "user", Text: "q"},
		{Role: "assistant", Text: `{"target":"inbox"}`},
		{Role: "idle", Outcome: "succeeded"},
	}
	if got, found := lastAssistantText(ok); !found || got != `{"target":"inbox"}` {
		t.Fatalf("got %q %v", got, found)
	}
	failed := []opencode.Message{
		{Role: "user", Text: "q"},
		{Role: "assistant", Text: "partial"},
		{Role: "idle", Outcome: "failed"},
	}
	if _, found := lastAssistantText(failed); found {
		t.Fatal("failed turn must not produce a decision")
	}
}

func TestFilterRouteCandidatesExcludesInboxAndRouter(t *testing.T) {
	projects := []opencode.Project{{Canonical: "/w"}, {Canonical: "/w/a"}, {Canonical: "/w/.lework/route"}}
	got := filterRouteCandidates(projects, "/w", "/w/.lework/route")
	if len(got) != 1 || got[0].Canonical != "/w/a" {
		t.Fatalf("got %+v", got)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./backend/internal/agentd/handler -run 'TestParseRouteDecision|TestLastAssistantText|TestFilterRouteCandidates' -v`
Expected: FAIL，`undefined: parseRouteDecision` 等。

- [ ] **Step 3: 实现**

要点：
- `parseRouteDecision` 截取第一个 `{` 到最后一个 `}`，`json.Unmarshal` 到 `TaskRouteResult`；`target` 只认 `inbox` / `project` / `new`。
- `project`：`filepath.Clean` 后必须与某个候选 `Canonical` 完全相等，名字取候选末段；否则 `inbox`。
- `new`：`validateProjectName` 通过才返回，否则 `inbox`。
- `lastAssistantText` 从后往前扫：遇到 `idle` 且 `Outcome` 非空且不是 `succeeded` → 返回 false；遇到 `assistant` 且 `strings.TrimSpace(Text) != ""` → 返回。
- `routePrompt` 列出候选（末段名 + canonical）与默认目录，把文本截断到 4000 字符后写入，要求「拿不准就选 inbox，只输出 JSON，不要使用工具」。
- `filterRouteCandidates` 用 `filepath.Clean` 比较并跳过空路径。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./backend/internal/agentd/handler -run 'TestParseRouteDecision|TestLastAssistantText|TestFilterRouteCandidates' -v`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add backend/internal/agentd/handler/route.go backend/internal/agentd/handler/route_test.go
git commit -m "feat(agent): 增加任务路由判断的解析函数"
```

---

### Task 2: `task.route` 执行与临时会话

**Files:**
- Modify: `backend/internal/agentd/handler/handler.go`（`OpenCodeAPI` 加 `Wait`；`Handler` 加 router 字段；`Handle` 注册 `task.route`）
- Modify: `backend/internal/agentd/handler/route.go`（`routeTask`、`routerDirectory`、`trackRouterSession`、`untrackRouterSession`、`IsRouterSession`）
- Modify: `backend/internal/agentd/handler/handler_test.go`（`fakeOpenCode.Wait`）
- Modify: `backend/internal/agentd/runner/runner_test.go`（`stubOpenCode.Wait`）
- Modify: `backend/internal/controlplane/e2e_test.go`（`countingOpenCode.Wait`）
- Test: `backend/internal/agentd/handler/route_test.go`

**Interfaces:**
- Consumes: Task 1 的 `TaskRouteParams`、`TaskRouteResult`、`parseRouteDecision`、`filterRouteCandidates`、`lastAssistantText`、`routePrompt`。
- Produces:
  - `func (h *Handler) routeTask(ctx context.Context, p TaskRouteParams) TaskRouteResult`
  - `func (h *Handler) routerDirectory() string`
  - `func (h *Handler) IsRouterSession(sessionID string) bool`

- [ ] **Step 1: 写失败测试**

`route_test.go`：

```go
func TestRouteTaskRunsInRouterDirectoryAndDeletesSession(t *testing.T) {
	oc := &fakeOpenCode{
		projects: []opencode.Project{{ID: "p1", Canonical: "/w/billing"}},
		createSession: opencode.Session{ID: "tmp"},
		messages: []opencode.Message{
			{Role: "assistant", Text: `{"target":"project","directory":"/w/billing"}`},
			{Role: "idle", Outcome: "succeeded"},
		},
	}
	h := New(oc, fakeSupervisor{}, WithWorkspaceRoots("/w"))
	got := h.routeTask(context.Background(), TaskRouteParams{Directory: "/w", Text: "补退款接口"})
	if got.Target != "project" || got.Directory != "/w/billing" {
		t.Fatalf("got %+v", got)
	}
	if oc.createdDirectory != h.routerDirectory() {
		t.Fatalf("created in %q, want router dir %q", oc.createdDirectory, h.routerDirectory())
	}
	if oc.promptSessionID != "tmp" || oc.messagesLimit != 20 {
		t.Fatalf("prompt=%q limit=%d", oc.promptSessionID, oc.messagesLimit)
	}
	if oc.deleteSessionID != "tmp" {
		t.Fatalf("temp session not deleted: %q", oc.deleteSessionID)
	}
}
```

再补：
- `TestRouteTaskFallsBackWhenNoProjects`：`projects` 为空 → `inbox`，不创建会话。
- `TestRouteTaskFallsBackOnFailedIdle`：最后一条 `idle` 是 `failed` → `inbox`，仍删除会话。
- `TestRouteTaskDeletesSessionOnPromptError`：`promptErr` → `inbox`，仍删除会话。
- `TestHandleDispatchesTaskRoute`：`h.Handle(ctx, "task.route", json)` 返回结果。
- `TestIsRouterSession`：路由执行前后 `IsRouterSession("tmp")` 分别为 true / false。

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/agentd/handler -run 'TestRouteTask|TestHandleDispatchesTaskRoute|TestIsRouterSession' -v`
Expected: FAIL。

- [ ] **Step 3: 实现**

`routerDirectory()`：`filepath.Join(h.workspaceRoots[0], ".lework", "route")`；没有 workspace root 时用 `filepath.Join(os.TempDir(), "lework-route")`。

`routeTask`：
1. `strings.TrimSpace(p.Text) == ""` → `inbox`。
2. `context.WithTimeout(ctx, 8*time.Second)`。
3. `h.opencode.ListProjects` → 失败返回 `inbox`；`filterRouteCandidates(projects, p.Directory, h.routerDirectory())` 为空返回 `inbox`。
4. `os.MkdirAll(routerDir, 0o700)` 失败返回 `inbox`。
5. `CreateSession(routerDir)` → 失败返回 `inbox`；成功后 `trackRouterSession(id)`，`defer` 里 `untrackRouterSession(id)` 并用 `context.WithoutCancel` 调 `DeleteSession`（失败忽略）。
6. `Prompt` → 失败返回 `inbox`；`Wait` → 失败返回 `inbox`；`Messages(sessionID, 20, "")` → 失败返回 `inbox`。
7. `lastAssistantText` 无结果返回 `inbox`；否则 `parseRouteDecision`。

`Handle` 加 `case "task.route"`：解码 `TaskRouteParams`，调用 `routeTask`。

`OpenCodeAPI` 加 `Wait(ctx context.Context, sessionID string) error`，并给三个测试桩补空实现。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./backend/internal/agentd/handler -run 'TestRouteTask|TestHandleDispatchesTaskRoute|TestIsRouterSession' -v`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add backend/internal/agentd/handler backend/internal/agentd/runner/runner_test.go backend/internal/controlplane/e2e_test.go
git commit -m "feat(agent): 实现 task.route 临时会话判断"
```

---

### Task 3: 隐藏内部会话、声明能力

**Files:**
- Modify: `backend/internal/agentd/handler/handler.go`（`project.list` 过滤 router 目录）
- Modify: `backend/internal/agentd/handler/engine.go`（`listSessionsMerged` 过滤 router 目录）
- Modify: `backend/internal/agentd/runner/runner.go`（`Capabilities` 加 `task.route`；`forwardEvents` 跳过 router 会话）
- Test: `backend/internal/agentd/handler/handler_test.go`
- Test: `backend/internal/agentd/runner/runner_test.go`

**Interfaces:**
- Consumes: Task 2 的 `routerDirectory()`、`IsRouterSession`。
- Produces: 无新导出符号；`Runner` 通过可选接口 `interface{ IsRouterSession(string) bool }` 判断。

- [ ] **Step 1: 写失败测试**

- `handler_test.go` `TestProjectListHidesRouterDirectory`：`projects` 含 `{Canonical: h.routerDirectory()}` 与 `/w/app`，`Handle("project.list")` 只返回 `/w/app`。
- `TestListSessionsHidesRouterDirectory`：fake 的 `sessions` 含 `{ID:"tmp", Directory: h.routerDirectory()}` 与 `{ID:"real", Directory:"/w"}`, `Handle("session.list")` 只返回 `real`。
- `runner_test.go`：在 runner 包内定义一个测试 handler，实现 `Handle`、`PTYEvents`、`ClosePTYs` 与 `IsRouterSession`，对 `"tmp"` 返回 true。用现有的事件转发测试装置断言：`"tmp"` 的事件不产生 frame，普通会话事件正常转发。
- `Capabilities()` 断言含 `"task.route"`（现有 `TestCapabilities` 或新增）。

可选先验证：用真实 opencode 在普通目录建一个会话，确认它是否出现在 `project.list`、删除后是否消失。无论结论如何，本任务的过滤都照做。

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/agentd/handler -run 'TestProjectListHidesRouterDirectory|TestListSessionsHidesRouterDirectory' -v`
Run: `go test ./backend/internal/agentd/runner -run 'TestForwardEvents|TestCapabilities' -v`
Expected: FAIL。

- [ ] **Step 3: 实现**

- `project.list`：`ListProjects` 后用 `filterRouteCandidates(projects, h.routerDirectory())` 再 `rememberProjects`。
- `listSessionsMerged`：追加 session 前，若 `session.Directory` 非空且 `filepath.Clean` 等于 `h.routerDirectory()` 则跳过。
- `runner.Capabilities()`：在 `project.create` 后加 `"task.route"`。
- `forwardEvents`：收到 event 后、组 frame 前：

```go
if filter, ok := r.handler.(interface{ IsRouterSession(string) bool }); ok && filter.IsRouterSession(event.SessionID) {
	continue
}
```

- [ ] **Step 4: 运行确认通过**

Run: `go test ./backend/internal/agentd/handler ./backend/internal/agentd/runner -v`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add backend/internal/agentd/handler backend/internal/agentd/runner/runner.go backend/internal/agentd/runner/runner_test.go
git commit -m "feat(agent): 隐藏内部路由会话并上报 task.route 能力"
```

---

### Task 4: 控制面路由接口

**Files:**
- Create: `backend/internal/controlplane/api/tasks.go`
- Modify: `backend/internal/controlplane/api/api.go`（注册路由）
- Test: `backend/internal/controlplane/api/tasks_test.go`

**Interfaces:**
- Consumes: agent 方法 `task.route`，参数 `{directory, text}`。
- Produces: HTTP `POST /api/tasks/route`，请求 `{node_id, directory, text}`，响应原样透传 agent 结果。

- [ ] **Step 1: 写失败测试**

基于现有 `testEnv`：

```go
func TestRouteTaskForwardsToAgent(t *testing.T) {
	env := newTestEnv(t)
	node, agent, _ := env.addNodeWithCapabilities("n1", []string{"task.route"})
	// 在 agent 侧等待 "task.route" frame，回 {"target":"project","directory":"/w/a","name":"a"}
	// env.do(http.MethodPost, "/api/tasks/route", `{"node_id":"...","directory":"/w","text":"x"}`)
	// 断言 200 与响应 JSON
}
```

再补：
- `TestRouteTaskRejectsRelativeDirectory`：`/w` 换 `w` → 400。
- `TestRouteTaskRequiresCapability`：节点能力只有 `session.create` → 409 `capability_unavailable`。
- `TestRouteTaskRequiresText`：空 `text` → 400。

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/controlplane/api -run 'TestRouteTask' -v`
Expected: FAIL（404 / 未注册）。

- [ ] **Step 3: 实现**

`tasks.go` 照 `handleCreateSession` 的写法：

```go
type routeTaskRequest struct {
	NodeID    string `json:"node_id"`
	Directory string `json:"directory"`
	Text      string `json:"text"`
}

func (a *API) handleRouteTask(w http.ResponseWriter, r *http.Request) {
	// decode；node_id、directory、text 必填；directory 必须 absolute
	// a.allowNode → findNode → supportsMethod(view, "task.route")
	// a.callAgent(ctx, req.NodeID, "task.route", routeTaskParams{Directory: req.Directory, Text: req.Text})
	// writeRawJSON(w, http.StatusOK, result)
}
```

`api.go` 在 `POST /api/sessions` 附近注册：

```go
mux.HandleFunc("POST /api/tasks/route", a.handleRouteTask)
```

错误码沿用：`invalid_request` 400、`not_found` 404、`capability_unavailable` 409、`writeAgentError`。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./backend/internal/controlplane/api -run 'TestRouteTask' -v`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add backend/internal/controlplane/api/tasks.go backend/internal/controlplane/api/tasks_test.go backend/internal/controlplane/api/api.go
git commit -m "feat(controlplane): 增加 POST /api/tasks/route"
```

---

### Task 5: 前端 API 客户端

**Files:**
- Modify: `frontend/packages/api/src/types.ts`
- Modify: `frontend/packages/api/src/client.ts`
- Test: `frontend/packages/api/src/client.test.ts`

**Interfaces:**
- Produces: `type TaskRouteDecision` 与 `ApiClient.routeTask(node: string, directory: string, text: string): Promise<TaskRouteDecision>`。

- [ ] **Step 1: 写失败测试**

`client.test.ts`：

```ts
it("routeTask 提交 node_id/directory/text 并返回判断", async () => {
	// 拦截 POST /api/tasks/route，断言 body
	await expect(api.routeTask("n1", "/w", "补退款接口")).resolves.toEqual({
		target: "project",
		directory: "/w/billing",
		name: "billing",
	});
});
```

- [ ] **Step 2: 运行确认失败**

Run: `cd frontend && pnpm --filter @lework/api exec vitest run src/client.test.ts`
Expected: FAIL，`routeTask is not a function`。

- [ ] **Step 3: 实现**

`types.ts`：

```ts
export type TaskRouteDecision =
	| { target: "inbox" }
	| { target: "project"; directory: string; name: string }
	| { target: "new"; name: string };
```

`client.ts`：接口加方法，实现：

```ts
routeTask: (node, directory, text) =>
	request<TaskRouteDecision>("/api/tasks/route", {
		method: "POST",
		body: JSON.stringify({ node_id: node, directory, text }),
	}),
```

- [ ] **Step 4: 运行确认通过**

Run: `cd frontend && pnpm --filter @lework/api exec vitest run src/client.test.ts`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add frontend/packages/api/src/types.ts frontend/packages/api/src/client.ts frontend/packages/api/src/client.test.ts
git commit -m "feat(api): 增加 routeTask 客户端方法"
```

---

### Task 6: 移动端判断触发条件

**Files:**
- Modify: `frontend/apps/mobile/src/projects/model.ts`
- Test: `frontend/apps/mobile/src/projects/model.test.ts`

**Interfaces:**
- Consumes: 现有 `TaskSelection`、`TaskTarget`。
- Produces:

```ts
export function shouldRouteTask(input: {
	selection: TaskSelection | null;
	target: TaskTarget;
	dirByNode: Record<string, string>;
	engine: string;
	hasCommand: boolean;
	text: string;
}): boolean;
```

- [ ] **Step 1: 写失败测试**

`model.test.ts` 新增 `describe("shouldRouteTask")`：

- 未显式选项目 + 目标是 inbox 目录 + opencode + 有文本 → true
- `selection.projectKey = "p1"`，即使 `target.directory` 等于 inbox 目录 → false
- `target.pendingName` 有值 → false
- `engine = "codex"` → false
- `hasCommand = true` → false
- 文本只有空白 → false
- `target.directory` 是 inbox 目录下的子项目（不等于 inbox 目录）→ false
- `pendingProject` 目标：`shouldRouteTask` 返回 false，且现有 `resolveSelectionTarget` 返回该 pending 目录（覆盖「新建项目后发送失败、重试」路径）

- [ ] **Step 2: 运行确认失败**

Run: `cd frontend && pnpm --filter @lework/mobile exec vitest run src/projects/model.test.ts`
Expected: FAIL。

- [ ] **Step 3: 实现**

按设计 §6.1 实现，全部条件用 `&&`；比较目录前 `replace(/\/+$/, "")`，两边都处理。

- [ ] **Step 4: 运行确认通过**

Run: `cd frontend && pnpm --filter @lework/mobile exec vitest run src/projects/model.test.ts`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add frontend/apps/mobile/src/projects/model.ts frontend/apps/mobile/src/projects/model.test.ts
git commit -m "feat(mobile): 增加任务是否需要自动判断的触发条件"
```

---

### Task 7: 移动端发送流程与确认层

**Files:**
- Modify: `frontend/apps/mobile/app/index.tsx`

**Interfaces:**
- Consumes: Task 5 的 `routeTask`、Task 6 的 `shouldRouteTask`、现有 `sendToProject` / `projects.createProject`。
- Produces: 无新导出；`send` 内部拆出 `sendTo(directory: string)`。

- [ ] **Step 1: 重构发送入口**

把现有 `send` 的发送主体拆成 `sendTo(directory: string)`，保留上传附件、`sendToProject`、清草稿、刷新、跳转逻辑。原 `send` 变成：

```ts
const send = useCallback(async () => {
	// 先做 shouldRouteTask 检查
	// 不判断：await sendTo(target.directory)
	// 判断：setRouting(true); decision = await client.routeTask(...)
	//   inbox / 失败：await sendTo(target.directory)
	//   project/new：setRouteSheet({ decision, name: ... })
}, [...]);
```

- [ ] **Step 2: 确认层 UI**

- 新增状态：`routeSheet: { decision: "project" | "new"; directory?: string; name: string } | null`、`routing`。
- `project`：两项「继续『name』」与「就放我的目录」。
- `new`：项目名可编辑输入框、预览 `<createRoot>/<name>`、「创建并发送」与「就放我的目录」。
- 点发送时 `routing` 为 true，按钮显示 `BrandSpinner`；取消关闭弹层，保留草稿与附件。
- 复用现有 `Modal` 样式（与新建项目弹层一致），不新增组件库。

- [ ] **Step 3: 新建项目与重试**

- `new` 确认：`projects.createProject(nodeID, name)` → `sendTo(created.canonical)`。
- 若 `createProject` 成功但 `sendTo` 失败：`setSelection({ nodeID, projectKey: null, pendingProject: { name, directory: created.canonical } })`，保留草稿；下次发送因 `pendingName` 不再判断，直接发往该目录。
- `createProject` 失败：在弹层里显示错误，保留名字与草稿。

- [ ] **Step 4: 类型检查**

Run: `cd frontend && pnpm --filter @lework/mobile typecheck`
Expected: 无错误。

- [ ] **Step 5: 运行现有单测**

Run: `cd frontend && pnpm --filter @lework/mobile test`
Expected: PASS。

- [ ] **Step 6: 人工验收**

- 从「我的目录」发「今天天气」→ 不弹窗，直接发送。
- 发「给 billing 项目补退款接口」→ 弹确认，选项目后落到项目目录。
- 发「新建一个 notes 项目」→ 弹确认，名字可改，创建后落到新目录。
- 显式选中某个项目再发 → 不弹窗。
- 判断期间断网 → 仍按我的目录发送（或按现有错误提示），草稿不丢。

- [ ] **Step 7: Commit**

```bash
git add frontend/apps/mobile/app/index.tsx
git commit -m "feat(mobile): 发送前自动判断任务归属项目"
```

---

### Task 8: 全量验证

- [ ] **Step 1: Go 格式与静态检查**

```bash
gofmt -s -w .
go vet ./...
go build ./...
```

Expected: 无输出、无错误。

- [ ] **Step 2: Go 测试（CI 口径）**

Run: `go test -p 1 ./...`
Expected: PASS。

- [ ] **Step 3: 前端检查**

```bash
cd frontend && pnpm -r typecheck && pnpm -r test
```

Expected: PASS。

- [ ] **Step 4: 检查工作区**

Run: `git status --short`
Expected: 只有本计划的预期文件；`bundles/`、`webui/dist/` 等 gitignore 内容不出现。

- [ ] **Step 5: Commit（仅当 Step 1 产生格式修正）**

```bash
git status --short
# 只添加 gofmt 改过的文件，不要 git add -A
git add <changed-go-files>
git commit -m "chore: 格式化任务路由改动"
```
