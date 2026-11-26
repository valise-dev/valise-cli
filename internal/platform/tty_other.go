//go:build !linux && !darwin

package platform

import (
	"errors"
	"os"
)

// IsTerminal reports false: valise does not detect terminals on this
// operating system, so it never asks questions on it.
func IsTerminal(*os.File) bool { return false }

// FlushInput is not supported on this operating system.
func FlushInput(*os.File) error { return errors.ErrUnsupported }
