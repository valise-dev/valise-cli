package packing

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"

	"github.com/valise-dev/valise-cli/internal/gitconfig"
	"github.com/valise-dev/valise-cli/internal/manifest"
)

// Field is a value of [shell], [git] or [dotfiles], named by its path in
// valise.toml.
type Field string

// The fields of the identity sections, in the order of the file.
const (
	FieldShell     Field = "shell.default"
	FieldGitName   Field = "git.name"
	FieldGitEmail  Field = "git.email"
	FieldGitBranch Field = "git.default_branch"
	FieldDotfiles  Field = "dotfiles.source"
)

// IdentityFields returns the fields of Identity, in the order of the file.
func IdentityFields() []Field {
	return []Field{FieldShell, FieldGitName, FieldGitEmail, FieldGitBranch, FieldDotfiles}
}

// Section returns the section of f: "shell", "git" or "dotfiles".
func (f Field) Section() string {
	section, _, _ := strings.Cut(string(f), ".")
	return section
}

// Key returns the key of f in its section, such as "default_branch".
func (f Field) Key() string {
	_, key, _ := strings.Cut(string(f), ".")
	return key
}

// Identity holds the values of [shell], [git] and [dotfiles] that pack
// writes: the login shell, the git identity and the dotfiles repository
// of the user. An empty value is not written.
type Identity struct {
	Shell            string
	GitName          string
	GitEmail         string
	GitDefaultBranch string
	Dotfiles         string
}

// Get returns the value of f.
func (id Identity) Get(f Field) string {
	switch f {
	case FieldShell:
		return id.Shell
	case FieldGitName:
		return id.GitName
	case FieldGitEmail:
		return id.GitEmail
	case FieldGitBranch:
		return id.GitDefaultBranch
	case FieldDotfiles:
		return id.Dotfiles
	}
	return ""
}

// With returns id with f set to v.
func (id Identity) With(f Field, v string) Identity {
	switch f {
	case FieldShell:
		id.Shell = v
	case FieldGitName:
		id.GitName = v
	case FieldGitEmail:
		id.GitEmail = v
	case FieldGitBranch:
		id.GitDefaultBranch = v
	case FieldDotfiles:
		id.Dotfiles = v
	}
	return id
}

// Note is something the review says about a section pack reads, such as
// why it was not captured.
type Note struct {
	// Section is "shell", "git" or "dotfiles".
	Section string
	Text    string
}

// LeftOut is a value pack read but does not write, and why. The value
// itself is never kept: it may be a secret.
type LeftOut struct {
	// Field is the path of the value, such as "git.email", "tools.node"
	// or "header".
	Field  string
	Reason string
}

// Env is what ReadIdentity takes from the environment.
type Env struct {
	// Home is the home directory of the user ($HOME).
	Home string
	// XDGConfigHome is $XDG_CONFIG_HOME, or empty.
	XDGConfigHome string
	// Shell is the login shell of the user ($SHELL).
	Shell string
	// ZDotDir is $ZDOTDIR, where zsh reads .zshrc from, or empty.
	ZDotDir string
}

// supportedShells are the shells [shell] default accepts.
var supportedShells = []manifest.ShellName{manifest.ShellBash, manifest.ShellZsh, manifest.ShellFish}

// dotfilesRepos are the git configuration files of the dotfiles
// repositories pack looks for, relative to the home directory, in order:
// the usual clones, then chezmoi and the bare repository of yadm.
var dotfilesRepos = []struct{ dir, config string }{
	{".dotfiles", ".dotfiles/.git/config"},
	{"dotfiles", "dotfiles/.git/config"},
	{".config/dotfiles", ".config/dotfiles/.git/config"},
	{".local/share/chezmoi", ".local/share/chezmoi/.git/config"},
	{".local/share/yadm/repo.git", ".local/share/yadm/repo.git/config"},
}

// ReadIdentity reads the identity of the user: the shell from env.Shell,
// the git name, email and default branch from the global git
// configuration ($XDG_CONFIG_HOME/git/config, then ~/.gitconfig, the
// later winning as with git) and the origin of the first dotfiles
// repository found. fsys is the file system rooted at "/", such as
// os.DirFS("/"); nil reads no file. It runs no program, follows no
// [include] and never fails: what cannot be read is not captured, with a
// note. The values are returned as read; Build checks them.
func ReadIdentity(fsys fs.FS, env Env) (Identity, []Note) {
	var id Identity
	var notes []Note
	if env.Shell != "" {
		name := path.Base(env.Shell)
		switch {
		case isSupportedShell(name):
			id.Shell = name
		default:
			notes = append(notes, Note{"shell", fmt.Sprintf(
				"$SHELL is %s, which valise cannot set as the default shell (bash, zsh or fish); not captured", env.Shell)})
		}
	}
	if fsys == nil {
		return id, notes
	}
	home := env.Home
	if home == "" || !path.IsAbs(home) {
		return id, append(notes, Note{"git", "$HOME is not an absolute path, so git and dotfiles are not captured"})
	}
	home = path.Clean(home)
	r := reader{fsys: fsys, home: home}
	git, gitNotes := r.git(env.XDGConfigHome)
	id.GitName, id.GitEmail, id.GitDefaultBranch = git.GitName, git.GitEmail, git.GitDefaultBranch
	notes = append(notes, gitNotes...)
	dotfiles, dotfilesNotes := r.dotfiles()
	id.Dotfiles = dotfiles
	return id, append(notes, dotfilesNotes...)
}

func isSupportedShell(name string) bool {
	for _, s := range supportedShells {
		if string(s) == name {
			return true
		}
	}
	return false
}

