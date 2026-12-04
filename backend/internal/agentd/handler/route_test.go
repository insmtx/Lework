package handler

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/insmtx/lework/backend/internal/agentd/opencode"
)

func TestParseRouteDecision(t *testing.T) {
	candidates := []opencode.Project{
		{ID: "p1", Canonical: "/w/billing"},
		{ID: "p2", Canonical: "/w/blog"},
	}
	cases := []struct {
		name  string
		reply string
		want  TaskRouteResult
	}{
		{"inbox", `{"target":"inbox"}`, TaskRouteResult{Target: "inbox"}},
		{
			"project",
			`{"target":"project","directory":"/w/billing"}`,
			TaskRouteResult{Target: "project", Directory: "/w/billing", Name: "billing"},
		},
		{
			"markdown 包裹",
			"```json\n{\"target\":\"new\",\"name\":\"payments\"}\n```",
			TaskRouteResult{Target: "new", Name: "payments"},
		},
		{"目录不在候选", `{"target":"project","directory":"/etc"}`, TaskRouteResult{Target: "inbox"}},
		{"非法名字", `{"target":"new","name":"../x"}`, TaskRouteResult{Target: "inbox"}},
		{"坏 JSON", `not json`, TaskRouteResult{Target: "inbox"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseRouteDecision(tc.reply, candidates); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestLastAssistantText(t *testing.T) {
	ok := []opencode.Message{
		{Role: "user", Text: "q"},
		{Role: "assistant", Text: `{"target":"inbox"}`},
		{Role: "idle", Outcome: "succeeded"},
	}
	if got, found := lastAssistantText(ok); !found || got != `{"target":"inbox"}` {
		t.Fatalf("got %q %v", got, found)
	}

	failed := []opencode.Message{
		{Role: "user", Text: "q"},
		{Role: "assistant", Text: "partial"},
		{Role: "idle", Outcome: "failed"},
	}
	if _, found := lastAssistantText(failed); found {
		t.Fatal("failed turn must not produce a decision")
	}
}

func TestFilterRouteCandidatesExcludesInboxAndRouter(t *testing.T) {
	projects := []opencode.Project{
		{Canonical: "/w"},
		{Canonical: "/w/a"},
		{Canonical: "/w/.lework/route"},
	}
	got := filterRouteCandidates(projects, "/w", "/w/.lework/route")
	if len(got) != 1 || got[0].Canonical != "/w/a" {
		t.Fatalf("got %+v", got)
	}
}

func TestRoutePromptCarriesCandidatesAndDefaultsToInbox(t *testing.T) {
	prompt := routePrompt("补退款接口", "/w", []opencode.Project{
		{ID: "p1", Canonical: "/w/billing"},
	})
	for _, want := range []string{"补退款接口", "/w/billing", "billing", "inbox", "JSON"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q: %s", want, prompt)
		}
	}
}

func TestRouteTaskRunsInRouterDirectoryAndDeletesSession(t *testing.T) {
	oc := &fakeOpenCode{
		projects:      []opencode.Project{{ID: "p1", Canonical: "/w/billing"}},
		createSession: opencode.Session{ID: "tmp"},
		messages: []opencode.Message{
			{Role: "assistant", Text: `{"target":"project","directory":"/w/billing"}`},
			{Role: "idle", Outcome: "succeeded"},
		},
	}
	h := New(oc, fakeSupervisor{}, WithWorkspaceRoots(t.TempDir()))
	got := h.routeTask(context.Background(), TaskRouteParams{Directory: "/w", Text: "补退款接口"})
	if got.Target != "project" || got.Directory != "/w/billing" {
		t.Fatalf("got %+v", got)
	}
	if oc.createdDirectory != h.routerDirectory() {
		t.Fatalf("created in %q, want router dir %q", oc.createdDirectory, h.routerDirectory())
	}
	if oc.promptSessionID != "tmp" || oc.messagesLimit != 20 {
		t.Fatalf("prompt=%q limit=%d", oc.promptSessionID, oc.messagesLimit)
	}
	if oc.deleteSessionID != "tmp" {
		t.Fatalf("temp session not deleted: %q", oc.deleteSessionID)
	}
}

func TestRouteTaskFallsBackWhenNoProjects(t *testing.T) {
	oc := &fakeOpenCode{}
	h := New(oc, fakeSupervisor{}, WithWorkspaceRoots(t.TempDir()))
	got := h.routeTask(context.Background(), TaskRouteParams{Directory: "/w", Text: "随便问问"})
	if got.Target != "inbox" {
		t.Fatalf("got %+v", got)
	}
	if oc.createCalls != 0 {
		t.Fatalf("created %d sessions without candidates", oc.createCalls)
	}
}

func TestRouteTaskFallsBackOnFailedIdle(t *testing.T) {
	oc := &fakeOpenCode{
		projects:      []opencode.Project{{ID: "p1", Canonical: "/w/billing"}},
		createSession: opencode.Session{ID: "tmp"},
		messages: []opencode.Message{
			{Role: "assistant", Text: "partial"},
			{Role: "idle", Outcome: "failed"},
		},
	}
	h := New(oc, fakeSupervisor{}, WithWorkspaceRoots(t.TempDir()))
	got := h.routeTask(context.Background(), TaskRouteParams{Directory: "/w", Text: "补退款接口"})
	if got.Target != "inbox" {
		t.Fatalf("got %+v", got)
	}
	if oc.deleteSessionID != "tmp" {
		t.Fatalf("temp session not deleted: %q", oc.deleteSessionID)
	}
}

func TestRouteTaskDeletesSessionOnPromptError(t *testing.T) {
	oc := &fakeOpenCode{
		projects:      []opencode.Project{{ID: "p1", Canonical: "/w/billing"}},
		createSession: opencode.Session{ID: "tmp"},
		promptErr:     context.DeadlineExceeded,
	}
	h := New(oc, fakeSupervisor{}, WithWorkspaceRoots(t.TempDir()))
	got := h.routeTask(context.Background(), TaskRouteParams{Directory: "/w", Text: "补退款接口"})
	if got.Target != "inbox" {
		t.Fatalf("got %+v", got)
	}
	if oc.deleteSessionID != "tmp" {
		t.Fatalf("temp session not deleted: %q", oc.deleteSessionID)
	}
}

func TestHandleDispatchesTaskRoute(t *testing.T) {
	oc := &fakeOpenCode{
		projects:      []opencode.Project{{ID: "p1", Canonical: "/w/billing"}},
		createSession: opencode.Session{ID: "tmp"},
		messages: []opencode.Message{
			{Role: "assistant", Text: `{"target":"inbox"}`},
			{Role: "idle", Outcome: "succeeded"},
		},
	}
	h := New(oc, fakeSupervisor{}, WithWorkspaceRoots(t.TempDir()))
	params, err := json.Marshal(TaskRouteParams{Directory: "/w", Text: "今天天气"})
	if err != nil {
		t.Fatal(err)
	}
	result, err := h.Handle(context.Background(), "task.route", params)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := result.(TaskRouteResult); !ok || got.Target != "inbox" {
		t.Fatalf("got %#v", result)
	}
}

func TestIsRouterSession(t *testing.T) {
	h := New(&fakeOpenCode{}, fakeSupervisor{})
	h.trackRouterSession("tmp")
	if !h.IsRouterSession("tmp") {
		t.Fatal("tracked session not reported")
	}
	h.untrackRouterSession("tmp")
	if h.IsRouterSession("tmp") {
		t.Fatal("untracked session still reported")
	}
}
