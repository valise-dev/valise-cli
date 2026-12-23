package dotfiles

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/valise-dev/valise-cli/internal/manifest"
)

// TreeReader reads the dotfiles tree as the user.
type TreeReader interface {
	// Lstat describes the file at path without following a symbolic
	// link. A missing file is an error wrapping fs.ErrNotExist.
	Lstat(path string) (fs.FileInfo, error)
	// Readlink returns the destination of the symbolic link at path.
	Readlink(path string) (string, error)
	// ReadDir returns the names of at most n entries of the directory at
	// path, in any order, without "." and "..". n is always positive, so
	// a huge directory is never read whole.
	ReadDir(path string, n int) ([]string, error)
	// Owner returns the user id of the owner of the file described by
	// info, as Lstat returns it; ok is false when it cannot be known.
	Owner(info fs.FileInfo) (uid uint32, ok bool)
}

// Limits of the tree Walk reads.
const (
	// MaxDepth is how deep below the root a file may lie: .a/b is 2.
	MaxDepth = 32
	// MaxEntries is how many files, directories and links below the top
	// level dot entries (them included) the tree may hold.
	MaxEntries = 10_000
	// MaxCopySize is the largest file copied in copy mode, in bytes.
	MaxCopySize = 16 << 20
)

// dirLink is the problem of a link to a directory: Walk places files, and
// following such a link could loop.
const dirLink = "links to a directory, which is not followed"

// maxLinks is how many symbolic links Walk follows for one entry, as
// Linux does.
const maxLinks = 40

var (
	// ErrTooDeep is returned by Walk for a file deeper than MaxDepth.
	ErrTooDeep = fmt.Errorf("deeper than %d levels", MaxDepth)
	// ErrTooManyEntries is returned by Walk for a tree with more than
	// MaxEntries entries.
	ErrTooManyEntries = fmt.Errorf("more than %d entries", MaxEntries)
)

// excludedTop are the top level dot entries that belong to git, not to
// the home directory. .git is skipped at every depth: it is never a
// dotfile, and submodules have their own.
var excludedTop = []string{".git", ".github", ".gitignore", ".gitmodules", ".gitattributes"}

// Entry is a file of the tree that goes to the home directory.
type Entry struct {
	// Rel is its path relative to the root, with "/": .config/git/config.
	Rel string
	// Path is root/Rel, the tree entry a symbolic link in the home
	// directory points to: the file, or a link inside the tree.
	Path string
	// File is the regular file whose content and mode a copy takes: Path,
	// or the file a link at Path resolves to inside the tree.
	File string
	// Mode and Size describe File.
	Mode fs.FileMode
	Size int64
}

// Warning is an entry of the tree that is left out, or a problem of the
// tree as a whole when Rel is empty.
type Warning struct {
	Rel     string
	Message string
}

// String returns the warning as "rel: message".
func (w Warning) String() string {
	if w.Rel == "" {
		return w.Message
	}
	return w.Rel + ": " + w.Message
}

