package pkgquery

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/valise-dev/valise-cli/internal/debversion"
	"github.com/valise-dev/valise-cli/internal/evr"
	"github.com/valise-dev/valise-cli/internal/machinecheck"
	"github.com/valise-dev/valise-cli/internal/packing"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// PackerFor returns what reads, for valise pack, the packages installed
// explicitly on the platform p and the state of its services, running the
// programs with r: apt-mark and dpkg-query (apt), dnf (dnf) or pacman, and
// systemctl, from the system directories; brew leaves, brew list and brew
// services with Homebrew, at the path of p's package manager.
func PackerFor(r SystemRunner, p platform.Platform) packing.Machine {
	pm := p.PackageManager
	switch pm.Name {
	case platform.ManagerAPT:
		return packer{explicit: APTMark{Runner: r}, services: Systemd{Runner: r}}
	case platform.ManagerDNF:
		return packer{explicit: DNFUserInstalled{Runner: r, Arch: platform.RPMArch(p.Arch)}, services: Systemd{Runner: r}}
	case platform.ManagerPacman:
		return packer{explicit: Pacman{Runner: r}, services: Systemd{Runner: r}}
	case platform.ManagerBrew:
		return packer{explicit: Brew{Runner: r, Path: pm.Path}, services: BrewServices{Runner: r, Path: pm.Path}}
	}
	u := unsupportedMachine{name: pm.Name}
	return packer{explicit: u, services: u}
}

// packer implements packing.Machine with one adapter for the packages
// installed explicitly and one for services.
type packer struct {
	explicit interface {
		Explicit() ([]packing.Package, error)
	}
	services interface {
		Service(name string) (machinecheck.ServiceState, error)
	}
}

func (p packer) Explicit() ([]packing.Package, error) { return p.explicit.Explicit() }

func (p packer) Service(name string) (machinecheck.ServiceState, error) {
	return p.services.Service(name)
}

func (u unsupportedMachine) Explicit() ([]packing.Package, error) { return nil, u.err() }

// aptMark is the apt program that lists the packages installed manually.
const aptMark = "apt-mark"

// APTMark reads the packages installed explicitly with apt: apt-mark
// showmanual lists the packages not marked as automatically installed,
// and dpkg-query -W their versions, priorities and sections. Both only
// read local files. They come from the system directories, never from
// PATH.
type APTMark struct {
	Runner SystemRunner
}

// Explicit returns the packages apt-mark showmanual lists that dpkg says
// are installed, sorted by name. A manual mark of a package that is no
// longer installed is left out. What manual rejects, and a version of a
// listed package that is not a valid Debian version, fail the read. A
// package of the base system or a shared library (aptBase) is marked Base.
func (a APTMark) Explicit() ([]packing.Package, error) {
	manual, err := a.manual()
	if err != nil {
		return nil, err
	}
	dpkgPath, err := a.Runner.LookRootProgram(dpkgQuery)
	if err != nil {
		return nil, fmt.Errorf("%s not found: %w", dpkgQuery, err)
	}
	if len(manual) == 0 {
		return nil, nil
	}
	// Without names, dpkg-query -W lists every package it knows.
	listed, err := a.Runner.OutputWith(platform.CommandOptions{Env: aptEnv, Timeout: dpkgTimeout}, dpkgPath, "-W", "--showformat="+dpkgRecordFormat)
	if err != nil {
		return nil, fmt.Errorf("%s -W: %w", dpkgQuery, describe(err))
	}
	installed, err := parseDpkgRecords(string(listed), 5)
	if err != nil {
		return nil, err
	}
	var pkgs []packing.Package
	for _, name := range manual {
		fields, ok := installed[name]
		if !ok {
			continue
		}
		v := fields[2]
		if !debversion.Valid(v) {
			return nil, fmt.Errorf("unexpected output from %s: version %q of %s", dpkgQuery, v, name)
		}
		pkgs = append(pkgs, packing.Package{Name: name, Version: v, Base: aptBase(fields[3], fields[4])})
	}
	return pkgs, nil
}

