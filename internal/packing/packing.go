// Package packing captures the tools and services of a machine, and the
// shell, git identity, dotfiles repository, environment variables and
// work folders of its user, the tools of its global mise configuration and
// those installed without mise (package toolscan), as a valise.toml
// manifest: the application logic of valise pack.
//
// It reads the machine through the Machine port (the packages installed
// explicitly and the state of services), which pkgquery implements, and
// maps each package back to its catalog tool with catalog.PackageIndex.
// ReadIdentity, ReadEnvVars and ReadFolders read the configuration files
// of the user through an fs.FS, and the environment from a map, without
// running any program. Build is pure: from the catalog,
// the target and what was read it returns what to write and what is left
// out. Every string it returns for writing has been checked by package
// secrets: a value that looks like a secret is left out, never written.
package packing

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/debversion"
	"github.com/valise-dev/valise-cli/internal/evr"
	"github.com/valise-dev/valise-cli/internal/machinecheck"
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/platform"
	"github.com/valise-dev/valise-cli/internal/toolscan"
)

// Package is a package installed explicitly: by request of the user, not
// as a dependency of another one.
type Package struct {
	Name string
	// Version is the installed version as the package manager prints it,
	// such as "1:2.47.3-0+deb13u1"; empty when it is not known.
	Version string
	// Cask is true for a Homebrew cask.
	Cask bool
	// Base is true for a package of the base system or a shared library,
	// as the package manager marks it (see pkgquery): with apt, Priority
	// required or important, or Section libs or oldlibs; with pacman, the
	// base meta package. It changes only how the review lists a package
	// no catalog tool installs: by count, not by name. Matching to the
	// catalog ignores it.
	Base bool
}

// Machine is what Capture reads from the machine. pkgquery.PackerFor
// implements it.
type Machine interface {
	// Explicit returns the packages installed explicitly, with their
	// versions.
	Explicit() ([]Package, error)
	// Service returns the state of the service name: a systemd unit, or a
	// brew services name.
	Service(name string) (machinecheck.ServiceState, error)
}

// Tool is a tool captured from the machine.
type Tool struct {
	ID string
	// Version is the version written to valise.toml: the major of the
	// installed version, "latest" or "system".
	Version string
	// Package is the package the tool was captured from.
	Package Package
	// VersionNote says, for a tool with majors whose Version is not a
	// major, why the major was not written, such as `"22" would install
	// nodejs22-bin`; empty otherwise.
	VersionNote string
	// Others are the other packages installed explicitly that belong to
	// the same tool, such as "postgresql" next to "postgresql-16".
	Others []string
	// ServiceName is the service of the tool with this package manager,
	// or empty when it has none.
	ServiceName string
	// Service is true when ServiceName is enabled: service = true is
	// written.
	Service bool
}

// Uncaptured is an installed package that is not written to valise.toml.
type Uncaptured struct {
	Package Package
	// ToolID is the catalog tool of the package, or empty when the
	// catalog has none.
	ToolID string
	// Reason says why a package of a catalog tool is not captured; empty
	// when the catalog has no tool for it.
	Reason string
}

// Input is what Build captures from.
type Input struct {
	// Installed are the packages installed explicitly.
	Installed []Package
	// Services is true when the state of services was read: systemd runs,
	// or the package manager is brew. When false no service is captured.
	Services bool
	// Enabled holds the services that start on their own (enabled), by
	// name.
	Enabled map[string]bool
	// Exclude are the tool ids to leave out.
	Exclude []string
	// Identity holds the values of [shell], [git] and [dotfiles] to
	// write, as read; Build checks them.
	Identity Identity
	// Notes are what reading the identity found to say.
	Notes []Note
	// Header are the comment lines of the file.
	Header []string
	// EnvVars are the variables for [env_vars] as read (ReadEnvVars), by
	// name; Build checks them.
	EnvVars map[string]string
	// Home is the home directory of the user, replaced by HomeTemplate in
	// the values of EnvVars.
	Home string
	// Redact leaves out the values of EnvVars that may reveal internal
	// hosts (--redact), and those that hold RedactUser.
	Redact bool
	// RedactUser, when not empty, is the user name: a value of EnvVars
	// that still holds it as a word is left out (--redact).
	RedactUser string
	// Folders are the folders for [folders]: those ReadFolders found and
	// those given with --folder, a later one replacing an earlier one of
	// the same name; Build checks them.
	Folders []Folder
	// Mise is what was read from the global mise configuration for
	// [mise] (ReadMiseConfig); Build checks it.
	Mise MiseConfig
	// Detected are the tools found installed without mise (DetectTools),
	// for [mise]; Build checks them.
	Detected []toolscan.Detection
}

