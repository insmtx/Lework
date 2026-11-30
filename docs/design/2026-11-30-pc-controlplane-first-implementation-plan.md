# PC 收敛到控制面 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把 `apps/web`、`apps/desktop`、`apps/control-plane` 的旧企业版页面全部下线，只保留控制面鉴权与「新任务 / 项目 / 我的电脑 / 待处理 / 设置」五个入口。

**Architecture:** `ConsoleShell` 成为唯一鉴权外壳（`ControlApiProvider` + `ControlAuthGate` + 单一 client），`Shell`/`LeftRail` 只负责品牌、导航和账号；所有页面来自 `@lework/control-ui`，路由以 `consoleRoutes` 为唯一事实来源。桌面保留本地反代与自动更新，但服务地址只由用户填一次，主进程派生 `/api` 与 `/v1`。后端 `/v1`、自动化服务与数据表不动。

**Tech Stack:** TypeScript、React、Next.js 16（`apps/web` standalone，`apps/control-plane` static export）、Electron + electron-vite、react-router-dom、pnpm workspace、Vitest、@lework/{api,store,app-ui,control-ui,ui}。

**Spec:** `docs/design/2026-11-30-pc-controlplane-first-design.md`

## Global Constraints

- 不改后端：`backend/**`、`/v1` 路由、自动化服务、组织/项目/任务表全部保留。
- 不新增第二套登录、项目模型或会话状态；会话/消息/Diff/权限以 OpenCode 为准。
- `frontend/packages/control-ui/src/console-app/routes.ts` 是前端路径唯一来源，Web/桌面/内嵌 UI 不各写一份。
- 不提交被 gitignore 的文件（`bundles/`、`.env`、`docs/superpowers`、`webui/dist/` 等）。
- 提交信息用中文，格式 `type(scope): subject`；每个 Task 一个提交。
- 不要停止或重启用户已启动的 dev server / PostgreSQL / NATS / `lework serve` / `lework agent`；验证时另起端口。
- 每个 Task 结束时至少跑该包的 `test` 与 `typecheck`；仓库级全量检查在第 7 个 Task 统一跑。

## Review Focus

- **mid-session 401**：清 cookie 后任意操作应回到 gate 登录/不可达界面，而不是页面散落 401。→ Task 1 的 `console-shell.test.tsx` 覆盖 `onUnauthorized` 重挂 gate。
- **已有私有化桌面升级**：只有 `apiBaseURL` 的旧配置必须自动派生 `controlPlaneBaseURL`，不能继续连 `127.0.0.1:8787`。→ Task 2 的 `desktop-config.test.ts` 覆盖迁移。
- **首次地址填错**：gate 的 `unreachable` 状态必须能改地址并 reload，不能把入口藏在被挡住的设置页后面。→ Task 2 的 `ControlSettingsView` / gate 测试与手动项 4。
- **旧 URL**：`/workbench`、`/projects/*`、`/org/*`、`/automation/*` 等必须落到 `/chat` 或 `/workspaces`，不能 404。→ Task 3 的 Web redirects + 桌面路由测试。
- **本机无管理员**：认领返回 403 `user_required` 时节点页要提示登录控制面账号，而不是静默失败。→ Task 4 的 `NodesView` 错误分支。

## Preflight

动手前先跑一次基线，记录失败项，避免把既有问题算到本次改动：

```bash
cd frontend
git status --short
pnpm typecheck
grep -rn "NewTaskPage\|WorkbenchPage\|ProjectPage\|AutomationListView\|AuthProvider\|PrivateDeploymentGate" packages apps --include=*.ts --include=*.tsx | grep -v node_modules
```

Expected: `git status` 无已暂存的被忽略文件；`pnpm typecheck` 若已有失败，记录为基线；grep 结果用于按 Task 5 的清单逐项确认调用方。

---

### Task 1: 单一鉴权外壳

**Files:**
- Modify: `frontend/packages/control-ui/src/console-app/console-shell.tsx`
- Modify: `frontend/packages/control-ui/src/components/control-auth-gate.tsx`
- Create: `frontend/packages/control-ui/src/components/control-server-address-dialog.tsx`
- Modify: `frontend/packages/control-ui/src/index.ts`
- Test: `frontend/packages/control-ui/src/console-app/console-shell.test.tsx`
- Delete: `frontend/apps/web/components/ControlPlaneProvider.tsx`
- Delete: `frontend/apps/desktop/src/renderer/src/components/ControlPlaneProvider.tsx`
- Modify: `frontend/apps/web/app/(shell)/{nodes,pending}/page.tsx`、`workspaces/page.tsx`、`workspaces/[key]/page.tsx`、`workspaces/[key]/files/page.tsx`、`workspaces/console/page.tsx`
- Modify: `frontend/apps/web/components/LeworkShell.tsx`（吸收原 ControlPlaneProvider 的 ptyUrl 推导）
- Modify: `frontend/apps/desktop/src/renderer/src/routes.tsx`

**Interfaces:**
- Produces:
  ```ts
  // console-shell.tsx
  export function ConsoleShell(props: {
    navigation?: AppNavigation;
    logoSrc?: string;
    onReload?: () => void;
    canEditServerAddress?: boolean;
    ptyUrl?: ControlApiContextValue["ptyUrl"];
    eventsUrl?: string;
    children?: ReactNode;
  }): JSX.Element;

  // control-auth-gate.tsx
  export function ControlAuthGate(props: {
    children: ReactNode;
    canEditServerAddress?: boolean;
    onReload?: () => void;
  }): JSX.Element;

  // control-server-address-dialog.tsx
  export function ControlServerAddressDialog(props: {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    onSaved?: () => void;
  }): JSX.Element;
  ```

