package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
	"github.com/valise-dev/valise-cli/internal/repokey"
	"github.com/valise-dev/valise-cli/internal/termsafe"
)

// unpackOptions are the flags of valise unpack.
type unpackOptions struct {
	// yes applies the plan without asking (--yes). Hooks are still
	// confirmed.
	yes bool
	// allowHooks runs the hooks when stdin is not a terminal
	// (--allow-hooks). In a terminal, hooks are always confirmed.
	allowHooks bool
	// verify checks the packages with the package manager (no
	// --no-verify).
	verify bool
	// allowRiskyEnv writes the risky env_vars when stdin is not a
	// terminal (--allow-risky-env). In a terminal, they are always
	// confirmed.
	allowRiskyEnv bool
	// allowDotfilesClone clones an https:// dotfiles source when stdin is
	// not a terminal (--allow-dotfiles-clone). In a terminal, the clone
	// is always confirmed.
	allowDotfilesClone bool
	// allowMiseInstall runs mise use for the tools of [mise] when stdin
	// is not a terminal (--allow-mise-install). In a terminal, it is
	// always confirmed.
	allowMiseInstall bool
}

func newUnpackCommand(global *globalOptions, deps dependencies) *cobra.Command {
	var (
		opts     unpackOptions
		noVerify bool
	)
	cmd := &cobra.Command{
		Use:   "unpack",
		Short: "Install and configure everything in valise.toml, after confirmation",
		Long: `Install and configure everything in valise.toml.

unpack makes the same plan as 'valise plan', shows it, lists the files
it writes and the steps that run as root with sudo, with the absolute
path of each program, and asks "Apply this plan? [y/N]" before changing
anything; --yes skips this question. It then runs the steps in order:
the ones that add third-party apt repositories and apt-get update, the
commands that install the packages, the ones that generate the missing
locales of [env_vars], the ones that enable services, then the one that
changes the login shell.
What this machine has already is left out, as 'valise plan' shows it:
packages and [mise] tools installed with the version asked for, services
enabled and running. "latest" accepts any version installed, so running
unpack again does not upgrade them: use your package manager and
'mise upgrade'. With apt and brew, a package installed only as a
dependency is installed once more, which marks it as chosen by you and
can upgrade it, within the version asked for. When nothing is left to
do, unpack asks nothing and ends with "Nothing was changed."; when the
file has hooks, it goes on to them.
When a step needs root, sudo asks for your password once, before the
first step (sudo -v), and its cached credentials are dropped (sudo -k)
after the last step that needs root, whether it succeeded or failed.
When standard input is not a terminal, sudo never asks: unpack checks it
with sudo -n true and, when that fails, sudo -n -v, refuses before
changing anything when both fail, and runs every step with sudo -n. When
a step runs apt-get, it tries sudo -n DEBIAN_FRONTEND=noninteractive true
first: when sudo allows it, apt-get runs with that variable, so that
debconf uses no interactive front end; otherwise without it.
sudo and the programs it runs are taken only from
/usr/sbin, /usr/bin, /sbin and /bin, never from PATH, and only when root
owns them, the symbolic links to them and every directory on the way,
and nobody else may write them. Every command runs without a shell, by absolute path,
connected to your terminal. unpack stops at the first step that fails and lists the
steps done, skipped, failed and not run; nothing is rolled back.

Third-party apt repositories: after you confirm, and before any step
runs, unpack downloads the signing key of each repository over HTTPS
(30 seconds and 1 MiB at most, no redirect to plain HTTP) and keeps only
the key whose fingerprint is the one pinned in the catalog, which the
plan shows; any other key in the file is discarded. When a download
fails, or no key, more than one key, a revoked key or an expired key
matches, nothing is changed. It writes the keyring and a deb822 source
(Types, URIs, Suites, Components, the architecture of this machine as
dpkg --print-architecture prints it, and Signed-By) as root with
'install ... /dev/stdin <file>', giving the content on standard input from
memory: /etc/apt/keyrings/valise-<id>.gpg and
/etc/apt/sources.list.d/valise-<id>.sources, mode 0644. It then reads
them back; when one is not a regular file holding what it wrote, it
removes the valise-* files it wrote with sudo rm and stops before apt-get
update. The plan shows the content of each source before you confirm.
A repository that is already configured on this machine (apt offers its packages from its URIs) is not added again; when the
packages were not checked (--no-verify, or the package manager could not
be queried), unpack cannot tell and warns before the confirmation. After
apt-get update, unpack checks the packages of the new repositories,
chooses the minor versions asked for and pins them in the install
command; when a package is not offered, it stops before installing, and
the repositories added stay. When writing the files or apt-get update
fails or is interrupted, the files stay too, and unpack shows the sudo rm
command that removes them.

apt-get install runs with --no-remove: it stops instead of removing a
package that conflicts. unpack runs apt-get update only when it adds
repositories, so the package lists may be old: run 'sudo apt-get update'
first when they are.

With dnf, unpack runs 'dnf install -y --setopt=install_weak_deps=False --'
with the packages. Without --allowerasing dnf does not remove packages to
solve a conflict, but -y answers yes to the rest: dnf may replace
packages the new ones obsolete, imports the GPG key of an already
configured repository when a package needs it, and refreshes expired
metadata on its own. valise adds no dnf repository, but dnf installs from
every repository the system has enabled. With pacman it runs
'pacman -S --needed --noconfirm --' with the packages; it never refreshes
the sync databases (no -Sy: a partial upgrade is not supported on Arch),
and --noconfirm declines removing a conflicting package. A package that
pacman.conf ignores (IgnorePkg, IgnoreGroup) is a plan error, because
--noconfirm would install it anyway; its dependencies are not checked.
When an install step fails, the hint says to run 'sudo pacman -Syu' or
'sudo dnf makecache' first. Services are enabled with systemctl enable
--now, as with apt.

Locales: when LANG, LC_ALL or an LC_ category of [env_vars] names a
locale this machine does not have, unpack generates it as root, after the
packages and before the services. With apt and pacman it copies
/etc/locale.gen to /etc/locale.gen.valise-backup-<date>-<time>, writes the
new file beside it, checks it and renames it into place, then runs
locale-gen; with apt, the package locales is installed first when it is
missing. Right before, the locales and those files are read again: a step
with nothing left to do is skipped. locale-gen removes the locales
/etc/locale.gen does not enable: the ones those variables name and this
machine has are enabled there too, and a warning lists the others. After
locale-gen, unpack warns about each locale of those variables that this
machine does not have. With dnf the locale comes with the
package glibc-langpack-<language>. A locale the system does not support
is a warning, and so are locales that cannot be read: unpack goes on
without them.

The login shell ([shell] default) is changed by the last step, run as
root: 'usermod --shell <path> -- <user>', after the packages and
services. Right before it runs, /etc/shells is read again: the shell
must still be listed there (for a shell [tools] installs, its path is
taken from there now), else unpack stops before it. Log out and back in
for the new login shell to take effect.

Dotfiles, folders, environment variables (the valise block, with the
line that activates mise), the values of [git] and the tools of [mise]
are applied, in this order, after the steps (and after sudo -k), as your
user and never with sudo, as the plan shows them.

mise: after the packages, mise is looked for again in the system
directories only (with Homebrew, next to brew), never in PATH; the
activation line of the valise block uses the mise found. unpack then
asks "Install these tools with mise?", a question --yes does not skip;
without a terminal it runs mise only with --allow-mise-install, else it
leaves the tools out with a warning and goes on. 'mise use --global
<tool>@<version>...' runs as your user, connected to your terminal,
with your environment minus every MISE_ variable; mise downloads the
tools and runs their installers. When it fails or is interrupted,
unpack stops before the hooks.

Dotfiles: when the source is an https:// URL not cloned yet, unpack
first asks "Clone this repository?", a question --yes does not skip;
without a terminal it clones only with --allow-dotfiles-clone, else it
leaves the dotfiles out with a warning and goes on. git, from the system
directories only, clones into a new directory next to ~/.dotfiles (mode
0700), with a fixed environment (the GIT_ variables of yours dropped, no
system configuration, no prompt, no credential helper) and only the
https protocol; the clone is renamed to ~/.dotfiles once its origin is
checked, and removed when git fails or is interrupted. A private
repository fails: clone it yourself and set source to its path. The
dotfiles, folders, env_vars, git and the [mise] tools to install are then
planned again, and the ones that changed are shown;
in a terminal, without --yes, unpack asks again before placing them.
Each dotfile is checked again before it is written: a file that changed
since the plan is left alone, with an error. A file it replaces is
moved to ~/.local/state/valise/backup/<timestamp>/ first; a link is
written under a temporary name and renamed into place, a copy written
atomically. When a dotfile cannot be placed, the others still are, and
unpack stops before the folders and the hooks. Each folder is resolved and checked again, then created
(mkdir -p) when it does not exist; when one cannot be created, unpack
stops before the variables and the hooks. The variables replace the
valise block of the rc file of your login shell, or add it at the end;
the rest of the file is kept byte for byte. The file is checked again,
then written atomically, keeping its mode; a new file is created with
mode 0644, or 0600 when it holds a secret (an existing file readable by
others is only warned about). Lines of the block that valise did not
write are dropped. The git configuration file is checked, read and
edited again, then written atomically, keeping its mode (a new
~/.gitconfig gets 0644), and not at all when it already holds the
values; unpack never runs git. Risky variables (PATH, LD_PRELOAD, PS1, NODE_OPTIONS,
proxies, TLS trust, MISE_*...) need their own confirmation, which --yes does not
skip; without a terminal they are written only with --allow-risky-env,
else left out with a warning. Risky variables include PATH, LD_*,
prompts (PS1, PROMPT, RPROMPT...), runtime options and code loading
(NODE_OPTIONS, PYTHONPATH, GCONV_PATH...), programs run by git, ssh or
sudo (GIT_SSH_COMMAND, GIT_PAGER, GIT_EDITOR...), proxies and TLS trust,
package sources (GOPROXY, GOSUMDB, NPM_CONFIG_*, PIP_INDEX_URL...) and
the settings of mise (MISE_*).
Each ${secret:NAME} is asked once, in a terminal and without echo; an empty answer, or no terminal, leaves the
variables that use it as they are in the block. Secret values are never
printed. While a secret is read, SIGQUIT and SIGHUP are caught too: the
terminal is put back as it was and unpack stops (exit 131 and 129).

Hooks (hooks.post_unpack) run last, only when every step succeeded and
after sudo -k drops any sudo credentials cached before, by you or by a
step (unless sudo is not installed); they never run when it fails. They
run one after the other with your shell
($SHELL -c, or /bin/sh when SHELL is not an absolute path) and without
sudo. They are shown as written and need a separate confirmation, which
--yes does not skip. When standard input is not a terminal they run only
with --allow-hooks; in a terminal they are always confirmed, with or
without --allow-hooks. A failing hook stops the ones after it. A plan with
only hooks needs no --yes: the hooks have their own confirmation. Before
each question, what was typed ahead in the terminal is discarded.

unpack refuses, before changing anything, when it runs as root, when
valise.toml is invalid, when the plan has errors, when sudo or a program
it runs fails the checks above and, when the plan changes anything
(steps, a clone or a dotfile, a folder to create, the rc file or the git
configuration file, tools to install with mise),
when standard input is not a terminal and --yes is not given. Sections
other than tools, mise, shell, git, folders, env_vars, dotfiles and hooks
are not applied yet.

Ctrl-C (SIGINT) or SIGTERM: at a question, it cancels and nothing more
is changed (at the questions about the variables, the rc file is not
written). While a step or a hook runs, the program gets Ctrl-C from the
terminal, and unpack passes SIGTERM on to it (sudo passes it on to the
program it runs); unpack waits for the program to end, then stops: it
lists the steps done, interrupted and not run, and drops the sudo
credentials (sudo -k) when a step used sudo. A hook gets SIGTERM through
its shell only: programs the hook started may keep running.

On servers, a security checkpoint will ask how to handle ports, firewall
and network; in non-interactive mode it will need --security, which is
accepted but not used yet.

Exit status is 0 when the plan was applied or the confirmation declined,
3 when the plan has errors (also when a package of a new repository is
not offered after adding it, or the plan made again after the clone of
the dotfiles has errors), 2 when valise.toml is invalid, 130 after
Ctrl-C (SIGINT), 143 after SIGTERM and 1 when a step, the login shell,
the clone, a dotfile, a folder, the rc file, the git configuration file,
mise or a hook fails or unpack cannot run.`,
		Example: `  valise unpack
  valise unpack -f path/to/valise.toml
  valise unpack --yes                  # in a script: hooks are skipped
  valise unpack --yes --allow-hooks    # in a script, hooks included
  valise unpack --yes --allow-risky-env  # in a script, risky env_vars included
  valise unpack --yes --allow-dotfiles-clone  # in a script, https dotfiles cloned
  valise unpack --yes --allow-mise-install    # in a script, [mise] tools installed`,
		GroupID: groupCore,
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts.verify = !noVerify
			return runUnpack(global.file, opts, deps, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().BoolVar(&opts.yes, "yes", false, "apply the plan without asking for confirmation (hooks are still confirmed)")
	cmd.Flags().BoolVar(&opts.allowHooks, "allow-hooks", false,
		"run the hooks when standard input is not a terminal (in a terminal they are always confirmed)")
	cmd.Flags().BoolVar(&opts.allowRiskyEnv, "allow-risky-env", false,
		"write the risky env_vars when standard input is not a terminal (in a terminal they are always confirmed)")
	cmd.Flags().BoolVar(&opts.allowDotfilesClone, "allow-dotfiles-clone", false,
		"clone an https:// dotfiles source when standard input is not a terminal (in a terminal the clone is always confirmed)")
	cmd.Flags().BoolVar(&opts.allowMiseInstall, "allow-mise-install", false,
		"install the tools of [mise] with mise when standard input is not a terminal (in a terminal it is always confirmed)")
	cmd.Flags().BoolVar(&noVerify, "no-verify", false, "do not check packages and versions with the package manager")
	// The value must be apply, manual or keep; it is validated with the
	// security checkpoint (milestone 5). unpack does not use it yet.
	cmd.Flags().String("security", "", "security checkpoint decision in non-interactive mode: apply, manual or keep")
	return cmd
}

// runUnpack applies the plan of the manifest at path to the machine of
// deps, as opts says. The plan, the progress and the programs it runs
// write to stdout and stderr. SIGINT and SIGTERM do not end valise while
// it runs: unpack stops at the next safe point and says what was done.
func runUnpack(path string, opts unpackOptions, deps dependencies, stdout, stderr io.Writer) error {
	if deps.euid() == 0 {
		return &failure{
			code: ExitError,
			err:  errors.New("unpack must not run as root; nothing was changed"),
			hint: "run it as your normal user: the steps that need root use sudo, and hooks would otherwise run as root",
		}
	}
	u := &unpacker{
		opts: opts, deps: deps, interactive: deps.interactive(),
		stdout: stdout, stderr: stderr,
		out: &lineWriter{w: stdout}, errOut: &lineWriter{w: stderr},
	}
	if deps.signals != nil {
		signals, stop := deps.signals()
		defer stop()
		u.signals = signals
	}
	return u.run(path)
}

// unpacker applies one plan. Its methods share the options, the
// dependencies and the output.
type unpacker struct {
	opts        unpackOptions
	deps        dependencies
	interactive bool
	// stdout and stderr are given to the programs run.
	stdout, stderr io.Writer
	// out and errOut are what unpack writes itself.
	out, errOut *lineWriter
	// sudoDropped is true when the last program run was a successful
	// sudo -k: nothing ran since the sudo credentials were dropped.
	sudoDropped bool
	// planned is the plan being applied. Checking the packages after
	// adding repositories updates it.
	planned planned
	// signals receives SIGINT and SIGTERM; nil when none can arrive.
	signals <-chan os.Signal
	// caught is the first signal received, nil before any.
	caught os.Signal
	// files are the files that add repositories, in the order written.
	files []plan.RepoFile
	// contents is the content of each of files, by path, once its key is
	// downloaded: what is written as root, from memory, and what each file
	// must hold when it is read back.
	contents map[string][]byte
	// later names the sections applied after the steps, such as
	// "folders" and "env_vars": the summary of a stop lists them as not
	// done.
	later []string
	// misePath is the mise program found after the packages are
	// installed, when [mise] has tools; miseErr is why none was found.
	misePath string
	miseErr  error
	// aptNoninteractive is true when apt-get runs with
	// DEBIAN_FRONTEND=noninteractive: without a terminal, when sudo
	// accepted that variable on its command line (see checkSudo).
	aptNoninteractive bool
	// localeEdit is what the locale steps do, decided right before them.
	localeEdit plan.LocaleEdit
}

// step is a command of the plan ready to run.
type step struct {
	// command is the command of the plan, as shown to the user.
	command plan.Command
	// name is the absolute path of the program run: sudo for a command
	// that runs as root.
	name string
	// args are the arguments of name: for sudo, sudoOptions, then the
	// absolute path of the program of command followed by its arguments.
	args []string
	// sudoOptions are the options given to sudo before the program, for a
	// command that runs as root.
	sudoOptions []string
	// updatesLists is true for apt-get update after adding repositories:
	// the packages of the repositories are checked again after it.
	updatesLists bool
	// writes is the path of the repository file the step writes as root,
	// whose content it reads on standard input; empty for other steps.
	writes string
	// checksFiles is true for the last write of a repository file as
	// root: the files written are read back after it, before apt-get
	// update.
	checksFiles bool
	// leavesFiles is true for the steps that write the repository files
	// and apt-get update after them: when unpack stops at or right after
	// one, the files written stay and the hint says how to remove them.
	leavesFiles bool
	// checksShell is true for usermod, which changes the login shell:
	// right before it runs, /etc/shells is read again and must list the
	// shell; for a shell installed by the plan, the path set is the one
	// listed then.
	checksShell bool
	// locale is the part the step plays in generating the locales, after
	// the packages; localeNone for other steps.
	locale localeStep
	// installsLangpacks is true for the last install command when the
	// locales come with the packages (dnf): which of them the packages
	// have is known only after it.
	installsLangpacks bool
	// input is what the program reads on standard input, when not nil:
	// the new /etc/locale.gen, decided right before the locale steps.
	input []byte
	// skip, when not empty, says why the step is not run: decided right
	// before the locale steps, which may have nothing left to do.
	skip string
	// findLater is true for a step run as root whose program the packages
	// install, such as locale-gen from the package locales: its absolute
	// path is looked for, with the same checks, right before it runs, and
	// args hold its name until then.
	findLater bool
}

// localeStep is the part a step plays in generating the locales.
type localeStep int

// Locale steps, in the order they run.
const (
	localeNone localeStep = iota
	// localeBackup copies /etc/locale.gen; the files are read again
	// right before it.
	localeBackup
	// localeWrite writes the new /etc/locale.gen beside it, from input;
	// it is read back after.
	localeWrite
	// localeRename renames it into place.
	localeRename
	// localeGenerate runs locale-gen; when /etc/locale.gen is not
	// written, the files are read again right before it.
	localeGenerate
)

// errInterrupted means a signal arrived while unpack waited for an answer.
var errInterrupted = errors.New("interrupted")

// errCancelled means the user declined, after the clone of the dotfiles,
// the plan made again: unpack stops there, with no error and no hook run.
var errCancelled = errors.New("cancelled")

func (u *unpacker) run(path string) error {
	planned, err := u.prepare(path)
	if err != nil {
		return err
	}
	u.planned = planned
	pl := planned.plan
	if !pl.HasChanges() && len(pl.Hooks) == 0 {
		u.out.printf("\nNothing was changed.\n")
		return u.writeErr()
	}
	if pl.HasChanges() {
		applied, err := u.apply()
		if err != nil || !applied {
			return errors.Join(err, u.writeErr())
		}
	}
	if err := u.runHooks(pl.Hooks); err != nil {
		return err
	}
	return u.writeErr()
}

// writeErr returns the first error writing to stdout or stderr, if any.
func (u *unpacker) writeErr() error {
	return errors.Join(u.errOut.err, u.out.err)
}

// prepare makes the plan, prints it and refuses it when it cannot be
// applied.
func (u *unpacker) prepare(path string) (planned, error) {
	planned, err := makePlan(path, u.opts.verify, "cannot unpack on this machine", u.deps, u.errOut)
	if err != nil {
		return planned, err
	}
	prompt := promptNone
	if u.interactive {
		prompt = promptTerminal
	}
	printPlan(u.out, planned.platform, planned.plan, u.opts.verify, true, prompt)
	if reportProblems(u.errOut, planned.problems) {
		u.out.printf("\nNothing was changed. Fix the errors of this plan before applying it.\n")
		// The exit code alone tells the plan has errors, even if a write failed.
		return planned, &failure{code: ExitPlanErrors}
	}
	return planned, nil
}

// apply confirms and applies the plan, in order: the steps that add
// repositories, the commands of the plan, then as the user the folders
// and the valise block of the rc file. applied is false when the user
// declined.
func (u *unpacker) apply() (applied bool, err error) {
	if !u.opts.yes && !u.interactive {
		return false, &failure{
			code: ExitError,
			err:  errors.New("cannot ask for confirmation: standard input is not a terminal; nothing was changed"),
			hint: "pass --yes to apply the plan without asking",
		}
	}
	pl := u.planned.plan
	u.later = laterSections(pl)
	var (
		steps []step
		sudo  string
		check sudoCheck
	)
	if pl.HasSteps() {
		if steps, sudo, check, err = u.prepareSteps(); err != nil {
			return false, err
		}
	}
	// Never apply a plan that could not be shown.
	if err := u.writeErr(); err != nil {
		return false, err
	}
	if !u.opts.yes {
		ok, err := u.confirm("Apply this plan?")
		if errors.Is(err, errInterrupted) {
			u.out.printf("Interrupted. Nothing was changed.\n")
			return false, u.interruptedFailure("nothing was changed")
		}
		if err != nil || !ok {
			if err == nil {
				u.out.printf("Cancelled. Nothing was changed.\n")
			}
			return false, err
		}
	}
	if pl.HasSteps() {
		if err := u.loadContents(u.files); err != nil {
			return false, err
		}
		if err := u.runSteps(steps, sudo, check, len(pl.Hooks)); err != nil {
			return false, err
		}
		if pl.Shell.Changes() {
			u.out.printf("The login shell is now %s: log out and back in for it to take effect.\n",
				termsafe.Escape(u.planned.plan.Shell.Path))
		}
	}
	if err := u.applyUserConfig(); err != nil {
		if errors.Is(err, errCancelled) {
			return false, u.writeErr()
		}
		return false, err
	}
	u.out.printf("\nPlan applied.\n")
	return true, nil
}

// prepareSteps resolves the steps of the plan, the ones that add
// repositories first, and lists the files they write and the steps that
// run as root, before the confirmation.
func (u *unpacker) prepareSteps() (steps []step, sudo string, check sudoCheck, err error) {
	pl := u.planned.plan
	files, err := pl.RepoFiles()
	if err != nil {
		return nil, "", sudoCheck{}, &failure{code: ExitError, err: fmt.Errorf("cannot add the repositories: %w; nothing was changed", err)}
	}
	u.files = files
	repoSteps := repoCommands(files)
	steps, sudo, err = u.resolve(append(repoSteps, pl.Steps()...), u.planned.platform.PackageManager, afterInstall(pl, len(repoSteps)))
	if err != nil {
		return nil, "", sudoCheck{}, err
	}
	if len(repoSteps) > 0 {
		// The first step creates the keyring directory; each file follows.
		for i, f := range files {
			steps[i+1].writes, steps[i+1].leavesFiles = f.Path, true
		}
		steps[len(repoSteps)-1].checksFiles = true
	}
	if pl.Update != nil {
		steps[len(repoSteps)].updatesLists = true
		steps[len(repoSteps)].leavesFiles = len(files) > 0
	}
	if pl.Shell.Changes() {
		// Steps puts the command that changes the login shell last.
		steps[len(steps)-1].checksShell = true
	}
	markLocaleSteps(steps, pl, len(repoSteps))
	u.printFiles(files)
	if sudo != "" {
		check = u.checkSudo(steps)
		u.out.printf("\nThese steps run as root with sudo (%s):\n", termsafe.Escape(sudo))
		for _, s := range steps {
			if s.command.Sudo {
				u.out.printf("  %s\n", termsafe.Escape(s.shown()))
			}
		}
		if check.probesAptEnv() {
			u.out.printf("apt-get runs with %s when sudo allows setting it.\n", aptNoninteractiveEnv)
		}
	}
	if len(pl.Repos) > 0 && !pl.Checked {
		u.errOut.printf("warning: the packages were not checked, so unpack cannot tell whether these repositories " +
			"are already configured on this machine; adding one that is, with another keyring, " +
			"can make apt-get update fail with conflicting Signed-By values\n")
	}
	return steps, sudo, check, nil
}

// localeStart returns the index of the first locale step of pl among the
// steps, after the repoSteps steps that write the repository files,
// apt-get update and the install commands.
func localeStart(pl plan.Plan, repoSteps int) int {
	start := repoSteps + len(pl.Install)
	if pl.Update != nil {
		start++
	}
	return start
}

// afterInstall returns the index of the step whose program the packages
// of pl install, such as locale-gen from the package locales, so that it
// is looked for only after they are installed; -1 when there is none.
func afterInstall(pl plan.Plan, repoSteps int) int {
	cmds := pl.Locales.Commands()
	if len(cmds) == 0 || !pl.Locales.Gen.AfterInstall {
		return -1
	}
	return localeStart(pl, repoSteps) + len(cmds) - 1
}

// markLocaleSteps marks the steps of steps that generate the locales of
// pl: Steps puts them after apt-get update and the install commands,
// which follow the repoSteps steps that write the repository files. With
// dnf there are none, and the last install command is marked instead.
func markLocaleSteps(steps []step, pl plan.Plan, repoSteps int) {
	if pl.Locales != nil && pl.Locales.Method == plan.LangpackMethod && len(pl.Install) > 0 {
		steps[localeStart(pl, repoSteps)-1].installsLangpacks = true
		return
	}
	cmds := pl.Locales.Commands()
	if len(cmds) == 0 {
		return
	}
	start := localeStart(pl, repoSteps)
	parts := []localeStep{localeGenerate}
	if pl.Locales.Gen.Edit {
		parts = []localeStep{localeBackup, localeWrite, localeRename, localeGenerate}
	}
	for i, part := range parts {
		steps[start+i].locale = part
	}
}

// repoCommands returns the commands that write files as root, each from
// its content given on standard input: first the keyring directory, then
// each file. None without files.
func repoCommands(files []plan.RepoFile) []plan.Command {
	if len(files) == 0 {
		return nil
	}
	cmds := []plan.Command{plan.KeyringDirCommand()}
	for _, f := range files {
		cmds = append(cmds, plan.InstallFileCommand(f.Path))
	}
	return cmds
}

// printFiles lists the files that add repositories, with the content of
// the sources and where each key comes from.
func (u *unpacker) printFiles(files []plan.RepoFile) {
	if len(files) == 0 {
		return
	}
	u.out.printf("\nFiles to write (sudo):\n")
	for _, f := range files {
		u.out.printf("  %s\n", termsafe.Escape(f.Path))
		if f.Kind == plan.KeyringFile {
			u.out.printf("    the key %s only, downloaded from %s before the first step\n",
				termsafe.Escape(f.Repo.Key.Fingerprint), termsafe.Escape(f.Repo.Key.URL))
			continue
		}
		for line := range strings.Lines(f.Content) {
			u.out.printf("    %s\n", termsafe.Escape(strings.TrimSuffix(line, "\n")))
		}
	}
}

// loadContents downloads the keys of the repositories, keeps only the key
// with the pinned fingerprint of each, and keeps in memory the content of
// every file, which the steps write as root. Nothing has changed on the
// machine when it fails.
func (u *unpacker) loadContents(files []plan.RepoFile) error {
	if len(files) == 0 {
		return nil
	}
	keys, err := u.downloadKeys(files)
	if err != nil {
		return err
	}
	u.contents = map[string][]byte{}
	for _, f := range files {
		content := []byte(f.Content)
		if f.Kind == plan.KeyringFile {
			content = keys[f.Repo.ID]
		}
		u.contents[f.Path] = content
	}
	return nil
}

// stdin returns what the program of s reads: the content of the file it
// writes, else the standard input of valise.
func (u *unpacker) stdin(s step) io.Reader {
	if s.input != nil {
		return bytes.NewReader(s.input)
	}
	if s.writes == "" {
		return u.deps.stdin
	}
	return bytes.NewReader(u.contents[s.writes])
}

// checkWritten reads back each file written as root and checks that it is
// a regular file with the content unpack gave: nothing else may have
// replaced or changed it.
func (u *unpacker) checkWritten() error {
	for _, f := range u.files {
		if err := u.checkFile(f.Path, u.contents[f.Path]); err != nil {
			return fmt.Errorf("%s: %w", f.Path, err)
		}
	}
	return nil
}

// checkFile checks that the file at path is a regular file that holds want.
func (u *unpacker) checkFile(path string, want []byte) error {
	info, err := u.deps.files.Lstat(path)
	if err != nil {
		return fmt.Errorf("cannot check what was written: %w", err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return errors.New("a symbolic link was found instead of the file valise wrote")
	}
	if !info.Mode().IsRegular() {
		return errors.New("not a regular file")
	}
	got, err := u.deps.files.ReadFile(path)
	if err != nil {
		return fmt.Errorf("cannot check what was written: %w", err)
	}
	if !bytes.Equal(got, want) {
		return errors.New("differs from what valise wrote")
	}
	return nil
}

// removeWritten removes, as root with s's sudo options, the files that add
// repositories after checkErr found one that is not what valise wrote, and
// returns the title of the summary and the failure to report, which say
// whether they were removed.
func (u *unpacker) removeWritten(sudo string, s step, checkErr error) (title string, failed error) {
	const stoppedTitle = "Stopped before apt-get update: a repository file written as root is not the one valise wrote."
	notRemoved := func(err error) (string, error) {
		return stoppedTitle + " Nothing was rolled back.", &failure{
			code: ExitError,
			// One line: errors are printed escaped, newlines included.
			err:  fmt.Errorf("%w; apt-get update was not run; the files could not be removed: %w", checkErr, err),
			hint: u.removeFilesHint("check them"),
		}
	}
	// Not rootProgramPath: its errors say that nothing was changed.
	rm, err := u.deps.runner.LookRootProgram("rm")
	if err == nil && !filepath.IsAbs(rm) {
		err = fmt.Errorf("rm was found at %s, which is not an absolute path", rm)
	}
	if err != nil {
		return notRemoved(fmt.Errorf("cannot run rm as root: %w", err))
	}
	remove := plan.RemoveFilesCommand(u.files)
	args := append(slices.Clone(s.sudoOptions), rm)
	args = append(args, remove.Argv[1:]...)
	u.out.printf("\n==> %s\n", termsafe.Escape(plan.Command{Sudo: true, Argv: append(slices.Clone(s.sudoOptions), remove.Argv...)}.String()))
	err = u.exec(sudo, args...)
	u.noteExit(err)
	if err != nil {
		return notRemoved(fmt.Errorf("%s: %w", remove, err))
	}
	return stoppedTitle + " The valise-* repository files were removed.", &failure{
		code: ExitError,
		err:  fmt.Errorf("%w; the valise-* repository files were removed; apt-get update was not run", checkErr),
		hint: "something else changed the file as valise wrote it; check this machine before running 'valise unpack' again",
	}
}

// removeFilesHint says that the files that add repositories were written
// and how to remove them; what is the other choice, such as "check them".
func (u *unpacker) removeFilesHint(what string) string {
	return fmt.Sprintf("the valise-* repository files were written and stay: %s, or remove them with '%s', "+
		"then run 'valise unpack' again", what, plan.RemoveFilesCommand(u.files))
}

// downloadKeys returns the keyring of each repository of files, by
// repository id. A signal cancels the downloads.
func (u *unpacker) downloadKeys(files []plan.RepoFile) (map[string][]byte, error) {
	if u.interrupted() != nil {
		return nil, u.interruptedFailure("nothing was changed")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// watch cancels the downloads on a signal; it ends when they are done.
	done := make(chan struct{})
	caught := make(chan os.Signal, 1)
	var watch sync.WaitGroup
	watch.Go(func() {
		select {
		case sig := <-u.signals:
			caught <- sig
			cancel()
		case <-done:
		}
	})
	keys, err := u.fetchKeys(ctx, files)
	close(done)
	watch.Wait()
	select {
	case sig := <-caught:
		u.caught = sig
	default:
	}
	if u.caught != nil {
		return nil, u.interruptedFailure("nothing was changed")
	}
	return keys, err
}

// fetchKeys downloads the key of each repository of files and selects the
// one with its pinned fingerprint.
func (u *unpacker) fetchKeys(ctx context.Context, files []plan.RepoFile) (map[string][]byte, error) {
	keys := map[string][]byte{}
	for _, f := range files {
		if f.Kind != plan.KeyringFile {
			continue
		}
		key := f.Repo.Key
		u.out.printf("\n==> download the key of %s: %s\n", termsafe.Escape(f.Repo.ID), termsafe.Escape(key.URL))
		data, err := u.deps.fetcher.Get(ctx, key.URL)
		if err != nil {
			return nil, &failure{
				code: ExitError,
				err:  fmt.Errorf("download the key of repository %s from %s: %w; nothing was changed", f.Repo.ID, key.URL, err),
				hint: "check the network connection and run 'valise unpack' again",
			}
		}
		keyring, err := repokey.Select(data, key.Fingerprint)
		if err != nil {
			return nil, &failure{
				code: ExitError,
				err:  fmt.Errorf("the key of repository %s from %s: %w; nothing was changed", f.Repo.ID, key.URL, err),
				hint: selectHint(err),
			}
		}
		u.out.printf("    key %s selected\n", termsafe.Escape(key.Fingerprint))
		keys[f.Repo.ID] = keyring
	}
	return keys, nil
}

// selectHint says what to do when the key with the pinned fingerprint
// cannot be selected from the file the vendor publishes.
func selectHint(err error) string {
	switch {
	case errors.Is(err, repokey.ErrExpired):
		return "the vendor's key has expired; update valise, or report it to valise if the newest version pins it too"
	case errors.Is(err, repokey.ErrRevoked):
		return "the vendor revoked this key; update valise, or report it to valise if the newest version pins it too"
	case errors.Is(err, repokey.ErrDuplicate):
		return "the vendor's file holds the pinned key more than once, which valise refuses; report it to valise"
	case errors.Is(err, repokey.ErrPrivateKey):
		return "the vendor's file holds private key material, which valise refuses; report it to valise"
	case errors.Is(err, repokey.ErrNoMatch):
		return "the catalog pins this key by fingerprint and the file does not hold it; " +
			"the vendor may have changed its key: report it to valise"
	case errors.Is(err, repokey.ErrUnreadable):
		return "the file downloaded is not a key, as when a proxy answers instead of the vendor; " +
			"check the network connection, or report it to valise"
	}
	return "report it to valise"
}

// contentNote follows a command that writes a file from its standard
// input, whose content unpack listed before.
const contentNote = "  (content shown above)"

// shown is the command of s with the absolute path of its program, as it
// runs: "sudo /usr/bin/apt-get install ..." for a command run as root, or
// "sudo -n /usr/bin/apt-get install ..." without a terminal.
func (s step) shown() string {
	if s.command.Sudo {
		return plan.Command{Sudo: true, Argv: s.args}.String() + s.note()
	}
	return plan.Command{Argv: append([]string{s.name}, s.args...)}.String()
}

// heading is the command of the plan with the options given to sudo, as
// printed before it runs: "sudo -n apt-get install ..." without a terminal.
func (s step) heading() string {
	if !s.command.Sudo {
		return s.command.String()
	}
	heading := plan.Command{Sudo: true, Argv: append(slices.Clone(s.sudoOptions), s.command.Argv...)}.String()
	if s.writes != "" {
		heading += contentNote
	}
	return heading
}

// laterNote follows a command whose program the packages install.
const laterNote = "  (looked for in the system directories after the packages are installed)"

// note is contentNote for a step that writes a file, laterNote for one
// whose program is looked for later, else empty.
func (s step) note() string {
	switch {
	case s.writes != "":
		return contentNote
	case s.findLater:
		return laterNote
	}
	return ""
}

// rootProgramsHint explains which programs unpack runs as root.
const rootProgramsHint = "sudo and the programs it runs are taken only from /usr/sbin, /usr/bin, /sbin and /bin, " +
	"and must be owned by root and writable by root alone"

// resolve turns commands into steps with absolute program paths. sudo is
// the path of sudo when a step needs it, else empty. sudo and the programs
// run with it come only from the system directories, never from PATH.
// Nothing runs when a program is missing or may not run as root. The
// program of the command at index later, run as root, is looked for only
// after the packages are installed (see step.findLater); -1 for none.
func (u *unpacker) resolve(commands []plan.Command, pm platform.PackageManager, later int) (steps []step, sudo string, err error) {
	sudoOptions := u.sudoOptions()
	for i, c := range commands {
		if len(c.Argv) == 0 {
			return nil, "", fmt.Errorf("the plan has an empty command; nothing was changed")
		}
		if !c.Sudo {
			program, err := u.programPath(c.Argv[0], pm)
			if err != nil {
				return nil, "", err
			}
			steps = append(steps, step{command: c, name: program, args: slices.Clone(c.Argv[1:])})
			continue
		}
		if sudo == "" {
			if sudo, err = u.rootProgramPath("sudo"); err != nil {
				return nil, "", err
			}
		}
		if i == later {
			args := append(slices.Clone(sudoOptions), c.Argv...)
			steps = append(steps, step{command: c, name: sudo, args: args, sudoOptions: sudoOptions, findLater: true})
			continue
		}
		program, err := u.rootProgramPath(c.Argv[0])
		if err != nil {
			return nil, "", err
		}
		args := append(slices.Clone(sudoOptions), program)
		args = append(args, c.Argv[1:]...)
		steps = append(steps, step{command: c, name: sudo, args: args, sudoOptions: sudoOptions})
	}
	return steps, sudo, nil
}

// sudoOptions are the options given to sudo for every step. Without a
// terminal it is -n, so that a step sudo would ask a password for fails at
// once instead of trying to ask.
func (u *unpacker) sudoOptions() []string {
	if u.interactive {
		return nil
	}
	return []string{"-n"}
}

// rootProgramPath returns the absolute path of the program name for
// running it as root.
func (u *unpacker) rootProgramPath(name string) (string, error) {
	path, err := u.deps.runner.LookRootProgram(name)
	if err != nil {
		return "", &failure{
			code: ExitError,
			err:  fmt.Errorf("cannot run %s as root: %w; nothing was changed", name, err),
			hint: rootProgramsHint,
		}
	}
	return absolutePath(name, path)
}

// programPath returns the absolute path of the program name, run as the
// user: the path of the package manager when name is its executable, else
// the one found in PATH.
func (u *unpacker) programPath(name string, pm platform.PackageManager) (string, error) {
	path := pm.Path
	if path == "" || filepath.Base(path) != name {
		found, err := u.deps.runner.LookPath(name)
		if err != nil {
			return "", &failure{code: ExitError, err: fmt.Errorf("cannot find %s: %w; nothing was changed", name, err)}
		}
		path = found
	}
	return absolutePath(name, path)
}

// absolutePath returns path, the path found for the program name, when it
// is absolute.
func absolutePath(name, path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", &failure{
			code: ExitError,
			err:  fmt.Errorf("%s was found at %s, which is not an absolute path; nothing was changed", name, path),
		}
	}
	return path, nil
}

// sudoCheck is how unpack makes sure, before the first step that needs
// root, that the steps can run as root.
type sudoCheck struct {
	// attempts run in order until one succeeds.
	attempts []sudoAttempt
	// failure explains a failure of every attempt; hint says what to do.
	failure, hint string
}

// sudoAttempt is a command run with sudo to check it.
type sudoAttempt struct {
	// args are the arguments of sudo.
	args []string
	// shown is the command as printed.
	shown string
	// aptEnv is true for the attempt that sets DEBIAN_FRONTEND: when it
	// succeeds, apt-get runs with it.
	aptEnv bool
}

// probesAptEnv reports whether c checks that sudo lets the user set
// DEBIAN_FRONTEND, for apt-get.
func (c sudoCheck) probesAptEnv() bool {
	return slices.ContainsFunc(c.attempts, func(a sudoAttempt) bool { return a.aptEnv })
}

// checkSudo returns the check to run before the first of steps that needs
// root. In a terminal it is sudo -v, which asks for the password once, up
// front. Without one, sudo must never ask: it is sudo -n true, which works
// when the user may run any program without a password, and when that
// fails sudo -n -v, which works when every sudoers entry of the user is
// NOPASSWD (verifypw=all, the default), such as rules that allow only
// apt-get and systemctl. sudo -v alone would need a password whenever one
// entry needs it, and true alone would fail with rules that do not allow
// it. When a step runs apt-get, sudo -n true is tried first with
// DEBIAN_FRONTEND=noninteractive, as apt-get would get it: sudo refuses a
// variable its policy does not allow, and apt-get then runs without it.
// Both are skipped when true cannot run as root.
func (u *unpacker) checkSudo(steps []step) sudoCheck {
	if u.interactive {
		return sudoCheck{
			attempts: []sudoAttempt{{args: []string{"-v"}, shown: "sudo -v"}},
			failure:  "nothing was changed",
			hint:     "the steps marked sudo need root; check that your user may run sudo",
		}
	}
	var attempts []sudoAttempt
	// Without a safe true, sudo -n -v is enough to check sudo.
	if program, err := u.rootProgramPath("true"); err == nil {
		if slices.ContainsFunc(steps, step.runsAptGet) {
			attempts = append(attempts, sudoAttempt{
				args: []string{"-n", aptNoninteractiveEnv, program}, shown: "sudo -n " + aptNoninteractiveEnv + " true", aptEnv: true,
			})
		}
		attempts = append(attempts, sudoAttempt{args: []string{"-n", program}, shown: "sudo -n true"})
	}
	attempts = append(attempts, sudoAttempt{args: []string{"-n", "-v"}, shown: "sudo -n -v"})
	return sudoCheck{
		attempts: attempts,
		failure:  "sudo cannot run without a password and there is no terminal to ask for one; nothing was changed",
		hint: "run 'valise unpack' from a terminal, or allow the programs listed above " +
			"to run with sudo without a password (NOPASSWD in sudoers)",
	}
}

// verifySudo runs the attempts of check with sudo until one succeeds, and
// fails when none does. It returns errInterrupted when a signal arrived.
func (u *unpacker) verifySudo(sudo string, check sudoCheck) error {
	var failed error
	for _, a := range check.attempts {
		u.out.printf("\n==> %s\n", a.shown)
		err := u.exec(sudo, a.args...)
		if u.noteExit(err) != nil {
			return errInterrupted
		}
		if err == nil {
			u.aptNoninteractive = a.aptEnv
			return nil
		}
		err = fmt.Errorf("%s: %w", a.shown, err)
		if failed != nil {
			// One line: errors are printed escaped, newlines included.
			err = fmt.Errorf("%w; %w", failed, err)
		}
		failed = err
	}
	return &failure{code: ExitError, err: fmt.Errorf("%w; %s", failed, check.failure), hint: check.hint}
}

// runSteps runs steps in order, after check when sudo is not empty, and
// stops at the first that fails, or when a signal arrives. sudo -k drops
// the cached sudo credentials right after the last step run as root, or
// when unpack stops before it, so that nothing run later, hooks included,
// can use them. After apt-get update adds repositories, the packages are
// checked again and the install commands made again. hooks is how many
// hooks would follow. After the langpacks are installed, or locale-gen
// ran, the locales this machine does not have are warned about.
func (u *unpacker) runSteps(steps []step, sudo string, check sudoCheck, hooks int) error {
	lastSudo := -1
	for i, s := range steps {
		if s.command.Sudo {
			lastSudo = i
		}
	}
	if u.interrupted() != nil {
		u.printStopped(steps, stopped{title: "Interrupted. Nothing was changed.", done: 0, hooks: hooks})
		return u.interruptedFailure("nothing was changed")
	}
	if lastSudo >= 0 {
		if err := u.verifySudo(sudo, check); err != nil {
			if !errors.Is(err, errInterrupted) {
				return err
			}
			dropErr := u.dropSudo(sudo)
			u.printStopped(steps, stopped{title: "Interrupted. Nothing was changed.", done: 0, hooks: hooks})
			return withDropErr(u.interruptedFailure("nothing was changed"), dropErr)
		}
	}
	for i := 0; i < len(steps); i++ {
		if u.interrupted() != nil {
			var dropErr error
			if i <= lastSudo {
				dropErr = u.dropSudo(sudo)
			}
			u.printStopped(steps, stopped{title: "Interrupted. Nothing was rolled back.", done: i, hooks: hooks})
			failed := u.withFilesHint(u.interruptedFailure("nothing was rolled back"), i > 0 && steps[i-1].leavesFiles)
			return withDropErr(withLocaleTempHint(failed, u.leavesLocaleTemp(steps, i, false)), dropErr)
		}
		if steps[i].checksShell {
			if title, err := u.recheckShell(&steps[i]); err != nil {
				u.later = append([]string{"shell"}, u.later...)
				dropErr := u.dropSudo(sudo)
				u.printStopped(steps, stopped{title: title, done: i, hooks: hooks})
				return withDropErr(err, dropErr)
			}
		}
		if s := steps[i]; s.locale == localeBackup || (s.locale == localeGenerate && (i == 0 || steps[i-1].locale == localeNone)) {
			if err := u.recheckLocales(steps[i:]); err != nil {
				dropErr := u.dropSudo(sudo)
				u.printStopped(steps, stopped{
					title: "Stopped before generating the locales. Nothing was rolled back.", done: i, hooks: hooks,
				})
				return withDropErr(err, dropErr)
			}
		}
		s := u.withAptEnv(steps[i])
		var err error
		if s.skipped() {
			u.out.printf("\n==> %s: skipped, %s\n", termsafe.Escape(s.heading()), termsafe.Escape(s.skip))
		} else {
			u.out.printf("\n==> %s\n", termsafe.Escape(s.heading()))
			err = u.execWith(u.stdin(s), s.name, s.args...)
		}
		interrupted := u.noteExit(err) != nil
		var (
			checkErr error
			// checkTitle heads the summary when checkErr is not nil.
			checkTitle string
		)
		switch {
		case err != nil || interrupted:
		case s.checksFiles:
			// The files are removed before sudo -k drops the credentials.
			if checkErr = u.checkWritten(); checkErr != nil {
				checkTitle, checkErr = u.removeWritten(sudo, s, checkErr)
			}
		case s.updatesLists:
			checkErr = u.checkAdded(steps[i+1:])
			interrupted = u.interrupted() != nil
			checkTitle = "Stopped before installing: the packages of the repositories added cannot be installed. " +
				"The repositories added stay configured."
		case s.locale == localeWrite && !s.skipped():
			if checkErr = u.checkFile(plan.LocaleGenTemp, s.input); checkErr != nil {
				checkTitle = "Stopped before replacing " + plan.LocaleGenPath + ": the file written as root is not the one valise wrote. " +
					"Nothing was rolled back."
				checkErr = &failure{
					code: ExitError,
					err:  fmt.Errorf("%s: %w; %s was not changed", plan.LocaleGenTemp, checkErr, plan.LocaleGenPath),
					hint: localeTempHint,
				}
			}
		case s.locale == localeGenerate && !s.skipped():
			reportProblems(u.errOut, u.localeEdit.NotGenerated(u.deps.locales))
		case s.installsLangpacks:
			reportProblems(u.errOut, u.planned.plan.Locales.Unavailable(u.deps.locales))
		}
		var dropErr error
		if i == lastSudo || ((err != nil || checkErr != nil || interrupted) && i < lastSudo) {
			dropErr = u.dropSudo(sudo)
		}
		switch {
		case interrupted:
			report := stopped{title: "Interrupted. Nothing was rolled back.", done: i + 1, hooks: hooks}
			if err != nil {
				report.done, report.current = i, "Interrupted"
			}
			u.printStopped(steps, report)
			failed := u.withFilesHint(u.interruptedFailure("nothing was rolled back"), s.leavesFiles)
			return withDropErr(withLocaleTempHint(failed, u.leavesLocaleTemp(steps, report.done, err != nil)), dropErr)
		case err != nil:
			u.printStopped(steps, stopped{
				title: "Stopped at a failed step. Nothing was rolled back.", done: i, current: "Failed", hooks: hooks,
			})
			hint := "fix the problem and run 'valise unpack' again"
			if s.leavesFiles {
				hint = u.removeFilesHint("fix the problem")
			}
			if u.leavesLocaleTemp(steps, i, true) {
				hint = localeTempHint
			}
			hint = joinHints(installHint(s.command), hint)
			return withDropErr(&failure{code: ExitError, err: fmt.Errorf("%s: %w", s.command, err), hint: hint}, dropErr)
		case checkErr != nil:
			u.printStopped(steps, stopped{title: checkTitle, done: i + 1, hooks: hooks})
			return withDropErr(checkErr, dropErr)
		case dropErr != nil:
			except := ""
			if slices.ContainsFunc(steps[:i+1], step.skipped) {
				except = ", except the ones skipped"
			}
			return &failure{
				code: ExitError,
				err: fmt.Errorf("%w; the steps up to %s were applied%s, but the sudo credentials may still be cached, "+
					"so nothing else was run", dropErr, s.command, except),
				hint: "run 'sudo -k' yourself, then 'valise unpack' again to run the rest",
			}
		}
	}
	return nil
}

// recheckLocales reads again the locales of this machine,
// /etc/locale.gen and SUPPORTED right before the locale steps, the first
// of rest, run, after the packages are installed, and makes them do what
// is left: the new /etc/locale.gen is written with its mode and owner as
// they are now, and a step with nothing to do is skipped. Locales this
// machine does not support are left out with a warning. As in the plan,
// when the locales or those files cannot be read, no locale is generated,
// with a warning, and unpack goes on; it fails only when /etc/locale.gen
// must be written and the plan did not show that, or locale-gen may not
// run as root. A line added to an edit the plan showed is a warning.
func (u *unpacker) recheckLocales(rest []step) error {
	locales := u.planned.plan.Locales
	if u.deps.locales == nil || locales == nil || locales.Gen == nil {
		return &failure{code: ExitError, err: errors.New("cannot read the locales of this machine; the locales were not generated")}
	}
	edit, issues, err := locales.Recheck(u.deps.locales)
	reportProblems(u.errOut, issues)
	if errors.Is(err, plan.ErrLocaleGenChanged) {
		return &failure{
			code: ExitError,
			err:  fmt.Errorf("locales: %w; the locales were not generated", err),
			hint: "run 'valise unpack' again to see the new plan",
		}
	}
	if err != nil {
		u.errOut.printf("warning: env_vars: %s, so the locales are not generated\n", termsafe.Escape(err.Error()))
		for i := range rest {
			if rest[i].locale != localeNone {
				rest[i].skip = "the locales of this machine could not be checked"
			}
		}
		return u.writeErr()
	}
	u.localeEdit = edit
	i := 0
	if locales.Gen.Edit {
		backup, write, rename := &rest[0], &rest[1], &rest[2]
		if edit.Content == nil {
			const why = "no line of " + plan.LocaleGenPath + " changes"
			backup.skip, write.skip, rename.skip = why, why, why
		} else {
			if !edit.Exists {
				backup.skip = plan.LocaleGenPath + " does not exist"
			}
			// The absolute path of install follows the sudo options.
			install := write.args[len(write.sudoOptions)]
			write.command = edit.Write
			write.args = append(append(slices.Clone(write.sudoOptions), install), edit.Write.Argv[1:]...)
			write.input = edit.Content
		}
		i = 3
	}
	generate := &rest[i]
	switch {
	case edit.AllAvailable:
		generate.skip = "the locales are available"
	case !edit.Generate:
		generate.skip = "none of the missing locales can be generated on this machine"
	case generate.findLater:
		// Not rootProgramPath: its errors say that nothing was changed.
		name := generate.command.Argv[0]
		program, err := u.deps.runner.LookRootProgram(name)
		if err == nil && !filepath.IsAbs(program) {
			err = fmt.Errorf("%s was found at %s, which is not an absolute path", name, program)
		}
		if err != nil {
			return &failure{
				code: ExitError,
				err:  fmt.Errorf("cannot run %s as root: %w; the locales were not generated", name, err),
				hint: rootProgramsHint,
			}
		}
		generate.args = append(append(slices.Clone(generate.sudoOptions), program), generate.command.Argv[1:]...)
		generate.findLater = false
	}
	return u.writeErr()
}

// aptNoninteractiveEnv keeps debconf, which apt-get runs, from trying an
// interactive front end without a terminal.
const aptNoninteractiveEnv = "DEBIAN_FRONTEND=noninteractive"

// runsAptGet reports whether s runs apt-get as root.
func (s step) runsAptGet() bool {
	return s.command.Sudo && len(s.command.Argv) > 0 && s.command.Argv[0] == "apt-get"
}

// skipped reports whether s is not run, for the reason in s.skip.
func (s step) skipped() bool { return s.skip != "" }

// withAptEnv returns s with DEBIAN_FRONTEND=noninteractive given to sudo
// before apt-get, when u.aptNoninteractive is true: sudo sets it for
// apt-get.
func (u *unpacker) withAptEnv(s step) step {
	if !u.aptNoninteractive || !s.runsAptGet() {
		return s
	}
	n := len(s.sudoOptions)
	s.sudoOptions = append(slices.Clone(s.sudoOptions), aptNoninteractiveEnv)
	s.args = append(append(slices.Clone(s.args[:n]), aptNoninteractiveEnv), s.args[n:]...)
	return s
}

// recheckShell reads /etc/shells again right before s, the step that
// changes the login shell, runs: the shell planned must still be listed,
// and a shell the plan installed must be listed now, with the path set
// taken from there. It updates s and the plan with that path. When the
// shell is not listed it returns the title of the summary and the
// failure to report.
func (u *unpacker) recheckShell(s *step) (title string, err error) {
	sh := u.planned.plan.Shell
	name := termsafe.Escape(sh.Name)
	data, err := u.deps.userMachine.ReadFile(plan.EtcShells)
	if err != nil {
		return "Stopped before changing the login shell. Nothing was rolled back.", &failure{
			code: ExitError,
			err:  fmt.Errorf("shell.default: cannot read %s: %w; the login shell was not changed", plan.EtcShells, err),
			hint: "fix the problem and run 'valise unpack' again",
		}
	}
	shellPath, err := sh.Recheck(data, u.deps.userMachine)
	if err != nil {
		title := fmt.Sprintf("Stopped: %s cannot be the login shell. Nothing was rolled back.", termsafe.Escape(sh.Path))
		switch {
		case errors.Is(err, plan.ErrNotListed) && sh.State == plan.ShellAfterInstall:
			title = fmt.Sprintf("Stopped: %s is not in %s after installing it. Nothing was rolled back.", name, plan.EtcShells)
		case errors.Is(err, plan.ErrNotListed):
			title = fmt.Sprintf("Stopped: %s is no longer in %s. Nothing was rolled back.", termsafe.Escape(sh.Path), plan.EtcShells)
		}
		return title, &failure{
			code: ExitError,
			err:  fmt.Errorf("shell.default: %w; the login shell was not changed", err),
			hint: fmt.Sprintf("check that %s is installed and listed in %s, then run 'valise unpack' again", sh.Name, plan.EtcShells),
		}
	}
	if shellPath != sh.Path {
		// sh is the plan's own LoginShell (a pointer shared with
		// u.planned.plan): updating its Path makes the summary and the
		// message after the steps name the shell actually set.
		// The absolute path of usermod follows the sudo options.
		usermod := s.args[len(s.sudoOptions)]
		cmd := plan.ShellCommand(shellPath, sh.User)
		s.command = cmd
		s.args = append(append(slices.Clone(s.sudoOptions), usermod), cmd.Argv[1:]...)
		sh.Path = shellPath
	}
	return "", nil
}

// withDropErr adds to the failure err that sudo -k failed too, when
// dropErr is not nil, keeping its hint.
func withDropErr(err, dropErr error) error {
	if dropErr == nil {
		return err
	}
	f, ok := errors.AsType[*failure](err)
	if !ok || f.err == nil {
		return errors.Join(err, dropErr)
	}
	return &failure{
		code: f.code,
		// One line: errors are printed escaped, newlines included.
		err:  fmt.Errorf("%w; also %w; the sudo credentials may still be cached", f.err, dropErr),
		hint: joinHints(f.hint, "run 'sudo -k' yourself"),
	}
}

// withFilesHint adds to the failure err the hint that the repository files
// written stay and how to remove them, when stay is true.
func (u *unpacker) withFilesHint(err error, stay bool) error {
	f, ok := errors.AsType[*failure](err)
	if !stay || !ok {
		return err
	}
	return &failure{code: f.code, err: f.err, hint: joinHints(f.hint, u.removeFilesHint("check them"))}
}

// localeTempHint says how to remove the file written beside
// /etc/locale.gen when unpack stops before it replaces it.
const localeTempHint = "check this machine, remove " + plan.LocaleGenTemp + " with 'sudo rm -f -- " + plan.LocaleGenTemp +
	"', then run 'valise unpack' again"

// leavesLocaleTemp reports whether the file written beside /etc/locale.gen
// is left when unpack stops after the done first steps: the step that
// writes it ran and the one that renames it did not complete. failed is
// true when the step after the done ones ran and did not complete.
func (u *unpacker) leavesLocaleTemp(steps []step, done int, failed bool) bool {
	ran := steps[:done]
	if failed {
		ran = steps[:done+1]
	}
	is := func(part localeStep) func(step) bool {
		return func(s step) bool { return s.locale == part && !s.skipped() }
	}
	if !slices.ContainsFunc(ran, is(localeWrite)) || slices.ContainsFunc(steps[:done], is(localeRename)) {
		return false
	}
	_, err := u.deps.files.Lstat(plan.LocaleGenTemp)
	return !errors.Is(err, fs.ErrNotExist)
}

// withLocaleTempHint adds localeTempHint to err, a *failure, when left is
// true.
func withLocaleTempHint(err error, left bool) error {
	f, ok := errors.AsType[*failure](err)
	if !left || !ok {
		return err
	}
	return &failure{code: f.code, err: f.err, hint: joinHints(f.hint, localeTempHint)}
}

// installHint returns what to try first when the install command c of dnf
// or pacman fails, or "" for any other command. valise reads their
// metadata but never refreshes it: pacman may then look for package
// versions its mirrors no longer have, and the dnf cache may be stale.
func installHint(c plan.Command) string {
	if !c.Sudo || len(c.Argv) < 2 {
		return ""
	}
	switch {
	case c.Argv[0] == "pacman" && c.Argv[1] == "-S":
		return "if pacman could not find or download a package, update the system with 'sudo pacman -Syu' first"
	case c.Argv[0] == "dnf" && c.Argv[1] == "install":
		return "if dnf could not find or download a package, refresh its metadata with 'sudo dnf makecache'"
	}
	return ""
}

// joinHints returns the hints first and then, on one line.
func joinHints(first, then string) string {
	if first == "" {
		return then
	}
	return first + "; " + then
}

// checkAdded checks again the packages of the plan after apt-get update
// added its repositories, and replaces the install commands at the start
// of rest with the ones that pin the versions chosen. It does nothing with
// --no-verify.
func (u *unpacker) checkAdded(rest []step) error {
	if !u.opts.verify {
		return nil
	}
	pl := u.planned.plan
	tool := termsafe.Escape(plan.QueryTool(pl.Target.Manager))
	u.out.printf("\nChecking the packages of the repositories added with %s.\n", tool)
	checked, problems := plan.VerifyAdded(pl, u.deps.packages(u.planned.platform))
	const hint = "the repositories added stay configured; fix the problem and run 'valise unpack' again"
	if reportProblems(u.errOut, problems) {
		return &failure{
			code: ExitPlanErrors,
			err:  errors.New("some packages cannot be installed from the repositories added; nothing was installed"),
			hint: hint,
		}
	}
	if !checked.Checked {
		return &failure{
			code: ExitError,
			err:  fmt.Errorf("could not check the packages with %s after adding the repositories; nothing was installed", tool),
			hint: hint,
		}
	}
	install, _, err := u.resolve(checked.Install, u.planned.platform.PackageManager, -1)
	if err != nil {
		return err
	}
	if len(install) != len(pl.Install) || len(install) > len(rest) {
		return &failure{code: ExitError, err: errors.New("the install commands changed after adding the repositories; nothing was installed")}
	}
	copy(rest, install)
	u.planned.plan = checked
	printPackages(u.out, checked.Packages)
	return nil
}

// dropSudo runs sudo -k, which drops the cached sudo credentials without
// asking for a password.
func (u *unpacker) dropSudo(sudo string) error {
	u.out.printf("\n==> sudo -k\n")
	if err := u.exec(sudo, "-k"); err != nil {
		return fmt.Errorf("sudo -k: %w", err)
	}
	u.sudoDropped = true
	return nil
}

// dropSudoBeforeHooks drops the sudo credentials that the user, or a
// program run before, may have cached, so that hooks cannot use them. It
// runs sudo -k unless nothing ran since the last one, and does nothing when
// sudo is not installed. Hooks must not run when it fails.
func (u *unpacker) dropSudoBeforeHooks() error {
	if u.sudoDropped {
		return nil
	}
	sudo, err := u.deps.runner.LookRootProgram("sudo")
	var notFound *platform.RootProgramNotFoundError
	if errors.As(err, &notFound) {
		return nil
	}
	if err == nil && !filepath.IsAbs(sudo) {
		err = fmt.Errorf("sudo was found at %s, which is not an absolute path", sudo)
	}
	if err != nil {
		return &failure{
			code: ExitError,
			err:  fmt.Errorf("cannot drop the sudo credentials before the hooks: %w; no hook was run", err),
			hint: rootProgramsHint,
		}
	}
	if err := u.dropSudo(sudo); err != nil {
		return &failure{
			code: ExitError,
			err:  fmt.Errorf("%w; the sudo credentials may still be cached, so no hook was run", err),
			hint: "run 'sudo -k' yourself, then 'valise unpack' again to run the hooks",
		}
	}
	return nil
}

// stopped says how far the steps got when unpack stopped.
type stopped struct {
	// title is printed first.
	title string
	// done is how many steps, from the first, were done or skipped.
	done int
	// current, when not empty, labels the step after the done ones, which
	// did not complete: "Failed" or "Interrupted".
	current string
	// hooks is how many hooks were not run.
	hooks int
}

// printStopped lists the steps done, the ones skipped with their reason,
// the one that failed or was interrupted, and the ones not run.
func (u *unpacker) printStopped(steps []step, r stopped) {
	u.out.printf("\n%s\n", r.title)
	list := func(title string, steps []step) {
		if len(steps) == 0 {
			return
		}
		u.out.printf("%s:\n", title)
		for _, s := range steps {
			u.out.printf("  %s\n", termsafe.Escape(s.command.String()))
		}
	}
	var done, skipped []step
	for _, s := range steps[:r.done] {
		if s.skipped() {
			skipped = append(skipped, s)
		} else {
			done = append(done, s)
		}
	}
	list("Done", done)
	if len(skipped) > 0 {
		u.out.printf("Skipped:\n")
		for _, s := range skipped {
			u.out.printf("  %s: %s\n", termsafe.Escape(s.command.String()), termsafe.Escape(s.skip))
		}
	}
	next := r.done
	if r.current != "" {
		list(r.current, steps[r.done:r.done+1])
		next++
	}
	list("Not run", steps[next:])
	if len(u.later) > 0 {
		u.out.printf("Not done: %s.\n", strings.Join(u.later, ", "))
	}
	if r.hooks > 0 {
		u.out.printf("Hooks not run: %s.\n", plural(r.hooks, "hook"))
	}
}

// runHooks confirms and runs hooks, in order, with the shell of the user,
// after dropping the cached sudo credentials, and stops at the first that
// fails or when a signal arrives.
func (u *unpacker) runHooks(hooks []string) error {
	if len(hooks) == 0 {
		return nil
	}
	shell := u.shell()
	if !u.interactive {
		if !u.opts.allowHooks {
			u.errOut.printf("warning: hooks.post_unpack: %s not run: standard input is not a terminal; "+
				"pass --allow-hooks to run them\n", plural(len(hooks), "hook"))
			return u.writeErr()
		}
	} else {
		u.out.printf("\nHooks (hooks.post_unpack), run one by one with %s as your user, without sudo:\n",
			termsafe.Escape(shell))
		for _, h := range hooks {
			u.out.printf("  %s\n", termsafe.Escape(h))
		}
		if err := u.writeErr(); err != nil {
			return err
		}
		ok, err := u.confirm("Run these hooks?")
		if errors.Is(err, errInterrupted) {
			u.out.printf("Interrupted. No hook was run.\n")
			return u.interruptedFailure("no hook was run")
		}
		if err != nil {
			return err
		}
		if !ok {
			u.out.printf("Hooks skipped.\n")
			return u.writeErr()
		}
	}
	// Never run hooks when the plan, which shows them, could not be shown.
	if err := u.writeErr(); err != nil {
		return err
	}
	if err := u.dropSudoBeforeHooks(); err != nil {
		return err
	}
	for i, h := range hooks {
		if u.interrupted() != nil {
			u.out.printf("\nInterrupted; %s not run.\n", plural(len(hooks)-i, "hook"))
			return u.interruptedFailure("hooks not run")
		}
		u.out.printf("\n==> %s\n", termsafe.Escape(h))
		err := u.exec(shell, "-c", h)
		if u.noteExit(err) != nil {
			u.out.printf("\nInterrupted at a hook; %s not run.\n", plural(len(hooks)-i-1, "hook"))
			return u.interruptedFailure(fmt.Sprintf("at hooks.post_unpack[%d]", i))
		}
		if err != nil {
			if rest := len(hooks) - i - 1; rest > 0 {
				u.out.printf("\nStopped at a failed hook; %s not run.\n", plural(rest, "hook"))
			}
			return &failure{code: ExitError, err: fmt.Errorf("hooks.post_unpack[%d]: %w", i, err)}
		}
	}
	u.out.printf("\nHooks done.\n")
	return u.writeErr()
}

// interrupted returns the first signal received, or nil. It does not
// wait.
func (u *unpacker) interrupted() os.Signal {
	if u.caught == nil {
		select {
		case sig := <-u.signals:
			u.caught = sig
		default:
		}
	}
	return u.caught
}

// noteExit records as received the signal that ended the program whose
// error is err, when it is SIGINT or SIGTERM: the terminal sends Ctrl-C
// to the program and to valise, and the program may end before valise
// sees its own. It returns the first signal received, or nil.
func (u *unpacker) noteExit(err error) os.Signal {
	if sig, ok := platform.ExitSignal(err); ok && u.caught == nil && (sig == os.Interrupt || sig == syscall.SIGTERM) {
		u.caught = sig
	}
	return u.interrupted()
}

// interruptedFailure is the failure of unpack stopped by the signal it
// caught; what says what was left, such as "nothing was changed".
func (u *unpacker) interruptedFailure(what string) error {
	return signalFailure(u.caught, what)
}

// fallbackShell runs the hooks when SHELL is not an absolute path.
const fallbackShell = "/bin/sh"

// shell returns the shell of the user, from SHELL, when it is an absolute
// path; else fallbackShell.
func (u *unpacker) shell() string {
	if s := u.deps.getenv("SHELL"); filepath.IsAbs(s) {
		return s
	}
	return fallbackShell
}

// exec runs the program at the absolute path name with args, connected to
// the streams of valise, as execWith.
func (u *unpacker) exec(name string, args ...string) error {
	return u.execWith(u.deps.stdin, name, args...)
}

// execWith runs the program at the absolute path name with args, reading
// stdin and writing to the output of valise, and records the first signal
// received while it runs. SIGTERM is passed on to the program, so that
// unpack does not wait for a program that nothing else would end; sudo
// passes it on to the program it runs, and a shell does not pass it on to
// the programs it started. SIGINT is not: Ctrl-C reaches the program from
// the terminal.
func (u *unpacker) execWith(stdin io.Reader, name string, args ...string) error {
	return u.execEnv(stdin, "", nil, name, args...)
}

// execEnv runs the program as execWith does, in the directory dir, with env
// as its whole environment; an empty dir runs it in the current directory
// of valise, and a nil env inherits the environment of valise.
func (u *unpacker) execEnv(stdin io.Reader, dir string, env []string, name string, args ...string) error {
	u.sudoDropped = false
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	run := func() error {
		if env == nil && dir == "" {
			return u.deps.runner.Run(ctx, stdin, u.stdout, u.stderr, name, args...)
		}
		return u.deps.runner.RunEnvDir(ctx, dir, env, stdin, u.stdout, u.stderr, name, args...)
	}
	if u.signals == nil {
		return run()
	}
	// watch receives the signals while the program runs; it ends after it.
	done := make(chan struct{})
	var (
		first os.Signal
		watch sync.WaitGroup
	)
	watch.Go(func() {
		for {
			select {
			case sig := <-u.signals:
				if first == nil {
					first = sig
				}
				if sig == syscall.SIGTERM {
					cancel()
				}
			case <-done:
				return
			}
		}
	})
	err := run()
	close(done)
	watch.Wait()
	if u.caught == nil {
		u.caught = first
	}
	return err
}

// confirm asks question on stdout and reads the answer from stdin. Only
// "y" or "yes", in any case, is a yes; anything else, end of input
// included, is a no.
func (u *unpacker) confirm(question string) (bool, error) {
	u.out.printf("\n%s [y/N] ", question)
	if err := u.out.err; err != nil {
		return false, err
	}
	if u.interrupted() != nil {
		u.out.printf("\n")
		return false, errInterrupted
	}
	// Only what is typed after the question answers it.
	u.deps.flushInput()
	a, interrupted := u.readAnswer()
	if interrupted {
		u.out.printf("\n")
		return false, errInterrupted
	}
	if a.err != nil {
		return false, fmt.Errorf("read the answer: %w", a.err)
	}
	if !a.complete {
		// End of input: end the prompt line.
		u.out.printf("\n")
	}
	switch strings.ToLower(strings.TrimSpace(a.line)) {
	case "y", "yes":
		return true, nil
	}
	return false, nil
}

// answer is a line read from stdin by readLine.
type answer struct {
	line     string
	complete bool
	err      error
}

// readAnswer reads a line from stdin, unless a signal arrives first:
// interrupted is then true. The read runs in a goroutine that, after a
// signal, stays blocked on stdin until the next line or the end of input;
// unpack exits right after a signal, so nothing else reads stdin.
func (u *unpacker) readAnswer() (a answer, interrupted bool) {
	if u.signals == nil {
		line, complete, err := readLine(u.deps.stdin)
		return answer{line, complete, err}, false
	}
	read := make(chan answer, 1)
	go func() {
		line, complete, err := readLine(u.deps.stdin)
		read <- answer{line, complete, err}
	}()
	select {
	case a := <-read:
		return a, false
	case sig := <-u.signals:
		u.caught = sig
		return answer{}, true
	}
}

// maxAnswer bounds how much of an answer readLine keeps.
const maxAnswer = 64

// readLine reads one line from r, one byte at a time so that nothing after
// it is consumed: the programs run next read the same stdin. It keeps the
// first maxAnswer bytes. complete is false when the input ended before a
// newline.
func readLine(r io.Reader) (line string, complete bool, err error) {
	if r == nil {
		return "", false, nil
	}
	var kept []byte
	buf := make([]byte, 1)
	for {
		n, err := r.Read(buf)
		if n == 1 {
			if buf[0] == '\n' {
				return string(kept), true, nil
			}
			if len(kept) < maxAnswer {
				kept = append(kept, buf[0])
			}
		}
		if errors.Is(err, io.EOF) {
			return string(kept), false, nil
		}
		if err != nil {
			return string(kept), false, err
		}
	}
}
