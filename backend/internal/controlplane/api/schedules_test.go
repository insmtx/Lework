package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/authz"
	"github.com/insmtx/lework/backend/internal/controlplane/schedule"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

// fakeScheduleRunner 是本文件的测试桩：RunNow 返回配置好的 run 或错误。
//
// owner 非空时模拟执行器的归属校验：调用者不是 owner 就当作计划不存在，
// 这样「别人的计划回 404」测的是 API 转发的身份，而不是假的错误映射。
type fakeScheduleRunner struct {
	run   store.ScheduleRun
	err   error
	owner string
}

func (f fakeScheduleRunner) RunNow(_ context.Context, userID, _ string) (store.ScheduleRun, error) {
	if f.owner != "" && f.owner != userID {
		return store.ScheduleRun{}, schedule.ErrScheduleNotFound
	}
	return f.run, f.err
}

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
	ctx := context.Background()
	if _, err := env.store.CreateSchedule(ctx, store.Schedule{
		ID: "sch_1", UserID: "u1", Name: "x", Instruction: "x", Cadence: store.ScheduleCadenceDaily,
		Timezone: "Asia/Shanghai", Hour: 9, Enabled: true,
	}); err != nil {
		t.Fatalf("seed schedule: %v", err)
	}
	u2 := authz.Principal{Kind: authz.KindUser, UserID: "u2"}

	resp := env.doAs(u2, "PATCH", "/api/schedules/sch_1", `{"enabled":false}`)
	if resp.Code != http.StatusNotFound {
		t.Fatalf("patch status = %d, want 404", resp.Code)
	}

	list := env.doAs(u2, "GET", "/api/schedules", "")
	if list.Code != http.StatusOK || strings.Contains(list.Body.String(), "sch_1") {
		t.Fatalf("list = %d: %s, want no sch_1", list.Code, list.Body.String())
	}

	del := env.doAs(u2, "DELETE", "/api/schedules/sch_1", "")
	if del.Code != http.StatusNotFound {
		t.Fatalf("delete status = %d, want 404", del.Code)
	}
	if _, ok, err := env.store.GetScheduleFor(ctx, "u1", "sch_1"); err != nil || !ok {
		t.Fatalf("schedule gone after foreign delete: ok=%v err=%v", ok, err)
	}

	env.api.schedules = fakeScheduleRunner{owner: "u1"}
	run := env.doAs(u2, "POST", "/api/schedules/sch_1/run", "")
	requireErrorCode(t, run, http.StatusNotFound, "not_found")
}

// TestListSchedulesEmptyArray 固化空列表写成 []，前端才能无条件遍历。
func TestListSchedulesEmptyArray(t *testing.T) {
	env := newTestEnv(t, time.Second)
	resp := env.do("GET", "/api/schedules", "")
	if body := strings.TrimSpace(resp.Body.String()); resp.Code != http.StatusOK || body != "[]" {
		t.Fatalf("list = %d: %s, want 200 []", resp.Code, body)
	}
}

// TestPatchScheduleValidation 覆盖校验边界；PATCH 不需要项目索引，便于逐条试探。
func TestPatchScheduleValidation(t *testing.T) {
	env := newTestEnv(t, time.Second)
	_, _ = env.store.CreateSchedule(context.Background(), store.Schedule{
		ID: "sch_1", Name: "x", Instruction: "x", Cadence: store.ScheduleCadenceDaily,
		Timezone: "Asia/Shanghai", Hour: 9, Enabled: true,
	})

	for _, bad := range []string{
		`{"name":""}`,
		`{"instruction":"  "}`,
		`{"cadence":"monthly"}`,
		`{"cadence":"weekly","days_of_week":[]}`,
		`{"cadence":"weekly","days_of_week":[7]}`,
		`{"cadence":"weekly","days_of_week":[-1]}`,
		`{"hour":24}`,
		`{"hour":-1}`,
		`{"minute":60}`,
		`{"minute":-1}`,
		`{"timezone":"Not/AZone"}`,
		`{"notify_mode":"sometimes"}`,
		`{"notify_mode":"keyword","notify_keyword":"  "}`,
	} {
		resp := env.do("PATCH", "/api/schedules/sch_1", bad)
		if resp.Code != http.StatusBadRequest {
			t.Fatalf("patch %s = %d, want 400", bad, resp.Code)
		}
	}

	ok := env.do("PATCH", "/api/schedules/sch_1", `{"cadence":"weekly","days_of_week":[6,0,6],"hour":23,"minute":59,"timezone":"","notify_mode":"keyword","notify_keyword":"done"}`)
	requireStatus(t, ok, http.StatusOK)
	view := decodeBody[scheduleView](t, ok)
	if view.Hour != 23 || view.Minute != 59 || view.Timezone != "Asia/Shanghai" ||
		!slices.Equal(view.DaysOfWeek, []int{0, 6}) {
		t.Fatalf("view = %+v", view)
	}
}

