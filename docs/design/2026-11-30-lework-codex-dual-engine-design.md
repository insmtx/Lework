# Lework Codex 双引擎接管设计

- 日期：2026-11-30
- 状态：设计评审中
- 关联：`docs/design/2026-11-15-lework-opencode-tui-design.md`、`docs/architecture/as-built.md`
- 范围：节点 agent、控制面、前端、`lework` CLI

## 1. 背景与目标

OpenCode 已经是控制面的一等公民：节点 agent 托管 `opencode serve`，控制面通过 agent 的 WebSocket 协议列出/创建/驱动会话，前端消费 `session/message/part` 形状的数据与 `session.*`、`permission.*` 事件。

Codex 的 `app-server` 提供了对等能力：

- 线程：`thread/list|read|turns/list|items/list`、`thread/start|resume|delete|name/set`
- 回合：`turn/start|interrupt`
- 流式：`item/agentMessage/delta`、`item/started|completed`、`turn/started|completed`
- 审批：`item/commandExecution/requestApproval`、`item/fileChange/requestApproval`、`item/permissions/requestApproval`、`item/tool/requestUserInput`
- 变更：`turn/diff/updated`

本项目采用**方案 B：同一节点同时托管 OpenCode 与 Codex**，控制面把两种引擎的会话合并展示，请求按引擎路由。用户在同一台机器上可同时使用两种引擎，老客户端/老 agent 行为不变。

### 目标

1. 节点 agent 同时托管 `opencode` 与 `codex app-server`，两者互相独立，任一不可用不影响另一个。
2. 控制面能列出、创建、发消息、看流式输出、审批、打断 Codex 会话，交互体验与 OpenCode 一致。
3. `lework codex [directory]` 连接 agent 托管的 Codex app-server 启动 TUI，与 `lework opencode` 对称。
4. 老 agent（不上报 codex）与老前端（不传 engine）保持可用。

### 非目标

- 不做 codex-only 节点（OpenCode 仍随节点启动；文件读写继续复用 OpenCode 的文件接口）。
- 不复制 Codex 会话状态到控制面数据库；Codex 仍是唯一事实来源。
- 不改 Codex 本身，不依赖实验性的 `codex-app-server-daemon`。
- 不把 `opencode.*` 类型立即重命名为 `engine.*`（见 §4.1 的取舍）。

## 2. 现状与约束

| 组件 | 现状 | 对双引擎的约束 |
|---|---|---|
| `agentd/handler` | 持有 `OpenCodeAPI`，方法体直接调用 `h.opencode.*` | 需要按会话路由到不同后端；项目/表单/PTY 仍是 OpenCode 专属 |
| `agentd/runner` | 单个 `EventSource`，把 `opencode.Event` 转成 `protocol.Event` | 需要一个把两个事件源合并成单流的适配器 |
| `agentd/supervisor` | OpenCode 专属生命周期，但 `Process/Spawner/Spec` 已通用 | Codex 复用 `Process/Spawner`，另写健康探测 |
| `agentd/protocol` | `Event{SessionID, Type, Data}` 与 OpenCode 事件同名 | 只要 Codex 适配器产出同名事件，控制面/前端无需改事件协议 |
| 控制面 API | `session.list/create/...` 原样代理 agent 的 JSON | 只需给 create 增加可选 `engine`，会话 JSON 原样透传 `engine` |
| 前端 | 消费 `Session`、`Message`、`ContentPart`、`ToolState` | 只需增加 `engine` 字段、创建时选择引擎、展示徽标 |
| `servicefile` | 写死 OpenCode 端点/密码 | 新增 Codex 端点/令牌文件 |

关键事实（已核对 Codex 源码与 schema）：

