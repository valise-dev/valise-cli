package machinecheck

import (
	"cmp"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/plan"
)

// State is what Inspect read from the machine.
type State struct {
	// Installed holds the installed version of each package that is
	// installed. It is nil when InstalledErr is set.
	Installed map[plan.Query]string
	// InstalledErr is why the installed packages could not be read.
	InstalledErr error
	// Commands holds the path of each command found in PATH, looked for
	// only for the tools whose package is not installed.
	Commands map[string]string
	// Services holds the state of each service that could be read.
	Services map[string]ServiceState
	// ServiceErrs holds why the state of a service could not be read.
	ServiceErrs map[string]error
	// Mise is what InspectMise read from the files of mise; Inspect does
	// not fill it.
	Mise MiseState
	// FoundVia holds, by tool name (a tool id or a mise registry short
	// name, such as "node"), where the tool was found installed without
	// mise: under a version manager or by hand, the one valise pack would
	// write first. Inspect does not fill it.
	FoundVia map[string][]Install
}

// Install is a tool found installed without mise, and where its programs
// are.
type Install struct {
	Via FoundVia
	// Dirs are the absolute paths, directories or programs, under which
	// the programs of this install are, such as ~/.nvm or
	// /usr/local/bin/node.
	Dirs []string
}

// holds reports whether the absolute path file is one of the Dirs of i or
// under one of them.
func (i Install) holds(file string) bool {
	if !path.IsAbs(file) {
		return false
	}
	file = path.Clean(file)
	return slices.ContainsFunc(i.Dirs, func(dir string) bool {
		if !path.IsAbs(dir) {
			return false
		}
		dir = path.Clean(dir)
		return file == dir || strings.HasPrefix(file, strings.TrimSuffix(dir, "/")+"/")
	})
}

// firstVia returns where the first of installs was found, or the zero
// value when there is none.
func firstVia(installs []Install) FoundVia {
	if len(installs) == 0 {
		return FoundVia{}
	}
	return installs[0].Via
}

// viaHolding returns where the first of installs whose Dirs hold the
// command found at commandPath was found; false when none does.
func viaHolding(installs []Install, commandPath string) (FoundVia, bool) {
	i := slices.IndexFunc(installs, func(in Install) bool { return in.holds(commandPath) })
	if i < 0 {
		return FoundVia{}, false
	}
	return installs[i].Via, true
}

// FoundVia is where a tool was found installed without mise.
type FoundVia struct {
	// Source is the version manager, such as "nvm", or Manual for an
	// install by hand.
	Source string
	// Path is the absolute path of the file the tool was read from, such
	// as ~/.nvm/alias/default.
	Path string
}

// Manual is the Source of FoundVia for an install by hand, such as
// /usr/local/go.
const Manual = "manual"

// Found reports whether the tool was found installed without mise.
func (f FoundVia) Found() bool { return f.Source != "" }

// Inspect reads from machine what Compare needs for e: the installed
// versions of the packages of e, in one query; the commands of the tools
// whose package is not installed; the state of each service of e. It does
// not look for commands when the packages could not be read.
func Inspect(e Expected, machine Machine) State {
	var queries []plan.Query
	for _, t := range e.Tools {
		if t.Placement == Placed {
			queries = append(queries, t.Package)
		}
	}
	slices.SortFunc(queries, compareQueries)
	queries = slices.Compact(queries)

	s := State{Commands: map[string]string{}, Services: map[string]ServiceState{}, ServiceErrs: map[string]error{}}
	if len(queries) > 0 {
		s.Installed, s.InstalledErr = machine.Installed(queries)
	}
	if s.InstalledErr == nil {
		for _, t := range e.Tools {
			if _, installed := s.Installed[t.Package]; t.Placement != Placed || installed || t.Command == "" {
				continue
			}
			if path, err := machine.LookPath(t.Command); err == nil {
				s.Commands[t.Command] = path
			}
		}
	}
	for _, svc := range e.Services {
		state, err := machine.Service(svc.Name)
		if err != nil {
			s.ServiceErrs[svc.Name] = err
			continue
		}
		s.Services[svc.Name] = state
	}
	return s
}

