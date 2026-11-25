// Package debversion parses and orders Debian package versions
// ([epoch:]upstream_version[-debian_revision]) the way dpkg does, so that
// the newest of the versions apt offers can be chosen without running
// dpkg --compare-versions.
package debversion

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// maxEpochDigits bounds the epoch so that it always fits in an int.
const maxEpochDigits = 9

// Version is a parsed Debian version.
type Version struct {
	// Epoch is the number before the first ':', 0 when there is none.
	Epoch int
	// Upstream is the upstream version: it starts with a digit.
	Upstream string
	// Revision is the Debian revision after the last '-', empty when there
	// is none.
	Revision string
}

// errEmpty is returned by Parse for an empty string.
var errEmpty = errors.New("empty version")

// Parse parses s as a Debian version. It is stricter than dpkg: the
// upstream version must start with a digit, and only the characters Debian
// policy allows are accepted (letters, digits and . + ~, plus - when there
// is a revision and : when there is an epoch), so a parsed version is safe
// to pass as part of a command argument.
func Parse(s string) (Version, error) {
	if s == "" {
		return Version{}, errEmpty
	}
	var v Version
	rest := s
	hasEpoch := false
	if i := strings.IndexByte(s, ':'); i >= 0 {
		epoch := s[:i]
		if epoch == "" || len(epoch) > maxEpochDigits || !allDigits(epoch) {
			return Version{}, fmt.Errorf("version %q: invalid epoch", s)
		}
		n, err := strconv.Atoi(epoch)
		if err != nil {
			return Version{}, fmt.Errorf("version %q: invalid epoch: %w", s, err)
		}
		v.Epoch, rest, hasEpoch = n, s[i+1:], true
	}
	v.Upstream = rest
	hasRevision := false
	if i := strings.LastIndexByte(rest, '-'); i >= 0 {
		v.Upstream, v.Revision, hasRevision = rest[:i], rest[i+1:], true
		if v.Revision == "" || !validChars(v.Revision, "") {
			return Version{}, fmt.Errorf("version %q: invalid revision", s)
		}
	}
	extra := ""
	if hasRevision {
		extra += "-"
	}
	if hasEpoch {
		extra += ":"
	}
	if v.Upstream == "" || !isDigit(v.Upstream[0]) || !validChars(v.Upstream, extra) {
		return Version{}, fmt.Errorf("version %q: invalid upstream version", s)
	}
	return v, nil
}

// Valid reports whether s parses as a Debian version.
func Valid(s string) bool {
	_, err := Parse(s)
	return err == nil
}

// Compare returns -1, 0 or +1 when v is older than, equal to or newer than
// w, in the order of dpkg --compare-versions. An absent revision equals the
// revision "0".
func (v Version) Compare(w Version) int {
	switch {
	case v.Epoch < w.Epoch:
		return -1
	case v.Epoch > w.Epoch:
		return 1
	}
	if c := compareFragment(v.Upstream, w.Upstream); c != 0 {
		return c
	}
	return compareFragment(v.Revision, w.Revision)
}

// compareFragment compares an upstream version or a revision as dpkg's
// verrevcmp does: alternately the longest leading non-digit parts,
// character by character (with '~' before everything, even the end, and
// letters before other characters), and the longest leading digit parts,
// numerically.
func compareFragment(a, b string) int {
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		for (i < len(a) && !isDigit(a[i])) || (j < len(b) && !isDigit(b[j])) {
			ac, bc := order(a, i), order(b, j)
			if ac != bc {
				return sign(ac - bc)
			}
			i++
			j++
		}
		for i < len(a) && a[i] == '0' {
			i++
		}
		for j < len(b) && b[j] == '0' {
			j++
		}
		firstDiff := 0
		for i < len(a) && isDigit(a[i]) && j < len(b) && isDigit(b[j]) {
			if firstDiff == 0 {
				firstDiff = int(a[i]) - int(b[j])
			}
			i++
			j++
		}
		if i < len(a) && isDigit(a[i]) {
			return 1
		}
		if j < len(b) && isDigit(b[j]) {
			return -1
		}
		if firstDiff != 0 {
			return sign(firstDiff)
		}
	}
	return 0
}

// order is the weight of the character at s[i] in a non-digit part: the
// end of s and digits weigh 0, '~' sorts before them, letters after them,
// and any other character after the letters.
func order(s string, i int) int {
	if i >= len(s) {
		return 0
	}
	c := s[i]
	switch {
	case isDigit(c):
		return 0
	case isLetter(c):
		return int(c)
	case c == '~':
		return -1
	default:
		return int(c) + 256
	}
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}

func isDigit(c byte) bool  { return c >= '0' && c <= '9' }
func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

func allDigits(s string) bool {
	for i := range len(s) {
		if !isDigit(s[i]) {
			return false
		}
	}
	return true
}

// validChars reports whether every character of s is a letter, a digit, one
// of ". + ~" or one of extra.
func validChars(s, extra string) bool {
	for i := range len(s) {
		c := s[i]
		if isDigit(c) || isLetter(c) || strings.IndexByte(".+~"+extra, c) >= 0 {
			continue
		}
		return false
	}
	return true
}
