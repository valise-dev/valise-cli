package plan

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/misecfg"
	"github.com/valise-dev/valise-cli/internal/platform"
	"github.com/valise-dev/valise-cli/internal/userconf"
)

// miseTool is the id of the [tools] entry that installs mise, and the name
// of its program.
const miseTool = "mise"

// miseHint is the fix for a [mise] section without mise.
const miseHint = `add mise = "latest" to [tools], or install mise first`

// miseSourcesHint says which mise unpack runs, for a [mise] section
// without one.
const miseSourcesHint = "valise only runs a mise installed there or by [tools], never one found in PATH"

// miseToolsHint is the fix for a mise found only outside the directories
// valise runs it from.
const miseToolsHint = `add mise = "latest" to [tools]`

// coprHint says how to install mise on Fedora, where valise cannot: mise is
// only in the COPR repository jdxcode/mise, and valise adds no dnf
// repositories.
const coprHint = "dnf cannot install mise from the Fedora repositories; it is in the COPR repository jdxcode/mise: " +
	"run 'sudo dnf copr enable jdxcode/mise && sudo dnf install mise' yourself, then remove mise from [tools]"

// MiseFinder finds the mise program that unpack runs: on Linux only in the
// system directories (platform.LookRootProgram rules), never in PATH; with
// Homebrew the one next to brew.
type MiseFinder interface {
	// FindMise returns the absolute path of the mise program. A mise that
	// is not installed is an error wrapping fs.ErrNotExist.
	FindMise() (string, error)
	// MiseInstallPath returns where the package of [tools] installs mise,
	// such as /usr/bin/mise; empty when it cannot be known.
	MiseInstallPath() string
	// MiseInPath returns the mise found in PATH, empty when there is none.
	// unpack never runs it: it only explains why mise is not found.
	MiseInPath() string
}

// Mise is the plan of [mise]: the tools that unpack installs as the user
// with mise use --global, after the packages and the configuration of the
// account.
type Mise struct {
	// Path is the mise program: the one found, or for AfterInstall the one
	// the package is expected to install, which unpack looks for again
	// after the packages.
	Path string
	// AfterInstall is true when mise is not installed yet and [tools]
	// installs it.
	AfterInstall bool
	// Tools are the tools to install, sorted by name.
	Tools []manifest.MiseTool
	// Installed are the tools not in Tools because mise has them already,
	// sorted by name; see Plan.WithoutPresent.
	Installed []InstalledMiseTool
	// Skipped are the entries with an explicit backend, not installed.
	Skipped []string
	// Command is mise use --global with the tools, run as the user; the
	// zero value without tools.
	Command Command
	// ConfigFile is the global mise configuration file that mise use
	// --global writes, as mise finds it without MISE_ variables (unpack
	// runs it without them); empty when it cannot be known.
	ConfigFile string
	// ConfigShown is ConfigFile for display, with ~ for the home
	// directory.
	ConfigShown string
	// Dir is the directory mise runs in: the home directory, so that mise
	// reads no project configuration (mise.toml, .tool-versions) of the
	// directory valise runs in or of the ones above it.
	Dir string
	// declared are the tools of [mise]: Tools and Installed.
	declared []manifest.MiseTool
}

// HasChanges reports whether m installs tools with mise.
func (m *Mise) HasChanges() bool {
	return m != nil && len(m.Tools) > 0
}

// Activates reports whether the valise block of the rc file activates
// mise: when [mise] declares tools, even if every one is installed already.
func (m *Mise) Activates() bool {
	return m != nil && len(m.Tools)+len(m.Installed) > 0
}

// MiseCommand returns mise use --global with the tools, run as the user by
// the mise program at misePath. Tool names and versions are validated by
// the manifest: they never start with "-".
func MiseCommand(misePath string, tools []manifest.MiseTool) Command {
	argv := []string{misePath, "use", "--global"}
	for _, t := range tools {
		argv = append(argv, t.Spec())
	}
	return Command{Argv: argv}
}