func compareQueries(a, b plan.Query) int {
	if c := cmp.Compare(a.Name, b.Name); c != 0 {
		return c
	}
	switch {
	case a.Cask == b.Cask:
		return 0
	case b.Cask:
		return -1
	}
	return 1
}

// ToolStatus is the result of comparing one tool.
type ToolStatus int

// Results of comparing a tool. Missing and DifferentVersion make the
// machine differ from the file; NotManaged and FoundElsewhere are
// warnings; Skipped, NotAvailable and ManagedByMise are informative.
const (
	// OK means the package is installed with a version that matches.
	OK ToolStatus = iota
	// Missing means the package is not installed, nor the command of the
	// tool in PATH.
	Missing
	// DifferentVersion means the package is installed with a version that
	// does not match the one asked for.
	DifferentVersion
	// NotManaged means the package is not installed, but the command of
	// the tool is in PATH: it comes from somewhere else, which check does
	// not tell.
	NotManaged
	// Skipped means the platforms of the tool leave out this system.
	Skipped
	// NotAvailable means the tool cannot be installed on this machine.
	NotAvailable
	// Unknown means the installed packages could not be read.
	Unknown
	// ManagedByMise means the package is not installed, but the command of
	// the tool was found under the installs or shims directory of mise,
	// and [mise] declares the tool: mise manages it, as the file asks.
	ManagedByMise
	// FoundElsewhere means the package is not installed, but the command
	// of the tool is in PATH, under the directories of a version manager
	// that has the tool, such as nvm, or of an install by hand
	// (ToolResult.Via).
	FoundElsewhere
)

// ToolResult is the result of comparing one tool.
type ToolResult struct {
	Tool   Tool
	Status ToolStatus
	// Installed is the installed version, when the package is installed.
	Installed string
	// CommandPath is where the command was found, when Status is
	// NotManaged, ManagedByMise or FoundElsewhere.
	CommandPath string
	// Via is where the tool was found installed without mise, when Status
	// is FoundElsewhere or Missing; the zero value when it was not.
	Via FoundVia
}

// ServiceResult is the result of comparing one service.
type ServiceResult struct {
	Service Service
	// State is what the service manager said; the zero value when Err is
	// set.
	State ServiceState
	// Err is why the state could not be read.
	Err error
}

// OK reports whether the service is enabled and running.
func (r ServiceResult) OK() bool {
	return r.Err == nil && r.State.Enabled && r.State.Running
}

// Report is the comparison of a machine with a manifest.
type Report struct {
	// Tools are the results of the tools, in the order of Expected.Tools.
	Tools []ToolResult
	// Services are the results of the services, in the order of
	// Expected.Services.
	Services []ServiceResult
	// Mise are the results of the [mise] tools, in the order of
	// Expected.Mise.
	Mise []MiseResult
	// MisePaths are where the files of mise were read from.
	MisePaths MisePaths
	// MiseErr is why the files of mise could not be read or found; the
	// [mise] tools are then MiseUnknown.
	MiseErr error
	// NotCompared names the sections of the file that are not compared.
	NotCompared []string
	// InstalledErr is why the installed packages could not be read.
	InstalledErr error
}

// Differences counts the tools that are missing or have a different
// version, and the services that are not enabled or not running.
func (r Report) Differences() (tools, services int) {
	for _, t := range r.Tools {
		if t.Status == Missing || t.Status == DifferentVersion {
			tools++
		}
	}
	for _, s := range r.Services {
		if s.Err == nil && !s.OK() {
			services++
		}
	}
	return tools, services
}

