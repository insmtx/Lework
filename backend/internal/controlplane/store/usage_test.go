package store

import (
	"context"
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
