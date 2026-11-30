# PC 端离线缓存设计

日期：2026-11-30
状态：待评审（已按 builder check 收敛歧义）

## 1. 背景与目标

PC 桌面端是 Electron 包着的 React 控制台，所有数据都要实时请求远端控制面。
控制面不可达时，鉴权门禁直接停在「连接不上控制面」，用户除了重试和改地址什么也做不了——
装了一个 App 却不能用，这是本次要解决的问题。

目标：

- 断网或控制面不可达时，PC 端仍能进入控制台，查看最近同步过的节点、项目、会话、消息和待审批；
- 在线时后台预取**所有节点下所有会话的首页消息**，离线不依赖「是否打开过」；
- 设置页（账号、服务地址、连接状态、更新）在离线时照常可用；
- 数据只读：离线时不发消息、不审批、不建会话，明确告诉用户「当前离线」；
- 控制面仍在远端，本次不内嵌、不托管控制面，不改后端接口。

非目标：

- 不做离线写操作队列（避免回放冲突）；
- 只预取每个会话的**首页**消息，不预取完整历史（离线时「加载更早」受限于已缓存内容）；
- 不缓存文件内容、Diff、终端；
- 不做缓存加密（IndexedDB 明文，桌面本机可读）；
- 不改移动端；
- 不引入原生依赖（不引入 better-sqlite3 之类）。

## 2. 现状

- `ConsoleShell`（`frontend/packages/control-ui/src/console-app/console-shell.tsx`）是 Web/桌面唯一创建 `ApiClient` 的地方，客户端经 `ControlApiProvider` 注入。
- `ControlAuthGate`（`components/control-auth-gate.tsx`）先用 `client.me()` 探测：401 显示登录表单，网络失败显示「连接不上控制面」，成功才渲染孩子们。
- `ApiClient` 一律同源请求：桌面渲染层固定跑在 `http://127.0.0.1:47830`，由主进程按配置反代到上游；Web 直接打当前 origin。
- 设置页 `ControlSettingsView` 已经存在（账号、服务地址、连接状态、更新）。

## 3. 方案对比

| 方案 | 取舍 |
|---|---|
| 渲染层 IndexedDB | 无原生依赖，桌面/Web 都能用；需要自己管理 schema 与清理。**采用** |
| 主进程 SQLite | 能在主进程统一管理，但要引入原生依赖并为每个平台重编，发布成本高。放弃 |
| 主进程 JSON 文件 | 实现简单，但消息量大时读写退化为整文件序列化，也无法按 key 淘汰。放弃 |

缓存接入采用**装饰器**：包一层 `ApiClient`，读接口成功时写缓存，网络失败时回退缓存；
组件只依赖现有 `ApiClient` 接口，不逐个改。

## 4. 设计

### 4.1 缓存命名空间

命名空间按「实际生效的控制面地址」计算，而不是按同步请求的 origin——桌面端 origin 恒为
`127.0.0.1:47830`，用它做键会把所有服务器混成一库。

```
raw   = await readServerAddress()  // 桌面：主进程配置；Web：localStorage
key    = raw ?? window.location.origin  // Web 未配置时用当前 origin
normal = key.trim().replace(/\/+$/, "").replace(/\/v1$/, "")
namespace = sha256(normal).slice(0, 16)
```

换服务器（改地址）不会串数据。

IndexedDB 库 `lework-offline-cache`，**单个** object store `kv`，key 由命名空间前缀：

| key | value |
|---|---|
| `${ns}:meta` | `{ lastSyncedAt: number, authenticatedAt: number \| null, accountID: string \| null }` |
| `${ns}:nodes` | `NodeView[]` |
| `${ns}:node:${nodeID}` | `NodeView` |
| `${ns}:projects` | `ProjectSummary[]` |
| `${ns}:node-projects:${nodeID}` | `ProjectSummary[]` |
| `${ns}:overview` | `OverviewNode[]` |
| `${ns}:sessions:${nodeID}:${directory}` | `Session[]` |
| `${ns}:child-sessions:${nodeID}:${sessionID}:${directory}` | `Session[]` |
| `${ns}:messages:${nodeID}:${sessionID}` | `MessagePage`（`{ messages, previous?, next? }`） |
| `${ns}:pending:${nodeID}:${sessionID}` | `{ permissions: PermissionRequest[], forms: PendingForm[] }` |
| `${ns}:node-forms:${nodeID}` | `PendingForm[]` |
| `${ns}:preferences` | 偏好设置 |

