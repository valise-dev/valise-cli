// Package evr parses the package versions of rpm (dnf) and pacman, both of
// the form [epoch:]version-release, such as "1:22.23.1-4.fc45" or
// "2.47.0-1", and gives the version a numeric prefix is matched against.
//
// It does not order versions: dnf and pacman choose the version they
// install themselves, and valise never pins one with them.
package evr

import (
	"errors"
	"fmt"
	"strings"
)

// maxEpochDigits bounds the epoch.
const maxEpochDigits = 9

// EVR is a parsed version.
type EVR struct {
	// Epoch is the digits before ':', empty when there are none.
	Epoch string
	// Version is the upstream version, such as "22.23.1".
	Version string
	// Release is the packaging release after the last '-', such as
	// "4.fc45" or "1".
	Release string
}

// errEmpty is returned by Parse for an empty string.
var errEmpty = errors.New("empty version")

// Parse parses s as [epoch:]version-release. The release is required, as
// rpm and pacman always print one. Only letters, digits and . _ + ~ ^ are
// accepted in the version and the release, so a parsed version has no
// white space, control characters or shell metacharacters.
func Parse(s string) (EVR, error) {
	if s == "" {
		return EVR{}, errEmpty
	}
	var e EVR
	rest := s
	if epoch, after, ok := strings.Cut(s, ":"); ok {
		if epoch == "" || len(epoch) > maxEpochDigits || strings.Trim(epoch, "0123456789") != "" {
			return EVR{}, fmt.Errorf("version %q: invalid epoch", s)
		}
		e.Epoch, rest = epoch, after
	}
	i := strings.LastIndexByte(rest, '-')
	if i < 0 {
		return EVR{}, fmt.Errorf("version %q: no release", s)
	}
	e.Version, e.Release = rest[:i], rest[i+1:]
	if !validPart(e.Version) {
		return EVR{}, fmt.Errorf("version %q: invalid version", s)
	}
	if !validPart(e.Release) {
		return EVR{}, fmt.Errorf("version %q: invalid release", s)
	}
	return e, nil
}

// Valid reports whether s parses as a version.
func Valid(s string) bool {
	_, err := Parse(s)
	return err == nil
}

// Upstream returns the version of s without its epoch and release, such as
// "22.23.1" for "1:22.23.1-4.fc45": the part a numeric prefix such as "22"
// or "22.23" is matched against. It returns s unchanged when s does not
// parse.
func Upstream(s string) string {
	e, err := Parse(s)
	if err != nil {
		return s
	}
	return e.Version
}

// validPart reports whether s is a non-empty version or release made of
// letters, digits and . _ + ~ ^.
func validPart(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
		case strings.ContainsRune("._+~^", r):
		default:
			return false
		}
	}
	return true
}
