# PC 任务/项目优先页面设计

- 日期：2026-11-30
- 范围：`frontend/packages/control-ui`、`frontend/apps/web`、`frontend/apps/desktop`、`frontend/apps/control-plane`
- 决策者：产品（已确认方向）
- 状态：已确认

## 1. 意图与背景

PC 的「新任务」`/chat` 和「进入项目」`/workspaces?...` 目前都直接渲染 `ControlConsole`，
而 `ControlConsole` 的左侧第一块是 `NodeSidebar` 的节点列表。结果是：

- 新任务页看起来像机器列表，用户要先理解节点，才能开始说任务。
- 项目页看起来仍像机器列表，而不是这个项目最近发生了什么。
- 会话页也继承同一个节点侧栏，项目上下文在进入会话后消失。

移动端已经有正确形态：首页只做「直接说任务」，项目页按项目聚合跨节点会话。
这次把 PC 对齐到同一信息架构，并让节点列表只出现在「我的电脑」。

## 2. 目标

1. `/chat`（以及根路径）变成任务优先：输入框 + 电脑/项目选择 + 最近会话。
2. 进入项目后看到项目概览：路径、主节点、项目会话列表 + 继续输入。
3. 会话页左侧改为「项目 → 最近会话」，不再出现节点列表。
4. 节点列表、节点颜色/改名、OpenCode 启停只留在 `/nodes`；全局表单留在 `/pending`。
5. 三个 PC 宿主（web、desktop、control-plane）复用同一套组件与路由常量。

## 3. 非目标 / 反目标

- 不改移动端 `apps/mobile`。
- 不改控制面后端接口；全部数据来自现有 `client.listNodes/listProjects/listSessions/...`。
- 不把会话状态复制到前端；执行状态与待审批数仍以 `getOverview()` 投影为准。
- 不保留第二套「按目录过滤会话」的 PC 交互；完整会话列表由项目页承担。
- 反目标：改完后新任务页仍以节点为第一选择维度，或项目页仍显示节点侧栏。

## 4. 约束

- `consoleRoutes` 是路由唯一事实来源；三个宿主只做导航接线。
- `ControlConsole` 仍是唯一的会话/消息/审批/Diff/文件/终端实现。
- 静态导出的 control-plane 继续用查询参数承载项目 key；web/desktop 继续用路径参数。
- 跨节点会话按 `nodeID + session.id` 标识，不能只用 session id。
- 纯逻辑（项目归属、排序、目标解析）放进 `control-ui` 并配单测，避免在三个宿主里各写一份。

## 5. 方案与选择

### A. 两个新视图 + 会话侧栏重做（已选）

- 新增 `NewTaskView`、`ProjectView`。
- `ControlConsole` 去掉 `NodeSidebar`，换成 `SessionSidebar`（项目分组 + 最近会话）。
- 节点相关操作沿用已有的 `NodesView` / `PendingView`，不另做入口。

三个页面的职责清晰，节点不再出现在任务/项目/会话路径上；代价是新增两个视图和一套纯逻辑。

### B. 在 `ControlConsole` 上增加「新任务模式 / 项目模式」

复用同一个组件，靠 mode 切换侧栏与主区。

不选：条件分支会同时改会话状态、创建流程和移动端单栏逻辑，`ControlConsole` 会变成四种行为的混合体，
后续每次改会话都要考虑三种页面模式。

### C. 只隐藏节点栏，保留现有布局

改动最小，但新任务仍只能选目录、项目页仍不是项目概览，用户的问题（页面像节点列表）没有真正解决。
因此不选。

## 6. 路由与页面

| 路由 | 组件 | 说明 |
|---|---|---|
| `/`、`/chat` | `NewTaskView` | 新任务；发送后跳到会话页 |
| `/workspaces` | `WorkspacesView` | 项目列表，保持不变 |
| `/workspaces?project=<key>` / `/workspaces/<key>` | `ProjectView` | 替换 `WorkspaceConsole` |
| `/workspaces/console?node=&session=` | `ControlConsole` | 会话页，左侧换成项目/会话侧栏 |
| `/workspaces?project=&files=1` / `/workspaces/<key>/files` | `ProjectFilesView` | 保持不变 |
| `/nodes`、`/pending`、`/settings` | 现有视图 | 保持不变 |

