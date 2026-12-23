//go:build unix

package platform

import (
	"io/fs"
	"os"
	"syscall"
)

// RootFS is the file system rooted at "/", for reading the configuration
// files of the user. Unlike os.DirFS("/"), Open never blocks on a FIFO or
// a device: it opens with O_NONBLOCK, so that the caller can check that
// what it opened is a regular file before reading it. Regular files
// ignore O_NONBLOCK.
type RootFS struct{}

// Open opens name, a path without its leading "/", read-only.
func (RootFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	path := "/" + name
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}

// Stat returns the file information of name, following symbolic links.
func (RootFS) Stat(name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrInvalid}
	}
	return os.Stat("/" + name)
}

// Lstat returns the file information of name without following a
// symbolic link: a link is described, not its target. With ReadLink it
// implements fs.ReadLinkFS.
func (RootFS) Lstat(name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "lstat", Path: name, Err: fs.ErrInvalid}
	}
	return os.Lstat("/" + name)
}

// ReadLink returns the target of the symbolic link name as written,
// without following it. Anything but a link is an error.
func (RootFS) ReadLink(name string) (string, error) {
	if !fs.ValidPath(name) {
		return "", &fs.PathError{Op: "readlink", Path: name, Err: fs.ErrInvalid}
	}
	return os.Readlink("/" + name)
}
