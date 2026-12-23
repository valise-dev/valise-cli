package toolscan

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/valise-dev/valise-cli/internal/misecfg"
)

// This file holds the detectors of manual installs and loose programs.

// Files of the manual installs toolscan reads.
const (
	goVersionFile   = "/usr/local/go/VERSION"
	nodeProgram     = "/usr/local/bin/node"
	nodeVersionFile = "/usr/local/include/node/node_version.h"
)

var (
	// goVersionLine is the first line of /usr/local/go/VERSION.
	goVersionLine = regexp.MustCompile(`^go([0-9]{1,9})\.([0-9]{1,9})(?:\.[0-9]{1,9})?$`)
	// nodeMajorDefine is the line of node_version.h with the major.
	nodeMajorDefine = regexp.MustCompile(`^[ \t]*#[ \t]*define[ \t]+NODE_MAJOR_VERSION[ \t]+([0-9]{1,9})[ \t]*$`)
)

// manual detects go and node installed by hand from their release
// archives: go in /usr/local/go (its VERSION file) and node in /usr/local
// (its node_version.h, only when /usr/local/bin/node exists and is not a
// link into a version manager).
func (s scanner) manual() []Detection {
	var detections []Detection
	if d, ok := s.manualGo(); ok {
		detections = append(detections, d)
	}
	if d, ok := s.manualNode(); ok {
		detections = append(detections, d)
	}
	return detections
}

func (s scanner) manualGo() (Detection, bool) {
	data, found, err := s.fsys.ReadFile(goVersionFile, MaxFileSize)
	switch {
	case err != nil:
		return problem("go", SourceManual, goVersionFile, err.Error()), true
	case !found:
		return Detection{}, false
	}
	version, ok := parseGoVersion(string(data))
	if !ok {
		return problem("go", SourceManual, goVersionFile, "the first line is not a go version"), true
	}
	return detection("go", version, SourceManual, goVersionFile), true
}

// parseGoVersion returns the major and minor of the first line of a go
// VERSION file, such as "go1.27.5".
func parseGoVersion(content string) (string, bool) {
	line, _, _ := strings.Cut(content, "\n")
	m := goVersionLine.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		return "", false
	}
	parts, ok := numericParts(m[1] + "." + m[2])
	if !ok {
		return "", false
	}
	return strings.Join(parts, "."), true
}

func (s scanner) manualNode() (Detection, bool) {
	kind, found, err := s.fsys.Lstat(nodeProgram)
	switch {
	case err != nil:
		return problem("node", SourceManual, nodeProgram, err.Error()), true
	case !found || kind == KindDir:
		return Detection{}, false
	case kind == KindLink:
		target, _, err := s.fsys.Readlink(nodeProgram)
		if err != nil || underAny(resolveLink(path.Dir(nodeProgram), target), s.managedDirs()) {
			return Detection{}, false
		}
	}
	data, found, err := s.fsys.ReadFile(nodeVersionFile, MaxFileSize)
	switch {
	case err != nil:
		return problem("node", SourceManual, nodeVersionFile, err.Error()), true
	case !found:
		return problem("node", SourceManual, nodeProgram, "node_version.h is missing, so the version is not known"), true
	}
	major, ok := parseNodeVersionH(string(data))
	if !ok {
		return problem("node", SourceManual, nodeVersionFile, "no NODE_MAJOR_VERSION"), true
	}
	return detection("node", major, SourceManual, nodeVersionFile), true
}

// parseNodeVersionH returns the NODE_MAJOR_VERSION of node_version.h,
// without leading zeros.
func parseNodeVersionH(content string) (string, bool) {
	for line := range strings.Lines(content) {
		m := nodeMajorDefine.FindStringSubmatch(strings.TrimRight(line, "\r\n"))
		if m == nil {
			continue
		}
		parts, ok := numericParts(m[1])
		if !ok {
			return "", false
		}
		return parts[0], true
	}
	return "", false
}

// systemDirs hold programs installed by a package manager, but for
// localDir: a link to them is not a loose program.
var systemDirs = []string{"/usr", "/bin", "/sbin", "/snap", "/nix", "/opt/homebrew", "/home/linuxbrew"}

