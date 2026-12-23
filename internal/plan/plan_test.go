package plan_test

import (
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	catalogdata "github.com/valise-dev/valise-cli/catalog"
	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/catalog/catalogfile"
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/plan"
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
	trixie   = catalog.Target{Manager: platform.ManagerAPT, OS: platform.OSLinux, Codename: "trixie"}
	bookworm = catalog.Target{Manager: platform.ManagerAPT, OS: platform.OSLinux, Codename: "bookworm"}
	bullseye = catalog.Target{Manager: platform.ManagerAPT, OS: platform.OSLinux, Codename: "bullseye"}
	macOS    = catalog.Target{Manager: platform.ManagerBrew, OS: platform.OSDarwin}

	withSystemd = plan.Facts{Systemd: true}
	wslNoInit   = plan.Facts{WSL: true}
)

func short(version string) manifest.Tool {
	return manifest.Tool{Version: &version}
}

func long(version string, service bool, platforms ...manifest.Platform) manifest.Tool {
	t := manifest.Tool{Service: service, Platforms: platforms, LongForm: true}
	if version != "" {
		t.Version = &version
	}
	return t
}

// summary is the part of a plan the table tests compare: repositories as
// "id uri suite (tools)", and commands as displayed.
type summary struct {
	repos      []string
	update     string
	install    []string
	services   []string
	minors     map[string]string
	skipped    []string
	hooks      []string
	notPlanned []string
}

func summarize(p plan.Plan) summary {
	var s summary
	for _, r := range p.Repos {
		s.repos = append(s.repos, r.ID+" "+r.URIs[0]+" "+r.Suite+" "+r.Key.Fingerprint+" "+r.Key.URL+" "+
			strconv.Itoa(len(r.Components))+" ("+strings.Join(r.Tools, ",")+")")
	}
	if p.Update != nil {
		s.update = p.Update.String()
	}
	for _, c := range p.Install {
		s.install = append(s.install, c.String())
	}
	for _, sv := range p.Services {
		s.services = append(s.services, sv.ToolID+": "+sv.Command.String())
	}
	for _, pkg := range p.Packages {
		if pkg.MinorPrefix != "" {
			if s.minors == nil {
				s.minors = map[string]string{}
			}
			s.minors[pkg.Name] = pkg.MinorPrefix
		}
	}
	s.skipped, s.hooks, s.notPlanned = p.Skipped, p.Hooks, p.NotPlanned
	return s
}

const (
	nodesourceRepo = "nodesource https://deb.nodesource.com/node_26.x nodistro 6F71F525282841EEDAF851B42F59B5F99B1BE0B4 " +
		"https://deb.nodesource.com/gpgkey/nodesource-repo.gpg.key 1 (node)"
	pgdgRepo = "pgdg https://apt.postgresql.org/pub/repos/apt trixie-pgdg B97B0AFCAA1A47F044F244A07FCC7D46ACCC4CF8 " +
		"https://www.postgresql.org/media/keys/ACCC4CF8.asc 1 (postgresql)"
	aptInstall = "sudo apt-get install -y --no-remove --no-install-recommends "
)

