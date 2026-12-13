package usage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/opencode"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

// fakeRouter 按方法返回脚本化应答，并记录调用次数，便于断言采集器没有
// 越权读取或重复扫描。
type fakeRouter struct {
	mu sync.Mutex

	listRaw  []byte
	listErr  error
	childRaw []byte
	childErr error
	// messageFn 按游标返回一页消息；未设置时返回空页。
	messageFn func(sessionID, cursor string) ([]byte, error)

	calls map[string]int
}

func newFakeRouter() *fakeRouter {
	return &fakeRouter{calls: make(map[string]int)}
}

func (f *fakeRouter) Request(_ context.Context, _ string, method string, params json.RawMessage) (json.RawMessage, error) {
	f.mu.Lock()
	f.calls[method]++
	f.mu.Unlock()

	switch method {
	case "session.list":
		return f.listRaw, f.listErr
	case "session.children":
		return f.childRaw, f.childErr
	case "session.messages":
		var p messagesParams
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		if f.messageFn == nil {
			return []byte(`{"messages":[],"next":""}`), nil
		}
		return f.messageFn(p.SessionID, p.Cursor)
	default:
		return nil, fmt.Errorf("unexpected method %s", method)
	}
}

func (f *fakeRouter) count(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[method]
}

func openUsageStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	return st
}

func onlineNode(t *testing.T, st *store.Store, name string) store.Node {
	t.Helper()
	ctx := context.Background()
	node, err := st.UpsertLegacyNode(ctx, store.Node{Name: name})
	if err != nil {
		t.Fatalf("create node: %v", err)
	}
	if err := st.TouchNode(ctx, node.ID, time.Now()); err != nil {
		t.Fatalf("touch node: %v", err)
	}
	return node
}

func testCollector(st *store.Store, router RequestRouter) *Collector {
	return NewCollector(st, router, Config{
		HeartbeatTimeout: time.Hour,
		SyncInterval:     time.Minute,
		SyncPages:        10,
		RequestTimeout:   time.Second,
		Now:              time.Now,
	})
}

func page(messages ...string) []byte {
	return []byte(`{"messages":[` + strings.Join(messages, ",") + `],"next":""}`)
}

const (
	userMessageJSON = `{"id":"u1","type":"user","text":"go","time":{"created":1000}}`
	assistantJSON   = `{"id":"a1","type":"assistant","content":[{"type":"text","text":"ok"}],` +
		`"finish":"stop","time":{"created":2000,"completed":5000},` +
		`"cost":{"amount":0.5,"currency":"USD"},` +
		`"tokens":{"input":10,"output":20,"reasoning":3,"cache":{"read":4,"write":5}},` +
		`"model":{"providerID":"p","id":"m"}}`
)

