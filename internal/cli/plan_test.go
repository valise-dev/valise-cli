package cli

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// planManifest asks for repositories, a minor version, a service, a tool
// of another platform, a hook and a section plan does not handle yet.
const planManifest = `[valise]
schema = 1

[ports]
listen = [{ port = 8080 }]

[tools]
node = "lts"
git = "latest"

[tools.postgresql]
version = "16.4"
service = true

[tools.build-essential]
platforms = ["darwin"]

[hooks]
post_unpack = ["docker ps --format '{{.Names}}'"]
`

// trixieSystemd is debianTrixie booted with systemd.
var trixieSystemd = func() platform.Platform {
	p := debianTrixie
	p.Systemd = true
	return p
}()

// riscvTrixie is trixieSystemd on an architecture the third-party
// repositories do not publish.
var riscvTrixie = func() platform.Platform {
	p := trixieSystemd
	p.Arch, p.DebArch = "riscv64", "riscv64"
	return p
}()

// fakePackages answers the package queries of plan from offered, or fails
// with err. It counts its calls in asked, when set.
type fakePackages struct {
	offered map[plan.Query][]plan.Available
	err     error
	asked   *int
}

func (f fakePackages) Available([]plan.Query) (map[plan.Query][]plan.Available, error) {
	if f.asked != nil {
		*f.asked++
	}
	return f.offered, f.err
}

// planDeps are the embedded catalog, the machine p and q as its package
// manager.
func planDeps(p platform.Platform, q plan.Querier) dependencies {
	return dependencies{catalog: loadCatalog, platform: fixedPlatform(p), packages: func(platform.Platform) plan.Querier { return q }}
}

const (
	debianURI   = "https://deb.debian.org/debian"
	securityURI = "https://security.debian.org/debian-security"
)

// trixiePackages are versions of the Debian 13 repositories, without
// third-party repositories.
var trixiePackages = map[plan.Query][]plan.Available{
	{Name: "git"}:          {{Version: "1:2.47.3-0+deb13u1", Source: debianURI}},
	{Name: "nodejs"}:       {{Version: "20.19.2+dfsg-1+deb13u3", Source: securityURI}, {Version: "20.19.2+dfsg-1+deb13u2", Source: debianURI}},
	{Name: "redis-server"}: {{Version: "5:8.0.2-3", Source: debianURI}},
}

