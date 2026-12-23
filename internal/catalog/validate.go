package catalog

import (
	"fmt"
	"maps"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/valise-dev/valise-cli/internal/platform"
)

// Name formats. Package managers receive these names as command arguments,
// so they must never start with "-" (an option) and apt names must never end
// with "-" (apt-get install pkg- removes pkg).
var (
	// idPattern is the format of tool and repository ids.
	idPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	// aptNamePattern follows the Debian policy for package names.
	aptNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]*[a-z0-9+]$`)
	// brewNamePattern is the format of brew formulae, casks and services.
	brewNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9+._@-]*[a-z0-9]$`)
	// dnfNamePattern is the format of Fedora package names: no glob
	// characters, no "@" (a group), no "/" (a file) and no white space,
	// which dnf would read as something else than a name.
	// A name ending in ".rpm" is read as a package file: dnfNames rejects
	// it.
	dnfNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+._-]*$`)
	// pacmanNamePattern follows the Arch package guidelines: lowercase
	// letters, digits and @ . _ + -, not starting with "-" or ".". No "/"
	// (a repository prefix) and no leading "@", which valise never passes
	// to a package manager.
	pacmanNamePattern = regexp.MustCompile(`^[a-z0-9_+][a-z0-9@._+-]*$`)
	// commandPattern is the format of the program a tool puts in PATH: a
	// plain file name, never a path or an option.
	commandPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)
	// unitPattern is the format of systemd unit names.
	unitPattern        = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9@._:-]*$`)
	fingerprintPattern = regexp.MustCompile(`^[0-9A-F]{40}$`)
	codenamePattern    = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	// debTokenPattern is the format of suites and components.
	debTokenPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
	// catalogVersionPattern is the format of the catalog release.
	catalogVersionPattern = regexp.MustCompile(`^[0-9]{4}\.[0-9]{1,2}\.[0-9]+$`)
	// variablePattern finds template variables such as {major}.
	variablePattern = regexp.MustCompile(`\{[^{}]*\}`)
)

const (
	// maxTextLen is the maximum length of names and descriptions, in
	// characters.
	maxTextLen = 80
	// maxNoteLen is the maximum length of the notes and reasons of the
	// [dnf] and [pacman] sections, in characters.
	maxNoteLen = 200
	// maxCommandLen is the maximum length of a command name, in bytes.
	maxCommandLen  = 64
	idRule         = "use lowercase letters and digits separated by single hyphens"
	commandRule    = "use a program name of letters, digits and . _ + -, starting with a letter or digit, without a path"
	aptNameRule    = "use lowercase letters, digits and + . -, starting with a letter or digit and ending with a letter, digit or +"
	brewNameRule   = "use lowercase letters, digits and + . _ @ -, starting and ending with a letter or digit"
	dnfNameRule    = "use letters, digits and + . _ -, starting with a letter or digit and not ending in .rpm"
	pacmanNameRule = "use lowercase letters, digits and @ . _ + -, not starting with - . or @"
)

var (
	categories = []Category{
		CategoryRuntime, CategoryDatabase, CategoryEditor, CategoryContainer, CategoryVCS,
		CategoryShell, CategoryUtility, CategoryBuild, CategoryWebServer,
	}
	operatingSystems = []string{platform.OSLinux, platform.OSDarwin}
	architectures    = []string{"amd64", "arm64", "armhf", "i386"}
	// variableSamples gives each template variable a value used to check the
	// format of a templated field.
	variableSamples = map[string]string{MajorVar: "16", CodenameVar: "trixie", DistroVar: "debian"}
)

// ToolFile is a tool decoded from a catalog file, such as
// "tools/node.toml".
type ToolFile struct {
	File string
	Tool Tool
}

// RepoFile is a repository decoded from a catalog file, such as
// "repos/pgdg.toml".
type RepoFile struct {
	File string
	Repo Repo
}

// EnvFile is an environment package decoded from a catalog file, such as
// "envs/node.toml".
type EnvFile struct {
	File string
	Env  Env
}

