package packing

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/secrets"
)

// This file is the policy for the strings pack writes besides tool ids:
// none may look like a secret, and each must be valid in valise.toml.

// secretReason returns why s is left out when it looks like a secret, or
// "" when it does not. It names only the kind found.
func secretReason(s string) string {
	findings := secrets.Scan(s)
	if len(findings) == 0 {
		return ""
	}
	return fmt.Sprintf("looks like a %s", findings[0].Kind)
}

// checkIdentity returns the values of id that pack may write and the
// ones it leaves out, with notes. The credentials of a dotfiles URL are
// removed and the URL kept; any value that then looks like a secret, or
// that valise.toml would reject, is left out.
func checkIdentity(id Identity) (Identity, []LeftOut, []Note) {
	var kept Identity
	var leftOut []LeftOut
	var notes []Note
	for _, f := range IdentityFields() {
		v := id.Get(f)
		if v == "" {
			continue
		}
		if !utf8.ValidString(v) {
			leftOut = append(leftOut, LeftOut{Field: string(f), Reason: "not valid UTF-8"})
			continue
		}
		if f == FieldDotfiles && strings.Contains(v, "://") && strings.ContainsAny(v, "?#") {
			// A query or a fragment may hold a token, and a repository
			// URL needs neither.
			leftOut = append(leftOut, LeftOut{Field: string(f), Reason: "URL has a query or fragment"})
			continue
		}
		if f == FieldDotfiles && secrets.AmbiguousUserinfo(v) {
			// Rewriting it could change the host: leave it out.
			leftOut = append(leftOut, LeftOut{Field: string(f), Reason: "URL is ambiguous: it may contain credentials"})
			continue
		}
		if f == FieldDotfiles {
			if stripped, ok := secrets.StripUserinfo(v); ok {
				v = stripped
				notes = append(notes, Note{"dotfiles", "credentials removed from the source URL; they are never written"})
			}
		}
		if reason := secretReason(v); reason != "" {
			leftOut = append(leftOut, LeftOut{Field: string(f), Reason: reason})
			continue
		}
		if reason := invalidReason(f, v); reason != "" {
			leftOut = append(leftOut, LeftOut{Field: string(f), Reason: reason})
			continue
		}
		kept = kept.With(f, v)
	}
	return kept, leftOut, notes
}

// invalidReasons are the reasons invalidReason gives, by field: they never
// hold the value, which the review would show.
var invalidReasons = map[Field]string{
	FieldShell:     "not a supported shell",
	FieldGitName:   "not a valid name (1 to 100 characters, no control characters or markers)",
	FieldGitEmail:  "not a valid email",
	FieldGitBranch: "not a valid branch name",
	FieldDotfiles:  "not a valid dotfiles source (a path, an https:// URL or a git@ address)",
}

// invalidReason returns why valise.toml rejects v as the value of f, or
// "" when it accepts it.
func invalidReason(f Field, v string) string {
	m := identityManifest(Identity{}.With(f, v))
	for _, issue := range m.Validate() {
		if issue.Severity == manifest.Error && strings.HasPrefix(issue.Path, f.Section()) {
			return invalidReasons[f]
		}
	}
	return ""
}

// checkHeader returns the lines of header that do not look like a
// secret, and the others as left out.
func checkHeader(header []string) ([]string, []LeftOut) {
	var kept []string
	var leftOut []LeftOut
	for _, line := range header {
		reason := secretReason(line)
		if !utf8.ValidString(line) {
			reason = "not valid UTF-8"
		}
		if reason != "" {
			leftOut = append(leftOut, LeftOut{Field: "header", Reason: reason})
			continue
		}
		kept = append(kept, line)
	}
	return kept, leftOut
}

// identityManifest returns a manifest of schema 1 with the sections of
// the values of id that are not empty.
func identityManifest(id Identity) *manifest.Manifest {
	schema := int64(manifest.SupportedSchema)
	m := &manifest.Manifest{Valise: &manifest.Valise{Schema: &schema}}
	addIdentity(m, id)
	return m
}

// addIdentity adds to m the sections of the values of id that are not
// empty: [shell], [git] and [dotfiles], whose mode is left to its
// default.
func addIdentity(m *manifest.Manifest, id Identity) {
	if id.Shell != "" {
		shell := manifest.ShellName(id.Shell)
		m.Shell = &manifest.Shell{Default: &shell}
	}
	if id.GitName != "" || id.GitEmail != "" || id.GitDefaultBranch != "" {
		m.Git = &manifest.Git{Name: ptr(id.GitName), Email: ptr(id.GitEmail), DefaultBranch: ptr(id.GitDefaultBranch)}
	}
	if id.Dotfiles != "" {
		m.Dotfiles = &manifest.Dotfiles{Source: ptr(id.Dotfiles)}
	}
}

// ptr returns a pointer to s, or nil when s is empty.
func ptr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