func TestPlan(t *testing.T) {
	t.Parallel()
	wslNoSystemd := debianTrixie
	wslNoSystemd.WSL = true
	tests := []struct {
		name       string
		platform   platform.Platform
		packages   fakePackages
		args       []string
		content    string
		wantCode   int
		wantStdout []string
		wantStderr []string
	}{
		{
			name:     "full plan",
			platform: trixieSystemd,
			packages: fakePackages{offered: trixiePackages},
			content:  planManifest,
			wantCode: ExitOK,
			wantStdout: []string{
				"Plan for Debian GNU/Linux 13 (trixie), apt, systemd",
				"",
				"Repositories to add (sudo):",
				"  nodesource: NodeSource Node.js, for node",
				"    URIs:        https://deb.nodesource.com/node_26.x",
				"    Suite:       nodistro",
				"    Components:  main",
				"    Key:         https://deb.nodesource.com/gpgkey/nodesource-repo.gpg.key",
				"    Fingerprint: 6F71F525282841EEDAF851B42F59B5F99B1BE0B4",
				"    Files:       /etc/apt/keyrings/valise-nodesource.gpg, /etc/apt/sources.list.d/valise-nodesource.sources",
				"  pgdg: PostgreSQL Global Development Group, for postgresql",
				"    URIs:        https://apt.postgresql.org/pub/repos/apt",
				"    Suite:       trixie-pgdg",
				"    Components:  main",
				"    Key:         https://www.postgresql.org/media/keys/ACCC4CF8.asc",
				"    Fingerprint: B97B0AFCAA1A47F044F244A07FCC7D46ACCC4CF8",
				"    Files:       /etc/apt/keyrings/valise-pgdg.gpg, /etc/apt/sources.list.d/valise-pgdg.sources",
				"  sudo apt-get update",
				"",
				"Packages:",
				"  sudo apt-get install -y --no-remove --no-install-recommends git nodejs postgresql-16",
				"  git            1:2.47.3-0+deb13u1",
				"  nodejs         (checked after the repository is added)",
				"  postgresql-16  (version 16.4.x chosen after the repository is added)",
				"",
				"Services:",
				"  sudo systemctl enable --now postgresql",
				"",
				"Skipped (their platforms leave out linux):",
				"  build-essential",
				"",
				"Hooks (hooks.post_unpack), shown as written; unpack asks a separate confirmation, " +
					"or needs --allow-hooks without a terminal, before running them:",
				"  docker ps --format '{{.Names}}'",
				"",
				"Not planned yet: ports. This version of plan only handles tools, mise, shell, git, folders, env_vars, dotfiles and hooks.",
				"",
				"Nothing was changed. Run 'valise unpack' to apply this plan.",
			},
		},
		{
			name:     "service without systemd on WSL",
			platform: wslNoSystemd,
			packages: fakePackages{offered: trixiePackages},
			content:  "[valise]\nschema = 1\n\n[tools.redis]\nservice = true\n",
			wantCode: ExitOK,
			wantStdout: []string{
				"Plan for Debian GNU/Linux 13 (trixie) on WSL, apt, no systemd",
				"",
				"Packages:",
				"  sudo apt-get install -y --no-remove --no-install-recommends redis-server",
				"  redis-server  5:8.0.2-3",
				"",
				"Nothing was changed. Run 'valise unpack' to apply this plan.",
			},
			wantStderr: []string{
				"warning: tools.redis.service: systemd is not running, so redis-server is not enabled; turn systemd on " +
					"in /etc/wsl.conf ([boot] systemd=true), restart WSL and run: sudo systemctl enable --now redis-server",
			},
		},
		{
			name:     "plan errors",
			platform: macOS,
			packages: fakePackages{offered: map[plan.Query][]plan.Available{
				{Name: "docker-desktop", Cask: true}: {{Version: "4.37.1,178610"}},
			}},
			content:  "[valise]\nschema = 1\n\n[tools]\nnode = \"16.4\"\nbuild-essential = \"system\"\ndocker = \"latest\"\n",
			wantCode: ExitPlanErrors,
			wantStdout: []string{
				"Plan for macOS, brew",
				"",
				"Packages:",
				"  brew install --cask docker-desktop",
				"  docker-desktop  4.37.1,178610",
				"",
				"Nothing was changed. Fix the errors of this plan before applying it with 'valise unpack'.",
			},
			wantStderr: []string{
				"error: tools.build-essential: build-essential is not available with brew on this platform",
				`error: tools.node: brew cannot pin minor versions; use "16"`,
				"the plan has 2 errors, 0 warnings",
			},
		},
		{
			name:     "invalid file",
			platform: trixieSystemd,
			content:  "[valise]\nschema = 1\n\n[tools]\nnodejs = \"22\"\n",
			wantCode: ExitInvalidManifest,
			wantStderr: []string{
				`{file}:5:1: tools.nodejs: unknown tool "nodejs"; did you mean "node"?`,
				"{file} is invalid: 1 error, 0 warnings",
			},
		},
		{
			name:     "distribution package not available",
			platform: trixieSystemd,
			packages: fakePackages{offered: trixiePackages},
			content:  "[valise]\nschema = 1\n\n[tools]\ngit = \"latest\"\n\n[tools.docker]\nversion = \"system\"\nservice = true\n",
			wantCode: ExitPlanErrors,
			wantStdout: []string{
				"Plan for Debian GNU/Linux 13 (trixie), apt, systemd",
				"",
				"Packages:",
				"  sudo apt-get install -y --no-remove --no-install-recommends git",
				"  git  1:2.47.3-0+deb13u1",
				"",
				"Nothing was changed. Fix the errors of this plan before applying it with 'valise unpack'.",
			},
			wantStderr: []string{
				"error: tools.docker: package docker.io is not available in the configured apt repositories",
				"the plan has 1 error, 0 warnings",
			},
		},
		{
			name:     "package manager cannot be queried",
			platform: trixieSystemd,
			packages: fakePackages{err: errors.New("apt-cache not found")},
			content:  "[valise]\nschema = 1\n\n[tools]\ngit = \"latest\"\npostgresql = \"16.4\"\n",
			wantCode: ExitOK,
			wantStdout: []string{
				"Plan for Debian GNU/Linux 13 (trixie), apt, systemd",
				"",
				"Repositories to add (sudo):",
				"  pgdg: PostgreSQL Global Development Group, for postgresql",
				"    URIs:        https://apt.postgresql.org/pub/repos/apt",
				"    Suite:       trixie-pgdg",
				"    Components:  main",
				"    Key:         https://www.postgresql.org/media/keys/ACCC4CF8.asc",
				"    Fingerprint: B97B0AFCAA1A47F044F244A07FCC7D46ACCC4CF8",
				"    Files:       /etc/apt/keyrings/valise-pgdg.gpg, /etc/apt/sources.list.d/valise-pgdg.sources",
				"  sudo apt-get update",
				"",
				"Packages:",
				"  sudo apt-get install -y --no-remove --no-install-recommends git postgresql-16",
				"  postgresql-16  (version 16.4.x chosen during unpack)",
				"",
				"Packages were not checked with apt-cache; see the warning.",
				"",
				"Nothing was changed. Run 'valise unpack' to apply this plan.",
			},
			wantStderr: []string{
				"warning: tools: could not check packages with apt-cache: apt-cache not found",
			},
		},
		{
			name:     "repository already configured",
			platform: trixieSystemd,
			packages: fakePackages{offered: map[plan.Query][]plan.Available{
				{Name: "git"}:           {{Version: "1:2.47.3-0+deb13u1", Source: debianURI}},
				{Name: "postgresql-16"}: {{Version: "16.4-1.pgdg13+1", Source: "https://apt.postgresql.org/pub/repos/apt"}},
			}},
			content:  "[valise]\nschema = 1\n\n[tools]\ngit = \"latest\"\npostgresql = \"16.4\"\n",
			wantCode: ExitOK,
			wantStdout: []string{
				"Plan for Debian GNU/Linux 13 (trixie), apt, systemd",
				"",
				"Repositories already configured on this machine, not added again:",
				"  pgdg: PostgreSQL Global Development Group, for postgresql",
				"",
				"Packages:",
				"  sudo apt-get install -y --no-remove --no-install-recommends git postgresql-16=16.4-1.pgdg13+1",
				"  git            1:2.47.3-0+deb13u1",
				"  postgresql-16  16.4-1.pgdg13+1",
				"",
				"Nothing was changed. Run 'valise unpack' to apply this plan.",
			},
		},
		{
			name:     "repository without the architecture",
			platform: riscvTrixie,
			packages: fakePackages{offered: trixiePackages},
			content:  "[valise]\nschema = 1\n\n[tools]\ngit = \"latest\"\npostgresql = \"16\"\n",
			wantCode: ExitPlanErrors,
			wantStdout: []string{
				"Plan for Debian GNU/Linux 13 (trixie), apt, systemd",
				"",
				"Packages:",
				"  sudo apt-get install -y --no-remove --no-install-recommends git",
				"  git  1:2.47.3-0+deb13u1",
				"",
				"Nothing was changed. Fix the errors of this plan before applying it with 'valise unpack'.",
			},
			wantStderr: []string{
				"error: tools.postgresql: pgdg has no packages for riscv64 (it publishes amd64, arm64)",
				"the plan has 1 error, 0 warnings",
			},
		},
		{
			name: "architecture not given by dpkg, without repositories",
			platform: func() platform.Platform {
				p := riscvTrixie
				p.DebArchFallback = "dpkg --print-architecture: exit status 2"
				return p
			}(),
			packages: fakePackages{offered: trixiePackages},
			content:  "[valise]\nschema = 1\n\n[tools]\ngit = \"latest\"\n",
			wantCode: ExitOK,
			wantStdout: []string{
				"Plan for Debian GNU/Linux 13 (trixie), apt, systemd",
				"",
				"Packages:",
				"  sudo apt-get install -y --no-remove --no-install-recommends git",
				"  git  1:2.47.3-0+deb13u1",
				"",
				"Nothing was changed. Run 'valise unpack' to apply this plan.",
			},
		},
		{
			name: "architecture not given by dpkg, with a repository",
			platform: func() platform.Platform {
				p := trixieSystemd
				p.DebArchFallback = "dpkg --print-architecture: exit status 2"
				return p
			}(),
			args:     []string{"--no-verify"},
			content:  "[valise]\nschema = 1\n\n[tools]\npostgresql = \"16\"\n",
			wantCode: ExitOK,
			wantStdout: []string{
				"Plan for Debian GNU/Linux 13 (trixie), apt, systemd",
				"",
				"Repositories to add (sudo):",
				"  pgdg: PostgreSQL Global Development Group, for postgresql",
				"    URIs:        https://apt.postgresql.org/pub/repos/apt",
				"    Suite:       trixie-pgdg",
				"    Components:  main",
				"    Key:         https://www.postgresql.org/media/keys/ACCC4CF8.asc",
				"    Fingerprint: B97B0AFCAA1A47F044F244A07FCC7D46ACCC4CF8",
				"    Files:       /etc/apt/keyrings/valise-pgdg.gpg, /etc/apt/sources.list.d/valise-pgdg.sources",
				"  sudo apt-get update",
				"",
				"Packages:",
				"  sudo apt-get install -y --no-remove --no-install-recommends postgresql-16",
				"",
				"Packages were not checked with apt-cache (--no-verify).",
				"",
				"Nothing was changed. Run 'valise unpack' to apply this plan.",
			},
			wantStderr: []string{
				"warning: cannot get the architecture of this machine (dpkg --print-architecture: exit status 2); " +
					"using amd64, the one valise was built for",
			},
		},
		{
			name:     "no verify",
			platform: trixieSystemd,
			packages: fakePackages{err: errors.New("must not be called")},
			args:     []string{"--no-verify"},
			content:  "[valise]\nschema = 1\n\n[tools]\ngit = \"latest\"\ndocker = \"system\"\n",
			wantCode: ExitOK,
			wantStdout: []string{
				"Plan for Debian GNU/Linux 13 (trixie), apt, systemd",
				"",
				"Packages:",
				"  sudo apt-get install -y --no-remove --no-install-recommends docker.io git",
				"",
				"Packages were not checked with apt-cache (--no-verify).",
				"",
				"Nothing was changed. Run 'valise unpack' to apply this plan.",
			},
		},
		{
			name:     "nothing to change",
			platform: trixieSystemd,
			content:  validManifest,
			wantCode: ExitOK,
			wantStdout: []string{
				"Plan for Debian GNU/Linux 13 (trixie), apt, systemd",
				"",
				"Nothing to change.",
				"",
				"Nothing was changed. 'valise unpack' has nothing to apply.",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, "valise.toml", tt.content)
			asked := 0
			q := tt.packages
			q.asked = &asked
			r := runWith(t, planDeps(tt.platform, q), append([]string{"plan", "-f", path}, tt.args...)...)
			if slices.Contains(tt.args, "--no-verify") && asked > 0 {
				t.Errorf("--no-verify queried the package manager %d times", asked)
			}
			if r.code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", r.code, tt.wantCode)
			}
			if want := lines(tt.wantStdout, path); r.stdout != want {
				t.Errorf("stdout:\n%s\nwant:\n%s", r.stdout, want)
			}
			if want := lines(tt.wantStderr, path); r.stderr != want {
				t.Errorf("stderr:\n%s\nwant:\n%s", r.stderr, want)
			}
		})
	}
}

