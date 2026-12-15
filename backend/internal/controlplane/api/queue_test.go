package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/sessionqueue"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

type fakeQueue struct {
	items       []store.SessionQueuedPrompt
	enqueued    store.SessionQueuedPrompt
	canceledID  string
	cancelErr   error
	sendItem    store.SessionQueuedPrompt
	sendErr     error
	cancelCalls int
}

func (f *fakeQueue) Enqueue(_ context.Context, item store.SessionQueuedPrompt) (store.SessionQueuedPrompt, error) {
	f.enqueued = item
	item.ID = "sq_1"
	item.Status = store.QueuedPromptPending
	item.CreatedAt = time.Unix(1700000000, 0).UTC()
	return item, nil
}

func (f *fakeQueue) List(context.Context, string, string) ([]store.SessionQueuedPrompt, error) {
	return f.items, nil
}

func (f *fakeQueue) Cancel(_ context.Context, _, _, id string) error {
	f.cancelCalls++
	f.canceledID = id
	return f.cancelErr
}

func (f *fakeQueue) SendNow(context.Context, string, string, string) (store.SessionQueuedPrompt, error) {
	return f.sendItem, f.sendErr
}

func TestSessionQueueEnqueueListCancelSend(t *testing.T) {
	env := newTestEnv(t, time.Second)
	n, _, _ := env.addNodeWithCapabilities("n1", []string{"session.list", "session.command"})
	q := &fakeQueue{items: []store.SessionQueuedPrompt{{
		ID: "sq_1", Text: "queued", Status: store.QueuedPromptPending,
		Skills: []store.QueuedPromptSkill{{ID: "go"}}, CreatedAt: time.Unix(1700000000, 0).UTC(),
	}}}
	env.api.queue = q

	resp := env.do("POST", "/api/sessions/"+n.ID+"/s1/queue",
		`{"text":"please review","command_name":"review","directory":"/w","skills":[{"id":"go"}]}`)
	if resp.Code != http.StatusCreated {
		t.Fatalf("enqueue = %d: %s", resp.Code, resp.Body.String())
	}
	if q.enqueued.NodeID != n.ID || q.enqueued.SessionID != "s1" || q.enqueued.Directory != "/w" ||
		q.enqueued.CommandName != "review" || q.enqueued.Text != "please review" ||
		len(q.enqueued.Skills) != 1 || q.enqueued.Skills[0].ID != "go" {
		t.Fatalf("enqueued = %+v", q.enqueued)
	}
	var created queuedPromptView
	_ = json.Unmarshal(resp.Body.Bytes(), &created)
	if created.ID != "sq_1" || created.Status != store.QueuedPromptPending {
		t.Fatalf("created = %+v", created)
	}

	list := env.do("GET", "/api/sessions/"+n.ID+"/s1/queue", "")
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"id":"sq_1"`) ||
		!strings.Contains(list.Body.String(), `"skills":[{"id":"go"}]`) {
		t.Fatalf("list = %d: %s", list.Code, list.Body.String())
	}

	del := env.do("DELETE", "/api/sessions/"+n.ID+"/s1/queue/sq_1", "")
	if del.Code != http.StatusNoContent || q.canceledID != "sq_1" {
		t.Fatalf("cancel = %d id=%q", del.Code, q.canceledID)
	}

	q.sendItem = store.SessionQueuedPrompt{
		ID: "sq_2", Text: "sent", Status: store.QueuedPromptSent,
		CreatedAt: time.Unix(1700000000, 0).UTC(), SentAt: func() *time.Time { ts := time.Unix(1700000010, 0).UTC(); return &ts }(),
	}
	send := env.do("POST", "/api/sessions/"+n.ID+"/s1/queue/sq_2/send", "")
	if send.Code != http.StatusOK || !strings.Contains(send.Body.String(), `"status":"sent"`) {
		t.Fatalf("send = %d: %s", send.Code, send.Body.String())
	}
}

func TestSessionQueueValidationAndErrorMapping(t *testing.T) {
	env := newTestEnv(t, time.Second)
	n, _, _ := env.addNodeWithCapabilities("n1", []string{"session.list"})
	q := &fakeQueue{}
	env.api.queue = q

	req := func(method, path, body string) int {
		t.Helper()
		return env.do(method, path, body).Code
	}
	if code := req("POST", "/api/sessions/"+n.ID+"/s1/queue", `{"text":"   "}`); code != http.StatusBadRequest {
		t.Fatalf("blank text status = %d", code)
	}
	if code := req("POST", "/api/sessions/"+n.ID+"/s1/queue", `{"text":"x","command_name":"review"}`); code != http.StatusConflict {
		t.Fatalf("command without capability status = %d", code)
	}
	if code := req("POST", "/api/sessions/"+n.ID+"/s1/queue", `{"text":"x","skills":[{"id":" "}]}`); code != http.StatusBadRequest {
		t.Fatalf("blank skill status = %d", code)
	}

	q.cancelErr = sessionqueue.ErrNotFound
	if code := req("DELETE", "/api/sessions/"+n.ID+"/s1/queue/missing", ""); code != http.StatusNotFound {
		t.Fatalf("cancel not found status = %d", code)
	}
	q.cancelErr = sessionqueue.ErrConflict
	conflict := env.do("DELETE", "/api/sessions/"+n.ID+"/s1/queue/sq_1", "")
	requireErrorCode(t, conflict, http.StatusConflict, "queue_conflict")

	q.sendErr = sessionqueue.ErrBusy
	busy := env.do("POST", "/api/sessions/"+n.ID+"/s1/queue/sq_1/send", "")
	requireErrorCode(t, busy, http.StatusConflict, "session_running")
	q.sendErr = sessionqueue.ErrNotHead
	notHead := env.do("POST", "/api/sessions/"+n.ID+"/s1/queue/sq_1/send", "")
	requireErrorCode(t, notHead, http.StatusConflict, "queue_not_head")

	env.api.queue = nil
	if code := req("GET", "/api/sessions/"+n.ID+"/s1/queue", ""); code != http.StatusServiceUnavailable {
		t.Fatalf("nil queue status = %d", code)
	}
}
