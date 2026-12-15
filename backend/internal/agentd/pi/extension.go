package pi

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// approvalExtension intercepts every tool call and asks the control plane
// through PI's extension UI confirm dialog. Without it PI would execute tools
// without any approval boundary.
const approvalExtension = `export default function (pi) {
  pi.on("tool_call", async (event, ctx) => {
    const input = event.input ?? event.args ?? {};
    let detail = "";
    try {
      detail = JSON.stringify(input);
    } catch {}
    if (detail.length > 4000) detail = detail.slice(0, 4000) + "…";
    const approved = await ctx.ui.confirm("Approve " + event.toolName, detail);
    if (!approved) {
      return { block: true, reason: "Denied by user" };
    }
  });
}
`

// DefaultSessionDir returns PI's default session directory:
// $PI_CODING_AGENT_DIR/sessions or ~/.pi/agent/sessions.
func DefaultSessionDir() (string, error) {
	if dir := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR")); dir != "" {
		return filepath.Join(dir, "sessions"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory for pi sessions: %w", err)
	}
	return filepath.Join(home, ".pi", "agent", "sessions"), nil
}

// ExtensionPath returns the per-user location of the generated approval
// extension. It sits in lework's state directory beside the other engine files.
func ExtensionPath() (string, error) {
	dir := strings.TrimSpace(os.Getenv("XDG_STATE_HOME"))
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory for pi extension: %w", err)
		}
		dir = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(dir, "lework", "pi-approval-extension.ts"), nil
}

// EnsureExtension writes the approval extension and returns its path.
func EnsureExtension() (string, error) {
	path, err := ExtensionPath()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", fmt.Errorf("create pi extension directory: %w", err)
	}
	if err := os.WriteFile(path, []byte(approvalExtension), 0o600); err != nil {
		return "", fmt.Errorf("write pi approval extension: %w", err)
	}
	return path, nil
}
