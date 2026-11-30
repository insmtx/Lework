# 会话逻辑归档 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 给 OpenCode 会话加一个用户侧逻辑归档标记，在 Web/桌面和手机任务列表中可归档、可取消归档、归档项降序显示，并在用户继续发消息后自动取消归档。

**Architecture:** 归档状态按账号存放在现有 `preferences` 键值接口里（`session.archived.<nodeID>.<sessionID>`），不新增后端表或接口。`@lework/api` 提供键与集合的纯函数；`@lework/control-ui` 和手机 App 各自维护乐观更新与列表排序。

**Tech Stack:** TypeScript、React 19、Next.js、Expo/React Native、Vitest、Go 控制面（不改动）。

**Spec:** `docs/design/2026-11-30-session-archive-design.md`

## Global Constraints

- 归档只改变用户偏好，不修改 OpenCode 会话状态；归档会话仍可打开、审批、继续发消息。
- 归档偏好键固定为 `session.archived.<nodeID>.<sessionID>`，值 `1` 表示归档，空串表示取消。
- 不新增后端表、API 或迁移；复用 `GET/PUT /api/preferences`。
- 同一份列表内未归档在前、归档在后；等待审批优先只作用于未归档。
- 用户发送新消息成功后自动取消归档；agent 自身活动不改变归档状态。
- 偏好读写失败不得让页面崩溃：读取失败按未归档处理，写入失败回滚乐观更新。

---

## Review Focus

- **同一 session id 出现在两台节点**：必须按节点隔离归档，不能只按 session id 判断。
- **归档会话同时有待审批**：仍显示待处理徽标，但不能因为等待审批插到未归档前面。
- **偏好读取失败**：列表按未归档正常显示，不阻塞节点/会话加载。
- **偏好写入失败**：勾选状态必须回滚，不能留下与服务器不一致的归档显示。
- **发送失败**：已归档会话发送失败时不能取消归档；只有发送成功才取消。

---

### Task 1: 共享归档偏好纯函数

**Files:**
- Create: `frontend/packages/api/src/archive.ts`
- Create: `frontend/packages/api/src/archive.test.ts`
- Modify: `frontend/packages/api/src/index.ts`

**Interfaces:**
- Consumes: 无。
- Produces:
  - `SESSION_ARCHIVED_PREFIX: string`
  - `sessionArchiveKey(nodeID: string, sessionID: string): string`
  - `archivedSessionKeys(preferences: Record<string, string>): Set<string>`
  - `isSessionArchived(keys: ReadonlySet<string>, nodeID: string, sessionID: string): boolean`
  - `sessionArchiveValue(archived: boolean): string`
  - `withSessionArchived(preferences: Record<string, string>, nodeID: string, sessionID: string, archived: boolean): Record<string, string>`

- [ ] **Step 1: 写失败的测试**

```ts
// frontend/packages/api/src/archive.test.ts
import { describe, expect, it } from "vitest";
import {
  archivedSessionKeys,
  isSessionArchived,
  sessionArchiveKey,
  sessionArchiveValue,
  withSessionArchived,
} from "./archive";

describe("sessionArchiveKey", () => {
  it("节点与会话都进入键，避免同名会话串台", () => {
    expect(sessionArchiveKey("node_1", "ses_2")).toBe("session.archived.node_1.ses_2");
  });
});

describe("archivedSessionKeys", () => {
  it("只收集前缀匹配且值非空的键", () => {
    const keys = archivedSessionKeys({
      "session.archived.node_1.ses_2": "1",
      "session.archived.node_1.ses_3": "",
      "inbox.dir.node_1": "/work",
    });
    expect([...keys]).toEqual(["session.archived.node_1.ses_2"]);
  });
});

describe("isSessionArchived", () => {
  it("按完整键判断，node 不同即不归档", () => {
    const keys = new Set([sessionArchiveKey("node_1", "ses_2")]);
    expect(isSessionArchived(keys, "node_1", "ses_2")).toBe(true);
    expect(isSessionArchived(keys, "node_2", "ses_2")).toBe(false);
  });
});

describe("sessionArchiveValue", () => {
  it("归档写 1，取消写空串", () => {
    expect(sessionArchiveValue(true)).toBe("1");
    expect(sessionArchiveValue(false)).toBe("");
  });
});

describe("withSessionArchived", () => {
  it("归档新增键，取消删除键且不修改原对象", () => {
    const original = { "inbox.dir.node_1": "/work" };
    const archived = withSessionArchived(original, "node_1", "ses_2", true);
    expect(archived["session.archived.node_1.ses_2"]).toBe("1");
    expect(original["session.archived.node_1.ses_2"]).toBeUndefined();
    const cleared = withSessionArchived(archived, "node_1", "ses_2", false);
    expect(cleared["session.archived.node_1.ses_2"]).toBeUndefined();
  });
});
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd frontend && pnpm --filter @lework/api exec vitest run src/archive.test.ts`
Expected: FAIL，`Cannot find module './archive'`。

