package userconf

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/valise-dev/valise-cli/internal/dotfiles"
	"github.com/valise-dev/valise-cli/internal/manifest"
)

// DotfilesMachine reads the file system as the user, directories too: what
// planning [dotfiles] needs to walk the dotfiles tree.
type DotfilesMachine interface {
	Machine
	// ReadDir returns the names of at most n entries of the directory at
	// path, without "." and "..", in any order; n is positive. A symbolic
	// link at path is an error.
	ReadDir(path string, n int) ([]string, error)
}

// DotfilesWriter changes the file system as the user for [dotfiles].
type DotfilesWriter interface {
	Writer
	// Symlink makes the file at path a symbolic link to target in one
	// step (a link under a temporary name renamed over path); a directory
	// at path is an error.
	Symlink(target, path string) error
	// Rename moves the file at oldpath to newpath in one step, on the same
	// file system only. A file at newpath is replaced.
	Rename(oldpath, newpath string) error
	// CopyFileAtomic replaces the file at path with a copy of the regular
	// file at src, with mode, in one step, as WriteFileAtomic does; src
	// is never followed if it is a symbolic link, and a file larger than
	// maxSize bytes is an error.
	CopyFileAtomic(src, path string, mode fs.FileMode, maxSize int64) error
	// MkdirTemp creates a new directory with mode 0700 in dir, named
	// after pattern ("*" replaced by a random string), and returns its
	// path.
	MkdirTemp(dir, pattern string) (string, error)
	// RemoveAll removes the file or directory tree at path, never
	// following a symbolic link; a missing path is no error.
	RemoveAll(path string) error
	// Chmod sets the permission bits of the file at path, and its setuid,
	// setgid and sticky bits, to those of mode, never following a
	// symbolic link: the file must be of the type mode tells, a directory
	// when mode.IsDir() and a regular file otherwise, and anything else,
	// a link included, is an error. It only removes bits, and only from a
	// file of the effective user; anything else is an error.
	Chmod(path string, mode fs.FileMode) error
}

// DotfileItem is a file of the dotfiles tree placed in the home directory,
// planned for this machine.
type DotfileItem struct {
	dotfiles.Item
	// Write is Target with the symbolic links of its directory resolved:
	// the file unpack links, copies or replaces.
	Write string
	// Shown is Target for display, with ~ for the home directory.
	Shown string
	State dotfiles.State
	// Mode is the mode of the copy, in copy mode.
	Mode fs.FileMode
	// found is what was at Write when planned, checked again before it
	// is changed.
	found snapshot
}

// snapshot is what is at a target, as compared between the plan and the
// write: whether there is a file, its type and permissions, its size, its
// modification time in nanoseconds (an edit that keeps the size) and the
// destination of a link.
type snapshot struct {
	exists  bool
	mode    fs.FileMode
	size    int64
	modTime int64
	link    string
}

// Dotfiles is the plan of [dotfiles]: the files of the dotfiles tree
// linked or copied into the home directory, and the clone of the source
// first when it is an https:// URL not cloned yet.
type Dotfiles struct {
	// Source is the source as written in the manifest.
	Source string
	Kind   dotfiles.Kind
	Mode   manifest.DotfilesMode
	// Home is the home directory with its symbolic links resolved: every
	// item, the clone and the backups are inside it.
	Home string
	// Root is the dotfiles tree with its symbolic links resolved; for a
	// clone not made yet, Clone.Dest; empty for a git@ source, which is
	// not applied.
	Root string
	// Shown is Root for display, with ~ for the home directory.
	Shown string
	// Clone is the clone unpack makes before the items are planned; nil
	// when the tree is already there. When set, Items is empty: they are
	// planned again after the clone.
	Clone *Clone
	// Items are the files placed, sorted by their path in the tree.
	Items []DotfileItem
}

