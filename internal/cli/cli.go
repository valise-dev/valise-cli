// Package cli implements the valise command line with Cobra. It is the
// adapter between the terminal and the domain: it parses arguments, calls the
// domain packages and turns their results into output and exit codes.
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"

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
// reading answers to confirmations from stdin, writing to stdout and stderr,
// and returns the process exit code. The programs unpack runs share the
// three streams.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return execute(args, stdout, stderr, systemDependencies(stdin))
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

	// The dependencies below are only used by unpack.

	// stdin is where confirmations are read from and what the programs
	// unpack runs read from.
	stdin io.Reader
	// interactive reports whether stdin is a terminal, so that a person can
	// answer confirmations.
	interactive func() bool
	// flushInput discards what was typed on the terminal of stdin and not
	// read yet, before a confirmation reads its answer. It is best effort.
	flushInput func()
	// euid returns the effective user id of the process.
	euid func() int
	// runner finds and runs the programs of unpack.
	runner commandRunner
	// getenv returns the value of an environment variable, empty when it
	// is not set.
	getenv func(key string) string
}

// commandRunner finds and runs programs on the machine. platform.OSSystem
// implements it.
type commandRunner interface {
	// LookPath searches for an executable named name in PATH and returns
	// its path.
	LookPath(name string) (string, error)
	// LookRootProgram returns the absolute path of the program name for
	// running it as root: only from the system directories, never PATH,
	// and only when it is owned by root and writable by root alone. The
	// error is a *platform.RootProgramNotFoundError when it is not there.
	LookRootProgram(name string) (string, error)
	// Run runs the program at the absolute path name with args, without a
	// shell, connected to stdin, stdout and stderr, and waits for it.
	Run(stdin io.Reader, stdout, stderr io.Writer, name string, args ...string) error
}

// systemDependencies returns the embedded catalog, the detection of this
// machine, its package manager and the process: stdin, user and
// environment.
func systemDependencies(stdin io.Reader) dependencies {
	return dependencies{
		catalog:     loadCatalog,
		platform:    func() (platform.Platform, error) { return platform.Detect(platform.OSSystem{}) },
		packages:    func(p platform.Platform) plan.Querier { return pkgquery.For(platform.OSSystem{}, p.PackageManager) },
		stdin:       stdin,
		interactive: func() bool { return isTerminal(stdin) },
		flushInput:  func() { flushTerminalInput(stdin) },
		euid:        os.Geteuid,
		runner:      platform.OSSystem{},
		getenv:      os.Getenv,
	}
}

// isTerminal reports whether r is a file open on a terminal. Pipes,
// regular files and other character devices, such as /dev/null, are not.
func isTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	return ok && platform.IsTerminal(f)
}

// flushTerminalInput discards what was typed on the terminal r and not read
// yet, so that a confirmation is not answered by keys pressed before it was
// asked. It does nothing when r is not a terminal.
func flushTerminalInput(r io.Reader) {
	if f, ok := r.(*os.File); ok && platform.IsTerminal(f) {
		// Best effort: when the flush fails, the pending input stays and the
		// confirmation reads it, as it would without the flush.
		_ = platform.FlushInput(f)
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
