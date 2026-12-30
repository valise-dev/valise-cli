package plan

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/valise-dev/valise-cli/internal/debversion"
	"github.com/valise-dev/valise-cli/internal/evr"
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// Querier asks the package manager which versions of packages it offers.
// It is the only way the plan learns about the machine's package sources;
// the implementation runs apt-cache, dnf, pacman or brew.
type Querier interface {
	// Available returns the versions offered for each of queries the
	// package manager knows; a package it does not know is absent from
	// the map. The error is for a query that could not be made or whose
	// answer could not be understood, never for an unknown package.
	Available(queries []Query) (map[Query][]Available, error)
}

// IndexChecker is implemented by a Querier whose package manager reads
// package lists downloaded beforehand, which may be missing: apt has none
// on a fresh Debian or Ubuntu image, or after they were removed to make an
// image smaller, until apt-get update downloads them.
type IndexChecker interface {
	// IndexEmpty reports whether the package lists are known to be
	// missing, so that the package manager offers no package at all. It
	// is false when that cannot be told.
	IndexEmpty() bool
}

// emptyAPTListsHint is the error Verify adds when apt does not offer a
// package and its package lists are empty, and the end of the warning
// about the package of a locale (AddLocales) then. plan only reads them,
// and never updates them.
const emptyAPTListsHint = "the apt package lists are empty; run 'sudo apt-get update' first"

// Query names one package to look up.
type Query struct {
	// Name is the apt, dnf or pacman package, or the brew formula or cask.
	Name string
	// Cask is true when Name is a brew cask.
	Cask bool
}

// Available is one version the package manager offers.
type Available struct {
	// Version is the version, such as "1:2.47.3-0+deb13u1" with apt or
	// "1:22.23.1-4.fc45" with dnf.
	Version string
	// Source is the URI of the apt repository that offers Version, such
	// as "https://deb.debian.org/debian", or the repository id of dnf
	// ("updates") or pacman ("extra"); empty with brew. With dnf and
	// pacman the first version offered is the one installed.
	Source string
	// Suite is the apt suite (or codename) that offers Version, such as
	// "trixie" or "trixie-backports"; empty with brew.
	Suite string
	// Blocked says why the package manager must not be asked to install
	// this package, such as pacman.conf ignoring it (IgnorePkg); empty
	// when nothing blocks it. pacman -S --noconfirm would install an
	// ignored package anyway, overriding the user's configuration.
	Blocked string
}

// CheckStatus is the result of checking a package.
type CheckStatus int

// Results of checking a package. A package that is not available is not
// a status: Verify reports it as an error and leaves it out of the plan.
const (
	// NotChecked means Verify did not check the package: it was not run,
	// or the package manager could not be queried.
	NotChecked CheckStatus = iota
	// Verified means the package manager offers the package, and
	// Check.Version is the version that would be installed.
	Verified
	// AfterRepo means the package comes from a third-party repository not
	// configured on this machine yet, so it can only be checked, and a
	// minor version chosen, after unpack adds the repository.
	AfterRepo
)

// Check is what Verify found about a package.
type Check struct {
	Status CheckStatus
	// Version is the version that would be installed when Status is
	// Verified: the newest one offered, or the newest one matching
	// Package.MinorPrefix, from backports only when no other suite offers
	// one. It may be empty with brew, for a formula without a stable
	// version.
	Version string
}

// minorChoices bounds how many versions an error about a missing minor
// version lists.
const minorChoices = 10

