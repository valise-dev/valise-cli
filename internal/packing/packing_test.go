package packing_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	catalogdata "github.com/valise-dev/valise-cli/catalog"
	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/catalog/catalogfile"
	"github.com/valise-dev/valise-cli/internal/machinecheck"
	"github.com/valise-dev/valise-cli/internal/packing"
	"github.com/valise-dev/valise-cli/internal/platform"
)

func embeddedCatalog(t *testing.T) *catalog.Catalog {
	t.Helper()
	c, err := catalogfile.Load(catalogdata.FS())
	if err != nil {
		t.Fatalf("load the embedded catalog: %v", err)
	}
	return c
}

var (
	trixie = catalog.Target{Manager: platform.ManagerAPT, OS: platform.OSLinux, Codename: "trixie", Arch: "amd64"}
	fedora = catalog.Target{Manager: platform.ManagerDNF, OS: platform.OSLinux}
	arch   = catalog.Target{Manager: platform.ManagerPacman, OS: platform.OSLinux}
	macOS  = catalog.Target{Manager: platform.ManagerBrew, OS: platform.OSDarwin}
)

// summary is a Result in a form easy to compare: "id=version" per tool,
// with "+service" when captured, and the names of the packages left out.
type summary struct {
	tools      []string
	others     map[string][]string
	excluded   []string
	notCatalog []string
	uncaptured []string
}

func summarize(r packing.Result) summary {
	s := summary{others: map[string][]string{}}
	for _, t := range r.Tools {
		entry := t.ID + "=" + t.Version + " (" + t.Package.Name + ")"
		if t.Service {
			entry += "+service"
		}
		s.tools = append(s.tools, entry)
		if len(t.Others) > 0 {
			s.others[t.ID] = t.Others
		}
	}
	s.excluded = r.Excluded
	for _, p := range r.NotInCatalog() {
		s.notCatalog = append(s.notCatalog, p.Name)
	}
	for _, u := range r.Uncaptured {
		if u.ToolID != "" {
			s.uncaptured = append(s.uncaptured, u.ToolID+":"+u.Package.Name)
		}
	}
	return s
}

func pkgs(nameVersions ...string) []packing.Package {
	var out []packing.Package
	for _, nv := range nameVersions {
		name, version, _ := strings.Cut(nv, " ")
		cask := false
		if n, ok := strings.CutPrefix(name, "cask:"); ok {
			name, cask = n, true
		}
		out = append(out, packing.Package{Name: name, Version: version, Cask: cask})
	}
	return out
}

