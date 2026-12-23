package toolscan

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// This file holds the detectors of the npm and pipx globals, which [mise]
// cannot take: they are reported, never captured.

// GlobalProblem is the Problem of every npm and pipx global.
const GlobalProblem = "npm: and pipx: backends are not supported in [mise]; install it again after unpack"

var (
	// npmName is an npm package name, with an optional scope.
	npmName = regexp.MustCompile(`^(@[a-z0-9][a-z0-9._-]{0,99}/)?[a-z0-9][a-z0-9._-]{0,99}$`)
	// npmScope is the directory of an npm scope.
	npmScope = regexp.MustCompile(`^@[a-z0-9][a-z0-9._-]{0,99}$`)
	// pipxName is a Python package name (PEP 508).
	pipxName = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9._-]{0,62}[A-Za-z0-9])?$`)
)

// npmBundled are the packages that come with node itself.
var npmBundled = []string{"npm", "corepack"}

// npmPrefixes returns the npm prefixes toolscan reads: $NPM_CONFIG_PREFIX
// (or $npm_config_prefix) and ~/.npm-global, a common prefix. ~/.npmrc is
// never read: it may hold tokens.
func (s scanner) npmPrefixes() []string {
	var prefixes []string
	for _, p := range []string{s.env.abs("NPM_CONFIG_PREFIX"), s.env.abs("npm_config_prefix"), s.env.home(".npm-global")} {
		if p != "" && !slices.Contains(prefixes, p) {
			prefixes = append(prefixes, p)
		}
	}
	return prefixes
}

// npmGlobalPrefixes returns the prefixes npm reads the globals of: those
// of npmPrefixes, then /usr/local, the prefix of node installed by hand
// from its release archive (and of the npm of some distributions). It is
// not a directory of a version manager: a program linked into it may be
// a loose one.
func (s scanner) npmGlobalPrefixes() []string {
	prefixes := s.npmPrefixes()
	if !slices.Contains(prefixes, localDir) {
		prefixes = append(prefixes, localDir)
	}
	return prefixes
}

// npm reports the packages installed globally with npm under the prefixes
// of npmGlobalPrefixes: the names in lib/node_modules, scopes included,
// but the packages bundled with node.
func (s scanner) npm() []Detection {
	var detections []Detection
	for _, prefix := range s.npmGlobalPrefixes() {
		dir := path.Join(prefix, "lib", "node_modules")
		names, p := s.npmNames(dir)
		if p != "" {
			detections = append(detections, problem("", SourceNpm, dir, p))
			continue
		}
		for _, name := range names {
			detections = append(detections, problem("npm:"+name, SourceNpm, dir, GlobalProblem))
		}
	}
	return detections
}

// npmNames returns the valid package names of the node_modules directory
// dir.
func (s scanner) npmNames(dir string) (names []string, problem string) {
	entries, found, err := s.fsys.ReadDir(dir, MaxVersionDirs)
	if err != nil {
		return nil, err.Error()
	}
	if !found {
		return nil, ""
	}
	for _, e := range entries {
		if e.Kind != KindDir && e.Kind != KindLink {
			continue
		}
		if npmScope.MatchString(e.Name) {
			scoped, _, err := s.fsys.ReadDir(path.Join(dir, e.Name), MaxVersionDirs)
			if err != nil {
				continue
			}
			for _, se := range scoped {
				if name := e.Name + "/" + se.Name; (se.Kind == KindDir || se.Kind == KindLink) && npmName.MatchString(name) {
					names = append(names, name)
				}
			}
			continue
		}
		if npmName.MatchString(e.Name) && !slices.Contains(npmBundled, e.Name) {
			names = append(names, e.Name)
		}
	}
	return names, ""
}

// pipxVenvDirs returns the directories of pipx's virtual environments:
// $PIPX_HOME/venvs, else ~/.local/share/pipx/venvs and the older
// ~/.local/pipx/venvs.
func (s scanner) pipxVenvDirs() []string {
	if home := s.env.abs("PIPX_HOME"); home != "" {
		return []string{path.Join(home, "venvs")}
	}
	var dirs []string
	for _, dir := range []string{s.env.home(".local/share/pipx/venvs"), s.env.home(".local/pipx/venvs")} {
		if dir != "" {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// pipx reports the packages installed with pipx: the names of the
// directories of its virtual environments.
func (s scanner) pipx() []Detection {
	var detections []Detection
	for _, dir := range s.pipxVenvDirs() {
		entries, found, err := s.fsys.ReadDir(dir, MaxVersionDirs)
		switch {
		case err != nil:
			detections = append(detections, problem("", SourcePipx, dir, err.Error()))
			continue
		case !found:
			continue
		}
		for _, e := range entries {
			if e.Kind == KindDir && pipxName.MatchString(e.Name) && !strings.HasPrefix(e.Name, ".") {
				detections = append(detections, problem("pipx:"+e.Name, SourcePipx, dir, GlobalProblem))
			}
		}
	}
	return detections
}