- [ ] **Step 1: 写失败测试**

创建 `console-shell.test.tsx`（jsdom）。mock `@lework/api` 的 `createApiClient`，捕获 `RequestContext`；mock `@lework/app-ui` 的 `Shell`：

```tsx
// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const me = vi.fn();
let captured: { onUnauthorized?: () => void } = {};

vi.mock("@lework/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@lework/api")>()),
  createApiClient: (ctx: { onUnauthorized?: () => void }) => {
    captured = ctx;
    return {
      me,
      logout: vi.fn(),
      getAuthMethods: vi.fn().mockResolvedValue({ initialized: true, registration_mode: "closed" }),
    };
  },
}));

vi.mock("@lework/app-ui", () => ({
  Shell: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
}));

import { ConsoleShell } from "./console-shell";
import { createConsoleNavigation } from "./navigation";

describe("ConsoleShell", () => {
  let container: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    me.mockResolvedValue({ kind: "user", role: "admin", user: { id: "u1", email: "a@b.c" } });
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
  });

  afterEach(() => {
    act(() => root.unmount());
    container.remove();
    vi.clearAllMocks();
  });

  it("re-checks the gate when the shared client reports a 401", async () => {
    const navigation = createConsoleNavigation({ pathname: "/chat", push: () => {} });

    await act(async () => {
      root.render(<ConsoleShell navigation={navigation}>content</ConsoleShell>);
    });

    expect(container.textContent).toContain("content");
    expect(me).toHaveBeenCalledTimes(1);

    await act(async () => {
      captured.onUnauthorized?.();
      await Promise.resolve();
    });

    expect(me).toHaveBeenCalledTimes(2);
    expect(container.textContent).toContain("content");
  });

  it("offers the address dialog when the control plane is unreachable", async () => {
    me.mockRejectedValueOnce(new Error("ECONNREFUSED"));

    await act(async () => {
      root.render(
        <ConsoleShell navigation={undefined} canEditServerAddress onReload={() => {}}>
          content
        </ConsoleShell>,
      );
    });

    expect(container.textContent).toContain("连接不上控制面");
    expect(container.textContent).toContain("修改服务地址");
  });
});
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd frontend && pnpm --filter @lework/control-ui test -- console-shell.test.tsx`
Expected: FAIL，`ConsoleShell` 没有创建 client / 没有 `onUnauthorized` 重挂逻辑。

- [ ] **Step 3: 实现 `ConsoleShell` 与 gate**

`console-shell.tsx` 内部创建唯一 client：

```tsx
const [authEpoch, setAuthEpoch] = useState(0);
const client = useMemo(
  () => createApiClient({ onUnauthorized: () => setAuthEpoch((n) => n + 1) }),
  [],
);

return (
  <ControlApiProvider client={client} ptyUrl={ptyUrl} eventsUrl={eventsUrl}>
    <ControlAuthGate
      key={authEpoch}
      canEditServerAddress={canEditServerAddress}
      onReload={onReload}
    >
      <Shell logoSrc={logoSrc} navigation={navigation}>
        {children}
      </Shell>
    </ControlAuthGate>
  </ControlApiProvider>
);
```

`control-auth-gate.tsx`：`unreachable` 分支在 `canEditServerAddress === true` 时渲染「修改服务地址」按钮，打开 `ControlServerAddressDialog`；保存后调用 `onReload?.()`，未提供时由 dialog 自身 `window.location.reload()`。`anonymous` 分支保持现有登录表单。

`console-shell.tsx` 同时删除 `PrivateDeploymentGate`：它已被 gate 的不可达/改地址分支取代，保留会让桌面启动时再弹一次旧设置框。

`ControlServerAddressDialog`：输入地址 → `testServerConnection` → `saveServerBaseURL` → 关闭 dialog → `onSaved?.() ?? window.location.reload()`。错误文案直接显示 store 抛出的中文错误。

- [ ] **Step 4: 去掉 Web/桌面的重复 gate**

Web 六个页面与桌面 `routes.tsx` 删除 `ControlPlaneProvider` 包裹（直接渲染子组件），然后删除两个 `ControlPlaneProvider.tsx`。桌面 `routes.tsx` 中 `ControlPlaneProvider` 的 import 一并删除。

`LeworkShell.tsx` 把原 `ControlPlaneProvider` 里的 `NEXT_PUBLIC_LEWORK_CONTROL_PLANE_WS_URL` → `ptyUrl` 推导搬过来，传给 `ConsoleShell`，否则删除 provider 会丢掉 PTY 地址。

- [ ] **Step 5: 运行测试与类型检查**

Run:
```bash
cd frontend
pnpm --filter @lework/control-ui test -- console-shell.test.tsx
pnpm --filter @lework/control-ui typecheck
pnpm --filter @lework/desktop typecheck
pnpm --filter @lework/web typecheck
```
Expected: PASS。

- [ ] **Step 6: 提交**

```bash
git add frontend/packages/control-ui frontend/apps/web frontend/apps/desktop/src/renderer/src
git commit -m "feat(control-ui): 统一控制面鉴权外壳"
```

---

### Task 2: 设置页与单地址迁移

