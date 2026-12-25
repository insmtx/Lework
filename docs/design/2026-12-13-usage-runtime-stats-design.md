# 使用量与运行时间统计（管理层）设计

- 日期：2026-12-13
- 状态：已实现（v1；部分口径在后续版本调整，§14 待验证项未逐项回填）
- 关联：`docs/product/overview.md` P1「使用量/成本视图」、`docs/design/2026-11-01-i0-findings.md`
- 范围：控制面后端、浏览器控制台、移动端、PostgreSQL 存储；不改 OpenCode 本体

## 1. 背景与目标

现在控制面能看到「谁在跑」，看不到「跑了多久、花了多少」。用户需要三类数字：

1. 每次对话（一个用户 prompt 到最终回复）的耗时——prompt 能配对时提供；
2. 一个会话的累计实际运行时长；
3. 一个项目、一个节点、一个账号在时间范围内的累计运行时长、轮次、token、成本。

给谁看：

- **本人日常**：哪个会话卡住、哪个项目最费时间；
- **长期趋势**：按天/周看运行时长与成本，发现模型或项目异常；
- **他人只读**：有节点成员关系的账号登录后只能看到自己可见节点的数据。

目标不是做运营后台或计费系统，而是让个人用户能回答「时间和钱花在哪」。

## 2. 口径定义（必须先统一）

同一条数据可以算出差别很大的数字，界面和 API 必须固定以下口径并显式标注：

| 名称 | 定义 | 说明 |
|---|---|---|
| 模型轮次耗时 | 一条 assistant 消息的 `time.completed - time.created` | 包含该轮内部所有工具调用；这是最可靠的原始时长 |
| 对话耗时（用户轮次） | 同一 `prompt_message_id` 下所有模型轮次耗时之和 | 一次用户输入触发的完整回复；`prompt_message_id` 可空，空时该轮只按「模型轮次」展示 |
| 对话跨度 | `max(turn.completed_at) - prompt_at` | 含模型思考与工具等待，不含用户离开后的空闲；prompt 未知时不提供 |
| 会话累计运行时长 | 该会话所有**非复制**模型轮次耗时之和 | **不是** `updated_at - created_at`，后者包含用户空闲时间 |
| 会话时间跨度 | 首次轮次开始 → 最后一次轮次结束 | 辅助指标，回答「这个会话前后持续多久」 |
| 项目累计运行时长 | 项目下所有**顶层会话、非复制**轮次耗时之和 | 默认不含子代理会话与 fork 复制的历史，避免重复计算 |
| 墙钟时长 | 区间内所有轮次区间的并集 | v1 不提供；并发会话相加会重复，界面标注「累计」而不是「墙钟」 |

其他约定：

- 时间一律存 UTC；展示按浏览器/设备本地时区；按天聚合时 API 接受 IANA `tz` 参数，缺省 `UTC`。
- OpenCode 的成本形状是 `{amount, currency}`（见 `docs/opencode/06-会话与消息模型.md`），不是裸数字。落库存 `amount` 微单位 + `currency`；聚合只合并同币种，默认展示 USD，遇到多币种时按币种分组，不做汇率换算。
- token 分 `input / output / reasoning / cache_read / cache_write`；引擎没上报时存 `NULL` 而不是 0，界面显示「—」，聚合时只累加已知值。
- 子代理会话（OpenCode `parentID != ""`）单独标记；默认聚合排除，避免把父轮次里已经包含的子代理时间再加一遍。
- fork 复制出来的历史轮次标记 `copied`；默认从会话与项目聚合中排除，因为它们不是在当前会话实际执行的。需要看「OpenCode 报告的总量」时用 `include_copied=true` 或看核对块。

## 3. 现状与数据源

### 3.1 已有数据

OpenCode v2（`docs/design/2026-11-01-i0-findings.md`、`docs/opencode/06-会话与消息模型.md`）：

- session：`cost{amount,currency}`、`tokens{input,output,reasoning,cache{read,write}}`、`time{created,updated,busy,idle}`；`cost/tokens` 是 `Session.Info` 必填字段，可用于会话级对账；
- assistant message：`time{created,streamed,completed}`、`cost`、`tokens`、`model{providerID,id}`、`agent`；
- user message：`time.created`；消息联合里**没有**指向 prompt 的 parent 字段，prompt 只能按时间顺序配对（见 5.2）；
- tool part：`state.time.start/end`（前端已用于单轮工具耗时）；
- 另有 `GET /api/experimental/session/stats` 提供聚合统计，但属于 experimental，v1 只作为可选交叉验证，不作为数据源。

Codex（`agentd/codex`）：

- `Turn{StartedAt, CompletedAt}` 有秒级时间；`ThreadItem` 有 `durationMs`；
- 目前没有 token/cost 字段；成本记 `NULL`。

DSH（`agentd/dsh`）：

- 记录有 seq，时间字段未确认；v1 允许时长未知。

### 3.2 缺口