（实际 IndexedDB key 为字符串，`${ns}:` 前缀统一在此拼接，便于整库按前缀清理。）

写入规则：

- 每个命中缓存的读接口成功后写对应 key，并刷新 `meta.lastSyncedAt`；
- 消息每会话最多保留最新 500 条；按 `id` 去重后倒序截断；
- 浏览器启动时尽力清理 30 天未更新的 key（按 `meta.lastSyncedAt`），失败忽略。

### 4.2 缓存客户端

新增 `control-ui/src/cache/`：

- `createCachedApiClient(base: ApiClient): CachedApiClient`，返回对象满足 `ApiClient` 并额外带 `cache`。
- 读接口用 `cachedRead(cacheKey, loader)` 包装：
  - `loader` 成功 → 写缓存、`offline=false`、刷新 `lastSyncedAt`、返回新鲜数据；
  - `loader` 抛出 `ApiError`（服务端有 HTTP 响应，如 4xx/5xx）→ **原样抛出，不回退**；
  - 其它错误（`fetch` 网络失败 / 超时 `AbortError`，即**没有拿到响应**）→ 有缓存则返回缓存并 `offline=true`，无缓存则原样抛出。
- `ApiError 401` → 清空当前命名空间（含 `meta`），再原样抛出。
- 只缓存这些方法：
  `listNodes`、`getNode`、`getNodeProjects`、`listProjects`、`getOverview`、`listSessions`、
  `listChildSessions`、`listMessages`、`listPermissions`、`listPendingForms`、`listNodeForms`、`getPreferences`。
- `me()` 成功时写 `meta.authenticatedAt` 与 `meta.accountID`；若与已存 `accountID` 不同，
  先清空命名空间再写入，避免同机换账号后离线看到上一个人的数据。
- 写接口（发消息、审批、表单、建会话、改名、计划变更等）在 `offline=true` 时直接抛
  `new Error("当前离线，无法执行该操作")`，不发请求。
- 写接口在网络失败时把 `offline` 置为 true，让横幅立刻出现；错误照常抛给调用方。
- 账号/密码、服务地址、登出、检查更新不经过拦截（见 4.4）。

离线分页语义（`listMessages`）：离线时不再分页，直接返回缓存里最新的最多 500 条，
`next` 留空以停用「加载更早」；在线每次成功都用 `message.id` 去重合并，只留最新 500 条。

`CachedApiClient` 额外暴露：

```ts
type CacheStatus = { offline: boolean; lastSyncedAt: number | null };
type CacheSource = {
  getStatus(): CacheStatus;
  subscribe(listener: (status: CacheStatus) => void): () => void;
  hasCache(): Promise<boolean>;
  clear(): Promise<void>;
};
```

`ControlApiContextValue` 增加可选 `cache?: CacheSource`，由 `ConsoleShell` 注入，
其他宿主不传时行为不变。

### 4.3 离线门禁

`ControlAuthGate` 按错误类型分流：

1. `ApiError 401` → 清缓存，显示登录页；
2. **没有拿到响应**（网络失败/超时）且 `cache.hasCache()` 为真、`meta.authenticatedAt` 存在
   → 渲染孩子们（离线模式），顶部显示离线横幅；
3. 有 HTTP 响应但状态异常（5xx/403 等）→ 不进入离线模式，保留「连接不上控制面」页与具体报错；
4. 没有拿到响应且没有缓存/从未登录过 → 保留现有错误页。

`authenticatedAt` 只在 `me()` 成功时写入，用来避免同一浏览器上未登录的人直接看到缓存数据。

### 4.4 离线横幅与只读

- `Shell`（`app-ui/components/layout/Shell.tsx`）增加可选 `banner?: ReactNode`，渲染在内容区顶部。
- `ConsoleShell` 在离线时传一条横幅：`离线 · 数据截止 HH:mm`，带「重试」按钮（整页 reload）。
- 会话输入框与审批按钮在离线时禁用；其余写操作由缓存客户端拒绝并返回
  「当前离线，无法执行该操作」，走现有错误提示。
- **离线仍可用**：登出、改服务地址、检查更新、查看账号信息。禁掉这些会让用户被锁死在离线态。
- 离线状态只由请求结果驱动：任一读/写请求成功即 `offline=false`。
- 断开后第一次写操作可能先撞上网络并返回原始错误：缓存客户端统一翻译成
  「当前网络不可用」，同时置 `offline=true`。