- [ ] **Step 3: 实现 `archive.ts`**

实现上述 6 个导出；`archivedSessionKeys` 用 `value.trim() !== ""` 过滤空值。

- [ ] **Step 4: 从 `index.ts` 导出**

```ts
export * from "./archive";
```

- [ ] **Step 5: 跑测试确认通过**

Run: `cd frontend && pnpm --filter @lework/api exec vitest run src/archive.test.ts`
Expected: PASS。

- [ ] **Step 6: 提交**

```bash
git add frontend/packages/api/src/archive.ts frontend/packages/api/src/archive.test.ts frontend/packages/api/src/index.ts
git commit -m "feat(api): 增加会话归档偏好键工具"
```

---

### Task 2: 控制面排序与侧栏归档展示

**Files:**
- Modify: `frontend/packages/control-ui/src/projects/model.ts`
- Modify: `frontend/packages/control-ui/src/projects/model.test.ts`
- Modify: `frontend/packages/control-ui/src/sidebar/model.ts`
- Modify: `frontend/packages/control-ui/src/sidebar/model.test.ts`
- Modify: `frontend/packages/control-ui/src/components/session-sidebar.tsx`
- Modify: `frontend/packages/control-ui/src/components/session-sidebar.test.tsx`

**Interfaces:**
- Consumes: `Session` 类型；无归档依赖。
- Produces:
  - `sortSessionsByActivity<T extends { session: Session }>(refs: T[], isArchived?: (ref: T) => boolean): T[]`
  - `buildSidebarGroups(projects, sessions, onlineNodeIDs, stateOf?, isArchived?): SidebarGroups`
  - `SessionSidebarProps.archivedOf?: (nodeID: string, sessionID: string) => boolean`
  - `SessionSidebarProps.onToggleArchived?: (nodeID: string, sessionID: string) => void`

- [ ] **Step 1: 写排序分区失败测试**

在 `projects/model.test.ts` 增加：

```ts
it("归档会话稳定排到未归档之后", () => {
  const rows = [
    { session: { id: "old", updatedAt: "2026-11-01T00:00:00Z" } as Session },
    { session: { id: "new-archived", updatedAt: "2026-11-30T00:00:00Z" } as Session },
    { session: { id: "new-active", updatedAt: "2026-11-29T00:00:00Z" } as Session },
  ];
  const sorted = sortSessionsByActivity(rows, (row) => row.session.id === "new-archived");
  expect(sorted.map((row) => row.session.id)).toEqual(["new-active", "old", "new-archived"]);
});
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd frontend && pnpm --filter @lework/control-ui exec vitest run src/projects/model.test.ts`
Expected: FAIL，排序未把归档放末尾（或类型不接受第二个参数）。

- [ ] **Step 3: 实现排序参数**

在 `projects/model.ts` 的现有活动时间排序后，若提供 `isArchived`，稳定分区为“未归档 + 归档”。

- [ ] **Step 4: 写侧栏分组失败测试**

在 `sidebar/model.test.ts` 增加：

