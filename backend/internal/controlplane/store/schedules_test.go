package store

import (
	"context"
	"testing"
	"time"
)

// ptrTime 让测试能像调用方一样直接给出可空的时间字段。
func ptrTime(t time.Time) *time.Time {
	return &t
}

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

// TestAdvanceScheduleClearsLeaseAndRecordsRun 覆盖执行器收尾会用到的几个方法：
// 推进时间必须释放租约，否则计划会被上一次崩溃的租约永久卡住。
func TestAdvanceScheduleClearsLeaseAndRecordsRun(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	sch, err := s.CreateSchedule(ctx, Schedule{
		ID: "sch_1", Name: "x", Cadence: ScheduleCadenceDaily,
		Timezone: "Asia/Shanghai", Hour: 1, Enabled: true, NextRunAt: ptrTime(now.Add(-time.Minute)),
	})
	if err != nil {
		t.Fatalf("create schedule: %v", err)
	}
	if ok, err := s.ClaimSchedule(ctx, sch.ID, "worker", now.Add(time.Minute)); err != nil || !ok {
		t.Fatalf("claim = %v, %v", ok, err)
	}
	run, err := s.UpsertScheduleRun(ctx, ScheduleRun{
		ScheduleID: sch.ID, OccurrenceKey: "1", Trigger: "scheduled", Status: ScheduleRunPending,
	})
	if err != nil {
		t.Fatalf("upsert run: %v", err)
	}
	if err := s.SetScheduleRunSession(ctx, run.ID, "n1", "s1", "/w"); err != nil {
		t.Fatalf("set run session: %v", err)
	}
	if err := s.MarkScheduleRun(ctx, run.ID, ScheduleRunSent, "", ""); err != nil {
		t.Fatalf("mark run: %v", err)
	}
	loaded, ok, err := s.GetScheduleRun(ctx, run.ID)
	if err != nil || !ok {
		t.Fatalf("get run = %v, %v", ok, err)
	}
	if loaded.Status != ScheduleRunSent || loaded.Directory != "/w" {
		t.Fatalf("run = %+v", loaded)
	}

	next := now.Add(time.Hour)
	if err := s.AdvanceSchedule(ctx, sch.ID, next, now); err != nil {
		t.Fatalf("advance: %v", err)
	}
	got, ok, err := s.GetScheduleFor(ctx, "", sch.ID)
	if err != nil || !ok {
		t.Fatalf("get schedule = %v, %v", ok, err)
	}
	if got.LeaseOwner != "" || got.LeaseUntil != nil {
		t.Fatalf("lease not cleared: %+v", got)
	}
	if got.NextRunAt == nil || !got.NextRunAt.Equal(next) {
		t.Fatalf("next run = %v, want %v", got.NextRunAt, next)
	}

	lastRuns, err := s.ListLastRunsFor(ctx, []string{sch.ID})
	if err != nil {
		t.Fatalf("last runs: %v", err)
	}
	if lastRuns[sch.ID].ID != run.ID {
		t.Fatalf("last run = %+v, want run %d", lastRuns[sch.ID], run.ID)
	}

	got.Name = "改名"
	got.NextRunAt = ptrTime(next.Add(time.Minute))
	if ok, err := s.UpdateScheduleFor(ctx, "", got); err != nil || !ok {
		t.Fatalf("update = %v, %v", ok, err)
	}
	updated, ok, err := s.GetScheduleFor(ctx, "", sch.ID)
	if err != nil || !ok {
		t.Fatalf("get updated schedule = %v, %v", ok, err)
	}
	if updated.Name != "改名" || updated.NextRunAt == nil || !updated.NextRunAt.Equal(next.Add(time.Minute)) {
		t.Fatalf("updated = %+v", updated)
	}
}
