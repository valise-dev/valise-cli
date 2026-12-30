package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/catalogcheck"
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/manifest/tomlfile"
	"github.com/valise-dev/valise-cli/internal/packing"
	"github.com/valise-dev/valise-cli/internal/platform"
	"github.com/valise-dev/valise-cli/internal/termsafe"
)

// packOptions are the options of valise pack.
type packOptions struct {
	// yes writes the file without asking (--yes).
	yes bool
	// force overwrites an existing file (--force).
	force bool
	// stdout prints the file instead of writing it (--stdout, or -f -).
	stdout bool
	// exclude are the tool ids left out (--exclude).
	exclude []string
	// redact leaves out the git name and email and the dotfiles source
	// (--redact).
	redact bool
	// noShell and noGit leave out [shell] and [git] (--no-shell,
	// --no-git).
	noShell bool
	noGit   bool
	// dotfiles writes the dotfiles repository detected, or the source it
	// holds (--dotfiles[=SOURCE]).
	dotfiles dotfilesFlag
	// noTUI asks with the plain-text review even on a terminal (--no-tui).
	noTUI bool
	// noEnv leaves out [env_vars] (--no-env).
	noEnv bool
	// folders writes the work folders detected (--folders); noFolders
	// detects none (--no-folders).
	folders   bool
	noFolders bool
	// folderArgs are the folders given as NAME=PATH (--folder).
	folderArgs []string
	// noMise leaves out [mise] (--no-mise).
	noMise bool
	// noDetect does not look for tools installed without mise
	// (--no-detect).
	noDetect bool
	// includeLoose writes the unchecked entries detected (loose programs
	// and asdf entries not in the curated list) without the checklist, and
	// starts them checked in it (--include-loose).
	includeLoose bool
}

// stdoutFile is the --file value that prints the file instead of writing
// it.
const stdoutFile = "-"

// manifestMode is the mode of the file pack writes: valise.toml is meant
// to be read and shared, and holds no secrets.
const manifestMode fs.FileMode = 0o644

// maxNotCaptured bounds how many package names not in the catalog the
// review lists.
const maxNotCaptured = 40

