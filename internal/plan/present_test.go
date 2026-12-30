package plan_test

import (
	"errors"
	"io/fs"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/rcblock"
	"github.com/valise-dev/valise-cli/internal/userconf"
)

// presentPlan is a plan with a repository shared by two tools, one of its
// own, a minor version, a service per tool and update.
func presentPlan() plan.Plan {
	repo := func(id string, tools ...string) plan.Repo {
		return plan.Repo{ResolvedRepo: catalog.ResolvedRepo{ID: id}, Tools: tools}
	}
	pkg := func(id, name string) plan.Package { return plan.Package{ToolID: id, Name: name} }
	postgresql := pkg("postgresql", "postgresql-16")
	postgresql.MinorPrefix = "16.4"
	return plan.Plan{
		Target:   trixie,
		Repos:    []plan.Repo{repo("docker", "docker", "docker-cli"), repo("pgdg", "postgresql")},
		Update:   &plan.Command{Sudo: true, Argv: []string{"apt-get", "update"}},
		Packages: []plan.Package{pkg("docker", "docker-ce"), pkg("docker-cli", "docker-ce-cli"), pkg("git", "git"), postgresql},
		Services: []plan.Service{{ToolID: "docker", Name: "docker"}, {ToolID: "postgresql", Name: "postgresql"}},
	}
}

func reposOf(p plan.Plan) []string {
	var out []string
	for _, r := range p.Repos {
		out = append(out, r.ID+" "+strings.Join(r.Tools, ","))
	}
	return out
}

func servicesOf(services []plan.Service) []string {
	var out []string
	for _, s := range services {
		out = append(out, s.Name)
	}
	return out
}

func installedOf(p plan.Plan) []string {
	var out []string
	for _, t := range p.Installed {
		out = append(out, t.ToolID+" "+t.Name+" "+t.Version)
	}
	return out
}

// anyVersion is the tool id installed in version as a dependency, asked as
// "latest".
func anyVersion(id, version string) map[string]plan.InstalledDependency {
	return map[string]plan.InstalledDependency{id: {Version: version}}
}

func TestWithoutPresent(t *testing.T) {
	t.Parallel()
	const base = aptInstall
	tests := []struct {
		name          string
		have          plan.Present
		wantInstall   []string
		wantRepos     []string
		wantInstalled []string
		wantServices  []string
		wantRunning   []string
	}{
		{
			name:         "nothing known",
			wantInstall:  []string{base + "docker-ce docker-ce-cli git postgresql-16"},
			wantRepos:    []string{"docker docker,docker-cli", "pgdg postgresql"},
			wantServices: []string{"docker", "postgresql"},
		},
		{
			name: "a shared repository stays for the missing tool alone",
			have: plan.Present{Tools: map[string]string{"docker": "5:27.3.1-1", "postgresql": "16.4-1.pgdg13+1"},
				Services: map[string]bool{"docker": true}},
			wantInstall:   []string{base + "docker-ce-cli git"},
			wantRepos:     []string{"docker docker-cli"},
			wantInstalled: []string{"docker docker-ce 5:27.3.1-1", "postgresql postgresql-16 16.4-1.pgdg13+1"},
			wantServices:  []string{"postgresql"},
			wantRunning:   []string{"docker"},
		},
		{
			name: "no repository left",
			have: plan.Present{Tools: map[string]string{"docker": "1", "docker-cli": "1", "postgresql": "16.4"},
				Services: map[string]bool{"docker": true, "postgresql": true}},
			wantInstall:   []string{base + "git"},
			wantInstalled: []string{"docker docker-ce 1", "docker-cli docker-ce-cli 1", "postgresql postgresql-16 16.4"},
			wantRunning:   []string{"docker", "postgresql"},
		},
		{
			name: "a running service whose package is installed again stays",
			have: plan.Present{Tools: map[string]string{"docker": "1", "docker-cli": "1", "git": "2"},
				Services: map[string]bool{"docker": true, "postgresql": true}},
			wantInstall:   []string{base + "postgresql-16"},
			wantRepos:     []string{"pgdg postgresql"},
			wantInstalled: []string{"docker docker-ce 1", "docker-cli docker-ce-cli 1", "git git 2"},
			wantServices:  []string{"postgresql"},
			wantRunning:   []string{"docker"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			in := presentPlan()
			got := in.WithoutPresent(tt.have)
			if cmds := commandStrings(got.Install); !slices.Equal(cmds, tt.wantInstall) {
				t.Errorf("Install = %q, want %q", cmds, tt.wantInstall)
			}
			if repos := reposOf(got); !slices.Equal(repos, tt.wantRepos) {
				t.Errorf("Repos = %q, want %q", repos, tt.wantRepos)
			}
			if (got.Update != nil) != (len(tt.wantRepos) > 0) {
				t.Errorf("Update = %v with repositories %q", got.Update, tt.wantRepos)
			}
			if installed := installedOf(got); !slices.Equal(installed, tt.wantInstalled) {
				t.Errorf("Installed = %q, want %q", installed, tt.wantInstalled)
			}
			if s := servicesOf(got.Services); !slices.Equal(s, tt.wantServices) {
				t.Errorf("Services = %q, want %q", s, tt.wantServices)
			}
			if s := servicesOf(got.Running); !slices.Equal(s, tt.wantRunning) {
				t.Errorf("Running = %q, want %q", s, tt.wantRunning)
			}
			if !reflect.DeepEqual(in, presentPlan()) {
				t.Errorf("WithoutPresent changed its input: %+v", in)
			}
		})
	}
}

