package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

func TestListSessionsAnnotatesProjectKey(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	rec, agent, conn := env.addNode("node-a")

	if err := env.store.UpsertProjectIndex(context.Background(), []store.ProjectIndex{
		{ProjectKey: "new", NodeID: rec.ID, ProjectID: "new", Canonical: "/w/repo", CardKey: "new", LastSeen: time.Now()},
		{ProjectKey: "old", NodeID: rec.ID, ProjectID: "old", Canonical: "/w/repo", CardKey: "new", LastSeen: time.Now()},
	}); err != nil {
		t.Fatal(err)
	}

	reply := replyOK(t, agent, conn,
		`[{"id":"s1","projectID":"old","directory":"/w/repo","title":"t"},{"id":"s2","projectID":"unknown","directory":"/nope"}]`)

	httpRec := env.do(http.MethodGet, "/api/sessions?node="+rec.ID, "")
	requireStatus(t, httpRec, http.StatusOK)
	waitFrame(t, reply)

	sessions := decodeBody[[]sessionView](t, httpRec)
	if len(sessions) != 2 {
		t.Fatalf("sessions = %#v, want two", sessions)
	}
	if sessions[0].ID != "s1" || sessions[0].ProjectKey != "new" {
		t.Fatalf("first = %#v, want s1 annotated with new", sessions[0])
	}
	if sessions[1].ProjectKey != "" {
		t.Fatalf("second = %#v, want no project_key for unknown id", sessions[1])
	}
}

func TestListSessionsWithoutIndexStillReturnsSessions(t *testing.T) {
	env := newTestEnv(t, 2*time.Second)
	rec, agent, conn := env.addNode("node-a")

	reply := replyOK(t, agent, conn, `[{"id":"s1","projectID":"old","directory":"/w/repo"}]`)

	httpRec := env.do(http.MethodGet, "/api/sessions?node="+rec.ID, "")
	requireStatus(t, httpRec, http.StatusOK)
	waitFrame(t, reply)

	sessions := decodeBody[[]sessionView](t, httpRec)
	if len(sessions) != 1 || sessions[0].ID != "s1" || sessions[0].ProjectKey != "" {
		t.Fatalf("sessions = %#v, want passthrough without project_key", sessions)
	}
}
