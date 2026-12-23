package platform

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// rootProgramDirs are the only directories LookRootProgram searches, in
// order: the system directories of sudo's usual secure_path, without the
// local ones. PATH is never used for programs that run as root.
var rootProgramDirs = []string{"/usr/sbin", "/usr/bin", "/sbin", "/bin"}

// maxLinks bounds the symbolic links followed to resolve a program, as
// Linux does.
const maxLinks = 40

// fileInfo is what LookRootProgram checks about a file.
type fileInfo struct {
	mode fs.FileMode
	// uid is the user id of the owner; ownerKnown is false when the
	// system does not tell it.
	uid        uint32
	ownerKnown bool
}

// fileInspector describes files without following a symbolic link in the
// last element of a path, and reads symbolic links.
type fileInspector interface {
	Lstat(path string) (fileInfo, error)
	Readlink(path string) (string, error)
}

// RootProgramNotFoundError is the error of LookRootProgram when the program
// is in none of the system directories it searches.
type RootProgramNotFoundError struct {
	// Name is the name of the program looked for.
	Name string
}

func (e *RootProgramNotFoundError) Error() string {
	return fmt.Sprintf("%s is not in %s", e.Name, strings.Join(rootProgramDirs, ", "))
}

// Unwrap returns fs.ErrNotExist, so that callers that do not know this
// type can tell a missing program with errors.Is.
func (*RootProgramNotFoundError) Unwrap() error { return fs.ErrNotExist }

// LookRootProgram returns the absolute path of the program name for running
// it as root with sudo. It looks for name only in /usr/sbin, /usr/bin, /sbin
// and /bin, in this order, and takes the first one that exists. It resolves
// the symbolic links on the way to the program one at a time and accepts it
// only when every link is owned by root, the program is a regular
// executable file owned by root and not writable by its group or others,
// and every directory on the way, from / down to the directory of the
// program and those of the links, has the same ownership and permissions.
// The path returned is the one in the system directory, as sudo would run
// it. The error is a *RootProgramNotFoundError when name is in none of the
// directories.
func (OSSystem) LookRootProgram(name string) (string, error) {
	return lookRootProgram(osInspector{}, name)
}

func lookRootProgram(files fileInspector, name string) (string, error) {
	if name == "" || strings.ContainsRune(name, '/') || name == "." || name == ".." {
		return "", fmt.Errorf("%q is not a program name", name)
	}
	for _, dir := range rootProgramDirs {
		path := filepath.Join(dir, name)
		_, err := files.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if err := checkRootProgram(files, path); err != nil {
			return "", err
		}
		return path, nil
	}
	return "", &RootProgramNotFoundError{Name: name}
}

// checkRootProgram checks that the program at the absolute path may run as
// root: that only root can change it, the symbolic links on the way to it
// and the directories that hold them.
func checkRootProgram(files fileInspector, path string) error {
	r, err := resolve(files, path)
	if err != nil {
		return err
	}
	for _, l := range r.links {
		described := l.path
		if l.path != path {
			described = fmt.Sprintf("%s (a symbolic link on the way to %s)", l.path, path)
		}
		if err := checkRootOwned(described, l.info); err != nil {
			return err
		}
	}
	described := path
	if r.target.path != path {
		described = fmt.Sprintf("%s (the target of %s)", r.target.path, path)
	}
	if !r.target.info.mode.IsRegular() {
		return fmt.Errorf("%s is not a regular file", described)
	}
	if r.target.info.mode.Perm()&0o111 == 0 {
		return fmt.Errorf("%s is not executable", described)
	}
	if err := checkRootOnly(described, r.target.info); err != nil {
		return err
	}
	targetDir := filepath.Dir(r.target.path)
	for _, d := range r.dirs {
		what := fmt.Sprintf("%s, a directory on the way to %s,", d.path, described)
		if d.path == targetDir {
			what = fmt.Sprintf("%s, the directory of %s,", d.path, described)
		}
		if !d.info.mode.IsDir() {
			return fmt.Errorf("%s is not a directory", what)
		}
		if err := checkRootOnly(what, d.info); err != nil {
			return err
		}
	}
	return nil
}

