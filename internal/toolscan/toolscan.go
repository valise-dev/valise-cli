// Package toolscan finds the development tools of the user that were
// installed without mise, so that valise pack can write them to [mise]:
// node from nvm, fnm or volta, python from pyenv, the entries of asdf's
// ~/.tool-versions, java from SDKMAN, rust from rustup, go and node
// installed by hand in /usr/local, programs of a curated list found in
// ~/.local/bin, ~/.cargo/bin, ~/go/bin and /usr/local/bin, and the uv
// tools and the npm and pipx globals, which [mise] cannot take.
//
// It is pure: it reads files and directories only through the FS port,
// never runs a program (not even the managers it reads) and never touches
// the network. Every file it reads is small and bounded, every name and
// version it returns is checked with manifest.CheckMiseTool and
// manifest.CheckMiseVersion, and nothing else of a file is returned.
package toolscan

import (
	"path"

	"github.com/valise-dev/valise-cli/internal/manifest"
)

// Kind is the type of a directory entry, as Lstat sees it: a symbolic
// link is KindLink, whatever it points to.
type Kind uint8

// Kinds of directory entries.
const (
	KindOther Kind = iota
	KindFile
	KindDir
	KindLink
)

// Entry is an entry of a directory.
type Entry struct {
	Name string
	Kind Kind
}

// FS is the read-only port toolscan reads the machine through. Every path
// is absolute and clean. Implementations never write and never run
// anything.
type FS interface {
	// ReadFile returns the content of the regular file at file, following
	// a symbolic link only to a regular file; found is false when it does
	// not exist. A file larger than limit bytes is an error, and is not
	// read.
	ReadFile(file string, limit int64) (data []byte, found bool, err error)
	// ReadDir returns at most limit entries of the directory dir, sorted
	// by name, with the kind of each entry itself (a link is KindLink);
	// found is false when it does not exist.
	ReadDir(dir string, limit int) (entries []Entry, found bool, err error)
	// Lstat returns the kind of file without following a symbolic link;
	// found is false when it does not exist.
	Lstat(file string) (kind Kind, found bool, err error)
	// Readlink returns the target of the symbolic link file as written,
	// without following it; found is false when it does not exist. A file
	// that is not a link is an error.
	Readlink(file string) (target string, found bool, err error)
}

// Limits of what toolscan reads.
const (
	// MaxFileSize is the largest file toolscan reads, in bytes.
	MaxFileSize = 64 << 10
	// MaxVersionDirs is the most entries read from a directory of
	// installed versions.
	MaxVersionDirs = 1024
	// MaxBinEntries is the most entries read from a directory of
	// programs, such as ~/.local/bin.
	MaxBinEntries = 4096
)

// Env is what toolscan knows of the user: the home directory and the
// environment variables that move the files of the managers. Values that
// are not absolute paths are ignored, as the managers do.
type Env struct {
	// Home is the home directory of the user; nothing under it is read
	// when it is not an absolute path.
	Home string
	// Getenv returns an environment variable, such as os.Getenv; nil
	// reads none.
	Getenv func(string) string
}

// get returns the variable key, or empty.
func (e Env) get(key string) string {
	if e.Getenv == nil {
		return ""
	}
	return e.Getenv(key)
}

// abs returns the variable key cleaned when it is an absolute path, else
// empty.
func (e Env) abs(key string) string {
	return absolute(e.get(key))
}

// home returns rel under the home directory, or empty when the home
// directory is not an absolute path.
func (e Env) home(rel string) string {
	home := absolute(e.Home)
	if home == "" {
		return ""
	}
	return path.Join(home, rel)
}

// dir returns the variable key when it is an absolute path, else rel under
// the home directory, else empty.
func (e Env) dir(key, rel string) string {
	if dir := e.abs(key); dir != "" {
		return dir
	}
	return e.home(rel)
}

// xdgData returns rel under the XDG data directory: $XDG_DATA_HOME or
// ~/.local/share.
func (e Env) xdgData(rel string) string {
	if dir := e.abs("XDG_DATA_HOME"); dir != "" {
		return path.Join(dir, rel)
	}
	if dir := e.home(".local/share"); dir != "" {
		return path.Join(dir, rel)
	}
	return ""
}

// absolute returns p cleaned when it is an absolute path, else empty.
func absolute(p string) string {
	if !path.IsAbs(p) {
		return ""
	}
	return path.Clean(p)
}

// Source is where a tool was found: a version manager, such as "nvm", or
// the kind of install, such as "manual".
type Source string

// Sources of detections.
const (
	// SourceMise is the global mise configuration, which toolscan does not
	// read: callers add its tools to Merge.
	SourceMise   Source = "mise"
	SourceNvm    Source = "nvm"
	SourceFnm    Source = "fnm"
	SourceVolta  Source = "volta"
	SourcePyenv  Source = "pyenv"
	SourceRbenv  Source = "rbenv"
	SourceGoenv  Source = "goenv"
	SourceAsdf   Source = "asdf"
	SourceSDKMAN Source = "sdkman"
	SourceRustup Source = "rustup"
	// SourceManual is an install by hand in a standard place, such as
	// /usr/local/go.
	SourceManual Source = "manual"
	// SourceBinary is a loose program of the curated list, such as
	// ~/.local/bin/terraform.
	SourceBinary Source = "binary"
	SourceNpm    Source = "npm"
	SourcePipx   Source = "pipx"
	// SourceUv is a program installed with uv tool, such as a link
	// ~/.local/bin/ruff into ~/.local/share/uv/tools, reported only.
	SourceUv Source = "uv"
)

