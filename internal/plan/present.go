package plan

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/valise-dev/valise-cli/internal/debversion"
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// Present is what the plan asks for that this machine has already.
// machinecheck.FindPresent fills it with the criterion of valise check; the
// zero value means nothing is known to be there, so the plan keeps
// everything.
type Present struct {
	// Tools holds, by tool id, the installed version of each tool whose
	// package is installed as [tools] asks.
	Tools map[string]string
	// Dependencies holds, by tool id, each tool whose package is installed
	// as [tools] asks, but only as a dependency of another one: they are
	// not in Tools, and stay in the plan.
	Dependencies map[string]InstalledDependency
	// Services holds the names of the services enabled and running.
	Services map[string]bool
	// Mise holds, by name, the installed version of each [mise] tool that
	// is installed and in the global mise configuration as [mise] asks.
	Mise map[string]string
}

// InstalledDependency is a package installed only as a dependency.
type InstalledDependency struct {
	// Version is the installed version, as the package manager prints it.
	Version string
	// Requested is the version prefix [tools] asks for, such as "22" or
	// "16.4", which Version has (VersionMatches); empty when any version
	// will do.
	Requested string
}

// InstalledTool is a tool of [tools] left out of the plan because its
// package is installed already.
type InstalledTool struct {
	ToolID string
	// Name is the package, as in Package.
	Name string
	// Cask is true when Name is a brew cask.
	Cask bool
	// Version is the installed version, as the package manager prints it.
	Version string
}

// WithoutPresent returns p without what the machine has already, which it
// lists in Installed and Running:
//
//   - the packages of the tools in have.Tools. The repositories only they
//     need go too, and apt-get update when no repository is left; a
//     repository another tool needs stays, for that tool alone. The
//     packages of p.Locales are not tools, and stay. The ones of
//     have.Dependencies stay too, marked with Package.Dependency, but need
//     no repository: they are installed, and no repository is added only
//     to mark them as chosen. With apt, the version asked for is pinned
//     (Package.MinorPrefix), a major too, so that marking them never
//     installs another one;
//   - the services in have.Services, unless the package of their tool is
//     not installed yet;
//   - the [mise] tools in have.Mise, which Configure leaves out later and
//     lists in Mise.Installed.
//
// Call it on the plan Build returns, before Verify: a package installed
// already may not be offered any more, which is not a problem then. Without
// Verify, call LeaveUnchecked on the result.
func (p Plan) WithoutPresent(have Present) Plan {
	out := p
	out.miseInstalled = have.Mise
	out.Packages, out.Services = nil, nil
	// installed are the tools whose package is there, in the plan or not.
	installed := map[string]bool{}
	installing := map[Query]bool{}
	packageOf := map[string]Query{}
	for _, pkg := range p.Packages {
		packageOf[pkg.ToolID] = pkg.query()
		if version, ok := have.Tools[pkg.ToolID]; ok {
			installed[pkg.ToolID] = true
			out.Installed = append(out.Installed, pkg.installedTool(version))
			continue
		}
		if dep, ok := have.Dependencies[pkg.ToolID]; ok {
			installed[pkg.ToolID] = true
			pkg.Dependency, pkg.Installed, pkg.Requested = true, dep.Version, dep.Requested
			if p.Target.Manager == platform.ManagerAPT {
				pkg.MinorPrefix = dep.Requested
			}
		} else {
			installing[pkg.query()] = true
		}
		out.Packages = append(out.Packages, pkg)
	}
	for _, s := range p.Services {
		// By package, not by tool: another tool may install the same one.
		if have.Services[s.Name] && !installing[packageOf[s.ToolID]] {
			out.Running = append(out.Running, s)
		} else {
			out.Services = append(out.Services, s)
		}
	}
	out.Repos = withoutTools(p.Repos, installed)
	if len(out.Repos) == 0 {
		out.Update = nil
	}
	out.Install = out.installCommands(out.Packages)
	return out
}

// installedTool is p left out of the plan, installed in version.
func (p Package) installedTool(version string) InstalledTool {
	return InstalledTool{ToolID: p.ToolID, Name: p.Name, Cask: p.Cask, Version: version}
}

// leaveInstalled returns p with packages, which Verify took out of
// p.Packages, in Installed too. It does not modify p.
func (p Plan) leaveInstalled(packages []Package) Plan {
	if len(packages) == 0 {
		return p
	}
	p.Installed = slices.Clone(p.Installed)
	for _, pkg := range packages {
		p.Installed = append(p.Installed, pkg.installedTool(pkg.Installed))
	}
	slices.SortStableFunc(p.Installed, func(a, b InstalledTool) int { return cmp.Compare(a.ToolID, b.ToolID) })
	return p
}

// markCommands are the commands, without the package, that mark an
// installed package as chosen by the user, for the package managers whose
// install command does it too. brew tab also marks a formula brew no longer
// has (checked with Homebrew 4.6.20).
var markCommands = map[platform.ManagerName]Command{
	platform.ManagerAPT:  {Sudo: true, Argv: []string{"apt-mark", "manual"}},
	platform.ManagerBrew: {Argv: []string{"brew", "tab", "--installed-on-request"}},
}

