package machinecheck

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/plan"
)

// fakeChosen are the packages chosen by the user, or an error.
type fakeChosen struct {
	names []string
	err   error
	asked *int
}

func (f fakeChosen) Chosen() (map[plan.Query]bool, error) {
	if f.asked != nil {
		*f.asked++
	}
	if f.err != nil {
		return nil, f.err
	}
	out := map[plan.Query]bool{}
	for _, n := range f.names {
		out[plan.Query{Name: n}] = true
	}
	return out, nil
}

func issueLines(issues manifest.Issues) []string {
	var out []string
	for _, i := range issues {
		out = append(out, i.Severity.String()+" "+i.Path+": "+i.Message)
	}
	return out
}

func TestFindPresent(t *testing.T) {
	t.Parallel()
	q := func(name string) plan.Query { return plan.Query{Name: name} }
	e := Expected{
		Tools: []Tool{
			{ID: "docker", Package: q("docker-ce"), Prefix: "27"},
			{ID: "fzf", Placement: SkippedByPlatform},
			{ID: "git", Package: q("git")},
			{ID: "node", Package: q("nodejs"), Prefix: "26", Command: "node"},
			{ID: "postgresql", Package: q("postgresql-16"), Prefix: "16.4"},
			{ID: "ripgrep", Package: q("ripgrep"), Command: "rg"},
		},
		Services: []Service{{ToolID: "docker", Name: "docker"}, {ToolID: "node", Name: "node"}, {ToolID: "postgresql", Name: "postgresql"}},
	}
	machine := func() *fakeMachine {
		return &fakeMachine{
			installed: map[plan.Query]string{
				q("docker-ce"): "5:27.3.1-1~debian.13~trixie", q("git"): "1:2.47.3-0+deb13u1", q("nodejs"): "20.19.2+dfsg-1",
				q("postgresql-16"): "16.4-1.pgdg13+1",
			},
			// In PATH, but not from its package.
			paths: map[string]string{"rg": "/usr/local/bin/rg"},
			services: map[string]ServiceState{
				"docker": {Enabled: true, Running: true}, "node": {Enabled: true, Running: true}, "postgresql": {Enabled: true},
			},
		}
	}
	all := []string{"docker-ce", "git", "nodejs", "postgresql-16"}
	installed := map[string]string{"docker": "5:27.3.1-1~debian.13~trixie", "git": "1:2.47.3-0+deb13u1", "postgresql": "16.4-1.pgdg13+1"}
	tests := []struct {
		name         string
		change       func(m *fakeMachine)
		chosen       ChosenReader
		wantTools    map[string]string
		wantDeps     map[string]plan.InstalledDependency
		wantServices map[string]bool
		wantIssues   []string
	}{
		{
			name: "every reason counts", wantTools: installed, wantServices: map[string]bool{"docker": true},
		},
		{
			name: "all chosen", chosen: fakeChosen{names: all}, wantTools: installed, wantServices: map[string]bool{"docker": true},
		},
		{
			// Its service is read: the package is there. The one of node, in
			// another version, is not.
			name: "a dependency stays in the plan", chosen: fakeChosen{names: []string{"git", "nodejs"}},
			change:    func(m *fakeMachine) { m.serviceErrs = map[string]error{"node": errors.New("must not be asked")} },
			wantTools: map[string]string{"git": "1:2.47.3-0+deb13u1"},
			wantDeps: map[string]plan.InstalledDependency{
				"docker":     {Version: "5:27.3.1-1~debian.13~trixie", Requested: "27"},
				"postgresql": {Version: "16.4-1.pgdg13+1", Requested: "16.4"},
			},
			wantServices: map[string]bool{"docker": true},
		},
		{
			name: "reasons not read", chosen: fakeChosen{err: errors.New("apt-mark not found")},
			wantIssues: []string{"warning tools: could not read which packages were installed only as dependencies, " +
				"so the plan installs them all: apt-mark not found"},
		},
		{
			name: "packages not read", change: func(m *fakeMachine) { m.installed, m.err = nil, errors.New("dpkg-query not found") },
			wantIssues: []string{"warning tools: could not read the installed packages, so the plan installs them all: dpkg-query not found"},
		},
		{
			name:      "a service not read",
			change:    func(m *fakeMachine) { m.serviceErrs = map[string]error{"docker": errors.New("timed out")} },
			wantTools: installed,
			wantIssues: []string{"warning tools.docker.service: could not read the state of docker, " +
				"so the plan enables it: timed out"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := machine()
			if tt.change != nil {
				tt.change(m)
			}
			got, issues := FindPresent(e, Readers{Machine: m, Chosen: tt.chosen})
			want := plan.Present{Tools: tt.wantTools, Dependencies: tt.wantDeps, Services: tt.wantServices, Mise: map[string]string{}}
			if want.Tools == nil {
				want.Tools = map[string]string{}
			}
			if want.Services == nil {
				want.Services = map[string]bool{}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("FindPresent() = %+v, want %+v", got, want)
			}
			if lines := issueLines(issues); !slices.Equal(lines, tt.wantIssues) {
				t.Errorf("issues = %q, want %q", lines, tt.wantIssues)
			}
		})
	}
}

