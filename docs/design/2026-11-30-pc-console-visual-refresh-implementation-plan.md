# PC 控制面内容区视觉重构实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 PC 控制面内容区与现有菜单栏使用同一套视觉语言，并把首页做成轻量工作台。

**Architecture:** 以 `--lework-*` token 和少量共享 CSS 类为基座，给 5 个入口、项目详情、文件页补统一页面骨架；会话页只做 token/文案对齐，不包装新布局。数据获取、SSE、审批、Diff、终端逻辑不改。

**Tech Stack:** Next.js 15、React 19、Tailwind v4、shadcn 组件（`@lework/ui`）、Vitest + Testing Library。

**Spec:** `docs/design/2026-11-30-pc-console-visual-refresh-design.md`

## Global Constraints

- 不新增依赖，不引入第二套 UI 框架；复用 `@lework/ui` 与 `--lework-*`。
- 移动端 `frontend/apps/mobile` 不动；`ControlConsole` 的 `isMobile` 单栏行为不变。
- 不新增后端请求；首页指标只消费已有 `listNodes` / `listProjects` / `getOverview`。
- 保留现有测试文本契约（如“还没有工作区”“管理节点”“打开”“处理”“新任务”“任务内容”“发送任务”）。
- 会话页英文只改控制台内部文案，不改节点/服务端返回值。
- 只改浅色主题；token 重映射限定在 `apps/control-plane`。
- 不重启用户已启动的服务；需要预览时另起端口。
- 提交只暂存本计划涉及的路径，`git add` 不整目录。

## Review Focus

- 节点离线：发送/审批仍应禁用，且提示为中文；由 `composer.test.tsx` / `session-panel.test.tsx` 覆盖。
- 未选择会话：空白态应为中文且不报错；由 `session-panel.test.tsx` 覆盖。
- 空数据：项目、节点、待处理为空时仍渲染空状态且按钮可点；由 `views.test.tsx` 覆盖。
- 超长名称/路径：卡片必须 `truncate`，不能把网格撑破；人工走查。
- 弹层：token 重映射后 Dialog/Dropdown 仍可读；人工走查登录、认领、新建项目弹窗。

---

### Task 1: 视觉基座、导航高亮、PageHeader

**Files:**
- Create: `frontend/packages/app-ui/components/layout/route-active.ts`
- Create: `frontend/packages/app-ui/components/layout/route-active.test.ts`
- Modify: `frontend/packages/app-ui/components/layout/LeftRail.tsx:24-54`、`:294-332`
- Create: `frontend/packages/control-ui/src/components/page-header.tsx`
- Modify: `frontend/packages/control-ui/src/index.ts`
- Modify: `frontend/packages/styles/globals.css`
- Modify: `frontend/packages/design-tokens/src/index.ts`
- Modify: `frontend/apps/control-plane/app/globals.css`

**Interfaces:**
- Produces: `export type AppRoute = "chat" | "workspaces" | "nodes" | "pending" | "settings"`（从 `route-active.ts` 导出，`LeftRail` 继续 re-export）。
- Produces: `export function isRouteActive(currentPath: string | undefined, route: AppRoute): boolean`。
- Produces: `PageHeader({ icon, title, description, meta, actions, onBack }: PageHeaderProps): ReactElement`，从 `@lework/control-ui` 导出。

- [ ] **Step 1: 写失败测试 `route-active.test.ts`**

断言：`"/"` 与 `"/chat"` 命中 `chat`；`"/chat/abc"` 命中 `chat`；`"/nodes"` 命中 `nodes`；`"/workspaces/console"` 命中 `workspaces`；`"/nodes"` 不命中 `chat`；`undefined` 一律 false。

- [ ] **Step 2: 运行测试确认失败**

Run: `pnpm --filter @lework/app-ui test -- route-active`
Expected: FAIL，`isRouteActive` 不存在。

- [ ] **Step 3: 实现 `route-active.ts` 并接线**