**Files:**
- Create: `frontend/packages/control-ui/src/console-app/control-plane/control-settings-view.tsx`
- Test: `frontend/packages/control-ui/src/console-app/control-plane/control-settings-view.test.tsx`
- Modify: `frontend/packages/control-ui/src/index.ts`
- Modify: `frontend/packages/store/api/config.ts`
- Test: `frontend/packages/store/api/config.test.ts`
- Modify: `frontend/apps/desktop/src/main/desktop-config.ts`
- Modify: `frontend/apps/desktop/src/main/index.ts`
- Test: `frontend/apps/desktop/src/main/__tests__/desktop-config.test.ts`
- Modify: `frontend/apps/desktop/src/renderer/src/private-server-config.test.ts`
- Modify: `frontend/apps/web/app/(shell)/settings/page.tsx`
- Modify: `frontend/apps/desktop/src/renderer/src/App.tsx`
- Modify: `frontend/apps/desktop/src/renderer/src/routes.tsx`（settings 路由）
- Delete: `frontend/apps/desktop/src/renderer/src/components/DesktopSettingsPage.tsx`
- Delete: `frontend/apps/desktop/src/renderer/src/components/DesktopSettingsPage.test.tsx`

**Interfaces:**
- Produces:
  ```ts
  // control-settings-view.tsx
  export function ControlSettingsView(props: {
    editableAddress?: boolean;
    onReload?: () => void;
  }): JSX.Element;

  // apps/desktop/src/main/desktop-config.ts
  export function toAPIBaseURL(value: string): string;
  export function migrateControlPlaneBaseURL(config: DesktopConfig): Partial<DesktopConfig> | null;

  // store/api/config.ts 行为变化
  // testServerConnection(value) 探测 <origin>/api/me；200/401/403 都算可达。
  ```

- [ ] **Step 1: 写失败测试**

`packages/store/api/config.test.ts` 增加：

```ts
import { testServerConnection } from "./config";

it("treats 401 on /api/me as a reachable control plane", async () => {
  const fetchMock = vi.fn().mockResolvedValue(new Response("{}", { status: 401 }));
  vi.stubGlobal("fetch", fetchMock);

  await expect(testServerConnection("https://lework.example.com")).resolves.toBe(
    "https://lework.example.com/v1",
  );
  expect(fetchMock.mock.calls[0]?.[0]).toBe("https://lework.example.com/api/me");
});
```

`control-settings-view.test.tsx`（jsdom）：

```tsx
vi.mock("../../context", () => ({
  useControlApi: () => ({
    client: {
      me: vi.fn().mockResolvedValue({
        kind: "user",
        role: "admin",
        user: { id: "u1", email: "admin@example.com" },
      }),
      logout: vi.fn().mockResolvedValue(null),
    },
  }),
}));
vi.mock("@lework/store", () => ({
  readServerBaseURL: () => "https://cp.example.com/v1",
  saveServerBaseURL: vi.fn(),
  testServerConnection: vi.fn(),
}));

it("shows the account, address and desktop edit action", async () => {
  render(<ControlSettingsView editableAddress />);
  expect(await screen.findByText("admin@example.com")).toBeTruthy();
  expect(screen.getByText("https://cp.example.com/v1")).toBeTruthy();
  expect(screen.getByText("修改服务地址")).toBeTruthy();
});
```

`apps/desktop/src/main/__tests__/desktop-config.test.ts` 增加：

```ts
import { migrateControlPlaneBaseURL, toAPIBaseURL } from "../desktop-config";

it("derives the control-plane origin from the legacy api address", () => {
  expect(migrateControlPlaneBaseURL({ apiBaseURL: "https://host.example.com:38081/v1" })).toEqual({
    controlPlaneBaseURL: "https://host.example.com:38081",
  });
  expect(
    migrateControlPlaneBaseURL({
      apiBaseURL: "https://host/v1",
      controlPlaneBaseURL: "https://control",
    }),
  ).toBeNull();
});

it("normalizes a user-entered service root to /v1", () => {
  expect(toAPIBaseURL("https://host.example.com")).toBe("https://host.example.com/v1");
  expect(toAPIBaseURL("https://host.example.com/v1/")).toBe("https://host.example.com/v1");
});
```

- [ ] **Step 2: 运行测试确认失败**

Run:
```bash
cd frontend
pnpm --filter @lework/store test -- api/config.test.ts
pnpm --filter @lework/desktop test -- desktop-config.test.ts
pnpm --filter @lework/control-ui test -- control-settings-view.test.tsx
```
Expected: FAIL，探测地址仍是 `/GlobalConfig`，迁移函数与 `ControlSettingsView` 不存在。

- [ ] **Step 3: 改连接探测**

`config.ts` 的 `testServerConnection`：
- 绝对地址探测 `new URL(normalized).origin + "/api/me"`；相对地址探测 `/api/me`。
- `response.ok || response.status === 401 || response.status === 403` 视为可达。
- 其余状态抛 `服务返回异常状态（HTTP <status>）`；超时文案不变。
- 删除不再使用的 `isGlobalConfigResponse`。
- 返回规范化后的 `/v1` 地址，保持 `saveServerBaseURL` 现有行为。

主进程 `desktopTestServerConnectionChannel` 同样改为探测 `origin + "/api/me"`，接受 200/401/403。

- [ ] **Step 4: 桌面单地址写入与启动迁移**

`desktop-config.ts` 新增 `toAPIBaseURL`、`migrateControlPlaneBaseURL`（`apiBaseURL` 存在且 `controlPlaneBaseURL` 缺失时取 origin）。

`index.ts`：
- `desktopSetApiBaseURLChannel`：非空输入 → `apiBaseURL = toAPIBaseURL(raw)`，`controlPlaneBaseURL = new URL(apiBaseURL).origin`；`writeDesktopConfig` 同时写两个字段；`localOrigin?.setUpstreams({ apiBaseURL, controlPlaneBaseURL })`。空输入恢复 `resolveUpstreams(readDesktopConfig(configDir))`。
- `app.whenReady`：在 `startLocalOrigin` 之前读取配置并 `writeDesktopConfig(configDir, migration)`（有迁移时）；随后仍按现有顺序 `startLocalOrigin` → `migrateFromFileOrigin`。
- `migrateFromFileOrigin`：若 `lework-server-base-url` 是 http(s)，写入 `{ apiBaseURL: toAPIBaseURL(stored), controlPlaneBaseURL: new URL(stored).origin }`，并 `localOrigin?.setUpstreams({ apiBaseURL, controlPlaneBaseURL })`。

