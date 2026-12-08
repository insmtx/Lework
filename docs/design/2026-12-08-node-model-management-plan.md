# PC 模型管理下沉到节点 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把 PC 的模型管理从一级页面改成 `/nodes/models?node=<id>`，入口在「我的电脑」节点卡片，补齐启动/重启 OpenCode，并移除旧的一级入口。

**Architecture:** 路由仍是 `consoleRoutes` 单一来源；因为 `frontend/apps/control-plane` 是静态导出，节点 id 只能走查询参数（先例 `/workspaces?project=<key>`）。`ModelsView` 从「自带电脑下拉」改为接收 `nodeID`，`listNodes()` 仅用于解析节点名与存在性；`NodesView` 通过 `onOpenModels` 回调把入口交给三端路由层。

**Tech Stack:** Next.js App Router（web / control-plane）、react-router（desktop）、React 19、Vitest + Testing Library、pnpm workspace。

**Spec:** `docs/design/2026-12-08-node-model-management-design.md`

## Global Constraints

- 路由路径只能来自 `frontend/packages/control-ui/src/console-app/routes.ts`；三端不允许各写一份。
- 静态导出端不得引入运行时动态路由段；节点 id 用查询参数 `node`。
- 页面不复制节点/会话状态：`ModelsView` 只用 `listNodes()` 做单节点解析，不渲染节点列表。
- 前端提交前跑 `pnpm -r typecheck && pnpm -r test`；控制面构建 `pnpm --filter @lework/control-plane build`。
- Commit message 用中文，约定式前缀。

## Review Focus

- 直接打开/刷新 `/nodes/models`（无 `node` 参数）：不能白屏或卡在加载，应给出「找不到这台电脑」并可返回。
- `node` 指向已移除/未知节点：同上，且不发起模型配置请求。
- 旧链接 `/models`：三端都要落到节点页，不能 404。
- 节点离线或配置读不到：保留错误提示与刷新，不丢返回入口。
- OpenCode 未运行 / 已运行但未接管：只显示对应的启动或重启按钮，不能两个同时出现。

---

### Task 1: 路由表新增节点模型路径

**Files:**
- Modify: `frontend/packages/control-ui/src/console-app/routes.ts`
- Test: `frontend/packages/control-ui/src/console-app/routes.test.ts`

**Interfaces:**
- Consumes: 无。
- Produces: `consoleRoutes.nodeModels: "/nodes/models"`（`models` 键被删除）；`nodeModelsPath(id: string): string` 返回 `/nodes/models?node=<encodeURIComponent(id)>`。

- [ ] **Step 1: 改测试**

在 `routes.test.ts` 的键断言里把 `"models"` 换成 `"nodeModels"`，并新增：

```ts
import { consoleRoutes, consoleSessionPath, nodeModelsPath, workspaceFilesPath, workspacePath } from "./routes";

it("carries the selected node in the model page query", () => {
	expect(nodeModelsPath("n/1")).toBe("/nodes/models?node=n%2F1");
	expect(consoleRoutes.nodeModels).toBe("/nodes/models");
});
```

- [ ] **Step 2: 运行测试确认失败**

Run: `pnpm --filter @lework/control-ui test routes.test.ts`
Expected: FAIL — `nodeModelsPath` 未导出 / 键不匹配。

- [ ] **Step 3: 实现**

`routes.ts`：删除 `models: "/models"`，加 `nodeModels: "/nodes/models"`；新增：

```ts
export function nodeModelsPath(id: string): string {
	return `${consoleRoutes.nodeModels}?node=${encodeURIComponent(id)}`;
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `pnpm --filter @lework/control-ui test routes.test.ts`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/control-ui/src/console-app/routes.ts frontend/packages/control-ui/src/console-app/routes.test.ts
git commit -m "refactor(control-ui): 模型路由改为节点下的查询参数"
```

### Task 2: 移除模型管理一级入口

**Files:**
- Modify: `frontend/packages/app-ui/components/layout/route-active.ts`
- Modify: `frontend/packages/app-ui/components/layout/LeftRail.tsx`
- Modify: `frontend/packages/control-ui/src/console-app/navigation.ts`
- Test: `frontend/packages/app-ui/components/layout/LeftRail.test.tsx`
- Test: `frontend/packages/control-ui/src/console-app/navigation.test.ts`