func TestBuildEmbedded(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	devTools := map[string]manifest.Tool{
		"node":       short("lts"),
		"git":        long("", false),
		"postgresql": long("16", true),
	}
	tests := []struct {
		name   string
		m      manifest.Manifest
		target catalog.Target
		facts  plan.Facts
		want   summary
		issues manifest.Issues
	}{
		{
			name:   "repositories, one install line and a systemd unit",
			m:      manifest.Manifest{Tools: devTools},
			target: trixie,
			facts:  withSystemd,
			want: summary{
				repos:    []string{nodesourceRepo, pgdgRepo},
				update:   "sudo apt-get update",
				install:  []string{aptInstall + "git nodejs postgresql-16"},
				services: []string{"postgresql: sudo systemctl enable --now postgresql"},
			},
		},
		{
			name:   "services skipped without systemd on WSL",
			m:      manifest.Manifest{Tools: devTools},
			target: trixie,
			facts:  wslNoInit,
			want: summary{
				repos:   []string{nodesourceRepo, pgdgRepo},
				update:  "sudo apt-get update",
				install: []string{aptInstall + "git nodejs postgresql-16"},
			},
			issues: manifest.Issues{{Severity: manifest.Warning, Path: "tools.postgresql.service",
				Message: "systemd is not running, so postgresql is not enabled; turn systemd on in /etc/wsl.conf " +
					"([boot] systemd=true), restart WSL and run: sudo systemctl enable --now postgresql"}},
		},
		{
			name:   "services skipped without systemd outside WSL",
			m:      manifest.Manifest{Tools: map[string]manifest.Tool{"redis": long("", true)}},
			target: trixie,
			want:   summary{install: []string{aptInstall + "redis-server"}},
			issues: manifest.Issues{{Severity: manifest.Warning, Path: "tools.redis.service",
				Message: "systemd is not running, so redis-server is not enabled; start it by hand, " +
					"for example: sudo service redis-server start"}},
		},
		{
			name: "minor version chosen during unpack",
			m: manifest.Manifest{Tools: map[string]manifest.Tool{
				"postgresql": short("16.4"), "python": short("system"),
			}},
			target: trixie,
			facts:  withSystemd,
			want: summary{
				repos:   []string{pgdgRepo},
				update:  "sudo apt-get update",
				install: []string{aptInstall + "postgresql-16 python3"},
				minors:  map[string]string{"postgresql-16": "16.4"},
			},
		},
		{
			name: "brew formulae, casks and services",
			m: manifest.Manifest{Tools: map[string]manifest.Tool{
				"node":       short("16.4"),
				"git":        short("latest"),
				"docker":     short("latest"),
				"postgresql": long("16", true),
				"python":     long("system", false, manifest.PlatformDarwin),
			}},
			target: macOS,
			want: summary{
				install: []string{
					"brew install git postgresql@16 python@3.13",
					"brew install --cask docker-desktop",
				},
				services: []string{"postgresql: brew services start postgresql@16"},
			},
			issues: manifest.Issues{
				{Severity: manifest.Error, Path: "tools.node", Message: `brew cannot pin minor versions; use "16"`},
			},
		},
		{
			name: "tools of other platforms are skipped",
			m: manifest.Manifest{Tools: map[string]manifest.Tool{
				"build-essential": long("", false, manifest.PlatformLinux),
				"git":             short("latest"),
			}},
			target: macOS,
			want: summary{
				install: []string{"brew install git"},
				skipped: []string{"build-essential"},
			},
		},
		{
			name:   "unavailable tool",
			m:      manifest.Manifest{Tools: map[string]manifest.Tool{"build-essential": short("system")}},
			target: macOS,
			issues: manifest.Issues{{Severity: manifest.Error, Path: "tools.build-essential",
				Message: "build-essential is not available with brew on this platform"}},
		},
		{
			name:   "needed repository without the release",
			m:      manifest.Manifest{Tools: map[string]manifest.Tool{"postgresql": long("16", false), "git": short("latest")}},
			target: bullseye,
			want:   summary{install: []string{aptInstall + "git"}},
			issues: manifest.Issues{{Severity: manifest.Error, Path: "tools.postgresql.version",
				Message: "pgdg has no packages for bullseye"}},
		},
		{
			name:   "latest from a repository without the release falls back",
			m:      manifest.Manifest{Tools: map[string]manifest.Tool{"docker": long("latest", false)}},
			target: bullseye,
			want:   summary{install: []string{aptInstall + "docker.io"}},
			issues: manifest.Issues{{Severity: manifest.Warning, Path: "tools.docker.version",
				Message: "docker has no packages for bullseye; installing docker.io from the distribution repositories instead"}},
		},
		{
			name:   "system of a tool without a distribution package",
			m:      manifest.Manifest{Tools: map[string]manifest.Tool{"vscode": short("system"), "gh": short("system")}},
			target: trixie,
			want:   summary{install: []string{aptInstall + "gh"}},
			issues: manifest.Issues{{Severity: manifest.Error, Path: "tools.vscode",
				Message: `vscode has no package in the distribution repositories; use "latest" to install code from repository microsoft`}},
		},
		{
			name:   "unchecked manifest",
			m:      manifest.Manifest{Tools: map[string]manifest.Tool{"nodejs": short("22"), "git": short("2.x")}},
			target: trixie,
			issues: manifest.Issues{
				{Severity: manifest.Error, Path: "tools.git",
					Message: `invalid version "2.x"; use "latest", "lts", "system" or a number like "22" or "22.11"`},
				{Severity: manifest.Error, Path: "tools.nodejs", Message: `unknown tool "nodejs"; did you mean "node"?`},
			},
		},
		{
			name: "hooks and sections not planned yet",
			m: manifest.Manifest{
				Hooks:    &manifest.Hooks{PostUnpack: []string{"docker ps --format '{{.Names}}'", "./setup.sh"}},
				Shell:    &manifest.Shell{},
				Folders:  map[string]string{"code": "~/code"},
				EnvVars:  map[string]string{"EDITOR": "vim"},
				Dotfiles: &manifest.Dotfiles{},
				Firewall: &manifest.Firewall{},
				Network:  &manifest.Network{},
			},
			target: trixie,
			want: summary{
				hooks:      []string{"docker ps --format '{{.Names}}'", "./setup.sh"},
				notPlanned: []string{"firewall", "network"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p, issues := plan.Build(&tt.m, c, tt.target, tt.facts)
			if got := summarize(p); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("plan =\n%+v\nwant\n%+v", got, tt.want)
			}
			if !slices.Equal(issues, tt.issues) {
				t.Errorf("issues =\n%+v\nwant\n%+v", issues, tt.issues)
			}
			if p.Target != tt.target {
				t.Errorf("target = %+v, want %+v", p.Target, tt.target)
			}
			if p.HasSteps() != (len(tt.want.install) > 0) {
				t.Errorf("HasSteps() = %v with %d install commands", p.HasSteps(), len(tt.want.install))
			}
		})
	}
}