func TestBuild(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	riscv := trixie
	riscv.Arch = "riscv64"
	plucky := trixie
	plucky.Codename = "plucky"
	tests := []struct {
		name   string
		target catalog.Target
		in     packing.Input
		want   summary
	}{
		{
			name:   "apt: majors, latest, system, services, excluded, not in catalog",
			target: trixie,
			in: packing.Input{
				Installed: pkgs("jq 1.7.1-6", "htop 3.4.1-5", "nodejs 20.19.2+dfsg-1+deb13u3",
					"postgresql-16 16.4-1.pgdg13+1", "postgresql 16+278", "docker.io 26.1.5+dfsg1-9+deb13u1",
					"redis-server 5:8.0.2-3", "nginx 1.26.3-3", "libc6 2.41-12", "zzz-local 1.0"),
				Services: true,
				Enabled:  map[string]bool{"redis-server": true, "docker": false},
				Exclude:  []string{"htop"},
			},
			want: summary{
				tools: []string{
					"docker=system (docker.io)", "jq=latest (jq)", "nginx=latest (nginx)", "node=20 (nodejs)",
					"postgresql=16 (postgresql-16)", "redis=latest (redis-server)+service",
				},
				others:     map[string][]string{"postgresql": {"postgresql"}},
				excluded:   []string{"htop"},
				notCatalog: []string{"libc6", "zzz-local"},
			},
		},
		{
			name:   "apt: no systemd captures no service",
			target: trixie,
			in: packing.Input{
				Installed: pkgs("redis-server 5:8.0.2-3"),
				Enabled:   map[string]bool{"redis-server": true},
			},
			want: summary{tools: []string{"redis=latest (redis-server)"}, others: map[string][]string{}},
		},
		{
			name:   "apt: major whose repository has no packages for the architecture falls back to latest",
			target: riscv,
			in:     packing.Input{Installed: pkgs("nodejs 20.19.2+dfsg-1", "code 1.95.0-1")},
			want: summary{
				tools:      []string{"node=latest (nodejs)"},
				others:     map[string][]string{},
				uncaptured: []string{"vscode:code"},
			},
		},
		{
			name:   "apt: versioned package whose repository has no packages for the release",
			target: plucky,
			in:     packing.Input{Installed: pkgs("postgresql-16 16.4-1")},
			want:   summary{others: map[string][]string{}, uncaptured: []string{"postgresql:postgresql-16"}},
		},
		{
			name:   "apt: a package no version installs again is kept next to the one captured",
			target: plucky,
			in:     packing.Input{Installed: pkgs("postgresql-16 16.4-1", "postgresql 16+278")},
			want: summary{
				tools:      []string{"postgresql=latest (postgresql)"},
				others:     map[string][]string{},
				uncaptured: []string{"postgresql:postgresql-16"},
			},
		},
		{
			name:   "apt: highest versioned major wins",
			target: trixie,
			in:     packing.Input{Installed: pkgs("postgresql-15 15.8-1", "postgresql-17 17.2-1", "postgresql 17+278")},
			want: summary{
				tools:  []string{"postgresql=17 (postgresql-17)"},
				others: map[string][]string{"postgresql": {"postgresql-15", "postgresql"}},
			},
		},
		{
			name:   "dnf: substitutions and versioned names",
			target: fedora,
			in: packing.Input{
				Installed: pkgs("nodejs22-bin 1:22.11.0-1.fc45", "valkey 8.1.1-2.fc45", "moby-engine 27.5.1-1.fc45",
					"wget2-wget 2.2.0-3.fc45", "golang 1.25.0-1.fc45", "python3 3.14.0-1.fc45"),
				Services: true,
				Enabled:  map[string]bool{"valkey": true, "docker": true},
			},
			want: summary{
				tools: []string{
					"docker=latest (moby-engine)+service", "go=latest (golang)", "node=22 (nodejs22-bin)",
					"python=latest (python3)", "redis=latest (valkey)+service", "wget=latest (wget2-wget)",
				},
				others: map[string][]string{},
			},
		},
		{
			name:   "dnf: the default nodejs package is latest, not its major",
			target: fedora,
			in:     packing.Input{Installed: pkgs("nodejs 1:20.19.0-1.fc45")},
			want:   summary{tools: []string{"node=latest (nodejs)"}, others: map[string][]string{}},
		},
		{
			name:   "pacman: substitutions",
			target: arch,
			in:     packing.Input{Installed: pkgs("base-devel 1-2", "github-cli 2.63.0-1", "python 3.13.1-1", "nodejs 23.5.0-1", "linux 6.12.8.arch1-1")},
			want: summary{
				tools: []string{
					"build-essential=latest (base-devel)", "gh=latest (github-cli)", "node=23 (nodejs)", "python=latest (python)",
				},
				others:     map[string][]string{},
				notCatalog: []string{"linux"},
			},
		},
		{
			name:   "brew: versioned formulae, casks and services",
			target: macOS,
			in: packing.Input{
				Installed: pkgs("node@22 22.11.0", "postgresql@16 16.4_1", "cask:docker-desktop 4.37.0", "ripgrep 14.1.1",
					"cask:firefox 133.0"),
				Services: true,
				Enabled:  map[string]bool{"postgresql@16": true},
			},
			want: summary{
				tools: []string{
					"docker=latest (docker-desktop)", "node=22 (node@22)", "postgresql=16 (postgresql@16)+service",
					"ripgrep=latest (ripgrep)",
				},
				others:     map[string][]string{},
				notCatalog: []string{"firefox"},
			},
		},
		{
			name:   "brew: the unversioned node formula is latest",
			target: macOS,
			in:     packing.Input{Installed: pkgs("node 23.1.0_1")},
			want:   summary{tools: []string{"node=latest (node)"}, others: map[string][]string{}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := summarize(packing.Build(c, tt.target, tt.in))
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Build =\n%+v\nwant\n%+v", got, tt.want)
			}
		})
	}
}

