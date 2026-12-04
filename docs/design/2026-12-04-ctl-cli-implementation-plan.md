# lework ctl Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让节点上的 OpenCode 通过 `lework ctl` 以节点身份增删改查本项目计划任务，接口带版本与能力协商。

**Architecture:** 新增 `/api/ctl/v1` 路由，自我认证节点凭证（不经过浏览器认证中间件），作用域收敛到本节点及其 owner；CLI 复用同一个 `lework` 二进制，通过 `backend/internal/ctlclient` 访问；控制面地址由 agent 写入 `$XDG_STATE_HOME/lework/control-plane.json`。为支持"每隔 N 小时"，先给计划补 `interval` 频率。

**Tech Stack:** Go 1.25、cobra、GORM（PostgreSQL / 测试用 SQLite）、net/http、Next.js/Expo 前端（仅展示与类型）。

**Spec:** `docs/design/2026-12-04-ctl-cli-design.md`

## Global Constraints

- 提交前依次执行：`gofmt -s -w .`、`go vet ./...`、`go build ./...`、`go test -p 1 ./...`。
- 前端改动：`cd frontend && pnpm -r typecheck && pnpm --filter @lework/control-ui test`。
- 库代码禁止 `panic`、`os.Exit`、`lifecycle`、`log.Fatal`；错误用 `fmt.Errorf("...: %w", err)` 包装。
- import 分三组：标准库 → 第三方 → `github.com/insmtx/lework/...`；单行 <120 字符。
- 业务数据不以 `map[string]interface{}` 跨层传递。
- 日志、错误文本不得包含节点凭证、prompt 正文。
- 新列/新表由 GORM AutoMigrate 处理；本计划不删列、不改名。
- 接口契约放在 `backend/pkg/ctlapi`，CLI 与服务端共用同一套类型，禁止各写一份 JSON 结构。
- 破坏性变更只能通过 `/api/ctl/v2` 发生；v1 内只增不改。

## Review Focus

1. 节点凭证打浏览器 `/api/**` 必须仍是 401 —— 认证面串了就等于把节点变成管理员。测试在 Task 5。
2. `interval` 连同 `days_of_week`/`hour`/`minute` 一起提交时必须被拒绝，而不是被静默清零成另一条计划。测试在 Task 2。
3. CLI 能看到/改到同节点上别人的计划 —— `user_id` 过滤不能因为"只有一个节点"而漏掉。测试在 Task 7。
4. 节点离线错过多个间隔窗口后，恢复时只跳过一个未来时刻，不补跑、不连发。测试在 Task 1。
5. 旧服务端没有 `meta.features` 时，新 CLI 必须本地报错停止，而不是发出一个对方会误读的请求。测试在 Task 8。
6. 从界面编辑一条 interval 计划后，不能把它悄悄变成 daily。测试在 Task 3。

---

### Task 1: interval 频率与下一次触发

**Files:**
- Modify: `backend/internal/controlplane/store/schedules.go`（常量与 `Schedule` 字段）
- Modify: `backend/internal/controlplane/schedule/next.go`
- Test: `backend/internal/controlplane/schedule/next_test.go`

**Interfaces:**
- Consumes: 现有 `NextOccurrence(sch store.Schedule, after time.Time) (time.Time, error)`。
- Produces: `store.ScheduleCadenceInterval = "interval"`、`Schedule.IntervalMinutes int`；`NextOccurrence` 支持该频率，锚点是 `sch.NextRunAt`。

- [ ] **Step 1: 写失败测试**

```go
func TestNextOccurrenceIntervalAnchorsOnNextRunAt(t *testing.T) {
	anchor := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	sch := store.Schedule{Cadence: store.ScheduleCadenceInterval, IntervalMinutes: 120, Timezone: "Asia/Shanghai", NextRunAt: &anchor}

	cases := []struct {
		name  string
		after time.Time
		want  time.Time
	}{
		{"within window", anchor.Add(30 * time.Minute), anchor.Add(120 * time.Minute)},
		{"exactly on boundary", anchor.Add(120 * time.Minute), anchor.Add(240 * time.Minute)},
		{"missed many windows", anchor.Add(5 * time.Hour), anchor.Add(6 * time.Hour)},
	}
	for _, tc := range cases {
		got, err := NextOccurrence(sch, tc.after)
		if err != nil || !got.Equal(tc.want) {
			t.Fatalf("%s: got %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}
}

func TestNextOccurrenceIntervalWithoutAnchorStartsAfter(t *testing.T) {
	sch := store.Schedule{Cadence: store.ScheduleCadenceInterval, IntervalMinutes: 90, Timezone: "Asia/Shanghai"}
	after := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	got, err := NextOccurrence(sch, after)
	if err != nil || !got.Equal(after.Add(90*time.Minute)) {
		t.Fatalf("got %v, %v; want %v", got, err, after.Add(90*time.Minute))
	}
}

func TestNextOccurrenceIntervalRejectsNonPositive(t *testing.T) {
	_, err := NextOccurrence(store.Schedule{Cadence: store.ScheduleCadenceInterval, Timezone: "Asia/Shanghai"}, time.Now())
	if err == nil {
		t.Fatal("zero interval must fail")
	}
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./backend/internal/controlplane/schedule -run TestNextOccurrenceInterval -v`
Expected: 编译失败，`store.ScheduleCadenceInterval` 未定义。

- [ ] **Step 3: 实现**

`store/schedules.go`：常量区加 `ScheduleCadenceInterval = "interval"`；`Schedule` 在 `Minute` 之后加 `IntervalMinutes int`。

`next.go` 的 switch 加分支并实现：

```go
func nextInterval(minutes int, anchor *time.Time, after time.Time) (time.Time, error) {
	if minutes <= 0 {
		return time.Time{}, fmt.Errorf("interval cadence: interval_minutes must be positive")
	}
	step := time.Duration(minutes) * time.Minute
	base := after
	if anchor != nil {
		base = *anchor
	}
	if base.After(after) {
		return base.UTC(), nil
	}
	k := after.Sub(base)/step + 1
	return base.Add(k * step).UTC(), nil
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./backend/internal/controlplane/schedule -run TestNextOccurrence -v`
Expected: PASS（原有 daily/weekly 用例也保持通过）。

