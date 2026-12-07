# PC 控制台侧栏完整逻辑 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把会话列表数据从 `ControlConsole` 上移到 `ConsoleShell`，让侧栏在每一页都有稳定的「最近会话」，并让选中会话跨路由保留、写进 URL。

**Architecture:** 新增 `ConsoleWorkspaceProvider` 持有节点/项目/会话/overview/已读/归档/选中/SSE；`ConsoleShell` 在 `Shell` 外层挂 Provider，并在 `Shell` 内用 portal 把 `SessionSidebar` 渲染进侧栏挂载点。`ControlConsole` 退化为只持有当前会话面板数据。

**Tech Stack:** React 19、TypeScript、Next.js（web/control-plane）、react-router（desktop）、Vitest + Testing Library、Tailwind 变量与现有 `lework-*` 样式。

**Spec:** `docs/design/2026-12-07-pc-console-sidebar-logic-design.md`

## Global Constraints

- 不改 `frontend/apps/mobile`；窄屏浏览器行为保持现状。
- 不新增后端接口；SSE 全应用仍只有一条连接。
- 业务数据禁止用 `map[string]interface{}`；前端不引入 `any`。
- import 分组、Tab 缩进、单行 <120 字符；提交信息用中文，`type(scope): subject`。
- 不做 768–1023 抽屉、导航组折叠。
- 命令均在 `frontend/` 下用 pnpm；全量检查用 `pnpm -r typecheck && pnpm -r test && pnpm --filter @lework/control-plane build`。
- 侧栏宽度/收起继续走 `useLayoutStore`，不另建存储。
- 选中会话持久化键固定为 `lework.console.selection`。

## Review Focus

- 直接打开 `/workspaces/console?node=…&session=…` 时，必须恢复该会话，不能被持久化选中或自动兜底覆盖。
- 在非控制台页点会话，必须 push 进入控制台；在控制台内点会话，必须 replace，不能把后退历史塞满。
- 节点离线或会话被删除后，选中不能停留在不存在的会话上。
- 项目分组标题点击不得再触发导航；「查看全部」仍必须能进项目页。
- 收起/展开按钮在两种状态下都必须渲染在内容标题栏同一位置。

---

### Task 1: 会话一级入口与路由激活

**Files:**
- Modify: `frontend/packages/app-ui/components/layout/route-active.ts`
- Modify: `frontend/packages/app-ui/components/layout/LeftRail.tsx:40-47`
- Modify: `frontend/packages/control-ui/src/console-app/navigation.ts`
- Test: `frontend/packages/app-ui/components/layout/route-active.test.ts`
- Test: `frontend/packages/control-ui/src/console-app/navigation.test.ts`
- Test: `frontend/packages/app-ui/components/layout/LeftRail.test.tsx`

**Interfaces:**
- Produces: `AppRoute = "chat" | "console" | "workspaces" | "schedules" | "nodes" | "pending" | "settings"`。
- Produces: `isRouteActive("/workspaces/console", "console") === true`，且对 `"workspaces"` 为 `false`。
- Produces: `createConsoleNavigation` 的 `goToRoute("console") === "/workspaces/console"`。

- [ ] **Step 1: 写失败测试**

在 `route-active.test.ts` 追加：

```ts
it("控制台只激活会话入口", () => {
  expect(isRouteActive("/workspaces/console", "console")).toBe(true);
  expect(isRouteActive("/workspaces/console", "workspaces")).toBe(false);
});

it("项目子路径仍激活项目入口", () => {
  expect(isRouteActive("/workspaces", "workspaces")).toBe(true);
  expect(isRouteActive("/workspaces/p1", "workspaces")).toBe(true);
});
```

在 `navigation.test.ts` 追加：

```ts
it("会话入口指向控制台路径", () => {
  const pushed: string[] = [];
  const nav = createConsoleNavigation({ pathname: "/chat", push: (p) => pushed.push(p) });
  nav.goToRoute("console");
  expect(pushed).toEqual(["/workspaces/console"]);
});
```

- [ ] **Step 2: 跑测试确认失败**

Run: `pnpm --filter @lework/app-ui test -- route-active`、`pnpm --filter @lework/control-ui test -- navigation`
Expected: 类型错误或断言失败。

- [ ] **Step 3: 实现**

`route-active.ts`：`AppRoute` 加 `"console"`；`isRouteActive` 对 `console` 精确匹配，对 `workspaces` 排除 `/workspaces/console` 及其子路径。

`LeftRail.tsx`：`primaryNav` 在「新任务」后插入

