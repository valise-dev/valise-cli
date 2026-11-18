package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/manifest/tomlfile"
	"github.com/valise-dev/valise-cli/internal/termsafe"
)

func newCheckCommand(global *globalOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "check",
		Short: "Report what is missing or different on this machine",
		Long: `Report what is missing or different on this machine.

For now check validates valise.toml and prints every problem as
"file:line:column: path: message". Comparing this machine with the file
arrives in a later version.

Exit status is 0 when the file is valid (warnings allowed), 2 when it is
invalid and 1 when it cannot be read.`,
		GroupID: groupCore,
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runCheck(global.file, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
}

// runCheck validates the manifest at path. Diagnostics go to stderr in the
// order the parser reports them; the verdict goes to stdout when the file is
// valid and to stderr when it is not.
func runCheck(path string, stdout, stderr io.Writer) error {
	_, diags, err := tomlfile.Load(path)
	if err != nil {
		return readFailure(path, err)
	}

	out, errOut := &lineWriter{w: stdout}, &lineWriter{w: stderr}
	for _, d := range diags {
		errOut.printf("%s\n", d)
	}

	shown := termsafe.String(path)
	errs, warns := countBySeverity(diags)
	if errs > 0 {
		errOut.printf("%s is invalid: %s, %s\n", shown, plural(errs, "error"), plural(warns, "warning"))
		// The exit code alone tells the file is invalid, even if stderr failed.
		return &failure{code: ExitInvalidManifest}
	}

	if warns > 0 {
		out.printf("%s is valid (%s)\n", shown, plural(warns, "warning"))
	} else {
		out.printf("%s is valid\n", shown)
	}
	out.printf("Comparing this machine with the file arrives in a later version.\n")
	return errors.Join(errOut.err, out.err)
}

// readFailure describes an I/O error reading the manifest at path.
func readFailure(path string, err error) error {
	reason := err
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		reason = pathErr.Err
	}
	f := &failure{
		code: ExitError,
		err:  fmt.Errorf("cannot read %s: %w", termsafe.String(path), reason),
	}
	if errors.Is(err, fs.ErrNotExist) {
		f.hint = "run 'valise init' to create one"
	}
	return f
}

func countBySeverity(diags tomlfile.Diagnostics) (errs, warns int) {
	for _, d := range diags {
		if d.Severity == manifest.Warning {
			warns++
		} else {
			errs++
		}
	}
	return errs, warns
}

// plural formats n followed by noun, adding an "s" unless n is 1.
func plural(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return strconv.Itoa(n) + " " + noun
}
