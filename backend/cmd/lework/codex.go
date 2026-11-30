package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/insmtx/lework/backend/internal/agentd/servicefile"
)

const (
	// defaultCodexBinary is the executable name resolved through PATH when the
	// user does not pass --codex.
	defaultCodexBinary = "codex"
	// envCodexToken is the variable `codex --remote-auth-token-env` reads. The
	// token reaches the child only through the environment, never argv.
	envCodexToken = "LEWORK_CODEX_TOKEN"
)

// codexTUIOptions is the command-line surface of `lework codex`.
type codexTUIOptions struct {
	Binary    string
	Directory string
}

// codexTUIDeps isolates the command from the process so tests can assert the
// arguments, environment, and error paths without a real TUI.
type codexTUIDeps struct {
	readInfo func() (servicefile.CodexInfo, error)
	lookPath func(string) (string, error)
	run      func(ctx context.Context, path string, args, env []string) error
}

func defaultCodexDeps() codexTUIDeps {
	return codexTUIDeps{
		readInfo: servicefile.ReadCodex,
		lookPath: exec.LookPath,
		run:      runOpenCodeExec,
	}
}

// runCodexTUICommand is a seam so the command wiring can be tested without
// starting an interactive child process.
var runCodexTUICommand = runCodexTUI

// runCodexTUI launches a Codex TUI that attaches to the app-server owned by the
// local lework agent.
func runCodexTUI(ctx context.Context, opts codexTUIOptions) error {
	return runCodexTUIWith(ctx, opts, defaultCodexDeps())
}

// runCodexTUIWith reads the published endpoint and starts
// `codex --remote <url>`. The published token reaches the child only through
// LEWORK_CODEX_TOKEN; it is never included in argv or an error.
func runCodexTUIWith(ctx context.Context, opts codexTUIOptions, deps codexTUIDeps) error {
	info, err := deps.readInfo()
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return errors.New("no running lework agent found for this user; start `lework agent` first " +
				"(codex app-server is not published)")
		}
		return fmt.Errorf("read lework agent codex service info: %w", err)
	}

	binary := opts.Binary
	if binary == "" {
		binary = defaultCodexBinary
	}
	path, err := deps.lookPath(binary)
	if err != nil {
		return fmt.Errorf("find codex executable %q: %w", binary, err)
	}

	abs, err := filepath.Abs(opts.Directory)
	if err != nil {
		return fmt.Errorf("resolve codex working directory: %w", err)
	}

	args := []string{
		"--remote", info.URL,
		"--remote-auth-token-env", envCodexToken,
		"--cd", abs,
	}
	if err := deps.run(ctx, path, args, codexTUIEnv(os.Environ(), info.Token)); err != nil {
		return fmt.Errorf("run codex: %w", err)
	}
	return nil
}

// codexTUIEnv drops an inherited Codex token before injecting the published
// one; a stale value would make the TUI authenticate with the wrong token.
func codexTUIEnv(base []string, token string) []string {
	env := make([]string, 0, len(base)+1)
	for _, kv := range base {
		if strings.HasPrefix(kv, envCodexToken+"=") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, envCodexToken+"="+token)
}

// newCodexCommand builds `lework codex`. It is a standalone client of the local
// agent-owned app-server, like `lework opencode`.
func newCodexCommand() *cobra.Command {
	opts := codexTUIOptions{}

	cmd := &cobra.Command{
		Use:   "codex [directory]",
		Short: "Start a Codex TUI on the agent-managed app-server",
		Long: `Start a Codex TUI attached to the local lework agent's Codex app-server.

The agent must already be running on this node with codex app-server available.
The command reads the endpoint and token the agent published under the current
user's state directory and starts ` + "`codex --remote <url>`" + `, passing the token
through the ` + "`LEWORK_CODEX_TOKEN`" + ` environment variable.

Examples:
  lework codex
  lework codex ~/src/project
  lework codex --codex /opt/codex/bin/codex`,
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				opts.Directory = args[0]
			}
			return runCodexTUICommand(cmd.Context(), opts)
		},
	}

	cmd.Flags().StringVar(&opts.Binary, "codex", defaultCodexBinary,
		"codex executable path")
	return cmd
}