把 `AppRoute` 与 `isRouteActive` 从 `LeftRail.tsx` 移出；`chat` 额外认根路径 `/`。
导航按钮同时加 `data-active={isRouteActive(navigation?.currentPath, item.route)}`，保留 `aria-current`。设置按钮同样处理。

- [ ] **Step 4: 运行测试确认通过**

Run: `pnpm --filter @lework/app-ui test -- route-active`
Expected: PASS。

- [ ] **Step 5: 加 token 与共享类**

`frontend/apps/control-plane/app/globals.css`：在 `@import` 后追加 `:root` 映射
`--primary`、`--primary-foreground`、`--ring`、`--accent`、`--accent-foreground`、
`--border`、`--input`、`--muted`、`--muted-foreground`、`--secondary`、
`--secondary-foreground` 到对应 `--lework-*`（值见设计 §5.1）。

`frontend/packages/styles/globals.css`：`:root` 加 `--lework-shadow-card`；
`@layer components` 加 `.lework-page`、`.lework-page-header`、`.lework-page-body`、
`.lework-card`、`.lework-card-interactive`、`.lework-stat`、`.lework-chip`（含
`online`/`warn`/`danger`/`neutral`）、`.lework-empty`、`.lework-section-title`、
`.lework-icon-tile`。只用现有 `--lework-*`，顶部 wash 用 `color-mix`。

`frontend/packages/design-tokens/src/index.ts`：`shadows.card` 与 CSS 同值。

- [ ] **Step 6: 加 `PageHeader` 并导出**

`PageHeader` 只做结构：返回按钮、32px 图标块、标题/说明/meta、右侧 actions。不引入配置对象。

- [ ] **Step 7: 验证并提交**

Run: `cd frontend && pnpm typecheck`
Expected: 通过。

```bash
git add frontend/packages/app-ui/components/layout/route-active.ts \
  frontend/packages/app-ui/components/layout/route-active.test.ts \
  frontend/packages/app-ui/components/layout/LeftRail.tsx \
  frontend/packages/control-ui/src/components/page-header.tsx \
  frontend/packages/control-ui/src/index.ts \
  frontend/packages/styles/globals.css \
  frontend/packages/design-tokens/src/index.ts \
  frontend/apps/control-plane/app/globals.css
git commit -m "feat(control-ui): 统一内容区视觉基座并修复导航高亮"
```

---

### Task 2: 首页工作台

**Files:**
- Create: `frontend/packages/control-ui/src/console-app/control-plane/home-stats.ts`
- Create: `frontend/packages/control-ui/src/console-app/control-plane/home-stats.test.ts`
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/new-task-view.tsx:277-499`

**Interfaces:**
- Consumes: `isRouteActive`、`PageHeader`、`.lework-*` 类。
- Produces: `export interface HomeStats { online: number; totalNodes: number; projects: number; pending: number; running: number }`
- Produces: `export function homeStats(nodes: NodeView[], projects: ProjectSummary[], overview: OverviewNode[]): HomeStats`

- [ ] **Step 1: 写失败测试 `home-stats.test.ts`**

断言：2 个节点其中 1 个在线 → `online=1,totalNodes=2`；3 个项目 → `projects=3`；
两个会话分别 `pending_permissions=1, pending_forms=1` 和 `0,1` → `pending=3`；
`state="running"` 两个、`waiting_permission` 一个 → `running=2`；空输入全 0。

- [ ] **Step 2: 运行测试确认失败**

Run: `pnpm --filter @lework/control-ui test -- home-stats`
Expected: FAIL，模块不存在。

- [ ] **Step 3: 实现 `homeStats`**

单次遍历 `overview` 累加 `pending_permissions + (pending_forms ?? 0)`，只把
`state === "running"` 计入运行中。

- [ ] **Step 4: 改首页布局**

保留 `h1` 文本“新任务”、`任务内容`/`发送任务`/`选择项目`/`选择电脑` 等标签。
结构改为：`PageHeader` → 指标带（4 个 `.lework-stat`，数据来自 `homeStats`，
加载中显示 `—`）→ 任务卡（原有选择器 + `Composer`）→ 最近会话卡（原列表，
套 `.lework-card`）。不新增请求，不放假数据。

- [ ] **Step 5: 跑相关测试**

Run: `pnpm --filter @lework/control-ui test -- new-task-view home-stats`
Expected: PASS（原有标签未变）。

- [ ] **Step 6: 提交**

```bash
git add frontend/packages/control-ui/src/console-app/control-plane/home-stats.ts \
  frontend/packages/control-ui/src/console-app/control-plane/home-stats.test.ts \
  frontend/packages/control-ui/src/console-app/control-plane/new-task-view.tsx
