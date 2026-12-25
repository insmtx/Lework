# 统一事件耗时设计

- 日期：2026-12-16
- 状态：已实现（已合入 main）
- 关联：`docs/design/2026-12-13-usage-runtime-stats-design.md`、`docs/design/2026-11-30-lework-codex-dual-engine-design.md`、`docs/opencode/06-会话与消息模型.md`
- 范围：节点 agent（OpenCode / Pi / DSH / Codex）、控制面、Web 控制台、移动端；不改各引擎本体

## 1. 背景与目标

当前只有轮次级耗时可用：`usage` 采集器从 assistant message 的 `time.created/completed` 派生 `usage_turns.duration_ms`。工具调用耗时只在部分引擎、部分视图里显示，思考耗时完全丢失，读/写/命令等分类没有耗时统计，也没有统一的事件耗时协议。

目标：

1. 用一套跨引擎的时序契约，统一表达工具调用、思考、读、写、搜索、命令、模型轮次等事件的耗时。
2. 历史消息（`session.messages`）和实时事件（SSE）使用同一结构、同一口径。
3. Web 控制台与移动端使用同一个耗时的计算和展示规则，不在页面里做引擎兼容。
4. 数据缺失时明确显示“耗时未知”，不猜、不补 0。
5. 为后续跨会话、项目、时间范围的耗时统计打基础，但第一阶段不引入控制面会话状态副本。

非目标：

- 不把 token 级 delta 事件做成持久化 span。
- 不在控制面复制会话/消息状态，不改变“引擎是会话事实唯一来源”的边界。
- 不统计墙钟并集；不同层级耗时存在包含关系（轮次包含工具和思考），汇总规则必须分维度，不能直接相加。
- 不追踪用户离开后的空闲时间。
- 第一阶段不做跨会话历史趋势/离线统计表。

## 2. 现状与问题

| 组件 | 现状 | 问题 |
|---|---|---|
| `agentd/opencode/types.go` | `Message.Time` 已投影；`ContentPart` 只有 `Type/Text/Tool/CallID/Name/ID/State` | reasoning/tool part 上的时间字段在解码再编码时被丢弃 |
| `agentd/pi/adapter.go` | 工具 `state.time.start/end` 来自消息 timestamp；消息时间只填 `Created` | reasoning 无时间；实时事件只有 `session.tool.called/progress`，没有完整结束语义 |
| `agentd/dsh/adapter.go` | 分页记录有 `wireEvent.Time` 与 `streamRecord.Time/Time0`；`toolState` 无时间；reasoning 块被忽略 | 现有时间字段未用于工具/思考；历史缺少 reasoning part |
| `agentd/codex/adapter.go` | Turn 有秒级起止；`ItemEvent` 有 `StartedAtMs/CompletedAtMs`；`ThreadItem.DurationMs` 只放进 `state.durationMs`；reasoning item 跳过 | 单位不统一；前端不读 `durationMs`；思考内容与时间缺失 |
| `agentd/opencode/types.go` `Event` / `protocol.Event` | 事件信封只有 `SessionID/Type/Data`；`protocol.Event.Time` 是转发到达时间 | 实时事件没有结构化的开始/结束/耗时字段 |
| `frontend/packages/tool-view` | `toolDuration` 读 `state.time.start/end`；只在 shell/subagent 视图展示；卡片头部只显示运行中耗时 | 各工具展示不一致；不同引擎读取路径不一致 |
| `frontend/packages/control-ui`、移动端 | `ReasoningCard` 只展示文本；工具卡片各自读取 `state.time` | 思考无耗时；完成后的普通工具卡片无耗时 |
| 渲染/事件协议 | `backend/pkg/messaging/event.go` 定义了 `ToolCallResultPayload.ElapsedMS`，前端 reducer 有回退读取，但当前 session 事件链路没有生产者 | 字段存在但不可用，实际链路靠引擎原始字段 |

## 3. 方案比较

### A. 前端统一计算

各前端根据 `session.messages` 中的 `state.time`、`durationMs`、事件到达时间自行兼容。

