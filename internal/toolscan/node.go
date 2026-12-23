package toolscan

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/valise-dev/valise-cli/internal/manifest"
)

// This file holds the detectors of node's version managers: nvm, fnm and
// volta.

// maxAliasHops is how many nvm aliases toolscan follows from the default
// one, such as default → myalias → lts/iron.
const maxAliasHops = 4

// aliasKind is what an nvm alias selects.
type aliasKind int

const (
	// aliasVersion is a version, such as "22" or "v22.11.0".
	aliasVersion aliasKind = iota
	// aliasLatest is the newest release: "node" or "stable".
	aliasLatest
	// aliasLTS is the newest LTS: "lts/*".
	aliasLTS
	// aliasCodename is an LTS line by name: "lts/iron".
	aliasCodename
	// aliasSystem is the node of the system.
	aliasSystem
	// aliasOther is another alias, read from its own file.
	aliasOther
	// aliasInvalid is anything else.
	aliasInvalid
)

// nvmAlias is the content of an nvm alias file, parsed.
type nvmAlias struct {
	kind aliasKind
	// value is the major for aliasVersion, the codename for
	// aliasCodename, the alias name for aliasOther and the problem for
	// aliasInvalid. A codename and an alias name are safe to join to a
	// path: no "/", no "..".
	value string
}

var (
	// nvmCodename is an LTS codename as nvm writes it (lts/iron).
	nvmCodename = regexp.MustCompile(`^[a-z]{1,32}$`)
	// nvmAliasName is a name nvm accepts for an alias; it never starts
	// with ".", so it is never ".." and never holds "/".
	nvmAliasName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
)

// parseNvmAlias reads the content of an nvm alias file: its first line,
// trimmed.
func parseNvmAlias(content string) nvmAlias {
	line, _, _ := strings.Cut(content, "\n")
	line = strings.TrimSpace(line)
	switch {
	case line == "":
		return nvmAlias{aliasInvalid, "the alias is empty"}
	case line == "node" || line == "stable":
		return nvmAlias{kind: aliasLatest}
	case line == "lts/*":
		return nvmAlias{kind: aliasLTS}
	case line == "system":
		return nvmAlias{kind: aliasSystem}
	case line == "iojs" || strings.HasPrefix(line, "iojs-"):
		return nvmAlias{aliasInvalid, "io.js is not translated to [mise]"}
	}
	if codename, ok := strings.CutPrefix(line, "lts/"); ok {
		if !nvmCodename.MatchString(codename) {
			return nvmAlias{aliasInvalid, "the LTS alias is not translated to [mise]"}
		}
		return nvmAlias{aliasCodename, codename}
	}
	if parts, ok := numericParts(line); ok {
		return nvmAlias{aliasVersion, parts[0]}
	}
	if nvmAliasName.MatchString(line) {
		return nvmAlias{aliasOther, line}
	}
	return nvmAlias{aliasInvalid, "the alias is not a node version"}
}

// ltsMajors are the majors of node's LTS lines by codename, for an nvm
// lts/<codename> alias whose file nvm has not written.
var ltsMajors = map[string]string{
	"argon": "4", "boron": "6", "carbon": "8", "dubnium": "10", "erbium": "12", "fermium": "14",
	"gallium": "16", "hydrogen": "18", "iron": "20", "jod": "22", "krypton": "24",
}

// Problems of an nvm default alias that points to another alias. They
// never quote what the alias files hold.
const (
	aliasMissing    = "it points to a missing alias"
	aliasNotRegular = "it points to an alias that is not a regular file"
	aliasUnknownLTS = "it points to an unknown LTS line"
)

