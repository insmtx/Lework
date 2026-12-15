package usage

import (
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

func turnFixture(node, session, id string, startedMS, durationMS int64, currency string, cost int64) store.UsageTurn {
	input, output := int64(10), int64(20)
	started := time.UnixMilli(startedMS).UTC()
	return store.UsageTurn{
		NodeID: node, SessionID: session, TurnID: id, ProjectKey: "p1", Engine: "opencode",
		StartedAt: started, CompletedAt: started.Add(time.Duration(durationMS) * time.Millisecond),
		DurationMS: durationMS, InputTokens: &input, OutputTokens: &output,
		CostMicros: &cost, CostCurrency: currency,
	}
}

func TestSummaryBucketsByDayAndTotalsCosts(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load tz: %v", err)
	}
	// 2026-12-12T16:30:00Z 在上海是 12-13 00:30。
	dayOne := time.Date(2026, 12, 12, 16, 30, 0, 0, time.UTC).UnixMilli()
	dayTwo := time.Date(2026, 12, 13, 17, 0, 0, 0, time.UTC).UnixMilli()
	rows := []store.UsageTurn{
		turnFixture("n1", "s1", "a1", dayOne, 1000, "USD", 100),
		turnFixture("n1", "s1", "a2", dayOne+5000, 2000, "USD", 200),
		turnFixture("n2", "s2", "a3", dayTwo, 4000, "EUR", 300),
	}

	totals, buckets, known := Summary(rows, "day", loc, Window{}, nil)

	if totals.Turns != 3 || totals.RuntimeMS != 7000 || totals.Sessions != 2 {
		t.Fatalf("totals = %+v", totals)
	}
	if totals.InputTokens != 30 || totals.OutputTokens != 60 || !known.Tokens {
		t.Fatalf("tokens = %+v known=%+v", totals, known)
	}
	// 两个币种必须并列，不能合并成一个数。
	if len(totals.Costs) != 2 || totals.CostMicros != 0 || totals.CostCurrency != "" {
		t.Fatalf("costs = %+v micros=%d currency=%q", totals.Costs, totals.CostMicros, totals.CostCurrency)
	}
	if !known.Cost {
		t.Fatalf("known = %+v, want cost known", known)
	}
	if len(buckets) != 2 || buckets[0].Key != "2026-12-13" || buckets[1].Key != "2026-12-14" {
		t.Fatalf("buckets = %+v, want tz-aware days", buckets)
	}
	if buckets[0].Turns != 2 || buckets[0].RuntimeMS != 3000 {
		t.Fatalf("first bucket = %+v", buckets[0])
	}
}

func TestSummaryBucketsByHourRespectsTimezone(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load tz: %v", err)
	}
	// 2026-12-12T16:30:00Z 在上海是 12-13 00:30，同一小时的两轮合并，下一小时另起一桶。
	hourOne := time.Date(2026, 12, 12, 16, 30, 0, 0, time.UTC).UnixMilli()
	hourTwo := time.Date(2026, 12, 12, 17, 5, 0, 0, time.UTC).UnixMilli()
	rows := []store.UsageTurn{
		turnFixture("n1", "s1", "a1", hourOne, 1000, "USD", 100),
		turnFixture("n1", "s1", "a2", hourOne+120_000, 2000, "USD", 200),
		turnFixture("n1", "s1", "a3", hourTwo, 4000, "USD", 300),
	}

	_, buckets, _ := Summary(rows, "hour", loc, Window{}, nil)

	if len(buckets) != 2 {
		t.Fatalf("buckets = %+v", buckets)
	}
	if buckets[0].Key != "2026-12-13T00:00" || buckets[0].Turns != 2 || buckets[0].RuntimeMS != 3000 {
		t.Fatalf("first bucket = %+v", buckets[0])
	}
	if buckets[1].Key != "2026-12-13T01:00" || buckets[1].Turns != 1 || buckets[1].RuntimeMS != 4000 {
		t.Fatalf("second bucket = %+v", buckets[1])
	}
}

func TestSummaryBucketByProjectAndSingleCurrency(t *testing.T) {
	rows := []store.UsageTurn{
		turnFixture("n1", "s1", "a1", 1000, 1000, "USD", 100),
		turnFixture("n1", "s2", "a2", 2000, 3000, "USD", 200),
	}
	rows[1].ProjectKey = "p2"

	totals, buckets, _ := Summary(rows, "project", time.UTC, Window{}, nil)
	if totals.CostMicros != 300 || totals.CostCurrency != "USD" {
		t.Fatalf("totals = %+v, want flat single-currency cost", totals)
	}
	if len(buckets) != 2 {
		t.Fatalf("buckets = %+v", buckets)
	}
	// 非日期分组按运行时长降序，p2 有 3000ms。
	if buckets[0].Key != "p2" || buckets[0].RuntimeMS != 3000 {
		t.Fatalf("buckets = %+v, want longest first", buckets)
	}
}

func TestAggregateSessionsGroupsTurns(t *testing.T) {
	rows := []store.UsageTurn{
		turnFixture("n1", "s1", "a1", 1000, 1000, "USD", 100),
		turnFixture("n1", "s1", "a2", 5000, 2000, "USD", 200),
		turnFixture("n1", "s2", "a3", 9000, 3000, "", 0),
	}
	agg := AggregateSessions(rows, Window{}, nil)
	first := agg[Key{NodeID: "n1", SessionID: "s1"}]
	if first.Turns != 2 || first.RuntimeMS != 3000 || len(first.Costs) != 1 || first.Costs[0].Micros != 300 {
		t.Fatalf("s1 aggregate = %+v", first)
	}
	if first.FirstTurnAt == nil || first.LastTurnAt == nil || !first.LastTurnAt.After(*first.FirstTurnAt) {
		t.Fatalf("s1 window = %+v", first)
	}
	if second := agg[Key{NodeID: "n1", SessionID: "s2"}]; second.Turns != 1 || len(second.Costs) != 1 || second.Costs[0].Currency != "" {
		t.Fatalf("s2 aggregate = %+v", second)
	}
}

