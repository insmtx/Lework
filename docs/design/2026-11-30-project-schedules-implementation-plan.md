# 项目定时计划 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 给控制面项目加“每天/每周定时跑一段 prompt，并按策略把 agent 结论推送到手机”的定时计划。

**Architecture:** 控制面新增 `schedules` / `schedule_runs` 两张表与一个进程内调度器；到点通过现有 `node.Router` 在项目所在在线节点创建/复用会话并发 prompt。推送侧识别计划会话，用 agent 最后一条回复生成正文，并按“总是 / 关键词”策略决定是否推送。

**Tech Stack:** Go 1.25、GORM（PostgreSQL / SQLite）、现有 NATS/JetStream 与 `node.Router`、Next.js + React、Vitest、pnpm。

**Spec:** `docs/design/2026-11-30-project-schedules-design.md`

## Global Constraints

- 每个任务结束前跑 `gofmt -s -w .`；提交前 `go vet ./...`、`go build ./...`、`go test -p 1 ./...` 全绿。
- 库代码禁止 `panic`、`os.Exit`、`log.Fatal`；错误用 `fmt.Errorf("...: %w", err)` 包装。
- 业务数据禁止用 `map[string]interface{}` 跨函数签名/接口/层边界；GORM 更新载荷除外。
- 日志不得出现 prompt 正文、agent 回复正文、节点凭证、推送令牌。
- 控制面不得复制 OpenCode 的会话/执行状态；`schedule_runs` 只记录触发尝试。
- 节点调用只能走 `node.Router`，不直连 OpenCode。
- 不新增第三方依赖。
- 前端改动跑 `cd frontend && pnpm typecheck`，相关包再跑 `pnpm --filter @lework/api test` / `pnpm --filter @lework/control-ui test`。
- 提交信息用中文约定式提交，例如 `feat(controlplane): 增加项目定时计划存储`。

## Review Focus

- 多实例或租约过期导致同一 occurrence 重复发 prompt：Task 1 的 `TestClaimScheduleTakesOverExpiredLease` + Task 5 的 `TestRunDueSendsPromptOnce` / `TestRunDueReusesPendingRun`。
- 项目在多台节点出现、主节点离线时选错节点或目录：Task 4 的 `TestResolveTargetPrefersPrimaryNode` / `TestResolveTargetSkipsOfflinePrimary`。
- 时区、跨天、DST 把下一次时间算错：Task 2 的 `TestNextOccurrenceDaily` / `TestNextOccurrenceWeekly` / `TestNextOccurrenceCrossesMidnight`。
- 建会话/发 prompt 失败时静默：Task 5 的 `TestRunDueMarksFailedAndNotifies` + Task 6 的 `TestNotifyScheduleFailurePushes`。
- 会话在跑/被删、或取不到回复时丢掉提醒：Task 5 的 `TestRunDueCreatesNewSessionWhenBusy` / `TestRunDueCreatesNewSessionWhenMissing` + Task 6 的 `TestScheduleCompletionFallsBackWhenReplyMissing`。

## File Structure

**后端**

- `backend/internal/controlplane/store/schedules.go` — 计划与触发记录的模型、CRUD、租约、到期查询。
- `backend/internal/controlplane/store/migrate.go` — 注册两张新表。
- `backend/internal/controlplane/schedule/next.go` — 下一次触发时间计算。
- `backend/internal/controlplane/schedule/executor.go` — ticker、目标节点解析、会话准备、发 prompt。
- `backend/internal/controlplane/projectkey/projectkey.go` — 项目聚合键（`global:<canonical>`），供 API 与调度器共用。
- `backend/internal/controlplane/push/notifier.go` — 计划会话推送与失败推送。
- `backend/internal/controlplane/push/reply.go` — 从 `session.messages` 结果提取最后一条 assistant 文本。
- `backend/internal/controlplane/api/schedules.go` — `/api/schedules`。
- `backend/internal/controlplane/api/api.go` — 路由与 `New` 参数。
- `backend/internal/controlplane/controlplane.go` — 装配 router/notifier/executor，启动调度器。

**前端**

- `frontend/packages/api/src/types.ts` — 计划类型。
- `frontend/packages/api/src/client.ts` — 计划接口。
- `frontend/packages/control-ui/src/console-app/control-plane/schedule-model.ts` — 文案、校验、输入映射。
- `frontend/packages/control-ui/src/console-app/control-plane/schedule-section.tsx` — 项目页计划区块与对话框。
- `frontend/packages/control-ui/src/console-app/control-plane/project-view.tsx` — 挂载计划区块。

---

### Task 1: 计划存储（表、CRUD、租约、run 唯一键）

**Files:**
- Create: `backend/internal/controlplane/store/schedules.go`
- Modify: `backend/internal/controlplane/store/migrate.go:30-33`
- Test: `backend/internal/controlplane/store/schedules_test.go`

**Interfaces:**
- Produces（后续任务直接用这些名字）:
  - `Schedule` 字段：`ID, UserID, ProjectKey, Name, Instruction, Timezone, Cadence, DaysOfWeek, Hour, Minute, Enabled, NotifyMode, NotifyKeyword, NodeID, SessionID, NextRunAt, LastRunAt, LeaseOwner, LeaseUntil, CreatedAt, UpdatedAt`
  - `ScheduleRun` 字段：`ID uint, ScheduleID, OccurrenceKey, Trigger, UserID, ProjectKey, NodeID, SessionID, Directory, Status, ErrorCode, ErrorMsg, ScheduledAt, CreatedAt, UpdatedAt`
  - 常量：`ScheduleCadenceDaily/Weekly`、`ScheduleNotifyAlways/Keyword`、`ScheduleRunPending/Sent/Failed/Skipped`
  - 方法：
    - `CreateSchedule(ctx, Schedule) (Schedule, error)`
    - `UpdateScheduleFor(ctx, userID string, sch Schedule) (bool, error)`
    - `DeleteScheduleFor(ctx, userID, id string) (bool, error)`
    - `ListSchedulesFor(ctx, userID string) ([]Schedule, error)`
    - `GetScheduleFor(ctx, userID, id string) (Schedule, bool, error)`
    - `ListDueSchedules(ctx, now time.Time) ([]Schedule, error)`
    - `ClaimSchedule(ctx, id, owner string, until time.Time) (bool, error)`
    - `ReleaseScheduleLease(ctx, id, owner string) error`
    - `AdvanceSchedule(ctx, id, owner string, next time.Time, lastRun time.Time) (bool, error)`
    - `SetScheduleSession(ctx, id, nodeID, sessionID string) error`
    - `UpsertScheduleRun(ctx, ScheduleRun) (ScheduleRun, error)`
    - `GetScheduleRun(ctx, id uint) (ScheduleRun, bool, error)`
    - `MarkScheduleRun(ctx, id uint, status, errorCode, errorMsg string) error`
    - `SetScheduleRunSession(ctx, id uint, nodeID, sessionID, directory string) error`
    - `ScheduleRunBySession(ctx, nodeID, sessionID string) (Schedule, bool, error)`
    - `ListLastRunsFor(ctx, scheduleIDs []string) (map[string]ScheduleRun, error)`
    - `ListProjectIndexByKey(ctx, projectKey string) ([]ProjectIndex, error)`

- [ ] **Step 1: 写失败测试**

在 `schedules_test.go` 里加（同包的 `openStore(t)` 辅助可复用 `store_test.go` 的写法）：

