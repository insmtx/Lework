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
	// 用当前时间而不是固定时间：ClaimSchedule 与真实时钟比较，写死会让
	// 用例在固定时刻之后永久失败。
	now := time.Now()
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
	if ok, err := s.AdvanceSchedule(ctx, sch.ID, "worker", next, now); err != nil || !ok {
		t.Fatalf("advance = %v, %v", ok, err)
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

	// 租约过期后被别的实例接手时，晚到的旧 owner 不能推进时间或清掉新租约。
	if ok, err := s.ClaimSchedule(ctx, sch.ID, "worker", now.Add(time.Minute)); err != nil || !ok {
		t.Fatalf("re-claim = %v, %v", ok, err)
	}
	if ok, err := s.AdvanceSchedule(ctx, sch.ID, "stale", next.Add(time.Minute), now); err != nil || ok {
		t.Fatalf("non-owner advance = %v, %v; want false, nil", ok, err)
	}
	guarded, _, err := s.GetScheduleFor(ctx, "", sch.ID)
	if err != nil {
		t.Fatalf("get guarded schedule: %v", err)
	}
	if guarded.NextRunAt == nil || !guarded.NextRunAt.Equal(next) || guarded.LeaseOwner != "worker" {
		t.Fatalf("non-owner changed schedule: %+v", guarded)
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

// TestDeleteScheduleDoesNotDeleteOtherUsersRuns 固化归属校验的顺序：删别人的
// 计划必须整个事务空转，不能先清掉对方的触发历史再因 user_id 不匹配留下来。
func TestDeleteScheduleDoesNotDeleteOtherUsersRuns(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	sch, err := s.CreateSchedule(ctx, Schedule{
		ID: "sch_1", UserID: "u1", Name: "x", Cadence: ScheduleCadenceDaily,
		Timezone: "Asia/Shanghai", Hour: 1,
	})
	if err != nil {
		t.Fatalf("create schedule: %v", err)
	}
	run, err := s.UpsertScheduleRun(ctx, ScheduleRun{
		ScheduleID: sch.ID, OccurrenceKey: "1", Status: ScheduleRunSent,
	})
	if err != nil {
		t.Fatalf("upsert run: %v", err)
	}

	deleted, err := s.DeleteScheduleFor(ctx, "u2", sch.ID)
	if err != nil || deleted {
		t.Fatalf("delete by non-owner = %v, %v; want false, nil", deleted, err)
	}
	if _, found, err := s.GetScheduleRun(ctx, run.ID); err != nil || !found {
		t.Fatalf("run gone after non-owner delete: found=%v, %v", found, err)
	}
	if _, found, err := s.GetScheduleFor(ctx, "u1", sch.ID); err != nil || !found {
		t.Fatalf("schedule gone after non-owner delete: found=%v, %v", found, err)
	}
}

// TestUpdateScheduleForKeepsSchedulerOwnedColumns 保证 PATCH 只改可编辑字段：
// 归属与调度器维护的列不能被调用方结构体里的零值（或伪造值）覆盖。
func TestUpdateScheduleForKeepsSchedulerOwnedColumns(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	lastRun := now.Add(-time.Hour)
	leaseUntil := now.Add(time.Minute)
	sch, err := s.CreateSchedule(ctx, Schedule{
		ID: "sch_1", UserID: "u1", Name: "旧名", Cadence: ScheduleCadenceDaily,
		Timezone: "Asia/Shanghai", Hour: 1, NextRunAt: ptrTime(now),
		NodeID: "n1", SessionID: "s1", LeaseOwner: "worker",
		LeaseUntil: ptrTime(leaseUntil), LastRunAt: ptrTime(lastRun),
	})
	if err != nil {
		t.Fatalf("create schedule: %v", err)
	}

	next := now.Add(2 * time.Hour)
	ok, err := s.UpdateScheduleFor(ctx, "u1", Schedule{
		ID: sch.ID, Name: "新名", UserID: "u2", NextRunAt: ptrTime(next),
		NodeID: "n2", SessionID: "s2", LeaseOwner: "hacker",
		LeaseUntil: ptrTime(now.Add(time.Hour)), LastRunAt: ptrTime(now),
	})
	if err != nil || !ok {
		t.Fatalf("update = %v, %v", ok, err)
	}

	got, found, err := s.GetScheduleFor(ctx, "u1", sch.ID)
	if err != nil || !found {
		t.Fatalf("get schedule = %v, %v", found, err)
	}
	if got.Name != "新名" || got.NextRunAt == nil || !got.NextRunAt.Equal(next) {
		t.Fatalf("editable fields not updated: %+v", got)
	}
	if got.UserID != "u1" || got.NodeID != "n1" || got.SessionID != "s1" || got.LeaseOwner != "worker" {
		t.Fatalf("scheduler-owned columns changed: %+v", got)
	}
	if got.LeaseUntil == nil || !got.LeaseUntil.Equal(leaseUntil) {
		t.Fatalf("lease until = %v, want %v", got.LeaseUntil, leaseUntil)
	}
	if got.LastRunAt == nil || !got.LastRunAt.Equal(lastRun) {
		t.Fatalf("last run = %v, want %v", got.LastRunAt, lastRun)
	}
}

func TestListScheduleRunsForReturnsNewestFirst(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 5, 21, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		if _, err := s.UpsertScheduleRun(ctx, ScheduleRun{
			ScheduleID: "sch_1", OccurrenceKey: time.Duration(i).String(), Trigger: "scheduled",
			Status: ScheduleRunSent, ScheduledAt: base.Add(time.Duration(i) * time.Hour),
		}); err != nil {
			t.Fatalf("upsert run %d: %v", i, err)
		}
	}
	rows, err := s.ListScheduleRunsFor(ctx, "sch_1", 2)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	if !rows[0].ScheduledAt.After(rows[1].ScheduledAt) {
		t.Fatalf("runs not newest first: %+v", rows)
	}
}
