package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/catalogcheck"
	"github.com/valise-dev/valise-cli/internal/manifest/tomlfile"
	"github.com/valise-dev/valise-cli/internal/platform"
	"github.com/valise-dev/valise-cli/internal/shellquote"
	"github.com/valise-dev/valise-cli/internal/starter"
	"github.com/valise-dev/valise-cli/internal/termsafe"
	"github.com/valise-dev/valise-cli/internal/version"
)

// initOptions are the options of valise init. Both `valise init` and the root
// --env shortcut fill one and pass it to runInit.
type initOptions struct {
	// envs are the environment package ids to start from (--env).
	envs []string
	// yes writes the file without asking (--yes).
	yes bool
	// force overwrites an existing file (--force).
	force bool
}

func newInitCommand(global *globalOptions, deps dependencies) *cobra.Command {
	var opts initOptions
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Create a valise.toml from environment packages",
		Long: `Create a valise.toml from environment packages.

init writes the tools that one or more environment packages recommend
('valise envs' lists the packages), and git. It installs nothing: 'valise
plan' shows what the file would install, and 'valise unpack' installs it.
To capture the tools this machine has already, use 'valise pack' instead.

Each tool is written with the default version of the catalog, "latest"
or "system". A tool that the package manager of this machine does not
have, such as build-essential on Fedora, is left out and listed, since
'valise unpack' would refuse the file; on a system valise does not
support or cannot detect, every tool is written. No service is enabled.
The packages used are recorded in [envs].

Before writing, init shows the tools and those the packages also suggest
but it leaves out, then asks "Write <file>?", or "Replace <file>?" when
the file exists. Without a terminal it needs --yes. An existing file is
only replaced with --force; a symbolic link is never written through.
-f - prints the file instead of writing it.

Exit status is 0 when the file was written or printed, or the
confirmation declined, and 1 on any error, such as an unknown environment
package or an existing file without --force.`,
		Example: `  valise init --env=node
  valise init --env=node,python -f team.toml
  valise --env=node                 # the same as the first one
  valise init --env=go --yes        # in a script
  valise init --env=node -f -       # print it`,
		GroupID: groupCore,
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runInit(global.file, opts, deps, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().StringSliceVar(&opts.envs, "env", nil, "environment packages to start from (e.g. node,python)")
	cmd.Flags().BoolVar(&opts.yes, "yes", false, "write the file without asking for confirmation")
	cmd.Flags().BoolVar(&opts.force, "force", false, "overwrite the file if it exists")
	return cmd
}

// runInit creates a valise.toml at path, or prints it to stdout, with the
// default tools of the environment packages opts.envs.
func runInit(path string, opts initOptions, deps dependencies, stdout, stderr io.Writer) error {
	c, err := deps.catalog()
	if err != nil {
		return err
	}
	envs := make([]string, 0, len(opts.envs))
	for _, id := range opts.envs {
		if id = strings.TrimSpace(id); id != "" {
			envs = append(envs, id)
		}
	}
	if len(envs) == 0 {
		return &failure{
			code: ExitError,
			err:  errors.New("no environment package given; nothing was written"),
			hint: "pass one or more with --env: " + strings.Join(c.EnvIDs(), ", "),
		}
	}
	choices, err := starter.Choices(c, envs)
	if err != nil {
		return &failure{code: ExitError, err: err,
			hint: "nothing was written; run 'valise envs' to list the environment packages"}
	}
	toStdout := path == stdoutFile
	if !toStdout {
		if err := checkDestination(path, opts.force); err != nil {
			return err
		}
	}

	choices, unavailable := availableHere(c, choices, deps.platform)
	var selected []string
	for _, choice := range choices {
		if choice.Default {
			selected = append(selected, choice.ID)
		}
	}
	data, err := encodeStarter(c, envs, selected, deps.now)
	if err != nil {
		return err
	}

	out, errOut := &lineWriter{w: stdout}, &lineWriter{w: stderr}
	if toStdout {
		printStarter(errOut, choices, unavailable)
		if _, err := stdout.Write(data); err != nil {
			return fmt.Errorf("write output: %w", err)
		}
		return errOut.err
	}
	printStarter(out, choices, unavailable)
	return confirmStarter(path, data, opts, deps, out)
}

// availableHere splits choices into the tools the package manager of this
// machine has and those it does not. When the machine is not supported,
// the file can only be meant for another one: every tool is available.
func availableHere(c *catalog.Catalog, choices []starter.Choice, detect func() (platform.Platform, error)) (available, unavailable []starter.Choice) {
	p, err := detectSupported(detect)
	if err != nil {
		return choices, nil
	}
	target := catalog.TargetOf(p)
	for _, choice := range choices {
		if _, err := c.Resolve(choice.ID, catalog.Request{}, target); errors.Is(err, catalog.ErrUnavailable) {
			unavailable = append(unavailable, choice)
			continue
		}
		available = append(available, choice)
	}
	return available, unavailable
}

// encodeStarter returns the content of the valise.toml with the tools ids,
// after checking it as check does, whatever the machine: a file init
// writes must load without errors.
func encodeStarter(c *catalog.Catalog, envs, ids []string, now func() time.Time) ([]byte, error) {
	if now == nil {
		now = time.Now
	}
	header := []string{fmt.Sprintf("Generated by valise init %s on %s.", version.Version, now().Format(time.DateOnly))}
	data, err := tomlfile.Encode(starter.Manifest(c, envs, ids), header)
	if err != nil {
		return nil, fmt.Errorf("internal error: %w; nothing was written", err)
	}
	if _, diags := tomlfile.Decode("valise.toml", data, catalogcheck.Checker{Catalog: c}.Check); diags.HasErrors() {
		return nil, fmt.Errorf("internal error: the file init generated is invalid (%s); nothing was written", diags[0])
	}
	return data, nil
}

// printStarter shows the tools written, those only suggested and those
// not available on this machine.
func printStarter(out *lineWriter, choices, unavailable []starter.Choice) {
	var optional []starter.Choice
	out.printf("Tools:\n")
	for _, choice := range choices {
		if choice.Default {
			out.printf("  %s\n", choiceLine(choice))
		} else {
			optional = append(optional, choice)
		}
	}
	for _, list := range []struct {
		title   string
		choices []starter.Choice
	}{
		{"Also suggested, not included (add them to [tools])", optional},
		{"Left out, not available with the package manager of this machine", unavailable},
	} {
		if len(list.choices) == 0 {
			continue
		}
		out.printf("\n%s:\n", list.title)
		for _, choice := range list.choices {
			out.printf("  %s\n", choiceLine(choice))
		}
	}
}

// choiceLine is a tool with its group and note: "redis  Databases".
func choiceLine(choice starter.Choice) string {
	line := fmt.Sprintf("%-16s %s", choice.ID, choice.Group)
	if choice.Note != "" {
		line += ": " + choice.Note
	}
	return line
}

// confirmStarter asks whether to write data to path, unless opts.yes, and
// writes it.
func confirmStarter(path string, data []byte, opts initOptions, deps dependencies, out *lineWriter) error {
	shown := termsafe.String(path)
	if !opts.yes {
		if !deps.interactive() {
			return &failure{
				code: ExitError,
				err:  errors.New("cannot ask for confirmation: standard input is not a terminal; nothing was written"),
				hint: "run 'valise init' with --yes to write the file without asking, or with -f - to print it",
			}
		}
		verb := "Write"
		if _, err := os.Lstat(path); err == nil {
			// checkDestination let it through because of --force.
			verb = "Replace"
		}
		ok, err := confirmLine(out, deps, fmt.Sprintf("%s %s?", verb, shown))
		if err != nil {
			return err
		}
		if !ok {
			out.printf("Cancelled. Nothing was written.\n")
			return out.err
		}
	}
	// Never write a file whose content could not be shown.
	if out.err != nil {
		return out.err
	}
	if err := writeManifestFile(path, data, opts.force, deps.signals); err != nil {
		return err
	}
	file := fileFlag(path)
	out.printf("\nWrote %s. Edit it to your needs, then see what it would install:\n\n  valise plan%s\n\n"+
		"and install it:\n\n  valise unpack%s\n", shown, file, file)
	return out.err
}

// fileFlag is the -f flag for path in a command the user may copy to a
// shell: quoted, empty for the default file, and a placeholder for a path
// that cannot be shown as it is.
func fileFlag(path string) string {
	if path == DefaultManifestFile {
		return ""
	}
	quoted, err := shellquote.Quote(path)
	if err != nil || termsafe.Escape(quoted) != quoted {
		return " -f FILE"
	}
	return " -f " + quoted
}