// localDir holds what is installed by hand, such as node from its release
// archive.
const localDir = "/usr/local"

// packaged reports whether file is in a directory of a package manager.
func packaged(file string) bool {
	return underAny(file, systemDirs) && !underAny(file, []string{localDir})
}

// managedDirs returns the directories of the version managers, npm and
// pipx: a link into one of them is not a loose program, as the manager is
// read itself.
func (s scanner) managedDirs() []string {
	dirs := s.fnmDirs()
	for _, dir := range []string{
		misecfg.DataDir(s.env.get, s.env.Home),
		s.env.dir("NVM_DIR", ".nvm"),
		s.env.dir("VOLTA_HOME", ".volta"),
		s.env.dir(pyenv.rootEnv, pyenv.rootDir),
		s.env.dir(rbenv.rootEnv, rbenv.rootDir),
		s.env.dir(goenv.rootEnv, goenv.rootDir),
		s.env.dir("ASDF_DATA_DIR", ".asdf"),
		s.env.dir("SDKMAN_DIR", ".sdkman"),
		s.env.dir("RUSTUP_HOME", ".rustup"),
	} {
		if dir != "" {
			dirs = append(dirs, dir)
		}
	}
	dirs = append(dirs, s.npmPrefixes()...)
	return append(dirs, s.pipxVenvDirs()...)
}

// dirsOf returns the Dirs of the detection d: the directories of its
// version manager, the install by hand of go (/usr/local/go and a program
// /usr/local/bin/go) or node (/usr/local/bin/node), or the loose program
// itself.
func (s scanner) dirsOf(d Detection) []string {
	var dirs []string
	switch d.Source {
	case SourceNvm:
		dirs = []string{s.env.dir("NVM_DIR", ".nvm")}
	case SourceFnm:
		// fnm puts in PATH a link per shell to the version it uses.
		dirs = append(s.fnmDirs(), s.env.home(".local/state/fnm_multishells"), s.env.home("Library/Caches/fnm_multishells"))
	case SourceVolta:
		dirs = []string{s.env.dir("VOLTA_HOME", ".volta")}
	case SourcePyenv:
		dirs = []string{s.env.dir(pyenv.rootEnv, pyenv.rootDir)}
	case SourceRbenv:
		dirs = []string{s.env.dir(rbenv.rootEnv, rbenv.rootDir)}
	case SourceGoenv:
		dirs = []string{s.env.dir(goenv.rootEnv, goenv.rootDir)}
	case SourceAsdf:
		dirs = []string{s.env.dir("ASDF_DATA_DIR", ".asdf")}
	case SourceSDKMAN:
		dirs = []string{s.env.dir("SDKMAN_DIR", ".sdkman")}
	case SourceRustup:
		// rustup puts its proxies (rustc, cargo) in $CARGO_HOME/bin.
		dirs = []string{s.env.dir("RUSTUP_HOME", ".rustup"), s.cargoBin()}
	case SourceManual:
		switch d.Tool {
		case "go":
			dirs = []string{path.Dir(goVersionFile), path.Join(localDir, "bin", "go")}
		case "node":
			dirs = []string{nodeProgram}
		}
	case SourceBinary:
		dirs = []string{d.Path}
	}
	return slices.DeleteFunc(dirs, func(dir string) bool { return dir == "" })
}

// resolveLink returns the absolute, clean path a link in dir points to,
// without following it.
func resolveLink(dir, target string) string {
	if path.IsAbs(target) {
		return path.Clean(target)
	}
	return path.Join(dir, target)
}

// underAny reports whether file is one of dirs or under one of them.
func underAny(file string, dirs []string) bool {
	return slices.ContainsFunc(dirs, func(dir string) bool {
		return file == dir || strings.HasPrefix(file, strings.TrimSuffix(dir, "/")+"/")
	})
}

