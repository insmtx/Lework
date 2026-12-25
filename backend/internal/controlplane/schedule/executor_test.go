package schedule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

func openTestStore(t *testing.T) *store.Store {
	t.Helper()

	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("Open() failed: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("Close() failed: %v", err)
		}
	})
	return st
}

func addOnlineNode(t *testing.T, st *store.Store, name string, lastSeen time.Time) store.Node {
	t.Helper()

	ctx := context.Background()
	n, err := st.UpsertLegacyNode(ctx, store.Node{Name: name})
	if err != nil {
		t.Fatalf("upsert node %q: %v", name, err)
	}
	if err := st.TouchNode(ctx, n.ID, lastSeen); err != nil {
		t.Fatalf("touch node %q: %v", name, err)
	}
	return n
}

func addProjectIndex(t *testing.T, st *store.Store, key, nodeID, canonical string) {
	t.Helper()

	err := st.UpsertProjectIndex(context.Background(), []store.ProjectIndex{{
		ProjectKey: key,
		NodeID:     nodeID,
		Canonical:  canonical,
		LastSeen:   time.Now(),
	}})
	if err != nil {
		t.Fatalf("upsert project index %q: %v", key, err)
	}
}

type routerCall struct {
	NodeID string
	Method string
}

// fakeRouter 按 method 返回测试配置的结果并记录每次调用，用于断言调度器
// 是否真的访问了节点。未显式设置的 method 返回错误，避免漏配的节点调用被
// 静默当成成功。
type fakeRouter struct {
	mu      sync.Mutex
	results map[string]any
	errs    map[string]error
	params  map[string]json.RawMessage
	calls   []routerCall
}

// newFakeRouter 给出执行一次触发所需的默认会话响应。
func newFakeRouter() *fakeRouter {
	return &fakeRouter{results: map[string]any{
		"session.list":   []map[string]any{{"id": "s1", "running": false}},
		"session.create": map[string]string{"id": "s2"},
		"session.rename": nil,
		"session.prompt": "receipt",
	}}
}

func (r *fakeRouter) set(method string, value any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.results == nil {
		r.results = map[string]any{}
	}
	r.results[method] = value
}

func (r *fakeRouter) setError(method string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.errs == nil {
		r.errs = map[string]error{}
	}
	r.errs[method] = err
}

func (r *fakeRouter) Request(_ context.Context, nodeID, method string, params json.RawMessage) (json.RawMessage, error) {
	r.mu.Lock()
	r.calls = append(r.calls, routerCall{NodeID: nodeID, Method: method})
	if r.params == nil {
		r.params = map[string]json.RawMessage{}
	}
	r.params[method] = append(json.RawMessage(nil), params...)
	err := r.errs[method]
	v, ok := r.results[method]
	r.mu.Unlock()

	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("fakeRouter: no result for %q", method)
	}
	return json.Marshal(v)
}

func (r *fakeRouter) called() []routerCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]routerCall(nil), r.calls...)
}

func (r *fakeRouter) count(method string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, c := range r.calls {
		if c.Method == method {
			n++
		}
	}
	return n
}

func (r *fakeRouter) lastParams(method string) json.RawMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.params[method]
}

// paramsString 取出某次节点调用参数里的字符串字段。
func paramsString(t *testing.T, raw json.RawMessage, key string) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("decode params: %v", err)
	}
	s, _ := m[key].(string)
	return s
}

// lastRunFor 读取某个计划最近一次触发记录。
func lastRunFor(t *testing.T, st *store.Store, scheduleID string) store.ScheduleRun {
	t.Helper()
	runs, err := st.ListLastRunsFor(context.Background(), []string{scheduleID})
	if err != nil {
		t.Fatalf("list last runs: %v", err)
	}
	run, ok := runs[scheduleID]
	if !ok {
		t.Fatalf("no run for schedule %q", scheduleID)
	}
	return run
}

type fakeFailureNotifier struct {
	mu    sync.Mutex
	calls int
}

func (n *fakeFailureNotifier) NotifyScheduleFailure(context.Context, string, string, string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.calls++
}

// ptrTime 让测试能内联构造 *time.Time。
func ptrTime(t time.Time) *time.Time { return &t }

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
	router := &fakeRouter{}
	e := NewExecutor(st, router, Config{Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute})
	got, err := e.resolveTarget(ctx, store.Schedule{ProjectKey: "p1"})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got.NodeID != n2.ID || got.Directory != "/work/n2" {
		t.Fatalf("target = %+v", got)
	}
	// 索引已有在线候选时不应访问节点。
	if calls := router.called(); len(calls) != 0 {
		t.Fatalf("router calls = %+v, want none", calls)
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
	if calls := router.called(); len(calls) != 1 || calls[0].Method != "project.list" || calls[0].NodeID != n1.ID {
		t.Fatalf("router calls = %+v, want one project.list on %q", calls, n1.ID)
	}
}

