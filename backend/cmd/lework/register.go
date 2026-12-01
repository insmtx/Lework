package main

import "github.com/spf13/cobra"

func registerCommands(root *cobra.Command) {
	if root == nil {
		return
	}

	// The node agent owns its own --config (agent.yaml). Register it before the
	// root flag pass so nothing reinterprets its configuration.
	root.AddCommand(newAgentCommand())

	// lework opencode and lework codex are local clients of the agent-owned
	// services; they never load a CLI config.
	root.AddCommand(newOpenCodeCommand())
	root.AddCommand(newCodexCommand())

	// The control plane is a standalone process with its own flags.
	root.AddCommand(newServeCommand())
}