- [ ] **Step 5: 提交**

```bash
git add backend/internal/controlplane/store/schedules.go backend/internal/controlplane/schedule/next.go backend/internal/controlplane/schedule/next_test.go
git commit -m "feat(schedule): 支持固定间隔频率"
```

---

### Task 2: API 接受 interval

**Files:**
- Modify: `backend/internal/controlplane/api/schedules.go:39-70`（视图/入参结构）、`normalizeSchedule`
- Test: `backend/internal/controlplane/api/schedules_test.go`

**Interfaces:**
- Consumes: 任务 1 的 `store.ScheduleCadenceInterval` 与 `IntervalMinutes`。
- Produces: `scheduleView.IntervalMinutes`、`scheduleInput.IntervalMinutes`、`schedulePatch.IntervalMinutes`，JSON 名均为 `interval_minutes`；`normalizeSchedule` 对 interval 做互斥校验。

- [ ] **Step 1: 写失败测试**

```go
func TestCreateIntervalSchedule(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	env.addNode("n1")

	resp := env.do("POST", "/api/schedules", `{"project_key":"p1","name":"巡检","instruction":"检查","timezone":"Asia/Shanghai","cadence":"interval","interval_minutes":120}`)
	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", resp.Code, resp.Body.String())
	}
	var view scheduleView
	if err := json.Unmarshal(resp.Body.Bytes(), &view); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if view.Cadence != "interval" || view.IntervalMinutes != 120 {
		t.Fatalf("view = %+v", view)
	}
	if view.Hour != 0 || view.Minute != 0 || len(view.DaysOfWeek) != 0 {
		t.Fatalf("interval must clear time fields: %+v", view)
	}
	if view.NextRunAt == nil {
		t.Fatal("next_run_at must be set")
	}
}

func TestCreateIntervalScheduleRejectsBadValues(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	env.addNode("n1")
	for _, body := range []string{
		`{"project_key":"p1","name":"x","instruction":"y","cadence":"interval","interval_minutes":0}`,
		`{"project_key":"p1","name":"x","instruction":"y","cadence":"interval","interval_minutes":20000}`,
		`{"project_key":"p1","name":"x","instruction":"y","cadence":"interval","interval_minutes":60,"days_of_week":[1]}`,
		`{"project_key":"p1","name":"x","instruction":"y","cadence":"interval","interval_minutes":60,"minute":10}`,
	} {
		if resp := env.do("POST", "/api/schedules", body); resp.Code != http.StatusBadRequest {
			t.Fatalf("body %s: status = %d", body, resp.Code)
		}
	}
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./backend/internal/controlplane/api -run TestCreateIntervalSchedule -v`
Expected: FAIL，`cadence must be daily or weekly`。

- [ ] **Step 3: 实现**

- 三个结构体加 `IntervalMinutes int \`json:"interval_minutes"\``；`scheduleViewOf` 带上它。
- `normalizeSchedule` 改为：

```go
switch sch.Cadence {
case store.ScheduleCadenceDaily:
	sch.DaysOfWeek = nil
	sch.IntervalMinutes = 0
case store.ScheduleCadenceWeekly:
	days, err := normalizeScheduleDays(sch.DaysOfWeek)
	if err != nil {
		return err
	}
	sch.DaysOfWeek = days
	sch.IntervalMinutes = 0
case store.ScheduleCadenceInterval:
	if sch.IntervalMinutes < 5 || sch.IntervalMinutes > 10080 {
		return errors.New("interval_minutes must be between 5 and 10080")
	}
	if len(sch.DaysOfWeek) != 0 || sch.Hour != 0 || sch.Minute != 0 {
		return errors.New("interval cadence does not accept days_of_week, hour or minute")
	}
default:
	return errors.New("cadence must be daily, weekly or interval")
}
```

并把 `hour/minute` 的范围校验移进 daily/weekly 分支（interval 时它们恒为 0）。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./backend/internal/controlplane/api -run 'TestCreateIntervalSchedule|TestCreateAndListSchedule|TestCreateScheduleRejectsBadInput' -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add backend/internal/controlplane/api/schedules.go backend/internal/controlplane/api/schedules_test.go
git commit -m "feat(schedule): 接口支持固定间隔频率"
```

---

### Task 3: 前端识别 interval

**Files:**
- Modify: `frontend/packages/api/src/types.ts:300-345`
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/schedule-model.ts`
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/schedule-section.tsx`
- Modify: `frontend/apps/mobile/src/ui/schedule-panel.tsx`
- Test: `frontend/packages/control-ui/src/console-app/control-plane/schedule-model.test.ts`

**Interfaces:**
- Consumes: 任务 2 的 `interval_minutes`。
- Produces: `ScheduleCadence = "daily" | "weekly" | "interval"`；`cadenceLabel` 对 interval 输出 `每 2 小时` / `每 30 分钟`。

- [ ] **Step 1: 写失败测试**

```ts
it("labels interval cadence", () => {
	expect(cadenceLabel(schedule({ cadence: "interval", interval_minutes: 120 }))).toBe("每 2 小时");
	expect(cadenceLabel(schedule({ cadence: "interval", interval_minutes: 30 }))).toBe("每 30 分钟");
});
```

- [ ] **Step 2: 运行并确认失败**

Run: `cd frontend && pnpm --filter @lework/control-ui test -- schedule-model`
Expected: FAIL，interval 走了 weekly 分支。

- [ ] **Step 3: 实现**

- `types.ts`：`ScheduleCadence` 加 `"interval"`；`Schedule` 与 draft 类型加 `interval_minutes: number`。
- `schedule-model.ts`：`interval` 分支，整除 60 输出小时、否则输出分钟；`toScheduleInput` 在非 interval 时写 `interval_minutes: 0`，interval 时写 `days_of_week: []`、`hour: 0`、`minute: 0`。
- 两个编辑器（`schedule-section.tsx`、`schedule-panel.tsx`）：cadence 选项加 `interval`，选中时显示"间隔（分钟）"数字输入并隐藏星期/时分；提交时带上 `interval_minutes`。默认 draft 的 `interval_minutes` 为 60。

- [ ] **Step 4: 运行确认通过**

Run: `cd frontend && pnpm -r typecheck && pnpm --filter @lework/control-ui test`
Expected: 全部 PASS。

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/api/src/types.ts frontend/packages/control-ui/src/console-app/control-plane frontend/apps/mobile/src/ui/schedule-panel.tsx
git commit -m "feat(schedule): 前端支持固定间隔频率"
```