- `agentd/opencode/types.go` 的 `Message` 只投影 `id/role/text/parts/finish/outcome/error`，**消息级 time/cost/tokens 被丢弃**；
- `Session` 未投影会话级 `cost/tokens`（I0 样本里有，但当前投影没有这两个字段）；
- 控制面不存会话：DB 只有节点、项目索引、定时任务、账号/偏好；
- `overview` 是内存投影，30 分钟清理，没有时长；
- 事件不重放、不落库；控制面离线期间的事件永久丢失；
- `ScheduleRun` 只记 prompt 提交时间，不是执行时长。

结论：要历史、趋势、核对，必须新增**派生指标库**。它只读 OpenCode，不参与审批/中断等控制决策，不是第二状态机。

## 4. 方案比较

### A. 纯按需现算（不落库）

页面打开时对每个在线节点拉会话与全部消息，现场求和。

- 优点：零迁移、永远与 OpenCode 一致。
- 缺点：慢；离线节点无数据；会话删除后历史消失；无法做跨天趋势与排行；移动端体验差。
- 适用：仅作为「核对」手段，不作为主方案。

### B. 事件驱动（加速层）

订阅 `session.execution.succeeded/failed/interrupted` 等终止事件，事件到达就把该会话标记为待同步。

- 优点：延迟低（秒级）。
- 缺点：控制面重启/多实例切换期间丢事件且 OpenCode 不重放；Codex/DSH 事件载荷为空；历史无法补齐。
- 结论：单独不能成立，但和 C 组合后负责「快」。

### C. 周期拉取 + 幂等增量入库（兜底层）

后台按固定周期从在线节点拉 `session.list` 与增量消息，按 `(node_id, session_id, turn_id)` 幂等 upsert，查询走本地库。

- 优点：OpenCode 是唯一事实源；重启可补；离线只影响新鲜度不影响历史；天然支持趋势/排行/核对。
- 缺点：延迟上限等于同步周期；需要一次全量回填。
- 结论：作为兜底与对账基线。

### 选定：B + C

分工固定：

- **B（事件加速）**：收到某会话的终止事件后 2s 内同步该会话，活跃会话的「每次对话耗时」基本实时可见；
- **C（周期兜底）**：默认每 5 分钟扫描在线节点，补上控制面离线、事件丢失、新会话发现、标题/项目变更；
- 两者写同一套幂等 upsert，重复处理不产生重复行；B 失败不影响 C，C 失败也不影响已有历史。

不选「B 单独」是因为它无法补齐历史；不选「C 单独」是因为 5 分钟延迟对「刚跑完这一轮用了多久」太慢。B 只做触发，不做数据计算，所有数字仍来自拉取到的消息。

## 5. 架构

```text
控制面
├── event.Hub ──(终止事件)──► usage.Collector.hubDrain（独立 goroutine，
│                             永不阻塞在 fullScan 上；被 Hub 踢掉后重订阅）
│                                      │
│                                      ▼  按 (node, session) 合并 + 2s 去抖
│                                 nudge queue（有界，满了丢最旧）
│                                      │
├── usage.Collector.worker（单实例租约）◄─┘
│   ├── B：只同步队列里的会话
│   ├── C：每 5 分钟扫描在线节点，补漏/发现新会话
│   ├── per node: session.list(all=true)（顶层）+ session.children（子代理）
│   ├── per changed session: session.messages（增量分页）
│   └── 归一化 → upsert usage_turns / usage_sessions / usage_sync_states
├── store（PostgreSQL）
│   ├── usage_sessions
│   ├── usage_turns
│   ├── usage_sync_states
│   └── usage_leases            // 全局单行租约
└── api
    ├── GET  /api/usage/summary
    ├── GET  /api/usage/sessions
    ├── GET  /api/usage/sessions/{nodeID}/{sessionID}
    ├── GET  /api/usage/sessions/{nodeID}/{sessionID}/turns
    ├── GET  /api/usage/status
    └── POST /api/usage/verify
```

- 采集器通过现有 `RequestRouter.Request(nodeID, method, params)` 调用 agent 的 `session.list` / `session.messages` / `session.children`，与调度器同一入口。
- **Hub 读取与同步执行必须分开**：`event.Hub` 对非 live 慢订阅者会直接 close 通道（`hub.go` 的 `Publish`），一次 fullScan 就可能让订阅被踢。所以用独立 goroutine 持续 drain Hub，照 `startMonitorWith` 的模式在通道关闭后重订阅；drain 只做过滤、合并、入队，不做任何 I/O。
- 租约独立成 `usage_leases` 单行表：`AcquireUsageLease` 用 `lease_until IS NULL OR lease_until < now` 抢占，`RenewUsageLease` 用 `lease_owner = ?` 续租（`ClaimSchedule` 不能续租，不能直接复用）。TTL 取 `2 × 同步周期 + 单次扫描预算`，每轮续租；fullScan 超过 TTL 时另一实例可能接手，upsert 幂等，最多浪费一轮扫描。
- 采集器只在控制面进程内运行；不影响 agent 与 OpenCode 的生命周期。

### 5.1 agent 侧改动（只加字段，不加 RPC）

扩展 `agentd/opencode/types.go` 的公共投影，所有引擎共用：

