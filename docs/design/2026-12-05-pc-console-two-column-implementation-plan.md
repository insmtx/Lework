# PC 控制台两栏布局实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把 `/workspaces/console` 从「导航栏 + 会话栏 + 会话面板」三栏改成字面两栏：一根含全局导航与会话列表的侧栏 + 会话面板。

**Architecture:** 复用 `Shell` 已有的 `LeftRail` 作为唯一侧栏，在导航下方留一个列表挂载点；`ControlConsole` 用 React portal 把现有 `SessionSidebar` 渲染进这个挂载点，避免把会话状态上提到 `Shell`，也避免两块面板贴边伪装成一栏。没有 `Shell` 宿主（单元测试、直接宿主）时退回内联侧栏。

**Tech Stack:** React 19、TypeScript、Tailwind、zustand（`@lework/store`）、vitest + @testing-library/react。

**Spec:** `docs/design/2026-12-05-pc-console-two-column-design.md`

## Global Constraints

- 只改前端：`frontend/packages/{app-ui,control-ui,store}`；不动后端、不动 `frontend/apps/mobile`。
- 不复制 OpenCode 会话状态；`ControlConsole` 仍是会话数据唯一持有者。
- 不引入顶部导航条、不引入图标轨；收起后侧栏宽度为 0。
- 默认侧栏宽度 320，可拖 280–400，宽度持久化。
- 单元测试命令：`pnpm --filter @lework/app-ui test`、`pnpm --filter @lework/control-ui test`、`pnpm --filter @lework/store test`。
- 提交信息用中文，格式 `type(scope): subject`。
- 本次不实现：中宽（768–1023）抽屉、导航组折叠。这两项单独排期；本计划先把默认两栏、宽度与收起做对。

## Review Focus

- **无 `Shell` 宿主**：`ControlConsole` 在测试/直接宿主里必须仍显示会话列表，不能因为拿不到挂载点而消失。
- **挂载点首帧为空**：`available` 为真但 `element` 还没挂上时，不能把列表渲染成内联第三栏闪一下，也不能永久丢失。
- **收起态可达性**：宽度归零后，任何页面都要有一个可见的「展开侧栏」按钮。
- **移动端分支**：`isMobile` 为真时不能 portal，否则列表会在侧栏和主区各出现一次。
- **非控制台页面**：挂载点必须为空，导航下方不能出现残留内容。

---

## 文件结构

| 文件 | 责任 |
|---|---|
| `frontend/packages/app-ui/components/layout/sidebar-slot.tsx`（新建） | 侧栏列表挂载点的 context 与 hook |
| `frontend/packages/app-ui/components/layout/sidebar-slot.test.tsx`（新建） | 无宿主 / 有宿主两种状态 |
| `frontend/packages/app-ui/components/layout/LeftRail.tsx`（改） | 接收 `slotRef`，在导航下方渲染挂载点；收起宽度改 0 |
| `frontend/packages/app-ui/components/layout/Shell.tsx`（改） | 持有挂载点元素、包 provider、收起时渲染浮动展开按钮 |
| `frontend/packages/app-ui/components/layout/index.ts`（改） | 导出 slot provider/hook |
| `frontend/packages/store/utils/leftRailStorage.ts`（改） | 宽度默认 320、范围 280–400 |
| `frontend/packages/store/utils/leftRailStorage.test.ts`（改） | clamp 边界用例 |
| `frontend/packages/control-ui/src/components/session-sidebar.tsx`（改） | 新增 `embedded` 形态：不写死自身宽度、不重复背景 |
| `frontend/packages/control-ui/src/components/session-sidebar.test.tsx`（改） | embedded 不写死宽度 |
| `frontend/packages/control-ui/src/console.tsx`（改） | 有挂载点时 portal 会话列表；无宿主时内联 |
| `frontend/packages/control-ui/src/console.test.tsx`（改） | 断言会话列表进入挂载点 |

---

### Task 1: 侧栏列表挂载点

**Files:**
- Create: `frontend/packages/app-ui/components/layout/sidebar-slot.tsx`
- Test: `frontend/packages/app-ui/components/layout/sidebar-slot.test.tsx`
- Modify: `frontend/packages/app-ui/components/layout/index.ts`

**Interfaces:**
- Produces:
  - `SidebarSlotProvider({ element: HTMLElement | null; children: ReactNode })`
  - `useSidebarSlot(): { available: boolean; element: HTMLElement | null }`

- [ ] **Step 1: 写失败测试**