- app-server 启动：`codex app-server --listen ws://127.0.0.1:PORT`（默认 stdio）。
- WebSocket 鉴权：`--ws-auth capability-token --ws-token-file <0600 文件>`，客户端以 `Authorization: Bearer <token>` 升级。
- TUI 连接已有 app-server：`codex --remote ws://... --remote-auth-token-env <ENV>`。
- JSON-RPC 2.0 文本帧：请求 `{id,method,params}`，响应 `{id,result|error}`，通知 `{method,params}`，服务端请求也是 `{id,method,params}`。
- `turn/start.input` 是 `UserInput[]`，文本为 `{"type":"text","text":"..."}`。

## 3. 方案总览

```
浏览器 / 移动端 / 控制面
        │  session.*, engine.*
        ▼
控制面 API ──► agent 网关 ──► 节点 agent（一条 WSS）
                                  │
                     ┌────────────┴─────────────┐
                     ▼                          ▼
             handler 路由层                runner 合并事件源
              │            │                     │
        OpenCode 后端   Codex 适配器        opencode.Event
              │            │                     ▲
        opencode serve   codex app-server ───────┘
```

- **Codex 适配器**把 thread/turn/item 翻译成现有 `opencode.Session/Message/ContentPart/Event`（下文称“控制面投影”），使控制面与前端的事件/消息消费逻辑不变。
- **handler 路由层**按会话归属把会话级请求分发给对应后端；项目/表单/PTY/文件接口仍走 OpenCode。
- **runner 事件**把两个 `EventSource` 合并为单流。OpenCode 源断开沿用现有语义（整条 WSS 重连 + `agent.resync_required`）；Codex 源**不**因 app-server 短暂断开而关闭，而是内部重连并补发待处理审批与 `session.updated`，避免 Codex 故障把 OpenCode 的 UI 状态一起清空。

## 4. 模块与包结构

### 4.1 复用控制面投影类型

`opencode` 包里的 `Session/Message/ContentPart/PermissionRequest/FileDiff` 实际已经是控制面的公共投影，而不是 OpenCode 私有类型。本次**直接复用**它们作为两个引擎的共同输出形状，Codex 适配器也返回这些类型。

取舍：包名仍叫 `opencode`，读起来像“Codex 返回 OpenCode 类型”。这是为了把改动限制在适配器内部、避免 120+ 处类型引用迁移；后续可机械改名为 `engine`，不在本次范围。

### 4.2 新增包

| 包 | 职责 |
|---|---|
| `agentd/codex` | app-server WebSocket JSON-RPC 客户端、协议类型、thread/turn/item → 投影的适配器、审批待处理表 |
| `agentd/engine` | `SessionBackend` 接口、`MergedSource`（合并事件源）、引擎名常量 |

`agentd/codex` 内部再拆文件，不引入二级包：

- `client.go`：连接、`initialize`、请求/响应多路复用、通知分发、服务器请求（审批）回调。
- `types.go`：与 Codex schema 一一对应的线上类型，全部集中在此，便于按版本核对。
- `adapter.go`：thread→Session、turn/item→Message/Part、通知→Event、审批→PermissionRequest。
- `supervisor.go`：启动/附着/健康探测/停止 `codex app-server`。

### 4.3 handler 的接口拆分

保留 `OpenCodeAPI`，新增会话级接口：

```go
// SessionBackend 是两种引擎都能提供的会话能力。
type SessionBackend interface {
    ListSessions(ctx, directory string) ([]opencode.Session, error)
    CreateSession(ctx, directory string) (opencode.Session, error)
    RenameSession(ctx, sessionID, title string) error
    DeleteSession(ctx, sessionID string) error
    Prompt(ctx, sessionID, text string) (string, error)
    Messages(ctx, sessionID string, limit int, cursor string) (opencode.MessagePage, error)
    SessionDiff(ctx, sessionID, from, to string, context int) ([]opencode.FileDiff, error)
    Interrupt(ctx, sessionID string, resume bool) (opencode.InterruptResult, error)
    ReplyPermission(ctx, sessionID, permissionID, decision, message string) error
    ListPermissions(ctx, sessionID string) ([]opencode.PermissionRequest, error)
}

type OpenCodeAPI interface {
    SessionBackend
    // 仍为 OpenCode 专属：子会话、项目、表单、PTY、文件
}
```