// Changes reports whether unpack changes anything for d: a clone, or an
// item to link, copy or replace.
func (d *Dotfiles) Changes() bool {
	if d == nil {
		return false
	}
	if d.Clone != nil {
		return true
	}
	for _, it := range d.Items {
		if writes(it.State) {
			return true
		}
	}
	return false
}

// InSource reports whether the absolute path p, with its symbolic links
// resolved, lies inside the dotfiles tree: in symlink mode a file valise
// then edits there, such as the rc file, is written into the dotfiles
// repository.
func (d *Dotfiles) InSource(p string) bool {
	return d != nil && d.Root != "" && under(d.Root, p)
}

// Writes reports whether unpack links, copies or replaces the file at the
// absolute path file for d; home is the home directory file was made from,
// with its symbolic links or not. It is false while the items are not
// known, before a clone.
func (d *Dotfiles) Writes(file, home string) bool {
	if d == nil {
		return false
	}
	rel, ok := strings.CutPrefix(path.Clean(file), path.Clean(home)+"/")
	return ok && slices.ContainsFunc(d.Items, func(it DotfileItem) bool { return it.Rel == rel && writes(it.State) })
}

// writes reports whether unpack writes an item in state s.
func writes(s dotfiles.State) bool {
	return s == dotfiles.DotLink || s == dotfiles.DotCopy || s == dotfiles.DotReplace
}

// PlanDotfiles returns the plan of [dotfiles] d for this machine and its
// problems, each with the path dotfiles.source (the source) or dotfiles
// (the tree and its files).
//
// The source is resolved first: a relative path from ctx.ManifestDir, an
// absolute one as it is, ~/path from the home directory. An https:// URL
// is cloned into ~/.dotfiles: when that does not exist yet the plan holds
// the clone and no item (see Dotfiles.PlanClone); when it does, it must be
// a clone of that URL, used as it is. A git@ address is a warning and
// nothing is applied. The tree, and every directory above it up to "/",
// must be owned by the user or by root and not be writable by the group
// or by others (dotfiles.Distrust), or nothing is applied; inside the
// tree, a file, link or directory that breaks the same rule is left out
// with a warning.
//
// Each file of the tree (dotfiles.Walk) goes to ~/<path in the tree>. Its
// directory must resolve inside the home directory, outside the system
// directories, and the deepest one that exists must be a directory of the
// user. Errors of one file are issues that leave that file out; files and
// links the tree leaves out are warnings.
func PlanDotfiles(d manifest.Dotfiles, ctx Context, m DotfilesMachine) (*Dotfiles, manifest.Issues) {
	var issues manifest.Issues
	problem := func(sev manifest.Severity, at, format string, args ...any) {
		issues = append(issues, manifest.Issue{Severity: sev, Path: at, Message: fmt.Sprintf(format, args...)})
	}
	plan := &Dotfiles{Mode: d.EffectiveMode()}
	if d.Source != nil {
		plan.Source = *d.Source
	}
	kind, err := dotfiles.Classify(plan.Source)
	if err != nil {
		problem(manifest.Error, "dotfiles.source", "%s", err)
		return plan, issues
	}
	plan.Kind = kind
	if kind == dotfiles.SSH {
		problem(manifest.Warning, "dotfiles.source", "%s needs SSH keys, so unpack does not clone it; "+
			"clone it yourself and set source to its path", plan.Source)
		return plan, issues
	}
	home, err := resolveHome(ctx, m)
	if err != nil {
		problem(manifest.Error, "dotfiles", "%s", err)
		return plan, issues
	}
	plan.Home = home
	root, err := sourceRoot(plan, ctx, m)
	if err != nil {
		problem(manifest.Error, "dotfiles.source", "%s", err)
		return plan, issues
	}
	plan.Root, plan.Shown = root, ShownPath(root, home)
	if plan.Clone != nil {
		return plan, issues
	}
	entries, warnings, err := dotfiles.Walk(m, root, plan.Mode, ctx.UID)
	if err != nil {
		problem(manifest.Error, "dotfiles", "cannot read the dotfiles tree %s: %s", plan.Shown, err)
		return plan, issues
	}
	for _, w := range warnings {
		problem(manifest.Warning, "dotfiles", "%s", w)
	}
	items, err := dotfiles.Map(entries, root, home)
	if err != nil {
		problem(manifest.Error, "dotfiles", "%s", err)
		return plan, issues
	}
	for _, it := range items {
		item, err := planItem(plan, it, ctx, m)
		if err != nil {
			problem(manifest.Error, "dotfiles", "%s", err)
			continue
		}
		plan.Items = append(plan.Items, item)
	}
	return plan, issues
}

