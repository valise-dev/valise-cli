package cli

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// planManifest asks for repositories, a minor version, a service, a tool
// of another platform, a hook and a section plan does not handle yet.
const planManifest = `[valise]
schema = 1

[shell]
default = "zsh"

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

func TestPlan(t *testing.T) {
	t.Parallel()
	wslNoSystemd := debianTrixie
	wslNoSystemd.WSL = true
	tests := []struct {
		name       string
		platform   platform.Platform
		content    string
		wantCode   int
		wantStdout []string
		wantStderr []string
	}{
		{
			name:     "full plan",
			platform: trixieSystemd,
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
				"  pgdg: PostgreSQL Global Development Group, for postgresql",
				"    URIs:        https://apt.postgresql.org/pub/repos/apt",
				"    Suite:       trixie-pgdg",
				"    Components:  main",
				"    Key:         https://www.postgresql.org/media/keys/ACCC4CF8.asc",
				"    Fingerprint: B97B0AFCAA1A47F044F244A07FCC7D46ACCC4CF8",
				"  sudo apt-get update",
				"",
				"Packages:",
				"  sudo apt-get install -y --no-install-recommends git nodejs postgresql-16",
				"  postgresql-16: version 16.4.x chosen during unpack",
				"",
				"Services:",
				"  sudo systemctl enable --now postgresql",
				"",
				"Skipped (their platforms leave out linux):",
				"  build-essential",
				"",
				"Hooks (hooks.post_unpack), shown as written; unpack asks a separate confirmation before running them:",
				"  docker ps --format '{{.Names}}'",
				"",
				"Not planned yet: shell. This version of plan only handles tools and hooks.",
				"",
				"Nothing was changed. 'valise unpack' will apply this plan once it is available.",
			},
		},
		{
			name:     "service without systemd on WSL",
			platform: wslNoSystemd,
			content:  "[valise]\nschema = 1\n\n[tools.redis]\nservice = true\n",
			wantCode: ExitOK,
			wantStdout: []string{
				"Plan for Debian GNU/Linux 13 (trixie) on WSL, apt, no systemd",
				"",
				"Packages:",
				"  sudo apt-get install -y --no-install-recommends redis-server",
				"",
				"Nothing was changed. 'valise unpack' will apply this plan once it is available.",
			},
			wantStderr: []string{
				"warning: tools.redis.service: systemd is not running, so redis-server is not enabled; turn systemd on " +
					"in /etc/wsl.conf ([boot] systemd=true), restart WSL and run: sudo systemctl enable --now redis-server",
			},
		},
		{
			name:     "plan errors",
			platform: macOS,
			content:  "[valise]\nschema = 1\n\n[tools]\nnode = \"16.4\"\nbuild-essential = \"system\"\ndocker = \"latest\"\n",
			wantCode: ExitPlanErrors,
			wantStdout: []string{
				"Plan for macOS, brew",
				"",
				"Packages:",
				"  brew install --cask docker-desktop",
				"",
				"Nothing was changed. Fix the errors of this plan before applying it with 'valise unpack', once it is available.",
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
			name:     "nothing to install",
			platform: trixieSystemd,
			content:  validManifest,
			wantCode: ExitOK,
			wantStdout: []string{
				"Plan for Debian GNU/Linux 13 (trixie), apt, systemd",
				"",
				"Nothing to install.",
				"",
				"Nothing was changed. 'valise unpack' will apply this plan once it is available.",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, "valise.toml", tt.content)
			deps := dependencies{catalog: loadCatalog, platform: fixedPlatform(tt.platform)}
			r := runWith(t, deps, "plan", "-f", path)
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
	const hint = "hint: valise supports Debian-based Linux with apt and macOS with Homebrew; " +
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
			deps:       dependencies{catalog: loadCatalog, platform: fixedPlatform(fedora)},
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
			wantStderr: "valise: cannot read " + missing + ": " + readReason(t, missing) + "\nhint: run 'valise init' to create one\n",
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
	r := runWith(t, dependencies{catalog: loadCatalog, platform: fixedPlatform(evil)}, "plan", "-f", path)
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

func TestPlanHelp(t *testing.T) {
	t.Parallel()
	r := run(t, "plan", "--help")
	if r.code != ExitOK {
		t.Fatalf("exit code = %d, want %d", r.code, ExitOK)
	}
	assertContains(t, "stdout", r.stdout, "without changing anything", "Exit status is 0", "3 when", "--file")
}