```go
type Message struct {
    ID    string
    Role  string
    Text  string
    Parts []ContentPart
    Finish  string
    Outcome string
    Error   *MessageError

    // 新增：OpenCode 填充；Codex/DSH 能填多少填多少
    Time   *MessageTime
    Cost   *Money
    Tokens *TokenUsage
    Model  *ModelRef
    // TurnID 仅 Codex 填：一个 Turn 对应多条 item 消息，用它把时长归到同一轮次。
    TurnID string
}

type MessageTime struct {
    Created   int64 `json:"created,omitempty"`   // Unix 毫秒
    Streamed  int64 `json:"streamed,omitempty"`
    Completed int64 `json:"completed,omitempty"`
}

// Money 保留 OpenCode 的 {amount, currency} 形状，别在 agent 侧提前转 float。
type Money struct {
    Amount   float64 `json:"amount"`
    Currency string  `json:"currency,omitempty"`
}

type TokenUsage struct {
    Input     int64
    Output    int64
    Reasoning int64
    CacheRead int64
    CacheWrite int64
}
```

- `opencode.messageWire` 增加 `time/cost/tokens/model/agent`，`UnmarshalJSON` 映射到新字段；`cost` 按 `Money` 解码。
- `opencode.sessionWire` 与 `Session.UnmarshalJSON` 增加 `cost/tokens`，映射到 `Session.Cost/Tokens`。
- token 的线上形状是嵌套的 `cache{read,write}`，加一个 `tokenUsageWire` 解码后拍平成 `TokenUsage`；`messageWire.tokens` 与 `sessionWire.tokens` 共用它。
- Codex `toMessages` **保持现有消息结构不变**（UI 仍按 item 渲染），只给每个 `Turn` 的**最后一条 `agentMessage`** 填 `TurnID` 和 `Time.Created/Completed`（`Turn.StartedAt/CompletedAt` 秒转毫秒），其余 item 的 `Time` 留空。采集器只对 `Time.Completed > 0` 的 assistant 消息生成轮次，于是一个 Turn 恰好一行，不会因多条 `commandExecution` 把时长放大。token/cost 留空。
- DSH 能确认时间字段时填充，否则留空；一轮 = 一条 assistant 消息。
- `Session` 增加 `Cost *Money`、`Tokens *TokenUsage`（OpenCode 有；其他引擎留空），用于会话级对账；`Fork` 与 `Model` 已存在，直接复用。
- `SessionListParams` 增加 `All bool`：采集器传 `all=true`。handler 只在 `All` 为真且后端实现可选接口 `AllSessionLister{ ListAllSessions(ctx, directory) }` 时走全量列举（OpenCode 实现：把 `maxSessionPages` 提到 100，即最多 5000 个会话，结果带 `truncated bool`）；Codex/DSH 本来就没有上限，忽略该字段。**不改现有 `ListSessions` 接口签名**，旧 agent 收到 `all` 也照旧返回最近 100 个（裸数组）。`all=true` 的应答是 `{"sessions": [...], "truncated": bool}`；采集器同时接受这种对象与旧 agent 的裸数组。控制面把截断写进 `usage_sync_states.list_truncated`，状态页提示「历史仅最近 100 个会话」。
- 注意：`session.messages` 控制面是 `writeRawJSON` 透传，新增字段会自动到达浏览器；控制面的 `sessionView` 白名单需要同步补 `cost/tokens`（如果要在会话列表显示）。

### 5.2 同步算法

worker 只消费 ticker 与 nudge 队列；Hub 的读取在另一个 goroutine（见 5.3），确保 fullScan 不会让订阅被踢：

```text
for {
    job = select {
      case <-ticker:    fullScan
      case s := <-nudges: singleSession(s)
      case <-keepalive: renewLease                    // TTL/3，空闲也续
    }
    if job != nil && !renewOrAcquireLease(): continue
    run(job)
}
```

C 的全量扫描：

```text
nodes = 在线节点（LastSeen 在 heartbeat 内）
for node in nodes:
    sessions = agent.session.list(node, all=true)               // 顶层会话；旧 agent 忽略 all
    for parent in sessions if parent.updatedAt > 已存 last_seen 或从未同步:
        children = agent.session.children(parent.id)            // 子代理；失败不影响主流程
        for s in [parent] + children:
            syncSession(node, s)
    // 已存在的会话即使 updatedAt 没变，也每天做一次轻量复查（标题/删除/漂移）
    record usage_sync_states(node, 成功/失败, 会话数, 最近错误)
// 租约持有到 TTL 结束，不主动 release：下一轮继续续租，进程退出后由别的实例接手
```

`syncSession`：