---

### Task 4: 节点身份与作用域

**Files:**
- Modify: `backend/internal/controlplane/store/members.go`
- Create: `backend/internal/controlplane/authz/ctl.go`
- Test: `backend/internal/controlplane/authz/ctl_test.go`、`backend/internal/controlplane/store/members_test.go`

**Interfaces:**
- Consumes: `store.LookupNodeByCredential(ctx, hash)`、`authn.HashToken(raw)`、`store.NodeRole`。
- Produces:
  - `store.NodeOwner(ctx, nodeID) (string, bool, error)`
  - `authz.KindNode = "node"`
  - `authz.ErrNodeUnclaimed`
  - `authz.ResolveNodeCredential(ctx, st, raw) (Principal, bool, error)`（Principal 带 `UserID` = owner）
  - `authz.CtlOp` 与 `authz.CtlAllowed(p Principal, op CtlOp) bool`

- [ ] **Step 1: 写失败测试**

`store/members_test.go`：

```go
func TestNodeOwnerReturnsOwnerRow(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	n, err := s.UpsertLegacyNode(ctx, Node{Name: "n1"})
	if err != nil {
		t.Fatalf("upsert node: %v", err)
	}
	_ = s.AddNodeMember(ctx, NodeMember{NodeID: n.ID, UserID: "u_member", Role: NodeRoleMember})
	_ = s.AddNodeMember(ctx, NodeMember{NodeID: n.ID, UserID: "u_owner", Role: NodeRoleOwner})

	owner, ok, err := s.NodeOwner(ctx, n.ID)
	if err != nil || !ok || owner != "u_owner" {
		t.Fatalf("owner = %q, %v, %v; want u_owner", owner, ok, err)
	}
	if _, ok, _ := s.NodeOwner(ctx, "node_missing"); ok {
		t.Fatal("missing node must report no owner")
	}
}
```

`authz/ctl_test.go`（`package authz_test`，沿用同目录 `newTestStore`）：

```go
func TestCtlAllowedIsDefaultDeny(t *testing.T) {
	p := authz.Principal{Kind: authz.KindNode, NodeID: "n1", UserID: "u1"}
	if p.IsAdmin() {
		t.Fatal("node principal must never be admin")
	}
	for _, op := range []authz.CtlOp{authz.CtlNodeWrite, authz.CtlDeviceWrite, authz.CtlAdmin} {
		if authz.CtlAllowed(p, op) {
			t.Fatalf("%s must be denied", op)
		}
	}
	for _, op := range []authz.CtlOp{authz.CtlNodeRead, authz.CtlProjectRead, authz.CtlScheduleRead, authz.CtlScheduleWrite, authz.CtlScheduleRun} {
		if !authz.CtlAllowed(p, op) {
			t.Fatalf("%s must be allowed", op)
		}
	}
	if authz.CtlAllowed(authz.Principal{Kind: "something_new"}, authz.CtlScheduleRead) {
		t.Fatal("unknown principal must be denied")
	}
}

func TestResolveNodeCredentialMapsOwner(t *testing.T) {
	// 用真实 hash 写入节点凭证，断言 KindNode 且 UserID 为 owner；
	// 未认领节点返回 ErrNodeUnclaimed；未知凭证返回 ok=false 且无错误。
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./backend/internal/controlplane/authz -run 'TestCtl|TestResolveNodeCredential' -v`
Expected: 编译失败，符号未定义。

- [ ] **Step 3: 实现**

`store/members.go`：

```go
// NodeOwner 返回节点的 owner 账号；未认领或只有 member 时 ok 为 false。
func (s *Store) NodeOwner(ctx context.Context, nodeID string) (string, bool, error)
```

查询 `node_members` where `node_id = ? AND role = 'owner'`，`Order("created_at ASC")`，`Limit(1)`，用 `Find` 而不是 `First`。

`authz/ctl.go`：

```go
const KindNode = "node"

var ErrNodeUnclaimed = errors.New("node has no owner")

type CtlOp string

const (
	CtlNodeRead      CtlOp = "node.read"
	CtlProjectRead   CtlOp = "project.read"
	CtlScheduleRead  CtlOp = "schedule.read"
	CtlScheduleWrite CtlOp = "schedule.write"
	CtlScheduleRun   CtlOp = "schedule.run"
	CtlNodeWrite     CtlOp = "node.write"
	CtlDeviceWrite   CtlOp = "device.write"
	CtlAdmin         CtlOp = "admin"
)

func ResolveNodeCredential(ctx context.Context, st *store.Store, raw string) (Principal, bool, error)
func CtlAllowed(p Principal, op CtlOp) bool
```

`ResolveNodeCredential`：空串 → `(zero,false,nil)`；`st.LookupNodeByCredential(ctx, authn.HashToken(raw))` 未命中 → `(zero,false,nil)`；`st.NodeOwner` 无 owner → `(zero,false,ErrNodeUnclaimed)`；否则 `Principal{Kind: KindNode, NodeID: node.ID, UserID: owner}, true, nil`。

