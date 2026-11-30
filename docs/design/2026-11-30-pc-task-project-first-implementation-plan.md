# PC 任务/项目优先页面 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把 PC 的新任务页、项目页和会话页从「节点列表」改成「任务/项目优先」，节点管理只留在 `/nodes`。

**Architecture:** 新增 `NewTaskView` 与 `ProjectView`，把 `Conversation` 的输入区抽成共享 `Composer`；`ControlConsole` 删除 `NodeSidebar`，改用 `SessionSidebar`（项目分组 + 每项目最近 3 条会话）。跨节点会话由 `useWorkspaceSessions` 并发拉取，项目归属/排序/目标解析放在 `control-ui` 的纯函数里并配单测。

**Tech Stack:** TypeScript、React、Next.js、Electron/React Router、vitest、Testing Library、Tailwind、`@lework/api`。

**Spec:** `docs/design/2026-11-30-pc-task-project-first-design.md`

## Global Constraints

- 只改 PC：`frontend/packages/control-ui`、`frontend/apps/web`、`frontend/apps/desktop`、`frontend/apps/control-plane`；不改 `apps/mobile`。
- 不改后端接口；只用现有 `client.listNodes/listProjects/listSessions/createSession/sendPrompt/uploadFile/getOverview/...`。
- 节点列表只出现在 `/nodes`；任务页、项目页、会话侧栏不得出现节点列表。
- 跨节点会话一律用 `nodeID + session.id` 标识，禁止只用 session id 做 key。
- `ControlConsole` 仍是唯一的会话/消息/审批/Diff/文件/终端实现。
- 发送新任务顺序固定：先上传全部附件 → `createSession` → `sendPrompt`；任一步失败不得留下空会话。
- 不新增依赖；使用仓库已有的 `@lework/ui` 组件与 `lucide-react` 图标。
- 路由只用 `consoleRoutes`；不新增路由。
- 中文 UI 文案；代码注释用中文；commit 用约定式中文消息。
- 测试命令均在 `frontend/` 下执行。

## Review Focus

1. 目录不在任何项目里时，新建的会话必须出现在侧栏「未分组」，不能消失。
2. 两个节点存在相同 session id 时，选中态、状态底色、待审批徽标必须按 `nodeID + sessionID` 区分。
3. 附件上传失败时不得创建会话；草稿与附件保留，重试复用同一个 idempotency key。
4. 节点离线或没有 workspace root 时，输入框禁用并说明原因，不能静默失败。
5. `projectID === "global"` 的多个无提交仓库必须按最深 canonical 归属，不能混成一个项目。

---

### Task 0: 提交设计与计划

**Files:**
- Create: `docs/design/2026-11-30-pc-task-project-first-design.md`（已存在）
- Create: `docs/design/2026-11-30-pc-task-project-first-implementation-plan.md`（本文件）

- [ ] **Step 1: Commit docs**

```bash
git add docs/design/2026-11-30-pc-task-project-first-design.md docs/design/2026-11-30-pc-task-project-first-implementation-plan.md
git commit -m "docs: 增加 PC 任务与项目优先页面设计"
```

---

### Task 1: 项目/会话纯逻辑

**Files:**
- Create: `frontend/packages/control-ui/src/projects/model.ts`
- Test: `frontend/packages/control-ui/src/projects/model.test.ts`

**Interfaces:**
- Consumes: `NodeView`、`ProjectSummary`、`Session` from `../types`（即 `@lework/api`）。
- Produces:
  - `export interface SessionRef { nodeID: string; session: Session }`
  - `export function projectDisplayName(project: Pick<ProjectSummary, "canonical" | "alias">): string`
  - `export function projectDirectoryOnNode(project: ProjectSummary, nodeID: string): string`
  - `export function projectsOnNode(projects: ProjectSummary[], nodeID: string): ProjectSummary[]`
  - `export function nodeCanCreateSession(node: Pick<NodeView, "connected" | "capabilities">): boolean`
  - `export function isPathPrefix(prefix: string, path: string): boolean`
  - `export function sessionMatchesProject(session: Session, projectKey: string, canonical: string): boolean`
  - `export function selectProjectSessions(refs: SessionRef[], projectKey: string, canonical: string): SessionRef[]`
  - `export function sortSessionsByActivity<T extends { session: Session }>(refs: T[]): T[]`
  - `export function findProjectForSession(session: Session, projects: ProjectSummary[]): ProjectSummary | null`
  - `export function resolveDefaultProject(projects: ProjectSummary[], nodeID: string, directory: string): ProjectSummary | null`
  - `export function projectNameError(name: string): string | null`
  - `export function sessionKey(nodeID: string, sessionID: string): string`

- [ ] **Step 1: Write the failing test**

```ts
// frontend/packages/control-ui/src/projects/model.test.ts
import { describe, expect, it } from "vitest";
import type { ProjectSummary, Session } from "../types";
import {
	findProjectForSession,
	isPathPrefix,
	nodeCanCreateSession,
	projectDirectoryOnNode,
	projectDisplayName,
	projectNameError,
	projectsOnNode,
	resolveDefaultProject,
	sessionKey,
	sessionMatchesProject,
	sortSessionsByActivity,
} from "./model";

function project(overrides: Partial<ProjectSummary> = {}): ProjectSummary {
	return {
		key: "proj-a",
		id: "proj-a",
		canonical: "/work/a",
		nodes: [{ node_id: "node-1", online: true, last_seen: "" }],
		last_seen: "2026-11-30T00:00:00Z",
		...overrides,
	};
}

function session(overrides: Partial<Session> = {}): Session {
	return { id: "s1", directory: "/work/a", projectID: "proj-a", updatedAt: "2026-11-30T00:00:00Z", ...overrides };
}

describe("projects/model", () => {
	it("别名优先，否则取 canonical 末段", () => {
		expect(projectDisplayName({ canonical: "/work/demo", alias: " 演示 " })).toBe("演示");
		expect(projectDisplayName({ canonical: "/work/demo/" })).toBe("demo");
	});

	it("按 / 分段判断前缀，不把 /w/rep 当成 /w/repo", () => {
		expect(isPathPrefix("/w/repo", "/w/repo/src")).toBe(true);
		expect(isPathPrefix("/w/repo", "/w/repo")).toBe(true);
		expect(isPathPrefix("/w/rep", "/w/repo")).toBe(false);
	});

	it("不同节点使用各自的 canonical", () => {
		const p = project({
			nodes: [
				{ node_id: "node-1", online: true, last_seen: "", canonical: "/box/a" },
				{ node_id: "node-2", online: true, last_seen: "", canonical: "/other/a" },
			],
		});
		expect(projectDirectoryOnNode(p, "node-1")).toBe("/box/a");
		expect(projectDirectoryOnNode(p, "missing")).toBe("/work/a");
	});

	it("global 项目用目录归属，普通项目用 projectID", () => {
		expect(sessionMatchesProject(session(), "proj-a", "/work/a")).toBe(true);
		expect(sessionMatchesProject(session({ projectID: "other" }), "proj-a", "/work/a")).toBe(false);
		const g = session({ projectID: "global", directory: "/work/a/src" });
		expect(sessionMatchesProject(g, "global:/work/a", "/work/a")).toBe(true);
		expect(sessionMatchesProject(g, "global:/work/a", "/work/b")).toBe(false);
	});

	it("项目按会话活动时间倒序，缺失时间排末尾", () => {
		const rows = [
			{ nodeID: "n", session: session({ id: "old", updatedAt: "2026-11-01T00:00:00Z" }) },
			{ nodeID: "n", session: session({ id: "unknown", updatedAt: undefined }) },
			{ nodeID: "n", session: session({ id: "new", updatedAt: "2026-11-30T00:00:00Z" }) },
		];
		expect(sortSessionsByActivity(rows).map((row) => row.session.id)).toEqual(["new", "old", "unknown"]);
	});

	it("解析目录所在的最深项目；没有则返回 null", () => {
		const outer = project({ key: "outer", id: "outer", canonical: "/work" });
		const inner = project({ key: "inner", id: "inner", canonical: "/work/repo" });
		expect(resolveDefaultProject([outer, inner], "node-1", "/work/repo/src")?.key).toBe("inner");
		expect(resolveDefaultProject([outer, inner], "node-1", "/elsewhere")).toBeNull();
	});

	it("findProjectForSession 选最深匹配", () => {
		const outer = project({ key: "outer", canonical: "/work" });
		const inner = project({ key: "inner", canonical: "/work/repo" });
		expect(findProjectForSession(session({ directory: "/work/repo/src", projectID: "inner" }), [outer, inner])?.key).toBe(
			"inner",
		);
	});

	it("离线或缺能力时不能新建", () => {
		expect(nodeCanCreateSession({ connected: false })).toBe(false);
		expect(nodeCanCreateSession({ connected: true })).toBe(true);
		expect(nodeCanCreateSession({ connected: true, capabilities: ["session.create"] })).toBe(true);
		expect(nodeCanCreateSession({ connected: true, capabilities: ["session.show"] })).toBe(false);
	});

	it("项目名校验拒绝路径分隔符与控制字符", () => {
		expect(projectNameError("demo")).toBeNull();
		expect(projectNameError("a/b")).not.toBeNull();
		expect(projectNameError("..")).not.toBeNull();
		expect(projectNameError(".")).not.toBeNull();
		expect(projectNameError(".hidden")).not.toBeNull();
		expect(projectNameError("x".repeat(65))).not.toBeNull();
	});

	it("projectsOnNode 只保留出现在该节点的项目", () => {
		const onNode = project({ key: "on", nodes: [{ node_id: "node-1", online: true, last_seen: "" }] });
		const offNode = project({ key: "off", nodes: [{ node_id: "node-2", online: true, last_seen: "" }] });
		expect(projectsOnNode([onNode, offNode], "node-1").map((p) => p.key)).toEqual(["on"]);
	});

	it("sessionKey 区分节点", () => {
		expect(sessionKey("n1", "s1")).not.toBe(sessionKey("n2", "s1"));
	});
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `pnpm --filter @lework/control-ui exec vitest run src/projects/model.test.ts`
Expected: FAIL，报找不到 `./model`。

- [ ] **Step 3: Implement `src/projects/model.ts`**

实现上面 Interfaces 中的函数。规则：

- `isPathPrefix` 先去掉尾部 `/`，`/w/repo` 与 `/w/repo/src` 匹配，`/w/rep` 不匹配。
- `sessionMatchesProject`：有 `projectID` 时，若 `projectKey` 以 `global:` 开头，要求 `projectID === "global"` 且目录在 canonical 下；否则比较 `projectID === projectKey`。没有 `projectID` 时退回目录前缀。
- `selectProjectSessions` = `refs.filter((ref) => sessionMatchesProject(ref.session, projectKey, canonical))`。
- `findProjectForSession` 取匹配项目里 canonical 最长的一个（与移动端 `findProjectForSession` 一致）。
- `resolveDefaultProject` 只在项目出现在 `nodeID` 上时参与，返回 canonical 最长且包含 `directory` 的项目。
- `projectNameError` 复制移动端 `frontend/apps/mobile/src/projects/model.ts` 的 `projectNameError` 规则与中文文案。
- `sessionKey` 返回 `${nodeID}:${sessionID}`。

- [ ] **Step 4: Run test to verify it passes**

Run: `pnpm --filter @lework/control-ui exec vitest run src/projects/model.test.ts`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add frontend/packages/control-ui/src/projects/model.ts frontend/packages/control-ui/src/projects/model.test.ts
git commit -m "feat(control-ui): 增加项目与会话归属纯逻辑"
```