func TestBuildUncapturedReason(t *testing.T) {
	t.Parallel()
	plucky := trixie
	plucky.Codename = "plucky"
	r := packing.Build(embeddedCatalog(t), plucky, packing.Input{Installed: pkgs("postgresql-16 16.4-1")})
	if len(r.Uncaptured) != 1 {
		t.Fatalf("Uncaptured = %+v, want one", r.Uncaptured)
	}
	if got := r.Uncaptured[0].Reason; !strings.Contains(got, "no version of postgresql installs postgresql-16") ||
		!strings.Contains(got, "pgdg has no packages for plucky") {
		t.Errorf("Reason = %q", got)
	}
}

// TestBuildBase checks that Package.Base does not change what is
// captured, and that SplitBase keeps the order of each part.
func TestBuildBase(t *testing.T) {
	t.Parallel()
	installed := []packing.Package{
		{Name: "bash", Version: "5.2.37-2", Base: true},
		{Name: "curl", Version: "8.14.1-2", Base: true},
		{Name: "libc6", Version: "2.41-12", Base: true},
		{Name: "sudo", Version: "1.9.16p2-3"},
		{Name: "zzz-local", Version: "1.0"},
	}
	r := packing.Build(embeddedCatalog(t), trixie, packing.Input{Installed: installed})
	if len(r.Tools) != 1 || r.Tools[0].ID != "curl" {
		t.Errorf("Tools = %+v, want curl", r.Tools)
	}
	chosen, base := packing.SplitBase(r.NotInCatalog())
	names := func(pkgs []packing.Package) (out []string) {
		for _, p := range pkgs {
			out = append(out, p.Name)
		}
		return out
	}
	if got, want := names(chosen), []string{"sudo", "zzz-local"}; !slices.Equal(got, want) {
		t.Errorf("chosen = %q, want %q", got, want)
	}
	if got, want := names(base), []string{"bash", "libc6"}; !slices.Equal(got, want) {
		t.Errorf("base = %q, want %q", got, want)
	}
}

func TestResultManifest(t *testing.T) {
	t.Parallel()
	r := packing.Result{Tools: []packing.Tool{
		{ID: "jq", Version: "latest"},
		{ID: "redis", Version: "latest", Service: true},
	}}
	m := r.Manifest()
	if m.Valise == nil || m.Valise.Schema == nil || *m.Valise.Schema != 1 {
		t.Fatalf("Valise = %+v, want schema 1", m.Valise)
	}
	if issues := m.Validate(); len(issues) > 0 {
		t.Errorf("Validate = %v, want none", issues)
	}
	jq, redis := m.Tools["jq"], m.Tools["redis"]
	if *jq.Version != "latest" || jq.Service || jq.LongForm {
		t.Errorf("jq = %+v", jq)
	}
	if *redis.Version != "latest" || !redis.Service || !redis.LongForm {
		t.Errorf("redis = %+v", redis)
	}
}

func TestResultWithout(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	in := packing.Input{
		Installed: pkgs("redis-server 5:8.0.2-3", "nodejs 20.19.2", "jq 1.7.1-6", "docker.io 26.1.5", "libc6 2.41"),
		Services:  true,
		Enabled:   map[string]bool{"redis-server": true},
		Exclude:   []string{"docker"},
	}
	full := packing.Build(c, trixie, in)
	before := summarize(full)

	got := full.Without([]string{"redis", "node", "unknown"})
	in.Exclude = []string{"docker", "redis", "node"}
	want := packing.Build(c, trixie, in)
	if !reflect.DeepEqual(summarize(got), summarize(want)) {
		t.Errorf("Without = %+v, want what Build excludes: %+v", summarize(got), summarize(want))
	}
	if wantExcluded := []string{"docker", "node", "redis"}; !reflect.DeepEqual(got.Excluded, wantExcluded) {
		t.Errorf("Excluded = %q, want %q", got.Excluded, wantExcluded)
	}
	// The service of an excluded tool is not written.
	if _, ok := got.Manifest().Tools["redis"]; ok {
		t.Error("manifest has redis, want it left out")
	}
	// The original result is unchanged.
	if !reflect.DeepEqual(summarize(full), before) {
		t.Errorf("Without modified its receiver: %+v, want %+v", summarize(full), before)
	}
	if all := full.Without(nil); !reflect.DeepEqual(summarize(all), before) {
		t.Errorf("Without(nil) = %+v, want %+v", summarize(all), before)
	}
}

