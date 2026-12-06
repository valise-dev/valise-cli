package catalog

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/valise-dev/valise-cli/internal/platform"
	"github.com/valise-dev/valise-cli/internal/suggest"
)

// RequestKind tells which version of a tool is asked for.
type RequestKind int

// Kinds of version requests.
const (
	// RequestDefault asks for the tool's default version (Versions.Default),
	// as when valise.toml gives no version.
	RequestDefault RequestKind = iota
	// RequestLatest asks for the newest version the package manager offers.
	RequestLatest
	// RequestLTS asks for the long-term support major (Versions.LTS).
	RequestLTS
	// RequestSystem asks for the package of the system sources, without
	// third-party repositories.
	RequestSystem
	// RequestPrefix asks for the newest version starting with a numeric
	// prefix: a major ("16"), a minor ("16.4") or a patch ("16.4.1").
	RequestPrefix
)

// Request is what is asked for a tool. The zero Request asks for the
// default version, without its service.
type Request struct {
	Kind RequestKind
	// Prefix is the numeric prefix, such as "16" or "16.4", when Kind is
	// RequestPrefix: one to three dot-separated numbers without leading
	// zeros. Resolve and CheckRequest reject any other value.
	Prefix string
	// Service asks to enable and start the tool's service.
	Service bool
}

// Target is the platform a tool is resolved for.
type Target struct {
	// Manager is the package manager that installs the tool.
	Manager platform.ManagerName
	// OS is the operating system, such as "linux" or "darwin".
	OS string
	// Codename is the release codename of the distribution, such as
	// "trixie". It selects third-party apt repositories; it may be empty.
	Codename string
	// Arch is the Debian architecture of the machine, such as "amd64" or
	// "armhf". A third-party apt repository must publish packages for it.
	// Empty means unknown: the architectures of repositories are then not
	// checked.
	Arch string
}

// TargetOf returns the target of a detected platform: its package manager,
// operating system, release codename and Debian architecture.
func TargetOf(p platform.Platform) Target {
	return Target{Manager: p.PackageManager.Name, OS: p.OS, Codename: p.Distro.VersionCodename, Arch: p.DebArch}
}

// Step is how one tool is installed on a target.
type Step struct {
	ToolID  string
	Manager platform.ManagerName
	// Package is the apt, dnf or pacman package, or the brew formula (or
	// cask), to install.
	Package string
	// Cask is true when Package is a brew cask (brew install --cask).
	Cask bool
	// MinorPrefix is the minor or patch prefix asked for with apt, such as
	// "16.4" or "16.4.1"; empty for a major, a keyword and with brew.
	//
	// It is not an apt pattern: "16.4*" would also match 16.40. Whoever
	// installs the step (plan) must list the versions apt offers
	// (apt-cache madison) and pick the newest one that starts with
	// MinorPrefix followed by a component boundary: '.', '-', '~', '+' or
	// the end of the version. plan.Verify does this.
	MinorPrefix string
	// VersionPrefix is the numeric version asked for with dnf or pacman,
	// such as "22" (also for "lts") or "16.4"; empty for "latest" and
	// "system" and with apt and brew. These managers install the version
	// their repositories have, so it is never pinned: whoever installs the
	// step (plan) must check that the version offered starts with it, and
	// check compares the installed one. plan.Verify does this.
	VersionPrefix string
	// Repo is the third-party apt repository to add first, or nil.
	Repo *ResolvedRepo
	// Service is the service to enable: the systemd unit with apt, dnf and
	// pacman, the brew services name with brew. Empty when the service was
	// not asked for.
	Service string
	// Warnings explain choices the user should know about, such as
	// "latest" falling back to the distribution package because the tool's
	// repository does not publish this release. They do not prevent the
	// installation.
	Warnings []string
}

// ResolvedRepo is a third-party apt repository with its templates filled in
// for one target and major version.
type ResolvedRepo struct {
	ID   string
	Name string
	// Key is the pinned signing key; see RepoKey for how it is trusted.
	Key           RepoKey
	URIs          []string
	Suite         string
	Components    []string
	Architectures []string
}