// TestRunScheduleUnknownReturnsNotFound 覆盖执行器报告「计划不存在」时的 404。
func TestRunScheduleUnknownReturnsNotFound(t *testing.T) {
	env := newTestEnv(t, time.Second)
	if _, err := env.store.CreateSchedule(context.Background(), store.Schedule{
		ID: "sch_1", Name: "x", Instruction: "x", Cadence: store.ScheduleCadenceDaily,
		Timezone: "Asia/Shanghai", Hour: 9, Enabled: true,
	}); err != nil {
		t.Fatalf("seed schedule: %v", err)
	}
	env.api.schedules = fakeScheduleRunner{err: schedule.ErrScheduleNotFound}
	resp := env.do("POST", "/api/schedules/sch_1/run", "")
	requireErrorCode(t, resp, http.StatusNotFound, "not_found")
}

// TestCreateScheduleHidesInvisibleProject 固化项目索引不按账号分区：非成员
// 节点上的项目对当前身份不存在，创建计划必须回 404 而不是 200。
func TestCreateScheduleHidesInvisibleProject(t *testing.T) {
	env := newTestEnv(t, time.Second)
	ctx := context.Background()
	own, _, _ := env.addNode("a")
	foreign, _, _ := env.addNode("b")
	if err := env.store.UpsertProjectIndex(ctx, []store.ProjectIndex{{
		ProjectKey: "p_foreign", NodeID: foreign.ID, ProjectID: "p_foreign",
		Canonical: "/w/foreign", LastSeen: time.Now(),
	}}); err != nil {
		t.Fatalf("upsert project index: %v", err)
	}
	principal := authz.Principal{Kind: authz.KindUser, UserID: "u1"}
	if err := env.store.AddNodeMember(ctx, store.NodeMember{
		NodeID: own.ID, UserID: principal.UserID, Role: store.NodeRoleMember,
	}); err != nil {
		t.Fatalf("add node member: %v", err)
	}

	resp := env.doAs(principal, "POST", "/api/schedules",
		`{"project_key":"p_foreign","name":"x","instruction":"x","cadence":"daily","hour":9}`)
	requireErrorCode(t, resp, http.StatusNotFound, "not_found")
}

// TestRunScheduleWithoutRunner 固化「调度器未装配」的明确 503，而不是 500 或 panic。
func TestRunScheduleWithoutRunner(t *testing.T) {
	env := newTestEnv(t, time.Second)
	resp := env.do("POST", "/api/schedules/sch_missing/run", "")
	requireErrorCode(t, resp, http.StatusServiceUnavailable, "unavailable")
}

// ctxAwareRunner 把已经取消的上下文当作失败：用来证明接口层脱离了请求取消。
type ctxAwareRunner struct{}

func (ctxAwareRunner) RunNow(ctx context.Context, _, _ string) (store.ScheduleRun, error) {
	if err := ctx.Err(); err != nil {
		return store.ScheduleRun{}, err
	}
	return store.ScheduleRun{Status: store.ScheduleRunSent, NodeID: "n1", SessionID: "s1"}, nil
}

// TestRunScheduleIgnoresCanceledRequest 固化「立即运行」的取消语义：浏览器
// 断开不应把执行变成 500，RunNow 拿到的是脱离请求取消的上下文。
func TestRunScheduleIgnoresCanceledRequest(t *testing.T) {
	env := newTestEnv(t, time.Second)
	env.api.schedules = ctxAwareRunner{}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest("POST", "/api/schedules/sch_1/run", strings.NewReader(""))
	req = req.WithContext(canceled)
	rec := httptest.NewRecorder()
	env.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("run = %d: %s, want 200", rec.Code, rec.Body.String())
	}
}