func TestCollectorSyncsSessionIdempotently(t *testing.T) {
	st := openUsageStore(t)
	ctx := context.Background()
	node := onlineNode(t, st, "box")
	if err := st.UpsertProjectIndex(ctx, []store.ProjectIndex{{
		ProjectKey: "p1", NodeID: node.ID, ProjectID: "p1", Canonical: "/w/p", CardKey: "card-1",
		LastSeen: time.Now().UTC(),
	}}); err != nil {
		t.Fatalf("upsert project index: %v", err)
	}

	router := newFakeRouter()
	router.listRaw = []byte(`{"sessions":[{"id":"s1","location":{"directory":"/w/p"},` +
		`"projectID":"p1","title":"work","engine":"opencode","time":{"created":1000,"updated":2000},` +
		`"model":{"providerID":"p","id":"m"},"cost":{"amount":0.25,"currency":"USD"},` +
		`"tokens":{"input":10,"output":20,"reasoning":3,"cache":{"read":4,"write":5}}}],"truncated":false}`)
	router.messageFn = func(string, string) ([]byte, error) {
		return page(userMessageJSON, assistantJSON), nil
	}
	collector := testCollector(st, router)

	collector.runCycle(ctx)

	turns, err := st.ListUsageTurns(ctx, node.ID, "s1")
	if err != nil {
		t.Fatalf("list turns: %v", err)
	}
	if len(turns) != 1 {
		t.Fatalf("turns = %+v, want one", turns)
	}
	turn := turns[0]
	if turn.DurationMS != 3000 || turn.PromptMessageID == nil || *turn.PromptMessageID != "u1" {
		t.Fatalf("turn = %+v, want 3000ms paired with u1", turn)
	}
	if turn.ProjectKey != "card-1" || turn.Engine != "opencode" || turn.ModelID != "m" {
		t.Fatalf("turn dimensions = %+v", turn)
	}
	if turn.InputTokens == nil || *turn.InputTokens != 10 || turn.CacheWriteTokens == nil || *turn.CacheWriteTokens != 5 {
		t.Fatalf("turn tokens = %+v", turn)
	}
	if turn.CostMicros == nil || *turn.CostMicros != 500000 || turn.CostCurrency != "USD" {
		t.Fatalf("turn cost = %+v %q", turn.CostMicros, turn.CostCurrency)
	}

	session, ok, err := st.GetUsageSession(ctx, node.ID, "s1")
	if err != nil || !ok {
		t.Fatalf("get session = %v, %v", ok, err)
	}
	if session.Title != "work" || session.LastMessageAt == nil || session.LastPromptMessageID == nil {
		t.Fatalf("session = %+v", session)
	}
	if session.ReportedCostMicros == nil || *session.ReportedCostMicros != 250000 {
		t.Fatalf("reported cost = %+v", session.ReportedCostMicros)
	}
	if session.LastSeenAt.IsZero() || session.SyncedAt.IsZero() {
		t.Fatalf("session timestamps = %+v %+v", session.LastSeenAt, session.SyncedAt)
	}

	// 未变化的会话第二轮跳过；把 updated 调新后重扫仍只有一行。
	collector.runCycle(ctx)
	if got := router.count("session.messages"); got != 1 {
		t.Fatalf("message calls = %d, want 1 (unchanged session must be skipped)", got)
	}
	router.listRaw = []byte(fmt.Sprintf(`{"sessions":[{"id":"s1","location":{"directory":"/w/p"},`+
		`"projectID":"p1","title":"work","engine":"opencode","time":{"created":1000,"updated":%d}}],"truncated":false}`,
		time.Now().Add(time.Hour).UnixMilli()))
	collector.runCycle(ctx)
	if got := router.count("session.messages"); got != 2 {
		t.Fatalf("message calls = %d, want 2 after the session reports a newer update", got)
	}
	turns, _ = st.ListUsageTurns(ctx, node.ID, "s1")
	if len(turns) != 1 {
		t.Fatalf("turns after rescan = %+v, want idempotent one row", turns)
	}
}

func TestCollectorCapturesTurnThatCompletesLater(t *testing.T) {
	st := openUsageStore(t)
	ctx := context.Background()
	node := onlineNode(t, st, "box")
	router := newFakeRouter()
	incomplete := `{"id":"a1","type":"assistant","time":{"created":2000}}`
	router.messageFn = func(string, string) ([]byte, error) {
		return page(userMessageJSON, incomplete), nil
	}
	collector := testCollector(st, router)
	session := opencode.Session{ID: "s1", Directory: "/w", ProjectID: "p1", Engine: "opencode"}
	now := time.Now()

	if _, err := collector.syncSession(ctx, node.ID, session, "p1", now); err != nil {
		t.Fatalf("first sync: %v", err)
	}
	if turns, _ := st.ListUsageTurns(ctx, node.ID, "s1"); len(turns) != 0 {
		t.Fatalf("turns = %+v, want none before completion", turns)
	}

	// 最新页始终重读，所以上一轮还没 completed 的消息这次能补上。
	router.messageFn = func(string, string) ([]byte, error) {
		return page(userMessageJSON, strings.Replace(incomplete, `"created":2000`, `"created":2000,"completed":6500`, 1)), nil
	}
	if _, err := collector.syncSession(ctx, node.ID, session, "p1", now.Add(time.Minute)); err != nil {
		t.Fatalf("second sync: %v", err)
	}
	turns, _ := st.ListUsageTurns(ctx, node.ID, "s1")
	if len(turns) != 1 || turns[0].DurationMS != 4500 {
		t.Fatalf("turns = %+v, want one 4500ms turn", turns)
	}
}

