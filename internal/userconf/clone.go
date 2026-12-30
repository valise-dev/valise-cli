package userconf

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/valise-dev/valise-cli/internal/gitconfig"
	"github.com/valise-dev/valise-cli/internal/manifest"
)

// CloneDir is where an https:// dotfiles source is cloned, relative to the
// home directory.
const CloneDir = ".dotfiles"

// gitProgram is the program that clones the dotfiles.
const gitProgram = "git"

// Clone is the clone of an https:// dotfiles source that unpack makes
// before it places the dotfiles.
type Clone struct {
	// URL is the source, an https:// URL without credentials.
	URL string
	// Dest is ~/.dotfiles, in the home directory with its links resolved.
	Dest string
	// Shown is Dest for display, with ~ for the home directory.
	Shown string
	// Git is the git program found when planned; empty when
	// GitAfterInstall.
	Git string
	// GitAfterInstall means git is not installed yet but the plan
	// installs it: it is looked for again after the packages.
	GitAfterInstall bool
}

// ProgramFinder finds the programs valise runs from the system
// directories only, never PATH, and only when root alone can change them.
// platform.OSSystem implements it.
type ProgramFinder interface {
	// LookRootProgram returns the absolute path of the program name. A
	// program that is not there is an error wrapping fs.ErrNotExist.
	LookRootProgram(name string) (string, error)
}

// FindCloneGit returns the git program that clones the dotfiles: the one
// in the system directories, owned and writable by root alone. It runs as
// the user, but a git the user (or anything running as the user) can
// replace would run with the network and the home directory at its
// disposal before valise could check the clone. Not finding it is an
// error wrapping fs.ErrNotExist.
func FindCloneGit(f ProgramFinder) (string, error) {
	return f.LookRootProgram(gitProgram)
}

// GitPackage is what the plan does with the package of git.
type GitPackage struct {
	// Planned is true when the plan installs it: a git not installed yet is
	// then found after the packages (Clone.GitAfterInstall).
	Planned bool
	// Installed names the package of [tools] with its version, such as
	// "git (1:2.47.3-0+deb13u1)", when it is installed already and left out
	// of the plan; empty otherwise.
	Installed string
}

// PlanClone looks for the git program of the clone of d, when d holds
// one, and returns its problem, with the path dotfiles.source.
func (d *Dotfiles) PlanClone(f ProgramFinder, pkg GitPackage) manifest.Issues {
	if d == nil || d.Clone == nil {
		return nil
	}
	if f == nil {
		return manifest.Issues{{Severity: manifest.Error, Path: "dotfiles.source", Message: "cannot look for git to clone the dotfiles"}}
	}
	git, err := FindCloneGit(f)
	switch {
	case err == nil:
		d.Clone.Git = git
		return nil
	case errors.Is(err, fs.ErrNotExist) && pkg.Planned:
		d.Clone.GitAfterInstall = true
		return nil
	case errors.Is(err, fs.ErrNotExist) && pkg.Installed != "":
		err = fmt.Errorf("%w, although the package %s of [tools] is installed; unpack needs git to clone the dotfiles: "+
			"install the package again yourself", err, pkg.Installed)
	case errors.Is(err, fs.ErrNotExist):
		err = fmt.Errorf("%w; unpack needs git to clone the dotfiles: add git to [tools], or install it first", err)
	default:
		err = fmt.Errorf("git cannot clone the dotfiles: %w", err)
	}
	return manifest.Issues{{Severity: manifest.Error, Path: "dotfiles.source", Message: err.Error()}}
}

// Command is a program to run without a shell, with its arguments and its
// whole environment.
type Command struct {
	// Path is the absolute path of the program.
	Path string
	// Args are the arguments, without the program name.
	Args []string
	// Env is the environment, as "NAME=value" entries.
	Env []string
}