// resolveHome returns the home directory of ctx with its symbolic links
// resolved; it must exist and be a directory.
func resolveHome(ctx Context, m Machine) (string, error) {
	if ctx.Home == "" || !path.IsAbs(ctx.Home) {
		return "", errors.New("the home directory is not known ($HOME is empty or not an absolute path), " +
			"so valise cannot place the dotfiles")
	}
	home, info, err := Resolve(m, path.Clean(ctx.Home))
	switch {
	case err != nil:
		return "", fmt.Errorf("cannot resolve the home directory %s: %w", ctx.Home, err)
	case info == nil:
		return "", fmt.Errorf("the home directory %s does not exist", ctx.Home)
	case !info.IsDir():
		return "", fmt.Errorf("the home directory %s is not a directory", ctx.Home)
	}
	return unprivate(ctx.GOOS, home), nil
}

// sourceRoot returns the dotfiles tree of plan, with its symbolic links
// resolved; for an https:// source not cloned yet, it sets plan.Clone and
// returns its destination.
func sourceRoot(plan *Dotfiles, ctx Context, m Machine) (string, error) {
	var p string
	switch plan.Kind {
	case dotfiles.Relative:
		if ctx.ManifestDir == "" || !path.IsAbs(ctx.ManifestDir) {
			return "", fmt.Errorf("%s is relative to valise.toml, whose directory is not known", plan.Source)
		}
		p = path.Join(ctx.ManifestDir, plan.Source)
	case dotfiles.Absolute:
		p = path.Clean(plan.Source)
	case dotfiles.Home:
		p = path.Join(plan.Home, strings.TrimPrefix(plan.Source, "~"))
	case dotfiles.HTTPS:
		dest := path.Join(plan.Home, CloneDir)
		shown := ShownPath(dest, plan.Home)
		if _, err := m.Lstat(dest); errors.Is(err, fs.ErrNotExist) {
			plan.Clone = &Clone{URL: plan.Source, Dest: dest, Shown: shown}
			return dest, nil
		} else if err != nil {
			return "", fmt.Errorf("cannot read %s: %w", shown, err)
		}
		root, err := checkClone(dest, shown, plan.Source, ctx, m)
		if err != nil {
			return "", err
		}
		p = root
	default:
		return "", fmt.Errorf("unsupported source %q", plan.Source)
	}
	root, info, err := Resolve(m, p)
	switch {
	case err != nil:
		return "", fmt.Errorf("cannot resolve the dotfiles source %s: %w", p, err)
	case info == nil:
		return "", fmt.Errorf("the dotfiles source %s does not exist", p)
	case !info.IsDir():
		return "", fmt.Errorf("the dotfiles source %s is not a directory", p)
	}
	if err := trustSource(p, root, ctx, m); err != nil {
		return "", err
	}
	return unprivate(ctx.GOOS, root), nil
}