```text
storedLastMessageAt = usage_sessions.last_message_at
prompt = 库里 last_prompt_message_id / last_prompt_at        // 可为空
pages = 从最新页开始向更旧翻，直到满足其一：
        (a) 已覆盖 lastMessageAt 之前的消息；
        (b) 已找到至少一条 user 消息，或库里已有 lastPromptMessageID；
        (c) 到达最早一页或页数上限。
把 pages 合并后按 msg.time.created 升序排序（同毫秒保持源顺序），再顺序扫描：
  for msg:
    if msg.Role == "user": prompt = msg
    if msg.Role == "assistant" and msg.time.completed > 0:
        turnID = msg.TurnID != "" ? msg.TurnID : msg.id
        upsert usage_turns(node_id, session_id, turnID, prompt_id?, times, tokens, cost, copied)
    lastMessageAt = max(msg.time.created)
  upsert usage_sessions(session 元数据, last_prompt_message_id/at, last_message_at=lastMessageAt)
```

要点：

- **prompt 只能顺序配对**：OpenCode 消息没有 parent 字段。`prompt_message_id/prompt_at` 允许为空；页首是 assistant 时先用库里的 `last_prompt_*` 兜底，但仅当该 prompt 早于本轮开始时间，否则视为后一轮对话、留空（upsert 对 prompt 列用 `COALESCE`，不会把已配对的旧值写回 NULL）。找不到时该轮只按「模型轮次」统计，界面不显示对话耗时。
- **always 重读最新一页**，不只看 watermark。这样「上次同步时 assistant 消息还没 completed」的情况下一轮能补上；重复处理靠 `(node_id, session_id, turn_id)` 主键幂等。
- 翻页停止条件只有三个：页面覆盖到 watermark、`next` 为空、到达页数上限。**不能因为「本页出现过 user」就停**，否则两次扫描间隔超过一页消息时，watermark 还在更旧的页里，中间整段轮次会永久丢失。
- 首次同步没有 watermark，沿 `next` 游标一直翻到最早，设置页数上限（默认 200 页）防止异常节点拖死采集器。
- 只对 `assistant` 且 `completed > 0` 的消息生成轮次；失败/中断导致没有 `completed` 的轮次不入账，界面显示「时长未知」，不猜。
- **轮次粒度按引擎统一**：OpenCode 一条 assistant 消息一轮（`turn_id = message.id`）；Codex 一个 `Turn` 一轮（`turn_id = Turn.ID`，只认填了 `Time` 的最后一条 `agentMessage`），Turn 里的 `commandExecution` 不再各自算一轮；DSH 一条 assistant 消息一轮。
- fork 复制出来的历史：同步按时间顺序扫描消息，在 `fork_boundary_message_id` 之前的轮次标 `copied=true`（`through` 边界含边界那条）；默认聚合排除，`include_copied=true` 时包含。
- 不读取、不存储任何消息正文，只存 ID、时间、模型、token、成本、outcome/finish。
- 会话删除不删除历史指标；`usage_sessions.last_seen_at` 用于区分「当前可见」与「历史」。
- 项目键：同步时用 `store.ListProjectIndexByNode` + 现有 `buildProjectAlias/keyFor` 逻辑解析；把这组函数从 `api` 提取到共享包（如 `controlplane/projectindex`），采集器与 API 共用一份。解析不到时存 `project_id`，查询按目录兜底。

### 5.3 事件加速（B）

- 采集器另起一个 **hubDrain goroutine**：从 `event.Hub` 只收 state lane（默认不订阅 live），过滤 `session.execution.succeeded / failed / interrupted` 三类终止事件。通道被 Hub 关闭时照 `startMonitorWith` 重订阅；drain 里只做过滤、合并、入队，绝不调用 agent。
- nudge 队列按 `(node_id, session_id)` 合并，2s 去抖；已经拿不到会话元数据的 nudge 按 `node_id` 合并（避免多个首次出现的子会话各自触发一次节点 fullScan）。队列上限 1024，满了丢最旧；漏掉的由 C 下一轮补。
- 所有实例都会收到事件，但只有持有租约的实例处理；非 leader 在 worker 每轮清空队列，避免堆积。leader 切换瞬间最多丢几个 nudge，C 兜底。
- 处理 nudge：
  - `usage_sessions` 已有该会话 → 只同步这一条（`session.messages` 最新页足够；元数据用库里已有的，必要时补一次 `session.list`）；
  - 没有会话元数据（例如第一次遇到子代理）→ 退化为该节点的一次 `fullScan`；
  - 事件缺 `session_id`（DSH 的终止事件目前都为空）→ 同样退化为节点扫描。
- 若最新 assistant 消息还没有 `completed`（事件早于消息落盘），5s 后重试一次；仍没有就交给 C，**绝不根据事件时间戳推算时长**。
- B 只决定「什么时候拉」，数字全部来自 C 同一条 `syncSession`，因此两条路径不会产生两种口径。

## 6. 数据模型（PostgreSQL / GORM）

新增四张表，AutoMigrate 即可，无删除/索引重建，不需要迁移特例。

### 6.1 usage_sessions