// Class is the priority of a source when the same tool is found in
// several: the lowest wins.
type Class int

// Classes of sources, from the highest priority to the lowest.
const (
	ClassMiseConfig Class = iota
	ClassManager
	ClassManual
	ClassLoose
	// ClassGlobal is a package installed with npm, pipx or uv tool,
	// reported only.
	ClassGlobal
)

// Class returns the priority of the source.
func (s Source) Class() Class {
	switch s {
	case SourceMise:
		return ClassMiseConfig
	case SourceManual:
		return ClassManual
	case SourceBinary:
		return ClassLoose
	case SourceNpm, SourcePipx, SourceUv:
		return ClassGlobal
	default:
		return ClassManager
	}
}

// Detection is a tool found on the machine.
type Detection struct {
	// Tool is the mise registry short name, such as "node", valid for
	// manifest.CheckMiseTool when Problem is empty. For a global it is
	// the backend form, such as "npm:prettier". It is empty when no name
	// could be read.
	Tool string
	// Version is the version for [mise], valid for
	// manifest.CheckMiseVersion: a major ("22"), a major and minor for
	// python, ruby, go and rust ("3.12"), "lts", "latest" or a rust
	// channel ("stable"). It is empty when Problem is set.
	Version string
	Source  Source
	// Path is the absolute path of the file or directory the tool was
	// read from.
	Path string
	// Dirs are the absolute paths, directories or programs, under which
	// the programs of the tool are when they come from Source, such as
	// ~/.nvm or /usr/local/bin/node: a program found in PATH under one of
	// them comes from it. Empty when Problem is set.
	Dirs []string
	// Notes say what was left out or approximated, such as other
	// installed versions or a vendor dropped.
	Notes []string
	// Problem says why the tool cannot be written to [mise], or is empty.
	Problem string
	// Unchecked is true for the detections the review offers unchecked:
	// loose programs, whose name may be a false positive, and entries of
	// asdf's ~/.tool-versions that are neither a known runtime nor in
	// Options.Names, which may name another tool in mise.
	Unchecked bool
}

// Options configures Scan.
type Options struct {
	// Commands maps program names to the mise registry short names of the
	// tools that put them in PATH, such as "rg" to "ripgrep"
	// (catalog.MiseCommands). Without it no loose program is detected.
	Commands map[string]string
	// Names are mise registry short names known to be the tools they
	// name, such as the curated list of the catalog (catalog.MiseNames).
	// An asdf entry that is neither one of them nor a known runtime
	// (Runtimes) is Unchecked.
	Names []string
}

// Runtimes are the mise registry short names of language runtimes and
// their build tools that toolscan knows to be the same tool under asdf and
// mise: those the other detectors find, and a few more.
var Runtimes = []string{
	"bun", "deno", "dotnet", "elixir", "erlang", "go", "gradle", "java", "kotlin",
	"maven", "node", "php", "pnpm", "python", "ruby", "rust", "yarn", "zig",
}

// Scan runs every detector and returns what they found, in a fixed
// order: version managers (nvm, fnm, volta, pyenv, rbenv, goenv, asdf,
// SDKMAN, rustup), manual installs, loose programs and uv tools, then the
// npm and pipx globals, each with its Dirs. The same tool may appear
// several times; Merge keeps one.
func Scan(fsys FS, env Env, opts Options) []Detection {
	if fsys == nil {
		return nil
	}
	s := scanner{fsys: fsys, env: env}
	var found []Detection
	for _, detect := range []func() []Detection{
		s.nvm, s.fnm, s.volta, s.pyenv, s.rbenv, s.goenv,
		func() []Detection { return s.asdf(opts.Names) },
		s.sdkman, s.rustup,
		s.manual,
		func() []Detection { return s.loose(opts.Commands) },
		s.npm, s.pipx,
	} {
		found = append(found, detect()...)
	}
	for i := range found {
		if found[i].Problem == "" {
			found[i].Dirs = s.dirsOf(found[i])
		}
	}
	return found
}

// scanner holds what every detector reads with.
type scanner struct {
	fsys FS
	env  Env
}

// exists reports whether file exists, and the problem of a file that
// cannot be checked.
func (s scanner) exists(file string) (found bool, problem string) {
	if file == "" {
		return false, ""
	}
	_, found, err := s.fsys.Lstat(file)
	if err != nil {
		return false, err.Error()
	}
	return found, ""
}

// detection returns a detection of tool at version from source, checked
// once more with manifest: an invalid name or version becomes a Problem.
func detection(tool, version string, source Source, file string, notes ...string) Detection {
	d := Detection{Tool: tool, Version: version, Source: source, Path: file, Notes: notes}
	if err := manifest.CheckMiseTool(tool); err != nil {
		return Detection{Source: source, Path: file, Problem: "not a mise registry short name"}
	}
	if err := manifest.CheckMiseVersion(version); err != nil {
		d.Version, d.Problem = "", "version not translated to [mise]"
	}
	return d
}

// problem returns a detection of tool from source that cannot be written.
func problem(tool string, source Source, file, why string, notes ...string) Detection {
	return Detection{Tool: tool, Source: source, Path: file, Problem: why, Notes: notes}
}