// Files is the decoded content of a catalog.
type Files struct {
	// VersionFile is the file that declared Version; empty when it could
	// not be decoded, which skips the version check.
	VersionFile string
	Version     string
	Repos       []RepoFile
	Tools       []ToolFile
	Envs        []EnvFile
	// MiseNamesFile is the file of the curated list of mise registry
	// short names; empty when the catalog has none, which skips its
	// check.
	MiseNamesFile string
	MiseNames     []MiseNameLine
}

// Build validates the decoded catalog files and returns the catalog, or
// every problem found (and a nil catalog). Each tool, repository and
// environment package must declare the id of its file name; one that does
// not is reported and left out, so that references to it fail too.
// Repositories are validated first, then the tools that use them, then the
// environment packages that suggest the tools, then the curated list of
// mise registry short names.
func Build(f Files) (*Catalog, Problems) {
	var problems Problems
	c := &Catalog{Version: f.Version, Tools: map[string]Tool{}, Repos: map[string]Repo{}, Envs: map[string]Env{}}
	if f.VersionFile != "" {
		problems = append(problems, validateCatalogVersion(f.VersionFile, f.Version)...)
	}
	for _, rf := range f.Repos {
		stem := fileStem(rf.File)
		problems = append(problems, validateRepo(rf.File, stem, rf.Repo)...)
		if rf.Repo.ID == stem {
			c.Repos[stem] = rf.Repo
		}
	}
	for _, tf := range f.Tools {
		stem := fileStem(tf.File)
		problems = append(problems, validateTool(tf.File, stem, tf.Tool, c.Repos)...)
		if tf.Tool.ID == stem {
			c.Tools[stem] = tf.Tool
		}
	}
	for _, ef := range f.Envs {
		stem := fileStem(ef.File)
		problems = append(problems, validateEnv(ef.File, stem, ef.Env, c.Tools)...)
		if ef.Env.ID == stem {
			c.Envs[stem] = ef.Env
		}
	}
	if f.MiseNamesFile != "" {
		problems = append(problems, validateMiseNames(f.MiseNamesFile, f.MiseNames)...)
		for _, e := range f.MiseNames {
			c.MiseRegistry = append(c.MiseRegistry, e.MiseName)
		}
	}
	if len(problems) > 0 {
		return nil, problems
	}
	return c, nil
}

// fileStem returns the file name without directory and extension.
func fileStem(file string) string {
	base := path.Base(file)
	return strings.TrimSuffix(base, path.Ext(base))
}

// validator collects the problems of one file.
type validator struct {
	file     string
	problems Problems
}

func (v *validator) errorf(path, format string, args ...any) {
	v.problems = append(v.problems, Problem{File: v.file, Path: path, Message: fmt.Sprintf(format, args...)})
}

// validateCatalogVersion checks the release in catalog.toml.
func validateCatalogVersion(file, version string) Problems {
	v := &validator{file: file}
	switch {
	case version == "":
		v.errorf("version", "is required")
	case !catalogVersionPattern.MatchString(version):
		v.errorf("version", "invalid version %q; use YEAR.MONTH.PATCH such as \"2026.11.0\"", version)
	}
	return v.problems
}

// validateTool checks a tool read from file, whose name without extension is
// stem. repos holds the repositories of the catalog, to check references.
func validateTool(file, stem string, t Tool, repos map[string]Repo) Problems {
	v := &validator{file: file}
	v.id("tool.id", t.ID, stem)
	v.text("tool.name", t.Name)
	v.text("tool.description", t.Description)
	v.homepage("tool.homepage", t.Homepage)
	if t.Category == "" {
		v.errorf("tool.category", "is required")
	} else {
		oneOf(v, "tool.category", t.Category, categories...)
	}
	if t.Command != "" {
		v.command("tool.command", t.Command)
	}
	v.versions(t)
	if t.Service != nil {
		v.service(t)
	}
	if t.APT == nil && t.DNF == nil && t.Pacman == nil && t.Brew == nil {
		v.errorf("", "missing sections [apt], [dnf], [pacman] and [brew]; declare at least one")
	}
	if t.APT != nil {
		v.apt(*t.APT, repos)
	}
	if t.DNF != nil {
		v.native("dnf", *t.DNF, t.Service != nil, dnfNames{}, dnfNameRule)
	}
	if t.Pacman != nil {
		v.native("pacman", *t.Pacman, t.Service != nil, pacmanNamePattern, pacmanNameRule)
	}
	if t.Brew != nil {
		v.brew(*t.Brew)
	}
	return v.problems
}