---

### Task 2: 侧栏分组纯逻辑

**Files:**
- Create: `frontend/packages/control-ui/src/sidebar/model.ts`
- Test: `frontend/packages/control-ui/src/sidebar/model.test.ts`

**Interfaces:**
- Consumes: Task 1 的 `SessionRef`、`selectProjectSessions`、`sortSessionsByActivity`；`ProjectSummary`、`SessionState`。
- Produces:
  - `export const RECENT_SESSION_LIMIT = 3`
  - `export interface SidebarGroup { project: ProjectSummary; recent: SessionRef[]; total: number; lastActivityAt: number }`
  - `export interface UngroupedSessions { recent: SessionRef[]; total: number; lastActivityAt: number }`
  - `export interface SidebarGroups { groups: SidebarGroup[]; ungrouped: UngroupedSessions | null }`
  - `export function buildSidebarGroups(projects: ProjectSummary[], sessions: SessionRef[], onlineNodeIDs: string[], stateOf?: (nodeID: string, sessionID: string) => SessionState | undefined): SidebarGroups`
  - `export function formatRelativeTime(value: string | number | undefined, now?: number): string`

- [ ] **Step 1: Write the failing test**

```ts
// frontend/packages/control-ui/src/sidebar/model.test.ts
import { describe, expect, it } from "vitest";
import type { ProjectSummary, Session } from "../types";
import { RECENT_SESSION_LIMIT, buildSidebarGroups, formatRelativeTime } from "./model";

function project(key: string, canonical: string, nodeID = "node-1"): ProjectSummary {
	return {
		key,
		id: key,
		canonical,
		nodes: [{ node_id: nodeID, online: true, last_seen: "" }],
		last_seen: "2026-11-01T00:00:00Z",
	};
}

function ref(nodeID: string, id: string, at: string, directory = "/work/a"): { nodeID: string; session: Session } {
	return { nodeID, session: { id, title: id, projectID: "proj-a", directory, updatedAt: at } };
}

describe("buildSidebarGroups", () => {
	it("每个项目最多 3 条，仍统计总数", () => {
		const rows = ["s1", "s2", "s3", "s4"].map((id) => ref("node-1", id, `2026-11-30T0${id[1]}:00:00Z`));
		const result = buildSidebarGroups([project("proj-a", "/work/a")], rows, ["node-1"]);
		expect(result.groups[0].recent).toHaveLength(RECENT_SESSION_LIMIT);
		expect(result.groups[0].total).toBe(4);
	});

	it("等待审批的会话优先占名额", () => {
		const rows = [
			ref("node-1", "s1", "2026-11-30T01:00:00Z"),
			ref("node-1", "s2", "2026-11-30T02:00:00Z"),
			ref("node-1", "s3", "2026-11-30T03:00:00Z"),
			ref("node-1", "s4", "2026-11-30T04:00:00Z"),
		];
		const result = buildSidebarGroups([project("proj-a", "/work/a")], rows, ["node-1"], (_n, id) =>
			id === "s1" ? "waiting_permission" : "idle",
		);
		expect(result.groups[0].recent[0].session.id).toBe("s1");
	});

	it("离线节点的会话不出现", () => {
		const rows = [ref("node-1", "on", "2026-11-30T01:00:00Z"), ref("node-2", "off", "2026-11-30T02:00:00Z")];
		const p = project("proj-a", "/work/a");
		p.nodes = [
			{ node_id: "node-1", online: true, last_seen: "" },
			{ node_id: "node-2", online: false, last_seen: "" },
		];
		const result = buildSidebarGroups([p], rows, ["node-1"]);
		expect(result.groups[0].recent.map((row) => row.session.id)).toEqual(["on"]);
		expect(result.ungrouped).toBeNull();
	});

	it("不归属任何项目的会话进入未分组", () => {
		// 没有 projectID，目录也不在项目 canonical 下：模拟「我的目录」在项目外的会话。
		const loose: { nodeID: string; session: Session } = {
			nodeID: "node-1",
			session: { id: "loose", title: "loose", directory: "/tmp/loose", updatedAt: "2026-11-30T01:00:00Z" },
		};
		const result = buildSidebarGroups([project("proj-a", "/work/a")], [loose], ["node-1"]);
		expect(result.ungrouped?.recent.map((row) => row.session.id)).toEqual(["loose"]);
	});

	it("项目按组内最新活动倒序", () => {
		const a = project("a", "/work/a");
		const b = project("b", "/work/b");
		const rows = [
			{ nodeID: "node-1", session: { id: "a1", projectID: "a", directory: "/work/a", updatedAt: "2026-11-01T00:00:00Z" } },
			{ nodeID: "node-1", session: { id: "b1", projectID: "b", directory: "/work/b", updatedAt: "2026-11-30T00:00:00Z" } },
		];
		expect(buildSidebarGroups([a, b], rows, ["node-1"]).groups.map((group) => group.project.key)).toEqual(["b", "a"]);
	});

	it("相对时间覆盖刚刚/分钟/小时/天", () => {
		const now = Date.parse("2026-11-30T12:00:00Z");
		expect(formatRelativeTime("2026-11-30T11:59:30Z", now)).toBe("刚刚");
		expect(formatRelativeTime("2026-11-30T11:30:00Z", now)).toBe("30 分钟前");
		expect(formatRelativeTime("2026-11-30T10:00:00Z", now)).toBe("2 小时前");
		expect(formatRelativeTime("2026-11-28T12:00:00Z", now)).toBe("2 天前");
		expect(formatRelativeTime(undefined, now)).toBe("");
	});
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `pnpm --filter @lework/control-ui exec vitest run src/sidebar/model.test.ts`
Expected: FAIL，找不到 `./model`。

- [ ] **Step 3: Implement `src/sidebar/model.ts`**

规则：

- 只考虑 `onlineNodeIDs` 里、且节点属于该项目 `project.nodes` 的会话（与移动端一致；否则同一 canonical 但未关联的节点会被混进来）。
- 每个项目先用 `selectProjectSessions` 过滤，再 `sortSessionsByActivity`；`recent` 先把 `stateOf(...) === "waiting_permission"` 的会话提到前面再截断到 3 条（等待审批优先占名额）。
- 组内 `lastActivityAt` 取全组最大 `updatedAt`，不是 `recent[0]`。
- 组排序按 `lastActivityAt` 倒序；相同保持项目输入顺序。
- `ungrouped` 必须是分组的补集：把每个项目实际选中的会话 key（`nodeID + session.id`）收进集合，其余在线会话进入 `ungrouped`；这样「项目节点索引不完整」时会话也不会同时从项目和未分组消失。按活动时间倒序、最多 3 条，等待审批同样优先占名额。
- `formatRelativeTime` 复制移动端 `frontend/apps/mobile/src/sidebar/model.ts` 的同名函数。

- [ ] **Step 4: Run test to verify it passes**

Run: `pnpm --filter @lework/control-ui exec vitest run src/sidebar/model.test.ts`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add frontend/packages/control-ui/src/sidebar/model.ts frontend/packages/control-ui/src/sidebar/model.test.ts
git commit -m "feat(control-ui): 增加项目会话侧栏分组逻辑"
```

