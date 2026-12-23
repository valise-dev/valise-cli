package toolscan

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	toml "github.com/pelletier/go-toml/v2"
)

// This file holds the detectors of the other version managers: pyenv,
// rbenv, goenv, asdf, SDKMAN and rustup.

// versionFileManager is a manager with a root directory that holds a
// global "version" file and the installed versions in versions/: pyenv,
// rbenv and goenv.
type versionFileManager struct {
	source Source
	tool   string
	// rootEnv is the variable that moves the root, rootDir its default
	// under the home directory.
	rootEnv, rootDir string
}

var (
	pyenv = versionFileManager{SourcePyenv, "python", "PYENV_ROOT", ".pyenv"}
	rbenv = versionFileManager{SourceRbenv, "ruby", "RBENV_ROOT", ".rbenv"}
	goenv = versionFileManager{SourceGoenv, "go", "GOENV_ROOT", ".goenv"}
)

func (s scanner) pyenv() []Detection { return s.versionFile(pyenv) }
func (s scanner) rbenv() []Detection { return s.versionFile(rbenv) }
func (s scanner) goenv() []Detection { return s.versionFile(goenv) }

// versionFile detects the tool of m: the first version of its global
// version file, or else the newest of versions/.
func (s scanner) versionFile(m versionFileManager) []Detection {
	root := s.env.dir(m.rootEnv, m.rootDir)
	found, p := s.exists(root)
	if p != "" {
		return []Detection{problem(m.tool, m.source, root, p)}
	}
	if !found {
		return nil
	}
	versionsDir := path.Join(root, "versions")
	installed, p := s.installed(versionsDir, m.tool)
	if p != "" {
		return []Detection{problem(m.tool, m.source, versionsDir, p)}
	}
	file := path.Join(root, "version")
	data, found, err := s.fsys.ReadFile(file, MaxFileSize)
	switch {
	case err != nil:
		return []Detection{problem(m.tool, m.source, file, err.Error())}
	case !found:
		return newestInstalled(m.tool, m.source, versionsDir, installed, "no global version")
	}
	tokens := versionTokens(string(data))
	if len(tokens) == 0 {
		return newestInstalled(m.tool, m.source, versionsDir, installed, "the global version file is empty")
	}
	var more string
	if len(tokens) > 1 {
		more = fmt.Sprintf("only the first version is captured; %d more left out", len(tokens)-1)
	}
	if tokens[0] == "system" {
		return []Detection{problem(m.tool, m.source, file, fmt.Sprintf("the global version is system: the %s of the system is used", m.tool),
			notes(alsoInstalled(installed, ""))...)}
	}
	version, note, p := normalise(m.tool, tokens[0])
	if p != "" {
		return []Detection{problem(m.tool, m.source, file, p, notes(alsoInstalled(installed, ""))...)}
	}
	return []Detection{detection(m.tool, version, m.source, file, notes(note, more, alsoInstalled(installed, version))...)}
}

// versionTokens returns the versions of a pyenv, rbenv or goenv version
// file: the words of its lines, without the comments (from "#").
func versionTokens(content string) []string {
	var tokens []string
	for line := range strings.Lines(content) {
		line, _, _ = strings.Cut(line, "#")
		tokens = append(tokens, strings.Fields(line)...)
	}
	return tokens
}

// asdfNames maps asdf plugin names to mise registry short names where they
// differ.
var asdfNames = map[string]string{
	"nodejs": "node",
	"golang": "go",
	"awscli": "aws-cli",
}

// toolVersionsLine is an entry of asdf's .tool-versions: a tool and its
// versions, in order of preference.
type toolVersionsLine struct {
	// Line is the line number, from 1.
	Line     int
	Name     string
	Versions []string
}

// parseToolVersions reads the content of a .tool-versions file: one tool
// per line, its name and then its versions; "#" starts a comment and blank
// lines are skipped. A line with a name and no version has no Versions.
func parseToolVersions(content string) []toolVersionsLine {
	var lines []toolVersionsLine
	n := 0
	for line := range strings.Lines(content) {
		n++
		line, _, _ = strings.Cut(line, "#")
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		lines = append(lines, toolVersionsLine{Line: n, Name: fields[0], Versions: fields[1:]})
	}
	return lines
}

// asdfUnknownNote is the note of an asdf entry that is neither a known
// runtime nor one of Options.Names: an asdf plugin may have the name of
// another tool in the mise registry.
const asdfUnknownNote = "not in valise's list of mise registry names; check it is the same tool before including it"

// asdf detects the tools of asdf's global ~/.tool-versions, which mise
// also reads. Only that file is read, not the files of projects. An entry
// that is neither in Runtimes nor in names is Unchecked.
func (s scanner) asdf(names []string) []Detection {
	file := s.env.home(".tool-versions")
	if file == "" {
		return nil
	}
	data, found, err := s.fsys.ReadFile(file, MaxFileSize)
	switch {
	case err != nil:
		return []Detection{problem("", SourceAsdf, file, err.Error())}
	case !found:
		return nil
	}
	var detections []Detection
	for _, l := range parseToolVersions(string(data)) {
		d := asdfEntry(file, l)
		if d.Problem == "" && !slices.Contains(Runtimes, d.Tool) && !slices.Contains(names, d.Tool) {
			d.Unchecked = true
			d.Notes = append(d.Notes, asdfUnknownNote)
		}
		detections = append(detections, d)
	}
	return detections
}