`*opencode.Client` 天然满足 `SessionBackend`；`*codex.Client` 实现同一组方法。

### 4.4 路由

`Handler` 增加：

```go
engines map[string]SessionBackend // "opencode" / "codex"
owners  map[string]string         // sessionID -> engine
defaultEngine string
```

`sessionEngine(sessionID, hint string) SessionBackend` 的判定顺序：

1. 请求显式携带的 `engine`（仅 `session.create` 使用；其他方法不带）。
2. `owners` 缓存（`session.list`、`session.create`、事件到达时写入）。
3. ID 形状兜底：UUID（36 位含连字符）→ codex；否则 → opencode。
4. 默认引擎（opencode）。

`owners` 有界（例如 4096 条，LRU 淘汰），避免长期运行无界增长。

已知限制：agent 重启后 `owners` 为空，若前端在 `session.list` 之前直接对某个 Codex 会话发消息，只能靠 UUID 形状兜底；OpenCode 的 `ses_*` 与 Codex UUID 可区分，因此兜底足够。升级路径：给会话级接口增加可选 `engine` 提示。

## 5. Codex 生命周期

### 5.1 启动与鉴权

- 二进制：配置 `codex.binary`，默认 `codex`。
- 监听：`--listen ws://127.0.0.1:<port>`，默认端口 4097，可配置。
- 鉴权：启动时生成/复用 capability token（0600），传 `--ws-auth capability-token --ws-token-file <path>`；agent 客户端与 `lework codex` 都以 `Authorization: Bearer` 连接。
- 登录态：不复制、不迁移，直接复用用户 `CODEX_HOME`（默认 `~/.codex`）里的现有登录与配置。
- 进程归属：由 lework agent 拥有；不启动第二个实例。
- 端口被占用时的策略：
  - 先用持久化的 capability token 尝试握手；成功说明占用者是上一次 lework agent 启动的同源实例，**附着**。
  - 握手失败（401 或非 app-server）**不杀占用者、不改端口另起**（避免两个 app-server 共享 `CODEX_HOME`），而是把 Codex 标记为不可用并记录警告；OpenCode 不受影响。
- 因此 `codex-service.json` 总是携带实际生效的 token；无法附着时文件不发布或标记不可用。

### 5.2 健康探测

不复用未经核实的 HTTP 健康端点，改为协议级探测：拨号 WebSocket 并发送一次 `initialize`，收到成功响应即视为 ready。探测失败在 `healthTimeout` 内重试。

### 5.3 常驻连接与事件

Codex 客户端维持一条**常驻** agent→app-server WebSocket：

- 通知进入内部 fan-out，`SubscribeEvents` 为当前控制面连接挂一个订阅通道，断开后保留待处理状态。
- 服务器请求（审批）在常驻读循环里处理：登记到 `pendingApprovals`，同时向订阅者发 `permission.asked`。即使控制面暂时断开，审批也不会丢；重连后 `permission.list` 可重建卡片。
- WebSocket 断开时内部重连；重连成功后向当前订阅者**补发**所有 `pendingApprovals` 的 `permission.asked`，并为已知活跃线程补发 `session.updated`，让前端按快照对账。**不发** `agent.resync_required`：那是节点级清空信号，会把 OpenCode 的会话/审批状态一起抹掉，违反“引擎互不影响”。

这样避免“控制面断线导致正在执行的 turn 通知永久丢失”，也避免 Codex 抖动拖垮 OpenCode。

### 5.4 配置

```yaml
codex:
  # auto：PATH 中存在 codex 才启用；true/false 强制启用/禁用
  enabled: auto
  binary: codex
  port: 4097
  env: {}
```

- 缺省 `codex` 段等价 `enabled: auto`，老 `agent.yaml` 不改即可。
- 未安装 codex 时仅记录一条警告，节点只上报 `engine.opencode`，行为与今天完全一致。

