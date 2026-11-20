// Package catalogcheck validates the tools of a valise.toml manifest against
// the tool catalog: phase 2 of the [tools] validation, after the parser.
//
// It maps manifest tools to catalog requests and catalog errors to manifest
// issues, so neither domain package depends on the other. Request, RunsOn and
// IssuePath are exported for the other packages that bridge both, such as
// plan.
package catalogcheck

import (
	"errors"
	"maps"
	"slices"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/manifest"
)

// Checker checks manifest tools against a catalog.
type Checker struct {
	Catalog *catalog.Catalog
	// Target is the platform of this machine, or nil to skip the checks
	// that depend on it (when it cannot be detected or is not supported).
	Target *catalog.Target
}

// Check returns the issues of the tools of m, sorted by tool id:
//
//   - errors, whatever the platform: an unknown tool (with a "did you
//     mean" suggestion), "lts" on a tool without LTS, a numeric version on
//     a tool without versioned packages, service = true on a tool without
//     a service;
//   - warnings, when Target is set and the tool is not restricted to other
//     platforms: a tool that cannot be resolved for the target, such as one
//     not available with its package manager, and the warnings of a tool
//     that resolves, such as "latest" falling back to the distribution
//     package. The file may be meant for another machine, so these do not
//     make it invalid.
//
// Tools whose version does not parse are only checked for their id and
// service; manifest.Validate reports the version.
func (ch Checker) Check(m *manifest.Manifest) manifest.Issues {
	var issues manifest.Issues
	for _, id := range slices.Sorted(maps.Keys(m.Tools)) {
		tool := m.Tools[id]
		req, versionOK := Request(tool)
		if err := ch.Catalog.CheckRequest(id, req); err != nil {
			issues = append(issues, issueOf(manifest.Error, id, tool, err))
			continue
		}
		if ch.Target == nil || !versionOK || !RunsOn(tool, ch.Target.OS) {
			continue
		}
		step, err := ch.Catalog.Resolve(id, req, *ch.Target)
		if err != nil {
			issues = append(issues, issueOf(manifest.Warning, id, tool, err))
			continue
		}
		for _, w := range step.Warnings {
			issues = append(issues, manifest.Issue{Severity: manifest.Warning, Path: IssuePath(id, tool, nil), Message: w})
		}
	}
	return issues
}

// Request maps a manifest tool to a catalog request. It returns false, and
// a request for the default version, when the version does not parse.
func Request(t manifest.Tool) (catalog.Request, bool) {
	req := catalog.Request{Service: t.Service}
	if t.Version == nil {
		return req, true
	}
	v, err := manifest.ParseVersion(*t.Version)
	if err != nil {
		return req, false
	}
	switch v.Kind {
	case manifest.VersionLatest:
		req.Kind = catalog.RequestLatest
	case manifest.VersionLTS:
		req.Kind = catalog.RequestLTS
	case manifest.VersionSystem:
		req.Kind = catalog.RequestSystem
	case manifest.VersionPrefix:
		req.Kind, req.Prefix = catalog.RequestPrefix, v.Prefix
	}
	return req, true
}

// RunsOn reports whether the tool applies to the operating system os: its
// platforms list includes os, or is empty.
func RunsOn(t manifest.Tool, os string) bool {
	return len(t.Platforms) == 0 || slices.Contains(t.Platforms, manifest.Platform(os))
}

// issueOf turns a resolution error into an issue at IssuePath.
func issueOf(severity manifest.Severity, id string, t manifest.Tool, err error) manifest.Issue {
	return manifest.Issue{Severity: severity, Path: IssuePath(id, t, err), Message: err.Error()}
}

// ServicePath returns the path of the service key of the tool id, such as
// "tools.postgresql.service".
func ServicePath(id string) string {
	return toolPath(id) + ".service"
}

// toolPath returns the path of the tool id, such as "tools.node".
func toolPath(id string) string {
	return "tools." + manifest.QuoteKey(id)
}

// IssuePath returns the path of the part of the tool id that the resolution
// error err is about: the tool (tools.<id>) for an unknown or unavailable
// tool, its service, or else its version when the tool is written as a
// table with a version. A nil err, such as for a warning of a resolved step,
// is about the version too.
func IssuePath(id string, t manifest.Tool, err error) string {
	path := toolPath(id)
	switch {
	case errors.Is(err, catalog.ErrNoService):
		return ServicePath(id)
	case errors.Is(err, catalog.ErrUnknownTool), errors.Is(err, catalog.ErrUnavailable):
		// About the tool itself.
	case t.LongForm && t.Version != nil:
		// Every other error is about the version, a key of the tool table
		// in the long form. A default version is reported at the tool.
		path += ".version"
	}
	return path
}
