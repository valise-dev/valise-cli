package machinecheck

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// testCatalog is a small catalog: node with majors and LTS, postgresql with
// a versioned package and a service, ripgrep with a command, and
// build-essential for apt only.
func testCatalog() *catalog.Catalog {
	return &catalog.Catalog{Tools: map[string]catalog.Tool{
		"node": {
			ID: "node", Command: "node",
			Versions: catalog.Versions{Default: catalog.DefaultLatest, Majors: true, LTS: "26"},
			APT:      &catalog.APTPackage{Package: "nodejs", Latest: catalog.LatestFromDistro, Versioned: "nodejs-{major}"},
			Brew:     &catalog.BrewPackage{Formula: "node", Versioned: "node@{major}"},
		},
		"postgresql": {
			ID:       "postgresql",
			Versions: catalog.Versions{Default: catalog.DefaultLatest, Majors: true},
			Service:  &catalog.Service{Systemd: "postgresql", Brew: catalog.FormulaVar},
			APT:      &catalog.APTPackage{Package: "postgresql", Latest: catalog.LatestFromDistro, Versioned: "postgresql-{major}"},
			Brew:     &catalog.BrewPackage{Formula: "postgresql@18", Versioned: "postgresql@{major}"},
		},
		"ripgrep": {
			ID: "ripgrep", Command: "rg",
			Versions: catalog.Versions{Default: catalog.DefaultLatest},
			APT:      &catalog.APTPackage{Package: "ripgrep", Latest: catalog.LatestFromDistro},
			Brew:     &catalog.BrewPackage{Formula: "ripgrep"},
		},
		"build-essential": {
			ID:       "build-essential",
			Versions: catalog.Versions{Default: catalog.DefaultSystem},
			APT:      &catalog.APTPackage{Package: "build-essential", Latest: catalog.LatestFromDistro},
		},
	}}
}

func ptr[T any](v T) *T { return &v }

var trixie = catalog.Target{Manager: platform.ManagerAPT, OS: platform.OSLinux, Codename: "trixie", Arch: "amd64"}

func TestExpect(t *testing.T) {
	t.Parallel()
	c := testCatalog()
	m := &manifest.Manifest{
		Tools: map[string]manifest.Tool{
			"node":            {Version: ptr("lts")},
			"postgresql":      {Version: ptr("16.4"), Service: true, LongForm: true},
			"ripgrep":         {},
			"build-essential": {},
			"fzf":             {Platforms: []manifest.Platform{manifest.PlatformDarwin}, LongForm: true},
		},
		Shell:   &manifest.Shell{},
		EnvVars: map[string]string{"EDITOR": "vim"},
	}
	tests := []struct {
		name   string
		target catalog.Target
		want   Expected
	}{
		{
			name:   "apt",
			target: trixie,
			want: Expected{
				Tools: []Tool{
					{ID: "build-essential", Package: plan.Query{Name: "build-essential"}, Requested: "system"},
					{ID: "fzf", Placement: SkippedByPlatform},
					{ID: "node", Package: plan.Query{Name: "nodejs-26"}, Requested: "lts (26)", Prefix: "26", Command: "node"},
					{ID: "postgresql", Package: plan.Query{Name: "postgresql-16"}, Requested: "16.4", Prefix: "16.4"},
					{ID: "ripgrep", Package: plan.Query{Name: "ripgrep"}, Requested: "latest", Command: "rg"},
				},
				Services:    []Service{{ToolID: "postgresql", Name: "postgresql"}},
				NotCompared: []string{"shell", "env_vars"},
			},
		},
		{
			name:   "brew",
			target: catalog.Target{Manager: platform.ManagerBrew, OS: platform.OSDarwin},
			want: Expected{
				Tools: []Tool{
					{ID: "build-essential", Placement: Unavailable},
					{ID: "fzf", Placement: Unavailable},
					{ID: "node", Package: plan.Query{Name: "node@26"}, Requested: "lts (26)", Prefix: "26", Command: "node"},
					// brew cannot pin a minor version: plan leaves the tool out.
					{ID: "postgresql", Placement: Unavailable},
					{ID: "ripgrep", Package: plan.Query{Name: "ripgrep"}, Requested: "latest", Command: "rg"},
				},
				NotCompared: []string{"shell", "env_vars"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p, _ := plan.Build(m, c, tt.target, plan.Facts{Systemd: true})
			if got := Expect(m, c, p); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Expect() =\n%+v\nwant\n%+v", got, tt.want)
			}
		})
	}
}

