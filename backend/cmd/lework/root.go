package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	controlplaneconfig "github.com/insmtx/lework/backend/internal/controlplane/config"
)

var cliConfigPath string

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
  ctl        Call the control plane as this node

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
  lework ctl meta

Use "lework [command] --help" for more information about a command.`,
		Args: cobra.ArbitraryArgs,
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
	flags.DurationVar(&opts.serve.UsageSyncInterval, "usage-sync-interval", controlplaneconfig.DefaultUsageSyncInterval,
		"usage scan interval (0 runs one startup scan and stops)")
	flags.IntVar(&opts.serve.UsageSyncPages, "usage-sync-pages", controlplaneconfig.DefaultUsageSyncPages,
		"max message pages read per session during a usage sync")
	flags.DurationVar(&opts.serve.UsageNudgeDebounce, "usage-nudge-debounce", controlplaneconfig.DefaultUsageNudgeDebounce,
		"merge window for usage sync events (0 disables event acceleration)")
	flags.StringVar(&natsURL, "nats-url", "",
		"NATS URL for cluster event fan-out (defaults to nats.url in the config file)")
	flags.StringVar(&databaseURL, "database-url", "",
		"PostgreSQL URL shared by control plane instances (defaults to database.url in the config file)")
	flags.BoolVar(&opts.serve.Local, "local", false,
		"run control plane with SQLite and an in-process bus (no NATS/PostgreSQL)")
	flags.StringVar(&opts.serve.DBPath, "db", controlplaneconfig.DefaultDBPath(),
		"SQLite database path for --local")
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
