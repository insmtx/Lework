# 项目定时计划设计

- 日期：2026-11-30
- 范围：`backend/internal/controlplane/**`、`backend/internal/controlplane/push`、`frontend/packages/api`、`frontend/packages/control-ui`、`frontend/apps/mobile`
- 决策者：产品（已确认方向：方案 A）
- 状态：已确认

## 1. 意图与背景

用户需要一个**挂在项目上的定时计划**：到点让 agent 在某个项目里跑一段 prompt。典型场景：

- 日记项目：每天 21:00 检查今天是否已提交日记，没提交就提醒我补。
- 其他项目：定时跑检查、汇总、例行任务。

`2026-11-30-pc-controlplane-first-design.md` 已明确：旧 `/v1` 自动化不迁移，PC 先移除自动化 UI，后续重新加在**项目/工作区**里。本设计就是“后续重新加”的实现。

旧自动化（`backend/types/automation*.go` + `internal/service/automation_*`）不参与本次实现：它依赖组织、旧项目/任务、worker 投递链，接回来等于在控制面再养一套旧状态机。

## 2. 目标

1. 控制面项目页与移动端项目页都可以创建、编辑、启停、删除、立即运行定时计划。
2. 到点自动在项目所在的在线节点上跑计划里的 prompt。
3. 执行结果以推送通知到达用户：默认每次推送，正文取 agent 的最后一条回复。
4. 每个计划复用同一条会话，避免每天在项目里堆一个会话。
5. 多实例部署下同一个计划的一次触发只执行一次。
6. 项目、会话、执行状态仍以 OpenCode 为准；控制面只存“计划”和“触发记录”。

## 3. 非目标 / 反目标

非目标：

- 不迁移、不调用旧 `/v1` 自动化，不引入旧 `Automation` 类型。
- 不做任意 cron 表达式、不做固定间隔；本期只有“每天 / 每周几 + 时分”。
- 不做补跑：到点时节点离线、或控制面停机超过宽限期，就跳过本次。
- 移动端入口已并入本期：移动端项目页支持新建、编辑、启停、删除与立即运行。
- 不做计划执行历史页；只展示每个计划的最近一次触发。
- 不支持计划携带附件、选择引擎；使用节点默认引擎。
- 不在控制面缓存消息或复制执行状态。

反目标（做到这些算失败）：

- 出现第二套“自动化模块”，脱离项目单独存在。
- 控制面维护一份与会话并行的执行状态机。
- 多实例下同一分钟发了两条相同 prompt。
- 运行失败时静默：没有记录，也没有通知。

## 4. 约束

- 控制面只通过现有 `node.Router` 调 agent，不直连 OpenCode。
- 库代码不得 `panic`、不得 `os.Exit`、不得依赖 `lifecycle`。
- 业务数据不以 `map[string]interface{}` 跨层传递。
- 新表由 `store.migrateControlPlane` 的 AutoMigrate 建；不涉及删列/改名。
- 日志不得出现 prompt 正文、agent 回复正文、节点凭证。
- 计划所属账号必须仍能访问目标节点，否则跳过。
- 目录只能落在节点的 `workspace_roots` / 项目 canonical 内，由 agent 的 `confineDirectory` 保证。

## 5. 方案

### A. 控制面原生调度器（已选）

- `store` 新增 `schedules`、`schedule_runs` 两张表。
- `internal/controlplane/schedule` 里放 ticker、租约领取、目标节点解析、建会话/发 prompt。
- 浏览器 API 新增 `/api/schedules`。
- `push.Notifier` 识别“计划会话”的完成事件，用 agent 回复生成推送正文，并按推送策略决定是否推。
- UI 放 `control-ui` 的 `ProjectView`；移动端放 `frontend/apps/mobile` 项目页，共用 `/api/schedules`。

选它的原因：复用现有节点路由、会话接口、推送设备与多实例基础设施；只新增“计划”这一种状态，不碰 OpenCode 的执行状态。

### B. 复活旧 `/v1` 自动化

能直接复用日历/间隔调度与执行记录，但依赖组织、旧项目/任务、worker 投递链，且旧自动化是独立企业模块。与“自动化放在项目里”的方向冲突。不选。

