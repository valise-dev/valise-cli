package packing

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/valise-dev/valise-cli/internal/toolscan"
)

// This file holds what pack does with the tools installed without mise:
// reading them with toolscan through the read-only file policy, and
// merging them with the tools of the global mise configuration for [mise].

// LocatorEnvVars are the variables of the process environment that pack
// reads only to find where version managers, npm, pipx and uv keep their
// files (nvm, fnm, volta, pyenv, rbenv, goenv, asdf, SDKMAN, rustup,
// Cargo, Go, npm, pipx, uv and mise itself). Their values are paths that
// are looked in; detection never writes them. [env_vars] reads only
// KnownEnvVars, which also holds some of these (PYENV_ROOT, RUSTUP_HOME,
// CARGO_HOME, GOBIN, GOPATH, NPM_CONFIG_PREFIX, PIPX_HOME) and captures
// them as always. DetectTools gives toolscan no other variable.
var LocatorEnvVars = []string{
	"NVM_DIR", "FNM_DIR", "XDG_DATA_HOME", "VOLTA_HOME",
	"PYENV_ROOT", "RBENV_ROOT", "GOENV_ROOT", "ASDF_DATA_DIR", "SDKMAN_DIR",
	"RUSTUP_HOME", "CARGO_HOME", "GOBIN", "GOPATH",
	"NPM_CONFIG_PREFIX", "npm_config_prefix", "PIPX_HOME", "UV_TOOL_DIR", "MISE_DATA_DIR",
}

// DetectTools returns the tools installed without mise that toolscan finds
// in fsys, the file system rooted at "/" (such as platform.RootFS), for
// the user whose home directory is home: version managers, installs by
// hand, the loose programs of opts.Commands (catalog.MiseCommands), the
// uv tools and the npm and pipx globals; opts.Names (catalog.MiseNames)
// are the asdf entries proposed checked besides the runtimes. getenv is
// asked only for the variables of LocatorEnvVars. It reads with
// ToolFiles, runs no program and never fails: what cannot be read is a
// detection with a Problem. nil fsys reads nothing.
func DetectTools(fsys fs.FS, home string, getenv func(string) string, opts toolscan.Options) []toolscan.Detection {
	if fsys == nil {
		return nil
	}
	env := toolscan.Env{Home: home, Getenv: locatorEnv(getenv)}
	return toolscan.Scan(ToolFiles{FS: fsys}, env, opts)
}

// locatorEnv returns getenv restricted to LocatorEnvVars: any other
// variable is empty.
func locatorEnv(getenv func(string) string) func(string) string {
	return func(key string) string {
		if getenv == nil || !slices.Contains(LocatorEnvVars, key) {
			return ""
		}
		return getenv(key)
	}
}

// errNoLinks is the error of a file system that cannot read symbolic
// links without following them.
var errNoLinks = errors.New("the file system cannot read symbolic links")

// ToolFiles reads the files of the tools of the user from FS, the file
// system rooted at "/", with the policy of pack: a file is read only when
// it is a regular file (a symbolic link is followed to one) no larger than
// the limit asked, a directory only for the names and kinds of at most the
// entries asked, and a symbolic link only for its target, never followed.
// It never writes and runs nothing. It implements toolscan.FS; Lstat and
// Readlink need FS to implement fs.ReadLinkFS, as platform.RootFS and
// os.DirFS do.
type ToolFiles struct {
	FS fs.FS
}

// ReadFile returns the content of the regular file at the absolute path
// file; found is false when it does not exist.
func (t ToolFiles) ReadFile(file string, limit int64) (data []byte, found bool, err error) {
	name, err := fsName(file)
	if err != nil {
		return nil, false, err
	}
	return readRegular(t.FS, "/"+name, sizeLimit{max: limit, tooLarge: fmt.Errorf("larger than %d bytes", limit)})
}

// ReadDir returns at most limit entries of the directory at the absolute
// path dir, sorted by name, with the kind of each entry itself; found is
// false when it does not exist. A link to a directory is followed.
func (t ToolFiles) ReadDir(dir string, limit int) (entries []toolscan.Entry, found bool, err error) {
	name, err := fsName(dir)
	if err != nil {
		return nil, false, err
	}
	info, err := fs.Stat(t.FS, name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, false, nil
	case err != nil:
		return nil, false, cause(err)
	case !info.IsDir():
		return nil, false, errors.New("not a directory")
	}
	des, err := readDirLimit(t.FS, name, max(limit, 1))
	if err != nil {
		return nil, false, cause(err)
	}
	entries = make([]toolscan.Entry, 0, len(des))
	for _, de := range des {
		entries = append(entries, toolscan.Entry{Name: de.Name(), Kind: kindOf(de.Type())})
	}
	slices.SortFunc(entries, func(a, b toolscan.Entry) int { return cmp.Compare(a.Name, b.Name) })
	return entries, true, nil
}

