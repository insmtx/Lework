package main

import "github.com/spf13/cobra"

func registerCommands(root *cobra.Command) {
	if root == nil {
		return
	}

	// The node agent owns its own --config (agent.yaml). Register it before the
	// root flag pass so nothing reinterprets its configuration.
	root.AddCommand(newAgentCommand())

	// lework opencode, lework codex and lework dsh are local clients of the
	// agent-owned services; they never load a CLI config.
	root.AddCommand(newOpenCodeCommand())
	root.AddCommand(newCodexCommand())
	root.AddCommand(newDshCommand())

	// The control plane is a standalone process with its own flags.
	root.AddCommand(newServeCommand())

	// lework ctl talks to the control plane with this node's credential.
	root.AddCommand(newCtlCommand())
}