// trustSource checks that the dotfiles tree at root, with its symbolic
// links resolved, and every directory above it up to "/" are owned by the
// user or by root and not writable by the group or by others, as ssh
// requires of ~/.ssh: a user who can change one of them can swap the tree
// for one of their own. p is the source as resolved from the manifest,
// for messages.
func trustSource(p, root string, ctx Context, m Machine) error {
	for dir := root; ; dir = path.Dir(dir) {
		info, err := m.Lstat(dir)
		if err != nil {
			return fmt.Errorf("cannot read %s, above the dotfiles source %s: %w", dir, p, err)
		}
		if why := dotfiles.Distrust(info, m.Owner, ctx.UID); why != "" {
			return fmt.Errorf("the dotfiles source %s is not safe: %s is %s; the tree and every directory above it "+
				"must be owned by you or root and not be writable by the group or by others", p, dir, why)
		}
		if dir == "/" {
			return nil
		}
	}
}

// planItem plans the item it of plan.
func planItem(plan *Dotfiles, it dotfiles.Item, ctx Context, m Machine) (DotfileItem, error) {
	item := DotfileItem{Item: it, Shown: ShownPath(it.Target, plan.Home)}
	if plan.Mode == manifest.DotfilesCopy {
		item.Mode = dotfiles.CopyMode(it.Mode)
	}
	write, err := locate(plan, item, ctx, m)
	if err != nil {
		return DotfileItem{}, err
	}
	item.Write = write
	if write == it.Path {
		// A link to a directory of the tree on the way already shows the
		// entry at the target, as stow folds directories.
		if plan.Mode != manifest.DotfilesSymlink {
			return DotfileItem{}, fmt.Errorf("%s resolves to its own source %s; valise does not copy a file over itself", item.Shown, it.Path)
		}
		item.State = dotfiles.DotLinkOK
		return item, nil
	}
	cur, snap, err := examine(plan.Mode, item, m)
	if err != nil {
		return DotfileItem{}, err
	}
	state, err := dotfiles.Decide(plan.Mode, placed(item), cur)
	if err != nil {
		return DotfileItem{}, err
	}
	if state == dotfiles.DotReplace {
		if uid, ok := m.Owner(cur.Info); !ok || int64(uid) != int64(ctx.UID) {
			return DotfileItem{}, fmt.Errorf("%s is owned by another user; valise does not move it aside", item.Shown)
		}
	}
	item.State, item.found = state, snap
	return item, nil
}

// placed returns the dotfiles item of it with its target where it is
// written, so that a relative link there is read from the right
// directory.
func placed(it DotfileItem) dotfiles.Item {
	d := it.Item
	d.Target = it.Write
	return d
}

// locate returns where the item it is written: its target with the links
// of its directory resolved. That directory must resolve inside the home
// directory, outside the system directories, and be a directory if it
// exists; the deepest directory on the way that exists must be the
// user's. The file written must not lie in the dotfiles tree, unless it
// is the tree entry itself, seen through a link to a directory of the
// tree: then it is returned as it is, and nothing is written there.
func locate(plan *Dotfiles, it DotfileItem, ctx Context, m Machine) (string, error) {
	parent := path.Dir(it.Target)
	shownParent := ShownPath(parent, plan.Home)
	resolved, info, err := Resolve(m, parent)
	if err != nil {
		return "", fmt.Errorf("cannot resolve %s: %w", shownParent, err)
	}
	resolved = unprivate(ctx.GOOS, resolved)
	write := path.Join(resolved, path.Base(it.Target))
	switch {
	case write == it.Path:
		// A directory on the way links into the tree: the entry is
		// already there.
		return write, nil
	case write == plan.Root || under(plan.Root, write) || under(write, plan.Root):
		return "", fmt.Errorf("%s resolves to %s, inside the dotfiles source; valise does not write into it", it.Shown, write)
	}
	if resolved != plan.Home && !under(plan.Home, resolved) {
		return "", fmt.Errorf("%s resolves to %s, outside your home directory; valise does not place %s there", shownParent, resolved, it.Shown)
	}
	if why := systemBarrier(resolved); why != "" {
		return "", fmt.Errorf("%s; valise does not place %s there", why, it.Shown)
	}
	if info != nil && !info.IsDir() {
		return "", fmt.Errorf("%s exists and is not a directory; valise does not replace it to place %s", shownParent, it.Shown)
	}
	existing := resolved
	for info == nil {
		existing = path.Dir(existing)
		fi, err := m.Lstat(existing)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return "", fmt.Errorf("cannot read %s: %w", existing, err)
		case !fi.IsDir():
			return "", fmt.Errorf("%s is not a directory", existing)
		default:
			info = fi
		}
	}
	if uid, ok := m.Owner(info); !ok || int64(uid) != int64(ctx.UID) {
		return "", fmt.Errorf("%s is owned by another user; valise does not place %s there", ShownPath(existing, plan.Home), it.Shown)
	}
	return write, nil
}