func TestCollectorPairsLeadingAssistantWithStoredPrompt(t *testing.T) {
	st := openUsageStore(t)
	ctx := context.Background()
	node := onlineNode(t, st, "box")
	at := time.UnixMilli(500)
	promptID := "u0"
	if err := st.UpsertUsageSession(ctx, store.UsageSession{
		NodeID: node.ID, SessionID: "s1",
		LastPromptMessageID: &promptID, LastPromptAt: &at,
		LastSeenAt: time.Now(), SyncedAt: time.Now(),
	}); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	router := newFakeRouter()
	router.messageFn = func(string, string) ([]byte, error) {
		return page(assistantJSON), nil
	}
	collector := testCollector(st, router)
	session := opencode.Session{ID: "s1", Engine: "opencode"}
	if _, err := collector.syncSession(ctx, node.ID, session, "p1", time.Now()); err != nil {
		t.Fatalf("sync: %v", err)
	}
	turns, _ := st.ListUsageTurns(ctx, node.ID, "s1")
	if len(turns) != 1 || turns[0].PromptMessageID == nil || *turns[0].PromptMessageID != "u0" {
		t.Fatalf("turns = %+v, want prompt u0 from the stored watermark", turns)
	}
}

func TestBuildTurnsMarksCopiedUpToForkBoundary(t *testing.T) {
	base := time.UnixMilli(1000)
	messages := []opencode.Message{
		{ID: "u0", Role: "user", Time: &opencode.MessageTime{Created: base.UnixMilli()}},
		{ID: "m1", Role: "assistant", Time: &opencode.MessageTime{Created: 2000, Completed: 3000}},
		{ID: "u1", Role: "user", Time: &opencode.MessageTime{Created: 3500}},
		{ID: "m2", Role: "assistant", Time: &opencode.MessageTime{Created: 4000, Completed: 5000}},
		{ID: "u2", Role: "user", Time: &opencode.MessageTime{Created: 5500}},
		{ID: "m3", Role: "assistant", Time: &opencode.MessageTime{Created: 6000, Completed: 7000}},
	}
	session := opencode.Session{
		ID: "s1", Engine: "opencode",
		Fork: &opencode.SessionFork{
			SessionID: "source",
			Boundary:  opencode.SessionForkBoundary{Type: "through", MessageID: "m2"},
		},
	}
	turns, _, _, _ := buildTurns("n1", session, "p1", store.UsageSession{}, messages)
	if len(turns) != 3 {
		t.Fatalf("turns = %+v, want three", turns)
	}
	if !turns[0].Copied || !turns[1].Copied || turns[2].Copied {
		t.Fatalf("copied flags = %v %v %v, want true true false", turns[0].Copied, turns[1].Copied, turns[2].Copied)
	}
}

func TestBuildTurnsKeepsOneRowPerCodexTurn(t *testing.T) {
	messages := []opencode.Message{
		{ID: "it_1", Role: "user", TurnID: "tu_1"},
		{ID: "it_2", Role: "assistant", TurnID: "tu_1"},
		{ID: "it_3", Role: "assistant", TurnID: "tu_1", Time: &opencode.MessageTime{Created: 100000, Completed: 160000}},
	}
	turns, _, _, _ := buildTurns("n1", opencode.Session{ID: "s1", Engine: "codex"}, "", store.UsageSession{}, messages)
	if len(turns) != 1 || turns[0].TurnID != "tu_1" || turns[0].DurationMS != 60000 {
		t.Fatalf("turns = %+v, want one tu_1 row", turns)
	}
}

func TestBuildTurnsLeavesPromptAndTimesUnknown(t *testing.T) {
	// 没有 user 消息、也没有已存 prompt：轮次仍然入账，但对话耗时为 NULL。
	// 没有 completed 的轮次不入账，绝不按事件时间推算。
	messages := []opencode.Message{
		{ID: "a1", Role: "assistant", Time: &opencode.MessageTime{Created: 1000, Completed: 2000}},
		{ID: "a2", Role: "assistant", Time: &opencode.MessageTime{Created: 3000}},
	}
	turns, promptID, promptAt, _ := buildTurns("n1", opencode.Session{ID: "s1"}, "", store.UsageSession{}, messages)
	if len(turns) != 1 || turns[0].TurnID != "a1" {
		t.Fatalf("turns = %+v, want only the completed turn", turns)
	}
	if promptID != nil || promptAt != nil || turns[0].PromptMessageID != nil {
		t.Fatalf("prompt = %v %v %v, want unknown", promptID, promptAt, turns[0].PromptMessageID)
	}
}

