// Package pkgquery asks the package manager of the machine which versions
// of packages it offers: apt-cache madison with apt, dnf -C repoquery with
// dnf, pacman -Si with pacman, brew info with Homebrew. It implements
// plan.Querier.
//
// It also reads what is installed, for valise check: the installed
// packages with dpkg-query (apt), rpm -q (dnf), pacman -Q (pacman) or brew
// list (Homebrew), the state of services with systemctl is-enabled and
// is-active (systemd) or brew services info, and commands in PATH.
// MachineFor implements machinecheck.Machine with them.
//
// For valise pack it reads the packages installed explicitly, not as
// dependencies: apt-mark showmanual with dpkg-query (apt), dnf -C
// repoquery --userinstalled (dnf), pacman -Qe (pacman), brew leaves
// --installed-on-request with brew list (Homebrew). PackerFor implements
// packing.Machine with them and the services readers.
//
// Queries only read and never update the package indexes: apt-cache,
// dpkg-query, rpm and pacman read only local files and never touch the
// network, dnf reads only its metadata cache (-C), and brew runs with
// auto-update turned off, although it may download its formula index if
// it has none cached. Programs are run by absolute path, without
// a shell, with a timeout, and package and service names are never taken
// as options.
package pkgquery

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// Runner runs programs. platform.OSSystem implements it.
type Runner interface {
	// LookPath searches for an executable named name in PATH and returns
	// its path.
	LookPath(name string) (string, error)
	// OutputWith runs the program at the absolute path name with args,
	// without a shell, and returns its standard output. An
	// *exec.ExitError reports a program that exited with an error.
	OutputWith(opts platform.CommandOptions, name string, args ...string) ([]byte, error)
}

// SystemRunner runs programs that must come from the system directories,
// never from PATH. platform.OSSystem implements it.
type SystemRunner interface {
	Runner
	// LookRootProgram returns the absolute path of the program name, found
	// only in /usr/sbin, /usr/bin, /sbin and /bin, owned by root and
	// writable by root alone.
	LookRootProgram(name string) (string, error)
}

// QuerySystem runs the programs of the package managers and reads the
// directories of their package lists. platform.OSSystem implements it.
type QuerySystem interface {
	SystemRunner
	DirReader
}

// For returns the Querier of the package manager of p, which runs its
// programs and reads its package lists with sys.
func For(sys QuerySystem, p platform.Platform) plan.Querier {
	pm := p.PackageManager
	switch pm.Name {
	case platform.ManagerAPT:
		return APT{Runner: sys, Lists: sys}
	case platform.ManagerDNF:
		return DNF{Runner: sys, Arch: platform.RPMArch(p.Arch)}
	case platform.ManagerPacman:
		return Pacman{Runner: sys}
	case platform.ManagerBrew:
		return Brew{Runner: sys, Path: pm.Path}
	}
	return unsupported{name: pm.Name}
}

// unsupported is the Querier of a package manager valise cannot query.
type unsupported struct{ name platform.ManagerName }

func (u unsupported) Available([]plan.Query) (map[plan.Query][]plan.Available, error) {
	return nil, fmt.Errorf("package manager %q cannot be queried", u.name)
}

// checkNames rejects names a program could take as an option, or that
// cannot be a package name. The catalog already validates names; this
// guards the adapter on its own.
func checkNames(queries []plan.Query) error {
	for _, q := range queries {
		if q.Name == "" || strings.HasPrefix(q.Name, "-") || strings.ContainsFunc(q.Name, isSpaceOrControl) {
			return fmt.Errorf("invalid package name %q", q.Name)
		}
	}
	return nil
}

func isSpaceOrControl(r rune) bool { return r <= ' ' || r == 0x7f }

// describe adds to err, when it reports a program that exited with an
// error, the first line of the program's standard error.
func describe(err error) error {
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		return err
	}
	if line, _, _ := strings.Cut(strings.TrimSpace(string(exitErr.Stderr)), "\n"); line != "" {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(line))
	}
	return err
}