---

### Task 3: 跨节点会话拉取

**Files:**
- Create: `frontend/packages/control-ui/src/sessions/use-workspace-sessions.ts`
- Test: `frontend/packages/control-ui/src/sessions/use-workspace-sessions.test.ts`

**Interfaces:**
- Consumes: `ApiClient` from `../types`；Task 1 的 `SessionRef`。
- Produces:
  - `export interface WorkspaceSessionsResult { sessions: SessionRef[]; error: string | null }`
  - `export async function fetchWorkspaceSessions(client: ApiClient, nodeIDs: string[]): Promise<WorkspaceSessionsResult>`
  - `export interface WorkspaceSessionsState extends WorkspaceSessionsResult { loading: boolean; refresh: () => void }`
  - `export function useWorkspaceSessions(client: ApiClient, nodeIDs: string[]): WorkspaceSessionsState`

- [ ] **Step 1: Write the failing test**

```ts
// frontend/packages/control-ui/src/sessions/use-workspace-sessions.test.ts
import { describe, expect, it, vi } from "vitest";
import type { ApiClient } from "../types";
import { fetchWorkspaceSessions } from "./use-workspace-sessions";

function client(listSessions: (node: string) => Promise<unknown>): ApiClient {
	return { listSessions } as unknown as ApiClient;
}

describe("fetchWorkspaceSessions", () => {
	it("单节点失败只跳过该节点", async () => {
		const listSessions = vi.fn(async (node: string) => {
			if (node === "bad") throw new Error("offline");
			return [{ id: `s-${node}` }];
		});
		const result = await fetchWorkspaceSessions(client(listSessions), ["ok", "bad"]);
		expect(result.error).toBeNull();
		expect(result.sessions.map((ref) => ref.session.id)).toEqual(["s-ok"]);
	});

	it("全部失败才报错", async () => {
		const result = await fetchWorkspaceSessions(
			client(async () => {
				throw new Error("offline");
			}),
			["a", "b"],
		);
		expect(result.sessions).toEqual([]);
		expect(result.error).toBe("无法读取节点会话");
	});

	it("没有节点时不发请求", async () => {
		const listSessions = vi.fn();
		const result = await fetchWorkspaceSessions(client(listSessions), []);
		expect(listSessions).not.toHaveBeenCalled();
		expect(result).toEqual({ sessions: [], error: null });
	});
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `pnpm --filter @lework/control-ui exec vitest run src/sessions/use-workspace-sessions.test.ts`
Expected: FAIL，找不到模块。

- [ ] **Step 3: Implement `src/sessions/use-workspace-sessions.ts`**

- `fetchWorkspaceSessions` 用 `Promise.allSettled` 并发 `client.listSessions(nodeID)`；成功的展平成 `{ nodeID, session }`；`okCount === 0 && nodeIDs.length > 0` 时 `error = "无法读取节点会话"`。
- `useWorkspaceSessions` 内部维护 `token`，在 `nodeIDs.join(",")` 或 token 变化时调用 fetch；返回 `loading`、`sessions`、`error`、`refresh`。

- [ ] **Step 4: Run test to verify it passes**

Run: `pnpm --filter @lework/control-ui exec vitest run src/sessions/use-workspace-sessions.test.ts`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add frontend/packages/control-ui/src/sessions/use-workspace-sessions.ts frontend/packages/control-ui/src/sessions/use-workspace-sessions.test.ts
git commit -m "feat(control-ui): 并发拉取跨节点会话"
```

---

### Task 4: 抽出共享 `Composer`

**Files:**
- Create: `frontend/packages/control-ui/src/components/composer.tsx`
- Create: `frontend/packages/control-ui/src/components/composer.test.tsx`
- Modify: `frontend/packages/control-ui/src/components/conversation.tsx`

**Interfaces:**
- Produces:
  - `export interface ComposerProps { onSend: (text: string, files: File[]) => Promise<void>; disabled?: boolean; disabledReason?: string; placeholder?: string; sendLabel?: string; textareaLabel?: string; resetKey?: string; onInterrupt?: () => void | Promise<void>; interrupting?: boolean; nodeConnected?: boolean; streamConnected?: boolean; autoFocus?: boolean }`
  - `export function Composer(props: ComposerProps): React.ReactElement`
- `Conversation` 继续接收原有 props，不改变外部签名。

- [ ] **Step 1: Write the failing test**

```tsx
// frontend/packages/control-ui/src/components/composer.test.tsx
// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Composer } from "./composer";

afterEach(cleanup);

describe("Composer", () => {
	it("只有附件也能发送", async () => {
		const onSend = vi.fn(async () => undefined);
		render(<Composer onSend={onSend} nodeConnected streamConnected />);
		const file = new File(["abc"], "a.txt");
		fireEvent.change(screen.getByTestId("attachment-input"), { target: { files: [file] } });
		fireEvent.click(screen.getByLabelText("Send prompt"));
		await Promise.resolve();
		expect(onSend).toHaveBeenCalledWith("", [file]);
	});

	it("切换 resetKey 清空附件", () => {
		const view = render(<Composer onSend={async () => undefined} resetKey="s1" />);
		const file = new File(["abc"], "a.txt");
		fireEvent.change(screen.getByTestId("attachment-input"), { target: { files: [file] } });
		expect(screen.getByText("a.txt")).toBeTruthy();
		view.rerender(<Composer onSend={async () => undefined} resetKey="s2" />);
		expect(screen.queryByText("a.txt")).toBeNull();
	});

	it("提供 Interrupt 时渲染按钮并回调", async () => {
		const onInterrupt = vi.fn();
		render(<Composer onSend={async () => undefined} onInterrupt={onInterrupt} nodeConnected />);
		fireEvent.click(screen.getByText("Interrupt"));
		await Promise.resolve();
		expect(onInterrupt).toHaveBeenCalledOnce();
	});

	it("离线时显示原因并禁用发送", () => {
		render(<Composer onSend={async () => undefined} nodeConnected={false} />);
		expect(screen.getByText("Node offline — cannot send")).toBeTruthy();
	});
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `pnpm --filter @lework/control-ui exec vitest run src/components/composer.test.tsx`
Expected: FAIL，找不到 `./composer`。

- [ ] **Step 3: Implement `Composer` 并改造 `Conversation`**

- 把 `conversation.tsx` 中输入区（`fileInputRef`、`files`、`text`、`error`、`submit`、附件 chips、Textarea、按钮行）移动到 `composer.tsx`。
- 保留 `data-testid="attachment-input"`、`aria-label="Send prompt"`、`aria-label="Attach files"`、`placeholder="Ask OpenCode to build, explain, or fix something…"`、`Interrupt` 文案。
- `sendLabel`、`textareaLabel` 分别覆盖发送按钮与输入框的 `aria-label`，缺省仍是 `"Send prompt"` 与输入框原标签；`NewTaskView` / `ProjectView` 传「发送任务」「任务内容」，会话页不传以保持现有语义。
- 统一 `const blocked = disabled || nodeConnected === false;`：`blocked` 时禁用 Textarea、附件按钮、发送按钮；提示文案优先 `disabledReason`，其次 `nodeConnected === false` 时的 `"Node offline — cannot send"`，再次 `streamConnected === false` 的暂停提示，否则显示 Enter 提示（`streamConnected` 缺省视为不适用，不显示暂停）。
- `onInterrupt` 不存在时不渲染 Interrupt；存在时 `disabled={interrupting || blocked}`。
- `resetKey` 变化时只清附件，不清文本。
- `onSend` 成功才清空文本和附件；失败显示错误并保留。
- `Composer` 自己维护 `sending`（`await onSend` 期间禁用）；`Conversation` 接口保留 `sending` prop 以兼容 `SessionPanel`，但不再解构使用它（`noUnusedLocals` 会报未使用的解构变量）。
- `Conversation` 删除上述本地状态，改为在底部容器中放：

```tsx
<Composer
  onSend={onSend}
  resetKey={sessionID}
  onInterrupt={onInterrupt}
  interrupting={interrupting}
  nodeConnected={nodeConnected}
  streamConnected={streamConnected}