// Resolution errors. Resolve and CheckRequest wrap one of them in every
// error they return, so callers can tell the problems apart with errors.Is.
var (
	// ErrUnknownTool means the catalog has no tool with that id.
	ErrUnknownTool = errors.New("unknown tool")
	// ErrInvalidVersion means the numeric prefix of a request is not one to
	// three dot-separated numbers without leading zeros.
	ErrInvalidVersion = errors.New("invalid version")
	// ErrNoLTS means "lts" was asked for a tool without an LTS release.
	ErrNoLTS = errors.New("no LTS release")
	// ErrNoVersionPrefix means a numeric version was asked for a tool, or a
	// package manager, without versioned packages.
	ErrNoVersionPrefix = errors.New("version prefixes not supported")
	// ErrNoService means the service was asked for a tool, or a package
	// manager, without one.
	ErrNoService = errors.New("no service")
	// ErrUnavailable means the tool cannot be installed with the package
	// manager of the target.
	ErrUnavailable = errors.New("not available on this platform")
	// ErrMinorPin means a minor or patch version was asked with a package
	// manager that can only select majors.
	ErrMinorPin = errors.New("cannot pin minor versions")
	// ErrRepoRelease means the third-party repository the request needs does
	// not publish packages for the target release. "latest" from a
	// repository (apt.latest = "repo") only needs it when the distribution
	// has no package for the tool (no apt.distro); otherwise it falls back
	// to that package with a warning.
	ErrRepoRelease = errors.New("repository has no packages for this release")
	// ErrRepoArch means the third-party repository the request needs does
	// not publish packages for the architecture of the target. "latest"
	// from a repository falls back to apt.distro as with ErrRepoRelease.
	ErrRepoArch = errors.New("repository has no packages for this architecture")
	// ErrNoDistroPackage means "system" was asked with apt for a tool that
	// only comes from its third-party repository: apt.latest is "repo" and
	// there is no apt.distro.
	ErrNoDistroPackage = errors.New("no package in the distribution")
)

// ResolveError is a request that cannot be resolved. It wraps one of the
// resolution errors and carries the message for the user.
type ResolveError struct {
	ToolID string
	// Suggestion is the closest tool id when the tool is unknown, or empty.
	Suggestion string
	err        error
	msg        string
}

func (e *ResolveError) Error() string { return e.msg }

// Unwrap returns the resolution error, such as ErrUnknownTool.
func (e *ResolveError) Unwrap() error { return e.err }

func resolveErrorf(id string, err error, format string, args ...any) *ResolveError {
	return &ResolveError{ToolID: id, err: err, msg: fmt.Sprintf(format, args...)}
}

// CheckRequest reports the problems of a request that do not depend on the
// platform: an unknown tool (with the closest id as suggestion), an invalid
// numeric prefix, "lts" on a tool without LTS, a numeric version on a tool without versioned packages,
// or a service on a tool that runs none. It returns nil otherwise.
func (c *Catalog) CheckRequest(id string, req Request) error {
	_, err := c.checkedTool(id, req)
	return err
}

// Resolve turns a request for the tool id into the step that installs it on
// target, following the version rules of the catalog spec:
//
//   - system: brew.formula; on apt the distribution package
//     (Tool.DistroPackage), never a third-party repository;
//   - latest: brew.formula; apt.package from the distribution, or from
//     apt.repo when apt.latest is "repo". When that repository does not
//     publish the target release (or the release is unknown), apt.distro
//     comes from the distribution instead and Step.Warnings says so, or
//     without apt.distro it is an error: a codename is never guessed;
//   - lts: the versioned package of the LTS major (with apt.repo on apt);
//   - "16": the versioned package of that major (with apt.repo on apt);
//   - "16.4", "16.4.1": on apt, the versioned package of the major with
//     MinorPrefix set (with apt.repo); brew cannot pin them.
//
// With dnf and pacman, only the distribution repositories are used: the
// package of the section for "latest" and "system", and for "lts" or a
// numeric version the versioned package of the major when the section has
// one, else the package; VersionPrefix then holds the version asked for,
// which is checked, never pinned. The note of the section, if any, goes to
// Step.Warnings when its package (not the versioned one) is installed.
//
// Errors are *ResolveError values wrapping the resolution errors: those of
// CheckRequest first, then the ones that depend on the target.
func (c *Catalog) Resolve(id string, req Request, target Target) (Step, error) {
	t, err := c.checkedTool(id, req)
	if err != nil {
		return Step{}, err
	}
	if !t.Supports(target.Manager, target.OS) {
		return Step{}, resolveErrorf(id, ErrUnavailable, "%s is not available with %s on this platform", id, target.Manager)
	}
	var step Step
	switch target.Manager {
	case platform.ManagerAPT:
		step, err = c.resolveAPT(t, req, target)
	case platform.ManagerDNF, platform.ManagerPacman:
		step = resolveNative(t, req, target.Manager)
	default: // brew: Supports accepts no other manager.
		step, err = resolveBrew(t, req)
	}
	if err != nil {
		return Step{}, err
	}
	if req.Service {
		name, ok := t.ServiceName(target.Manager, step.Package)
		if !ok {
			return Step{}, noServiceError(t, target.Manager)
		}
		step.Service = name
	}
	return step, nil
}

