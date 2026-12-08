package platform

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// UserFiles reads and changes the files of the user's own account, as the
// user, for the folders and the shell rc file that valise unpack writes
// without sudo. It implements userconf.Machine and userconf.Writer.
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
func (UserFiles) WriteFileAtomic(path string, data []byte, mode fs.FileMode) (err error) {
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
	if _, err := f.Write(data); err != nil {
		return fmt.Errorf("write %s: %w", tmp, err)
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