/>
```

- 附件/表单卡片仍放在 `Composer` 上方。

- [ ] **Step 4: Run tests to verify they pass**

Run: `pnpm --filter @lework/control-ui exec vitest run src/components/composer.test.tsx src/components/conversation.test.tsx`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add frontend/packages/control-ui/src/components/composer.tsx frontend/packages/control-ui/src/components/composer.test.tsx frontend/packages/control-ui/src/components/conversation.tsx
git commit -m "refactor(control-ui): 抽出共享输入框"
```

---

### Task 5: `SessionSidebar`

**Files:**
- Create: `frontend/packages/control-ui/src/components/session-sidebar.tsx`
- Create: `frontend/packages/control-ui/src/components/session-sidebar.test.tsx`

**Interfaces:**
- Consumes: Task 1 `SessionRef`、`sessionKey`、`projectDisplayName`；Task 2 `buildSidebarGroups`、`formatRelativeTime`；`NodeView`、`ProjectSummary`、`SessionState`；`nodeColorStyle`、`sessionStateClass`、`engineLabel`、`sessionEngine`。
- Produces:

```ts
export interface SessionSidebarProps {
	projects: ProjectSummary[];
	sessions: SessionRef[];
	nodes: NodeView[];
	selectedNodeID: string | null;
	selectedSessionID: string | null;
	onSelectSession: (nodeID: string, sessionID: string) => void;
	onNewTask?: () => void;
	onOpenProject?: (projectKey: string) => void;
	loading: boolean;
	error: string | null;
	stateOf: (nodeID: string, sessionID: string) => SessionState | undefined;
	pendingOf: (nodeID: string, sessionID: string) => number;
	onRefresh: () => void;
}
export function SessionSidebar(props: SessionSidebarProps): React.ReactElement
```

- [ ] **Step 1: Write the failing test**

```tsx
// frontend/packages/control-ui/src/components/session-sidebar.test.tsx
// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { NodeView, ProjectSummary, Session } from "../types";
import { SessionSidebar } from "./session-sidebar";

afterEach(cleanup);

const nodes: NodeView[] = [
	{ id: "n1", name: "本机", os: "linux", arch: "x64", agent_version: "1", capabilities: [], connected: true, last_seen: "" },
	{ id: "n2", name: "远端", os: "linux", arch: "x64", agent_version: "1", capabilities: [], connected: true, last_seen: "" },
];
const project: ProjectSummary = {
	key: "p1",
	id: "p1",
	canonical: "/work/demo",
	nodes: [
		{ node_id: "n1", online: true, last_seen: "" },
		{ node_id: "n2", online: true, last_seen: "" },
	],
	last_seen: "",
};
const sessions = [
	{ nodeID: "n1", session: { id: "s1", title: "修复登录", projectID: "p1", directory: "/work/demo", updatedAt: "2026-11-30T12:00:00Z" } as Session },
	{ nodeID: "n2", session: { id: "s1", title: "另一台同名会话", projectID: "p1", directory: "/work/demo", updatedAt: "2026-11-30T11:00:00Z" } as Session },
	{ nodeID: "n1", session: { id: "loose", title: "临时会话", directory: "/tmp/x", updatedAt: "2026-11-30T10:00:00Z" } as Session },
];

function sidebar(overrides: Partial<React.ComponentProps<typeof SessionSidebar>> = {}) {
	return (
		<SessionSidebar
			projects={[project]}
			sessions={sessions}
			nodes={nodes}
			selectedNodeID="n1"
			selectedSessionID="s1"
			onSelectSession={vi.fn()}
			onNewTask={vi.fn()}
			onOpenProject={vi.fn()}
			loading={false}
			error={null}
			stateOf={() => "idle"}
			pendingOf={() => 0}
			onRefresh={vi.fn()}
			{...overrides}
		/>
	);
}

describe("SessionSidebar", () => {
	it("按项目分组并显示未分组会话", () => {
		render(sidebar());
		expect(screen.getByText("demo")).toBeTruthy();
		expect(screen.getByText("未分组")).toBeTruthy();
		expect(screen.getByText("临时会话")).toBeTruthy();
	});

	it("点击会话带上节点，避免同名会话串台", () => {
		const onSelectSession = vi.fn();
		render(sidebar({ onSelectSession }));
		fireEvent.click(screen.getByText("另一台同名会话"));
		expect(onSelectSession).toHaveBeenCalledWith("n2", "s1");
	});

	it("新任务与项目链接走宿主回调", () => {
		const onNewTask = vi.fn();
		const onOpenProject = vi.fn();
		render(sidebar({ onNewTask, onOpenProject }));
		fireEvent.click(screen.getByText("＋ 新任务"));
		fireEvent.click(screen.getByText("demo"));
		expect(onNewTask).toHaveBeenCalledOnce();
		expect(onOpenProject).toHaveBeenCalledWith("p1");
	});

	it("没有会话时显示空状态", () => {
		render(sidebar({ sessions: [] }));
		expect(screen.getByText(/还没有会话/)).toBeTruthy();
	});
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `pnpm --filter @lework/control-ui exec vitest run src/components/session-sidebar.test.tsx`
Expected: FAIL，找不到 `./session-sidebar`。

- [ ] **Step 3: Implement `SessionSidebar`**

- 用 `buildSidebarGroups(projects, sessions, nodes.filter((n) => n.connected).map((n) => n.id), stateOf)` 得到分组。
- 只渲染 `total > 0` 的项目组；全部为空且无未分组时显示空状态。
- 顶部：「会话」标题、刷新按钮、`＋ 新任务`（`onNewTask` 存在时）。
- 每组：项目名按钮（`onOpenProject` 存在时可点）；`recent` 行；`total > recent.length` 时显示「查看全部」。
- 行：标题、节点色点/名、`engineLabel(sessionEngine(session))`、`formatRelativeTime(session.updatedAt)`、`sessionStateClass`、`pendingOf > 0` 徽标。
- 选中态用 `sessionKey(nodeID, session.id)` 与当前选中比较。
- `ungrouped` 存在时渲染「未分组」组。
- 空状态文案「还没有会话，点「新任务」开始」。

- [ ] **Step 4: Run test to verify it passes**

Run: `pnpm --filter @lework/control-ui exec vitest run src/components/session-sidebar.test.tsx`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add frontend/packages/control-ui/src/components/session-sidebar.tsx frontend/packages/control-ui/src/components/session-sidebar.test.tsx
git commit -m "feat(control-ui): 增加项目会话侧栏"
```

---

### Task 6: 新建会话并发送

**Files:**
- Create: `frontend/packages/control-ui/src/sessions/create-and-send.ts`
- Test: `frontend/packages/control-ui/src/sessions/create-and-send.test.ts`

**Interfaces:**
- Consumes: `ApiClient`、`Session`、`attachmentNote`、`Engine`。
- Produces:
  - `export interface CreateAndSendInput { nodeID: string; directory: string; text: string; files: File[]; idempotencyKey: string; engine?: Engine }`
  - `export async function createSessionAndSend(client: ApiClient, input: CreateAndSendInput): Promise<Session>`

- [ ] **Step 1: Write the failing test**

