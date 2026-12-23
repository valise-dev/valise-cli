package userconf

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/valise-dev/valise-cli/internal/dotfiles"
)

// Limits of the clone restrictClone walks: the tree dotfiles.Walk reads,
// and the files of git in .git, which a fresh clone keeps small (packs,
// refs, the sample hooks).
const (
	cloneMaxDepth   = dotfiles.MaxDepth
	cloneMaxEntries = 2 * dotfiles.MaxEntries
)

// errCloneTooLarge is returned by restrictClone for a clone beyond
// cloneMaxEntries.
var errCloneTooLarge = fmt.Errorf("more than %d entries", cloneMaxEntries)

// restrictClone removes the write permission of the group and of others
// (dotfiles.UnsafePerm) from every directory and regular file of the
// clone in r.Temp that the user owns, so that the clone of a user whose
// umask is 002 (the default of Fedora and RHEL) is not refused by the
// rule of dotfiles.Distrust. r.Temp must still be a directory of the user
// that no one else can open (mode 0700, as StartClone made it): nothing
// in it can then have been changed by another user. Symbolic links are
// never followed nor changed, entries of other users are left as they
// are (with what is in them), and special files are skipped: the plan
// made after the clone leaves those out with a warning.
func (r *CloneRun) restrictClone(ctx Context, m DotfilesMachine, w DotfilesWriter) error {
	fi, err := m.Lstat(r.Temp)
	if err != nil {
		return err
	}
	if uid, ok := m.Owner(fi); !fi.IsDir() || !ok || int64(uid) != int64(ctx.UID) || fi.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s is no longer a directory of yours that only you can open (mode %04o)", r.Temp, uint32(fi.Mode().Perm()))
	}
	c := cloneRestrictor{temp: r.Temp, uid: ctx.UID, m: m, w: w}
	return c.dir(r.Temp, 1)
}

// cloneRestrictor holds the state of one restrictClone.
type cloneRestrictor struct {
	temp  string
	uid   int
	m     DotfilesMachine
	w     DotfilesWriter
	count int
}

// dir restricts the entries of the directory p, depth levels below the
// clone for its entries.
func (c *cloneRestrictor) dir(p string, depth int) error {
	if depth > cloneMaxDepth {
		return fmt.Errorf("%s: %w", p, dotfiles.ErrTooDeep)
	}
	left := cloneMaxEntries - c.count
	names, err := c.m.ReadDir(p, left+1)
	if err != nil {
		return err
	}
	if len(names) > left {
		return fmt.Errorf("%s: %w", c.temp, errCloneTooLarge)
	}
	slices.Sort(names)
	for _, name := range names {
		if name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
			return fmt.Errorf("%s: invalid entry name %q", p, name)
		}
		c.count++
		if err := c.entry(path.Join(p, name), depth); err != nil {
			return err
		}
	}
	return nil
}

// entry restricts the file at p, depth levels below the clone, and what
// is in it when it is a directory.
func (c *cloneRestrictor) entry(p string, depth int) error {
	if !under(c.temp, p) {
		return fmt.Errorf("%s is not inside %s", p, c.temp)
	}
	fi, err := c.m.Lstat(p)
	if err != nil {
		return err
	}
	mode := fi.Mode()
	if !mode.IsDir() && !mode.IsRegular() {
		return nil
	}
	if uid, ok := c.m.Owner(fi); !ok || int64(uid) != int64(c.uid) {
		return nil
	}
	if mode&dotfiles.UnsafePerm != 0 {
		if err := c.w.Chmod(p, mode&^dotfiles.UnsafePerm); err != nil {
			return err
		}
	}
	if mode.IsDir() {
		return c.dir(p, depth+1)
	}
	return nil
}
