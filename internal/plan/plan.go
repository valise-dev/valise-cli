// Package plan builds the install plan of a valise.toml manifest: what
// valise unpack would do on this machine, step by step, without doing it.
//
// It is an application-level package like catalogcheck: it bridges the
// manifest and the catalog domains, and only reads them. It runs nothing:
// commands are data (argument vectors) that a presenter shows and unpack
// runs. Verify checks the packages against the package manager
// through a Querier, implemented outside this package.
package plan

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/shellquote"
	"github.com/valise-dev/valise-cli/internal/userconf"
)

// Facts are what the plan needs to know about the machine besides its
// target.
type Facts struct {
	// Systemd is true when services can be managed with systemctl.
	Systemd bool
	// WSL is true when Linux runs inside Windows Subsystem for Linux, which
	// changes how systemd is turned on.
	WSL bool
}

// Plan is what unpack would do, in the order it would do it.
type Plan struct {
	// Target is the platform the plan is for.
	Target catalog.Target
	// Repos are the third-party apt repositories to add, each once. Adding
	// one needs root: unpack writes the files of RepoFiles.
	Repos []Repo
	// Configured are the repositories the tools need that are already
	// configured on this machine, so they are not added again; see
	// WithoutConfiguredRepos.
	Configured []Repo
	// Update refreshes the apt package lists after adding Repos. It is nil
	// when no repository is added.
	Update *Command
	// Packages are the packages to install, one per tool, sorted by tool
	// id.
	Packages []Package
	// Install are the commands that install Packages: one for apt, dnf and
	// pacman; for brew one for the formulae and one for the casks.
	Install []Command
	// Installed are the tools left out of Packages because their package
	// is installed already as [tools] asks, sorted by tool id; see
	// WithoutPresent and Verify.
	Installed []InstalledTool
	// Locales are the locales of [env_vars] this machine does not have,
	// generated as root after the packages; nil when none is missing. See
	// AddLocales.
	Locales *Locales
	// Services are the services to enable and start, sorted by tool id.
	Services []Service
	// Running are the services left out of Services because they are
	// enabled and running already, sorted by tool id; see WithoutPresent.
	Running []Service
	// Skipped are the ids of the tools whose platforms leave out this
	// operating system, sorted.
	Skipped []string
	// Hooks are the hooks.post_unpack commands, exactly as written. unpack
	// asks a separate confirmation, or needs --allow-hooks without a
	// terminal, before running them.
	Hooks []string
	// Dotfiles is the plan of [dotfiles], nil without the section; see
	// Configure. unpack applies it first of the configuration of the
	// account: a clone, when the source is an https:// URL not cloned yet,
	// asks its own confirmation.
	Dotfiles *userconf.Dotfiles
	// Folders are the folders of [folders], sorted by path; see Configure.
	Folders []userconf.Folder
	// Env is the plan of [env_vars], nil without variables; see
	// Configure.
	Env *userconf.Env
	// Shell is the plan of [shell], nil when the login shell is not
	// planned; see Configure. When it changes the login shell, its
	// Command is the last of Steps.
	Shell *LoginShell
	// Git is the plan of [git], nil without values; see Configure.
	Git *userconf.Git
	// Mise is the plan of [mise], nil without the section; see Configure.
	// unpack runs its command as the user after git, with its own
	// confirmation; when [mise] declares tools, installed already or not,
	// Env also activates mise.
	Mise *Mise
	// miseInstalled is Present.Mise, which WithoutPresent keeps for
	// Configure and ConfigureAfterClone.
	miseInstalled map[string]string
	// NotPlanned names the manifest sections present in the file that the
	// plan does not handle yet, such as "ports" or "firewall".
	NotPlanned []string
	// Checked is true when Verify checked Packages against the package
	// manager; each Package then has its Check.
	Checked bool
}

// HasSteps reports whether the plan installs, enables or changes
// anything as root: the steps that may need root.
func (p Plan) HasSteps() bool {
	return len(p.Repos) > 0 || len(p.Install) > 0 || p.Locales.HasSteps() || len(p.Services) > 0 || p.Shell.Changes()
}

// HasChanges reports whether applying the plan changes the machine,
// hooks aside: steps to run, a dotfiles repository to clone or a dotfile
// to place, a folder to create, an rc file whose valise block is not
// known to hold these variables already, a git configuration file to
// write, or tools to install with mise.
func (p Plan) HasChanges() bool {
	return p.HasSteps() || p.Dotfiles.Changes() || p.FoldersToCreate() > 0 || (p.Env != nil && p.Env.State != userconf.EnvUnchanged) ||
		(p.Git != nil && p.Git.State != userconf.GitUnchanged) || p.Mise.HasChanges()
}