func (v *validator) versions(t Tool) {
	vs := t.Versions
	oneOf(v, "versions.default", vs.Default, DefaultLatest, DefaultSystem)
	aptVersioned := t.APT != nil && t.APT.Versioned != ""
	brewVersioned := t.Brew != nil && t.Brew.Versioned != ""
	// dnf and pacman check a version without a versioned package, so
	// they do not need one.
	nativeSection := t.DNF != nil || t.Pacman != nil
	if vs.Majors && !aptVersioned && !brewVersioned && !nativeSection {
		v.errorf("versions.majors", "requires apt.versioned, brew.versioned, or a [dnf] or [pacman] section")
	}
	if vs.LTS == "" {
		return
	}
	if !majorPattern.MatchString(vs.LTS) {
		v.errorf("versions.lts", "invalid value %q; use a major version such as \"22\"", vs.LTS)
	}
	if t.APT != nil && !aptVersioned {
		v.errorf("versions.lts", "requires apt.versioned")
	}
	if t.Brew != nil && !brewVersioned {
		v.errorf("versions.lts", "requires brew.versioned")
	}
}

// command checks the name of the program a tool puts in PATH.
func (v *validator) command(path, s string) {
	if len(s) > maxCommandLen {
		v.errorf(path, "must be at most %d characters long, got %d", maxCommandLen, len(s))
		return
	}
	if !commandPattern.MatchString(s) {
		v.errorf(path, "invalid command %q; %s", s, commandRule)
	}
}

func (v *validator) service(t Tool) {
	s := *t.Service
	nativeUnit := (t.DNF != nil && t.DNF.Service != "") || (t.Pacman != nil && t.Pacman.Service != "")
	if s.Systemd == "" && s.Brew == "" && !nativeUnit {
		v.errorf("service", "set systemd, brew or both, or the service of [dnf] or [pacman]")
	}
	if s.Systemd != "" && !unitPattern.MatchString(s.Systemd) {
		v.errorf("service.systemd", "invalid unit name %q; use letters, digits and @ . _ : -, starting with a letter or digit", s.Systemd)
	}
	if s.Brew == "" || s.Brew == FormulaVar {
		return
	}
	if strings.ContainsAny(s.Brew, "{}") {
		v.errorf("service.brew", "invalid value %q; use a fixed name or exactly %s", s.Brew, FormulaVar)
		return
	}
	v.name("service.brew", s.Brew, s.Brew, brewNamePattern, brewNameRule)
}

func (v *validator) apt(a APTPackage, repos map[string]Repo) {
	v.required("apt.package", a.Package, aptNamePattern, aptNameRule)
	oneOf(v, "apt.latest", a.Latest, LatestFromDistro, LatestFromRepo)
	if a.Latest == LatestFromRepo && a.Repo == "" {
		v.errorf("apt.latest", `"repo" requires apt.repo`)
	}
	switch {
	case a.Distro == "":
	case a.Latest != LatestFromRepo:
		v.errorf("apt.distro", `only applies when apt.latest is "repo"; otherwise apt.package already comes from the distribution`)
	default:
		v.name("apt.distro", a.Distro, a.Distro, aptNamePattern, aptNameRule)
	}
	// The name must carry {major} unless the repository selects the major;
	// with an unknown repository that cannot be decided, so it is not
	// reported twice.
	requireMajor := true
	if a.Repo != "" {
		repo, ok := repos[a.Repo]
		switch {
		case !ok:
			requireMajor = false
			msg := fmt.Sprintf("unknown repository %q; add repos/%s.toml", a.Repo, a.Repo)
			if len(repos) > 0 {
				msg += " or use one of: " + strings.Join(slices.Sorted(maps.Keys(repos)), ", ")
			}
			v.errorf("apt.repo", "%s", msg)
		case repo.MajorSpecific():
			requireMajor = false
			if a.Latest == LatestFromRepo {
				v.errorf("apt.latest", `"repo" needs a repository that is not split by major; %q selects the major version in its URIs`, a.Repo)
			}
			if a.Versioned == "" {
				v.errorf("apt.versioned", "is required: repository %q selects the major version in its URIs", a.Repo)
			}
		}
	}
	if a.Versioned != "" {
		v.versioned("apt.versioned", a.Versioned, requireMajor, aptNamePattern, aptNameRule)
	}
	v.platforms("apt.platforms", a.Platforms)
}