func TestPlanRuntimeErrors(t *testing.T) {
	t.Parallel()
	const hint = "hint: valise supports Debian-based Linux with apt, Fedora with dnf, Arch-based Linux with pacman " +
		"and macOS with Homebrew; " +
		"'valise check' still validates the file\n"
	missing := filepath.Join(t.TempDir(), "missing.toml")
	tests := []struct {
		name       string
		deps       dependencies
		path       string // empty: a valid manifest
		wantStderr string
	}{
		{
			name: "catalog cannot be loaded",
			deps: dependencies{
				catalog:  func() (*catalog.Catalog, error) { return nil, errors.New("load the tool catalog: broken") },
				platform: fixedPlatform(trixieSystemd),
			},
			wantStderr: "valise: load the tool catalog: broken\n",
		},
		{
			name:       "unsupported platform",
			deps:       dependencies{catalog: loadCatalog, platform: fixedPlatform(rocky)},
			wantStderr: "valise: cannot plan for this machine: no supported package manager found (found: dnf)\n" + hint,
		},
		{
			name: "detection fails",
			deps: dependencies{catalog: loadCatalog, platform: func() (platform.Platform, error) {
				return platform.Platform{}, errors.New("read /etc/os-release: permission denied")
			}},
			wantStderr: "valise: cannot plan for this machine: read /etc/os-release: permission denied\n" + hint,
		},
		{
			name:       "missing file",
			deps:       dependencies{catalog: loadCatalog, platform: fixedPlatform(trixieSystemd)},
			path:       missing,
			wantStderr: "valise: cannot read " + missing + ": " + readReason(t, missing) + "\nhint: run 'valise pack' or 'valise init --env=<id>' to create one\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := tt.path
			if path == "" {
				path = writeManifest(t, "valise.toml", validManifest)
			}
			r := runWith(t, tt.deps, "plan", "-f", path)
			if r.code != ExitError {
				t.Errorf("exit code = %d, want %d", r.code, ExitError)
			}
			if r.stderr != tt.wantStderr {
				t.Errorf("stderr = %q, want %q", r.stderr, tt.wantStderr)
			}
			if r.stdout != "" {
				t.Errorf("stdout = %q, want empty", r.stdout)
			}
		})
	}
}