// nvmDefault resolves the default alias of the nvm directory dir: the
// version for [mise], or system, or the problem. Aliases are followed at
// most maxAliasHops times, only inside dir/alias, and only to regular
// files: a symbolic link there is never followed.
func (s scanner) nvmDefault(dir string) (version string, system bool, problem string) {
	aliasDir := path.Join(dir, "alias")
	file := path.Join(aliasDir, "default")
	for range maxAliasHops {
		data, found, err := s.fsys.ReadFile(file, MaxFileSize)
		switch {
		case err != nil:
			return "", false, err.Error()
		case !found:
			return "", false, ""
		}
		a := parseNvmAlias(string(data))
		switch a.kind {
		case aliasVersion:
			return a.value, false, ""
		case aliasLatest:
			return manifest.MiseLatest, false, ""
		case aliasLTS:
			return manifest.MiseLTS, false, ""
		case aliasSystem:
			return "", true, ""
		case aliasInvalid:
			return "", false, a.value
		case aliasCodename:
			ltsFile := path.Join(aliasDir, "lts", a.value)
			found, p := s.aliasFile(ltsFile)
			switch {
			case p != "":
				return "", false, p
			case found:
				file = ltsFile
				continue
			}
			if major, ok := ltsMajors[a.value]; ok {
				return major, false, ""
			}
			return "", false, aliasUnknownLTS
		case aliasOther:
			file = path.Join(aliasDir, a.value)
			found, p := s.aliasFile(file)
			switch {
			case p != "":
				return "", false, p
			case !found:
				return "", false, aliasMissing
			}
		}
	}
	return "", false, fmt.Sprintf("more than %d aliases in a row", maxAliasHops)
}

// aliasFile reports whether the nvm alias file exists as a regular file;
// problem is set when it is something else, such as a symbolic link, or
// cannot be checked.
func (s scanner) aliasFile(file string) (found bool, problem string) {
	kind, found, err := s.fsys.Lstat(file)
	switch {
	case err != nil:
		return false, err.Error()
	case !found:
		return false, ""
	case kind != KindFile:
		return false, aliasNotRegular
	}
	return true, ""
}

// nvm detects node installed with nvm: $NVM_DIR or ~/.nvm, its default
// alias and versions/node.
func (s scanner) nvm() []Detection {
	dir := s.env.dir("NVM_DIR", ".nvm")
	found, p := s.exists(dir)
	if p != "" {
		return []Detection{problem("node", SourceNvm, dir, p)}
	}
	if !found {
		return nil
	}
	installed, p := s.installed(path.Join(dir, "versions", "node"), "node")
	if p != "" {
		return []Detection{problem("node", SourceNvm, dir, "versions/node: "+p)}
	}
	version, system, p := s.nvmDefault(dir)
	defaultFile := path.Join(dir, "alias", "default")
	switch {
	case p != "":
		return []Detection{problem("node", SourceNvm, defaultFile, "default alias: "+p, notes(alsoInstalled(installed, ""))...)}
	case system:
		return []Detection{problem("node", SourceNvm, defaultFile, "the default alias is system: the node of the system is used",
			notes(alsoInstalled(installed, ""))...)}
	case version != "":
		return []Detection{detection("node", version, SourceNvm, defaultFile, notes(alsoInstalled(installed, version))...)}
	}
	return newestInstalled("node", SourceNvm, path.Join(dir, "versions", "node"), installed, "no default alias")
}

// newestInstalled returns a detection of the newest of installed, with a
// note saying why, or nothing when there is none.
func newestInstalled(tool string, source Source, dir string, installed []string, why string) []Detection {
	if len(installed) == 0 {
		return nil
	}
	return []Detection{detection(tool, installed[0], source, dir,
		notes(why+"; the newest installed version", alsoInstalled(installed, installed[0]))...)}
}

