package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

// notImplemented is the RunE of the commands that are not built yet.
func notImplemented(cmd *cobra.Command, _ []string) error {
	return notImplementedError(cmd.Name())
}

func notImplementedError(name string) error {
	return fmt.Errorf("%s is not implemented yet", name)
}

// initOptions are the options of valise init. Both `valise init` and the root
// --env shortcut fill one and pass it to runInit.
type initOptions struct {
	// envs are the environment package ids to start from (--env).
	envs []string
}

// runInit creates a valise.toml with the wizard, starting from opts.envs.
func runInit(_ initOptions) error {
	return notImplementedError("init")
}

func newInitCommand() *cobra.Command {
	var opts initOptions
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Create a valise.toml with an interactive wizard",
		Long: `Create a valise.toml with an interactive wizard.

With --env, the wizard starts from the suggestions of one or more
environment packages ('valise envs' lists them).`,
		Example: `  valise init
  valise init --env=node,python`,
		GroupID: groupCore,
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(_ *cobra.Command, _ []string) error {
			return runInit(opts)
		},
	}
	cmd.Flags().StringSliceVar(&opts.envs, "env", nil, "start from environment packages (e.g. node,python)")
	return cmd
}

func newPackCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "pack",
		Short: "Scan this machine and write valise.toml (never captures secrets)",
		Long: `Scan this machine and write valise.toml.

Secrets are never captured. A review of what will be written is shown
before saving.`,
		GroupID: groupCore,
		Args:    usageArgs(cobra.NoArgs),
		RunE:    notImplemented,
	}
	cmd.Flags().Bool("redact", false, "anonymize ports, IPs and firewall rules before sharing the file")
	return cmd
}

func newUnpackCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "unpack",
		Short: "Install and configure everything in valise.toml, after confirmation",
		Long: `Install and configure everything in valise.toml.

The plan is shown and confirmed before anything changes. On servers, a
security checkpoint always asks how to handle ports, firewall and network;
in non-interactive mode it needs --security.`,
		GroupID: groupCore,
		Args:    usageArgs(cobra.NoArgs),
		RunE:    notImplemented,
	}
	cmd.Flags().Bool("yes", false, "apply the plan without asking for confirmation")
	// The value must be apply, manual or keep; it is validated when unpack is
	// implemented.
	cmd.Flags().String("security", "", "security checkpoint decision in non-interactive mode: apply, manual or keep")
	return cmd
}

func newPlanCommand() *cobra.Command {
	return &cobra.Command{
		Use:     "plan",
		Short:   "Show what unpack would do, without changing anything",
		GroupID: groupAdvanced,
		Args:    usageArgs(cobra.NoArgs),
		RunE:    notImplemented,
	}
}

func newAddCommand() *cobra.Command {
	return &cobra.Command{
		Use:     "add <tool>",
		Short:   "Add a tool from the catalog to valise.toml",
		GroupID: groupAdvanced,
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE:    notImplemented,
	}
}

func newRemoveCommand() *cobra.Command {
	return &cobra.Command{
		Use:     "remove <tool>",
		Short:   "Remove a tool from valise.toml",
		GroupID: groupAdvanced,
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE:    notImplemented,
	}
}

func newSearchCommand() *cobra.Command {
	return &cobra.Command{
		Use:     "search <text>",
		Short:   "Search the tool catalog",
		GroupID: groupAdvanced,
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE:    notImplemented,
	}
}

func newEnvsCommand() *cobra.Command {
	return &cobra.Command{
		Use:     "envs",
		Short:   "List the available environment packages (node, python, ...)",
		GroupID: groupAdvanced,
		Args:    usageArgs(cobra.NoArgs),
		RunE:    notImplemented,
	}
}

func newDiffCommand() *cobra.Command {
	return &cobra.Command{
		Use:     "diff",
		Short:   "Show what changed on this machine since the last pack",
		GroupID: groupAdvanced,
		Args:    usageArgs(cobra.NoArgs),
		RunE:    notImplemented,
	}
}