// Result is what Build captured.
type Result struct {
	// Tools are the tools to write, sorted by id.
	Tools []Tool
	// Excluded are the tools captured but left out, by Input.Exclude or
	// later by Result.Without, sorted, each once: those of [tools] and
	// those of [mise] that Input.Exclude leaves out.
	Excluded []string
	// Uncaptured are the packages not written, sorted by name: those
	// without a catalog tool first (ToolID empty), then those of a tool
	// that cannot be written for this machine.
	Uncaptured []Uncaptured
	// Identity holds the values of [shell], [git] and [dotfiles] to
	// write; an empty one is not written.
	Identity Identity
	// Header are the comment lines of the file.
	Header []string
	// Notes are what the review says about the identity sections.
	Notes []Note
	// LeftOut are the values read but not written, because they look like
	// a secret or valise.toml would reject them, in the order found.
	LeftOut []LeftOut
	// EnvVars are the variables to write to [env_vars], sorted by name.
	EnvVars []EnvVar
	// Folders are the folders to write to [folders], sorted by name.
	Folders []Folder
	// Mise are the tools to write to [mise], sorted by name.
	Mise []MiseTool
	// MiseUncaptured are the entries of the mise configuration not
	// written, sorted by name.
	MiseUncaptured []MiseUncaptured
	// DetectedUncaptured are the tools found installed without mise that
	// are not written, such as the npm and pipx globals, in the order
	// found.
	DetectedUncaptured []DetectedUncaptured
	// MiseFile is the global mise configuration file read, as the review
	// shows it, or empty.
	MiseFile string
	// ExcludeMiseTool is true when --exclude leaves out the mise tool, so
	// that it is not added to [tools] for [mise] either (see MiseAdded).
	ExcludeMiseTool bool
}

// Empty reports whether r has nothing to write: no tool, identity value,
// variable, folder or [mise] tool.
func (r Result) Empty() bool {
	return len(r.Tools) == 0 && r.Identity == (Identity{}) && len(r.EnvVars) == 0 && len(r.Folders) == 0 && len(r.Mise) == 0
}

// WithoutEnvVars returns r without the variables of names, which are then
// not written. r is not modified.
func (r Result) WithoutEnvVars(names ...string) Result {
	r.EnvVars = slices.DeleteFunc(slices.Clone(r.EnvVars), func(v EnvVar) bool { return slices.Contains(names, v.Name) })
	return r
}

// WithoutFolders returns r without the folders of names, which are then
// not written. r is not modified.
func (r Result) WithoutFolders(names ...string) Result {
	r.Folders = slices.DeleteFunc(slices.Clone(r.Folders), func(f Folder) bool { return slices.Contains(names, f.Name) })
	return r
}

// Omit returns r without the identity values of fields, which are then
// not written. r is not modified.
func (r Result) Omit(fields ...Field) Result {
	for _, f := range fields {
		r.Identity = r.Identity.With(f, "")
	}
	return r
}

// NotInCatalog returns the packages that no catalog tool installs, sorted
// by name.
func (r Result) NotInCatalog() []Package {
	var out []Package
	for _, u := range r.Uncaptured {
		if u.ToolID == "" {
			out = append(out, u.Package)
		}
	}
	return out
}

// SplitBase splits pkgs into those the user chose and those of the base
// system or shared libraries (Package.Base), keeping their order.
func SplitBase(pkgs []Package) (chosen, base []Package) {
	for _, p := range pkgs {
		if p.Base {
			base = append(base, p)
		} else {
			chosen = append(chosen, p)
		}
	}
	return chosen, base
}

// Without returns r with the tools of ids left out, as Build leaves out
// those of Input.Exclude: they are moved from Tools to Excluded, which
// stays sorted, and so their services are not written either. Ids that
// are not in Tools are ignored. r is not modified.
func (r Result) Without(ids []string) Result {
	out := r
	out.Tools = nil
	out.Excluded = slices.Clone(r.Excluded)
	for _, t := range r.Tools {
		if slices.Contains(ids, t.ID) {
			out.Excluded = append(out.Excluded, t.ID)
			continue
		}
		out.Tools = append(out.Tools, t)
	}
	slices.Sort(out.Excluded)
	return out
}