func TestRequested(t *testing.T) {
	t.Parallel()
	node := testCatalog().Tools["node"]
	system := testCatalog().Tools["build-essential"]
	tests := []struct {
		name       string
		tool       manifest.Tool
		ct         catalog.Tool
		wantShown  string
		wantPrefix string
	}{
		{"default latest", manifest.Tool{}, node, "latest", ""},
		{"default system", manifest.Tool{}, system, "system", ""},
		{"latest", manifest.Tool{Version: ptr("latest")}, node, "latest", ""},
		{"system", manifest.Tool{Version: ptr("system")}, node, "system", ""},
		{"lts", manifest.Tool{Version: ptr("lts")}, node, "lts (26)", "26"},
		{"major", manifest.Tool{Version: ptr("22")}, node, "22", "22"},
		{"minor", manifest.Tool{Version: ptr("22.11")}, node, "22.11", "22.11"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shown, prefix := requested(tt.tool, tt.ct)
			if shown != tt.wantShown || prefix != tt.wantPrefix {
				t.Errorf("requested() = %q, %q; want %q, %q", shown, prefix, tt.wantShown, tt.wantPrefix)
			}
		})
	}
}

func TestCompareTools(t *testing.T) {
	t.Parallel()
	nodePkg := plan.Query{Name: "nodejs"}
	node := Tool{ID: "node", Package: nodePkg, Requested: "22", Prefix: "22", Command: "node"}
	tests := []struct {
		name      string
		tool      Tool
		state     State
		want      ToolStatus
		installed string
		path      string
	}{
		{"any version of latest", Tool{ID: "git", Package: plan.Query{Name: "git"}, Requested: "latest"},
			State{Installed: map[plan.Query]string{{Name: "git"}: "1:2.47.3-0+deb13u1"}}, OK, "1:2.47.3-0+deb13u1", ""},
		{"same major", node, State{Installed: map[plan.Query]string{nodePkg: "22.11.0-1nodesource1"}}, OK, "22.11.0-1nodesource1", ""},
		{"other major", node, State{Installed: map[plan.Query]string{nodePkg: "20.19.2+dfsg-1"}},
			DifferentVersion, "20.19.2+dfsg-1", ""},
		{"major is not a prefix of a longer number", node, State{Installed: map[plan.Query]string{nodePkg: "220.1"}},
			DifferentVersion, "220.1", ""},
		{"epoch ignored", Tool{ID: "docker", Package: plan.Query{Name: "docker-ce"}, Prefix: "27"},
			State{Installed: map[plan.Query]string{{Name: "docker-ce"}: "5:27.3.1-1~debian.13~trixie"}}, OK, "5:27.3.1-1~debian.13~trixie", ""},
		{"same minor", Tool{ID: "postgresql", Package: plan.Query{Name: "postgresql-16"}, Prefix: "16.4"},
			State{Installed: map[plan.Query]string{{Name: "postgresql-16"}: "16.4-1.pgdg13+1"}}, OK, "16.4-1.pgdg13+1", ""},
		{"other minor", Tool{ID: "postgresql", Package: plan.Query{Name: "postgresql-16"}, Prefix: "16.4"},
			State{Installed: map[plan.Query]string{{Name: "postgresql-16"}: "16.2-1"}}, DifferentVersion, "16.2-1", ""},
		{"brew revision ignored", Tool{ID: "postgresql", Package: plan.Query{Name: "postgresql@16"}, Prefix: "16"},
			State{Installed: map[plan.Query]string{{Name: "postgresql@16"}: "16_1"}}, OK, "16_1", ""},
		{"missing", node, State{Installed: map[plan.Query]string{}}, Missing, "", ""},
		{"not managed", node, State{Installed: map[plan.Query]string{}, Commands: map[string]string{"node": "/home/u/.nvm/bin/node"}},
			NotManaged, "", "/home/u/.nvm/bin/node"},
		{"command of an installed package is ignored", node,
			State{Installed: map[plan.Query]string{nodePkg: "22.1.0"}, Commands: map[string]string{"node": "/usr/bin/node"}}, OK, "22.1.0", ""},
		{"no command", Tool{ID: "postgresql", Package: plan.Query{Name: "postgresql"}},
			State{Installed: map[plan.Query]string{}, Commands: map[string]string{"": "/x"}}, Missing, "", ""},
		{"cask", Tool{ID: "vscode", Package: plan.Query{Name: "visual-studio-code", Cask: true}},
			State{Installed: map[plan.Query]string{{Name: "visual-studio-code"}: "1.0"}}, Missing, "", ""},
		{"skipped", Tool{ID: "fzf", Placement: SkippedByPlatform}, State{InstalledErr: errors.New("boom")}, Skipped, "", ""},
		{"not available", Tool{ID: "fzf", Placement: Unavailable}, State{}, NotAvailable, "", ""},
		{"query failed", node, State{InstalledErr: errors.New("boom")}, Unknown, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := Compare(Expected{Tools: []Tool{tt.tool}}, tt.state)
			got := r.Tools[0]
			if got.Status != tt.want || got.Installed != tt.installed || got.CommandPath != tt.path || got.Tool.ID != tt.tool.ID {
				t.Errorf("Compare() tool = %+v; want status %d, installed %q, path %q", got, tt.want, tt.installed, tt.path)
			}
		})
	}
}

