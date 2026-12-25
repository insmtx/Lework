# PC 端 Markdown 展示样式设计

- 日期：2026-12-07
- 状态：已实现（v0.18.13）
- 范围：`frontend/packages/styles/globals.css`、
  `frontend/packages/app-ui/components/common/{MarkdownRenderer,PlanBlock}.tsx`、
  `frontend/packages/control-ui/src/components/{conversation,file-preview}.tsx`

## 1. 意图

PC 控制面实际渲染 Markdown 的入口是 `@lework/control-ui`：

- `control-ui/src/components/conversation.tsx`（聊天回复）
- `control-ui/src/components/file-preview.tsx`（文件预览）

两处都直接用 `app-ui` 的 `MarkdownRenderer`，但样式只有零散的行内工具类，
没有统一排版，暗色主题下也没有可用的正文/标题/行内代码配色。

`app-ui` 里原有的 `AIMessageBubble`、`FilePreviewDrawer`、`AssistantDetailDialog`
经全仓引用核对**没有挂载点**，本次不动它们，只改真实在用的 control-ui 两处。

## 2. 目标与非目标

目标：

1. 新增共享 `.markdown-body` 组件样式，覆盖标题、段落、列表、链接、加粗、引用、
   分隔线、表格、行内代码、图片、KaTeX 溢出。
2. 明暗主题都正确：颜色只来自 `--lework-*` token，不写死 `slate-*`；同时补回
   Tailwind v4 preflight 清掉的列表符号、标题字重和引用外边距。
3. 表格可横向滚动，长公式不撑破布局。
4. 聊天正文与文件预览统一使用 `.markdown-body`。
5. 计划块 `PlanBlock` 表面 token 化，避免暗色下白卡配浅色标题。
6. 行内代码只命中 `:not(pre) > code`，不误伤 `CodeBlock` 内部的 `pre > code`。

非目标：

- 不加语法高亮（shiki / highlight.js）。
- 不改 `CodeBlock` 的语言标签、复制按钮、主题开关（后续单独做）。
- 不改 `AIMessageBubble` / `FilePreviewDrawer` / `AssistantDetailDialog` 这些未挂载组件。
- 不改移动端 `frontend/apps/mobile`。
- 不改 Markdown 解析、计划块指令、文件链接、数学公式行为。
- 不动后端。

## 3. 方案

选 B（专用样式），放弃 A（只补 `prose-invert`）与 C（升级代码块）：

- A 只能修暗色，且 control-ui 当前根本没有 `prose`，补 `prose-invert` 无从谈起。
- C 需要新增依赖或重做代码块，超出这次“展示样式”的范围。
- B 用现有 token 手调一遍，能同时解决排版与暗色，不加依赖。

## 4. 设计

### 4.1 样式位置

在 `frontend/packages/styles/globals.css` 的 `@layer components` 内新增
`.markdown-body`。Tailwind v4 层序是 base < components < utilities，调用点的
utility（如 `text-sm`）天然覆盖，不需要 `:where()` 降特异性。

注意：`globals.css` 里无层的 `.lework-file-link` 和 KaTeX 自带 CSS 会压过
components 层；新样式只补它们没有的属性（如 KaTeX 只加 overflow），不覆盖已有
颜色/对齐。

### 4.2 具体规则（设计基线）

- 正文：`color: inherit`、`line-height: inherit`。**不设 font-size/line-height**，
  跟随外层 `text-[15px] md:text-sm` 与 `text-sm leading-relaxed`。
- 首尾元素去外边距；段落 `margin: 0 0 10px`。
- 标题：`h1`–`h4` 20 / 18 / 16 / 15px，`h5`/`h6` 14px 且用次要色；
  全部 `font-weight: 600`、`color: var(--lework-text-strong)`、行高 1.4、
  上 18px / 下 8px。
- `strong`：`var(--lework-text-strong)`、600。
- 链接：`var(--lework-primary)`、下划线偏移 2px。
- 列表：恢复 preflight 清掉的符号 —— `ul { list-style: disc }`、
  `ol { list-style: decimal }`；`padding-left: 1.4em`、`margin: 0 0 10px`、
  `li` 上下 3px；嵌套列表 `li > ul/ol` 外边距归零。
- 任务列表：`ul.contains-task-list { list-style: none; padding-left: 0 }`，
  复选框与首行文字对齐（放在通用列表规则之后）。