// Manifest returns the valise.toml model of the result: schema 1, its
// tools, with service = true for the services captured, mise = "latest"
// when MiseAdded, [mise], and the sections of its identity values.
func (r Result) Manifest() *manifest.Manifest {
	schema := int64(manifest.SupportedSchema)
	m := &manifest.Manifest{Valise: &manifest.Valise{Schema: &schema}, Tools: map[string]manifest.Tool{}}
	for _, t := range r.Tools {
		v := t.Version
		m.Tools[t.ID] = manifest.Tool{Version: &v, Service: t.Service, LongForm: t.Service}
	}
	if r.MiseAdded() {
		latest := manifest.Version{Kind: manifest.VersionLatest}.String()
		m.Tools[MiseToolID] = manifest.Tool{Version: &latest}
	}
	m.Mise = miseManifest(r.Mise)
	addIdentity(m, r.Identity)
	if len(r.EnvVars) > 0 {
		m.EnvVars = map[string]string{}
		for _, v := range r.EnvVars {
			m.EnvVars[v.Name] = v.Value
		}
	}
	if len(r.Folders) > 0 {
		m.Folders = map[string]string{}
		for _, f := range r.Folders {
			m.Folders[f.Name] = f.Path
		}
	}
	return m
}

// Capture reads the packages installed explicitly and the state of the
// services of the captured tools from machine into in, then builds the
// result. Services are read only when in.Services is true (systemd runs,
// or brew). A service whose state cannot be read is not captured; its
// error is returned in serviceErrs, by tool id.
func Capture(c *catalog.Catalog, target catalog.Target, machine Machine, in Input) (r Result, serviceErrs map[string]error, err error) {
	installed, err := machine.Explicit()
	if err != nil {
		return Result{}, nil, fmt.Errorf("read the packages installed explicitly: %w", err)
	}
	in.Installed, in.Enabled = installed, map[string]bool{}
	serviceErrs = map[string]error{}
	if in.Services {
		for _, s := range ServicesToRead(c, target, installed, in.Exclude) {
			state, err := machine.Service(s.Name)
			if err != nil {
				serviceErrs[s.ToolID] = err
				continue
			}
			in.Enabled[s.Name] = state.Enabled
		}
	}
	return Build(c, target, in), serviceErrs, nil
}

// ServiceRef is the service of a captured tool.
type ServiceRef struct {
	ToolID string
	Name   string
}

// ServicesToRead returns the services of the tools Build would capture
// from installed, without the excluded ones, sorted by tool id.
func ServicesToRead(c *catalog.Catalog, target catalog.Target, installed []Package, exclude []string) []ServiceRef {
	var refs []ServiceRef
	for _, t := range Build(c, target, Input{Installed: installed, Exclude: exclude}).Tools {
		if t.ServiceName != "" {
			refs = append(refs, ServiceRef{ToolID: t.ID, Name: t.ServiceName})
		}
	}
	return refs
}