```go
type UsageSession struct {
    NodeID    string    `gorm:"primaryKey;column:node_id"`
    SessionID string    `gorm:"primaryKey;column:session_id"`
    ParentID  string    `gorm:"column:parent_id;index"`
    ProjectID string    `gorm:"column:project_id;index"`
    ProjectKey string   `gorm:"column:project_key;index"`
    Directory string
    Title     string
    Engine    string    `gorm:"index"`
    ModelProvider string `gorm:"column:model_provider"`
    ModelID       string `gorm:"column:model_id;index"`

    SourceCreatedAt time.Time `gorm:"column:source_created_at"`
    SourceUpdatedAt time.Time `gorm:"column:source_updated_at"`
    FirstTurnAt     *time.Time
    LastTurnAt      *time.Time
    LastMessageAt   *time.Time `gorm:"column:last_message_at"`
    // 跨页配对用：最新一条 user 消息；page 首是 assistant 时靠它兜底。
    LastPromptMessageID *string   `gorm:"column:last_prompt_message_id"`
    LastPromptAt        *time.Time `gorm:"column:last_prompt_at"`
    // fork 元数据：来自 Session.Fork；边界之前的轮次标 copied。
    ForkedFrom            string `gorm:"column:forked_from"`
    ForkBoundaryType      string `gorm:"column:fork_boundary_type"` // before / through
    ForkBoundaryMessageID string `gorm:"column:fork_boundary_message_id"`
    LastSeenAt            time.Time `gorm:"column:last_seen_at;index"`
    SyncedAt              time.Time `gorm:"column:synced_at"`

    // 只用于核对：OpenCode 会话级汇总，其它引擎为空。
    // 成本保留金额 + 币种，避免把多币种混在一起。
    ReportedCostMicros      *int64 `gorm:"column:reported_cost_micros"`
    ReportedCostCurrency    string `gorm:"column:reported_cost_currency"`
    ReportedInputTokens     *int64 `gorm:"column:reported_input_tokens"`
    ReportedOutputTokens    *int64 `gorm:"column:reported_output_tokens"`
    ReportedReasoningTokens *int64 `gorm:"column:reported_reasoning_tokens"`
    ReportedCacheReadTokens *int64 `gorm:"column:reported_cache_read_tokens"`
    ReportedCacheWriteTokens *int64 `gorm:"column:reported_cache_write_tokens"`
}
```

### 6.2 usage_turns

一行 = 一个已完成的轮次：OpenCode 是一条 assistant 消息，Codex 是一个 `Turn`。主键带 `session_id`，所以 fork 复用消息 ID 时也不会跨会话覆盖。

```go
type UsageTurn struct {
    NodeID    string `gorm:"primaryKey;column:node_id"`
    SessionID string `gorm:"primaryKey;column:session_id;index:idx_usage_turn_session"`
    TurnID    string `gorm:"primaryKey;column:turn_id"`
    // MessageID 是展示/核对用的源消息 ID；Codex 的 Turn 可能对应多条 item，只取最后一条 agentMessage。
    MessageID string `gorm:"column:message_id;index"`
    ParentID  string `gorm:"column:parent_id;index"`
    ProjectKey string `gorm:"column:project_key;index:idx_usage_turn_project_time,priority:1"`
    // Prompt 可空：消息模型没有 parent 字段，只能顺序配对。
    PromptMessageID *string    `gorm:"column:prompt_message_id"`
    PromptAt        *time.Time `gorm:"column:prompt_at"`
    StartedAt  time.Time `gorm:"column:started_at;index:idx_usage_turn_project_time,priority:2"`
    CompletedAt time.Time `gorm:"column:completed_at"`
    DurationMS int64    `gorm:"column:duration_ms"`
    // Copied 表示 fork 复制来的历史，不是在当前会话实际执行的。
    Copied bool `gorm:"column:copied;index"`

    ModelProvider string `gorm:"column:model_provider;index"`
    ModelID       string `gorm:"column:model_id;index"`
    Engine        string `gorm:"index"`
    Finish        string
    Outcome       string

    InputTokens      *int64 `gorm:"column:input_tokens"`
    OutputTokens     *int64 `gorm:"column:output_tokens"`
    ReasoningTokens  *int64 `gorm:"column:reasoning_tokens"`
    CacheReadTokens  *int64 `gorm:"column:cache_read_tokens"`
    CacheWriteTokens *int64 `gorm:"column:cache_write_tokens"`
    CostMicros       *int64 `gorm:"column:cost_micros"`
    CostCurrency     string `gorm:"column:cost_currency"`

    CreatedAt time.Time
    UpdatedAt time.Time
}
```

### 6.3 usage_sync_states 与 usage_leases

```go
type UsageSyncState struct {
    NodeID        string `gorm:"primaryKey;column:node_id"`
    LastStartedAt time.Time
    LastFinishedAt *time.Time
    LastError      string
    SessionsSeen   int
    SessionsFailed int
    // ListTruncated 表示该节点返回的会话数达到 agent 的列举上限，历史可能不全。
    ListTruncated bool `gorm:"column:list_truncated"`
}

type UsageLease struct {
    Name      string    `gorm:"primaryKey;column:name"` // 固定 "collector"
    Owner     string    `gorm:"column:owner"`
    LeaseUntil *time.Time `gorm:"column:lease_until"` // nil 表示无人持有
}
```