// TestBuildSharedRepo checks that a repository needed by several tools is
// added once, and that a release the repository does not publish makes
// "latest" fall back to the distribution package, or fail without one.
func TestBuildSharedRepo(t *testing.T) {
	t.Parallel()
	key := catalog.RepoKey{URL: "https://example.org/key.asc", Fingerprint: "0123456789ABCDEF0123456789ABCDEF01234567"}
	c := &catalog.Catalog{
		Repos: map[string]catalog.Repo{"vendor": {ID: "vendor", Name: "Vendor", Key: key, Source: catalog.RepoSource{
			URIs: []string{"https://example.org/apt"}, Suite: "{codename}", Components: []string{"main"},
			Architectures: []string{"amd64"}, Codenames: []string{"trixie"},
		}}},
		Tools: map[string]catalog.Tool{
			"engine": {ID: "engine", Versions: catalog.Versions{Default: catalog.DefaultLatest},
				APT: &catalog.APTPackage{Package: "engine-ce", Latest: catalog.LatestFromRepo, Distro: "engine", Repo: "vendor"}},
			"engine-cli": {ID: "engine-cli", Versions: catalog.Versions{Default: catalog.DefaultLatest},
				APT: &catalog.APTPackage{Package: "engine-ce-cli", Latest: catalog.LatestFromRepo, Repo: "vendor"}},
		},
	}
	m := &manifest.Manifest{Tools: map[string]manifest.Tool{"engine": short("latest"), "engine-cli": long("", false)}}

	p, issues := plan.Build(m, c, trixie, withSystemd)
	want := summary{
		repos:   []string{"vendor https://example.org/apt trixie 0123456789ABCDEF0123456789ABCDEF01234567 https://example.org/key.asc 1 (engine,engine-cli)"},
		update:  "sudo apt-get update",
		install: []string{aptInstall + "engine-ce engine-ce-cli"},
	}
	if got := summarize(p); !reflect.DeepEqual(got, want) || len(issues) > 0 {
		t.Errorf("trixie: plan =\n%+v\nissues %+v\nwant\n%+v and no issues", got, issues, want)
	}

	p, issues = plan.Build(m, c, bookworm, withSystemd)
	want = summary{install: []string{aptInstall + "engine"}}
	wantIssues := manifest.Issues{
		{Severity: manifest.Warning, Path: "tools.engine",
			Message: "vendor has no packages for bookworm; installing engine from the distribution repositories instead"},
		{Severity: manifest.Error, Path: "tools.engine-cli", Message: "vendor has no packages for bookworm, and engine-cli has no " +
			"package in the distribution repositories; use a release the repository supports or remove the tool"},
	}
	if got := summarize(p); !reflect.DeepEqual(got, want) || !slices.Equal(issues, wantIssues) {
		t.Errorf("bookworm: plan =\n%+v\nissues %+v\nwant\n%+v\nissues %+v", got, issues, want, wantIssues)
	}
}

func TestPlanSteps(t *testing.T) {
	t.Parallel()
	update := plan.Command{Sudo: true, Argv: []string{"apt-get", "update"}}
	install := plan.Command{Sudo: true, Argv: []string{"apt-get", "install", "-y", "git"}}
	enable := plan.Command{Sudo: true, Argv: []string{"systemctl", "enable", "--now", "redis-server"}}
	tests := []struct {
		name string
		plan plan.Plan
		want []plan.Command
	}{
		{name: "empty", plan: plan.Plan{}},
		{
			name: "update, install, services in order",
			plan: plan.Plan{
				Update:   &update,
				Install:  []plan.Command{install},
				Services: []plan.Service{{ToolID: "redis", Name: "redis-server", Command: enable}},
			},
			want: []plan.Command{update, install, enable},
		},
		{
			name: "without update",
			plan: plan.Plan{Install: []plan.Command{install}},
			want: []plan.Command{install},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.plan.Steps(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Steps() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCommandString(t *testing.T) {
	t.Parallel()
	tests := []struct {
		cmd  plan.Command
		want string
	}{
		{plan.Command{Argv: []string{"brew", "install", "node@24"}}, "brew install node@24"},
		{plan.Command{Sudo: true, Argv: []string{"apt-get", "install", "-y", "g++"}}, "sudo apt-get install -y g++"},
		{plan.Command{Argv: []string{"echo", "a b", "it's", "$HOME", ""}}, `echo 'a b' 'it'\''s' '$HOME' ''`},
		{plan.Command{Argv: []string{"echo", "nul\x00"}}, `echo "nul\x00"`},
	}
	for _, tt := range tests {
		if got := tt.cmd.String(); got != tt.want {
			t.Errorf("%q.String() = %q, want %q", tt.cmd.Argv, got, tt.want)
		}
	}
	argv := []string{"brew", "install"}
	words := plan.Command{Argv: argv}.Words()
	words[0] = "changed"
	if argv[0] != "brew" {
		t.Error("Words() shares its backing array with Argv")
	}
}
