package main

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/insmtx/lework/backend/internal/agentd/servicefile"
)

// stubCodexDeps makes every fatal path fail so a test only exercises the
// behavior it overrides.
func stubCodexDeps(t *testing.T) codexTUIDeps {
	t.Helper()
	return codexTUIDeps{
		readInfo: func() (servicefile.CodexInfo, error) {
			t.Fatal("readInfo was called")
			return servicefile.CodexInfo{}, nil
		},
		lookPath: func(string) (string, error) {
			t.Fatal("lookPath was called")
			return "", nil
		},
		run: func(context.Context, string, []string, []string) error {
			t.Fatal("run was called")
			return nil
		},
	}
}

func TestRunCodexTUIMissingServiceFile(t *testing.T) {
	deps := stubCodexDeps(t)
	deps.readInfo = func() (servicefile.CodexInfo, error) {
		return servicefile.CodexInfo{}, fs.ErrNotExist
	}

	err := runCodexTUIWith(context.Background(), codexTUIOptions{}, deps)
	if err == nil {
		t.Fatal("runCodexTUIWith() error = nil, want missing agent error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "lework agent") || !strings.Contains(msg, "codex") {
		t.Fatalf("error = %v, want a codex hint to start lework agent", err)
	}
}

func TestRunCodexTUIReadInfoErrorWrapped(t *testing.T) {
	sentinel := errors.New("permission denied")
	deps := stubCodexDeps(t)
	deps.readInfo = func() (servicefile.CodexInfo, error) {
		return servicefile.CodexInfo{}, sentinel
	}

	err := runCodexTUIWith(context.Background(), codexTUIOptions{}, deps)
	if !errors.Is(err, sentinel) {
		t.Fatalf("runCodexTUIWith() error = %v, want the read error", err)
	}
}

func TestRunCodexTUIPassesRemoteAndTokenEnv(t *testing.T) {
	t.Setenv("LEWORK_CODEX_TOKEN", "old")

	var gotPath string
	var gotArgs, gotEnv []string
	called := false

	deps := stubCodexDeps(t)
	deps.readInfo = func() (servicefile.CodexInfo, error) {
		return servicefile.CodexInfo{URL: "ws://127.0.0.1:4097", Token: "s3cr3t-value"}, nil
	}
	deps.lookPath = func(name string) (string, error) {
		if name != "codex" {
			t.Fatalf("lookPath(%q), want codex", name)
		}
		return "/fake/codex", nil
	}
	deps.run = func(_ context.Context, path string, args, env []string) error {
		called = true
		gotPath = path
		gotArgs = args
		gotEnv = env
		return nil
	}

	dir := t.TempDir()
	if err := runCodexTUIWith(context.Background(), codexTUIOptions{Directory: dir}, deps); err != nil {
		t.Fatalf("runCodexTUIWith() error = %v", err)
	}
	if !called {
		t.Fatal("run was not called")
	}
	if gotPath != "/fake/codex" {
		t.Fatalf("run path = %q, want /fake/codex", gotPath)
	}
	wantArgs := []string{
		"--remote", "ws://127.0.0.1:4097",
		"--remote-auth-token-env", "LEWORK_CODEX_TOKEN",
		"--cd", dir,
	}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Fatalf("run args = %v, want %v", gotArgs, wantArgs)
	}
	for _, arg := range gotArgs {
		if strings.Contains(arg, "s3cr3t-value") {
			t.Fatalf("run args leaked the token: %v", gotArgs)
		}
	}

	var tokens []string
	for _, kv := range gotEnv {
		if strings.HasPrefix(kv, "LEWORK_CODEX_TOKEN=") {
			tokens = append(tokens, kv)
		}
	}
	if !reflect.DeepEqual(tokens, []string{"LEWORK_CODEX_TOKEN=s3cr3t-value"}) {
		t.Fatalf("run env tokens = %v, want exactly the published token", tokens)
	}
}

func TestRunCodexTUIRelativeDirectoryBecomesAbsolute(t *testing.T) {
	var gotArgs []string
	deps := stubCodexDeps(t)
	deps.readInfo = func() (servicefile.CodexInfo, error) {
		return servicefile.CodexInfo{URL: "ws://127.0.0.1:4097", Token: "tok"}, nil
	}
	deps.lookPath = func(string) (string, error) { return "/fake/codex", nil }
	deps.run = func(_ context.Context, _ string, args, _ []string) error {
		gotArgs = args
		return nil
	}

	if err := runCodexTUIWith(context.Background(), codexTUIOptions{Directory: "relative/dir"}, deps); err != nil {
		t.Fatalf("runCodexTUIWith() error = %v", err)
	}
	want, err := filepath.Abs("relative/dir")
	if err != nil {
		t.Fatalf("filepath.Abs() error = %v", err)
	}
	if len(gotArgs) == 0 || gotArgs[len(gotArgs)-1] != want {
		t.Fatalf("run args = %v, want --cd %s", gotArgs, want)
	}
}