func TestReportVerdict(t *testing.T) {
	t.Parallel()
	svc := Service{ToolID: "postgresql", Name: "postgresql"}
	running := ServiceState{Enabled: true, Running: true, Detail: "enabled, active"}
	tests := []struct {
		name         string
		state        State
		tools        []Tool
		wantTools    int
		wantServices int
		wantFailed   bool
	}{
		{"all ok", State{Installed: map[plan.Query]string{{Name: "git"}: "2"}, Services: map[string]ServiceState{"postgresql": running}},
			[]Tool{{ID: "git", Package: plan.Query{Name: "git"}}}, 0, 0, false},
		{"not managed and skipped do not differ", State{Installed: map[plan.Query]string{}, Commands: map[string]string{"git": "/opt/git"},
			Services: map[string]ServiceState{"postgresql": running}},
			[]Tool{{ID: "git", Package: plan.Query{Name: "git"}, Command: "git"}, {ID: "fzf", Placement: SkippedByPlatform}}, 0, 0, false},
		{"missing tool and stopped service", State{Installed: map[plan.Query]string{},
			Services: map[string]ServiceState{"postgresql": {Enabled: true, Detail: "enabled, inactive"}}},
			[]Tool{{ID: "git", Package: plan.Query{Name: "git"}}}, 1, 1, false},
		{"service not enabled", State{Installed: map[plan.Query]string{}, Services: map[string]ServiceState{"postgresql": {Running: true}}},
			nil, 0, 1, false},
		{"service error", State{ServiceErrs: map[string]error{"postgresql": errors.New("boom")}}, nil, 0, 0, true},
		{"query error", State{InstalledErr: errors.New("boom"), Services: map[string]ServiceState{"postgresql": running}},
			[]Tool{{ID: "git", Package: plan.Query{Name: "git"}}}, 0, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := Compare(Expected{Tools: tt.tools, Services: []Service{svc}}, tt.state)
			tools, services := r.Differences()
			if tools != tt.wantTools || services != tt.wantServices || r.Failed() != tt.wantFailed {
				t.Errorf("Differences() = %d, %d, Failed() = %t; want %d, %d, %t",
					tools, services, r.Failed(), tt.wantTools, tt.wantServices, tt.wantFailed)
			}
		})
	}
}

// fakeMachine answers from its fields and records what it was asked.
type fakeMachine struct {
	installed   map[plan.Query]string
	err         error
	paths       map[string]string
	services    map[string]ServiceState
	serviceErrs map[string]error

	queries [][]plan.Query
	looked  []string
}

func (f *fakeMachine) Installed(queries []plan.Query) (map[plan.Query]string, error) {
	f.queries = append(f.queries, queries)
	return f.installed, f.err
}

func (f *fakeMachine) Service(name string) (ServiceState, error) {
	if err := f.serviceErrs[name]; err != nil {
		return ServiceState{}, err
	}
	return f.services[name], nil
}

func (f *fakeMachine) LookPath(name string) (string, error) {
	f.looked = append(f.looked, name)
	if p, ok := f.paths[name]; ok {
		return p, nil
	}
	return "", errors.New("not found")
}

