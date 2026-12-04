package handler

import (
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
