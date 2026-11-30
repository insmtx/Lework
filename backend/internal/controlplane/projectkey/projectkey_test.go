package projectkey

import "testing"

func TestKey(t *testing.T) {
	if got := Key("global", "/w/a"); got != "global:/w/a" {
		t.Fatalf("global = %q", got)
	}
	if got := Key("prj_1", "/w/a"); got != "prj_1" {
		t.Fatalf("repo = %q", got)
	}
}