// planMise returns the plan of [mise] (nil without the section) and its
// problems: an error when mise is neither installed nor installed by the
// packages of pl, with how to install it (on Fedora from COPR). Every tool
// is in Tools: configureFiles leaves out the ones installed already.
func planMise(m *manifest.Manifest, pl Plan, ctx userconf.Context, finder MiseFinder) (*Mise, manifest.Issues) {
	if m.Mise == nil {
		return nil, nil
	}
	entries := m.Mise.Entries()
	mi := &Mise{Tools: entries, declared: entries, Skipped: m.Mise.Skipped()}
	if len(mi.Tools) == 0 {
		return mi, nil
	}
	fail := func(msg string) (*Mise, manifest.Issues) {
		return nil, manifest.Issues{{Severity: manifest.Error, Path: miseTool, Message: msg}}
	}
	if finder == nil {
		return fail("cannot look for mise")
	}
	if !path.IsAbs(ctx.Home) {
		return fail("cannot tell the home directory, where mise runs: HOME is not an absolute path")
	}
	installed, packaged := pl.installedTool(miseTool)
	found, err := finder.FindMise()
	switch {
	case err == nil:
		mi.Path = found
	case !errors.Is(err, fs.ErrNotExist):
		return fail(fmt.Sprintf("mise cannot be used: %s", err))
	case installsTool(pl.Packages, miseTool):
		mi.Path, mi.AfterInstall = finder.MiseInstallPath(), true
		if mi.Path == "" {
			return fail("mise is not installed, and valise cannot tell where brew installs it: the path of brew is not known; " +
				"install mise yourself first")
		}
	case pl.Target.Manager == platform.ManagerDNF:
		return fail("mise is not installed; " + coprHint)
	case packaged:
		return fail(fmt.Sprintf("the package %s of [tools] is installed (%s), but mise is not where valise runs it from (%s); "+
			"install the package again yourself", installed.Name, installed.Version, err))
	case slices.Contains(pl.Skipped, miseTool):
		return fail("mise is not installed, and [tools] leaves it out on this system; " + miseHint)
	case inTools(m, miseTool):
		return fail("mise is not installed, and [tools] cannot install it here (see tools.mise)")
	default:
		return fail(notInstalledMessage(err, finder.MiseInPath(), ctx.Home))
	}
	mi.Command = MiseCommand(mi.Path, mi.Tools)
	mi.ConfigFile = misecfg.GlobalConfigPath(withoutMiseVars(ctx), ctx.Home)
	mi.ConfigShown = userconf.ShownPath(mi.ConfigFile, ctx.Home)
	mi.Dir = ctx.Home
	return mi, nil
}

// notInstalledMessage explains that mise is not where valise runs it from
// (err says where it looked), naming the mise found in PATH, if any, which
// valise does not run.
func notInstalledMessage(err error, inPath, home string) string {
	if inPath == "" {
		return fmt.Sprintf("mise is not installed (%s); %s: %s", err, miseSourcesHint, miseHint)
	}
	return fmt.Sprintf("mise is at %s, but not where valise runs it from (%s); %s: %s",
		userconf.ShownPath(inPath, home), err, miseSourcesHint, miseToolsHint)
}

// inTools reports whether the [tools] of m has the tool id.
func inTools(m *manifest.Manifest, id string) bool {
	_, ok := m.Tools[id]
	return ok
}

// withoutMiseVars returns the environment mise use runs with, as far as
// GlobalConfigPath reads it: no MISE_ variable (unpack drops them), and
// XDG_CONFIG_HOME as ctx has it.
func withoutMiseVars(ctx userconf.Context) func(string) string {
	return func(name string) string {
		if name == misecfg.EnvXDGConfigHome {
			return ctx.Rc.XDGConfigHome
		}
		return ""
	}
}