// A package installed only as a dependency stays, marked, also once it is
// checked with the package manager.
func TestWithoutPresentDependency(t *testing.T) {
	t.Parallel()
	got := presentPlan().WithoutPresent(plan.Present{Tools: map[string]string{"docker": "1"}, Dependencies: anyVersion("git", "1")})
	got, issues := plan.Verify(got, fakeQuerier{offered: map[plan.Query][]plan.Available{{Name: "git"}: {{Version: "2"}}}})
	if len(issues) != 0 {
		t.Fatalf("issues = %+v", issues)
	}
	for _, pkg := range got.Packages {
		if want := pkg.ToolID == "git"; pkg.Dependency != want {
			t.Errorf("%s: Dependency = %v, want %v", pkg.ToolID, pkg.Dependency, want)
		}
	}
	if len(got.Packages) != 3 {
		t.Errorf("Packages = %+v, want docker-cli, git and postgresql", got.Packages)
	}
}

// No repository is added only to mark an installed dependency as chosen,
// and its service is not enabled again.
func TestWithoutPresentDependencyRepository(t *testing.T) {
	t.Parallel()
	have := plan.Present{
		Dependencies: map[string]plan.InstalledDependency{"docker": {Version: "26.1.5"}, "postgresql": {Version: "16.4-1", Requested: "16.4"}},
		Services:     map[string]bool{"docker": true},
	}
	got := presentPlan().WithoutPresent(have)
	// docker-cli is missing, and needs the repository it shared with docker.
	if repos := reposOf(got); !slices.Equal(repos, []string{"docker docker-cli"}) || got.Update == nil {
		t.Errorf("Repos = %q, Update = %v", repos, got.Update)
	}
	if running, services := servicesOf(got.Running), servicesOf(got.Services); !slices.Equal(running, []string{"docker"}) ||
		!slices.Equal(services, []string{"postgresql"}) {
		t.Errorf("Running = %q, Services = %q", running, services)
	}
	have.Dependencies["docker-cli"] = plan.InstalledDependency{Version: "26.1.5"}
	got = presentPlan().WithoutPresent(have)
	if len(got.Repos) != 0 || got.Update != nil || len(got.Packages) != 4 {
		t.Errorf("Repos = %q, Update = %v, Packages = %+v; want no repository and every package", reposOf(got), got.Update, got.Packages)
	}
	// What any configured repository offers is enough to mark it.
	checked, _ := plan.Verify(got, fakeQuerier{offered: map[plan.Query][]plan.Available{apt("docker-ce"): offer(debianURI, "26.1.5")}})
	if cmds := commandStrings(checked.Install); !slices.Equal(cmds, []string{aptInstall + "docker-ce"}) {
		t.Errorf("Install = %q", cmds)
	}
}