func TestDecodeSessionListAcceptsLegacyArray(t *testing.T) {
	sessions, truncated, err := decodeSessionList([]byte(`[{"id":"s1"}]`))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(sessions) != 1 || sessions[0].ID != "s1" || truncated {
		t.Fatalf("sessions = %+v, truncated = %v", sessions, truncated)
	}
}

func TestCollectorSkipsWhenLeaseIsHeldByAnotherInstance(t *testing.T) {
	st := openUsageStore(t)
	ctx := context.Background()
	onlineNode(t, st, "box")
	if ok, err := st.AcquireUsageLease(ctx, leaseName, "other", time.Now().Add(time.Hour)); err != nil || !ok {
		t.Fatalf("seed lease = %v, %v", ok, err)
	}
	router := newFakeRouter()
	router.listRaw = []byte(`{"sessions":[],"truncated":false}`)
	testCollector(st, router).runCycle(ctx)
	if got := router.count("session.list"); got != 0 {
		t.Fatalf("session.list calls = %d, want 0 for a non-leader", got)
	}
}

func TestCollectorRecordsNodeFailure(t *testing.T) {
	st := openUsageStore(t)
	ctx := context.Background()
	node := onlineNode(t, st, "box")
	router := newFakeRouter()
	router.listErr = errors.New("node offline")
	testCollector(st, router).runCycle(ctx)

	states, err := st.ListUsageSyncStates(ctx)
	if err != nil {
		t.Fatalf("list states: %v", err)
	}
	if len(states) != 1 || states[0].NodeID != node.ID || states[0].LastError == "" {
		t.Fatalf("states = %+v, want one failed node", states)
	}
}

func TestCollectorSyncsChildren(t *testing.T) {
	st := openUsageStore(t)
	ctx := context.Background()
	node := onlineNode(t, st, "box")
	router := newFakeRouter()
	router.listRaw = []byte(`{"sessions":[{"id":"s1","location":{"directory":"/w"},` +
		`"projectID":"p1","engine":"opencode","time":{"created":1000,"updated":2000}}]}`)
	router.childRaw = []byte(`[{"id":"s2","parentID":"s1","location":{"directory":"/w"},` +
		`"projectID":"p1","engine":"opencode","time":{"created":1500,"updated":2000}}]`)
	router.messageFn = func(sessionID, _ string) ([]byte, error) {
		return page(`{"id":"a_` + sessionID + `","type":"assistant","time":{"created":2000,"completed":3000}}`), nil
	}
	testCollector(st, router).runCycle(ctx)

	for _, id := range []string{"s1", "s2"} {
		_, ok, err := st.GetUsageSession(ctx, node.ID, id)
		if err != nil || !ok {
			t.Fatalf("session %s = %v, %v", id, ok, err)
		}
		if turns, _ := st.ListUsageTurns(ctx, node.ID, id); len(turns) != 1 {
			t.Fatalf("%s turns = %+v, want one", id, turns)
		}
	}
	child, _, _ := st.GetUsageSession(ctx, node.ID, "s2")
	if child.ParentID != "s1" {
		t.Fatalf("child ParentID = %q, want s1", child.ParentID)
	}
}

func TestCollectorStopsAtPageLimit(t *testing.T) {
	st := openUsageStore(t)
	ctx := context.Background()
	onlineNode(t, st, "box")
	router := newFakeRouter()
	router.listRaw = []byte(`{"sessions":[{"id":"s1","location":{"directory":"/w"},` +
		`"engine":"opencode","time":{"created":1000,"updated":2000}}]}`)
	router.messageFn = func(_, _ string) ([]byte, error) {
		return []byte(`{"messages":[{"id":"a1","type":"assistant","time":{"created":2000,"completed":3000}}],"next":"more"}`), nil
	}
	collector := testCollector(st, router)
	collector.cfg.SyncPages = 2
	collector.runCycle(ctx)
	if got := router.count("session.messages"); got != 2 {
		t.Fatalf("message calls = %d, want the configured page bound 2", got)
	}
}