// Failed reports whether something could not be read: the installed
// packages, the state of a service or the files of mise.
func (r Report) Failed() bool {
	return r.InstalledErr != nil || slices.ContainsFunc(r.Services, func(s ServiceResult) bool { return s.Err != nil }) ||
		r.MiseErr != nil || slices.ContainsFunc(r.Mise, func(m MiseResult) bool { return m.Status == MiseUnknown })
}

// Compare compares what the file expects, e, with what Inspect read from
// the machine, s:
//
//   - a tool whose package is installed is OK when the installed version
//     has the prefix asked for (any version for "latest" and "system"),
//     DifferentVersion otherwise;
//   - a tool whose package is not installed is ManagedByMise when its
//     command was found in PATH under the installs or shims directory of
//     mise and [mise] declares it (by its id or its command),
//     FoundElsewhere when it was found elsewhere, under the Dirs of an
//     install of s.FoundVia, NotManaged when it was found elsewhere,
//     Missing otherwise, with where s.FoundVia found it first;
//   - every tool is Unknown when the installed packages could not be read;
//   - a service is compared by its state, or reports why it could not be
//     read;
//   - a [mise] tool is MiseOK when a version satisfying the one asked for
//     is installed (misecfg.Match) and the global mise configuration asks
//     for the same version, MiseNotInConfig when it is installed but the
//     configuration lacks it or asks for another version, MiseMissing
//     when no such version is installed, with where s.FoundVia found it,
//     MiseUnknown when the files of mise could not be read.
func Compare(e Expected, s State) Report {
	r := Report{NotCompared: slices.Clone(e.NotCompared), InstalledErr: s.InstalledErr}
	for _, t := range e.Tools {
		r.Tools = append(r.Tools, compareTool(t, s, e.Mise))
	}
	if len(e.Mise) > 0 {
		r.Mise, r.MisePaths, r.MiseErr = compareMise(e, s.Mise, s.FoundVia), s.Mise.Paths, s.Mise.Err
	}
	for _, svc := range e.Services {
		r.Services = append(r.Services, ServiceResult{Service: svc, State: s.Services[svc.Name], Err: s.ServiceErrs[svc.Name]})
	}
	return r
}

func compareTool(t Tool, s State, mise []manifest.MiseTool) ToolResult {
	res := ToolResult{Tool: t}
	switch {
	case t.Placement == SkippedByPlatform:
		res.Status = Skipped
	case t.Placement == Unavailable:
		res.Status = NotAvailable
	case s.InstalledErr != nil:
		res.Status = Unknown
	default:
		version, installed := s.Installed[t.Package]
		path, found := s.Commands[t.Command]
		switch {
		case installed && versionMatches(version, t.Prefix):
			res.Status, res.Installed = OK, version
		case installed:
			res.Status, res.Installed = DifferentVersion, version
		case t.Command != "" && found && managedByMise(t, path, mise, s.Mise.Paths.DataDir):
			res.Status, res.CommandPath = ManagedByMise, path
		case t.Command != "" && found:
			res.Status, res.CommandPath = NotManaged, path
			if via, ok := viaHolding(s.FoundVia[t.ID], path); ok {
				res.Status, res.Via = FoundElsewhere, via
			}
		default:
			res.Status, res.Via = Missing, firstVia(s.FoundVia[t.ID])
		}
	}
	return res
}

// brewRevision is the revision brew appends to the version of a formula
// rebuilt without a new upstream version, such as "_1" in "16.4_1".
var brewRevision = regexp.MustCompile(`_[0-9]+$`)

// versionMatches reports whether the installed version has prefix, as
// plan.MatchesPrefix decides for apt (ignoring the epoch), and ignoring a
// brew revision. An empty prefix accepts any version.
func versionMatches(version, prefix string) bool {
	if prefix == "" {
		return true
	}
	return plan.MatchesPrefix(version, prefix) || plan.MatchesPrefix(brewRevision.ReplaceAllString(version, ""), prefix)
}