func TestArchivedProjectRejectsScheduleCreateAndRun(t *testing.T) {
	env := newTestEnv(t, time.Second)
	n, _, _ := env.addNode("n1")
	ctx := context.Background()
	if err := env.store.UpsertProjectIndex(ctx, []store.ProjectIndex{{
		ProjectKey: "p1", NodeID: n.ID, ProjectID: "p1", Canonical: "/w/p1", LastSeen: time.Now(),
	}}); err != nil {
		t.Fatal(err)
	}
	if err := env.store.SetProjectArchivedFor(ctx, "", "p1", true); err != nil {
		t.Fatal(err)
	}

	create := env.do("POST", "/api/schedules", `{"project_key":"p1","name":"巡检","instruction":"检查","timezone":"Asia/Shanghai","cadence":"daily","hour":21}`)
	requireErrorCode(t, create, http.StatusConflict, "project_archived")

	if _, err := env.store.CreateSchedule(ctx, store.Schedule{
		ID: "sch_1", ProjectKey: "p1", Name: "x", Instruction: "x",
		Cadence: store.ScheduleCadenceDaily, Timezone: "Asia/Shanghai", Hour: 9, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	env.api.schedules = fakeScheduleRunner{err: schedule.ErrProjectArchived}
	run := env.do("POST", "/api/schedules/sch_1/run", "")
	requireErrorCode(t, run, http.StatusConflict, "project_archived")
}

func TestCreateIntervalSchedule(t *testing.T) {
	env := newTestEnv(t, time.Minute)
	n, _, _ := env.addNode("n1")
	// 与 TestCreateAndListSchedule 一致：没有项目索引时创建会在校验之后 404。
	_ = env.store.UpsertProjectIndex(context.Background(), []store.ProjectIndex{{ProjectKey: "p1", NodeID: n.ID, ProjectID: "p1", Canonical: "/w/p1", LastSeen: time.Now()}})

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

// TestPatchScheduleRecomputesNextRunAt 固化「改时间就重算下一次」：停在旧值
// 会让计划按旧时间触发，或永远等不到。
func TestPatchScheduleRecomputesNextRunAt(t *testing.T) {
	env := newTestEnv(t, time.Second)
	stale := time.Now().Add(365 * 24 * time.Hour)
	if _, err := env.store.CreateSchedule(context.Background(), store.Schedule{
		ID: "sch_1", Name: "x", Instruction: "x", Cadence: store.ScheduleCadenceDaily,
		Timezone: "Asia/Shanghai", Hour: 9, Enabled: true, NextRunAt: &stale,
	}); err != nil {
		t.Fatalf("seed schedule: %v", err)
	}

	resp := env.do("PATCH", "/api/schedules/sch_1", `{"hour":23}`)
	requireStatus(t, resp, http.StatusOK)
	view := decodeBody[scheduleView](t, resp)
	if view.NextRunAt == nil || !view.NextRunAt.After(time.Now()) {
		t.Fatalf("next_run_at = %v, want a future time", view.NextRunAt)
	}
	if view.NextRunAt.Equal(stale) {
		t.Fatalf("next_run_at = %v, want recomputed after hour change", view.NextRunAt)
	}
}

// TestScheduleRunsHistory 固化浏览器历史接口：归属、顺序与字段都要与列表一致。
func TestScheduleRunsHistory(t *testing.T) {
	env := newTestEnv(t, time.Second)
	ctx := context.Background()
	if _, err := env.store.CreateSchedule(ctx, store.Schedule{
		ID: "sch_1", UserID: "u1", Name: "x", Instruction: "x", Cadence: store.ScheduleCadenceDaily,
		Timezone: "Asia/Shanghai", Hour: 9, Enabled: true,
	}); err != nil {
		t.Fatalf("seed schedule: %v", err)
	}
	base := time.Now().UTC().Add(-time.Hour)
	for i, trigger := range []string{"scheduled", "manual"} {
		if _, err := env.store.UpsertScheduleRun(ctx, store.ScheduleRun{
			ScheduleID:    "sch_1",
			OccurrenceKey: fmt.Sprintf("run-%d", i),
			Trigger:       trigger,
			UserID:        "u1",
			Status:        store.ScheduleRunSent,
			ScheduledAt:   base.Add(time.Duration(i) * time.Minute),
		}); err != nil {
			t.Fatalf("seed run %d: %v", i, err)
		}
	}

	resp := env.doAs(authz.Principal{Kind: authz.KindUser, UserID: "u1"}, "GET", "/api/schedules/sch_1/runs", "")
	requireStatus(t, resp, http.StatusOK)
	runs := decodeBody[[]scheduleRunView](t, resp)
	if len(runs) != 2 {
		t.Fatalf("runs = %d, want 2", len(runs))
	}
	if runs[0].ID == 0 || runs[0].Trigger != "manual" || runs[1].Trigger != "scheduled" {
		t.Fatalf("runs not newest-first or missing fields: %+v", runs)
	}

	foreign := env.doAs(authz.Principal{Kind: authz.KindUser, UserID: "u2"}, "GET", "/api/schedules/sch_1/runs", "")
	if foreign.Code != http.StatusNotFound {
		t.Fatalf("foreign runs status = %d, want 404", foreign.Code)
	}

	for _, limit := range []string{"0", "101", "abc"} {
		bad := env.doAs(authz.Principal{Kind: authz.KindUser, UserID: "u1"}, "GET", "/api/schedules/sch_1/runs?limit="+limit, "")
		if bad.Code != http.StatusBadRequest {
			t.Fatalf("limit=%s status = %d, want 400", limit, bad.Code)
		}
	}
}