**Interfaces:**
- Consumes: `consoleRoutes.nodeModels`（Task 1）。
- Produces: `AppRoute` 不再含 `"models"`；`AppNavigation.goToRoute` 的合法值同步收窄。

- [ ] **Step 1: 改测试**

`LeftRail.test.tsx`：从 `renders the primary entry points` 的标签数组删除 `"模型管理"`，并新增断言：

```ts
it("keeps model management inside the nodes entry", () => {
	renderRail();
	expect(screen.queryByText("模型管理")).not.toBeInTheDocument();
});
```

`navigation.test.ts`：删除 `nav.goToRoute("models")` 与期望数组里的 `"/models"`。

- [ ] **Step 2: 运行测试确认失败**

Run: `pnpm -r test -- LeftRail.test.tsx navigation.test.ts`
Expected: FAIL — 仍渲染「模型管理」/ 仍有 `/models`。

- [ ] **Step 3: 实现**

- `route-active.ts`：删 `| "models"`。
- `LeftRail.tsx`：删 `{ route: "models", label: "模型管理", icon: <Cpu .../> }` 与 `Cpu` 导入。
- `navigation.ts`：删 `models: consoleRoutes.models,`。

- [ ] **Step 4: 运行测试确认通过**

Run: `pnpm -r test -- LeftRail.test.tsx navigation.test.ts`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/app-ui/components/layout/route-active.ts frontend/packages/app-ui/components/layout/LeftRail.tsx frontend/packages/control-ui/src/console-app/navigation.ts frontend/packages/app-ui/components/layout/LeftRail.test.tsx frontend/packages/control-ui/src/console-app/navigation.test.ts
git commit -m "refactor(app-ui): 一级菜单移除模型管理"
```

### Task 3: ModelsView 按节点渲染

**Files:**
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/models-view.tsx`
- Test: `frontend/packages/control-ui/src/console-app/control-plane/models-view.test.tsx`

**Interfaces:**
- Consumes: `useControlApi().client` 的 `listNodes` / `getNodeModelConfig`。
- Produces: `export function ModelsView({ nodeID, onBack }: { nodeID: string; onBack?: () => void })`。Task 5 的宿主按此签名挂载。

- [ ] **Step 1: 改测试**

`renderView` 改为 `render(<ControlApiProvider client={client}><ModelsView nodeID="n1" /></ControlApiProvider>)`。新增：

```ts
it("shows the node name and no node selector", async () => {
	renderView(fakeClient());
	expect(await screen.findByText("本机 · 模型与 Provider")).toBeInTheDocument();
	expect(screen.queryByLabelText("选择电脑")).not.toBeInTheDocument();
});

it("asks for a node when the page is opened without one", async () => {
	const client = fakeClient();
	render(
		<ControlApiProvider client={client}>
			<ModelsView nodeID="" onBack={vi.fn()} />
		</ControlApiProvider>,
	);
	expect(await screen.findByText("找不到这台电脑")).toBeInTheDocument();
	expect(client.getNodeModelConfig).not.toHaveBeenCalled();
});

it("reports an unknown node without loading its config", async () => {
	const client = fakeClient({ listNodes: vi.fn().mockResolvedValue([]) });
	render(
		<ControlApiProvider client={client}>
			<ModelsView nodeID="gone" onBack={vi.fn()} />
		</ControlApiProvider>,
	);
	expect(await screen.findByText("找不到这台电脑")).toBeInTheDocument();
	expect(client.getNodeModelConfig).not.toHaveBeenCalled();
});

it("keeps the back entry when the node config cannot be read", async () => {
	const client = fakeClient({
		getNodeModelConfig: vi.fn().mockRejectedValue(new ApiError(503, "node_offline", "电脑离线")),
	});
	render(
		<ControlApiProvider client={client}>
			<ModelsView nodeID="n1" onBack={vi.fn()} />
		</ControlApiProvider>,
	);
	expect(await screen.findByText("无法读取配置")).toBeInTheDocument();
	expect(screen.getByRole("button", { name: "返回我的电脑" })).toBeInTheDocument();
});
```

- [ ] **Step 2: 运行测试确认失败**

