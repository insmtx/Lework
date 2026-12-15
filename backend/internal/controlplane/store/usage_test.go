package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestUsageTablesMigrated(t *testing.T) {
	s := openTestStore(t)
	for _, model := range []any{&UsageSession{}, &UsageTurn{}, &UsageSyncState{}, &UsageLease{}} {
		if !s.db.Migrator().HasTable(model) {
			t.Fatalf("expected %T table to be migrated", model)
		}
	}
}

func TestUpsertUsageSessionRoundTrip(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	cost, input := int64(12000), int64(100)
	row := UsageSession{
		NodeID: "n1", SessionID: "s1", ProjectKey: "p1", Directory: "/w",
		Title: "first", Engine: "opencode", ModelProvider: "p", ModelID: "m",
		SourceCreatedAt: at, FirstTurnAt: &at, LastTurnAt: &at, LastMessageAt: &at,
		LastSeenAt: at, SyncedAt: at,
		ReportedCostMicros: &cost, ReportedCostCurrency: "USD", ReportedInputTokens: &input,
	}
	if err := s.UpsertUsageSession(ctx, row); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	got, ok, err := s.GetUsageSession(ctx, "n1", "s1")
	if err != nil || !ok {
		t.Fatalf("get = %v, %v; want found", ok, err)
	}
	if got.Title != "first" || got.ProjectKey != "p1" || got.ReportedCostMicros == nil || *got.ReportedCostMicros != cost {
		t.Fatalf("row = %+v", got)
	}

	created := got.CreatedAt
	row.Title = "renamed"
	if err := s.UpsertUsageSession(ctx, row); err != nil {
		t.Fatalf("second upsert: %v", err)
	}
	got, _, err = s.GetUsageSession(ctx, "n1", "s1")
	if err != nil {
		t.Fatalf("get after update: %v", err)
	}
	if got.Title != "renamed" {
		t.Fatalf("Title = %q, want renamed", got.Title)
	}
	if !got.CreatedAt.Equal(created) {
		t.Fatalf("CreatedAt = %v, want preserved %v", got.CreatedAt, created)
	}
}

func TestGetUsageSessionMissing(t *testing.T) {
	s := openTestStore(t)
	_, ok, err := s.GetUsageSession(context.Background(), "nope", "none")
	if err != nil || ok {
		t.Fatalf("get = %v, %v; want not found and no error", ok, err)
	}
}

func TestUpsertUsageTurnsIsIdempotent(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	turn := UsageTurn{
		NodeID: "n1", SessionID: "s1", TurnID: "m1", MessageID: "m1",
		StartedAt: start, CompletedAt: start.Add(time.Second), DurationMS: 1000,
		ProjectKey: "p1", Engine: "opencode",
	}
	if err := s.UpsertUsageTurns(ctx, []UsageTurn{turn}); err != nil {
		t.Fatalf("first upsert: %v", err)
	}
	turn.DurationMS = 1200
	if err := s.UpsertUsageTurns(ctx, []UsageTurn{turn}); err != nil {
		t.Fatalf("second upsert: %v", err)
	}

	var rows []UsageTurn
	if err := s.db.WithContext(ctx).Find(&rows).Error; err != nil {
		t.Fatalf("query: %v", err)
	}
	if len(rows) != 1 || rows[0].DurationMS != 1200 {
		t.Fatalf("rows = %+v, want one updated turn", rows)
	}
}

func TestUsageTurnsSameTurnIDDifferentSessions(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	rows := []UsageTurn{
		{NodeID: "n1", SessionID: "forked", TurnID: "m1", StartedAt: at, CompletedAt: at, DurationMS: 1},
		{NodeID: "n1", SessionID: "source", TurnID: "m1", StartedAt: at, CompletedAt: at, DurationMS: 1},
	}
	if err := s.UpsertUsageTurns(ctx, rows); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	var count int64
	if err := s.db.WithContext(ctx).Model(&UsageTurn{}).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 2 {
		t.Fatalf("count = %d, want 2 (fork must not overwrite source)", count)
	}
}

