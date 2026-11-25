//go:build linux && !(386 || amd64 || arm)

package platform

import "syscall"

// ioctlFlush is TCFLSH, which the syscall package defines on these
// architectures.
const ioctlFlush = syscall.TCFLSH