```tsx
{ route: "console", label: "会话", icon: <MessagesSquare className="size-5" /> },
```

并在 lucide 导入中加入 `MessagesSquare`。

`navigation.ts`：`viewPaths` 增加 `console: consoleRoutes.workspacesConsole`。

- [ ] **Step 4: 跑测试确认通过**

Run: `pnpm --filter @lework/app-ui test -- route-active LeftRail`、`pnpm --filter @lework/control-ui test -- navigation`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/app-ui/components/layout/route-active.ts \
  frontend/packages/app-ui/components/layout/LeftRail.tsx \
  frontend/packages/control-ui/src/console-app/navigation.ts \
  frontend/packages/app-ui/components/layout/route-active.test.ts \
  frontend/packages/app-ui/components/layout/LeftRail.test.tsx \
  frontend/packages/control-ui/src/console-app/navigation.test.ts
git commit -m "feat(app-ui): 增加会话一级入口并修正路由激活"
```

---

### Task 2: 统一收起/展开控件

**Files:**
- Modify: `frontend/packages/app-ui/components/layout/sidebar-slot.tsx`
- Modify: `frontend/packages/app-ui/components/layout/Shell.tsx:55-62`
- Modify: `frontend/packages/app-ui/components/layout/LeftRail.tsx:273-296`（删除品牌行按钮）
- Modify: `frontend/packages/control-ui/src/components/page-header.tsx`
- Modify: `frontend/packages/control-ui/src/components/session-panel.tsx:135-150,190`
- Rename: `frontend/packages/control-ui/src/components/sidebar-reopen-button.tsx` → `sidebar-toggle-button.tsx`
- Rename/Test: `frontend/packages/control-ui/src/components/sidebar-reopen-button.test.tsx` → `sidebar-toggle-button.test.tsx`
- Modify: `frontend/packages/styles/globals.css:571-592`（删除 `.lework-sidebar-toggle`）
- Test: `frontend/packages/app-ui/components/layout/sidebar-slot.test.tsx`

**Interfaces:**
- Produces: `useSidebarSlot()` 返回 `{ available, element, collapsed, expand, toggle }`。
- Produces: `<SidebarToggleButton className?>`；展开态 aria-label「收起侧栏」，收起态「展开侧栏」。
- Consumes: Task 1 的 `AppRoute` 不受影响。

- [ ] **Step 1: 写失败测试**

`sidebar-slot.test.tsx` 追加：

```tsx
it("toggle 在两个方向都能翻转", () => {
  const toggle = vi.fn();
  render(
    <SidebarSlotProvider element={null} collapsed toggle={toggle}>
      <Probe />
    </SidebarSlotProvider>,
  );
  fireEvent.click(screen.getByRole("button", { name: "切换侧栏" }));
  expect(toggle).toHaveBeenCalledOnce();
});
```

`sidebar-toggle-button.test.tsx` 改为：

```tsx
it("展开态提供收起入口", () => {
  const toggle = vi.fn();
  render(
    <SidebarSlotProvider element={null} collapsed={false} toggle={toggle}>
      <SidebarToggleButton />
    </SidebarSlotProvider>,
  );
  fireEvent.click(screen.getByRole("button", { name: "收起侧栏" }));
  expect(toggle).toHaveBeenCalledOnce();
});