git commit -m "feat(control-ui): 首页改为任务优先的工作台"
```

---

### Task 3: 项目、项目详情、文件页

**Files:**
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/workspaces-view.tsx:92-244`
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/project-view.tsx`（return 部分）
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/project-files-view.tsx`（return 部分）
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/schedule-section.tsx`（标题/卡片对齐）

**Interfaces:**
- Consumes: `PageHeader`、`.lework-card`、`.lework-chip`、`.lework-empty`。

- [ ] **Step 1: 改 `WorkspacesView`**

外层 `.lework-page`；`PageHeader`（图标 `FolderGit2`、标题“工作区”、说明、meta
“N 个工作区 · x/y 节点在线”、刷新按钮）；列表 `.lework-page-body` 网格；项目卡
套 `.lework-card-interactive`，保留“打开”“文件”文案与 `aria-label`；空状态用
`.lework-empty`，保留“还没有工作区”“管理节点”。

- [ ] **Step 2: 改 `ProjectView`**

返回按钮进 `PageHeader.onBack`；标题项目名，说明 canonical 路径与节点 chip；
任务输入区套 `.lework-card`；会话列表套 `.lework-card`；保留“主节点”“会话标题”
“保存”“删除”“归档会话”等标签。不改数据与弹窗逻辑。

- [ ] **Step 3: 改 `ProjectFilesView` 与 `ScheduleSection`**

文件页：`PageHeader`（返回、项目名、节点选择、刷新），树与预览容器套
`.lework-card`；保留“选择节点”“返回工作区”“此目录为空”。
计划区：标题用 `.lework-section-title`，条目套 `.lework-card`；逻辑与文案不动。

- [ ] **Step 4: 跑测试**

Run: `pnpm --filter @lework/control-ui test -- views project-view project-files-view schedule-section`
Expected: PASS，必要时只更新结构选择器，不改断言语义。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/control-ui/src/console-app/control-plane/workspaces-view.tsx \
  frontend/packages/control-ui/src/console-app/control-plane/project-view.tsx \
  frontend/packages/control-ui/src/console-app/control-plane/project-files-view.tsx \
  frontend/packages/control-ui/src/console-app/control-plane/schedule-section.tsx
git commit -m "feat(control-ui): 项目页与文件页对齐内容区视觉"
```

---

### Task 4: 我的电脑、待处理、设置

**Files:**
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/nodes-view.tsx:232-556`
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/pending-view.tsx:87-130`
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/control-settings-view.tsx:103-170`
- Test: `frontend/packages/control-ui/src/console-app/control-plane/views.test.tsx`（新增待处理总数断言）

**Interfaces:**
- Consumes: `PageHeader`、`.lework-*` 类。

- [ ] **Step 1: 先写失败的待处理总数测试**

在 `PendingView` describe 里新增：`getOverview` 返回一个会话且
`pending_permissions=1`、`listNodeForms` 返回一个全局表单；渲染后断言
`2 条待处理`。

- [ ] **Step 2: 运行确认失败**

Run: `pnpm --filter @lework/control-ui test -- views -t "待处理总数"`
Expected: FAIL，当前只显示 1。

- [ ] **Step 3: 修总数并把页面套新骨架**

`total = 会话待处理之和 + globalItems.length`。`NodesView`/`PendingView`/
`ControlSettingsView` 外层 `.lework-page`，`PageHeader` + `.lework-page-body`；
卡片、状态 chip、空状态套共享类。保留全部按钮文案与 `aria-label`、禁用条件。

- [ ] **Step 4: 跑测试**

Run: `pnpm --filter @lework/control-ui test -- views control-settings-view`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/control-ui/src/console-app/control-plane/nodes-view.tsx \
  frontend/packages/control-ui/src/console-app/control-plane/pending-view.tsx \
  frontend/packages/control-ui/src/console-app/control-plane/control-settings-view.tsx \
  frontend/packages/control-ui/src/console-app/control-plane/views.test.tsx
git commit -m "feat(control-ui): 节点、待处理、设置对齐内容区视觉"
```