`CtlAllowed`：`KindNode` 且 `NodeID != ""` 时按上表放行五个 op，其余一律 false，default deny。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./backend/internal/controlplane/authz ./backend/internal/controlplane/store -run 'TestCtl|TestResolveNodeCredential|TestNodeOwner' -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add backend/internal/controlplane/authz/ctl.go backend/internal/controlplane/authz/ctl_test.go backend/internal/controlplane/store/members.go backend/internal/controlplane/store/members_test.go
git commit -m "feat(authz): 增加节点身份与 ctl 作用域"
```

---

### Task 5: ctl 路由、认证与 meta

**Files:**
- Create: `backend/pkg/ctlapi/types.go`
- Create: `backend/internal/controlplane/api/ctl.go`
- Modify: `backend/internal/controlplane/api/api.go:149`（`Register` 末尾调用 `RegisterCtl`）
- Modify: `backend/internal/controlplane/api/api.go`（`AuthConfig` 增加 `ServerVersion`）
- Modify: `backend/internal/controlplane/config/config.go`（`Config.ServerVersion`，默认 `"dev"`）
- Modify: `backend/cmd/lework/serve.go`、`backend/cmd/lework/all.go`（写入 `version`）
- Modify: `backend/internal/controlplane/auth.go`（`authExemptPath`）
- Test: `backend/internal/controlplane/api/ctl_test.go`、`backend/internal/controlplane/authz/ctl_test.go`、`backend/internal/controlplane/auth_test.go`

**Interfaces:**
- Consumes: 任务 4 的 `authz.ResolveNodeCredential`、`ErrNodeUnclaimed`、`CtlAllowed`。
- Produces:
  - `ctlapi` 的 `APIVersion`、`Meta`、`Envelope`、`Error`、错误码常量
  - `api.AuthConfig.ServerVersion string`（`controlplane.New` 透传给 `api.New`）
  - `(*api.API).RegisterCtl(mux *http.ServeMux)`（由 `Register` 调用，浏览器与 ctl 路由一次挂载完成）
  - `(*api.API).ctl(fn func(http.ResponseWriter, *http.Request, authz.Principal)) http.HandlerFunc`
  - `writeCtlError(w, status int, code, message string)`

- [ ] **Step 1: 写失败测试**

`api/ctl_test.go`：

```go
func TestCtlMetaRequiresNodeCredential(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	if resp := env.serveWith("127.0.0.1:1", "", "GET", "/api/ctl/v1/meta", ""); resp.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", resp.Code)
	}
}

func TestCtlMetaReturnsNodeAndFeatures(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	node, raw := env.claimNodeForUser("n1", "u1") // 新增测试辅助：写凭证 + owner 行

	resp := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/meta", "")
	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", resp.Code, resp.Body.String())
	}
	var body struct{ Data ctlapi.Meta `json:"data"` }
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Data.APIVersion != ctlapi.APIVersion || body.Data.NodeID != node.ID || body.Data.Owner != "u1" {
		t.Fatalf("meta = %+v", body.Data)
	}
	if !slices.Contains(body.Data.Features, ctlapi.FeatureSchedules) {
		t.Fatalf("features = %v", body.Data.Features)
	}
}

func TestCtlMetaRejectsUnclaimedNode(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	_, raw := env.claimNodeForUser("n1", "") // owner 为空 → 不写 node_members
	resp := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/meta", "")
	if resp.Code != http.StatusUnauthorized || !strings.Contains(resp.Body.String(), "node_unclaimed") {
		t.Fatalf("status = %d body = %s", resp.Code, resp.Body.String())
	}
}
```

`authz/ctl_test.go`（浏览器面回归，钉住"节点凭证不是通用身份"）：

```go
func TestResolverIgnoresNodeCredential(t *testing.T) {
	st := newTestStore(t)
	node, err := st.UpsertLegacyNode(ctx, store.Node{Name: "n1"})
	if err != nil {
		t.Fatalf("upsert node: %v", err)
	}
	raw, hash, err := authn.NewToken()
	if err != nil {
		t.Fatalf("token: %v", err)
	}
	if err := st.SetNodeCredential(ctx, node.ID, hash); err != nil {
		t.Fatalf("set credential: %v", err)
	}

	req := httptest.NewRequest("GET", "/api/schedules", nil)
	req.Header.Set("Authorization", "Bearer "+raw)
	if _, ok, err := (authz.Resolver{Store: st}).Resolve(req); err != nil || ok {
		t.Fatalf("node credential resolved as ok=%v err=%v; want rejected", ok, err)
	}
}
```

`controlplane/auth_test.go`：

```go
func TestAuthExemptPathCtlPrefix(t *testing.T) {
	if !authExemptPath("/api/ctl/v1/schedules") {
		t.Fatal("ctl routes must self-authenticate")
	}
	if authExemptPath("/api/schedules") {
		t.Fatal("browser routes must stay protected")
	}
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./backend/internal/controlplane/api -run 'TestCtl|TestNodeCredentialIsRejected' -v`
Expected: FAIL，路由 401 但 `/api/ctl/v1/meta` 404/401 无法区分；包未定义。

- [ ] **Step 3: 实现**

`backend/pkg/ctlapi/types.go`：

```go
const APIVersion = "v1"

const (
	FeatureSchedules = "schedules"
	FeatureProjects  = "projects"
	FeatureRun       = "run"
)

const (
	CodeUnauthenticated = "unauthenticated"
	CodeForbidden       = "forbidden"
	CodeNotFound        = "not_found"
	CodeInvalidArgument = "invalid_argument"
	CodeConflict        = "conflict"
	CodeUnavailable     = "unavailable"
	CodeUnsupported     = "unsupported"
	CodeInternal        = "internal"
	CodeNodeUnclaimed   = "node_unclaimed"
)

type Envelope struct {
	Schema string          `json:"schema"`
	OK     bool            `json:"ok"`
	Data   json.RawMessage `json:"data,omitempty"`
	Error  *Error          `json:"error,omitempty"`
}

type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Meta struct {
	APIVersion    string   `json:"api_version"`
	ServerVersion string   `json:"server_version"`
	NodeID        string   `json:"node_id"`
	Owner         string   `json:"owner"`
	Scopes        []string `json:"scopes"`
	Features      []string `json:"features"`
	Warnings      []string `json:"warnings"`
}
```

`api/ctl.go`：

```go
func (a *API) RegisterCtl(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ctl/v1/meta", a.ctl(a.handleCtlMeta))
}

// ctlBearer 只接受 Bearer；ctl 路由不使用 cookie 或 enrollment token。
func ctlBearer(r *http.Request) (string, bool) {
	raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return strings.TrimSpace(raw), ok && strings.TrimSpace(raw) != ""
}

func (a *API) ctl(fn func(http.ResponseWriter, *http.Request, authz.Principal)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw, ok := ctlBearer(r)
		if !ok {
			writeCtlError(w, http.StatusUnauthorized, ctlapi.CodeUnauthenticated, "node credential required")
			return
		}
		p, ok, err := authz.ResolveNodeCredential(r.Context(), a.store, raw)
		switch {
		case errors.Is(err, authz.ErrNodeUnclaimed):
			writeCtlError(w, http.StatusUnauthorized, ctlapi.CodeNodeUnclaimed, "node has no owner")
			return
		case err != nil:
			writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
			return
		case !ok:
			writeCtlError(w, http.StatusUnauthorized, ctlapi.CodeUnauthenticated, "invalid credential")
			return
		}
		fn(w, r, p)
	}
}
```

`api/api.go` 的 `Register` 末尾加 `a.RegisterCtl(mux)`（测试装配与生产装配都走同一处）。

`handleCtlMeta` 返回 `{"schema":"v1","ok":true,"data":{api_version, server_version, node_id, owner, scopes, features, warnings}}`——成功路径也必须走 `ctlapi.Envelope`（`Schema` 取 `ctlapi.APIVersion`，`OK` 为 true），不得手写裸 `{"data":...}`；`writeCtlError` 同样填 `schema` 与 `ok:false`。`features` 为 `[schedules, projects, run]`，`scopes` 为 `["node.read","project.read","schedule.read","schedule.write","schedule.run"]`，`server_version` 取 `a.authCfg.ServerVersion`。

版本注入：`api.AuthConfig` 增加 `ServerVersion string`；`controlplaneconfig.Config` 增加 `ServerVersion string`（`Default()` 填 `"dev"`）；`controlplane.New` 组装 `api.AuthConfig` 时带上它；`serve.go` 与 `all.go` 在调用前执行 `cfg.ServerVersion = version`。

`auth.go` 的 `authExemptPath` 在精确匹配 `switch` 之前加：

```go
if strings.HasPrefix(path, "/api/ctl/") {
	return true // ctl 路由自行校验节点凭证
}
```

`api/api.go` 的 `Register` 已在任务 5 调用 `RegisterCtl`，这里不再改 `controlplane.go`。

测试辅助 `env.claimNodeForUser(name, userID) (store.Node, string)`：`addNode` → 生成随机凭证 → `store.SetNodeCredential(ctx, id, authn.HashToken(raw))` → `AddNodeMember(owner)`。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./backend/internal/controlplane/api -run 'TestCtl|TestNodeCredentialIsRejected' -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add backend/pkg/ctlapi backend/internal/controlplane/api/ctl.go backend/internal/controlplane/api/ctl_test.go backend/internal/controlplane/auth.go backend/internal/controlplane/controlplane.go
git commit -m "feat(ctl): 新增节点凭证认证的 v1 路由与 meta"
```

