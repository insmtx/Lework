package usage

import (
	"testing"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

func runtimeTurn(node, session, parent, id string, started time.Time, duration time.Duration) store.UsageTurn {
	return store.UsageTurn{
		NodeID: node, SessionID: session, ParentID: parent, TurnID: id,
		StartedAt: started, CompletedAt: started.Add(duration), DurationMS: duration.Milliseconds(),
	}
}

func sumSegments(segments []runtimeSegment, session string) time.Duration {
	var total time.Duration
	for _, seg := range segments {
		if session == "" || seg.Row.SessionID == session {
			total += seg.End.Sub(seg.Start)
		}
	}
	return total
}

func TestRuntimeSegmentsSuppressAncestorsButKeepParallelSiblings(t *testing.T) {
	base := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	rows := []store.UsageTurn{
		runtimeTurn("n1", "parent", "", "p1", base, 20*time.Minute),
		runtimeTurn("n1", "a", "parent", "a1", base.Add(5*time.Minute), 10*time.Minute),
		runtimeTurn("n1", "b", "parent", "b1", base.Add(5*time.Minute), 10*time.Minute),
	}
	segments := runtimeSegments(rows, Window{})
	if got := sumSegments(segments, "parent"); got != 10*time.Minute {
		t.Fatalf("parent = %v, want 10m", got)
	}
	if got := sumSegments(segments, "a"); got != 10*time.Minute {
		t.Fatalf("a = %v, want 10m", got)
	}
	if got := sumSegments(segments, "b"); got != 10*time.Minute {
		t.Fatalf("b = %v, want 10m", got)
	}
	if got := sumSegments(segments, ""); got != 30*time.Minute {
		t.Fatalf("total = %v, want 30m", got)
	}

	rows = append(rows, runtimeTurn("n1", "c", "a", "c1", base.Add(6*time.Minute), 8*time.Minute))
	segments = runtimeSegments(rows, Window{})
	if got := sumSegments(segments, "parent"); got != 10*time.Minute {
		t.Fatalf("parent with grandchild = %v, want 10m", got)
	}
	if got := sumSegments(segments, "a"); got != 2*time.Minute {
		t.Fatalf("a with grandchild = %v, want 2m", got)
	}
	if got := sumSegments(segments, "c"); got != 8*time.Minute {
		t.Fatalf("c = %v, want 8m", got)
	}
	if got := sumSegments(segments, ""); got != 30*time.Minute {
		t.Fatalf("total with grandchild = %v, want 30m", got)
	}
}

func TestRuntimeSegmentsClipsToWindowAndRejectsNegative(t *testing.T) {
	base := time.Date(2026, 12, 15, 23, 50, 0, 0, time.UTC)
	rows := []store.UsageTurn{
		runtimeTurn("n1", "s1", "", "p1", base, 20*time.Minute),
		{
			NodeID: "n1", SessionID: "s1", TurnID: "zero",
			StartedAt: base.Add(30 * time.Minute), CompletedAt: base.Add(30 * time.Minute),
		},
	}
	window := Window{From: time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC), To: base.Add(2 * time.Hour)}
	segments := runtimeSegments(rows, window)
	if got := sumSegments(segments, "s1"); got != 10*time.Minute {
		t.Fatalf("clipped = %v, want 10m", got)
	}
	for _, seg := range segments {
		if seg.End.Before(seg.Start) || seg.Start.Before(window.From) || seg.End.After(window.To) {
			t.Fatalf("segment out of bounds: %+v", seg)
		}
	}
}