- 引用：左侧 3px `var(--lework-control-border)` + `var(--lework-surface-soft)` 底、
  圆角 8px、内边距 8px 12px、`margin: 0 0 12px`、文字 `var(--lework-text-muted)`。
- 分隔线：1px `var(--lework-control-border)`，上下 16px。
- 行内代码：`.markdown-body :not(pre) > code`，等宽、`0.92em`、
  `var(--lework-surface-soft)` 底、`var(--lework-text-strong)` 字、
  1px `var(--lework-control-border)` 边、圆角 4px、左右 5px。
- **不写 `pre` 兜底**：react-markdown 未启用 raw HTML，所有 `pre` 都经
  `MarkdownRenderer` 交给 `CodeBlock`，兜底规则只会污染代码块内底。
- 表格：新增 `MarkdownRenderer` 的 `table` 组件，用
  `<div className="markdown-table-wrap">` 包一层并 `overflow-x: auto`；
  `table` 用 `width: max-content; min-width: 100%`，表头
  `var(--lework-surface-soft)` 底、`var(--lework-text-strong)` 字，
  单元格 1px `var(--lework-control-border)` 边、6px 10px 内边距。
- 图片：`max-width: 100%`、圆角 8px。
- 公式：`.markdown-body .katex-display { overflow-x: auto; overflow-y: hidden }`。
  已知取舍：KaTeX 默认居中 + `nowrap`，超宽时左侧可能滚不到，本次先不强行左对齐。

### 4.3 计划块

`PlanBlock` 被 `MarkdownRenderer` 内部渲染，control-ui 聊天同样会触发。当前卡片写死
`bg-white` / `text-slate-700`，加上 `.markdown-body` 后暗色下会变成白底浅字，必须
一起 token 化：

- 卡面：`bg-[var(--lework-surface)]`、`border-[var(--lework-control-border)]`、
  hover `bg-[var(--lework-surface-soft)]`。
- 标题/正文：`var(--lework-text-strong)` / `var(--lework-text)`。
- 复制/预览按钮：`var(--lework-text-muted)` → hover `var(--lework-text-strong)` + `var(--lework-surface-soft)`。
- 底部渐隐：`from-[var(--lework-surface)] to-transparent`。

### 4.4 调用点

- `control-ui/src/components/conversation.tsx`：`MarkdownRenderer` 的
  `className` 换成 `markdown-body`（去掉 `[&_p:not(:first-child)]:mt-3 [&_p]:my-0`）。
- `control-ui/src/components/file-preview.tsx`：`className="text-sm leading-relaxed"` →
  `markdown-body text-sm leading-relaxed`（保留外层字号/行高）。
- `MarkdownRenderer` 只增加 `table` 包装，不改解析与现有 `a` / `pre` 组件。
- `globals.css` 里 `[data-slot="ai-message"] .prose` 规则保留：未挂载的
  `app-ui` 组件仍在用 `prose`，本次不动它们，也不删这条规则。

## 5. 验证

- 新增 `MarkdownRenderer` 表格测试：GFM 表格渲染在 `.markdown-table-wrap` 内。
- `cd frontend && pnpm --filter @lework/app-ui test`。
- `pnpm --filter @lework/control-ui test`（conversation / file-preview 是活调用点）。
- `pnpm -r typecheck`。
- `pnpm --filter @lework/control-plane build`（CI 同款构建）。
- 手动切亮/暗主题，检查真实控制台的会话回复和文件预览：标题、加粗、行内代码、
  引用、表格、长公式、计划块。

## 6. 已知取舍与风险

- 字体尺寸跟随外层，不写死；标题尺寸仍固定 px。
- `FilePreview` 外层由 `file-browser` 提供底色，`FilePreview` 自身不设背景；
  暗色下跟随面板 token，不是白底。
- `PlanBlock` 的全卡覆盖按钮（absolute inset-0）会挡住表格横向滚动条拖动，
  这是既有交互，表格让它更显眼，本次只记录不重做。
- 未挂载的 `app-ui` 组件保持原样，避免为死代码引入回归。
- 未跑浏览器实测；KaTeX 居中溢出与 preflight 行为按 Tailwind v4 / KaTeX
  已知语义处理，实施后需手动切一次暗色确认。