// Walk returns the regular files of the dotfiles tree at root that go to
// the home directory, sorted by Rel, and the entries it leaves out, with
// why: special files (fifo, socket, device), links that leave the tree,
// do not resolve or resolve to a directory, and in copy mode files larger
// than MaxCopySize. Files, links and directories that another user than
// uid and root could change (see Distrust) are left out too: a directory
// with everything in it, and a link that leads to or through one. root
// must be an absolute, clean path without symbolic links, such as
// userconf.Resolve returns; the caller checks the directories above it. A
// tree without a dot entry at its top level (the layout of chezmoi or
// stow) gives a warning and no entry. An error means nothing of the tree
// may be applied: root is not a directory, it cannot be read, another
// user could change it, or it is beyond MaxDepth or MaxEntries.
func Walk(tree TreeReader, root string, mode manifest.DotfilesMode, uid int) ([]Entry, []Warning, error) {
	if !path.IsAbs(root) || path.Clean(root) != root {
		return nil, nil, fmt.Errorf("%s is not a clean absolute path", root)
	}
	fi, err := tree.Lstat(root)
	if err != nil {
		return nil, nil, err
	}
	if !fi.IsDir() {
		return nil, nil, fmt.Errorf("%s is not a directory", root)
	}
	if why := Distrust(fi, tree.Owner, uid); why != "" {
		return nil, nil, fmt.Errorf("%s is %s", root, why)
	}
	w := walker{tree: tree, root: root, mode: mode, uid: uid}
	names, err := w.readDir(root)
	if err != nil {
		return nil, nil, err
	}
	found := false
	for _, name := range names {
		if !strings.HasPrefix(name, ".") || slices.Contains(excludedTop, name) {
			continue
		}
		found = true
		if err := w.visit(name, 1); err != nil {
			return nil, nil, err
		}
	}
	if !found {
		w.warn("", "no dotfiles at the top level of %s (chezmoi or stow layout?)", root)
	}
	return w.entries, w.warnings, nil
}

// walker holds the state of one Walk.
type walker struct {
	tree     TreeReader
	root     string
	mode     manifest.DotfilesMode
	uid      int
	count    int
	entries  []Entry
	warnings []Warning
}

func (w *walker) warn(rel, format string, args ...any) {
	w.warnings = append(w.warnings, Warning{Rel: rel, Message: fmt.Sprintf(format, args...)})
}

// distrust returns why the file described by fi may not be part of the
// tree, or "" (see Distrust).
func (w *walker) distrust(fi fs.FileInfo) string {
	return Distrust(fi, w.tree.Owner, w.uid)
}

// readDir returns the names in the directory dir, sorted, reading no more
// than the entries left before MaxEntries, plus one to tell a directory
// that goes beyond it.
func (w *walker) readDir(dir string) ([]string, error) {
	left := MaxEntries - w.count
	names, err := w.tree.ReadDir(dir, left+1)
	if err != nil {
		return nil, err
	}
	if len(names) > left {
		return nil, fmt.Errorf("%s: %w", w.root, ErrTooManyEntries)
	}
	for _, name := range names {
		if name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
			return nil, fmt.Errorf("%s: invalid entry name %q", dir, name)
		}
	}
	slices.Sort(names)
	return names, nil
}

// visit walks the entry rel, depth levels below the root.
func (w *walker) visit(rel string, depth int) error {
	p := path.Join(w.root, rel)
	if depth > MaxDepth {
		return fmt.Errorf("%s: %w", p, ErrTooDeep)
	}
	w.count++
	if w.count > MaxEntries {
		return fmt.Errorf("%s: %w", w.root, ErrTooManyEntries)
	}
	fi, err := w.tree.Lstat(p)
	if err != nil {
		return err
	}
	if why := w.distrust(fi); why != "" {
		if fi.IsDir() {
			w.warn(rel, "a directory %s; skipped with everything in it", why)
		} else {
			w.warn(rel, "%s; skipped", why)
		}
		return nil
	}
	switch {
	case fi.IsDir():
		names, err := w.readDir(p)
		if err != nil {
			return err
		}
		for _, name := range names {
			if name == ".git" {
				continue
			}
			if err := w.visit(rel+"/"+name, depth+1); err != nil {
				return err
			}
		}
	case fi.Mode().IsRegular():
		w.add(rel, p, p, fi)
	case fi.Mode()&fs.ModeSymlink != 0:
		return w.link(rel, p)
	default:
		w.warn(rel, "not a regular file (%s); skipped", fileType(fi.Mode()))
	}
	return nil
}

// link adds the link at p when it resolves to a regular file inside the
// tree, and warns otherwise.
func (w *walker) link(rel, p string) error {
	file, fi, problem, err := w.follow(p)
	switch {
	case err != nil:
		return err
	case problem != "":
		w.warn(rel, "%s; skipped", problem)
	case fi.IsDir():
		w.warn(rel, "%s; skipped", dirLink)
	case !fi.Mode().IsRegular():
		w.warn(rel, "links to a file that is not a regular file (%s); skipped", fileType(fi.Mode()))
	default:
		w.add(rel, p, file, fi)
	}
	return nil
}

