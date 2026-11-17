// Package catalogfile reads the tool catalog files (catalog.toml,
// tools/*.toml, repos/*.toml) from an fs.FS with go-toml v2 and hands them to
// catalog.Build for validation.
//
// Decoding is strict: unknown keys are errors. Problems are reported as
// catalog.Problems in the form "file: key: message", grouped by file in the
// order catalog.toml, repos, tools.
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
	tomlExt     = ".toml"
)

// Load reads and validates the catalog in fsys. Other files and directories,
// such as envs/, are ignored.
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

// fileRank orders problems: catalog.toml, then repos, then tools.
func fileRank(file string) int {
	switch {
	case file == versionFile:
		return 0
	case strings.HasPrefix(file, reposDir):
		return 1
	default:
		return 2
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
	Brew     *brewDTO     `toml:"brew"`
}

type toolDTO struct {
	ID          string `toml:"id"`
	Name        string `toml:"name"`
	Description string `toml:"description"`
	Homepage    string `toml:"homepage"`
	Category    string `toml:"category"`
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
	Versioned string   `toml:"versioned"`
	Repo      string   `toml:"repo"`
	Platforms []string `toml:"platforms"`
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
			Package: d.APT.Package, Latest: latest, Versioned: d.APT.Versioned,
			Repo: d.APT.Repo, Platforms: d.APT.Platforms,
		}
	}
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