func (v *validator) brew(b BrewPackage) {
	v.required("brew.formula", b.Formula, brewNamePattern, brewNameRule)
	if b.Versioned != "" {
		v.versioned("brew.versioned", b.Versioned, true, brewNamePattern, brewNameRule)
	}
	v.platforms("brew.platforms", b.Platforms)
	if b.Cask && !slices.Equal(b.Platforms, []string{platform.OSDarwin}) {
		v.errorf("brew.cask", `casks are macOS only; set brew.platforms = ["darwin"]`)
	}
}

// native checks the [dnf] or [pacman] section, named section. hasService
// is true when the tool has a [service] section, which a unit needs.
func (v *validator) native(section string, n NativePackage, hasService bool, pattern nameMatcher, rule string) {
	v.required(section+".package", n.Package, pattern, rule)
	if n.Versioned != "" {
		v.versioned(section+".versioned", n.Versioned, true, pattern, rule)
	}
	if n.Note != "" {
		v.textUpTo(section+".note", n.Note, maxNoteLen)
	}
	if n.NoServiceReason != "" {
		switch {
		case !hasService:
			v.errorf(section+".no_service_reason", "requires a [service] section")
		case n.Service != "":
			v.errorf(section+".no_service_reason", "must not be set with %s.service", section)
		default:
			v.textUpTo(section+".no_service_reason", n.NoServiceReason, maxNoteLen)
		}
	}
	if n.Service == "" {
		return
	}
	switch {
	case !hasService:
		v.errorf(section+".service", "requires a [service] section")
	case !unitPattern.MatchString(n.Service):
		v.errorf(section+".service", "invalid unit name %q; use letters, digits and @ . _ : -, starting with a letter or digit", n.Service)
	}
}

// versioned checks a versioned package template. requireMajor is false only
// when the repository selects the major, so the package name may have none.
// The name format is checked with {major} replaced by a sample.
func (v *validator) versioned(path, s string, requireMajor bool, pattern nameMatcher, rule string) {
	if requireMajor && !strings.Contains(s, MajorVar) {
		v.errorf(path, "must contain %s", MajorVar)
		return
	}
	if expanded, ok := v.template(path, s, MajorVar); ok {
		v.name(path, s, expanded, pattern, rule)
	}
}

func (v *validator) required(path, s string, pattern nameMatcher, rule string) {
	if s == "" {
		v.errorf(path, "is required")
		return
	}
	v.name(path, s, s, pattern, rule)
}

// name checks a package, formula or service name; expanded is s with its
// template variables replaced by sample values.
func (v *validator) name(path, s, expanded string, pattern nameMatcher, rule string) {
	if !pattern.MatchString(expanded) {
		v.errorf(path, "invalid name %q; %s", s, rule)
	}
}

// nameMatcher checks the format of a package name; *regexp.Regexp is one.
type nameMatcher interface {
	MatchString(s string) bool
}

// dnfNames matches dnfNamePattern, except names ending in ".rpm" in any
// case, which dnf reads as a package file to install.
type dnfNames struct{}

func (dnfNames) MatchString(s string) bool {
	return dnfNamePattern.MatchString(s) && !strings.HasSuffix(strings.ToLower(s), ".rpm")
}

// template checks that s only uses the allowed template variables and
// returns it with them replaced by sample values. Braces left after the
// replacement (such as in {{major}}) are an error.
func (v *validator) template(path, s string, allowed ...string) (string, bool) {
	ok := true
	for _, name := range variablePattern.FindAllString(s, -1) {
		if !slices.Contains(allowed, name) {
			if len(allowed) == 0 {
				v.errorf(path, "unknown variable %s; variables are not allowed here", name)
			} else {
				v.errorf(path, "unknown variable %s; use %s", name, strings.Join(allowed, " or "))
			}
			ok = false
		}
	}
	if !ok {
		return "", false
	}
	for _, name := range allowed {
		s = strings.ReplaceAll(s, name, variableSamples[name])
	}
	if strings.ContainsAny(s, "{}") {
		v.errorf(path, "unexpected brace; write variables as {name}")
		return "", false
	}
	return s, true
}