// notMarked is the warning about p, installed as a dependency, that
// problem keeps unpack from installing again to mark it as chosen.
func (p Package) notMarked(manager platform.ManagerName, problem manifest.Issue) manifest.Issue {
	problem.Severity = manifest.Warning
	problem.Message += fmt.Sprintf("; it is installed already (%s), as a dependency of another package: unpack leaves it as it is "+
		"and does not mark it as chosen by you", p.Installed)
	if mark, ok := markCommands[manager]; ok {
		mark.Argv = append(slices.Clone(mark.Argv), p.Name)
		problem.Message += fmt.Sprintf("; to mark it, run '%s'", mark)
	}
	return problem
}

// markProblem is why the Dependency p, which check found available, must
// not be installed again to mark it as chosen; nil when it can be:
//
//   - the version offered is not the one asked for (Requested), by the
//     comparison of valise check: installing it would take the package out
//     of what the file asks for;
//   - the version pinned (MinorPrefix) is older than the installed one:
//     apt-get install -y refuses to downgrade.
func (p Package) markProblem(manager platform.ManagerName, check Check) *manifest.Issue {
	switch {
	case p.Requested == "":
		return nil
	case check.Status != Verified:
		return p.uncheckedProblem(manager)
	case !VersionMatches(check.Version, p.Requested):
		return p.versionProblem(fmt.Sprintf("no %s version of %s is available; %s offers %s",
			p.Requested, p.Name, manager, cmp.Or(check.Version, "one it does not name")))
	case p.MinorPrefix != "" && olderVersion(check.Version, p.Installed):
		return p.versionProblem(fmt.Sprintf("the newest %s version of %s available is %s, older than the installed one",
			p.MinorPrefix, p.Name, check.Version))
	}
	return nil
}

// uncheckedProblem is the problem of the Dependency p, asked with a
// version, when the version offered is not known.
func (p Package) uncheckedProblem(manager platform.ManagerName) *manifest.Issue {
	return p.versionProblem(fmt.Sprintf("it was not checked that %s offers a %s version of %s", manager, p.Requested, p.Name))
}

// LeaveUnchecked returns p, whose packages are not checked with the package
// manager, without the dependencies asked with a version
// (Package.Requested), and a warning for each: installing one again only to
// mark it as chosen could install any version. They are moved to
// Plan.Installed, as Verify does, which calls it when its query fails.
func LeaveUnchecked(p Plan) (Plan, manifest.Issues) {
	var issues manifest.Issues
	var packages, left []Package
	for _, pkg := range p.Packages {
		if pkg.Requested == "" {
			packages = append(packages, pkg)
			continue
		}
		issues = append(issues, pkg.notMarked(p.Target.Manager, *pkg.uncheckedProblem(p.Target.Manager)))
		left = append(left, pkg)
	}
	if len(left) == 0 {
		return p, nil
	}
	out := p.leaveInstalled(left)
	out.Packages = packages
	out.Install = out.installCommands(out.Packages)
	return out, issues
}

// UpgradesTo returns the version that installing the Dependency p again
// would upgrade it to; empty when Verify did not find one, or found the
// installed version or an older one, which apt and brew do not install.
func (p Package) UpgradesTo() string {
	offered := p.Check.Version
	if p.Check.Status != Verified || offered == p.Installed || olderVersion(offered, p.Installed) {
		return ""
	}
	return offered
}

// olderVersion reports whether the version a is older than b, in the order
// of dpkg. The revision of brew counts as the one of Debian: brew does not
// print it for the version it offers, so "16.4" is older than "16.4_1". It
// is false when they cannot be compared.
func olderVersion(a, b string) bool {
	parse := func(s string) (debversion.Version, error) {
		return debversion.Parse(brewRevision.ReplaceAllString(s, "-$1"))
	}
	va, errA := parse(a)
	vb, errB := parse(b)
	return errA == nil && errB == nil && va.Compare(vb) < 0
}

// installedTool returns the tool id among the ones left out of p because
// their package is installed already.
func (p Plan) installedTool(id string) (InstalledTool, bool) {
	for _, t := range p.Installed {
		if t.ToolID == id {
			return t, true
		}
	}
	return InstalledTool{}, false
}

// InstalledMiseTool is a tool of [mise] left out of the plan because mise
// has it already.
type InstalledMiseTool struct {
	manifest.MiseTool
	// Installed is the installed version that satisfies Version.
	Installed string
}

// withoutInstalled returns m with the tools of installed moved from Tools
// to Installed, and Command without them. Applied again, with another
// installed, it starts from every tool. It does not modify m.
func (m *Mise) withoutInstalled(installed map[string]string) *Mise {
	if m == nil {
		return nil
	}
	out := *m
	out.Tools, out.Installed, out.Command = nil, nil, Command{}
	for _, t := range m.declared {
		if version, ok := installed[t.Name]; ok {
			out.Installed = append(out.Installed, InstalledMiseTool{MiseTool: t, Installed: version})
		} else {
			out.Tools = append(out.Tools, t)
		}
	}
	if len(out.Tools) > 0 {
		out.Command = MiseCommand(out.Path, out.Tools)
	}
	return &out
}