it("收起态提供展开入口，且没有宿主时不渲染", () => {
  render(
    <SidebarSlotProvider element={null} collapsed toggle={() => undefined}>
      <SidebarToggleButton />
    </SidebarSlotProvider>,
  );
  expect(screen.getByRole("button", { name: "展开侧栏" })).toBeTruthy();

  cleanup();
  render(<SidebarToggleButton />);
  expect(screen.queryByRole("button")).toBeNull();
});
```

- [ ] **Step 2: 跑测试确认失败**

Run: `pnpm --filter @lework/app-ui test -- sidebar-slot`、`pnpm --filter @lework/control-ui test -- sidebar-toggle`
Expected: FAIL（toggle / 组件不存在）。

- [ ] **Step 3: 实现**

`sidebar-slot.tsx`：context 与 hook 增加 `toggle`；provider props 增加 `toggle?: () => void`，缺省 `() => undefined`。

`Shell.tsx` 传 `toggle={() => setLeftRailCollapsed(!leftRailCollapsed)}`。

`LeftRail.tsx` 删除 `.lework-brand-actions` 整段（只放收起按钮）与 `ChevronsLeft/ChevronsRight` 导入；`globals.css` 删除 `.lework-sidebar-toggle` 两条规则。

新建 `sidebar-toggle-button.tsx`：

```tsx
export function SidebarToggleButton({ className }: { className?: string }) {
  const { available, collapsed, toggle } = useSidebarSlot();
  if (!available) return null;
  return (
    <Button variant="ghost" size="icon-sm" className={className}
      onClick={toggle}
      aria-label={collapsed ? "展开侧栏" : "收起侧栏"}
      title={collapsed ? "展开侧栏 (Ctrl+B)" : "收起侧栏 (Ctrl+B)"}>
      {collapsed ? <PanelLeftOpen className="size-4" /> : <PanelLeftClose className="size-4" />}
    </Button>
  );
}
```

`PageHeader` 与 `SessionPanel` 的两处标题栏（有会话、空态）都换成该组件，位置保持最左 `-ml-1`，去掉旧的「只在收起时渲染」逻辑。

- [ ] **Step 4: 跑测试确认通过**

Run: `pnpm --filter @lework/app-ui test -- sidebar-slot LeftRail Shell`、`pnpm --filter @lework/control-ui test -- sidebar-toggle`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/app-ui/components/layout frontend/packages/control-ui/src/components \
  frontend/packages/styles/globals.css
git commit -m "feat(app-ui): 收起与展开共用内容标题栏同一控件"
```

---

### Task 3: 选中会话持久化模块

**Files:**
- Create: `frontend/packages/control-ui/src/sessions/selection-storage.ts`
- Test: `frontend/packages/control-ui/src/sessions/selection-storage.test.ts`

**Interfaces:**
- Produces: `SELECTION_STORAGE_KEY = "lework.console.selection"`。
- Produces: `readPersistedSelection(): ConsoleSelection | null`，`persistSelection(selection: ConsoleSelection): void`，`clearPersistedSelection(): void`。
- Produces: `ConsoleSelection = { nodeID: string; sessionID: string }`（定义在本文件，Provider 复用）。
- 行为：localStorage 缺失、JSON 损坏、字段为空或非字符串时一律返回 `null`，不抛错。

- [ ] **Step 1: 写失败测试**

```ts
it("往返读写选中会话", () => {
  persistSelection({ nodeID: "n1", sessionID: "s1" });
  expect(readPersistedSelection()).toEqual({ nodeID: "n1", sessionID: "s1" });
  clearPersistedSelection();
  expect(readPersistedSelection()).toBeNull();
});

it("损坏内容按没有处理", () => {
  localStorage.setItem(SELECTION_STORAGE_KEY, "{oops");
  expect(readPersistedSelection()).toBeNull();
  localStorage.setItem(SELECTION_STORAGE_KEY, JSON.stringify({ nodeID: "", sessionID: 3 }));
  expect(readPersistedSelection()).toBeNull();
});
```

- [ ] **Step 2: 跑测试确认失败**

Run: `pnpm --filter @lework/control-ui test -- selection-storage`
Expected: FAIL（模块不存在）。

- [ ] **Step 3: 实现**

用 `try/catch` 包住 `localStorage` 读写；`typeof window === "undefined"` 时读返回 `null`、写空操作。类型守卫检查两个字段都是非空字符串。

- [ ] **Step 4: 跑测试确认通过**

Run: `pnpm --filter @lework/control-ui test -- selection-storage`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/control-ui/src/sessions/selection-storage.ts \
  frontend/packages/control-ui/src/sessions/selection-storage.test.ts
git commit -m "feat(control-ui): 增加控制台选中会话的本地持久化"
```

---

### Task 4: ConsoleWorkspaceProvider 数据层

**Files:**
- Create: `frontend/packages/control-ui/src/console-app/workspace-provider.tsx`
- Test: `frontend/packages/control-ui/src/console-app/workspace-provider.test.tsx`
- Modify: `frontend/packages/control-ui/src/index.ts`（导出 `ConsoleWorkspaceProvider`、`useConsoleWorkspace`）

**Interfaces:**
- Consumes: `useControlApi()`、`useWorkspaceSessions(client, onlineNodeIDs)`、`useSessionArchive(client)`、`readWatermarks`/`markRead`、`isUnread`/`watermarkKey`。
- Produces: `ConsoleWorkspace` 类型（第 4.1 节；本任务先实现数据字段、`refresh`、`errors`、`loading`）。
- Produces: `useConsoleWorkspace(): ConsoleWorkspace`；无 Provider 时抛 `Error("ConsoleWorkspaceProvider is missing")`。

- [ ] **Step 1: 写失败测试**

用探针组件读取 hook：

```tsx
function Probe() {
  const ws = useConsoleWorkspace();
  return <div data-testid="probe">{ws.sessions.map((s) => s.session.id).join(",")}</div>;
}

