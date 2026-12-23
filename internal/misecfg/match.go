package misecfg

import (
	"strings"

	"github.com/valise-dev/valise-cli/internal/manifest"
)

// versionSeparators may follow a version prefix in an installed version:
// "22" is satisfied by "22.11.0", "temurin-21" by "temurin-21.0.5+11".
const versionSeparators = ".-+"

// Match reports whether one of installed, the names of the entries of a
// tool's installs directory (<mise data dir>/installs/<tool>/), satisfies
// spec, the version asked for in [mise], and returns the highest such name,
// a version rather than an alias.
//
// "latest" and "lts" are satisfied by any installed version or alias (mise
// keeps symlinks such as "latest" and "lts" next to the versions). Any
// other spec is satisfied by the name equal to it or starting with it
// followed by ".", "-" or "+": "22" matches "22" and "22.11.0", never
// "220". Names starting with "." (mise's own files, such as .mise.backend)
// and empty names are ignored.
func Match(spec string, installed []string) (string, bool) {
	best, found := "", false
	for _, name := range installed {
		if name == "" || strings.HasPrefix(name, ".") || !satisfies(spec, name) {
			continue
		}
		if !found || better(name, best) {
			best, found = name, true
		}
	}
	return best, found
}

// better reports whether the installed name a is to be returned rather
// than b: a version rather than one of the aliases "latest" and "lts",
// which tell no version, else the higher one.
func better(a, b string) bool {
	if aAlias, bAlias := isAlias(a), isAlias(b); aAlias != bAlias {
		return bAlias
	}
	return compareVersions(a, b) > 0
}

// isAlias reports whether name is one of the aliases mise keeps next to
// the versions it installs.
func isAlias(name string) bool {
	return name == manifest.MiseLatest || name == manifest.MiseLTS
}

// satisfies reports whether the installed version name satisfies spec.
func satisfies(spec, name string) bool {
	if spec == manifest.MiseLatest || spec == manifest.MiseLTS {
		return true
	}
	rest, ok := strings.CutPrefix(name, spec)
	return ok && (rest == "" || strings.ContainsRune(versionSeparators, rune(rest[0])))
}

// compareVersions orders version names naturally: runs of digits compare
// as numbers ("22.9" < "22.10"), anything else byte by byte. It returns a
// negative number, zero or a positive number as a is lower than, equal to
// or higher than b.
func compareVersions(a, b string) int {
	for a != "" && b != "" {
		da, db := digitRun(a), digitRun(b)
		if da > 0 && db > 0 {
			if c := compareNumbers(a[:da], b[:db]); c != 0 {
				return c
			}
			a, b = a[da:], b[db:]
			continue
		}
		if a[0] != b[0] {
			return int(a[0]) - int(b[0])
		}
		a, b = a[1:], b[1:]
	}
	return len(a) - len(b)
}

// digitRun returns the number of leading ASCII digits of s.
func digitRun(s string) int {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return n
}

// compareNumbers compares two runs of digits by value, whatever their
// length or leading zeros.
func compareNumbers(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	if len(a) != len(b) {
		return len(a) - len(b)
	}
	return strings.Compare(a, b)
}
