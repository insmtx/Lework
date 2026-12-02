// Package dsh holds the agent daemon's view of the DSH engine.
//
// DSH is an external binary the daemon shells out to, so this package only
// owns the version gate and process wiring; engine semantics stay in dsh cli.
package dsh

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"time"
)

// probeTimeout bounds `--version`; a hung binary must not stall agent startup.
const probeTimeout = 10 * time.Second

var versionPattern = regexp.MustCompile(`(\d+)\.(\d+)\.\d+`)

// ParseVersion 从 `dsh web --version` 输出里取语义版本，忽略前后缀噪声。
func ParseVersion(output string) (major, minor int, ok bool) {
	m := versionPattern.FindStringSubmatch(output)
	if m == nil {
		return 0, 0, false
	}
	// Digits-only regex guarantees both conversions succeed.
	major, errMajor := strconv.Atoi(m[1])
	minor, errMinor := strconv.Atoi(m[2])
	if errMajor != nil || errMinor != nil {
		return 0, 0, false
	}
	return major, minor, true
}

// Compatible 只接受 0.2.x；其他版本返回 false 和原因。
func Compatible(output string) (bool, string) {
	major, minor, ok := ParseVersion(output)
	if !ok {
		return false, "cannot find dsh version"
	}
	if major == 0 && minor == 2 {
		return true, ""
	}
	return false, fmt.Sprintf("unsupported dsh version %d.%d.x, require 0.2.x", major, minor)
}

// ProbeVersion 执行 binary --version 并返回兼容性。
func ProbeVersion(ctx context.Context, binary string) (bool, string, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, binary, "--version").CombinedOutput()
	if err != nil {
		return false, "", fmt.Errorf("probe dsh version: %w", err)
	}
	ok, reason := Compatible(string(out))
	return ok, reason, nil
}