// fakeMachine answers Explicit and Service from fixed values.
type fakeMachine struct {
	installed   []packing.Package
	explicitErr error
	services    map[string]machinecheck.ServiceState
	serviceErrs map[string]error
	asked       *[]string
}

func (f fakeMachine) Explicit() ([]packing.Package, error) { return f.installed, f.explicitErr }

func (f fakeMachine) Service(name string) (machinecheck.ServiceState, error) {
	if f.asked != nil {
		*f.asked = append(*f.asked, name)
	}
	if err := f.serviceErrs[name]; err != nil {
		return machinecheck.ServiceState{}, err
	}
	return f.services[name], nil
}

func TestCapture(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	errState := errors.New("systemctl failed")
	var asked []string
	m := fakeMachine{
		installed: pkgs("redis-server 5:8.0.2-3", "nginx 1.26.3-3", "docker.io 26.1.5", "jq 1.7.1-6"),
		services: map[string]machinecheck.ServiceState{
			"redis-server": {Enabled: true, Running: true},
			"docker":       {Enabled: true},
		},
		serviceErrs: map[string]error{"nginx": errState},
		asked:       &asked,
	}
	r, serviceErrs, err := packing.Capture(c, trixie, m, packing.Input{Services: true, Exclude: []string{"docker"}})
	if err != nil {
		t.Fatalf("Capture error: %v", err)
	}
	want := []string{"jq=latest (jq)", "nginx=latest (nginx)", "redis=latest (redis-server)+service"}
	if got := summarize(r).tools; !reflect.DeepEqual(got, want) {
		t.Errorf("tools = %q, want %q", got, want)
	}
	// The excluded docker is not asked about.
	if wantAsked := []string{"nginx", "redis-server"}; !reflect.DeepEqual(asked, wantAsked) {
		t.Errorf("services asked = %q, want %q", asked, wantAsked)
	}
	if !errors.Is(serviceErrs["nginx"], errState) || len(serviceErrs) != 1 {
		t.Errorf("service errors = %v, want nginx only", serviceErrs)
	}

	asked = nil
	if _, _, err := packing.Capture(c, trixie, m, packing.Input{}); err != nil || len(asked) > 0 {
		t.Errorf("without services: err %v, asked %q; want no error and no service read", err, asked)
	}

	failing := fakeMachine{explicitErr: errors.New("apt-mark failed")}
	if _, _, err := packing.Capture(c, trixie, failing, packing.Input{Services: true}); err == nil ||
		!strings.Contains(err.Error(), "apt-mark failed") {
		t.Errorf("Capture error = %v, want the apt-mark failure", err)
	}
}

func TestBuildVersionNotes(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	riscv := trixie
	riscv.Arch = "riscv64"
	tests := []struct {
		name    string
		target  catalog.Target
		pkg     string
		version string
		note    string
	}{
		{"major written", fedora, "nodejs22-bin 1:22.11.0-1.fc45", "22", ""},
		{"no majors", trixie, "jq 1.7.1-6", "latest", ""},
		{"major selects another package", fedora, "nodejs 1:20.19.0-1.fc45", "latest", `"20" would install nodejs20-bin`},
		{"brew major formula", macOS, "node 23.1.0_1", "latest", `"23" would install node@23`},
		{"major unavailable", riscv, "nodejs 20.19.2+dfsg-1", "latest",
			`"20" cannot be installed here: nodesource has no packages for riscv64 (it publishes amd64, arm64)`},
		{"no major in the version", trixie, "nodejs 1:abc-1", "latest", "no major version in 1:abc-1"},
		{"unknown version", trixie, "nodejs", "latest", "installed version unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := packing.Build(c, tt.target, packing.Input{Installed: pkgs(tt.pkg)})
			if len(r.Tools) != 1 {
				t.Fatalf("Tools = %+v, want one", r.Tools)
			}
			if got := r.Tools[0]; got.Version != tt.version || got.VersionNote != tt.note {
				t.Errorf("version %q, note %q; want %q, %q", got.Version, got.VersionNote, tt.version, tt.note)
			}
		})
	}
}