---

### Task 6: ctl 只读端点

**Files:**
- Modify: `backend/pkg/ctlapi/types.go`（`Node`、`Project`、`Schedule`、`Run`、`ScheduleInput`、`SchedulePatch`）
- Modify: `backend/internal/controlplane/api/ctl.go`
- Test: `backend/internal/controlplane/api/ctl_test.go`

**Interfaces:**
- Consumes: `a.store.ListProjectIndex`、`a.store.ListSchedulesFor`、`a.store.GetScheduleFor`、`a.store.ListLastRunsFor`、`a.store.NodeByID`、`normalizeSchedule`。
- Produces: `GET /api/ctl/v1/node`、`GET /api/ctl/v1/projects`、`GET /api/ctl/v1/schedules[?project=]`、`GET /api/ctl/v1/schedules/{id}`、`a.projectVisibleOnNode(ctx, nodeID, key) (bool, error)`。

- [ ] **Step 1: 写失败测试**

```go
func TestCtlSchedulesAreScopedToOwnerOnThatNode(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	node, raw := env.claimNodeForUser("n1", "u1")
	if err := env.store.UpsertProjectIndex(context.Background(), []store.ProjectIndex{{
		ProjectKey: "p1", NodeID: node.ID, ProjectID: "p1", Canonical: "/w/p1", LastSeen: time.Now(),
	}}); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	_, _ = env.store.CreateSchedule(context.Background(), store.Schedule{
		ID: "sch_mine", UserID: "u1", ProjectKey: "p1", Name: "mine", Instruction: "x",
		Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai",
	})
	_, _ = env.store.CreateSchedule(context.Background(), store.Schedule{
		ID: "sch_other", UserID: "u2", ProjectKey: "p1", Name: "other", Instruction: "x",
		Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai",
	})
	_, _ = env.store.CreateSchedule(context.Background(), store.Schedule{
		ID: "sch_other_node", UserID: "u1", ProjectKey: "p2", Name: "elsewhere", Instruction: "x",
		Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai",
	})
	resp := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/schedules", "")
	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d", resp.Code)
	}
	body := resp.Body.String()
	if !strings.Contains(body, "sch_mine") || strings.Contains(body, "sch_other") || strings.Contains(body, "sch_other_node") {
		t.Fatalf("list leaked a schedule: %s", body)
	}

	for _, id := range []string{"sch_other", "sch_other_node"} {
		if got := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/schedules/"+id, ""); got.Code != http.StatusNotFound {
			t.Fatalf("foreign get %s status = %d", id, got.Code)
		}
	}

	if got := env.serveWith("127.0.0.1:1", raw, "GET", "/api/ctl/v1/node", ""); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), node.ID) {
		t.Fatalf("node status = %d body = %s", got.Code, got.Body.String())
	}
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./backend/internal/controlplane/api -run TestCtlSchedulesAreScoped -v`
Expected: FAIL，404。

- [ ] **Step 3: 实现**

