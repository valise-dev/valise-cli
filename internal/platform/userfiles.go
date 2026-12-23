package platform

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// UserFiles reads and changes the files of the user's own account, as the
// user, for the folders, the shell rc file, the git configuration and the
// dotfiles that valise unpack writes without sudo. It implements
// userconf.Machine and userconf.Writer, and userconf.DotfilesMachine and
// userconf.DotfilesWriter.
type UserFiles struct{}

// Lstat describes the file at path with os.Lstat: a symbolic link is
// described, not followed.
func (UserFiles) Lstat(path string) (fs.FileInfo, error) {
	return os.Lstat(path)
}

// Readlink returns the destination of the symbolic link at path.
func (UserFiles) Readlink(path string) (string, error) {
	return os.Readlink(path)
}

// ReadFile returns the content of the regular file at path. It never
// follows a symbolic link at path and never blocks on a FIFO or a device:
// anything but a regular file is an error.
func (UserFiles) ReadFile(path string) ([]byte, error) {
	return readRegularFile(path)
}

// Owner returns the user id of the owner of the file described by info;
// ok is false on systems where it is not known.
func (UserFiles) Owner(info fs.FileInfo) (uid uint32, ok bool) {
	return fileOwner(info)
}

// MkdirAll creates the directory at path and the missing ones above it
// with os.MkdirAll.
func (UserFiles) MkdirAll(path string, mode fs.FileMode) error {
	return os.MkdirAll(path, mode)
}

// WriteFileAtomic replaces the file at path with data and mode: it writes
// a temporary file .<name>.valise-* in the same directory, sets its mode
// and, when path is a regular file, its group (best effort), flushes it to
// disk and renames it over path, then flushes the directory (best
// effort). Readers see the old file or the new one, never a part. The
// temporary file is removed when anything fails. Errors name the files,
// never the data.
func (UserFiles) WriteFileAtomic(path string, data []byte, mode fs.FileMode) error {
	return writeAtomic(path, mode, func(f *os.File) error {
		if _, err := f.Write(data); err != nil {
			return fmt.Errorf("write %s: %w", f.Name(), err)
		}
		return nil
	})
}

// CopyFileAtomic replaces the file at path with a copy of the regular file
// at src, with mode, as WriteFileAtomic does: the content is streamed, not
// read whole. src is opened without following a symbolic link and without
// blocking, so that anything but a regular file is refused; a file larger
// than maxSize bytes is an error and nothing is written.
func (UserFiles) CopyFileAtomic(src, path string, mode fs.FileMode, maxSize int64) error {
	in, err := openRegular(src)
	if err != nil {
		return err
	}
	defer func() {
		// Read-only: closing cannot lose data.
		_ = in.Close()
	}()
	return writeAtomic(path, mode, func(f *os.File) error {
		n, err := io.Copy(f, io.LimitReader(in, maxSize+1))
		switch {
		case err != nil:
			return fmt.Errorf("copy %s to %s: %w", src, f.Name(), err)
		case n > maxSize:
			return fmt.Errorf("%s is larger than %d bytes", src, maxSize)
		}
		return nil
	})
}

// writeAtomic replaces the file at path with the temporary file fill
// writes, as WriteFileAtomic describes.
func writeAtomic(path string, mode fs.FileMode, fill func(*os.File) error) (err error) {
	dir, base := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	f, err := os.CreateTemp(dir, "."+base+".valise-*")
	if err != nil {
		return fmt.Errorf("create a temporary file next to %s: %w", path, err)
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			// Best effort: the error being returned matters more.
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()
	if err := fill(f); err != nil {
		return err
	}
	if err := f.Chmod(mode); err != nil {
		return fmt.Errorf("set the mode of %s: %w", tmp, err)
	}
	if old, err := os.Lstat(path); err == nil && old.Mode().IsRegular() {
		if gid, ok := fileGroup(old); ok {
			// Best effort: a group the user is not in cannot be kept.
			_ = f.Chown(-1, int(gid))
		}
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("flush %s: %w", tmp, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	syncDir(dir)
	return nil
}

// tempTries is how many temporary names Symlink tries before it gives up.
const tempTries = 16

// Symlink makes the file at path a symbolic link to target in one step:
// it creates the link under a temporary name .<name>.valise-* in the same
// directory and renames it over path, then flushes the directory (best
// effort). Whatever was at path is replaced, but a directory: renaming
// over one fails, and the temporary link is removed.
func (UserFiles) Symlink(target, path string) error {
	dir, base := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	for range tempTries {
		tmp := filepath.Join(dir, "."+base+".valise-"+rand.Text()[:12])
		err := os.Symlink(target, tmp)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("create a temporary link next to %s: %w", path, err)
		}
		if err := os.Rename(tmp, path); err != nil {
			// Best effort: the error of the rename matters more.
			_ = os.Remove(tmp)
			return err
		}
		syncDir(dir)
		return nil
	}
	return fmt.Errorf("create a temporary link next to %s: %d names tried, all taken", path, tempTries)
}

// Rename moves the file at oldpath to newpath with os.Rename, in one step
// and on the same file system only, then flushes both directories (best
// effort). A file at newpath is replaced: the caller checks there is none.
func (UserFiles) Rename(oldpath, newpath string) error {
	if err := os.Rename(oldpath, newpath); err != nil {
		return err
	}
	syncDir(filepath.Dir(newpath))
	if d := filepath.Dir(oldpath); d != filepath.Dir(newpath) {
		syncDir(d)
	}
	return nil
}

// MkdirTemp creates a new directory in dir, named after pattern as
// os.MkdirTemp does, with mode 0700, and returns its path.
func (UserFiles) MkdirTemp(dir, pattern string) (string, error) {
	return os.MkdirTemp(dir, pattern)
}

// RemoveAll removes the file or directory tree at path with os.RemoveAll,
// which does not follow symbolic links; a missing path is no error.
func (UserFiles) RemoveAll(path string) error {
	return os.RemoveAll(path)
}

// Chmod sets the permission bits of the file at path, and its setuid,
// setgid and sticky bits, to those of mode. The file is opened without
// following a symbolic link and without blocking, as a directory when
// mode.IsDir() and else as a regular file, and its mode is changed
// through that descriptor: a link, or a file of another type, is an
// error and is not changed. It only removes bits, and only from a file
// of the effective user: a mode that would add a bit, or a file of
// another user, is an error and the file is not changed.
func (UserFiles) Chmod(path string, mode fs.FileMode) error {
	return chmodNoFollow(path, mode)
}

// ReadDir returns the names of at most n entries of the directory at
// path, in the order of the directory. A symbolic link at path is not
// followed: it is an error.
func (UserFiles) ReadDir(path string, n int) ([]string, error) {
	return readDirNames(path, n)
}

// syncDir flushes the directory dir to disk, so that a rename in it
// survives a crash. It is best effort: not every system or file system
// supports it.
func syncDir(dir string) {
	d, err := os.Open(dir) //nolint:gosec // dir is the directory of the file unpack writes, chosen by its plan
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}
