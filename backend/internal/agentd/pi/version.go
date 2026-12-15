// Package pi adapts the PI coding agent (`pi --mode rpc`) to the agentd engine
// contract. Each active session owns one RPC child process; session metadata
// is read from PI's JSONL session files under the configured session directory.
package pi

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"time"
)

// probeTimeout bounds `pi --version`; a hung binary must not stall startup.
const probeTimeout = 10 * time.Second

var versionPattern = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

// ParseVersion extracts the semantic version from `pi --version` output.
func ParseVersion(output string) (major, minor, patch int, ok bool) {
	m := versionPattern.FindStringSubmatch(output)
	if m == nil {
		return 0, 0, 0, false
	}
	major, errMajor := strconv.Atoi(m[1])
	minor, errMinor := strconv.Atoi(m[2])
	patch, errPatch := strconv.Atoi(m[3])
	if errMajor != nil || errMinor != nil || errPatch != nil {
		return 0, 0, 0, false
	}
	return major, minor, patch, true
}

// Compatible accepts PI 1.x and newer: RPC mode and session format v3 are
// stable across that range.
func Compatible(output string) (bool, string) {
	major, minor, _, ok := ParseVersion(output)
	if !ok {
		return false, "cannot find pi version"
	}
	if major >= 1 {
		return true, ""
	}
	return false, fmt.Sprintf("unsupported pi version %d.%d.x, require >= 1.0.0", major, minor)
}

// ProbeVersion runs `pi --version` and reports compatibility.
func ProbeVersion(ctx context.Context, binary string) (bool, string, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, binary, "--version").CombinedOutput()
	if err != nil {
		return false, "", fmt.Errorf("probe pi version: %w", err)
	}
	ok, reason := Compatible(string(out))
	return ok, reason, nil
}