// asdfEntry translates one line of .tool-versions.
func asdfEntry(file string, l toolVersionsLine) Detection {
	name := l.Name
	if mapped, ok := asdfNames[name]; ok {
		name = mapped
	}
	d := detection(name, "latest", SourceAsdf, file)
	if d.Problem != "" {
		return problem("", SourceAsdf, file, fmt.Sprintf("line %d: the tool is not a mise registry short name", l.Line))
	}
	if len(l.Versions) == 0 {
		return problem(name, SourceAsdf, file, fmt.Sprintf("line %d: no version", l.Line))
	}
	v := l.Versions[0]
	switch {
	case v == "system":
		return problem(name, SourceAsdf, file, fmt.Sprintf("line %d: system: the %s of the system is used", l.Line, name))
	case strings.HasPrefix(v, "ref:") || strings.HasPrefix(v, "path:"):
		return problem(name, SourceAsdf, file, fmt.Sprintf("line %d: ref: and path: versions are not translated to [mise]", l.Line))
	}
	version, note, p := normalise(name, v)
	if p != "" {
		return problem(name, SourceAsdf, file, fmt.Sprintf("line %d: %s", l.Line, p))
	}
	var more string
	if len(l.Versions) > 1 {
		more = fmt.Sprintf("only the first version is captured; %d more left out", len(l.Versions)-1)
	}
	return detection(name, version, SourceAsdf, file, notes(note, more)...)
}

// sdkmanCandidates are the SDKMAN candidates toolscan reads, which have the
// same name in the mise registry.
var sdkmanCandidates = []string{"java", "gradle", "maven", "kotlin"}

// sdkmanVersion is the name of an SDKMAN version directory.
var sdkmanVersion = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)

// sdkman detects java, gradle, maven and kotlin installed with SDKMAN:
// $SDKMAN_DIR or ~/.sdkman, the link candidates/<candidate>/current. The
// link is read, never followed: only the name of the version directory it
// points to is used.
func (s scanner) sdkman() []Detection {
	dir := s.env.dir("SDKMAN_DIR", ".sdkman")
	found, p := s.exists(dir)
	if p != "" {
		return []Detection{problem("java", SourceSDKMAN, dir, p)}
	}
	if !found {
		return nil
	}
	var detections []Detection
	for _, tool := range sdkmanCandidates {
		link := path.Join(dir, "candidates", tool, "current")
		target, found, err := s.fsys.Readlink(link)
		switch {
		case err != nil:
			detections = append(detections, problem(tool, SourceSDKMAN, link, err.Error()))
			continue
		case !found:
			continue
		}
		name := path.Base(path.Clean(target))
		if !sdkmanVersion.MatchString(name) {
			detections = append(detections, problem(tool, SourceSDKMAN, link, "current does not point to a version"))
			continue
		}
		version, note, p := normalise(tool, name)
		if p != "" {
			detections = append(detections, problem(tool, SourceSDKMAN, link, p))
			continue
		}
		detections = append(detections, detection(tool, version, SourceSDKMAN, link, notes(note)...))
	}
	return detections
}

// rustupSettings is the part of rustup's settings.toml toolscan reads.
type rustupSettings struct {
	DefaultToolchain string `toml:"default_toolchain"`
}

// rustToolchain is the name of a rustup toolchain: a channel or a version,
// an optional date for a channel, and an optional target triple.
var rustToolchain = regexp.MustCompile(`^(stable|beta|nightly|[0-9]{1,9}\.[0-9]{1,9}(?:\.[0-9]{1,9})?)(-[0-9]{4}-[0-9]{2}-[0-9]{2})?(-[a-z0-9_]+(?:-[a-z0-9_.]+)*)?$`)

// rustup detects rust installed with rustup: $RUSTUP_HOME or ~/.rustup,
// the default_toolchain of settings.toml.
func (s scanner) rustup() []Detection {
	dir := s.env.dir("RUSTUP_HOME", ".rustup")
	if dir == "" {
		return nil
	}
	file := path.Join(dir, "settings.toml")
	data, found, err := s.fsys.ReadFile(file, MaxFileSize)
	switch {
	case err != nil:
		return []Detection{problem("rust", SourceRustup, file, err.Error())}
	case !found:
		return nil
	}
	var settings rustupSettings
	if err := toml.Unmarshal(data, &settings); err != nil {
		// The message of the parser may quote the file.
		return []Detection{problem("rust", SourceRustup, file, "not valid TOML")}
	}
	if settings.DefaultToolchain == "" {
		return nil
	}
	version, note, p := rustVersion(settings.DefaultToolchain)
	if p != "" {
		return []Detection{problem("rust", SourceRustup, file, p)}
	}
	return []Detection{detection("rust", version, SourceRustup, file, notes(note)...)}
}

// rustVersion returns the [mise] version of a rustup toolchain name:
// "stable-x86_64-unknown-linux-gnu" gives "stable", "1.83.0-…" gives
// "1.83".
func rustVersion(toolchain string) (version, note, problem string) {
	m := rustToolchain.FindStringSubmatch(toolchain)
	if m == nil {
		return "", "", "the default toolchain is not a channel or a version"
	}
	if m[2] != "" {
		if m[1] != "nightly" && m[1] != "beta" {
			return "", "", "the default toolchain is not a channel or a version"
		}
		note = "the date of the toolchain is dropped"
	}
	version, _, problem = normalise("rust", m[1])
	return version, note, problem
}