func newPackCommand(global *globalOptions, deps dependencies) *cobra.Command {
	var opts packOptions
	cmd := &cobra.Command{
		Use:   "pack",
		Short: "Scan this machine and write valise.toml (never captures secrets)",
		Long: `Scan this machine and write valise.toml.

pack reads the packages installed explicitly (not those installed as
dependencies) and writes the ones the tool catalog knows as [tools]. It
only reads, without network and without sudo: apt-mark showmanual and
dpkg-query with apt; dnf -C repoquery --userinstalled with dnf; pacman -Qe
with pacman; brew leaves --installed-on-request and brew list with
Homebrew (brew may download its formula index when it has none cached).
apt-mark, dpkg-query, dnf, pacman and systemctl are taken only
from /usr/sbin, /usr/bin, /sbin and /bin, never from PATH.

A package maps back to its tool also when the distribution names it
differently (valkey for redis, moby-engine for docker, base-devel for
build-essential) or when the name holds the major version (postgresql-16,
nodejs22-bin, node@22). The version written is the major of the installed
version for tools with majors (node = "22"), else "latest", or "system"
when only that installs the same package (docker.io on Debian). It is
always one that installs that very package again on this machine, so
'valise check' finds it; a package no version installs again is listed as
not captured. "lts" is never written. The packages not in the catalog are
listed by name, but those of the base system and the shared libraries
(apt: Priority required or important, Section libs or oldlibs; pacman:
base), which are only counted.

For a captured tool with a service, service = true is written when the
service is enabled (systemctl is-enabled; brew services info on macOS).
When systemd is not running, no service is captured.

pack also writes [shell] default from $SHELL (bash, zsh or fish), and
[git] name, email and default_branch from user.name, user.email and
init.defaultBranch of the global git configuration
($XDG_CONFIG_HOME/git/config, then ~/.gitconfig). It reads those files
itself and runs no git; [include] and [includeIf] are not followed. It
looks for a dotfiles repository (~/.dotfiles, ~/dotfiles,
~/.config/dotfiles, chezmoi, yadm) and proposes its origin URL as
[dotfiles] source, without credentials; it is written only when checked
in the checklist or with --dotfiles, which also takes a source of its
own (--dotfiles=SOURCE). --no-shell and --no-git leave those sections
out; --redact leaves out the git name and email and [dotfiles], and the env
values that hold the user name or may reveal internal hosts (GOPRIVATE,
a GOPROXY or NPM_CONFIG_PREFIX other than the public ones), to share the
file.

pack writes [env_vars] from two places only. From the environment it
takes only a fixed list of variables: EDITOR, VISUAL, PAGER, MANPAGER,
LANG, LANGUAGE, the LC_ variables, TZ, and where Go, pnpm, npm, pyenv,
pipx, Cargo, rustup and Java keep their files (GOPATH, PNPM_HOME, ...);
never PATH, tokens or anything else. It also reads the block between
"# >>> valise >>>" and "# <<< valise <<<" of the rc file of the shell
(~/.bashrc, ${ZDOTDIR:-~}/.zshrc or, for fish,
${XDG_CONFIG_HOME:-~/.config}/fish/config.fish), whose
values win: only lines export NAME='value' (fish: set -gx NAME 'value')
are read, any other line is skipped with a note. The home directory in
a value is written as {{ user.home }}; a value that looks like a secret
is written as the marker ${secret:NAME}, which unpack asks for, never as
the value. --no-env leaves [env_vars] out; a row unchecked leaves that
variable out.

pack proposes [folders] for the work folders found in the home directory
(~/code, ~/projects, ~/Projects, ~/src, ~/dev, ~/work, ~/repos, ~/go),
named in lower case ("projects-2" for a second one with the same name),
unchecked; --folders writes them all, --folder NAME=PATH adds one of
your own (an absolute path under the home is written as ~/...) and
--no-folders detects none.

pack writes [mise] from the [tools] of the global mise configuration
($MISE_GLOBAL_CONFIG_FILE, else $MISE_CONFIG_DIR/config.toml, else
${XDG_CONFIG_HOME:-~/.config}/mise/config.toml), which it reads itself,
without running mise; config.local.toml, the system configuration and
project files are not read. Only mise registry short names (node, pnpm,
opentofu) with a version string ("lts", "latest", "22") are written: an
array writes its first version and a table its version, with a note, and
explicit backends (npm:prettier, cargo:ripgrep), ref:, path: and other
versions are listed as not captured. When pack writes [mise] and mise is
not installed from the packages, it adds mise = "latest" to [tools]. A
row unchecked leaves that tool out; --no-mise leaves [mise] out.
--redact does not change [mise].

pack also looks for tools installed without mise and proposes them for
[mise], reading files and directories only, never running a manager or a
program: node from nvm, fnm or volta (with pnpm and yarn), python from
pyenv, ruby from rbenv, go from goenv, the ~/.tool-versions of asdf,
java, gradle, maven and kotlin from SDKMAN, rust from rustup, go and
node installed by hand in /usr/local, and programs of a curated list of
mise names (terraform, kubectl, rg, ...) in ~/.local/bin, ~/.cargo/bin,
~/go/bin and /usr/local/bin. Versions are reduced to the major ("22";
"3.12" for python, ruby, go and rust); loose programs get "latest". Each
tool is written once: the mise config wins, then version managers,
installs by hand and loose programs. Rows say where a tool comes from
("node  \"22\"  from nvm → mise") and start checked, but the unchecked
entries: loose programs, which may be false positives, and asdf entries
that are neither a runtime (node, python, go, ...) nor in the curated
list, which may name another tool in mise. They start unchecked, and
without the checklist they are not written; --include-loose starts them
checked, and writes them without the checklist. A tool [tools] already
installs from the packages stays there, with a note. --exclude leaves a
tool out of [mise] too, whether it comes from the mise config or was
detected, and also takes a mise name that is not a catalog tool id (it
then applies to [mise] only). Programs linked into the tools of uv (uv
tool install) or out of WSL (Docker Desktop, Windows drives), and npm
and pipx globals, are listed as not captured. To find these directories
pack reads only NVM_DIR, FNM_DIR, XDG_DATA_HOME, VOLTA_HOME, PYENV_ROOT,
RBENV_ROOT, GOENV_ROOT, ASDF_DATA_DIR, SDKMAN_DIR, RUSTUP_HOME,
CARGO_HOME, GOBIN, GOPATH, NPM_CONFIG_PREFIX, npm_config_prefix,
PIPX_HOME, UV_TOOL_DIR and MISE_DATA_DIR; the detection never writes
them, while [env_vars] still captures those of its own list (PYENV_ROOT,
RUSTUP_HOME, CARGO_HOME, GOBIN, GOPATH, NPM_CONFIG_PREFIX, PIPX_HOME).
--no-detect skips this search (the mise config is still read); --no-mise
skips both.

Secrets are never written: every value is checked for private keys,
tokens (AWS, GitHub, GitLab, Slack, Google, Stripe, JWT), passwords in
URLs and long random strings; one that looks like a secret is left out
and listed in the review, without showing it.

Before writing, pack shows the tools with their version and the package
they come from, the shell, git and dotfiles values, the tools left out
with --exclude and the packages not captured, then asks "Write <file>?".
On a terminal they are shown as a checklist, all checked but the
dotfiles source and the folders detected: space toggles a row, enter
confirms and esc cancels; an unchecked row is left out, a tool as with
--exclude. --no-tui asks with plain text instead. Without a terminal it
needs --yes.
The file is checked as 'valise check' does before it is written, then
written atomically with mode 0644. An existing file is only replaced
with --force; a symbolic link is never written through. --stdout (or
-f -) prints the file instead, with the review on stderr.

Exit status is 0 when the file was written or printed, or the
confirmation declined; 1 on any error, such as an unsupported machine,
an existing file without --force or packages that cannot be read.`,
		Example: `  valise pack
  valise pack --exclude docker,vscode -f dev.toml
  valise pack --stdout > valise.toml
  valise pack --redact --stdout     # to share, without name, email and dotfiles
  valise pack --yes --dotfiles=https://github.com/me/dotfiles.git
  valise pack --yes --force         # in a script
  valise pack --folders --folder www=/var/www/app --no-env`,
		GroupID: groupCore,
		Args:    packArgs(&opts),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if opts.folders && opts.noFolders {
				return usageError(cmd, errors.New("--folders and --no-folders cannot be used together"))
			}
			return runPack(global.file, opts, deps, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().BoolVar(&opts.yes, "yes", false, "write the file without asking for confirmation")
	cmd.Flags().BoolVar(&opts.force, "force", false, "overwrite the file if it exists")
	cmd.Flags().BoolVar(&opts.stdout, "stdout", false, "print the file to stdout instead of writing it (same as -f -)")
	cmd.Flags().StringSliceVar(&opts.exclude, "exclude", nil,
		"tool ids to leave out (e.g. docker,vscode); a mise name leaves that tool out of [mise]")
	cmd.Flags().BoolVar(&opts.noTUI, "no-tui", false, "review with plain text instead of the interactive checklist")
	cmd.Flags().BoolVar(&opts.redact, "redact", false,
		"leave out the git name and email and the dotfiles source, to share the file")
	cmd.Flags().BoolVar(&opts.noShell, "no-shell", false, "do not write [shell]")
	cmd.Flags().BoolVar(&opts.noGit, "no-git", false, "do not write [git] (--exclude git leaves out the git tool)")
	cmd.Flags().Var(&opts.dotfiles, "dotfiles",
		"write the dotfiles repository detected, or --dotfiles=SOURCE (a path, an https:// URL or a git@ address)")
	cmd.Flags().Lookup("dotfiles").NoOptDefVal = "true"
	cmd.Flags().BoolVar(&opts.noEnv, "no-env", false, "do not write [env_vars]")
	cmd.Flags().BoolVar(&opts.folders, "folders", false, "write the work folders detected (~/code, ~/projects, ...)")
	cmd.Flags().BoolVar(&opts.noFolders, "no-folders", false, "do not detect work folders (--folder still adds one)")
	cmd.Flags().StringArrayVar(&opts.folderArgs, "folder", nil, "add a folder as NAME=PATH (repeatable), such as code=~/code")
	cmd.Flags().BoolVar(&opts.noMise, "no-mise", false, "do not write [mise] (the tools of the global mise config)")
	cmd.Flags().BoolVar(&opts.noDetect, "no-detect", false,
		"do not look for tools installed without mise (nvm, pyenv, ~/.local/bin, ...); the mise config is still read")
	cmd.Flags().BoolVar(&opts.includeLoose, "include-loose", false,
		"write the unchecked entries detected: loose programs (~/.local/bin, ...) and asdf entries not in the curated list")
	return cmd
}

// runPack captures the tools and services of the machine of deps and the
// shell, git identity and dotfiles of its user, shows them and writes
// them to path, or prints them to stdout.
func runPack(path string, opts packOptions, deps dependencies, stdout, stderr io.Writer) error {
	toStdout := opts.stdout || path == stdoutFile
	c, err := deps.catalog()
	if err != nil {
		return err
	}
	if err := checkExcludes(c, opts.exclude); err != nil {
		return err
	}
	p, err := detectSupported(deps.platform)
	if err != nil {
		return &failure{
			code: ExitError,
			err:  fmt.Errorf("cannot pack this machine: %w", err),
			hint: "valise supports Debian-based Linux with apt, Fedora with dnf, Arch-based Linux with pacman " +
				"and macOS with Homebrew",
		}
	}
	if !toStdout {
		if err := checkDestination(path, opts.force); err != nil {
			return err
		}
	}

	envFolders, err := readEnvAndFolders(opts, deps)
	if err != nil {
		return err
	}
	user := redactUser(opts, deps)

	target := catalog.TargetOf(p)
	services := p.PackageManager.Name == platform.ManagerBrew || p.Systemd
	identity, notes := readIdentity(opts, deps)
	miseConfig, miseNotes := readMise(opts, deps)
	notes = append(notes, miseNotes...)
	in := packing.Input{
		Services: services, Exclude: opts.exclude,
		Identity: identity, Notes: append(notes, envFolders.notes...), Header: packHeader(p, deps.now, redactHeader(opts.redact, user)),
		EnvVars: envFolders.vars, Home: envFolders.home, Redact: opts.redact, RedactUser: user, Folders: envFolders.folders,
		Mise: miseConfig, Detected: readDetected(opts, deps, c),
	}
	result, serviceErrs, err := packing.Capture(c, target, deps.packer(p), in)
	if err != nil {
		return &failure{code: ExitError, err: fmt.Errorf("%w; nothing was written", err)}
	}
	if opts.dotfiles.source != "" && result.Identity.Dotfiles == "" {
		return dotfilesSourceFailure(result)
	}
	result = result.Omit(omittedFields(opts)...)
	if opts.includeLoose {
		result = result.WithUncheckedMise()
	}
	out, errOut := &lineWriter{w: stdout}, &lineWriter{w: stderr}
	// With nothing captured there is nothing to check: the plain-text
	// question is asked, as without a terminal.
	if useChecklist(opts.yes, opts.noTUI, toStdout, deps) && !result.Empty() {
		printPackContext(out, errOut, p, result, serviceErrs, services, opts.redact)
		return reviewAndWrite(path, packedMachine{catalog: c, target: target, result: result}, opts, deps, out, errOut)
	}
	// Without the checklist, the dotfiles repository detected is written
	// only with --dotfiles.
	var notWritten packing.Identity
	if !opts.dotfiles.set && result.Identity.Dotfiles != "" {
		notWritten.Dotfiles = result.Identity.Dotfiles
		result = result.Omit(packing.FieldDotfiles)
	}
	// And the unchecked entries (loose programs, asdf entries not in the
	// curated list), which the checklist offers unchecked, only with
	// --include-loose (WithUncheckedMise above).
	miseNotWritten := result.UncheckedMiseTools()
	result = result.WithoutMise(result.UncheckedMise()...)
	// And the work folders detected only with --folders.
	var foldersNotWritten []packing.Folder
	if !opts.folders {
		for _, f := range result.Folders {
			if f.Detected {
				foldersNotWritten = append(foldersNotWritten, f)
			}
		}
		result = result.WithoutFolders(detectedFolders(result)...)
	}
	data, err := encodePacked(c, target, result)
	if err != nil {
		return err
	}

	review := out
	if toStdout {
		review = errOut
	}
	printPackReview(review, errOut, p, result, serviceErrs, services, opts.redact,
		notWrittenValues{identity: notWritten, folders: foldersNotWritten, mise: miseNotWritten})
	if toStdout {
		if _, err := stdout.Write(data); err != nil {
			return fmt.Errorf("write output: %w", err)
		}
		return errors.Join(errOut.err)
	}
	return confirmAndWrite(path, data, result, opts, deps, out, errOut)
}

// dotfilesSourceFailure is the failure of a --dotfiles=SOURCE that pack
// does not write, with the reason from result.
func dotfilesSourceFailure(result packing.Result) error {
	reason := "it cannot be written"
	for _, l := range result.LeftOut {
		if l.Field == string(packing.FieldDotfiles) {
			reason = l.Reason
		}
	}
	return &failure{
		code: ExitError,
		err:  fmt.Errorf("--dotfiles: %s; nothing was written", termsafe.Escape(reason)),
		hint: "pass a path, an https:// URL or a git@ address, without credentials",
	}
}

// packReviewer asks a person on a terminal which of the captured tools
// pack writes and whether to write the file. The labels and questions it
// is given are already escaped for the terminal.
type packReviewer interface {
	// SelectTools shows options as a checklist titled title, all checked,
	// and returns the ids of the options left checked. It returns
	// errReviewCancelled when the person cancels.
	SelectTools(title string, options []toolOption) ([]string, error)
	// Confirm asks question, no by default. It returns errReviewCancelled
	// when the person cancels.
	Confirm(question string) (bool, error)
}

// toolOption is a row of the checklist: its id, its section, shown before
// the label when any row has one, the line shown, Off when it starts
// unchecked, and Note, shown under it while the cursor is on it.
type toolOption struct {
	ID      string
	Section string
	Label   string
	Off     bool
	Note    string
}

// errReviewCancelled is returned by a packReviewer when the person
// cancels the review: nothing is written, and pack and init still exit 0.
var errReviewCancelled = errors.New("review cancelled")

// useChecklist reports whether pack and init ask with the interactive
// checklist of deps.reviewer rather than with plain text: only on a
// terminal, and never with --yes, --stdout (or -f -) or --no-tui.
func useChecklist(yes, noTUI, toStdout bool, deps dependencies) bool {
	return deps.reviewer != nil && !yes && !toStdout && !noTUI
}

// packedMachine is what pack captured from a machine, with what it needs
// to encode it.
type packedMachine struct {
	catalog *catalog.Catalog
	target  catalog.Target
	result  packing.Result
}

// reviewAndWrite shows the tools and identity values of packed as a
// checklist and leaves out those unchecked, a tool as --exclude does,
// then asks whether to write path and writes it. Cancelling either question writes nothing and is no error.
// The signals of the write start only after the questions end, so they
// never compete with the terminal handling of the reviewer.
func reviewAndWrite(path string, packed packedMachine, opts packOptions, deps dependencies, out, errOut *lineWriter) error {
	shown := termsafe.String(path)
	// Never ask about a review that could not be shown.
	if err := errors.Join(out.err, errOut.err); err != nil {
		return err
	}
	result := packed.result
	tools, identity := checklistOptions(result.Tools), identityOptions(result.Identity, opts.dotfiles.set)
	identity = append(identity, envFolderOptions(result, opts.folders)...)
	identity = append(miseOptions(result), identity...)
	title := "Tools to write to %s"
	if len(identity) > 0 {
		title = "What to write to %s"
		for i := range tools {
			tools[i].Section = "tools"
		}
	}
	if options := slices.Concat(tools, identity); len(options) > 0 {
		kept, err := deps.reviewer.SelectTools(fmt.Sprintf(title, shown), options)
		if errors.Is(err, errReviewCancelled) {
			out.printf("\nCancelled. Nothing was written.\n")
			return out.err
		}
		if err != nil {
			return err
		}
		var unchecked []string
		for _, t := range result.Tools {
			if !slices.Contains(kept, t.ID) {
				unchecked = append(unchecked, t.ID)
			}
		}
		uncheckedIdentity := uncheckedFields(result.Identity, kept)
		uncheckedVars, uncheckedFolders := uncheckedEnvFolders(result, kept)
		uncheckedTools := uncheckedMise(result, kept)
		result = result.Without(unchecked).Omit(uncheckedIdentity...).
			WithoutEnvVars(uncheckedVars...).WithoutFolders(uncheckedFolders...).WithoutMise(uncheckedTools...)
		if result.Empty() {
			if len(identity) > 0 {
				out.printf("\nNothing selected; nothing was written.\n")
			} else {
				out.printf("\nNo tools selected; nothing was written.\n")
			}
			return out.err
		}
		printSelection(out, result, unchecked, uncheckedIdentity,
			append(misePaths(uncheckedTools), uncheckedPaths(uncheckedVars, uncheckedFolders)...))
	}
	data, err := encodePacked(packed.catalog, packed.target, result)
	if err != nil {
		return err
	}
	if err := out.err; err != nil {
		return err
	}
	ok, err := deps.reviewer.Confirm(fmt.Sprintf("Write %s?", shown))
	if err != nil && !errors.Is(err, errReviewCancelled) {
		return err
	}
	if !ok || err != nil {
		out.printf("Cancelled. Nothing was written.\n")
		return out.err
	}
	return writePacked(path, data, result, opts, deps, out, errOut)
}

// checklistOptions returns one option per tool, labelled with its id, the
// version written and the package it comes from, aligned, then why the
// major was not written and the other packages of the tool.
func checklistOptions(tools []packing.Tool) []toolOption {
	rows, idWidth, versionWidth := toolRows(tools, true)
	options := make([]toolOption, 0, len(rows))
	for _, r := range rows {
		label := fmt.Sprintf("%-*s  %-*s  (%s)%s", idWidth, r.id, versionWidth, r.version, r.from, r.notes)
		options = append(options, toolOption{ID: r.toolID, Label: label})
	}
	return options
}

// toolRow is a tool as the review shows it, every string escaped: names
// and versions come from the package manager.
type toolRow struct {
	// toolID is the id unescaped, to identify the tool.
	toolID string
	id     string
	// version is the version written, quoted when asked, with ", service"
	// when its service is captured.
	version string
	// from is the package and installed version the tool comes from.
	from string
	// notes is why the major was not written and the other packages of
	// the tool, each in parentheses after a space, or empty.
	notes string
}

// toolRows returns the rows of tools and the widths of their id and
// version columns, in characters.
func toolRows(tools []packing.Tool, quoteVersion bool) (rows []toolRow, idWidth, versionWidth int) {
	rows = make([]toolRow, 0, len(tools))
	for _, t := range tools {
		v := termsafe.Escape(t.Version)
		if quoteVersion {
			v = `"` + v + `"`
		}
		if t.Service {
			v += ", service"
		}
		from := termsafe.Escape(strings.TrimSpace(t.Package.Name + " " + t.Package.Version))
		if t.Package.Cask {
			from = "cask " + from
		}
		var notes string
		if t.VersionNote != "" {
			notes += " (" + termsafe.Escape(t.VersionNote) + ")"
		}
		if len(t.Others) > 0 {
			notes += " (also installed: " + termsafe.Escape(strings.Join(t.Others, ", ")) + ")"
		}
		r := toolRow{toolID: t.ID, id: termsafe.Escape(t.ID), version: v, from: from, notes: notes}
		idWidth = max(idWidth, utf8.RuneCountInString(r.id))
		versionWidth = max(versionWidth, utf8.RuneCountInString(r.version))
		rows = append(rows, r)
	}
	return rows, idWidth, versionWidth
}

// printSelection writes what the checklist left: the tools and identity
// values to write and those unchecked, which the checklist no longer
// shows once it ends.
func printSelection(out *lineWriter, r packing.Result, unchecked []string, uncheckedIdentity []packing.Field, uncheckedOthers []string) {
	if len(r.Tools) > 0 {
		printPackedTools(out, r.Tools)
	}
	printMise(out, r, nil)
	printIdentity(out, r.Identity, packing.Identity{}, "")
	printEnvAndFolders(out, r, nil, "")
	if len(unchecked) > 0 {
		out.printf("\nExcluded (unchecked): %s\n", termsafe.Escape(strings.Join(unchecked, ", ")))
	}
	if len(uncheckedIdentity) > 0 {
		fields := make([]string, len(uncheckedIdentity))
		for i, f := range uncheckedIdentity {
			fields[i] = string(f)
		}
		uncheckedOthers = append(fields, uncheckedOthers...)
	}
	if len(uncheckedOthers) > 0 {
		out.printf("\nLeft out (unchecked): %s\n", joinFields(uncheckedOthers))
	}
}

// confirmAndWrite asks whether to write data to path, unless opts.yes,
// and writes it.
func confirmAndWrite(path string, data []byte, result packing.Result, opts packOptions, deps dependencies, out, errOut *lineWriter) error {
	shown := termsafe.String(path)
	if !opts.yes && !deps.interactive() {
		return &failure{
			code: ExitError,
			err:  errors.New("cannot ask for confirmation: standard input is not a terminal; nothing was written"),
			hint: "pass --yes to write the file without asking, or --stdout to print it",
		}
	}
	// Never write a file whose review could not be shown.
	if err := errors.Join(out.err, errOut.err); err != nil {
		return err
	}
	if !opts.yes {
		ok, err := confirmLine(out, deps, fmt.Sprintf("Write %s?", shown))
		if err != nil {
			return err
		}
		if !ok {
			out.printf("Cancelled. Nothing was written.\n")
			return out.err
		}
	}
	return writePacked(path, data, result, opts, deps, out, errOut)
}

// writePacked writes data, the file of result, to path and says so.
func writePacked(path string, data []byte, result packing.Result, opts packOptions, deps dependencies, out, errOut *lineWriter) error {
	shown := termsafe.String(path)
	if err := writeManifestFile(path, data, opts.force, deps.signals); err != nil {
		return err
	}
	out.printf("\nWrote %s with %s. Review it before sharing; 'valise check -f %s' compares a machine with it.\n",
		shown, writtenSummary(result), shown)
	return errors.Join(errOut.err, out.err)
}

// checkExcludes rejects --exclude ids that are neither catalog tools nor
// mise tool names (manifest.CheckMiseTool), with the closest id as
// suggestion. A mise name that is not a catalog tool leaves out only the
// [mise] tool of that name.
func checkExcludes(c *catalog.Catalog, exclude []string) error {
	for _, id := range exclude {
		err := c.CheckRequest(id, catalog.Request{})
		if err == nil {
			continue
		}
		if _, isTool := c.Tool(id); !isTool && manifest.CheckMiseTool(id) == nil {
			continue
		}
		return &failure{
			code: ExitError,
			err:  fmt.Errorf("--exclude: %w", err),
			hint: "run 'valise search' to list the tool ids; a [mise] tool is left out by its mise registry short name",
		}
	}
	return nil
}

// encodePacked returns the valise.toml content of result, with its
// header, after checking it as check would on this machine: a file pack
// writes must load without errors.
func encodePacked(c *catalog.Catalog, target catalog.Target, result packing.Result) ([]byte, error) {
	data, err := tomlfile.Encode(result.Manifest(), result.Header)
	if err != nil {
		return nil, fmt.Errorf("internal error: %w; nothing was written", err)
	}
	checker := catalogcheck.Checker{Catalog: c, Target: &target}
	if _, diags := tomlfile.Decode("valise.toml", data, checker.Check); diags.HasErrors() {
		return nil, fmt.Errorf("internal error: the file pack generated is invalid (%s); nothing was written", diags[0])
	}
	return data, nil
}

// notWrittenValues are what pack found but does not write without the
// checklist: the dotfiles source without --dotfiles (identity), the work
// folders detected without --folders and the loose programs for [mise].
type notWrittenValues struct {
	identity packing.Identity
	folders  []packing.Folder
	mise     []packing.MiseTool
}

// printPackReview writes what pack captured to review, and the warnings
// about services to errOut. Every string is escaped: names and versions
// come from the package manager.
func printPackReview(review, errOut *lineWriter, p platform.Platform, r packing.Result, serviceErrs map[string]error,
	services, redact bool, notWritten notWrittenValues,
) {
	printPackSummary(review, errOut, p, r, serviceErrs, services, true, notWritten.mise)
	printMise(review, r, notWritten.mise)
	printIdentity(review, r.Identity, notWritten.identity, "not written; pass --dotfiles to write it")
	printEnvAndFolders(review, r, notWritten.folders, "unchecked; pass --folders to write it")
	printIdentityNotes(review, r, redact)
}

// printPackContext is printPackReview without the list of tools, which
// the checklist shows: the machine, the tools left out, the packages not
// captured and the notes and warnings stay visible above it.
func printPackContext(review, errOut *lineWriter, p platform.Platform, r packing.Result, serviceErrs map[string]error, services, redact bool) {
	printPackSummary(review, errOut, p, r, serviceErrs, services, false, nil)
	printIdentityNotes(review, r, redact)
}

// printPackSummary writes what pack captured, with the list of tools when
// listTools is true. miseNotWritten are the [mise] tools detected but not
// written without the checklist, counted with those of r.
func printPackSummary(review, errOut *lineWriter, p platform.Platform, r packing.Result, serviceErrs map[string]error,
	services, listTools bool, miseNotWritten []packing.MiseTool,
) {
	review.printf("Pack for %s\n", termsafe.Escape(machineSummary(p)))
	switch {
	case len(r.Tools) == 0:
		review.printf("\nNo tools captured: no package installed explicitly is in the catalog.\n")
	case listTools:
		printPackedTools(review, r.Tools)
	}
	if len(r.Excluded) > 0 {
		review.printf("\nExcluded (--exclude): %s\n", termsafe.Escape(strings.Join(r.Excluded, ", ")))
	}
	var unwritable []packing.Uncaptured
	for _, u := range r.Uncaptured {
		if u.ToolID != "" {
			unwritable = append(unwritable, u)
		}
	}
	if len(unwritable) > 0 {
		review.printf("\nNot captured, no version installs them again on this machine:\n")
		for _, u := range unwritable {
			review.printf("  %s (%s): %s\n", termsafe.Escape(u.Package.Name), termsafe.Escape(u.ToolID), termsafe.Escape(u.Reason))
		}
	}
	if notInCatalog := r.NotInCatalog(); len(notInCatalog) > 0 {
		review.printf("\nNot captured, not in the catalog (%s installed explicitly):\n", plural(len(notInCatalog), "package"))
		chosen, base := packing.SplitBase(notInCatalog)
		printNameList(review, chosen)
		if len(base) > 0 {
			noun := "base system packages and libraries"
			if len(base) == 1 {
				noun = "base system package or library"
			}
			review.printf("  %d %s not listed\n", len(base), noun)
		}
	}
	printDetectedSummary(review, slices.Concat(r.Mise, miseNotWritten))
	printMiseUncaptured(review, r)
	printDetectedUncaptured(review, r)
	if !services {
		review.printf("\nsystemd is not running, so no service is captured.\n")
	}
	for _, t := range r.Tools {
		if err, ok := serviceErrs[t.ID]; ok {
			errOut.printf("warning: %s: could not read the state of %s, so its service is not captured: %s\n",
				termsafe.Escape(catalogcheck.ServicePath(t.ID)), termsafe.Escape(t.ServiceName), termsafe.Escape(err.Error()))
		}
	}
}

// printPackedTools writes one line per tool: its id, the version written
// and the package it comes from, aligned, with why the major was not
// written for a tool with majors and the other packages of the tool.
func printPackedTools(review *lineWriter, tools []packing.Tool) {
	rows, idWidth, versionWidth := toolRows(tools, false)
	review.printf("\nTools (from the packages installed explicitly):\n")
	for _, r := range rows {
		review.printf("  %-*s  %-*s  from %s%s\n", idWidth, r.id, versionWidth, r.version, r.from, r.notes)
	}
}

// printNameList writes the names of pkgs, comma-separated and wrapped,
// at most maxNotCaptured of them, then how many more there are.
func printNameList(review *lineWriter, pkgs []packing.Package) {
	const width = 76
	line := " "
	for i, p := range pkgs {
		if i == maxNotCaptured {
			break
		}
		name := termsafe.Escape(p.Name)
		if i < len(pkgs)-1 {
			name += ","
		}
		if utf8.RuneCountInString(line)+1+utf8.RuneCountInString(name) > width && line != " " {
			review.printf("%s\n", line)
			line = " "
		}
		line += " " + name
	}
	if line != " " {
		review.printf("%s\n", strings.TrimSuffix(line, ","))
	}
	if more := len(pkgs) - maxNotCaptured; more > 0 {
		review.printf("  ... and %d more\n", more)
	}
}

// confirmLine asks question on out and reads the answer from the stdin of
// deps. Only "y" or "yes", in any case, is a yes; anything else, end of
// input included, is a no.
func confirmLine(out *lineWriter, deps dependencies, question string) (bool, error) {
	out.printf("\n%s [y/N] ", question)
	if out.err != nil {
		return false, out.err
	}
	// Only what is typed after the question answers it.
	deps.flushInput()
	line, complete, err := readLine(deps.stdin)
	if err != nil {
		return false, fmt.Errorf("read the answer: %w", err)
	}
	if !complete {
		// End of input: end the prompt line.
		out.printf("\n")
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true, nil
	}
	return false, nil
}

// checkDestination reports why pack or init cannot write path: it is a symbolic
// link, which is never followed; it is not a regular file; or it exists
// and force is false.
func checkDestination(path string, force bool) error {
	shown := termsafe.String(path)
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return &failure{code: ExitError, err: fmt.Errorf("cannot write %s: %w", shown, err)}
	case info.Mode()&fs.ModeSymlink != 0:
		return &failure{code: ExitError, err: fmt.Errorf("%s is a symbolic link; valise never writes through one", shown),
			hint: "remove the link or pass another path with -f"}
	case !info.Mode().IsRegular():
		return &failure{code: ExitError, err: fmt.Errorf("%s exists and is not a regular file", shown)}
	case !force:
		return &failure{code: ExitError, err: fmt.Errorf("%s already exists; nothing was written", shown),
			hint: "pass --force to replace it, or another path with -f"}
	}
	return nil
}

// writeManifestFile writes data to path atomically: to a temporary file
// in the same directory, with mode manifestMode, flushed to disk, then put
// in place by publishFile. While it runs, SIGINT and SIGTERM are delivered
// to the channel of signals instead of ending the process, so that the
// temporary file is always removed: a signal received before the file is
// in place stops the command with nothing written, one received after it says
// the file was written. nil signals delivers none.
func writeManifestFile(path string, data []byte, force bool, signals func() (<-chan os.Signal, func())) (err error) {
	var caught <-chan os.Signal
	if signals != nil {
		ch, stop := signals()
		defer stop()
		caught = ch
	}
	shown := termsafe.String(path)
	tmp, err := os.CreateTemp(filepath.Dir(path), ".valise-new-*.toml")
	if err != nil {
		return &failure{code: ExitError, err: fmt.Errorf("cannot write %s: %w", shown, err)}
	}
	tmpName := tmp.Name()
	defer func() {
		if err != nil {
			// Best effort: the temporary file is left behind only if it
			// cannot be removed either; err already says what failed. After
			// a successful link it is already gone.
			_ = os.Remove(tmpName)
		}
	}()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(manifestMode)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return &failure{code: ExitError, err: fmt.Errorf("cannot write %s: %w", shown, err)}
	}
	if sig := received(caught); sig != nil {
		return signalFailure(sig, "nothing was written")
	}
	if err = publishFile(tmpName, path, force, os.Link); err != nil {
		return err
	}
	if sig := received(caught); sig != nil {
		return signalFailure(sig, shown+" was written")
	}
	return nil
}

