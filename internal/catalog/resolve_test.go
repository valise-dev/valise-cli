package catalog_test

import (
	"errors"
	"slices"
	"testing"

	catalogdata "github.com/valise-dev/valise-cli/catalog"
	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/catalog/catalogfile"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// Notes of the [dnf] and [pacman] sections of the embedded catalog.
const (
	fedoraNodeNote  = "On Fedora, \"latest\" and \"system\" install the default nodejs package, which can be older than the LTS release; ask for \"lts\" or a major version for a newer one."
	fedoraRedisNote = "Fedora ships Valkey, a Redis-compatible fork, instead of Redis: valise installs valkey and its valkey service. The redis-server and redis-cli names come with valkey-compat-redis."
	archRedisNote   = "Arch Linux ships Valkey, a Redis-compatible fork, instead of Redis: valise installs valkey, which also provides redis-server and the redis service."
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
	trixie    = catalog.Target{Manager: platform.ManagerAPT, OS: platform.OSLinux, Codename: "trixie"}
	noble     = catalog.Target{Manager: platform.ManagerAPT, OS: platform.OSLinux, Codename: "noble"}
	bullseye  = catalog.Target{Manager: platform.ManagerAPT, OS: platform.OSLinux, Codename: "bullseye"}
	noRelease = catalog.Target{Manager: platform.ManagerAPT, OS: platform.OSLinux}
	macOS     = catalog.Target{Manager: platform.ManagerBrew, OS: platform.OSDarwin}
	brewLnx   = catalog.Target{Manager: platform.ManagerBrew, OS: platform.OSLinux}
	fedora    = catalog.Target{Manager: platform.ManagerDNF, OS: platform.OSLinux}
	arch      = catalog.Target{Manager: platform.ManagerPacman, OS: platform.OSLinux}
	pacmanMac = catalog.Target{Manager: platform.ManagerPacman, OS: platform.OSDarwin}
	yum       = catalog.Target{Manager: platform.ManagerYum, OS: platform.OSLinux}
)

func latest() catalog.Request { return catalog.Request{Kind: catalog.RequestLatest} }
func lts() catalog.Request    { return catalog.Request{Kind: catalog.RequestLTS} }
func system() catalog.Request { return catalog.Request{Kind: catalog.RequestSystem} }
func prefix(p string) catalog.Request {
	return catalog.Request{Kind: catalog.RequestPrefix, Prefix: p}
}
func withService(r catalog.Request) catalog.Request {
	r.Service = true
	return r
}

// wantStep is the part of a Step a test checks; the repository is checked
// by id, URIs and suite.
type wantStep struct {
	pkg   string
	minor string
	// version is the expected Step.VersionPrefix (dnf, pacman).
	version string
	cask    bool
	service string
	repo    string
	uris    []string
	suite   string
	// warnings are the expected Step.Warnings.
	warnings []string
}

func checkStep(t *testing.T, got catalog.Step, id string, target catalog.Target, want wantStep) {
	t.Helper()
	if got.ToolID != id || got.Manager != target.Manager {
		t.Errorf("tool, manager = %q, %q; want %q, %q", got.ToolID, got.Manager, id, target.Manager)
	}
	if got.Package != want.pkg || got.MinorPrefix != want.minor || got.Cask != want.cask || got.Service != want.service {
		t.Errorf("package, minor prefix, cask, service = %q, %q, %v, %q; want %q, %q, %v, %q",
			got.Package, got.MinorPrefix, got.Cask, got.Service, want.pkg, want.minor, want.cask, want.service)
	}
	if got.VersionPrefix != want.version {
		t.Errorf("version prefix = %q, want %q", got.VersionPrefix, want.version)
	}
	if !slices.Equal(got.Warnings, want.warnings) {
		t.Errorf("warnings = %q, want %q", got.Warnings, want.warnings)
	}
	if want.repo == "" {
		if got.Repo != nil {
			t.Errorf("repo = %+v, want none", *got.Repo)
		}
		return
	}
	if got.Repo == nil {
		t.Fatalf("repo = nil, want %q", want.repo)
	}
	r := got.Repo
	if r.ID != want.repo || !slices.Equal(r.URIs, want.uris) || r.Suite != want.suite {
		t.Errorf("repo = %q %q %q, want %q %q %q", r.ID, r.URIs, r.Suite, want.repo, want.uris, want.suite)
	}
	if len(r.Key.Fingerprint) != 40 || r.Key.URL == "" || len(r.Components) == 0 || len(r.Architectures) == 0 {
		t.Errorf("repo %q lacks its key, components or architectures: %+v", r.ID, *r)
	}
}

func TestResolveEmbedded(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	const pgdgURI = "https://apt.postgresql.org/pub/repos/apt"
	tests := []struct {
		name   string
		id     string
		req    catalog.Request
		target catalog.Target
		want   wantStep
	}{
		{"node default", "node", catalog.Request{}, trixie, wantStep{pkg: "nodejs"}},
		{"node latest", "node", latest(), trixie, wantStep{pkg: "nodejs"}},
		{"node system", "node", system(), trixie, wantStep{pkg: "nodejs"}},
		{"node lts", "node", lts(), trixie, wantStep{pkg: "nodejs", repo: "nodesource",
			uris: []string{"https://deb.nodesource.com/node_26.x"}, suite: "nodistro"}},
		{"node major", "node", prefix("24"), trixie, wantStep{pkg: "nodejs", repo: "nodesource",
			uris: []string{"https://deb.nodesource.com/node_24.x"}, suite: "nodistro"}},
		{"node minor", "node", prefix("24.4"), trixie, wantStep{pkg: "nodejs", minor: "24.4", repo: "nodesource",
			uris: []string{"https://deb.nodesource.com/node_24.x"}, suite: "nodistro"}},
		{"node major on a release without os-release codename", "node", prefix("24"), noRelease, wantStep{pkg: "nodejs",
			repo: "nodesource", uris: []string{"https://deb.nodesource.com/node_24.x"}, suite: "nodistro"}},
		{"postgresql major", "postgresql", prefix("16"), trixie, wantStep{pkg: "postgresql-16", repo: "pgdg",
			uris: []string{pgdgURI}, suite: "trixie-pgdg"}},
		{"postgresql minor", "postgresql", prefix("16.4"), trixie, wantStep{pkg: "postgresql-16", minor: "16.4",
			repo: "pgdg", uris: []string{pgdgURI}, suite: "trixie-pgdg"}},
		{"postgresql patch", "postgresql", prefix("16.4.1"), noble, wantStep{pkg: "postgresql-16", minor: "16.4.1",
			repo: "pgdg", uris: []string{pgdgURI}, suite: "noble-pgdg"}},
		{"postgresql latest with service", "postgresql", withService(latest()), trixie,
			wantStep{pkg: "postgresql", service: "postgresql"}},
		{"postgresql system needs no repo", "postgresql", system(), bullseye, wantStep{pkg: "postgresql"}},
		{"docker latest from its repo", "docker", latest(), trixie, wantStep{pkg: "docker-ce", repo: "docker",
			uris: []string{"https://download.docker.com/linux/debian"}, suite: "trixie"}},
		{"docker default on ubuntu", "docker", withService(catalog.Request{}), noble, wantStep{pkg: "docker-ce",
			service: "docker", repo: "docker", uris: []string{"https://download.docker.com/linux/ubuntu"}, suite: "noble"}},
		{"gh fixed suite on any release", "gh", latest(), bullseye, wantStep{pkg: "gh", repo: "github-cli",
			uris: []string{"https://cli.github.com/packages"}, suite: "stable"}},
		{"latest repo without the release falls back to the distribution", "docker", withService(latest()), bullseye,
			wantStep{pkg: "docker.io", service: "docker", warnings: []string{
				"docker has no packages for bullseye; installing docker.io from the distribution repositories instead",
			}}},
		{"default from a repo without a codename falls back", "docker", catalog.Request{}, noRelease,
			wantStep{pkg: "docker.io", warnings: []string{
				"docker has no packages for this release; installing docker.io from the distribution repositories instead",
			}}},
		{"docker system is the distribution package", "docker", withService(system()), trixie,
			wantStep{pkg: "docker.io", service: "docker"}},
		{"gh system is the distribution package", "gh", system(), trixie, wantStep{pkg: "gh"}},
		{"vscode latest from its repo", "vscode", latest(), trixie, wantStep{pkg: "code", repo: "microsoft",
			uris: []string{"https://packages.microsoft.com/repos/code"}, suite: "stable"}},
		{"mise latest from its repo", "mise", latest(), trixie, wantStep{pkg: "mise", repo: "mise",
			uris: []string{"https://mise.jdx.dev/deb"}, suite: "stable"}},
		{"mise fixed suite on ubuntu", "mise", catalog.Request{}, noble, wantStep{pkg: "mise", repo: "mise",
			uris: []string{"https://mise.jdx.dev/deb"}, suite: "stable"}},
		{"mise fixed suite on any release", "mise", latest(), bullseye, wantStep{pkg: "mise", repo: "mise",
			uris: []string{"https://mise.jdx.dev/deb"}, suite: "stable"}},
		{"python default is system", "python", catalog.Request{}, trixie, wantStep{pkg: "python3"}},
		{"git default", "git", catalog.Request{}, trixie, wantStep{pkg: "git"}},
		{"redis service", "redis", withService(catalog.Request{}), trixie, wantStep{pkg: "redis-server", service: "redis-server"}},

		{"brew node default", "node", catalog.Request{}, macOS, wantStep{pkg: "node"}},
		{"brew node lts", "node", lts(), macOS, wantStep{pkg: "node@26"}},
		{"brew node major", "node", prefix("24"), brewLnx, wantStep{pkg: "node@24"}},
		{"brew postgresql major with service", "postgresql", withService(prefix("16")), macOS,
			wantStep{pkg: "postgresql@16", service: "postgresql@16"}},
		{"brew postgresql latest with service", "postgresql", withService(latest()), macOS,
			wantStep{pkg: "postgresql@18", service: "postgresql@18"}},
		{"brew docker is a cask", "docker", catalog.Request{}, macOS, wantStep{pkg: "docker-desktop", cask: true}},
		{"brew docker system", "docker", system(), macOS, wantStep{pkg: "docker-desktop", cask: true}},
		{"brew python", "python", system(), macOS, wantStep{pkg: "python@3.13"}},
		{"brew mise", "mise", latest(), macOS, wantStep{pkg: "mise"}},
		{"brew mise on linux", "mise", catalog.Request{}, brewLnx, wantStep{pkg: "mise"}},

		{"dnf node default", "node", catalog.Request{}, fedora, wantStep{pkg: "nodejs", warnings: []string{fedoraNodeNote}}},
		{"dnf node system", "node", system(), fedora, wantStep{pkg: "nodejs", warnings: []string{fedoraNodeNote}}},
		{"dnf node lts", "node", lts(), fedora, wantStep{pkg: "nodejs26-bin", version: "26"}},
		{"dnf node major", "node", prefix("24"), fedora, wantStep{pkg: "nodejs24-bin", version: "24"}},
		{"dnf node minor is checked, not pinned", "node", prefix("24.22"), fedora,
			wantStep{pkg: "nodejs24-bin", version: "24.22"}},
		{"dnf postgresql major without versioned package", "postgresql", prefix("18"), fedora,
			wantStep{pkg: "postgresql-server", version: "18"}},
		{"dnf docker service", "docker", withService(catalog.Request{}), fedora,
			wantStep{pkg: "moby-engine", service: "docker"}},
		{"dnf docker system needs no repo", "docker", system(), fedora, wantStep{pkg: "moby-engine"}},
		{"dnf redis service is valkey", "redis", withService(latest()), fedora,
			wantStep{pkg: "valkey", service: "valkey", warnings: []string{fedoraRedisNote}}},
		{"pacman redis is valkey", "redis", latest(), arch, wantStep{pkg: "valkey", warnings: []string{archRedisNote}}},
		{"dnf gh from the distribution", "gh", latest(), fedora, wantStep{pkg: "gh"}},
		{"dnf wget", "wget", catalog.Request{}, fedora, wantStep{pkg: "wget2-wget"}},
		{"pacman node lts without versioned package", "node", lts(), arch, wantStep{pkg: "nodejs", version: "26"}},
		{"pacman node patch", "node", prefix("26.14.0"), arch, wantStep{pkg: "nodejs", version: "26.14.0"}},
		{"pacman gh", "gh", catalog.Request{}, arch, wantStep{pkg: "github-cli"}},
		{"pacman nginx service", "nginx", withService(catalog.Request{}), arch, wantStep{pkg: "nginx", service: "nginx"}},
		{"pacman build-essential", "build-essential", catalog.Request{}, arch, wantStep{pkg: "base-devel"}},
		{"pacman python", "python", catalog.Request{}, arch, wantStep{pkg: "python"}},
		{"pacman mise from extra", "mise", catalog.Request{}, arch, wantStep{pkg: "mise"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := c.Resolve(tt.id, tt.req, tt.target)
			if err != nil {
				t.Fatalf("Resolve() error: %v", err)
			}
			checkStep(t, got, tt.id, tt.target, tt.want)
		})
	}
}

func TestResolveEmbeddedErrors(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	tests := []struct {
		name    string
		id      string
		req     catalog.Request
		target  catalog.Target
		wantErr error
		wantMsg string
	}{
		{"unknown tool with suggestion", "nodejs", latest(), trixie, catalog.ErrUnknownTool,
			`unknown tool "nodejs"; did you mean "node"?`},
		{"unknown tool", "kubernetes", latest(), trixie, catalog.ErrUnknownTool, `unknown tool "kubernetes"`},
		{"prefix without majors", "git", prefix("2"), trixie, catalog.ErrNoVersionPrefix,
			`git does not support version prefixes; use "latest" or "system"`},
		{"lts without LTS", "git", lts(), trixie, catalog.ErrNoLTS, `git has no LTS release; use "latest" or "system"`},
		{"lts without LTS but with majors", "postgresql", lts(), trixie, catalog.ErrNoLTS,
			`postgresql has no LTS release; use "latest", "system" or a major version`},
		{"service without service", "git", withService(latest()), trixie, catalog.ErrNoService, "git has no service to enable"},
		{"brew minor", "node", prefix("16.4"), macOS, catalog.ErrMinorPin, `brew cannot pin minor versions; use "16"`},
		{"apt only on brew", "build-essential", catalog.Request{}, macOS, catalog.ErrUnavailable,
			"build-essential is not available with brew on this platform"},
		{"cask on linux", "docker", latest(), brewLnx, catalog.ErrUnavailable, "docker is not available with brew on this platform"},
		{"unsupported manager", "git", latest(), yum, catalog.ErrUnavailable, "git is not available with yum on this platform"},
		{"no dnf section", "build-essential", catalog.Request{}, fedora, catalog.ErrUnavailable,
			"build-essential is not available with dnf on this platform"},
		{"repository-only tool on dnf", "vscode", latest(), fedora, catalog.ErrUnavailable,
			"vscode is not available with dnf on this platform"},
		{"repository-only tool on pacman", "vscode", system(), arch, catalog.ErrUnavailable,
			"vscode is not available with pacman on this platform"},
		{"mise is not available with dnf", "mise", latest(), fedora, catalog.ErrUnavailable,
			"mise is not available with dnf on this platform"},
		{"mise system without a distribution package", "mise", system(), trixie, catalog.ErrNoDistroPackage,
			`mise has no package in the distribution repositories; use "latest" to install mise from repository mise`},
		{"mise has no versions", "mise", prefix("2026"), trixie, catalog.ErrNoVersionPrefix,
			`mise does not support version prefixes; use "latest" or "system"`},
		{"pacman is a Linux manager", "git", latest(), pacmanMac, catalog.ErrUnavailable,
			"git is not available with pacman on this platform"},
		{"dnf without a ready service", "postgresql", withService(latest()), fedora, catalog.ErrNoService,
			"postgresql has no service to enable with dnf: initialise the cluster with 'sudo postgresql-setup --initdb' " +
				"first, then enable postgresql with systemctl"},
		{"pacman without a ready service", "postgresql", withService(prefix("18")), arch, catalog.ErrNoService,
			"postgresql has no service to enable with pacman: initialise the cluster as the postgres user with " +
				"'initdb -D /var/lib/postgres/data' first, then enable postgresql with systemctl"},
		{"dnf prefix on a tool without majors", "git", prefix("2"), fedora, catalog.ErrNoVersionPrefix,
			`git does not support version prefixes; use "latest" or "system"`},
		{"brew without the service", "docker", withService(latest()), macOS, catalog.ErrNoService,
			"docker has no service to enable with brew"},
		{"repo without the release", "postgresql", prefix("16"), bullseye, catalog.ErrRepoRelease, "pgdg has no packages for bullseye"},
		{"system without a distribution package", "vscode", system(), trixie, catalog.ErrNoDistroPackage,
			`vscode has no package in the distribution repositories; use "latest" to install code from repository microsoft`},
		{"prefix with an option", "postgresql", prefix("16.4 -o x"), trixie, catalog.ErrInvalidVersion,
			`invalid version "16.4 -o x"; use a number like "22" or "22.11"`},
		{"prefix with an apt version", "postgresql", prefix("16=x"), trixie, catalog.ErrInvalidVersion,
			`invalid version "16=x"; use a number like "22" or "22.11"`},
		{"prefix with a leading zero", "node", prefix("016"), macOS, catalog.ErrInvalidVersion,
			`invalid version "016"; use a number like "22" or "22.11"`},
		{"minor with a leading zero", "node", prefix("16.04"), trixie, catalog.ErrInvalidVersion,
			`invalid version "16.04"; use a number like "22" or "22.11"`},
		{"prefix too long", "node", prefix("1.1.11111111111111111111111111111"), trixie, catalog.ErrInvalidVersion,
			`invalid version "1.1.11111111111111111111111111111"; use a number like "22" or "22.11"`},
		{"invalid prefix on a tool without majors", "git", prefix("2 x"), trixie, catalog.ErrInvalidVersion,
			`invalid version "2 x"; use a number like "22" or "22.11"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			step, err := c.Resolve(tt.id, tt.req, tt.target)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Resolve() = %+v, %v; want error %v", step, err, tt.wantErr)
			}
			if err.Error() != tt.wantMsg {
				t.Errorf("message = %q, want %q", err.Error(), tt.wantMsg)
			}
			re, ok := errors.AsType[*catalog.ResolveError](err)
			if !ok || re.ToolID != tt.id {
				t.Errorf("error %#v is not a *ResolveError for %q", err, tt.id)
			}
		})
	}
}

func TestResolveSuggestion(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	_, err := c.Resolve("postgres", latest(), trixie)
	re, ok := errors.AsType[*catalog.ResolveError](err)
	if !ok || re.Suggestion != "postgresql" {
		t.Errorf("Resolve(postgres) error = %v, want a suggestion of postgresql", err)
	}
	_, err = c.Resolve("kubernetes", latest(), trixie)
	if re, ok := errors.AsType[*catalog.ResolveError](err); !ok || re.Suggestion != "" {
		t.Errorf("Resolve(kubernetes) error = %v, want no suggestion", err)
	}
}

func TestCheckRequest(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	tests := []struct {
		id      string
		req     catalog.Request
		wantErr error
	}{
		{"node", lts(), nil},
		{"node", prefix("16.4"), nil}, // brew cannot pin it, but that depends on the platform
		{"node", prefix("16.0"), nil},
		{"node", prefix("0"), nil},
		{"node", prefix(""), catalog.ErrInvalidVersion},
		{"node", prefix("16.4.1.0"), catalog.ErrInvalidVersion},
		{"build-essential", system(), nil},
		{"postgresql", withService(prefix("16")), nil},
		{"nodejs", latest(), catalog.ErrUnknownTool},
		{"git", lts(), catalog.ErrNoLTS},
		{"git", prefix("2"), catalog.ErrNoVersionPrefix},
		{"git", withService(catalog.Request{}), catalog.ErrNoService},
	}
	for _, tt := range tests {
		err := c.CheckRequest(tt.id, tt.req)
		if !errors.Is(err, tt.wantErr) {
			t.Errorf("CheckRequest(%q, %+v) = %v, want %v", tt.id, tt.req, err, tt.wantErr)
		}
	}
}

// handBuilt is a catalog that skips Build: a repository limited to
// bookworm, a major-specific repository wrongly used for "latest", a
// missing repository, a tool with majors only on apt and two tools whose
// "latest" comes from the bookworm repository, with and without a
// distribution package.
func handBuilt() *catalog.Catalog {
	key := catalog.RepoKey{URL: "https://example.org/key.asc", Fingerprint: "0123456789ABCDEF0123456789ABCDEF01234567"}
	return &catalog.Catalog{
		Repos: map[string]catalog.Repo{
			"old": {ID: "old", Name: "Old", Key: key, Source: catalog.RepoSource{
				URIs: []string{"https://example.org/{distro}"}, Suite: "{codename}-old",
				Components: []string{"main"}, Architectures: []string{"amd64"}, Codenames: []string{"bookworm"},
			}},
			"per-major": {ID: "per-major", Name: "Per major", Key: key, Source: catalog.RepoSource{
				URIs: []string{"https://example.org/v{major}"}, Suite: "stable",
				Components: []string{"main"}, Architectures: []string{"amd64"},
			}},
		},
		Tools: map[string]catalog.Tool{
			"db": {
				ID: "db", Versions: catalog.Versions{Default: catalog.DefaultLatest, Majors: true},
				APT:  &catalog.APTPackage{Package: "db", Latest: catalog.LatestFromDistro, Versioned: "db-{major}", Repo: "old"},
				Brew: &catalog.BrewPackage{Formula: "db"},
			},
			"lost": {
				ID: "lost", Versions: catalog.Versions{Default: catalog.DefaultLatest},
				APT: &catalog.APTPackage{Package: "lost", Latest: catalog.LatestFromRepo, Repo: "gone"},
			},
			"rt": {
				ID: "rt", Versions: catalog.Versions{Default: catalog.DefaultLatest, Majors: true},
				APT: &catalog.APTPackage{Package: "rt", Latest: catalog.LatestFromRepo, Versioned: "rt", Repo: "per-major"},
			},
			"cli": {
				ID: "cli", Versions: catalog.Versions{Default: catalog.DefaultLatest},
				APT: &catalog.APTPackage{Package: "cli", Latest: catalog.LatestFromRepo, Distro: "cli-distro", Repo: "old"},
			},
			"editor": {
				ID: "editor", Versions: catalog.Versions{Default: catalog.DefaultLatest},
				APT: &catalog.APTPackage{Package: "editor", Latest: catalog.LatestFromRepo, Repo: "old"},
			},
		},
	}
}

func TestResolveHandBuilt(t *testing.T) {
	t.Parallel()
	c := handBuilt()
	bookworm := catalog.Target{Manager: platform.ManagerAPT, OS: platform.OSLinux, Codename: "bookworm"}

	step, err := c.Resolve("db", prefix("15"), bookworm)
	if err != nil {
		t.Fatalf("Resolve(db 15, bookworm) error: %v", err)
	}
	checkStep(t, step, "db", bookworm, wantStep{pkg: "db-15", repo: "old",
		uris: []string{"https://example.org/debian"}, suite: "bookworm-old"})

	// The distribution package needs no repository, whatever the release.
	step, err = c.Resolve("db", catalog.Request{}, trixie)
	if err != nil {
		t.Fatalf("Resolve(db, trixie) error: %v", err)
	}
	checkStep(t, step, "db", trixie, wantStep{pkg: "db"})

	// "latest" from a repository without the release falls back to the
	// distribution package, with a warning.
	step, err = c.Resolve("cli", latest(), trixie)
	if err != nil {
		t.Fatalf("Resolve(cli, trixie) error: %v", err)
	}
	checkStep(t, step, "cli", trixie, wantStep{pkg: "cli-distro", warnings: []string{
		"old has no packages for trixie; installing cli-distro from the distribution repositories instead",
	}})
	step, err = c.Resolve("cli", latest(), bookworm)
	if err != nil {
		t.Fatalf("Resolve(cli, bookworm) error: %v", err)
	}
	checkStep(t, step, "cli", bookworm, wantStep{pkg: "cli", repo: "old",
		uris: []string{"https://example.org/debian"}, suite: "bookworm-old"})

	errorTests := []struct {
		name    string
		id      string
		req     catalog.Request
		target  catalog.Target
		wantErr error
		wantMsg string
	}{
		{"repo without the release", "db", prefix("15"), trixie, catalog.ErrRepoRelease, "old has no packages for trixie"},
		{"brew without versioned formula", "db", prefix("15"), macOS, catalog.ErrNoVersionPrefix,
			`db does not support version prefixes with brew; use "latest" or "system"`},
		{"repo missing from the catalog", "lost", latest(), trixie, catalog.ErrUnavailable,
			`lost needs repository "gone", which is not in the catalog`},
		{"latest from a major-specific repo", "rt", latest(), trixie, catalog.ErrNoVersionPrefix,
			"rt needs a major version: repository per-major publishes one per major"},
		{"latest without the release nor a distribution package", "editor", latest(), trixie, catalog.ErrRepoRelease,
			"old has no packages for trixie, and editor has no package in the distribution repositories; " +
				"use a release the repository supports or remove the tool"},
		{"system without a distribution package", "editor", system(), bookworm, catalog.ErrNoDistroPackage,
			`editor has no package in the distribution repositories; use "latest" to install editor from repository old`},
	}
	// "latest" from a repository without the architecture falls back to the
	// distribution package too.
	bookwormARM := bookworm
	bookwormARM.Arch = "arm64"
	step, err = c.Resolve("cli", latest(), bookwormARM)
	if err != nil {
		t.Fatalf("Resolve(cli, bookworm arm64) error: %v", err)
	}
	checkStep(t, step, "cli", bookwormARM, wantStep{pkg: "cli-distro", warnings: []string{
		"old has no packages for arm64 (it publishes amd64); installing cli-distro from the distribution repositories instead",
	}})
	bookwormAMD := bookworm
	bookwormAMD.Arch = "amd64"
	if step, err = c.Resolve("db", prefix("15"), bookwormAMD); err != nil || step.Repo == nil {
		t.Errorf("Resolve(db 15, bookworm amd64) = %+v, %v; want the repository", step, err)
	}

	errorTests = append(errorTests, []struct {
		name    string
		id      string
		req     catalog.Request
		target  catalog.Target
		wantErr error
		wantMsg string
	}{
		{"repo without the architecture", "db", prefix("15"), bookwormARM, catalog.ErrRepoArch,
			"old has no packages for arm64 (it publishes amd64)"},
		{"latest without the architecture nor a distribution package", "editor", latest(), bookwormARM, catalog.ErrRepoArch,
			"old has no packages for arm64 (it publishes amd64), and editor has no package in the distribution repositories; " +
				"remove the tool on this machine"},
	}...)
	for _, tt := range errorTests {
		_, err := c.Resolve(tt.id, tt.req, tt.target)
		if !errors.Is(err, tt.wantErr) || err.Error() != tt.wantMsg {
			t.Errorf("%s: Resolve() error = %v, want %q (%v)", tt.name, err, tt.wantMsg, tt.wantErr)
		}
	}
}

func TestTargetOf(t *testing.T) {
	t.Parallel()
	p := platform.Platform{
		OS:             platform.OSLinux,
		Distro:         platform.Distro{ID: "ubuntu", VersionCodename: "noble"},
		PackageManager: platform.PackageManager{Name: platform.ManagerAPT, Supported: true},
	}
	if got := catalog.TargetOf(p); got != noble {
		t.Errorf("TargetOf() = %+v, want %+v", got, noble)
	}
	// The architecture is the one dpkg gave, not the one of valise.
	p.Arch, p.DebArch = "arm64", "armhf"
	want := noble
	want.Arch = "armhf"
	if got := catalog.TargetOf(p); got != want {
		t.Errorf("TargetOf(armhf) = %+v, want %+v", got, want)
	}
}