## 6. 协议适配映射

适配器只做“Codex → 控制面投影”，不做反向状态机。

### 6.1 线程与会话

| Codex | 控制面投影 |
|---|---|
| `thread/list({cwd})` | `session.list` 的 Codex 部分 |
| `thread/start({cwd})` | `session.create` |
| `thread/name/set` | `session.rename` |
| `thread/delete` | `session.delete` |
| `Thread.id` | `Session.ID` |
| `Thread.cwd` | `Session.Directory` |
| `Thread.name` / `preview` | `Session.Title` |
| `Thread.updatedAt`（秒） | `Session.UpdatedAt`（转换后） |
| `Thread.parentThreadId` | `Session.ParentID` |
| `Thread.status.type == active` | `Session.Running` |
| —（新增） | `Session.Engine = "codex"` |

`thread/list` 的 `cwd` 过滤用于实现按目录列会话；空目录时不过滤。

### 6.2 回合与执行状态

| Codex 通知 | 控制面事件 |
|---|---|
| `turn/started` | `session.execution.started` |
| `turn/completed` + `status=completed` | `session.execution.succeeded` |
| `turn/completed` + `status=failed` | `session.execution.failed` |
| `turn/completed` + `status=interrupted` | `session.execution.interrupted` |
| `thread/status/changed` | `session.updated` |
| `thread/name/updated` | `session.updated`（携带新标题） |

### 6.3 消息与内容块

`session.messages` 用 `thread/read` + `thread/turns/list` + `thread/items/list` 拼装成 `MessagePage`（按时间正序，分页用 Codex cursor）。

| Codex item | `Message` / `ContentPart` |
|---|---|
| `userMessage.content[]` | `Message{Role:"user", Text: 拼接文本}` |
| `agentMessage.text` | `Message{Role:"assistant", Parts:[{Type:"text",Text}]}` |
| `reasoning` | 归入 assistant 的 `reasoning` part（或单独消息，按现有前端消费方式定） |
| `commandExecution` | `ContentPart{Type:"tool", Tool:"commandExecution", CallID:item.id, State:{status,input:{command,cwd},output:aggregatedOutput,error,time}}` |
| `fileChange` | `ContentPart{Type:"tool", Tool:"fileChange", ...}` |
| `mcpToolCall` / `functionCallOutput` | 对应 tool part |
| `plan` | reasoning/plan 文本 part |

`Message.ID` 用 item id；一个 turn 内的多个 assistant item 各自成消息或按 ordinal 合并，由适配器固定为一种，保证快照与增量一致。

流式事件（前端已支持，无需改动）：

| Codex 通知 | 控制面事件 | data |
|---|---|---|
| `item/agentMessage/delta` | `session.text.delta` | `{assistantMessageID:itemId, ordinal, delta}` |
| `item/completed`（agentMessage） | `session.text.ended` + `session.updated` | `{assistantMessageID, ordinal, text}` |
| `item/started`（agentMessage） | `session.updated` | 让前端重拉快照 |
| `item/started|completed`（tool） | `session.tool.called` / `session.tool.progress` + `session.updated` | 工具卡片 |
| `item/reasoning/textDelta` | `session.reasoning.delta` | `{assistantMessageID, ordinal, delta}` |
| `turn/diff/updated` | `session.diff.updated` 或仅缓存 | 供 `session.diff` 读取 |

`ordinal` 约定为该消息内 text part 的序号；Codex 没有该概念，适配器按 item 内顺序固定为 0。

### 6.4 审批

| Codex 服务端请求 | `permission.asked` 投影 |
|---|---|
| `item/commandExecution/requestApproval` | `action="command"`、`resources=[command]`、`message=reason` |
| `item/fileChange/requestApproval` | `action="file_write"`、`resources=[grantRoot 或 cwd]` |
| `item/permissions/requestApproval` | `action="permissions"`、`resources=`权限摘要 |
| `item/tool/requestUserInput` | 映射为 `form.*`（实验能力，见分期） |