// noServiceError is the ErrNoService error of t with manager, with the
// reason of its [dnf] or [pacman] section when it gives one.
func noServiceError(t Tool, manager platform.ManagerName) error {
	if n := t.Native(manager); n != nil && n.NoServiceReason != "" {
		return resolveErrorf(t.ID, ErrNoService, "%s has no service to enable with %s: %s", t.ID, manager, n.NoServiceReason)
	}
	return resolveErrorf(t.ID, ErrNoService, "%s has no service to enable with %s", t.ID, manager)
}

// checkedTool returns the tool id after the checks of CheckRequest.
func (c *Catalog) checkedTool(id string, req Request) (Tool, error) {
	t, ok := c.Tool(id)
	if !ok {
		e := resolveErrorf(id, ErrUnknownTool, "unknown tool %q", id)
		if s, found := suggest.Closest(id, c.ToolIDs()); found {
			e.Suggestion = s
			e.msg += fmt.Sprintf("; did you mean %q?", s)
		}
		return Tool{}, e
	}
	switch {
	case req.Kind == RequestPrefix && !validPrefix(req.Prefix):
		return Tool{}, resolveErrorf(id, ErrInvalidVersion, `invalid version %q; use a number like "22" or "22.11"`, req.Prefix)
	case req.Kind == RequestLTS && t.Versions.LTS == "":
		alternatives := `"latest" or "system"`
		if t.Versions.Majors {
			alternatives = `"latest", "system" or a major version`
		}
		return Tool{}, resolveErrorf(id, ErrNoLTS, "%s has no LTS release; use %s", id, alternatives)
	case req.Kind == RequestPrefix && !t.Versions.Majors:
		return Tool{}, resolveErrorf(id, ErrNoVersionPrefix, `%s does not support version prefixes; use "latest" or "system"`, id)
	case req.Service && !t.HasService():
		return Tool{}, resolveErrorf(id, ErrNoService, "%s has no service to enable", id)
	}
	return t, nil
}

// maxPrefixLen bounds the length of a numeric prefix.
const maxPrefixLen = 32

