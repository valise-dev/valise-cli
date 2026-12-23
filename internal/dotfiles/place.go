package dotfiles

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"time"

	"github.com/valise-dev/valise-cli/internal/manifest"
)

// Modes and places of what unpack writes.
const (
	// DirMode is the mode of the parent directories unpack creates for a
	// dotfile, before the umask.
	DirMode fs.FileMode = 0o755
	// BackupDirMode is the mode of the backup directories: what they hold
	// may be private.
	BackupDirMode fs.FileMode = 0o700
	// BackupRoot is where the backups go, relative to the home directory.
	BackupRoot = ".local/state/valise/backup"
	// StampLayout is the time layout of the name of one backup directory.
	StampLayout = "20060102-150405"
)

// Item is an entry of the tree placed in the home directory.
type Item struct {
	Entry
	// Target is home/Rel, where the link or the copy goes.
	Target string
}

// Map returns the items of entries for the home directory home: each
// one goes to home/Rel. root is the tree the entries come from; home and
// root are absolute, clean and without symbolic links. A target inside
// the tree, or the tree itself, is an error: unpack would write the
// dotfiles over their own source (a source that is the home directory or
// one above it).
func Map(entries []Entry, root, home string) ([]Item, error) {
	for _, p := range []string{root, home} {
		if !path.IsAbs(p) || path.Clean(p) != p {
			return nil, fmt.Errorf("%s is not a clean absolute path", p)
		}
	}
	items := make([]Item, 0, len(entries))
	for _, e := range entries {
		if !fs.ValidPath(e.Rel) || e.Rel == "." {
			return nil, fmt.Errorf("invalid dotfile path %q", e.Rel)
		}
		target := path.Join(home, e.Rel)
		if target == root || under(root, target) || under(target, root) {
			return nil, fmt.Errorf("%s is inside the dotfiles source %s; dotfiles cannot be placed into their own source", target, root)
		}
		items = append(items, Item{Entry: e, Target: target})
	}
	return items, nil
}

// State is what unpack does at the target of an item.
type State int

// Item states.
const (
	// DotLink means nothing is at the target: unpack creates the link.
	DotLink State = iota
	// DotLinkOK means the target is already a link to the tree entry.
	DotLinkOK
	// DotCopy means nothing is at the target: unpack creates the copy.
	DotCopy
	// DotCopyOK means the target is already a regular file with the same
	// content and mode as the copy.
	DotCopyOK
	// DotReplace means another file or link is at the target: unpack
	// moves it to the backup directory, then writes the link or copy.
	DotReplace
)

// String names the state, for messages and tests.
func (s State) String() string {
	switch s {
	case DotLink:
		return "link"
	case DotLinkOK:
		return "linked"
	case DotCopy:
		return "copy"
	case DotCopyOK:
		return "copied"
	case DotReplace:
		return "replace"
	default:
		return "unknown"
	}
}

// Target is what is at the target of an item now.
type Target struct {
	// Info describes the target without following a link; nil when
	// nothing is there.
	Info fs.FileInfo
	// Link is the destination of the link at the target, as Readlink
	// returns it, when Info is a link.
	Link string
	// SameContent tells whether the target is a regular file with the
	// same bytes as Entry.File; only copy mode reads it.
	SameContent bool
}

var (
	// ErrTargetDirectory is returned by Decide for a directory at the
	// target: valise does not move a whole directory aside.
	ErrTargetDirectory = errors.New("is a directory")
	// ErrTargetSpecial is returned by Decide for a target that is not a
	// regular file, a link or a directory.
	ErrTargetSpecial = errors.New("is not a regular file, a link or a directory")
)

// Decide returns what unpack does at the target of it in mode, given what
// is there now. In symlink mode a link whose destination, relative ones
// read from the directory of the target, is the tree entry is kept; in
// copy mode, a regular file with the same content and with the mode of
// the copy (CopyMode). Any other file or link is replaced. A directory
// or a special file at the target is an error wrapping ErrTargetDirectory
// or ErrTargetSpecial.
func Decide(mode manifest.DotfilesMode, it Item, cur Target) (State, error) {
	if mode != manifest.DotfilesSymlink && mode != manifest.DotfilesCopy {
		return 0, fmt.Errorf("unknown dotfiles mode %q", mode)
	}
	copying := mode == manifest.DotfilesCopy
	if cur.Info == nil {
		if copying {
			return DotCopy, nil
		}
		return DotLink, nil
	}
	m := cur.Info.Mode()
	switch {
	case m.IsDir():
		return 0, fmt.Errorf("%s %w; valise does not replace a directory with a dotfile", it.Target, ErrTargetDirectory)
	case m&fs.ModeSymlink != 0:
		if !copying && linksTo(it.Target, cur.Link, it.Path) {
			return DotLinkOK, nil
		}
	case m.IsRegular():
		if copying && cur.SameContent && m.Perm() == CopyMode(it.Mode) {
			return DotCopyOK, nil
		}
	default:
		return 0, fmt.Errorf("%s %w", it.Target, ErrTargetSpecial)
	}
	return DotReplace, nil
}

// copyPerm are the permission bits a copy keeps: read and execute for
// everyone, write for the user only.
const copyPerm fs.FileMode = 0o755

// CopyMode returns the mode of the copy of a file of mode m: its
// permission bits without write for the group and others, and without
// setuid, setgid and sticky. A file the tree holds as 0666 or 0777 (from
// a Windows drive under WSL or a tar archive) is copied as 0644 or 0755:
// the umask does not apply to the mode a copy is given.
func CopyMode(m fs.FileMode) fs.FileMode {
	return m & copyPerm
}

// BackupDir returns the backup directory of one unpack started at stamp,
// in the home directory home: ~/.local/state/valise/backup/<YYYYMMDD-HHMMSS>.
// The caller picks the time zone of stamp.
func BackupDir(home string, stamp time.Time) string {
	return path.Join(home, BackupRoot, stamp.Format(StampLayout))
}

// BackupPath returns where the file at the target of rel is moved before
// it is replaced: BackupDir/rel.
func BackupPath(home string, stamp time.Time, rel string) string {
	return path.Join(BackupDir(home, stamp), rel)
}

// linksTo reports whether dest, the destination of the link at target,
// names want: as it is when absolute, else from the directory of target.
func linksTo(target, dest, want string) bool {
	if dest == "" {
		return false
	}
	if !path.IsAbs(dest) {
		dest = path.Join(path.Dir(target), dest)
	}
	return path.Clean(dest) == want
}

// under reports whether p lies inside the directory dir.
func under(dir, p string) bool {
	if dir == "/" {
		return p != "/" && path.IsAbs(p)
	}
	return strings.HasPrefix(p, dir+"/")
}
