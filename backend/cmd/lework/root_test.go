package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestRootCommandHelp(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "long help flag", args: []string{"--help"}},
		{name: "short help flag", args: []string{"-h"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output, err := executeRootCommand(tt.args...)
			if err != nil {
				t.Fatalf("execute help: %v", err)
			}
			for _, expected := range []string{"agent", "serve", "opencode", "codex"} {
				if !strings.Contains(output, expected) {
					t.Fatalf("help output missing %q:\n%s", expected, output)
				}
			}
		})
	}
}

func TestHelpCommandIsNotSupported(t *testing.T) {
	output, err := executeRootCommand("help")
	if err == nil {
		t.Fatalf("expected help command to fail:\n%s", output)
	}
	if !strings.Contains(err.Error(), `unknown command "help"`) {
		t.Fatalf("unexpected help command error: %v", err)
	}
}

func TestNewRootCommandDoesNotDuplicateCommands(t *testing.T) {
	for i := 0; i < 2; i++ {
		cmd := newRootCommand()
		seen := make(map[string]bool)
		for _, child := range cmd.Commands() {
			name := child.Name()
			if seen[name] {
				t.Fatalf("duplicate root command %q", name)
			}
			seen[name] = true
		}
	}
}

func TestRootWithoutArgsRunsAll(t *testing.T) {
	original := runAllCommand
	t.Cleanup(func() { runAllCommand = original })

	var got allOptions
	runAllCommand = func(_ context.Context, opts allOptions) error { got = opts; return nil }

	_, err := executeRootCommand("--listen", "127.0.0.1:9000", "--token-file", "/tmp/tok",
		"--node-name", "box")
	if err != nil {
		t.Fatalf("execute root: %v", err)
	}
	if got.serve.ListenAddr != "127.0.0.1:9000" {
		t.Fatalf("listen = %q", got.serve.ListenAddr)
	}
	if got.tokenPath != "/tmp/tok" {
		t.Fatalf("token path = %q", got.tokenPath)
	}
	if got.agent.nodeName != "box" {
		t.Fatalf("node name = %q", got.agent.nodeName)
	}
}

func TestRootAgentConfigExplicitness(t *testing.T) {
	original := runAllCommand
	t.Cleanup(func() { runAllCommand = original })

	tests := []struct {
		name string
		args []string
		want bool
	}{
		{name: "default is not explicit"},
		{name: "flag marks explicit", args: []string{"--agent-config", "/tmp/a.yaml"}, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got allOptions
			runAllCommand = func(_ context.Context, opts allOptions) error { got = opts; return nil }

			if _, err := executeRootCommand(tt.args...); err != nil {
				t.Fatalf("execute root: %v", err)
			}
			if got.agent.configPathExplicit != tt.want {
				t.Fatalf("configPathExplicit = %v, want %v", got.agent.configPathExplicit, tt.want)
			}
		})
	}
}

func TestRootBareDoesNotPrintHelp(t *testing.T) {
	original := runAllCommand
	t.Cleanup(func() { runAllCommand = original })
	runAllCommand = func(context.Context, allOptions) error { return nil }
	out, err := executeRootCommand()
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if strings.Contains(out, "Available Commands") {
		t.Fatalf("bare lework printed help:\n%s", out)
	}
}

func TestRootHelpMentionsCombinedStartup(t *testing.T) {
	out, err := executeRootCommand("--help")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(out, "without a subcommand") {
		t.Fatalf("help missing combined startup description:\n%s", out)
	}
}

// TestRootHelpDoesNotLeakToken 钉住根命令的帮助输出：环境变量里的令牌不能
// 出现在 help 里，失败信息也不打印输出内容，避免令牌再次泄漏。
func TestRootHelpDoesNotLeakToken(t *testing.T) {
	const secret = "super-secret-enrollment-token"
	t.Setenv(envEnrollmentToken, secret)

	out, err := executeRootCommand("--help")
	if err != nil {
		t.Fatalf("execute help: %v", err)
	}
	if strings.Contains(out, secret) {
		t.Fatalf("root help leaked the enrollment token")
	}
}

func executeRootCommand(args ...string) (string, error) {
	cmd := newRootCommand()
	var output bytes.Buffer
	cmd.SetOut(&output)
	cmd.SetErr(&output)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return output.String(), err
}