// TestPlanEscapesControlCharacters checks that text from the machine and
// from the manifest cannot send control characters to the terminal.
func TestPlanEscapesControlCharacters(t *testing.T) {
	t.Parallel()
	evil := trixieSystemd
	evil.Distro.Name = "Debian\x1b[2J"
	evil.Distro.VersionCodename = "trixie\x1b]0;x\x07"
	path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n\n[tools]\ngit = \"latest\"\n\n"+
		"[hooks]\npost_unpack = [\"echo 'done' && printf '%s' \\\"$HOME\\\"\"]\n")
	r := runWith(t, planDeps(evil, fakePackages{offered: trixiePackages}), "plan", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d, want %d; stderr:\n%s", r.code, ExitOK, r.stderr)
	}
	if strings.ContainsAny(r.stdout+r.stderr, "\x1b\x07") {
		t.Errorf("output has raw control characters:\n%q", r.stdout+r.stderr)
	}
	assertContains(t, "stdout", r.stdout,
		`Plan for Debian\x1b[2J 13 (trixie\x1b]0;x\a), apt, systemd`,
		`  echo 'done' && printf '%s' "$HOME"`,
	)
}

// TestPlanEscapesPackageManagerOutput checks that versions and errors that
// come from the package manager cannot send control characters to the
// terminal.
func TestPlanEscapesPackageManagerOutput(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n\n[tools]\ngit = \"latest\"\n")
	tests := []struct {
		name     string
		platform platform.Platform
		packages fakePackages
		want     string
	}{
		{
			name:     "version",
			platform: macOS,
			packages: fakePackages{offered: map[plan.Query][]plan.Available{{Name: "git"}: {{Version: "2.51.0\x1b[2J\u202e"}}}},
			want:     `  git  2.51.0\x1b[2J\u202e`,
		},
		{
			name:     "query error",
			platform: trixieSystemd,
			packages: fakePackages{err: errors.New("E: bad\x1b]0;x\x07 cache")},
			want:     `warning: tools: could not check packages with apt-cache: E: bad\x1b]0;x\a cache`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := runWith(t, planDeps(tt.platform, tt.packages), "plan", "-f", path)
			if r.code != ExitOK {
				t.Fatalf("exit code = %d, want %d; stderr:\n%s", r.code, ExitOK, r.stderr)
			}
			if strings.ContainsAny(r.stdout+r.stderr, "\x1b\x07\u202e") {
				t.Errorf("output has raw control characters:\n%q", r.stdout+r.stderr)
			}
			assertContains(t, "output", r.stdout+r.stderr, tt.want)
		})
	}
}