`AcquireUsageLease(name, owner, until)` 用一条 `UPDATE ... WHERE name=? AND (lease_until IS NULL OR lease_until < now)` 抢占；`RenewUsageLease(name, owner, until)` 用 `WHERE name=? AND owner=?` 续租。`ClaimSchedule` 的 WHERE 不允许持有者自己续租，不能直接复用。TTL 取 `2 × 同步周期 + 单次扫描预算`，worker 每轮续租；fullScan 超过 TTL 时另一实例可能接手，upsert 幂等，最多浪费一轮扫描。

查询说明：

- 会话/项目/节点/天的聚合直接对 `usage_turns` 做 `GROUP BY`；个人规模（单用户、每天几十到几千轮）足够，不做物化视图。
- `usage_sessions` 只提供维度、标题、最近活动与「零轮次会话」，不缓存汇总，避免缓存漂移。核对时 OpenCode 会话级汇总与 `SUM(usage_turns)` 直接比较。

## 7. API

统一走现有登录与节点可见性鉴权；返回结构用具体 struct，不用 `map[string]any`。

### 7.1 `GET /api/usage/summary`

参数：`from`、`to`（RFC3339，必填）、`tz`（IANA，默认 UTC）、`node`、`project`、`engine`、`model`、`include_children`（默认 false）、`include_copied`（默认 false）、`group_by`（`day|hour|project|node|model|engine`，默认 `day`）。

返回：

```json
{
  "range": {"from": "...", "to": "...", "tz": "Asia/Shanghai"},
  "totals": {
    "turns": 128, "runtime_ms": 3290000, "sessions": 23,
    "input_tokens": 123456, "output_tokens": 23456,
    "reasoning_tokens": 0, "cache_read_tokens": 45678, "cache_write_tokens": 0,
    "cost_micros": 1234000, "cost_currency": "USD"
  },
  "buckets": [
    {"key": "2026-12-13", "turns": 12, "runtime_ms": 300000, "cost_micros": 120000, "cost_currency": "USD"}
  ],
  "known": {"tokens": true, "cost": true}
}
```

`known` 告诉前端哪些指标有值，决定显示数字还是「—」。`buckets.key` 随 `group_by` 变化（日期 / project_key / node_id / provider/model / engine）。出现多个币种时，`totals`/`buckets` 不用单一 `cost_micros`，改为 `costs: [{"currency":"USD","micros":1234000}]` 按币种并列，前端逐行显示、不换算。

### 7.2 `GET /api/usage/sessions`

参数同 summary，另加 `limit`、`offset`、`order=last_turn|runtime|cost`。

返回会话行：node_id、session_id、parent_id、project_key、title、engine、model、first_turn_at、last_turn_at、turn_count、runtime_ms、tokens、cost_micros、cost_currency、last_seen_at、未知字段标记。

### 7.3 `GET /api/usage/sessions/{nodeID}/{sessionID}`

会话头部 + 汇总 + **核对块**：

```json
{
  "session": {...},
  "totals": {...},
  "reported": {
    "cost_micros": 1234000, "cost_currency": "USD", "input_tokens": 123456,
    "output_tokens": 23456, "cache_read_tokens": 45678, "cache_write_tokens": 0
  },
  "diff": {"cost_micros": 0, "input_tokens": 0, "output_tokens": 0},
  "synced_at": "...", "last_seen_at": "..."
}
```

`reported` 为空表示该引擎不提供会话级汇总，`diff` 为 null。

### 7.4 `GET /api/usage/sessions/{nodeID}/{sessionID}/turns`

按 `started_at` 升序分页（`limit`、`cursor`），返回轮次明细：turn_id、message_id、prompt_message_id、prompt_at、started_at、completed_at、duration_ms、model、tokens、cost、finish、outcome。

「对话耗时」不单独建接口：前端按 `prompt_message_id` 分组把 `duration_ms` 求和即可；`prompt_message_id` 为空时按单轮展示，不硬凑成对话。

### 7.5 `GET /api/usage/status`

每节点：在线、最近同步开始/结束、会话数、失败数、是否列举被截断、最近错误；全局：当前租约持有者（`owner` / `until`）、同步周期、最早/最新数据时间。

worker 在空闲期也按 `TTL/3` 续租（keepalive），所以正常运行时 `leader` 始终有值；租约过期未续时显示「空闲」，代表当前没有实例在采集。

### 7.6 `POST /api/usage/verify`

请求 `{"node_id":"...","session_id":"...","repair": false}`。

行为：**不经过 `session.list`**（它只返回顶层会话），直接对该会话调用 `session.messages` 翻页重算，因此父会话和子会话都能核对；元数据沿用本地 `usage_sessions`，缺失时跳过元数据只核对轮次。为避免撞上控制面默认 30s 节点超时，单次核对默认只翻 20 页（可用 `pages` 覆盖），达到上限就返回 `truncated: true`，由用户再点一次或交接给后台：

```json
{
  "source_turns": 12,
  "stored_turns": 12,
  "truncated": false,
  "missing": ["msg_x"],
  "extra": [],
  "mismatched": [{"turn_id": "msg_y", "field": "duration_ms", "stored": 1000, "source": 1200}],
  "reported": {...},
  "computed": {...},
  "repaired": false
}
```

