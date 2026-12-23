// Package catalog is the domain model of the tool catalog: how each tool id
// of valise.toml is installed with apt, dnf, pacman or brew, which services
// it runs,
// which third-party apt repositories it needs and which environment packages
// suggest it.
//
// The catalog data lives in the catalog/ directory at the repository root and
// is embedded in the binary. This package has no TOML or filesystem
// dependencies: catalogfile decodes the files and Build validates them.
package catalog

import (
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/valise-dev/valise-cli/internal/platform"
)

// Catalog is the validated content of the tool catalog.
type Catalog struct {
	// Version is the catalog release, such as "2026.11.0".
	Version string
	// Tools by id.
	Tools map[string]Tool
	// Repos holds the third-party apt repositories by id.
	Repos map[string]Repo
	// Envs holds the environment packages by id.
	Envs map[string]Env
	// MiseRegistry is the curated list of mise registry short names,
	// sorted by name; empty when the catalog has none.
	MiseRegistry []MiseName
}

// Tool returns the tool with the given id.
func (c *Catalog) Tool(id string) (Tool, bool) {
	t, ok := c.Tools[id]
	return t, ok
}

// ToolIDs returns the ids of every tool, sorted.
func (c *Catalog) ToolIDs() []string {
	return slices.Sorted(maps.Keys(c.Tools))
}

// Repo returns the apt repository with the given id.
func (c *Catalog) Repo(id string) (Repo, bool) {
	r, ok := c.Repos[id]
	return r, ok
}

// Category groups tools for display.
type Category string

// Tool categories.
const (
	CategoryRuntime   Category = "runtime"
	CategoryDatabase  Category = "database"
	CategoryEditor    Category = "editor"
	CategoryContainer Category = "container"
	CategoryVCS       Category = "vcs"
	CategoryShell     Category = "shell"
	CategoryUtility   Category = "utility"
	CategoryBuild     Category = "build"
	CategoryWebServer Category = "web-server"
)

// DefaultVersion is the version a tool resolves to when valise.toml does not
// ask for one.
type DefaultVersion string

// Default versions.
const (
	DefaultLatest DefaultVersion = "latest"
	DefaultSystem DefaultVersion = "system"
)

// LatestSource tells where apt installs "latest" from.
type LatestSource string

// Sources of "latest" with apt.
const (
	// LatestFromDistro installs Package from the distribution repositories.
	LatestFromDistro LatestSource = "distro"
	// LatestFromRepo installs Package from the tool's third-party
	// repository; required when the distribution does not ship the package.
	LatestFromRepo LatestSource = "repo"
)

// Template variables of tool fields.
const (
	// MajorVar is replaced by a major version in versioned package names
	// and repository URIs.
	MajorVar = "{major}"
	// FormulaVar, as the whole brew service name, stands for the formula
	// actually installed, such as "postgresql@18".
	FormulaVar = "{formula}"
)

// Tool describes how a tool is installed on each package manager.
type Tool struct {
	ID          string
	Name        string
	Description string
	// Homepage is an https URL, or empty.
	Homepage string
	Category Category
	// Command is the program the tool puts in PATH, such as "rg" for
	// ripgrep, or empty when it has no single one. check looks for it in
	// PATH to tell a tool installed without the package manager ("not
	// managed").
	Command  string
	Versions Versions
	// Service is nil when the tool does not run as a service.
	Service *Service
	// APT is nil when the tool cannot be installed with apt.
	APT *APTPackage
	// DNF is nil when the tool cannot be installed with dnf from the
	// Fedora repositories.
	DNF *NativePackage
	// Pacman is nil when the tool cannot be installed with pacman from the
	// official Arch Linux repositories.
	Pacman *NativePackage
	// Brew is nil when the tool cannot be installed with brew.
	Brew *BrewPackage
}

// Versions describes which versions of a tool can be asked for.
type Versions struct {
	// Default is the version used when none is asked for.
	Default DefaultVersion
	// Majors is true when a numeric prefix such as "16" can be asked for.
	Majors bool
	// LTS is the current long-term support major, such as "22", or empty
	// when the tool has no LTS.
	LTS string
}

// Service names the service a tool runs on each platform.
type Service struct {
	// Systemd is the systemd unit with apt, or empty. With dnf and pacman
	// the unit is NativePackage.Service: unit names and whether the
	// package is ready to start differ between distributions.
	Systemd string
	// Brew is the name for brew services on macOS: a fixed name, exactly
	// {formula}, or empty.
	Brew string
}

// APTPackage is how a tool installs with apt.
type APTPackage struct {
	// Package is the package installed for "latest", and for "system"
	// unless Latest is LatestFromRepo: then it is the name in the
	// repository and Distro names the distribution package.
	Package string
	// Latest tells where "latest" comes from.
	Latest LatestSource
	// Distro is the package of the distribution's own repositories, set
	// only when Latest is LatestFromRepo and the distribution ships the
	// tool, such as "docker.io" for docker-ce. Empty means the
	// distribution has no package for the tool.
	Distro string
	// Versioned is the package for one major version, with {major} in its
	// name, or empty. It has no {major} only when Repo selects the major in
	// its URIs (see Repo.MajorSpecific).
	Versioned string
	// Repo is the id of the third-party repository that provides the
	// package, or empty.
	Repo string
	// Platforms restricts the section to these operating systems; empty
	// means any.
	Platforms []string
}

