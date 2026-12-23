package userconf

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path"
	"time"

	"github.com/valise-dev/valise-cli/internal/dotfiles"
	"github.com/valise-dev/valise-cli/internal/manifest"
)

// Overlay returns a Machine that reads m as it will be once the items of d
// are applied, so that [env_vars] and [git] are planned against the rc
// file and the git configuration the dotfiles place: in symlink mode a
// target reads as a symbolic link to its tree entry, in copy mode as a
// regular file of the user with the content of the tree file; the
// directories unpack creates for them read as directories of the user.
// Everything else, the tree itself included, is read from m. With no item
// to write (nil d, a clone not made yet), it returns m.
func (d *Dotfiles) Overlay(m Machine, uid int) Machine {
	if !d.Changes() || d.Clone != nil {
		return m
	}
	o := &overlay{Machine: m, uid: uid, files: map[string]DotfileItem{}, dirs: map[string]bool{}}
	o.copying = d.Mode == manifest.DotfilesCopy
	for _, it := range d.Items {
		if !writes(it.State) {
			continue
		}
		o.files[it.Write] = it
		for dir := path.Dir(it.Write); dir != d.Home && under(d.Home, dir) && !o.dirs[dir]; dir = path.Dir(dir) {
			if _, err := m.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
				break
			}
			o.dirs[dir] = true
		}
	}
	return o
}

// overlay is the Machine of Dotfiles.Overlay.
type overlay struct {
	Machine
	uid     int
	copying bool
	// files are the items written, by the path written.
	files map[string]DotfileItem
	// dirs are the directories created for them.
	dirs map[string]bool
}

// placedInfo describes a file of the overlay: a link, a copy or a
// directory unpack creates.
type placedInfo struct {
	name string
	mode fs.FileMode
	size int64
}

func (i placedInfo) Name() string      { return i.name }
func (i placedInfo) Size() int64       { return i.size }
func (i placedInfo) Mode() fs.FileMode { return i.mode }
func (placedInfo) ModTime() time.Time  { return time.Time{} }
func (i placedInfo) IsDir() bool       { return i.mode.IsDir() }
func (placedInfo) Sys() any            { return nil }

func (o *overlay) Lstat(p string) (fs.FileInfo, error) {
	if it, ok := o.files[p]; ok {
		if o.copying {
			return placedInfo{name: path.Base(p), mode: it.Mode, size: it.Size}, nil
		}
		return placedInfo{name: path.Base(p), mode: fs.ModeSymlink | 0o777, size: int64(len(it.Path))}, nil
	}
	if o.dirs[p] {
		return placedInfo{name: path.Base(p), mode: fs.ModeDir | dotfiles.DirMode}, nil
	}
	return o.Machine.Lstat(p)
}

func (o *overlay) Readlink(p string) (string, error) {
	if it, ok := o.files[p]; ok {
		if o.copying {
			return "", &fs.PathError{Op: "readlink", Path: p, Err: fs.ErrInvalid}
		}
		return it.Path, nil
	}
	if o.dirs[p] {
		return "", &fs.PathError{Op: "readlink", Path: p, Err: fs.ErrInvalid}
	}
	return o.Machine.Readlink(p)
}

func (o *overlay) ReadFile(p string) ([]byte, error) {
	if it, ok := o.files[p]; ok {
		if o.copying {
			return o.Machine.ReadFile(it.File)
		}
		return nil, &fs.PathError{Op: "open", Path: p, Err: fmt.Errorf("%w: a symbolic link", fs.ErrInvalid)}
	}
	if o.dirs[p] {
		return nil, &fs.PathError{Op: "open", Path: p, Err: fmt.Errorf("%w: a directory", fs.ErrInvalid)}
	}
	return o.Machine.ReadFile(p)
}

// Owner returns the user for the files of the overlay, which unpack
// creates as the user.
func (o *overlay) Owner(info fs.FileInfo) (uint32, bool) {
	if _, ok := info.(placedInfo); ok {
		if o.uid < 0 || o.uid > math.MaxUint32 {
			return 0, false
		}
		return uint32(o.uid), true
	}
	return o.Machine.Owner(info)
}