- [ ] **Step 5: 实现 `ControlSettingsView` 并替换设置页**

`ControlSettingsView`：
- `useControlApi()` 取 `client`；挂载时 `client.me()`，显示 `user.email` / 「本机管理员」/ 「未登录」。
- 显示当前服务地址：`readServerBaseURL() ?? "由部署/主进程配置决定"`；连接状态按 `me` 成功/失败显示「已连接」/「连接失败」。
- 「退出登录」→ `client.logout()` → `onReload?.() ?? window.location.reload()`。
- `editableAddress === true` 时显示「修改服务地址」，打开 `ControlServerAddressDialog`；否则只读。

Web `settings/page.tsx` 改为 `<ControlSettingsView />`；桌面 `routes.tsx` 的 settings 路由改为 `<ControlSettingsView editableAddress onReload={reloadDesktopRenderer} />`，删除 `DesktopSettingsPage` 与其测试。桌面 `App.tsx` 的 `<ConsoleShell>` 增加 `canEditServerAddress`，让 gate 的不可达状态也能打开同一个改地址 dialog。

- [ ] **Step 6: 更新 renderer 连接测试**

`apps/desktop/src/renderer/src/private-server-config.test.ts` 的「accepts only a Lework GlobalConfig response」改为：
- 200 → 通过；401 → 通过；403 → 通过；500 → 抛错。
- 断言 URL 为 `https://lework.example.com/api/me`（已去掉 `/v1`）。

- [ ] **Step 7: 运行测试与类型检查**

Run:
```bash
cd frontend
pnpm --filter @lework/store test
pnpm --filter @lework/desktop test
pnpm --filter @lework/control-ui typecheck
pnpm --filter @lework/desktop typecheck
pnpm --filter @lework/web typecheck
```
Expected: PASS。

- [ ] **Step 8: 提交**

```bash
git add frontend/packages/control-ui frontend/packages/store frontend/apps/web/app/'(shell)'/settings frontend/apps/desktop
git commit -m "feat(desktop): 单地址派生控制面并迁移旧配置"
```

---

### Task 3: 切换到五入口信息架构

**Files:**
- Modify: `frontend/packages/control-ui/src/console-app/routes.ts`
- Modify: `frontend/packages/control-ui/src/console-app/navigation.ts`
- Create: `frontend/packages/control-ui/src/components/control-account-menu.tsx`
- Modify: `frontend/packages/control-ui/src/console.tsx`
- Modify: `frontend/packages/control-ui/src/components/node-sidebar.tsx`
- Modify: `frontend/packages/app-ui/components/input/ChatInput.tsx`（删掉已无路由的 goToTaskDetail 跳转）
- Delete: `frontend/packages/app-ui/components/layout/GlobalTaskSearchDialog.tsx`（只被旧 LeftRail 使用）
- Delete: `frontend/packages/control-ui/src/console-app/pages.tsx`
- Delete: `frontend/packages/control-ui/src/console-app/pages.test.tsx`
- Modify: `frontend/packages/control-ui/src/index.ts`
- Test: `frontend/packages/control-ui/src/console-app/routes.test.ts`
- Test: `frontend/packages/control-ui/src/console-app/navigation.test.ts`
- Modify: `frontend/packages/app-ui/components/layout/LeftRail.tsx`（重写）
- Test: `frontend/packages/app-ui/components/layout/LeftRail.test.tsx`（重写）
- Modify: `frontend/packages/app-ui/components/layout/Shell.tsx`
- Modify: `frontend/packages/app-ui/components/layout/index.ts`
- Modify: `frontend/apps/desktop/src/renderer/src/routes.tsx`
- Test: `frontend/apps/desktop/src/renderer/src/__tests__/routes.test.tsx`
- Modify: `frontend/apps/web/app/(shell)/chat/page.tsx`
- Delete: `frontend/apps/web/components/route-pages.tsx`
- Delete: `frontend/apps/web/app/(shell)/{workbench,projects,tasks,skills,automation,knowledge,org}/**`
- Modify: `frontend/apps/web/next.config.ts`

**Interfaces:**
- Produces:
  ```ts
  // app-ui LeftRail.tsx
  export type AppRoute = "chat" | "workspaces" | "nodes" | "pending" | "settings";
  export type AppNavigation = {
    currentPath: string;
    goToRoute: (route: AppRoute) => void;
    goToPath?: (path: string) => void;
  };
  export function LeftRail(props: {
    logoSrc?: string;
    navigation?: AppNavigation;
    account?: ReactNode;
  }): JSX.Element;

  // app-ui Shell.tsx
  export function Shell(props: {
    logoSrc?: string;
    navigation?: AppNavigation;
    account?: ReactNode;
    children?: ReactNode;
  }): JSX.Element;

  // control-ui routes.ts
  export const consoleRoutes = {
    chat: "/chat",
    workspaces: "/workspaces",
    workspacesConsole: "/workspaces/console",
    nodes: "/nodes",
    pending: "/pending",
    settings: "/settings",
  } as const;
  export function workspacePath(key: string): string;
  export function workspaceFilesPath(key: string): string;
  export function consoleSessionPath(nodeID: string, sessionID: string): string;

  // control-ui control-account-menu.tsx
  export function ControlAccountMenu(): JSX.Element;

  // node-sidebar.tsx / console.tsx
  // NodeSidebarProps 增加 onCreateProject?: (name: string) => Promise<void>
  ```

