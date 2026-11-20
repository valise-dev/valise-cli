package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/catalogcheck"
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/manifest/tomlfile"
	"github.com/valise-dev/valise-cli/internal/platform"
	"github.com/valise-dev/valise-cli/internal/termsafe"
)

func newCheckCommand(global *globalOptions, deps dependencies) *cobra.Command {
	return &cobra.Command{
		Use:   "check",
		Short: "Report what is missing or different on this machine",
		Long: `Report what is missing or different on this machine.

For now check validates valise.toml and prints every problem as
"file:line:column: path: message". Comparing this machine with the file
arrives in a later version.

The tools are checked against the tool catalog: an unknown tool, "lts" on
a tool without LTS, a version prefix on a tool without versions or a
service on a tool without one are errors. A tool that cannot be installed
on this machine (not available with its package manager, a minor version
with brew, a repository without packages for this release, "system" for a
tool the distribution does not ship) is only a warning, since the file may
be meant for another machine. So is "latest" of a tool from its own
repository when that repository has no packages for this release: the
distribution's package is installed instead. If this machine
cannot be detected or is not supported, one warning says so (when the
file has tools) and those checks are skipped.

Exit status is 0 when the file is valid (warnings allowed), 2 when it is
invalid and 1 when it cannot be read or the catalog cannot be loaded.`,
		GroupID: groupCore,
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runCheck(global.file, deps, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
}

// runCheck validates the manifest at path, with its tools checked against
// the catalog and the platform of deps. Diagnostics go to stderr in the
// order the parser reports them, followed by a warning when the file has
// tools and the platform checks were skipped; the verdict goes to stdout when the file is valid and
// to stderr when it is not.
func runCheck(path string, deps dependencies, stdout, stderr io.Writer) error {
	c, err := deps.catalog()
	if err != nil {
		return err
	}
	target, platformErr := detectTarget(deps.platform)
	checker := catalogcheck.Checker{Catalog: c, Target: target}
	hasTools := false
	checkTools := func(m *manifest.Manifest) manifest.Issues {
		hasTools = len(m.Tools) > 0
		return checker.Check(m)
	}
	_, diags, err := tomlfile.Load(path, checkTools)
	if err != nil {
		return readFailure(path, err)
	}

	out, errOut := &lineWriter{w: stdout}, &lineWriter{w: stderr}
	for _, d := range diags {
		errOut.printf("%s\n", d)
	}
	if platformErr != nil && hasTools {
		errOut.printf("warning: cannot check tools against this platform: %s\n", termsafe.Escape(platformErr.Error()))
	}

	shown := termsafe.String(path)
	errs, warns := countBySeverity(diags, diagnosticSeverity)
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

// detectTarget returns the platform to resolve tools for, or an error
// saying why there is none: detection failed or valise does not support the
// machine.
func detectTarget(detect func() (platform.Platform, error)) (*catalog.Target, error) {
	p, err := detectSupported(detect)
	if err != nil {
		return nil, err
	}
	t := catalog.TargetOf(p)
	return &t, nil
}

// detectSupported returns the platform detected, or an error saying why
// there is none: detection failed or valise does not support the machine.
func detectSupported(detect func() (platform.Platform, error)) (platform.Platform, error) {
	p, err := detect()
	if err != nil {
		return platform.Platform{}, err
	}
	if ok, reason := p.Supported(); !ok {
		return platform.Platform{}, errors.New(reason)
	}
	return p, nil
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

// countBySeverity counts the errors and warnings of items, such as
// diagnostics or issues, whose severity is given by severity.
func countBySeverity[T any](items []T, severity func(T) manifest.Severity) (errs, warns int) {
	for _, item := range items {
		if severity(item) == manifest.Warning {
			warns++
		} else {
			errs++
		}
	}
	return errs, warns
}

func diagnosticSeverity(d tomlfile.Diagnostic) manifest.Severity { return d.Severity }

func issueSeverity(i manifest.Issue) manifest.Severity { return i.Severity }

// plural formats n followed by noun, adding an "s" unless n is 1.
func plural(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return strconv.Itoa(n) + " " + noun
}
