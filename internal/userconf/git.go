package userconf

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path"

	"github.com/valise-dev/valise-cli/internal/gitconfig"
	"github.com/valise-dev/valise-cli/internal/manifest"
)

// GitState is what unpack does with the git configuration file.
type GitState int

// Git states.
const (
	// GitCreateFile means there is no global git configuration file:
	// unpack creates ~/.gitconfig with the values.
	GitCreateFile GitState = iota
	// GitUpdate means unpack sets values in the file.
	GitUpdate
	// GitUnchanged means the file already holds the values.
	GitUnchanged
)

// GitKey is a value of [git] and the git variable it sets.
type GitKey struct {
	// Path is where the value is in the manifest, such as "git.name".
	Path string
	// Section and Key name the git variable, such as "user" and "name".
	Section, Key string
	// Want is the value of the manifest; Current the value of the file,
	// when HasCurrent.
	Want, Current string
	HasCurrent    bool
}

// Variable returns the git variable of k, such as "user.name".
func (k GitKey) Variable() string { return k.Section + "." + k.Key }

// Git is the plan of [git]: the values set in the global git
// configuration file of the user, which valise edits itself, never
// running git.
type Git struct {
	// File is the configuration file: ~/.gitconfig when it exists, else
	// $XDG_CONFIG_HOME/git/config (or ~/.config/git/config) when it
	// exists, else ~/.gitconfig, which unpack creates.
	File string
	// Target is File with its symbolic links resolved: the file written.
	Target string
	// Shown is File for display, with ~ for the home directory.
	Shown string
	// Keys are the values of [git], in the order name, email,
	// default_branch; only those the manifest sets.
	Keys  []GitKey
	State GitState
	// Includes is true when the file has [include] or [includeIf]
	// sections, whose files valise does not read.
	Includes bool
	// Mode is the mode of the file once written: the mode it has, or
	// 0644 for a new file.
	Mode fs.FileMode
}

// newGitMode is the mode of a new git configuration file, the one git
// itself gives it with the default umask: it holds no secret.
const newGitMode fs.FileMode = 0o644

// errGitDoesNotWrite ends the errors about a git configuration file valise
// refuses.
const errGitDoesNotWrite = "valise does not write there. Set these values with git config yourself, or remove [git]"

// gitKeys returns the keys g sets, in the order of the schema.
func gitKeys(g manifest.Git) []GitKey {
	var keys []GitKey
	add := func(field string, v *string, section, key string) {
		if v != nil {
			keys = append(keys, GitKey{Path: "git." + field, Section: section, Key: key, Want: *v})
		}
	}
	add("name", g.Name, "user", "name")
	add("email", g.Email, "user", "email")
	add("default_branch", g.DefaultBranch, "init", "defaultBranch")
	return keys
}

// edits returns the edits that set the keys of g.
func (g *Git) edits() []gitconfig.Edit {
	edits := make([]gitconfig.Edit, len(g.Keys))
	for i, k := range g.Keys {
		edits[i] = gitconfig.Edit{Section: k.Section, Key: k.Key, Value: k.Want}
	}
	return edits
}