- [ ] **Step 1: 更新路由测试（先失败）**

`routes.test.ts` 断言只保留 6 个 key，并对 workspace 路径做编码断言：

```ts
expect(Object.keys(consoleRoutes).sort()).toEqual([
  "chat",
  "nodes",
  "pending",
  "settings",
  "workspaces",
  "workspacesConsole",
]);
expect(workspacePath("x/y")).toBe("/workspaces/x%2Fy");
expect(workspaceFilesPath("x/y")).toBe("/workspaces/x%2Fy/files");
expect(consoleSessionPath("n", "s")).toBe("/workspaces/console?node=n&session=s");
```

`navigation.test.ts`：

```ts
nav.goToRoute("chat");
nav.goToRoute("workspaces");
nav.goToRoute("nodes");
nav.goToRoute("pending");
nav.goToRoute("settings");
nav.goToPath?.("/x");
expect(pushed).toEqual(["/chat", "/workspaces", "/nodes", "/pending", "/settings", "/x"]);
```

- [ ] **Step 2: 运行确认失败**

Run: `cd frontend && pnpm --filter @lework/control-ui test -- console-app`
Expected: FAIL，旧路由 key 与 `goToProject` 仍在。

- [ ] **Step 3: 收敛 routes / navigation / AppNavigation**

- `routes.ts` 按上方 Interfaces 精简；删除 `ProjectTab`、`projectPath`、`taskPath`、`skillPath`、`automationPath`。
- `navigation.ts` 的 `viewPaths` 只映射 5 个一级入口；删除 project/task/automation 方法。
- `LeftRail.tsx` 定义并导出 `AppRoute`、精简 `AppNavigation`；`layout/index.ts` 增加 `export type { AppRoute }`。
- 删除 `GlobalTaskSearchDialog.tsx`（只被旧 LeftRail 引用）。
- `input/ChatInput.tsx` 删除发送成功后 `navigation?.goToTaskDetail(...)` 的跳转块：该分支只服务旧项目页，新 IA 没有任务详情路由。

- [ ] **Step 4: 重写 LeftRail 与 Shell**

`LeftRail`：
- 一级导航常量：新任务 `chat`、项目 `workspaces`、我的电脑 `nodes`、待处理 `pending`。
- 底部：设置按钮（`goToRoute("settings")`）+ `{account}`。
- 激活判断：`currentPath === route || currentPath.startsWith(`${route}/`)`；`workspaces` 在 `/workspaces/*` 下保持高亮。
- 保留左侧栏折叠状态与宽度（`useLayoutStore` 的 `leftRailCollapsed/leftRailWidth/setLeftRailCollapsed/setLeftRailWidth`）和 `useBrandIdentity()` 品牌名/logo。
- 删除最近项目、任务、组织切换、意见反馈、账户管理、`useAuth`、`usePermissionStore`、旧 `navGroups` 渲染。
- 保留文件内现有「Desktop update notifier」代码块（状态、订阅、弹层）原样，仅把它放到新布局底部；它通过 `getDesktopUpdateApi()` 在非桌面环境自动 no-op。

`Shell`：
- 删除 `AuthProvider`、`PermissionDeniedListener`、`FrontendEventTracker`、按 `currentView` 渲染旧页面的分支、`FilePreviewHost`。
- 保留客户端挂载守卫与 `.lework-app-shell` 布局，渲染 `<LeftRail logoSrc navigation account />` 与内容区。

新增 `ControlAccountMenu`：`useControlApi()` 取 `client`，挂载时 `client.me()` 显示 `user.email` 或「本机管理员」；「退出登录」调用 `client.logout()` 后 `window.location.reload()`。`ConsoleShell` 改为 `<Shell ... account={<ControlAccountMenu />}>`。

`ControlConsole` 补「新建项目」：
- `ControlConsole` 增加 `createProject(name)`：`await client.createProject(selectedNodeID, name)`，成功后 `setSessionDirectory(result.canonical)` 并 `setSessionsRefresh((v) => v + 1)`。
- `NodeSidebar` 增加 `onCreateProject?: (name: string) => Promise<void>`，在目录筛选区旁渲染「新建项目」按钮；点击打开现有 `Dialog` + `Input` 输入名称，确认调用 `onCreateProject`。
- 不新写页面，不引入 `sendProjectMessage` 或旧 `CreateInitialMessage`。

- [ ] **Step 5: 删除 pages.tsx 与导出**

删除 `pages.tsx`、`pages.test.tsx`；`control-ui/src/index.ts` 去掉 `export * from "./console-app/pages"`。

- [ ] **Step 6: 切换桌面路由**

`apps/desktop/src/renderer/src/routes.tsx` 路由表改为：

```tsx
<Route path="/" element={<Navigate to={consoleRoutes.chat} replace />} />
<Route path={consoleRoutes.chat} element={<ControlConsole />} />
<Route path={consoleRoutes.workspaces} element={<WorkspacesRoute />} />
<Route path={consoleRoutes.workspaces + "/:key/files"} element={<ProjectFilesRoute />} />
<Route path={consoleRoutes.workspaces + "/:key"} element={<WorkspaceConsoleRoute />} />
<Route path={consoleRoutes.workspacesConsole} element={<ConsoleRoute />} />
<Route path={consoleRoutes.nodes} element={<NodesView />} />
<Route path={consoleRoutes.pending} element={<PendingRoute />} />
<Route path={consoleRoutes.settings} element={
  <ControlSettingsView editableAddress onReload={reloadDesktopRenderer} />
} />
<Route path="/projects" element={<Navigate to={consoleRoutes.workspaces} replace />} />
<Route path="/projects/*" element={<Navigate to={consoleRoutes.workspaces} replace />} />
<Route path="*" element={<Navigate to={consoleRoutes.chat} replace />} />
```