- 优点：改动小。
- 问题：口径散落在 Web/移动端；后端已经丢掉 reasoning time；不同引擎字段命名/单位不同；实时事件无法稳定得到开始时间；无法支撑后续统计。
- 结论：不采用。

### B. Agentd 统一归一化时序契约（采用）

四个引擎在 agentd 适配层把原始时间提取为统一 `timing`，历史消息 part 和实时事件都携带；控制面透传；前端只消费统一字段。

- 优点：一次解决多引擎、实时与历史、Web 与移动端；时序事实仍附着在会话消息/引擎事件上，不新增控制面运行状态。
- 代价：需要扩展共享协议类型，补齐四个引擎的历史适配和实时事件配对；需要集中式归一化器。
- 结论：采用。

### C. 控制面把每条事件落成 span 表

事件到达控制面时记录开始/结束并持久化。

- 优点：可以实时查询任意事件。
- 问题：事件本身不重放、会丢；控制面会持有会话运行状态，违背现有边界；与引擎历史重复并产生两套真相。
- 结论：不采用。跨会话历史统计改用 `usage` 的派生只读指标模式（见 §8）。

## 4. 口径定义

### 4.1 事件类型

| `Kind` | 含义 | 起止来源 |
|---|---|---|
| `execution` | 一次会话执行 | `session.execution.started` → `succeeded/failed/interrupted` |
| `turn` / `step` | 模型轮次 | assistant message `time.created` → `time.completed`；实时事件以 step started/ended 或执行事件配对 |
| `tool` | 单次工具调用 | 工具 part 时间 / `session.tool.called` → `success/failed` |
| `reasoning` | 一段思考 | reasoning part 时间 / `session.reasoning.started` → `ended` |
| `text` | 一段文本输出 | text part 时间 / `session.text.started` → `ended`；无时间则省略 |
| `approval` | 等待审批 | `approval.requested` / `permission.asked` → resolved/决策 |
| `question` | 等待用户回答 | `question.asked` → `answered` |

本阶段范围约定（P0/P1）：必须落地并验收 `execution`、`turn`、`tool`（含 read/write/edit/shell/search/agent 分类）、`reasoning`、`text`；`step` 在引擎确有独立 step 事件且带稳定 id 时配对，否则不强行造。`approval`、`question` 在契约枚举中保留，归一化器按通用键规则可以配对，但不纳入本阶段的引擎 fixture、验收和 UI 范围；后续启用时不改契约字段。

工具分类 `Category` 由后端统一映射，前端不再判断：

| `Category` | 工具名示例 |
|---|---|
| `read` | `read`、`read_file`、`Read` |
| `write` | `write`、`write_file`、`Write` |
| `edit` | `edit`、`patch`、`apply_patch`、`fileChange` |
| `shell` | `bash`、`shell`、`commandExecution` |
| `search` | `grep`、`glob`、`websearch`、`webfetch` |
| `agent` | `task`、`subagent`、`skill` |
| `other` | 其他/未知工具 |

### 4.2 耗时口径

- 引擎可能只提供显式 `DurationMS`（如 Codex `durationMs`）而没有起止时间：契约允许这种 duration-only span，保留 `DurationMS`、省略 `StartedAt/CompletedAt`。前端只能直接显示该时长，不能做运行中增长。
- 没有显式 `DurationMS` 时，只有 `StartedAt/CompletedAt` 都是有效毫秒时间且 `CompletedAt >= StartedAt` 才计算 `DurationMS = CompletedAt - StartedAt`。
- 优先使用引擎提供的原始时间或显式时长（`Source: "engine"`）；引擎没提供时，用 agentd 在本地观察到的事件到达时间配对（`Source: "derived"`）。
- 控制面接收时间或浏览器时间不能作为 `StartedAt/CompletedAt` 的来源。
- 任一端缺失、负时长或事件流中断无法闭环时，`DurationMS` 留空，`Status` 标为 `interrupted` 或保持 `running` 语义，界面显示“耗时未知”。
- 时间统一为 Unix 毫秒（UTC 计算，展示用本地时区）。