### C. 节点系统 crontab / 外部定时器调 CLI

控制面看不到计划状态，节点重装即丢，多实例防重、推送正文、项目/主节点解析都要另做一份。不选。

## 6. 数据模型

两张表都放控制面 store（`backend/internal/controlplane/store/schedules.go`），不放进 `backend/types`（那是旧业务模型）。

### 6.1 Schedule

```go
type Schedule struct {
    ID          string // 主键，服务端生成，如 sch_<uuid>
    UserID      string // 创建者；空串表示 local/admin 的共享命名空间
    ProjectKey  string // 控制面项目聚合键，见 handleListProjects
    Name        string // 推送标题与默认会话名
    Instruction string // 到点发送的 prompt 原文
    Timezone    string // IANA 时区，默认取浏览器时区

    Cadence    string // "daily" | "weekly"
    DaysOfWeek []int  `gorm:"serializer:json"` // weekly 用，0=周日
    Hour       int
    Minute     int

    Enabled bool

    NotifyMode    string // "always"（默认）| "keyword"
    NotifyKeyword string // keyword 模式下命中的关键词

    // 复用的会话与最近一次目标节点；节点变化或会话被删时重建
    NodeID    string
    SessionID string

    NextRunAt *time.Time `gorm:"index"`
    LastRunAt *time.Time

    LeaseOwner string
    LeaseUntil *time.Time

    CreatedAt time.Time
    UpdatedAt time.Time
}
```

### 6.2 ScheduleRun

只记录**一次触发尝试**，不记录执行生命周期：

```go
type ScheduleRun struct {
    ID            uint
    ScheduleID    string `gorm:"index;uniqueIndex:ux_schedule_run_occurrence,priority:1"`
    OccurrenceKey string `gorm:"uniqueIndex:ux_schedule_run_occurrence,priority:2"` // 计划时间戳或 manual-<uuid>
    Trigger       string // "scheduled" | "manual"
    UserID        string
    ProjectKey    string
    NodeID        string `gorm:"index:idx_schedule_run_session,priority:1"`
    SessionID     string `gorm:"index:idx_schedule_run_session,priority:2"`
    Directory     string
    Status        string // "pending" | "sent" | "failed" | "skipped"
    ErrorCode     string
    ErrorMsg      string
    ScheduledAt   time.Time
    CreatedAt     time.Time
}
```

`pending` 是“已领取、还没确认 prompt 入队”的中间态：解决“插入 run 后崩溃、还没发 prompt”的重试问题。`(schedule_id, occurrence_key)` 唯一，配合 `session.prompt` 的幂等键构成双重防重。执行中/完成状态仍然看会话与总览，本表不记录。

### 6.3 方法

- `CreateSchedule` / `UpdateScheduleFor(userID, schedule)` / `DeleteScheduleFor(userID, id)`（删除时先校验归属，命中后才删该计划的 run 记录，事务内完成；会话保留）
- `ListSchedulesFor(userID)` / `GetScheduleFor(userID, id)`
- `ListDueSchedules(now)`（enabled 且 `next_run_at <= now`、租约未占用）
- `ClaimSchedule(id, owner, until)`：条件更新 `lease_until`，返回是否领到
- `AdvanceSchedule(id, owner, next, lastRun)`：条件更新 `id + lease_owner`，返回 `(bool, error)`；租约被接手时返回 false 且不修改
- `ReleaseScheduleLease(id, owner)`
- `SetScheduleSession(id, nodeID, sessionID)`
- `ScheduleRunBySession(nodeID, sessionID)`：推送侧判断这条会话是否属于某个计划
- `UpsertScheduleRun`：按 `(schedule_id, occurrence_key)` 插入；已存在时返回已有行，不覆盖
- `GetScheduleRun(id)` / `MarkScheduleRun(id, status, errorCode, errorMsg)` / `SetScheduleRunSession(id, nodeID, sessionID, directory)`
- `ListLastRunsFor(scheduleIDs)`：列表页取每个计划的最近一次触发

## 7. 调度与执行

### 7.1 循环

控制面 `Run(ctx)` 里启动一个 goroutine（与 notifier、reconciler 并列）：

