package plan

import (
	"fmt"
	"maps"
	"slices"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/catalogcheck"
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// Build returns the plan of m for the target t of a machine with facts,
// with the tools resolved against the catalog c, and the problems found:
//
//   - errors: a tool that cannot be installed on this machine, such as one
//     not available with its package manager, a minor version with brew or
//     a repository it needs without packages for this release; and the
//     problems of check (unknown tool, invalid version...) when m was not
//     checked first;
//   - warnings: the warnings of the catalog, such as "latest" falling back
//     to the distribution package, and services that cannot be enabled
//     because systemd is not running, with the command to do it by hand.
//
// A tool with an error is left out of the plan. Tools whose platforms leave
// out t.OS are listed in Plan.Skipped, without problems. Each problem has
// the path of the tool, such as "tools.node" or "tools.node.version".
func Build(m *manifest.Manifest, c *catalog.Catalog, t catalog.Target, facts Facts) (Plan, manifest.Issues) {
	b := builder{catalog: c, facts: facts, plan: Plan{Target: t}}
	for _, id := range slices.Sorted(maps.Keys(m.Tools)) {
		b.addTool(id, m.Tools[id])
	}
	b.addCommands()
	if m.Hooks != nil {
		b.plan.Hooks = slices.Clone(m.Hooks.PostUnpack)
	}
	b.plan.NotPlanned = notPlanned(m)
	return b.plan, b.issues
}

// builder accumulates a plan and its problems, one tool at a time.
type builder struct {
	catalog *catalog.Catalog
	facts   Facts
	plan    Plan
	issues  manifest.Issues
}

func (b *builder) problem(severity manifest.Severity, path, message string) {
	b.issues = append(b.issues, manifest.Issue{Severity: severity, Path: path, Message: message})
}

// addTool adds the steps of the tool id, or its problem.
func (b *builder) addTool(id string, tool manifest.Tool) {
	if !catalogcheck.RunsOn(tool, b.plan.Target.OS) {
		b.plan.Skipped = append(b.plan.Skipped, id)
		return
	}
	req, ok := catalogcheck.Request(tool)
	if !ok {
		msg := "invalid version"
		if _, err := tool.ResolvedVersion(); err != nil {
			msg = err.Error()
		}
		b.problem(manifest.Error, catalogcheck.IssuePath(id, tool, nil), msg)
		return
	}
	step, err := b.catalog.Resolve(id, req, b.plan.Target)
	if err != nil {
		b.problem(manifest.Error, catalogcheck.IssuePath(id, tool, err), err.Error())
		return
	}
	for _, w := range step.Warnings {
		b.problem(manifest.Warning, catalogcheck.IssuePath(id, tool, nil), w)
	}
	if step.Repo != nil {
		b.addRepo(*step.Repo, id)
	}
	b.plan.Packages = append(b.plan.Packages, Package{
		ToolID: id, Name: step.Package, Cask: step.Cask, MinorPrefix: step.MinorPrefix,
		VersionPrefix: step.VersionPrefix, versionPath: catalogcheck.IssuePath(id, tool, nil),
	})
	if step.Service != "" {
		b.addService(id, step)
	}
}

// addRepo adds r for the tool id, unless the same repository with the same
// URIs and suite is already in the plan.
func (b *builder) addRepo(r catalog.ResolvedRepo, id string) {
	for i, have := range b.plan.Repos {
		if have.ID == r.ID && have.Suite == r.Suite && slices.Equal(have.URIs, r.URIs) {
			b.plan.Repos[i].Tools = append(b.plan.Repos[i].Tools, id)
			return
		}
	}
	b.plan.Repos = append(b.plan.Repos, Repo{ResolvedRepo: r, Tools: []string{id}})
}

// addService adds the service of step, or a warning when systemd is needed
// (apt, dnf, pacman) and not running (catalog spec §7).
func (b *builder) addService(id string, step catalog.Step) {
	if step.Manager.ManagesSystemdUnits() && !b.facts.Systemd {
		b.problem(manifest.Warning, catalogcheck.ServicePath(id), noSystemdMessage(step.Service, b.facts.WSL))
		return
	}
	b.plan.Services = append(b.plan.Services, Service{
		ToolID: id, Name: step.Service, Command: serviceCommand(step.Manager, step.Service),
	})
}

// serviceCommand enables and starts the service name: a systemd unit with
// apt, dnf and pacman, a brew service with brew.
func serviceCommand(manager platform.ManagerName, name string) Command {
	if manager.ManagesSystemdUnits() {
		return Command{Sudo: true, Argv: []string{"systemctl", "enable", "--now", name}}
	}
	return Command{Argv: []string{"brew", "services", "start", name}}
}

// noSystemdMessage explains that the systemd unit is not enabled and how to
// do it by hand.
func noSystemdMessage(unit string, wsl bool) string {
	if wsl {
		manual := serviceCommand(platform.ManagerAPT, unit)
		return fmt.Sprintf("systemd is not running, so %s is not enabled; turn systemd on in /etc/wsl.conf "+
			"([boot] systemd=true), restart WSL and run: %s", unit, manual)
	}
	manual := Command{Sudo: true, Argv: []string{"service", unit, "start"}}
	return fmt.Sprintf("systemd is not running, so %s is not enabled; start it by hand, for example: %s", unit, manual)
}

// Install commands. Package and formula names never start with "-": the
// catalog validates them. dnf and pacman also get "--" before the names.
//
//   - dnf install never removes installed packages without --allowerasing,
//     and installs no weak dependencies (Recommends), like apt-get with
//     --no-install-recommends.
//   - pacman -S never refreshes the sync databases (that would be -Sy, a
//     partial upgrade, which Arch does not support); --needed skips the
//     packages already up to date, and --noconfirm answers the default to
//     every question, which is "no" to removing a conflicting package.
var (
	aptUpdate       = []string{"apt-get", "update"}
	aptInstall      = []string{"apt-get", "install", "-y", "--no-remove", "--no-install-recommends"}
	dnfInstall      = []string{"dnf", "install", "-y", "--setopt=install_weak_deps=False", "--"}
	pacmanInstall   = []string{"pacman", "-S", "--needed", "--noconfirm", "--"}
	brewInstall     = []string{"brew", "install"}
	brewInstallCask = []string{"brew", "install", "--cask"}
)

// rootInstall is the install command, run as root, of the Linux package
// managers; brew has none.
var rootInstall = map[platform.ManagerName][]string{
	platform.ManagerAPT:    aptInstall,
	platform.ManagerDNF:    dnfInstall,
	platform.ManagerPacman: pacmanInstall,
}

// addCommands adds apt-get update, when repositories are added, and the
// install commands of the packages.
func (b *builder) addCommands() {
	if len(b.plan.Repos) > 0 {
		b.plan.Update = &Command{Sudo: true, Argv: slices.Clone(aptUpdate)}
	}
	b.plan.Install = b.plan.installCommands(b.plan.Packages)
}

// installCommands returns the commands that install packages, and the
// packages of p.Locales, with the package manager of p: one for apt, dnf
// and pacman, run as root; for brew one for the formulae and one for the
// casks.
func (p Plan) installCommands(packages []Package) []Command {
	manager := p.Target.Manager
	names := slices.Clone(p.Locales.packageNames())
	var casks []string
	for _, pkg := range packages {
		if pkg.Cask {
			casks = append(casks, pkg.Name)
		} else {
			names = append(names, pkg.installName())
		}
	}
	var cmds []Command
	if install, ok := rootInstall[manager]; ok {
		if len(names) > 0 {
			cmds = append(cmds, Command{Sudo: true, Argv: withNames(install, names)})
		}
		return cmds
	}
	if len(names) > 0 {
		cmds = append(cmds, Command{Argv: withNames(brewInstall, names)})
	}
	if len(casks) > 0 {
		cmds = append(cmds, Command{Argv: withNames(brewInstallCask, casks)})
	}
	return cmds
}

// installName is the package as the install command takes it: the name,
// or with apt name=version when Verify chose the version of a minor prefix
// (only apt has MinorPrefix).
func (p Package) installName() string {
	if p.MinorPrefix != "" && p.Check.Status == Verified && p.Check.Version != "" {
		return p.Name + "=" + p.Check.Version
	}
	return p.Name
}

// withNames returns cmd followed by names, sorted and without duplicates.
func withNames(cmd, names []string) []string {
	slices.Sort(names)
	return append(slices.Clone(cmd), slices.Compact(names)...)
}

// planned are the sections, other than [valise], [envs], [tools] and
// [hooks], that the plan handles; see Configure.
var planned = []string{"mise", "shell", "git", "folders", "env_vars", "dotfiles"}

// notPlanned returns the sections of m that the plan does not handle yet,
// in the order of the schema.
func notPlanned(m *manifest.Manifest) []string {
	var out []string
	for _, s := range PresentSections(m) {
		if !slices.Contains(planned, s) {
			out = append(out, s)
		}
	}
	return out
}

// PresentSections returns the sections of m, other than [valise], [envs],
// [tools] and [hooks], that are present and not empty, in the order of
// the schema: mise, shell, git, folders, env_vars, dotfiles, ports,
// firewall, network.
func PresentSections(m *manifest.Manifest) []string {
	sections := []struct {
		name    string
		present bool
	}{
		{"mise", m.Mise != nil},
		{"shell", m.Shell != nil},
		{"git", m.Git != nil},
		{"folders", len(m.Folders) > 0},
		{"env_vars", len(m.EnvVars) > 0},
		{"dotfiles", m.Dotfiles != nil},
		{"ports", m.Ports != nil},
		{"firewall", m.Firewall != nil},
		{"network", m.Network != nil},
	}
	var out []string
	for _, s := range sections {
		if s.present {
			out = append(out, s.name)
		}
	}
	return out
}
