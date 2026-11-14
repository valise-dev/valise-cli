package manifest

import (
	"fmt"
	"regexp"
	"strconv"
)

// Severity tells whether an Issue blocks loading the manifest.
type Severity int

// Severities.
const (
	// Error makes the manifest invalid.
	Error Severity = iota
	// Warning is reported but does not prevent loading the manifest.
	Warning
)

// String returns "error" or "warning".
func (s Severity) String() string {
	if s == Warning {
		return "warning"
	}
	return "error"
}

// Issue is a problem found while validating a manifest.
type Issue struct {
	Severity Severity
	// Path locates the offending value in dotted notation with indices,
	// for example "tools.node", "env_vars.API_TOKEN" or
	// "firewall.rules[1].port". Map keys that are not bare TOML keys are
	// quoted (see QuoteKey).
	Path    string
	Message string
}

// Issues is a list of validation issues.
type Issues []Issue

// HasErrors reports whether any issue is an error.
func (is Issues) HasErrors() bool {
	for _, i := range is {
		if i.Severity == Error {
			return true
		}
	}
	return false
}

var bareKey = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// QuoteKey formats a key as an Issue path segment. Bare keys are returned as
// they are; any other key (for example one containing a dot) is quoted so
// that paths stay unambiguous.
func QuoteKey(k string) string {
	if bareKey.MatchString(k) {
		return k
	}
	return strconv.Quote(k)
}

// child returns the path of key k under path p.
func child(p, k string) string {
	if p == "" {
		return QuoteKey(k)
	}
	return p + "." + QuoteKey(k)
}

// index returns the path of element i of the array at path p.
func index(p string, i int) string {
	return fmt.Sprintf("%s[%d]", p, i)
}