- `ctlapi` 结构体（与 design §7 对应）：`Schedule` 字段 = `id/project_key/name/instruction/timezone/cadence/days_of_week/hour/minute/interval_minutes/enabled/notify_mode/notify_keyword/next_run_at/last_run`；`Run` = `status/at/node_id/session_id/error`。`ScheduleInput`/`SchedulePatch` 与 `api.scheduleInput`/`schedulePatch` 同形（patch 全指针）。
- 映射函数 `ctlScheduleOf(sch store.Schedule, run *store.ScheduleRun) ctlapi.Schedule`。
- `/node`：`a.store.NodeByID(p.NodeID)`，`connected` 用 `a.nodeConnected(rec)`。
- `/projects`：`ListProjectIndex(ctx)` 过滤 `row.NodeID == p.NodeID`，输出 `{key: row.ProjectKey, path: row.Canonical, vcs: row.VCS}`。
- `/schedules`：`ListSchedulesFor(ctx, p.UserID)`；只保留 `projectVisibleOnNode(ctx, p.NodeID, sch.ProjectKey)` 为真的记录（design §6.2：计划按“本节点、owner 名下”可见）；`?project=` 时再按 `ProjectKey` 过滤；`ListLastRunsFor` 填 `last_run`。
- `/schedules/{id}`：`GetScheduleFor(ctx, p.UserID, id)` 后再校验 `projectVisibleOnNode`，任一未命中 404。
- `projectVisibleOnNode`：`ListProjectIndexByKey(ctx, key)` 中找 `row.NodeID == nodeID`；声明在本文件，供 Task 7 复用。
- 每个 handler 开头用 `authz.CtlAllowed(p, op)` 守卫，拒绝时 403 `forbidden`。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./backend/internal/controlplane/api -run TestCtl -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add backend/pkg/ctlapi/types.go backend/internal/controlplane/api/ctl.go backend/internal/controlplane/api/ctl_test.go
git commit -m "feat(ctl): 增加只读端点"
```

---

### Task 7: ctl 写端点

**Files:**
- Modify: `backend/internal/controlplane/api/ctl.go`
- Test: `backend/internal/controlplane/api/ctl_test.go`

**Interfaces:**
- Consumes: `normalizeSchedule`、`schedule.NextOccurrence`、`a.schedules.RunNow`、`a.store.CreateSchedule/UpdateScheduleFor/DeleteScheduleFor`、Task 6 的 `a.projectVisibleOnNode`。
- Produces: `POST /api/ctl/v1/schedules`、`PATCH /api/ctl/v1/schedules/{id}`、`DELETE /api/ctl/v1/schedules/{id}`、`POST /api/ctl/v1/schedules/{id}/run`。

- [ ] **Step 1: 写失败测试**

```go
func TestCtlCreateRequiresProjectOnOwnNode(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	_, raw := env.claimNodeForUser("n1", "u1")
	body := `{"project_key":"p_unknown","name":"x","instruction":"y","cadence":"interval","interval_minutes":120}`

	if resp := env.serveWith("127.0.0.1:1", raw, "POST", "/api/ctl/v1/schedules", body); resp.Code != http.StatusNotFound {
		t.Fatalf("status = %d body = %s", resp.Code, resp.Body.String())
	}
}

func TestCtlCreateRunAndDeleteSchedule(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	node, raw := env.claimNodeForUser("n1", "u1")
	if err := env.store.UpsertProjectIndex(context.Background(), []store.ProjectIndex{{
		ProjectKey: "p1", NodeID: node.ID, ProjectID: "p1", Canonical: "/w/p1", LastSeen: time.Now(),
	}}); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	env.api.schedules = fakeScheduleRunner{run: store.ScheduleRun{Status: store.ScheduleRunSent, NodeID: node.ID, SessionID: "s1"}}

	resp := env.serveWith("127.0.0.1:1", raw, "POST", "/api/ctl/v1/schedules", `{"project_key":"p1","name":"巡检","instruction":"检查","cadence":"interval","interval_minutes":120}`)
	if resp.Code != http.StatusOK {
		t.Fatalf("create status = %d body = %s", resp.Code, resp.Body.String())
	}
	var created struct{ Data ctlapi.Schedule `json:"data"` }
	_ = json.Unmarshal(resp.Body.Bytes(), &created)
	if created.Data.Cadence != "interval" || created.Data.IntervalMinutes != 120 {
		t.Fatalf("created = %+v", created.Data)
	}

	if got := env.serveWith("127.0.0.1:1", raw, "POST", "/api/ctl/v1/schedules/"+created.Data.ID+"/run", ""); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "sent") {
		t.Fatalf("run status = %d body = %s", got.Code, got.Body.String())
	}
	if got := env.serveWith("127.0.0.1:1", raw, "DELETE", "/api/ctl/v1/schedules/"+created.Data.ID, ""); got.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d", got.Code)
	}
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./backend/internal/controlplane/api -run 'TestCtlCreate' -v`
Expected: FAIL，404。

- [ ] **Step 3: 实现**

- `projectVisibleOnNode` 已在 Task 6 落地，直接复用。
- 创建：`UserID: p.UserID`、`ProjectKey` 必填 → 项目校验 → `normalizeSchedule` → `NextOccurrence(sch, time.Now())` → `CreateSchedule`。
- 更新：`GetScheduleFor` → 项目可见性校验（不可见 404）→ 按 patch 赋值（与浏览器 handler 同序）→ 时间字段变化时 `NextOccurrence` → `UpdateScheduleFor`。`project_key` 不可改。
- 删除：`DeleteScheduleFor(ctx, p.UserID, id)`，未命中 404；先 `GetScheduleFor` 做可见性校验。
- 运行：`a.schedules == nil` → 503 `unavailable`；先 `GetScheduleFor` 做可见性校验（不可见 404）；`context.WithTimeout(context.WithoutCancel(r.Context()), scheduleRunTimeout)`；`RunNow(ctx, p.UserID, id)`；`ErrScheduleNotFound` → 404。
- 错误映射：校验失败 `invalid_argument`，未命中 `not_found`，作用域拒绝 `forbidden`。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./backend/internal/controlplane/api -run 'TestCtl' -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add backend/internal/controlplane/api backend/pkg/ctlapi
git commit -m "feat(ctl): 增加写端点"
```

---

### Task 8: ctlclient 客户端

**Files:**
- Create: `backend/internal/ctlclient/client.go`
- Test: `backend/internal/ctlclient/client_test.go`

**Interfaces:**
- Consumes: `backend/pkg/ctlapi`。
- Produces:

```go
type Client struct{ /* 不导出字段 */ }
func New(baseURL, credential string, opts ...Option) *Client
func (c *Client) Meta(ctx context.Context) (ctlapi.Meta, error)
func (c *Client) Node(ctx context.Context) (ctlapi.Node, error)
func (c *Client) Projects(ctx context.Context) ([]ctlapi.Project, error)
func (c *Client) ListSchedules(ctx context.Context, project string) ([]ctlapi.Schedule, error)
func (c *Client) GetSchedule(ctx context.Context, id string) (ctlapi.Schedule, error)
func (c *Client) CreateSchedule(ctx context.Context, in ctlapi.ScheduleInput) (ctlapi.Schedule, error)
func (c *Client) UpdateSchedule(ctx context.Context, id string, patch ctlapi.SchedulePatch) (ctlapi.Schedule, error)
func (c *Client) DeleteSchedule(ctx context.Context, id string) error
func (c *Client) RunSchedule(ctx context.Context, id string) (ctlapi.Run, error)
```

- [ ] **Step 1: 写失败测试**

```go
func TestClientMapsErrorEnvelope(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":"forbidden","message":"nope"}}`))
	}))
	defer srv.Close()

	_, err := ctlclient.New(srv.URL, "secret").ListSchedules(context.Background(), "")
	if err == nil || !ctlclient.IsCode(err, ctlapi.CodeForbidden) {
		t.Fatalf("err = %v", err)
	}
}

func TestClientRejectsMissingMetaVersion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"node_id":"n1"}}`))
	}))
	defer srv.Close()

	if _, err := ctlclient.New(srv.URL, "secret").Meta(context.Background()); err == nil {
		t.Fatal("missing api_version must fail")
	}
}

func TestClientIgnoresUnknownFields(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"sch_1","name":"x","future_field":1}]}`))
	}))
	defer srv.Close()

	list, err := ctlclient.New(srv.URL, "secret").ListSchedules(context.Background(), "")
	if err != nil || len(list) != 1 || list[0].ID != "sch_1" {
		t.Fatalf("list = %v, %v", list, err)
	}
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./backend/internal/ctlclient -v`
Expected: 编译失败。

- [ ] **Step 3: 实现**

- 每个请求带 `Authorization: Bearer <credential>`、`X-Lework-Client: ctl/<version> <GOOS>/<GOARCH>`、`Content-Type: application/json`。
- 统一 `do(ctx, method, path string, in, out any) error`：解 `ctlapi.Envelope`；`Error != nil` 时返回 `*APIError{Code, Message}`；HTTP 状态与码不一致时以响应体 `code` 为准，响应体不是信封则用状态映射（401→unauthenticated、403→forbidden、404→not_found、5xx→unavailable）。
- `Meta`：`api_version` 必须等于 `ctlapi.APIVersion`，否则返回 `unsupported`。
- `IsCode(err error, code string) bool` 用 `errors.As` 匹配 `*APIError`。
- base URL 规整：`ws`→`http`、`wss`→`https`，去掉尾部 `/`；拒绝其他 scheme。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./backend/internal/ctlclient -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add backend/internal/ctlclient
git commit -m "feat(ctl): 增加 ctl 客户端"
```

---

### Task 9: agent 发布控制面地址

**Files:**
- Modify: `backend/internal/agentd/servicefile/servicefile.go`
- Modify: `backend/cmd/lework/agent_run.go`（启动流程写文件）
- Test: `backend/internal/agentd/servicefile/servicefile_test.go`

**Interfaces:**
- Produces: `servicefile.WriteControlPlane(url string) error`、`servicefile.ReadControlPlane() (string, error)`，文件 `$XDG_STATE_HOME/lework/control-plane.json`，内容 `{"url":"https://..."}`，权限 0600。

- [ ] **Step 1: 写失败测试**

```go
func TestWriteAndReadControlPlane(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if err := WriteControlPlane("ws://127.0.0.1:8787/api/agent/connect"); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, err := ReadControlPlane()
	if err != nil || got != "http://127.0.0.1:8787" {
		t.Fatalf("read = %q, %v", got, err)
	}
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./backend/internal/agentd/servicefile -run TestWriteAndReadControlPlane -v`
Expected: 编译失败。

- [ ] **Step 3: 实现**

- `controlPlaneFileName = "control-plane.json"`，`type ControlPlaneInfo struct{ URL string \`json:"url"\` }`。
- `NormalizeControlPlaneURL(raw string) (string, error)`：`ws`→`http`、`wss`→`https`，`u.Path = ""`，去掉 query，拒绝空值与其他 scheme。
- `WriteControlPlane` 走 `writeAtomic`，`ReadControlPlane` 返回规范化后的 URL。
- `agent_run.go`：拿到 `cfg.ControlPlaneURL` 后调用 `WriteControlPlane`；失败只记 warning（不阻塞 agent）。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./backend/internal/agentd/servicefile -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add backend/internal/agentd/servicefile backend/cmd/lework/agent_run.go
git commit -m "feat(agent): 发布控制面地址供本机 CLI 使用"
```

---

### Task 10: `lework ctl` 命令

**Files:**
- Create: `backend/cmd/lework/ctl.go`
- Modify: `backend/cmd/lework/register.go`
- Modify: `backend/cmd/lework/main.go`（按 `exitError` 决定退出码）
- Modify: `backend/cmd/lework/all.go`（组合模式也调用 `servicefile.WriteControlPlane(agentCfg.ControlPlaneURL)`，失败只记 warning）
- Test: `backend/cmd/lework/ctl_test.go`
- Modify: `docs/operations/control-plane.md`

**Interfaces:**
- Consumes: 任务 8 的 `ctlclient`、任务 9 的 `servicefile.ReadControlPlane`、`agentd/credential.DefaultPath("")`/`Load`。
- Produces: `newCtlCommand() *cobra.Command`，子命令 `meta`、`node`、`project list`、`schedule list|get|create|update|delete|run`；`exitError{code int}` 与 `exitCode(err error) int`。

- [ ] **Step 1: 写失败测试**

```go
func writeTempCredential(t *testing.T, raw string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "node.credential")
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("write credential: %v", err)
	}
	return path
}