深链约定不变：待处理、通知、文件预览仍用 `consoleSessionPath(node, session)` 进入会话页。

## 7. 组件设计

### 7.1 `NewTaskView`

文件：`frontend/packages/control-ui/src/console-app/control-plane/new-task-view.tsx`

- 数据：`listNodes()`、`listProjects()`、`getOverview()`、跨在线节点会话（见 7.5）。
- 布局：居中单列，最大宽度约 `max-w-2xl`。
  - 标题「新任务」。
  - 输入框上方一行 chip：`[电脑: <名字>] [项目: <我的目录/项目名>] [引擎]`。
  - 输入框 + 附件 + 发送（复用 7.4 的 `Composer`）。
  - 下方「最近会话」：按活动时间倒序最多 8 条，显示项目名、节点、时间、状态与待审批徽标。
- 电脑选择：只列已关联节点；离线或缺 `session.create` 能力的置灰。
- 项目选择：只列当前电脑上的项目，首项为「我的目录 · `<workspace_roots[0]>`」，
  末项为「＋ 新建项目」（`client.createProject`）。
- 引擎选择：节点上有多个引擎时显示 chip，默认 `opencode`，沿用 `availableEngines`。
- 默认值：第一台在线节点；项目为「我的目录」。选择无效时回退，不把任务发往离线机器。
- 「我的目录」解析：取该节点 `workspace_roots[0]`；若该目录落在某个项目 canonical 之下，
  默认目标升级为**最深的那个项目**（与移动端 `resolveInbox` 同一规则），避免默认任务
  落到项目外、在项目列表里消失。没有匹配项目时才直接用该目录。
- 没有匹配项目的会话不能消失：`SessionSidebar` 与会话列表增加「未分组」组，
  按节点显示这些会话；`NewTaskView` 的最近会话对它们显示「未分组」。
- 发送顺序（避免留下空会话）：
  1. 先上传全部附件（`uploadFile`）；
  2. `createSession(node, directory, engine)`；
  3. `sendPrompt(text + attachmentNote(paths), idempotencyKey)`；
  4. `onOpenSession(node, session.id)` 跳到会话页。
  任一步失败都保留输入与附件并显示错误；重试复用同一个 idempotency key，
  成功后清空。项目刚创建、OpenCode 还没登记时，用返回的 `canonical` 作为临时目标发送。

### 7.2 `ProjectView`

文件：`frontend/packages/control-ui/src/console-app/control-plane/project-view.tsx`

替换 `workspace-console.tsx`。

- 数据：`listProjects()` + `listNodes()` + `getOverview()` + 该项目在线节点的会话。
- 头部：返回、项目名（alias 优先，否则 canonical 末段）、canonical、vcs、主节点选择、文件按钮、刷新。
- 主节点：`resolveProjectNode()` 决定默认节点（主节点在线 → 任意在线 → 主节点离线态）；
  选择后调用 `setProjectPrimaryNode`。
- 引擎：与 `NewTaskView` 相同的 chip；节点支持多引擎时可见，默认 `opencode`。
- 会话列表：过滤 `sessionMatchesProject`，按 `updatedAt` 倒序；显示标题、节点色/名、引擎、时间、状态、待审批数。
  - 点击进入会话页。
  - hover/菜单保留重命名与删除（现有能力不能丢）。
- 输入框：目标节点 = `resolveProjectNode()` 的节点，目录 = 该节点的 canonical；
  无在线节点时禁用并说明原因。发送流程（先传附件、再建会话、再发 prompt）与 `NewTaskView` 相同。
- 空状态：项目存在但没有会话时，仍显示输入框与「还没有会话」。

### 7.3 `SessionSidebar`

文件：`frontend/packages/control-ui/src/components/session-sidebar.tsx`

替换 `node-sidebar.tsx`，用于 `ControlConsole`。