```text
每 30s:
  ListDueSchedules(now)
  对每条:
    ClaimSchedule(id, ownerID, now+10min)  // 领不到说明别的实例在做
    process(schedule)
    ReleaseScheduleLease
```

- `ownerID` 每进程随机生成；租约 10 分钟。单次 process 最多 4 次节点调用，每次受 `RequestTimeout`（默认 30s）约束，10 分钟足以覆盖；崩溃后最迟 10 分钟被其他实例接手。
- 30s ticker、10 分钟租约、5 分钟宽限期都是包内常量；测试用内部构造函数缩短。

### 7.2 process（按 run 状态推进）

1. 计算本次计划时间 `scheduledAt = schedule.NextRunAt`（UTC），`occurrenceKey = scheduledAt.Unix()`。
2. `UpsertScheduleRun` 拿到本次 run：
   - 已存在且 `sent` / `failed` / `skipped` → 本次已到终态，只补齐 `next_run_at` 推进后结束。
   - 不存在 → 新建 `pending`。
   - `pending` → 继续（可能是上次崩溃的重试）。
3. 若 `now - scheduledAt > grace(5min)`：`skipped / overdue`，推进，结束（不补跑）。
4. 沿用 run 里已经钉住的 `node_id / directory / session_id`；没有则解析目标节点（7.3），把结果写进 run。解析失败 → `skipped / no_target`，推进。
5. 准备会话（7.4）。失败 → `failed`，推送失败通知，推进。
6. 发 prompt，`idempotency_key = scheduleID + "/" + occurrenceKey`。成功 → `sent`；失败 → `failed` 并推送失败通知。
7. 更新 `last_run_at`、推进 `next_run_at`。

> 先落 run 再发 prompt，重试用同一份 `node/session/idempotency_key`：崩溃在“已入队、未标记 sent”之间时，第二次只会拿回原 admission，不会双发。目标一旦钉进 run，重试不会换节点/会话。

### 7.3 目标节点与目录

- 只看计划所属账号**可见且在线**的节点（心跳窗口由 `HeartbeatTimeout` 决定）。
- 优先用该账号在这个项目上的主节点偏好（`ProjectPreference.PrimaryNodeID`）。
- 项目 canonical 以 `project_index` 中该节点那一行为准；索引里没有时，对该批在线节点并发调一次 `project.list` 兜底。
- 主节点在线且有该项目就用它；否则取第一个在线且有该项目的节点（按节点名排序，保证稳定）。
- 没有任何在线节点有该项目 → `skipped / no_target`。

### 7.4 会话复用与“会话是否可用”

发文前用 `session.list {directory: canonical}` 复核一次，同时拿到会话是否存在和在跑状态（agent 已把 `time.busy > time.idle` 投影成 `Session.running`，不需要新协议）：

- 列表里有该会话且 `running == false` → 复用。
- 列表里没有（用户删了）、或 `running == true`（上一次还卡着，例如等审批）→ `session.create {directory: canonical}`，`session.rename` 成 `schedule.Name`，把新 node/session 写回 schedule 与 run。
- `session.list` 本身失败 → `failed`，不冒险换会话。

**在跑的会话另起一条**而不是跳过：计划的核心是“到点必须检查”，旧会话卡住时提醒不能丢；代价是这种情况下项目里会多一条会话。

prompt 发送失败不换会话重试（可能已经入队，换会话会变成两次执行）：记 `failed` 并推送失败通知；用户可点“立即运行”再试。

### 7.5 手动运行

`POST /api/schedules/{id}/run` 走同一套 process，`occurrenceKey = manual-<uuid>`，不改 `next_run_at`。同步执行并返回这次 run；失败用统一错误体返回。手动运行同样按推送策略发通知。

### 7.6 删除与改名

- 删除计划：事务内删除该计划的全部 `schedule_runs`，**保留已经创建的会话**（不删用户对话）。保留的会话之后按普通会话走通用完成通知；计划名不再出现在推送里。
- 改名：只改计划自身，不回写已有会话标题（会话标题是历史，不在后台悄悄改名）。
- 停用：保留 run 记录与会话，只是不再触发。

## 8. 推送

### 8.1 现状

