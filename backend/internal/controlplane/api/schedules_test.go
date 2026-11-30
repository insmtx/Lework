package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/authz"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

// fakeScheduleRunner 是本文件的测试桩：RunNow 直接返回配置好的 run。
type fakeScheduleRunner struct {
	run store.ScheduleRun
	err error
}

func (f fakeScheduleRunner) RunNow(context.Context, string, string) (store.ScheduleRun, error) {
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
	_, _ = env.store.CreateSchedule(context.Background(), store.Schedule{
		ID: "sch_1", UserID: "u1", Name: "x", Instruction: "x", Cadence: store.ScheduleCadenceDaily,
		Timezone: "Asia/Shanghai", Hour: 9, Enabled: true,
	})
	resp := env.doAs(authz.Principal{Kind: authz.KindUser, UserID: "u2"}, "PATCH", "/api/schedules/sch_1", `{"enabled":false}`)
	if resp.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.Code)
	}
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
	if view.Hour != 23 || view.Minute != 59 || view.Timezone != "Asia/Shanghai" || len(view.DaysOfWeek) != 2 {
		t.Fatalf("view = %+v", view)
	}
}

// TestRunScheduleWithoutRunner 固化「调度器未装配」的明确 503，而不是 500 或 panic。
func TestRunScheduleWithoutRunner(t *testing.T) {
	env := newTestEnv(t, time.Second)
	resp := env.do("POST", "/api/schedules/sch_missing/run", "")
	requireErrorCode(t, resp, http.StatusServiceUnavailable, "unavailable")
}