// Verify checks the packages of p against the versions the package manager
// offers, through q, and returns the plan with a Check on each package and
// the problems found (catalog spec §5):
//
//   - errors: a package the package manager does not offer, or no version
//     matching a minor prefix such as "16.4". Such a package is left out of
//     the plan, with its service, like the tools Build cannot plan;
//   - a warning when q fails: the packages are returned unchecked, and the
//     problem does not make the plan unusable, except with dnf and pacman
//     for each package asked with a version (Package.VersionPrefix), and
//     with pacman for every package, which are errors (uncheckedPackages);
//   - with pacman, an error for a package pacman.conf ignores
//     (Available.Blocked);
//   - with apt, one more error when a package is not offered and q is an
//     IndexChecker that finds the package lists empty: they must be
//     downloaded with apt-get update first.
//
// None of these problems is an error for a package installed already as a
// dependency (Package.Dependency): it only could not be marked as chosen.
// It is moved to Plan.Installed, with a warning that says how to mark it;
// its service stays as it was. So is one asked with a version
// (Package.Requested) unless the version offered satisfies it as in valise
// check (VersionMatches) and, when it is pinned, is not older than the
// installed one, which apt-get would refuse. When q fails, none of those is
// installed again (LeaveUnchecked).
//
// With apt, a package that needs a third-party repository is checked only
// when the repository is already configured: when one of the versions
// offered comes from one of its URIs. Otherwise its status is AfterRepo,
// without a problem. The version of a minor prefix that Verify chooses is
// pinned in the install command (package=version). Like apt by default,
// a version from a backports suite is chosen only when no other suite
// offers the package, or a version matching its minor prefix.
//
// With dnf and pacman, which install the version their repositories
// offer, a package asked with a version (Package.VersionPrefix) is an
// error when that version does not start with it; nothing is pinned.
func Verify(p Plan, q Querier) (Plan, manifest.Issues) {
	if len(p.Packages) == 0 {
		p.Checked = true
		return p, nil
	}
	queries := make([]Query, 0, len(p.Packages))
	for _, pkg := range p.Packages {
		queries = append(queries, pkg.query())
	}
	slices.SortFunc(queries, compareQueries)
	queries = slices.Compact(queries)
	offered, err := q.Available(queries)
	if err != nil {
		issues := manifest.Issues{{Severity: manifest.Warning, Path: "tools",
			Message: fmt.Sprintf("could not check packages with %s: %v", QueryTool(p.Target.Manager), err)}}
		p, left := LeaveUnchecked(p)
		return p, slices.Concat(issues, left, uncheckedPackages(p))
	}

	repoURIs := repoURIsByTool(p.Repos)
	var issues manifest.Issues
	dropped := map[string]bool{}
	notOffered := false
	emptyLists := p.Target.Manager == platform.ManagerAPT && indexEmpty(q)
	packages := make([]Package, 0, len(p.Packages))
	var leftInstalled []Package
	for _, pkg := range p.Packages {
		uris, needsRepo := repoURIs[pkg.ToolID]
		pkgOffered := offered[pkg.query()]
		check, problem := checkPackage(p.Target.Manager, pkg, pkgOffered, uris, needsRepo)
		if pkg.Dependency {
			if problem == nil {
				problem = pkg.markProblem(p.Target.Manager, check)
			}
			if problem != nil {
				if emptyLists && len(pkgOffered) == 0 {
					problem.Message = fmt.Sprintf("cannot look up package %s: the apt package lists are empty", pkg.Name)
				}
				issues = append(issues, pkg.notMarked(p.Target.Manager, *problem))
				leftInstalled = append(leftInstalled, pkg)
				continue
			}
		}
		if problem != nil {
			issues = append(issues, *problem)
			dropped[pkg.ToolID] = true
			notOffered = notOffered || len(pkgOffered) == 0
			continue
		}
		pkg.Check = check
		packages = append(packages, pkg)
	}
	if notOffered && emptyLists {
		issues = append(issues, manifest.Issue{Severity: manifest.Error, Path: "tools", Message: emptyAPTListsHint})
	}

	out := p.leaveInstalled(leftInstalled)
	out.Packages = packages
	out.Checked = true
	if len(dropped) > 0 {
		out.Repos = withoutTools(p.Repos, dropped)
		out.Services = slices.DeleteFunc(slices.Clone(p.Services), func(s Service) bool { return dropped[s.ToolID] })
		if len(out.Repos) == 0 {
			out.Update = nil
		}
	}
	out.Install = out.installCommands(out.Packages)
	return out, issues
}

// indexEmpty reports whether q knows that the package lists it reads are
// missing.
func indexEmpty(q Querier) bool {
	c, ok := q.(IndexChecker)
	return ok && c.IndexEmpty()
}