- `permission.id` 用该 JSON-RPC 请求 `id` 的字符串形式，登记 `id → {rpcID, kind, threadId, turnId, itemId}`。
- `permission.reply` 的 `decision` 映射：`once → accept`、`always → acceptForSession`、`reject → decline`；如 Codex 返回不支持的值，回退到 `accept`/`decline`。
- 收到 `serverRequest/resolved` 或已回复后清理待处理项，并发 `permission.replied`。
- `permission.list` 从 `pendingApprovals` 重建，保证事件断档后仍能看到卡片。

### 6.5 差异与文件

- `session.diff`：读取该线程最近一次 `turn/diff/updated` 的聚合 unified diff，解析成 `[]FileDiff` 并缓存；没有则返回空。
- `file.list/read/write`：**不改**，继续走 OpenCode 的文件接口。Codex 与 OpenCode 在同一节点、同一目录，文件访问与引擎无关；这也避免再写一套 fs 实现。

## 7. 服务发现与 `lework codex`

`servicefile` 新增与 OpenCode 对称的两份文件（均在 `$XDG_STATE_HOME/lework/`，0600）：

- `codex-ws-token`：原始 capability token，供 app-server `--ws-token-file`。
- `codex-service.json`：`{url, token, pid, updated}`，供 TUI 读取。

`lework codex [directory]`：

1. 读取 `codex-service.json`，缺失则报“lework agent 未运行或未启用 codex”。
2. 解析目录为绝对路径。
3. 以 `LEWORK_CODEX_TOKEN=<token>` 环境变量执行
   `codex --remote <url> --remote-auth-token-env LEWORK_CODEX_TOKEN --cd <directory>`。
4. `lework opencode` 保持原样。

agent 退出时删除 `codex-service.json`（与 OpenCode 一致），token 文件保留以便重启后 TUI 仍可重连。

## 8. 控制面改动

| 位置 | 改动 |
|---|---|
| `api/sessions.go` | `createSessionRequest` 增加 `engine`；`sessionCreateParams` 增加 `engine`；校验仅允许 `opencode`/`codex`/空 |
| `api/api.go` + `api/nodes.go` | 新增 `GET /api/nodes/{id}/engines`（返回各引擎状态）与 `POST /api/nodes/{id}/engines/{engine}/{action}`；`/health` 与 `/opencode/*` 保留为 `engine=opencode` 别名 |
| agent `hello` | capabilities 追加 `engine.opencode` / `engine.codex`（复用已有字段，不改协议） |
| `node.info` | 返回 `engines: []string` |
| 会话 JSON | 原样透传 agent 返回的 `engine` |

agent 新增 RPC（控制面 `/engines` 动作透传）：

| 方法 | 参数 | 说明 |
|---|---|---|
| `engine.status` | `{engine}` | 返回该引擎 `supervisor.Status` |
| `engine.start` | `{engine}` | Ensure |
| `engine.restart` | `{engine}` | Restart |
| `engine.stop` | `{engine}` | Stop |

`opencode.status/start/restart/stop` 保留为 `engine=opencode` 的别名，老控制面/老前端继续可用。

语义约定：

- `engine.codex` capability 表示“已配置且二进制可用”，**不是**“正在运行”；运行状态以 `engine.status` 为准。
- `session.create(engine=codex)` **不会**自动启动 Codex；未运行则返回明确错误，由 UI 通过 `engine.start` 启动。这与“用户显式 stop 后不应被创建动作偷偷拉起”一致；agent 启动时仍会自动 Ensure 两个引擎。
- 合并读取采用**部分成功**：`session.list` / `permission.list` 中某个引擎失败时返回另一个引擎的结果并记录日志；仅当所有启用引擎都失败才返回错误。响应形状不变，避免改动 `Session[]` 契约。

回退：老控制面不传 `engine`，agent 一律按 opencode 处理；老 agent 不返回 `engine`，前端按缺省处理。