```tsx
// sidebar-slot.test.tsx
import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { SidebarSlotProvider, useSidebarSlot } from "./sidebar-slot";

function Probe() {
	const slot = useSidebarSlot();
	return <span>{`${slot.available ? "yes" : "no"}:${slot.element?.id ?? "none"}`}</span>;
}

describe("SidebarSlot", () => {
	it("无宿主时报告不可用", () => {
		render(<Probe />);
		expect(screen.getByText("no:none")).toBeTruthy();
	});

	it("宿主提供挂载点后报告元素", () => {
		const element = document.createElement("div");
		element.id = "slot";
		render(
			<SidebarSlotProvider element={element}>
				<Probe />
			</SidebarSlotProvider>,
		);
		expect(screen.getByText("yes:slot")).toBeTruthy();
	});
});
```

- [ ] **Step 2: 运行测试确认失败**

Run: `pnpm --filter @lework/app-ui test -- sidebar-slot`
Expected: FAIL，`sidebar-slot` 模块不存在。

- [ ] **Step 3: 实现 context 与 hook**

```tsx
// sidebar-slot.tsx
"use client";

import { createContext, type ReactNode, useContext, useMemo } from "react";

type SidebarSlotValue = { element: HTMLElement | null };

const SidebarSlotContext = createContext<SidebarSlotValue | undefined>(undefined);

/** 让页面把列表渲染进 Shell 的侧栏挂载点；没有 provider 时返回不可用。 */
export function SidebarSlotProvider({
	element,
	children,
}: {
	element: HTMLElement | null;
	children: ReactNode;
}) {
	const value = useMemo(() => ({ element }), [element]);
	return <SidebarSlotContext.Provider value={value}>{children}</SidebarSlotContext.Provider>;
}

export function useSidebarSlot(): { available: boolean; element: HTMLElement | null } {
	const value = useContext(SidebarSlotContext);
	return { available: value !== undefined, element: value?.element ?? null };
}
```

在 `components/layout/index.ts` 追加：

```ts
export { SidebarSlotProvider, useSidebarSlot } from "./sidebar-slot";
```

- [ ] **Step 4: 运行测试确认通过**

