package projectindex

import (
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

func TestKeyPrefersProjectIDAndFallsBackToDirectory(t *testing.T) {
	resolver := New(Seed{}, []store.ProjectIndex{
		{ProjectKey: "p1", ProjectID: "prj_1", Canonical: "/w/one", CardKey: "card-1"},
		{ProjectKey: "global:/w/one", ProjectID: "global", Canonical: "/w/one", CardKey: "card-1"},
		{ProjectKey: "global:/w/two", ProjectID: "global", Canonical: "/w/two", CardKey: "card-2"},
	})

	if key, ok := resolver.Key("prj_1", ""); !ok || key != "card-1" {
		t.Fatalf("project id key = %q, %v; want card-1", key, ok)
	}
	// global 不能按 project id 命中，否则两个无提交仓库会被并成一张卡。
	if key, ok := resolver.Key("global", "/w/two/sub"); !ok || key != "card-2" {
		t.Fatalf("global by directory = %q, %v; want card-2", key, ok)
	}
	if key, ok := resolver.Key("", "/w/one/deep/path"); !ok || key != "card-1" {
		t.Fatalf("empty id by directory = %q, %v; want card-1", key, ok)
	}
	if _, ok := resolver.Key("global", "/w/unknown"); ok {
		t.Fatal("unknown directory resolved, want false")
	}
	if _, ok := resolver.Key("nope", ""); ok {
		t.Fatal("unknown project id resolved, want false")
	}
}

func TestCanonicalContainsHandlesWindowsAndPosixPaths(t *testing.T) {
	if !CanonicalContains(`C:\Work\Repo\`, `c:\work\repo\src`) {
		t.Fatal("windows path should match case-insensitively and ignore trailing separator")
	}
	if CanonicalContains(`C:\Work\Repo`, `C:\Work\Repository`) {
		t.Fatal("windows sibling prefix must not match")
	}
	if CanonicalContains(`C:\Work\Rep`, `C:\Work\Repo`) {
		t.Fatal("windows partial segment must not match")
	}
	if !CanonicalContains(`C:\`, `C:\repo`) {
		t.Fatal("windows drive root should match children")
	}
	if !CanonicalContains("/", "/repo") {
		t.Fatal("posix root should match children")
	}
	if CanonicalContains("/w/Repo", "/w/repo/src") {
		t.Fatal("posix path comparison must stay case-sensitive")
	}
	if !CanonicalContains(`C:\Work\My Repo #1 (copy)`, `c:\work\my repo #1 (copy)\src`) {
		t.Fatal("windows paths with spaces and symbols should match")
	}
	if !CanonicalContains("/w/My Repo 100%", "/w/My Repo 100%/sub dir") {
		t.Fatal("posix paths with spaces and symbols should match")
	}
}

func TestKeyMatchesWindowsGlobalProjectByDirectory(t *testing.T) {
	resolver := New(Seed{}, []store.ProjectIndex{
		{ProjectKey: `global:C:\Work\Repo`, ProjectID: "global", Canonical: `C:\Work\Repo`, CardKey: "card-win"},
	})
	if key, ok := resolver.Key("global", `C:\Work\Repo\src`); !ok || key != "card-win" {
		t.Fatalf("windows global key = %q, %v; want card-win", key, ok)
	}
}

func TestNewKeepsSeedOverIndex(t *testing.T) {
	resolver := New(Seed{
		ByProjectID:   map[string]string{"prj_1": "live-card"},
		CanonicalKeys: map[string]string{"/w/one": "live-card"},
	}, []store.ProjectIndex{
		{ProjectKey: "old", ProjectID: "prj_1", Canonical: "/w/one", CardKey: "stale-card"},
		{ProjectKey: "global:/w/one", ProjectID: "global", Canonical: "/w/one", CardKey: "stale-card"},
	})

	if key, _ := resolver.Key("prj_1", ""); key != "live-card" {
		t.Fatalf("project id = %q, want live-card", key)
	}
	if key, _ := resolver.Key("global", "/w/one"); key != "live-card" {
		t.Fatalf("directory = %q, want live-card", key)
	}
}

func TestPickIndexCardPrefersCardKeyThenNewest(t *testing.T) {
	older := time.Now().Add(-time.Hour)
	newer := time.Now()
	resolver := New(Seed{}, []store.ProjectIndex{
		{ProjectKey: "a", ProjectID: "global", Canonical: "/w/one", LastSeen: older},
		{ProjectKey: "b", ProjectID: "global", Canonical: "/w/one", LastSeen: newer},
	})
	if key, _ := resolver.Key("", "/w/one"); key != "b" {
		t.Fatalf("key = %q, want newest row b", key)
	}
}
