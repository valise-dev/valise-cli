package pkgquery

import (
	"fmt"
	"strings"

	"github.com/valise-dev/valise-cli/internal/machinecheck"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// MachineFor returns what reads the installed state of the platform p,
// running its programs with r: dpkg-query (apt), rpm (dnf) or pacman, and
// systemctl, from the system directories; brew list and brew services with
// Homebrew (at the path of p's package manager); and PATH for commands.
func MachineFor(r SystemRunner, p platform.Platform) machinecheck.Machine {
	pm := p.PackageManager
	m := machine{runner: r}
	switch pm.Name {
	case platform.ManagerAPT:
		m.packages, m.services = DPKG{Runner: r}, Systemd{Runner: r}
	case platform.ManagerDNF:
		m.packages, m.services = RPM{Runner: r, Arch: platform.RPMArch(p.Arch)}, Systemd{Runner: r}
	case platform.ManagerPacman:
		m.packages, m.services = Pacman{Runner: r}, Systemd{Runner: r}
	case platform.ManagerBrew:
		m.packages, m.services = Brew{Runner: r, Path: pm.Path}, BrewServices{Runner: r, Path: pm.Path}
	default:
		u := unsupportedMachine{name: pm.Name}
		m.packages, m.services = u, u
	}
	return m
}

// machine implements machinecheck.Machine with one adapter for packages,
// one for services and the PATH of r for commands.
type machine struct {
	runner   Runner
	packages interface {
		Installed(queries []plan.Query) (map[plan.Query]string, error)
	}
	services interface {
		Service(name string) (machinecheck.ServiceState, error)
	}
}

func (m machine) Installed(queries []plan.Query) (map[plan.Query]string, error) {
	return m.packages.Installed(queries)
}

func (m machine) Service(name string) (machinecheck.ServiceState, error) {
	return m.services.Service(name)
}

// LookPath searches PATH for the program name, which must be a plain file
// name: never a path, so that only PATH is searched, nor an option.
func (m machine) LookPath(name string) (string, error) {
	if name == "" || strings.HasPrefix(name, "-") || strings.ContainsRune(name, '/') || strings.ContainsFunc(name, isSpaceOrControl) {
		return "", fmt.Errorf("invalid command name %q", name)
	}
	return m.runner.LookPath(name)
}

// unsupportedMachine is the state of a package manager valise cannot
// query.
type unsupportedMachine struct{ name platform.ManagerName }

func (u unsupportedMachine) Installed([]plan.Query) (map[plan.Query]string, error) {
	return nil, u.err()
}

func (u unsupportedMachine) Service(string) (machinecheck.ServiceState, error) {
	return machinecheck.ServiceState{}, u.err()
}

func (u unsupportedMachine) err() error {
	return fmt.Errorf("package manager %q cannot be queried", u.name)
}
