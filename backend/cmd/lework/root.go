package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/ygpkg/yg-go/logs"
	"go.uber.org/zap/zapcore"

	"github.com/insmtx/lework/backend/config"
	controlplaneconfig "github.com/insmtx/lework/backend/internal/controlplane/config"
	"github.com/insmtx/lework/backend/pkg/lework"
)

const (
	envServerURL            = "LEWORK_SERVER_URL"
	envServerAddr           = "LEWORK_SERVER_ADDR"
	envAuthToken            = "LEWORK_AUTH_TOKEN"
	envWorkerBootstrapToken = "LEWORK_WORKER_BOOTSTRAP_TOKEN"
	envOrgID                = "LEWORK_ORG_ID"
	envWorkerID             = "LEWORK_WORKER_ID"
	envDev                  = "LEWORK_DEV"

	defaultServerAddr    = "127.0.0.1:8080"
	defaultCLIConfigDir  = ".lework"
	defaultCLIConfigFile = "config.yaml"
)

var (
	cliConfig     *config.WorkerConfig
	cliConfigPath string
)

// cliServerAddr 返回当前有效的服务端地址。
func cliServerAddr() string {
	if cliConfig != nil && cliConfig.ServerAddr != "" {
		return cliConfig.ServerAddr
	}
	return defaultServerAddr
}

// cliAuthToken 返回当前有效的认证 token。
func cliAuthToken() string {
	if cliConfig != nil {
		return cliConfig.AuthToken
	}
	return ""
}

func defaultCLIConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".", defaultCLIConfigDir, defaultCLIConfigFile)
	}
	return filepath.Join(home, defaultCLIConfigDir, defaultCLIConfigFile)
}

func loadCLIConfig(path string) *config.WorkerConfig {
	cfg := &config.WorkerConfig{}
	if err := LoadYamlLocalFile(path, cfg); err != nil {
		return cfg
	}
	logs.Debugf("Loaded CLI config from: %s", path)
	return cfg
}

// applyEnvOverrides 用环境变量覆盖配置文件中的值。
func applyEnvOverrides(cfg *config.WorkerConfig) {
	if v := os.Getenv(envOrgID); v != "" {
		if orgID, err := strconv.ParseUint(v, 10, 64); err == nil {
			cfg.OrgID = uint(orgID)
		}
	}
	if v := os.Getenv(envWorkerID); v != "" {
		if workerID, err := strconv.ParseUint(v, 10, 64); err == nil {
			cfg.WorkerID = uint(workerID)
		}
	}
	if v := os.Getenv(envServerAddr); v != "" {
		cfg.ServerAddr = v
	}
	if v := os.Getenv(envServerURL); v != "" {
		cfg.ServerAddr = v
	}
	if v := os.Getenv(envAuthToken); v != "" {
		cfg.AuthToken = v
	}
	if v := os.Getenv(envWorkerBootstrapToken); v != "" {
		cfg.BootstrapToken = v
	}
}

func applyWorkspaceRoot(cfg *config.WorkerConfig) {
	if os.Getenv(lework.EnvWorkspaceRoot) != "" {
		return
	}
	if cfg != nil && strings.TrimSpace(cfg.WorkspaceRoot) != "" {
		os.Setenv(lework.EnvWorkspaceRoot, cfg.WorkspaceRoot)
		return
	}
	home, _ := os.UserHomeDir()
	if home != "" {
		os.Setenv(lework.EnvWorkspaceRoot, filepath.Join(home, ".lework"))
	}
}

func resolveLogLevel(level string) (zapcore.Level, bool) {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "":
		if os.Getenv(envDev) == "true" || os.Getenv(envDev) == "1" {
			return zapcore.DebugLevel, true
		}
		return zapcore.InfoLevel, true
	case "debug":
		return zapcore.DebugLevel, true
	case "info":
		return zapcore.InfoLevel, true
	case "warn":
		return zapcore.WarnLevel, true
	case "error":
		return zapcore.ErrorLevel, true
	default:
		return zapcore.InfoLevel, false
	}
}

func applyLogLevel(level string) {
	parsedLevel, valid := resolveLogLevel(level)
	logs.SetLevel(parsedLevel)
	if !valid {
		logs.Warnf("Invalid log.level %q; using default level info", level)
	}
}

func applyLoggerConfig(module string, loggerConfig config.LogsConfig) error {
	if len(loggerConfig) == 0 {
		return nil
	}
	resolvedConfig, err := loggerConfig.ToYGConfig()
	if err != nil {
		return err
	}
	return logs.ReloadConfig(module, resolvedConfig)
}

