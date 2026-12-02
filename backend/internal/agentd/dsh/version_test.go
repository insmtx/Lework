package dsh

import (
	"context"
	"path/filepath"
	"testing"
)

func TestCompatible(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"0.2.0-rc.2", true},
		{"dsh 0.2.7\n", true},
		{"0.3.0", false},
		{"1.2.0", false},
		{"", false},
		{"garbage", false},
	}
	for _, c := range cases {
		if got, _ := Compatible(c.in); got != c.want {
			t.Errorf("Compatible(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestProbeVersionMissingBinary(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-dsh")
	if _, _, err := ProbeVersion(context.Background(), missing); err == nil {
		t.Fatalf("ProbeVersion(%q) = nil error, want error", missing)
	}
}
