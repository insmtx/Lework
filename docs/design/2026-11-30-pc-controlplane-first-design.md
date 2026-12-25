# PC 收敛到控制面（删除旧企业版页面）设计

- 日期：2026-11-30
- 范围：`frontend/apps/desktop`、`frontend/apps/web`、`frontend/packages/app-ui`、
  `frontend/packages/control-ui`、`frontend/packages/store`、`frontend/packages/api`
- 决策者：产品（已确认方向）
- 状态：已实现（旧企业版页面已移除）

## 1. 意图与背景

`2026-11-16-unified-ui-and-pc-console-design.md` 已把“控制面是唯一后端、移动端是功能
基准”定为方向，但 PC（`apps/desktop` + `apps/web`）仍混着两套产品面：

- 旧企业版：工作台、旧项目/任务、组织管理、插件、工资、知识库，走 `/v1` + JWT。
- 控制面：工作区、节点、审批、会话/Diff/终端，走 `/api` + HttpOnly Cookie。

结果是同一个 PC 里有两套登录、两套“项目”、两套导航，用户从 `/chat` 进入仍是旧
`NewTaskPage`。这次要结束这种并存：**PC 只保留控制面这一条产品线**。

自动化是唯一例外：旧自动化依赖 `/v1` 的组织、默认 AI 助手、旧项目/任务和旧执行
后端，迁到控制面成本高。用户已明确可以“后面再重新加”，且自动化最终应放在
项目/工作区里，而不是独立企业模块。因此本次先移除自动化 UI，后端 `/v1` 自动化
服务原样保留，不删不迁。

## 2. 目标

1. PC 所有页面只用控制面鉴权（`ControlAuthGate` + Cookie），不再出现旧 JWT 登录。
2. PC 一级导航收敛为：**新任务 / 项目 / 我的电脑 / 待处理 / 设置**，与移动端一致。
3. “项目”统一为 OpenCode workspace；“新任务”直接复用 `ControlConsole`。
4. “我的电脑”对齐移动端：agent 显示 5 位配对码/二维码，PC 输入码认领；保留
   节点颜色、移除、OpenCode 启停。
5. 桌面端保留自身优势：Diff、终端、文件浏览、托盘、自动更新；这些能力挂在
   工作区/会话里，不另起页面。
6. 删除旧企业版前端页面、路由、导航、store 切片与 API，旧 URL 用重定向兜底。

## 3. 非目标 / 反目标

- 不删除后端 `/v1`，不改自动化服务、组织、旧项目/任务的数据结构。
- 不迁移自动化；本次只移除入口。
- 不把 OpenCode 会话状态复制到控制面或 PC store；会话/消息/Diff/权限仍以
  OpenCode 为准。
- 不新增企业级能力（组织/RBAC/计费）。
- 反目标：改完后仍存在第二套登录、第二个“项目”模型、第二套会话状态机，都算失败。
- 反目标：为了保留旧页面而放宽 Cookie/CORS，或让 PC 直连节点。

## 4. 约束

- 控制面鉴权是 HttpOnly Cookie，PC 通过同源 `/api` 访问；桌面由主进程反代。
- 移动端是功能基准，PC 不发明新概念；模式差异只体现在布局与桌面能力。
- `consoleRoutes` 是前端路由唯一事实来源；Web 与桌面都从这里取路径。
- 旧 JWT 登录、`AuthProvider`、`AuthDialog`、`PermissionDeniedListener`、
  `FrontendEventTracker` 只服务旧页面，删页面时一并移除。
- 自动化后端保留意味着 `automationApi`/`automationSlice` 可以先删前端，不影响服务。

## 5. 目标信息架构

```text
新任务        /chat
  └ 节点选择、项目选择/新建、输入框、最近会话
项目          /workspaces
  └ 工作区详情 /workspaces/:key
      ├ 会话（含 Diff / 终端 / 审批）
      └ 文件
我的电脑      /nodes
  └ 节点列表、输入配对码、颜色、移除、OpenCode 启停
待处理        /pending
  └ 跨会话审批聚合
设置          /settings
  └ 控制面连接、账号、桌面更新
```

旧入口一律重定向：

| 旧路径 | 新去向 |
|---|---|
| `/workbench`、`/workbench/payroll` | `/chat` |
| `/projects`、`/projects/*` | `/workspaces` |
| `/tasks`、`/skills`、`/knowledge`、`/org/*`、`/automation/*` | `/chat` |
| 其他未知路径 | `/chat` |

## 6. 方案与选择

### A. 一次性切换（已选）

