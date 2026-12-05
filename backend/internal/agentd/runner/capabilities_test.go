package runner

import "testing"

func TestCapabilitiesIncludeModelMethods(t *testing.T) {
	caps := make(map[string]bool, len(Capabilities()))
	for _, capability := range Capabilities() {
		caps[capability] = true
	}
	for _, want := range []string{"model.list", "session.model"} {
		if !caps[want] {
			t.Fatalf("Capabilities() missing %q", want)
		}
	}
}