it("拉取节点、项目与在线节点会话", async () => {
  render(
    <ConsoleWorkspaceProvider navigation={nav}>
      <Probe />
    </ConsoleWorkspaceProvider>,
    { wrapper: ApiWrapper },
  );
  await waitFor(() => expect(screen.getByTestId("probe").textContent).toContain("s1"));
  expect(mockClient.listNodes).toHaveBeenCalled();
  expect(mockClient.listProjects).toHaveBeenCalled();
  expect(mockClient.listSessions).toHaveBeenCalledWith("n1");
  expect(mockClient.listSessions).not.toHaveBeenCalledWith("offline");
});
```

- [ ] **Step 2: 跑测试确认失败**

Run: `pnpm --filter @lework/control-ui test -- workspace-provider`
Expected: FAIL（模块不存在）。

- [ ] **Step 3: 实现数据层**

- `nodes`：挂载即拉取，`setInterval` 15s；`onlineNodeIDs` 由 `connected` 节点组成。
- `projects`：挂载拉取，失败只记录 `errors.projects`。
- `sessions`：`useWorkspaceSessions(client, onlineNodeIDs)`。
- `overview`：挂载拉取，失败静默。
- `watermarks`：挂载时 `readWatermarks()`。
- 归档：`useSessionArchive(client)`。
- `refresh()`：项目、overview、workspace sessions、归档 reload。
- 派生 `unreadOf`、`stateOf`、`pendingOf`、`archivedOf`、`markedArchivedOf`、`toggleArchived`。
- context value 用 `useMemo`，依赖逐项列出。
- 本任务暂不实现 selection / events / 导航方法（留 Task 5、6），但类型上先占位会破坏编译；因此本任务先只定义已实现字段的类型，后续任务再扩展。**不要**引用 `navigation`/`onOpenProject` 参数，留到 Task 5 加。

- [ ] **Step 4: 跑测试确认通过**

Run: `pnpm --filter @lework/control-ui test -- workspace-provider`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/control-ui/src/console-app/workspace-provider.tsx \
  frontend/packages/control-ui/src/console-app/workspace-provider.test.tsx \
  frontend/packages/control-ui/src/index.ts
git commit -m "feat(control-ui): 上移侧栏数据到 ConsoleWorkspaceProvider"
```

---

### Task 5: 选中状态机与 URL 同步

**Files:**
- Modify: `frontend/packages/control-ui/src/console-app/workspace-provider.tsx`
- Modify: `frontend/packages/control-ui/src/console-app/navigation.ts`
- Modify: `frontend/packages/app-ui/components/layout/LeftRail.tsx:24-29`（`AppNavigation` 加 `replacePath`）
- Test: `frontend/packages/control-ui/src/console-app/workspace-provider.test.tsx`
- Test: `frontend/packages/control-ui/src/console-app/navigation.test.ts`

**Interfaces:**
- Produces: `AppNavigation.replacePath?: (path: string) => void`。
- Produces: Provider 增加 `selection`、`selectedNode`、`selectedSession`、`selectSession`、`syncRouteSelection`、`ensureSelection`。
- Produces: `createConsoleNavigation({ pathname, push, replace? })` 返回的 `replacePath`。
- 规则：URL 选中优先；裸控制台保留上次选中；非控制台点击 push；控制台内 replace。

- [ ] **Step 1: 写失败测试**

```tsx
it("URL 选中优先于持久化选中", async () => {
  persistSelection({ nodeID: "n1", sessionID: "s2" });
  const nav = makeNav("/workspaces/console");
  render(<Harness nav={nav} url={{ nodeID: "n1", sessionID: "s1" }} />, { wrapper: ApiWrapper });
  await waitFor(() => expect(screen.getByTestId("selection").textContent).toBe("n1/s1"));
});

it("控制台内选中走 replace，其它页面走 push", async () => {
  const nav = makeNav("/workspaces/console");
  render(<Harness nav={nav} />, { wrapper: ApiWrapper });
  await act(async () => screen.getByText("选择 s1").click());
  expect(nav.replacePath).toHaveBeenCalledWith("/workspaces/console?node=n1&session=s1");
  expect(nav.goToPath).not.toHaveBeenCalled();
});

it("其它页面选中会话会进入控制台", async () => {
  const nav = makeNav("/nodes");
  render(<Harness nav={nav} />, { wrapper: ApiWrapper });
  await act(async () => screen.getByText("选择 s1").click());
  expect(nav.goToPath).toHaveBeenCalledWith("/workspaces/console?node=n1&session=s1");
});
```

