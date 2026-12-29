package cli

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/catalogcheck"
	"github.com/valise-dev/valise-cli/internal/machinecheck"
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/manifest/tomlfile"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
	"github.com/valise-dev/valise-cli/internal/rcblock"
	"github.com/valise-dev/valise-cli/internal/termsafe"
	"github.com/valise-dev/valise-cli/internal/userconf"
)

func newPlanCommand(global *globalOptions, deps dependencies) *cobra.Command {
	var noVerify bool
	cmd := &cobra.Command{
		Use:   "plan",
		Short: "Show what unpack would do, without changing anything",
		Long: `Show what unpack would do on this machine, without changing anything.

plan reads valise.toml, resolves its tools against the tool catalog for
this machine and prints, in order: the third-party apt repositories to
add (with their signing key fingerprint and the keyring and deb822
source files unpack writes for them, /etc/apt/keyrings/valise-<id>.gpg
and /etc/apt/sources.list.d/valise-<id>.sources) and the apt-get update
after them, the repositories already configured on this machine, which
are not added again, the commands that install the packages, the locales
of [env_vars] this machine does not have and the commands that generate
them, the services to enable, what is installed already and is left as it
is, the tools skipped because their platforms
leave out this system, the login shell of [shell] and the usermod
command that changes it, the dotfiles of [dotfiles] (the clone, the links or copies
to write, the files they replace and where those are moved, how many are
already in place), the folders of [folders] (to create, or already present),
the lines of the valise block that [env_vars] writes to the rc file of
your login shell, with the risky variables apart, the values of [git]
with the ones they replace, the tools of [mise] and the mise use command
that installs them, the hooks exactly as written (unpack asks a separate
confirmation, or needs --allow-hooks without a terminal, before running
them) and the sections plan does not handle yet. Steps that run as root
are shown with sudo.

What this machine has already is left out of the plan and listed under
"Already installed, left as they are", with the criterion of 'valise
check': the packages of [tools] installed with the version asked for
("latest" and "system" accept any version), the services of those tools
that are enabled and running, and the [mise] tools that are installed and
in the global mise configuration with the version asked for. The
repositories only those packages need are left out too. Versions are not
upgraded: use your package manager ('sudo apt-get upgrade', 'sudo dnf
upgrade', 'sudo pacman -Syu', 'brew upgrade') and 'mise upgrade'. With
apt and brew, a package installed only as a dependency of another one
stays in the plan, once: installing it marks it as chosen by you, so that
'apt-get autoremove' or 'brew autoremove' keeps it. That can upgrade it,
from any configured repository, but never out of the version asked for
("22", "16.4"). No repository is added for it, and when it cannot be
installed again within that version (it is not offered, it was not
checked, as with --no-verify, or apt has no package lists), it is left as
it is with a warning. What cannot be read is a warning and stays in the
plan.

The locales are the ones that LANG, LC_ALL and the LC_ categories
(LC_CTYPE, LC_TIME...) name and this machine does not have: locale -a does
not list them and locale charmap, run with LC_ALL=<name>, does not answer
with their codeset. With apt and pacman the line of the locale is enabled
in /etc/locale.gen, after a backup copy, and locale-gen runs; with apt,
the package locales is installed first when it is missing, and only then
is it known whether the system supports the locale. With dnf the package
glibc-langpack-<language> is installed. A locale the system does not
support, and any missing one on macOS, is a warning and is left out.
locale-gen removes the locales /etc/locale.gen does not enable: when it
runs, the ones that those variables name are enabled there too, and a
warning lists the others, which are left as they are.

[mise] lists tools that mise installs as your user, after the packages:
'mise use --global <tool>@<version>...', shown exactly as unpack runs it,
with the global mise configuration file it writes and only the tools not
installed yet. What is installed is read from the files mise uses without
your MISE_ variables, as unpack runs it. Only mise registry
short names (node, pnpm, opentofu...) are installed; entries with an
explicit backend (npm:, cargo:, aqua:, owner/repo...) are skipped with a
warning. mise must be installed in the system directories (/usr/sbin,
/usr/bin, /sbin, /bin, owned and writable by root alone; with Homebrew,
next to brew), never taken from PATH, or [tools] must install it
(mise = "latest", from the mise apt repository with apt, from extra with
pacman); otherwise the plan has an error. With dnf, valise cannot install
mise (it is only in the COPR repository jdxcode/mise): install it
yourself. The valise block of the rc file then also gets the line that
activates mise, with the absolute path of mise, such as
eval "$('/usr/bin/mise' activate bash)"; when the rest of the rc file
already activates mise, the plan warns.

The login shell ([shell] default) is changed with
'sudo usermod --shell <path> -- <user>', a step run as root after the
packages and services. The path is the one /etc/shells lists
(/usr/bin/<name>, /bin/<name> or /usr/local/bin/<name> first); a shell
that /etc/shells does not list is an error, unless the plan installs it:
its path is then read from /etc/shells after installing it. Your account
must be in /etc/passwd, else (LDAP, sssd...) the plan warns and changes
nothing; on macOS the login shell is not changed yet. The shell must be
an executable file. With [shell], [env_vars] go to the rc file of the
login shell of your account (the new one when it changes), not $SHELL.

[git] sets user.name, user.email and init.defaultBranch in your global
git configuration file, which valise edits itself, never running git:
~/.gitconfig when it exists, else $XDG_CONFIG_HOME/git/config (or
~/.config/git/config) when it exists, else a new ~/.gitconfig. Only the
lines of those values change, and a value already set is left as it is.
The file must be a regular file of yours inside your home directory,
once its links are resolved, that git can read and that sets each of
these values at most once; otherwise the plan has an error. Files it
includes ([include], [includeIf]) are not read: the plan warns.

[dotfiles] mirrors the dotfiles tree into your home directory, file by
file: every regular file under a top-level entry whose name starts with
"." (but .git, .github, .gitignore, .gitmodules and .gitattributes) goes
to ~/<its path in the tree>, as a symbolic link to it (mode = "symlink",
the default) or as a copy (mode = "copy"); the directories on the way
are created, never replaced by a link. A file already there that is not
that link or copy is moved first to
~/.local/state/valise/backup/<timestamp>/<path> (directories 0700). The
source is a path (relative to valise.toml, absolute, or ~/path), or an
https:// URL without credentials, cloned into ~/.dotfiles by the git of
the system directories (or, when [tools] installs it, after the
packages): only public repositories clone, with no credential helper, no
prompt, no hooks and no submodules. An existing ~/.dotfiles must be a
clone of that URL, used as it is. A git@ address is a warning: clone it
yourself and set source to its path. The tree must be yours or root's,
the files placed must resolve inside your home directory, and limits
apply (32 levels, 10000 entries, 16 MiB per copied file). Folders,
[env_vars] and [git] are planned against the files as the dotfiles leave
them: in symlink mode, the rc file or git configuration they link is
written in the dotfiles tree, and the plan says so; with a tree outside
your home directory, valise refuses to write those files. When the
dotfiles are cloned first, folders, env_vars, git and the [mise] tools to
install are planned again after the clone.

Folders and environment variables are written as your user, never with
sudo. ~ and the templates ({{ user.home }}, {{ user.name }},
{{ host.name }}, {{ os }}, {{ arch }}) are expanded with the values of
this machine, and symbolic links are resolved: a folder that is, or
leads into, a system directory, or that exists and is not a directory,
is an error. The variables go to the block between '# >>> valise >>>'
and '# <<< valise <<<' of ~/.bashrc (bash), $ZDOTDIR/.zshrc or ~/.zshrc
(zsh) or $XDG_CONFIG_HOME/fish/config.fish or ~/.config/fish/config.fish
(fish); the rest of the file is never changed. That file must be a
regular file of yours inside your home directory, once its links are
resolved, or not exist yet; otherwise, or when the file has more than one
valise block, the plan has an error. A ${secret:NAME} is shown as
written: unpack asks for its value, which is never shown. Risky
variables, those that change which programs run or how they run (PATH,
LD_PRELOAD, PS1, NODE_OPTIONS, proxies, TLS trust, package sources such
as GOPROXY or PIP_INDEX_URL...), are listed apart.

plan then checks the packages with the package manager, without updating
its package lists (apt-cache madison with apt; dnf -C repoquery, which
reads only the metadata cache, with dnf; pacman -Si, which reads the sync
databases, with pacman; brew info with Homebrew and auto-update off,
which may still download its formula index if it has none cached), and
shows the version each one would install. A minor
version such as "16.4" is resolved to the newest matching version and
pinned in the install command. Like apt by default, a version from a
backports suite is chosen only when no other source offers the package,
or a version of its minor. A package from a third-party repository that
is not added yet is checked, and its minor version chosen, after unpack
adds the repository; plan says so next to it. A repository whose
packages apt already offers from its URIs is already configured: it is
listed apart and not added again. A repository must publish packages for
the architecture of this machine, as dpkg --print-architecture prints it
(when dpkg cannot run, the one valise was built for, with a warning).
--no-verify skips these checks, so every repository the packages to
install need is listed to add.

With dnf (Fedora) and pacman (Arch Linux), valise adds no repository: a
tool that needs a third-party repository is not available. These package
managers install the version their repositories have; valise never pins
one with them. A version such as "22", "lts" or "16.4" is checked against
the version offered, and is an error when it does not match, or when the
package manager cannot be queried. With pacman, a package that
pacman.conf ignores (IgnorePkg, IgnoreGroup) is an error, and so is any
package when pacman cannot be queried. pacman never refreshes its sync
databases for valise (that would be a partial upgrade): when a package is
missing from them, run 'sudo pacman -Syu' first. dnf reads its metadata
cache: when it has none, run 'sudo dnf makecache'.

Problems go to stderr: errors for what cannot be installed here (a tool
not available with this package manager, a minor version with brew, a
repository without packages for this release or architecture, a package
or minor version the package manager does not offer) and warnings, such
as "latest" falling back to the distribution package, a service that
cannot be enabled because systemd is not running, or the package manager
that could not be queried (the plan is then shown unchecked).

Exit status is 0 when the plan has no errors (warnings allowed), 3 when
it has errors, 2 when valise.toml is invalid and 1 when the file cannot
be read, the catalog cannot be loaded or this machine is not supported.`,
		GroupID: groupAdvanced,
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runPlan(global.file, !noVerify, deps, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().BoolVar(&noVerify, "no-verify", false, "do not check packages and versions with the package manager")
	return cmd
}

// runPlan prints the plan of the manifest at path for the machine of deps,
// with its packages checked by the package manager when verify is true:
// the plan to stdout, the diagnostics of the file and the problems of the
// plan to stderr.
func runPlan(path string, verify bool, deps dependencies, stdout, stderr io.Writer) error {
	out, errOut := &lineWriter{w: stdout}, &lineWriter{w: stderr}
	planned, err := makePlan(path, verify, "cannot plan for this machine", deps, errOut)
	if err != nil {
		return err
	}
	printPlan(out, planned.platform, planned.plan, verify, false, promptUnknown)
	if reportProblems(errOut, planned.problems) {
		out.printf("\nNothing was changed. Fix the errors of this plan before applying it with 'valise unpack'.\n")
		// The exit code alone tells the plan has errors, even if a write failed.
		return &failure{code: ExitPlanErrors}
	}
	if planned.plan.HasChanges() || len(planned.plan.Hooks) > 0 {
		out.printf("\nNothing was changed. Run 'valise unpack' to apply this plan.\n")
	} else {
		out.printf("\nNothing was changed. 'valise unpack' has nothing to apply.\n")
	}
	return errors.Join(errOut.err, out.err)
}

// planned is a plan made for this machine, with its problems.
type planned struct {
	platform platform.Platform
	plan     plan.Plan
	problems manifest.Issues
	// user is the user and machine the shell, git, folders, env_vars and
	// dotfiles of the plan are for; the zero value when the manifest has
	// none.
	user userconf.Context
	// manifest is the manifest planned, for planning its sections again
	// after the clone of the dotfiles.
	manifest *manifest.Manifest
}

// manifestDir returns the absolute directory of the manifest at path,
// which a relative dotfiles source starts from; empty when it cannot be
// known.
func manifestDir(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	return filepath.Dir(abs)
}

// makePlan loads the manifest at path and builds its plan for the machine
// of deps, with its packages checked by the package manager when verify is
// true. It writes the diagnostics of the file to errOut. unsupported starts
// the error when this machine cannot be planned for.
func makePlan(path string, verify bool, unsupported string, deps dependencies, errOut *lineWriter) (planned, error) {
	c, err := deps.catalog()
	if err != nil {
		return planned{}, err
	}
	p, err := detectSupported(deps.platform)
	if err != nil {
		return planned{}, &failure{
			code: ExitError,
			err:  fmt.Errorf("%s: %w", unsupported, err),
			hint: "valise supports Debian-based Linux with apt, Fedora with dnf, Arch-based Linux with pacman " +
				"and macOS with Homebrew; 'valise check' still validates the file",
		}
	}
	// Only the checks that do not depend on the platform make the file
	// invalid; plan.Build reports the others as problems of the plan.
	checker := catalogcheck.Checker{Catalog: c}
	m, diags, err := tomlfile.Load(path, checker.Check)
	if err != nil {
		return planned{}, readFailure(path, err)
	}

	for _, d := range diags {
		errOut.printf("%s\n", d)
	}
	if diags.HasErrors() {
		errs, warns := countBySeverity(diags, diagnosticSeverity)
		errOut.printf("%s is invalid: %s, %s\n", termsafe.String(path), plural(errs, "error"), plural(warns, "warning"))
		return planned{}, &failure{code: ExitInvalidManifest}
	}

	pl, problems := plan.Build(m, c, catalog.TargetOf(p), plan.Facts{Systemd: p.Systemd, WSL: p.WSL})
	// Before Verify: a package installed already may not be offered any more.
	if deps.machine != nil {
		present, presentProblems := findPresent(m, c, pl, p, deps)
		pl = pl.WithoutPresent(present)
		problems = append(problems, presentProblems...)
	}
	// Only the sources of the repositories name the architecture.
	if p.DebArchFallback != "" && len(pl.Repos) > 0 {
		errOut.printf("warning: cannot get the architecture of this machine (%s); using %s, the one valise was built for\n",
			termsafe.Escape(p.DebArchFallback), termsafe.Escape(p.DebArch))
	}
	if verify {
		var checkProblems manifest.Issues
		pl, checkProblems = plan.Verify(pl, deps.packages(p))
		problems = append(problems, checkProblems...)
		pl = pl.WithoutConfiguredRepos()
	} else {
		var leftProblems manifest.Issues
		pl, leftProblems = plan.LeaveUnchecked(pl)
		problems = append(problems, leftProblems...)
	}
	if len(m.EnvVars) > 0 && deps.locales != nil {
		var (
			q              plan.Querier
			installed      plan.InstalledReader
			localeProblems manifest.Issues
		)
		if verify {
			q = deps.packages(p)
		}
		if deps.machine != nil {
			installed = deps.machine(p)
		}
		pl, localeProblems = plan.AddLocales(pl, m.EnvVars, p.Distro, deps.locales, q, installed, deps.currentTime())
		problems = append(problems, localeProblems...)
	}
	result := planned{platform: p, plan: pl, problems: problems, manifest: m}
	if len(m.Folders) > 0 || len(m.EnvVars) > 0 || m.Shell != nil || m.Git != nil || m.Dotfiles != nil || m.Mise != nil {
		if deps.userMachine == nil {
			return planned{}, errors.New("cannot read the files of your account")
		}
		result.user = userContext(deps, p)
		result.user.ManifestDir = manifestDir(path)
		var userProblems manifest.Issues
		result.plan, userProblems = plan.Configure(result.plan, m, result.user, deps.userMachine, deps.runner, miseFinder(deps, p))
		result.problems = append(result.problems, userProblems...)
	}
	return result, nil
}

// findPresent returns what of pl, the plan of m, the machine p of deps has
// already, with the criterion of check, and a warning for what could not be
// read.
func findPresent(m *manifest.Manifest, c *catalog.Catalog, pl plan.Plan, p platform.Platform, deps dependencies) (plan.Present, manifest.Issues) {
	mise := miseReaderOfUnpack(deps)
	readers := machinecheck.Readers{Machine: deps.machine(p), MisePaths: mise.paths, MiseFiles: mise.files}
	if deps.chosen != nil {
		readers.Chosen = deps.chosen(p)
	}
	return machinecheck.FindPresent(machinecheck.Expect(m, c, pl), readers)
}

// miseReaderOfUnpack is miseReaderOf for the mise that unpack runs, which
// gets no MISE_ variable (miseEnv): the files it writes, not the ones check
// reads when those variables name others.
func miseReaderOfUnpack(deps dependencies) miseReader {
	if getenv := deps.getenv; getenv != nil {
		deps.getenv = func(name string) string {
			if strings.HasPrefix(name, miseEnvPrefix) {
				return ""
			}
			return getenv(name)
		}
	}
	return miseReaderOf(deps)
}

// userContext returns the user and the machine of deps that the shell,
// git, folders and env_vars are planned for: the home directory ($HOME, cleaned), the user
// name and id, the host name, the rc file of the login shell ($SHELL,
// $ZDOTDIR, $XDG_CONFIG_HOME), $GIT_CONFIG_GLOBAL and the system of p. What is not known is
// empty; the plan reports it when it needs it.
func userContext(deps dependencies, p platform.Platform) userconf.Context {
	getenv := func(key string) string {
		if deps.getenv == nil {
			return ""
		}
		return deps.getenv(key)
	}
	home := getenv("HOME")
	if filepath.IsAbs(home) {
		home = filepath.Clean(home)
	}
	var host, name string
	if deps.hostname != nil {
		if h, err := deps.hostname(); err == nil {
			host = h
		}
	}
	if deps.userName != nil {
		name = deps.userName()
	}
	uid := -1
	if deps.euid != nil {
		uid = deps.euid()
	}
	return userconf.Context{
		Templates: manifest.TemplateValues{HostName: host, UserName: name, UserHome: home, OS: p.OS, Arch: p.Arch},
		Home:      home,
		UID:       uid,
		Rc: rcblock.Env{
			Home: home, XDGConfigHome: getenv("XDG_CONFIG_HOME"), Shell: getenv("SHELL"), ZDotDir: getenv("ZDOTDIR"),
		},
		GOOS:            p.OS,
		GitConfigGlobal: getenv("GIT_CONFIG_GLOBAL"),
	}
}

// reportProblems writes the problems of a plan to errOut, followed by how
// many there are when some are errors, and reports whether there are
// errors.
func reportProblems(errOut *lineWriter, problems manifest.Issues) (hasErrors bool) {
	for _, pr := range problems {
		errOut.printf("%s: %s: %s\n", pr.Severity, termsafe.Escape(pr.Path), termsafe.Escape(pr.Message))
	}
	if !problems.HasErrors() {
		return false
	}
	errs, warns := countBySeverity(problems, issueSeverity)
	errOut.printf("the plan has %s, %s\n", plural(errs, "error"), plural(warns, "warning"))
	return true
}

// printPlan writes the header naming the machine and the sections of pl
// that have content. Every string is escaped: tool ids and hooks come from
// the manifest, versions from the package manager, the rest from the
// catalog and the machine. verify tells whether the packages were meant to
// be checked; applying is true for unpack, which applies the plan, and
// false for plan, which only shows it; prompt says whether the secrets of
// env_vars will be asked.
func printPlan(out *lineWriter, p platform.Platform, pl plan.Plan, verify, applying bool, prompt secretPrompt) {
	out.printf("%s\n", termsafe.Escape(planHeader(p)))
	if !pl.HasChanges() {
		out.printf("\nNothing to change.\n")
	}
	if len(pl.Repos) > 0 {
		out.printf("\nRepositories to add (sudo):\n")
		for _, r := range pl.Repos {
			printRepo(out, r)
		}
		if pl.Update != nil {
			out.printf("  %s\n", termsafe.Escape(pl.Update.String()))
		}
	}
	if len(pl.Configured) > 0 {
		out.printf("\nRepositories already configured on this machine, not added again:\n")
		for _, r := range pl.Configured {
			out.printf("  %s: %s, for %s\n", termsafe.Escape(r.ID), termsafe.Escape(r.Name), termsafe.Escape(strings.Join(r.Tools, ", ")))
		}
	}
	if len(pl.Install) > 0 {
		out.printf("\nPackages:\n")
		for _, cmd := range pl.Install {
			out.printf("  %s\n", termsafe.Escape(cmd.String()))
		}
		printPackages(out, pl.Packages)
	}
	printLocales(out, pl.Locales)
	if len(pl.Services) > 0 {
		out.printf("\nServices:\n")
		for _, s := range pl.Services {
			out.printf("  %s\n", termsafe.Escape(s.Command.String()))
		}
	}
	printInstalled(out, pl)
	if len(pl.Skipped) > 0 {
		out.printf("\nSkipped (their platforms leave out %s):\n", termsafe.Escape(p.OS))
		for _, id := range pl.Skipped {
			out.printf("  %s\n", termsafe.Escape(id))
		}
	}
	printShell(out, pl.Shell)
	printDotfiles(out, pl)
	printFolders(out, pl.Folders)
	printEnv(out, pl.Env, prompt)
	printAfterClone(out, pl, pl.Env != nil && pl.Env.Target != "")
	printGit(out, pl.Git)
	printAfterClone(out, pl, pl.Git != nil && pl.Git.Target != "")
	printMisePlan(out, pl.Mise)
	if len(pl.Hooks) > 0 {
		out.printf("\nHooks (hooks.post_unpack), shown as written; unpack asks a separate confirmation, " +
			"or needs --allow-hooks without a terminal, before running them:\n")
		for _, h := range pl.Hooks {
			out.printf("  %s\n", termsafe.Escape(h))
		}
	}
	if len(pl.NotPlanned) > 0 {
		sections := termsafe.Escape(strings.Join(pl.NotPlanned, ", "))
		if applying {
			out.printf("\nNot applied yet: %s. This version of unpack only handles tools, mise, shell, git, folders, env_vars, dotfiles and hooks.\n", sections)
		} else {
			out.printf("\nNot planned yet: %s. This version of plan only handles tools, mise, shell, git, folders, env_vars, dotfiles and hooks.\n", sections)
		}
	}
	if len(pl.Packages) > 0 && !pl.Checked {
		tool := termsafe.Escape(plan.QueryTool(pl.Target.Manager))
		if verify {
			out.printf("\nPackages were not checked with %s; see the warning.\n", tool)
		} else {
			out.printf("\nPackages were not checked with %s (--no-verify).\n", tool)
		}
	}
}

// printInstalled writes what pl leaves out because the machine has it
// already, one per line with the ids aligned: the tools with the version
// installed, the services enabled and running, and the tools of [mise].
func printInstalled(out *lineWriter, pl plan.Plan) {
	type row struct{ id, detail string }
	var rows []row
	add := func(id, detail string) { rows = append(rows, row{termsafe.Escape(id), termsafe.Escape(detail)}) }
	for _, t := range pl.Installed {
		add(t.ToolID, t.Version)
	}
	for _, s := range pl.Running {
		add(s.ToolID, "service "+s.Name+", enabled and running")
	}
	if pl.Mise != nil {
		for _, t := range pl.Mise.Installed {
			add(t.Name, t.Installed+" (mise)")
		}
	}
	if len(rows) == 0 {
		return
	}
	width := 0
	for _, r := range rows {
		width = max(width, utf8.RuneCountInString(r.id))
	}
	out.printf("\nAlready installed, left as they are:\n")
	for _, r := range rows {
		out.printf("  %-*s  %s\n", width, r.id, r.detail)
	}
	if pl.Mise != nil && len(pl.Mise.Installed) > 0 && pl.Dotfiles != nil && pl.Dotfiles.Clone != nil {
		out.printf("  The mise tools are planned again after the clone of the dotfiles, which may replace the mise configuration.\n")
	}
}

// printLocales writes the locales of [env_vars] that unpack generates,
// the ones it enables so that locale-gen does not remove them, what it does
// for each and its steps.
func printLocales(out *lineWriter, l *plan.Locales) {
	if l == nil {
		return
	}
	out.printf("\nLocales (sudo):\n")
	kept := slices.DeleteFunc(slices.Clone(l.Others), func(o plan.Locale) bool { return !o.Keep })
	for _, m := range slices.Concat(l.Missing, kept) {
		out.printf("  %s, for %s: %s\n", termsafe.Escape(m.Name.String()), termsafe.Escape(strings.Join(m.Vars, ", ")),
			termsafe.Escape(localeDetail(l, m)))
	}
	if l.Gen != nil && l.Gen.Edit {
		out.printf("  %s is copied to %s, then replaced in one step, keeping its mode and owner:\n",
			plan.LocaleGenPath, termsafe.Escape(l.Gen.Backup))
	}
	for _, c := range l.Commands() {
		out.printf("  %s\n", termsafe.Escape(c.String()))
	}
}

// localeDetail says how unpack generates the locale m of l.
func localeDetail(l *plan.Locales, m plan.Locale) string {
	const keep = "available, but locale-gen would remove it: enabled in " + plan.LocaleGenPath + " too"
	switch {
	case l.Method == plan.LangpackMethod:
		return "installed by " + m.Package + ", with the packages"
	case m.Keep && l.Gen.AfterInstall:
		return keep + ", after the package locales is installed"
	case m.Keep:
		return fmt.Sprintf("%s (%q)", keep, m.Entry)
	case l.Gen.AfterInstall:
		return "enabled in " + plan.LocaleGenPath + " after the package locales is installed, then generated with locale-gen"
	case m.Enabled:
		return plan.LocaleGenPath + " enables it already; generated with locale-gen"
	}
	return fmt.Sprintf("enabled in %s (%q), then generated with locale-gen", plan.LocaleGenPath, m.Entry)
}

// printPackages writes, one per line, the packages that have something to
// show: the version that would be installed, or a note on when it is
// checked or chosen. Names are aligned.
func printPackages(out *lineWriter, packages []plan.Package) {
	type row struct{ name, detail string }
	var rows []row
	width := 0
	for _, pkg := range packages {
		detail := packageDetail(pkg)
		if detail == "" {
			continue
		}
		name := termsafe.Escape(pkg.Name)
		width = max(width, utf8.RuneCountInString(name))
		rows = append(rows, row{name, detail})
	}
	for _, r := range rows {
		out.printf("  %-*s  %s\n", width, r.name, r.detail)
	}
}

// packageDetail is what is shown next to a package, escaped: what
// packageVersion says or, for a package installed already as a dependency,
// the installed version, the one it would be upgraded to and why it is in
// the plan.
func packageDetail(pkg plan.Package) string {
	if !pkg.Dependency {
		return packageVersion(pkg)
	}
	detail := termsafe.Escape(pkg.Installed)
	if newer := pkg.UpgradesTo(); newer != "" {
		detail += " -> " + termsafe.Escape(newer)
	}
	return detail + " (installed as a dependency; installing it marks it as chosen by you)"
}

// packageVersion is the version of a package when it was checked, escaped,
// a note otherwise; empty when there is nothing to say.
func packageVersion(pkg plan.Package) string {
	minor := ""
	if pkg.MinorPrefix != "" {
		minor = "version " + termsafe.Escape(minorPattern(pkg.MinorPrefix)) + " "
	}
	switch pkg.Check.Status {
	case plan.Verified:
		if pkg.Check.Version == "" {
			return "(available)"
		}
		return termsafe.Escape(pkg.Check.Version)
	case plan.AfterRepo:
		if minor != "" {
			return "(" + minor + "chosen after the repository is added)"
		}
		return "(checked after the repository is added)"
	}
	if minor != "" {
		return "(" + minor + "chosen during unpack)"
	}
	return ""
}

// printRepo writes a repository to add with its source and pinned key.
func printRepo(out *lineWriter, r plan.Repo) {
	out.printf("  %s: %s, for %s\n", termsafe.Escape(r.ID), termsafe.Escape(r.Name), termsafe.Escape(strings.Join(r.Tools, ", ")))
	out.printf("    URIs:        %s\n", termsafe.Escape(strings.Join(r.URIs, " ")))
	out.printf("    Suite:       %s\n", termsafe.Escape(r.Suite))
	out.printf("    Components:  %s\n", termsafe.Escape(strings.Join(r.Components, " ")))
	out.printf("    Key:         %s\n", termsafe.Escape(r.Key.URL))
	out.printf("    Fingerprint: %s\n", termsafe.Escape(r.Key.Fingerprint))
	out.printf("    Files:       %s, %s\n", termsafe.Escape(r.KeyringPath()), termsafe.Escape(r.SourcesPath()))
}

// planHeader names the machine the plan is for, such as
// "Plan for Debian GNU/Linux 13 (trixie), apt, systemd".
func planHeader(p platform.Platform) string {
	return "Plan for " + machineSummary(p)
}

// machineSummary names the machine, its package manager and, on Linux,
// whether systemd runs, such as "Debian GNU/Linux 13 (trixie), apt,
// systemd".
func machineSummary(p platform.Platform) string {
	parts := []string{machineName(p), string(p.PackageManager.Name)}
	if p.OS == platform.OSLinux {
		if p.Systemd {
			parts = append(parts, "systemd")
		} else {
			parts = append(parts, "no systemd")
		}
	}
	return strings.Join(parts, ", ")
}

// machineName names the system of p, such as "Debian GNU/Linux 13
// (trixie)" or "Ubuntu 24.04 (noble) on WSL"; the operating system when the
// distribution is not known.
func machineName(p platform.Platform) string {
	name := strings.TrimSpace(p.Distro.Name + " " + p.Distro.VersionID)
	if name == "" {
		name = p.OS
	}
	if codename := p.Distro.VersionCodename; codename != "" {
		name += " (" + codename + ")"
	}
	if p.WSL {
		name += " on WSL"
	}
	return name
}

// minorPattern shows the versions a minor prefix selects: "16.4.x" for a
// minor, the prefix itself for a patch.
func minorPattern(prefix string) string {
	if strings.Count(prefix, ".") == 1 {
		return prefix + ".x"
	}
	return prefix
}
