// Package cli implements the valise command line with Cobra. It is the
// adapter between the terminal and the domain: it parses arguments, calls the
// domain packages and turns their results into output and exit codes.
package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/pkgquery"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
	"github.com/valise-dev/valise-cli/internal/termsafe"
)

// Exit codes returned by Run.
const (
	// ExitOK means the command succeeded.
	ExitOK = 0
	// ExitError is a runtime or usage error.
	ExitError = 1
	// ExitInvalidManifest means the valise.toml file is invalid.
	ExitInvalidManifest = 2
	// ExitPlanErrors means the plan has errors: the file is valid, but
	// something in it cannot be installed on this machine.
	ExitPlanErrors = 3
)

// DefaultManifestFile is the manifest read when --file is not given.
const DefaultManifestFile = "valise.toml"

// Run executes the valise command line with args (without the program name),
// writing to stdout and stderr, and returns the process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	return execute(args, stdout, stderr, systemDependencies())
}

// execute is Run with the given dependencies.
func execute(args []string, stdout, stderr io.Writer, deps dependencies) int {
	root := newRootCommand(deps)
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	return report(root.Execute(), stderr)
}

// dependencies are what commands read from the machine rather than from the
// command line. Run uses the real ones; tests replace them so that results
// do not depend on the machine the tests run on.
type dependencies struct {
	// catalog loads the tool catalog.
	catalog func() (*catalog.Catalog, error)
	// platform detects the machine valise runs on.
	platform func() (platform.Platform, error)
	// packages returns what asks the package manager of a detected
	// machine which packages and versions it offers.
	packages func(platform.Platform) plan.Querier
}

// systemDependencies returns the embedded catalog, the detection of this
// machine and its package manager.
func systemDependencies() dependencies {
	return dependencies{
		catalog:  loadCatalog,
		platform: func() (platform.Platform, error) { return platform.Detect(platform.OSSystem{}) },
		packages: func(p platform.Platform) plan.Querier { return pkgquery.For(platform.OSSystem{}, p.PackageManager) },
	}
}

// failure is an error that knows the exit code of the process.
type failure struct {
	code int
	// err is printed as "valise: <err>". It is nil when the command has
	// already reported the problem itself.
	err error
	// hint, if any, is printed on its own line after the error.
	hint string
}

func (f *failure) Error() string {
	if f.err == nil {
		return fmt.Sprintf("exit status %d", f.code)
	}
	return f.err.Error()
}

func (f *failure) Unwrap() error { return f.err }

// usageError marks err as a mistake in how cmd was invoked.
func usageError(cmd *cobra.Command, err error) error {
	return &failure{
		code: ExitError,
		err:  err,
		hint: fmt.Sprintf("run '%s --help' for usage", cmd.CommandPath()),
	}
}

// usageArgs wraps an argument validator so that its errors are reported as
// usage errors.
func usageArgs(validate cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := validate(cmd, args); err != nil {
			return usageError(cmd, err)
		}
		return nil
	}
}

// lineWriter writes formatted output and keeps the first write error, so that
// a command can print several lines and check for failure once.
type lineWriter struct {
	w   io.Writer
	err error
}

func (lw *lineWriter) printf(format string, a ...any) {
	if lw.err != nil {
		return
	}
	if _, err := fmt.Fprintf(lw.w, format, a...); err != nil {
		lw.err = fmt.Errorf("write output: %w", err)
	}
}

// report prints err to stderr, once, and returns the matching exit code.
// A failure to write to stderr cannot be reported anywhere, so it is ignored;
// the exit code still tells what happened. Errors may echo user input
// (arguments, paths, file content), so non-printable characters are escaped.
func report(err error, stderr io.Writer) int {
	if err == nil {
		return ExitOK
	}
	errOut := &lineWriter{w: stderr}
	f, ok := errors.AsType[*failure](err)
	if !ok {
		errOut.printf("valise: %s\n", termsafe.Escape(err.Error()))
		return ExitError
	}
	if f.err == nil {
		return f.code
	}
	errOut.printf("valise: %s\n", termsafe.Escape(f.err.Error()))
	if f.hint != "" {
		errOut.printf("hint: %s\n", termsafe.Escape(f.hint))
	}
	return f.code
}