// uncheckedPackages returns the errors of the packages of p that must not
// be installed unchecked, when Verify could not query the package manager:
//
//   - on dnf and pacman, a package asked with a version (VersionPrefix):
//     these managers install whatever version their repositories offer;
//   - on pacman, any other package too: only the query tells whether
//     pacman.conf ignores it (Available.Blocked), and pacman -S
//     --noconfirm would install it anyway.
//
// With apt and brew nothing is returned: the warning about the failed query
// is enough, and unpack installs the version the package manager chooses.
// Only the package name (postgresql-16, node@22) then limits it: Verify
// pins nothing, so with apt it may not be the minor asked for, nor the
// major when the name has none (nodejs). VerifyAdded checks and pins it if
// repositories are added. The dependencies installed already with the
// version asked for are not in p: LeaveUnchecked took them out.
func uncheckedPackages(p Plan) manifest.Issues {
	manager := p.Target.Manager
	if _, native := notOfferedHints[manager]; !native {
		return nil
	}
	var issues manifest.Issues
	for _, pkg := range p.Packages {
		switch {
		case pkg.VersionPrefix != "":
			issues = append(issues, *pkg.versionProblem(fmt.Sprintf(
				"cannot check that %s offers a %s version of %s, and valise does not install it with %s without that check",
				manager, pkg.VersionPrefix, pkg.Name, manager)))
		case manager == platform.ManagerPacman:
			issues = append(issues, *pkg.toolProblem(fmt.Sprintf(
				"cannot check whether pacman.conf ignores %s (IgnorePkg, IgnoreGroup), and valise does not install "+
					"it with pacman without that check", pkg.Name)))
		}
	}
	return issues
}

// VerifyAdded checks again, through q, the packages of p that Verify could
// not check, after unpack added the repositories of p and updated the
// package lists: those AfterRepo, or NotChecked when the first query
// failed. The dependencies asked with a version (Package.Requested) are
// checked again too: the new lists may offer another one. The versions are
// chosen and pinned as Verify does, and the install commands are made
// again. A package that is still not
// offered by the repository it needs is an error; one installed already as
// a dependency is moved to Installed with a warning, as Verify does.
//
// On errors the plan is returned with the packages that could be checked;
// whoever applies it must stop. When q fails, it is returned with a warning
// and Checked false, without the dependencies asked with a version
// (LeaveUnchecked) and otherwise unchanged.
func VerifyAdded(p Plan, q Querier) (Plan, manifest.Issues) {
	pending := Plan{Target: p.Target, Repos: p.Repos, Installed: p.Installed}
	again := func(pkg Package) bool { return pkg.Check.Status != Verified || pkg.Requested != "" }
	for _, pkg := range p.Packages {
		if again(pkg) {
			pending.Packages = append(pending.Packages, pkg)
		}
	}
	checked, issues := Verify(pending, q)
	found := map[string]Package{}
	for _, pkg := range checked.Packages {
		if checked.Checked && pkg.Check.Status == AfterRepo {
			issues = append(issues, *pkg.toolProblem(fmt.Sprintf(
				"package %s is not offered by its repository, even after adding it", pkg.Name)))
			continue
		}
		found[pkg.ToolID] = pkg
	}
	out := p
	out.Installed = checked.Installed
	out.Checked = checked.Checked
	out.Packages = make([]Package, 0, len(p.Packages))
	for _, pkg := range p.Packages {
		if !again(pkg) {
			out.Packages = append(out.Packages, pkg)
		} else if now, ok := found[pkg.ToolID]; ok {
			out.Packages = append(out.Packages, now)
		}
	}
	out.Install = out.installCommands(out.Packages)
	return out, issues
}

func (p Package) query() Query { return Query{Name: p.Name, Cask: p.Cask} }

func compareQueries(a, b Query) int {
	if c := cmp.Compare(a.Name, b.Name); c != 0 {
		return c
	}
	switch {
	case a.Cask == b.Cask:
		return 0
	case b.Cask:
		return -1
	}
	return 1
}

// QueryTool names the program Verify uses to query manager, such as
// "apt-cache" or "dnf", for messages.
func QueryTool(manager platform.ManagerName) string {
	if manager == platform.ManagerAPT {
		return "apt-cache"
	}
	return string(manager)
}

// repoURIsByTool maps the id of each tool that needs a repository to the
// URIs of that repository.
func repoURIsByTool(repos []Repo) map[string][]string {
	out := map[string][]string{}
	for _, r := range repos {
		for _, id := range r.Tools {
			out[id] = append(out[id], r.URIs...)
		}
	}
	return out
}

// withoutTools returns repos without the tools in dropped, and without the
// repositories no tool needs any more. It does not modify repos.
func withoutTools(repos []Repo, dropped map[string]bool) []Repo {
	var out []Repo
	for _, r := range repos {
		tools := slices.DeleteFunc(slices.Clone(r.Tools), func(id string) bool { return dropped[id] })
		if len(tools) > 0 {
			r.Tools = tools
			out = append(out, r)
		}
	}
	return out
}

