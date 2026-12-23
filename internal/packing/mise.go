package packing

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/misecfg"
)

// This file holds what pack does with the [mise] section: reading the
// global mise configuration and checking its tools.

// MiseToolID is the catalog tool that installs mise itself, which pack
// adds to [tools] when it writes [mise] and mise was not captured from the
// package manager.
const MiseToolID = "mise"

// MaxMiseConfigSize is the largest global mise configuration file pack
// reads, in bytes.
const MaxMiseConfigSize = 1 << 20

// ErrMiseConfigTooLarge is the error of a global mise configuration file
// larger than MaxMiseConfigSize.
var ErrMiseConfigTooLarge = fmt.Errorf("larger than %d bytes", MaxMiseConfigSize)

// miseLimit is the size limit of the files of mise pack and check read.
var miseLimit = sizeLimit{max: MaxMiseConfigSize, tooLarge: ErrMiseConfigTooLarge}

// noteMise is the section of the notes about [mise].
const noteMise = "mise"

// MiseConfig is what ReadMiseConfig read from the global mise
// configuration file.
type MiseConfig struct {
	// File is the path of the file as the review shows it (~/ for the
	// home directory), or empty when it is not known.
	File string
	// Tools are the entries of its [tools] table, as misecfg.ParseTools
	// returns them, unchecked.
	Tools []misecfg.Tool
}

// MiseTool is a tool pack writes to [mise].
type MiseTool struct {
	Name    string
	Version string
	// Note says what of the entry of the mise configuration was left
	// out, such as the versions after the first one, or is empty.
	Note string
}

// MiseUncaptured is an entry of the mise configuration that pack does not
// write, and why. Name is as read: it is escaped when shown.
type MiseUncaptured struct {
	Name   string
	Reason string
}

// ReadMiseConfig reads the [tools] of the global mise configuration file
// of the user, found as mise finds it (misecfg.GlobalConfigPath, from
// getenv and home): only that file, not config.local.toml, the system
// configuration or the project files. fsys is the file system rooted at
// "/", such as os.DirFS("/"); nil reads nothing. It runs no program and
// never fails: a file that does not exist gives nothing, and one that
// cannot be read or is not valid TOML gives a note. A symbolic link is
// followed, but only to a regular file of at most MaxMiseConfigSize bytes.
func ReadMiseConfig(fsys fs.FS, home string, getenv func(string) string) (MiseConfig, []Note) {
	if fsys == nil {
		return MiseConfig{}, nil
	}
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	file := misecfg.GlobalConfigPath(getenv, home)
	if file == "" {
		return MiseConfig{}, []Note{{noteMise, "$HOME is not an absolute path, so the global mise config is not read"}}
	}
	r := reader{fsys: fsys, home: path.Clean(home)}
	cfg := MiseConfig{File: r.shown(file)}
	data, found, err := readRegular(fsys, file, miseLimit)
	if err != nil {
		return cfg, []Note{{noteMise, fmt.Sprintf("%s: %s; [mise] not captured", cfg.File, err)}}
	}
	if !found {
		return MiseConfig{}, nil
	}
	tools, err := misecfg.ParseTools(data)
	if err != nil {
		reason := err.Error()
		if secretReason(reason) != "" || !utf8.ValidString(reason) {
			// The message of the parser quotes the file; never show a
			// secret of it.
			reason = "parse mise config: not valid TOML"
		}
		return cfg, []Note{{noteMise, fmt.Sprintf("%s: %s; [mise] not captured", cfg.File, reason)}}
	}
	cfg.Tools = tools
	return cfg, nil
}