---

### Task 5: 会话页与中文文案

**Files:**
- Modify: `frontend/packages/control-ui/src/components/session-panel.tsx`
- Modify: `frontend/packages/control-ui/src/components/conversation.tsx`
- Modify: `frontend/packages/control-ui/src/components/composer.tsx`
- Modify: `frontend/packages/control-ui/src/components/session-sidebar.tsx`
- Modify: `frontend/packages/control-ui/src/components/permission-card.tsx`
- Modify: `frontend/packages/control-ui/src/components/form-card.tsx`
- Modify: `frontend/packages/control-ui/src/components/diff-view.tsx`
- Modify: `frontend/packages/control-ui/src/components/file-browser.tsx`
- Modify: `frontend/packages/control-ui/src/components/terminal-panel.tsx`
- Modify: `frontend/packages/control-ui/src/console.tsx`（错误文案）
- Test: `composer.test.tsx`、`conversation.test.tsx`、`session-panel.test.tsx`

**Interfaces:**
- Consumes: `--lework-*` token、`.lework-chip`。
- Produces: 无新 API；仅文案与样式。

- [ ] **Step 1: 更新测试选择器为中文**

`Send prompt → 发送`、`Interrupt → 中断`、`Node offline — cannot send → 节点离线，无法发送`、
`Terminal → 终端`、`Conversation/Diff/Files → 对话/Diff/文件`。先改断言，跑测试确认失败。

- [ ] **Step 2: 运行确认失败**

Run: `pnpm --filter @lework/control-ui test -- composer conversation session-panel`
Expected: FAIL（找不到中文标签）。

- [ ] **Step 3: 改组件**

英文清理范围见设计 §5.4，至少覆盖：会话标签、空状态、节点离线提示、实时连接
提示、目录/节点缺失、发送/附件/快捷键、审批与表单失败、Diff/文件/终端错误。
用户消息改浅靛蓝底 + 深色字；AI 消息用浅色卡；页签选中态用
`primary-softer` + `primary`；侧栏与输入框沿用 token。不改任何请求、校验、禁用逻辑。

- [ ] **Step 4: 跑测试**

Run: `pnpm --filter @lework/control-ui test -- composer conversation session-panel console`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/control-ui/src/components \
  frontend/packages/control-ui/src/console.tsx
git commit -m "feat(control-ui): 会话页视觉对齐并统一中文文案"
```

---

### Task 6: 全量验证

**Files:** 无新增。

- [ ] **Step 1: 类型检查与单测**

Run: `cd frontend && pnpm typecheck`
Expected: PASS。
Run: `pnpm --filter @lework/app-ui test && pnpm --filter @lework/control-ui test`
Expected: PASS。

- [ ] **Step 2: 构建**

Run: `pnpm --filter @lework/control-plane build`
Expected: 静态导出成功。
Run: `pnpm --filter @lework/web build`
Expected: 旧宿主未被共享组件改崩（若环境变量缺失导致失败，记录原因并跳过）。

- [ ] **Step 3: 人工走查**

另起端口（例如 `pnpm --filter @lework/control-plane dev -- -p 3001`），检查：
5 个入口、项目详情、文件页、会话页、登录/认领/新建项目弹窗；确认菜单栏当前页
高亮、窄屏不横向溢出、超长路径截断。不停止用户已启动的服务。

- [ ] **Step 4: 最终提交（如有走查修复）**

```bash
git add <involved files>
git commit -m "fix(control-ui): 修正视觉走查问题"
```
