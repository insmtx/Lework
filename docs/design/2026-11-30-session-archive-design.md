# 会话逻辑归档设计

## 背景

控制面的任务列表把执行中的、等审批的、已经结束但还需要验证的、真正结束的会话混在一起。用户无法从列表判断 agent 是跑完了还是只跑完一个阶段，也没有一个“我确认这条可以收起来了”的入口。

“任务”在当前产品里就是 OpenCode 会话：新建任务创建会话，列表也都是 `session.list` 的结果。因此这里不引入新实体，只给会话加一个用户侧的**逻辑归档**标记。

## 目标

- 用户可以在任务列表里手动归档/取消归档一条会话。
- 归档只是用户标记，不修改 OpenCode 会话状态；归档会话仍可打开、审批、继续发消息。
- 列表里归档项可区分：标题灰度 + 删除线；归档项排在未归档项之后。
- 用户主动给归档会话发新消息成功后，自动取消归档（agent 自己活动不算）。
- 覆盖控制面 Web/桌面（共用 `@lework/control-ui`）和手机 App 的任务列表。

## 非目标

- 不根据 agent idle / 运行状态自动判断归档。
- 不隐藏、不删除会话，也不改 OpenCode 会话数据。
- 不做项目级归档、批量归档或归档管理页。
- 不新增后端表或后端接口。

## 方案

### 考虑过的做法

1. **复用 `preferences` 键值存储（采用）**：已有按账号隔离的 `/api/preferences`，读写一条键即可；跨 Web / 桌面 / 手机同步，且不需要 schema 变更。
2. **独立归档表 + 专用 API**：数据模型更干净，能在删会话时级联清理，但要新增迁移、接口、鉴权和测试；当前需求不值得。
3. **只存本机 localStorage / SecureStore**：改动最小，但多设备不同步，和“用户侧标记”预期不符；放弃。

### 存储

- 键：`session.archived.<nodeID>.<sessionID>`
- 值：`1` 表示归档；写空串表示取消归档（沿用现有 preferences 的“空值即清空”语义）。
- 归属由现有 preferences 的账号命名空间保证。

### 共享逻辑

在 `frontend/packages/api/src/archive.ts` 放纯函数，供 `control-ui` 与手机 App 共用：

- `sessionArchiveKey(nodeID, sessionID)`
- `archivedSessionKeys(preferences)` → `Set<"nodeID:sessionID">`
- `isSessionArchived(set, nodeID, sessionID)`

排序与高亮留在各自 UI 包，避免 `@lework/api` 依赖具体呈现规则。

### 排序规则

- 同一列表内先按活动时间倒序，再稳定分区：未归档在前，归档在后。
- 等待审批优先只作用于未归档会话；已归档会话即使有待审批也不插队，但仍显示待处理徽标。
- 侧栏项目组顺序取组内“最新未归档活动”；整组都已归档时才退回最新归档时间，避免只挂着旧归档任务的项目长期占顶。
- 最近任务/侧栏名额优先给未归档；名额有空余才补归档项。

### 控制面 Web / 桌面

- 新增 `useSessionArchive(client)`：启动时拉 `getPreferences`，维护归档键集合；切换时先乐观更新，失败回滚。
- 接入三处任务列表：
  - `ControlConsole` 侧栏
  - `ProjectView` 项目页会话列表
  - `NewTaskView` 首页最近会话
- 每行左侧放一个可点的圆形勾选按钮（未归档空心、已归档实心勾），`aria-label` 为“归档会话 / 取消归档”，不嵌套在会话按钮内部。
- 归档行标题使用 `text-muted-foreground line-through`；行本身仍可点击、审批和继续会话。
- `ControlConsole` 在发送消息成功后，如果该会话已归档，调用一次取消归档；发送失败不改变归档状态。
- 删除会话成功后顺手清空该会话的归档键，减少无效偏好。

### 手机 App

- `useProjects` 已经加载全部 preferences：在其上派生 `archived` 集合并暴露 `setArchived(nodeID, sessionID, archived)`，乐观更新、失败回滚。
- `AppShell` 通过现有 `projects` 状态把归档能力和集合传给页面。
- 接入任务列表：
  - 抽屉项目分组
  - 首页最近会话
  - 项目页会话列表
- `SessionRow` 增加归档切换按钮和归档样式；抽屉自绘行同样加按钮与样式。
- 会话切换器只展示归档样式并按归档后排（不提供切换，主入口在列表）。
- 会话页发送成功后，如果当前会话已归档，调用 `setArchived(..., false)` 自动取消归档。

### 失败与降级

- preferences 拉取失败不阻塞页面：归档集合为空，列表按原顺序显示。
- 切换写入失败：本地回滚到原状态，不打断会话操作。
- 不做跨设备实时推送；其他设备在下一次刷新（控制面重连 resync / 手机项目刷新）后看到变化。这是现有 preferences 的既有边界。

## 影响范围

- 前端：`frontend/packages/api`、`frontend/packages/control-ui`、`frontend/apps/mobile`。
- 后端：无改动。
- 测试：共享键解析与排序分区单测；侧栏/项目页/首页最近任务的显示与切换测试；手机列表排序与发送后自动取消归档测试；前端 typecheck。

## 已知限制

- 删除会话或仓库不会级联清理历史归档偏好；只会在控制面删除入口主动清一条。偏好表会留下少量无主键，不影响展示。
- 归档状态不会实时同步到已经打开的其他设备。