// manual returns the names apt-mark showmanual lists, sorted. A package of
// a foreign architecture ("name:i386") is listed under its name. Any line
// that is not a plain name fails the read.
func (a APTMark) manual() ([]string, error) {
	markPath, err := a.Runner.LookRootProgram(aptMark)
	if err != nil {
		return nil, fmt.Errorf("%s not found: %w", aptMark, err)
	}
	out, err := a.Runner.OutputWith(platform.CommandOptions{Env: aptEnv, Timeout: dpkgTimeout}, markPath, "showmanual")
	if err != nil {
		return nil, fmt.Errorf("%s showmanual: %w", aptMark, describe(err))
	}
	var manual []string
	for line := range strings.Lines(string(out)) {
		name := strings.TrimSpace(line)
		if name == "" {
			continue
		}
		name, _, _ = strings.Cut(name, ":")
		if !packageName(name) {
			return nil, fmt.Errorf("unexpected output from %s showmanual: %q", aptMark, strings.TrimSpace(line))
		}
		manual = append(manual, name)
	}
	slices.Sort(manual)
	return slices.Compact(manual), nil
}

// dnfUserFormat prints one line per installed package: its name,
// architecture and version ([epoch:]version-release), separated by tabs.
const dnfUserFormat = "%{name}\t%{arch}\t%{evr}\n"

// DNFUserInstalled reads the packages installed explicitly with dnf: dnf
// -C repoquery --userinstalled, which reads the RPM database and the dnf
// history of what was installed by request, never downloading metadata.
// dnf comes from the system directories, never from PATH.
type DNFUserInstalled struct {
	Runner SystemRunner
	// Arch is the RPM architecture of the machine, such as "x86_64": when
	// a name is installed for several architectures, its version or the
	// noarch one is preferred. Empty prefers none.
	Arch string
}

// Explicit returns the packages installed by request, sorted by name.
// Any line without a plain name, an architecture and a valid version fails
// the read.
func (d DNFUserInstalled) Explicit() ([]packing.Package, error) {
	path, err := d.Runner.LookRootProgram(dnfCommand)
	if err != nil {
		return nil, fmt.Errorf("%s not found: %w", dnfCommand, err)
	}
	out, err := d.Runner.OutputWith(platform.CommandOptions{Env: aptEnv, Timeout: dnfTimeout},
		path, "-C", "repoquery", "--userinstalled", "--qf="+dnfUserFormat)
	if err != nil {
		return nil, fmt.Errorf("dnf repoquery --userinstalled: %w", describe(err))
	}
	versions := map[string]string{}
	otherArch := map[string]string{}
	for line := range strings.Lines(string(out)) {
		line = strings.TrimRight(line, "\n")
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 3 || !packageName(fields[0]) || !plainField(fields[1]) || !evr.Valid(fields[2]) {
			return nil, fmt.Errorf("unexpected output from dnf repoquery --userinstalled: %q", line)
		}
		name, arch, version := fields[0], fields[1], fields[2]
		if d.Arch == "" || arch == d.Arch || arch == noarch {
			versions[name] = version
		} else {
			otherArch[name] = version
		}
	}
	for name, version := range otherArch {
		if _, ok := versions[name]; !ok {
			versions[name] = version
		}
	}
	return sortedPackages(versions, false), nil
}

// pacmanBase is the meta package of the Arch Linux base system, the only
// package pacman -Qe lists on a fresh install. Its dependencies are not
// marked: they are installed as dependencies, and reading them would take
// one more run of pacman.
const pacmanBase = "base"

