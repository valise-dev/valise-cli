package platform

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
// commandTimeout.
func (OSSystem) Output(name string, args ...string) ([]byte, error) {
	if !filepath.IsAbs(name) {
		return nil, fmt.Errorf("run %q: program path must be absolute", name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // detection runs fixed programs with fixed arguments
	cmd.WaitDelay = commandWaitDelay
	return cmd.Output()
}
