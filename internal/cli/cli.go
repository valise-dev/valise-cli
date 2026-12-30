// Package cli implements the valise command line with Cobra. It is the
// adapter between the terminal and the domain: it parses arguments, calls the
// domain packages and turns their results into output and exit codes.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"os/user"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/fetch"
	"github.com/valise-dev/valise-cli/internal/machinecheck"
	"github.com/valise-dev/valise-cli/internal/packing"
	"github.com/valise-dev/valise-cli/internal/pkgquery"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
	"github.com/valise-dev/valise-cli/internal/termsafe"
	"github.com/valise-dev/valise-cli/internal/userconf"
	"github.com/valise-dev/valise-cli/internal/version"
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
	// ExitMachineDiffers means check found this machine different from
	// the valid valise.toml file: a tool missing or with another version,
	// or a service not enabled or not running.
	ExitMachineDiffers = 4
	// ExitInterrupted means unpack stopped on SIGINT (Ctrl-C): 128 + 2,
	// as a shell reports it.
	ExitInterrupted = 130
	// ExitTerminated means unpack stopped on SIGTERM: 128 + 15.
	ExitTerminated = 143
	// ExitHangup means unpack stopped on SIGHUP while it read a secret:
	// 128 + 1.
	ExitHangup = 129
	// ExitQuit means unpack stopped on SIGQUIT while it read a secret:
	// 128 + 3.
	ExitQuit = 131
)

// DefaultManifestFile is the manifest read when --file is not given.
const DefaultManifestFile = "valise.toml"

// Run executes the valise command line with args (without the program name),
// reading answers to confirmations from stdin, writing to stdout and stderr,
// and returns the process exit code. The programs unpack runs share the
// three streams.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return execute(args, stdout, stderr, systemDependencies(stdin, stdout))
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
	// machine returns what reads the installed packages, the services and
	// PATH of a detected machine, for check; plan and unpack read with it
	// what is installed already, to leave it out. nil makes them take
	// nothing as installed.
	machine func(platform.Platform) machinecheck.Machine
	// chosen returns what tells, for plan and unpack, the packages the user
	// chose from the ones installed as dependencies; nil, or returning nil,
	// when every installed package counts.
	chosen func(platform.Platform) machinecheck.ChosenReader
	// packer returns what reads the packages installed explicitly and the
	// services of a detected machine, for pack.
	packer func(platform.Platform) packing.Machine
	// now returns the current time, written in the header of the file
	// pack writes and in the names of the backups unpack makes. nil means
	// time.Now.
	now func() time.Time
	// userFiles is the file system, rooted at "/", that pack reads the git
	// configuration and dotfiles repository of the user from. nil reads
	// none.
	userFiles fs.FS
	// reviewer asks the questions of pack and init with an interactive
	// checklist. nil when stdin and stdout are not both terminals: both
	// then use plain text.
	reviewer packReviewer

	// The dependencies below are only used by unpack, and stdin,
	// interactive and flushInput also by pack.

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
	// userName returns the name of the user running valise, empty when it
	// is not known. pack --redact leaves out the env values that hold it.
	userName func() string
	// fetcher downloads the signing keys of third-party repositories.
	fetcher keyFetcher
	// files reads back the files unpack wrote as root, to check them.
	files fileReader
	// locales reads the locales of the machine, /etc/locale.gen and
	// SUPPORTED, for the locales of [env_vars] in plan, unpack and check.
	// nil plans and checks no locale.
	locales plan.LocaleMachine
	// signals starts delivering SIGINT and SIGTERM to the channel it
	// returns, instead of ending the process, until stop is called. nil
	// means no signal is ever delivered.
	signals func() (ch <-chan os.Signal, stop func())

	// The dependencies below are used by plan and unpack for [folders]
	// and [env_vars], with getenv (HOME, SHELL, ZDOTDIR,
	// XDG_CONFIG_HOME), userName and euid.

	// userMachine reads the files of the user's account: the dotfiles
	// tree, the folders, the shell rc file and the git configuration.
	userMachine userconf.DotfilesMachine
	// userWriter places the dotfiles, creates the folders and writes the
	// rc file and the git configuration, as the user.
	userWriter userconf.DotfilesWriter
	// environ returns the environment of valise, as os.Environ, which the
	// git that clones the dotfiles gets without its GIT_ variables. nil
	// gives it an environment of its own variables only.
	environ func() []string
	// hostname returns the name of this machine, for {{ host.name }}.
	hostname func() (string, error)
	// saveTerminal saves the state of the terminal of stdin before a
	// secret is read and returns what puts it back, for when a signal ends
	// the wait for the secret.
	saveTerminal func() (restore func(), err error)
	// readSecret reads one line from the terminal of stdin without
	// echoing it, for the secrets of env_vars. It blocks until the line
	// is complete.
	readSecret func() (string, error)
	// quitSignals delivers SIGQUIT and SIGHUP, like signals, while a
	// secret is read. nil means none is delivered.
	quitSignals func() (ch <-chan os.Signal, stop func())
}

