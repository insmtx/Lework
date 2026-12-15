package sessionqueue

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

type recordedCall struct {
	method string
	params map[string]any
}

type fakeRouter struct {
	mu              sync.Mutex
	calls           []recordedCall
	running         bool
	known           bool
	outcome         string
	missing         bool
	strictDirectory bool
	promptErr       error
}

func (f *fakeRouter) Request(_ context.Context, _ string, method string, params json.RawMessage) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var decoded map[string]any
	_ = json.Unmarshal(params, &decoded)
	f.calls = append(f.calls, recordedCall{method: method, params: decoded})
	switch method {
	case "session.list":
		if f.missing || (f.strictDirectory && decoded["directory"] != "") {
			return []byte(`[]`), nil
		}
		row := map[string]any{
			"id":         "s1",
			"running":    f.running,
			"stateKnown": f.known,
			"outcome":    f.outcome,
		}
		raw, _ := json.Marshal([]any{row})
		return raw, nil
	case "session.prompt":
		if f.promptErr != nil {
			return nil, f.promptErr
		}
		return []byte(`{}`), nil
	case "session.command":
		return []byte(`{}`), nil
	default:
		return nil, errors.New("unexpected method " + method)
	}
}

func (f *fakeRouter) setState(running, known bool, outcome string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running, f.known, f.outcome = running, known, outcome
}

func (f *fakeRouter) sentCalls() []recordedCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []recordedCall
	for _, call := range f.calls {
		if call.method == "session.prompt" || call.method == "session.command" {
			out = append(out, call)
		}
	}
	return out
}

func newTestDispatcher(t *testing.T, router *fakeRouter) (*Dispatcher, *store.Store) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	d := NewDispatcher(st, router, Config{Now: func() time.Time { return time.Now().UTC() }})
	return d, st
}

func TestSuccessDispatchesOnlyHeadThenNextAfterNextSuccess(t *testing.T) {
	ctx := context.Background()
	router := &fakeRouter{known: true, outcome: "succeeded"}
	d, _ := newTestDispatcher(t, router)

	first, err := d.Enqueue(ctx, store.SessionQueuedPrompt{NodeID: "n1", SessionID: "s1", Directory: "/w", Text: "first"})
	if err != nil {
		t.Fatalf("enqueue first: %v", err)
	}
	second, err := d.Enqueue(ctx, store.SessionQueuedPrompt{NodeID: "n1", SessionID: "s1", Directory: "/w", Text: "second"})
	if err != nil {
		t.Fatalf("enqueue second: %v", err)
	}
	if first.ID == second.ID || first.IdempotencyKey == second.IdempotencyKey {
		t.Fatalf("queued ids/keys must be unique: %+v %+v", first, second)
	}

	d.armAndDispatch(ctx, "n1", "s1")
	sent := router.sentCalls()
	if len(sent) != 1 || sent[0].params["text"] != "first" {
		t.Fatalf("first send calls = %+v, want only first", sent)
	}

	head, ok, err := d.st.HeadSessionPrompt(ctx, "n1", "s1")
	if err != nil || !ok {
		t.Fatalf("head after first send: ok=%v err=%v", ok, err)
	}
	if head.ID != second.ID || head.Status != store.QueuedPromptPending || head.Armed {
		t.Fatalf("second must wait unarmed: %+v", head)
	}

	// 新的一轮仍在执行时，对账不能越过。
	router.setState(true, true, "succeeded")
	d.reconcileSession(ctx, "n1", "s1")
	if got := router.sentCalls(); len(got) != 1 {
		t.Fatalf("sent while running = %+v", got)
	}

	// 新的一轮成功后才发送第二条。
	router.setState(false, true, "succeeded")
	d.armAndDispatch(ctx, "n1", "s1")
	sent = router.sentCalls()
	if len(sent) != 2 || sent[1].params["text"] != "second" {
		t.Fatalf("after second success calls = %+v", sent)
	}
	if sent[0].params["idempotency_key"] == sent[1].params["idempotency_key"] {
		t.Fatalf("queued prompts reused idempotency key")
	}
}

