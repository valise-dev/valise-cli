//go:build linux || darwin

package platform

import (
	"fmt"
	"os"
)

// IsTerminal reports whether f is open on a terminal: the terminal
// attributes of its descriptor can be read. Pipes, regular files and other
// character devices, such as /dev/null, are not terminals.
func IsTerminal(f *os.File) bool {
	return withFd(f, getTermios) == nil
}

// FlushInput discards what was typed on the terminal f and not read yet,
// so that a question is answered only by what is typed after it is asked.
// It fails when f is not a terminal.
func FlushInput(f *os.File) error {
	return withFd(f, flushInput)
}

// withFd calls op with the descriptor of f, without changing its blocking
// mode as f.Fd would.
func withFd(f *os.File, op func(fd uintptr) error) error {
	conn, err := f.SyscallConn()
	if err != nil {
		return fmt.Errorf("%s: %w", f.Name(), err)
	}
	var opErr error
	if err := conn.Control(func(fd uintptr) { opErr = op(fd) }); err != nil {
		return fmt.Errorf("%s: %w", f.Name(), err)
	}
	if opErr != nil {
		return fmt.Errorf("%s: %w", f.Name(), opErr)
	}
	return nil
}
