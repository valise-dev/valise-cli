package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	catalogdata "github.com/valise-dev/valise-cli/catalog"
	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/catalog/catalogfile"
)

func newSearchCommand() *cobra.Command {
	var category string
	cmd := &cobra.Command{
		Use:   "search [text]",
		Short: "Search the tool catalog",
		Long: `Search the tool catalog.

search lists the tools whose id, name, description or category contain
the text, ignoring case, sorted by id. --category keeps only the tools of
one category; without text it lists the whole category.

Exit status is 0 when the search runs, even if nothing matches (a note
goes to stderr), and 1 on a usage error or when the catalog cannot be
loaded.`,
		Example: `  valise search node
  valise search "version control"
  valise search --category database
  valise search --category runtime python`,
		GroupID: groupAdvanced,
		Args:    usageArgs(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			q, err := searchQuery(args, category)
			if err != nil {
				return usageError(cmd, err)
			}
			c, err := catalogfile.Load(catalogdata.FS())
			if err != nil {
				return fmt.Errorf("load the tool catalog: %w", err)
			}
			return runSearch(c, q, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().StringVar(&category, "category", "", "only list tools of this category: "+categoryList())
	return cmd
}

// searchQuery builds the query from the arguments and the --category flag.
// It needs a non-blank text, a category or both, and the category must
// exist.
func searchQuery(args []string, category string) (catalog.Query, error) {
	q := catalog.Query{Category: catalog.Category(category)}
	if len(args) > 0 {
		q.Text = strings.TrimSpace(args[0])
	}
	if q.Text == "" && q.Category == "" {
		return q, errors.New("give a text to search for or --category")
	}
	if q.Category != "" && !q.Category.Valid() {
		return q, fmt.Errorf("unknown category %q; use one of: %s", category, categoryList())
	}
	return q, nil
}

// categoryList returns the tool categories separated by commas, in catalog
// order.
func categoryList() string {
	categories := catalog.Categories()
	names := make([]string, len(categories))
	for i, c := range categories {
		names[i] = string(c)
	}
	return strings.Join(names, ", ")
}

// toolSearcher finds tools in a catalog.
type toolSearcher interface {
	Search(q catalog.Query) []catalog.Tool
}

// runSearch prints the tools of the catalog selected by q as a table on
// stdout. When nothing matches, stdout stays empty and a note goes to
// stderr; that is not an error.
func runSearch(c toolSearcher, q catalog.Query, stdout, stderr io.Writer) error {
	tools := c.Search(q)
	if len(tools) == 0 {
		errOut := &lineWriter{w: stderr}
		errOut.printf("%s\n", noMatchMessage(q))
		return errOut.err
	}

	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	out := &lineWriter{w: tw}
	out.printf("ID\tCATEGORY\tDESCRIPTION\n")
	for _, t := range tools {
		out.printf("%s\t%s\t%s\n", t.ID, t.Category, t.Description)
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

// noMatchMessage tells that no tool matches q.
func noMatchMessage(q catalog.Query) string {
	switch {
	case q.Category == "":
		return fmt.Sprintf("no tools match %q", q.Text)
	case q.Text == "":
		return fmt.Sprintf("no tools in category %s", q.Category)
	default:
		return fmt.Sprintf("no tools match %q in category %s", q.Text, q.Category)
	}
}