### 4.5 数据流

在线：请求成功 → 写缓存 → 刷新 `lastSyncedAt` → 更新 UI。
离线：请求失败且无响应 → 回退缓存 → `offline=true` → UI 显示横幅并禁用写操作。
恢复：用户点「重试」或下一次请求成功 → `offline=false`。

SSE（`useControlEvents`）不改：断线后按现有退避重连；离线横幅由缓存状态驱动，不依赖 SSE。

### 4.6 后台预取

在线时由缓存客户端在 `me()` 成功且 `meta.prefetchedAt` 超过 1 小时（或不存在）时启动一次
后台预取，不阻塞 UI：

1. `listNodes()` → 对每个节点 `getNodeProjects(node)`，收集 `canonical` 目录；
2. 对每个 `(node, directory)` 调 `listSessions(node, directory)`，写入会话缓存；
3. 对每个没有 `messages` 缓存的会话调 `listMessages(node, session.id, undefined, 20)`，
   写入首页消息；
4. 每完成一个会话刷新 `meta.prefetchedAt`；整体失败只记日志，不影响在线使用。

并发上限 3，单轮最多 300 个会话；任一请求失败跳过该会话继续；网络失败（无响应）立即
停止本轮并把 `offline` 置为 true。离线恢复后下一轮从断点继续（以「是否已有缓存」判断）。

## 5. 涉及文件

- 新增 `frontend/packages/control-ui/src/cache/`（客户端、IndexedDB 封装、类型、测试）。
- 改 `components/control-auth-gate.tsx`：离线进入。
- 改 `console-app/console-shell.tsx`：创建缓存客户端、注入 `cache`、渲染横幅。
- 改 `context.tsx`：可选 `cache` 字段。
- 改 `components/session-panel.tsx` / 审批组件：离线禁用。
- 改 `console-app/control-plane/control-settings-view.tsx`：地址改用 `readServerAddress()`，
  `me()` 失败时显示「当前离线」而不是「未登录」。
- 改 `packages/app-ui/components/layout/Shell.tsx`：可选 `banner`。
- 测试：缓存读写与回退、HTTP 错误不回退、401/换账号清缓存、门禁四分支、横幅与禁用、离线分页。

## 6. 风险与边界

- 缓存明文落在 IndexedDB；桌面是本机单用户，接受。加密留到以后。
- 用户清除应用数据会同时清掉缓存，属于预期。
- 离线门禁依赖 `authenticatedAt` 标记，只能防「同一浏览器未登录的新使用者」，
  不防能读取磁盘的人。
- 首次安装、从未成功连过控制面时仍然只有错误页——没有数据可看。
- 预取每轮可能产生数百个请求，已用「并发 3 / 单轮 300 会话 / 1 小时一次」限流；
  节点很多时首轮会持续一段时间，期间在线功能不受影响。
- 消息只缓存最近 500 条（预取只拉首页 20 条），超出的历史离线不可见。

## 7. 验收标准

1. 在线停留一段时间（预取完成）后断开网络，重启桌面端：能进入控制台并看到所有节点下的会话，
   以及每个会话最近的消息（含从未点开过的），顶部有离线横幅。
2. 离线时发消息、审批被禁用或明确报错，不会静默失败。
3. 离线时设置页可用：能看到当前服务器地址（来自主进程配置）、检查更新入口。
4. 恢复网络后点「重试」，正常回到在线，横幅消失。
5. 401（会话失效）后缓存被清空，显示登录页。
6. 切换服务器地址后不会看到上一个地址的缓存。
7. 同一台机器换账号登录后，离线不会看到上一个账号的缓存。
8. 控制面返回 5xx 时不展示旧数据，仍显示错误页与具体报错。
9. 移动端行为不变；控制面/后端无改动。

## 8. 留给实现者

- IndexedDB 封装的具体 API 形态（原生 vs 小工具函数）。
- 缓存写入/清理失败时的降级（忽略并继续，不能让缓存故障影响在线使用）。
- 测试里模拟 IndexedDB 的方式（fake-indexeddb 或内存实现）；如需新增测试依赖，单独说明。
- 横幅的具体样式与位置细节。
- 预取的触发时机与去重细节（单轮上限已定，重试间隔与是否在切回前台时触发由实现决定）。
- 账户身份用哪个字段（`user.id` / `email`）做 `accountID`，以 `me()` 现有返回为准。