### 4.3 分层汇总约束

轮次耗时包含内部工具和思考耗时，`tool` + `reasoning` 求和不能等同于 `turn`。因此：

- UI 单条展示只显示各自 span 的耗时。
- 会话/项目汇总必须按 `Kind` / `Category` 分别累计，同时标出包含关系；不要把不同层级直接相加成“总耗时”。
- 与用户选定的“会话累计运行时长”继续使用 `usage_turns` 的口径，事件耗时是附加维度，不替代现有指标。

## 5. 共享契约

### 5.1 Go 共享类型

在 `backend/pkg/messaging/timing.go` 定义，供 agentd、protocol、控制面事件和引擎投影使用：

```go
type TimingKind string

const (
    TimingKindExecution TimingKind = "execution"
    TimingKindTurn      TimingKind = "turn"
    TimingKindStep      TimingKind = "step"
    TimingKindTool      TimingKind = "tool"
    TimingKindReasoning TimingKind = "reasoning"
    TimingKindText      TimingKind = "text"
    TimingKindApproval  TimingKind = "approval"
    TimingKindQuestion  TimingKind = "question"
)

type TimingSource string

const (
    TimingSourceEngine  TimingSource = "engine"
    TimingSourceDerived TimingSource = "derived"
)

type EventTiming struct {
    Kind       TimingKind   `json:"kind"`
    ID         string       `json:"id,omitempty"`
    ParentID   string       `json:"parent_id,omitempty"`
    Category   string       `json:"category,omitempty"`
    StartedAt  int64        `json:"started_at,omitempty"`
    CompletedAt int64       `json:"completed_at,omitempty"`
    DurationMS int64        `json:"duration_ms,omitempty"`
    Status     string       `json:"status,omitempty"`
    Source     TimingSource `json:"source,omitempty"`
}
```

字段约束：

- `ID` 用于同父级下唯一定位：tool 用 call id，reasoning/text 用 `assistantMessageID:kind:ordinal`，turn/step 用 message id，execution 用 session id，approval/question 用 request id。
- `ordinal` 固定为「同类 part 在该 assistant message 内的 0 起始顺序号」，reasoning 与 text 分开计数；引擎事件自带的 ordinal 若语义不同，由 adapter 归一化到该约定。历史投影和实时事件必须产出相同 ID，测试用同一消息的 fixture 校验两边对齐。
- `ParentID` 填所属 assistant message id 或 turn id，用于前端归组和未来汇总；无法确定时省略。
- `Status` 取值 `running | completed | failed | interrupted | unknown`；工具状态沿现有 `completed/error` 语义映射到 `completed/failed`。
- 不加 `map[string]any` 之类的通用扩展字段；未来新增字段走显式结构体演化。

### 5.2 消息 part

`backend/internal/agentd/opencode/types.go` 的 `ContentPart` 增加：

```go
Timing *messaging.EventTiming `json:"timing,omitempty"`
```

同时保留原有 `State` 不变，避免破坏现有工具卡片读取；`State` 中的原始时间是否保留由适配器决定，但前端不再直接依赖它计算耗时。`opencode.ContentPart` 反序列化时需要显式保留/读取引擎原始时间字段（见 §6），不能依赖结构体自动丢弃未知字段。

前端 `frontend/packages/api/src/types.ts` 的 `ContentPart` 增加对应 `timing?: EventTiming` 与 `EventTiming` 类型。

### 5.3 实时事件

- `opencode.Event` 增加 `Timing *messaging.EventTiming`（不写入原始 `Data` 也能被下游读取）。
- `protocol.Event` 增加 `Timing *messaging.EventTiming`，由 agentd 写帧时携带。
- 控制面 `event.Event` 增加同名 `Timing`，SSE 原样下发。
- 前端 `ControlEvent` / 移动端事件类型增加 `timing`；实时刷新仍按原有策略（结构性事件重取快照、delta 合并），耗时字段用于即时显示，快照中的 `ContentPart.Timing` 是最终权威值。

## 6. Agentd 时序归一化