// checkPackage checks pkg against the versions offered for it. A non-nil
// problem means the package cannot be installed.
func checkPackage(manager platform.ManagerName, pkg Package, offered []Available, repoURIs []string, needsRepo bool) (Check, *manifest.Issue) {
	if manager == platform.ManagerDNF || manager == platform.ManagerPacman {
		return checkNative(manager, pkg, offered)
	}
	if manager != platform.ManagerAPT {
		if len(offered) == 0 {
			kind := "formula"
			if pkg.Cask {
				kind = "cask"
			}
			return Check{}, pkg.toolProblem(fmt.Sprintf("%s %s is not available with %s", kind, pkg.Name, manager))
		}
		return Check{Status: Verified, Version: offered[0].Version}, nil
	}
	versions := debianVersions(offered)
	if needsRepo && !offeredBy(offered, repoURIs) {
		return Check{Status: AfterRepo}, nil
	}
	if len(versions) == 0 {
		return Check{}, pkg.toolProblem(fmt.Sprintf("package %s is not available in the configured apt repositories", pkg.Name))
	}
	if pkg.MinorPrefix == "" {
		return Check{Status: Verified, Version: newest(preferred(versions)).raw}, nil
	}
	matching := slices.DeleteFunc(slices.Clone(versions), func(v debianVersion) bool {
		return !MatchesPrefix(v.raw, pkg.MinorPrefix)
	})
	if len(matching) == 0 {
		return Check{}, pkg.versionProblem(fmt.Sprintf("no %s version of %s is available; available: %s",
			pkg.MinorPrefix, pkg.Name, strings.Join(series(versions, pkg.MinorPrefix), ", ")))
	}
	return Check{Status: Verified, Version: newest(preferred(matching)).raw}, nil
}

// notOfferedHints say how to refresh what dnf and pacman know of their
// repositories, which plan reads without refreshing it.
var notOfferedHints = map[platform.ManagerName]string{
	platform.ManagerDNF: "valise reads the dnf metadata cache; if the package should exist, refresh it with " +
		"'sudo dnf makecache'",
	platform.ManagerPacman: "valise reads the pacman sync databases; if the package should exist, " +
		"update the system with 'sudo pacman -Syu' first",
}

// checkNative checks pkg with dnf or pacman: the first version offered is
// the one the package manager would install, and it must start with the
// version prefix asked for, if any.
func checkNative(manager platform.ManagerName, pkg Package, offered []Available) (Check, *manifest.Issue) {
	if len(offered) == 0 {
		return Check{}, pkg.toolProblem(fmt.Sprintf("package %s is not available in the %s repositories; %s",
			pkg.Name, manager, notOfferedHints[manager]))
	}
	if offered[0].Blocked != "" {
		return Check{}, pkg.toolProblem(fmt.Sprintf("valise does not install %s with %s: %s", pkg.Name, manager, offered[0].Blocked))
	}
	version := offered[0].Version
	if pkg.VersionPrefix != "" && !MatchesPrefix(evr.Upstream(version), pkg.VersionPrefix) {
		return Check{}, pkg.versionProblem(fmt.Sprintf(
			"no %s version of %s is available; %s offers %s and valise cannot pin another version with %s",
			pkg.VersionPrefix, pkg.Name, manager, evr.Upstream(version), manager))
	}
	return Check{Status: Verified, Version: version}, nil
}

// toolProblem is an error about the tool of p itself, such as a package
// the package manager does not offer.
func (p Package) toolProblem(message string) *manifest.Issue {
	return &manifest.Issue{Severity: manifest.Error, Path: "tools." + manifest.QuoteKey(p.ToolID), Message: message}
}

// versionProblem is an error about the version of the tool of p, at the
// path Build uses for the problems of the version.
func (p Package) versionProblem(message string) *manifest.Issue {
	if p.versionPath == "" {
		return p.toolProblem(message)
	}
	return &manifest.Issue{Severity: manifest.Error, Path: p.versionPath, Message: message}
}

// debianVersion is a version offered by apt, as written and parsed, with
// the suite that offers it.
type debianVersion struct {
	raw    string
	parsed debversion.Version
	suite  string
}