func TestInspect(t *testing.T) {
	t.Parallel()
	e := Expected{
		Tools: []Tool{
			{ID: "ripgrep", Package: plan.Query{Name: "ripgrep"}, Command: "rg"},
			{ID: "node", Package: plan.Query{Name: "nodejs"}, Command: "node"},
			{ID: "git", Package: plan.Query{Name: "git"}, Command: "git"},
			{ID: "postgresql", Package: plan.Query{Name: "postgresql"}},
			{ID: "fzf", Placement: SkippedByPlatform, Command: "fzf"},
			{ID: "vscode", Placement: Unavailable, Command: "code"},
		},
		Services: []Service{{ToolID: "postgresql", Name: "postgresql"}, {ToolID: "redis", Name: "redis-server"}},
	}
	errService := errors.New("systemctl not found")
	m := &fakeMachine{
		installed:   map[plan.Query]string{{Name: "git"}: "2.47"},
		paths:       map[string]string{"rg": "/usr/local/bin/rg", "git": "/usr/bin/git"},
		services:    map[string]ServiceState{"postgresql": {Enabled: true, Running: true}},
		serviceErrs: map[string]error{"redis-server": errService},
	}
	s := Inspect(e, m)
	wantQueries := [][]plan.Query{{{Name: "git"}, {Name: "nodejs"}, {Name: "postgresql"}, {Name: "ripgrep"}}}
	if !reflect.DeepEqual(m.queries, wantQueries) {
		t.Errorf("queries = %v, want %v", m.queries, wantQueries)
	}
	// Only the commands of tools placed here whose package is missing.
	if want := []string{"rg", "node"}; !slices.Equal(m.looked, want) {
		t.Errorf("looked for %q, want %q", m.looked, want)
	}
	if want := map[string]string{"rg": "/usr/local/bin/rg"}; !reflect.DeepEqual(s.Commands, want) {
		t.Errorf("Commands = %v, want %v", s.Commands, want)
	}
	if !s.Services["postgresql"].Running || !errors.Is(s.ServiceErrs["redis-server"], errService) {
		t.Errorf("Services = %v, ServiceErrs = %v", s.Services, s.ServiceErrs)
	}
}

func TestInspectQueryError(t *testing.T) {
	t.Parallel()
	e := Expected{Tools: []Tool{{ID: "ripgrep", Package: plan.Query{Name: "ripgrep"}, Command: "rg"}}}
	errQuery := errors.New("dpkg-query not found")
	m := &fakeMachine{err: errQuery, paths: map[string]string{"rg": "/usr/bin/rg"}}
	s := Inspect(e, m)
	if !errors.Is(s.InstalledErr, errQuery) || len(m.looked) != 0 {
		t.Errorf("InstalledErr = %v, looked = %q; want the query error and no lookups", s.InstalledErr, m.looked)
	}
}

func TestInspectNothingToQuery(t *testing.T) {
	t.Parallel()
	m := &fakeMachine{err: errors.New("must not be called")}
	s := Inspect(Expected{Tools: []Tool{{ID: "fzf", Placement: SkippedByPlatform}}}, m)
	if s.InstalledErr != nil || len(m.queries) != 0 {
		t.Errorf("InstalledErr = %v, queries = %v; want no query", s.InstalledErr, m.queries)
	}
}

// TestVersionMatchesNative checks versions as rpm and pacman print them,
// with epoch and release.
func TestVersionMatchesNative(t *testing.T) {
	t.Parallel()
	tests := []struct {
		version, prefix string
		want            bool
	}{
		{"1:22.23.1-4.fc45", "22", true},
		{"1:22.23.1-4.fc45", "22.23", true},
		{"1:22.23.1-4.fc45", "22.23.1", true},
		{"1:22.23.1-4.fc45", "2", false},
		{"1:22.23.1-4.fc45", "22.2", false},
		{"18.3-12.fc45", "18", true},
		{"18.3-12.fc45", "18.3.12", false},
		{"2:1.27.4-1", "1.27", true},
		{"26.14.0-1", "26.1", false},
		{"5-3", "5.3", false},
	}
	for _, tt := range tests {
		if got := plan.VersionMatches(tt.version, tt.prefix); got != tt.want {
			t.Errorf("VersionMatches(%q, %q) = %v, want %v", tt.version, tt.prefix, got, tt.want)
		}
	}
}