func TestUsageLeaseAcquireRenewTakeover(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	now := time.Now()

	ok, err := s.AcquireUsageLease(ctx, "collector", "a", now.Add(time.Minute))
	if err != nil || !ok {
		t.Fatalf("acquire a = %v, %v; want true", ok, err)
	}
	if ok, err := s.AcquireUsageLease(ctx, "collector", "b", now.Add(time.Minute)); err != nil || ok {
		t.Fatalf("acquire b = %v, %v; want false while a holds", ok, err)
	}
	if ok, err := s.RenewUsageLease(ctx, "collector", "a", now.Add(2*time.Minute)); err != nil || !ok {
		t.Fatalf("renew a = %v, %v; want true", ok, err)
	}
	if ok, err := s.RenewUsageLease(ctx, "collector", "b", now.Add(2*time.Minute)); err != nil || ok {
		t.Fatalf("renew b = %v, %v; want false", ok, err)
	}

	// 把租约改成已过期，模拟 a 崩溃后 b 接手。
	if ok, err := s.RenewUsageLease(ctx, "collector", "a", now.Add(-time.Second)); err != nil || !ok {
		t.Fatalf("expire a = %v, %v", ok, err)
	}
	if ok, err := s.AcquireUsageLease(ctx, "collector", "b", now.Add(time.Minute)); err != nil || !ok {
		t.Fatalf("takeover b = %v, %v; want true", ok, err)
	}
	if ok, err := s.RenewUsageLease(ctx, "collector", "a", now.Add(time.Minute)); err != nil || ok {
		t.Fatalf("renew a after takeover = %v, %v; want false", ok, err)
	}
	lease, ok, err := s.GetUsageLease(ctx, "collector")
	if err != nil || !ok || lease.Owner != "b" {
		t.Fatalf("lease = %+v, %v, %v; want owner b", lease, ok, err)
	}
}

func TestReleaseUsageLease(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	now := time.Now()
	if ok, err := s.AcquireUsageLease(ctx, "collector", "a", now.Add(time.Minute)); err != nil || !ok {
		t.Fatalf("acquire a = %v, %v", ok, err)
	}
	if err := s.ReleaseUsageLease(ctx, "collector", "b"); err != nil {
		t.Fatalf("release by non-owner: %v", err)
	}
	if ok, err := s.AcquireUsageLease(ctx, "collector", "c", now.Add(time.Minute)); err != nil || ok {
		t.Fatalf("acquire c while a holds = %v, %v; want false", ok, err)
	}
	if err := s.ReleaseUsageLease(ctx, "collector", "a"); err != nil {
		t.Fatalf("release a: %v", err)
	}
	lease, ok, err := s.GetUsageLease(ctx, "collector")
	if err != nil || !ok {
		t.Fatalf("get after release = %v, %v", ok, err)
	}
	if lease.LeaseUntil != nil {
		t.Fatalf("LeaseUntil = %v, want nil after release", lease.LeaseUntil)
	}
	if ok, err := s.AcquireUsageLease(ctx, "collector", "c", now.Add(time.Minute)); err != nil || !ok {
		t.Fatalf("acquire c after release = %v, %v; want true", ok, err)
	}
}

func TestGetUsageLeaseMissing(t *testing.T) {
	s := openTestStore(t)
	_, ok, err := s.GetUsageLease(context.Background(), "nope")
	if err != nil || ok {
		t.Fatalf("get = %v, %v; want not found and no error", ok, err)
	}
}

func TestUsageTurnsStoreUTC(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	local := time.Date(2026, 12, 13, 18, 0, 0, 0, time.FixedZone("CST", 8*3600))
	turn := UsageTurn{
		NodeID: "n1", SessionID: "s1", TurnID: "m1",
		StartedAt: local, CompletedAt: local.Add(time.Second), DurationMS: 1000,
	}
	if err := s.UpsertUsageTurns(ctx, []UsageTurn{turn}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	var rows []UsageTurn
	if err := s.db.WithContext(ctx).Find(&rows).Error; err != nil {
		t.Fatalf("query: %v", err)
	}
	if len(rows) != 1 || !rows[0].StartedAt.Equal(local) || rows[0].StartedAt.Location() != time.UTC {
		t.Fatalf("StartedAt = %v, want %v in UTC", rows[0].StartedAt, local)
	}
}

func TestUpsertUsageTurnsRejectsInvalidTiming(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	cases := []UsageTurn{
		{NodeID: "n1", SessionID: "s1", TurnID: "neg", StartedAt: start, CompletedAt: start, DurationMS: -1},
		{NodeID: "n1", SessionID: "s1", TurnID: "back", StartedAt: start, CompletedAt: start.Add(-time.Second), DurationMS: 0},
	}
	for _, turn := range cases {
		if err := s.UpsertUsageTurns(ctx, []UsageTurn{turn}); err == nil {
			t.Fatalf("turn %q: want validation error", turn.TurnID)
		}
	}
	var count int64
	if err := s.db.WithContext(ctx).Model(&UsageTurn{}).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Fatalf("count = %d, want nothing written after rejected batch", count)
	}
}