- 顶部：「会话」+ `＋ 新任务`（宿主未接 `onNewTask` 时隐藏）。
- 主体：项目分组，每个项目最多 3 条最近会话；等待审批的会话优先占名额。
  - 项目名可点，跳到项目页（宿主未接 `onOpenProject` 时不可点）。
  - 会话行显示标题、节点色点/名、引擎、相对时间、状态底色和待审批徽标。
  - 点击会话行回调 `onSelectSession(nodeID, sessionID)`。
  - 项目会话总数超过展示条数时显示「查看全部」。
  - 无法归入任何项目的会话进入末尾的「未分组」组，不能让默认目录产生的会话消失。
  - 侧栏只负责导航：重命名/删除留在项目页；未分组会话本次只提供打开，不提供改名/删除。
- 空状态：「还没有会话，点「新任务」开始」。
- 只显示在线节点上存在会话的项目；离线节点的会话不出现（控制面没有缓存快照）。

### 7.4 `Composer`

文件：`frontend/packages/control-ui/src/components/composer.tsx`

从 `conversation.tsx` 抽出当前输入区，供会话页、新任务页、项目页共用：

- 文本、附件选择/移除、Enter 发送、Shift+Enter 换行、发送中/禁用状态、错误提示。
- props：`onSend(text, files)`、`disabled`、`disabledReason`、`placeholder`、`resetKey`（切换会话清附件），
  以及可选的 `onInterrupt` / `interrupting` / `streamConnected` / `nodeConnected` 提示位。
- `Conversation` 改为组合它，保留 Interrupt 按钮和「Live updates paused」提示，现有 test id、label 与行为不变；
  审批/表单卡片仍由 `Conversation` 排在其上方，`NewTaskView` / `ProjectView` 不传 Interrupt。

### 7.5 跨节点会话 hook

文件：`frontend/packages/control-ui/src/sessions/use-workspace-sessions.ts`

- 输入：`client`、在线节点 id 列表、刷新 token。
- 对每个在线节点并发 `listSessions(nodeID)`，单节点失败只跳过该节点；全部失败才报错。
- 输出 `SessionRef[]`、`loading`、`error`、`refresh()`。
- 调用方负责定时刷新与事件触发，避免三个页面各自实现一套轮询。

### 7.6 `NodesView` 补节点改名

`NodeSidebar` 删除后，`client.renameNode` 会失去唯一入口。现有 `NodesView` 已有颜色、
健康状态与 OpenCode 启停，本次补：

- 节点卡片上的「重命名」动作，复用现有 `renameNode` 接口；空名恢复为 agent 上报的主机名。
- 调用成功后更新本地节点列表，失败显示错误，不改后端。

这是删除 `NodeSidebar` 的必要补偿，避免静默丢掉「每账号节点别名」能力。

## 8. 纯逻辑与数据

文件：

- `src/projects/model.ts`
- `src/sidebar/model.ts`

从移动端同构移植，PC 只保留需要的部分：

- `projectDisplayName`、`projectDirectoryOnNode`、`projectsOnNode`、`nodeCanCreateSession`。
- `isPathPrefix`、`sessionMatchesProject`、`selectProjectSessions`、`sortSessionsByActivity`。
- `resolveDefaultProject`（目录 → 所在最深项目，等价于移动端 `resolveInbox` 的无偏好版本）。
- `buildSidebarGroups`（每项目最多 3 条、待审批优先、项目按组内最新活动排序；无项目会话归入「未分组」）。
- `formatRelativeTime`、`sessionKey(nodeID, sessionID)`、`projectNameError`。

不移植移动端的「我的目录偏好 / `getPreferences`」：PC 的新任务页显式展示电脑与项目，
默认目录取选中节点的第一个 workspace root；如果该目录在项目内，按 `resolveDefaultProject`
落到项目，行为与移动端一致，但不新增偏好设置。

会话状态与待审批数：

- `ControlConsole` 继续用 `getOverview()`；新增 `overviewPendingByNode`（或等价 helper）把
  `pending_permissions + pending_forms` 摊平成 `sessionKey -> count`。
- 移除 `pendingBySession` / `pendingFormsBySession` 这两张跨会话客户端表的维护；
  选中会话的审批/表单卡片仍由快照 + 事件维护。
