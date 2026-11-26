package platform

import (
	"syscall"
	"unsafe"
)

// flushRead is FREAD of sys/fcntl.h: TIOCFLUSH discards the input queue.
const flushRead int32 = 1

// getTermios reads the terminal attributes of fd (TIOCGETA), which fails
// when fd is not a terminal.
func getTermios(fd uintptr) error {
	var t syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCGETA, uintptr(unsafe.Pointer(&t))) //nolint:gosec // G103: ioctl needs the address of its argument; the conversion stays inside the syscall.Syscall call, as unsafe.Pointer rule 4 requires
	if errno != 0 {
		return errno
	}
	return nil
}

// flushInput discards the input pending on the terminal fd (TIOCFLUSH with
// FREAD, as tcflush(fd, TCIFLUSH)).
func flushInput(fd uintptr) error {
	which := flushRead
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCFLUSH, uintptr(unsafe.Pointer(&which))) //nolint:gosec // G103: ioctl needs the address of its argument; the conversion stays inside the syscall.Syscall call, as unsafe.Pointer rule 4 requires
	if errno != 0 {
		return errno
	}
	return nil
}
