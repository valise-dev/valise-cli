// Package catalogfile reads the tool catalog files (catalog.toml,
// repos/*.toml, tools/*.toml, envs/*.toml) from an fs.FS with go-toml v2,
// and the plain-text list mise-names.txt, and hands them to catalog.Build
// for validation.
//
// Decoding is strict: unknown keys are errors. Problems are reported as
// catalog.Problems in the form "file: key: message", grouped by file in the
// order catalog.toml, repos, tools, envs, mise-names.txt.
package catalogfile

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	toml "github.com/pelletier/go-toml/v2"

	"github.com/valise-dev/valise-cli/internal/catalog"
)

// Catalog layout inside the fs.FS given to Load.
const (
	versionFile = "catalog.toml"
	reposDir    = "repos"
	toolsDir    = "tools"
	envsDir     = "envs"
	tomlExt     = ".toml"
	// miseNamesFile is the curated list of mise registry short names; it
	// is optional.
	miseNamesFile = "mise-names.txt"
)

// Load reads and validates the catalog in fsys: catalog.toml, the .toml
// files of repos/, tools/ and envs/ and, when present, mise-names.txt.
// Other files and directories are ignored.
//
// When anything is wrong the catalog is nil and the error is
// catalog.Problems with every problem found.
func Load(fsys fs.FS) (*catalog.Catalog, error) {
	l := &loader{fsys: fsys}
	var files catalog.Files

	var cf catalogFileDTO
	if l.decode(versionFile, &cf) {
		files.VersionFile, files.Version = versionFile, cf.Version
	}
	for _, file := range l.glob(reposDir) {
		if r, ok := l.repo(file); ok {
			files.Repos = append(files.Repos, catalog.RepoFile{File: file, Repo: r})
		}
	}
	for _, file := range l.glob(toolsDir) {
		if t, ok := l.tool(file); ok {
			files.Tools = append(files.Tools, catalog.ToolFile{File: file, Tool: t})
		}
	}
	for _, file := range l.glob(envsDir) {
		if e, ok := l.env(file); ok {
			files.Envs = append(files.Envs, catalog.EnvFile{File: file, Env: e})
		}
	}

	if entries, ok := l.miseNames(miseNamesFile); ok {
		files.MiseNamesFile, files.MiseNames = miseNamesFile, entries
	}

	c, problems := catalog.Build(files)
	problems = append(l.problems, problems...)
	if len(problems) > 0 {
		slices.SortStableFunc(problems, func(a, b catalog.Problem) int {
			if d := fileRank(a.File) - fileRank(b.File); d != 0 {
				return d
			}
			return strings.Compare(a.File, b.File)
		})
		return nil, problems
	}
	return c, nil
}

// fileRank orders problems: catalog.toml, then repos, then tools, then
// envs, then mise-names.txt.
func fileRank(file string) int {
	switch {
	case file == versionFile:
		return 0
	case strings.HasPrefix(file, reposDir):
		return 1
	case strings.HasPrefix(file, toolsDir):
		return 2
	case file == miseNamesFile:
		return 4
	default:
		return 3
	}
}

// loader holds the decoding problems of one Load call.
type loader struct {
	fsys     fs.FS
	problems catalog.Problems
}

func (l *loader) add(file, path, msg string) {
	l.problems = append(l.problems, catalog.Problem{File: file, Path: path, Message: msg})
}

// glob returns the .toml files of dir, sorted, and reports a problem when
// there is none.
func (l *loader) glob(dir string) []string {
	files, err := fs.Glob(l.fsys, dir+"/*"+tomlExt)
	if err == nil && len(files) == 0 {
		err = errors.New("no " + tomlExt + " files found")
	}
	if err != nil {
		l.add(dir, "", err.Error())
	}
	return files
}

// decode reads file into v, rejecting unknown keys. It returns false when
// the content could not be decoded; unknown keys are reported but the rest
// of the file is still usable.
func (l *loader) decode(file string, v any) bool {
	data, err := fs.ReadFile(l.fsys, file)
	if err != nil {
		l.add(file, "", "cannot read: "+err.Error())
		return false
	}
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	err = dec.Decode(v)

	var strict *toml.StrictMissingError
	var de *toml.DecodeError
	switch {
	case err == nil:
		return true
	case errors.As(err, &strict):
		// go-toml reports an unknown section once, at its first segment.
		for _, e := range strict.Errors {
			l.add(file, strings.Join(e.Key(), "."), "unknown key")
		}
		return true
	case errors.As(err, &de):
		line, col := de.Position()
		l.add(file, strings.Join(de.Key(), "."), fmt.Sprintf("line %d, column %d: %s", line, col, strings.TrimPrefix(de.Error(), "toml: ")))
	default:
		l.add(file, "", strings.TrimPrefix(err.Error(), "toml: "))
	}
	return false
}