```ts
it("归档会话先让位给未归档，即使它更新", () => {
  const rows = [
    ref("node-1", "done", "2026-11-30T04:00:00Z"),
    ref("node-1", "active", "2026-11-30T01:00:00Z"),
  ];
  const result = buildSidebarGroups(
    [project("proj-a", "/work/a")],
    rows,
    ["node-1"],
    () => "idle",
    (_node, id) => id === "done",
  );
  expect(result.groups[0]!.recent.map((row) => row.session.id)).toEqual(["active", "done"]);
});

it("归档会话等待审批也不插队", () => {
  const rows = ["s1", "s2", "s3", "s4"].map((id) =>
    ref("node-1", id, `2026-11-30T0${id[1]}:00:00Z`),
  );
  const result = buildSidebarGroups(
    [project("proj-a", "/work/a")],
    rows,
    ["node-1"],
    (_n, id) => (id === "s1" ? "waiting_permission" : "idle"),
    (_n, id) => id === "s1",
  );
  expect(result.groups[0]!.recent.map((row) => row.session.id)).not.toContain("s1");
});
```

- [ ] **Step 5: 跑测试确认失败**

Run: `cd frontend && pnpm --filter @lework/control-ui exec vitest run src/sidebar/model.test.ts`
Expected: FAIL。

- [ ] **Step 6: 实现 `buildSidebarGroups` 归档参数**

- `stateOf` 之后新增可选 `isArchived`。
- 活动排序时传入 `(ref) => isArchived?.(ref.nodeID, ref.session.id) ?? false`。
- `selectRecent` 先从非归档会话里挑等待审批与活动会话，剩余名额再补归档项。
- `latestActivity` 优先取非归档会话；全组都归档时再退回归档时间。

- [ ] **Step 7: 写侧栏行失败测试**

在 `session-sidebar.test.tsx` 增加：

```tsx
it("归档行标题加删除线，勾选按钮触发切换", () => {
  const onToggleArchived = vi.fn();
  render(
    sidebar({
      archivedOf: (nodeID, sessionID) => nodeID === "n1" && sessionID === "s1",
      onToggleArchived,
    }),
  );
  expect(screen.getByText("修复登录").className).toContain("line-through");
  fireEvent.click(screen.getByLabelText("取消归档"));
  expect(onToggleArchived).toHaveBeenCalledWith("n1", "s1");
});
```

- [ ] **Step 8: 跑测试确认失败**

Run: `cd frontend && pnpm --filter @lework/control-ui exec vitest run src/components/session-sidebar.test.tsx`
Expected: FAIL，没有删除线/按钮。

- [ ] **Step 9: 实现侧栏行**

- Props 增加可选的 `archivedOf` 与 `onToggleArchived`。
- 每行改为“勾选按钮 + 会话按钮”的兄弟结构，避免按钮嵌套。
- 勾选按钮 `aria-label` 为 `取消归档`（已归档）或 `归档会话`（未归档），`aria-pressed` 同步。
- 已归档标题追加 `text-muted-foreground line-through`；行仍可点击。

- [ ] **Step 10: 跑测试确认通过**

Run: `cd frontend && pnpm --filter @lework/control-ui exec vitest run src/projects/model.test.ts src/sidebar/model.test.ts src/components/session-sidebar.test.tsx`
Expected: PASS。

- [ ] **Step 11: 提交**

```bash
git add frontend/packages/control-ui/src/projects/model.ts frontend/packages/control-ui/src/projects/model.test.ts frontend/packages/control-ui/src/sidebar/model.ts frontend/packages/control-ui/src/sidebar/model.test.ts frontend/packages/control-ui/src/components/session-sidebar.tsx frontend/packages/control-ui/src/components/session-sidebar.test.tsx
git commit -m "feat(control-ui): 侧栏支持归档会话排序与展示"
```

---

### Task 3: 控制面归档 hook 与 ControlConsole 接线

**Files:**
- Create: `frontend/packages/control-ui/src/sessions/use-session-archive.ts`
- Create: `frontend/packages/control-ui/src/sessions/use-session-archive.test.tsx`
- Modify: `frontend/packages/control-ui/src/console.tsx`
- Modify: `frontend/packages/control-ui/src/console.test.tsx`