// currentTime returns the current time from now, else time.Now.
func (d dependencies) currentTime() time.Time {
	if d.now != nil {
		return d.now()
	}
	return time.Now()
}

// keyFetcher downloads a file over HTTPS. fetch.Client implements it.
type keyFetcher interface {
	// Get returns the content of the https URL url.
	Get(ctx context.Context, url string) ([]byte, error)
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
	// shell, connected to stdin, stdout and stderr, and waits for it. When
	// ctx is done, the program gets SIGTERM and Run still waits for it; a
	// program that then exits with status 0 is no error.
	Run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, name string, args ...string) error
	// RunEnvDir runs the program as Run does, in the absolute directory
	// dir (the current one when empty), with env as its whole environment
	// (nil inherits the environment of valise).
	RunEnvDir(ctx context.Context, dir string, env []string, stdin io.Reader, stdout, stderr io.Writer, name string, args ...string) error
}

// fileReader reads files of the machine. platform.OSSystem implements it.
type fileReader interface {
	// Lstat describes the file at path without following a symbolic link.
	Lstat(path string) (fs.FileInfo, error)
	// Stat describes the file at path, following symbolic links.
	Stat(path string) (fs.FileInfo, error)
	// ReadFile returns the content of the file at path.
	ReadFile(path string) ([]byte, error)
}

// systemDependencies returns the embedded catalog, the detection of this
// machine, its package manager, what is installed on it and the process:
// stdin, stdout, user and environment.
func systemDependencies(stdin io.Reader, stdout io.Writer) dependencies {
	deps := dependencies{
		catalog:  loadCatalog,
		platform: func() (platform.Platform, error) { return platform.Detect(platform.OSSystem{}) },
		packages: func(p platform.Platform) plan.Querier { return pkgquery.For(platform.OSSystem{}, p) },
		machine: func(p platform.Platform) machinecheck.Machine {
			return pkgquery.MachineFor(platform.OSSystem{}, p)
		},
		chosen: func(p platform.Platform) machinecheck.ChosenReader {
			return pkgquery.ChosenFor(platform.OSSystem{}, p)
		},
		packer: func(p platform.Platform) packing.Machine {
			return pkgquery.PackerFor(platform.OSSystem{}, p)
		},
		now:         time.Now,
		userFiles:   platform.RootFS{},
		reviewer:    terminalReviewerFor(stdin, stdout, platform.IsTerminal, os.Getenv, notifySignals),
		stdin:       stdin,
		interactive: func() bool { return isTerminal(stdin) },
		flushInput:  func() { flushTerminalInput(stdin) },
		euid:        os.Geteuid,
		runner:      platform.OSSystem{},
		getenv:      os.Getenv,
		userName:    currentUserName,
		fetcher:     fetch.New(fetch.Options{UserAgent: "valise/" + version.Version}),
		files:       platform.OSSystem{},
		locales:     platform.OSSystem{},
		signals:     notifySignals,
		userMachine: platform.UserFiles{},
		userWriter:  platform.UserFiles{},
		environ:     os.Environ,
		hostname:    os.Hostname,
	}
	deps.saveTerminal, deps.readSecret = secretTerminal(stdin)
	deps.quitSignals = notifyQuitSignals
	return deps
}

// currentUserName returns the name of the user running valise, from the
// user database (os/user reads /etc/passwd without cgo; no program is
// run), else $USER, else empty.
func currentUserName() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return os.Getenv("USER")
}

// notifySignals delivers SIGINT and SIGTERM to the returned channel until
// stop is called, so that unpack can print what it did and drop the sudo
// credentials before it exits. The programs it runs in the foreground
// still get Ctrl-C from the terminal themselves; unpack passes SIGTERM on
// to them.
func notifySignals() (ch <-chan os.Signal, stop func()) {
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)
	return c, func() { signal.Stop(c) }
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