// TestResolveTargetHonorsNodeVisibility 固化「计划必须遵守节点可见性」：不可见
// 节点即使在线、即使被设为主节点，也不能成为目标。
func TestResolveTargetHonorsNodeVisibility(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	n1 := addOnlineNode(t, st, "a", now)
	n2 := addOnlineNode(t, st, "b", now)
	addProjectIndex(t, st, "p1", n1.ID, "/work/a")
	addProjectIndex(t, st, "p1", n2.ID, "/work/b")
	if err := st.AddNodeMember(ctx, store.NodeMember{NodeID: n1.ID, UserID: "u1", Role: store.NodeRoleOwner}); err != nil {
		t.Fatalf("add member of n1: %v", err)
	}
	if err := st.AddNodeMember(ctx, store.NodeMember{NodeID: n2.ID, UserID: "u2", Role: store.NodeRoleOwner}); err != nil {
		t.Fatalf("add member of n2: %v", err)
	}
	// 主节点指向 u1 不可见的 n2：可见性必须压过主节点偏好。
	if err := st.SetProjectPrimaryNodeFor(ctx, "u1", "p1", n2.ID); err != nil {
		t.Fatalf("set primary: %v", err)
	}
	e := NewExecutor(st, &fakeRouter{}, Config{Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute})
	got, err := e.resolveTarget(ctx, store.Schedule{ProjectKey: "p1", UserID: "u1"})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got.NodeID != n1.ID || got.Directory != "/work/a" {
		t.Fatalf("target = %+v, want visible node %q", got, n1.ID)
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
	if sch2.ID != sch.ID {
		t.Fatalf("schedule id = %q, want %q", sch2.ID, sch.ID)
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

func TestRunDueCreatesNewSessionWhenArchived(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	n := addOnlineNode(t, st, "a", now)
	addProjectIndex(t, st, "p1", n.ID, "/work/p1")
	if err := st.AddNodeMember(ctx, store.NodeMember{NodeID: n.ID, UserID: "u1", Role: store.NodeRoleOwner}); err != nil {
		t.Fatalf("add member: %v", err)
	}
	_, _ = st.CreateSchedule(ctx, store.Schedule{
		ID: "sch_1", UserID: "u1", ProjectKey: "p1", Name: "检查", Instruction: "跑一下",
		Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai", Hour: 21,
		Enabled: true, NodeID: n.ID, SessionID: "s1", NextRunAt: ptrTime(now.Add(-time.Minute)),
	})
	if err := st.SetPreferenceFor(ctx, "u1", sessionArchivedPrefix+n.ID+".s1", "1"); err != nil {
		t.Fatalf("archive session: %v", err)
	}
	router := newFakeRouter()
	router.set("session.list", []map[string]any{{"id": "s1", "running": false}})
	e := NewExecutor(st, router, Config{Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute})
	if err := e.RunDue(ctx); err != nil {
		t.Fatalf("run due: %v", err)
	}
	if got := router.count("session.create"); got != 1 {
		t.Fatalf("create calls = %d, want 1", got)
	}
	if got := paramsString(t, router.lastParams("session.prompt"), "session_id"); got != "s2" {
		t.Fatalf("prompt session = %q, want s2 (archived session must not be reused)", got)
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
	if sch.LastRunAt != nil {
		t.Fatalf("last_run_at = %v, want untouched", sch.LastRunAt)
	}
}

// TestRunDueSkipsArchivedProjectThenResumes 固化归档项目：到点跳过并推进下一次
// 时间，不写触发记录也不刷新 last_run_at；取消归档后计划按原配置恢复执行。
func TestRunDueSkipsArchivedProjectThenResumes(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	n := addOnlineNode(t, st, "a", now)
	addProjectIndex(t, st, "p1", n.ID, "/work/p1")
	if err := st.AddNodeMember(ctx, store.NodeMember{NodeID: n.ID, UserID: "u1", Role: store.NodeRoleOwner}); err != nil {
		t.Fatalf("add member: %v", err)
	}
	_, _ = st.CreateSchedule(ctx, store.Schedule{
		ID: "sch_1", UserID: "u1", ProjectKey: "p1", Name: "检查", Instruction: "跑一下",
		Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai", Hour: 21,
		Enabled: true, NextRunAt: ptrTime(now.Add(-time.Minute)),
	})
	if err := st.SetProjectArchivedFor(ctx, "u1", "p1", true); err != nil {
		t.Fatalf("archive project: %v", err)
	}
	router := newFakeRouter()
	e := NewExecutor(st, router, Config{Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute})
	if err := e.RunDue(ctx); err != nil {
		t.Fatalf("run due: %v", err)
	}
	if calls := router.called(); len(calls) != 0 {
		t.Fatalf("router calls = %+v, want none for archived project", calls)
	}
	runs, err := st.ListLastRunsFor(ctx, []string{"sch_1"})
	if err != nil {
		t.Fatalf("list last runs: %v", err)
	}
	if len(runs) != 0 {
		t.Fatalf("runs = %+v, want no trigger record", runs)
	}
	sch, _, _ := st.GetScheduleFor(ctx, "u1", "sch_1")
	if sch.NextRunAt == nil || !sch.NextRunAt.After(now) || sch.LastRunAt != nil || sch.LeaseOwner != "" {
		t.Fatalf("schedule = %+v, want advanced without last_run_at and lease", sch)
	}
	if _, err := e.RunNow(ctx, "u1", "sch_1"); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("run now err = %v, want ErrProjectArchived", err)
	}

	if err := st.SetProjectArchivedFor(ctx, "u1", "p1", false); err != nil {
		t.Fatalf("unarchive project: %v", err)
	}
	sch.NextRunAt = ptrTime(now.Add(-time.Minute))
	if updated, err := st.UpdateScheduleFor(ctx, "u1", sch); err != nil || !updated {
		t.Fatalf("reset next_run_at: updated=%v err=%v", updated, err)
	}
	if err := e.RunDue(ctx); err != nil {
		t.Fatalf("run due after unarchive: %v", err)
	}
	if got := router.count("session.prompt"); got != 1 {
		t.Fatalf("prompt calls = %d, want 1 after unarchive", got)
	}
}

func TestRunDueSkipsTerminalOccurrence(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	_, _ = st.CreateSchedule(ctx, store.Schedule{
		ID: "sch_1", ProjectKey: "p1", Name: "检查", Instruction: "跑一下",
		Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai", Hour: 21,
		Enabled: true, NextRunAt: ptrTime(now.Add(-time.Minute)),
	})
	occurrence := strconv.FormatInt(now.Add(-time.Minute).Unix(), 10)
	if _, err := st.UpsertScheduleRun(ctx, store.ScheduleRun{
		ScheduleID: "sch_1", OccurrenceKey: occurrence, Trigger: "scheduled",
		Status: store.ScheduleRunSent,
	}); err != nil {
		t.Fatalf("seed sent run: %v", err)
	}
	router := newFakeRouter()
	e := NewExecutor(st, router, Config{Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute})
	if err := e.RunDue(ctx); err != nil {
		t.Fatalf("run due: %v", err)
	}
	if got := router.count("session.prompt"); got != 0 {
		t.Fatalf("prompt calls = %d, want 0", got)
	}
	if run := lastRunFor(t, st, "sch_1"); run.Status != store.ScheduleRunSent {
		t.Fatalf("run status = %q, want sent", run.Status)
	}
}

func TestRunDueSkipsScheduleWithActiveLease(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	_, _ = st.CreateSchedule(ctx, store.Schedule{
		ID: "sch_1", ProjectKey: "p1", Name: "检查", Instruction: "跑一下",
		Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai", Hour: 21,
		Enabled: true, NextRunAt: ptrTime(now.Add(-time.Minute)),
		LeaseOwner: "other", LeaseUntil: ptrTime(now.Add(time.Minute)),
	})
	router := newFakeRouter()
	e := NewExecutor(st, router, Config{Now: func() time.Time { return now }, HeartbeatTimeout: time.Minute})
	if err := e.RunDue(ctx); err != nil {
		t.Fatalf("run due: %v", err)
	}
	if calls := router.called(); len(calls) != 0 {
		t.Fatalf("router calls = %+v, want none", calls)
	}
	runs, err := st.ListLastRunsFor(ctx, []string{"sch_1"})
	if err != nil {
		t.Fatalf("list last runs: %v", err)
	}
	if len(runs) != 0 {
		t.Fatalf("runs = %+v, want none", runs)
	}
}

// TestStoreFailureWrapsCause 固化 process 识别存储故障的方式：errors.As 必须
// 认得出 wrapper，errors.Is 也必须能穿透到原始原因。
func TestStoreFailureWrapsCause(t *testing.T) {
	cause := errors.New("db down")
	var err error = storeFailure{err: cause}
	var sf storeFailure
	if !errors.As(err, &sf) {
		t.Fatalf("errors.As(%v, storeFailure) = false", err)
	}
	if !errors.Is(err, cause) {
		t.Fatalf("errors.Is(%v, cause) = false", err)
	}
}