func TestCtlScheduleCreateSendsInterval(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/ctl/v1/meta":
			_, _ = w.Write([]byte(`{"data":{"api_version":"v1","node_id":"n1","features":["schedules","projects","run"]}}`))
		case "/api/ctl/v1/schedules":
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &got)
			_, _ = w.Write([]byte(`{"data":{"id":"sch_1","cadence":"interval","interval_minutes":120}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cmd := newCtlCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"schedule", "create", "--server", srv.URL, "--credential", writeTempCredential(t, "secret"), "--json",
		"--project", "p1", "--name", "巡检", "--instruction", "检查", "--every", "2h"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if got["cadence"] != "interval" || got["interval_minutes"].(float64) != 120 {
		t.Fatalf("payload = %v", got)
	}
	if !strings.Contains(out.String(), `"ok":true`) {
		t.Fatalf("output = %s", out.String())
	}
}

func TestCtlRejectsMissingCredential(t *testing.T) {
	cmd := newCtlCommand()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"schedule", "list", "--server", "http://127.0.0.1:1", "--credential", filepath.Join(t.TempDir(), "nope")})
	if err := cmd.Execute(); exitCode(err) != 3 {
		t.Fatalf("exit = %d, err = %v", exitCode(err), err)
	}
}

func TestCtlDryRunSendsNothing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("dry-run must not call %s", r.URL.Path)
	}))
	defer srv.Close()

	cmd := newCtlCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"schedule", "create", "--server", srv.URL, "--credential", writeTempCredential(t, "secret"), "--dry-run",
		"--project", "p1", "--name", "n", "--instruction", "i", "--every", "2h"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(out.String(), `"interval_minutes":120`) {
		t.Fatalf("dry-run output = %s", out.String())
	}
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./backend/cmd/lework -run TestCtl -v`
Expected: 编译失败。

- [ ] **Step 3: 实现**

- `newCtlCommand()` 挂 `PersistentFlags`：`--server`、`--credential`、`--json`、`--timeout`（默认 15s；`schedule run` 用 2m）、`--dry-run`；命令设 `SilenceUsage`，错误文本自己打印。
- 地址解析顺序：`--server` > `LEWORK_SERVER` > `servicefile.ReadControlPlane()`；都没有时报错（退出码 2）并提示先启动 agent。
- 凭证解析：`--credential` > `credential.DefaultPath("")`；`credential.Load` 返回空 → 退出码 3，提示 `lework agent` 配对。
- 退出码：定义

```go
type exitError struct{ code int }

func (e *exitError) Error() string { return fmt.Sprintf("exit %d", e.code) }

// exitCode 把错误归类成稳定退出码：0 成功、1 其他、2 用法、3 未认证、4 禁止、5 不存在、6 冲突。
func exitCode(err error) int
```

  分类依据 `ctlclient.IsCode`（`unauthenticated`→3、`forbidden`→4、`not_found`→5、`conflict`→6），模型用 `exitError` 包一层。
- `main.go` 的 `os.Exit(1)` 改为 `os.Exit(exitCode(err))`；`exitCode(nil) == 0`。
- 先调 `Meta`（`--dry-run` 除外，dry-run 不发任何请求）；`--json` 时错误体也走 `{"schema":"v1","ok":false,"error":{...}}`；非 json 时错误写 stderr。
- `--every` 解析 `90m/2h/1d` 成分钟（只接受整数 + m/h/d，最小 5 分钟）；与 `--daily`、`--weekly` 互斥（`cobra.MarkFlagsMutuallyExclusive`）。
- 人类输出：`meta` 打「节点 / owner / 服务端版本 / 能力」；`schedule list` 打 `ID  名称  频率  下次  状态`；create/update 打一行摘要。
- `--dry-run` 打印 `METHOD path` + JSON body 后返回 0，不发请求。
- 在 `register.go` 中 `root.AddCommand(newCtlCommand())`，并更新 root 的 `Long` 帮助。
- `ctl.go` 的 `init` 或命令构造里设置 `ctlclient.Version = version`（否则 `X-Lework-Client` 报 `ctl/dev`）。
- `docs/operations/control-plane.md` 增一节「节点上的 CLI」：认证、作用域、`lework ctl` 常用命令、远端节点必须 TLS。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./backend/cmd/lework -run TestCtl -v && go test ./backend/cmd/lework`
Expected: PASS。

- [ ] **Step 5: 全量检查并提交**

```bash
gofmt -s -w . && go vet ./... && go build ./... && go test -p 1 ./...
cd frontend && pnpm -r typecheck && pnpm --filter @lework/control-ui test
cd ..
git add backend/cmd/lework/ctl.go backend/cmd/lework/ctl_test.go backend/cmd/lework/register.go backend/cmd/lework/main.go backend/cmd/lework/all.go docs/operations/control-plane.md
git commit -m "feat(cli): 增加 lework ctl 控制面命令"
```

---

## 后续（不在本计划）

- 让 OpenCode 主动知道 `lework ctl`：需要核对 OpenCode 的 `instructions` 配置并注入，届时在 `agent_run.go` 里随 `OPENCODE_CONFIG_CONTENT` 一起下发。
- MCP 包装：直接复用 `backend/internal/ctlclient`，服务端零改动。
- 共享节点下 member 使用自己的受限令牌（design 方案 B）。
- `Idempotency-Key` 防模型重试建重复计划。
- 抽出浏览器与 ctl 共用的调度 service（构造 + `normalizeSchedule` + `NextOccurrence` + 落库 + 投影），现在 `api/schedules.go` 与 `api/ctl.go` 各有一份，字段或校验变更需要改两处。
- interval 频率变更不重锚：锚点仍在未来时沿用旧 `NextRunAt`，改间隔要等旧锚点跑完才生效；考虑在 `cadence`/`interval_minutes` 变化时从 `now` 重锚，或在界面说明。
- `authExemptPath` 放行整个 `/api/ctl/` 前缀：后续新增该前缀路由必须经 `a.ctl` 包装，否则会绕过节点认证；可加注册期断言。
- agent 以系统服务（root）运行时，普通用户的 `lework ctl` 读不到状态文件与凭证；需要在文档或包装脚本里固定同一用户。