Run: `pnpm --filter @lework/control-ui test models-view.test.tsx`
Expected: FAIL — `ModelsView` 不接受 `nodeID`。

- [ ] **Step 3: 实现**

`models-view.tsx`：

- 签名改 `ModelsView({ nodeID, onBack })`。
- 删除 `nodeID` state、`setNodeID`、下拉 `<select aria-label="选择电脑">` 与「电脑」卡片整段。
- 新增 `node`/`nodeLoading` state；`loadNode` 调 `client.listNodes()` 后用 `find((n) => n.id === nodeID)` 得节点。`nodeID` 为空时直接结束且置 `node` 为 `null`。
- 仅在 `node` 存在时执行 `loadSnapshot(nodeID)`（`useEffect` 依赖 `node?.id`），未知节点不请求配置。
- Header：`title={node ? \`${node.name} · 模型与 Provider\` : "模型与 Provider"}`，`description="默认模型、Provider 与 API Key 只写在这台电脑的 OpenCode 中。"`，`onBack={onBack}`，`backLabel="返回我的电脑"`。
- 节点为空/未知时渲染空状态「找不到这台电脑」，描述「这台电脑可能已被移除。」，并在 `onBack` 存在时给「返回我的电脑」按钮。
- 「无法读取配置」空状态同样在 `onBack` 存在时给「返回我的电脑」按钮。
- 保留默认模型、Provider、密钥、模型目录、接入官方 Provider、自定义 Provider 全部逻辑。

- [ ] **Step 4: 运行测试确认通过**

Run: `pnpm --filter @lework/control-ui test models-view.test.tsx`
Expected: PASS（3 个旧测试 + 3 个新测试）。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/control-ui/src/console-app/control-plane/models-view.tsx frontend/packages/control-ui/src/console-app/control-plane/models-view.test.tsx
git commit -m "refactor(control-ui): 模型页按节点渲染，去掉电脑下拉"
```

### Task 4: 模型页补齐启动/重启 OpenCode

**Files:**
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/models-view.tsx`
- Test: `frontend/packages/control-ui/src/console-app/control-plane/models-view.test.tsx`

**Interfaces:**
- Consumes: `client.startOpenCode(node: string)`、`client.restartOpenCode(node: string)`（`frontend/packages/api/src/client.ts`）。
- Produces: 无新导出；页面出现「启动 OpenCode」「重启 OpenCode」按钮。

- [ ] **Step 1: 改测试**

新增（`stoppedSnapshot`/`restartNeededSnapshot` 由 `snapshot` 展开改写 `service`）：

```ts
const stoppedSnapshot: NodeModelConfig = {
	...snapshot,
	service: { running: false, mode: "managed", overlayActive: false, managedConfig: true, attachOnly: false },
};

it("starts OpenCode when it is not running", async () => {
	vi.useFakeTimers();
	try {
		const client = fakeClient({ getNodeModelConfig: vi.fn().mockResolvedValue(stoppedSnapshot) });
		renderView(client);
		const button = await screen.findByRole("button", { name: "启动 OpenCode" });
		fireEvent.click(button);
		await vi.advanceTimersByTimeAsync(2000);
		expect(client.startOpenCode).toHaveBeenCalledWith("n1");
		expect(client.restartOpenCode).not.toHaveBeenCalled();
	} finally {
		vi.useRealTimers();
	}
});

const restartNeededSnapshot: NodeModelConfig = {
	...snapshot,
	service: { running: true, mode: "managed", overlayActive: false, managedConfig: true, attachOnly: false },
};

it("restarts OpenCode only when the managed config is not active yet", async () => {
	vi.useFakeTimers();
	try {
		const client = fakeClient({ getNodeModelConfig: vi.fn().mockResolvedValue(restartNeededSnapshot) });
		renderView(client);
		expect(screen.queryByRole("button", { name: "启动 OpenCode" })).not.toBeInTheDocument();
		fireEvent.click(await screen.findByRole("button", { name: "重启 OpenCode" }));
		await vi.advanceTimersByTimeAsync(2500);
		expect(client.restartOpenCode).toHaveBeenCalledWith("n1");
		expect(client.startOpenCode).not.toHaveBeenCalled();
	} finally {
		vi.useRealTimers();
	}
});
```