删掉旧路由与导航，所有入口指向控制面页面，鉴权一次收敛到 `ControlAuthGate`。
diff 大，但一次到位，之后没有“半套 JWT 半套 Cookie”的中间态。

### B. 分阶段逐页替换

每页 parity 完成后再删。中间期两套登录、两套项目模型并存，周期长、容易回退，
且每加一个控制面页就要临时处理旧导航高亮。

### C. 保留旧系统孤岛

旧页面继续走 JWT，新页面走 Cookie。改动最小，但永远两套登录/项目模型，与本次
目标直接冲突。

选择 A。代价是旧桌面版里依赖项目/任务/组织/工资/插件的用户会失去这些 UI；数据
仍在后端，只是前端不可达（见第 11 节风险）。

## 7. 设计

### 7.1 鉴权：只有一个入口

- `ConsoleShell` 去掉 `PrivateDeploymentGate`，把 `ControlApiProvider` +
  `ControlAuthGate` 提升到整个 PC 外壳，而不是只包 OpenCode 页面。控制面的
  “未配置地址/连不上/未登录”三种状态都由 gate 承担。
- `Shell` 删除 `AuthProvider`、`PermissionDeniedListener`、`FrontendEventTracker`
  以及按 `currentView` 渲染旧页面的分支，只保留：品牌/导航/内容区 + `FilePreviewHost`
  （若文件预览仍被控制面使用，则保留；否则一起删）。
- `LeftRail` 改为控制面导航：
  - 一级项：新任务、项目、我的电脑、待处理。
  - 底部账号：`client.me()` 取身份，`client.logout()` 退出；不再弹旧 `AuthDialog`。
  - 删除：最近项目列表、组织管理入口、切换组织、意见反馈、旧账户管理、对
    `useAuth`/`usePermissionStore` 的依赖。
- `apps/desktop` 与 `apps/web` 不再各自包 `ControlAuthGate`；由 `ConsoleShell` 统一包，
  避免同一会话被 gate 多次检查。
- **本机身份（已核对）**：`lework serve` 启动时 `bootstrap.EnsureAdmin` 必定创建
  `admin` 账号，且 `LocalAdmin` 默认开启；回环请求在存在管理员时解析成这个真实
  账号（`KindUser`），不是 `KindLocal`。因此本机 PC 的配对/出码可以正常认领，
  不需要额外登录面。仅当管理员被手动删除或库不可用时才退回 `KindLocal`，此时
  认领返回 403 `user_required`；页面提示“需要控制面账号”，引导到登录表单，不改
  后端。
- **会话过期（401）**：删除 `AuthProvider`/`PermissionDeniedListener` 后，mid-session
  401 不能只留给用户刷新。Web/桌面构造控制面 client 时接 `onUnauthorized`，收到
  401 就重置 gate 状态（回到登录/不可达界面），与启动时行为一致。

### 7.2 新任务：直接复用 `ControlConsole`

- `/chat` 渲染 `<ControlConsole />`（无 `initialSessionID`）。
- `ControlConsole` 已包含节点侧栏、会话列表、输入框、建会话、发 prompt，不需要
  新写一个“新任务页”。
- 与移动端首页的差距只有“新建项目”：`client.createProject(node, name)` 已存在，
  在节点/项目选择区补一个“新建项目”动作即可，不新建页面。
- 删除旧 `NewTaskPage`，不再有 `sendProjectMessage`/`CreateInitialMessage` 路径。

### 7.3 项目：workspace 即项目

- `/workspaces` 复用 `WorkspacesView`：列表、主节点、在线状态。
- `/workspaces/:key` 复用 `WorkspaceConsole`：会话目录锁定到该 workspace，内部
  仍是 `ControlConsole`，Diff/终端/审批/文件都在这里。
- `/workspaces/:key/files` 复用 `ProjectFilesView`。
- 删除旧 `ProjectPage`、`TaskDetailPage`、`ProjectsHubRoute`、`ProjectRoute`、
  `TaskDetailRoute` 及 `projectPath`/`taskPath`。

### 7.4 我的电脑：对齐移动端配对流程

移动端流程（基准）：

1. 在目标机器运行 `lework agent`，终端显示二维码与 5 位配对码。
2. 手机/PC 输入码 → `claimPreview(code)` 看机器信息 → `claimConfirm(code)` 认领。

PC 的 `NodesView` 目前只有“网页生成 `lework agent --code`”这一种反向流程。设计：

- 主流程改为“输入配对码”：一个输入框 + 预览 + 确认，调用
  `client.claimPreview` / `client.claimConfirm`。
