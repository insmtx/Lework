# PC 控制面内容区视觉重构设计

- 日期：2026-11-30
- 状态：待确认
- 范围：`frontend/packages/styles`、`frontend/packages/design-tokens`、
  `frontend/packages/app-ui`、`frontend/packages/control-ui`、
  `frontend/apps/control-plane`

## 1. 意图与背景

菜单栏（`LeftRail` + `.lework-*`）已经按 `apps/web` 的视觉语言收敛：浅靛蓝侧栏、
8/12/16 圆角、细描边、轻阴影。内容区却没有跟上——5 个页面各写一套白底 header
和卡片，`NewTaskView` 是 `max-w-2xl` 的窄条，会话面板退回 shadcn 默认样式，还夹着
英文文案。结果就是同一屏里像两块产品拼在一起。

这次只重构内容区的展示与交互表达，让内容区和菜单栏使用同一套视觉语言；首页
再增加一层工作台式的信息密度。业务逻辑、数据流、移动端行为都不动。

同时修一个真 bug：`LeftRail` 用 `aria-current="page"` 标记当前页，CSS 却只匹配
`.lework-nav-item[data-active="true"]`，所以菜单栏永远不会高亮。

## 2. 目标与非目标

目标：

1. 内容区与菜单栏共用 `--lework-*` token 与圆角/阴影/状态色，视觉上是一套东西。
2. 5 个入口（新任务、项目、我的电脑、待处理、设置）、项目详情、文件页、会话页
   都有统一的页面骨架：标题带、内容宽度、卡片、空状态、状态 chip。
3. 首页做成轻量工作台：先看到节点/项目/待处理/运行中的概况，再发任务。
4. 会话页的英文文案统一为中文。
5. 菜单栏当前页高亮恢复。

非目标：

- 不做暗色主题（Web 外壳当前只有浅色）。
- 不改移动端（`frontend/apps/mobile` 不在范围）。
- 不新增后端接口、不新增本地状态机、不复制 OpenCode 会话状态。
- 不重写 `ControlConsole` 的数据获取、SSE、审批、Diff、终端逻辑。
- 不做组织/RBAC/计费。
- 不为旧宿主（`apps/web`、`apps/desktop`）加页面变体开关。它们本来就渲染同一批
  `control-ui` 组件，会直接继承新布局与中文文案；只接受继承，token 重映射仍限定在
  `apps/control-plane`，旧宿主的按钮颜色不受影响。

反目标：只换配色但页面结构仍各写各的；为了“设计感”塞入没有数据支撑的假指标。

## 3. 约束

- 复用 `packages/styles/globals.css` 的 `--lework-*` 与 `packages/design-tokens`；
  不引入新依赖，不新建第二套 UI 框架。
- 内容区组件仍在 `packages/control-ui`，Web 与桌面共用。
- 现有测试的文本契约保留，例如“还没有工作区”“管理节点”“打开”“处理”；
  会话英文改中文时同步更新对应测试。
- `ControlConsole` 的 `isMobile` 单栏行为不变。
- `docs/superpowers/` 被 gitignore，本设计放在仓库既有的 `docs/design/`。

## 4. 方案与选择

- **A. 统一设计系统**：以菜单栏为锚点，抽一套内容区骨架与卡片/状态样式，
  5 个页面 + 会话页统一。风险最低，和移动端不分叉。
- **B. 首页仪表盘化**：首页增加概况指标与更完整的任务卡。
- **C. 技术编辑器风**：深色、等宽、高密度。与浅蓝菜单栏直接冲突，等于推翻菜单栏。

已选：**A 打底，B 只用在首页**。A 解决“不搭”，B 解决“没有设计感/内容太空”，
两者叠加不需要动数据层；C 不选。

## 5. 设计

### 5.1 语义 token 对齐

在 `frontend/apps/control-plane/app/globals.css` 的 `:root` 把 shadcn 语义变量映射到
lework 色板，让页面里的 `Button`、`Input`、`Badge`、`ring` 自动变成靛蓝体系：

- `--primary: var(--lework-primary)`，`--primary-foreground: #ffffff`
- `--ring: var(--lework-focus-ring)`
- `--accent: var(--lework-primary-softer)`，`--accent-foreground: var(--lework-text-strong)`
- `--border` / `--input: var(--lework-control-border)`
- `--muted: #eef1f7`，`--muted-foreground: var(--lework-text-muted)`
- `--secondary: var(--lework-surface-soft)`，`--secondary-foreground: var(--lework-text)`

只在 control-plane 应用生效；`apps/web`、`apps/desktop` 是旧产品、本次不碰。

新增一个 `--lework-shadow-card`（`0 1px 2px` + 大范围柔和投影）并同步到
`design-tokens.shadows.card`，卡片用细描边 + 轻阴影，不再靠 `rounded-2xl` 撑场面。

### 5.2 共享内容骨架

在 `packages/styles/globals.css` 的 `@layer components` 增加少量类，页面直接套用：

- `.lework-page`：滚动容器；顶部由 `--lework-sidebar-bg` 淡淡过渡到 `--lework-app-bg`，
  与侧栏自然衔接。
- `.lework-page-header`：白底、底部细描边、含 32px 图标块、标题、说明、右侧操作。
- `.lework-page-body`：`max-width: 1200px` 居中，24px 间距。
- `.lework-card` / `.lework-card-interactive`：`surface` 底、细描边、`shadow-card`；
  可点击卡片 hover 时描边转 `primary-soft` 并微微抬起。