`navigation.test.ts` 追加：`replace` 被透传为 `replacePath`。

- [ ] **Step 2: 跑测试确认失败**

Run: `pnpm --filter @lework/control-ui test -- workspace-provider navigation`
Expected: FAIL。

- [ ] **Step 3: 实现**

`AppNavigation` 加 `replacePath?`；`createConsoleNavigation` 接收可选 `replace` 并映射。

Provider：
- `selection` state；挂载时 `readPersistedSelection()` 作为初始值。
- 校验 effect：`nodesLoading`、`sessionsLoading` 都为 false 时，若 `selection` 不存在于 `nodes` + `sessions`，清空并 `clearPersistedSelection()`。
- `syncRouteSelection(node, session)`：两者都非空且与当前不同才更新；写入持久化。
- `ensureSelection()`：仅 `currentPath === consoleRoutes.workspacesConsole`、`selection === null`、会话已加载且非空时，选 `updatedAt` 最新的一条（优先未归档），写持久化，不 `markRead`。
- `selectSession(nodeID, sessionID)`：`markRead`、更新持久化、`setSelection`；若当前不在控制台，`navigation.goToPath(consoleSessionPath(nodeID, sessionID))`。
- URL effect：在控制台路由下，用 `lastWrittenPath` ref 与目标路径比较；不同则优先 `navigation.replacePath`，否则 `window.history.replaceState`。`selection` 为空时目标为裸 `/workspaces/console`。

- [ ] **Step 4: 跑测试确认通过**

Run: `pnpm --filter @lework/control-ui test -- workspace-provider navigation`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/control-ui/src/console-app/workspace-provider.tsx \
  frontend/packages/control-ui/src/console-app/workspace-provider.test.tsx \
  frontend/packages/control-ui/src/console-app/navigation.ts \
  frontend/packages/control-ui/src/console-app/navigation.test.ts \
  frontend/packages/app-ui/components/layout/LeftRail.tsx
git commit -m "feat(control-ui): 选中会话跨路由保留并同步 URL"
```

---

### Task 6: SSE 分发与导航方法

**Files:**
- Modify: `frontend/packages/control-ui/src/console-app/workspace-provider.tsx`
- Test: `frontend/packages/control-ui/src/console-app/workspace-provider.test.tsx`

**Interfaces:**
- Produces: `events: { connected, subscribe(listener), resyncTick }`。
- Produces: `openNewTask()`、`openProject(key)`。
- Consumes: `useControlEvents(onEvent, onResync)`；Provider props 增加 `navigation?: AppNavigation`、`onOpenProject?: (key: string) => void`。

- [ ] **Step 1: 写失败测试**

```tsx
it("向订阅者分发事件，并刷新会话列表", async () => {
  let emitter: ((event: ControlEvent) => void) | undefined;
  vi.mocked(useControlEvents).mockImplementation((onEvent) => {
    emitter = onEvent;
    return { connected: true };
  });
  const listener = vi.fn();
  render(<Harness onSubscribe={listener} />, { wrapper: ApiWrapper });
  await waitFor(() => expect(emitter).toBeDefined());
  act(() => emitter?.({ type: "session.updated", session_id: "s1" } as ControlEvent));
  expect(listener).toHaveBeenCalled();
  await waitFor(() => expect(mockClient.listSessions).toHaveBeenCalledTimes(2));
});

it("开放导航方法", async () => {
  const nav = makeNav("/nodes");
  render(<NavigationProbe />, { wrapper: ApiWrapper, nav });
  act(() => screen.getByText("新任务").click());
  expect(nav.goToRoute).toHaveBeenCalledWith("chat");
});
```

测试里 mock `../use-control-events`，并保留一个默认实现 `{ connected: false }`。

- [ ] **Step 2: 跑测试确认失败**

Run: `pnpm --filter @lework/control-ui test -- workspace-provider`
Expected: FAIL。

- [ ] **Step 3: 实现**

- `listenersRef = useRef(new Set<...>())`；`subscribe` 增删并返回清理函数。
- `onEvent` 先遍历 listeners，再按事件类型用 250ms 定时器合并刷新：`node.*` 刷新节点，`session.*` / `overview` 相关刷新会话与 overview；`onResync` 递增 `resyncTick` 并全量刷新；`connected` 从 false→true 时补一次对账。
- 卸载时清掉定时器。
- `openNewTask = () => navigation?.goToRoute("chat")`；`openProject = (key) => onOpenProject?.(key) ?? navigation?.goToPath(workspacePath(key))`。

- [ ] **Step 4: 跑测试确认通过**

Run: `pnpm --filter @lework/control-ui test -- workspace-provider`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/control-ui/src/console-app/workspace-provider.tsx \
  frontend/packages/control-ui/src/console-app/workspace-provider.test.tsx
git commit -m "feat(control-ui): 侧栏共享一条 SSE 并按事件刷新"
```

