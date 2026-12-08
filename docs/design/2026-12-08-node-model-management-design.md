# PC 模型管理下沉到节点（2026-12-08）

## 意图

模型与 Provider 是「某台电脑的 OpenCode 配置」，不是控制面的全局资源。移动端已经是
「电脑列表 → 这台电脑 → 模型与 Provider」，PC 端却把它做成一级菜单，页面里再选一次电脑。
本次把 PC 端对齐到同一信息架构，一次改到位，不留双入口。

## 目标

- 模型页只服务 URL 指定的一台电脑，入口在「我的电脑」的节点上。
- PC 与移动端能力对齐：缺的启动 / 重启 OpenCode 补上。
- 旧 `/models` 不保留为第二个入口。

## 非目标

- 不新建 PC「电脑设置」页（`/nodes/<id>`）。移动端需要它是因为手机没有行内操作空间；
  PC 节点卡片上已有启动 / 重启 / 停止 / 改名 / 改色，再加一层只有一行的设置页是空壳。
- 不改后端 API、不改模型数据所有权（仍以节点 OpenCode 为准）。
- 不做跨节点的全局模型总览。

## 约束

- `frontend/apps/control-plane` 生产是静态导出，不能有运行时动态路由
  （先例：`/workspaces` 用 `?project=<key>` 承载详情）。因此模型页路由必须是静态路径，
  节点 id 走查询参数：`/nodes/models?node=<id>`。
- `consoleRoutes` 是三端唯一路由来源；不允许 web 用动态段、其他端用查询参数的分叉。

## 选型

- **A（选定）模型页挂到节点下**：`/nodes/models?node=<id>`，节点卡片加入口，一级菜单移除。
- B 照抄移动端加 `/nodes/<id>` 电脑设置页：与移动端结构一致，但要把卡片上的生命周期操作
  搬家，回归面大，且给 PC 造一层空壳页。否决。
- C 保留 `/models?node=` 只挪入口：仍是一级页面带「选电脑」多一步，不满足「属于节点」。否决。

## 设计

### 路由与入口

- `consoleRoutes` 增加 `nodeModels: "/nodes/models"`，新增 `nodeModelsPath(id)` 生成
  `/nodes/models?node=<encoded id>`；删除 `model`/`models` 一级路由项。
- `AppRoute` 删除 `"models"`；`LeftRail.primaryNav` 删除「模型管理」项（含 `Cpu` 图标）。
- `isRouteActive` 的通用前缀判断已覆盖：`/nodes/models` 高亮「我的电脑」。
- 「我的电脑」节点卡片增加「模型」按钮。`NodesView` 新增 `onOpenModels(nodeID)` 回调，
  与 `WorkspacesView` 的回调风格一致；三端在路由层接线。
- 旧路径 `/models`：web `next.config` redirect 到 `/nodes`；desktop 加
  `<Route path="/models" element={<Navigate to={consoleRoutes.nodes} replace />} />`；
  control-plane 保留 `app/(console)/models/page.tsx` 做纯客户端重定向（静态导出）。

### 页面

`ModelsView` 改为 `{ nodeID: string; onBack?: () => void }`：

- 删除电脑下拉与「选择电脑」逻辑；`listNodes()` 仍调用一次，仅用于解析节点名、判断
  节点是否存在 / 是否离线。
- Header：`title` 为「节点名 · 模型与 Provider」（取不到名字时用「模型与 Provider」），
  `onBack` 回「我的电脑」。
- 节点不存在 → 空状态「找不到这台电脑」，附返回按钮。
- 保留现有默认模型、Provider、密钥、模型目录、接入官方 Provider、自定义 Provider 全部能力。
- 补齐移动端已有的状态操作：`canStart = notice && !running && !attachOnly` 显示「启动
  OpenCode」；`canRestart = notice && running && !overlayActive && managedConfig && !attachOnly`
  显示「重启 OpenCode」。调用 `client.startOpenCode/restartOpenCode`，等待后重拉快照
  （沿用移动端的 1.5s / 2s 固定等待）。

### 宿主接线

- web：新增 `app/(shell)/nodes/models/page.tsx`（`Suspense` + `useSearchParams`，读 `node`，
  `onBack` 跳 `/nodes`）；`nodes/page.tsx` 传 `onOpenModels`。
- control-plane：新增 `app/(console)/nodes/models/page.tsx`（同上）；`nodes/page.tsx` 传
  `onOpenModels`；`models/page.tsx` 改客户端重定向。
- desktop：`routes.tsx` 增加 `/nodes/models` 路由（`useSearchParams` 读 `node`），
  `/models` 改为 Navigate；NodesView 传 `onOpenModels`。

## 测试

- `models-view.test.tsx`：改为传 `nodeID`；新增「未接管时显示启动按钮并调用 startOpenCode」。
- `routes.test.ts`、`navigation.test.ts`、`LeftRail.test.tsx`：去掉 `models` 一级入口断言，
  补 `nodeModels`/`nodeModelsPath` 断言。
- desktop `__tests__/routes.test.tsx`：`/models` 断言改为重定向到 nodes；补 `/nodes/models`。
- 前端验证：`pnpm -r typecheck && pnpm -r test`，控制面与 web 构建。

## 留给实现的选择

- 节点名解析失败（`listNodes` 报错）时 Header 退化为通用标题，不阻塞配置加载。
- 启动 / 重启后的固定等待时长与移动端一致；若后续发现 agent 起得慢，再改为轮询快照。
