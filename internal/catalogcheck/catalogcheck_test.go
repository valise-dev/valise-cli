package catalogcheck

import (
	"slices"
	"testing"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/platform"
)

func testCatalog() *catalog.Catalog {
	return &catalog.Catalog{Repos: map[string]catalog.Repo{
		"vendor": {ID: "vendor", Source: catalog.RepoSource{
			URIs: []string{"https://example.org/apt"}, Suite: "{codename}", Codenames: []string{"trixie"},
		}},
	}, Tools: map[string]catalog.Tool{
		"engine": {
			ID:       "engine",
			Versions: catalog.Versions{Default: catalog.DefaultLatest},
			Service:  &catalog.Service{Systemd: "engine"},
			APT:      &catalog.APTPackage{Package: "engine-ce", Latest: catalog.LatestFromRepo, Repo: "vendor"},
		},
		"engine-cli": {
			ID:       "engine-cli",
			Versions: catalog.Versions{Default: catalog.DefaultLatest},
			APT: &catalog.APTPackage{
				Package: "engine-ce-cli", Latest: catalog.LatestFromRepo, Distro: "engine-cli", Repo: "vendor",
			},
		},
		"node": {
			ID:       "node",
			Versions: catalog.Versions{Default: catalog.DefaultLatest, Majors: true, LTS: "26"},
			APT:      &catalog.APTPackage{Package: "nodejs", Latest: catalog.LatestFromDistro, Versioned: "nodejs-{major}"},
			Brew:     &catalog.BrewPackage{Formula: "node", Versioned: "node@{major}"},
		},
		"git": {
			ID:       "git",
			Versions: catalog.Versions{Default: catalog.DefaultLatest},
			APT:      &catalog.APTPackage{Package: "git", Latest: catalog.LatestFromDistro},
			Brew:     &catalog.BrewPackage{Formula: "git"},
		},
		"build-essential": {
			ID:       "build-essential",
			Versions: catalog.Versions{Default: catalog.DefaultSystem},
			APT:      &catalog.APTPackage{Package: "build-essential", Latest: catalog.LatestFromDistro},
		},
	}}
}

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

func TestCheck(t *testing.T) {
	t.Parallel()
	brew := &catalog.Target{Manager: platform.ManagerBrew, OS: platform.OSDarwin}
	apt := &catalog.Target{Manager: platform.ManagerAPT, OS: platform.OSLinux, Codename: "trixie"}
	tests := []struct {
		name   string
		tools  map[string]manifest.Tool
		target *catalog.Target
		want   manifest.Issues
	}{
		{
			name:   "valid",
			tools:  map[string]manifest.Tool{"node": short("lts"), "git": long("", false), "build-essential": short("system")},
			target: apt,
		},
		{
			name: "platform-independent errors",
			tools: map[string]manifest.Tool{
				"nodejs":          short("22"),
				"git":             long("lts", true),
				"node":            long("22", true),
				"build-essential": short("12"),
				"bad-version":     short("22.x"),
			},
			want: manifest.Issues{
				{Severity: manifest.Error, Path: "tools.bad-version", Message: `unknown tool "bad-version"`},
				{Severity: manifest.Error, Path: "tools.build-essential", Message: `build-essential does not support version prefixes; use "latest" or "system"`},
				{Severity: manifest.Error, Path: "tools.git.version", Message: `git has no LTS release; use "latest" or "system"`},
				{Severity: manifest.Error, Path: "tools.node.service", Message: "node has no service to enable"},
				{Severity: manifest.Error, Path: "tools.nodejs", Message: `unknown tool "nodejs"; did you mean "node"?`},
			},
		},
		{
			name: "platform warnings",
			tools: map[string]manifest.Tool{
				"build-essential": short("system"),
				"node":            long("22.4", false),
				"git":             long("2.x", false), // reported by manifest.Validate
			},
			target: brew,
			want: manifest.Issues{
				{Severity: manifest.Warning, Path: "tools.build-essential", Message: "build-essential is not available with brew on this platform"},
				{Severity: manifest.Warning, Path: "tools.node.version", Message: `brew cannot pin minor versions; use "22"`},
			},
		},
		{
			name: "tools of other platforms",
			tools: map[string]manifest.Tool{
				"build-essential": long("", false, manifest.PlatformLinux),
				"node":            long("22.4", false, manifest.PlatformLinux, manifest.PlatformDarwin),
			},
			target: brew,
			want: manifest.Issues{
				{Severity: manifest.Warning, Path: "tools.node.version", Message: `brew cannot pin minor versions; use "22"`},
			},
		},
		{
			name: "default version of a long form",
			tools: map[string]manifest.Tool{
				"engine":     long("", true),
				"engine-cli": long("latest", false),
				"node":       long("", false),
			},
			target: &catalog.Target{Manager: platform.ManagerAPT, OS: platform.OSLinux, Codename: "bookworm"},
			want: manifest.Issues{
				{Severity: manifest.Warning, Path: "tools.engine", Message: "vendor has no packages for bookworm, and engine " +
					"has no package in the distribution repositories; use a release the repository supports or remove the tool"},
				{Severity: manifest.Warning, Path: "tools.engine-cli.version",
					Message: "vendor has no packages for bookworm; installing engine-cli from the distribution repositories instead"},
			},
		},
		{
			name:  "no platform",
			tools: map[string]manifest.Tool{"build-essential": short("system"), "node": short("22.4")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ch := Checker{Catalog: testCatalog(), Target: tt.target}
			got := ch.Check(&manifest.Manifest{Tools: tt.tools})
			if !slices.Equal(got, tt.want) {
				t.Errorf("Check() =\n%+v\nwant\n%+v", got, tt.want)
			}
		})
	}
}

func TestRequest(t *testing.T) {
	t.Parallel()
	tests := []struct {
		tool   manifest.Tool
		want   catalog.Request
		wantOK bool
	}{
		{manifest.Tool{}, catalog.Request{}, true},
		{short("latest"), catalog.Request{Kind: catalog.RequestLatest}, true},
		{short("lts"), catalog.Request{Kind: catalog.RequestLTS}, true},
		{short("system"), catalog.Request{Kind: catalog.RequestSystem}, true},
		{long("16.4", true), catalog.Request{Kind: catalog.RequestPrefix, Prefix: "16.4", Service: true}, true},
		{long("", true), catalog.Request{Service: true}, true},
		{short(">=16"), catalog.Request{}, false},
	}
	for _, tt := range tests {
		got, ok := Request(tt.tool)
		if got != tt.want || ok != tt.wantOK {
			t.Errorf("request(%+v) = %+v, %v; want %+v, %v", tt.tool, got, ok, tt.want, tt.wantOK)
		}
	}
}