// entry is a file met while resolving a path.
type entry struct {
	path string
	info fileInfo
}

// resolution is a path resolved one symbolic link at a time.
type resolution struct {
	// target is the file the path names, with no symbolic link in its
	// path.
	target entry
	// links are the symbolic links followed, in order.
	links []entry
	// dirs are the directories looked into, from /, each once: every
	// directory of the path of target and of the links.
	dirs []entry
}

// resolve resolves the symbolic links of the absolute path one at a time,
// like the kernel does: a relative link is resolved against the directory
// that holds it, and ".." goes to the parent of the directory reached. It
// fails after maxLinks links.
func resolve(files fileInspector, path string) (resolution, error) {
	var r resolution
	seen := map[string]bool{}
	addDir := func(d entry) {
		if !seen[d.path] {
			seen[d.path] = true
			r.dirs = append(r.dirs, d)
		}
	}
	root, err := files.Lstat("/")
	if err != nil {
		return r, err
	}
	addDir(entry{path: "/", info: root})
	current := "/"
	rest := pathElements(path)
	for len(rest) > 0 {
		name := rest[0]
		rest = rest[1:]
		if name == ".." {
			current = filepath.Dir(current)
			continue
		}
		next := filepath.Join(current, name)
		info, err := files.Lstat(next)
		if err != nil {
			return r, err
		}
		if info.mode&fs.ModeSymlink != 0 {
			if len(r.links) == maxLinks {
				return r, fmt.Errorf("%s: more than %d symbolic links", path, maxLinks)
			}
			r.links = append(r.links, entry{path: next, info: info})
			dest, err := files.Readlink(next)
			if err != nil {
				return r, err
			}
			if dest == "" {
				return r, fmt.Errorf("%s is an empty symbolic link", next)
			}
			if filepath.IsAbs(dest) {
				current = "/"
			}
			rest = append(pathElements(dest), rest...)
			continue
		}
		if len(rest) == 0 {
			r.target = entry{path: next, info: info}
			return r, nil
		}
		if !info.mode.IsDir() {
			return r, fmt.Errorf("%s, on the way to %s, is not a directory", next, path)
		}
		addDir(entry{path: next, info: info})
		current = next
	}
	// The path ends in "..": a directory already looked into.
	info, err := files.Lstat(current)
	if err != nil {
		return r, err
	}
	r.target = entry{path: current, info: info}
	return r, nil
}

// pathElements returns the elements of path, without empty ones and ".".
func pathElements(path string) []string {
	var elems []string
	for _, e := range strings.Split(path, "/") {
		if e != "" && e != "." {
			elems = append(elems, e)
		}
	}
	return elems
}

// checkRootOnly checks that only root can change the file described by
// info: root owns it and neither its group nor others may write it.
func checkRootOnly(described string, info fileInfo) error {
	if err := checkRootOwned(described, info); err != nil {
		return err
	}
	if info.mode.Perm()&0o022 != 0 {
		return fmt.Errorf("%s is writable by its group or others (mode %s)", described, info.mode.Perm())
	}
	return nil
}

// checkRootOwned checks that root owns the file described by info.
func checkRootOwned(described string, info fileInfo) error {
	if !info.ownerKnown {
		return fmt.Errorf("cannot tell the owner of %s", described)
	}
	if info.uid != 0 {
		return fmt.Errorf("%s is owned by uid %d, not root", described, info.uid)
	}
	return nil
}

// osInspector is the fileInspector of the machine the process runs on.
type osInspector struct{}

func (osInspector) Lstat(path string) (fileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return fileInfo{}, err
	}
	uid, ok := fileOwner(info)
	return fileInfo{mode: info.Mode(), uid: uid, ownerKnown: ok}, nil
}

func (osInspector) Readlink(path string) (string, error) {
	return os.Readlink(path)
}
