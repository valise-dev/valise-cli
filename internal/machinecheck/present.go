package machinecheck

import (
	"errors"
	"fmt"
	"slices"

	"github.com/valise-dev/valise-cli/internal/catalogcheck"
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/plan"
)

// ChosenReader tells which packages the user chose to install, for the
// package managers whose install command marks a package that was installed
// only as a dependency of another one as chosen.
type ChosenReader interface {
	// Chosen returns the packages marked as chosen by the user, installed
	// or not.
	Chosen() (map[plan.Query]bool, error)
}

// Readers are what FindPresent reads the machine with.
type Readers struct {
	// Machine reads the installed packages and the services.
	Machine Machine
	// Chosen is nil when every installed package counts, whatever the
	// reason it was installed for.
	Chosen ChosenReader
	// MisePaths are where the mise that unpack runs, without MISE_
	// variables, keeps its files. They may not be the ones check reads.
	MisePaths MisePaths
	// MiseFiles reads them; nil finds no [mise] tool.
	MiseFiles MiseFiles
}

// FindPresent returns what of e, made by Expect from the plan about to be
// applied, the machine has already, with the criterion of Compare:
//
//   - a tool that is OK and, with a ChosenReader, whose package the user
//     chose or is a brew cask, whose reason is not read: a package installed
//     only as a dependency is in Dependencies instead, and stays in the
//     plan, so that installing it marks it as chosen, with the version asked
//     for, which plan.Verify must not leave;
//   - a service that is OK. Only the ones of the tools in Tools and
//     Dependencies are read: the package of the others is to be installed;
//   - a [mise] tool that is MiseOK.
//
// What cannot be read is a warning and is not in the result, so that the
// plan keeps it.
func FindPresent(e Expected, r Readers) (plan.Present, manifest.Issues) {
	var issues manifest.Issues
	warn := func(at, format string, args ...any) {
		issues = append(issues, manifest.Issue{Severity: manifest.Warning, Path: at, Message: fmt.Sprintf(format, args...)})
	}
	have := plan.Present{Tools: map[string]string{}, Services: map[string]bool{}, Mise: map[string]string{}}

	tools := Expected{Tools: e.Tools}
	report := Compare(tools, Inspect(tools, r.Machine))
	installed := slices.DeleteFunc(report.Tools, func(t ToolResult) bool { return t.Status != OK })
	if report.InstalledErr != nil {
		warn("tools", "could not read the installed packages, so the plan installs them all: %v", report.InstalledErr)
	}
	if r.Chosen != nil && slices.ContainsFunc(installed, func(t ToolResult) bool { return !t.Tool.Package.Cask }) {
		chosen, err := r.Chosen.Chosen()
		if err != nil {
			warn("tools", "could not read which packages were installed only as dependencies, so the plan installs them all: %v", err)
		}
		installed = slices.DeleteFunc(installed, func(t ToolResult) bool {
			if t.Tool.Package.Cask || chosen[t.Tool.Package] {
				return false
			}
			if err == nil {
				if have.Dependencies == nil {
					have.Dependencies = map[string]plan.InstalledDependency{}
				}
				have.Dependencies[t.Tool.ID] = plan.InstalledDependency{Version: t.Installed, Requested: t.Tool.Prefix}
			}
			return true
		})
	}
	for _, t := range installed {
		have.Tools[t.Tool.ID] = t.Installed
	}

	services := Expected{Services: slices.DeleteFunc(slices.Clone(e.Services), func(s Service) bool {
		_, chosen := have.Tools[s.ToolID]
		_, dependency := have.Dependencies[s.ToolID]
		return !chosen && !dependency
	})}
	for _, s := range Compare(services, Inspect(services, r.Machine)).Services {
		if s.Err != nil {
			warn(catalogcheck.ServicePath(s.Service.ToolID), "could not read the state of %s, so the plan enables it: %v", s.Service.Name, s.Err)
		}
		if s.OK() {
			have.Services[s.Service.Name] = true
		}
	}

	if r.MiseFiles == nil {
		return have, issues
	}
	mise := Expected{Mise: e.Mise}
	report = Compare(mise, State{Mise: InspectMise(mise, r.MisePaths, r.MiseFiles)})
	// Without a home directory the plan has an error of its own.
	if report.MiseErr != nil && !errors.Is(report.MiseErr, ErrMisePathsUnknown) {
		warn("mise", "could not read what mise has installed, so the plan installs every tool of [mise]: %v", report.MiseErr)
	}
	for _, t := range report.Mise {
		if t.Err != nil {
			warn("mise.tools."+manifest.QuoteKey(t.Tool.Name), "could not read what mise has installed, so the plan installs it: %v", t.Err)
		}
		if t.Status == MiseOK {
			have.Mise[t.Tool.Name] = t.Installed
		}
	}
	return have, issues
}
