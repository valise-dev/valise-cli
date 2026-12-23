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
	"syscall"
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
	// Getenv returns the value of the environment variable key of the
	// process, empty when it is not set.
	Getenv(key string) string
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
	return os.ReadFile(path) //nolint:gosec // reads fixed system paths, never user input: detection's files, and the /etc/apt files unpack wrote, read back to check them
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

// Getenv returns the value of the environment variable key with os.Getenv.
func (OSSystem) Getenv(key string) string {
	return os.Getenv(key)
}

// ReadDir lists the directory at path with os.ReadDir, sorted by name.
func (OSSystem) ReadDir(path string) ([]fs.DirEntry, error) {
	return os.ReadDir(path)
}

// Lstat describes the file at path with os.Lstat: a symbolic link is
// described, not followed.
func (OSSystem) Lstat(path string) (fs.FileInfo, error) {
	return os.Lstat(path)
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
// name is rejected so PATH is never searched. When ctx is done, the program
// gets SIGTERM, which sudo passes on to the program it runs, and Run still
// waits for it to finish: it is never killed, so that it can clean up.
// Only the program gets SIGTERM: when it is a shell, the programs it
// started may keep running after it ends. When the program exits with an
// error, the error is an *exec.ExitError; when it ends on its own with
// status 0, even after SIGTERM, the error is nil.
func (s OSSystem) Run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, name string, args ...string) error {
	return s.RunEnvDir(ctx, "", nil, stdin, stdout, stderr, name, args...)
}

// RunEnvDir runs the program at the absolute path name with args as Run
// does, in the directory dir, and with env, "KEY=value" entries, as its
// whole environment: nothing of the environment of valise is added. An
// empty dir runs it in the current directory of valise, and a nil env
// inherits the environment of valise, as Run; a dir that is not absolute
// is an error.
func (OSSystem) RunEnvDir(ctx context.Context, dir string, env []string, stdin io.Reader, stdout, stderr io.Writer, name string, args ...string) error {
	if !filepath.IsAbs(name) {
		return fmt.Errorf("run %q: program path must be absolute", name)
	}
	if dir != "" && !filepath.IsAbs(dir) {
		return fmt.Errorf("run %q: directory %q must be absolute", name, dir)
	}
	for _, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); !ok || k == "" {
			return fmt.Errorf("run %q: invalid environment entry %q", name, kv)
		}
	}
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // unpack runs programs resolved to absolute paths with arguments from the plan shown to the user, and the manifest hooks with the user's shell and -c after a separate confirmation
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	if env != nil {
		cmd.Env = env
	}
	cmd.Dir = dir
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	// After SIGTERM, os/exec reports the context error even when the
	// program handled the signal and exited with status 0: it did finish.
	if err != nil && ctx.Err() != nil && errors.Is(err, ctx.Err()) && cmd.ProcessState != nil && cmd.ProcessState.Success() {
		return nil
	}
	return err
}