```go
func TestClaimScheduleOnlyOnce(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	sch, err := s.CreateSchedule(ctx, Schedule{
		ID: "sch_1", Name: "日记检查", Cadence: ScheduleCadenceDaily,
		Timezone: "Asia/Shanghai", Hour: 21, Enabled: true,
		NextRunAt: ptrTime(now.Add(-time.Minute)),
	})
	if err != nil {
		t.Fatalf("create schedule: %v", err)
	}
	ok, err := s.ClaimSchedule(ctx, sch.ID, "a", now.Add(time.Minute))
	if err != nil || !ok {
		t.Fatalf("first claim = %v, %v; want true", ok, err)
	}
	ok, err = s.ClaimSchedule(ctx, sch.ID, "b", now.Add(time.Minute))
	if err != nil || ok {
		t.Fatalf("second claim = %v, %v; want false", ok, err)
	}
}

func TestClaimScheduleTakesOverExpiredLease(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	sch, err := s.CreateSchedule(ctx, Schedule{
		ID: "sch_1", Name: "日记检查", Cadence: ScheduleCadenceDaily,
		Timezone: "Asia/Shanghai", Hour: 21, Enabled: true,
		NextRunAt: ptrTime(now.Add(-time.Minute)),
	})
	if err != nil {
		t.Fatalf("create schedule: %v", err)
	}
	// 先占一个已经过期的租约，模拟上一个实例崩溃。
	if ok, err := s.ClaimSchedule(ctx, sch.ID, "dead", now.Add(-time.Minute)); err != nil || !ok {
		t.Fatalf("seed expired claim = %v, %v", ok, err)
	}
	if ok, err := s.ClaimSchedule(ctx, sch.ID, "alive", now.Add(time.Minute)); err != nil || !ok {
		t.Fatalf("take over = %v, %v; want true", ok, err)
	}
}

func TestUpsertScheduleRunIsUnique(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	run := ScheduleRun{ScheduleID: "sch_1", OccurrenceKey: "1", Trigger: "scheduled", Status: ScheduleRunPending}
	first, err := s.UpsertScheduleRun(ctx, run)
	if err != nil {
		t.Fatalf("first upsert: %v", err)
	}
	second, err := s.UpsertScheduleRun(ctx, run)
	if err != nil {
		t.Fatalf("second upsert: %v", err)
	}
	if first.ID != second.ID {
		t.Fatalf("run ids differ: %d vs %d", first.ID, second.ID)
	}
}

func TestDeleteScheduleRemovesRunsAndKeepsSession(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	sch, _ := s.CreateSchedule(ctx, Schedule{ID: "sch_1", Name: "x", Cadence: ScheduleCadenceDaily, Timezone: "Asia/Shanghai", Hour: 1})
	_, _ = s.UpsertScheduleRun(ctx, ScheduleRun{ScheduleID: sch.ID, OccurrenceKey: "1", NodeID: "n1", SessionID: "s1", Status: ScheduleRunSent})
	ok, err := s.DeleteScheduleFor(ctx, "", sch.ID)
	if err != nil || !ok {
		t.Fatalf("delete = %v, %v", ok, err)
	}
	if _, found, _ := s.ScheduleRunBySession(ctx, "n1", "s1"); found {
		t.Fatal("schedule still matched after delete")
	}
}

func TestListDueSchedulesSkipsLeased(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	for _, id := range []string{"sch_a", "sch_b"} {
		_, _ = s.CreateSchedule(ctx, Schedule{ID: id, Name: id, Cadence: ScheduleCadenceDaily, Timezone: "Asia/Shanghai", Hour: 1, Enabled: true, NextRunAt: ptrTime(now.Add(-time.Minute))})
	}
	if _, err := s.ClaimSchedule(ctx, "sch_a", "worker", now.Add(time.Minute)); err != nil {
		t.Fatalf("claim: %v", err)
	}
	due, err := s.ListDueSchedules(ctx, now)
	if err != nil {
		t.Fatalf("list due: %v", err)
	}
	if len(due) != 1 || due[0].ID != "sch_b" {
		t.Fatalf("due = %+v; want only sch_b", due)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./backend/internal/controlplane/store -run 'Test(ClaimScheduleOnlyOnce|UpsertScheduleRunIsUnique|DeleteScheduleRemovesRunsAndKeepsSession|ListDueSchedulesSkipsLeased)' -v`
Expected: FAIL（`Schedule` / `ScheduleRun` 未定义）。

- [ ] **Step 3: 实现模型与方法**

