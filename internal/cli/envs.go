package cli

import (
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/valise-dev/valise-cli/internal/catalog"
)

func newEnvsCommand(deps dependencies) *cobra.Command {
	return &cobra.Command{
		Use:   "envs",
		Short: "List the available environment packages (node, python, ...)",
		Long: `List the available environment packages.

An environment package suggests the tools for one kind of project, in
groups such as the runtime or the databases. Once 'valise init' is
available, 'valise init --env=<id>' will start the wizard from its
suggestions.

envs lists every package of the built-in catalog, sorted by id.

Exit status is 0 when the list is printed, even if the catalog has no
environment packages (a note goes to stderr), and 1 on a usage error or
when the catalog cannot be loaded.`,
		Example: `  valise envs`,
		GroupID: groupAdvanced,
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := deps.catalog()
			if err != nil {
				return err
			}
			return runEnvs(c, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
}

// envLister lists the environment packages of a catalog.
type envLister interface {
	EnvIDs() []string
	Env(id string) (catalog.Env, bool)
}

// runEnvs prints the environment packages of the catalog as a table on
// stdout, sorted by id. When there is none, stdout stays empty and a note
// goes to stderr; that is not an error.
func runEnvs(c envLister, stdout, stderr io.Writer) error {
	ids := c.EnvIDs()
	if len(ids) == 0 {
		errOut := &lineWriter{w: stderr}
		errOut.printf("no environment packages in the catalog\n")
		return errOut.err
	}

	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	out := &lineWriter{w: tw}
	out.printf("ID\tTITLE\tDESCRIPTION\n")
	for _, id := range ids {
		if e, ok := c.Env(id); ok {
			out.printf("%s\t%s\t%s\n", e.ID, e.Title, e.Description)
		}
	}
	if out.err != nil {
		return out.err
	}
	// The table is buffered until Flush, which is where stdout fails.
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("write output: %w", err)
	}
	return nil
}