// examine returns what is at the file it.Write now, for dotfiles.Decide,
// and its snapshot. In copy mode, a regular file of the size of the copy
// is compared with it, byte by byte.
func examine(mode manifest.DotfilesMode, it DotfileItem, m Machine) (dotfiles.Target, snapshot, error) {
	info, err := m.Lstat(it.Write)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return dotfiles.Target{}, snapshot{}, nil
	case err != nil:
		return dotfiles.Target{}, snapshot{}, fmt.Errorf("cannot read %s: %w", it.Shown, err)
	}
	cur := dotfiles.Target{Info: info}
	snap := snapshot{exists: true, mode: info.Mode(), size: info.Size(), modTime: info.ModTime().UnixNano()}
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		if cur.Link, err = m.Readlink(it.Write); err != nil {
			return dotfiles.Target{}, snapshot{}, fmt.Errorf("cannot read the link %s: %w", it.Shown, err)
		}
		snap.link = cur.Link
	case info.Mode().IsRegular() && mode == manifest.DotfilesCopy && info.Size() == it.Size && it.Size <= dotfiles.MaxCopySize:
		have, err := m.ReadFile(it.Write)
		if err != nil {
			return dotfiles.Target{}, snapshot{}, fmt.Errorf("cannot read %s: %w", it.Shown, err)
		}
		want, err := m.ReadFile(it.File)
		if err != nil {
			return dotfiles.Target{}, snapshot{}, fmt.Errorf("cannot read %s: %w", it.File, err)
		}
		cur.SameContent = bytes.Equal(have, want)
	}
	return cur, snap, nil
}

// DotfileResult is what ApplyDotfiles did with an item.
type DotfileResult struct {
	Item DotfileItem
	// Written is true when the link or the copy was written, false when
	// it was already in place or Err is set.
	Written bool
	// Backup is where the file that was at the target was moved, when it
	// was replaced; set even when Err is, if the file stayed there.
	Backup string
	Err    error
}

// ApplyDotfiles links or copies, as the user, the items of d that are not
// in place yet, in order; the files they replace are moved first to
// dotfiles.BackupDir(d.Home, stamp). Each item is located and examined
// again first: when its target now resolves elsewhere, or what is there
// is not what the plan saw, it is left alone and its error wraps
// ErrChanged. It goes on with the next item after an error. A plan
// holding a clone not made yet applies nothing: plan it again after the
// clone.
func ApplyDotfiles(d *Dotfiles, stamp time.Time, ctx Context, m Machine, w DotfilesWriter) []DotfileResult {
	if d == nil || d.Clone != nil {
		return nil
	}
	backupDir := dotfiles.BackupDir(d.Home, stamp)
	results := make([]DotfileResult, 0, len(d.Items))
	for _, it := range d.Items {
		r := DotfileResult{Item: it}
		if writes(it.State) {
			r.Written, r.Backup, r.Err = applyItem(d, it, backupDir, ctx, m, w)
		}
		results = append(results, r)
	}
	return results
}