func TestFailurePausesAndManualSendResumesQueue(t *testing.T) {
	ctx := context.Background()
	router := &fakeRouter{known: true, outcome: "failed"}
	d, _ := newTestDispatcher(t, router)

	first, err := d.Enqueue(ctx, store.SessionQueuedPrompt{
		NodeID: "n1", SessionID: "s1", Directory: "/w", Text: "HEAD~1", CommandName: "review",
	})
	if err != nil {
		t.Fatalf("enqueue command: %v", err)
	}
	second, err := d.Enqueue(ctx, store.SessionQueuedPrompt{
		NodeID: "n1", SessionID: "s1", Directory: "/w", Text: "use @go", Skills: []store.QueuedPromptSkill{{ID: "go"}},
	})
	if err != nil {
		t.Fatalf("enqueue prompt: %v", err)
	}

	d.pause(ctx, "n1", "s1", "previous turn failed")
	items, err := d.List(ctx, "n1", "s1")
	if err != nil || len(items) != 2 {
		t.Fatalf("list paused: items=%+v err=%v", items, err)
	}
	for _, item := range items {
		if item.Status != store.QueuedPromptPaused || item.Armed {
			t.Fatalf("item not paused: %+v", item)
		}
	}
	d.armAndDispatch(ctx, "n1", "s1")
	if got := router.sentCalls(); len(got) != 0 {
		t.Fatalf("paused queue auto-sent: %+v", got)
	}

	router.setState(false, true, "interrupted")
	sent, err := d.SendNow(ctx, "n1", "s1", first.ID)
	if err != nil {
		t.Fatalf("send now first: %v", err)
	}
	if sent.Status != store.QueuedPromptSent {
		t.Fatalf("send now status = %q", sent.Status)
	}
	calls := router.sentCalls()
	if len(calls) != 1 || calls[0].method != "session.command" || calls[0].params["name"] != "review" || calls[0].params["text"] != "HEAD~1" {
		t.Fatalf("command call = %+v", calls)
	}

	head, ok, err := d.st.HeadSessionPrompt(ctx, "n1", "s1")
	if err != nil || !ok || head.ID != second.ID || head.Status != store.QueuedPromptPending || head.Armed {
		t.Fatalf("second after manual send = %+v ok=%v err=%v", head, ok, err)
	}

	router.setState(false, true, "succeeded")
	d.armAndDispatch(ctx, "n1", "s1")
	calls = router.sentCalls()
	if len(calls) != 2 || calls[1].method != "session.prompt" || calls[1].params["text"] != "use @go" {
		t.Fatalf("second call = %+v", calls)
	}
	rawSkills, _ := json.Marshal(calls[1].params["skills"])
	if string(rawSkills) != `[{"id":"go"}]` {
		t.Fatalf("skills = %s", rawSkills)
	}
}

func TestSessionLookupIgnoresMismatchedStoredDirectory(t *testing.T) {
	ctx := context.Background()
	// 会话实际位于 worktree 时，本地记录的目录可能仍是主仓库路径；
	// 按目录过滤会查不到会话，不能因此把排队消息判成失败。
	router := &fakeRouter{known: true, outcome: "succeeded", strictDirectory: true}
	d, _ := newTestDispatcher(t, router)
	item, err := d.Enqueue(ctx, store.SessionQueuedPrompt{
		NodeID: "n1", SessionID: "s1", Directory: "/root/go/src/repo", Text: "queued",
	})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if _, err := d.SendNow(ctx, "n1", "s1", item.ID); err != nil {
		t.Fatalf("send now: %v", err)
	}
	if got := router.sentCalls(); len(got) != 1 || got[0].params["text"] != "queued" {
		t.Fatalf("sent calls = %+v", got)
	}
}

func TestReconcileNeverTreatsFailedOrUnknownAsSuccess(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name    string
		running bool
		known   bool
		outcome string
		want    string
		sent    int
	}{
		{name: "succeeded", known: true, outcome: "succeeded", want: store.QueuedPromptSent, sent: 1},
		{name: "failed", known: true, outcome: "failed", want: store.QueuedPromptPaused},
		{name: "interrupted", known: true, outcome: "interrupted", want: store.QueuedPromptPaused},
		{name: "empty outcome", known: true, outcome: "", want: store.QueuedPromptPaused},
		{name: "running", running: true, known: true, outcome: "succeeded", want: store.QueuedPromptPending},
		{name: "unknown engine state", known: false, outcome: "", want: store.QueuedPromptPending},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			router := &fakeRouter{running: tc.running, known: tc.known, outcome: tc.outcome}
			d, _ := newTestDispatcher(t, router)
			item, err := d.Enqueue(ctx, store.SessionQueuedPrompt{NodeID: "n1", SessionID: "s1", Directory: "/w", Text: "queued"})
			if err != nil {
				t.Fatalf("enqueue: %v", err)
			}
			d.reconcileSession(ctx, "n1", "s1")
			got, ok, err := d.st.GetSessionPrompt(ctx, "n1", "s1", item.ID)
			if err != nil || !ok {
				t.Fatalf("get: ok=%v err=%v", ok, err)
			}
			if got.Status != tc.want {
				t.Fatalf("status = %q, want %q", got.Status, tc.want)
			}
			if len(router.sentCalls()) != tc.sent {
				t.Fatalf("sent calls = %d, want %d", len(router.sentCalls()), tc.sent)
			}
		})
	}
}