// CloneCommand returns the command that clones the repository at url into
// the directory dir with the git program at git, in the environment
// environ (as os.Environ returns it). Only the https protocol is allowed,
// for the clone and anything it redirects to; hooks, submodules and the
// system configuration are not used; no credential helper runs and git
// never prompts, so only a public repository clones: one that needs
// credentials fails (clone it yourself and set source to its path). The
// variables of environ that start with GIT_, and SSH_ASKPASS, are dropped,
// so that none changes where or how git clones.
func CloneCommand(git, url, dir string, environ []string) Command {
	env := make([]string, 0, len(environ)+3)
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "GIT_") || name == "SSH_ASKPASS" {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=")
	return Command{
		Path: git,
		Args: []string{
			"-c", "protocol.allow=never",
			"-c", "protocol.https.allow=always",
			"-c", "core.hooksPath=/dev/null",
			"-c", "submodule.recurse=false",
			"-c", "credential.helper=",
			"clone", "--no-recurse-submodules", "--", url, dir,
		},
		Env: env,
	}
}

// CloneRun is a clone being made: git clones into Temp, a new directory
// next to the destination, which Finish then renames into place, or Abort
// removes.
type CloneRun struct {
	Clone *Clone
	// Temp is the directory git clones into.
	Temp string
	// Command runs git; the caller runs it, so that it gets the signals.
	Command Command
}

// tempPrefix returns the start of the name of the temporary directories
// of the clone into dest.
func tempPrefix(dest string) string {
	return "." + path.Base(dest) + ".valise-"
}

// StartClone prepares the clone c with the git program at git (found with
// FindCloneGit, after the packages are installed) and the environment
// environ: it checks that the destination still does not exist (else an
// error wrapping ErrChanged) and that it is in the home directory, and
// creates the temporary directory, mode 0700, that git clones into.
func StartClone(c *Clone, git string, environ []string, ctx Context, m Machine, w DotfilesWriter) (*CloneRun, error) {
	if err := checkCloneSpec(c); err != nil {
		return nil, err
	}
	if !path.IsAbs(git) {
		return nil, fmt.Errorf("git %q is not an absolute path", git)
	}
	home, err := resolveHome(ctx, m)
	if err != nil {
		return nil, err
	}
	if path.Dir(c.Dest) != home {
		return nil, fmt.Errorf("%s is no longer in your home directory %s: %w", c.Dest, home, ErrChanged)
	}
	if _, err := m.Lstat(c.Dest); err == nil {
		return nil, fmt.Errorf("%s now exists: %w", c.Shown, ErrChanged)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("cannot read %s: %w", c.Shown, err)
	}
	tmp, err := w.MkdirTemp(home, tempPrefix(c.Dest)+"*")
	if err != nil {
		return nil, fmt.Errorf("create a directory to clone %s into: %w", c.Shown, err)
	}
	r := &CloneRun{Clone: c, Temp: tmp}
	if !r.ownsTemp() {
		return nil, fmt.Errorf("the directory to clone into, %s, is not next to %s", tmp, c.Shown)
	}
	r.Command = CloneCommand(git, c.URL, tmp, environ)
	return r, nil
}

// checkCloneSpec checks that c names a URL and a clean absolute
// destination.
func checkCloneSpec(c *Clone) error {
	if c == nil || c.URL == "" || !path.IsAbs(c.Dest) || path.Clean(c.Dest) != c.Dest {
		return errors.New("no clone to make")
	}
	return nil
}

// ownsTemp reports whether r.Temp is a temporary directory of the clone:
// in the directory of the destination, with the name StartClone gives.
func (r *CloneRun) ownsTemp() bool {
	return path.Dir(r.Temp) == path.Dir(r.Clone.Dest) &&
		strings.HasPrefix(path.Base(r.Temp), tempPrefix(r.Clone.Dest)) &&
		path.Clean(r.Temp) == r.Temp
}