// An installed dependency never makes the plan fail: when it cannot be
// installed again, it is left as it is with a warning.
func TestVerifyDependencyNotInstallable(t *testing.T) {
	t.Parallel()
	const (
		left = "; it is installed already (%v), as a dependency of another package: unpack leaves it as it is " +
			"and does not mark it as chosen by you; to mark it, run '%m'"
		pgVersion = "16.4-1.pgdg13+1"
	)
	warning := func(path, message, version, mark string) string {
		return "warning " + path + ": " + message + strings.NewReplacer("%v", version, "%m", mark).Replace(left)
	}
	git, others := offer(debianURI, "1:2.47.3-0+deb13u1"), map[string]string{"docker": "1", "docker-cli": "1"}
	postgresql := plan.Present{Tools: others, Dependencies: map[string]plan.InstalledDependency{"postgresql": {Version: pgVersion, Requested: "16.4"}},
		Services: map[string]bool{"docker": true, "postgresql": true}}
	const markPostgres = "sudo apt-mark manual postgresql-16"
	tests := []struct {
		name          string
		plan          plan.Plan
		have          plan.Present
		q             plan.Querier
		wantInstall   []string
		wantInstalled []string
		wantServices  []string
		wantIssues    []string
	}{
		{
			name: "the pinned version is no longer offered", plan: presentPlan(), have: postgresql,
			q:             fakeQuerier{offered: map[plan.Query][]plan.Available{apt("git"): git, apt("postgresql-16"): offer(pgdgURI, "16.9-1.pgdg13+1")}},
			wantInstall:   []string{aptInstall + "git"},
			wantInstalled: []string{"docker docker-ce 1", "docker-cli docker-ce-cli 1", "postgresql postgresql-16 " + pgVersion},
			wantIssues: []string{warning("tools.postgresql", "no 16.4 version of postgresql-16 is available; available: 16.9",
				pgVersion, markPostgres)},
		},
		{
			name: "only an older version of the minor is offered", plan: presentPlan(), have: postgresql,
			q:             fakeQuerier{offered: map[plan.Query][]plan.Available{apt("git"): git, apt("postgresql-16"): offer(debianURI, "16.4-1")}},
			wantInstall:   []string{aptInstall + "git"},
			wantInstalled: []string{"docker docker-ce 1", "docker-cli docker-ce-cli 1", "postgresql postgresql-16 " + pgVersion},
			wantIssues: []string{warning("tools.postgresql", "the newest 16.4 version of postgresql-16 available is 16.4-1, older than the installed one",
				pgVersion, markPostgres)},
		},
		{
			name: "no package lists", plan: presentPlan(),
			have: plan.Present{Tools: others, Dependencies: map[string]plan.InstalledDependency{
				"git": {Version: "1:2.47.3-0+deb13u1"}, "postgresql": {Version: pgVersion, Requested: "16.4"}},
				Services: map[string]bool{"docker": true}},
			q:             indexQuerier{empty: true},
			wantInstalled: []string{"docker docker-ce 1", "docker-cli docker-ce-cli 1", "git git 1:2.47.3-0+deb13u1", "postgresql postgresql-16 " + pgVersion},
			// Its package is there: it can be enabled.
			wantServices: []string{"postgresql"},
			wantIssues: []string{
				warning("tools.git", "cannot look up package git: the apt package lists are empty", "1:2.47.3-0+deb13u1", "sudo apt-mark manual git"),
				warning("tools.postgresql", "cannot look up package postgresql-16: the apt package lists are empty", pgVersion, markPostgres),
			},
		},
		{
			name: "no package lists, and a package to install", plan: presentPlan(),
			have:          plan.Present{Tools: map[string]string{"docker": "1", "docker-cli": "1", "postgresql": pgVersion}},
			q:             indexQuerier{empty: true},
			wantInstalled: []string{"docker docker-ce 1", "docker-cli docker-ce-cli 1", "postgresql postgresql-16 " + pgVersion},
			wantServices:  []string{"docker", "postgresql"},
			wantIssues: []string{
				"error tools.git: package git is not available in the configured apt repositories",
				"error tools: the apt package lists are empty; run 'sudo apt-get update' first",
			},
		},
		{
			name:          "a formula brew no longer has",
			plan:          plan.Plan{Target: macOS, Packages: []plan.Package{{ToolID: "jq", Name: "jq"}, {ToolID: "python", Name: "python@3.13"}}},
			have:          plan.Present{Dependencies: map[string]plan.InstalledDependency{"python": {Version: "3.13.9", Requested: "3.13"}}},
			q:             fakeQuerier{offered: map[plan.Query][]plan.Available{{Name: "jq"}: {{Version: "1.8.2"}}}},
			wantInstall:   []string{"brew install jq"},
			wantInstalled: []string{"python python@3.13 3.13.9"},
			wantIssues: []string{warning("tools.python", "formula python@3.13 is not available with brew", "3.13.9",
				"brew tab --installed-on-request python@3.13")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			planned := tt.plan.WithoutPresent(tt.have)
			before := installedOf(planned)
			got, issues := plan.Verify(planned, tt.q)
			if lines := issueStrings(issues); !slices.Equal(lines, tt.wantIssues) {
				t.Errorf("issues =\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(tt.wantIssues, "\n"))
			}
			if cmds := commandStrings(got.Install); !slices.Equal(cmds, tt.wantInstall) {
				t.Errorf("Install = %q, want %q", cmds, tt.wantInstall)
			}
			if len(got.Repos) != 0 || got.Update != nil {
				t.Errorf("Repos = %q, Update = %v; want none", reposOf(got), got.Update)
			}
			if installed := installedOf(got); !slices.Equal(installed, tt.wantInstalled) {
				t.Errorf("Installed = %q, want %q", installed, tt.wantInstalled)
			}
			if s := servicesOf(got.Services); !slices.Equal(s, tt.wantServices) {
				t.Errorf("Services = %q, want %q", s, tt.wantServices)
			}
			if after := installedOf(planned); !slices.Equal(after, before) {
				t.Errorf("Verify changed its input: Installed = %q, was %q", after, before)
			}
		})
	}
}

// Checked only after the repository of another tool is added, because the
// first query failed, a dependency does not stop unpack either.
func TestVerifyAddedDependencyNotOffered(t *testing.T) {
	t.Parallel()
	p := presentPlan().WithoutPresent(plan.Present{Tools: map[string]string{"docker": "1", "docker-cli": "1"},
		Dependencies: anyVersion("git", "2.0")})
	p.Repos[0].URIs = []string{pgdgURI}
	p, issues := plan.Verify(p, fakeQuerier{err: errors.New("exit status 100")})
	if p.Checked || len(issues) != 1 || issues.HasErrors() {
		t.Fatalf("Verify() = Checked %v, %+v", p.Checked, issues)
	}
	got, issues := plan.VerifyAdded(p, fakeQuerier{offered: map[plan.Query][]plan.Available{apt("postgresql-16"): offer(pgdgURI, "16.4-2")}})
	if len(issues) != 1 || issues.HasErrors() || issues[0].Path != "tools.git" {
		t.Errorf("issues = %+v, want one warning about git", issues)
	}
	if cmds := commandStrings(got.Install); !got.Checked || !slices.Equal(cmds, []string{aptInstall + "postgresql-16=16.4-2"}) {
		t.Errorf("Checked = %v, Install = %q", got.Checked, cmds)
	}
	if installed := installedOf(got); !slices.Equal(installed, []string{"docker docker-ce 1", "docker-cli docker-ce-cli 1", "git git 2.0"}) {
		t.Errorf("Installed = %q", installed)
	}
}

// dependencyCase is one tool installed as a dependency: node, asked with a
// major, which is not in the name of the apt package; postgresql, with a
// minor; or git, with any version.
type dependencyCase struct {
	target catalog.Target
	pkg    plan.Package
	dep    plan.InstalledDependency
}

func (c dependencyCase) plan() plan.Plan {
	repo := plan.Repo{ResolvedRepo: catalog.ResolvedRepo{ID: "own", URIs: []string{pgdgURI}}, Tools: []string{c.pkg.ToolID}}
	p := plan.Plan{Target: c.target, Repos: []plan.Repo{repo}, Update: &plan.Command{Sudo: true, Argv: []string{"apt-get", "update"}},
		Packages: []plan.Package{c.pkg}}
	return p.WithoutPresent(plan.Present{Dependencies: map[string]plan.InstalledDependency{c.pkg.ToolID: c.dep}})
}

var (
	node22   = dependencyCase{trixie, plan.Package{ToolID: "node", Name: "nodejs"}, plan.InstalledDependency{Version: "22.11.0-1nodesource1", Requested: "22"}}
	postgres = dependencyCase{trixie, plan.Package{ToolID: "postgresql", Name: "postgresql-16", MinorPrefix: "16.4"},
		plan.InstalledDependency{Version: "16.4-1.pgdg13+1", Requested: "16.4"}}
	anyGit     = dependencyCase{trixie, plan.Package{ToolID: "git", Name: "git"}, plan.InstalledDependency{Version: "1:2.47.3-1"}}
	brewPython = dependencyCase{macOS, plan.Package{ToolID: "python", Name: "python@3.13"}, plan.InstalledDependency{Version: "3.13.9_1", Requested: "3.13"}}
	brewNode   = dependencyCase{macOS, plan.Package{ToolID: "node", Name: "node"}, plan.InstalledDependency{Version: "22.11.0", Requested: "22"}}
)

// leftAlone checks that got does nothing for the package of c, which it
// lists as installed, with one warning: problem and the command mark.
func leftAlone(t *testing.T, c dependencyCase, got plan.Plan, issues manifest.Issues, problem, mark string) {
	t.Helper()
	if len(got.Packages) != 0 || len(got.Install) != 0 || len(got.Repos) != 0 || got.Update != nil {
		t.Errorf("Install = %q, Repos = %q, Update = %v; want nothing", commandStrings(got.Install), reposOf(got), got.Update)
	}
	if installed, want := installedOf(got), []string{c.pkg.ToolID + " " + c.pkg.Name + " " + c.dep.Version}; !slices.Equal(installed, want) {
		t.Errorf("Installed = %q, want %q", installed, want)
	}
	want := "warning tools." + c.pkg.ToolID + ": " + problem + "; it is installed already (" + c.dep.Version + "), as a dependency of another " +
		"package: unpack leaves it as it is and does not mark it as chosen by you; to mark it, run '" + mark + "'"
	if lines := issueStrings(issues); !slices.Equal(lines, []string{want}) {
		t.Errorf("issues =\n%s\nwant\n%s", strings.Join(lines, "\n"), want)
	}
}

// Marking a dependency as chosen never takes it out of the version asked
// for, whatever is offered.
func TestVerifyDependencyVersion(t *testing.T) {
	t.Parallel()
	const markNode, markPython = "sudo apt-mark manual nodejs", "brew tab --installed-on-request python@3.13"
	tests := []struct {
		name    string
		tool    dependencyCase
		offered []string
		// wantInstall is empty when the package is left alone, with the
		// warning wantProblem.
		wantInstall string
		wantUpgrade string
		wantProblem string
		mark        string
	}{
		{name: "a newer major", tool: node22, offered: []string{"24.1.0-1nodesource1"},
			wantProblem: "no 22 version of nodejs is available; available: 24", mark: markNode},
		{name: "an older major", tool: node22, offered: []string{"20.19.2+dfsg-1"},
			wantProblem: "no 22 version of nodejs is available; available: 20", mark: markNode},
		{name: "a major with the same start", tool: node22, offered: []string{"220.1.0-1"},
			wantProblem: "no 22 version of nodejs is available; available: 220", mark: markNode},
		{name: "a newer version of the major", tool: node22, offered: []string{"22.12.0-1nodesource1"},
			wantInstall: aptInstall + "nodejs=22.12.0-1nodesource1", wantUpgrade: "22.12.0-1nodesource1"},
		{name: "the version of the major among others", tool: node22, offered: []string{"20.19.2+dfsg-1", "22.12.0-1nodesource1", "24.1.0-1nodesource1"},
			wantInstall: aptInstall + "nodejs=22.12.0-1nodesource1", wantUpgrade: "22.12.0-1nodesource1"},
		{name: "the installed version", tool: node22, offered: []string{"22.11.0-1nodesource1"},
			wantInstall: aptInstall + "nodejs=22.11.0-1nodesource1"},
		{name: "an older version of the major", tool: node22, offered: []string{"22.9.0-1nodesource1"},
			wantProblem: "the newest 22 version of nodejs available is 22.9.0-1nodesource1, older than the installed one", mark: markNode},
		{name: "a newer version of the minor", tool: postgres, offered: []string{"16.4-2.pgdg13+1", "16.9-1.pgdg13+1"},
			wantInstall: aptInstall + "postgresql-16=16.4-2.pgdg13+1", wantUpgrade: "16.4-2.pgdg13+1"},
		{name: "any version, newer", tool: anyGit, offered: []string{"1:2.50.0-1"}, wantInstall: aptInstall + "git", wantUpgrade: "1:2.50.0-1"},
		{name: "any version, older", tool: anyGit, offered: []string{"1:2.40.0-1"}, wantInstall: aptInstall + "git"},
		{name: "brew, the installed version without its revision", tool: brewPython, offered: []string{"3.13.9"}, wantInstall: "brew install python@3.13"},
		{name: "brew, a newer version", tool: brewPython, offered: []string{"3.13.10"}, wantInstall: "brew install python@3.13", wantUpgrade: "3.13.10"},
		// brew install keeps the installed one, and marks it.
		{name: "brew, an older version", tool: brewPython, offered: []string{"3.13.1"}, wantInstall: "brew install python@3.13"},
		{name: "brew, another major", tool: brewNode, offered: []string{"24.1.0"},
			wantProblem: "no 22 version of node is available; brew offers 24.1.0", mark: "brew tab --installed-on-request node"},
		{name: "brew, no stable version", tool: brewPython, offered: []string{""},
			wantProblem: "no 3.13 version of python@3.13 is available; brew offers one it does not name", mark: markPython},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			q := fakeQuerier{offered: map[plan.Query][]plan.Available{{Name: tt.tool.pkg.Name}: offer(debianURI, tt.offered...)}}
			got, issues := plan.Verify(tt.tool.plan(), q)
			if tt.wantInstall == "" {
				leftAlone(t, tt.tool, got, issues, tt.wantProblem, tt.mark)
				return
			}
			if cmds := commandStrings(got.Install); len(issues) != 0 || !slices.Equal(cmds, []string{tt.wantInstall}) || len(got.Installed) != 0 {
				t.Fatalf("Install = %q, Installed = %q, issues %+v; want %q", cmds, installedOf(got), issues, tt.wantInstall)
			}
			if v := got.Packages[0].UpgradesTo(); v != tt.wantUpgrade {
				t.Errorf("UpgradesTo() = %q, want %q", v, tt.wantUpgrade)
			}
		})
	}
}