// binDirs returns the directories of loose programs: ~/.local/bin,
// $CARGO_HOME/bin (~/.cargo/bin) and $GOBIN, else $GOPATH/bin (its first
// entry), else ~/go/bin. Duplicates are removed.
func (s scanner) binDirs() []string {
	gobin := s.env.abs("GOBIN")
	if gobin == "" {
		first, _, _ := strings.Cut(s.env.get("GOPATH"), ":")
		if gopath := absolute(first); gopath != "" {
			gobin = path.Join(gopath, "bin")
		} else {
			gobin = s.env.home("go/bin")
		}
	}
	var dirs []string
	for _, dir := range []string{s.env.home(".local/bin"), s.cargoBin(), gobin} {
		if dir != "" && !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// cargoBin returns $CARGO_HOME/bin, else ~/.cargo/bin, else empty.
func (s scanner) cargoBin() string {
	if cargo := s.env.dir("CARGO_HOME", ".cargo"); cargo != "" {
		return path.Join(cargo, "bin")
	}
	return ""
}

// UvToolProblem is the Problem of a program installed with uv tool.
const UvToolProblem = "installed with uv tool; uv tools are not translated to [mise]"

// uvToolDir returns the directory of the tools of uv: $UV_TOOL_DIR, else
// $XDG_DATA_HOME/uv/tools (~/.local/share/uv/tools).
func (s scanner) uvToolDir() string {
	if dir := s.env.abs("UV_TOOL_DIR"); dir != "" {
		return dir
	}
	return s.env.xdgData("uv/tools")
}

// miseProgram is mise itself, which is never a loose tool: pack adds it to
// [tools].
const miseProgram = "mise"

// loose detects the programs of commands (program name to mise registry
// short name) in the directories of loose programs: regular files, and
// links that do not point into a version manager or a directory of a
// package manager (/usr but /usr/local, /snap, /nix, Homebrew). Each tool
// is found once, from its first directory, with version "latest",
// unchecked. A link into the tools of uv (uvToolDir) is reported, with
// UvToolProblem and the directory of the uv tools as Path.
func (s scanner) loose(commands map[string]string) []Detection {
	if len(commands) == 0 {
		return nil
	}
	managed := s.managedDirs()
	uvDir := s.uvToolDir()
	var detections []Detection
	seen := map[string]bool{}
	for _, dir := range s.binDirs() {
		entries, found, err := s.fsys.ReadDir(dir, MaxBinEntries)
		switch {
		case err != nil:
			detections = append(detections, problem("", SourceBinary, dir, err.Error()))
			continue
		case !found:
			continue
		}
		for _, e := range entries {
			tool, ok := commands[e.Name]
			if !ok || e.Name == miseProgram || seen[tool] {
				continue
			}
			if s.linksUnder(dir, e, uvDir) {
				seen[tool] = true
				detections = append(detections, problem(tool, SourceUv, uvDir, UvToolProblem))
				continue
			}
			if !s.isLoose(dir, e, managed) {
				continue
			}
			seen[tool] = true
			d := detection(tool, "latest", SourceBinary, path.Join(dir, e.Name))
			if d.Problem != "" {
				continue
			}
			d.Unchecked = true
			if e.Name != tool {
				d.Notes = []string{fmt.Sprintf("found as the program %s", e.Name)}
			}
			detections = append(detections, d)
		}
	}
	return detections
}

// linksUnder reports whether the entry e of dir is a symbolic link that
// points under target; never for an empty target.
func (s scanner) linksUnder(dir string, e Entry, target string) bool {
	if e.Kind != KindLink || target == "" {
		return false
	}
	to, found, err := s.fsys.Readlink(path.Join(dir, e.Name))
	return err == nil && found && underAny(resolveLink(dir, to), []string{target})
}

// isLoose reports whether the entry e of dir is a loose program: a regular
// file, or a link that does not point into managed.
func (s scanner) isLoose(dir string, e Entry, managed []string) bool {
	switch e.Kind {
	case KindFile:
		return true
	case KindLink:
		target, found, err := s.fsys.Readlink(path.Join(dir, e.Name))
		if err != nil || !found {
			return false
		}
		file := resolveLink(dir, target)
		return !underAny(file, managed) && !packaged(file)
	default:
		return false
	}
}