## 9. 前端改动

| 位置 | 改动 |
|---|---|
| `packages/api/src/types.ts` | `Session` 增加 `engine?: "opencode" \| "codex"` |
| `packages/api/src/client.ts` | `createSession(node, dir, engine?)`；新增 `getNodeEngines`、`startEngine/restartEngine/stopEngine`；旧方法保留 |
| 移动端创建页 | 节点同时具备两引擎时显示引擎选择，默认 opencode |
| 移动端/控制面会话列表与头部 | 显示引擎徽标 |
| 控制面节点侧栏 | 按可用引擎显示启动/重启/停止 |
| 事件与消息渲染 | 不改；适配器产出既有形状与事件名 |

## 10. 向后兼容

- 老 agent + 新前端：无 `engine` 字段 → 视为 opencode；无 `engine.*` 能力 → 不显示选择器。
- 新 agent + 老前端：`engine` 字段被忽略；`opencode.*` 生命周期与 `/health` 保持不变。
- 老 `agent.yaml`：无 `codex` 段 → auto；未安装 codex 时零行为变化。
- `lework opencode` 与 OpenCode 服务文件路径不变。

## 11. 分期

**P0（可用接管）**

1. `engine` 接口与 `MergedSource`；handler 路由。
2. `codex` 客户端（initialize、请求多路复用、通知分发、审批登记）。
3. Codex supervisor + 配置 + 启动/健康/停止。
4. 适配器：线程/消息/流式文本/执行状态/命令审批/差异。
5. `session.list` 合并、`session.create(engine)`。
6. `servicefile` + `lework codex`。
7. 控制面 create/engine 透传、`engine.*` 生命周期与健康、capabilities。
8. 前端类型、创建选择、徽标。

**P1（体验对齐）**

- `fileChange`/`mcpToolCall`/`reasoning`/`plan` 工具卡片。
- `thread/name/updated` 标题同步、token usage、`thread/status/changed` 细节。
- 控制面/移动端引擎筛选与节点引擎控制 UI 完善。

**P2（完整能力）**

- `item/tool/requestUserInput` → `form.*`（需 `experimentalApi`）。
- Codex `command/exec` PTY。
- overview 事件中的 engine。
- codex-only 节点的文件接口回退（脱离 OpenCode）。

## 12. 测试策略

- **适配器黄金测试**：表驱动，用固定 Codex JSON 断言投影后的 `Session/Message/Part/Event`；覆盖四种 turn 状态、agentMessage delta/completed、commandExecution 三种状态、三类审批、diff 解析。
- **假 app-server**：进程内 gorilla WebSocket 服务，实现 `initialize`/`thread`/`turn` 与通知/服务端请求，测试客户端多路复用、重连、待处理审批重建。
- **handler 测试**：假 `SessionBackend`，断言按缓存/ID 形状路由、合并列表顺序与 `engine` 标注、`session.create(engine)`。
- **控制面测试**：`engine` 参数校验与透传、`/engines` 与动作路由、旧别名。
- **前端**：`pnpm typecheck` + 引擎徽标/创建选择的单测。
- **集成（可选）**：设置 `LEWORK_TEST_CODEX=1` 且 PATH 有 `codex` 时启动真实 app-server，跑 create→prompt→审批→完成；CI 默认跳过。
- 提交前按仓库要求执行 `gofmt -s -w .`、`go vet ./...`、`go build ./...`、`go test -p 1 ./...`，前端改动再跑 `pnpm typecheck`。

## 13. 风险与待验证

