package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/node"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

// seedUsageTurn 写入一条可预测的轮次，供汇总/明细断言。
func seedUsageTurn(t *testing.T, env *testEnv, nodeID, sessionID, turnID string, started time.Time, durationMS int64) {
	t.Helper()
	input, output, cost := int64(100), int64(50), int64(250000)
	if err := env.store.UpsertUsageTurns(context.Background(), []store.UsageTurn{{
		NodeID: nodeID, SessionID: sessionID, TurnID: turnID, ProjectKey: "p1", Engine: "opencode",
		StartedAt: started, CompletedAt: started.Add(time.Duration(durationMS) * time.Millisecond),
		DurationMS: durationMS, InputTokens: &input, OutputTokens: &output,
		CostMicros: &cost, CostCurrency: "USD",
	}}); err != nil {
		t.Fatalf("seed turn: %v", err)
	}
}

func seedUsageSession(t *testing.T, env *testEnv, nodeID, sessionID string) {
	t.Helper()
	if err := env.store.UpsertUsageSession(context.Background(), store.UsageSession{
		NodeID: nodeID, SessionID: sessionID, ProjectKey: "p1", Engine: "opencode",
		LastSeenAt: time.Now(), SyncedAt: time.Now(),
	}); err != nil {
		t.Fatalf("seed session: %v", err)
	}
}

func usageRange() string {
	from := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	to := from.Add(48 * time.Hour)
	return "from=" + url.QueryEscape(from.Format(time.RFC3339)) + "&to=" + url.QueryEscape(to.Format(time.RFC3339))
}