`push.Notifier` 消费 JetStream 里的执行结束事件，对**所有**顶层会话发“执行完成 / 执行失败”通知，正文固定为“点开查看结果”。计划会话需要不同的正文与可选的静默。

### 8.2 设计

- 给 `Notifier` 增加两个可选回调（沿用 `Option` 模式）：
  - `WithScheduleSession(fn func(ctx, nodeID, sessionID) (name, notifyMode, keyword string, ok bool))`
  - `WithSessionReply(fn func(ctx, nodeID, sessionID) string)`
- 装配：`controlplane.New` 里把现在内联给 `api.New` 的 `node.NewRouter(...)` 提取成一个变量，同时交给浏览器 API 和通知器的回复读取回调；读取时带 5 秒超时。
- 取回复：调 `session.messages {limit: 10}`，取最后一条 `role == "assistant"` 的 `text` part 拼接；空串按“取不到”处理。
- 收到 `session.execution.succeeded` 且该会话属于计划时：
  - 取最后一条 assistant 消息的文本 part，截断到约 120 字符。
  - 正文 = 回复摘要；取不到时退回“点开查看结果”。
  - 标题 = `执行完成 · <计划名>`。
  - `NotifyMode == keyword` 且回复不含关键词 → **不推**。
  - 其他情况（always、取回复失败、关键词模式取不到回复）→ **推**，保证“每次都推是底线”。
  - 不再发通用完成通知，避免同一事件两条推送。
- `session.execution.failed` 属于计划会话时照常推送，正文保留错误提示。
- 子会话完成仍按现有规则不推。
- 驳回/提问/表单类推送不变：计划会话里 agent 需要审批或提问时，用户仍会收到。

调度器侧的失败（建会话、`session.list` 复核、发 prompt）不产生执行结束事件，由调度器直接推送：

- 新增 `Notifier.NotifyScheduleFailure(ctx, nodeID, name, message)`：标题 `计划执行失败 · <计划名>`，正文是截断后的错误文本，发往该节点成员设备。
- `skipped`（过期、无在线节点）不推送，只在项目页的“最近一次触发”里显示原因。
- `no_target` 没有节点可定位设备，也只能靠项目页展示。

推送正文是用户数据或错误信息，只进推送，不写日志、不落库；错误文本在入库/推送前去掉 prompt 正文和回复正文。设备范围沿用现有的“事件节点成员”。

## 9. API

全部挂在现有鉴权中间件下，按 `principal.UserID` 隔离（空串 = local/admin 共享命名空间，与偏好一致）。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/schedules` | 我的计划列表，带 `last_run` |
| POST | `/api/schedules` | 创建；校验项目可见 |
| PATCH | `/api/schedules/{id}` | 修改；时间类字段变化时重算 `next_run_at` |
| DELETE | `/api/schedules/{id}` | 删除 |
| POST | `/api/schedules/{id}/run` | 立即运行一次 |

请求/响应结构：

```json
{
  "id": "sch_x",
  "project_key": "…",
  "name": "日记检查",
  "instruction": "检查今天的日记是否已提交；没提交就提醒我补。",
  "timezone": "Asia/Shanghai",
  "cadence": "daily",
  "days_of_week": [],
  "hour": 21,
  "minute": 0,
  "enabled": true,
  "notify_mode": "always",
  "notify_keyword": "",
  "next_run_at": "2026-11-30T13:00:00Z",
  "last_run": {
    "status": "sent",
    "at": "2026-11-29T13:00:02Z",
    "node_id": "node_1",
    "session_id": "ses_1",
    "error": ""
  }
}
```

校验：

- `name` 去空白后非空、`instruction` 去空白后非空。
- `cadence` 只能是 daily/weekly；weekly 至少一天；`hour` 0–23、`minute` 0–59。
- `timezone` 必须能被 `time.LoadLocation` 解析。
- `notify_mode` 只能是 always/keyword；keyword 模式关键词非空。
- 创建时项目 key 必须在该账号可见的项目索引里；否则 404（与设置主节点一致，不泄漏别人节点上的项目）。
- 不属于自己的计划一律 404，不用 403。

## 10. 下一次时间

- 在计划时区里按“本地时:分”构造候选时间，再转 UTC 存 `next_run_at`。
- daily：今天该时刻已过则明天。
- weekly：从候选星期里找下一个；当天该时刻已过则跳过当天。
- 停用再启用、修改频率/时间/时区 → 从 `now` 重算。
- 每次触发后从本次 `scheduledAt` 之后重算，避免 DST 或停机导致重复。

## 11. UI

### 11.1 项目页

`ProjectView` 在输入框下方、会话列表上方加“定时计划”区块：

```text
定时计划                                    ＋ 新建
────────────────────────────────────────────
日记检查   每天 21:00   已启用   昨天 21:00 已触发
                                   立即运行  编辑  删除