// readDirLimit reads at most limit entries of the directory name of fsys,
// in the order of the directory.
func readDirLimit(fsys fs.FS, name string, limit int) ([]fs.DirEntry, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() {
		// Read only: a failed close loses nothing.
		_ = f.Close()
	}()
	if info, err := f.Stat(); err != nil || !info.IsDir() {
		// Checked again on the open file: it may have changed since.
		return nil, errors.New("not a directory")
	}
	dir, ok := f.(fs.ReadDirFile)
	if !ok {
		return nil, errors.New("not a directory")
	}
	entries, err := dir.ReadDir(limit)
	if errors.Is(err, io.EOF) {
		return entries, nil
	}
	return entries, err
}

// kindOf returns the toolscan kind of the type bits of a directory entry.
func kindOf(mode fs.FileMode) toolscan.Kind {
	switch {
	case mode&fs.ModeSymlink != 0:
		return toolscan.KindLink
	case mode.IsDir():
		return toolscan.KindDir
	case mode.IsRegular():
		return toolscan.KindFile
	default:
		return toolscan.KindOther
	}
}

// Lstat returns the kind of the file at the absolute path file, without
// following a symbolic link; found is false when it does not exist.
func (t ToolFiles) Lstat(file string) (kind toolscan.Kind, found bool, err error) {
	name, err := fsName(file)
	if err != nil {
		return toolscan.KindOther, false, err
	}
	lfs, ok := t.FS.(fs.ReadLinkFS)
	if !ok {
		return toolscan.KindOther, false, errNoLinks
	}
	info, err := lfs.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return toolscan.KindOther, false, nil
	case err != nil:
		return toolscan.KindOther, false, cause(err)
	}
	return kindOf(info.Mode().Type()), true, nil
}

// Readlink returns the target of the symbolic link at the absolute path
// file, as written; found is false when it does not exist. Anything but a
// link is an error.
func (t ToolFiles) Readlink(file string) (target string, found bool, err error) {
	kind, found, err := t.Lstat(file)
	switch {
	case err != nil || !found:
		return "", false, err
	case kind != toolscan.KindLink:
		return "", false, errors.New("not a symbolic link")
	}
	name, err := fsName(file)
	if err != nil {
		return "", false, err
	}
	target, err = t.FS.(fs.ReadLinkFS).ReadLink(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", false, nil
	case err != nil:
		return "", false, cause(err)
	}
	return target, true, nil
}

// fsName returns the name in a file system rooted at "/" of the absolute
// path p: clean, without its leading "/", "." for "/" itself.
func fsName(p string) (string, error) {
	if !path.IsAbs(p) {
		return "", fmt.Errorf("%s is not an absolute path", p)
	}
	name := strings.TrimPrefix(path.Clean(p), "/")
	if name == "" {
		name = "."
	}
	return name, nil
}

// DetectedUncaptured is a tool found installed without mise that pack does
// not write, and why: an npm or pipx global, or what could not be read.
// Every string is as found: it is escaped when shown.
type DetectedUncaptured struct {
	// Name is the tool, such as "npm:prettier", or empty when no name
	// could be read.
	Name   string
	Source toolscan.Source
	// From is the file or directory it was read from, as the review shows
	// it (~/ for the home directory).
	From   string
	Reason string
}

// hiddenText replaces, in the review, a note or path that looks like a
// secret.
const hiddenText = "(hidden: it looks like a secret)"