- `.lework-stat`：首页指标块（label / value / hint）。
- `.lework-chip` + `online` / `warn` / `danger` / `neutral` 变体：统一在线状态、
  待处理数、运行状态。
- `.lework-empty`：虚线边框 + 图标的空状态。
- `.lework-section-title`：正文区小节标题。

标题带重复 5 次，抽一个很小的 `PageHeader` 组件（图标、标题、说明、meta、
右侧操作、可选返回）放在 `control-ui`，不引入配置化抽象。

### 5.3 菜单栏

`LeftRail` 的导航按钮补 `data-active={isRouteActive(...)}`，保留 `aria-current`；
CSS 不动。这样当前页立即有 `primary-softer` 底与 `primary` 字色。

根路径 `/` 也属于“新任务”（静态导出没有服务端 redirect，根路径直接渲染
`NewTaskView`），所以 `isRouteActive` 对 `chat` 额外认 `/`。`/workspaces/console`
属于项目子路由，高亮“项目”，不单独为会话页造一级入口。

### 5.4 页面

- **首页 `/chat`（B）**：顶部标题与一句说明；指标带：在线电脑 `x/y`、项目数、
  待处理数、运行中会话数；任务卡：电脑/项目选择 + `Composer`；最近会话卡。
  数据全部来自已有的 `listNodes` / `listProjects` / `getOverview`，不加请求；
  断线时指标显示 `—`，不显示假 0。口径固定为：
  - 在线电脑：`connected` 节点数 / 全部节点数。
  - 项目数：`listProjects()` 返回的全部项目，不按当前选中节点过滤。
  - 待处理：总览里各会话 `pending_permissions + pending_forms` 之和，标签写
    “待处理”，副文案“来自进行中的会话”；位置级全局表单不计入首页指标。
  - 运行中：`state === "running"` 的会话数；`waiting_permission` 单独算待处理，
    不重复计数。
  同时把 `/pending` 页的总数修成它真正列出的内容（会话审批 + 全局表单），
  让“页面上有多少条”与“顶部写多少条”一致。
- **项目 `/workspaces`**：统一标题带；项目卡网格，展示名称、canonical 路径、
  节点 chip、主节点选择、文件/打开操作；hover 有反馈。
- **项目详情**：标题带（返回、项目名、路径、节点）；`Composer` 卡；会话列表卡；
  定时计划区对齐同一套标题/卡片。
- **文件页**：标题带与树形容器对齐，不改文件逻辑。
- **我的电脑 `/nodes`**：标题带；认领卡（配对码/生成命令）+ 节点卡；在线状态用
  chip，OpenCode 启停与移除操作分组，危险操作弱化。
- **待处理 `/pending`**：标题带 + 总数 chip；会话审批卡与全局表单卡；空状态。
- **设置 `/settings`**：标题带 + 账号/服务地址/连接状态分区卡；桌面更新区对齐。
- **会话 `/workspaces/console`**：不套 `.lework-page` / `PageHeader`——它是全高双栏，
  标题带就是现有 `SessionPanel` header。只统一 token、页签、消息气泡、输入框与空状态；
  用户消息用浅靛蓝底 + 深色字，AI 消息用浅色卡。英文清理范围是会话页及其子面板
  （Diff、文件、终端、审批、表单）里所有用户可见文案，含 `aria-label` / `title`，
  不改节点/服务端返回的文案。至少包括：
  `Interrupt → 中断`、`No session selected → 未选择会话`、`Select or create a session → 选择或新建会话`、
  `You/Assistant/Run → 你/助手/运行`、`Run failed/finished → 运行失败/运行完成`、
  `Unable to send prompt → 发送失败`、`Attach files → 添加附件`、
  `Enter to send · Shift+Enter for newline → Enter 发送 · Shift+Enter 换行`、
  `Node offline… → 节点离线…`、`Live updates… → 实时连接…`、
  `directory unavailable / unknown node → 目录不可用 / 未知节点`、
  `Loading control plane… → 正在加载控制台…`。

### 5.5 交互细节

- 所有可点击元素保留 `focus-visible` 环；hover/选中过渡 160ms。
- 选中态用 `primary-softer` 底 + `primary` 字色；状态点/跑马灯继续用
  `sessionStateClass`。
- 加载仍用 `Loader2`，不新增骨架屏。
- 不删除现有校验、错误提示、禁用条件。

## 6. 验证

1. `cd frontend && pnpm typecheck`（workspace 全量，含 web/desktop）。
2. `pnpm --filter @lework/control-ui test`（更新受影响的文案断言与选择器，例如
   `Send prompt` / `Interrupt` / `Attach files`）。
3. `pnpm --filter @lework/control-plane build`（静态导出仍成立），必要时也跑
   `pnpm --filter @lework/web build` 确认旧宿主没被共享组件改崩。
4. 另起端口起本地实例，手动走查 5 个入口 + 项目详情 + 文件 + 会话，不重启用户
   已启动的服务。
5. 新增导航高亮断言：`/` 与 `/chat` 命中“新任务”，`/nodes` 命中“我的电脑”。

## 7. 风险

| 风险 | 缓解 |
|---|---|
| shadcn token 重映射影响对话框、下拉、输入 | 只作用于 control-plane；走查所有 Dialog/下拉 |
| 会话文案改中文破坏测试或外部脚本 | 只改控制台内部英文；同步测试，不改节点/服务端文案 |
| 首页总览断线时指标缺失 | 显示 `—`，保留最近快照，不伪造数据 |
| 共享 CSS 影响旧 web/桌面 | 新类全部 `lework-` 前缀；token 重映射限定在 control-plane |