func TestPlanHelp(t *testing.T) {
	t.Parallel()
	r := run(t, "plan", "--help")
	if r.code != ExitOK {
		t.Fatalf("exit code = %d, want %d", r.code, ExitOK)
	}
	assertContains(t, "stdout", r.stdout, "without changing anything", "Exit status is 0", "3 when", "--file",
		"--no-verify", "apt-cache madison", "# >>> valise >>>", "Risky")
}

var (
	fedora45 = platform.Platform{
		OS: platform.OSLinux, Arch: "amd64", Systemd: true,
		Distro:         platform.Distro{ID: "fedora", Name: "Fedora Linux", VersionID: "45"},
		PackageManager: platform.PackageManager{Name: platform.ManagerDNF, Path: "/usr/bin/dnf", Supported: true},
	}
	archWSL = platform.Platform{
		OS: platform.OSLinux, Arch: "amd64", WSL: true,
		Distro:         platform.Distro{ID: "arch", Name: "Arch Linux"},
		PackageManager: platform.PackageManager{Name: platform.ManagerPacman, Path: "/usr/bin/pacman", Supported: true},
	}
)

const nativeManifest = `[valise]
schema = 1

[tools]
node = "lts"
git = "latest"
postgresql = "17"
vscode = "latest"

[tools.redis]
service = true
`