// TestUsageSummaryToleratesLegacyPagedTimezone 覆盖 0.18.32 及更早桌面端把
// 分页参数拼进 tz 的旧 URL（tz=Asia/Shanghai?limit=50）：截掉多余部分继续
// 分桶，不让整页报 unknown time zone。所有客户端升级后可删。
func TestUsageSummaryToleratesLegacyPagedTimezone(t *testing.T) {
	env := newTestEnv(t, time.Second)
	nodeRec, _, _ := env.addNode("dev-box")
	seedUsageTurn(t, env, nodeRec.ID, "s1", "a1", time.Date(2026, 12, 12, 17, 0, 0, 0, time.UTC), 1000)

	query := "/api/usage/summary?group_by=day&tz=" + url.QueryEscape("Asia/Shanghai") +
		"?limit=50&order=activity&" + usageRange()
	rec := env.do(http.MethodGet, query, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Range struct {
			TZ string `json:"tz"`
		} `json:"range"`
		Buckets []struct {
			Key string `json:"key"`
		} `json:"buckets"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Range.TZ != "Asia/Shanghai" {
		t.Fatalf("tz = %q, want Asia/Shanghai", body.Range.TZ)
	}
	if len(body.Buckets) != 1 || body.Buckets[0].Key != "2026-12-13" {
		t.Fatalf("buckets = %+v", body.Buckets)
	}
}

func TestUsageSummaryAggregatesAndBuckets(t *testing.T) {
	env := newTestEnv(t, time.Second)
	nodeRec, _, _ := env.addNode("dev-box")
	seedUsageTurn(t, env, nodeRec.ID, "s1", "a1", time.Date(2026, 12, 12, 3, 0, 0, 0, time.UTC), 1000)
	seedUsageTurn(t, env, nodeRec.ID, "s1", "a2", time.Date(2026, 12, 13, 4, 0, 0, 0, time.UTC), 2000)

	rec := env.do(http.MethodGet, "/api/usage/summary?group_by=day&"+usageRange(), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Totals struct {
			Turns     int64 `json:"turns"`
			RuntimeMS int64 `json:"runtime_ms"`
			Sessions  int64 `json:"sessions"`
		} `json:"totals"`
		Buckets []struct {
			Key       string `json:"key"`
			RuntimeMS int64  `json:"runtime_ms"`
		} `json:"buckets"`
		Known struct {
			Tokens bool `json:"tokens"`
			Cost   bool `json:"cost"`
		} `json:"known"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Totals.Turns != 2 || body.Totals.RuntimeMS != 3000 || body.Totals.Sessions != 1 {
		t.Fatalf("totals = %+v", body.Totals)
	}
	if len(body.Buckets) != 2 || body.Buckets[0].Key != "2026-12-12" || body.Buckets[1].Key != "2026-12-13" {
		t.Fatalf("buckets = %+v", body.Buckets)
	}
	if !body.Known.Tokens || !body.Known.Cost {
		t.Fatalf("known = %+v, want both true", body.Known)
	}
}

func TestUsageSummaryBucketsByHour(t *testing.T) {
	env := newTestEnv(t, time.Second)
	nodeRec, _, _ := env.addNode("dev-box")
	seedUsageTurn(t, env, nodeRec.ID, "s1", "a1", time.Date(2026, 12, 12, 3, 10, 0, 0, time.UTC), 1000)
	seedUsageTurn(t, env, nodeRec.ID, "s1", "a2", time.Date(2026, 12, 13, 4, 20, 0, 0, time.UTC), 2000)

	rec := env.do(http.MethodGet, "/api/usage/summary?group_by=hour&"+usageRange(), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Buckets []struct {
			Key string `json:"key"`
		} `json:"buckets"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Buckets) != 2 || body.Buckets[0].Key != "2026-12-12T03:00" || body.Buckets[1].Key != "2026-12-13T04:00" {
		t.Fatalf("buckets = %+v", body.Buckets)
	}
}

func TestUsageSummaryRejectsBadInput(t *testing.T) {
	env := newTestEnv(t, time.Second)
	cases := []string{
		"/api/usage/summary?from=not-a-time&to=2026-12-13T00:00:00Z",
		"/api/usage/summary?from=2026-12-13T00:00:00Z&to=2026-12-12T00:00:00Z",
		"/api/usage/summary?" + usageRange() + "&group_by=week",
		"/api/usage/summary?" + usageRange() + "&tz=Mars/Olympus",
		"/api/usage/summary?" + usageRange() + "&node=missing",
	}
	for _, target := range cases {
		rec := env.do(http.MethodGet, target, "")
		if rec.Code != http.StatusBadRequest && rec.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d: %s", target, rec.Code, rec.Body.String())
		}
	}
}

func TestUsageSessionsListAndDetail(t *testing.T) {
	env := newTestEnv(t, time.Second)
	nodeRec, _, _ := env.addNode("dev-box")
	seedUsageSession(t, env, nodeRec.ID, "s1")
	seedUsageTurn(t, env, nodeRec.ID, "s1", "a1", time.Date(2026, 12, 12, 3, 0, 0, 0, time.UTC), 1000)

	rec := env.do(http.MethodGet, "/api/usage/sessions?"+usageRange(), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("sessions status = %d: %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Sessions []struct {
			SessionID string `json:"session_id"`
			TurnCount int64  `json:"turn_count"`
		} `json:"sessions"`
		Total int `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if list.Total != 1 || len(list.Sessions) != 1 || list.Sessions[0].TurnCount != 1 {
		t.Fatalf("list = %+v", list)
	}

	detail := env.do(http.MethodGet, "/api/usage/sessions/"+nodeRec.ID+"/s1", "")
	if detail.Code != http.StatusOK {
		t.Fatalf("detail status = %d: %s", detail.Code, detail.Body.String())
	}
	if !strings.Contains(detail.Body.String(), `"session_id":"s1"`) {
		t.Fatalf("detail = %s", detail.Body.String())
	}

	turns := env.do(http.MethodGet, "/api/usage/sessions/"+nodeRec.ID+"/s1/turns", "")
	if turns.Code != http.StatusOK || !strings.Contains(turns.Body.String(), `"turn_id":"a1"`) {
		t.Fatalf("turns status = %d: %s", turns.Code, turns.Body.String())
	}

	// 不存在的会话必须 404，而不是回一个空明细。
	if rec := env.do(http.MethodGet, "/api/usage/sessions/"+nodeRec.ID+"/nope", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("missing session status = %d", rec.Code)
	}
}

func TestUsageIncludesSubagentsDedupedByDefault(t *testing.T) {
	env := newTestEnv(t, time.Second)
	nodeRec, _, _ := env.addNode("dev-box")
	ctx := context.Background()
	now := time.Now()
	for _, sess := range []store.UsageSession{
		{NodeID: nodeRec.ID, SessionID: "parent", ProjectKey: "p1", Engine: "opencode", LastSeenAt: now, SyncedAt: now},
		{NodeID: nodeRec.ID, SessionID: "a", ParentID: "parent", ProjectKey: "p1", Engine: "opencode", LastSeenAt: now, SyncedAt: now},
		{NodeID: nodeRec.ID, SessionID: "b", ParentID: "parent", ProjectKey: "p1", Engine: "opencode", LastSeenAt: now, SyncedAt: now},
	} {
		if err := env.store.UpsertUsageSession(ctx, sess); err != nil {
			t.Fatalf("seed session: %v", err)
		}
	}
	base := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	turns := []store.UsageTurn{
		{NodeID: nodeRec.ID, SessionID: "parent", TurnID: "p1", ProjectKey: "p1", Engine: "opencode",
			StartedAt: base, CompletedAt: base.Add(20 * time.Minute), DurationMS: 20 * 60 * 1000},
		{NodeID: nodeRec.ID, SessionID: "a", ParentID: "parent", TurnID: "a1", ProjectKey: "p1", Engine: "opencode",
			StartedAt: base.Add(5 * time.Minute), CompletedAt: base.Add(15 * time.Minute), DurationMS: 10 * 60 * 1000},
		{NodeID: nodeRec.ID, SessionID: "b", ParentID: "parent", TurnID: "b1", ProjectKey: "p1", Engine: "opencode",
			StartedAt: base.Add(5 * time.Minute), CompletedAt: base.Add(15 * time.Minute), DurationMS: 10 * 60 * 1000},
	}
	if err := env.store.UpsertUsageTurns(ctx, turns); err != nil {
		t.Fatalf("seed turns: %v", err)
	}

	summary := func(query string) struct {
		Totals struct {
			Turns     int64 `json:"turns"`
			RuntimeMS int64 `json:"runtime_ms"`
		} `json:"totals"`
	} {
		rec := env.do(http.MethodGet, "/api/usage/summary?group_by=day&"+usageRange()+query, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("summary status = %d: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Totals struct {
				Turns     int64 `json:"turns"`
				RuntimeMS int64 `json:"runtime_ms"`
			} `json:"totals"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode summary: %v", err)
		}
		return body
	}
	if body := summary(""); body.Totals.Turns != 3 || body.Totals.RuntimeMS != 30*60*1000 {
		t.Fatalf("default summary = %+v, want 3 turns / 30m", body.Totals)
	}
	if body := summary("&include_children=false"); body.Totals.Turns != 1 || body.Totals.RuntimeMS != 20*60*1000 {
		t.Fatalf("legacy summary = %+v, want 1 turn / 20m", body.Totals)
	}

	rec := env.do(http.MethodGet, "/api/usage/sessions?"+usageRange(), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("sessions status = %d: %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Sessions []struct {
			SessionID string `json:"session_id"`
			RuntimeMS int64  `json:"runtime_ms"`
		} `json:"sessions"`
		Total int `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if list.Total != 3 {
		t.Fatalf("list = %+v, want parent + two children", list)
	}
	for _, row := range list.Sessions {
		if row.SessionID == "parent" && row.RuntimeMS != 30*60*1000 {
			t.Fatalf("parent row runtime = %d, want tree total 30m", row.RuntimeMS)
		}
	}

	detail := env.do(http.MethodGet, "/api/usage/sessions/"+nodeRec.ID+"/parent", "")
	if detail.Code != http.StatusOK {
		t.Fatalf("detail status = %d: %s", detail.Code, detail.Body.String())
	}
	var body struct {
		Session struct {
			RuntimeMS int64 `json:"runtime_ms"`
		} `json:"session"`
		Totals struct {
			RuntimeMS int64 `json:"runtime_ms"`
		} `json:"totals"`
	}
	if err := json.Unmarshal(detail.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if body.Session.RuntimeMS != 30*60*1000 || body.Totals.RuntimeMS != 30*60*1000 {
		t.Fatalf("detail runtime = %+v, want tree total 30m", body)
	}
	turnsResp := env.do(http.MethodGet, "/api/usage/sessions/"+nodeRec.ID+"/parent/turns", "")
	if turnsResp.Code != http.StatusOK || strings.Contains(turnsResp.Body.String(), `"turn_id":"a1"`) {
		t.Fatalf("turns should list parent turns only: %s", turnsResp.Body.String())
	}
}

func TestUsageSessionsSkipTurnsStartedBeforeWindow(t *testing.T) {
	env := newTestEnv(t, time.Second)
	nodeRec, _, _ := env.addNode("dev-box")
	seedUsageSession(t, env, nodeRec.ID, "s1")
	// 轮次 23:50 开始，跨过 from=00:00；运行时长裁剪计入，但轮次数应为 0。
	seedUsageTurn(t, env, nodeRec.ID, "s1", "cross", time.Date(2026, 12, 11, 23, 50, 0, 0, time.UTC), 20*60*1000)

	rec := env.do(http.MethodGet, "/api/usage/summary?group_by=day&"+usageRange(), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("summary status = %d: %s", rec.Code, rec.Body.String())
	}
	var summary struct {
		Totals struct {
			Turns     int64 `json:"turns"`
			RuntimeMS int64 `json:"runtime_ms"`
		} `json:"totals"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &summary); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if summary.Totals.Turns != 0 || summary.Totals.RuntimeMS != 10*60*1000 {
		t.Fatalf("summary totals = %+v, want 0 turns / 10m clipped", summary.Totals)
	}

	listRec := env.do(http.MethodGet, "/api/usage/sessions?"+usageRange(), "")
	if listRec.Code != http.StatusOK {
		t.Fatalf("sessions status = %d: %s", listRec.Code, listRec.Body.String())
	}
	var list struct {
		Total int `json:"total"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if list.Total != 0 {
		t.Fatalf("session list total = %d, want 0 for out-of-window started turns", list.Total)
	}
}

func TestUsageSessionDetailReconciliationStaysParentOnly(t *testing.T) {
	env := newTestEnv(t, time.Second)
	nodeRec, _, _ := env.addNode("dev-box")
	ctx := context.Background()
	parentCost := int64(100)
	if err := env.store.UpsertUsageSession(ctx, store.UsageSession{
		NodeID: nodeRec.ID, SessionID: "parent", ProjectKey: "p1", Engine: "opencode",
		ReportedCostMicros: &parentCost, ReportedCostCurrency: "USD",
		LastSeenAt: time.Now(), SyncedAt: time.Now(),
	}); err != nil {
		t.Fatalf("seed parent session: %v", err)
	}
	for _, id := range []string{"a", "b"} {
		if err := env.store.UpsertUsageSession(ctx, store.UsageSession{
			NodeID: nodeRec.ID, SessionID: id, ParentID: "parent", ProjectKey: "p1", Engine: "opencode",
			LastSeenAt: time.Now(), SyncedAt: time.Now(),
		}); err != nil {
			t.Fatalf("seed child session %s: %v", id, err)
		}
	}
	base := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	parentTurnCost, childCost := int64(100), int64(200)
	turns := []store.UsageTurn{
		{NodeID: nodeRec.ID, SessionID: "parent", TurnID: "p1", ProjectKey: "p1", Engine: "opencode",
			StartedAt: base, CompletedAt: base.Add(20 * time.Minute), DurationMS: 20 * 60 * 1000,
			CostMicros: &parentTurnCost, CostCurrency: "USD"},
		{NodeID: nodeRec.ID, SessionID: "a", ParentID: "parent", TurnID: "a1", ProjectKey: "p1", Engine: "opencode",
			StartedAt: base.Add(5 * time.Minute), CompletedAt: base.Add(15 * time.Minute), DurationMS: 10 * 60 * 1000,
			CostMicros: &childCost, CostCurrency: "USD"},
		{NodeID: nodeRec.ID, SessionID: "b", ParentID: "parent", TurnID: "b1", ProjectKey: "p1", Engine: "opencode",
			StartedAt: base.Add(5 * time.Minute), CompletedAt: base.Add(15 * time.Minute), DurationMS: 10 * 60 * 1000,
			CostMicros: &childCost, CostCurrency: "USD"},
	}
	if err := env.store.UpsertUsageTurns(ctx, turns); err != nil {
		t.Fatalf("seed turns: %v", err)
	}

	detail := env.do(http.MethodGet, "/api/usage/sessions/"+nodeRec.ID+"/parent", "")
	if detail.Code != http.StatusOK {
		t.Fatalf("detail status = %d: %s", detail.Code, detail.Body.String())
	}
	var body struct {
		Session struct {
			RuntimeMS int64 `json:"runtime_ms"`
		} `json:"session"`
		Totals struct {
			RuntimeMS int64 `json:"runtime_ms"`
		} `json:"totals"`
		Computed struct {
			CostMicros int64 `json:"cost_micros"`
		} `json:"computed"`
		Diff struct {
			CostMicros int64 `json:"cost_micros"`
		} `json:"diff"`
	}
	if err := json.Unmarshal(detail.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if body.Totals.RuntimeMS != 30*60*1000 || body.Session.RuntimeMS != 30*60*1000 {
		t.Fatalf("detail runtime = %+v, want 30m tree total", body)
	}
	if body.Computed.CostMicros != 100 || body.Diff.CostMicros != 0 {
		t.Fatalf("reconciliation computed=%+v diff=%+v, want parent-only cost with zero diff", body.Computed, body.Diff)
	}

	legacy := env.do(http.MethodGet, "/api/usage/sessions/"+nodeRec.ID+"/parent?include_children=false", "")
	if legacy.Code != http.StatusOK {
		t.Fatalf("legacy detail status = %d: %s", legacy.Code, legacy.Body.String())
	}
	var legacyBody struct {
		Totals struct {
			RuntimeMS int64 `json:"runtime_ms"`
		} `json:"totals"`
	}
	if err := json.Unmarshal(legacy.Body.Bytes(), &legacyBody); err != nil {
		t.Fatalf("decode legacy detail: %v", err)
	}
	if legacyBody.Totals.RuntimeMS != 20*60*1000 {
		t.Fatalf("legacy detail runtime = %d, want 20m parent-only", legacyBody.Totals.RuntimeMS)
	}
}

func TestUsageModelFilterStillSuppressesParentRuntime(t *testing.T) {
	env := newTestEnv(t, time.Second)
	nodeRec, _, _ := env.addNode("dev-box")
	ctx := context.Background()
	for _, sess := range []store.UsageSession{
		{NodeID: nodeRec.ID, SessionID: "parent", ProjectKey: "p1", Engine: "opencode", ModelID: "model-a",
			LastSeenAt: time.Now(), SyncedAt: time.Now()},
		{NodeID: nodeRec.ID, SessionID: "child", ParentID: "parent", ProjectKey: "p1", Engine: "opencode", ModelID: "model-b",
			LastSeenAt: time.Now(), SyncedAt: time.Now()},
	} {
		if err := env.store.UpsertUsageSession(ctx, sess); err != nil {
			t.Fatalf("seed session: %v", err)
		}
	}
	base := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	turns := []store.UsageTurn{
		{NodeID: nodeRec.ID, SessionID: "parent", TurnID: "p1", ProjectKey: "p1", Engine: "opencode", ModelID: "model-a",
			StartedAt: base, CompletedAt: base.Add(20 * time.Minute), DurationMS: 20 * 60 * 1000},
		{NodeID: nodeRec.ID, SessionID: "child", ParentID: "parent", TurnID: "c1", ProjectKey: "p1", Engine: "opencode", ModelID: "model-b",
			StartedAt: base.Add(5 * time.Minute), CompletedAt: base.Add(15 * time.Minute), DurationMS: 10 * 60 * 1000},
	}
	if err := env.store.UpsertUsageTurns(ctx, turns); err != nil {
		t.Fatalf("seed turns: %v", err)
	}

	rec := env.do(http.MethodGet, "/api/usage/summary?group_by=day&model=model-a&"+usageRange(), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("summary status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Totals struct {
			Turns     int64 `json:"turns"`
			RuntimeMS int64 `json:"runtime_ms"`
		} `json:"totals"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if body.Totals.Turns != 1 || body.Totals.RuntimeMS != 10*60*1000 {
		t.Fatalf("filtered totals = %+v, want parent uncovered 10m", body.Totals)
	}
}

func TestUsageStatusReportsLeaderAndNodes(t *testing.T) {
	env := newTestEnv(t, time.Second)
	nodeRec, _, _ := env.addNode("dev-box")
	until := time.Now().Add(time.Minute)
	if err := env.store.SaveUsageSyncState(context.Background(), store.UsageSyncState{
		NodeID: nodeRec.ID, LastStartedAt: time.Now(), SessionsSeen: 3,
	}); err != nil {
		t.Fatalf("seed sync state: %v", err)
	}
	seedUsageTurn(t, env, nodeRec.ID, "s1", "a1", time.Date(2026, 12, 12, 3, 0, 0, 0, time.UTC), 1000)
	if _, err := env.store.AcquireUsageLease(context.Background(), "collector", "leader-a", until); err != nil {
		t.Fatalf("seed lease: %v", err)
	}

	rec := env.do(http.MethodGet, "/api/usage/status", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"owner":"leader-a"`) || !strings.Contains(body, `"sessions_seen":3`) {
		t.Fatalf("body = %s", body)
	}
	if !strings.Contains(body, `"earliest"`) || !strings.Contains(body, `"latest"`) {
		t.Fatalf("body = %s, want data range", body)
	}
}

func TestUsageVerifyRepairsTurns(t *testing.T) {
	env := newTestEnv(t, time.Second)
	// 只写节点记录、不注册本地连接：核对请求因此走转发替身。
	nodeRec := seedOnlyNode(t, env, "dev-box")
	seedUsageSession(t, env, nodeRec.ID, "s1")
	env.forward.setHandler(func(string, node.ForwardRequest) (node.ForwardResponse, error) {
		return node.ForwardResponse{Result: json.RawMessage(`{"messages":[
			{"id":"u1","role":"user","time":{"created":1000}},
			{"id":"a1","role":"assistant","time":{"created":1000,"completed":4000},"cost":{"amount":0.5,"currency":"USD"}}
		]}`)}, nil
	})

	rec := env.do(http.MethodPost, "/api/usage/verify", `{"node_id":"`+nodeRec.ID+`","session_id":"s1","repair":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("verify status = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"repaired":true`) || !strings.Contains(rec.Body.String(), `"missing":["a1"]`) {
		t.Fatalf("verify = %s", rec.Body.String())
	}
	turns, err := env.store.ListUsageTurns(context.Background(), nodeRec.ID, "s1")
	if err != nil || len(turns) != 1 || turns[0].DurationMS != 3000 {
		t.Fatalf("turns = %+v err = %v", turns, err)
	}
}

func TestUsageVerifyRejectsInvisibleNode(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec := env.do(http.MethodPost, "/api/usage/verify", `{"node_id":"missing","session_id":"s1"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
}

// seedOnlyNode 写一条节点记录但不注册连接，让节点调用走转发替身。
func seedOnlyNode(t *testing.T, env *testEnv, name string) store.Node {
	t.Helper()
	rec, err := env.store.UpsertLegacyNode(context.Background(), store.Node{
		Name: name, OS: "linux", Arch: "amd64", AgentVersion: "0.1.0", LastSeen: time.Now(),
	})
	if err != nil {
		t.Fatalf("seed node: %v", err)
	}
	return rec
}

// TestUsageSummaryAcceptsFixedOffsetTimezone 覆盖设备上报 GMT+08:00 这类非
// IANA 时区的场景：接口按偏移分桶，而不是整页报 unknown time zone。
func TestUsageSummaryAcceptsFixedOffsetTimezone(t *testing.T) {
	env := newTestEnv(t, time.Second)
	nodeRec, _, _ := env.addNode("dev-box")
	seedUsageTurn(t, env, nodeRec.ID, "s1", "a1", time.Date(2026, 12, 12, 17, 0, 0, 0, time.UTC), 1000)

	query := "/api/usage/summary?group_by=day&tz=" + url.QueryEscape("GMT+08:00") + "&" + usageRange()
	rec := env.do(http.MethodGet, query, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Range struct {
			TZ string `json:"tz"`
		} `json:"range"`
		Buckets []struct {
			Key string `json:"key"`
		} `json:"buckets"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Range.TZ != "GMT+08:00" {
		t.Fatalf("tz = %q, want GMT+08:00", body.Range.TZ)
	}
	// 17:00Z 在 +08 是次日 01:00，必须落到 12-13 这一桶。
	if len(body.Buckets) != 1 || body.Buckets[0].Key != "2026-12-13" {
		t.Fatalf("buckets = %+v", body.Buckets)
	}

	bad := env.do(http.MethodGet, "/api/usage/summary?tz="+url.QueryEscape("Mars/Olympus")+"&"+usageRange(), "")
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("invalid tz status = %d: %s", bad.Code, bad.Body.String())
	}
}