// NativePackage is how a tool installs with dnf (Fedora) or pacman (Arch
// Linux): a package of the distribution's own repositories, installed by
// name. These managers install the version their repositories have:
// valise never pins one with them, only checks it (Step.VersionPrefix).
type NativePackage struct {
	// Package is the package installed for "latest" and "system", and for
	// a version when there is no Versioned package.
	Package string
	// Versioned is the package for one major version, with {major} in its
	// name, such as "nodejs{major}-bin" on Fedora, or empty.
	Versioned string
	// Service is the systemd unit the package runs, or empty when the
	// tool has no service ready to enable with this manager, such as a
	// database that needs to be initialised by hand first.
	Service string
	// NoServiceReason says why there is no Service when the tool has a
	// [service] section, such as how to initialise a database by hand. It
	// is shown when the service is asked for; empty when there is none.
	NoServiceReason string
	// Note is plain text shown as a plan warning when Package (not the
	// Versioned one) is installed, for a difference the user should know
	// about, such as another implementation being installed or an older
	// default version. Empty when there is none.
	Note string
}

// BrewPackage is how a tool installs with Homebrew.
type BrewPackage struct {
	// Formula is the formula, or the cask when Cask is true, installed for
	// "system" and "latest".
	Formula string
	// Versioned is the formula for one major version, with {major} in its
	// name, or empty.
	Versioned string
	// Cask is true when Formula is a cask (brew install --cask). Casks are
	// restricted to darwin.
	Cask bool
	// Platforms restricts the section to these operating systems; empty
	// means any.
	Platforms []string
}

// Native returns the section of the tool for dnf or pacman, or nil when
// manager is another one or the tool has no section for it.
func (t Tool) Native(manager platform.ManagerName) *NativePackage {
	switch manager {
	case platform.ManagerDNF:
		return t.DNF
	case platform.ManagerPacman:
		return t.Pacman
	default:
		return nil
	}
}

// Supports reports whether the tool can be installed with the package
// manager on the operating system os ("linux", "darwin"), honouring the
// platforms restriction of the section. dnf and pacman are Linux package
// managers: their sections have no platforms.
func (t Tool) Supports(manager platform.ManagerName, os string) bool {
	var platforms []string
	switch {
	case manager == platform.ManagerAPT && t.APT != nil:
		platforms = t.APT.Platforms
	case manager == platform.ManagerBrew && t.Brew != nil:
		platforms = t.Brew.Platforms
	case t.Native(manager) != nil:
		return os == platform.OSLinux
	default:
		return false
	}
	return len(platforms) == 0 || slices.Contains(platforms, os)
}

// DistroPackage returns the apt package of the distribution's own
// repositories, installed without third-party repositories: Distro when
// Package comes from the repository (Latest is LatestFromRepo), Package
// otherwise. It returns false when the tool has no apt section or the
// distribution has no package for it.
func (t Tool) DistroPackage() (string, bool) {
	if t.APT == nil {
		return "", false
	}
	if t.APT.Latest == LatestFromRepo {
		return t.APT.Distro, t.APT.Distro != ""
	}
	return t.APT.Package, true
}

// HasService reports whether the tool can run as a service.
func (t Tool) HasService() bool {
	return t.Service != nil
}

// ServiceName returns the service name for the package manager: the systemd
// unit for apt (service.systemd), dnf and pacman (the service of their
// section), or the brew services name for brew, with {formula} replaced by
// formula, the formula that was installed. It returns false when the tool
// has no service for the manager, or formula is needed and is not a valid
// formula name.
func (t Tool) ServiceName(manager platform.ManagerName, formula string) (string, bool) {
	if t.Service == nil {
		return "", false
	}
	switch manager {
	case platform.ManagerAPT:
		return t.Service.Systemd, t.Service.Systemd != ""
	case platform.ManagerDNF, platform.ManagerPacman:
		n := t.Native(manager)
		if n == nil {
			return "", false
		}
		return n.Service, n.Service != ""
	case platform.ManagerBrew:
		if t.Service.Brew == FormulaVar {
			if !brewNamePattern.MatchString(formula) {
				return "", false
			}
			return formula, true
		}
		return t.Service.Brew, t.Service.Brew != ""
	default:
		return "", false
	}
}

// majorPattern is the format of a major version.
var majorPattern = regexp.MustCompile(`^[0-9]+$`)

// VersionedPackage returns the package (apt, dnf, pacman) or formula (brew)
// that installs the given major version, such as "postgresql-16". It
// returns false when the tool has no versioned package for the manager or
// major is not a number.
func (t Tool) VersionedPackage(manager platform.ManagerName, major string) (string, bool) {
	if !majorPattern.MatchString(major) {
		return "", false
	}
	var template string
	switch {
	case manager == platform.ManagerAPT && t.APT != nil:
		template = t.APT.Versioned
	case manager == platform.ManagerBrew && t.Brew != nil:
		template = t.Brew.Versioned
	case t.Native(manager) != nil:
		template = t.Native(manager).Versioned
	}
	if template == "" {
		return "", false
	}
	return strings.ReplaceAll(template, MajorVar, major), true
}