**Interfaces:**
- Consumes: Task 1 的 `archivedSessionKeys`、`isSessionArchived`、`sessionArchiveKey`、`sessionArchiveValue`、`withSessionArchived`；Task 2 的 Sidebar props。
- Produces:
  - `useSessionArchive(client: ApiClient): { archived: ReadonlySet<string>; isArchived: (nodeID: string, sessionID: string) => boolean; setArchived: (nodeID: string, sessionID: string, archived: boolean) => Promise<void>; reload: () => void }`

- [ ] **Step 1: 写 hook 失败测试**

`use-session-archive.test.tsx` 使用 jsdom 与 `renderHook`：

```tsx
// @vitest-environment jsdom
import { act, renderHook, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { sessionArchiveKey } from "@lework/api";
import { useSessionArchive } from "./use-session-archive";

function client(preferences: Record<string, string>) {
  return {
    getPreferences: vi.fn().mockResolvedValue(preferences),
    setPreference: vi.fn().mockResolvedValue(undefined),
  } as never;
}

it("加载归档集合并按节点判断", async () => {
  const api = client({ [sessionArchiveKey("n1", "s1")]: "1" });
  const { result } = renderHook(() => useSessionArchive(api));
  await waitFor(() => expect(result.current.isArchived("n1", "s1")).toBe(true));
  expect(result.current.isArchived("n2", "s1")).toBe(false);
});

it("写入失败回滚", async () => {
  const api = client({});
  api.setPreference = vi.fn().mockRejectedValue(new Error("boom"));
  const { result } = renderHook(() => useSessionArchive(api));
  await act(async () => {
    await result.current.setArchived("n1", "s1", true);
  });
  expect(result.current.isArchived("n1", "s1")).toBe(false);
});
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd frontend && pnpm --filter @lework/control-ui exec vitest run src/sessions/use-session-archive.test.tsx`
Expected: FAIL，模块不存在。

- [ ] **Step 3: 实现 hook**

- 挂载与 `reload` 时调用 `getPreferences`，用 `archivedSessionKeys` 建集合；失败静默保持空集合。
- `setArchived` 先用 `withSessionArchived` 乐观更新；`setPreference(sessionArchiveKey(...), sessionArchiveValue(next))` 失败时按同一键反向回滚。

- [ ] **Step 4: 在 ControlConsole 接线**

- 调用 `useSessionArchive(client)`。
- `resync` 里追加 `reload()`。
- `<SessionSidebar>` 传 `archivedOf={isArchived}` 与 `onToggleArchived={(n, s) => void setArchived(n, s, !isArchived(n, s))}`。
- `send` 成功后：若 `isArchived(selectedNodeID, selectedSessionID)`，`await setArchived(..., false)`；失败路径不调用。

- [ ] **Step 5: 补 ControlConsole 测试**

在 `console.test.tsx` 的 mock 增加 `getPreferences`、`setPreference`、`sendPrompt`，默认 `getPreferences` 返回 `{}`。增加：

```tsx
it("侧栏归档按钮写入偏好", async () => {
  render(<ControlConsole initialNodeID="n1" initialSessionID="s1" />);
  fireEvent.click(await screen.findByLabelText("归档会话"));
  await waitFor(() =>
    expect(mockClient.setPreference).toHaveBeenCalledWith("session.archived.n1.s1", "1"),
  );
});

it("已归档会话发送成功后取消归档", async () => {
  mockClient.getPreferences.mockResolvedValue({ "session.archived.n1.s1": "1" });
  mockClient.sendPrompt.mockResolvedValue("ok");
  render(<ControlConsole initialNodeID="n1" initialSessionID="s1" />);
  const input = await screen.findByPlaceholderText(/Ask OpenCode/);
  fireEvent.change(input, { target: { value: "继续验证" } });
  fireEvent.click(screen.getByLabelText("Send prompt"));
  await waitFor(() =>
    expect(mockClient.setPreference).toHaveBeenCalledWith("session.archived.n1.s1", ""),
  );
});

it("发送失败不取消归档", async () => {
  mockClient.getPreferences.mockResolvedValue({ "session.archived.n1.s1": "1" });
  mockClient.sendPrompt.mockRejectedValue(new Error("boom"));
  render(<ControlConsole initialNodeID="n1" initialSessionID="s1" />);
  const input = await screen.findByPlaceholderText(/Ask OpenCode/);
  fireEvent.change(input, { target: { value: "继续验证" } });
  fireEvent.click(screen.getByLabelText("Send prompt"));
  await waitFor(() => expect(mockClient.sendPrompt).toHaveBeenCalled());
  expect(mockClient.setPreference).not.toHaveBeenCalledWith("session.archived.n1.s1", "");
});
```

