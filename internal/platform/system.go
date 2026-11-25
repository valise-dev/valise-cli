package platform

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// System is the read-only view of the machine that detection needs.
type System interface {
	// GOOS returns the operating system, as runtime.GOOS.
	GOOS() string
	// GOARCH returns the architecture, as runtime.GOARCH.
	GOARCH() string
	// ReadFile returns the content of the file at path. A missing file is
	// reported with an error wrapping fs.ErrNotExist.
	ReadFile(path string) ([]byte, error)
	// LookPath searches for an executable named name in PATH and returns its
	// path. Any error means the executable was not found.
	LookPath(name string) (string, error)
	// Stat describes the file at path, following symbolic links.
	Stat(path string) (fs.FileInfo, error)
	// Output runs the program at the absolute path name with args, without a
	// shell, and returns its standard output. A relative name is rejected so
	// PATH is never searched.
	Output(name string, args ...string) ([]byte, error)
}

// commandTimeout bounds how long Output waits for a program.
const commandTimeout = 5 * time.Second

// commandWaitDelay bounds how long Output waits for the output pipes to close
// once the program was killed or exited, in case it left children holding
// them.
const commandWaitDelay = time.Second

// OSSystem is the System of the machine the process runs on.
type OSSystem struct{}

var _ System = OSSystem{}

// GOOS returns runtime.GOOS.
func (OSSystem) GOOS() string { return runtime.GOOS }

// GOARCH returns runtime.GOARCH.
func (OSSystem) GOARCH() string { return runtime.GOARCH }

// ReadFile reads the file at path with os.ReadFile.
func (OSSystem) ReadFile(path string) ([]byte, error) {
	return os.ReadFile(path) //nolint:gosec // detection reads fixed system paths, never user input
}

// LookPath searches PATH with exec.LookPath. Executables found relative to
// the current directory are rejected.
func (OSSystem) LookPath(name string) (string, error) {
	return exec.LookPath(name)
}

// Stat describes the file at path with os.Stat.
func (OSSystem) Stat(path string) (fs.FileInfo, error) {
	return os.Stat(path)
}

// Output runs the program at the absolute path name with args and a timeout of
// commandTimeout, in the environment of valise.
func (s OSSystem) Output(name string, args ...string) ([]byte, error) {
	return s.OutputWith(CommandOptions{}, name, args...)
}

// CommandOptions change how OutputWith runs a program. The zero value runs
// it like Output.
type CommandOptions struct {
	// Env are "KEY=value" entries added to the environment of valise,
	// replacing any variable of the same name. Nil inherits the
	// environment unchanged.
	Env []string
	// Timeout bounds how long the program may run; zero or less means
	// commandTimeout.
	Timeout time.Duration
}

// ErrTimeout is wrapped by the error of a program killed because it ran
// longer than its timeout.
var ErrTimeout = errors.New("timed out")

// OutputWith runs the program at the absolute path name with args, without
// a shell, as opts says, and returns its standard output. A relative name is
// rejected so PATH is never searched. When the program exits with an error,
// the error is an *exec.ExitError holding its standard error; when it runs
// out of time, the error wraps ErrTimeout.
func (OSSystem) OutputWith(opts CommandOptions, name string, args ...string) ([]byte, error) {
	if !filepath.IsAbs(name) {
		return nil, fmt.Errorf("run %q: program path must be absolute", name)
	}
	for _, kv := range opts.Env {
		if k, _, ok := strings.Cut(kv, "="); !ok || k == "" {
			return nil, fmt.Errorf("run %q: invalid environment entry %q", name, kv)
		}
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = commandTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // callers run fixed programs; arguments are validated catalog data
	cmd.WaitDelay = commandWaitDelay
	if opts.Env != nil {
		// exec keeps the last value of a duplicated variable, so opts.Env wins.
		cmd.Env = append(os.Environ(), opts.Env...)
	}
	out, err := cmd.Output()
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return out, fmt.Errorf("run %s: %w after %s", name, ErrTimeout, timeout)
	}
	return out, err
}

// Run runs the program at the absolute path name with args, without a shell
// and without a timeout, connected to stdin, stdout and stderr, and waits for
// it to finish. It is meant for programs that talk to the user, such as
// sudo asking for a password or apt-get showing its progress. A relative
// name is rejected so PATH is never searched. When the program exits with
// an error, the error is an *exec.ExitError.
func (OSSystem) Run(stdin io.Reader, stdout, stderr io.Writer, name string, args ...string) error {
	if !filepath.IsAbs(name) {
		return fmt.Errorf("run %q: program path must be absolute", name)
	}
	cmd := exec.Command(name, args...) //nolint:gosec // unpack runs programs resolved to absolute paths with arguments from the plan shown to the user, and the manifest hooks with the user's shell and -c after a separate confirmation
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}