// PlanGit returns the plan of [git] for this machine, nil when g sets no
// value, and its problems. Errors: no home directory, a configuration
// file outside the home directory once its links are resolved, not a
// regular file, owned by another user or larger than 1 MiB, a symbolic
// link to nothing, a file git would not read, and a variable set more
// than once in it. Warnings: the file includes other files, which may set
// the values again; $GIT_CONFIG_GLOBAL makes git read another file.
func PlanGit(g manifest.Git, ctx Context, m Machine) (*Git, manifest.Issues) {
	keys := gitKeys(g)
	if len(keys) == 0 {
		return nil, nil
	}
	var issues manifest.Issues
	problem := func(sev manifest.Severity, format string, args ...any) {
		issues = append(issues, manifest.Issue{Severity: sev, Path: "git", Message: fmt.Sprintf(format, args...)})
	}
	plan := &Git{Keys: keys}
	if ctx.Home == "" || !path.IsAbs(ctx.Home) {
		problem(manifest.Error, "the home directory is not known ($HOME is empty or not an absolute path), "+
			"so valise cannot find your git configuration file")
		return plan, issues
	}
	file, err := gitFile(ctx, m)
	if err != nil {
		problem(manifest.Error, "%s", err)
		return plan, issues
	}
	plan.File, plan.Shown = file, shownPath(file, ctx.Home)
	f, err := readUserFile(ctx.Home, plan.File, plan.Shown, errGitDoesNotWrite, ctx, m)
	if err != nil {
		problem(manifest.Error, "%s", err)
		return plan, issues
	}
	plan.Target = f.target
	out, cfg, err := plan.edit(f.content)
	if err != nil {
		problem(manifest.Error, "%s", err)
		return plan, issues
	}
	for i, k := range plan.Keys {
		plan.Keys[i].Current, plan.Keys[i].HasCurrent = cfg.Get(k.Section, "", k.Key)
	}
	plan.Includes = cfg.Includes
	switch {
	case f.info == nil:
		plan.State, plan.Mode = GitCreateFile, newGitMode
	case bytes.Equal(out, f.content):
		plan.State, plan.Mode = GitUnchanged, f.info.Mode().Perm()
	default:
		plan.State, plan.Mode = GitUpdate, f.info.Mode().Perm()
	}
	if g := ctx.GitConfigGlobal; g != "" {
		problem(manifest.Warning, "GIT_CONFIG_GLOBAL is set: git reads %s instead of your global configuration files, "+
			"and valise writes these values to %s", g, plan.Shown)
	}
	if plan.Includes {
		problem(manifest.Warning, "%s has [include] or [includeIf] sections; valise does not read the files they include, "+
			"which may set these values again", plan.Shown)
	}
	return plan, issues
}

// gitFile returns the global git configuration file valise edits, as
// git config --global chooses it: ~/.gitconfig when it exists (a symbolic
// link counts), else the XDG one when it exists, else ~/.gitconfig.
func gitFile(ctx Context, m Machine) (string, error) {
	home := path.Clean(ctx.Home)
	dotfile := path.Join(home, ".gitconfig")
	config := path.Join(home, ".config")
	if x := ctx.Rc.XDGConfigHome; x != "" && path.IsAbs(x) {
		config = path.Clean(x)
	}
	for _, f := range []string{dotfile, path.Join(config, "git", "config")} {
		_, err := m.Lstat(f)
		switch {
		case err == nil:
			return f, nil
		case !errors.Is(err, fs.ErrNotExist):
			return "", fmt.Errorf("cannot read %s: %w", shownPath(f, home), err)
		}
	}
	return dotfile, nil
}

// edit returns content, the file as read, with the values of g set, and
// content parsed.
func (g *Git) edit(content []byte) ([]byte, gitconfig.Config, error) {
	cfg, err := gitconfig.Parse(content)
	if err != nil {
		return nil, cfg, fmt.Errorf("%s %w; valise does not rewrite a file git would not read", g.Shown, err)
	}
	out, err := gitconfig.Set(content, g.edits())
	if err != nil {
		return nil, cfg, fmt.Errorf("%s: %w", g.Shown, err)
	}
	return out, cfg, nil
}

// ApplyGit sets the values of g in the git configuration file as the
// user, and reports whether it wrote it. The file is resolved, checked,
// read and edited again first: it must resolve where the plan said
// (else an error wrapping ErrChanged). It is written atomically, keeping
// its mode, and not at all when its content would not change; a new file
// gets mode 0644. Errors never hold a value.
func ApplyGit(g *Git, ctx Context, m Machine, w Writer) (changed bool, err error) {
	f, err := readUserFile(ctx.Home, g.File, g.Shown, errGitDoesNotWrite, ctx, m)
	if err != nil {
		return false, err
	}
	if f.target != g.Target {
		return false, fmt.Errorf("%s now resolves to %s: %w", g.Shown, f.target, ErrChanged)
	}
	out, _, err := g.edit(f.content)
	if err != nil {
		return false, err
	}
	mode := newGitMode
	if f.info != nil {
		if bytes.Equal(out, f.content) {
			return false, nil
		}
		mode = f.info.Mode().Perm()
	}
	if err := w.WriteFileAtomic(f.target, out, mode); err != nil {
		return false, fmt.Errorf("write %s: %w", g.Shown, err)
	}
	return true, nil
}