删除 `ProjectRouteElement`、`TaskDetailRouteElement`、`SkillDetailRouteElement`、`AutomationDetailRouteElement` 等旧辅助函数与 import。

- [ ] **Step 7: 切换 Web 路由与重定向**

- `chat/page.tsx` 渲染 `<ControlConsole />`。
- 删除 `components/route-pages.tsx`。
- 删除旧页面目录：`workbench/`、`projects/`、`tasks/`、`skills/`、`automation/`、`knowledge/`、`org/`。
- `next.config.ts` 增加 `redirects()`：
  ```ts
  { source: "/workbench", destination: "/chat", permanent: false },
  { source: "/workbench/:path*", destination: "/chat", permanent: false },
  { source: "/projects", destination: "/workspaces", permanent: false },
  { source: "/projects/:path*", destination: "/workspaces", permanent: false },
  { source: "/tasks", destination: "/chat", permanent: false },
  { source: "/skills/:path*", destination: "/chat", permanent: false },
  { source: "/knowledge", destination: "/chat", permanent: false },
  { source: "/org/:path*", destination: "/chat", permanent: false },
  { source: "/automation/:path*", destination: "/chat", permanent: false },
  ```

- [ ] **Step 8: 重写 LeftRail 测试与桌面路由测试**

`LeftRail.test.tsx` 只 mock `@lework/store` 的 `useLayoutStore` 与 `../private-deployment/useBrandIdentity`：
- 断言出现「新任务 / 项目 / 我的电脑 / 待处理 / 设置」。
- 点击「项目」→ `goToRoute("workspaces")`。
- `currentPath="/workspaces/p1"` 时「项目」有 `aria-current="page"`。
- 断言不出现「工作台」「插件」「自动化」。

桌面 `routes.test.tsx` mock 保留页面标记，断言：
`/chat → chat`、`/workspaces → workspaces`、`/workspaces/p1 → workspace:p1`、`/workspaces/p1/files → workspace-files:p1`、`/workspaces/console?node=n&session=s → console:n:s`、`/nodes → nodes`、`/pending → pending`、`/settings → settings`、`/projects/p1 → workspaces`、`/workbench → chat`、`/unknown → chat`。

- [ ] **Step 9: 运行测试与类型检查**

Run:
```bash
cd frontend
pnpm --filter @lework/control-ui test
pnpm --filter @lework/app-ui test
pnpm --filter @lework/desktop test
pnpm --filter @lework/control-ui typecheck
pnpm --filter @lework/app-ui typecheck
pnpm --filter @lework/desktop typecheck
pnpm --filter @lework/web typecheck
```
Expected: PASS。

- [ ] **Step 10: 提交**

```bash
git add frontend/packages/control-ui frontend/packages/app-ui frontend/apps/desktop/src/renderer frontend/apps/web
git commit -m "refactor(frontend): 切换到控制面五入口信息架构"
```

---

### Task 4: 我的电脑支持配对码认领

**Files:**
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/nodes-view.tsx`
- Test: `frontend/packages/control-ui/src/console-app/control-plane/views.test.tsx`

**Interfaces:**
- Consumes: `ApiClient.claimPreview(code): Promise<ClaimPreview>`、`ApiClient.claimConfirm(code): Promise<NodeView>`、`ApiClient.createClaim(nodeName?): Promise<ClaimCode>`、`ApiClient.setNodeColor(node, color): Promise<NodeView>`。
- Produces: `NodesView` 新 UI；无新增导出。

- [ ] **Step 1: 写失败测试**

在 `views.test.tsx` 的 `mockClient` 增加 `claimPreview/claimConfirm/setNodeColor`，并新增：

```tsx
import { NodesView } from "./nodes-view";

describe("NodesView", () => {
  it("claims a node with a 5-digit pairing code", async () => {
    mockClient.listNodes.mockResolvedValue([]);
    mockClient.claimPreview.mockResolvedValue({
      code: "12345",
      node_name: "office-mac",
      os: "darwin",
      arch: "arm64",
      agent_version: "0.1.0",
      expires_at: "2026-12-01T00:00:00Z",
    });
    mockClient.claimConfirm.mockResolvedValue({
      id: "node-1",
      name: "office-mac",
      connected: true,
    });

    render(<NodesView />);
    await screen.findByText("还没有节点");

    fireEvent.change(screen.getByLabelText("配对码"), { target: { value: "12345" } });
    fireEvent.click(screen.getByText("预览"));
    expect(await screen.findByText("office-mac")).toBeTruthy();

    fireEvent.click(screen.getByText("认领"));
    await waitFor(() => expect(mockClient.claimConfirm).toHaveBeenCalledWith("12345"));
  });
});
```

- [ ] **Step 2: 运行确认失败**

Run: `cd frontend && pnpm --filter @lework/control-ui test -- views.test.tsx`
Expected: FAIL，找不到「配对码」。

- [ ] **Step 3: 实现配对流程**

`NodesView` 顶部新增「连接新机器」卡片：
- `<Input aria-label="配对码" inputMode="numeric" maxLength={5}>` + 「预览」按钮。
- `claimPreview(code)` 成功后显示 `node_name / os / arch / agent_version / expires_at`，并出现「认领」。
- `claimConfirm(code)` 成功后清空输入/预览并 `void load()`。
- 错误处理：`ApiError.status === 403 && code === "user_required"` 显示「需要控制面账号：请先登录控制面后再认领」+「重新加载」按钮；其他错误显示错误文本。
- 保留现有「添加节点」→ `createClaim()` 的生成命令入口，按钮文案改为「生成认领码」。
- 节点卡片加入 `NodeColorPicker`（`../../components/node-color-picker`），`<NodeColorPicker nodeName={node.name} value={node.color} onSelect={(color) => client.setNodeColor(node.id, color)} />`，成功后更新本地节点颜色。

- [ ] **Step 4: 运行测试**

Run: `cd frontend && pnpm --filter @lework/control-ui test -- views.test.tsx`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/control-ui/src/console-app/control-plane
git commit -m "feat(control-ui): 节点页支持配对码认领"
```