// debianVersions returns the versions of offered that are valid Debian
// versions; the others cannot be compared nor installed by version.
func debianVersions(offered []Available) []debianVersion {
	var out []debianVersion
	for _, a := range offered {
		if v, err := debversion.Parse(a.Version); err == nil {
			out = append(out, debianVersion{raw: a.Version, parsed: v, suite: a.Suite})
		}
	}
	return out
}

// preferred returns the versions apt considers first: those not from a
// backports suite, or all of versions when only backports offer them.
// Backports suites are NotAutomatic (priority 100), so apt installs from
// them only what no other source offers.
func preferred(versions []debianVersion) []debianVersion {
	regular := slices.DeleteFunc(slices.Clone(versions), func(v debianVersion) bool { return isBackports(v.suite) })
	if len(regular) == 0 {
		return versions
	}
	return regular
}

// isBackports reports whether suite is a Debian backports suite, such as
// "trixie-backports" or "trixie-backports-sloppy".
func isBackports(suite string) bool {
	return strings.HasSuffix(suite, "-backports") || strings.HasSuffix(suite, "-backports-sloppy")
}

// newest returns the newest of versions, which is not empty: the
// candidate apt installs when no version is pinned and every source has
// the default priority. Callers pass the preferred versions, so that a
// newer version from backports does not win over the others.
func newest(versions []debianVersion) debianVersion {
	return slices.MaxFunc(versions, func(a, b debianVersion) int { return a.parsed.Compare(b.parsed) })
}

// offeredBy reports whether one of offered comes from a source under one
// of uris: the same URI, or a path below it, ignoring trailing slashes.
func offeredBy(offered []Available, uris []string) bool {
	for _, a := range offered {
		source := strings.TrimRight(a.Source, "/")
		for _, u := range uris {
			u = strings.TrimRight(u, "/")
			if u != "" && (source == u || strings.HasPrefix(source, u+"/")) {
				return true
			}
		}
	}
	return false
}

// MatchesPrefix reports whether the Debian version v, without its epoch,
// starts with prefix followed by a component boundary: '.', '-', '~', '+'
// or the end. So "16.4" matches 16.4, 16.4.2 and 16.4-1, not 16.40. A
// version without epoch, such as one of brew, is matched as it is.
func MatchesPrefix(v, prefix string) bool {
	if i := strings.IndexByte(v, ':'); i >= 0 {
		v = v[i+1:]
	}
	rest, ok := strings.CutPrefix(v, prefix)
	return ok && (rest == "" || strings.ContainsRune(".-~+", rune(rest[0])))
}

// brewRevision is the revision brew appends to the version of a formula
// rebuilt without a new upstream version, such as "_1" in "16.4_1".
var brewRevision = regexp.MustCompile(`_([0-9]+)$`)

// VersionMatches reports whether version, installed or offered by any
// package manager, satisfies prefix, the version [tools] asks for: it is
// the comparison of valise check. It matches as MatchesPrefix, ignoring a
// brew revision. An empty prefix accepts any version.
func VersionMatches(version, prefix string) bool {
	return prefix == "" || MatchesPrefix(version, prefix) || MatchesPrefix(brewRevision.ReplaceAllString(version, ""), prefix)
}

// numericPrefix matches the leading dot-separated numbers of a version.
var numericPrefix = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*`)

// series returns the distinct versions of versions cut to as many numbers
// as prefix has, such as "16.2" and "16.3" for "16.4", oldest first and at
// most minorChoices of the newest.
func series(versions []debianVersion, prefix string) []string {
	depth := strings.Count(prefix, ".") + 1
	seen := map[string]bool{}
	var out []debianVersion
	for _, v := range versions {
		parts := strings.Split(numericPrefix.FindString(v.parsed.Upstream), ".")
		if len(parts) < depth {
			continue
		}
		s := strings.Join(parts[:depth], ".")
		if seen[s] {
			continue
		}
		seen[s] = true
		if parsed, err := debversion.Parse(s); err == nil {
			out = append(out, debianVersion{raw: s, parsed: parsed})
		}
	}
	slices.SortFunc(out, func(a, b debianVersion) int { return a.parsed.Compare(b.parsed) })
	if len(out) > minorChoices {
		out = out[len(out)-minorChoices:]
	}
	shown := make([]string, len(out))
	for i, v := range out {
		shown[i] = v.raw
	}
	if len(shown) == 0 {
		return []string{"none"}
	}
	return shown
}