---

### Task 7: ConsoleShell 接线与侧栏桥

**Files:**
- Create: `frontend/packages/control-ui/src/console-app/console-sidebar.tsx`
- Modify: `frontend/packages/control-ui/src/console-app/console-shell.tsx`
- Test: `frontend/packages/control-ui/src/console-app/console-shell.test.tsx`
- Test: `frontend/packages/control-ui/src/console-app/console-sidebar.test.tsx`
- Modify: `frontend/packages/control-ui/src/index.ts`

**Interfaces:**
- Produces: `<ConsoleSessionSidebar embedded? onSelectSession? />`，内部用 `useConsoleWorkspace()` 组装 `SessionSidebar` 的全部 props。
- Produces: `<ConsoleSidebarBridge />`：`useSidebarSlot()` 可用、非窄屏、有 element 时 portal；否则 `null`。
- Consumes: Task 4–6 的 Provider。
- `ConsoleShell` props 增加 `onOpenProject?: (key: string) => void`。

- [ ] **Step 1: 写失败测试**

`console-sidebar.test.tsx`：

```tsx
it("有挂载点时渲染一份会话列表，窄屏不 portal", async () => {
  render(
    <ApiWrapper>
      <ConsoleWorkspaceProvider navigation={makeNav("/nodes")}>
        <SlotHost>
          <ConsoleSidebarBridge />
        </SlotHost>
      </ConsoleWorkspaceProvider>
    </ApiWrapper>,
  );
  await waitFor(() => expect(within(screen.getByTestId("slot")).getByText("演示")).toBeTruthy());
  expect(screen.getAllByText("演示")).toHaveLength(1);
});
```

`console-shell.test.tsx` 增加 mock：

```ts
vi.mock("../use-control-events", () => ({
  useControlEvents: () => ({ connected: false }),
}));
```

并在现有用例中断言 `content` 仍渲染、`ConsoleShell` 不再因 Provider 缺方法报错。

- [ ] **Step 2: 跑测试确认失败**

Run: `pnpm --filter @lework/control-ui test -- console-sidebar console-shell`
Expected: FAIL。

- [ ] **Step 3: 实现**

`console-sidebar.tsx`：

```tsx
export function ConsoleSessionSidebar({ embedded = true, onSelectSession }: {
  embedded?: boolean;
  onSelectSession?: (nodeID: string, sessionID: string) => void;
}) {
  const ws = useConsoleWorkspace();
  return (
    <SessionSidebar
      projects={ws.projects}
      sessions={ws.sessions}
      nodes={ws.nodes}
      selectedNodeID={ws.selection?.nodeID ?? null}
      selectedSessionID={ws.selection?.sessionID ?? null}
      onSelectSession={onSelectSession ?? ws.selectSession}
      onNewTask={ws.openNewTask}
      onOpenProject={ws.openProject}
      loading={ws.loading.sessions}
      error={ws.errors.sessions}
      stateOf={ws.stateOf}
      pendingOf={ws.pendingOf}
      archivedOf={ws.archivedOf}
      markedArchivedOf={ws.markedArchivedOf}
      unreadOf={ws.unreadOf}
      onToggleArchived={ws.toggleArchived}
      onRefresh={ws.refresh}
      embedded={embedded}
    />
  );
}
```

`ConsoleSidebarBridge` 用 `useIsMobile()` 和 `useSidebarSlot()`，`createPortal(<ConsoleSessionSidebar />, element)`。

`console-shell.tsx`：在 `ControlAuthGate` 内、`Shell` 外包 `ConsoleWorkspaceProvider navigation={navigation} onOpenProject={onOpenProject}`；`Shell` 子节点最前面渲染 `<ConsoleSidebarBridge />`。

- [ ] **Step 4: 跑测试确认通过**