- [ ] **Step 6: 跑测试确认通过**

Run: `cd frontend && pnpm --filter @lework/control-ui exec vitest run src/sessions/use-session-archive.test.tsx src/console.test.tsx`
Expected: PASS。

- [ ] **Step 7: 提交**

```bash
git add frontend/packages/control-ui/src/sessions/use-session-archive.ts frontend/packages/control-ui/src/sessions/use-session-archive.test.tsx frontend/packages/control-ui/src/console.tsx frontend/packages/control-ui/src/console.test.tsx
git commit -m "feat(control-ui): 控制台接入会话归档"
```

---

### Task 4: 控制面项目页归档

**Files:**
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/project-view.tsx`
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/project-view.test.tsx`

**Interfaces:**
- Consumes: `useSessionArchive`、`sortSessionsByActivity` 的归档参数。
- Produces: 项目页会话列表支持归档切换；删除会话后清空归档偏好。

- [ ] **Step 1: 补测试 mock 与失败测试**

在 `project-view.test.tsx` 的 mock 增加 `getPreferences`、`setPreference`。增加：

```tsx
it("项目页归档行降序显示，点勾选写入偏好", async () => {
  mockClient.getPreferences.mockResolvedValue({ "session.archived.n1.s1": "1" });
  render(<ProjectView projectKey="p1" onBack={vi.fn()} onOpenSession={vi.fn()} onOpenFiles={vi.fn()} />);
  const title = await screen.findByText("修复登录");
  expect(title.className).toContain("line-through");
  fireEvent.click(screen.getByLabelText("取消归档"));
  expect(mockClient.setPreference).toHaveBeenCalledWith("session.archived.n1.s1", "");
});
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd frontend && pnpm --filter @lework/control-ui exec vitest run src/console-app/control-plane/project-view.test.tsx`
Expected: FAIL。

- [ ] **Step 3: 实现项目页**

- 调用 `useSessionArchive(client)`。
- `projectSessions` 排序传入 `(ref) => isArchived(ref.nodeID, ref.session.id)`。
- 行内增加勾选按钮（兄弟节点，不嵌套在会话按钮里）；归档标题 `text-muted-foreground line-through`。
- 删除成功后 `void setArchived(dialog.ref.nodeID, dialog.ref.session.id, false)`。

- [ ] **Step 4: 跑测试确认通过**

Run: `cd frontend && pnpm --filter @lework/control-ui exec vitest run src/console-app/control-plane/project-view.test.tsx`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/control-ui/src/console-app/control-plane/project-view.tsx frontend/packages/control-ui/src/console-app/control-plane/project-view.test.tsx
git commit -m "feat(control-ui): 项目页支持会话归档"
```

---

### Task 5: 控制面首页最近任务归档

**Files:**
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/new-task-view.tsx`
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/new-task-view.test.tsx`

**Interfaces:**
- Consumes: `useSessionArchive`、`sortSessionsByActivity` 的归档参数。
- Produces: 首页最近任务支持归档切换与降序显示。

- [ ] **Step 1: 补失败测试**

在 `new-task-view.test.tsx` 增加：

```tsx
it("最近任务归档后加删除线并写入偏好", async () => {
  mockClient.listSessions.mockResolvedValue([
    { id: "s1", title: "修复登录", projectID: "p1", directory: "/work/demo", updatedAt: "2026-11-30T10:00:00Z" },
  ]);
  mockClient.getPreferences.mockResolvedValue({ "session.archived.n1.s1": "1" });
  render(<NewTaskView onOpenSession={vi.fn()} />);
  const title = await screen.findByText("修复登录");
  expect(title.className).toContain("line-through");
  fireEvent.click(screen.getByLabelText("取消归档"));
  expect(mockClient.setPreference).toHaveBeenCalledWith("session.archived.n1.s1", "");
});
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd frontend && pnpm --filter @lework/control-ui exec vitest run src/console-app/control-plane/new-task-view.test.tsx`
Expected: FAIL。

- [ ] **Step 3: 实现首页**

- 调用 `useSessionArchive(client)`。
- `recent` 排序传入归档判断。
- 行从 `<button>` 改为“勾选按钮 + 会话按钮”的兄弟结构；归档标题加删除线。
- 新任务创建流程不变。

- [ ] **Step 4: 跑测试确认通过**

Run: `cd frontend && pnpm --filter @lework/control-ui exec vitest run src/console-app/control-plane/new-task-view.test.tsx`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/control-ui/src/console-app/control-plane/new-task-view.tsx frontend/packages/control-ui/src/console-app/control-plane/new-task-view.test.tsx
git commit -m "feat(control-ui): 首页最近任务支持会话归档"
```