// publishFile puts the complete temporary file tmp in place at path.
//
// Without force it never replaces a file: link (os.Link) gives tmp the
// name path, which fails atomically when path exists, even as a symbolic
// link, which it does not follow; tmp is then removed. On file systems
// without hard links (link fails with EPERM, ENOTSUP or EXDEV, as on some
// FUSE, network or FAT file systems) it falls back to checking path again
// and renaming tmp over it, which leaves a short window in which a file
// created at path would be replaced.
//
// With force it checks that path is not a symbolic link or anything but
// a regular file, then renames tmp over it. Rename replaces a symbolic
// link created in between; it never writes through it.
func publishFile(tmp, path string, force bool, link func(oldname, newname string) error) error {
	shown := termsafe.String(path)
	if !force {
		err := link(tmp, path)
		switch {
		case err == nil:
			if err := os.Remove(tmp); err != nil {
				return &failure{code: ExitError,
					err: fmt.Errorf("%s was written, but the temporary file %s could not be removed: %w", shown, termsafe.String(tmp), err)}
			}
			return nil
		case errors.Is(err, fs.ErrExist):
			return &failure{code: ExitError, err: fmt.Errorf("%s already exists; nothing was written", shown),
				hint: "pass --force to replace it, or another path with -f"}
		case !linkUnsupported(err):
			return &failure{code: ExitError, err: fmt.Errorf("cannot write %s: %w", shown, err)}
		}
	}
	if err := checkDestination(path, force); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return &failure{code: ExitError, err: fmt.Errorf("cannot write %s: %w", shown, err)}
	}
	return nil
}

// linkUnsupported reports whether err is a hard link refused because the
// file system does not support them.
func linkUnsupported(err error) bool {
	return errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.ENOTSUP) ||
		errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.EXDEV)
}

// received returns the signal waiting on ch, or nil when there is none or
// ch is nil.
func received(ch <-chan os.Signal) os.Signal {
	select {
	case sig := <-ch:
		return sig
	default:
		return nil
	}
}

// signalFailure is the failure of a command stopped by sig: exit code
// ExitTerminated for SIGTERM, ExitInterrupted otherwise, and what was
// done.
func signalFailure(sig os.Signal, what string) error {
	code, name := ExitInterrupted, "SIGINT"
	switch sig {
	case syscall.SIGTERM:
		code, name = ExitTerminated, "SIGTERM"
	case syscall.SIGQUIT:
		code, name = ExitQuit, "SIGQUIT"
	case syscall.SIGHUP:
		code, name = ExitHangup, "SIGHUP"
	}
	return &failure{code: code, err: fmt.Errorf("interrupted by %s; %s", name, what)}
}
