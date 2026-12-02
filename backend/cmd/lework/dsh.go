package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/spf13/cobra"

	"github.com/insmtx/lework/backend/internal/agentd/dsh"
	"github.com/insmtx/lework/backend/internal/agentd/servicefile"
)

// dshHealthTimeout caps the readiness probe; a web UI that does not answer by
// then is not usable and retrying cannot heal it.
const dshHealthTimeout = 5 * time.Second

// dshOpenOptions is the command-line surface of `lework dsh`.
type dshOpenOptions struct {
	Directory string
}

// dshDeps isolates the command from the process and network so tests need no
// agent, browser, or DSH instance.
type dshDeps struct {
	readInfo func() (servicefile.DshInfo, error)
	health   func(context.Context, servicefile.DshInfo) error
	register func(context.Context, servicefile.DshInfo, string) error
	open     func(context.Context, string) error
	printURL func(string)
}

func defaultDshDeps() dshDeps {
	return dshDeps{
		readInfo: servicefile.ReadDsh,
		health:   waitDshReady,
		register: registerDshWorkspace,
		open:     openBrowser,
		printURL: func(u string) { fmt.Println(u) },
	}
}

// runDshCommand is a seam so the command wiring can be tested without a real
// agent.
var runDshCommand = runDsh

// runDsh opens the agent-owned DSH web UI for the current user.
func runDsh(ctx context.Context, opts dshOpenOptions) error {
	return runDshWith(ctx, opts.Directory, defaultDshDeps())
}

// runDshWith reads the published endpoint, verifies the web UI answers, and
// opens it in a browser. When no browser exists it prints the full URL, which
// already carries the token, so a headless node is still usable.
func runDshWith(ctx context.Context, directory string, deps dshDeps) error {
	info, err := deps.readInfo()
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return errors.New("no running lework agent found for this user; start `lework agent` first")
		}
		return fmt.Errorf("read lework agent dsh service info: %w", err)
	}

	if err := deps.health(ctx, info); err != nil {
		return err
	}

	if directory != "" {
		abs, err := filepath.Abs(directory)
		if err != nil {
			return fmt.Errorf("resolve dsh workspace directory: %w", err)
		}
		stat, err := os.Stat(abs)
		if err != nil {
			return fmt.Errorf("dsh workspace %s is not accessible: %w", abs, err)
		}
		if !stat.IsDir() {
			return fmt.Errorf("dsh workspace %s is not a directory", abs)
		}
		if err := deps.register(ctx, info, abs); err != nil {
			return err
		}
	}

	if err := deps.open(ctx, info.URL); err != nil {
		deps.printURL(info.URL)
	}
	return nil
}

// waitDshReady probes the web UI with a single GET. Any 2xx/3xx counts as
// ready: the URL carries the token and DSH answers the authenticated request
// with a redirect into the UI.
func waitDshReady(ctx context.Context, info servicefile.DshInfo) error {
	ctx, cancel := context.WithTimeout(ctx, dshHealthTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.URL, nil)
	if err != nil {
		// The URL carries the token; keep it out of the error.
		return errors.New("build dsh health request")
	}
	// Do not follow DSH's 303: the redirect drops the token, and without a
	// cookie jar it would loop until the redirect cap. The 303 itself is the
	// readiness signal, and the browser gets the session cookie on open.
	client := &http.Client{
		Timeout: dshHealthTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		// *url.Error echoes the token-bearing URL; keep only the cause.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return fmt.Errorf("dsh web is not reachable: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode > 399 {
		return fmt.Errorf("dsh web returned unexpected status %s", resp.Status)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

// registerDshWorkspace authenticates and adds the directory to DSH's workspace
// list so it shows up in the UI.
func registerDshWorkspace(ctx context.Context, info servicefile.DshInfo, dir string) error {
	// The published URL carries ?token=; RPCs must not inherit it or every
	// request path becomes /?token=.../api/....
	u, err := url.Parse(info.URL)
	if err != nil {
		return errors.New("parse dsh url")
	}
	u.RawQuery = ""
	client, err := dsh.NewClient(u.String())
	if err != nil {
		return err
	}
	if err := client.Authenticate(ctx, info.Token); err != nil {
		return err
	}
	if _, err := client.CreateWorkspace(ctx, dir); err != nil {
		return fmt.Errorf("register dsh workspace %s: %w", dir, err)
	}
	return nil
}

// openBrowser starts the platform browser without waiting for it to exit, so
// the command returns as soon as the page is handed off.
func openBrowser(ctx context.Context, rawURL string) error {
	var command string
	var args []string
	switch runtime.GOOS {
	case "darwin":
		command, args = "open", []string{rawURL}
	case "windows":
		command, args = "rundll32", []string{"url.dll,FileProtocolHandler", rawURL}
	default:
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return errors.New("no graphical display available")
		}
		command, args = "xdg-open", []string{rawURL}
	}

	cmd := exec.CommandContext(ctx, command, args...)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open browser: %w", err)
	}
	// Detach: the browser outlives this command, and waiting would block it.
	_ = cmd.Process.Release()
	return nil
}

// newDshCommand builds `lework dsh`. It is a standalone client of the local
// agent-owned DSH web UI, like `lework opencode` and `lework codex`.
func newDshCommand() *cobra.Command {
	opts := dshOpenOptions{}

	cmd := &cobra.Command{
		Use:   "dsh [directory]",
		Short: "Open the agent-managed DSH web UI",
		Long: `Open the DSH web UI served by the local lework agent.

The agent must already be running on this node with DSH enabled. The command
reads the endpoint and token the agent published under the current user's state
directory, verifies the web UI answers, and opens the authenticated URL in the
default browser. Without a graphical display it prints the full URL instead.

When a directory is given, it is resolved to an absolute path and registered as
a DSH workspace before the UI opens.

Examples:
  lework dsh
  lework dsh ~/src/project`,
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				opts.Directory = args[0]
			}
			return runDshCommand(cmd.Context(), opts)
		},
	}
	return cmd
}