func newRootCommand() *cobra.Command {
	// 裸 lework 的默认值在这里一次性取好；命令行 flag 直接绑定到 opts 的字段。
	opts := allOptions{
		serve:     controlplaneconfig.Default(),
		tokenPath: defaultTokenFile(),
		explicit:  os.Getenv(envEnrollmentToken),
	}
	natsURL := ""
	databaseURL := ""

	root := &cobra.Command{
		Use:   "lework",
		Short: "Lework command line interface",
		Long: `Lework CLI — manage the Lework agent platform from the command line.

Core commands:
  agent      Run the Lework node agent
  opencode   Start an OpenCode TUI on the agent-managed service
  codex      Start a Codex TUI on the agent-managed service
  serve      Start the local control plane
  server     Start the HTTP API server
  worker     Start a background task worker
  chat       Start an interactive chat session with a running server
  session    List and inspect sessions
  project    Manage projects
  skill      Manage organization and project skills
  task       Manage tasks
  automation Manage scheduled automations

Run without a subcommand and lework starts the control plane and the node
agent in one process, so a single local install is usable end to end.

Examples:
  lework                                  # control plane + node agent in one process
  lework --config /etc/lework/lework.yaml
  lework --listen 127.0.0.1:8787
  lework agent --config /etc/lework/lework.yaml
  lework opencode ~/src/project          # TUI on the agent-managed service
  lework codex ~/src/project            # Codex TUI on the agent-managed app-server
  lework serve --enrollment-token <token>
  lework serve token
  lework server --config config.yaml
  lework server --dev                     # development mode (auto-config)
  lework worker --worker-id 1 --default-runtime lework
  lework worker claude --worker-id 1
  lework chat                             # interactive chat (server must be running)
  lework chat "Hello, what can you do?"   # one-shot message
  lework session ls --status active --limit 10
  lework session get <session-id>
  lework project ls
  lework task ls --project-id <id>
  lework automation ls

Authentication:
  lework login
  lework logout

Use "lework [command] --help" for more information about a command.`,
		Args: cobra.ArbitraryArgs,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			// 裸 lework 是组合进程：控制面与 agent 各自加载配置，不加载旧 CLI
			// 配置，也不让它改写 workspace 环境变量。
			if cmd.Parent() == nil && len(args) == 0 {
				return nil
			}
			// The node agent and the control plane are standalone processes:
			// they load their own configuration and must not inherit the legacy
			// CLI/worker config or let it rewrite workspace env vars.
			if isStandaloneCommand(cmd) {
				return nil
			}
			path := cliConfigPath
			if path == "" {
				path = defaultCLIConfigPath()
			}
			cliConfig = loadCLIConfig(path)
			applyEnvOverrides(cliConfig)
			applyWorkspaceRoot(cliConfig)
			if err := applyLoggerConfig("lework-worker", cliConfig.Logger); err != nil {
				logs.Warnf("Failed to configure worker logger: %v", err)
				applyLogLevel(cliConfig.Log.Level)
			} else if len(cliConfig.Logger) == 0 {
				applyLogLevel(cliConfig.Log.Level)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return fmt.Errorf("unknown command %q for %q", args[0], cmd.Name())
			}
			// 用 Changed 而不是“是否等于默认值”判断显式性：显式传入的路径
			// 不存在时 resolveAgentConfig 会直接报错，而不是静默回退。
			opts.agent.configPathExplicit = cmd.Flags().Changed("agent-config")

			// 统一配置文件同时提供控制面与 agent 两段：控制面参数只补未显式
			// 传入的 flag，agent 段在没给 --agent-config 时作为默认来源。
			configPath := cliConfigPath
			explicitConfig := cmd.Flags().Changed("config")
			if configPath == "" && !explicitConfig {
				configPath = resolveConfigPath()
			}
			file, err := loadConfigFile(configPath, explicitConfig)
			if err != nil {
				return err
			}
			file.applyControlPlane(&opts.serve, &opts.tokenPath, cmd.Flags().Changed)
			applyClusterFlags(&opts.serve, natsURL, databaseURL, cmd.Flags().Changed)
			if !opts.agent.configPathExplicit {
				base, err := file.agentBase()
				if err != nil {
					return err
				}
				opts.agent.base = base
			}
			return runAllCommand(cmd.Context(), opts)
		},
		SilenceUsage:  false,
		SilenceErrors: false,
	}

	root.Flags().Var(&configPathValue{&cliConfigPath}, "config",
		"config file (lework.yaml with controlplane: and agent: sections)")

	// 组合模式的 flag 只挂在根命令上（local flags），serve/agent 子命令保留
	// 自己的同名 flag，互不冲突。
	flags := root.Flags()
	flags.StringVar(&opts.serve.ListenAddr, "listen", controlplaneconfig.DefaultListenAddr,
		"HTTP listen address (non-loopback requires the enrollment token)")
	flags.StringVar(&opts.explicit, "enrollment-token", opts.explicit,
		"node enrollment token (defaults to "+envEnrollmentToken+")")
	flags.StringVar(&opts.tokenPath, "token-file", opts.tokenPath,
		"path to the enrollment token file (defaults to "+envTokenFile+")")
	flags.DurationVar(&opts.serve.RequestTimeout, "request-timeout", controlplaneconfig.DefaultRequestTimeout,
		"timeout for a single node request")
	flags.DurationVar(&opts.serve.HeartbeatTimeout, "heartbeat-timeout", controlplaneconfig.DefaultHeartbeatTimeout,
		"idle time after which a node is considered offline")
	flags.StringVar(&natsURL, "nats-url", "",
		"NATS URL for cluster event fan-out (defaults to nats.url in the config file)")
	flags.StringVar(&databaseURL, "database-url", "",
		"PostgreSQL URL shared by control plane instances (defaults to database.url in the config file)")
	addDeprecatedPairingFlags(root)
	flags.StringVar(&opts.agent.configPath, "agent-config", defaultAgentConfigPath(),
		"path to agent.yaml (defaults to the platform default location)")
	flags.StringVar(&opts.agent.nodeName, "node-name", "", "override the node name for this process")
	flags.StringArrayVar(&opts.agent.workspaceRoots, "workspace-root", nil,
		"workspace root the node agent may open (repeatable)")

	// 令牌是机密：即使默认值来自环境变量，也不能出现在 help 或补全输出里。
	if flag := flags.Lookup("enrollment-token"); flag != nil {
		flag.DefValue = ""
	}

	root.Version = version
	root.SetVersionTemplate("lework {{.Version}}\n")

	root.SetHelpCommand(&cobra.Command{
		Use:    "__help_disabled",
		Hidden: true,
	})
	root.SetUsageTemplate(`Usage:{{if .Runnable}}
  {{.CommandPath}} [options]{{if .HasAvailableSubCommands}} [command]{{end}}{{end}}{{if gt (len .Aliases) 0}}

Aliases:
  {{.NameAndAliases}}{{end}}{{if .HasExample}}

Examples:
{{.Example}}{{end}}{{if .HasAvailableSubCommands}}{{$cmds := .Commands}}{{if eq (len .Commands) 1}}

Available Commands:{{range $cmds}}{{if (or .IsAvailableCommand (eq .Name "help"))}}
  {{rpad .Name .NamePadding }} {{.Short}}{{end}}{{end}}{{else}}

Available Commands:{{range $cmds}}{{if (or .IsAvailableCommand (eq .Name "help"))}}
  {{rpad .Name .NamePadding }} {{.Short}}{{end}}{{end}}{{end}}{{end}}{{if .HasAvailableLocalFlags}}

Options:
{{.LocalFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableInheritedFlags}}

Global Options:
{{.InheritedFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasHelpSubCommands}}

Additional help topics:{{range .Commands}}{{if .IsAdditionalHelpTopicCommand}}
  {{rpad .CommandPath .CommandPathPadding}} {{.Short}}{{end}}{{end}}{{end}}{{if .HasAvailableSubCommands}}

Use "{{.CommandPath}} [command] --help" for more information about a command.{{end}}
`)
	registerCommands(root)
	return root
}

// isStandaloneCommand reports whether cmd belongs to a subtree that owns its
// own configuration and process lifecycle (the node agent or the control plane).
// Root must not apply the legacy CLI persistent setup to those commands.
func isStandaloneCommand(cmd *cobra.Command) bool {
	for current := cmd; current != nil; current = current.Parent() {
		switch current.Name() {
		case "agent", "opencode", "codex", "serve":
			return true
		}
	}
	return false
}

// configPathValue 将 --config 参数显示为 <path> 而非 string。
type configPathValue struct {
	s *string
}

func (v *configPathValue) String() string {
	if v.s == nil {
		return ""
	}
	return *v.s
}

func (v *configPathValue) Set(s string) error {
	*v.s = s
	return nil
}

func (v *configPathValue) Type() string {
	return "<file>"
}