```

- 行内展示：名称、频率与时间、启停开关、最近一次触发的状态与时间。
  - `sent` 显示“已触发”；`failed` 显示“失败”并展示简短原因；`skipped` 显示“已跳过”并说明原因（过期 / 无在线节点）。
  - 触发记录只用于展示，不冒充执行状态；会话是否还在跑仍看总览。
- “立即运行”后提示结果；成功时提供“打开会话”，跳 `onOpenSession(node, session)`。
- 启停用开关直接 PATCH；删除需确认。
- 项目离线（没有在线节点）时按钮禁用并说明原因，但计划和历史仍展示。

### 11.2 新建/编辑对话框

字段：名称、Prompt（多行）、频率（每天 / 每周几）、时间、时区（默认浏览器时区）、推送方式（每次都推 / 仅关键词）、关键词（仅关键词模式）、启用。

- 频率为每周时显示星期多选。
- Prompt 下给一行说明：“到点会在项目里新开/复用一条会话执行这段内容。”
- 关键词模式的说明：“agent 的回复包含这个词才推送；不包含就静默。”

### 11.3 组件位置

- `frontend/packages/control-ui/src/console-app/control-plane/schedule-section.tsx`：列表 + 对话框。
- 移动端同款入口：`frontend/apps/mobile/src/ui/schedule-panel.tsx` + `src/schedules/`（列表、表单、立即运行）。
- 纯逻辑（频率文案、表单校验、下一次时间展示）放 `schedule-model.ts` 并配单测。
- API 方法加到 `frontend/packages/api/src/client.ts` 的 `ApiClient`。

## 12. 测试

单元（默认 `go test`，不依赖外部服务）：

- 下一次时间：daily/weekly、跨天、跨时区、DST。
- 租约：并发领取只成功一次；过期可被接手；长租约覆盖最坏 process 耗时。
- process：过期跳过、无在线节点跳过、主节点优先；`pending` 重试沿用同一 node/session/幂等键；`sent/failed/skipped` 不重发；会话被删或在跑时新建会话。
- 删除计划：run 记录一并删除，会话保留。
- store：所有权隔离、due 查询、run 唯一索引、终态行不会被覆盖。
- 推送：计划会话用回复正文、keyword 命中/不命中、取回复失败仍推、通用完成通知被抑制、失败推送。
- API：校验与 404 语义。
- 前端：表单校验、频率文案、客户端请求路径。

集成（`-tags integration`，复用 `LEWORK_TEST_DATABASE_URL` / `LEWORK_TEST_NATS_URL`）：

- 两个实例共享数据库，一个到期计划只产生一条 `schedule_run`、只发一次 prompt。
- agent 连在 B，计划在 A 上领取，经转发完成建会话与 prompt。

## 13. 需要保留的取舍

- 同一计划固定复用一条会话：上下文累积，日检查要写“今天”这类明确措辞；换来会话列表干净、推送标题稳定、历史集中。会话在跑或被删时另起一条，属于例外。
- 跳过而不补跑：晚开机不会在第二天早上收到昨天的提醒；`skipped` 只在项目页可见，不推送。
- 不缓存执行状态：`schedule_runs` 只说明“这次触发发出去了没有”，页面上的运行中/待审批仍来自 OpenCode。
- 推送正文取 agent 最后一条回复：让通知栏直接可读；取不到时退回通用文案，不让通知丢失。
- 失败要推送、跳过不推送：前者说明“该发生的没发生”，后者是按约定主动放弃。
