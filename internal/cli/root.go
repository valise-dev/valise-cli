package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/valise-dev/valise-cli/internal/version"
)

// Command groups shown in the help.
const (
	groupCore     = "core"
	groupAdvanced = "advanced"
)

// globalOptions are the persistent flags shared by every command.
type globalOptions struct {
	// file is the path of the valise.toml file (--file).
	file string
}

func newRootCommand(deps dependencies) *cobra.Command {
	var (
		global globalOptions
		// shortcut holds the root --env flag, which runs init.
		shortcut initOptions
	)

	root := &cobra.Command{
		Use:   "valise",
		Short: "Pack your dev environment. Unpack it anywhere.",
		Long: `Pack your dev environment. Unpack it anywhere.

valise is an environment setup CLI. It captures, recreates and checks
development or server environments from a single valise.toml file.`,
		Example: `  valise check
  valise check -f path/to/valise.toml
  valise --env=node      # same as: valise init --env=node`,
		Version: version.String(),
		Args:    rootArgs,
		// Cobra only defaults this when it builds its own "unknown command"
		// error; rootArgs calls SuggestionsFor directly.
		SuggestionsMinimumDistance: 2,
		SilenceUsage:               true,
		SilenceErrors:              true,
		CompletionOptions:          cobra.CompletionOptions{DisableDefaultCmd: true},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("env") {
				return runInit(global.file, shortcut, deps, cmd.OutOrStdout(), cmd.ErrOrStderr())
			}
			for _, name := range []string{"yes", "force", "no-tui"} {
				if cmd.Flags().Changed(name) {
					return usageError(cmd, fmt.Errorf("--%s needs --env or a command", name))
				}
			}
			return cmd.Help()
		},
	}
	root.SetVersionTemplate("{{.Version}}\n")
	root.SetFlagErrorFunc(usageError)
	root.SetHelpCommand(newHelpCommand())

	root.PersistentFlags().StringVarP(&global.file, "file", "f", DefaultManifestFile, "path to the valise.toml file")
	root.Flags().StringSliceVar(&shortcut.envs, "env", nil, "shortcut for 'valise init --env': start from environment packages (e.g. node,python)")
	root.Flags().BoolVar(&shortcut.yes, "yes", false, "with --env, write the file without asking for confirmation")
	root.Flags().BoolVar(&shortcut.force, "force", false, "with --env, overwrite the file if it exists")
	root.Flags().BoolVar(&shortcut.noTUI, "no-tui", false, "with --env, ask with plain text instead of the interactive checklist")

	root.AddGroup(
		&cobra.Group{ID: groupCore, Title: "Core Commands:"},
		&cobra.Group{ID: groupAdvanced, Title: "Advanced Commands:"},
	)
	root.AddCommand(
		newInitCommand(&global, deps),
		newPackCommand(&global, deps),
		newUnpackCommand(&global, deps),
		newCheckCommand(&global, deps),
		newPlanCommand(&global, deps),
		newAddCommand(),
		newRemoveCommand(),
		newSearchCommand(deps),
		newEnvsCommand(deps),
		newDiffCommand(),
	)
	return root
}

// rootArgs rejects positional arguments of the root command, which can only
// be unknown subcommands, and suggests the closest command names.
func rootArgs(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return nil
	}
	msg := fmt.Sprintf("unknown command %q", args[0])
	if suggestions := cmd.SuggestionsFor(args[0]); len(suggestions) > 0 {
		msg += "; did you mean " + strings.Join(suggestions, " or ") + "?"
	}
	return usageError(cmd, errors.New(msg))
}

// newHelpCommand replaces Cobra's help command, which prints the root help
// and exits 0 for an unknown topic.
func newHelpCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "help [command]",
		Short: "Help about any command",
		Long:  "Help provides help for any command in the application.",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			target, rest, err := cmd.Root().Find(args)
			if err != nil || len(rest) > 0 {
				return usageError(cmd.Root(), fmt.Errorf("unknown help topic %q", strings.Join(args, " ")))
			}
			return target.Help()
		},
	}
}