// section reports a missing required section and returns whether it is
// present.
func (l *loader) section(file, name string, present bool) bool {
	if !present {
		l.add(file, "", "missing section ["+name+"]")
	}
	return present
}

func (l *loader) tool(file string) (catalog.Tool, bool) {
	var dto toolFileDTO
	if !l.decode(file, &dto) || !l.section(file, "tool", dto.Tool != nil) {
		return catalog.Tool{}, false
	}
	if c := dto.Tool.Command; c != nil && *c == "" {
		l.add(file, "tool.command", "must not be empty; remove it when the tool puts no single program in PATH")
	}
	return dto.toDomain(), true
}

func (l *loader) repo(file string) (catalog.Repo, bool) {
	var dto repoFileDTO
	if !l.decode(file, &dto) {
		return catalog.Repo{}, false
	}
	ok := l.section(file, "repo", dto.Repo != nil)
	ok = l.section(file, "key", dto.Key != nil) && ok
	ok = l.section(file, "source", dto.Source != nil) && ok
	if !ok {
		return catalog.Repo{}, false
	}
	return dto.toDomain(), true
}

func (l *loader) env(file string) (catalog.Env, bool) {
	var dto envFileDTO
	if !l.decode(file, &dto) || !l.section(file, "env", dto.Env != nil) {
		return catalog.Env{}, false
	}
	return dto.toDomain(), true
}

// miseNames reads the curated list of mise registry short names in file:
// one entry per line, the name and then the programs it puts in PATH
// (the name alone when there are none); "#" starts a comment. It returns
// false when the file does not exist or cannot be read.
func (l *loader) miseNames(file string) ([]catalog.MiseNameLine, bool) {
	data, err := fs.ReadFile(l.fsys, file)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, false
	case err != nil:
		l.add(file, "", "cannot read: "+err.Error())
		return nil, false
	}
	var entries []catalog.MiseNameLine
	for i, line := range strings.Split(string(data), "\n") {
		line, _, _ = strings.Cut(line, "#")
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		e := catalog.MiseNameLine{Line: i + 1, MiseName: catalog.MiseName{Name: fields[0], Commands: fields[1:]}}
		if len(e.Commands) == 0 {
			e.Commands = []string{e.Name}
		}
		entries = append(entries, e)
	}
	return entries, true
}

// The DTOs mirror the TOML layout of catalog files. Pointers to sections
// tell absent sections apart from empty ones; toDomain applies defaults.

type catalogFileDTO struct {
	Version string `toml:"version"`
}

type toolFileDTO struct {
	Tool     *toolDTO     `toml:"tool"`
	Versions *versionsDTO `toml:"versions"`
	Service  *serviceDTO  `toml:"service"`
	APT      *aptDTO      `toml:"apt"`
	DNF      *nativeDTO   `toml:"dnf"`
	Pacman   *nativeDTO   `toml:"pacman"`
	Brew     *brewDTO     `toml:"brew"`
}

type toolDTO struct {
	ID          string `toml:"id"`
	Name        string `toml:"name"`
	Description string `toml:"description"`
	Homepage    string `toml:"homepage"`
	Category    string `toml:"category"`
	// Command is a pointer so that command = "" is reported rather than
	// taken for no command.
	Command *string `toml:"command"`
}

type versionsDTO struct {
	Default string `toml:"default"`
	Majors  bool   `toml:"majors"`
	LTS     string `toml:"lts"`
}

type serviceDTO struct {
	Systemd string `toml:"systemd"`
	Brew    string `toml:"brew"`
}

type aptDTO struct {
	Package   string   `toml:"package"`
	Latest    string   `toml:"latest"`
	Distro    string   `toml:"distro"`
	Versioned string   `toml:"versioned"`
	Repo      string   `toml:"repo"`
	Platforms []string `toml:"platforms"`
}

// nativeDTO is the [dnf] or [pacman] section.
type nativeDTO struct {
	Package         string `toml:"package"`
	Versioned       string `toml:"versioned"`
	Service         string `toml:"service"`
	NoServiceReason string `toml:"no_service_reason"`
	Note            string `toml:"note"`
}