---

### Task 5: 删除旧页面与自动化前端

**Files:**
- Delete: `frontend/packages/app-ui/components/layout/{NewTaskPage,WorkbenchPage,ProjectPage,TaskDetailPage,PayrollAccountingPage}.tsx` 及其 `.test.tsx`
- Delete: `frontend/packages/app-ui/components/{auth,org-admin,automation,skills,ai-teammates,project-members}/`
- Delete: `frontend/packages/app-ui/components/digitalAssistant/AssistantListView.tsx`
- Delete: `frontend/packages/app-ui/components/private-deployment/{PrivateSettingsPage,PrivateDeploymentGate,PrivateServerSettingsCard,BrandingSettingsCard,reload}.tsx` 及其 `.test.tsx`
- Delete: `frontend/packages/store/api/automationApi.ts`
- Delete: `frontend/packages/store/slices/automationSlice.ts`
- Modify: `frontend/packages/app-ui/index.ts`
- Modify: `frontend/packages/app-ui/components/layout/index.ts`
- Modify: `frontend/packages/app-ui/components/digitalAssistant/index.ts`
- Modify: `frontend/packages/app-ui/components/private-deployment/index.ts`
- Modify: `frontend/packages/store/api/index.ts`
- Modify: `frontend/packages/store/slices/index.ts`
- Modify: `frontend/packages/store/appStore.ts`
- Modify: `frontend/packages/store/index.ts`
- Modify: `frontend/packages/store/slices/layoutSlice.ts`
- Test: `frontend/packages/store/slices/layoutSlice.test.ts`
- Delete: `frontend/apps/desktop/src/renderer/src/components/PrivateServerSettingsCard.tsx`

**Interfaces:**
- Produces: `@lework/app-ui` 只导出仍被控制面/输入组件使用的模块；`@lework/store` 删除 `automationSlice`/`automationApi`/`useAutomationStore`。
- 保留：`useBrandIdentity`、`AssistantAvatar`、`assistantStatus`、`chat/*`、`input/*`、`common/*`、`system-config/*`；`projectApi`/`taskApi`/`digitalAssistantApi`/`authSlice` 暂留（仍被 `layoutSlice`、`ChatInput`、`readStoredAuthUser` 使用）。

- [ ] **Step 1: 先删 navGroups 并写失败测试**

在 `layoutSlice.test.ts` 增加断言：初始化状态不再包含 `navGroups`。

```ts
expect("navGroups" in useLayoutStore.getState()).toBe(false);
```

Run: `cd frontend && pnpm --filter @lework/store test -- layoutSlice.test.ts`
Expected: FAIL。

- [ ] **Step 2: 删除 `navGroups` 与自动化 store**

`layoutSlice.ts`：删除 `navGroups`、`collapsedNavGroups` 字段、默认值与只服务它们的 action；保留 `currentView`（`ChatInput` 仍比较 `"project"`/`"taskDetail"`）及左侧栏宽度/折叠状态。

`appStore.ts`、`store/index.ts`、`slices/index.ts`、`api/index.ts`：移除 automation 的 import、slice、store hook、类型与导出；删除两个 automation 文件。

- [ ] **Step 3: 删除 app-ui 旧页面与目录**

按 Files 清单删除。`layout/index.ts` 只保留：
```ts
export { type AppNavigation, type AppRoute, LeftRail } from "./LeftRail";
export { Shell } from "./Shell";
export { buildAssistantNewTaskPrefill, buildSkillNewTaskPrefill } from "./new-task-prefill";
```
`app-ui/index.ts` 删除 `./components/{auth,automation,skills,org-admin}` 的导出；`digitalAssistant/index.ts` 删除 `AssistantListView`；`private-deployment/index.ts` 只保留 `useBrandIdentity`；删除桌面 `PrivateServerSettingsCard.tsx`。

- [ ] **Step 4: 运行全量包测试与类型检查**

Run:
```bash
cd frontend
pnpm --filter @lework/store test
pnpm --filter @lework/app-ui test
pnpm --filter @lework/control-ui test
pnpm --filter @lework/store typecheck
pnpm --filter @lework/app-ui typecheck
pnpm --filter @lework/control-ui typecheck
pnpm --filter @lework/desktop typecheck
pnpm --filter @lework/web typecheck
```
Expected: PASS。若出现被删文件仍被 `input/`、`chat/` 引用，说明删除越界，恢复该文件并在提交说明里记为后续清理。

- [ ] **Step 5: 提交**

```bash
git add -A frontend/packages/app-ui frontend/packages/store frontend/apps/desktop/src/renderer
git commit -m "chore(frontend): 删除旧企业版页面与自动化入口"
```

---

### Task 6: 二进制内嵌 UI 收敛

**Files:**
- Delete: `frontend/apps/control-plane/app/page.tsx`
- Create: `frontend/apps/control-plane/app/(console)/layout.tsx`
- Create: `frontend/apps/control-plane/app/(console)/page.tsx`
- Create: `frontend/apps/control-plane/app/(console)/chat/page.tsx`
- Create: `frontend/apps/control-plane/app/(console)/workspaces/page.tsx`
- Create: `frontend/apps/control-plane/app/(console)/workspaces/console/page.tsx`
- Create: `frontend/apps/control-plane/app/(console)/nodes/page.tsx`
- Create: `frontend/apps/control-plane/app/(console)/pending/page.tsx`
- Create: `frontend/apps/control-plane/app/(console)/settings/page.tsx`
- Modify: `frontend/apps/control-plane/next.config.ts`