// reader reads the configuration files of a user.
type reader struct {
	fsys fs.FS
	home string
}

// git reads the git identity from the global configuration files.
func (r reader) git(xdgConfigHome string) (Identity, []Note) {
	xdg := path.Join(r.home, ".config")
	if xdgConfigHome != "" && path.IsAbs(xdgConfigHome) {
		xdg = path.Clean(xdgConfigHome)
	}
	var id Identity
	var notes []Note
	for _, file := range []string{path.Join(xdg, "git", "config"), path.Join(r.home, ".gitconfig")} {
		cfg, found, err := r.config(file)
		if err != nil {
			return Identity{}, append(notes, Note{"git", fmt.Sprintf("%s: %s; [git] not captured", r.shown(file), err)})
		}
		if !found {
			continue
		}
		if cfg.Includes {
			notes = append(notes, Note{"git", fmt.Sprintf(
				"%s: include.path not followed; values set only in included files are not captured", r.shown(file))})
		}
		for _, v := range []struct {
			section, key string
			dst          *string
		}{
			{"user", "name", &id.GitName},
			{"user", "email", &id.GitEmail},
			{"init", "defaultBranch", &id.GitDefaultBranch},
		} {
			if value, ok := cfg.Get(v.section, "", v.key); ok {
				*v.dst = value
			}
		}
	}
	return id, notes
}

// dotfiles returns the origin URL of the first dotfiles repository
// found, when it is an https:// URL or a git@ address. A candidate that
// cannot be read is skipped; its error is noted only when no repository
// is found. A .git file (a worktree or a gitdir: link) is not followed.
func (r reader) dotfiles() (string, []Note) {
	var notes, errNotes []Note
	for _, repo := range dotfilesRepos {
		file := path.Join(r.home, repo.config)
		shown := r.shown(path.Join(r.home, repo.dir))
		if gitDir, ok := strings.CutSuffix(repo.config, "/config"); ok && path.Base(gitDir) == ".git" {
			info, err := fs.Stat(r.fsys, strings.TrimPrefix(path.Join(r.home, gitDir), "/"))
			if err == nil && !info.IsDir() {
				notes = append(notes, Note{"dotfiles", fmt.Sprintf("%s/.git is a file: gitdir file not followed", shown)})
				continue
			}
		}
		cfg, found, err := r.config(file)
		if err != nil {
			errNotes = append(errNotes, Note{"dotfiles", fmt.Sprintf("%s: %s; not captured", r.shown(file), err)})
			continue
		}
		if !found {
			continue
		}
		url, ok := cfg.Get("remote", "origin", "url")
		switch {
		case !ok || url == "":
			return "", append(notes, Note{"dotfiles", fmt.Sprintf("%s has no remote \"origin\"; not captured", shown)})
		case !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "git@"):
			// The URL is not shown: it may hold credentials.
			return "", append(notes, Note{"dotfiles", fmt.Sprintf(
				"the origin of %s is not an https:// URL or a git@ address; not captured", shown)})
		}
		return url, append(notes, Note{"dotfiles", fmt.Sprintf("found %s; written only when checked or with --dotfiles", shown)})
	}
	return "", append(notes, errNotes...)
}

// errNotRegular is returned for a configuration file that is not a
// regular file, such as a device or a FIFO, or a link to one.
var errNotRegular = errors.New("not a regular file")

// config reads and parses the git configuration file at the absolute
// path file. found is false when it does not exist. A symbolic link is
// followed, but only to a regular file of at most gitconfig.MaxSize bytes.
func (r reader) config(file string) (cfg gitconfig.Config, found bool, err error) {
	data, found, err := readRegular(r.fsys, file, gitconfigLimit)
	if err != nil || !found {
		return gitconfig.Config{}, false, err
	}
	cfg, err = gitconfig.Parse(data)
	if err != nil {
		return gitconfig.Config{}, false, err
	}
	return cfg, true, nil
}

// sizeLimit is the largest file of a kind pack reads, in bytes, and the
// error of a larger one.
type sizeLimit struct {
	max      int64
	tooLarge error
}

// gitconfigLimit is the size limit of a git configuration file.
var gitconfigLimit = sizeLimit{max: gitconfig.MaxSize, tooLarge: gitconfig.ErrTooLarge}

// readRegular returns the content of the file at the absolute path file
// of fsys. found is false when it does not exist. A symbolic link is
// followed, but only to a regular file of at most size.max bytes; a
// larger one is the error size.tooLarge.
func readRegular(fsys fs.FS, file string, size sizeLimit) (data []byte, found bool, err error) {
	limit, tooLarge := size.max, size.tooLarge
	name := strings.TrimPrefix(file, "/")
	info, err := fs.Stat(fsys, name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, false, nil
	case err != nil:
		return nil, false, cause(err)
	case !info.Mode().IsRegular():
		return nil, false, errNotRegular
	case info.Size() > limit:
		return nil, false, tooLarge
	}
	f, err := fsys.Open(name)
	if err != nil {
		return nil, false, cause(err)
	}
	defer func() {
		// Read only: a failed close loses nothing.
		_ = f.Close()
	}()
	// Checked again on the open file: it may have changed since.
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, false, errNotRegular
	}
	data, err = io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, false, fmt.Errorf("read: %w", cause(err))
	}
	if int64(len(data)) > limit {
		return nil, false, tooLarge
	}
	return data, true, nil
}

// shown is file as the review shows it: ~/ for the home directory.
func (r reader) shown(file string) string {
	if rel, ok := strings.CutPrefix(file, r.home+"/"); ok {
		return "~/" + rel
	}
	return file
}

// cause is the error of a file operation without its path, which the
// note already shows.
func cause(err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	return err
}
