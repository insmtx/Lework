package projectpref

import (
	"testing"

	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

func TestArchivedFollowsProjectMerge(t *testing.T) {
	merges := map[string]string{"src": "mid", "mid": "dst"}
	archived := ArchivedSet([]store.ProjectPreference{
		{ProjectKey: "src", Archived: true},
		{ProjectKey: "other", Archived: false},
	}, merges)

	if !IsArchived(archived, merges, "src") || !IsArchived(archived, merges, "dst") {
		t.Fatalf("archived = %#v, want src and dst archived", archived)
	}
	if IsArchived(archived, merges, "other") {
		t.Fatalf("archived = %#v, want other unarchived", archived)
	}
}

func TestResolveMergeCycleReturnsStart(t *testing.T) {
	merges := map[string]string{"a": "b", "b": "a"}

	if got := ResolveMerge(merges, "a"); got != "a" {
		t.Fatalf("ResolveMerge(a) = %q, want a", got)
	}
	if got := ResolveMerge(merges, "b"); got != "b" {
		t.Fatalf("ResolveMerge(b) = %q, want b", got)
	}
}