// fnmDirs returns the directories fnm may keep its files in: $FNM_DIR,
// else $XDG_DATA_HOME/fnm (~/.local/share/fnm) and the older ~/.fnm, which
// fnm still uses when it exists and the first does not.
func (s scanner) fnmDirs() []string {
	if dir := s.env.abs("FNM_DIR"); dir != "" {
		return []string{dir}
	}
	var dirs []string
	for _, dir := range []string{s.env.xdgData("fnm"), s.env.home(".fnm")} {
		if dir != "" {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// fnmDir returns the directory of fnm: the first of fnmDirs that exists;
// found is false when none does, and problem is set when one cannot be
// checked.
func (s scanner) fnmDir() (dir string, found bool, problem string) {
	for _, d := range s.fnmDirs() {
		found, p := s.exists(d)
		if p != "" || found {
			return d, found, p
		}
	}
	return "", false, ""
}

// fnm detects node installed with fnm (fnmDir), the link aliases/default
// and node-versions. The link is read, never followed: only the name of
// the version directory it points to is used.
func (s scanner) fnm() []Detection {
	dir, found, p := s.fnmDir()
	if p != "" {
		return []Detection{problem("node", SourceFnm, dir, p)}
	}
	if !found {
		return nil
	}
	versionsDir := path.Join(dir, "node-versions")
	installed, p := s.installed(versionsDir, "node")
	if p != "" {
		return []Detection{problem("node", SourceFnm, dir, "node-versions: "+p)}
	}
	link := path.Join(dir, "aliases", "default")
	target, found, err := s.fsys.Readlink(link)
	switch {
	case err != nil:
		return []Detection{problem("node", SourceFnm, link, "default alias: "+err.Error())}
	case !found:
		return newestInstalled("node", SourceFnm, versionsDir, installed, "no default alias")
	}
	version, ok := fnmTargetVersion(target)
	if !ok {
		return []Detection{problem("node", SourceFnm, link, "the default alias does not point to a node version")}
	}
	return []Detection{detection("node", version, SourceFnm, link, notes(alsoInstalled(installed, version))...)}
}

// fnmTargetVersion returns the major of the version directory an fnm alias
// points to: .../node-versions/v22.11.0/installation.
func fnmTargetVersion(target string) (string, bool) {
	t := path.Clean(target)
	name := path.Base(t)
	if name == "installation" {
		name = path.Base(path.Dir(t))
	}
	parts, ok := numericParts(name)
	if !ok || !strings.HasPrefix(name, "v") {
		return "", false
	}
	return parts[0], true
}

// voltaTools are the tools volta installs that toolscan reads.
var voltaTools = []string{"node", "pnpm", "yarn"}

// voltaPlatform is the part of volta's tools/user/platform.json that
// toolscan reads: the default versions.
type voltaPlatform struct {
	Node *struct {
		Runtime string `json:"runtime"`
	} `json:"node"`
	Pnpm string `json:"pnpm"`
	Yarn string `json:"yarn"`
}

// volta detects node, pnpm and yarn installed with volta: $VOLTA_HOME or
// ~/.volta, the defaults of tools/user/platform.json and the versions of
// tools/image/<tool>.
func (s scanner) volta() []Detection {
	dir := s.env.dir("VOLTA_HOME", ".volta")
	found, p := s.exists(dir)
	if p != "" {
		return []Detection{problem("node", SourceVolta, dir, p)}
	}
	if !found {
		return nil
	}
	platformFile := path.Join(dir, "tools", "user", "platform.json")
	defaults, platformProblem := s.voltaDefaults(platformFile)
	var detections []Detection
	for _, tool := range voltaTools {
		imageDir := path.Join(dir, "tools", "image", tool)
		installed, p := s.installed(imageDir, tool)
		if p != "" {
			detections = append(detections, problem(tool, SourceVolta, imageDir, p))
			continue
		}
		if v := defaults[tool]; v != "" {
			version, _, p := normalise(tool, v)
			if p != "" {
				detections = append(detections, problem(tool, SourceVolta, platformFile, "default: "+p))
				continue
			}
			detections = append(detections, detection(tool, version, SourceVolta, platformFile, notes(alsoInstalled(installed, version))...))
			continue
		}
		why := "no default version"
		if platformProblem != "" {
			why = "platform.json: " + platformProblem
		}
		detections = append(detections, newestInstalled(tool, SourceVolta, imageDir, installed, why)...)
	}
	return detections
}

// voltaDefaults reads the default versions of platform.json, by tool.
func (s scanner) voltaDefaults(file string) (map[string]string, string) {
	data, found, err := s.fsys.ReadFile(file, MaxFileSize)
	switch {
	case err != nil:
		return nil, err.Error()
	case !found:
		return nil, ""
	}
	var p voltaPlatform
	if err := json.Unmarshal(data, &p); err != nil {
		// The message of the decoder may quote the file.
		return nil, "not valid JSON"
	}
	defaults := map[string]string{"pnpm": p.Pnpm, "yarn": p.Yarn}
	if p.Node != nil {
		defaults["node"] = p.Node.Runtime
	}
	return defaults, ""
}