func TestRunCodexTUIEmptyDirectoryUsesCwd(t *testing.T) {
	var gotArgs []string
	deps := stubCodexDeps(t)
	deps.readInfo = func() (servicefile.CodexInfo, error) {
		return servicefile.CodexInfo{URL: "ws://127.0.0.1:4097", Token: "tok"}, nil
	}
	deps.lookPath = func(string) (string, error) { return "/fake/codex", nil }
	deps.run = func(_ context.Context, _ string, args, _ []string) error {
		gotArgs = args
		return nil
	}

	if err := runCodexTUIWith(context.Background(), codexTUIOptions{}, deps); err != nil {
		t.Fatalf("runCodexTUIWith() error = %v", err)
	}
	want, err := filepath.Abs(".")
	if err != nil {
		t.Fatalf("filepath.Abs() error = %v", err)
	}
	if gotArgs[len(gotArgs)-1] != want {
		t.Fatalf("run args = %v, want --cd %s", gotArgs, want)
	}
}

func TestRunCodexTUIBinaryMissing(t *testing.T) {
	sentinel := errors.New("executable file not found")
	deps := stubCodexDeps(t)
	deps.readInfo = func() (servicefile.CodexInfo, error) {
		return servicefile.CodexInfo{URL: "ws://127.0.0.1:4097", Token: "tok"}, nil
	}
	deps.lookPath = func(string) (string, error) {
		return "", sentinel
	}

	err := runCodexTUIWith(context.Background(), codexTUIOptions{}, deps)
	if !errors.Is(err, sentinel) {
		t.Fatalf("runCodexTUIWith() error = %v, want the lookup error", err)
	}
	if !strings.Contains(err.Error(), "codex") {
		t.Fatalf("error = %v, want a codex lookup error", err)
	}
}

func TestRunCodexTUIWrapsRunError(t *testing.T) {
	deps := stubCodexDeps(t)
	deps.readInfo = func() (servicefile.CodexInfo, error) {
		return servicefile.CodexInfo{URL: "ws://127.0.0.1:4097", Token: "tok"}, nil
	}
	deps.lookPath = func(string) (string, error) { return "/fake/codex", nil }
	deps.run = func(context.Context, string, []string, []string) error {
		return errors.New("boom")
	}

	err := runCodexTUIWith(context.Background(), codexTUIOptions{}, deps)
	if err == nil || !strings.Contains(err.Error(), "run codex") || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("error = %v, want a wrapped run error", err)
	}
}

func TestCodexTUIEnvDropsInheritedToken(t *testing.T) {
	got := codexTUIEnv([]string{
		"HOME=/home/user",
		"LEWORK_CODEX_TOKEN=old",
		"PATH=/bin",
	}, "new")

	want := []string{"HOME=/home/user", "PATH=/bin", "LEWORK_CODEX_TOKEN=new"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("codexTUIEnv() = %v, want %v", got, want)
	}
}

func TestNewCodexCommandFlags(t *testing.T) {
	cmd := newCodexCommand()
	if cmd.Use != "codex [directory]" {
		t.Fatalf("Use = %q, want codex [directory]", cmd.Use)
	}
	flag := cmd.Flags().Lookup("codex")
	if flag == nil {
		t.Fatal("--codex flag is not registered")
	}
	if flag.DefValue != "codex" {
		t.Fatalf("--codex default = %q, want codex", flag.DefValue)
	}
	if !cmd.SilenceUsage {
		t.Fatal("SilenceUsage = false, want true")
	}
}

func TestNewCodexCommandParsesArgs(t *testing.T) {
	original := runCodexTUICommand
	defer func() { runCodexTUICommand = original }()

	var got codexTUIOptions
	runCodexTUICommand = func(_ context.Context, opts codexTUIOptions) error {
		got = opts
		return nil
	}

	cmd := newCodexCommand()
	cmd.SetArgs([]string{"/work/dir", "--codex", "/opt/codex"})
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("ExecuteContext() error = %v", err)
	}

	want := codexTUIOptions{Binary: "/opt/codex", Directory: "/work/dir"}
	if got != want {
		t.Fatalf("options = %+v, want %+v", got, want)
	}
}

func TestRootRegistersCodexCommand(t *testing.T) {
	root := newRootCommand()
	cmd, _, err := root.Find([]string{"codex"})
	if err != nil {
		t.Fatalf("find codex command: %v", err)
	}
	if cmd == nil || cmd.Name() != "codex" {
		t.Fatalf("codex command = %v, want the registered subcommand", cmd)
	}
	if cmd.Flags().Lookup("config") != nil {
		t.Fatal("legacy --config flag was added to lework codex")
	}
	if !isStandaloneCommand(cmd) {
		t.Fatal("lework codex must skip the legacy CLI config setup")
	}
}