```ts
// frontend/packages/control-ui/src/sessions/create-and-send.test.ts
import { describe, expect, it, vi } from "vitest";
import type { ApiClient } from "../types";
import { createSessionAndSend } from "./create-and-send";

function input(overrides: Partial<Parameters<typeof createSessionAndSend>[1]> = {}) {
	return {
		nodeID: "n1",
		directory: "/work/demo",
		text: "修复登录",
		files: [new File(["abc"], "a.txt")],
		idempotencyKey: "key-1",
		...overrides,
	};
}

describe("createSessionAndSend", () => {
	it("先上传附件，再建会话，最后发 prompt", async () => {
		const calls: string[] = [];
		const client = {
			uploadFile: vi.fn(async () => {
				calls.push("upload");
				return { path: "a.txt" };
			}),
			createSession: vi.fn(async () => {
				calls.push("create");
				return { id: "s1", directory: "/work/demo" };
			}),
			sendPrompt: vi.fn(async () => {
				calls.push("send");
				return "ok";
			}),
		} as unknown as ApiClient;

		const session = await createSessionAndSend(client, input());

		expect(calls).toEqual(["upload", "create", "send"]);
		expect(client.createSession).toHaveBeenCalledWith("n1", "/work/demo", undefined);
		expect(client.sendPrompt).toHaveBeenCalledWith("n1", "s1", expect.stringContaining("a.txt"), "key-1");
		expect(session.id).toBe("s1");
	});

	it("上传失败时不建会话", async () => {
		const client = {
			uploadFile: vi.fn(async () => {
				throw new Error("upload failed");
			}),
			createSession: vi.fn(),
			sendPrompt: vi.fn(),
		} as unknown as ApiClient;

		await expect(createSessionAndSend(client, input())).rejects.toThrow("upload failed");
		expect(client.createSession).not.toHaveBeenCalled();
	});

	it("传了引擎就透传", async () => {
		const client = {
			uploadFile: vi.fn(async () => ({ path: "a.txt" })),
			createSession: vi.fn(async () => ({ id: "s1" })),
			sendPrompt: vi.fn(async () => "ok"),
		} as unknown as ApiClient;

		await createSessionAndSend(client, input({ files: [], engine: "codex" }));
		expect(client.createSession).toHaveBeenCalledWith("n1", "/work/demo", "codex");
	});
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `pnpm --filter @lework/control-ui exec vitest run src/sessions/create-and-send.test.ts`
Expected: FAIL，找不到模块。

- [ ] **Step 3: Implement `createSessionAndSend`**

文件顶部：`import { attachmentNote, type ApiClient, type Session } from "@lework/api";` 与 `import type { Engine } from "../engines";`，并导出 `CreateAndSendInput`。

```ts
export async function createSessionAndSend(client: ApiClient, input: CreateAndSendInput): Promise<Session> {
	const paths: string[] = [];
	for (const file of input.files) {
		const form = new FormData();
		form.append("file", file);
		const uploaded = await client.uploadFile(input.nodeID, input.directory, form);
		paths.push(uploaded.path);
	}
	const session = await client.createSession(input.nodeID, input.directory, input.engine);
	await client.sendPrompt(input.nodeID, session.id, input.text + attachmentNote(paths), input.idempotencyKey);
	return session;
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `pnpm --filter @lework/control-ui exec vitest run src/sessions/create-and-send.test.ts`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add frontend/packages/control-ui/src/sessions/create-and-send.ts frontend/packages/control-ui/src/sessions/create-and-send.test.ts
git commit -m "feat(control-ui): 新建会话并发送任务"
```

---

### Task 7: `NewTaskView`

**Files:**
- Create: `frontend/packages/control-ui/src/console-app/control-plane/new-task-view.tsx`
- Test: `frontend/packages/control-ui/src/console-app/control-plane/new-task-view.test.tsx`

**Interfaces:**
- Consumes: Task 1/2/3/4/6；`useControlApi`；`availableEngines`、`engineLabel`；`formatRelativeTime`、`findProjectForSession`、`resolveDefaultProject`、`projectDirectoryOnNode`、`projectsOnNode`、`nodeCanCreateSession`；`useWorkspaceSessions`；`createSessionAndSend`；`Composer`。
- Produces:
  - `export interface NewTaskViewProps { onOpenSession: (nodeID: string, sessionID: string) => void }`
  - `export function NewTaskView(props: NewTaskViewProps): React.ReactElement`

- [ ] **Step 1: Write the failing test**

```tsx
// frontend/packages/control-ui/src/console-app/control-plane/new-task-view.test.tsx
// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { NewTaskView } from "./new-task-view";

const { mockClient } = vi.hoisted(() => ({
	mockClient: {
		listNodes: vi.fn(),
		listProjects: vi.fn(),
		listSessions: vi.fn(),
		getOverview: vi.fn(),
		createSession: vi.fn(),
		sendPrompt: vi.fn(),
		uploadFile: vi.fn(),
		createProject: vi.fn(),
	},
}));

vi.mock("../../context", () => ({ useControlApi: () => ({ client: mockClient }) }));

beforeEach(() => {
	mockClient.listNodes.mockResolvedValue([
		{ id: "n1", name: "本机", connected: true, capabilities: [], workspace_roots: ["/work/demo"] },
	]);
	mockClient.listProjects.mockResolvedValue([
		{ key: "p1", id: "p1", canonical: "/work/demo", alias: "演示", nodes: [{ node_id: "n1", online: true, last_seen: "" }], last_seen: "" },
	]);
	mockClient.listSessions.mockResolvedValue([]);
	mockClient.getOverview.mockResolvedValue([]);
	mockClient.createSession.mockResolvedValue({ id: "s1", directory: "/work/demo" });
	mockClient.sendPrompt.mockResolvedValue("ok");
});

afterEach(() => {
	cleanup();
	vi.clearAllMocks();
});

describe("NewTaskView", () => {
	it("默认落到我的目录，发送后打开会话", async () => {
		const onOpenSession = vi.fn();
		render(<NewTaskView onOpenSession={onOpenSession} />);

		await screen.findByText("新任务");
		await screen.findByRole("option", { name: "本机" });
		fireEvent.change(screen.getByLabelText("任务内容"), { target: { value: "修复登录" } });
		fireEvent.click(screen.getByLabelText("发送任务"));

		await waitFor(() => expect(onOpenSession).toHaveBeenCalledWith("n1", "s1"));
		expect(mockClient.createSession).toHaveBeenCalledWith("n1", "/work/demo", undefined);
	});

	it("选择项目后使用该项目的目录", async () => {
		mockClient.listProjects.mockResolvedValue([
			{ key: "p1", id: "p1", canonical: "/work/demo", nodes: [{ node_id: "n1", online: true, last_seen: "", canonical: "/box/demo" }], last_seen: "" },
		]);
		render(<NewTaskView onOpenSession={vi.fn()} />);
		await screen.findByText("新任务");
		await screen.findByRole("option", { name: "本机" });
		await screen.findByRole("option", { name: "demo" });
		fireEvent.change(screen.getByLabelText("选择项目"), { target: { value: "p1" } });
		fireEvent.change(screen.getByLabelText("任务内容"), { target: { value: "x" } });
		fireEvent.click(screen.getByLabelText("发送任务"));
		await waitFor(() => expect(mockClient.createSession).toHaveBeenCalledWith("n1", "/box/demo", undefined));
	});

	it("新建项目后用返回的 canonical 发送", async () => {
		mockClient.createProject.mockResolvedValue({ canonical: "/work/demo/new" });
		render(<NewTaskView onOpenSession={vi.fn()} />);
		await screen.findByText("新任务");
		await screen.findByRole("option", { name: "本机" });
		fireEvent.change(screen.getByLabelText("选择项目"), { target: { value: "__new__" } });
		fireEvent.change(screen.getByLabelText("项目名"), { target: { value: "new" } });
		fireEvent.click(screen.getByText("创建"));
		await waitFor(() => expect(mockClient.createProject).toHaveBeenCalledWith("n1", "new"));
		await waitFor(() => expect(screen.queryByLabelText("项目名")).toBeNull());
		fireEvent.change(screen.getByLabelText("任务内容"), { target: { value: "x" } });
		fireEvent.click(screen.getByLabelText("发送任务"));
		await waitFor(() => expect(mockClient.createSession).toHaveBeenCalledWith("n1", "/work/demo/new", undefined));
	});

	it("离线节点不可选，发送禁用", async () => {
		mockClient.listNodes.mockResolvedValue([{ id: "n1", name: "本机", connected: false, capabilities: [] }]);
		render(<NewTaskView onOpenSession={vi.fn()} />);
		await screen.findByText("新任务");
		await screen.findByRole("option", { name: "本机" });
		expect(screen.getByLabelText("发送任务")).toBeDisabled();
		expect(screen.getByText(/没有可用的电脑/)).toBeTruthy();
	});
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `pnpm --filter @lework/control-ui exec vitest run src/console-app/control-plane/new-task-view.test.tsx`
Expected: FAIL，找不到 `./new-task-view`。

- [ ] **Step 3: Implement `NewTaskView`**

- 加载 `listNodes`、`listProjects`、`getOverview`；在线节点 ids 传给 `useWorkspaceSessions`。
- 选中节点默认第一个 `connected`；无效时回退。选中项目默认 `null`（我的目录）。
- 电脑下拉 `aria-label="选择电脑"` 列出全部节点，离线或 `!nodeCanCreateSession(node)` 的 option 置 `disabled`。
- 目录解析：
  - `pendingProject` 存在 → 用它；
  - 选了项目 → `projectDirectoryOnNode`；
  - 否则取节点 `workspace_roots[0]`；为空时禁用。
  - 默认「我的目录」时若 `resolveDefaultProject(projects, nodeID, root)` 有项目，则发送到该项目目录。
- 项目下拉的 value：`""` = 我的目录，`"__new__"` = 新建项目，其余为 project.key。
- 新建项目弹窗：`Input aria-label="项目名"`、按钮「创建」，调用 `client.createProject`，成功后记录 `{ name, directory: result.canonical }`。
- 引擎：`availableEngines(node)` 多于一个时显示按钮组；默认 `opencode`。
- 最近会话：`sortSessionsByActivity(sessions).slice(0, 8)`；每行显示项目名（`findProjectForSession`，找不到显示「未分组」）、节点名/色点、`formatRelativeTime`、`sessionStateClass`、`pendingOf > 0` 徽标；行点击 `onOpenSession(nodeID, session.id)`。
- 发送：`Composer` 的 `onSend` 调用 `createSessionAndSend`；idempotency key 放在 `useRef`，失败不清空、成功后重置。`Composer` 传 `nodeConnected={Boolean(selectedNode?.connected && nodeCanCreateSession(selectedNode))}`、`sendLabel="发送任务"`、`textareaLabel="任务内容"`；不可发送时用 `disabledReason` 说明原因。
- 可访问标签：Textarea `aria-label="任务内容"`、发送按钮 `aria-label="发送任务"`、项目下拉 `aria-label="选择项目"`、节点下拉 `aria-label="选择电脑"`。
- 没有可用节点时显示「没有可用的电脑，先在「我的电脑」里添加节点」。

- [ ] **Step 4: Run test to verify it passes**

Run: `pnpm --filter @lework/control-ui exec vitest run src/console-app/control-plane/new-task-view.test.tsx`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add frontend/packages/control-ui/src/console-app/control-plane/new-task-view.tsx frontend/packages/control-ui/src/console-app/control-plane/new-task-view.test.tsx
git commit -m "feat(control-ui): 增加任务优先的新任务页"
```

---

### Task 8: `ProjectView`

**Files:**
- Create: `frontend/packages/control-ui/src/console-app/control-plane/project-view.tsx`
- Test: `frontend/packages/control-ui/src/console-app/control-plane/project-view.test.tsx`

**Interfaces:**
- Consumes: Task 1/3/4/6；`resolveProjectNode` from `./project-node`；`useControlApi`；`formatRelativeTime`、`selectProjectSessions`、`sortSessionsByActivity`、`projectDisplayName`、`sessionKey`、`availableEngines`、`engineLabel`。
- Produces:
  - `export interface ProjectViewProps { projectKey: string; onBack: () => void; onOpenSession: (nodeID: string, sessionID: string) => void; onOpenFiles: () => void }`
  - `export function ProjectView(props: ProjectViewProps): React.ReactElement`

- [ ] **Step 1: Write the failing test**

```tsx
// frontend/packages/control-ui/src/console-app/control-plane/project-view.test.tsx
// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ProjectView } from "./project-view";

const { mockClient } = vi.hoisted(() => ({
	mockClient: {
		listProjects: vi.fn(),
		listNodes: vi.fn(),
		listSessions: vi.fn(),
		getOverview: vi.fn(),
		createSession: vi.fn(),
		sendPrompt: vi.fn(),
		uploadFile: vi.fn(),
		setProjectPrimaryNode: vi.fn(),
		renameSession: vi.fn(),
		deleteSession: vi.fn(),
	},
}));

vi.mock("../../context", () => ({ useControlApi: () => ({ client: mockClient }) }));

const project = {
	key: "p1",
	id: "p1",
	canonical: "/work/demo",
	alias: "演示",
	primary_node_id: "n1",
	nodes: [{ node_id: "n1", online: true, last_seen: "", canonical: "/box/demo" }],
	last_seen: "",
};

beforeEach(() => {
	mockClient.listProjects.mockResolvedValue([project]);
	mockClient.listNodes.mockResolvedValue([
		{ id: "n1", name: "本机", connected: true, capabilities: [], workspace_roots: ["/box"] },
	]);
	mockClient.listSessions.mockResolvedValue([
		{ id: "s1", title: "修复登录", projectID: "p1", directory: "/box/demo", updatedAt: "2026-11-30T10:00:00Z" },
	]);
	mockClient.getOverview.mockResolvedValue([]);
	mockClient.createSession.mockResolvedValue({ id: "s2", directory: "/box/demo" });
	mockClient.sendPrompt.mockResolvedValue("ok");
});

afterEach(() => {
	cleanup();
	vi.clearAllMocks();
});

describe("ProjectView", () => {
	it("显示项目与会话，不出现节点列表", async () => {
		render(<ProjectView projectKey="p1" onBack={vi.fn()} onOpenSession={vi.fn()} onOpenFiles={vi.fn()} />);
		expect(await screen.findByRole("heading", { name: "演示" })).toBeTruthy();
		expect(screen.getByText("修复登录")).toBeTruthy();
		expect(screen.queryByText("Nodes")).toBeNull();
	});

	it("点击会话带上所在节点", async () => {
		const onOpenSession = vi.fn();
		render(<ProjectView projectKey="p1" onBack={vi.fn()} onOpenSession={onOpenSession} onOpenFiles={vi.fn()} />);
		fireEvent.click(await screen.findByText("修复登录"));
		expect(onOpenSession).toHaveBeenCalledWith("n1", "s1");
	});

	it("发送使用项目在当前节点上的 canonical", async () => {
		const onOpenSession = vi.fn();
		render(<ProjectView projectKey="p1" onBack={vi.fn()} onOpenSession={onOpenSession} onOpenFiles={vi.fn()} />);
		await screen.findByRole("heading", { name: "演示" });
		fireEvent.change(screen.getByLabelText("任务内容"), { target: { value: "继续" } });
		fireEvent.click(screen.getByLabelText("发送任务"));
		await waitFor(() => expect(onOpenSession).toHaveBeenCalledWith("n1", "s2"));
		expect(mockClient.createSession).toHaveBeenCalledWith("n1", "/box/demo", undefined);
	});

	it("切换主节点调用 setProjectPrimaryNode", async () => {
		mockClient.listProjects.mockResolvedValue([
			{
				...project,
				nodes: [
					{ node_id: "n1", online: true, last_seen: "", canonical: "/box/demo" },
					{ node_id: "n2", online: true, last_seen: "", canonical: "/box/demo" },
				],
			},
		]);
		mockClient.listNodes.mockResolvedValue([
			{ id: "n1", name: "本机", connected: true, capabilities: [], workspace_roots: ["/box"] },
			{ id: "n2", name: "远端", connected: true, capabilities: [], workspace_roots: ["/box"] },
		]);
		render(<ProjectView projectKey="p1" onBack={vi.fn()} onOpenSession={vi.fn()} onOpenFiles={vi.fn()} />);
		await screen.findByRole("heading", { name: "演示" });
		fireEvent.change(screen.getByLabelText("主节点"), { target: { value: "n2" } });
		await waitFor(() => expect(mockClient.setProjectPrimaryNode).toHaveBeenCalledWith("p1", "n2"));
	});

	it("没有在线节点时发送禁用", async () => {
		mockClient.listProjects.mockResolvedValue([{ ...project, nodes: [{ node_id: "n1", online: false, last_seen: "" }] }]);
		render(<ProjectView projectKey="p1" onBack={vi.fn()} onOpenSession={vi.fn()} onOpenFiles={vi.fn()} />);
		await screen.findByRole("heading", { name: "演示" });
		expect(screen.getByLabelText("发送任务")).toBeDisabled();
		expect(screen.getByText(/节点离线/)).toBeTruthy();
	});
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `pnpm --filter @lework/control-ui exec vitest run src/console-app/control-plane/project-view.test.tsx`
Expected: FAIL，找不到 `./project-view`。

- [ ] **Step 3: Implement `ProjectView`**

- `Promise.all([listProjects(), listNodes(), getOverview()])`；按 `projectKey` 找项目，找不到显示「工作区不存在」+ 返回。
- `resolveProjectNode(project)` 得目标节点与 canonical；离线态保留展示但禁用输入。
- 会话：`useWorkspaceSessions(client, project.nodes.filter(n => n.online).map(n => n.node_id))`，再用 `selectProjectSessions` + `sortSessionsByActivity` 过滤。
- 头部：返回按钮「返回工作区列表」、项目名（`<h1>`）、canonical、vcs Badge、`select aria-label="主节点"`（`project.nodes`，`setProjectPrimaryNode`）、「文件」按钮、刷新。
- 会话行：显示标题、节点色点/名、引擎、相对时间、状态底色、待审批数；点击 `onOpenSession`；保留「重命名」「删除」按钮与 Dialog/确认，调用 `client.renameSession` / `client.deleteSession` 后刷新。
- 引擎 chip 与发送逻辑同 `NewTaskView`（目标节点固定为 `resolveProjectNode`，目录用其 canonical）。`Composer` 传 `nodeConnected={resolved?.online ?? false}`、`disabledReason="节点离线，无法继续"`、`sendLabel="发送任务"`、`textareaLabel="任务内容"`。
- 空状态：项目存在但没有会话时仍显示输入框与「还没有会话」。
- 可访问标签：任务输入 `aria-label="任务内容"`、发送 `aria-label="发送任务"`、主节点 `aria-label="主节点"`。

- [ ] **Step 4: Run test to verify it passes**

Run: `pnpm --filter @lework/control-ui exec vitest run src/console-app/control-plane/project-view.test.tsx`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add frontend/packages/control-ui/src/console-app/control-plane/project-view.tsx frontend/packages/control-ui/src/console-app/control-plane/project-view.test.tsx
git commit -m "feat(control-ui): 增加项目概览与继续输入"
```

---

### Task 9: `NodesView` 补节点改名

**Files:**
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/nodes-view.tsx`
- Test: `frontend/packages/control-ui/src/console-app/control-plane/views.test.tsx`

**Interfaces:**
- Consumes: `client.renameNode(nodeID, name)`（已有）。
- Produces: 节点卡片上的「重命名」按钮 + `aria-label="节点显示名"` 输入 + 保存按钮 `aria-label="保存节点名"`。

- [ ] **Step 1: Write the failing test**

在 `views.test.tsx` 的 `describe("NodesView")` 里加：

```tsx
it("renames a node from the node card", async () => {
	mockClient.listNodes.mockResolvedValue([
		{ id: "node-1", name: "旧名字", connected: true, capabilities: [], os: "linux", arch: "x64", agent_version: "1", last_seen: "" },
	]);
	mockClient.renameNode = vi.fn(async (_node: string, name: string) => ({
		id: "node-1",
		name,
		connected: true,
		capabilities: [],
		os: "linux",
		arch: "x64",
		agent_version: "1",
		last_seen: "",
	}));
	render(<NodesView />);
	fireEvent.click(await screen.findByLabelText("重命名 旧名字"));
	fireEvent.change(screen.getByLabelText("节点显示名"), { target: { value: "新名字" } });
	fireEvent.click(screen.getByLabelText("保存节点名"));
	await waitFor(() => expect(mockClient.renameNode).toHaveBeenCalledWith("node-1", "新名字"));
	expect(await screen.findByText("新名字")).toBeTruthy();
});
```

在 `vi.hoisted` 的 `mockClient` 里补 `renameNode: vi.fn()`。

- [ ] **Step 2: Run test to verify it fails**

Run: `pnpm --filter @lework/control-ui exec vitest run src/console-app/control-plane/views.test.tsx`
Expected: FAIL，找不到「重命名 旧名字」。

- [ ] **Step 3: Implement rename in `NodesView`**

沿用 `NodeSidebar` 的交互：`renamingNodeID`、`nameDraft`、`renaming`；点击铅笔进入表单；`Escape` 取消；提交调用 `client.renameNode`，成功后更新本地 `nodes`，空串表示恢复主机名。按钮 aria-label：`重命名 ${node.name}`、`节点显示名`、`保存节点名`、`取消重命名`。

- [ ] **Step 4: Run test to verify it passes**

Run: `pnpm --filter @lework/control-ui exec vitest run src/console-app/control-plane/views.test.tsx`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add frontend/packages/control-ui/src/console-app/control-plane/nodes-view.tsx frontend/packages/control-ui/src/console-app/control-plane/views.test.tsx
git commit -m "feat(control-ui): 节点页支持重命名"
```

---

### Task 10: `ControlConsole` 换用 `SessionSidebar`

**Files:**
- Modify: `frontend/packages/control-ui/src/console.tsx`
- Test: `frontend/packages/control-ui/src/console.test.tsx`

**Interfaces:**
- Consumes: Task 1/2/3/5；`overviewStatesByNode`；`sessionKey`。
- Produces:
  - `ControlConsoleProps` 增加 `onNewTask?: () => void` 与 `onOpenProject?: (key: string) => void`。
  - 不再渲染 `NodeSidebar`；不导出新的子组件。

- [ ] **Step 1: Write the failing test**

```tsx
// frontend/packages/control-ui/src/console.test.tsx
// @vitest-environment jsdom
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ControlConsole } from "./console";

const { mockClient } = vi.hoisted(() => ({
	mockClient: {
		listNodes: vi.fn(),
		listProjects: vi.fn(),
		listSessions: vi.fn(),
		listMessages: vi.fn(),
		listPermissions: vi.fn(),
		listPendingForms: vi.fn(),
		getOverview: vi.fn(),
	},
}));

vi.mock("./context", () => ({ useControlApi: () => ({ client: mockClient }) }));
vi.mock("./use-control-events", () => ({ useControlEvents: () => ({ connected: true }) }));

beforeEach(() => {
	mockClient.listNodes.mockResolvedValue([{ id: "n1", name: "本机", connected: true, capabilities: [] }]);
	mockClient.listProjects.mockResolvedValue([
		{ key: "p1", id: "p1", canonical: "/work/demo", alias: "演示", nodes: [{ node_id: "n1", online: true, last_seen: "" }], last_seen: "" },
	]);
	mockClient.listSessions.mockResolvedValue([
		{ id: "s1", title: "修复登录", projectID: "p1", directory: "/work/demo", updatedAt: "2026-11-30T10:00:00Z" },
	]);
	mockClient.listMessages.mockResolvedValue({ messages: [], next: null });
	mockClient.listPermissions.mockResolvedValue([]);
	mockClient.listPendingForms.mockResolvedValue([]);
	mockClient.getOverview.mockResolvedValue([]);
});

afterEach(() => {
	cleanup();
	vi.clearAllMocks();
});

describe("ControlConsole", () => {
	it("侧栏显示项目与会话，不显示节点列表", async () => {
		render(<ControlConsole onNewTask={vi.fn()} onOpenProject={vi.fn()} />);
		expect(await screen.findByText("演示")).toBeTruthy();
		expect(screen.getByText("＋ 新任务")).toBeTruthy();
		expect(screen.queryByText("Nodes")).toBeNull();
	});

	it("选中会话会加载对应节点的消息", async () => {
		render(<ControlConsole initialNodeID="n1" initialSessionID="s1" />);
		await waitFor(() => expect(mockClient.listMessages).toHaveBeenCalledWith("n1", "s1"));
	});
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `pnpm --filter @lework/control-ui exec vitest run src/console.test.tsx`
Expected: FAIL：找不到「演示」，仍渲染 `NodeSidebar`。

- [ ] **Step 3: Refactor `ControlConsole`**

- 加载 `listProjects()`；在线节点 ids 传给 `useWorkspaceSessions`。
- 保留 `initialDirectory` 与 `sessionDirectory`：`sessionDirectory` 仅供仍存在的 `WorkspaceConsole` 在 Task 11 删除前使用；Task 10 不再需要 `setSessionDirectory`，改成 `const [sessionDirectory] = useState(initialDirectory ?? "")`，effect 仍 `client.listSessions(selectedNodeID, sessionDirectory)`。
- 保留按 `selectedNodeID` 加载 `sessions` 的 effect：`selectedSession` 仍供 `SessionPanel` 与 `send` 取 `directory`。
- `sessionStates` 继续用 `overviewStatesByNode`；`pendingOf` 直接在渲染处由 `overview` 计算（`pending_permissions + pending_forms`，key 用 `sessionKey`），不新增 state 或 helper。
- 删除 `pendingBySession`、`pendingFormsBySession` 及其事件维护；选中会话的 `permissions`/`forms` 快照与事件保留。
- 删除 `NodeSidebar` 及其节点健康、生命周期、改名、颜色、全局表单、目录过滤、新建会话/项目相关状态与函数（`nodeHealth`、`lifecycleBusy`、`renameNode`、`setNodeColor`、`create`、`createProject`、`rename`、`remove`、`selectNode`），以及只服务旧侧栏的 `pendingCounts`、`sessionsLoading`、`EMPTY_SESSION_STATES`。
- `refresh` 追加 `workspaceRefresh()`，让侧栏刷新按钮同时刷新跨节点会话。
- 侧栏 JSX：

```tsx
<SessionSidebar
  projects={projects}
  sessions={workspaceSessions}
  nodes={nodes}
  selectedNodeID={selectedNodeID}
  selectedSessionID={selectedSessionID}
  onSelectSession={(nodeID, sessionID) => {
    setSelectedNodeID(nodeID);
    openSessionPane(sessionID);
  }}
  onNewTask={onNewTask}
  onOpenProject={onOpenProject}
  loading={workspaceLoading}
  error={workspaceError}
  stateOf={(nodeID, sessionID) => sessionStates[nodeID]?.[sessionID]}
  pendingOf={(nodeID, sessionID) => {
    const row = overview.find((n) => n.node_id === nodeID)?.sessions.find((s) => s.session_id === sessionID);
    return row ? row.pending_permissions + (row.pending_forms ?? 0) : 0;
  }}
  onRefresh={refresh}
/>
```

- 事件：`session.created` / `session.updated`（任意节点）防抖同时触发 `sessionsRefresh` 与 `workspaceRefresh`；重连 `resync` 也刷新；保留 20 秒兜底轮询。
- 删除 `node-sidebar` import；`SessionPanel`、移动端单栏逻辑保持不变。
- 顶部 `topError` 继续合并 nodes/sessions/messages 错误。

- [ ] **Step 4: Run test to verify it passes**

Run: `pnpm --filter @lework/control-ui exec vitest run src/console.test.tsx`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add frontend/packages/control-ui/src/console.tsx frontend/packages/control-ui/src/console.test.tsx
git commit -m "refactor(control-ui): 会话页改用项目会话侧栏"
```

---

### Task 11: 宿主接线与删除旧入口

**Files:**
- Modify: `frontend/packages/control-ui/src/index.ts`
- Modify: `frontend/apps/web/app/(shell)/chat/page.tsx`
- Modify: `frontend/apps/web/app/(shell)/workspaces/[key]/page.tsx`
- Modify: `frontend/apps/web/app/(shell)/workspaces/console/page.tsx`
- Modify: `frontend/apps/desktop/src/renderer/src/routes.tsx`
- Modify: `frontend/apps/desktop/src/renderer/src/__tests__/routes.test.tsx`
- Modify: `frontend/apps/control-plane/app/(console)/page.tsx`
- Modify: `frontend/apps/control-plane/app/(console)/chat/page.tsx`
- Modify: `frontend/apps/control-plane/app/(console)/workspaces/page.tsx`
- Modify: `frontend/apps/control-plane/app/(console)/workspaces/console/page.tsx`
- Modify: `frontend/packages/control-ui/src/console.tsx`（删除 `initialDirectory` / `sessionDirectory`，`listSessions` 不再传目录）
- Delete: `frontend/packages/control-ui/src/components/node-sidebar.tsx`
- Delete: `frontend/packages/control-ui/src/console-app/control-plane/workspace-console.tsx`

**Interfaces:**
- Consumes: Task 7 `NewTaskView`、Task 8 `ProjectView`、Task 10 `ControlConsole`。
- Produces: `@lework/control-ui` 导出 `NewTaskView`、`ProjectView`、`SessionSidebar`；不再导出 `NodeSidebar`、`WorkspaceConsole`。

- [ ] **Step 1: Update exports and pages**

- `index.ts`：删 `NodeSidebar`、`WorkspaceConsole`，加 `NewTaskView`、`ProjectView`、`SessionSidebar`。
- `control-ui/src/console.tsx`：删除 `ControlConsoleProps.initialDirectory` 与 `sessionDirectory` state，`listSessions(selectedNodeID)` 不再传目录（此时唯一调用方 `WorkspaceConsole` 已在本任务删除）。
- `apps/web`：
  - `/chat/page.tsx` 加 `"use client"`，改为 `<NewTaskView onOpenSession={(node, session) => router.push(consoleSessionPath(node, session))} />`。
  - `/workspaces/[key]/page.tsx` 改为 `<ProjectView projectKey={key} onBack={() => router.push(consoleRoutes.workspaces)} onOpenSession={(node, session) => router.push(consoleSessionPath(node, session))} onOpenFiles={() => router.push(workspaceFilesPath(key))} />`。
  - `/workspaces/console/page.tsx` 的 `<ControlConsole ... onNewTask={() => router.push(consoleRoutes.chat)} onOpenProject={(key) => router.push(workspacePath(key))} />`。
- `apps/desktop`：
  - `/chat` 路由换成一个用 `useNavigate` 的 `NewTaskRoute`，渲染 `<NewTaskView onOpenSession={(node, session) => navigate(consoleSessionPath(node, session))} />`。
  - `WorkspaceConsoleRoute` 换成 `ProjectViewRoute`：`<ProjectView projectKey={key} onBack={() => navigate(consoleRoutes.workspaces)} onOpenSession={(node, session) => navigate(consoleSessionPath(node, session))} onOpenFiles={() => navigate(workspaceFilesPath(key))} />`。
  - `ConsoleRoute` 补 `onNewTask={() => navigate(consoleRoutes.chat)}` 与 `onOpenProject={(key) => navigate(workspacePath(key))}`。
- `apps/control-plane`：
  - 根与 `/chat` 改为 `<NewTaskView onOpenSession={(node, session) => router.push(consoleSessionPath(node, session))} />`（两文件都要 `"use client"`）。
  - `/workspaces/page.tsx` 的 `if (projectKey)` 分支改为 `<ProjectView projectKey={projectKey} onBack={back} onOpenSession={(node, session) => router.push(consoleSessionPath(node, session))} onOpenFiles={() => router.push(`${workspacePath(projectKey)}&files=1`)} />`；`workspacePath` 沿用文件内已有的查询参数 helper。
  - `/workspaces/console/page.tsx` 的 `<ControlConsole ... onNewTask={() => router.push(consoleRoutes.chat)} onOpenProject={(key) => router.push(`${consoleRoutes.workspaces}?project=${encodeURIComponent(key)}`)} />`。
- 删除两个旧文件。

- [ ] **Step 2: Update desktop route test**

把 mock 里的 `WorkspaceConsole` 换成 `ProjectView`、`ControlConsole` 在 `/chat` 的预期换成 `NewTaskView`：

```tsx
NewTaskView: marker("new-task"),
ProjectView: ({ projectKey }: { projectKey: string }) => <div>{`project:${projectKey}`}</div>,
```

断言改为：

```tsx
expect(await renderAt("/chat")).toContain("new-task");
expect(await renderAt("/workspaces/p1")).toContain("project:p1");
expect(await renderAt("/workbench")).toContain("new-task");
expect(await renderAt("/unknown")).toContain("new-task");
```

- [ ] **Step 3: Run typecheck and route test**

Run: `pnpm --filter @lework/desktop exec vitest run src/renderer/src/__tests__/routes.test.tsx`
Expected: PASS。

Run: `pnpm --filter @lework/control-ui typecheck`
Expected: 无输出（通过）。

- [ ] **Step 4: Grep for leftover references**

Run: `grep -rn "NodeSidebar\|WorkspaceConsole" frontend --include='*.ts' --include='*.tsx' | grep -v node_modules`
Expected: 只剩测试 mock/无关历史；代码里没有实际使用。若有，改掉。

- [ ] **Step 5: Commit**

```bash
git add frontend/packages/control-ui/src/index.ts frontend/apps/web frontend/apps/desktop/src/renderer/src frontend/apps/control-plane/app
git rm frontend/packages/control-ui/src/components/node-sidebar.tsx frontend/packages/control-ui/src/console-app/control-plane/workspace-console.tsx
git commit -m "feat(pc): 新任务与项目页改用任务优先入口"
```

---

### Task 12: 全量验证

**Files:** 无新增。

- [ ] **Step 1: Run control-ui tests**

Run: `pnpm --filter @lework/control-ui test`
Expected: 全部 PASS（新增 5 个测试文件 + 现有测试）。

- [ ] **Step 2: Run frontend typecheck**

Run: `pnpm typecheck`
Expected: 所有 workspace 通过。

- [ ] **Step 3: Build PC hosts**

Run: `pnpm --filter @lework/control-plane build`
Expected: 静态导出成功。

Run: `pnpm --filter @lework/web build`
Expected: Next 构建成功。

Run: `pnpm --filter @lework/desktop typecheck`
Expected: 通过。

- [ ] **Step 4: Manual regression**

启动一个可控实例（不要动用户已启动的服务；用新端口），逐项确认：

1. `/chat` 选电脑/项目，输入任务 → 进入会话，消息可继续。
2. `/chat` 新建项目后立刻发送。
3. `/workspaces` 打开项目 → 看到项目会话列表与输入框，不出现节点列表。
4. 会话页左侧只显示项目/会话；点项目名回项目页；点「新任务」回 `/chat`。
5. 离线节点：项目页输入禁用并说明原因；新任务节点置灰。
6. `/nodes` 可改名与启停 OpenCode；`/pending` 仍能看到全局表单。
7. 「我的目录」落在项目内时新任务归到该项目；不在任何项目内的会话出现在「未分组」。

- [ ] **Step 5: Commit**

```bash
git status --short
```

确认没有误提交 `bundles/`、`.env`、`webui/dist/`、`docs/superpowers/` 等被忽略文件；如有，撤回。