// Without the versions offered, only a dependency asked with any version is
// installed again: when the query fails, and without Verify.
func TestDependencyVersionNotChecked(t *testing.T) {
	t.Parallel()
	checks := []struct {
		name string
		run  func(p plan.Plan) (plan.Plan, manifest.Issues)
	}{
		{"query fails", func(p plan.Plan) (plan.Plan, manifest.Issues) {
			got, issues := plan.Verify(p, fakeQuerier{err: errors.New("exit status 100")})
			if got.Checked || len(issues) == 0 || !strings.HasPrefix(issues[0].Message, "could not check packages with ") {
				t.Fatalf("Checked = %v, issues = %+v", got.Checked, issues)
			}
			return got, issues[1:]
		}},
		{"no verify", plan.LeaveUnchecked},
	}
	for _, check := range checks {
		for _, tt := range []struct {
			tool          dependencyCase
			problem, mark string
		}{
			{node22, "it was not checked that apt offers a 22 version of nodejs", "sudo apt-mark manual nodejs"},
			{postgres, "it was not checked that apt offers a 16.4 version of postgresql-16", "sudo apt-mark manual postgresql-16"},
			{brewPython, "it was not checked that brew offers a 3.13 version of python@3.13", "brew tab --installed-on-request python@3.13"},
		} {
			got, issues := check.run(tt.tool.plan())
			leftAlone(t, tt.tool, got, issues, tt.problem, tt.mark)
		}
		got, issues := check.run(anyGit.plan())
		if cmds := commandStrings(got.Install); len(issues) != 0 || !slices.Equal(cmds, []string{aptInstall + "git"}) {
			t.Errorf("%s: Install = %q, issues %+v; want git installed again", check.name, cmds, issues)
		}
		// Not installed: as before.
		missing := presentPlan().WithoutPresent(plan.Present{Tools: map[string]string{"docker": "1", "docker-cli": "1", "git": "2"}})
		got, issues = check.run(missing)
		if cmds := commandStrings(got.Install); len(issues) != 0 || !slices.Equal(cmds, []string{aptInstall + "postgresql-16"}) ||
			!slices.Equal(reposOf(got), []string{"pgdg postgresql"}) || got.Update == nil {
			t.Errorf("%s: Install = %q, Repos = %q, issues %+v; want postgresql-16 and its repository", check.name, cmds, reposOf(got), issues)
		}
	}
}