- `repair=true` 只 upsert `missing` 与 `mismatched`。
- `extra`（本地有、源没有）**永不删除**：会话删除、压缩、revert 都会造成源端不再返回，而「会话删除不删历史」是既有口径。响应里只报告，界面提示「源端已不可见，保留本地历史」。
- 会话级对账只在 `reported` 存在时比较；子代理的用量若已被父会话的 `reported cost/tokens` 包含，则 `SUM(顶层 usage_turns)` 会小于 `reported`，第 2 层对账对含子代理的会话只做告警、不判定为错误（文档 §9 已注明）。

## 8. 展示

### 8.1 浏览器控制台

新增「使用量」入口（`AppRoute` 加 `usage`，`consoleRoutes.usage = "/usage"`，侧栏放在「项目」之后、「定时任务」之前）。

```text
┌ 使用量 ───────────────────────────────────────────────┐
│ [今天] [7天] [30天] [自定义]  节点▾ 项目▾ 引擎▾ 模型▾ │
├───────────────────────────────────────────────────────┤
│ 累计运行 3h42m    模型轮次 128    会话 23   成本 $1.23 │
│ tokens 输入 123k / 输出 23k / 缓存读 46k              │
├───────────────────────────────────────────────────────┤
│ 每日运行时长（SVG 柱状）                              │
│ ▁▂▄▆█▅▃▂  …                                          │
├───────────────────────────────────────────────────────┤
│ 按项目 / 按节点 / 按模型（切换）                      │
│ 项目A   2h10m   64轮   $0.80   →                      │
│ 项目B   1h32m   64轮   $0.43   →                      │
├───────────────────────────────────────────────────────┤
│ 会话列表                                              │
│ 项目  会话标题  节点  轮次  运行时长  tokens  成本  最后活动│
│ ...                                          → 详情   │
└───────────────────────────────────────────────────────┘
```

- 图表不引新依赖：用现有 CSS + 内联 SVG 画柱状/折线；移动端用已装的 `react-native-svg`。
- 会话详情：汇总卡片 + 核对块 + 轮次表（开始时间、时长、模型、tokens、成本、结果）。点「重新核对」调用 `/verify`。
- 项目详情页可增加「使用量」小节，复用同一 API。
- 数据状态：页脚显示「数据截至 HH:MM · 2/3 节点在线」，点击进入 `/usage/status` 式抽屉。

### 8.2 移动端

移动端是一等公民，v1 必须可用：

```text
┌ 使用量 ───────────────┐
│ [今天] [7天] [30天]   │
│ 3h42m   128轮次   $1.23│
│ 输入123k 输出23k      │
│ 项目                  │
│ 项目A  2h10m  $0.80 → │
│ 项目B  1h32m  $0.43 → │
│ 最近会话              │
│ ...                 → │
└───────────────────────┘
```

- 路由：`app/usage.tsx`、`app/usage/[node]/[session].tsx`；菜单入口。
- 只读；复用 `@lework/api` 的新函数与共享类型。
- 会话详情显示轮次列表和「核对」结果；不在移动端做修复操作（修复只在网页/CLI）。

### 8.3 CLI（可选但便宜）

`lework ctl usage status`、`lework ctl usage verify --node <id> --session <id> [--repair]`。沿用 `backend/cmd/lework/ctl.go` 的客户端模式，用于排障与脚本核对。

## 9. 核对与自检

分四层，互相独立：

1. **不变量（代码内）**：`duration_ms >= 0`、`completed_at >= started_at`、`turns` 主键唯一；写入时校验，测试覆盖。
2. **会话级对账（持续）**：每次同步把 OpenCode 会话级 `cost/tokens` 存进 `usage_sessions.reported_*`；查询详情时与 `SUM(usage_turns.*)` 比较，差异非零就在界面标出「差异」并计入状态页计数。OpenCode 不提供会话级汇总的引擎不参与此项，界面显示「该引擎不支持对账」。若 `usage_sessions` 有子代理会话，父会话的 `reported` 可能已包含子代理用量，此时差异只告警、不判定为错误。
3. **按需重算（主动）**：`POST /api/usage/verify` 现场拉源数据重算，报告缺失、多余、字段不一致；`repair` 可修复。界面上每个会话详情都有「重新核对」。
4. **覆盖率检查（状态页）**：节点在线但 `usage_sync_states.last_finished_at` 过旧、或 `sessions_failed > 0`、或 `session.list` 数量与本地 `last_seen_at` 在窗口内的会话数偏差过大，都显示告警。

已知边界（不伪造）：

- 控制面离线期间完成、且之后没有被再次更新的会话，首次上线后仍会补；但**已删除会话**无法补，只能保留本地历史。
- 老 agent 忽略 `all=true`，最多列举 100 个会话；此时 `usage_sync_states.list_truncated=true`，状态页提示「历史仅最近 100 个会话」，不假装完整。
- OpenCode 会话级汇总的字段形状需在实现时用真实节点验证；若不存在，第 2 层降级为「仅按需重算」。
- fork 边界消息若在翻页上限之外（极长会话），无法判定哪些轮次是复制的；此时按「非复制」入库，可能让该项目累计偏高，状态页不告警。
- 并发会话、父子会话：默认只汇总顶层会话；勾选「包含子代理」时单独展示，且不并入项目累计。