// mergeDetected returns the [mise] tools: those of mise, from the global
// mise configuration, and those detected installed without mise, one per
// tool (toolscan.Merge: the configuration first, then version managers,
// installs by hand and loose programs), sorted by name, each with its
// source. It also returns the detections not written, with the reason,
// and a note for each tool detected that tools, from the package manager,
// already installs (by its id, or by the mise names of names, such as
// github-cli for gh): it is not added to [mise]. home is the home
// directory, shown as ~/.
func mergeDetected(mise []MiseTool, detected []toolscan.Detection, tools []Tool, names map[string][]string, home string) ([]MiseTool, []DetectedUncaptured, []Note) {
	fromConfig := make(map[string]MiseTool, len(mise))
	found := make([]toolscan.Detection, 0, len(mise)+len(detected))
	for _, m := range mise {
		fromConfig[m.Name] = m
		found = append(found, toolscan.Detection{Tool: m.Name, Version: m.Version, Source: toolscan.SourceMise})
	}
	for _, d := range detected {
		if d.Source == toolscan.SourceMise {
			// Only the configuration read by ReadMiseConfig is the mise
			// source.
			continue
		}
		found = append(found, checkDetection(d))
	}
	kept, uncaptured := toolscan.Merge(found)
	shown := func(p string) string { return reviewText(reader{home: path.Clean(home)}.shown(p)) }
	var out []MiseTool
	var notes []Note
	for _, d := range kept {
		if d.Source == toolscan.SourceMise {
			m := fromConfig[d.Tool]
			m.Source, m.Notes = toolscan.SourceMise, reviewTexts(d.Notes)
			out = append(out, m)
			continue
		}
		if toolNamed(tools, names, d.Tool) >= 0 {
			notes = append(notes, Note{noteMise, fmt.Sprintf("%s is also installed %s; not added to [mise]", d.Tool, foundWhere(d, shown))})
			continue
		}
		out = append(out, MiseTool{
			Name: d.Tool, Version: d.Version, Source: d.Source, From: shown(d.Path),
			Notes: reviewTexts(d.Notes), Unchecked: d.Unchecked,
		})
	}
	var left []DetectedUncaptured
	for _, d := range uncaptured {
		left = append(left, DetectedUncaptured{Name: d.Tool, Source: d.Source, From: shown(d.Path), Reason: reviewText(d.Problem)})
	}
	return out, left, notes
}

// checkDetection returns d with a Problem when its name or version could
// not be written: not valid UTF-8, or looks like a secret. toolscan has
// already checked both with manifest.
func checkDetection(d toolscan.Detection) toolscan.Detection {
	if d.Problem != "" {
		return d
	}
	reason := ""
	switch {
	case !utf8.ValidString(d.Tool) || !utf8.ValidString(d.Version):
		reason = "not valid UTF-8"
	case secretReason(d.Tool) != "":
		reason = secretReason(d.Tool)
	case secretReason(d.Version) != "":
		reason = secretReason(d.Version)
	}
	if reason != "" {
		d.Tool, d.Version, d.Problem = reviewText(d.Tool), "", reason
	}
	return d
}

// foundWhere says where a detection was found, for a note: "via nvm", or
// "at <path>" for an install by hand or a loose program.
func foundWhere(d toolscan.Detection, shown func(string) string) string {
	switch d.Source {
	case toolscan.SourceManual, toolscan.SourceBinary:
		return "at " + shown(d.Path)
	}
	return "via " + string(d.Source)
}

// reviewText returns s, or hiddenText when it looks like a secret or is
// not valid UTF-8: the review never shows one.
func reviewText(s string) string {
	if !utf8.ValidString(s) || secretReason(s) != "" {
		return hiddenText
	}
	return s
}

// reviewTexts returns notes through reviewText, or nil when there are
// none.
func reviewTexts(notes []string) []string {
	if len(notes) == 0 {
		return nil
	}
	out := make([]string, len(notes))
	for i, n := range notes {
		out[i] = reviewText(n)
	}
	return out
}

// Detected reports whether t was found installed without mise, rather
// than read from the global mise configuration.
func (t MiseTool) Detected() bool {
	return t.Source != "" && t.Source != toolscan.SourceMise
}

// UncheckedMise returns the names of the [mise] tools that the review
// offers unchecked (MiseTool.Unchecked): loose programs, whose name may be
// a false positive, and asdf entries not known to be the same tool in
// mise.
func (r Result) UncheckedMise() []string {
	var names []string
	for _, t := range r.UncheckedMiseTools() {
		names = append(names, t.Name)
	}
	return names
}

// UncheckedMiseTools returns the [mise] tools of UncheckedMise.
func (r Result) UncheckedMiseTools() []MiseTool {
	var tools []MiseTool
	for _, t := range r.Mise {
		if t.Unchecked {
			tools = append(tools, t)
		}
	}
	return tools
}

// WithUncheckedMise returns r with every [mise] tool checked, the
// unchecked entries too (--include-loose): UncheckedMise is then empty. r
// is not modified.
func (r Result) WithUncheckedMise() Result {
	r.Mise = slices.Clone(r.Mise)
	for i := range r.Mise {
		r.Mise[i].Unchecked = false
	}
	return r
}