// The package lists change when unpack adds the repository of another tool:
// a dependency asked with a version is checked again.
func TestVerifyAddedDependencyVersion(t *testing.T) {
	t.Parallel()
	p := presentPlan()
	p.Repos[1].URIs = []string{pgdgURI}
	p.Packages = append([]plan.Package{node22.pkg}, p.Packages...)
	p = p.WithoutPresent(plan.Present{Tools: map[string]string{"docker": "1", "docker-cli": "1", "git": "2"},
		Dependencies: map[string]plan.InstalledDependency{"node": node22.dep}})
	p, issues := plan.Verify(p, fakeQuerier{offered: map[plan.Query][]plan.Available{apt("nodejs"): offer(debianURI, "22.12.0-1")}})
	if len(issues) != 0 || len(p.Packages) != 2 || p.Packages[0].Check.Version != "22.12.0-1" {
		t.Fatalf("Verify() = %+v, issues %+v", p.Packages, issues)
	}
	const postgresql = "postgresql-16=16.4-2"
	for _, tt := range []struct {
		name, nodejs, wantInstall string
		wantIssues                int
	}{
		{"another major", "24.1.0-1", postgresql, 1},
		{"another version of the major", "22.13.0-1", "nodejs=22.13.0-1 " + postgresql, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, issues := plan.VerifyAdded(p, fakeQuerier{offered: map[plan.Query][]plan.Available{
				apt("nodejs"): offer(debianURI, tt.nodejs), apt("postgresql-16"): offer(pgdgURI, "16.4-2"),
			}})
			if cmds := commandStrings(got.Install); !got.Checked || issues.HasErrors() || len(issues) != tt.wantIssues ||
				!slices.Equal(cmds, []string{aptInstall + tt.wantInstall}) {
				t.Errorf("Checked = %v, Install = %q, issues %+v; want %q", got.Checked, cmds, issues, tt.wantInstall)
			}
			if _, left := slices.BinarySearch(installedOf(got), "node nodejs 22.11.0-1nodesource1"); left != (tt.wantIssues == 1) {
				t.Errorf("Installed = %q", installedOf(got))
			}
		})
	}
	// unpack stops here; the plan returned does not install it either.
	got, issues := plan.VerifyAdded(p, fakeQuerier{err: errors.New("exit status 100")})
	if cmds := commandStrings(got.Install); got.Checked || len(issues) != 2 || !slices.Equal(cmds, []string{aptInstall + "postgresql-16"}) {
		t.Errorf("query fails: Checked = %v, Install = %q, issues %+v", got.Checked, cmds, issues)
	}
}

