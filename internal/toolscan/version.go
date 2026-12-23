package toolscan

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/valise-dev/valise-cli/internal/manifest"
)

// numericVersion is a plain version such as "22", "v22.11.0" or "3.12.4".
var numericVersion = regexp.MustCompile(`^v?([0-9]{1,9})(?:\.([0-9]{1,9}))?(?:\.([0-9]{1,9}))?$`)

// javaVersion is a java version with an optional vendor, as SDKMAN
// ("21.0.5-tem") and asdf ("temurin-21.0.5+11.0.LTS", "openjdk-21") write
// it: the major is captured, and the vendor before or after it.
var javaVersion = regexp.MustCompile(`^(?:([a-z][a-z0-9]*(?:-[a-z][a-z0-9]*)*)-)?([0-9]{1,9})(?:\.[0-9]{1,9})*(?:[+][0-9A-Za-z.]+)?(?:-([a-z][a-z0-9]*))?$`)

// rustChannels are the rustup channels [mise] takes as rust versions.
var rustChannels = []string{"stable", "beta", "nightly"}

// precision is how many parts of a version toolscan keeps for tool: the
// major and minor for the tools whose minors are separate releases, the
// major for the others.
func precision(tool string) int {
	switch tool {
	case "python", "ruby", "go", "rust":
		return 2
	default:
		return 1
	}
}

// normalise returns the version for [mise] of tool for v, as a manager
// wrote it, or the problem that keeps it out. A note says what was
// dropped, such as the vendor of a java version.
func normalise(tool, v string) (version, note, problem string) {
	switch {
	case v == manifest.MiseLatest || v == manifest.MiseLTS:
		return v, "", ""
	case tool == "rust" && slices.Contains(rustChannels, v):
		return v, "", ""
	case tool == "java":
		return normaliseJava(v)
	}
	parts, ok := numericParts(v)
	if !ok {
		return "", "", fmt.Sprintf("version %s is not translated to [mise]", shownVersion(v))
	}
	n := min(precision(tool), len(parts))
	return strings.Join(parts[:n], "."), "", ""
}

// normaliseJava returns the major of a java version, with a note naming
// the vendor dropped.
func normaliseJava(v string) (version, note, problem string) {
	m := javaVersion.FindStringSubmatch(v)
	if m == nil {
		return "", "", fmt.Sprintf("version %s is not translated to [mise]", shownVersion(v))
	}
	major, err := strconv.Atoi(m[2])
	if err != nil {
		return "", "", fmt.Sprintf("version %s is not translated to [mise]", shownVersion(v))
	}
	if vendor := cmp.Or(m[1], m[3]); vendor != "" {
		note = fmt.Sprintf("vendor %s dropped; mise installs its default java", vendor)
	}
	return strconv.Itoa(major), note, ""
}

// numericParts returns the numbers of a plain version, without leading
// zeros, or false when v is not one.
func numericParts(v string) ([]string, bool) {
	m := numericVersion.FindStringSubmatch(v)
	if m == nil {
		return nil, false
	}
	var parts []string
	for _, p := range m[1:] {
		if p == "" {
			break
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, false
		}
		parts = append(parts, strconv.Itoa(n))
	}
	return parts, true
}

// shownVersion returns v quoted when it is a valid [mise] version, which
// is safe to show, or a placeholder.
func shownVersion(v string) string {
	if manifest.CheckMiseVersion(v) != nil {
		return "(unreadable)"
	}
	return strconv.Quote(v)
}

// compareVersions orders versions such as "22" and "3.12" by their
// numbers, the newest first; versions that are not numeric go last.
func compareVersions(a, b string) int {
	pa, okA := numericParts(a)
	pb, okB := numericParts(b)
	if !okA || !okB {
		return cmp.Compare(boolRank(okA), boolRank(okB))
	}
	for i := range min(len(pa), len(pb)) {
		na, _ := strconv.Atoi(pa[i]) // numericParts checked them
		nb, _ := strconv.Atoi(pb[i])
		if c := cmp.Compare(nb, na); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(pb), len(pa))
}

// boolRank orders true before false.
func boolRank(ok bool) int {
	if ok {
		return 0
	}
	return 1
}

// installed reads the directory of installed versions dir: the names of
// its directories (or links to them) that normalise turns into a version
// for tool, unique, the newest first.
func (s scanner) installed(dir, tool string) (versions []string, problem string) {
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
		v, _, p := normalise(tool, e.Name)
		if p == "" && v != manifest.MiseLatest && v != manifest.MiseLTS && !slices.Contains(versions, v) {
			versions = append(versions, v)
		}
	}
	slices.SortFunc(versions, compareVersions)
	return versions, ""
}

// alsoInstalled returns a note listing the versions other than chosen, or
// empty.
func alsoInstalled(versions []string, chosen string) string {
	others := slices.DeleteFunc(slices.Clone(versions), func(v string) bool { return v == chosen })
	if len(others) == 0 {
		return ""
	}
	return "also installed: " + strings.Join(others, ", ")
}

// notes returns the non-empty notes.
func notes(all ...string) []string {
	return slices.DeleteFunc(all, func(n string) bool { return n == "" })
}