func TestFindPresentNothingInstalled(t *testing.T) {
	t.Parallel()
	asked := 0
	e := Expected{Tools: []Tool{{ID: "git", Package: plan.Query{Name: "git"}}}}
	got, issues := FindPresent(e, Readers{Machine: &fakeMachine{}, Chosen: fakeChosen{err: errors.New("boom"), asked: &asked}})
	if len(got.Tools) != 0 || len(issues) != 0 || asked != 0 {
		t.Errorf("FindPresent() = %+v, %+v, asked %d; want nothing and the reasons not read", got, issues, asked)
	}
}

// The reason of a cask is not read.
func TestFindPresentCask(t *testing.T) {
	t.Parallel()
	docker, jq := plan.Query{Name: "docker-desktop", Cask: true}, plan.Query{Name: "jq"}
	cask := Tool{ID: "docker", Package: docker}
	m := &fakeMachine{installed: map[plan.Query]string{docker: "4.37.1", jq: "1.8.2"}}
	asked := 0
	got, issues := FindPresent(Expected{Tools: []Tool{cask}}, Readers{Machine: m, Chosen: fakeChosen{asked: &asked}})
	if got.Tools["docker"] != "4.37.1" || len(issues) != 0 || asked != 0 {
		t.Errorf("FindPresent() = %+v, %+v, asked %d; want the cask, and the reasons not read", got, issues, asked)
	}
	// With the reasons not read, only the formula is planned again.
	got, issues = FindPresent(Expected{Tools: []Tool{cask, {ID: "jq", Package: jq}}},
		Readers{Machine: m, Chosen: fakeChosen{err: errors.New("brew failed")}})
	if len(got.Tools) != 1 || got.Tools["docker"] != "4.37.1" || got.Dependencies != nil || len(issues) != 1 {
		t.Errorf("FindPresent() = %+v, %+v; want the cask alone and a warning", got, issues)
	}
}

func TestFindPresentMise(t *testing.T) {
	t.Parallel()
	installs := func(tool string) string { return misePaths.DataDir + "/installs/" + tool }
	e := miseExpected("bun", "1", "deno", "2", "node", "22", "pnpm", "10")
	files := fakeMiseFiles{
		files: map[string]string{misePaths.Config: "[tools]\nnode = \"22\"\npnpm = \"9\"\nbun = \"1\"\ndeno = \"2\"\n"},
		dirs:  map[string][]string{installs("node"): {"22.11.0"}, installs("pnpm"): {"10.2.0"}},
		errs:  map[string]error{installs("deno"): errors.New("permission denied")},
	}
	tests := []struct {
		name       string
		readers    Readers
		want       map[string]string
		wantIssues []string
	}{
		{
			name: "only the ones ok", readers: Readers{MisePaths: misePaths, MiseFiles: files}, want: map[string]string{"node": "22.11.0"},
			wantIssues: []string{"warning mise.tools.deno: could not read what mise has installed, so the plan installs it: read " +
				installs("deno") + ": permission denied"},
		},
		{
			name: "configuration not read",
			readers: Readers{MisePaths: misePaths, MiseFiles: fakeMiseFiles{
				dirs: files.dirs, errs: map[string]error{misePaths.Config: errors.New("permission denied")},
			}},
			want: map[string]string{},
			wantIssues: []string{"warning mise: could not read what mise has installed, so the plan installs every tool of [mise]: read " +
				misePaths.Config + ": permission denied"},
		},
		// planMise reports it, as an error.
		{name: "no home directory", readers: Readers{MiseFiles: files}, want: map[string]string{}},
		{name: "no files", readers: Readers{MisePaths: misePaths}, want: map[string]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.readers.Machine = &fakeMachine{err: errors.New("must not be called")}
			got, issues := FindPresent(e, tt.readers)
			if !reflect.DeepEqual(got.Mise, tt.want) || len(got.Tools)+len(got.Services) != 0 {
				t.Errorf("FindPresent() = %+v, want only Mise %v", got, tt.want)
			}
			if lines := issueLines(issues); !slices.Equal(lines, tt.wantIssues) {
				t.Errorf("issues = %q, want %q", lines, tt.wantIssues)
			}
		})
	}
}