// prefixPattern is a numeric prefix: one to three dot-separated numbers
// without leading zeros.
var prefixPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)(\.(0|[1-9][0-9]*)){0,2}$`)

// validPrefix reports whether s is a numeric prefix that is safe to put in
// package names and version patterns.
func validPrefix(s string) bool {
	return len(s) <= maxPrefixLen && prefixPattern.MatchString(s)
}

// kind returns the request kind with the default replaced by the tool's.
func (t Tool) kind(req Request) RequestKind {
	if req.Kind != RequestDefault {
		return req.Kind
	}
	if t.Versions.Default == DefaultSystem {
		return RequestSystem
	}
	return RequestLatest
}

// majorOf returns the major of a request for a versioned package and
// whether the request has a minor or patch part. It returns false when the
// request does not ask for a versioned package.
func (t Tool) majorOf(req Request) (major string, minor, ok bool) {
	switch t.kind(req) {
	case RequestLTS:
		return t.Versions.LTS, false, true
	case RequestPrefix:
		major, _, minor = strings.Cut(req.Prefix, ".")
		return major, minor, true
	default:
		return "", false, false
	}
}

func (c *Catalog) resolveAPT(t Tool, req Request, target Target) (Step, error) {
	a := t.APT
	step := Step{ToolID: t.ID, Manager: platform.ManagerAPT, Package: a.Package}
	major, minor, versioned := t.majorOf(req)
	if !versioned {
		switch {
		case t.kind(req) == RequestSystem:
			pkg, ok := t.DistroPackage()
			if !ok {
				return Step{}, resolveErrorf(t.ID, ErrNoDistroPackage,
					`%s has no package in the distribution repositories; use "latest" to install %s from repository %s`,
					t.ID, a.Package, a.Repo)
			}
			step.Package = pkg
		case t.kind(req) == RequestLatest && a.Latest == LatestFromRepo:
			return c.latestFromRepo(t, step, target)
		}
		return step, nil
	}
	pkg, ok := t.VersionedPackage(platform.ManagerAPT, major)
	if !ok {
		return Step{}, resolveErrorf(t.ID, ErrNoVersionPrefix, `%s does not support version prefixes with apt; use "latest" or "system"`, t.ID)
	}
	step.Package = pkg
	if minor {
		step.MinorPrefix = req.Prefix
	}
	if a.Repo == "" {
		return step, nil
	}
	return c.withRepo(step, a.Repo, target, major)
}

// latestFromRepo adds the repository of t to step, which installs "latest"
// from it. When the repository does not publish the release codename or
// the architecture of target, step installs the distribution package
// instead, without repository, and gets a warning (catalog spec §4);
// without a distribution package that is an error.
func (c *Catalog) latestFromRepo(t Tool, step Step, target Target) (Step, error) {
	withRepo, err := c.withRepo(step, t.APT.Repo, target, "")
	byArch := errors.Is(err, ErrRepoArch)
	if !byArch && !errors.Is(err, ErrRepoRelease) {
		return withRepo, err
	}
	distro, ok := t.DistroPackage()
	if !ok {
		sentinel, advice := ErrRepoRelease, "use a release the repository supports or remove the tool"
		if byArch {
			sentinel, advice = ErrRepoArch, "remove the tool on this machine"
		}
		return Step{}, resolveErrorf(t.ID, sentinel,
			"%s, and %s has no package in the distribution repositories; %s", err, t.ID, advice)
	}
	step.Package = distro
	step.Warnings = append(step.Warnings, fmt.Sprintf(
		"%s; installing %s from the distribution repositories instead", err, distro))
	return step, nil
}

// withRepo adds the repository id, resolved for the codename and the
// architecture of target and for major, to step.
func (c *Catalog) withRepo(step Step, id string, target Target, major string) (Step, error) {
	r, ok := c.Repo(id)
	if !ok {
		// Build rejects references to missing repositories.
		return Step{}, resolveErrorf(step.ToolID, ErrUnavailable, "%s needs repository %q, which is not in the catalog", step.ToolID, id)
	}
	codename := target.Codename
	if target.Arch != "" && !slices.Contains(r.Source.Architectures, target.Arch) {
		return Step{}, resolveErrorf(step.ToolID, ErrRepoArch, "%s has no packages for %s (it publishes %s)",
			id, target.Arch, strings.Join(r.Source.Architectures, ", "))
	}
	release := codename
	if release == "" {
		release = "this release"
	}
	suite, ok := r.Suite(codename)
	if !ok {
		return Step{}, resolveErrorf(step.ToolID, ErrRepoRelease, "%s has no packages for %s", id, release)
	}
	uris, ok := r.URIs(codename, major)
	if !ok {
		// Only a major-specific repository used for "latest" gets here;
		// Build rejects that.
		return Step{}, resolveErrorf(step.ToolID, ErrNoVersionPrefix, "%s needs a major version: repository %s publishes one per major", step.ToolID, id)
	}
	step.Repo = &ResolvedRepo{
		ID: r.ID, Name: r.Name, Key: r.Key, URIs: uris, Suite: suite,
		Components:    slices.Clone(r.Source.Components),
		Architectures: slices.Clone(r.Source.Architectures),
	}
	return step, nil
}

// resolveNative resolves t for dnf or pacman, which Supports accepted:
// the package of the distribution repositories, never pinned.
func resolveNative(t Tool, req Request, manager platform.ManagerName) Step {
	section := t.Native(manager)
	step := Step{ToolID: t.ID, Manager: manager, Package: section.Package}
	if major, _, versioned := t.majorOf(req); versioned {
		step.VersionPrefix = major
		if t.kind(req) == RequestPrefix {
			step.VersionPrefix = req.Prefix
		}
		if pkg, ok := t.VersionedPackage(manager, major); ok {
			step.Package = pkg
		}
	}
	// The note is about the package of the section, not the versioned one.
	if section.Note != "" && step.Package == section.Package {
		step.Warnings = append(step.Warnings, section.Note)
	}
	return step
}

func resolveBrew(t Tool, req Request) (Step, error) {
	b := t.Brew
	step := Step{ToolID: t.ID, Manager: platform.ManagerBrew, Package: b.Formula, Cask: b.Cask}
	major, minor, versioned := t.majorOf(req)
	if !versioned {
		return step, nil
	}
	if minor {
		return Step{}, resolveErrorf(t.ID, ErrMinorPin, "brew cannot pin minor versions; use %q", major)
	}
	formula, ok := t.VersionedPackage(platform.ManagerBrew, major)
	if !ok {
		return Step{}, resolveErrorf(t.ID, ErrNoVersionPrefix, `%s does not support version prefixes with brew; use "latest" or "system"`, t.ID)
	}
	step.Package = formula
	return step, nil
}