// Explicit returns the packages installed explicitly with pacman (pacman
// -Qe, which reads the local database), sorted by name, with the meta
// package base marked Base. Any line that is not a plain name and a valid
// version fails the read.
func (p Pacman) Explicit() ([]packing.Package, error) {
	program, err := p.Runner.LookRootProgram(pacmanCommand)
	if err != nil {
		return nil, fmt.Errorf("%s not found: %w", pacmanCommand, err)
	}
	out, err := p.Runner.OutputWith(platform.CommandOptions{Env: aptEnv, Timeout: pacmanTimeout}, program, "-Qe")
	if err != nil {
		return nil, fmt.Errorf("pacman -Qe: %w", describe(err))
	}
	versions := map[string]string{}
	for line := range strings.Lines(string(out)) {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if len(fields) != 2 || !packageName(fields[0]) || !evr.Valid(fields[1]) {
			return nil, fmt.Errorf("unexpected output from pacman -Qe: %q", strings.TrimSpace(line))
		}
		versions[fields[0]] = fields[1]
	}
	pkgs := sortedPackages(versions, false)
	for i := range pkgs {
		pkgs[i].Base = pkgs[i].Name == pacmanBase
	}
	return pkgs, nil
}

// brewInstalledTimeout bounds brew leaves and brew info --installed, which
// read every installed formula.
const brewInstalledTimeout = 60 * time.Second

// Explicit returns the formulae installed on request that no other
// installed formula depends on (brew leaves --installed-on-request) and
// every installed cask, with their versions (brew list --versions), sorted
// by name, formulae first. A formula of a tap, listed by leaves as
// "user/tap/name", is matched to its version by its name. Any line brew
// prints that is not a plain name, or a leaf without a version, fails the
// read.
func (b Brew) Explicit() ([]packing.Package, error) {
	opts := platform.CommandOptions{Env: brewEnv, Timeout: brewInstalledTimeout}
	leaves, err := b.Runner.OutputWith(opts, b.Path, "leaves", "--installed-on-request")
	if err != nil {
		return nil, fmt.Errorf("brew leaves: %w", describeBrew(err))
	}
	formulae, err := b.listAll(opts, "--formula")
	if err != nil {
		return nil, err
	}
	casks, err := b.listAll(opts, "--cask")
	if err != nil {
		return nil, err
	}
	requested := map[string]string{}
	for line := range strings.Lines(string(leaves)) {
		name := strings.TrimSpace(line)
		if name == "" {
			continue
		}
		short := name[strings.LastIndexByte(name, '/')+1:]
		if !plainField(name) || !packageName(short) {
			return nil, fmt.Errorf("unexpected output from brew leaves: %q", name)
		}
		v, ok := formulae[name]
		if !ok {
			v, ok = formulae[short]
		}
		if !ok {
			return nil, fmt.Errorf("unexpected output from brew: %s is a leaf but brew list does not list it", name)
		}
		requested[name] = v
	}
	return append(sortedPackages(requested, false), sortedPackages(casks, true)...), nil
}

// listAll runs brew list --versions for every installed formula or cask
// (kind "--formula" or "--cask") and returns the version of each.
func (b Brew) listAll(opts platform.CommandOptions, kind string) (map[string]string, error) {
	out, err := b.Runner.OutputWith(opts, b.Path, "list", "--versions", kind)
	if err != nil {
		return nil, fmt.Errorf("brew list %s: %w", kind, describeBrew(err))
	}
	listed, err := parseBrewList(string(out))
	if err != nil {
		return nil, err
	}
	for name := range listed {
		if !packageName(name) {
			return nil, fmt.Errorf("unexpected output from brew list: %q", name)
		}
	}
	return listed, nil
}

// packageName reports whether s can be a package, formula or cask name:
// a plain field that cannot be taken as an option.
func packageName(s string) bool {
	return plainField(s) && !strings.HasPrefix(s, "-") && !strings.ContainsAny(s, globChars+"/")
}

// sortedPackages returns the packages of versions, sorted by name.
func sortedPackages(versions map[string]string, cask bool) []packing.Package {
	pkgs := make([]packing.Package, 0, len(versions))
	for name, v := range versions {
		pkgs = append(pkgs, packing.Package{Name: name, Version: v, Cask: cask})
	}
	slices.SortFunc(pkgs, func(a, b packing.Package) int { return strings.Compare(a.Name, b.Name) })
	return pkgs
}