// Finish checks the clone git made in r.Temp, once the command succeeded:
// a repository whose origin is the URL. Then it removes the write
// permission of the group and of others from the directories and files
// of the clone (see restrictClone), whatever the umask git ran with, and
// renames it to the destination, which must still not exist (else an
// error wrapping ErrChanged). On an error, the temporary directory stays:
// call Abort.
func (r *CloneRun) Finish(ctx Context, m DotfilesMachine, w DotfilesWriter) error {
	if !r.ownsTemp() {
		return fmt.Errorf("%s is not a directory of the clone", r.Temp)
	}
	if _, err := checkClone(r.Temp, r.Temp, r.Clone.URL, ctx, m); err != nil {
		return fmt.Errorf("the clone of %s: %w", r.Clone.URL, err)
	}
	if err := r.restrictClone(ctx, m, w); err != nil {
		return fmt.Errorf("remove the write permission of the group and others from the clone of %s: %w", r.Clone.URL, err)
	}
	if _, err := m.Lstat(r.Clone.Dest); err == nil {
		return fmt.Errorf("%s now exists: %w", r.Clone.Shown, ErrChanged)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("cannot read %s: %w", r.Clone.Shown, err)
	}
	if err := w.Rename(r.Temp, r.Clone.Dest); err != nil {
		return fmt.Errorf("move the clone to %s: %w", r.Clone.Shown, err)
	}
	return nil
}

// Abort removes the temporary directory of r, after the command failed or
// a signal stopped it, or Finish failed. Only a directory StartClone made
// is removed.
func (r *CloneRun) Abort(w DotfilesWriter) error {
	if !r.ownsTemp() {
		return fmt.Errorf("%s is not a directory of the clone; not removed", r.Temp)
	}
	if err := w.RemoveAll(r.Temp); err != nil {
		return fmt.Errorf("remove %s: %w", r.Temp, err)
	}
	return nil
}

// checkClone checks that the directory dir, shown as shown, is a git
// repository of the user whose origin is url, reading its configuration
// file (never running git), and returns dir with its links resolved. The
// origin read is never shown: it may hold credentials.
func checkClone(dir, shown, url string, ctx Context, m Machine) (string, error) {
	notClone := func(why string) error {
		return fmt.Errorf("%s exists and is not a clone of %s (%s); move it away or set source to its path", shown, url, why)
	}
	root, info, err := Resolve(m, dir)
	switch {
	case err != nil:
		return "", fmt.Errorf("cannot resolve %s: %w", shown, err)
	case info == nil:
		return "", notClone("a symbolic link to nothing")
	case !info.IsDir():
		return "", notClone("not a directory")
	}
	if uid, ok := m.Owner(info); !ok || int64(uid) != int64(ctx.UID) {
		return "", notClone("owned by another user")
	}
	gitDir := path.Join(root, ".git")
	gi, err := m.Lstat(gitDir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", notClone("no .git directory")
	case err != nil:
		return "", fmt.Errorf("cannot read %s/.git: %w", shown, err)
	case !gi.IsDir():
		return "", notClone(".git is not a directory")
	}
	config := path.Join(gitDir, "config")
	f, err := readUserFile(ctx.Home, config, shown+"/.git/config", "valise does not use that clone", ctx, m)
	switch {
	case err != nil:
		return "", err
	case f.info == nil:
		return "", notClone("no .git/config")
	}
	cfg, err := gitconfig.Parse(f.content)
	if err != nil {
		return "", notClone(".git/config cannot be read")
	}
	if origin, ok := cfg.Get("remote", "origin", "url"); !ok || !sameRepository(origin, url) {
		return "", notClone("its origin is another URL")
	}
	return root, nil
}

// sameRepository reports whether the origin of a clone and the source URL
// name the same repository: equal once a trailing "/", then a trailing
// ".git", are removed from both, and nothing else.
func sameRepository(origin, url string) bool {
	return trimRepository(origin) == trimRepository(url)
}

// trimRepository removes a trailing "/", then a trailing ".git", from u.
func trimRepository(u string) string {
	return strings.TrimSuffix(strings.TrimSuffix(u, "/"), ".git")
}