- 保留“生成命令”作为无终端场景的次要入口（`client.createClaim`），不删除。
- 节点卡片补齐移动端已有信息：颜色、最后在线、工作目录、移除确认。
- 保留 PC 独有：OpenCode 启动/重启/停止、健康状态。
- 这些接口都已在 `@lework/api` 中，无后端改动。
- 本机单用户场景不需要额外登录：见 §7.1，回环在存在管理员时就是 `KindUser`。
  若认领返回 403 `user_required`，节点页展示“请先登录控制面账号”并打开登录表单。

### 7.5 待处理

- `/pending` 继续复用 `PendingView`，点击进入 `consoleSessionPath(node, session)`。
- 删除旧任务审批/工单相关页面。

### 7.6 设置

- 新增 `ControlSettingsView`（放在 `@lework/control-ui`，Web/桌面共用）：
  - 显示当前控制面地址、连接状态、当前账号、退出登录。
  - 桌面端提供“修改服务地址”：通过 IPC 写入桌面配置并 reload；Web 端只读
    （地址由部署环境决定）。
- **一个地址驱动两个上游（已定）**：用户只填一个服务地址，主进程从它的 origin
  派生 `/api`（控制面）与 `/v1`（剩余 `clientUpdateApi` 等）。`DesktopConfig`
  保留 `controlPlaneBaseURL` / `apiBaseURL` 两个字段，env 仍可分别覆盖，但设置页
  同时写两者，避免用户理解成两台服务器。
- **升级迁移（已定）**：启动时若 `controlPlaneBaseURL` 未设置而 `apiBaseURL` 已
  设置，则取其 origin 作为控制面上游并写回配置；都没有时用
  `http://127.0.0.1:8787`。这样现有私有化桌面不会升级后仍连 `127.0.0.1`。
- **首次配置与坏地址恢复（已定）**：`PrivateDeploymentGate` 由 `ControlAuthGate`
  取代。桌面在 gate 的 `unreachable` 状态提供“修改服务地址”（复用同一个设置
  卡片/对话框）；保存后清会话并 reload。Web 端没有该按钮，地址由部署决定。
- 删除 `PrivateSettingsPage`；`PrivateServerSettingsCard` 的连接测试从
  `/GlobalConfig` 改为控制面 `/api/me` 或 `/api/auth/methods`，地址校验不再依赖
  `/v1`。`BrandingSettingsCard` 若仍读 `/v1` GlobalConfig，一并删除或改读控制面
  配置（实现时确认）。

### 7.7 自动化

- 本次删除前端入口：`AutomationListView`、`AutomationRoute`、`AutomationDetailRoute`、
  `automationApi`、`automationSlice`、`automationPath`。
- 后端 `backend/internal/service/automation_service.go`、`/v1` 路由、数据表全部保留。
- 后续（独立任务）：在 workspace 内增加“自动化”，调度对象是 OpenCode 会话/prompt，
  而不是旧组织任务；界面放在项目详情里，不再做一级导航。

### 7.8 `apps/control-plane` 一并收敛

`apps/control-plane` 是 `make build` 内嵌进 `lework` 二进制的浏览器 UI，不能在本轮
之后仍是一个没有导航的裸 `ControlConsole`。本轮一并处理：

- 用同一个 `ConsoleShell` + `createConsoleNavigation`，页面组件全部来自
  `@lework/control-ui`，不复制实现。
- Next 路由补齐：`/chat`、`/workspaces`、`/workspaces/[key]`、`/nodes`、`/pending`、
  `/settings`；旧路径重定向同 §5。
- 它和控制台/桌面共享同一套 gate 与导航，避免二进制内嵌 UI 成为第二个产品面。

## 8. 删除清单

### 8.1 桌面/Web 路由

- `frontend/apps/desktop/src/renderer/src/routes.tsx`：删旧路由与 import，只留
  新任务/项目/我的电脑/待处理/设置 + 重定向。
- `frontend/apps/web/app/(shell)/`：删 `workbench/`、`projects/`、`tasks/`、
  `skills/`、`automation/`、`knowledge/`、`org/`；在 `next.config.ts` 加旧路径
  redirect 到 `/chat` 或 `/workspaces`。
- `frontend/apps/web/app/(shell)/settings/page.tsx` 改为 `ControlSettingsView`。
- `frontend/apps/control-plane/app/`：从单页 `page.tsx` 扩成 §7.8 的路由集合，
  根 layout 换 `ConsoleShell`；旧路径重定向。

### 8.2 control-ui

