package tomlfile

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/termsafe"
)

// Diagnostic is a problem found in a valise.toml file, located by line and
// column.
type Diagnostic struct {
	File     string
	Line     int
	Column   int
	Severity manifest.Severity
	// Path is the dotted path of the offending value, for example
	// "tools.node" or "firewall.rules[1].port". It is empty for problems
	// that do not belong to a value, such as syntax errors.
	Path    string
	Message string
}

// String formats the diagnostic as "file:line:column: path: message",
// prefixed with "warning: " for warnings. The "path: " part is omitted when
// Path is empty.
func (d Diagnostic) String() string {
	var b strings.Builder
	if d.Severity == manifest.Warning {
		b.WriteString("warning: ")
	}
	// The file name comes from the command line: quote it only if it has
	// characters that are not safe to print. Paths are quoted by QuoteKey
	// and validation messages quote values with %q.
	fmt.Fprintf(&b, "%s:%d:%d: ", termsafe.String(d.File), d.Line, d.Column)
	if d.Path != "" {
		b.WriteString(d.Path)
		b.WriteString(": ")
	}
	b.WriteString(d.Message)
	return b.String()
}

// Diagnostics is a list of diagnostics sorted by line and column.
type Diagnostics []Diagnostic

// HasErrors reports whether any diagnostic is an error.
func (ds Diagnostics) HasErrors() bool {
	return slices.ContainsFunc(ds, func(d Diagnostic) bool {
		return d.Severity == manifest.Error
	})
}

// sort orders diagnostics by line and column, keeping the emission order of
// diagnostics at the same position.
func (ds Diagnostics) sort() {
	slices.SortStableFunc(ds, func(a, b Diagnostic) int {
		return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column))
	})
}
