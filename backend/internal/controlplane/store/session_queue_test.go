package store

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestQueuedPromptOrderFieldsAndConditionalClaim(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	first, err := st.EnqueueSessionPrompt(ctx, SessionQueuedPrompt{
		NodeID: "n1", SessionID: "s1", Directory: "/w", Text: "first",
		CommandName: "review", Skills: []QueuedPromptSkill{{ID: "go"}},
	})
	if err != nil {
		t.Fatalf("enqueue first: %v", err)
	}
	second, err := st.EnqueueSessionPrompt(ctx, SessionQueuedPrompt{
		NodeID: "n1", SessionID: "s1", Directory: "/w", Text: "second",
	})
	if err != nil {
		t.Fatalf("enqueue second: %v", err)
	}
	if first.Status != QueuedPromptPending || first.Armed || first.IdempotencyKey == "" || second.IdempotencyKey == first.IdempotencyKey {
		t.Fatalf("created = %+v / %+v", first, second)
	}
	if first.CommandName != "review" || len(first.Skills) != 1 || first.Skills[0].ID != "go" {
		t.Fatalf("fields lost: %+v", first)
	}

	list, err := st.ListActiveSessionPrompts(ctx, "n1", "s1")
	if err != nil || len(list) != 2 || list[0].ID != first.ID || list[1].ID != second.ID {
		t.Fatalf("list = %+v err=%v", list, err)
	}

	now := time.Now().UTC()
	var wg sync.WaitGroup
	var claims int
	var mu sync.Mutex
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := st.MarkSessionPromptSending(ctx, first.ID, QueuedPromptPending, now)
			if err != nil {
				t.Errorf("claim: %v", err)
			}
			if ok {
				mu.Lock()
				claims++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if claims != 1 {
		t.Fatalf("claims = %d, want 1", claims)
	}

	if ok, err := st.ArmSessionPrompt(ctx, first.ID); err != nil || ok {
		t.Fatalf("arm sending row: ok=%v err=%v", ok, err)
	}
	if ok, err := st.ArmSessionPrompt(ctx, second.ID); err != nil || !ok {
		t.Fatalf("arm pending row: ok=%v err=%v", ok, err)
	}
	armed, _, _ := st.GetSessionPrompt(ctx, "n1", "s1", second.ID)
	if !armed.Armed {
		t.Fatal("second not armed")
	}
	if n, err := st.PauseSessionPrompts(ctx, "n1", "s1", "turn failed"); err != nil || n != 1 {
		t.Fatalf("pause pending: n=%d err=%v", n, err)
	}
	paused, _, _ := st.GetSessionPrompt(ctx, "n1", "s1", second.ID)
	if paused.Status != QueuedPromptPaused || paused.Armed || paused.Error != "turn failed" {
		t.Fatalf("paused = %+v", paused)
	}
	if n, err := st.ResumePausedSessionPrompts(ctx, "n1", "s1"); err != nil || n != 1 {
		t.Fatalf("resume paused: n=%d err=%v", n, err)
	}
	got, _, _ := st.GetSessionPrompt(ctx, "n1", "s1", second.ID)
	if got.Status != QueuedPromptPending || got.Armed || got.Error != "" {
		t.Fatalf("resumed = %+v", got)
	}
	if ok, err := st.MarkSessionPromptFailed(ctx, first.ID, QueuedPromptSending, "boom"); err != nil || !ok {
		t.Fatalf("fail first: ok=%v err=%v", ok, err)
	}

	if ok, err := st.CancelSessionPrompt(ctx, "n1", "s1", second.ID); err != nil || !ok {
		t.Fatalf("cancel: ok=%v err=%v", ok, err)
	}
	active, _ := st.ListActiveSessionPrompts(ctx, "n1", "s1")
	if len(active) != 1 || active[0].ID != first.ID {
		t.Fatalf("active after cancel = %+v", active)
	}
}
