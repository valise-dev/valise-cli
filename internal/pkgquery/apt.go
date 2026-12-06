package pkgquery

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/valise-dev/valise-cli/internal/debversion"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// aptCache is the apt program that reads the package indexes.
const aptCache = "apt-cache"

// aptTimeout bounds one apt-cache run; it reads local files and usually
// takes well under a second.
const aptTimeout = 10 * time.Second

// aptEnv makes apt-cache print untranslated output in a fixed format.
var aptEnv = []string{"LC_ALL=C"}

// aptListsDir holds the package lists apt-get update downloads.
const aptListsDir = "/var/lib/apt/lists"

// aptPackagesIndex is in the name of every list of binary packages, such
// as "deb.debian.org_debian_dists_trixie_main_binary-amd64_Packages.lz4".
const aptPackagesIndex = "_Packages"

// DirReader lists directories. platform.OSSystem implements it.
type DirReader interface {
	// ReadDir returns the entries of the directory at path. A missing
	// directory is reported with an error wrapping fs.ErrNotExist.
	ReadDir(path string) ([]fs.DirEntry, error)
}

// APT queries apt with apt-cache madison, which lists every version of a
// package in the configured repositories with the repository it comes
// from. It reads the local package lists: the versions are those of the
// last apt-get update.
type APT struct {
	Runner Runner
	// Lists reads the directory of the package lists, for IndexEmpty;
	// nil means it cannot be told.
	Lists DirReader
}

var (
	_ plan.Querier      = APT{}
	_ plan.IndexChecker = APT{}
)

// IndexEmpty reports whether apt has no list of binary packages, as on a
// fresh Debian or Ubuntu image or after they were removed: then apt-cache
// madison finds no package at all. A missing lists directory counts as
// empty; any other error reading it means it cannot be told, so false.
func (a APT) IndexEmpty() bool {
	if a.Lists == nil {
		return false
	}
	entries, err := a.Lists.ReadDir(aptListsDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	return !slices.ContainsFunc(entries, func(e fs.DirEntry) bool {
		return strings.Contains(e.Name(), aptPackagesIndex)
	})
}

// Available runs apt-cache madison once for all queries. Unknown packages,
// and virtual packages without versions, are absent from the result.
func (a APT) Available(queries []plan.Query) (map[plan.Query][]plan.Available, error) {
	if len(queries) == 0 {
		return map[plan.Query][]plan.Available{}, nil
	}
	if err := checkNames(queries); err != nil {
		return nil, err
	}
	path, err := a.Runner.LookPath(aptCache)
	if err != nil {
		return nil, fmt.Errorf("%s not found: %w", aptCache, err)
	}
	names := make([]string, 0, len(queries))
	for _, q := range queries {
		names = append(names, q.Name)
	}
	slices.Sort(names)
	names = slices.Compact(names)
	// "--" ends the options: apt-cache takes every following word as a
	// package name, exactly (madison does not expand patterns).
	args := append([]string{"madison", "--"}, names...)
	out, err := a.Runner.OutputWith(platform.CommandOptions{Env: aptEnv, Timeout: aptTimeout}, path, args...)
	if err != nil {
		return nil, describe(err)
	}
	byName, err := parseMadison(string(out))
	if err != nil {
		return nil, err
	}
	result := map[plan.Query][]plan.Available{}
	for _, q := range queries {
		if versions := byName[q.Name]; len(versions) > 0 {
			result[q] = versions
		}
	}
	return result, nil
}

// parseMadison parses the output of apt-cache madison, one version per
// line:
//
//	git | 1:2.47.3-0+deb13u1 | https://deb.debian.org/debian trixie/main amd64 Packages
//
// Fields are separated by '|' and padded with spaces. Lines of source
// packages (ending in "Sources") are skipped: they are not installable.
// Lines that do not have this form, or whose version is not a valid Debian
// version, are ignored; the output is unexpected only when it has text and
// no line has this form.
func parseMadison(out string) (map[string][]plan.Available, error) {
	result := map[string][]plan.Available{}
	understood, text := false, false
	for line := range strings.Lines(out) {
		if strings.TrimSpace(line) == "" {
			continue
		}
		text = true
		name, version, source, suite, kind, ok := madisonFields(line)
		if !ok {
			continue
		}
		understood = true
		if kind != "Packages" {
			continue
		}
		result[name] = append(result[name], plan.Available{Version: version, Source: source, Suite: suite})
	}
	if text && !understood {
		return nil, errors.New("unexpected output from apt-cache madison")
	}
	return result, nil
}

// madisonFields splits one madison line into the package name, its
// version, the repository URI, the suite and the kind of index ("Packages"
// or "Sources"). The suite is the part before '/' of the field after the
// URI, such as "trixie-backports" for "trixie-backports/main"; it is empty
// when the line has no such field.
func madisonFields(line string) (name, version, source, suite, kind string, ok bool) {
	parts := strings.Split(line, "|")
	if len(parts) != 3 {
		return "", "", "", "", "", false
	}
	name, version = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	where := strings.Fields(parts[2])
	if name == "" || len(where) < 2 || strings.ContainsFunc(name, isSpaceOrControl) || !debversion.Valid(version) {
		return "", "", "", "", "", false
	}
	if len(where) > 2 {
		suite, _, _ = strings.Cut(where[1], "/")
	}
	return name, version, where[0], suite, where[len(where)-1], true
}