// applyItem writes the item it of d, after moving what is at its target
// into backupDir when it replaces it, and returns whether it wrote it and
// where the old file is.
func applyItem(d *Dotfiles, it DotfileItem, backupDir string, ctx Context, m Machine, w DotfilesWriter) (bool, string, error) {
	write, err := locate(d, it, ctx, m)
	if err != nil {
		return false, "", err
	}
	if write != it.Write {
		return false, "", fmt.Errorf("%s now resolves to %s, not %s as planned: %w", it.Shown, write, it.Write, ErrChanged)
	}
	if err := checkEntry(d.Mode, it, ctx, m); err != nil {
		return false, "", err
	}
	_, snap, err := examine(d.Mode, it, m)
	if err != nil {
		return false, "", err
	}
	if snap != it.found {
		return false, "", fmt.Errorf("%s: %w", it.Shown, ErrChanged)
	}
	if err := w.MkdirAll(path.Dir(write), dotfiles.DirMode); err != nil {
		return false, "", fmt.Errorf("create the directory of %s: %w", it.Shown, err)
	}
	backup := ""
	if it.State == dotfiles.DotReplace {
		backup = path.Join(backupDir, it.Rel)
		if err := moveAside(d, write, backup, ctx, m, w); err != nil {
			return false, "", fmt.Errorf("move %s aside: %w; it is left as it was", it.Shown, err)
		}
	}
	if err := place(d.Mode, it, write, w); err != nil {
		if backup == "" {
			return false, "", fmt.Errorf("write %s: %w", it.Shown, err)
		}
		if rerr := w.Rename(backup, write); rerr != nil {
			return false, backup, fmt.Errorf("write %s: %w; the file that was there is in %s", it.Shown, err, ShownPath(backup, d.Home))
		}
		return false, "", fmt.Errorf("write %s: %w; the file that was there is back in place", it.Shown, err)
	}
	return true, backup, nil
}

// checkEntry checks that the tree entry of it is still there and still
// trusted (dotfiles.Distrust), and in copy mode that the file copied is
// still a regular file of the planned size.
func checkEntry(mode manifest.DotfilesMode, it DotfileItem, ctx Context, m Machine) error {
	src := it.Path
	if mode == manifest.DotfilesCopy {
		src = it.File
	}
	info, err := m.Lstat(src)
	switch {
	case err != nil:
		return fmt.Errorf("cannot read the dotfile %s: %w", src, err)
	case mode == manifest.DotfilesCopy && (!info.Mode().IsRegular() || info.Size() != it.Size):
		return fmt.Errorf("the dotfile %s: %w", src, ErrChanged)
	}
	if why := dotfiles.Distrust(info, m.Owner, ctx.UID); why != "" {
		return fmt.Errorf("the dotfile %s is now %s: %w", src, why, ErrChanged)
	}
	return nil
}

// moveAside moves the file at write to backup, which must not exist, in a
// directory inside the home directory.
func moveAside(d *Dotfiles, write, backup string, ctx Context, m Machine, w DotfilesWriter) error {
	dir := path.Dir(backup)
	resolved, _, err := Resolve(m, dir)
	if err != nil {
		return fmt.Errorf("cannot resolve %s: %w", ShownPath(dir, d.Home), err)
	}
	if resolved = unprivate(ctx.GOOS, resolved); !under(d.Home, resolved) {
		return fmt.Errorf("the backup directory %s resolves to %s, outside your home directory", ShownPath(dir, d.Home), resolved)
	}
	if _, err := m.Lstat(backup); err == nil {
		return fmt.Errorf("%s already exists", ShownPath(backup, d.Home))
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("cannot read %s: %w", ShownPath(backup, d.Home), err)
	}
	if err := w.MkdirAll(dir, dotfiles.BackupDirMode); err != nil {
		return fmt.Errorf("create %s: %w", ShownPath(dir, d.Home), err)
	}
	return w.Rename(write, backup)
}

// place writes the link or the copy of it at write.
func place(mode manifest.DotfilesMode, it DotfileItem, write string, w DotfilesWriter) error {
	if mode == manifest.DotfilesCopy {
		return w.CopyFileAtomic(it.File, write, it.Mode, dotfiles.MaxCopySize)
	}
	return w.Symlink(it.Path, write)
}