func (d *nativeDTO) toDomain() *catalog.NativePackage {
	if d == nil {
		return nil
	}
	return &catalog.NativePackage{
		Package: d.Package, Versioned: d.Versioned, Service: d.Service,
		NoServiceReason: d.NoServiceReason, Note: d.Note,
	}
}

type brewDTO struct {
	Formula   string   `toml:"formula"`
	Versioned string   `toml:"versioned"`
	Cask      bool     `toml:"cask"`
	Platforms []string `toml:"platforms"`
}

func (d toolFileDTO) toDomain() catalog.Tool {
	t := catalog.Tool{
		ID:          d.Tool.ID,
		Name:        d.Tool.Name,
		Description: d.Tool.Description,
		Homepage:    d.Tool.Homepage,
		Category:    catalog.Category(d.Tool.Category),
		Versions:    catalog.Versions{Default: catalog.DefaultLatest},
	}
	if d.Tool.Command != nil {
		t.Command = *d.Tool.Command
	}
	if d.Versions != nil {
		t.Versions.Majors = d.Versions.Majors
		t.Versions.LTS = d.Versions.LTS
		if d.Versions.Default != "" {
			t.Versions.Default = catalog.DefaultVersion(d.Versions.Default)
		}
	}
	if d.Service != nil {
		t.Service = &catalog.Service{Systemd: d.Service.Systemd, Brew: d.Service.Brew}
	}
	if d.APT != nil {
		latest := catalog.LatestFromDistro
		if d.APT.Latest != "" {
			latest = catalog.LatestSource(d.APT.Latest)
		}
		t.APT = &catalog.APTPackage{
			Package: d.APT.Package, Latest: latest, Distro: d.APT.Distro, Versioned: d.APT.Versioned,
			Repo: d.APT.Repo, Platforms: d.APT.Platforms,
		}
	}
	t.DNF, t.Pacman = d.DNF.toDomain(), d.Pacman.toDomain()
	if d.Brew != nil {
		t.Brew = &catalog.BrewPackage{
			Formula: d.Brew.Formula, Versioned: d.Brew.Versioned,
			Cask: d.Brew.Cask, Platforms: d.Brew.Platforms,
		}
	}
	return t
}

type repoFileDTO struct {
	Repo   *repoDTO   `toml:"repo"`
	Key    *keyDTO    `toml:"key"`
	Source *sourceDTO `toml:"source"`
}

type repoDTO struct {
	ID       string `toml:"id"`
	Name     string `toml:"name"`
	Homepage string `toml:"homepage"`
}

type keyDTO struct {
	URL         string `toml:"url"`
	Fingerprint string `toml:"fingerprint"`
}

type sourceDTO struct {
	URIs          []string `toml:"uris"`
	Suite         string   `toml:"suite"`
	Components    []string `toml:"components"`
	Architectures []string `toml:"architectures"`
	Codenames     []string `toml:"codenames"`
}

func (d repoFileDTO) toDomain() catalog.Repo {
	return catalog.Repo{
		ID:       d.Repo.ID,
		Name:     d.Repo.Name,
		Homepage: d.Repo.Homepage,
		Key:      catalog.RepoKey{URL: d.Key.URL, Fingerprint: d.Key.Fingerprint},
		Source: catalog.RepoSource{
			URIs:          d.Source.URIs,
			Suite:         d.Source.Suite,
			Components:    d.Source.Components,
			Architectures: d.Source.Architectures,
			Codenames:     d.Source.Codenames,
		},
	}
}

type envFileDTO struct {
	Env    *envDTO    `toml:"env"`
	Groups []groupDTO `toml:"group"`
}

type envDTO struct {
	ID          string `toml:"id"`
	Title       string `toml:"title"`
	Description string `toml:"description"`
}

type groupDTO struct {
	Name  string       `toml:"name"`
	Pick  string       `toml:"pick"`
	Items []envItemDTO `toml:"items"`
}

type envItemDTO struct {
	ID      string `toml:"id"`
	Default bool   `toml:"default"`
	Note    string `toml:"note"`
}

func (d envFileDTO) toDomain() catalog.Env {
	e := catalog.Env{ID: d.Env.ID, Title: d.Env.Title, Description: d.Env.Description}
	for _, g := range d.Groups {
		group := catalog.Group{Name: g.Name, Pick: catalog.Pick(g.Pick)}
		for _, item := range g.Items {
			group.Items = append(group.Items, catalog.EnvItem{ID: item.ID, Default: item.Default, Note: item.Note})
		}
		e.Groups = append(e.Groups, group)
	}
	return e
}