## 10. 非目标

- 不做计费、配额、账单、发票；不做汇率换算（多币种按币种分组展示，不合并成一个数）；
- 不做组织/RBAC/部门维度（P2 明确不做）；
- 不存消息正文、prompt 文本、diff、工具输出；
- 不做跨会话的墙钟并集；
- 不复制 OpenCode 的审批/中断状态；指标库只读，控制操作仍以 OpenCode 为准；
- 事件只做同步触发，不从事件时间戳推算任何指标。

## 11. 配置与运维

- `--usage-sync-interval`（C 的周期，默认 `5m`，0 表示关闭周期扫描；关闭后只剩 B，控制面重启期间的数据不会补）；
- `--usage-nudge-debounce`（B 的合并窗口，默认 `2s`，0 表示关闭事件加速）；
- `--usage-sync-pages`（单会话单轮最大翻页数，默认 200）；
- `--usage-verify-pages`（`/verify` 单次翻页上限，默认 20，避免超过节点 30s 超时）；
- 采集器启动即跑一轮 fullScan，之后按周期 + 事件触发；周期 tick 同时续租（TTL 大于周期，空闲也不掉租约）；
- `agent` 侧 `session.list` 新增 `all` 参数（默认 false 保持兼容）：true 时把 `maxSessionPages` 提到 100，并在返回里带 `truncated`，采集器据此写 `usage_sync_states.list_truncated`；
- DB 增长：每轮次一行，个人规模可长期保留；提供可选的 `--usage-retention`（默认不清理），后续需要再加；
- 日志：每轮记录节点数、会话数、新增轮次、耗时；错误按节点聚合，不打消息正文；
- 真实 OpenCode 的 `session.list` 在无 `directory` 时聚合全部引擎（现有 handler 已这样），采集器沿用。

## 12. 测试

- `agentd/opencode`：`Message.UnmarshalJSON` 覆盖 `time/cost/tokens/model`；缺失字段保持 nil。
- Codex/DSH 适配器：有 `Turn` 时间时只给 Turn 最后一条 `agentMessage` 填 `TurnID` 与 `Time`，同 Turn 其他 item 为空；无 token 时保持 nil。
- `controlplane/usage` 单元测试（假 `RequestRouter`）：
  - 首次全量、二次增量不重复；
  - 最新页重读能补上「上次未 completed」的轮次；
  - 失败/中断轮次不入账；
  - 子会话标记且默认不参与聚合；
  - prompt 配对：页首 assistant 用 `last_prompt_*` 兜底、找不到时为 NULL；
  - Codex 一个 Turn 只产生一行，多 item 不重复计时；
  - fork 边界前轮次标 `copied` 且默认排除；
  - watermark 与翻页上限；
  - 租约：抢占、持有者续租、过期被接手；周期 tick 不掉租约。
- 聚合测试：按项目/节点/天/tz 分桶，`NULL` token 不计 0。
- API 测试：鉴权只返回可见节点；非法时间范围 400；`verify` 的 missing/extra/mismatch/repair/truncated，以及子会话核对不走 `session.list`。
- 集成测试（可选）：真实 OpenCode 跑一轮 prompt，采集后断言 `SUM(turn.cost) == session.cost`（若字段存在）。
- 前端：summary 渲染「—」、核对差异徽标、移动端路由 smoke。

## 13. 实施切片

1. **数据面**：`Message/Session` 新字段 + 适配器 + 单测。
2. **存储**：四张表 + `store/usage.go` 读写 + 聚合查询 + 租约 + 测试。
3. **采集 C**：`usage.Collector` + 租约 + 增量同步 + 单测；接入 `controlplane.go`。
4. **采集 B**：Hub 订阅 + nudge 队列 + 去抖 + 单会话同步；与 C 共用 `syncSession`。
5. **API**：6 个端点 + 鉴权 + 测试。
6. **网页**：`/usage` 页、侧栏入口、详情、核对、状态。
7. **移动端**：`/usage` 与详情页。
8. **核对**：`verify` 端点/按钮、CLI（可选）、状态告警。

每步可独立合并；1–4 完成后即有用数据，5–6 只是展示。

## 14. 待验证

- OpenCode 会话级 `cost/tokens` 是否为整会话累计（I0 只看到创建响应样本）；
- Codex app-server 是否有可用的 token/cost 上报；
- DSH 记录是否带时间戳；
- `session.children` 在三个引擎上的行为是否一致；
- fork 是否复用原 message ID（复用则同一 ID 会出现在两个会话，主键已带 `session_id` 可避免覆盖，但 `copied` 判定仍需真实样本验证）；
- 各引擎终止事件是否都带 `session_id`（已知 DSH 不带）、以及事件到达时 assistant 消息是否已经带 `completed`（决定 B 的去抖与重试是否足够）；
- 5m fullScan + 高峰 nudge 在几十个活跃会话下的节点负载（用真实节点压一轮）。