### 6.1 组件职责

在 `backend/internal/agentd/engine` 增加单一时序归一化组件（如 `TimingNormalizer`），作为所有引擎事件流和消息投影的共同出口：

```text
引擎消息/事件
  → 引擎 adapter 提取原始时间/字段
  → TimingNormalizer 配对、校验、分类、计算
  → opencode.Message / opencode.Event（带 Timing）
  → runner → protocol → 控制面 → SSE / API
```

规则：

1. **消息投影**：各引擎 adapter 在构造 `ContentPart` 时填入 `Timing`；已有引擎时间统一转毫秒并校验。
2. **实时事件**：归一化器按 `(engine, session_id, kind, id)` 维护未结束 span：
   - 收到开始事件（`called` / `started`）记录开始时间；若事件载荷自带来时间，用引擎时间。
   - 收到 `progress/delta` 只更新状态，不改变开始时间。
   - 收到结束事件（`success/failed/ended`）计算时长并附在事件上，然后删除未结束记录。
   - 收到执行终态（`session.execution.succeeded/failed/interrupted`）时，仍未闭合的子 span 标 `interrupted`，保留已知时间；不伪造结束时间，无法算时长则 `DurationMS` 留空。
   - 同一会话运行超过窗口或节点重连时清理旧的未闭合状态，避免内存泄漏；重连后的历史由快照补齐。
3. **并发**：同一会话可以有多个并行工具和多个 reasoning ordinal；键必须包含 call id / ordinal，不能按会话只存一个开始时间。子代理是独立 session，自然隔离。
4. **单调性**：验证 `CompletedAt >= StartedAt`；时钟回拨或单位错误导致异常时丢弃 `DurationMS`，保留原始时间并记 debug 日志，不产出负数。
5. **兼容旧 agent**：旧 agent 不发 `timing` 时控制面和前端按字段缺失处理，不崩溃、不回退猜测；新 agent 发 `timing` 后前端统一使用。协议为 additive，不提升版本门禁。

### 6.2 各引擎适配

#### OpenCode

- 历史消息：`session.messages` 的 assistant content：
  - 保留并规范化 reasoning part 的 `time`（文档形状 `{created, completed}`）与 tool part 的原始时间（兼容文档中的 part 顶层 `time{created, ran, completed}` 与设计文档/现有前端使用的 `state.time{start, end}`）。
  - 在 `agentd/opencode` 包边界做一次归一化，输出 `Timing`；`State` 保持现有结构供工具视图渲染。
  - 缺失时间不填默认值；毫秒单位原样保留。
- 实时事件：
  - `session.execution.started/succeeded/failed/interrupted` 配对 execution。
  - `session.step.started/ended/failed` 配对 turn/step（若 OpenCode 实际提供 `started` 时间则用引擎时间）。
  - `session.tool.called` → `session.tool.success/failed` 按 `id` 配对 tool；`session.tool.progress` 只更新状态。
  - `session.reasoning.started/ended` 按 `(assistantMessageID, ordinal)` 配对 reasoning。
  - `session.text.started/ended` 按 `(assistantMessageID, ordinal)` 配对 text。
  - 事件载荷没有时间时，归一化器使用 agentd 收到事件的时间并标 `derived`。
- 必须用真实 fixture 固定 OpenCode v2.5.x 的时间嵌套形状后再定 `opencode` 适配器的解析分支，避免把兼容逻辑散落在前端。

#### Pi

- 历史消息：`piMessage.Timestamp`（毫秒）作为消息 created；工具 `state.time.start/end` 保留并映射为 `Timing`；`toolResult` 找不到对应 toolCall 时按 standalone part 处理，不伪造开始时间。
- 实时事件：`tool_execution_start` → `tool_execution_end` 按 toolCallID 配对；`agent_start/agent_end` 配对 execution。
- reasoning：历史 thinking block 当前没有时间，保持未知；若 Pi 的 `message_update` 提供 thinking start/delta/end，则映射为 `session.reasoning.*` 并用归一化器配对，否则不显示时长。

#### DSH