- `console-app/pages.tsx`：删 `NewTaskRoute`、`WorkbenchRoute`、`PayrollRoute`、
  `ProjectRoute`、`TaskDetailRoute`、`OrgAdminRoute`、`SkillsRoute`、
  `SkillDetailRoute`、`AutomationRoute`、`AutomationDetailRoute`；保留
  `WorkspacesView`、`WorkspaceConsole`、`ProjectFilesView`、`NodesView`、
  `PendingView`、`ControlConsole`。
- `console-app/routes.ts`：只保留 `chat`、`workspaces`、`workspacesConsole`、
  `nodes`、`pending`、`settings`；删 `projectPath`、`taskPath`、`skillPath`、
  `automationPath`。
- `console-app/navigation.ts`：`AppNavigation` 只保留一级导航；删
  `goToProject`/`goToProjectTasks`/`goToTaskDetail`/`goToAutomationDetail`。
- `console-app/console-shell.tsx`：包 `ControlApiProvider` + `ControlAuthGate`
  （或由宿主注入唯一一次）。
- `index.ts`：同步删除被删页面的导出。

### 8.3 app-ui

- `components/layout/Shell.tsx`：删旧页面分支与旧 Auth/Permission/EventTracker。
- `components/layout/LeftRail.tsx`：删最近项目区、组织管理、组织切换、反馈、
  账户管理；底部改控制面账号。
- 删除组件：`NewTaskPage.tsx`、`WorkbenchPage.tsx`、`ProjectPage.tsx`、
  `TaskDetailPage.tsx`、`PayrollAccountingPage.tsx`、`org-admin/OrgAdminPage.tsx`、
  `skills/SkillMarketView.tsx`、`automation/AutomationListView.tsx`、`auth/AuthDialog.tsx`
  及对应测试。
- `PrivateSettingsPage`：确认无消费者后删除；`PrivateDeploymentGate` 由
  `ControlAuthGate` 取代并删除。`PrivateServerSettingsCard` 保留改造为控制面连接
  测试，或替换为 control-ui 内的新卡片（二选一，不并存）。

### 8.4 store

- `slices/layoutSlice.ts`：删 `navGroups`（改为固定新导航）、旧 `ViewMode` 成员、
  项目/任务缓存与动作、`projectsMutationEpoch`、composer prefill 等只服务旧页面的
  状态；保留左侧栏宽度/折叠等纯布局状态。
- 删除 `slices/automationSlice.ts`、`api/automationApi.ts`、`api/projectApi.ts`、
  `api/taskApi.ts`、`api/digitalAssistantApi.ts`（以 grep 确认无新页面引用为准）。
- 保留 `api/client.ts`、`api/config.ts`、`isPrivateDeployment`、`clientUpdateApi`
  （桌面更新仍用）。
- 旧 `authSlice`/JWT 存储：确认只被旧登录使用后删除；`PrivateDeploymentGate`
  由 `ControlAuthGate` 取代并删除（见 §7.6）。

### 8.5 后端

- 不改。`/v1`、自动化服务、组织/项目/任务表保持原样，作为后续数据导出或
  自动化重接的基础。

## 9. 实施顺序

1. **基线核对**：用 grep 列出每个待删文件/导出/store 字段的调用方，确认删除
   不会误伤控制面页面；跑一次 `pnpm typecheck` 记录基线。
2. **鉴权收敛**：`ConsoleShell` 提升 `ControlApiProvider` + `ControlAuthGate`；
   `Shell`/`LeftRail` 去掉旧 auth；确认本机 loopback 与远端登录都正常。
3. **新任务与项目**：`/chat` 换 `ControlConsole`；`/projects*` 重定向
   `/workspaces*`；Web/桌面路由同时改。
4. **我的电脑对齐**：`NodesView` 加输入配对码流程；保留生成命令。
5. **设置与地址迁移**：新增 `ControlSettingsView`；桌面补服务地址 IPC 与
   `apiBaseURL → controlPlaneBaseURL` 启动迁移；gate 的不可达状态接入地址编辑。
6. **二进制浏览器 UI**：`apps/control-plane` 接同一套 `ConsoleShell` 与路由。
7. **删除旧代码**：按第 8 节删页面、store、API、测试；补旧路径 redirect。
8. **验证**：类型检查、单测、构建、手动走查（第 10 节）。
9. **后续独立任务**：workspace 内重加自动化。

## 10. 验证