---

### Task 6: 手机端排序与分组归档参数

**Files:**
- Modify: `frontend/apps/mobile/src/sessions/select.ts`
- Modify: `frontend/apps/mobile/src/sessions/select.test.ts`
- Modify: `frontend/apps/mobile/src/sidebar/model.ts`
- Modify: `frontend/apps/mobile/src/sidebar/model.test.ts`

**Interfaces:**
- Consumes: `Session` 类型。
- Produces:
  - `sortSessionsByActivity(refs: ProjectSessionRef[], isArchived?: (ref: ProjectSessionRef) => boolean): ProjectSessionRef[]`
  - `selectSiblingSessions(sessions: Session[], projectKey: string, canonical: string, isArchived?: (session: Session) => boolean): Session[]`
  - `buildSidebarGroups(projects, sessions, onlineNodeIDs, inboxKey?, stateOf?, isArchived?): SidebarGroup[]`

- [ ] **Step 1: 写排序与兄弟会话失败测试**

在 `src/sessions/select.test.ts` 增加：

```ts
it("归档会话排到未归档之后", () => {
  const refs = [
    { nodeID: "n1", session: session("done", "2026-11-30T04:00:00Z") },
    { nodeID: "n1", session: session("active", "2026-11-30T01:00:00Z") },
  ];
  const sorted = sortSessionsByActivity(refs, (ref) => ref.session.id === "done");
  expect(sorted.map((ref) => ref.session.id)).toEqual(["active", "done"]);
});
```

在 `selectSiblingSessions` 用例中再加一条：传入 `(s) => s.id === "done"` 时归档排在最后。

- [ ] **Step 2: 跑测试确认失败**

Run: `cd frontend && pnpm --filter @lework/mobile exec vitest run src/sessions/select.test.ts`
Expected: FAIL。

- [ ] **Step 3: 实现 `select.ts`**

- `sortSessionsByActivity` 增加可选参数，排序后稳定分区。
- `selectSiblingSessions` 增加可选参数并透传给排序。

- [ ] **Step 4: 写侧栏分组失败测试**

在 `src/sidebar/model.test.ts` 增加：

```ts
it("归档会话让位给未归档，等待审批也不插队", () => {
  const sessions = [
    { nodeID: "node-1", session: session("done", "2026-11-14T13:00:00Z") },
    { nodeID: "node-1", session: session("active", "2026-11-14T10:00:00Z") },
  ];
  const [group] = buildSidebarGroups(
    [project()],
    sessions,
    ["node-1"],
    undefined,
    () => "idle",
    (_node, id) => id === "done",
  );
  expect(group.recent.map((row) => row.session.id)).toEqual(["active", "done"]);
});
```

- [ ] **Step 5: 跑测试确认失败**

Run: `cd frontend && pnpm --filter @lework/mobile exec vitest run src/sidebar/model.test.ts`
Expected: FAIL。

- [ ] **Step 6: 实现 `sidebar/model.ts`**

