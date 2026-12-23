// Package machinecheck compares this machine with a valise.toml manifest:
// whether each tool is installed with the version asked for, and whether
// each service is enabled and running (catalog spec §6).
//
// It is an application-level package like catalogcheck and plan: it reads
// the manifest, the catalog and the plan that Build makes for this
// machine, so a tool maps to the same package and service as in plan and
// unpack. It runs nothing: what is installed comes through the Machine
// port, implemented outside this package (internal/pkgquery). Expect says
// what the file asks of the machine, Inspect reads the machine through
// the port, and Compare, which is pure, compares both.
package machinecheck

import (
	"maps"
	"slices"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/catalogcheck"
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/plan"
)

// Machine reads what is installed on this machine. It only asks: it never
// changes the machine. The implementation asks the package manager
// (dpkg-query, brew), the service manager (systemctl, brew services) and
// PATH.
type Machine interface {
	// Installed returns the installed version of each of queries that is
	// installed; a package that is not installed is absent from the map.
	// The error is for a query that could not be made or whose answer
	// could not be understood, never for a package that is not installed.
	Installed(queries []plan.Query) (map[plan.Query]string, error)
	// Service returns the state of the service name: the systemd unit
	// with apt, the brew services name with brew. The error is for a
	// state that could not be read.
	Service(name string) (ServiceState, error)
	// LookPath searches for the program name in PATH and returns its
	// absolute path; any error means it was not found.
	LookPath(name string) (string, error)
}

// ServiceState is what the service manager says about a service.
type ServiceState struct {
	// Enabled is true when the service starts on its own: at boot with
	// systemd, at login with brew services.
	Enabled bool
	// Running is true when the service is running now.
	Running bool
	// Detail is what the service manager answered, for display, such as
	// "disabled, inactive".
	Detail string
}

// Expected is what a manifest asks of this machine, resolved for its
// target by plan.Build.
type Expected struct {
	// Tools are every tool of the manifest, sorted by id.
	Tools []Tool
	// Services are the services to be enabled and running, sorted by tool
	// id.
	Services []Service
	// Mise are the tools of [mise] that valise installs, sorted by name
	// (manifest.Mise.Entries).
	Mise []manifest.MiseTool
	// NotCompared names the manifest sections present in the file that
	// are not compared yet, such as "shell" or "env_vars".
	NotCompared []string
}

// miseSection is the name of the [mise] section in plan.PresentSections.
const miseSection = "mise"

// Placement tells how a tool of the manifest applies to this machine.
type Placement int

// Placements of a tool.
const (
	// Placed means the tool has a package on this machine, to compare.
	Placed Placement = iota
	// SkippedByPlatform means the platforms of the tool leave out the
	// operating system of this machine.
	SkippedByPlatform
	// Unavailable means the tool cannot be installed on this machine, such
	// as one not available with its package manager; check warns about it.
	Unavailable
)

// Tool is what the manifest asks for one tool on this machine.
type Tool struct {
	ID        string
	Placement Placement
	// Package is the package that installs the tool, as plan resolves it,
	// when Placement is Placed.
	Package plan.Query
	// Requested is the version asked for, for display: "latest",
	// "system", "22", "16.4" or "lts (26)".
	Requested string
	// Prefix is the version prefix the installed version must have, such
	// as "22" or "16.4"; empty accepts any version ("latest", "system").
	Prefix string
	// Command is the program the tool puts in PATH, from the catalog, or
	// empty.
	Command string
}

// Service is a service the manifest asks to be enabled and running.
type Service struct {
	ToolID string
	// Name is the systemd unit or the brew services name.
	Name string
}

// Expect returns what the manifest m asks of this machine: its tools, as
// the plan p that plan.Build made of m for this machine resolves them,
// with their commands from the catalog c, the services of p, the [mise]
// tools and the sections that are not compared. A tool of m that p neither installs nor
// skips cannot be installed here: it is Unavailable.
func Expect(m *manifest.Manifest, c *catalog.Catalog, p plan.Plan) Expected {
	packages := map[string]plan.Package{}
	for _, pkg := range p.Packages {
		packages[pkg.ToolID] = pkg
	}
	var e Expected
	for _, id := range slices.Sorted(maps.Keys(m.Tools)) {
		ct, _ := c.Tool(id)
		t := Tool{ID: id, Command: ct.Command}
		pkg, placed := packages[id]
		switch {
		case slices.Contains(p.Skipped, id):
			t.Placement = SkippedByPlatform
		case placed:
			t.Package = plan.Query{Name: pkg.Name, Cask: pkg.Cask}
			t.Requested, t.Prefix = requested(m.Tools[id], ct)
		default:
			t.Placement = Unavailable
		}
		e.Tools = append(e.Tools, t)
	}
	for _, s := range p.Services {
		e.Services = append(e.Services, Service{ToolID: s.ToolID, Name: s.Name})
	}
	if m.Mise != nil {
		e.Mise = m.Mise.Entries()
	}
	// check does not compare the user configuration yet, not even the
	// sections that plan handles; it compares [mise].
	for _, s := range plan.PresentSections(m) {
		if s != miseSection {
			e.NotCompared = append(e.NotCompared, s)
		}
	}
	return e
}

// requested returns the version asked for the tool t, for display, and the
// prefix the installed version must have: the numeric version, the LTS
// major of the catalog tool ct for "lts", none for "latest" and "system".
func requested(t manifest.Tool, ct catalog.Tool) (shown, prefix string) {
	req, _ := catalogcheck.Request(t)
	switch req.Kind {
	case catalog.RequestLTS:
		return "lts (" + ct.Versions.LTS + ")", ct.Versions.LTS
	case catalog.RequestPrefix:
		return req.Prefix, req.Prefix
	case catalog.RequestLatest:
		return string(catalog.DefaultLatest), ""
	case catalog.RequestSystem:
		return string(catalog.DefaultSystem), ""
	default:
		return string(ct.Versions.Default), ""
	}
}