func TestWithoutPresentNothingLeft(t *testing.T) {
	t.Parallel()
	got := presentPlan().WithoutPresent(plan.Present{
		Tools:    map[string]string{"docker": "1", "docker-cli": "1", "git": "2", "postgresql": "16.4"},
		Services: map[string]bool{"docker": true, "postgresql": true},
	})
	if got.HasSteps() || got.HasChanges() || len(got.Steps()) != 0 {
		t.Errorf("steps = %q, HasChanges() = %v; want nothing to do", commandStrings(got.Steps()), got.HasChanges())
	}
	// Nothing to look up: a package no longer offered is not a problem.
	checked, issues := plan.Verify(got, fakeQuerier{err: errors.New("must not be asked")})
	if len(issues) != 0 || !checked.Checked || len(checked.Installed) != 4 {
		t.Errorf("Verify() = %+v, %+v", checked, issues)
	}
}

// A package another tool still has to install, in another version, may be
// shared: its service is enabled again.
func TestWithoutPresentSharedPackage(t *testing.T) {
	t.Parallel()
	p := plan.Plan{
		Target:   trixie,
		Packages: []plan.Package{{ToolID: "a", Name: "shared"}, {ToolID: "b", Name: "shared", MinorPrefix: "2.1"}},
		Services: []plan.Service{{ToolID: "a", Name: "shared"}},
	}
	got := p.WithoutPresent(plan.Present{Tools: map[string]string{"a": "2.0"}, Services: map[string]bool{"shared": true}})
	if cmds := commandStrings(got.Install); !slices.Equal(cmds, []string{aptInstall + "shared"}) {
		t.Errorf("Install = %q", cmds)
	}
	if len(got.Services) != 1 || len(got.Running) != 0 {
		t.Errorf("Services = %+v, Running = %+v; want the service enabled after the install", got.Services, got.Running)
	}
}

func TestWithoutPresentCasks(t *testing.T) {
	t.Parallel()
	p := plan.Plan{Target: macOS, Packages: []plan.Package{
		{ToolID: "docker", Name: "docker", Cask: true}, {ToolID: "docker-cli", Name: "docker"}, {ToolID: "vscode", Name: "code", Cask: true},
	}}
	got := p.WithoutPresent(plan.Present{Tools: map[string]string{"docker": "4.37.0"}})
	if cmds := commandStrings(got.Install); !slices.Equal(cmds, []string{"brew install docker", "brew install --cask code"}) {
		t.Errorf("Install = %q", cmds)
	}
	if len(got.Installed) != 1 || !got.Installed[0].Cask {
		t.Errorf("Installed = %+v, want the cask", got.Installed)
	}
}

// The packages of the locales are installed even when no tool is.
func TestWithoutPresentKeepsLocales(t *testing.T) {
	t.Parallel()
	have := plan.Present{Tools: map[string]string{"git": "2"}}
	git := plan.Plan{Target: dnfTarget, Packages: []plan.Package{{ToolID: "git", Name: "git"}}}
	vars := map[string]string{"LANG": "en_US.UTF-8"}
	want := []string{"sudo dnf install -y --setopt=install_weak_deps=False -- glibc-langpack-en"}

	before, issues := plan.AddLocales(git.WithoutPresent(have), vars, debian, &fakeLocales{list: builtins}, nil, nil, planTime)
	if cmds := commandStrings(before.Install); len(issues) != 0 || !slices.Equal(cmds, want) {
		t.Errorf("AddLocales after WithoutPresent: Install = %q, issues %+v; want %q", cmds, issues, want)
	}
	added, _ := plan.AddLocales(git, vars, debian, &fakeLocales{list: builtins}, nil, nil, planTime)
	if cmds := commandStrings(added.WithoutPresent(have).Install); !slices.Equal(cmds, want) {
		t.Errorf("WithoutPresent after AddLocales: Install = %q, want %q", cmds, want)
	}
}

func miseTools(m *plan.Mise) (tools, installed []string) {
	for _, t := range m.Tools {
		tools = append(tools, t.Spec())
	}
	for _, t := range m.Installed {
		installed = append(installed, t.Spec()+" "+t.Installed)
	}
	return tools, installed
}