Run: `pnpm --filter @lework/control-ui test -- console-sidebar console-shell`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/control-ui/src/console-app frontend/packages/control-ui/src/index.ts
git commit -m "feat(control-ui): ConsoleShell 常驻渲染侧栏会话列表"
```

---

### Task 8: ControlConsole 瘦身

**Files:**
- Modify: `frontend/packages/control-ui/src/console.tsx`
- Modify: `frontend/packages/control-ui/src/console.test.tsx`

**Interfaces:**
- Consumes: `useConsoleWorkspace()` 的 `nodes`、`selection`、`selectedNode`、`selectedSession`、`errors`、`events.connected`、`events.subscribe`、`events.resyncTick`。
- 删除：`useSidebarSlot`、`createPortal`、桌面侧栏渲染、节点轮询、项目/会话/overview/归档/水位的本地状态。
- 保留：messages / permissions / forms / catalog / send / interrupt / 通知 / 窄屏 `mobilePane`。
- `ControlConsole` props 保持 `initialNodeID`/`initialSessionID`；删除 `onNewTask`/`onOpenProject`。

- [ ] **Step 1: 改写测试**

`console.test.tsx` 增加 `renderConsole` 辅助函数，统一包一层 `ConsoleWorkspaceProvider`（mock 掉 `use-control-events`），并把原「有侧栏挂载点时把会话列表挂进去」用例移到 Task 7 的 bridge 测试。保留其余消息、节点占位、跨节点选中、窄屏用例，只改成通过 Provider 渲染。

- [ ] **Step 2: 跑测试确认失败**

Run: `pnpm --filter @lework/control-ui test -- console`
Expected: FAIL（Provider 未包裹 / 旧 props 不存在）。

- [ ] **Step 3: 实现**

- `const ws = useConsoleWorkspace();`
- `const selectedNodeID = ws.selection?.nodeID ?? null;`、`selectedSessionID = ws.selection?.sessionID ?? null;`
- `selectedNode = ws.selectedNode`、`selectedSession = ws.selectedSession`。
- 删除本地 `sessions` 拉取 effect；消息/permissions/forms 的 effect 依赖不变。
- URL 同步：`useEffect(() => ws.syncRouteSelection(initialNodeID, initialSessionID), [initialNodeID, initialSessionID])`；挂载后 `useEffect(() => ws.ensureSelection(), [ws])`（Provider 内部会自行 gate）。
- 事件：`useEventRef` 注册 `ws.events.subscribe`；`resyncTick` 变化时重跑面板对账；`connected` 用 `ws.events.connected`。
- `refresh()` 只刷新面板数据；侧栏刷新交给 `ws.refresh`。
- 窄屏分支渲染 `<ConsoleSessionSidebar embedded={false} onSelectSession={(n, s) => { ws.selectSession(n, s); openSessionPane(s); }} />`；`mobilePane` 在选中变化且选中存在时切到 `session`。
- `topError = ws.errors.nodes || ws.errors.projects || messagesError`。

- [ ] **Step 4: 跑测试确认通过**

Run: `pnpm --filter @lework/control-ui test -- console`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/control-ui/src/console.tsx frontend/packages/control-ui/src/console.test.tsx
git commit -m "refactor(control-ui): 控制台只保留当前会话面板数据"
```

---

### Task 9: 侧栏视觉层级

**Files:**
- Modify: `frontend/packages/control-ui/src/components/session-sidebar.tsx:165-215,240-271`
- Modify: `frontend/packages/styles/globals.css`
- Test: `frontend/packages/control-ui/src/components/session-sidebar.test.tsx`（若无则新建）

**Interfaces:**
- 嵌入态标题「最近会话」，隐藏「＋ 新任务」。
- 项目分组标题渲染为 `span`，不传 `onOpen`；「查看全部」保持按钮。
- aside 在嵌入态加 `.lework-sidebar-sessions`。

- [ ] **Step 1: 写失败测试**

```tsx
it("嵌入态不重复新任务，分组名不可点", () => {
  render(<SessionSidebar {...baseProps} embedded />);
  expect(screen.queryByText("＋ 新任务")).toBeNull();
  expect(screen.getByText("最近会话")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "演示" })).toBeNull();
  expect(screen.getByText("查看全部")).toBeTruthy();
});
```

- [ ] **Step 2: 跑测试确认失败**

Run: `pnpm --filter @lework/control-ui test -- session-sidebar`
Expected: FAIL。

- [ ] **Step 3: 实现**

- 标题：`embedded ? "最近会话" : "会话"`。
- `onNewTask` 按钮：`embedded ? null : ...`。
- `GroupHeading` 删除 `onOpen` 分支与 prop；调用处去掉 `onOpen`。
- `aside` className 追加 `embedded && "lework-sidebar-sessions"`。
- `globals.css` 增加：