func TestPlanNative(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		platform   platform.Platform
		offered    map[plan.Query][]plan.Available
		wantStdout []string
		wantStderr []string
	}{
		{
			name:     "fedora",
			platform: fedora45,
			offered: map[plan.Query][]plan.Available{
				{Name: "git"}:               {{Version: "2.56.1-1.fc45", Source: "updates"}},
				{Name: "nodejs26-bin"}:      {{Version: "1:26.3.1-5.fc45", Source: "fedora"}},
				{Name: "postgresql-server"}: {{Version: "18.3-12.fc45", Source: "fedora"}},
				{Name: "valkey"}:            {{Version: "9.1.4-1.fc45", Source: "updates"}},
			},
			wantStdout: []string{
				"Plan for Fedora Linux 45, dnf, systemd",
				"",
				"Packages:",
				"  sudo dnf install -y --setopt=install_weak_deps=False -- git nodejs26-bin valkey",
				"  git           2.56.1-1.fc45",
				"  nodejs26-bin  1:26.3.1-5.fc45",
				"  valkey        9.1.4-1.fc45",
				"",
				"Services:",
				"  sudo systemctl enable --now valkey",
				"",
				"Nothing was changed. Fix the errors of this plan before applying it with 'valise unpack'.",
			},
			wantStderr: []string{
				"warning: tools.redis: Fedora ships Valkey, a Redis-compatible fork, instead of Redis: valise installs " +
					"valkey and its valkey service. The redis-server and redis-cli names come with valkey-compat-redis.",
				"error: tools.vscode: vscode is not available with dnf on this platform",
				"error: tools.postgresql: no 17 version of postgresql-server is available; dnf offers 18.3 " +
					"and valise cannot pin another version with dnf",
				"the plan has 2 errors, 1 warning",
			},
		},
		{
			name:     "arch on WSL without systemd",
			platform: archWSL,
			offered: map[plan.Query][]plan.Available{
				{Name: "git"}:        {{Version: "2.56.1-1", Source: "extra"}},
				{Name: "nodejs"}:     {{Version: "26.14.0-1", Source: "extra"}},
				{Name: "postgresql"}: {{Version: "18.7-1", Source: "extra"}},
			},
			wantStdout: []string{
				"Plan for Arch Linux on WSL, pacman, no systemd",
				"",
				"Packages:",
				"  sudo pacman -S --needed --noconfirm -- git nodejs",
				"  git     2.56.1-1",
				"  nodejs  26.14.0-1",
				"",
				"Nothing was changed. Fix the errors of this plan before applying it with 'valise unpack'.",
			},
			wantStderr: []string{
				"warning: tools.redis: Arch Linux ships Valkey, a Redis-compatible fork, instead of Redis: valise " +
					"installs valkey, which also provides redis-server and the redis service.",
				"warning: tools.redis.service: systemd is not running, so valkey is not enabled; turn systemd on in " +
					"/etc/wsl.conf ([boot] systemd=true), restart WSL and run: sudo systemctl enable --now valkey",
				"error: tools.vscode: vscode is not available with pacman on this platform",
				"error: tools.postgresql: no 17 version of postgresql is available; pacman offers 18.7 " +
					"and valise cannot pin another version with pacman",
				"error: tools.redis: package valkey is not available in the pacman repositories; valise reads the " +
					"pacman sync databases; if the package should exist, update the system with 'sudo pacman -Syu' first",
				"the plan has 3 errors, 2 warnings",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, "valise.toml", nativeManifest)
			r := runWith(t, planDeps(tt.platform, fakePackages{offered: tt.offered}), "plan", "-f", path)
			if r.code != ExitPlanErrors {
				t.Errorf("exit code = %d, want %d", r.code, ExitPlanErrors)
			}
			if want := lines(tt.wantStdout, path); r.stdout != want {
				t.Errorf("stdout:\n%s\nwant:\n%s", r.stdout, want)
			}
			if want := lines(tt.wantStderr, path); r.stderr != want {
				t.Errorf("stderr:\n%s\nwant:\n%s", r.stderr, want)
			}
		})
	}
}
