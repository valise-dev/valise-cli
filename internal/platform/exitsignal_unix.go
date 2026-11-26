//go:build linux || darwin

package platform

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// ExitSignal returns the signal that ended the program whose error err
// was returned by OSSystem.Run, such as os.Interrupt when Ctrl-C stopped
// it. ok is false when the program was not ended by a signal.
func ExitSignal(err error) (sig os.Signal, ok bool) {
	exitErr, isExit := errors.AsType[*exec.ExitError](err)
	if !isExit {
		return nil, false
	}
	status, isStatus := exitErr.Sys().(syscall.WaitStatus)
	if !isStatus || !status.Signaled() {
		return nil, false
	}
	return status.Signal(), true
}
