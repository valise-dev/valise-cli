package platform

import (
	"syscall"
	"unsafe"
)

// getTermios reads the terminal attributes of fd (TCGETS), which fails
// when fd is not a terminal.
func getTermios(fd uintptr) error {
	var t syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TCGETS, uintptr(unsafe.Pointer(&t))) //nolint:gosec // G103: ioctl needs the address of its argument; the conversion stays inside the syscall.Syscall call, as unsafe.Pointer rule 4 requires
	if errno != 0 {
		return errno
	}
	return nil
}

// flushInput discards the input pending on the terminal fd (TCFLSH with
// TCIFLUSH, as tcflush(fd, TCIFLUSH)).
func flushInput(fd uintptr) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, ioctlFlush, syscall.TCIFLUSH)
	if errno != 0 {
		return errno
	}
	return nil
}
