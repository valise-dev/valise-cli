package pkgquery

import (
	"errors"
	"fmt"
	"slices"

	"github.com/valise-dev/valise-cli/internal/machinecheck"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// ChosenFor returns what tells, on the platform p, the installed packages
// the user chose from the ones installed only as dependencies of others,
// running its programs with r. It is nil when the difference does not
// matter to unpack.
//
// apt and brew have one: apt-get install marks a package installed as a
// dependency as chosen ("set to manually installed"), and brew install
// marks a formula as installed on request, so installing it again is
// useful, once. dnf (dnf5 5.4) and pacman -S --needed leave the reason of
// an installed package as it is: installing it again would change nothing
// and be planned at every run.
func ChosenFor(r SystemRunner, p platform.Platform) machinecheck.ChosenReader {
	switch pm := p.PackageManager; pm.Name {
	case platform.ManagerAPT:
		return APTMark{Runner: r}
	case platform.ManagerBrew:
		return Brew{Runner: r, Path: pm.Path}
	default:
		return nil
	}
}

// Chosen returns the packages apt-mark showmanual lists.
func (a APTMark) Chosen() (map[plan.Query]bool, error) {
	manual, err := a.manual()
	if err != nil {
		return nil, err
	}
	chosen := make(map[plan.Query]bool, len(manual))
	for _, name := range manual {
		chosen[plan.Query{Name: name}] = true
	}
	return chosen, nil
}

// Chosen returns the formulae installed on request, by each name they
// answer to: name, full name (user/tap/name), aliases and old names. It
// reads them from brew info --json=v2 --installed, which every version of
// brew that has the JSON of Available has: brew leaves leaves out the
// formulae others depend on, and older versions of brew list cannot tell
// why a formula was installed. A formula is on request when one of its
// installed versions is. Casks are not listed.
func (b Brew) Chosen() (map[plan.Query]bool, error) {
	info, err := b.runInfo(brewInstalledTimeout, "--formula", "--installed")
	if err != nil {
		return nil, fmt.Errorf("brew info --installed: %w", err)
	}
	chosen := map[plan.Query]bool{}
	for _, f := range info.Formulae {
		if f.Name == "" {
			return nil, errors.New("unexpected output from brew info --installed: a formula without a name")
		}
		if !slices.ContainsFunc(f.Installed, func(k brewKeg) bool { return k.OnRequest }) {
			continue
		}
		for _, name := range f.names() {
			chosen[plan.Query{Name: name}] = true
		}
	}
	return chosen, nil
}
