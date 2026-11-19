package manifest

import (
	"fmt"
	"strings"
)

// VersionKind tells how a tool version is selected.
type VersionKind int

// Version kinds.
const (
	// VersionLatest is the newest version offered by the package manager.
	VersionLatest VersionKind = iota + 1
	// VersionLTS is the long-term support line, when the catalog defines one.
	VersionLTS
	// VersionSystem is the version shipped by the system package manager.
	VersionSystem
	// VersionPrefix is the newest version starting with a numeric prefix.
	VersionPrefix
)

// Version is a tool version requirement: a keyword or a numeric prefix.
type Version struct {
	Kind VersionKind
	// Prefix holds the numeric prefix ("22", "22.11", "22.11.0") when Kind is
	// VersionPrefix, and is empty otherwise.
	Prefix string
}

// String returns the version as written in valise.toml.
func (v Version) String() string {
	switch v.Kind {
	case VersionLatest:
		return "latest"
	case VersionLTS:
		return "lts"
	case VersionSystem:
		return "system"
	case VersionPrefix:
		return v.Prefix
	default:
		return ""
	}
}

// InvalidVersionError reports a version string that is not accepted.
type InvalidVersionError struct {
	Value string
}

func (e *InvalidVersionError) Error() string {
	return fmt.Sprintf("invalid version %q; use \"latest\", \"lts\", \"system\" or a number like \"22\" or \"22.11\"", e.Value)
}

// maxVersionParts is the number of components allowed in a numeric prefix
// (major.minor.patch).
const maxVersionParts = 3

// ParseVersion parses a tool version: "latest", "lts", "system" or a numeric
// prefix with one to three dot-separated components ("22", "22.11",
// "22.11.0"). Ranges and wildcards are not accepted, nor components with
// leading zeros such as "016" or "16.04" ("0" alone is fine).
func ParseVersion(s string) (Version, error) {
	switch s {
	case "latest":
		return Version{Kind: VersionLatest}, nil
	case "lts":
		return Version{Kind: VersionLTS}, nil
	case "system":
		return Version{Kind: VersionSystem}, nil
	}
	parts := strings.Split(s, ".")
	if len(parts) > maxVersionParts {
		return Version{}, &InvalidVersionError{Value: s}
	}
	for _, p := range parts {
		if !isDigits(p) || len(p) > 1 && p[0] == '0' {
			return Version{}, &InvalidVersionError{Value: s}
		}
	}
	return Version{Kind: VersionPrefix, Prefix: s}, nil
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
