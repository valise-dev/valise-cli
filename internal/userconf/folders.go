package userconf

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/valise-dev/valise-cli/internal/manifest"
)

// FolderState is what unpack does with a folder.
type FolderState int

// Folder states.
const (
	// FolderCreate means the folder does not exist and unpack creates it.
	FolderCreate FolderState = iota
	// FolderExists means the folder is already a directory.
	FolderExists
)

// Folder is a folder of [folders], planned for this machine.
type Folder struct {
	// Name is its key in [folders].
	Name string
	// Raw is the path as written in the manifest.
	Raw string
	// Path is the absolute path, with ~ and the templates expanded.
	Path string
	// Resolved is Path with its symbolic links resolved: what unpack
	// creates or finds.
	Resolved string
	State    FolderState
}

// folderMode is the mode of the folders unpack creates, before the umask.
const folderMode = 0o755

// PlanFolders returns the folders of [folders] for this machine, sorted by
// path, and the problems that keep one from being created: a path that
// cannot be expanded (unknown home directory, template without a value),
// that is or resolves into a system directory, or that exists and is not
// a directory. Each problem has the path folders.<name>.
func PlanFolders(folders map[string]string, ctx Context, m Machine) ([]Folder, manifest.Issues) {
	var (
		out    []Folder
		issues manifest.Issues
	)
	for _, name := range slices.Sorted(maps.Keys(folders)) {
		raw := folders[name]
		f, err := planFolder(name, raw, ctx, m)
		if err != nil {
			issues = append(issues, manifest.Issue{
				Severity: manifest.Error, Path: "folders." + manifest.QuoteKey(name), Message: err.Error(),
			})
			continue
		}
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b Folder) int { return strings.Compare(a.Path, b.Path) })
	return out, issues
}

// planFolder plans the folder name, written raw in the manifest.
func planFolder(name, raw string, ctx Context, m Machine) (Folder, error) {
	dir, err := folderPath(raw, ctx)
	if err != nil {
		return Folder{}, err
	}
	resolved, exists, err := resolveFolder(dir, ctx, m)
	if err != nil {
		return Folder{}, err
	}
	f := Folder{Name: name, Raw: raw, Path: dir, Resolved: resolved, State: FolderCreate}
	if exists {
		f.State = FolderExists
	}
	return f, nil
}

// folderPath returns the absolute, clean path of the folder written raw:
// templates expanded, ~ replaced by the home directory, checked as the
// manifest rules say.
func folderPath(raw string, ctx Context) (string, error) {
	dir, err := expand(raw, ctx.Templates)
	if err != nil {
		return "", err
	}
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		if ctx.Home == "" || !path.IsAbs(ctx.Home) {
			return "", errors.New("the home directory is not known ($HOME is empty or not an absolute path)")
		}
		dir = ctx.Home + dir[1:]
	}
	switch {
	case !path.IsAbs(dir):
		return "", fmt.Errorf("%s is not an absolute path once expanded", dir)
	case slices.Contains(strings.Split(dir, "/"), ".."):
		return "", fmt.Errorf("%s must not contain \"..\"", dir)
	}
	dir = path.Clean(dir)
	if why := systemBarrier(dir); why != "" {
		return "", fmt.Errorf("%s; folders cannot be system paths", why)
	}
	return dir, nil
}

// resolveFolder resolves dir and checks where it leads: never into a
// system directory, and to a directory when it exists.
func resolveFolder(dir string, ctx Context, m Machine) (resolved string, exists bool, err error) {
	resolved, info, err := Resolve(m, dir)
	if err != nil {
		return "", false, fmt.Errorf("cannot resolve %s: %w", dir, err)
	}
	resolved = unprivate(ctx.GOOS, resolved)
	switch sys, exact := manifest.SystemDir(resolved); {
	case sys == "":
	case exact:
		return "", false, fmt.Errorf("%s resolves to %s, a system directory; folders cannot be system paths", dir, resolved)
	default:
		return "", false, fmt.Errorf("%s resolves to %s, inside a system directory (%s); folders cannot be system paths", dir, resolved, sys)
	}
	if info == nil {
		return resolved, false, nil
	}
	if !info.IsDir() {
		return "", false, fmt.Errorf("%s exists and is not a directory", resolved)
	}
	return resolved, true, nil
}

// FolderResult is what ApplyFolders did with a folder.
type FolderResult struct {
	Folder Folder
	// Created is true when the folder was created, false when it was
	// already there or Err is set.
	Created bool
	Err     error
}

// ApplyFolders creates, as the user, the folders that do not exist, in
// order. Each folder is resolved and checked again first: when it now
// resolves elsewhere than in the plan, into a system directory or to a
// file, it is not created and its result has the error. It goes on with
// the next folder after an error.
func ApplyFolders(folders []Folder, ctx Context, m Machine, w Writer) []FolderResult {
	results := make([]FolderResult, 0, len(folders))
	for _, f := range folders {
		r := FolderResult{Folder: f}
		resolved, exists, err := resolveFolder(f.Path, ctx, m)
		switch {
		case err != nil:
			r.Err = err
		case resolved != f.Resolved:
			r.Err = fmt.Errorf("%s now resolves to %s, not %s as planned", f.Path, resolved, f.Resolved)
		case exists:
		default:
			if err := w.MkdirAll(resolved, folderMode); err != nil {
				r.Err = fmt.Errorf("create %s: %w", resolved, err)
			} else {
				r.Created = true
			}
		}
		results = append(results, r)
	}
	return results
}