// FoldersToCreate returns how many of Folders do not exist yet.
func (p Plan) FoldersToCreate() int {
	n := 0
	for _, f := range p.Folders {
		if f.State == userconf.FolderCreate {
			n++
		}
	}
	return n
}

// Steps returns the commands of the plan in the order unpack runs them:
// apt-get update when repositories are added, the install commands, the
// commands that generate the locales (Locales.Commands), the commands
// that enable services, then the one that changes the login
// shell, after the shell is installed. Writing the files that add the
// repositories (RepoFiles) comes before them and is not a command of this
// list: unpack writes each file with KeyringDirCommand and
// InstallFileCommand, giving its content on standard input.
func (p Plan) Steps() []Command {
	var steps []Command
	if p.Update != nil {
		steps = append(steps, *p.Update)
	}
	steps = append(steps, p.Install...)
	steps = append(steps, p.Locales.Commands()...)
	for _, s := range p.Services {
		steps = append(steps, s.Command)
	}
	if p.Shell.Changes() {
		steps = append(steps, p.Shell.Command)
	}
	return steps
}

// Repo is a third-party apt repository to add.
type Repo struct {
	catalog.ResolvedRepo
	// Tools are the ids of the tools that need it.
	Tools []string
}

// Package is the package that installs one tool.
type Package struct {
	ToolID string
	// Name is the apt, dnf or pacman package, or the brew formula or cask.
	Name string
	// Cask is true when Name is a brew cask.
	Cask bool
	// MinorPrefix is the minor or patch version asked for with apt, such as
	// "16.4", or the one of a Dependency (Requested), which may be a major;
	// empty otherwise. Verify picks the newest matching version apt offers;
	// when the package comes from a repository not added yet, unpack picks
	// it after adding the repository.
	MinorPrefix string
	// VersionPrefix is the version asked for with dnf or pacman, such as
	// "22" or "16.4"; empty otherwise. Verify checks that the version the
	// package manager would install starts with it; it is never pinned.
	VersionPrefix string
	// Dependency is true when the package is installed already, but only
	// as a dependency of another one: installing it marks it as chosen by
	// the user. When it cannot be installed again without leaving the
	// version asked for, Verify moves it to Plan.Installed with a warning.
	// See WithoutPresent.
	Dependency bool
	// Installed is the installed version of a Dependency; empty otherwise.
	Installed string
	// Requested is the version prefix asked for of a Dependency, with any
	// package manager; empty for "latest" and "system", and when the
	// package is not a Dependency.
	Requested string
	// Check is what Verify found about the package; the zero value when
	// it was not checked.
	Check Check
	// versionPath is where problems about the version of the tool point
	// in the manifest, as Build reports them: "tools.<id>.version" in the
	// long form, else "tools.<id>". Empty when Build did not make the
	// package; Verify then uses the path of the tool.
	versionPath string
}

// Service is a service to enable and start.
type Service struct {
	ToolID string
	// Name is the systemd unit (apt, dnf, pacman) or the brew services
	// name.
	Name    string
	Command Command
}

// Command is one program run with its arguments, without a shell.
type Command struct {
	// Sudo is true when the command runs as root, through sudo.
	Sudo bool
	// Argv is the program and its arguments, without sudo.
	Argv []string
}

// Words returns the command as it is typed: Argv, preceded by "sudo" when
// Sudo is true.
func (c Command) Words() []string {
	if !c.Sudo {
		return slices.Clone(c.Argv)
	}
	return append([]string{"sudo"}, c.Argv...)
}

// plainWord is a word a POSIX shell reads literally without quotes.
var plainWord = regexp.MustCompile(`^[A-Za-z0-9@%+=:,./_-]+$`)

// String returns the command for display, as one line a POSIX shell would
// run: Words joined by spaces, with every word that is not plain quoted by
// shellquote.Quote. It does not escape non-printable characters; a
// presenter writing to a terminal must.
func (c Command) String() string {
	words := c.Words()
	shown := make([]string, len(words))
	for i, w := range words {
		shown[i] = displayWord(w)
	}
	return strings.Join(shown, " ")
}

func displayWord(w string) string {
	if plainWord.MatchString(w) {
		return w
	}
	q, err := shellquote.Quote(w)
	if err != nil {
		// Only a NUL gets here, which no shell word can hold; show it
		// escaped rather than hide it.
		return strconv.Quote(w)
	}
	return q
}