1. **协议是实验性的**：字段随版本漂移。所有线上类型集中在 `codex/types.go`，以实际安装版本（npm `@openai/codex` 0.172.x）的 schema 为准，`initialize` 时记录版本；不匹配时降级但不阻塞 OpenCode。
2. **多客户端审批竞态**：agent 与用户 TUI 可能同时收到同一审批。以先回复为准，并用 `serverRequest/resolved` 清理；文档需提示“同一审批可能在 TUI 与控制面各出现一次”。
3. **共享 `CODEX_HOME` 并发**：agent 与用户其它 Codex 进程可能操作同一线程。约定“每节点一个由 agent 拥有的 app-server，`lework codex` 只附着不另起”；端口被外部 app-server 占用且无法用本节点持久化 token 握手时，Codex 标记不可用并告警，不改端口另起。
4. **`thread/start` 是否在首轮前就落盘可见**：影响“先创建空会话再发消息”的 UX；spike 验证，必要时创建后立即 `turn/start` 或延迟创建。
5. **审批响应外层结构**：main 分支 schema 的 Response 为 null，需按实际二进制核对 `{id,result}` 的具体字段。
6. **`experimentalApi` 依赖**：`thread/items/list`、`thread/turns/list` 已确认是稳定接口；`item/tool/requestUserInput` 等实验能力留到 P2 再开启。
7. **diff 解析**：Codex 给的是聚合 unified diff，需一个小解析器转 `FileDiff[]`；纯文本/二进制变更的边界需测试。
8. **构建/CI 无 codex**：适配器黄金测试与假 app-server 是主覆盖，真实集成默认跳过。

## 14. 评审决议（builder-check）

以下五点是评审中确认会影响计划的问题，已按“引擎互不影响、最小改动”定案：

1. **Codex 故障的爆炸半径**：Codex app-server 断开时，常驻客户端内部重连，补发 `pendingApprovals` 与活跃线程的 `session.updated`，**不发节点级 resync**。只有 OpenCode 事件源断开才走现有 WSS 重连 + `agent.resync_required`。因此 Codex 抖动不会清空 OpenCode 的会话/审批 UI。
2. **合并读取失败**：`session.list` / `permission.list` 采用部分成功，某引擎失败只记日志并返回另一引擎结果；全部失败才报错。响应形状不变，不引入 per-engine 状态包装。
3. **引擎存活与创建**：`engine.codex` capability 表示“已配置且可用”，不代表运行中；运行状态由 `engine.status` 实时返回。`session.create` 不自动启动引擎，未运行返回明确错误；agent 启动时自动 Ensure。
4. **端口被非本节点 app-server 占用**：用持久化 token 尝试握手；成功则附着，失败则把 Codex 标记不可用并告警，不杀占用者、不改端口另起（避免两个实例共享 `CODEX_HOME`）。
5. **Codex 会话调用 OpenCode 专属方法**：`pty.create` 返回 “not supported for engine codex”，UI 对 `engine=codex` 隐藏终端入口；`form.list` / `session.children` 返回空（不是错误），`session.children` 的 Codex 子线程映射留到 P2。这些方法不进入 `SessionBackend`。

已确认无需再问、由实现方决定的事项：

- 文件读写继续复用 OpenCode 的目录级文件接口（codex-only 节点不在本次范围）。
- 引擎选择只作用于新建会话；已有会话按缓存/UUID 形状路由，不要求每条请求带 `engine`。
- P0 只要求命令执行审批与命令工具卡片；`fileChange`/`reasoning` 卡片、P2 表单、PTY 可后补。
- 节点级引擎启停 UI 不阻塞 P0：agent 启动时自动 Ensure，控制面先提供 `/engines` 与动作接口，UI 可迭代。

## 15. 待 spike 验证（不阻塞设计，阻塞 P0 收尾）

- 用实际安装的 `codex`（0.172.x）核对审批响应的 `{id,result}` 字段与 turn/thread 参数，修正 `codex/types.go`。
- `thread/start` 在首轮 prompt 之前是否已持久化并在 `thread/list` 可见；决定“创建空会话”是立即返回还是首个 prompt 时创建。
- 单条 app-server 连接能否承载全部线程、服务端请求是否广播到所有连接（影响多客户端审批策略）。
- `codex --remote` 与 agent 同时连接时的事件/审批分发行为。