func TestSummaryDedupsParentChildRuntimeAndSplitsAcrossDays(t *testing.T) {
	base := time.Date(2026, 12, 15, 23, 30, 0, 0, time.UTC)
	parent := turnFixture("n1", "parent", "p1", base.UnixMilli(), 60*60*1000, "USD", 100)
	child := turnFixture("n1", "child", "c1", base.Add(15*time.Minute).UnixMilli(), 30*60*1000, "USD", 200)
	child.ParentID = "parent"
	rows := []store.UsageTurn{parent, child}

	totals, buckets, _ := Summary(rows, "day", time.UTC, Window{}, nil)
	if totals.RuntimeMS != 60*60*1000 {
		t.Fatalf("total runtime = %d, want 3600000", totals.RuntimeMS)
	}
	if len(buckets) != 2 {
		t.Fatalf("buckets = %+v", buckets)
	}
	if buckets[0].Key != "2026-12-15" || buckets[0].RuntimeMS != 30*60*1000 {
		t.Fatalf("day one bucket = %+v", buckets[0])
	}
	if buckets[1].Key != "2026-12-16" || buckets[1].RuntimeMS != 30*60*1000 {
		t.Fatalf("day two bucket = %+v", buckets[1])
	}

	agg := AggregateSessions(rows, Window{}, nil)
	if got := agg[Key{NodeID: "n1", SessionID: "parent"}].RuntimeMS; got != 60*60*1000 {
		t.Fatalf("parent runtime = %d, want tree total 3600000", got)
	}
	if got := agg[Key{NodeID: "n1", SessionID: "child"}].RuntimeMS; got != 30*60*1000 {
		t.Fatalf("child runtime = %d, want 1800000", got)
	}
}

func TestSummaryClipsWindowRuntimeButKeepsStartedTurns(t *testing.T) {
	from := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	base := from.Add(-20 * time.Minute)
	rows := []store.UsageTurn{
		turnFixture("n1", "s1", "a1", base.UnixMilli(), 40*60*1000, "USD", 100),
		turnFixture("n1", "s1", "a2", from.Add(10*time.Minute).UnixMilli(), 5*60*1000, "USD", 100),
	}
	totals, _, _ := Summary(rows, "day", time.UTC, Window{From: from, To: from.Add(time.Hour)}, nil)
	if totals.RuntimeMS != 25*60*1000 {
		t.Fatalf("runtime = %d, want clipped 20m + 5m", totals.RuntimeMS)
	}
	if totals.Turns != 1 {
		t.Fatalf("turns = %d, want only the turn started in window", totals.Turns)
	}
}

func TestAggregateSessionsWindowClipsRuntimeAndSkipsOutOfWindowTurns(t *testing.T) {
	from := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	base := from.Add(-20 * time.Minute)
	rows := []store.UsageTurn{
		turnFixture("n1", "s1", "a1", base.UnixMilli(), 40*60*1000, "USD", 100),
		turnFixture("n1", "s1", "a2", from.Add(10*time.Minute).UnixMilli(), 5*60*1000, "USD", 100),
	}
	agg := AggregateSessions(rows, Window{From: from, To: from.Add(time.Hour)}, nil)
	got := agg[Key{NodeID: "n1", SessionID: "s1"}]
	if got.Turns != 1 || got.RuntimeMS != 25*60*1000 {
		t.Fatalf("aggregate = %+v, want 1 turn / 25m runtime", got)
	}
	if got.InputTokens != 10 || got.OutputTokens != 20 {
		t.Fatalf("tokens = %+v, want only the in-window turn", got)
	}
	if len(got.Costs) != 1 || got.Costs[0].Micros != 100 {
		t.Fatalf("costs = %+v, want only the in-window turn", got.Costs)
	}
	if got.FirstTurnAt == nil || !got.FirstTurnAt.Equal(from.Add(10*time.Minute)) {
		t.Fatalf("first turn = %v, want in-window start", got.FirstTurnAt)
	}
}

func TestSummarySplitsHourRuntimeAcrossBoundary(t *testing.T) {
	base := time.Date(2026, 12, 15, 10, 50, 0, 0, time.UTC)
	rows := []store.UsageTurn{
		turnFixture("n1", "s1", "a1", base.UnixMilli(), 20*60*1000, "USD", 100),
	}
	_, buckets, _ := Summary(rows, "hour", time.UTC, Window{}, nil)
	if len(buckets) != 2 {
		t.Fatalf("buckets = %+v", buckets)
	}
	if buckets[0].Key != "2026-12-15T10:00" || buckets[0].RuntimeMS != 10*60*1000 || buckets[0].Turns != 1 {
		t.Fatalf("first hour = %+v", buckets[0])
	}
	if buckets[1].Key != "2026-12-15T11:00" || buckets[1].RuntimeMS != 10*60*1000 || buckets[1].Turns != 0 {
		t.Fatalf("second hour = %+v", buckets[1])
	}
}