// Build maps the packages of in to catalog tools for target, as Resolve
// would install them back:
//
//   - each package is looked up in the catalog (catalog.PackageIndex),
//     including distribution substitutions such as valkey for redis and
//     versioned names such as postgresql-16;
//   - the version written is the first of these that resolves, on target,
//     to the very package installed: the major (only for tools with
//     majors; from the package name when it encodes one, else from the
//     installed version without epoch and revision), "latest", "system".
//     So "check" finds the same package. "lts" is never written. A package
//     no version resolves to, such as a versioned one whose repository has
//     no packages for this release, is not captured, with the reason;
//   - when several packages belong to one tool, those with a major in
//     their name come first, the highest major first, then the others by
//     name; the first one with a version is captured, the later ones are
//     listed in Tool.Others, and the earlier ones, which no version
//     installs again, in Result.Uncaptured with their reason;
//   - service = true is set when the service of the tool with this package
//     manager is enabled (in.Enabled), and only when in.Services is true;
//   - a tool whose version, a header line or an identity value that looks
//     like a secret (package secrets) is left out, as is an identity value
//     valise.toml rejects, and listed in Result.LeftOut. The credentials
//     of a dotfiles URL are removed from it, with a note;
//   - the variables of in.EnvVars are written with the home directory as
//     HomeTemplate, and one whose value looks like a secret as the marker
//     ${secret:NAME}, with a note: the value is never written. The folders
//     of in.Folders are written when valise.toml accepts them;
//   - the tools of in.Mise are written to [mise] when [mise] accepts their
//     name and version: an explicit backend (npm:prettier), an entry
//     without a version string or a value that looks like a secret is
//     listed in Result.MiseUncaptured. A tool also captured in [tools]
//     gets a note;
//   - the tools of in.Detected, found installed without mise, are merged
//     with those of in.Mise, one per tool: the mise configuration wins,
//     then version managers, installs by hand and loose programs, and the
//     others become notes of the one kept. A tool detected that [tools]
//     already captures from the package manager is not added to [mise],
//     with a note. The npm and pipx globals and what could not be read are
//     listed in Result.DetectedUncaptured;
//   - a tool of in.Exclude is left out of [mise] too, whether it comes
//     from the mise configuration or was detected, and listed in
//     Result.Excluded.
func Build(c *catalog.Catalog, target catalog.Target, in Input) Result {
	ix := c.PackageIndex(target.Manager, target.OS)
	byTool := map[string][]candidate{}
	var r Result
	for _, pkg := range in.Installed {
		match, ok := ix.Lookup(pkg.Name, pkg.Cask)
		if !ok {
			r.Uncaptured = append(r.Uncaptured, Uncaptured{Package: pkg})
			continue
		}
		byTool[match.ToolID] = append(byTool[match.ToolID], candidate{pkg: pkg, major: match.Major})
	}
	for _, id := range slices.Sorted(maps.Keys(byTool)) {
		cands := byTool[id]
		slices.SortFunc(cands, compareCandidates)
		tool, uncaptured, ok := capture(c, target, id, cands)
		r.Uncaptured = append(r.Uncaptured, uncaptured...)
		if !ok {
			continue
		}
		if slices.Contains(in.Exclude, id) {
			r.Excluded = append(r.Excluded, id)
			continue
		}
		if in.Services && tool.ServiceName != "" && in.Enabled[tool.ServiceName] {
			tool.Service = true
		}
		if reason := secretReason(tool.Version); reason != "" {
			r.LeftOut = append(r.LeftOut, LeftOut{Field: "tools." + manifest.QuoteKey(id), Reason: reason})
			continue
		}
		r.Tools = append(r.Tools, tool)
	}
	slices.SortFunc(r.Uncaptured, func(a, b Uncaptured) int {
		if aTool, bTool := a.ToolID != "", b.ToolID != ""; aTool != bTool {
			if aTool {
				return 1
			}
			return -1
		}
		return cmp.Compare(a.Package.Name, b.Package.Name)
	})
	var headerLeftOut, identityLeftOut []LeftOut
	var identityNotes []Note
	r.Header, headerLeftOut = checkHeader(in.Header)
	r.Identity, identityLeftOut, identityNotes = checkIdentity(in.Identity)
	r.Notes = append(slices.Clone(in.Notes), identityNotes...)
	var envLeftOut, folderLeftOut []LeftOut
	var envNotes []Note
	r.EnvVars, envLeftOut, envNotes = checkEnvVars(in.EnvVars, in.Home, in.Redact, in.RedactUser)
	r.Folders, folderLeftOut = checkFolders(in.Folders)
	r.Notes = append(r.Notes, envNotes...)
	r.LeftOut = slices.Concat(r.LeftOut, headerLeftOut, identityLeftOut, envLeftOut, folderLeftOut)
	r.Mise, r.MiseUncaptured = checkMise(in.Mise)
	var detectedNotes []Note
	names := miseNamesOf(c, r.Tools)
	r.Mise, r.DetectedUncaptured, detectedNotes = mergeDetected(r.Mise, in.Detected, r.Tools, names, in.Home)
	r.Mise, r.Excluded = excludeMise(r.Mise, r.Excluded, in.Exclude)
	r.MiseFile = in.Mise.File
	r.ExcludeMiseTool = slices.Contains(in.Exclude, MiseToolID)
	r.Notes = append(r.Notes, miseDuplicateNotes(r.Mise, r.Tools, names)...)
	r.Notes = append(r.Notes, detectedNotes...)
	r.Notes = append(r.Notes, unmatchedExcludeNotes(c, in.Exclude, r.Excluded)...)
	return r
}

// candidate is an installed package of a tool.
type candidate struct {
	pkg Package
	// major is the major encoded in the package name, or empty.
	major string
}

// compareCandidates orders the packages of one tool: a major in the name
// first, the highest first, then by name.
func compareCandidates(a, b candidate) int {
	switch {
	case a.major != "" && b.major == "":
		return -1
	case a.major == "" && b.major != "":
		return 1
	case a.major != b.major:
		an, _ := strconv.Atoi(a.major)
		bn, _ := strconv.Atoi(b.major)
		if c := cmp.Compare(bn, an); c != 0 {
			return c
		}
	}
	return cmp.Compare(a.pkg.Name, b.pkg.Name)
}