并在 `fakeClient` 的默认实现里补 `startOpenCode: vi.fn().mockResolvedValue(undefined)`、`restartOpenCode: vi.fn().mockResolvedValue(undefined)`。

- [ ] **Step 2: 运行测试确认失败**

Run: `pnpm --filter @lework/control-ui test models-view.test.tsx`
Expected: FAIL — 找不到「启动 OpenCode」。

- [ ] **Step 3: 实现**

在 `notice` 非空时，把原来的提示段落替换为状态卡片：

- `canStart = !service.running && !service.attachOnly`
- `canRestart = service.running && !service.overlayActive && service.managedConfig && !service.attachOnly`
- 「启动 OpenCode」仅 `canStart` 时渲染；「重启 OpenCode」仅 `canRestart` 时渲染；两者都保留「刷新」。
- 行为：`startOpenCode` 后等 1500ms，`restartOpenCode` 后等 2000ms（与移动端 `node/[id]/model.tsx` 一致），再 `await loadSnapshot(nodeID)`；`busy` 复用现有字符串状态，生命周期期间禁用按钮。

- [ ] **Step 4: 运行测试确认通过**

Run: `pnpm --filter @lework/control-ui test models-view.test.tsx`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/control-ui/src/console-app/control-plane/models-view.tsx frontend/packages/control-ui/src/console-app/control-plane/models-view.test.tsx
git commit -m "feat(control-ui): 模型页支持启动与重启 OpenCode"
```

### Task 5: 节点卡片入口与三端接线

**Files:**
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/nodes-view.tsx`
- Test: `frontend/packages/control-ui/src/console-app/control-plane/views.test.tsx`
- Create: `frontend/apps/web/app/(shell)/nodes/models/page.tsx`
- Modify: `frontend/apps/web/app/(shell)/nodes/page.tsx`
- Delete: `frontend/apps/web/app/(shell)/models/page.tsx`
- Modify: `frontend/apps/web/next.config.ts`
- Create: `frontend/apps/control-plane/app/(console)/nodes/models/page.tsx`
- Modify: `frontend/apps/control-plane/app/(console)/nodes/page.tsx`
- Modify: `frontend/apps/control-plane/app/(console)/models/page.tsx`
- Modify: `frontend/apps/desktop/src/renderer/src/routes.tsx`
- Test: `frontend/apps/desktop/src/renderer/src/__tests__/routes.test.tsx`

**Interfaces:**
- Consumes: `ModelsView({ nodeID, onBack })`（Task 3）、`nodeModelsPath` / `consoleRoutes.nodeModels`（Task 1）。
- Produces: `NodesView({ onOpenModels }: { onOpenModels?: (nodeID: string) => void })`。

- [ ] **Step 1: 改测试**

`views.test.tsx` 新增：

```ts
it("opens the node model page from a node card", async () => {
	mockClient.listNodes.mockResolvedValue([{ id: "node-1", name: "本机", connected: true }]);
	mockClient.getNodeHealth.mockResolvedValue(null);
	const onOpenModels = vi.fn();
	render(<NodesView onOpenModels={onOpenModels} />);
	fireEvent.click(await screen.findByRole("button", { name: /模型/ }));
	expect(onOpenModels).toHaveBeenCalledWith("node-1");
});
```

desktop `routes.test.tsx`：把 `ModelsView: marker("models")` 换成按 nodeID 输出的标记

```tsx
ModelsView: ({ nodeID }: { nodeID: string }) => <div>{`models:${nodeID}`}</div>,
```

断言改为 `expect(await renderAt("/nodes/models?node=n1")).toContain("models:n1");`；把 `/models` 从「renders the five-entry routes」移到「redirects legacy paths」里，断言 `toContain("nodes")`。

- [ ] **Step 2: 运行测试确认失败**

Run: `pnpm --filter @lework/control-ui test views.test.tsx && pnpm --filter @lework/desktop test routes.test.tsx`
Expected: FAIL — 无「模型」按钮 / `/models` 仍渲染模型页。

- [ ] **Step 3: 实现**

`NodesView`：

- 签名改 `NodesView({ onOpenModels }: { onOpenModels?: (nodeID: string) => void } = {})`。
- 在卡片生命周期按钮组旁加：`<Button size="sm" variant="outline" onClick={() => onOpenModels?.(node.id)}><Cpu className="size-3.5" /> 模型</Button>`（从 `lucide-react` 导入 `Cpu`），节点离线时仍可进入只读页。