- 模型字段按 Interfaces 定义；`Schedule.DaysOfWeek` 用 `gorm:"serializer:json"`。`CreateSchedule` 在 `ID` 为空时生成 `sch_<16 hex>`，非空则保留（测试直接写 ID）。
- 复合索引：`Enabled` 与 `NextRunAt` 共用 `idx_schedules_due`（priority 1/2）；`ScheduleRun.ScheduleID` + `OccurrenceKey` 共用唯一索引 `ux_schedule_run_occurrence`；`NodeID` + `SessionID` 共用 `idx_schedule_run_session`。
- `ListDueSchedules`：`enabled = true AND next_run_at IS NOT NULL AND next_run_at <= ?`，且 `lease_until IS NULL OR lease_until < ?`。
- `ClaimSchedule`：`UPDATE ... SET lease_owner=?, lease_until=? WHERE id=? AND (lease_until IS NULL OR lease_until < ?)`，最后一个 `?` 传调用时的 `time.Now()`；用 `RowsAffected` 判断。测试用「先领一个已过期的租约，再领一次成功」覆盖过期接手。
- `AdvanceSchedule` / `ReleaseScheduleLease` 用 GORM `Updates(map[string]any{...})` 清空 `lease_until`。`AdvanceSchedule` 条件更新 `id + lease_owner`，返回 `(false, nil)` 表示租约已被别的实例接手，调用方忽略即可。
- `UpsertScheduleRun`：`OnConflict{Columns: schedule_id+occurrence_key, DoNothing: true}`，随后按两列查回。
- `GetScheduleRun`：按主键 `First`；未命中返回 `ok=false`，不当作错误。
- `DeleteScheduleFor`：事务内先按 `id + user_id` 删 schedule，命中后才删该计划的 run，返回是否删到；别人的计划不会被级联删除 run。
- `UpdateScheduleFor`：`Where("id = ? AND user_id = ?").Select("*").Omit("id", "created_at", "user_id", "last_run_at", "lease_owner", "lease_until", "node_id", "session_id").Updates(&sch)`，检查 `RowsAffected`；`next_run_at` 允许更新（Task 7 PATCH 用）。
- `ScheduleRunBySession`：按 `node_id/session_id` 取最新 run，再取 schedule。
- `ListLastRunsFor`：按 `id DESC` 查这些计划的 run，取每个计划第一条。
- 在 `migrate.go` 的 `models` 末尾加 `&Schedule{}, &ScheduleRun{}`。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./backend/internal/controlplane/store -run 'Test(Schedule|ClaimSchedule|UpsertScheduleRun|DeleteSchedule|ListDueSchedules)' -v`
Expected: PASS。

- [ ] **Step 5: 格式化并提交**

```bash
gofmt -s -w backend/internal/controlplane/store
git add backend/internal/controlplane/store/schedules.go backend/internal/controlplane/store/schedules_test.go backend/internal/controlplane/store/migrate.go
git commit -m "feat(controlplane): 增加项目定时计划存储"
```

---

### Task 2: 下一次触发时间

**Files:**
- Create: `backend/internal/controlplane/schedule/next.go`
- Test: `backend/internal/controlplane/schedule/next_test.go`

**Interfaces:**
- Produces: `func NextOccurrence(sch store.Schedule, after time.Time) (time.Time, error)`

- [ ] **Step 1: 写失败测试**

```go
func TestNextOccurrenceDaily(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	after := time.Date(2026, 11, 30, 20, 0, 0, 0, loc)
	got, err := NextOccurrence(store.Schedule{Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai", Hour: 21, Minute: 0}, after.UTC())
	if err != nil {
		t.Fatalf("next: %v", err)
	}
	want := time.Date(2026, 11, 30, 21, 0, 0, 0, loc).UTC()
	if !got.Equal(want) {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestNextOccurrenceWeekly(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	// 2026-11-30 是周一；周一/周三 21:00，周一 22:00 之后应是周三。
	after := time.Date(2026, 11, 30, 22, 0, 0, 0, loc)
	got, err := NextOccurrence(store.Schedule{Cadence: store.ScheduleCadenceWeekly, DaysOfWeek: []int{1, 3}, Timezone: "Asia/Shanghai", Hour: 21}, after.UTC())
	if err != nil {
		t.Fatalf("next: %v", err)
	}
	if got.In(loc).Weekday() != time.Wednesday {
		t.Fatalf("weekday = %s, want Wednesday", got.In(loc).Weekday())
	}
}

func TestNextOccurrenceCrossesMidnight(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	after := time.Date(2026, 11, 30, 23, 30, 0, 0, loc)
	got, err := NextOccurrence(store.Schedule{Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai", Hour: 0, Minute: 15}, after.UTC())
	if err != nil {
		t.Fatalf("next: %v", err)
	}
	want := time.Date(2026, 12, 1, 0, 15, 0, 0, loc).UTC()
	if !got.Equal(want) {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestNextOccurrenceRejectsBadSchedule(t *testing.T) {
	_, err := NextOccurrence(store.Schedule{Cadence: "monthly", Timezone: "Asia/Shanghai", Hour: 1}, time.Now())
	if err == nil {
		t.Fatal("want error for unsupported cadence")
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./backend/internal/controlplane/schedule -run 'TestNextOccurrence' -v`
Expected: FAIL（包不存在/函数未定义）。

- [ ] **Step 3: 实现**

- `time.LoadLocation`；无效时区返回错误。
- daily：从 `after` 当天开始找第一个 `hour:minute` 严格晚于 `after` 的时刻；最多试 2 天。
- weekly：`DaysOfWeek` 去重后必须非空且都在 0–6；从当天开始最多试 14 天，命中星期且时刻晚于 `after` 即返回。
- 用 `time.Date(..., loc)` 构造后 `.UTC()` 返回；DST 不存在的本地时刻由 `time.Date` 归一化，代码注释说明。
- `after` 统一先转 `loc` 再计算。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./backend/internal/controlplane/schedule -run 'TestNextOccurrence' -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
gofmt -s -w backend/internal/controlplane/schedule
git add backend/internal/controlplane/schedule/next.go backend/internal/controlplane/schedule/next_test.go
git commit -m "feat(controlplane): 计算定时计划的下一次触发时间"
```

---

### Task 3: 共享项目聚合键

**Files:**
- Create: `backend/internal/controlplane/projectkey/projectkey.go`
- Test: `backend/internal/controlplane/projectkey/projectkey_test.go`
- Modify: `backend/internal/controlplane/api/projects.go:78-87`

**Interfaces:**
- Produces: `func Key(projectID, canonical string) string`

- [ ] **Step 1: 写失败测试**

```go
func TestKey(t *testing.T) {
	if got := Key("global", "/w/a"); got != "global:/w/a" {
		t.Fatalf("global = %q", got)
	}
	if got := Key("prj_1", "/w/a"); got != "prj_1" {
		t.Fatalf("repo = %q", got)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./backend/internal/controlplane/projectkey -v`
Expected: FAIL（包不存在）。

- [ ] **Step 3: 实现并让 API 复用**

- `Key` 行为与现有 `projectKeyOf` 完全一致。
- `api/projects.go` 的 `projectKeyOf` 改为 `return projectkey.Key(id, canonical)`，保留函数以免改调用点。

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/controlplane/projectkey ./backend/internal/controlplane/api -run 'TestKey|TestListProjects|TestProject' -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
gofmt -s -w backend/internal/controlplane/projectkey backend/internal/controlplane/api/projects.go
git add backend/internal/controlplane/projectkey backend/internal/controlplane/api/projects.go
git commit -m "refactor(controlplane): 抽出项目聚合键"
```

---

### Task 4: 调度器骨架与目标节点解析

**Files:**
- Create: `backend/internal/controlplane/schedule/executor.go`
- Test: `backend/internal/controlplane/schedule/executor_test.go`

**Interfaces:**
- Produces:
  - `type RequestRouter interface { Request(ctx context.Context, nodeID, method string, params json.RawMessage) (json.RawMessage, error) }`
  - `type FailureNotifier interface { NotifyScheduleFailure(ctx context.Context, nodeID, name, message string) }`
  - `type Config struct { HeartbeatTimeout, RequestTimeout, LeaseTTL, Grace, Tick time.Duration; Owner string; Now func() time.Time; Failures FailureNotifier }`
  - `func NewExecutor(st *store.Store, router RequestRouter, cfg Config) *Executor`
  - `var ErrNoTarget = errors.New("schedule: no online node has this project")`
  - （本任务先实现）`func (e *Executor) resolveTarget(ctx context.Context, sch store.Schedule) (target, error)`；`type target struct { NodeID, Directory string }`

- [ ] **Step 1: 写失败测试**

测试辅助：`openTestStore(t)`（`store.Open(":memory:")`）、`addOnlineNode(t, st, name, lastSeen)`（`st.UpsertLegacyNode` + `st.TouchNode`）、`addProjectIndex(t, st, key, nodeID, canonical)`、`fakeRouter`（按 method 返回可配置结果并记录调用）。

```go
func TestResolveTargetPrefersPrimaryNode(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	n1 := addOnlineNode(t, st, "a", now)
	n2 := addOnlineNode(t, st, "b", now)
	addProjectIndex(t, st, "p1", n1.ID, "/work/n1")
	addProjectIndex(t, st, "p1", n2.ID, "/work/n2")
	if err := st.SetProjectPrimaryNodeFor(ctx, "", "p1", n2.ID); err != nil {
		t.Fatalf("set primary: %v", err)
	}
	e := NewExecutor(st, &fakeRouter{}, Config{Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute})
	got, err := e.resolveTarget(ctx, store.Schedule{ProjectKey: "p1"})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got.NodeID != n2.ID || got.Directory != "/work/n2" {
		t.Fatalf("target = %+v", got)
	}
}

func TestResolveTargetSkipsOfflinePrimary(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	offline := addOnlineNode(t, st, "a", now.Add(-2*time.Minute))
	online := addOnlineNode(t, st, "b", now)
	addProjectIndex(t, st, "p1", offline.ID, "/work/a")
	addProjectIndex(t, st, "p1", online.ID, "/work/b")
	if err := st.SetProjectPrimaryNodeFor(ctx, "", "p1", offline.ID); err != nil {
		t.Fatalf("set primary: %v", err)
	}
	e := NewExecutor(st, &fakeRouter{}, Config{Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute})
	got, err := e.resolveTarget(ctx, store.Schedule{ProjectKey: "p1"})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got.NodeID != online.ID || got.Directory != "/work/b" {
		t.Fatalf("target = %+v, want online node", got)
	}
}

func TestResolveTargetFallsBackToProjectList(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	n1 := addOnlineNode(t, st, "a", now)
	router := &fakeRouter{results: map[string]any{
		"project.list": []map[string]string{{"id": "p1", "canonical": "/live/p1"}},
	}}
	e := NewExecutor(st, router, Config{Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute})
	got, err := e.resolveTarget(ctx, store.Schedule{ProjectKey: "p1"})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got.NodeID != n1.ID || got.Directory != "/live/p1" {
		t.Fatalf("target = %+v", got)
	}
}

func TestResolveTargetNoOnlineNode(t *testing.T) {
	st := openTestStore(t)
	now := time.Now()
	addOnlineNode(t, st, "a", now.Add(-2*time.Minute))
	e := NewExecutor(st, &fakeRouter{}, Config{Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute})
	if _, err := e.resolveTarget(context.Background(), store.Schedule{ProjectKey: "p1"}); !errors.Is(err, ErrNoTarget) {
		t.Fatalf("err = %v, want ErrNoTarget", err)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./backend/internal/controlplane/schedule -run 'TestResolveTarget' -v`
Expected: FAIL（`NewExecutor` 未定义）。

- [ ] **Step 3: 实现**

- `Config` 零值回落到：`HeartbeatTimeout=35s`、`RequestTimeout=30s`、`LeaseTTL=10m`、`Grace=5m`、`Tick=30s`、`Owner=随机 8 字节 hex`、`Now=time.Now`。
- `resolveTarget`：
  1. `principal := authz.Principal{Kind: authz.KindUser, UserID: sch.UserID}`；`sch.UserID == ""` 时用 `authz.KindLocal`。
  2. `authz.VisibleNodeIDs(ctx, e.store, principal)` 拿可见节点。
  3. `e.store.ListNodes(ctx)`（已按名字升序）过滤：可见 + `LastSeen` 未零 + `now.Sub(LastSeen) <= HeartbeatTimeout`。
  4. `e.store.ListProjectIndexByKey(ctx, sch.ProjectKey)` 建 `nodeID → canonical`；只保留在线节点。
  5. 索引为空时，对在线可见节点并发调 `project.list`（每个节点一个 goroutine，结果汇总后按节点名排序），用 `projectkey.Key(id, canonical)` 匹配；单个节点错误只跳过该节点。
  6. `ListProjectPreferencesFor(ctx, sch.UserID)` 找该 key 的 `PrimaryNodeID`；在候选里就选它，否则按节点名顺序取第一个。
  7. 无候选返回 `ErrNoTarget`。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./backend/internal/controlplane/schedule -run 'TestResolveTarget' -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
gofmt -s -w backend/internal/controlplane/schedule
git add backend/internal/controlplane/schedule/executor.go backend/internal/controlplane/schedule/executor_test.go
git commit -m "feat(controlplane): 解析定时计划的目标节点"
```

---

### Task 5: 执行计划（run 状态、会话、prompt、失败通知）

**Files:**
- Modify: `backend/internal/controlplane/schedule/executor.go`
- Test: `backend/internal/controlplane/schedule/executor_test.go`

**Interfaces:**
- Produces:
  - `func (e *Executor) Run(ctx context.Context)`
  - `func (e *Executor) RunDue(ctx context.Context) error`
  - `func (e *Executor) RunNow(ctx context.Context, userID, id string) (store.ScheduleRun, error)`
  - `var ErrScheduleNotFound = errors.New("schedule: not found")`
  - 会话就绪检查：`session.list` 返回项用 `type agentSession struct { ID string `json:"id"`; Running bool `json:"running"` }` 解析。

- [ ] **Step 1: 写失败测试**

沿用 Task 4 的辅助；`fakeRouter` 需能按 method 返回：

- `session.list` → `[]map[string]any{{"id":"s1","running":false}}`
- `session.create` → `map[string]string{"id":"s2"}`
- `session.rename` → `nil`
- `session.prompt` → `"receipt"`

```go
func TestRunDueSendsPromptOnce(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	n := addOnlineNode(t, st, "a", now)
	addProjectIndex(t, st, "p1", n.ID, "/work/p1")
	sch, _ := st.CreateSchedule(ctx, store.Schedule{
		ID: "sch_1", ProjectKey: "p1", Name: "日记检查", Instruction: "检查今天日记",
		Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai", Hour: 21,
		Enabled: true, NotifyMode: store.ScheduleNotifyAlways,
		NextRunAt: ptrTime(now.Add(-time.Minute)),
	})
	router := newFakeRouter()
	e := NewExecutor(st, router, Config{Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute})
	if err := e.RunDue(ctx); err != nil {
		t.Fatalf("run due: %v", err)
	}
	if err := e.RunDue(ctx); err != nil {
		t.Fatalf("second run due: %v", err)
	}
	if got := router.count("session.prompt"); got != 1 {
		t.Fatalf("prompt calls = %d, want 1", got)
	}
	sch2, ok, err := st.ScheduleRunBySession(ctx, n.ID, "s2")
	if err != nil || !ok {
		t.Fatalf("schedule by session = %v, %v; want found", ok, err)
	}
	if sch2.Name != "日记检查" || sch2.SessionID != "s2" {
		t.Fatalf("schedule = %+v", sch2)
	}
}

func TestRunDueReusesPendingRun(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	n := addOnlineNode(t, st, "a", now)
	addProjectIndex(t, st, "p1", n.ID, "/work/p1")
	_, _ = st.CreateSchedule(ctx, store.Schedule{
		ID: "sch_1", ProjectKey: "p1", Name: "检查", Instruction: "跑一下",
		Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai", Hour: 21,
		Enabled: true, NextRunAt: ptrTime(now.Add(-time.Minute)),
	})
	occurrence := strconv.FormatInt(now.Add(-time.Minute).Unix(), 10)
	pending, err := st.UpsertScheduleRun(ctx, store.ScheduleRun{
		ScheduleID: "sch_1", OccurrenceKey: occurrence, Trigger: "scheduled",
		Status: store.ScheduleRunPending, NodeID: n.ID, SessionID: "s1", Directory: "/work/p1",
	})
	if err != nil {
		t.Fatalf("seed pending: %v", err)
	}
	router := newFakeRouter()
	e := NewExecutor(st, router, Config{Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute})
	if err := e.RunDue(ctx); err != nil {
		t.Fatalf("run due: %v", err)
	}
	if got := router.count("session.create"); got != 0 {
		t.Fatalf("create calls = %d, want 0 (reuse pinned session)", got)
	}
	prompt := router.lastParams("session.prompt")
	if got := paramsString(t, prompt, "session_id"); got != "s1" {
		t.Fatalf("prompt session = %q, want s1", got)
	}
	updated, _, _ := st.GetScheduleRun(ctx, pending.ID)
	if updated.Status != store.ScheduleRunSent {
		t.Fatalf("run status = %q, want sent", updated.Status)
	}
}

func TestRunDueCreatesNewSessionWhenBusy(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	n := addOnlineNode(t, st, "a", now)
	addProjectIndex(t, st, "p1", n.ID, "/work/p1")
	_, _ = st.CreateSchedule(ctx, store.Schedule{
		ID: "sch_1", ProjectKey: "p1", Name: "检查", Instruction: "跑一下",
		Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai", Hour: 21,
		Enabled: true, NodeID: n.ID, SessionID: "s1", NextRunAt: ptrTime(now.Add(-time.Minute)),
	})
	router := newFakeRouter()
	router.set("session.list", []map[string]any{{"id": "s1", "running": true}})
	e := NewExecutor(st, router, Config{Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute})
	if err := e.RunDue(ctx); err != nil {
		t.Fatalf("run due: %v", err)
	}
	if got := router.count("session.create"); got != 1 {
		t.Fatalf("create calls = %d, want 1", got)
	}
	if got := paramsString(t, router.lastParams("session.prompt"), "session_id"); got != "s2" {
		t.Fatalf("prompt session = %q, want s2", got)
	}
}

func TestRunDueCreatesNewSessionWhenMissing(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	n := addOnlineNode(t, st, "a", now)
	addProjectIndex(t, st, "p1", n.ID, "/work/p1")
	_, _ = st.CreateSchedule(ctx, store.Schedule{
		ID: "sch_1", ProjectKey: "p1", Name: "检查", Instruction: "跑一下",
		Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai", Hour: 21,
		Enabled: true, NodeID: n.ID, SessionID: "deleted", NextRunAt: ptrTime(now.Add(-time.Minute)),
	})
	router := newFakeRouter()
	router.set("session.list", []map[string]any{})
	e := NewExecutor(st, router, Config{Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute})
	if err := e.RunDue(ctx); err != nil {
		t.Fatalf("run due: %v", err)
	}
	if got := router.count("session.create"); got != 1 {
		t.Fatalf("create calls = %d, want 1", got)
	}
	if got := paramsString(t, router.lastParams("session.prompt"), "session_id"); got != "s2" {
		t.Fatalf("prompt session = %q, want s2", got)
	}
}

func TestRunDueSkipsWhenNoTarget(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	_, _ = st.CreateSchedule(ctx, store.Schedule{
		ID: "sch_1", ProjectKey: "p1", Name: "检查", Instruction: "跑一下",
		Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai", Hour: 21,
		Enabled: true, NextRunAt: ptrTime(now.Add(-time.Minute)),
	})
	router := newFakeRouter()
	e := NewExecutor(st, router, Config{Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute})
	if err := e.RunDue(ctx); err != nil {
		t.Fatalf("run due: %v", err)
	}
	run := lastRunFor(t, st, "sch_1")
	if run.Status != store.ScheduleRunSkipped || run.ErrorCode != "no_target" {
		t.Fatalf("run = %+v, want skipped/no_target", run)
	}
	if got := router.count("session.prompt"); got != 0 {
		t.Fatalf("prompt calls = %d, want 0", got)
	}
}

func TestRunDueSkipsOverdue(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	_, _ = st.CreateSchedule(ctx, store.Schedule{
		ID: "sch_1", ProjectKey: "p1", Name: "检查", Instruction: "跑一下",
		Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai", Hour: 21,
		Enabled: true, NextRunAt: ptrTime(now.Add(-10 * time.Minute)),
	})
	e := NewExecutor(st, newFakeRouter(), Config{
		Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute, Grace: 5 * time.Minute,
	})
	if err := e.RunDue(ctx); err != nil {
		t.Fatalf("run due: %v", err)
	}
	run := lastRunFor(t, st, "sch_1")
	if run.Status != store.ScheduleRunSkipped || run.ErrorCode != "overdue" {
		t.Fatalf("run = %+v, want skipped/overdue", run)
	}
}

func TestRunDueMarksFailedAndNotifies(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	n := addOnlineNode(t, st, "a", now)
	addProjectIndex(t, st, "p1", n.ID, "/work/p1")
	_, _ = st.CreateSchedule(ctx, store.Schedule{
		ID: "sch_1", ProjectKey: "p1", Name: "检查", Instruction: "跑一下",
		Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai", Hour: 21,
		Enabled: true, NextRunAt: ptrTime(now.Add(-time.Minute)),
	})
	router := newFakeRouter()
	router.setError("session.list", errors.New("agent offline"))
	notifier := &fakeFailureNotifier{}
	e := NewExecutor(st, router, Config{
		Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute, Failures: notifier,
	})
	if err := e.RunDue(ctx); err != nil {
		t.Fatalf("run due: %v", err)
	}
	if run := lastRunFor(t, st, "sch_1"); run.Status != store.ScheduleRunFailed {
		t.Fatalf("run status = %q, want failed", run.Status)
	}
	if notifier.calls != 1 {
		t.Fatalf("failure notifications = %d, want 1", notifier.calls)
	}
}

func TestRunNowManualDoesNotAdvanceNextRun(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	n := addOnlineNode(t, st, "a", now)
	addProjectIndex(t, st, "p1", n.ID, "/work/p1")
	next := now.Add(24 * time.Hour)
	_, _ = st.CreateSchedule(ctx, store.Schedule{
		ID: "sch_1", ProjectKey: "p1", Name: "检查", Instruction: "跑一下",
		Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai", Hour: 21,
		Enabled: true, NextRunAt: &next,
	})
	e := NewExecutor(st, newFakeRouter(), Config{Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute})
	run, err := e.RunNow(ctx, "", "sch_1")
	if err != nil {
		t.Fatalf("run now: %v", err)
	}
	if run.Status != store.ScheduleRunSent {
		t.Fatalf("run status = %q, want sent", run.Status)
	}
	sch, _, _ := st.GetScheduleFor(ctx, "", "sch_1")
	if sch.NextRunAt == nil || !sch.NextRunAt.Equal(next) {
		t.Fatalf("next_run_at = %v, want unchanged %v", sch.NextRunAt, next)
	}
}
```

> `GetScheduleRun`（按 `ID` 取单条 run）、`fakeRouter.set/setError/lastParams`、`paramsString`、`lastRunFor`、`fakeFailureNotifier` 都是本任务的测试辅助，写在 `executor_test.go` 顶部；`GetScheduleRun` 加进 Task 1 的 store 方法（`func (s *Store) GetScheduleRun(ctx, id uint) (ScheduleRun, bool, error)`）。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./backend/internal/controlplane/schedule -run 'TestRun' -v`
Expected: FAIL（`RunDue` / `RunNow` 未定义）。

- [ ] **Step 3: 实现**

- `Run`：`time.NewTicker(e.tick)`，每 tick 调 `RunDue`，错误用 `logs.Warnf`（不含 prompt）；ctx 结束返回。
- `RunDue`：`ListDueSchedules(now)`；对每条 `ClaimSchedule(id, e.owner, now.Add(e.leaseTTL))`，领到就 `process` 并 `ReleaseScheduleLease`。
- `process(ctx, sch, occurrenceKey, trigger string, scheduledAt time.Time) (store.ScheduleRun, error)`：
  1. `UpsertScheduleRun`（`pending`）。下文所有「推进」只对 `trigger == "scheduled"` 生效；手动运行不改变 `next_run_at`，只更新 `last_run_at`。
  2. 已是 `sent/failed/skipped` → 推进下次时间（若 scheduled），返回。
  3. `trigger == "scheduled"` 且 `now.Sub(scheduledAt) > Grace` → `skipped/overdue`，推进，返回。
  4. run 已有 `NodeID` 就用它和它的 `Directory`；没有则 `resolveTarget`，把 `NodeID/Directory` 写回 run。解析成功后再把 `sch.NodeID == run.NodeID` 时的 `sch.SessionID` 也填进 run（首次是空，复用它才不会每次新开会话）。`ErrNoTarget` → `skipped/no_target`，推进。
  5. `ensureSession(ctx, sch, run) (store.ScheduleRun, error)`（见下）；失败 → `failed` + 失败通知，推进。
  6. `session.prompt`（`idempotency_key = sch.ID + "/" + occurrenceKey`，`session_id = run.SessionID`）；成功 `sent`，失败 `failed` + 失败通知，推进。
  7. `trigger == "scheduled"` 时 `AdvanceSchedule(sch.ID, e.owner, next, lastRun)` 到 `NextOccurrence(sch, scheduledAt.Add(time.Second))`；计算失败则用 `now.Add(24h)`。返回 `(false, nil)` 说明租约已被别的实例接手，忽略即可。
- `ensureSession`（返回补齐了 `NodeID/SessionID/Directory` 的 run）：
  - `run.SessionID` 非空前，用 `run.Directory` 调 `session.list` 复核；调用失败 → 返回错误，不换会话。
  - 列表里有该会话且 `Running == false` → 复用。
  - 会话不存在、`Running == true` → `session.create {directory: run.Directory}`，随后 `session.rename` 成 `sch.Name`（失败只忽略），并 `SetScheduleSession(sch.ID, run.NodeID, newID)` + `SetScheduleRunSession(run.ID, run.NodeID, newID, run.Directory)`。
- 所有节点调用都套 `context.WithTimeout(ctx, e.requestTimeout)`。
- 失败通知的 message 用 `code + ": " + err`，截断 160 字符；不拼 instruction。`Config.Failures` 为 nil 时跳过通知（只记 run）。
- `RunNow`：`GetScheduleFor(userID, id)`；未找到返回 `ErrScheduleNotFound`；`occurrenceKey = "manual-" + newOccurrenceKey()`；`process`（`trigger="manual"`，`scheduledAt=now`）。手动运行只写 run，不更新 `next_run_at`，也不更新 `last_run_at`（列表里的 `last_run` 来自 `ListLastRunsFor`）。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./backend/internal/controlplane/schedule -run 'TestRun' -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
gofmt -s -w backend/internal/controlplane/schedule
git add backend/internal/controlplane/schedule/executor.go backend/internal/controlplane/schedule/executor_test.go
git commit -m "feat(controlplane): 执行定时计划并记录触发结果"
```

---

### Task 6: 计划推送（回复正文、关键词、失败通知）

**Files:**
- Create: `backend/internal/controlplane/push/reply.go`
- Modify: `backend/internal/controlplane/push/notifier.go`
- Test: `backend/internal/controlplane/push/reply_test.go`、`backend/internal/controlplane/push/notifier_test.go`

**Interfaces:**
- Produces:
  - `type ScheduleInfo struct { Name, NotifyMode, Keyword string }`
  - `func WithScheduleSession(fn func(ctx context.Context, nodeID, sessionID string) (ScheduleInfo, bool)) Option`
  - `func WithSessionReply(fn func(ctx context.Context, nodeID, sessionID string) string) Option`
  - `func (n *Notifier) NotifyScheduleFailure(ctx context.Context, nodeID, name, message string)`
  - `func AssistantReply(raw []byte) string`
- Consumes: 现有 `Handle` / `completionNotification` / `firstSeen` / `ListDevicesForNode` / `Sender`。

- [ ] **Step 1: 写失败测试**

`reply_test.go`：

```go
func TestAssistantReplyTakesLastAssistantText(t *testing.T) {
	raw := []byte(`{"messages":[
		{"role":"assistant","parts":[{"type":"text","text":"旧回复"}]},
		{"role":"user","text":"今天交了吗"},
		{"role":"assistant","parts":[{"type":"text","text":"还没提交，记得补。"},{"type":"tool"}]}
	]}`)
	if got := AssistantReply(raw); got != "还没提交，记得补。" {
		t.Fatalf("reply = %q", got)
	}
}
```

`notifier_test.go` 追加：

```go
func TestScheduleCompletionPushesReply(t *testing.T) {
	sender := &fakeSender{}
	n := NewNotifier(fakeDevices{devices: []store.Device{{ID: "d1", PushToken: "tok"}}}, sender, nil,
		WithScheduleSession(func(context.Context, string, string) (ScheduleInfo, bool) {
			return ScheduleInfo{Name: "日记检查", NotifyMode: "always"}, true
		}),
		WithSessionReply(func(context.Context, string, string) string { return "今天还没交日记" }),
	)
	n.Handle(context.Background(), event.Event{NodeID: "n1", SessionID: "s1", Type: "session.execution.succeeded", Time: time.Now()})
	if sender.count() != 1 {
		t.Fatalf("messages = %d", sender.count())
	}
	msg := sender.firstBatch()[0]
	if msg.Title != "执行完成 · 日记检查" || msg.Body != "今天还没交日记" {
		t.Fatalf("message = %+v", msg)
	}
}

func TestScheduleCompletionKeywordMismatchSkips(t *testing.T) {
	sender := &fakeSender{}
	n := NewNotifier(fakeDevices{devices: []store.Device{{ID: "d1", PushToken: "tok"}}}, sender, nil,
		WithScheduleSession(func(context.Context, string, string) (ScheduleInfo, bool) {
			return ScheduleInfo{Name: "日记检查", NotifyMode: "keyword", Keyword: "未提交"}, true
		}),
		WithSessionReply(func(context.Context, string, string) string { return "今天已提交" }),
	)
	n.Handle(context.Background(), event.Event{NodeID: "n1", SessionID: "s1", Type: "session.execution.succeeded", Time: time.Now()})
	if sender.count() != 0 {
		t.Fatalf("messages = %d, want 0", sender.count())
	}
}

func TestScheduleCompletionFallsBackWhenReplyMissing(t *testing.T) {
	sender := &fakeSender{}
	n := NewNotifier(fakeDevices{devices: []store.Device{{ID: "d1", PushToken: "tok"}}}, sender, nil,
		WithScheduleSession(func(context.Context, string, string) (ScheduleInfo, bool) {
			return ScheduleInfo{Name: "日记检查", NotifyMode: "always"}, true
		}),
		WithSessionReply(func(context.Context, string, string) string { return "" }),
	)
	n.Handle(context.Background(), event.Event{NodeID: "n1", SessionID: "s1", Type: "session.execution.succeeded", Time: time.Now()})
	if sender.count() != 1 || sender.firstBatch()[0].Body != "点开查看结果" {
		t.Fatalf("messages = %d, body = %q", sender.count(), sender.firstBatch()[0].Body)
	}
}

func TestNotifyScheduleFailurePushes(t *testing.T) {
	sender := &fakeSender{}
	n := NewNotifier(fakeDevices{devices: []store.Device{{ID: "d1", PushToken: "tok"}}}, sender, nil)
	n.NotifyScheduleFailure(context.Background(), "n1", "日记检查", "session.create: agent offline")
	if sender.count() != 1 {
		t.Fatalf("messages = %d, want 1", sender.count())
	}
	if got := sender.firstBatch()[0].Title; got != "计划执行失败 · 日记检查" {
		t.Fatalf("title = %q", got)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./backend/internal/controlplane/push -run 'TestSchedule|TestAssistantReply' -v`
Expected: FAIL（选项/方法未定义）。

- [ ] **Step 3: 实现**

- `Notifier` 增加 `scheduleOf`、`sessionReply` 字段与两个 `Option`。
- `Handle` 里 `session.execution.succeeded`：先判子会话；若 `scheduleOf` 命中：
  - 取回复：`reply := n.sessionReply(ctx, ...)`；`keyword` 模式且 reply 非空且不含关键词 → 返回不推。
  - 正文：reply 空 → `"点开查看结果"`；否则 `truncateRunes(collapseWhitespace(reply), 120)`。
  - 标题：`"执行完成 · " + info.Name`。
  - 去重键与现有完成通知一致（node/session/type/time）。
- `session.execution.failed` 且命中计划 → 标题 `"执行失败 · " + info.Name`，正文 `"点开查看错误"`。
- `NotifyScheduleFailure`：查节点设备，标题 `"计划执行失败 · " + name`，正文截断 120，`ChannelID=channelCompletions`，`Priority="high"`，`Data{"node": nodeID, "kind": "schedule_failed"}`；发送失败只 `logs.Warnf`。
- `AssistantReply`：兼容对象 `{messages:[]}` 与裸数组；取最后一条 `role=="assistant"` 的 `text` 或 `parts[].text`（type=="text"）；压缩空白。
- 现有测试不变；`completionNotification` 改成接收 ctx（或在其上层先处理计划分支）。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./backend/internal/controlplane/push -v`
Expected: PASS（原有 + 新增）。

- [ ] **Step 5: 提交**

```bash
gofmt -s -w backend/internal/controlplane/push
git add backend/internal/controlplane/push
git commit -m "feat(controlplane): 推送定时计划的执行结论"
```

---

### Task 7: 浏览器 API

**Files:**
- Create: `backend/internal/controlplane/api/schedules.go`
- Modify: `backend/internal/controlplane/api/api.go`（`New` 末尾加 `schedules ScheduleRunner` 参数、`API` 字段、`Register` 路由）
- Test: `backend/internal/controlplane/api/schedules_test.go`

**Interfaces:**
- Produces:
  - `type ScheduleRunner interface { RunNow(ctx context.Context, userID, id string) (store.ScheduleRun, error) }`
  - `func (a *API) handleListSchedules/handleCreateSchedule/handleUpdateSchedule/handleDeleteSchedule/handleRunSchedule`
- Consumes: `store` 方法、`schedule.NextOccurrence` / `schedule.ErrScheduleNotFound`、`projectkey.Key`。

- [ ] **Step 1: 写失败测试**

在 `api_test.go` 的 `newTestEnvWithAuth` 里给 `New(...)` 末尾补 `nil`（先让编译通过）。新增测试：

```go
func TestCreateAndListSchedule(t *testing.T) {
	env := newTestEnv(t, time.Second)
	// 索引里挂一个真实存在的节点，否则 local 身份也看不到这个项目。
	n, _, _ := env.addNode("n1")
	_ = env.store.UpsertProjectIndex(context.Background(), []store.ProjectIndex{{ProjectKey: "p1", NodeID: n.ID, ProjectID: "p1", Canonical: "/w/p1", LastSeen: time.Now()}})

	resp := env.do("POST", "/api/schedules", `{"project_key":"p1","name":"日记检查","instruction":"检查今天日记","timezone":"Asia/Shanghai","cadence":"daily","hour":21,"minute":0}`)
	if resp.Code != http.StatusOK {
		t.Fatalf("create = %d: %s", resp.Code, resp.Body.String())
	}
	var created scheduleView
	_ = json.Unmarshal(resp.Body.Bytes(), &created)
	if created.Name != "日记检查" || created.NextRunAt == nil || !created.Enabled {
		t.Fatalf("created = %+v", created)
	}

	list := env.do("GET", "/api/schedules", "")
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), "日记检查") {
		t.Fatalf("list = %d: %s", list.Code, list.Body.String())
	}
}

func TestCreateScheduleRejectsBadInput(t *testing.T) {
	env := newTestEnv(t, time.Second)
	resp := env.do("POST", "/api/schedules", `{"project_key":"p1","name":"","instruction":"x","timezone":"Asia/Shanghai","cadence":"daily","hour":21}`)
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", resp.Code)
	}
}

func TestUpdatePatchAndDeleteSchedule(t *testing.T) {
	env := newTestEnv(t, time.Second)
	_, _ = env.store.CreateSchedule(context.Background(), store.Schedule{
		ID: "sch_1", Name: "旧名", Instruction: "x", Cadence: store.ScheduleCadenceDaily,
		Timezone: "Asia/Shanghai", Hour: 9, Enabled: true,
	})
	resp := env.do("PATCH", "/api/schedules/sch_1", `{"enabled":false}`)
	if resp.Code != http.StatusOK {
		t.Fatalf("patch = %d: %s", resp.Code, resp.Body.String())
	}
	var view scheduleView
	_ = json.Unmarshal(resp.Body.Bytes(), &view)
	if view.Enabled {
		t.Fatalf("enabled = true after patch")
	}
	del := env.do("DELETE", "/api/schedules/sch_1", "")
	if del.Code != http.StatusNoContent {
		t.Fatalf("delete = %d", del.Code)
	}
	if body := env.do("GET", "/api/schedules", "").Body.String(); strings.Contains(body, "sch_1") {
		t.Fatalf("deleted schedule still listed: %s", body)
	}
}

func TestRunScheduleReturnsRun(t *testing.T) {
	env := newTestEnv(t, time.Second)
	_, _ = env.store.CreateSchedule(context.Background(), store.Schedule{
		ID: "sch_1", Name: "x", Instruction: "x", Cadence: store.ScheduleCadenceDaily,
		Timezone: "Asia/Shanghai", Hour: 9, Enabled: true,
	})
	env.api.schedules = fakeScheduleRunner{run: store.ScheduleRun{
		Status: store.ScheduleRunSent, NodeID: "n1", SessionID: "s1", ErrorCode: "", ErrorMsg: "",
	}}
	// 注释：fakeScheduleRunner 是本文件的测试桩，RunNow 直接返回配置好的 run。
	resp := env.do("POST", "/api/schedules/sch_1/run", "")
	if resp.Code != http.StatusOK {
		t.Fatalf("run = %d: %s", resp.Code, resp.Body.String())
	}
	var run scheduleRunView
	_ = json.Unmarshal(resp.Body.Bytes(), &run)
	if run.Status != store.ScheduleRunSent || run.SessionID != "s1" {
		t.Fatalf("run = %+v", run)
	}
}

func TestScheduleOwnershipHidesOtherUsers(t *testing.T) {
	env := newTestEnv(t, time.Second)
	_, _ = env.store.CreateSchedule(context.Background(), store.Schedule{
		ID: "sch_1", UserID: "u1", Name: "x", Instruction: "x", Cadence: store.ScheduleCadenceDaily,
		Timezone: "Asia/Shanghai", Hour: 9, Enabled: true,
	})
	resp := env.doAs(authz.Principal{Kind: authz.KindUser, UserID: "u2"}, "PATCH", "/api/schedules/sch_1", `{"enabled":false}`)
	if resp.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.Code)
	}
}
```
- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./backend/internal/controlplane/api -run 'Test.*Schedule' -v`
Expected: FAIL（路由不存在）。

- [ ] **Step 3: 实现**

- 结构：`scheduleInput`（含 `Enabled *bool`）、`schedulePatch`（全指针字段）、`scheduleView`、`scheduleRunView`（`status, at, node_id, session_id, error`，`error` 来自 `ErrorCode/ErrorMsg`）。JSON 字段名按设计文档 §9 的 snake_case；`GET /api/schedules` 返回 `[]scheduleView`。
- 创建时 `Enabled == nil` 视为 `true`；`last_run` 取该计划最新一条 run。
- 路由：

  ```text
  GET    /api/schedules
  POST   /api/schedules
  PATCH  /api/schedules/{id}
  DELETE /api/schedules/{id}
  POST   /api/schedules/{id}/run
  ```

- 校验：name 非空且 ≤100 rune；instruction 去空白非空；cadence daily/weekly；weekly 的 days 非空且 0–6；hour 0–23；minute 0–59；timezone 可解析（空串默认 `Asia/Shanghai`）；notify_mode 默认 `always`，keyword 模式关键词非空。
- 创建：项目 key 必须在当前身份可见的项目索引里（参考 `handleSetProjectPrimaryNode` 的可见性循环；`listVisibleNodes` 拿可见节点 ID，遍历 `ListProjectIndex`，用 `projectkey.Key(row.ProjectID, row.Canonical)` 比对），否则 404。`ID = "sch_" + 16 位 hex`；`NextRunAt = NextOccurrence(...)`。
- PATCH：`GetScheduleFor` 取自己的；应用非 nil 字段（不含 `project_key`，换项目本期不做）；重新校验；时间字段/时区/频率变化或从停用变启用时重算 `NextRunAt`；`UpdateScheduleFor`，false → 404。
- DELETE：`DeleteScheduleFor`，false → 404；成功 204。
- LIST：`ListSchedulesFor` + `ListLastRunsFor` 组装 `scheduleView`；`LastRun` 用 `scheduleRunView`。
- RUN：`a.schedules == nil` → 503；`RunNow` 返回的 run 包成 `scheduleRunView` 200；`ErrScheduleNotFound` → 404。
- `api.New` 末尾加参数并存到 `API.schedules`。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./backend/internal/controlplane/api -run 'Test.*Schedule' -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
gofmt -s -w backend/internal/controlplane/api
git add backend/internal/controlplane/api
git commit -m "feat(controlplane): 增加定时计划接口"
```

---

### Task 8: 装配与启动调度器

**Files:**
- Modify: `backend/internal/controlplane/controlplane.go`（`New`、`Server`、`Run`）
- Test: 现有 `controlplane_test.go`、`api_test.go` 编译与通过

**Interfaces:**
- Consumes: Task 4/5 的 `schedule.NewExecutor`、Task 6 的推送选项、Task 7 的 `api.New` 参数。

- [ ] **Step 1: 提取 router 并装配**

- 把现在内联在 `api.New(...)` 的 `node.NewRouter(registry, deps.Request)` 提取为 `router` 变量。
- `push.NewNotifier(...)` 追加：
  - `push.WithScheduleSession`：`st.ScheduleRunBySession(ctx, nodeID, sessionID)` → `push.ScheduleInfo{Name: sch.Name, NotifyMode: sch.NotifyMode, Keyword: sch.NotifyKeyword}`；出错或不存在返回 false。
  - `push.WithSessionReply`：5 秒超时，`router.Request(ctx, nodeID, "session.messages", {"session_id": sessionID, "limit": 10})`，失败返回空串，成功 `push.AssistantReply(raw)`。
- `exec := schedule.NewExecutor(st, router, schedule.Config{HeartbeatTimeout: cfg.HeartbeatTimeout, RequestTimeout: cfg.RequestTimeout, Failures: notifier})`。
- `api.New(...)` 末尾传 `exec`。
- `Server` 增加 `scheduler *schedule.Executor` 字段并在 `Run` 里 `go s.scheduler.Run(runCtx)`。

- [ ] **Step 2: 编译与现有测试**

Run:

```bash
gofmt -s -w backend/internal/controlplane
go build ./...
go test ./backend/internal/controlplane/... -count=1
```

Expected: 编译通过；现有测试全部 PASS。

- [ ] **Step 3: 提交**

```bash
git add backend/internal/controlplane/controlplane.go
git commit -m "feat(controlplane): 启动项目定时计划调度器"
```

---

### Task 9: 前端 API 客户端

**Files:**
- Modify: `frontend/packages/api/src/types.ts`
- Modify: `frontend/packages/api/src/client.ts`
- Test: `frontend/packages/api/src/client.test.ts`

**Interfaces:**
- Produces（`@lework/api`）:
  - `Schedule`、`ScheduleInput`、`SchedulePatch`、`ScheduleRun`、`ScheduleCadence`、`ScheduleNotifyMode`
  - `ApiClient.listSchedules(): Promise<Schedule[]>`
  - `createSchedule(input: ScheduleInput): Promise<Schedule>`
  - `updateSchedule(id: string, patch: SchedulePatch): Promise<Schedule>`
  - `deleteSchedule(id: string): Promise<unknown>`
  - `runSchedule(id: string): Promise<ScheduleRun>`

- [ ] **Step 1: 写失败测试**

在 `client.test.ts` 新增：

```ts
describe("schedules", () => {
	it("listSchedules 请求 /api/schedules", async () => {
		stubFetch(new Response("[]", { status: 200 }));
		const api = createApiClient();
		await api.listSchedules();
		expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/schedules");
	});

	it("createSchedule 提交完整输入", async () => {
		stubFetch(new Response(JSON.stringify({ id: "sch_1" }), { status: 200 }));
		const api = createApiClient();
		await api.createSchedule({
			project_key: "p1", name: "日记检查", instruction: "检查今天日记",
			timezone: "Asia/Shanghai", cadence: "daily", days_of_week: [],
			hour: 21, minute: 0, notify_mode: "always", notify_keyword: "",
		});
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(init.method).toBe("POST");
		expect(JSON.parse(String(init.body))).toMatchObject({ project_key: "p1", hour: 21 });
	});

	it("runSchedule 编码 id 并返回 run", async () => {
		stubFetch(new Response(JSON.stringify({ status: "sent", at: "2026-11-30T13:00:00Z" }), { status: 200 }));
		const api = createApiClient();
		await expect(api.runSchedule("sch_1")).resolves.toMatchObject({ status: "sent" });
		expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/schedules/sch_1/run");
	});
});
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd frontend && pnpm --filter @lework/api test`
Expected: FAIL（方法不存在）。

- [ ] **Step 3: 实现**

- 类型放 `types.ts`，方法加到 `ApiClient` 接口与 `createApiClient` 实现（`request<...>`）。
  - `ScheduleRun = { status: "pending" | "sent" | "failed" | "skipped"; at: string; node_id?: string; session_id?: string; error?: string }`
  - `ScheduleInput` 含可选 `enabled?: boolean`；`Schedule` 的 `next_run_at` / `last_run` 允许 `null`。
- PATCH 用 `request<Schedule>("/api/schedules/"+id, {method:"PATCH", body: JSON.stringify(patch)})`。
- DELETE 用 `request<unknown>(..., {method:"DELETE"})`。

- [ ] **Step 4: 运行测试与类型检查**

Run: `cd frontend && pnpm --filter @lework/api test && pnpm --filter @lework/api typecheck`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/api/src/types.ts frontend/packages/api/src/client.ts frontend/packages/api/src/client.test.ts
git commit -m "feat(api): 增加定时计划客户端接口"
```

---

### Task 10: 前端计划文案与校验

**Files:**
- Create: `frontend/packages/control-ui/src/console-app/control-plane/schedule-model.ts`
- Test: `frontend/packages/control-ui/src/console-app/control-plane/schedule-model.test.ts`

**Interfaces:**
- Produces:
  - `cadenceLabel(s: Schedule): string`
  - `lastRunLabel(run?: ScheduleRun): string`
  - `validateScheduleDraft(d: ScheduleDraft): string | null`
  - `toScheduleInput(d: ScheduleDraft, projectKey: string): ScheduleInput`
  - `type ScheduleDraft = { name: string; instruction: string; cadence: ScheduleCadence; daysOfWeek: number[]; hour: number; minute: number; timezone: string; notifyMode: ScheduleNotifyMode; notifyKeyword: string; enabled: boolean }`

- [ ] **Step 1: 写失败测试**

```ts
const draft: ScheduleDraft = {
	name: "日记检查", instruction: "检查今天日记", cadence: "daily", daysOfWeek: [],
	hour: 21, minute: 0, timezone: "Asia/Shanghai", notifyMode: "always", notifyKeyword: "", enabled: true,
};

it("daily 显示每天时间", () => {
	expect(cadenceLabel({ cadence: "daily", hour: 21, minute: 0, days_of_week: [] } as Schedule)).toBe("每天 21:00");
});
it("weekly 显示星期", () => {
	expect(cadenceLabel({ cadence: "weekly", hour: 9, minute: 5, days_of_week: [1, 3] } as Schedule)).toBe("每周一、三 09:05");
});
it("skipped 展开原因", () => {
	expect(lastRunLabel({ status: "skipped", at: "", error: "no online node" })).toContain("已跳过");
});
it("关键词模式必须填关键词", () => {
	expect(validateScheduleDraft({ ...draft, notifyMode: "keyword", notifyKeyword: " " })).not.toBeNull();
});
it("toScheduleInput 去空白", () => {
	expect(toScheduleInput({ ...draft, name: "  日记  " }, "p1").name).toBe("日记");
});
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd frontend && pnpm --filter @lework/control-ui test -- schedule-model`
Expected: FAIL（模块不存在）。

- [ ] **Step 3: 实现**

- 星期名称 `["日","一","二","三","四","五","六"]`；时间补零。
- `lastRunLabel`：`sent` → “已触发”；`failed` → “失败”；`skipped` → “已跳过”；`pending` → “排队中”。
- 校验与后端一致（name/instruction 非空、weekly 至少一天、hour/minute 范围、keyword 模式关键词非空）。
- `toScheduleInput` 保留 `project_key`，`days_of_week` 仅在 weekly 时传。

- [ ] **Step 4: 运行测试**

Run: `cd frontend && pnpm --filter @lework/control-ui test -- schedule-model`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/control-ui/src/console-app/control-plane/schedule-model.ts frontend/packages/control-ui/src/console-app/control-plane/schedule-model.test.ts
git commit -m "feat(control-ui): 增加定时计划表单模型"
```

---

### Task 11: 项目页计划区块

**Files:**
- Create: `frontend/packages/control-ui/src/console-app/control-plane/schedule-section.tsx`
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/project-view.tsx`
- Test: `frontend/packages/control-ui/src/console-app/control-plane/schedule-section.test.tsx`
- Test: `frontend/packages/control-ui/src/console-app/control-plane/project-view.test.tsx`

- [ ] **Step 1: 写失败测试**

`schedule-section.test.tsx`（mock `useControlApi`，参考 `project-view.test.tsx`）：

```tsx
it("列出计划并展示频率与最近触发", async () => {
	render(<ScheduleSection projectKey="p1" online onOpenSession={vi.fn()} />);
	expect(await screen.findByText("日记检查")).toBeTruthy();
	expect(screen.getByText("每天 21:00")).toBeTruthy();
	expect(screen.getByText(/已触发/)).toBeTruthy();
});

it("新建计划提交输入", async () => {
	render(<ScheduleSection projectKey="p1" online onOpenSession={vi.fn()} />);
	fireEvent.click(await screen.findByRole("button", { name: "新建" }));
	fireEvent.change(screen.getByLabelText("名称"), { target: { value: "日记检查" } });
	fireEvent.change(screen.getByLabelText("Prompt"), { target: { value: "检查今天日记" } });
	fireEvent.click(screen.getByRole("button", { name: "保存" }));
	await waitFor(() => expect(mockClient.createSchedule).toHaveBeenCalled());
});

it("立即运行成功后打开会话", async () => {
	mockClient.runSchedule.mockResolvedValue({ status: "sent", at: "", node_id: "n1", session_id: "s1" });
	const onOpenSession = vi.fn();
	render(<ScheduleSection projectKey="p1" online onOpenSession={onOpenSession} />);
	fireEvent.click(await screen.findByRole("button", { name: "立即运行" }));
	await waitFor(() => expect(onOpenSession).toHaveBeenCalledWith("n1", "s1"));
});

it("节点离线时禁用立即运行", async () => {
	render(<ScheduleSection projectKey="p1" online={false} onOpenSession={vi.fn()} />);
	const button = await screen.findByRole("button", { name: "立即运行" });
	expect(button).toBeDisabled();
});
```

`project-view.test.tsx` 的 `mockClient` 增加 `listSchedules: vi.fn()`，`beforeEach` 里 `mockResolvedValue([])`。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd frontend && pnpm --filter @lework/control-ui test -- schedule-section project-view`
Expected: FAIL。

- [ ] **Step 3: 实现**

- `ScheduleSection` props：`projectKey: string; online: boolean; onOpenSession: (nodeID, sessionID) => void`。
- 挂载时 `client.listSchedules()`，只渲染 `project_key === projectKey`。
- 行内容：名称、`cadenceLabel`、启停开关（PATCH `{enabled}`）、`lastRunLabel`、按钮“立即运行 / 编辑 / 删除”。
- 对话框：名称、Prompt textarea、频率 select、weekday 多选（weekly 时）、时间（两个 number input）、时区（默认 `Intl.DateTimeFormat().resolvedOptions().timeZone`）、推送方式 select、关键词 input（keyword 时）。
- “立即运行”：`runSchedule` 返回 `sent` 且有 session → 调 `onOpenSession`；`failed`/`skipped` → 在区块里展示错误文本。
- 删除用确认 Dialog；成功后重载列表。
- 在线为 false 时禁用“立即运行”并提示“没有在线节点”。
- `ProjectView` 在 `<Composer>` 与会话 `<section>` 之间渲染 `<ScheduleSection projectKey={project.key} online={resolved?.online ?? false} onOpenSession={onOpenSession} />`。

- [ ] **Step 4: 运行测试与类型检查**

Run:

```bash
cd frontend
pnpm --filter @lework/control-ui test -- schedule-section project-view
pnpm --filter @lework/control-ui typecheck
```

Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/control-ui/src/console-app/control-plane
git commit -m "feat(control-ui): 项目页增加定时计划"
```

---

### Task 12: 多实例集成测试

**Files:**
- Modify: `backend/internal/controlplane/multi_instance_integration_test.go`

**Interfaces:**
- Consumes: 现有 `startInstance` / 假 agent / `store.OpenPostgres` 等辅助（参考同文件 `TestCrossInstanceEventsReachSSE`）。

- [ ] **Step 1: 写失败测试**

新增 `TestScheduleRunsOnceAcrossInstances`（`//go:build integration`）：

1. 起两个实例 A/B（共享 PostgreSQL + NATS），假 agent 连 B。
2. 在共享 store 写入一个项目索引 `p_key` → agent 节点 → canonical，并写一条 `NextRunAt = now-1m` 的计划（节点 `last_seen` 设为 `now`，落在心跳窗口内）。
3. 假 agent 对 `session.list` 返回空数组、`session.create` 返回 `{"id":"s1"}`、`session.rename` 返回 `null`、`session.prompt` 返回 `"receipt"`；等 B 的假 agent 收到 `session.prompt`（最多 60s，调度器 tick 是 30s）；断言 A/B 合计只调用一次。
4. 断言 `schedule_runs` 里该 `(schedule_id, occurrence_key)` 只有一行且状态为 `sent`。

- [ ] **Step 2: 运行确认失败/skip**

Run: `go test -tags integration ./backend/internal/controlplane -run TestScheduleRunsOnceAcrossInstances -count=1`
Expected: 无 `LEWORK_TEST_DATABASE_URL` 时 SKIP；有依赖时先 FAIL（行为未接通）。

- [ ] **Step 3: 实现测试**

按现有文件里的实例启动与伪造 agent 辅助接线；计划调度器在实例 `Run` 后自然启动。不要 truncate 共享表，只清理自己写入的 `schedules/schedule_runs` 行。

- [ ] **Step 4: 运行**

Run: `go test -tags integration ./backend/internal/controlplane -run TestScheduleRunsOnceAcrossInstances -count=1`
Expected: 有依赖时 PASS，无依赖时 SKIP。

- [ ] **Step 5: 提交**

```bash
gofmt -s -w backend/internal/controlplane/multi_instance_integration_test.go
git add backend/internal/controlplane/multi_instance_integration_test.go
git commit -m "test(controlplane): 覆盖定时计划的多实例防重"
```

---

### Task 13: 全量验证

- [ ] **Step 1: 后端**

```bash
gofmt -s -w .
go vet ./...
go build ./...
go test -p 1 ./...
```

Expected: 全部通过（`gofmt -l .` 为空）。

- [ ] **Step 2: 前端**

```bash
cd frontend
pnpm install --frozen-lockfile --ignore-scripts
pnpm typecheck
pnpm --filter @lework/api test
pnpm --filter @lework/control-ui test
```

Expected: 全部通过。

- [ ] **Step 3: 检查工作区**

```bash
cd ..
git status
```

Expected: 只有本次改动；没有 `bundles/`、`docs/superpowers/`、前端 `out/`/`.next/` 等被忽略文件被暂存。

- [ ] **Step 4: 最终提交（如还有未提交改动）**

```bash
git add <清单>
git commit -m "chore(controlplane): 完成项目定时计划收尾"
```