func TestUpsertUsageTurnsDedupesBatch(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	first := UsageTurn{NodeID: "n1", SessionID: "s1", TurnID: "m1", StartedAt: start, CompletedAt: start, DurationMS: 1000}
	second := first
	second.DurationMS = 1200
	if err := s.UpsertUsageTurns(ctx, []UsageTurn{first, second}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	var rows []UsageTurn
	if err := s.db.WithContext(ctx).Find(&rows).Error; err != nil {
		t.Fatalf("query: %v", err)
	}
	if len(rows) != 1 || rows[0].DurationMS != 1200 {
		t.Fatalf("rows = %+v, want one row with the last value", rows)
	}
}

func TestUpsertUsageTurnsChunksLargeBatch(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	rows := make([]UsageTurn, 1200)
	for i := range rows {
		rows[i] = UsageTurn{
			NodeID: "n1", SessionID: "s1", TurnID: fmt.Sprintf("m%d", i),
			StartedAt: start, CompletedAt: start, DurationMS: 1000,
		}
	}
	// 超过单条语句的参数上限时必须分多批写入，不能整批失败。
	if err := s.UpsertUsageTurns(ctx, rows); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	var count int64
	if err := s.db.WithContext(ctx).Model(&UsageTurn{}).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != int64(len(rows)) {
		t.Fatalf("rows = %d, want %d", count, len(rows))
	}
}

func TestListUsageTurnsForTree(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, sess := range []UsageSession{
		{NodeID: "n1", SessionID: "s1", LastSeenAt: now, SyncedAt: now},
		{NodeID: "n1", SessionID: "s2", ParentID: "s1", LastSeenAt: now, SyncedAt: now},
		{NodeID: "n1", SessionID: "s3", ParentID: "s2", LastSeenAt: now, SyncedAt: now},
		{NodeID: "n1", SessionID: "other", LastSeenAt: now, SyncedAt: now},
		{NodeID: "n2", SessionID: "s2", ParentID: "s1", LastSeenAt: now, SyncedAt: now},
	} {
		if err := s.UpsertUsageSession(ctx, sess); err != nil {
			t.Fatalf("seed session %+v: %v", sess, err)
		}
	}
	start := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	var turns []UsageTurn
	for _, id := range []string{"s1", "s2", "s3", "other"} {
		turns = append(turns, UsageTurn{
			NodeID: "n1", SessionID: id, TurnID: "t_" + id,
			StartedAt: start, CompletedAt: start.Add(time.Minute), DurationMS: 60000,
		})
	}
	turns = append(turns, UsageTurn{
		NodeID: "n2", SessionID: "s2", TurnID: "t_other_node",
		StartedAt: start, CompletedAt: start.Add(time.Minute), DurationMS: 60000,
	})
	if err := s.UpsertUsageTurns(ctx, turns); err != nil {
		t.Fatalf("seed turns: %v", err)
	}

	rows, err := s.ListUsageTurnsForTree(ctx, "n1", "s1")
	if err != nil {
		t.Fatalf("tree turns: %v", err)
	}
	got := map[string]bool{}
	for _, row := range rows {
		got[row.NodeID+"/"+row.SessionID] = true
	}
	if len(rows) != 3 || !got["n1/s1"] || !got["n1/s2"] || !got["n1/s3"] {
		t.Fatalf("rows = %+v, want n1 s1/s2/s3 only", rows)
	}
}

func TestListUsageTurnsRangeOverlapsWindow(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	from := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	to := from.Add(time.Hour)
	turns := []UsageTurn{
		{NodeID: "n1", SessionID: "s1", TurnID: "overlap", StartedAt: from.Add(-10 * time.Minute), CompletedAt: from.Add(5 * time.Minute), DurationMS: 900000},
		{NodeID: "n1", SessionID: "s1", TurnID: "ended_at_from", StartedAt: from.Add(-time.Minute), CompletedAt: from, DurationMS: 60000},
		{NodeID: "n1", SessionID: "s1", TurnID: "zero_at_from", StartedAt: from, CompletedAt: from},
		{NodeID: "n1", SessionID: "s1", TurnID: "starts_at_to", StartedAt: to, CompletedAt: to.Add(time.Minute), DurationMS: 60000},
	}
	if err := s.UpsertUsageTurns(ctx, turns); err != nil {
		t.Fatalf("seed turns: %v", err)
	}
	rows, err := s.ListUsageTurnsRange(ctx, UsageFilter{From: from, To: to, NodeIDs: []string{"n1"}})
	if err != nil {
		t.Fatalf("range turns: %v", err)
	}
	got := map[string]bool{}
	for _, row := range rows {
		got[row.TurnID] = true
	}
	if len(rows) != 2 || !got["overlap"] || !got["zero_at_from"] {
		t.Fatalf("rows = %+v, want overlap and zero_at_from", rows)
	}
}

func TestSaveUsageSyncStateRoundTrip(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	started := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	if err := s.SaveUsageSyncState(ctx, UsageSyncState{
		NodeID: "n1", LastStartedAt: started, SessionsSeen: 3,
	}); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := s.SaveUsageSyncState(ctx, UsageSyncState{
		NodeID: "n1", LastStartedAt: started.Add(time.Minute), SessionsSeen: 4,
		LastError: "boom", ListTruncated: true,
	}); err != nil {
		t.Fatalf("second save: %v", err)
	}

	states, err := s.ListUsageSyncStates(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(states) != 1 {
		t.Fatalf("states = %+v, want one row", states)
	}
	if states[0].SessionsSeen != 4 || states[0].LastError != "boom" || !states[0].ListTruncated {
		t.Fatalf("state = %+v", states[0])
	}
}