- `cd frontend && pnpm install --frozen-lockfile --ignore-scripts && pnpm typecheck`
- `pnpm --filter @lework/control-ui test`
- `pnpm --filter @lework/app-ui test`
- `pnpm --filter @lework/store test`
- `pnpm --filter @lework/desktop test`（含 `routes.test.tsx`）
- `pnpm --filter @lework/web build`
- `pnpm --filter @lework/control-plane build`（静态导出仍成立）
- `pnpm --filter @lework/desktop build`（或仓库既有桌面构建命令）
- 手动：
  1. 远端部署首次打开 PC → 出现控制面登录，登录后不再弹旧 `AuthDialog`。
  2. 本机 loopback → 直接进入，无二次登录；配对/出码可用。
  3. 已有私有化桌面升级：旧 `apiBaseURL` 自动派生控制面地址，不落到
     `127.0.0.1:8787` 的“连接不上”。
  4. 故意填错服务地址 → gate 不可达页可改地址 → 保存后清会话并 reload。
  5. 我的电脑：agent 显示 5 位码 → PC 输入 → 预览 → 确认 → 节点出现；颜色/移除/启停可用。
  6. 新任务：选节点 → 建会话 → 发 prompt → 出现在项目/最近会话。
  7. 项目：进入 workspace → 会话/Diff/终端/文件可用；没有“活动”页。
  8. 待处理：审批可点进对应会话。
  9. 设置：显示当前地址/账号，退出登录回到 gate；桌面改地址后 reload 生效。
  10. 会话过期：手动清 cookie 后操作页面 → 回登录态，而不是散落 401。
  11. 旧 URL（`/workbench`、`/projects`、`/org/profile` 等）落到重定向目标。
  12. 二进制内嵌的 `apps/control-plane` 有同一套导航与页面。

## 11. 风险与缓解

| 风险 | 缓解 |
|---|---|
| 旧桌面版用户失去项目/任务/组织/工资/插件 UI | 上线前确认无活跃使用者；后端数据保留，必要时提供导出；公告说明迁移到 workspace |
| `ControlConsole` 作为“新任务”缺少移动端已有的“新建项目” | 补一个小动作调用 `client.createProject`，不新写页面 |
| 已有私有化桌面升级后仍连 `127.0.0.1` | 启动时用旧 `apiBaseURL` 的 origin 回填 `controlPlaneBaseURL`；验证第 10.3 条 |
| 地址填错后设置页也被 gate 挡住 | gate 的 `unreachable` 状态提供改地址入口；保存清会话并 reload |
| 删除 store 切片时误伤仍被控制面使用的共享状态 | 第 1 步按调用方清单删除；每次删除后跑 typecheck/test |
| `FilePreviewHost`/`PrivateDeploymentGate` 是否仍需保留 | `PrivateDeploymentGate` 由 `ControlAuthGate` 取代并删除；`FilePreviewHost` 以控制面文件预览是否引用为准 |
| 旧 `/v1` 前端 API 仍有隐藏调用方 | 删除前 grep `projectApi`/`taskApi`/`automationApi`/`AuthProvider`；只删确认无引用的 |
| 本机管理员被删/库不可用时配对 403 | 节点页识别 `user_required`，引导登录控制面账号；不改后端 |
| `apps/control-plane` 被漏掉，二进制 UI 仍是裸控制台 | 列为第 9 节第 6 步，验收第 10.12 条 |

## 12. 评审后已定的调用

- **活动页去掉**：旧“活动”只存在于要删除的 `/v1` `ProjectPage`，移动端没有，
  本轮 workspace 详情只保留“会话 / 文件”。
- **本机不需要新增登录面**：已核对 `bootstrap.EnsureAdmin` 与 `LocalAdmin` 默认值，
  回环在正常部署下就是真实管理员；仅在管理员缺失时提示登录。
- **一个服务地址派生 `/api` 与 `/v1`**：设置页只让用户填一个地址，主进程写两个
  配置字段；env 覆盖能力保留。
- **gate 的不可达状态可改地址**：不把“修地址”藏在被坏地址挡住的设置页后面。
- **`apps/control-plane` 一并收敛**：它随二进制发布，不能留成第二个产品面。
- **401 中途失效要回 gate**：接 `onUnauthorized`，不依赖用户手动刷新。

## 13. 留给实现者的判断

- 第 8.4 节 store 切片的精确边界（哪些字段仍被新导航使用）由实现时按调用方确定。
- `LeftRail` 是“改造”还是“按新 IA 重写”由实现者决定；两种都必须删掉旧 auth/项目区。
- `ControlSettingsView` 的具体布局不预设，满足第 7.6 节字段即可。
- 桌面服务地址 IPC 的命名与存储位置，沿用 `desktop-config.ts` 现有模式。
- `PrivateServerSettingsCard` 是改造还是替换为新卡片，按删除成本选，二者不并存。