func TestStaleSendingFailsAndPausesFollowers(t *testing.T) {
	ctx := context.Background()
	router := &fakeRouter{known: true, outcome: "succeeded"}
	d, _ := newTestDispatcher(t, router)
	first, _ := d.Enqueue(ctx, store.SessionQueuedPrompt{NodeID: "n1", SessionID: "s1", Directory: "/w", Text: "first"})
	second, _ := d.Enqueue(ctx, store.SessionQueuedPrompt{NodeID: "n1", SessionID: "s1", Directory: "/w", Text: "second"})
	if ok, err := d.st.MarkSessionPromptSending(ctx, first.ID, store.QueuedPromptPending, time.Now().Add(-time.Hour)); err != nil || !ok {
		t.Fatalf("claim stale: ok=%v err=%v", ok, err)
	}
	d.cfg.Now = func() time.Time { return time.Now().UTC() }
	d.reconcile(ctx)

	got, _, _ := d.st.GetSessionPrompt(ctx, "n1", "s1", first.ID)
	if got.Status != store.QueuedPromptFailed || got.Error == "" {
		t.Fatalf("stale first = %+v", got)
	}
	got2, _, _ := d.st.GetSessionPrompt(ctx, "n1", "s1", second.ID)
	if got2.Status != store.QueuedPromptPaused {
		t.Fatalf("follower = %+v, want paused", got2)
	}
	if len(router.sentCalls()) != 0 {
		t.Fatalf("sent calls = %+v", router.sentCalls())
	}
}

func TestDispatchFailureKeepsFailedAndBlocksQueue(t *testing.T) {
	ctx := context.Background()
	router := &fakeRouter{known: true, outcome: "succeeded", promptErr: errors.New("boom")}
	d, _ := newTestDispatcher(t, router)
	first, _ := d.Enqueue(ctx, store.SessionQueuedPrompt{NodeID: "n1", SessionID: "s1", Directory: "/w", Text: "first"})
	second, _ := d.Enqueue(ctx, store.SessionQueuedPrompt{NodeID: "n1", SessionID: "s1", Directory: "/w", Text: "second"})
	_, err := d.SendNow(ctx, "n1", "s1", first.ID)
	if err == nil {
		t.Fatal("expected send failure")
	}
	got, _, _ := d.st.GetSessionPrompt(ctx, "n1", "s1", first.ID)
	if got.Status != store.QueuedPromptFailed || got.Error == "" {
		t.Fatalf("first = %+v", got)
	}
	got2, _, _ := d.st.GetSessionPrompt(ctx, "n1", "s1", second.ID)
	if got2.Status != store.QueuedPromptPaused {
		t.Fatalf("second = %+v", got2)
	}
}

func TestCancelAndSendNowRejections(t *testing.T) {
	ctx := context.Background()
	router := &fakeRouter{known: true, outcome: "succeeded"}
	d, _ := newTestDispatcher(t, router)
	first, _ := d.Enqueue(ctx, store.SessionQueuedPrompt{NodeID: "n1", SessionID: "s1", Directory: "/w", Text: "first"})
	second, _ := d.Enqueue(ctx, store.SessionQueuedPrompt{NodeID: "n1", SessionID: "s1", Directory: "/w", Text: "second"})
	if _, err := d.SendNow(ctx, "n1", "s1", second.ID); !errors.Is(err, ErrNotHead) {
		t.Fatalf("send non-head err = %v, want ErrNotHead", err)
	}
	router.setState(true, true, "succeeded")
	if _, err := d.SendNow(ctx, "n1", "s1", first.ID); !errors.Is(err, ErrBusy) {
		t.Fatalf("send busy err = %v, want ErrBusy", err)
	}
	if err := d.Cancel(ctx, "n1", "s1", first.ID); err != nil {
		t.Fatalf("cancel first: %v", err)
	}
	if err := d.Cancel(ctx, "n1", "s1", first.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("cancel again err = %v, want ErrConflict", err)
	}
	items, _ := d.List(ctx, "n1", "s1")
	if len(items) != 1 || items[0].ID != second.ID {
		t.Fatalf("remaining = %+v", items)
	}
}