Run: `pnpm --filter @lework/app-ui test -- sidebar-slot`
Expected: PASS（2 个用例）。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/app-ui/components/layout/sidebar-slot.tsx frontend/packages/app-ui/components/layout/sidebar-slot.test.tsx frontend/packages/app-ui/components/layout/index.ts
git commit -m "feat(control-ui): 增加侧栏列表挂载点"
```

---

### Task 2: LeftRail 挂载点与 Shell 接线

**Files:**
- Modify: `frontend/packages/app-ui/components/layout/LeftRail.tsx`
- Modify: `frontend/packages/app-ui/components/layout/Shell.tsx`

**Interfaces:**
- Consumes: `SidebarSlotProvider`（Task 1）
- Produces:
  - `LeftRail` 新增可选 prop `slotRef?: (element: HTMLDivElement | null) => void`
  - `Shell` 无新增对外 prop；内部渲染 provider 与收起态展开按钮

- [ ] **Step 1: 给 LeftRail 加挂载点**

在 `LeftRail` 参数里加 `slotRef`：

```tsx
export function LeftRail({
	logoSrc = APP_LOGO_SRC,
	navigation,
	account,
	slotRef,
}: {
	logoSrc?: string;
	navigation?: AppNavigation;
	account?: ReactNode;
	slotRef?: (element: HTMLDivElement | null) => void;
}) {
```

把原来的导航容器改成「导航 + 挂载点」：

```tsx
<div className="flex min-h-0 flex-1 flex-col overflow-hidden">
	<nav className="lework-nav shrink-0" aria-label="主导航">
		{/* 原有导航项不动 */}
	</nav>
	<div ref={slotRef} className="flex min-h-0 flex-1 flex-col overflow-hidden" />
</div>
```

把收起宽度常量改为 0：

```tsx
const LEFT_RAIL_COLLAPSED_WIDTH = 0;
```

- [ ] **Step 2: Shell 持有挂载点并渲染展开按钮**

`Shell.tsx` 增加 import：

```tsx
import { useLayoutStore } from "@lework/store";
import { PanelLeftOpen } from "lucide-react";
import { SidebarSlotProvider } from "./sidebar-slot";
```

在组件内加：

```tsx
const [sidebarSlotElement, setSidebarSlotElement] = useState<HTMLElement | null>(null);
const leftRailCollapsed = useLayoutStore((s) => s.leftRailCollapsed);
const setLeftRailCollapsed = useLayoutStore((s) => s.setLeftRailCollapsed);
```

把 return 改成：

```tsx
return (
	<SidebarSlotProvider element={sidebarSlotElement}>
		<div className="lework-app-shell">
			<LeftRail
				logoSrc={logoSrc}
				navigation={navigation}
				account={account}
				slotRef={setSidebarSlotElement}
			/>
			<div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
				{banner}
				{children}
			</div>
			{leftRailCollapsed ? (
				<button
					type="button"
					onClick={() => setLeftRailCollapsed(false)}
					aria-label="展开侧栏"
					className="fixed bottom-4 left-4 z-50 inline-flex size-9 items-center justify-center rounded-full border border-[var(--lework-sidebar-border)] bg-[var(--lework-sidebar-bg)] text-[var(--lework-text)] shadow-md hover:bg-[var(--lework-primary-softer)]"
				>
					<PanelLeftOpen className="size-4" />
				</button>
			) : null}
		</div>
	</SidebarSlotProvider>
);
```

- [ ] **Step 3: 类型检查**

Run: `pnpm --filter @lework/app-ui typecheck`
Expected: PASS。

- [ ] **Step 4: 提交**

```bash
git add frontend/packages/app-ui/components/layout/LeftRail.tsx frontend/packages/app-ui/components/layout/Shell.tsx
git commit -m "feat(app-ui): 侧栏承载会话列表挂载点"
```

---

### Task 3: 侧栏宽度与收起

**Files:**
- Modify: `frontend/packages/store/utils/leftRailStorage.ts`
- Modify: `frontend/packages/store/utils/leftRailStorage.test.ts`

**Interfaces:**
- Produces: `LEFT_RAIL_MIN_WIDTH = 280`、`LEFT_RAIL_MAX_WIDTH = 400`、`LEFT_RAIL_DEFAULT_WIDTH = 320`。

- [ ] **Step 1: 写失败测试**

在 `leftRailStorage.test.ts` 的 import 里补 `LEFT_RAIL_MAX_WIDTH, LEFT_RAIL_MIN_WIDTH`，并加用例：

```ts
it("宽度限制在可读范围内", () => {
	expect(clampLeftRailWidth(100)).toBe(LEFT_RAIL_MIN_WIDTH);
	expect(clampLeftRailWidth(9999)).toBe(LEFT_RAIL_MAX_WIDTH);
});
```

- [ ] **Step 2: 运行测试确认失败**

Run: `pnpm --filter @lework/store test -- leftRailStorage`
Expected: FAIL，`100` 被 clamp 成旧下限 236。

- [ ] **Step 3: 改常量**

```ts
export const LEFT_RAIL_MIN_WIDTH = 280;
export const LEFT_RAIL_MAX_WIDTH = 400;
export const LEFT_RAIL_DEFAULT_WIDTH = 320;
```

- [ ] **Step 4: 运行测试确认通过**

Run: `pnpm --filter @lework/store test -- leftRailStorage`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/store/utils/leftRailStorage.ts frontend/packages/store/utils/leftRailStorage.test.ts
git commit -m "feat(store): 调整侧栏默认宽度与可拖范围"
```

---

### Task 4: SessionSidebar 嵌入式形态

**Files:**
- Modify: `frontend/packages/control-ui/src/components/session-sidebar.tsx`
- Modify: `frontend/packages/control-ui/src/components/session-sidebar.test.tsx`

**Interfaces:**
- Produces: `SessionSidebarProps` 新增 `embedded?: boolean`。
- 行为：`embedded` 为真时不写死 `md:w-80`、不重复侧栏底色；默认形态保持不变。

- [ ] **Step 1: 写失败测试**

在 `session-sidebar.test.tsx` 追加：

```tsx
it("embedded 模式不写死自身宽度", () => {
	const { container } = render(sidebar({ embedded: true }));
	const root = container.querySelector("aside");
	expect(root?.className ?? "").not.toContain("md:w-80");
});
```

- [ ] **Step 2: 运行测试确认失败**

Run: `pnpm --filter @lework/control-ui test -- session-sidebar`
Expected: FAIL，`root.className` 仍含 `md:w-80`。

- [ ] **Step 3: 加 embedded prop**

`SessionSidebarProps` 加 `embedded?: boolean;`，从参数解构出 `embedded = false`，根元素改为：

```tsx
<aside
	className={cn(
		"flex h-full w-full flex-col overflow-hidden",
		embedded ? "min-w-0" : "bg-[var(--lework-sidebar-bg)]/50 md:w-80 md:min-w-80",
	)}
>
```

- [ ] **Step 4: 运行测试确认通过**

Run: `pnpm --filter @lework/control-ui test -- session-sidebar`
Expected: PASS（原有用例 + 新用例）。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/control-ui/src/components/session-sidebar.tsx frontend/packages/control-ui/src/components/session-sidebar.test.tsx
git commit -m "feat(control-ui): 会话列表支持嵌入侧栏"
```

---

### Task 5: ControlConsole 两栏组合

**Files:**
- Modify: `frontend/packages/control-ui/src/console.tsx`
- Modify: `frontend/packages/control-ui/src/console.test.tsx`

**Interfaces:**
- Consumes: `useSidebarSlot`（Task 1）、`SessionSidebar` 的 `embedded`（Task 4）。

- [ ] **Step 1: 写失败测试**

在 `console.test.tsx` 顶部补：

```tsx
import { useState, type ReactNode } from "react";
import { SidebarSlotProvider } from "@lework/app-ui";
import { within } from "@testing-library/react";
```

追加用例：

```tsx
function SlotHost({ children }: { children: ReactNode }) {
	const [element, setElement] = useState<HTMLDivElement | null>(null);
	return (
		<SidebarSlotProvider element={element}>
			<div data-testid="sidebar-slot" ref={setElement} />
			{children}
		</SidebarSlotProvider>
	);
}

it("把会话列表挂进侧栏插槽", async () => {
	render(
		<SlotHost>
			<ControlConsole onNewTask={vi.fn()} />
		</SlotHost>,
	);
	await screen.findByText("演示");
	expect(within(screen.getByTestId("sidebar-slot")).getByText("演示")).toBeTruthy();
});
```

- [ ] **Step 2: 运行测试确认失败**

Run: `pnpm --filter @lework/control-ui test -- console`
Expected: FAIL，会话列表不在 `sidebar-slot` 内。

- [ ] **Step 3: 改 ControlConsole**

在 import 里加：

```tsx
import { createPortal } from "react-dom";
import { useSidebarSlot } from "@lework/app-ui";
```

在组件内 `isMobile` 之后加：

```tsx
const sidebarSlot = useSidebarSlot();
```

把 `const sidebar = (...)` 改成渲染函数（把原 `<SessionSidebar ... />` 整体搬进去，补 `embedded`）：

```tsx
const renderSidebar = (embedded: boolean) => (
	<SessionSidebar
		projects={projects}
		sessions={workspaceSessions}
		nodes={nodes}
		selectedNodeID={selectedNodeID}
		selectedSessionID={selectedSessionID}
		unreadOf={/* 原回调 */}
		onSelectSession={/* 原回调 */}
		onNewTask={onNewTask}
		onOpenProject={onOpenProject}
		loading={workspaceLoading}
		error={workspaceError}
		stateOf={/* 原回调 */}
		pendingOf={/* 原回调 */}
		archivedOf={isArchived}
		markedArchivedOf={isMarkedArchived}
		onToggleArchived={/* 原回调 */}
		onRefresh={refresh}
		embedded={embedded}
	/>
);
```

移动端分支把 `sidebar` 改成 `renderSidebar(false)`。

桌面 return 改成：

```tsx
const inlineSidebar = renderSidebar(false);
const portaledSidebar = sidebarSlot.element
	? createPortal(renderSidebar(true), sidebarSlot.element)
	: null;

return (
	<div className="flex h-dvh overflow-hidden">
		{sidebarSlot.available ? portaledSidebar : inlineSidebar}
		<main className="flex min-w-0 flex-1 flex-col">
			{/* 原有加载/错误/panel 不动 */}
		</main>
	</div>
);
```

- [ ] **Step 4: 运行测试确认通过**

Run: `pnpm --filter @lework/control-ui test -- console`
Expected: PASS（原有用例仍走内联回退）。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/control-ui/src/console.tsx frontend/packages/control-ui/src/console.test.tsx
git commit -m "feat(control-ui): 控制台改为单侧栏两栏布局"
```

---

### Task 6: 整体验证与文档

**Files:**
- Modify: `docs/design/2026-12-05-pc-console-two-column-design.md`（把状态改为「已实现（核心两栏）」并记录本次未做的两项）

- [ ] **Step 1: 跑受影响包测试**

```bash
pnpm --filter @lework/store test
pnpm --filter @lework/app-ui test
pnpm --filter @lework/control-ui test
```

Expected: 全部 PASS。

- [ ] **Step 2: 类型检查与构建**

```bash
pnpm --filter @lework/app-ui typecheck
pnpm --filter @lework/control-ui typecheck
pnpm --filter @lework/control-plane build
```

Expected: 全部 PASS。

- [ ] **Step 3: 更新设计文档状态**

把设计文档的 `状态：待确认` 改为 `状态：核心两栏已实现；中宽抽屉、导航组折叠待排期`。

- [ ] **Step 4: 提交**

```bash
git add docs/design/2026-12-05-pc-console-two-column-design.md
git commit -m "docs: 记录两栏布局实现状态"
```

---

## 自检

- **Spec coverage**：默认两栏（Task 2/5）、宽度与持久化（Task 3）、整栏收起为 0 + 展开入口（Task 2）、会话嵌入侧栏（Task 4）、无宿主回退（Task 1/5）都有任务；中宽抽屉、导航组折叠在 Global Constraints 明确排除。
- **Type consistency**：`SidebarSlotProvider` 的 `element`、`useSidebarSlot().available/element`、`LeftRail.slotRef`、`SessionSidebar.embedded` 在任务间一致。
- **Review Focus**：每个失败模式都有对应断言或回退分支。