- 历史消息：分页记录事件信封有 `Time`（毫秒），`streamRecord` 有 `Time/Time0`。
  - `tool/call` 记录调用时间，`tool/result` 记录结束时间，按 callID 配对写入工具 part 的 `Timing`；缺少任一端时留空。
  - assistant message 的 `Created` 继续用 `earliestStreamTime`，`Completed` 用事件时间；消息内 reasoning 块不再被 `contentBlock` 丢弃，保留为 reasoning part，并尽可能使用 stream 记录时间或事件时间；无法确定时留空。
- 实时事件：`follow` 事件若线包含 `time` 则补充解析并作为引擎时间；没有时用 agentd 观察时间 `derived`。`tool/call` 与 `tool/result` 按调用 ID 配对，`assistant/message` 作为快照对齐。
- 注意 DSH 时间单位需在 fixture 中确认（秒/毫秒），adapter 统一转毫秒。

#### Codex

- 历史消息：`Turn.StartedAt/CompletedAt` 是秒，统一转毫秒后写入消息 `Time`；`ThreadItem.DurationMs` 写入工具 `Timing.DurationMS`，若同时能拿到 item 起止时间则填 `StartedAt/CompletedAt`；只有 `DurationMs` 时 `StartedAt/CompletedAt` 可省略，但保留时长。
- reasoning item 映射为 reasoning part（当前跳过）：文本取 `summary/content`，时间能取到则填 `Timing`，取不到留空。
- fileChange/item 变更映射归入 `write`/`edit` 分类（按现有工具卡片需要提供最小 state，不改变 P0 范围）。
- 实时事件：`item/started` 与 `item/completed` 自带 `StartedAtMs/CompletedAtMs`，按 item id 配对工具/思考/文本 item；`turn/started/completed` 配对 turn；没有可用时间时标 `derived` 或留空。

### 6.3 工具分类映射

在共享归一化组件或 `backend/pkg/messaging` 提供唯一映射函数，按工具名/引擎 item type 输出 `Category`；四个引擎共用。新增工具只改这一处映射。

## 7. 前端展示

### 7.1 统一读取与格式化

- `@lework/api` 导出 `EventTiming` 类型、格式化辅助（`formatTimingDuration`）和 `timing` 选择逻辑；Web 与移动端共用。
- `frontend/packages/tool-view` 的 `toolDuration` 改为只读 `part.timing`（不再各自解析 `state.time`）；保留 `rawToolState` 供排查。
- 工具卡片头部统一显示状态与耗时：
  - 运行中：`StartedAt` 存在时用 `LiveDuration` 实时增长。
  - 已完成：显示 `DurationMS`；缺失时显示未知或省略（不显示 0ms）。
  - shell/subagent 里原先单独的 duration 字段移除或不再重复显示，避免双份。
- 思考卡片头部显示耗时（有 `timing` 时），移动端对应组件保持一致。
- 过程摘要（`activity.ts`）在次数之外展示各类累计耗时（read/write/edit/shell/search/thinking/agent），只累计已知时长并标注未知数量；不把轮次耗时混入。

### 7.2 实时与快照对齐

- SSE 事件的 `timing` 用于即时状态变化；结构性事件/快照刷新后，`session.messages` 里的 `ContentPart.Timing` 是权威值，存在时覆盖本地值。
- 快照里的 part 没有 `Timing` 时，如果当前前端会话状态里已有同一 `(session_id, kind, id)` 的实时 `derived` timing，则保留该值，避免运行中因快照刷新闪烁；重新打开会话后本地实时状态不存在，就显示“耗时未知”。这样不伪造持久数据，也保证刷新/重开不会出现比引擎历史更“确定”的数值。
- 老 agent 无 `timing`：卡片省略耗时，不显示错误或占位 0。

## 8. 长期统计（第二阶段，独立评审）

第一阶段完成后，若需要跨会话/项目/时间范围的耗时统计，沿用 `usage` 的派生模式，不做实时事件落库：

