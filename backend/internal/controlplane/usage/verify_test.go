package usage

import (
	"context"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

func seedSession(t *testing.T, st *store.Store, nodeID, sessionID string, reported *store.UsageSession) {
	t.Helper()
	row := store.UsageSession{
		NodeID: nodeID, SessionID: sessionID, Engine: "opencode",
		LastSeenAt: time.Now().UTC(), SyncedAt: time.Now().UTC(),
	}
	if reported != nil {
		row.ReportedCostMicros = reported.ReportedCostMicros
		row.ReportedCostCurrency = reported.ReportedCostCurrency
		row.ReportedInputTokens = reported.ReportedInputTokens
		row.ReportedOutputTokens = reported.ReportedOutputTokens
	}
	if err := st.UpsertUsageSession(context.Background(), row); err != nil {
		t.Fatalf("seed session: %v", err)
	}
}

func TestVerifyReportsMissingAndRepairs(t *testing.T) {
	st := openUsageStore(t)
	ctx := context.Background()
	node := onlineNode(t, st, "box")
	reportedCost, reportedInput := int64(400000), int64(8)
	seedSession(t, st, node.ID, "s1", &store.UsageSession{
		ReportedCostMicros: &reportedCost, ReportedCostCurrency: "USD", ReportedInputTokens: &reportedInput,
	})

	router := newFakeRouter()
	router.messageFn = func(string, string) ([]byte, error) {
		return page(userMessageJSON, assistantJSON), nil
	}
	report, err := Verify(ctx, st, router, VerifyOptions{NodeID: node.ID, SessionID: "s1", Repair: true})
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if report.SourceTurns != 1 || report.StoredTurns != 0 || len(report.Missing) != 1 || report.Missing[0] != "a1" {
		t.Fatalf("report = %+v", report)
	}
	if report.Reported == nil || report.Reported.CostMicros != 400000 {
		t.Fatalf("reported = %+v", report.Reported)
	}
	if report.Computed == nil || report.Computed.CostMicros != 500000 || report.Computed.InputTokens != 10 {
		t.Fatalf("computed = %+v", report.Computed)
	}
	if report.Diff == nil || report.Diff.CostMicros != -100000 || report.Diff.InputTokens != -2 {
		t.Fatalf("diff = %+v", report.Diff)
	}
	if !report.Repaired {
		t.Fatal("repaired = false, want true")
	}
	if got := router.count("session.list"); got != 0 {
		t.Fatalf("session.list calls = %d, want 0 (verify reads messages directly)", got)
	}
	turns, _ := st.ListUsageTurns(ctx, node.ID, "s1")
	if len(turns) != 1 || turns[0].TurnID != "a1" {
		t.Fatalf("turns = %+v, want the repaired turn", turns)
	}

	// 修好之后再核对一次应当干净。
	clean, err := Verify(ctx, st, router, VerifyOptions{NodeID: node.ID, SessionID: "s1"})
	if err != nil {
		t.Fatalf("second verify: %v", err)
	}
	if len(clean.Missing) != 0 || len(clean.Mismatched) != 0 || clean.StoredTurns != 1 {
		t.Fatalf("second report = %+v", clean)
	}
}

func TestVerifyReportsMismatchAndExtraWithoutDeleting(t *testing.T) {
	st := openUsageStore(t)
	ctx := context.Background()
	node := onlineNode(t, st, "box")
	seedSession(t, st, node.ID, "s1", nil)
	started := time.UnixMilli(2000).UTC()
	if err := st.UpsertUsageTurns(ctx, []store.UsageTurn{
		{
			NodeID: node.ID, SessionID: "s1", TurnID: "a1", Engine: "opencode",
			StartedAt: started, CompletedAt: started.Add(time.Second), DurationMS: 1000,
		},
		{
			NodeID: node.ID, SessionID: "s1", TurnID: "gone", Engine: "opencode",
			StartedAt: started, CompletedAt: started.Add(time.Second), DurationMS: 1000,
		},
	}); err != nil {
		t.Fatalf("seed turns: %v", err)
	}

	router := newFakeRouter()
	router.messageFn = func(string, string) ([]byte, error) {
		return page(userMessageJSON, assistantJSON), nil
	}
	report, err := Verify(ctx, st, router, VerifyOptions{NodeID: node.ID, SessionID: "s1", Repair: true})
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	foundDuration := false
	for _, mismatch := range report.Mismatched {
		if mismatch.TurnID == "a1" && mismatch.Field == "duration_ms" {
			foundDuration = true
		}
	}
	if !foundDuration {
		t.Fatalf("mismatched = %+v, want a1 duration_ms", report.Mismatched)
	}
	if len(report.Extra) != 1 || report.Extra[0] != "gone" {
		t.Fatalf("extra = %+v", report.Extra)
	}
	turns, _ := st.ListUsageTurns(ctx, node.ID, "s1")
	if len(turns) != 2 {
		t.Fatalf("turns = %+v, want extra turn kept", turns)
	}
	if turns[0].TurnID == "a1" && turns[0].DurationMS != 3000 {
		t.Fatalf("a1 duration = %d, want repaired 3000", turns[0].DurationMS)
	}
}

func TestVerifyMarksTruncatedAtPageLimit(t *testing.T) {
	st := openUsageStore(t)
	node := onlineNode(t, st, "box")
	router := newFakeRouter()
	router.messageFn = func(_ string, cursor string) ([]byte, error) {
		if cursor == "" {
			return pageNext("p1", assistantJSON), nil
		}
		return pageNext("p2", assistantJSON), nil
	}
	report, err := Verify(context.Background(), st, router, VerifyOptions{NodeID: node.ID, SessionID: "s1", Pages: 2})
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if !report.Truncated {
		t.Fatal("truncated = false, want true when the page bound is hit")
	}
	if got := router.count("session.messages"); got != 2 {
		t.Fatalf("message calls = %d, want the requested 2 pages", got)
	}
}
