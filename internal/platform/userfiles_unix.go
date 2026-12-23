//go:build unix

package platform

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"syscall"
)

// readRegularFile reads the regular file at path, opened without
// following a symbolic link and without blocking, so that a FIFO or a
// device is refused instead of read.
func readRegularFile(path string) ([]byte, error) {
	f, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	defer func() {
		// Read-only: closing cannot lose data.
		_ = f.Close()
	}()
	return io.ReadAll(f)
}

// openRegular opens the regular file at path for reading, without
// following a symbolic link and without blocking. Anything but a regular
// file is an error wrapping errNotRegular.
func openRegular(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(fd), path)
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%s: %w", path, errNotRegular)
	}
	if err != nil {
		// Read-only: closing cannot lose data.
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// readDirNames returns the names of at most n entries of the directory at
// path, opened without following a symbolic link.
func readDirNames(path string, n int) ([]string, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	d := os.NewFile(uintptr(fd), path)
	defer func() {
		// Read-only: closing cannot lose data.
		_ = d.Close()
	}()
	names, err := d.Readdirnames(n)
	if errors.Is(err, io.EOF) {
		return nil, nil
	}
	return names, err
}

// chmodNoFollow sets the permission, setuid, setgid and sticky bits of
// the file at path to those of mode, through a descriptor opened without
// following a symbolic link and without blocking: O_DIRECTORY when
// mode.IsDir(), and then the file must be of the type of mode, a
// directory or a regular file. A link fails to open (ELOOP); a file of
// another type is an error wrapping errWrongType, left as it is.
func chmodNoFollow(path string, mode fs.FileMode) error {
	flags := syscall.O_RDONLY | syscall.O_NONBLOCK | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
	switch {
	case mode.IsDir():
		flags |= syscall.O_DIRECTORY
	case !mode.IsRegular():
		return fmt.Errorf("chmod %s: %w", path, errWrongType)
	}
	fd, err := syscall.Open(path, flags, 0)
	if err != nil {
		return &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(fd), path)
	defer func() {
		// Opened read-only: closing cannot lose data.
		_ = f.Close()
	}()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Mode().Type() != mode.Type() {
		return fmt.Errorf("chmod %s: %w", path, errWrongType)
	}
	// The file opened may not be the one the caller examined (the path
	// can change in between): change it only when it belongs to the
	// effective user and the new mode only removes bits, so that a file
	// put there never gets more permissions than it had.
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int64(st.Uid) != int64(os.Geteuid()) {
		return fmt.Errorf("chmod %s: %w", path, errNotOwned)
	}
	const bits = fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky
	if mode&bits&^(info.Mode()&bits) != 0 {
		return fmt.Errorf("chmod %s: %w", path, errWidens)
	}
	return f.Chmod(mode & bits)
}

// errNotOwned is returned when the mode of a file of another user is set.
var errNotOwned = errors.New("not owned by the effective user")

// errWidens is returned when a new mode would add permission bits.
var errWidens = errors.New("the new mode would add permission bits")

// errWrongType is returned when the mode of a file is set for a file of
// another type.
var errWrongType = errors.New("not a directory or regular file of the expected type")

// errNotRegular is returned when a file to read is not a regular file.
var errNotRegular = errors.New("not a regular file")
