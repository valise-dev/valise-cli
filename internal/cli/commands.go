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

func newDiffCommand() *cobra.Command {
	return &cobra.Command{
		Use:     "diff",
		Short:   "Show what changed on this machine since the last pack",
		GroupID: groupAdvanced,
		Args:    usageArgs(cobra.NoArgs),
		RunE:    notImplemented,
	}
}