- 侧栏的状态底色与徽标只读 overview，不自己维护状态机。

## 9. `ControlConsole` 变化

保留：节点列表加载、选中节点/会话、消息、审批、表单、事件流、移动端单栏、Diff/文件/终端。

移除：

- `NodeSidebar` 及其节点改名、颜色、OpenCode 启停、健康状态、全局表单、目录过滤、新建会话/项目。
- 对应的 `nodeHealth`、`lifecycleBusy`、`renameNode`、`setNodeColor`、`create`、`createProject`、
  `rename`、`remove` 等只服务侧栏的状态与函数。
- 跨会话待审批表（改读 overview）。

新增：

- `listProjects()` + `useWorkspaceSessions` + `buildSidebarGroups`，驱动 `SessionSidebar`。
- props：`onNewTask?: () => void`、`onOpenProject?: (key: string) => void`。
- 会话行选择：同时设置 `nodeID` 与 `sessionID`，再走现有消息/审批加载。
- 侧栏刷新：`session.created` / `session.updated` 事件（任意节点）与重连后触发；
  另加 20 秒兜底轮询。

## 10. 宿主接线

- `apps/web`
  - `/chat` → `NewTaskView`，`onOpenSession` 用 `router.push(consoleSessionPath(...))`。
  - `/workspaces/[key]` → `ProjectView`，`onOpenSession` 同上，`onBack` 回项目列表。
  - `/workspaces/console` → `ControlConsole`，补 `onNewTask` / `onOpenProject`。
- `apps/desktop`
  - 路由同上，使用 `navigate`。
- `apps/control-plane`
  - 根路径与 `/chat` → `NewTaskView`。
  - `/workspaces?project=` 分支由 `WorkspaceConsole` 换成 `ProjectView`。
  - `/workspaces/console` → `ControlConsole`，补 `onNewTask` / `onOpenProject`。
- 删除 `WorkspaceConsole`、`NodeSidebar` 的导出与文件，避免留下第二套入口。

## 11. 验证

- `pnpm --filter @lework/control-ui test`
- `pnpm typecheck`
- `pnpm --filter @lework/control-plane build`
- `pnpm --filter @lework/web build`
- 手动回归：
  1. `/chat` 选电脑/项目，输入任务 → 进入会话，消息可继续。
  2. `/chat` 新建项目后立刻发送。
  3. `/workspaces` 打开项目 → 看到项目会话列表与输入框，不出现节点列表。
  4. 会话页左侧只显示项目/会话；点项目名回项目页；点「新任务」回 `/chat`。
  5. 离线节点：项目页输入禁用并说明原因；新任务节点置灰。
  6. 节点管理、OpenCode 启停、全局表单仍在 `/nodes` 与 `/pending`；节点可改名。
  7. 「我的目录」落在项目内时新任务归到该项目；不在任何项目内的会话出现在「未分组」。

## 12. 风险

| 风险 | 缓解 |
|---|---|
| 跨节点拉会话变慢或单节点失败 | 并发 + 单节点失败跳过；全部失败才显示错误；20 秒兜底轮询 |
| 去掉节点侧栏后找不到节点操作 | 节点管理/启停已在 `/nodes`，全局表单已在 `/pending`；节点改名补到 `NodesView` |
| 新任务的默认目录落到项目外，会话在侧栏不可见 | 默认目录按 `resolveDefaultProject` 落到最深项目；无项目会话进「未分组」组 |
| 建会话成功但发送失败留下空会话 | 先上传附件、再建会话、最后发 prompt；失败保留草稿并用同一 key 重试；不自动删会话（发送结果未知时删除会丢数据） |
| `global` 项目归属误判 | 复用移动端已验证的 `sessionMatchesProject` / `isPathPrefix` 规则并配单测 |
| 三宿主路由接线遗漏 | 路由常量统一；三个宿主都在验证清单里 |
| 与移动端纯逻辑重复 | 本次只复制最小所需函数并加单测；后续可再抽共享包，不在本次扩大范围 |
| 静态导出不能预渲染动态项目路径 | control-plane 继续用查询参数；`ProjectView` 不依赖 Next 动态段 |