// capture returns the tool id captured from the first of cands that has a
// version, and the packages of the tool tried before it, which no version
// installs again. ok is false when none can be captured.
func capture(c *catalog.Catalog, target catalog.Target, id string, cands []candidate) (tool Tool, uncaptured []Uncaptured, ok bool) {
	t, _ := c.Tool(id)
	for _, cand := range cands {
		if ok {
			tool.Others = append(tool.Others, cand.pkg.Name)
			continue
		}
		v := versionFor(c, target, t, cand)
		if v.version == "" {
			uncaptured = append(uncaptured, Uncaptured{Package: cand.pkg, ToolID: id, Reason: v.reason})
			continue
		}
		tool, ok = Tool{ID: id, Version: v.version, Package: cand.pkg, VersionNote: v.note}, true
		if name, has := t.ServiceName(target.Manager, cand.pkg.Name); has {
			tool.ServiceName = name
		}
	}
	return tool, uncaptured, ok
}

// chosenVersion is the version versionFor chose for a package.
type chosenVersion struct {
	// version is the version to write, or empty when none installs the
	// package again.
	version string
	// note says why the major was not written, for a tool with majors.
	note string
	// reason says why no version installs the package again.
	reason string
}

// versionFor returns the version to write for t so that it resolves on
// target to the package of cand, or the reason when none does.
func versionFor(c *catalog.Catalog, target catalog.Target, t catalog.Tool, cand candidate) chosenVersion {
	var chosen chosenVersion
	var firstErr error
	if t.Versions.Majors {
		major := cand.major
		if major == "" {
			major = majorOf(cand.pkg.Version, target.Manager)
		}
		var step catalog.Step
		var err error
		if major != "" {
			step, err = c.Resolve(t.ID, catalog.Request{Kind: catalog.RequestPrefix, Prefix: major}, target)
		}
		switch {
		case major == "" && cand.pkg.Version == "":
			chosen.note = "installed version unknown"
		case major == "":
			chosen.note = fmt.Sprintf("no major version in %s", cand.pkg.Version)
		case err != nil:
			firstErr = err
			chosen.note = fmt.Sprintf("%q cannot be installed here: %s", major, err)
		case samePackage(step, cand.pkg):
			return chosenVersion{version: major}
		default:
			chosen.note = fmt.Sprintf("%q would install %s", major, packageName(step))
		}
	}
	for _, kind := range []catalog.RequestKind{catalog.RequestLatest, catalog.RequestSystem} {
		step, err := c.Resolve(t.ID, catalog.Request{Kind: kind}, target)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if samePackage(step, cand.pkg) {
			chosen.version = requestName(kind)
			return chosen
		}
	}
	chosen.note = ""
	chosen.reason = fmt.Sprintf("no version of %s installs %s on this machine", t.ID, cand.pkg.Name)
	// The first error is the most specific one: the major asked for.
	if firstErr != nil {
		chosen.reason += ": " + firstErr.Error()
	}
	return chosen
}

// samePackage reports whether step installs pkg.
func samePackage(step catalog.Step, pkg Package) bool {
	return step.Package == pkg.Name && step.Cask == pkg.Cask
}

// packageName names the package of step, with "cask " before a cask.
func packageName(step catalog.Step) string {
	if step.Cask {
		return "cask " + step.Package
	}
	return step.Package
}

func requestName(k catalog.RequestKind) string {
	if k == catalog.RequestSystem {
		return manifest.Version{Kind: manifest.VersionSystem}.String()
	}
	return manifest.Version{Kind: manifest.VersionLatest}.String()
}

// leadingMajor is the major of an upstream version: its leading number,
// followed by the end or a component boundary.
var leadingMajor = regexp.MustCompile(`^([0-9]+)(?:$|[.\-~+_])`)

// brewRevision is the revision brew appends to the version of a formula
// rebuilt without a new upstream version, such as "_1" in "16.4_1".
var brewRevision = regexp.MustCompile(`_[0-9]+$`)

// majorOf returns the major of the installed version v for manager, the
// same version check compares: without the Debian or RPM epoch and
// revision, or the brew revision. It is empty when v has no numeric major
// that valise.toml accepts, such as "016" or "9a".
func majorOf(v string, manager platform.ManagerName) string {
	var upstream string
	switch manager {
	case platform.ManagerAPT:
		parsed, err := debversion.Parse(v)
		if err != nil {
			return ""
		}
		upstream = parsed.Upstream
	case platform.ManagerDNF, platform.ManagerPacman:
		parsed, err := evr.Parse(v)
		if err != nil {
			return ""
		}
		upstream = parsed.Version
	case platform.ManagerBrew:
		upstream = brewRevision.ReplaceAllString(v, "")
	default:
		return ""
	}
	m := leadingMajor.FindStringSubmatch(upstream)
	if m == nil {
		return ""
	}
	if prefix, err := manifest.ParseVersion(m[1]); err != nil || prefix.Kind != manifest.VersionPrefix {
		return ""
	}
	return m[1]
}