与 Task 2 相同的选择规则：非归档优先占名额，归档只在空余名额出现；`latestActivity` 优先非归档；全组归档时退回归档时间。

- [ ] **Step 7: 跑测试确认通过**

Run: `cd frontend && pnpm --filter @lework/mobile exec vitest run src/sessions/select.test.ts src/sidebar/model.test.ts`
Expected: PASS。

- [ ] **Step 8: 提交**

```bash
git add frontend/apps/mobile/src/sessions/select.ts frontend/apps/mobile/src/sessions/select.test.ts frontend/apps/mobile/src/sidebar/model.ts frontend/apps/mobile/src/sidebar/model.test.ts
git commit -m "feat(mobile): 会话列表支持归档排序"
```

---

### Task 7: 手机端归档状态与 AppShell 接线

**Files:**
- Modify: `frontend/apps/mobile/src/projects/use-projects.ts`
- Modify: `frontend/apps/mobile/src/ui/app-shell.tsx`
- Modify: `frontend/apps/mobile/src/ui/app-shell-context.ts`（如需要补充类型注释）
- Modify: `frontend/apps/mobile/src/sessions/use-project-sessions.ts`

**Interfaces:**
- Consumes: Task 1 的归档工具；Task 6 的排序参数。
- Produces:
  - `ProjectsState.archived: ReadonlySet<string>`
  - `ProjectsState.isArchived: (nodeID: string, sessionID: string) => boolean`
  - `ProjectsState.setArchived: (nodeID: string, sessionID: string, archived: boolean) => Promise<void>`
  - `useProjectSessions(settings, project, nodeIDs, isArchived?)`

- [ ] **Step 1: 实现 `useProjects` 归档状态**

- 从 `preferences` useMemo 出 `archived = archivedSessionKeys(preferences)`。
- `isArchived` 用 `isSessionArchived(archived, ...)`。
- `setArchived` 用 `withSessionArchived` 乐观更新 `preferences`，调用 `setPreference` 失败时反向回滚。
- 现有事件刷新会重新拉 preferences，跨设备变更随刷新生效。

- [ ] **Step 2: 在 `app-shell.tsx` 接入**

- `buildSidebarGroups(..., sessionState, projects.isArchived)`。
- `recentSessions = sortSessionsByActivity(sidebar.sessions, (ref) => projects.isArchived(ref.nodeID, ref.session.id))`。
- 更新 `useMemo` 依赖。

- [ ] **Step 3: 给 `useProjectSessions` 增加归档参数**

签名增加可选 `isArchived`，排序时透传；`useEffect` 依赖包含它。

- [ ] **Step 4: 跑移动端现有测试与 typecheck**

