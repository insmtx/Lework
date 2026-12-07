# PC 端 Markdown 展示样式 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task (native execution). Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 PC 控制面真实在用的 Markdown（control-ui 会话回复、文件预览）使用统一的 `.markdown-body` 样式，明暗主题都正确。

**Architecture:** 在共享 `packages/styles/globals.css` 的 components 层新增 `.markdown-body`，颜色全部取自 `--lework-*` 语义 token；`MarkdownRenderer` 只增加表格滚动容器；control-ui 两处调用点切换类名；`PlanBlock` 表面 token 化避免暗色白卡浅字。

**Tech Stack:** Next.js、Tailwind CSS v4、react-markdown、Vitest。

**Spec:** `docs/design/2026-12-07-pc-markdown-styles-design.md`

## Global Constraints

- 只改真实挂载点：`control-ui` 的 `conversation.tsx`、`file-preview.tsx`。
- 不引入新依赖；不加语法高亮；不改 `CodeBlock`。
- 颜色只用 `--lework-*` token，不写死 `slate-*`。
- `.markdown-body` 不设 `font-size` / `line-height`，跟随外层。
- 不删除未挂载 `app-ui` 组件的 `prose` 类，不动移动端。

## Review Focus

- 行内代码不能误伤 `CodeBlock` 的 `pre > code`：选择器必须是 `:not(pre) > code`。
- 暗色下 `PlanBlock` 不能出现白底浅字：卡片与文字一起 token 化。
- 表格必须能横向滚动，且不破坏 PlanBlock 分段渲染。
- 列表符号与标题字重不能被 Tailwind preflight 清掉。

---

### Task 1: GFM 表格滚动容器

**Files:**
- Modify: `frontend/packages/app-ui/components/common/MarkdownRenderer.tsx`
- Test: `frontend/packages/app-ui/components/common/MarkdownRenderer.test.tsx`

**Interfaces:**
- Produces: `buildMarkdownComponents` 返回的 `table` 组件，DOM 结构为 `.markdown-table-wrap > table`。

- [ ] **Step 1: 写失败测试**

在 `MarkdownRenderer.test.tsx` 末尾新增：

```tsx
describe("MarkdownRenderer tables", () => {
	it("wraps GFM tables for horizontal scrolling", () => {
		const { container } = render(
			<MarkdownRenderer content={"| a | b |\n| - | - |\n| 1 | 2 |"} />,
		);
		const wrap = container.querySelector(".markdown-table-wrap");
		expect(wrap).not.toBeNull();
		expect(wrap?.querySelector("table")).not.toBeNull();
	});
});
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd frontend && pnpm --filter @lework/app-ui test -- MarkdownRenderer.test.tsx`
Expected: FAIL，`wrap` 为 null。

- [ ] **Step 3: 在 `buildMarkdownComponents` 增加 `table`**

```tsx
table: ({ children }) => (
	<div className="markdown-table-wrap">
		<table>{children}</table>
	</div>
),
```

- [ ] **Step 4: 运行测试确认通过**

Run: `cd frontend && pnpm --filter @lework/app-ui test -- MarkdownRenderer.test.tsx`
Expected: PASS。

### Task 2: `.markdown-body` 共享样式

**Files:**
- Modify: `frontend/packages/styles/globals.css`（`@layer components` 内，`@layer` 结束的 `}` 之前）

- [ ] **Step 1: 加入样式**

覆盖正文、首尾边距、标题字号/字重、strong、链接、列表符号与间距、任务列表、引用、分隔线、`:not(pre) > code` 行内代码、`.markdown-table-wrap` 表格、图片、KaTeX 横向溢出。正文 `color: inherit`、`line-height: inherit`，不写 `pre` 兜底。

- [ ] **Step 2: 构建检查**

Run: `cd frontend && pnpm --filter @lework/control-plane build`
Expected: 构建成功，无 CSS 解析错误。

### Task 3: control-ui 挂载点切换

**Files:**
- Modify: `frontend/packages/control-ui/src/components/conversation.tsx:143-147`
- Modify: `frontend/packages/control-ui/src/components/file-preview.tsx:97`

**Interfaces:**
- Consumes: `.markdown-body`（Task 2）。

- [ ] **Step 1: conversation 切换类名**

`className="[&_p:not(:first-child)]:mt-3 [&_p]:my-0"` → `className="markdown-body"`。

- [ ] **Step 2: file-preview 切换类名**

`className="text-sm leading-relaxed"` → `className="markdown-body text-sm leading-relaxed"`。

- [ ] **Step 3: 运行测试**

Run: `cd frontend && pnpm --filter @lework/control-ui test`
Expected: PASS。

### Task 4: PlanBlock 表面 token 化

**Files:**
- Modify: `frontend/packages/app-ui/components/common/PlanBlock.tsx`

- [ ] **Step 1: 替换写死颜色**

- 标题、正文、按钮文字和 hover 底色改用 `--lework-text-strong` / `--lework-text` / `--lework-text-muted` / `--lework-surface` / `--lework-surface-soft` / `--lework-control-border`。
- 底部渐隐 `from-white/65 via-white/20` → `from-[var(--lework-surface)] to-transparent`。

- [ ] **Step 2: 运行测试**

Run: `cd frontend && pnpm --filter @lework/app-ui test -- PlanBlock.test.tsx`
Expected: PASS。

### Task 5: 整体验证

- [ ] **Step 1:** `cd frontend && pnpm --filter @lework/app-ui test`
- [ ] **Step 2:** `cd frontend && pnpm --filter @lework/control-ui test`
- [ ] **Step 3:** `cd frontend && pnpm -r typecheck`
- [ ] **Step 4:** `cd frontend && pnpm --filter @lework/control-plane build`
- [ ] **Step 5:** 手动切亮/暗主题，检查真实控制台的会话回复、文件预览、计划块、表格、长公式。

## 已知取舍

- KaTeX 超宽公式默认居中，左侧可能滚不到，本次不强制左对齐。
- PlanBlock 全卡覆盖按钮会挡住表格滚动条拖动，属既有交互。
- 未挂载的 `app-ui` 组件保持原样。