1. 在 `usage` 采集中从 `session.messages` 的 `ContentPart.Timing` 派生只读聚合，按 `(node_id, session_id, turn_id, kind, category)` 幂等写入（如 `usage_timing_rollups`），记录 `total_duration_ms`、`span_count`、`unknown_count`。
2. 沿用 `usage_turns` 的规则：UTC、fork 复制的 `copied` 标记、子代理默认排除、对账/校验接口、幂等 upsert。
3. 查询 API 在现有 usage API 基础上增加按 `Kind/Category` 的耗时明细；不改变会话消息读取接口。
4. 不保存 token 级 delta、进度事件或不完整 span；缺失时长只统计已知值并显式返回 unknown 数量。
5. 如果后续发现逐个 turn 的 rollup 无法满足需求，再评估是否增加 span 明细表；不在第一阶段预先建大表。

## 9. 实施拆分

1. **契约层（P0）**
   - `pkg/messaging/timing.go` 类型、分类映射与校验函数；测试覆盖毫秒/秒换算、缺失字段、负时长、JSON 往返。
   - `opencode.ContentPart`/`Event`、`protocol.Event`、控制面 `event.Event`、TS `ContentPart/ControlEvent` 增加 `timing` 字段；round-trip 测试确保字段不丢。
   - 提取真实 OpenCode fixture 固化时间字段嵌套形状。
2. **Agentd 归一化器（P0）**
   - `TimingNormalizer` 状态机：并行工具/多 ordinal、开始/结束配对、执行终态关闭、窗口清理；单测覆盖乱序、缺结束、时钟异常、子代理隔离。
   - OpenCode 历史投影与实时事件接入；runner 把 `Timing` 写入 `protocol.Event`。
3. **前端统一展示（P1）**
   - `@lework/api` 类型与格式化、`tool-view` 统一读取、Web/移动端工具卡片与思考卡片、activity 汇总；组件测试覆盖有/无 timing、运行中/完成/失败。
4. **其余引擎（P1）**
   - Pi → DSH → Codex 依次接入；每引擎补 fixture 和 adapter 单测，缺时间路径必须测。
5. **派生统计（P2，不纳入本次实施计划）**
   - 按 §8 单独出实施计划并另行确认；本次只交付 P0–P1 的契约、归一化、四引擎接入和前端统一展示。

## 10. 验收标准

- OpenCode、Pi、DSH、Codex 的历史消息中，工具和思考 part 在引擎提供时间时都带统一 `timing`；Codex 的 duration-only span 保留 `DurationMS` 且不强求起止时间；不提供时为空，不出现伪造 0。
- 实时工具/思考事件带着同一 `EventTiming`，运行中显示增长，结束后与历史快照一致。
- Web 控制台和移动端对同一会话、同一事件的耗时展示一致，且所有工具类型（含 read/write/edit）在卡片头部均可显示耗时。
- 分类汇总（读/写/编辑/命令/搜索/思考）按 `Category/Kind` 正确聚合，不把轮次和工具时长相加。
- 控制面不新增会话运行状态表/状态机；OpenCode 本体不改；旧 agent 仍可工作。
- 测试覆盖：共享契约往返、归一化状态机、四引擎 fixture、前端展示、SSE/API 透传。

## 11. 风险与待确认

- **OpenCode 时间嵌套形态**：文档示例与现有前端读取路径存在差异（part 顶层 `time` 与 `state.time`），实现前必须用当前版本真实响应 fixture 确认；确认结果只影响 `agentd/opencode` 适配器内部解析，不影响共享契约和前端。
- **DSH 时间单位/字段**：分页记录和 follow 线的 `time` 是否稳定存在、是秒还是毫秒需 fixture 确认。
- **Codex 思考时间**：历史 `ThreadItem` 可能没有 reasoning 起止时间，只能利用实时 item 事件或留空；不把缺失补成推算值。
- **旧客户端兼容**：新增字段为 additive；需要确保控制面/前端对老 agent 不含 `timing` 的响应正常降级。
- **层级重复**：汇总时严禁把 `turn` 与内部 `tool/reasoning` 相加；需在测试和 API 字段命名上明确区分。