Run: `cd frontend && pnpm --filter @lework/mobile exec vitest run src/sessions src/sidebar src/projects`
Run: `cd frontend && pnpm --filter @lework/mobile typecheck`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/apps/mobile/src/projects/use-projects.ts frontend/apps/mobile/src/ui/app-shell.tsx frontend/apps/mobile/src/ui/app-shell-context.ts frontend/apps/mobile/src/sessions/use-project-sessions.ts
git commit -m "feat(mobile): 接入会话归档状态"
```

---

### Task 8: 手机端任务列表展示与自动取消归档

**Files:**
- Modify: `frontend/apps/mobile/src/ui/session-row.tsx`
- Modify: `frontend/apps/mobile/src/ui/app-drawer.tsx`
- Modify: `frontend/apps/mobile/app/index.tsx`
- Modify: `frontend/apps/mobile/app/projects/[key].tsx`
- Modify: `frontend/apps/mobile/app/session/[node]/[id].tsx`

**Interfaces:**
- Consumes: `ProjectsState.isArchived` / `setArchived`；Task 6 的排序。
- Produces: 手机端所有主任务列表可归档/取消归档，归档行灰度删除线，发送成功后自动取消归档。

- [ ] **Step 1: 扩展 `SessionRow`**

Props 增加：

```ts
archived?: boolean;
onToggleArchived?: () => void;
```

标题行左侧加一个可点的 `✓` / `○`，`accessibilityLabel` 为“取消归档” / “归档会话”。归档标题样式：

```ts
titleArchived: { color: colors.textMuted, textDecorationLine: "line-through" },
```

- [ ] **Step 2: 首页最近会话与项目页接线**

- 两个页面都从 `useAppShell()` 取 `projects.isArchived`、`projects.setArchived`。
- 传给 `<SessionRow archived={...} onToggleArchived={() => void projects.setArchived(...)} />`。
- 项目页 `useProjectSessions(..., projects.isArchived)`。

- [ ] **Step 3: 抽屉项目分组接线**

- `ProjectGroup` 增加 `archivedOf`、`onToggleArchived` props。
- 行样式按归档加删除线与灰度；点击勾选不触发打开会话。
- `AppDrawer` 从 `projects.isArchived` / `projects.setArchived` 接线。

- [ ] **Step 4: 会话页接线**

- `siblings` 的 `selectSiblingSessions(..., projects.isArchived)`。
- `SessionSwitcher` 增加归档样式：归档标题灰度 + 删除线；只展示不切换。
- `submit` 在 `runSend` 成功后：

```ts
if (projects.isArchived(nodeID, sessionID)) {
  await projects.setArchived(nodeID, sessionID, false);
}
```

发送失败抛错时不会执行到这一行。

- [ ] **Step 5: 跑移动端 typecheck 与测试**

Run: `cd frontend && pnpm --filter @lework/mobile typecheck`
Run: `cd frontend && pnpm --filter @lework/mobile exec vitest run src`
Expected: PASS。

- [ ] **Step 6: 提交**

```bash
git add frontend/apps/mobile/src/ui/session-row.tsx frontend/apps/mobile/src/ui/app-drawer.tsx frontend/apps/mobile/app/index.tsx "frontend/apps/mobile/app/projects/[key].tsx" "frontend/apps/mobile/app/session/[node]/[id].tsx"
git commit -m "feat(mobile): 任务列表支持会话归档"
```

---

### Task 9: 文档索引与全量前端校验

**Files:**
- Modify: `docs/README.md`

**Interfaces:**
- Consumes: 前序任务全部完成。
- Produces: 设计/计划文档可发现；前端测试与类型检查通过。

- [ ] **Step 1: 更新文档索引**

在 `docs/README.md` 的“技术设计”表增加两行：

```md
| [design/2026-11-30-session-archive-design.md](design/2026-11-30-session-archive-design.md) | 会话逻辑归档方案 |
| [design/2026-11-30-session-archive-implementation-plan.md](design/2026-11-30-session-archive-implementation-plan.md) | 会话逻辑归档实现计划 |
```

- [ ] **Step 2: 安装依赖**

Run: `cd frontend && pnpm install --frozen-lockfile --ignore-scripts`
Expected: 成功。

- [ ] **Step 3: 跑相关测试**

Run:

```bash
cd frontend
pnpm --filter @lework/api test
pnpm --filter @lework/control-ui test
pnpm --filter @lework/mobile test
```

Expected: 全部 PASS。

- [ ] **Step 4: 跑全量 typecheck**

Run: `cd frontend && pnpm typecheck`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add docs/README.md
git commit -m "docs: 收录会话逻辑归档设计与计划"
```

---

## Self-Review

- **Spec coverage:** 共享键/解析（Task 1）、控制面三处列表（Task 2–5）、手机三处主列表 + 会话切换器展示（Task 6–8）、自动取消归档（Task 3、Task 8）、排序与等待审批规则（Task 2、Task 6）、失败降级（Task 3、Task 7）均有任务覆盖。
- **Placeholder scan:** 无 TBD；每个测试步骤包含具体断言，每个实现步骤包含签名或规则。
- **Type consistency:** `isArchived(nodeID, sessionID)`、`setArchived(nodeID, sessionID, archived)`、`archivedSessionKeys` / `withSessionArchived` 在控制面与手机端命名一致。
- **Review Focus:** 五个风险点分别落在 Task 1（跨节点键）、Task 2（归档+待审批）、Task 3（读写失败、发送失败）、Task 6（手机排序）。