func TestConfigureMiseInstalled(t *testing.T) {
	t.Parallel()
	m := miseManifest(map[string]string{"node": "22", "jq": "latest"})
	const line = `eval "$('/usr/bin/mise' activate bash)"`
	rc := rcblock.Start + "\n" + rcblock.Comment + "\n" + line + "\n" + rcblock.End + "\n"
	tree := newTree(map[string]treeNode{"/home/jane/.bashrc": {mode: 0o644, data: rc}})
	finder := fakeMise{found: "/usr/bin/mise"}
	configure := func(have map[string]string) plan.Plan {
		t.Helper()
		pl, issues := plan.Configure(plan.Plan{}.WithoutPresent(plan.Present{Mise: have}), m, janeMiseContext("/bin/bash"), tree, nil, finder)
		if len(issues) != 0 {
			t.Fatalf("issues = %+v", issues)
		}
		// The line that activates mise stays, whatever is installed.
		if pl.Env == nil || pl.Env.Activation != line || pl.Env.ActivationRemoved || pl.Env.State != userconf.EnvUnchanged {
			t.Errorf("Env = %+v, want the block unchanged", pl.Env)
		}
		return pl
	}

	some := configure(map[string]string{"node": "22.11.0"})
	tools, installed := miseTools(some.Mise)
	if !slices.Equal(tools, []string{"jq@latest"}) || !slices.Equal(installed, []string{"node@22 22.11.0"}) {
		t.Errorf("Tools = %q, Installed = %q", tools, installed)
	}
	if got := some.Mise.Command.String(); got != "/usr/bin/mise use --global jq@latest" || !some.HasChanges() {
		t.Errorf("Command = %q, HasChanges() = %v", got, some.HasChanges())
	}

	all := configure(map[string]string{"node": "22.11.0", "jq": "1.7.1", "go": "1.27"})
	tools, installed = miseTools(all.Mise)
	if len(tools) != 0 || !slices.Equal(installed, []string{"jq@latest 1.7.1", "node@22 22.11.0"}) {
		t.Errorf("Tools = %q, Installed = %q", tools, installed)
	}
	if all.Mise.HasChanges() || !all.Mise.Activates() || len(all.Mise.Command.Argv) != 0 || all.HasChanges() {
		t.Errorf("Mise = %+v, HasChanges() = %v; want nothing to do", all.Mise, all.HasChanges())
	}

	// Planned again, as after the clone of the dotfiles, they stay out.
	again, issues := plan.ConfigureAfterClone(all, m, janeMiseContext("/bin/bash"), tree, nil)
	if len(issues) != 0 || !reflect.DeepEqual(again.Mise, all.Mise) || !reflect.DeepEqual(again.Env, all.Env) || again.HasChanges() {
		t.Errorf("ConfigureAfterClone() = Mise %+v, Env %+v, issues %+v; want no change", again.Mise, again.Env, issues)
	}
}

// The block is still written on a machine whose rc file lacks it.
func TestConfigureMiseInstalledNotActivated(t *testing.T) {
	t.Parallel()
	pl := plan.Plan{}.WithoutPresent(plan.Present{Mise: map[string]string{"node": "22.11.0"}})
	pl, issues := plan.Configure(pl, miseManifest(map[string]string{"node": "22"}), janeMiseContext("/bin/bash"), homeOnly{}, nil,
		fakeMise{found: "/usr/bin/mise"})
	if len(issues) != 0 || pl.Env == nil || pl.Env.State != userconf.EnvCreateFile || pl.Mise.HasChanges() || !pl.HasChanges() {
		t.Errorf("Env = %+v, Mise = %+v, issues %+v; want only the block", pl.Env, pl.Mise, issues)
	}
}

// Dotfiles that write the mise configuration change what was read there.
func TestConfigureMiseConfigFromDotfiles(t *testing.T) {
	t.Parallel()
	ctx := janeMiseContext("/bin/bash")
	ctx.ManifestDir = "/home/jane/env"
	source := "dots"
	m := miseManifest(map[string]string{"node": "22"})
	m.Dotfiles = &manifest.Dotfiles{Source: &source}
	nodes := map[string]treeNode{
		"/home/jane/env/dots/.config/mise/config.toml": {mode: 0o644, data: "[tools]\n"},
		"/home/jane/.config/mise/config.toml":          {mode: 0o644, data: "[tools]\nnode = \"22\"\n"},
	}
	pl := plan.Plan{}.WithoutPresent(plan.Present{Mise: map[string]string{"node": "22.11.0"}})
	replaced, issues := plan.Configure(pl, m, ctx, newTree(nodes), nil, fakeMise{found: "/usr/bin/mise"})
	if len(issues) != 0 || len(replaced.Mise.Tools) != 1 || len(replaced.Mise.Installed) != 0 {
		t.Errorf("Mise = %+v, issues %+v; want node installed again", replaced.Mise, issues)
	}
	nodes["/home/jane/.config/mise/config.toml"] = treeNode{mode: fs.ModeSymlink | 0o777, link: "/home/jane/env/dots/.config/mise/config.toml"}
	inPlace, issues := plan.Configure(pl, m, ctx, newTree(nodes), nil, fakeMise{found: "/usr/bin/mise"})
	if len(issues) != 0 || len(inPlace.Mise.Tools) != 0 || len(inPlace.Mise.Installed) != 1 {
		t.Errorf("Mise = %+v, issues %+v; want node left out", inPlace.Mise, issues)
	}

	// The clone of the dotfiles brings the configuration: node is planned
	// again after it.
	url := "https://example.com/jane/dots.git"
	m.Dotfiles.Source = &url
	tree := newTree(map[string]treeNode{"/home/jane/.config/mise/config.toml": {mode: 0o644, data: "[tools]\nnode = \"22\"\n"}})
	before, issues := plan.Configure(pl, m, ctx, tree, gitFinder("/usr/bin/git"), fakeMise{found: "/usr/bin/mise"})
	if len(issues) != 0 || len(before.Mise.Tools) != 0 {
		t.Fatalf("before the clone: Mise = %+v, issues %+v", before.Mise, issues)
	}
	tree["/home/jane/.dotfiles"] = treeNode{mode: fs.ModeDir | 0o755}
	tree["/home/jane/.dotfiles/.git"] = treeNode{mode: fs.ModeDir | 0o755}
	tree["/home/jane/.dotfiles/.git/config"] = treeNode{mode: 0o644, data: "[remote \"origin\"]\n\turl = " + url + "\n"}
	tree["/home/jane/.dotfiles/.config"] = treeNode{mode: fs.ModeDir | 0o755}
	tree["/home/jane/.dotfiles/.config/mise"] = treeNode{mode: fs.ModeDir | 0o755}
	tree["/home/jane/.dotfiles/.config/mise/config.toml"] = treeNode{mode: 0o644, data: "[tools]\n"}
	after, issues := plan.ConfigureAfterClone(before, m, ctx, tree, gitFinder("/usr/bin/git"))
	if len(issues) != 0 || len(after.Mise.Tools) != 1 || after.Mise.Command.String() != "/usr/bin/mise use --global node@22" {
		t.Errorf("after the clone: Mise = %+v, issues %+v; want node planned", after.Mise, issues)
	}
}

