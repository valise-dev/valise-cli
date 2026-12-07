package catalog

import (
	"regexp"
	"slices"
	"strings"

	"github.com/valise-dev/valise-cli/internal/platform"
)

// PackageMatch is the tool a package of a package manager belongs to.
type PackageMatch struct {
	ToolID string
	// Major is the major version the package name encodes, such as "16"
	// for "postgresql-16" or "22" for "nodejs22-bin"; empty when the name
	// matches a package without {major}.
	Major string
}

// PackageIndex finds the tool of a package installed with one package
// manager: the reverse of Resolve. Build it with Catalog.PackageIndex.
type PackageIndex struct {
	// exact maps a package (with whether it is a cask) to the ids of the
	// tools that install it under that name, sorted.
	exact map[packageKey][]string
	// versioned are the package templates with {major}, sorted by tool id.
	versioned []versionedTemplate
}

type packageKey struct {
	name string
	cask bool
}

// versionedTemplate is a versioned package name of a tool, such as
// "postgresql-{major}", as a pattern that captures the major.
type versionedTemplate struct {
	toolID  string
	cask    bool
	pattern *regexp.Regexp
}

// PackageIndex returns the index of the packages of every tool that can be
// installed with manager on the operating system os (Tool.Supports): with
// apt its package, its distribution package (apt.distro) and its versioned
// package; with dnf and pacman the package and the versioned package of
// their section; with brew the formula (or cask) and the versioned
// formula. A versioned name with {major} matches any major, such as
// "postgresql-16" or "nodejs22-bin".
func (c *Catalog) PackageIndex(manager platform.ManagerName, os string) PackageIndex {
	ix := PackageIndex{exact: map[packageKey][]string{}}
	for _, id := range c.ToolIDs() {
		t := c.Tools[id]
		if !t.Supports(manager, os) {
			continue
		}
		names, versioned, cask := t.packageNames(manager)
		for _, n := range names {
			ix.add(packageKey{name: n, cask: cask}, id)
		}
		if versioned == "" {
			continue
		}
		if !strings.Contains(versioned, MajorVar) {
			ix.add(packageKey{name: versioned, cask: cask}, id)
			continue
		}
		pattern := "^" + strings.ReplaceAll(regexp.QuoteMeta(versioned), regexp.QuoteMeta(MajorVar), "([0-9]+)") + "$"
		ix.versioned = append(ix.versioned, versionedTemplate{toolID: id, cask: cask, pattern: regexp.MustCompile(pattern)})
	}
	return ix
}

// packageNames returns the fixed package names of t for manager, its
// versioned name (maybe with {major}) and whether they are casks.
func (t Tool) packageNames(manager platform.ManagerName) (names []string, versioned string, cask bool) {
	switch {
	case manager == platform.ManagerAPT && t.APT != nil:
		names = []string{t.APT.Package}
		if t.APT.Distro != "" {
			names = append(names, t.APT.Distro)
		}
		return names, t.APT.Versioned, false
	case manager == platform.ManagerBrew && t.Brew != nil:
		return []string{t.Brew.Formula}, t.Brew.Versioned, t.Brew.Cask
	case t.Native(manager) != nil:
		n := t.Native(manager)
		return []string{n.Package}, n.Versioned, false
	}
	return nil, "", false
}

func (ix PackageIndex) add(k packageKey, id string) {
	if !slices.Contains(ix.exact[k], id) {
		ix.exact[k] = append(ix.exact[k], id)
	}
}

// Lookup returns the tool of the package name (a cask when cask is true).
// A name several tools share is matched deterministically: a fixed name
// wins over a versioned one, and among equals the smallest tool id wins.
// It returns false when no tool installs the package.
func (ix PackageIndex) Lookup(name string, cask bool) (PackageMatch, bool) {
	if ids := ix.exact[packageKey{name: name, cask: cask}]; len(ids) > 0 {
		return PackageMatch{ToolID: ids[0]}, true
	}
	for _, v := range ix.versioned {
		if v.cask != cask {
			continue
		}
		if m := v.pattern.FindStringSubmatch(name); m != nil && validPrefix(m[1]) {
			return PackageMatch{ToolID: v.toolID, Major: m[1]}, true
		}
	}
	return PackageMatch{}, false
}