**Interfaces:**
- Consumes: `ConsoleShell`、`createConsoleNavigation`、`ControlConsole`、`WorkspacesView`、`WorkspaceConsole`、`ProjectFilesView`、`NodesView`、`PendingView`、`ControlSettingsView`、`consoleRoutes`。
- Static export 约束：**不使用 `/workspaces/[key]` 动态路由**。工作区详情用 `/workspaces?project=<key>`，文件浏览用 `/workspaces?project=<key>&files=1`；`/workspaces/console` 继续承载待处理深链。这是对设计 §7.8 的显式偏离，原因：`output: "export"` 无法为任意 key 预渲染。

- [ ] **Step 1: 建 `(console)` 布局**

`app/(console)/layout.tsx`（`"use client"`）：

```tsx
import { ConsoleShell, createConsoleNavigation } from "@lework/control-ui";
import { usePathname, useRouter } from "next/navigation";
import type { ReactNode } from "react";

export default function ConsoleLayout({ children }: { children: ReactNode }) {
  const pathname = usePathname();
  const router = useRouter();
  return (
    <ConsoleShell
      navigation={createConsoleNavigation({ pathname, push: (path) => router.push(path) })}
    >
      {children}
    </ConsoleShell>
  );
}
```

- [ ] **Step 2: 五个页面**

`app/(console)/page.tsx` 与 `chat/page.tsx` 都渲染 `<ControlConsole />`（根路径直接是新任务，不做静态导出不支持的 redirect）。

`workspaces/page.tsx`（`"use client"` + `Suspense`）按查询参数分支：有 `project` 且 `files=1` → `ProjectFilesView`；有 `project` → `WorkspaceConsole`；否则 `WorkspacesView`。打开/浏览回调用 `/workspaces?project=...` 与 `...&files=1`。

`workspaces/console/page.tsx`：`ControlConsole`，透传 `node`/`session` 查询参数。

`nodes/page.tsx`：`NodesView`。`pending/page.tsx`：`PendingView`，`onOpenSession` 推 `consoleSessionPath`。`settings/page.tsx`：`<ControlSettingsView />`。

- [ ] **Step 3: 补 transpile 配置**

`next.config.ts` 的 `transpilePackages` 增加 `"@lework/app-ui"`、`"@lework/store"`（`ConsoleShell` 的传递依赖是 TS 源码）。保留 `output: "export"`、`trailingSlash: true`。

- [ ] **Step 4: 构建验证**

Run:
```bash
cd frontend
pnpm --filter @lework/control-plane typecheck
pnpm --filter @lework/control-plane build
```
Expected: PASS，`out/` 生成 `chat/`、`workspaces/`、`workspaces/console/`、`nodes/`、`pending/`、`settings/` 与根 `index.html`。

- [ ] **Step 5: 提交**

```bash
git add frontend/apps/control-plane
git commit -m "feat(control-plane): 接入控制面外壳与五入口路由"
```

---

### Task 7: 全量验证

**Files:** 无代码改动；只跑检查与手动验收。

- [ ] **Step 1: 安装与类型检查**

```bash
cd frontend
pnpm install --frozen-lockfile --ignore-scripts
pnpm typecheck
```
Expected: PASS。

- [ ] **Step 2: 单测**

```bash
pnpm --filter @lework/store test
pnpm --filter @lework/app-ui test
pnpm --filter @lework/control-ui test
pnpm --filter @lework/desktop test
```
Expected: PASS。

- [ ] **Step 3: 构建**

```bash
pnpm --filter @lework/web build
pnpm --filter @lework/control-plane build
pnpm --filter @lework/desktop build
```
Expected: PASS。

- [ ] **Step 4: 手动走查（对照设计 §10）**

1. 远端部署打开 Web → 出现控制面登录；登录后无旧 `AuthDialog`。
2. 本机 loopback → 直接进入；配对/出码可用。
3. 已有私有化桌面升级（只配 `apiBaseURL`）→ 自动连到旧地址的 origin，不是 `127.0.0.1:8787`。
4. 故意填错地址 → gate 不可达页可「修改服务地址」→ 保存后 reload。
5. 我的电脑：agent 显示 5 位码 → PC 输入 → 预览 → 认领 → 节点出现；颜色/移除/启停可用。
6. 新任务：选节点 → 建会话 → 发 prompt。
7. 项目：进入 workspace → 会话/Diff/终端/文件可用；无「活动」页。
8. 待处理：审批可点进对应会话。
9. 设置：显示账号/地址；退出登录回 gate；桌面改地址后 reload 生效。
10. 清 cookie 后操作页面 → 回登录态，不散落 401。
11. 旧 URL（`/workbench`、`/projects`、`/org/profile`、`/automation`）落到重定向目标。
12. 内嵌 `apps/control-plane` 有同一套导航与页面；`/workspaces?project=<key>` 可进详情。

- [ ] **Step 5: 记录未覆盖项**

在提交/PR 描述中写明：
- 自动化 UI 本轮移除，后端 `/v1` 原样保留；后续在 workspace 内重加。
- `projectApi`/`taskApi`/`digitalAssistantApi`/`authSlice` 仍被 `layoutSlice`、`ChatInput`、`readStoredAuthUser` 使用，暂不删除。
- 控制面静态导出的工作区详情使用查询参数而非 `/workspaces/:key`。
