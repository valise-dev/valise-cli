// Package catalogcheck validates the tools of a valise.toml manifest against
// the tool catalog: phase 2 of the [tools] validation, after the parser.
//
// It maps manifest tools to catalog requests and catalog errors to manifest
// issues, so neither domain package depends on the other.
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
//     not available with its package manager. The file may be meant for
//     another machine, so these do not make it invalid.
//
// Tools whose version does not parse are only checked for their id and
// service; manifest.Validate reports the version.
func (ch Checker) Check(m *manifest.Manifest) manifest.Issues {
	var issues manifest.Issues
	for _, id := range slices.Sorted(maps.Keys(m.Tools)) {
		tool := m.Tools[id]
		req, versionOK := request(tool)
		if err := ch.Catalog.CheckRequest(id, req); err != nil {
			issues = append(issues, issueOf(manifest.Error, id, tool, err))
			continue
		}
		if ch.Target == nil || !versionOK || !runsOn(tool, ch.Target.OS) {
			continue
		}
		if _, err := ch.Catalog.Resolve(id, req, *ch.Target); err != nil {
			issues = append(issues, issueOf(manifest.Warning, id, tool, err))
		}
	}
	return issues
}

// request maps a manifest tool to a catalog request. It returns false, and
// a request for the default version, when the version does not parse.
func request(t manifest.Tool) (catalog.Request, bool) {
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

// runsOn reports whether the tool applies to the operating system os: its
// platforms list includes os, or is empty.
func runsOn(t manifest.Tool, os string) bool {
	return len(t.Platforms) == 0 || slices.Contains(t.Platforms, manifest.Platform(os))
}

// issueOf turns a resolution error into an issue at the path of the part of
// the tool it is about: the tool (tools.<id>), its version or its service.
func issueOf(severity manifest.Severity, id string, t manifest.Tool, err error) manifest.Issue {
	path := "tools." + manifest.QuoteKey(id)
	switch {
	case errors.Is(err, catalog.ErrNoService):
		path += ".service"
	case errors.Is(err, catalog.ErrUnknownTool), errors.Is(err, catalog.ErrUnavailable):
		// About the tool itself.
	case t.LongForm && t.Version != nil:
		// Every other error is about the version, a key of the tool table
		// in the long form. A default version is reported at the tool.
		path += ".version"
	}
	return manifest.Issue{Severity: severity, Path: path, Message: err.Error()}
}