```css
.lework-sidebar-sessions {
  margin-top: 8px;
  border-top: 1px solid color-mix(in srgb, var(--lework-sidebar-border) 70%, transparent);
}
```

- 空态文案保持「还没有会话，点『新任务』开始」；嵌入态改为「还没有会话」。

- [ ] **Step 4: 跑测试确认通过**

Run: `pnpm --filter @lework/control-ui test -- session-sidebar`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/control-ui/src/components/session-sidebar.tsx \
  frontend/packages/control-ui/src/components/session-sidebar.test.tsx \
  frontend/packages/styles/globals.css
git commit -m "style(control-ui): 会话区独立标题与分隔，移除重复入口"
```

---

### Task 10: 宿主接线与页面清理

**Files:**
- Modify: `frontend/apps/web/components/LeworkShell.tsx`
- Modify: `frontend/apps/control-plane/app/(console)/layout.tsx`
- Modify: `frontend/apps/desktop/src/renderer/src/App.tsx`
- Modify: `frontend/apps/web/app/(shell)/workspaces/console/page.tsx`
- Modify: `frontend/apps/control-plane/app/(console)/workspaces/console/page.tsx`
- Modify: `frontend/apps/desktop/src/renderer/src/routes.tsx:86-98`
- Test: `frontend/apps/desktop/src/renderer/src/__tests__/routes.test.tsx`（如受 props 影响）

**Interfaces:**
- 三端 `createConsoleNavigation` 传 `replace`：
  - web/control-plane：`(path) => router.replace(path)`；
  - desktop：`(path) => navigate(path, { replace: true })`。
- control-plane `ConsoleShell` 传 `onOpenProject={(key) => router.push(\`/workspaces?project=${encodeURIComponent(key)}\`)}`。
- 三个 `ControlConsole` 只保留 `initialNodeID`/`initialSessionID`。

- [ ] **Step 1: 跑受影响测试确认当前基线**

Run: `pnpm --filter @lework/desktop test -- routes`、`pnpm --filter @lework/control-ui test -- console`
Expected: 通过（改动前）。

- [ ] **Step 2: 实现**

按上面的 Interfances 逐项改；web 页面可直接变成

```tsx
<ControlConsole initialNodeID={search.get("node")} initialSessionID={search.get("session")} />
```

control-plane 页面同理，`onOpenProject` 移到 layout。

- [ ] **Step 3: 类型检查与测试**

Run: `pnpm --filter @lework/web typecheck && pnpm --filter @lework/control-plane typecheck && pnpm --filter @lework/desktop typecheck`
Expected: 无 `error TS`。

Run: `pnpm --filter @lework/desktop test`
Expected: PASS。

- [ ] **Step 4: 提交**

```bash
git add frontend/apps/web frontend/apps/control-plane frontend/apps/desktop
git commit -m "feat(apps): 三端接入控制台 URL 替换与会话侧栏"
```

---

### Task 11: 全量验证与手工走查

**Files:** 无新增。

- [ ] **Step 1: 全量检查**

Run:

```bash
cd frontend && pnpm -r typecheck && pnpm -r test && pnpm --filter @lework/control-plane build
```

Expected: 全部通过，控制面静态导出成功。

- [ ] **Step 2: 手工走查**

在 1280 / 1024 / 900 / 375 四个宽度确认设计第 14 节 10 条，重点：

1. 任一页面侧栏都有「最近会话」。
2. 点会话进入控制台、行高亮、URL 带 `?node=&session=`。
3. 刷新控制台仍是同一会话；从项目页点「会话」回到上次会话。
4. 控制台内切换会话时后退历史不被塞满。
5. 收起/展开按钮位置不跳。
6. 项目分组名不再跳页，「查看全部」可进项目页。
7. 375 宽不出现两份会话列表。

- [ ] **Step 3: 提交剩余修正（如有）**

```bash
git add -A
git commit -m "fix(control-ui): 修正侧栏走查问题"
```

## Self-Review 记录

- 规格覆盖：数据归属（Task 4–8）、选中状态机（Task 3、5）、导航（Task 1）、侧栏结构（Task 9）、收起展开（Task 2）、事件（Task 6）、宿主（Task 7、10）、验证（Task 11）。
- 类型一致性：`ConsoleSelection` 只在 `selection-storage.ts` 定义；`ConsoleWorkspace` 字段名在 Task 4–8 统一。
- 延期项：768–1023 抽屉、导航组折叠、离线节点会话快照，均未进入本计划。