// The package mise is installed and left out of the plan.
func TestConfigureMisePackageInstalled(t *testing.T) {
	t.Parallel()
	m := miseManifest(map[string]string{"node": "22"})
	m.Tools["mise"] = manifest.Tool{}
	pl := plan.Plan{Packages: []plan.Package{{ToolID: "mise", Name: "mise"}}}.
		WithoutPresent(plan.Present{Tools: map[string]string{"mise": "2026.12.1"}})
	found, issues := plan.Configure(pl, m, janeMiseContext("/bin/bash"), homeOnly{}, nil, fakeMise{found: "/usr/bin/mise"})
	if len(issues) != 0 || found.Mise == nil || found.Mise.AfterInstall || found.Mise.Path != "/usr/bin/mise" {
		t.Errorf("Mise = %+v, issues %+v; want the mise found", found.Mise, issues)
	}
	_, issues = plan.Configure(pl, m, janeMiseContext("/bin/bash"), homeOnly{}, nil, fakeMise{})
	want := "error mise: the package mise of [tools] is installed (2026.12.1), but mise is not where valise runs it from " +
		"(find mise: file does not exist); install the package again yourself"
	if got := issueStrings(issues); !slices.Equal(got, []string{want}) {
		t.Errorf("issues = %q, want %q", got, want)
	}
}

// The package git is installed and left out of the plan, without its
// program: adding git to [tools] would not help.
func TestConfigureGitPackageInstalled(t *testing.T) {
	t.Parallel()
	url := "https://example.com/jane/dots.git"
	m := &manifest.Manifest{Dotfiles: &manifest.Dotfiles{Source: &url}, Tools: map[string]manifest.Tool{"git": {}}}
	pl := plan.Plan{Packages: []plan.Package{{ToolID: "git", Name: "git"}}}.
		WithoutPresent(plan.Present{Tools: map[string]string{"git": "1:2.47.3-0+deb13u1"}})
	_, issues := plan.Configure(pl, m, janeContext(), newTree(map[string]treeNode{"/home/jane/.profile": {mode: 0o644}}), gitFinder(""), nil)
	want := "error dotfiles.source: file does not exist, although the package git (1:2.47.3-0+deb13u1) of [tools] is installed; " +
		"unpack needs git to clone the dotfiles: install the package again yourself"
	if got := issueStrings(issues); !slices.Equal(got, []string{want}) {
		t.Errorf("issues = %q, want %q", got, want)
	}
}

// The package of the shell is installed and left out of the plan.
func TestConfigureShellInstalled(t *testing.T) {
	t.Parallel()
	pl := plan.Plan{Packages: []plan.Package{{ToolID: "zsh", Name: "zsh"}}}.
		WithoutPresent(plan.Present{Tools: map[string]string{"zsh": "5.9-8"}})
	tests := []struct {
		name    string
		machine etcFiles
		want    []string
	}{
		{name: "listed", machine: etcFiles{accounts: janeAccounts, shells: shellsZsh}},
		{
			name: "not listed", machine: etcFiles{accounts: janeAccounts, shells: "/bin/sh\n/bin/bash\n"},
			want: []string{"error shell.default: the package zsh of [tools] is installed (5.9-8), but /etc/shells does not list zsh; " +
				"add its path there as root"},
		},
		{
			name: "not executable", machine: etcFiles{accounts: janeAccounts, shells: shellsZsh, missing: []string{"/usr/bin/zsh"}},
			want: []string{"error shell.default: /etc/shells lists /usr/bin/zsh, but it does not exist, although the package zsh of [tools] " +
				"is installed (5.9-8); install it again yourself"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, issues := plan.Configure(pl, shellManifest(manifest.ShellZsh), janeContext(), tt.machine, nil, nil)
			if s := issueStrings(issues); !slices.Equal(s, tt.want) {
				t.Errorf("issues = %q, want %q", s, tt.want)
			}
			if tt.want == nil && (got.Shell == nil || got.Shell.State != plan.ShellChange) {
				t.Errorf("Shell = %+v, want it changed to the one listed", got.Shell)
			}
		})
	}
}