// add appends the entry rel, at p in the tree, whose content is the
// regular file described by fi at file.
func (w *walker) add(rel, p, file string, fi fs.FileInfo) {
	if w.mode == manifest.DotfilesCopy && fi.Size() > MaxCopySize {
		w.warn(rel, "larger than %d MiB, not copied; skipped", MaxCopySize>>20)
		return
	}
	w.entries = append(w.entries, Entry{Rel: rel, Path: p, File: file, Mode: fi.Mode(), Size: fi.Size()})
}

// follow resolves the symbolic link at link one name at a time, as the
// kernel does: a relative destination from the directory of the link,
// ".." from the directory resolved so far. It returns the resolved path
// and what it describes, or a problem: the link, or one it goes through,
// leads outside the tree, to nothing, to the root or through a file that
// is not a directory, it leads to or through a file of the tree another
// user could change, or there are more than maxLinks links. Names
// outside the tree are never read: the directories above the root are
// walked by name only (the root has no links), and any other path that
// leaves the tree ends the resolution, even if a later name would come
// back into it.
func (w *walker) follow(link string) (string, fs.FileInfo, string, error) {
	cur, pending, hops := path.Dir(link), []string{path.Base(link)}, 0
	var info fs.FileInfo
	for len(pending) > 0 {
		name := pending[0]
		pending = pending[1:]
		if name == "" || name == "." {
			continue
		}
		next := path.Join(cur, name)
		if next == w.root || under(next, w.root) {
			cur, info = next, nil
			continue
		}
		if !under(w.root, next) {
			return "", nil, "links outside the dotfiles tree", nil
		}
		if name == ".." {
			// cur is a directory of the tree, read before: so is its parent.
			cur, info = next, nil
			continue
		}
		fi, err := w.tree.Lstat(next)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return "", nil, "links to a file that does not exist", nil
		case err != nil:
			return "", nil, "", err
		}
		if why := w.distrust(fi); why != "" {
			how := "to"
			if hasName(pending) || fi.Mode()&fs.ModeSymlink != 0 {
				how = "through"
			}
			return "", nil, fmt.Sprintf("links %s %s, which is %s", how, strings.TrimPrefix(next, w.root+"/"), why), nil
		}
		switch {
		case fi.Mode()&fs.ModeSymlink != 0:
			if hops++; hops > maxLinks {
				return "", nil, "too many levels of symbolic links", nil
			}
			dest, err := w.tree.Readlink(next)
			if err != nil {
				return "", nil, "", err
			}
			if path.IsAbs(dest) {
				cur = "/"
			}
			pending = append(strings.Split(dest, "/"), pending...)
		case !fi.IsDir() && hasName(pending):
			return "", nil, "links through a file that is not a directory", nil
		default:
			cur, info = next, fi
		}
	}
	switch {
	case cur == w.root:
		return "", nil, dirLink, nil
	case info == nil:
		// A directory above the root, or one of the tree reached by "..".
		if under(w.root, cur) {
			return "", nil, dirLink, nil
		}
		return "", nil, "links outside the dotfiles tree", nil
	}
	return cur, info, "", nil
}

// hasName reports whether the path elements hold a name, not only empty
// elements and ".".
func hasName(elems []string) bool {
	for _, e := range elems {
		if e != "" && e != "." {
			return true
		}
	}
	return false
}

// fileType names the type of a file that is not regular.
func fileType(m fs.FileMode) string {
	switch {
	case m&fs.ModeNamedPipe != 0:
		return "named pipe"
	case m&fs.ModeSocket != 0:
		return "socket"
	case m&fs.ModeCharDevice != 0:
		return "character device"
	case m&fs.ModeDevice != 0:
		return "device"
	default:
		return "irregular file"
	}
}