func (v *validator) platforms(path string, list []string) {
	if list == nil {
		return
	}
	if len(list) == 0 {
		v.errorf(path, "must not be empty; remove it to allow every platform")
	}
	v.items(path, list, func(p, os string) { oneOf(v, p, os, operatingSystems...) })
}

// items checks each item of list and reports duplicates.
func (v *validator) items(path string, list []string, check func(path, item string)) {
	for i, item := range list {
		p := index(path, i)
		if slices.Index(list, item) < i {
			v.errorf(p, "duplicate value %q", item)
			continue
		}
		check(p, item)
	}
}

func (v *validator) id(path, id, stem string) {
	switch {
	case id == "":
		v.errorf(path, "is required")
	case !idPattern.MatchString(id):
		v.errorf(path, "invalid id %q; %s", id, idRule)
	case id != stem:
		v.errorf(path, "must match the file name %q, got %q", stem, id)
	}
}

func (v *validator) text(path, s string) {
	v.textUpTo(path, s, maxTextLen)
}

// textUpTo checks a required plain text of at most limit characters.
func (v *validator) textUpTo(path, s string, limit int) {
	switch n := utf8.RuneCountInString(s); {
	case n == 0:
		v.errorf(path, "is required")
	case n > limit:
		v.errorf(path, "must be at most %d characters long, got %d", limit, n)
	case strings.ContainsFunc(s, unicode.IsControl):
		v.errorf(path, "must not contain control characters")
	}
}

func (v *validator) homepage(path, s string) {
	if s == "" {
		return
	}
	if expanded, ok := v.template(path, s); ok {
		v.httpsURL(path, s, expanded)
	}
}

// httpsURL checks that expanded (s with its template variables replaced) is
// an https URL with a host and without credentials, query or fragment.
func (v *validator) httpsURL(path, s, expanded string) {
	u, err := url.Parse(expanded)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		strings.ContainsFunc(expanded, unicode.IsSpace) {
		v.errorf(path, "invalid URL %q; use an https:// URL without credentials, query or fragment", s)
	}
}

// validateRepo checks a repository read from file, whose name without
// extension is stem.
func validateRepo(file, stem string, r Repo) Problems {
	v := &validator{file: file}
	v.id("repo.id", r.ID, stem)
	v.text("repo.name", r.Name)
	v.homepage("repo.homepage", r.Homepage)

	if r.Key.URL == "" {
		v.errorf("key.url", "is required")
	} else if expanded, ok := v.template("key.url", r.Key.URL); ok {
		v.httpsURL("key.url", r.Key.URL, expanded)
	}
	switch {
	case r.Key.Fingerprint == "":
		v.errorf("key.fingerprint", "is required")
	case !fingerprintPattern.MatchString(r.Key.Fingerprint):
		v.errorf("key.fingerprint", "invalid fingerprint %q; use the full 40 uppercase hexadecimal digits, without spaces", r.Key.Fingerprint)
	}
	v.source(r)
	return v.problems
}

func (v *validator) source(r Repo) {
	s := r.Source
	if len(s.URIs) == 0 {
		v.errorf("source.uris", "must not be empty")
	}
	v.items("source.uris", s.URIs, func(p, u string) {
		if expanded, ok := v.template(p, u, MajorVar, DistroVar); ok {
			v.httpsURL(p, u, expanded)
		}
	})
	if s.Suite == "" {
		v.errorf("source.suite", "is required")
	} else if expanded, ok := v.template("source.suite", s.Suite, CodenameVar); ok && !debTokenPattern.MatchString(expanded) {
		v.errorf("source.suite", "invalid suite %q; use lowercase letters, digits and . _ -", s.Suite)
	}
	v.nonEmpty("source.components", s.Components, func(p, c string) {
		if !debTokenPattern.MatchString(c) {
			v.errorf(p, "invalid component %q; use lowercase letters, digits and . _ -", c)
		}
	})
	v.nonEmpty("source.architectures", s.Architectures, func(p, a string) {
		oneOf(v, p, a, architectures...)
	})
	v.codenames(r)
}

