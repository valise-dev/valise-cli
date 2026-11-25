// Package pkgquery asks the package manager of the machine which versions
// of packages it offers: apt-cache madison with apt, brew info with
// Homebrew. It implements plan.Querier.
//
// Queries never update the package indexes: apt-cache reads only the local
// lists and never touches the network, and brew runs with auto-update
// turned off, although it may download its formula index if it has none
// cached. Programs are run by absolute path, without a shell, with a
// timeout, and package names are never taken as options.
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

// For returns the Querier of the package manager pm, which runs its
// programs with r.
func For(r Runner, pm platform.PackageManager) plan.Querier {
	switch pm.Name {
	case platform.ManagerAPT:
		return APT{Runner: r}
	case platform.ManagerBrew:
		return Brew{Runner: r, Path: pm.Path}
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