// checkMise returns the tools of cfg that pack writes to [mise], sorted by
// name, and those it does not, with the reason: an explicit backend, a
// name or version [mise] does not accept, an entry without a version
// string, a value that looks like a secret.
func checkMise(cfg MiseConfig) (tools []MiseTool, uncaptured []MiseUncaptured) {
	for _, t := range cfg.Tools {
		reason := ""
		switch {
		case !utf8.ValidString(t.Name) || !utf8.ValidString(t.Version):
			reason = "not valid UTF-8"
		case manifest.CheckMiseTool(t.Name) != nil:
			reason = manifest.CheckMiseTool(t.Name).Error()
		case t.Problem != "":
			reason = t.Problem
		case manifest.CheckMiseVersion(t.Version) != nil:
			reason = manifest.CheckMiseVersion(t.Version).Error()
		case secretReason(t.Name) != "":
			reason = secretReason(t.Name)
		case secretReason(t.Version) != "":
			reason = secretReason(t.Version)
		}
		if reason != "" {
			uncaptured = append(uncaptured, MiseUncaptured{Name: t.Name, Reason: reason})
			continue
		}
		tools = append(tools, MiseTool{Name: t.Name, Version: t.Version, Note: t.Note})
	}
	return tools, uncaptured
}

// miseDuplicateNotes returns a note for each tool of mise that is also a
// tool of tools: both [tools] and [mise] would install it.
func miseDuplicateNotes(mise []MiseTool, tools []Tool) []Note {
	var notes []Note
	for _, m := range mise {
		i := slices.IndexFunc(tools, func(t Tool) bool { return t.ID == m.Name })
		if i < 0 {
			continue
		}
		notes = append(notes, Note{noteMise, fmt.Sprintf(
			"%s is also captured in [tools] from %s; it would be installed twice: leave one of them out",
			m.Name, tools[i].Package.Name)})
	}
	return notes
}

// WithoutMise returns r without the [mise] tools of names, which are then
// not written. r is not modified.
func (r Result) WithoutMise(names ...string) Result {
	r.Mise = slices.DeleteFunc(slices.Clone(r.Mise), func(t MiseTool) bool { return slices.Contains(names, t.Name) })
	return r
}

// MiseAdded reports whether pack adds mise = "latest" to [tools]: it
// writes [mise], and mise was neither captured from the package manager
// nor left out with --exclude or the review.
func (r Result) MiseAdded() bool {
	return len(r.Mise) > 0 && !r.ExcludeMiseTool && !slices.Contains(r.Excluded, MiseToolID) &&
		!slices.ContainsFunc(r.Tools, func(t Tool) bool { return t.ID == MiseToolID })
}

// miseManifest returns the [mise] section of tools, or nil when there is
// none.
func miseManifest(tools []MiseTool) *manifest.Mise {
	if len(tools) == 0 {
		return nil
	}
	m := &manifest.Mise{Tools: make(map[string]string, len(tools))}
	for _, t := range tools {
		m.Tools[t.Name] = t.Version
	}
	return m
}

// MiseFiles reads the files of mise from FS, the file system rooted at
// "/", with the policy of ReadMiseConfig: a file is read only when it is
// a regular file (a symbolic link is followed to one) of at most
// MaxMiseConfigSize bytes, and a directory only for the names of its
// entries. It implements machinecheck.MiseFiles for check.
type MiseFiles struct {
	FS fs.FS
}

// ReadFile returns the content of the regular file at the absolute path
// file; found is false when it does not exist.
func (m MiseFiles) ReadFile(file string) (data []byte, found bool, err error) {
	if !path.IsAbs(file) {
		return nil, false, fmt.Errorf("%s is not an absolute path", file)
	}
	return readRegular(m.FS, path.Clean(file), miseLimit)
}

// ReadDirNames returns the names of the entries of the directory at the
// absolute path dir, sorted; found is false when it does not exist.
func (m MiseFiles) ReadDirNames(dir string) (names []string, found bool, err error) {
	if !path.IsAbs(dir) {
		return nil, false, fmt.Errorf("%s is not an absolute path", dir)
	}
	name := strings.TrimPrefix(path.Clean(dir), "/")
	if name == "" {
		name = "."
	}
	info, err := fs.Stat(m.FS, name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, false, nil
	case err != nil:
		return nil, false, cause(err)
	case !info.IsDir():
		return nil, false, errors.New("not a directory")
	}
	entries, err := fs.ReadDir(m.FS, name)
	if err != nil {
		return nil, false, cause(err)
	}
	names = make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names, true, nil
}