// nonEmpty checks that list is not empty, then checks each item.
func (v *validator) nonEmpty(path string, list []string, check func(path, item string)) {
	if len(list) == 0 {
		v.errorf(path, "must not be empty")
	}
	v.items(path, list, check)
}

func (v *validator) codenames(r Repo) {
	s := r.Source
	if len(s.Codenames) == 0 && r.dependsOnCodename() {
		v.errorf("source.codenames", "is required when the suite uses %s or the URIs use %s", CodenameVar, DistroVar)
	}
	usesDistro := slices.ContainsFunc(s.URIs, func(u string) bool { return strings.Contains(u, DistroVar) })
	v.items("source.codenames", s.Codenames, func(p, c string) {
		switch _, known := distroOfCodename[c]; {
		case !codenamePattern.MatchString(c):
			v.errorf(p, "invalid codename %q; use lowercase letters, digits and -", c)
		case usesDistro && !known:
			v.errorf(p, "unknown codename %q for %s; use %s", c, DistroVar, strings.Join(slices.Sorted(maps.Keys(distroOfCodename)), ", "))
		}
	})
}

// validateEnv checks an environment package read from file, whose name
// without extension is stem. tools holds the tools of the catalog, to check
// the items.
func validateEnv(file, stem string, e Env, tools map[string]Tool) Problems {
	v := &validator{file: file}
	v.id("env.id", e.ID, stem)
	v.text("env.title", e.Title)
	v.text("env.description", e.Description)
	if len(e.Groups) == 0 {
		v.errorf("", "missing section [[group]]; declare at least one")
	}
	for i, g := range e.Groups {
		p := index("group", i)
		v.text(p+".name", g.Name)
		if g.Name != "" && slices.ContainsFunc(e.Groups[:i], func(prev Group) bool { return prev.Name == g.Name }) {
			v.errorf(p+".name", "duplicate value %q", g.Name)
		}
		v.group(p, g, tools)
	}
	return v.problems
}

// group checks the choice and the items of the group at path.
func (v *validator) group(path string, g Group, tools map[string]Tool) {
	if g.Pick == "" {
		v.errorf(path+".pick", "is required")
	} else {
		oneOf(v, path+".pick", g.Pick, PickOne, PickAny)
	}
	itemsPath := path + ".items"
	if len(g.Items) == 0 {
		v.errorf(itemsPath, "must not be empty")
		return
	}
	defaults := 0
	for i, item := range g.Items {
		if item.Default {
			defaults++
		}
		v.envItem(index(itemsPath, i), item, g.Items[:i], tools)
	}
	if g.Pick == PickOne && defaults != 1 {
		v.errorf(itemsPath, "pick %q needs exactly one item with default = true, got %d", PickOne, defaults)
	}
}

// envItem checks the item at path; previous are the items before it in its
// group.
func (v *validator) envItem(path string, item EnvItem, previous []EnvItem, tools map[string]Tool) {
	idPath := path + ".id"
	switch _, known := tools[item.ID]; {
	case item.ID == "":
		v.errorf(idPath, "is required")
	case !idPattern.MatchString(item.ID):
		v.errorf(idPath, "invalid id %q; %s", item.ID, idRule)
	case slices.ContainsFunc(previous, func(p EnvItem) bool { return p.ID == item.ID }):
		v.errorf(idPath, "duplicate value %q", item.ID)
	case !known:
		v.errorf(idPath, "unknown tool %q; add tools/%s.toml", item.ID, item.ID)
	}
	if item.Note != "" {
		v.text(path+".note", item.Note)
	}
}

// oneOf checks that value is one of the allowed values.
func oneOf[T ~string](v *validator, path string, value T, allowed ...T) {
	if slices.Contains(allowed, value) {
		return
	}
	quoted := make([]string, len(allowed))
	for i, a := range allowed {
		quoted[i] = fmt.Sprintf("%q", string(a))
	}
	last := len(quoted) - 1
	choices := quoted[last]
	if last > 0 {
		choices = strings.Join(quoted[:last], ", ") + " or " + quoted[last]
	}
	v.errorf(path, "invalid value %q; use %s", string(value), choices)
}

// index returns the path of element i of the list at path.
func index(path string, i int) string {
	return fmt.Sprintf("%s[%d]", path, i)
}