web：

```tsx
// (shell)/nodes/page.tsx
export default function NodesPage() {
	const router = useRouter();
	return <NodesView onOpenModels={(id) => router.push(nodeModelsPath(id))} />;
}
```

```tsx
// (shell)/nodes/models/page.tsx
"use client";

import { consoleRoutes, ModelsView, nodeModelsPath } from "@lework/control-ui";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense } from "react";

function ModelsWithQuery() {
	const router = useRouter();
	const nodeID = useSearchParams().get("node") ?? "";
	return <ModelsView nodeID={nodeID} onBack={() => router.push(consoleRoutes.nodes)} />;
}

export default function ModelsPage() {
	return (
		<Suspense fallback={null}>
			<ModelsWithQuery />
		</Suspense>
	);
}
```

`next.config.ts` 的 `redirects` 增加 `{ source: "/models", destination: "/nodes", permanent: false }`，并删除 `app/(shell)/models/page.tsx`（重定向已覆盖旧路径）。

control-plane：`nodes/page.tsx` 与 `nodes/models/page.tsx` 同上（用 `useRouter`/`useSearchParams`，页面外层 `"use client"`，`Suspense` 包裹）。`models/page.tsx` 改为：

```tsx
"use client";

import { consoleRoutes } from "@lework/control-ui";
import { useRouter } from "next/navigation";
import { useEffect } from "react";

export default function ModelsPage() {
	const router = useRouter();
	useEffect(() => router.replace(consoleRoutes.nodes), [router]);
	return null;
}
```

desktop `routes.tsx`：

```tsx
<Route path={consoleRoutes.nodes} element={<NodesRoute />} />
<Route path={consoleRoutes.nodeModels} element={<NodeModelsRoute />} />
<Route path="/models" element={<Navigate to={consoleRoutes.nodes} replace />} />
```

```tsx
function NodesRoute() {
	const navigate = useNavigate();
	return <NodesView onOpenModels={(id) => navigate(nodeModelsPath(id))} />;
}

function NodeModelsRoute() {
	const navigate = useNavigate();
	const [search] = useSearchParams();
	return (
		<ModelsView
			nodeID={search.get("node") ?? ""}
			onBack={() => navigate(consoleRoutes.nodes)}
		/>
	);
}
```

（`nodeModelsPath` 从 `@lework/control-ui` 导入。）

- [ ] **Step 4: 运行测试与类型检查**

Run: `pnpm --filter @lework/control-ui test views.test.tsx && pnpm --filter @lework/desktop test routes.test.tsx && pnpm -r typecheck`
Expected: PASS，typecheck 无 `models` 一级路由残留。

- [ ] **Step 5: 提交**

```bash
git add -A frontend/apps frontend/packages/control-ui
git commit -m "feat(web): 模型入口收进我的电脑，三端接线并重定向旧路径"
```

### Task 6: 全量验证

**Files:** 无改动（只验证）。

- [ ] **Step 1: 跑前端全量检查**

Run: `cd frontend && pnpm -r typecheck && pnpm -r test`
Expected: 全部通过。

- [ ] **Step 2: 构建两个 Next 应用**

Run: `cd frontend && pnpm --filter @lework/control-plane build && pnpm --filter @lework/web build`
Expected: 构建成功；`/nodes/models` 出现在静态产物中，`/models` 不再是独立入口。

- [ ] **Step 3: 手动核对**

启动一个本地控制面与 web（换端口，不动用户已有进程），依次验证：

1. 「我的电脑」不出现「模型管理」一级项；节点卡片有「模型」。
2. `/nodes/models?node=<id>` 直接打开/刷新正常，Header 有节点名与返回。
3. `/nodes/models` 无参数、`node` 不存在：显示「找不到这台电脑」+ 返回。
4. 旧 `/models` 跳到 `/nodes`。
5. 未运行时出现「启动 OpenCode」；点击后按钮消失、配置可编辑。

- [ ] **Step 4: 提交（如有手动验证产生的小修）**

```bash
git add -A
git commit -m "test(web): 校验模型管理下沉到节点"
```
