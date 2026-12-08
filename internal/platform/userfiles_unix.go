//go:build unix

package platform

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

// readRegularFile reads the regular file at path, opened without
// following a symbolic link and without blocking, so that a FIFO or a
// device is refused instead of read.
func readRegularFile(path string) ([]byte, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(fd), path)
	defer func() {
		// Read-only: closing cannot lose data.
		_ = f.Close()
	}()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: %w", path, errNotRegular)
	}
	return io.ReadAll(f)
}

// errNotRegular is returned when a file to read is not a regular file.
var errNotRegular = errors.New("not a regular file")
