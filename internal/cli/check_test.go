package cli

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// fakeCatalog is a small catalog that does not change with the embedded one.
func fakeCatalog() (*catalog.Catalog, error) {
	return &catalog.Catalog{
		Tools: map[string]catalog.Tool{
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
		},
	}, nil
}

var (
	macOS = platform.Platform{
		OS: platform.OSDarwin, Arch: "arm64",
		Distro:         platform.Distro{ID: "macos", Name: "macOS"},
		PackageManager: platform.PackageManager{Name: platform.ManagerBrew, Path: "/opt/homebrew/bin/brew", Supported: true},
	}
	fedora = platform.Platform{
		OS: platform.OSLinux, Arch: "amd64",
		Distro: platform.Distro{ID: "fedora", Name: "Fedora Linux"},
		Others: []platform.PackageManager{{Name: platform.ManagerDNF, Path: "/usr/bin/dnf"}},
	}
)

func TestCheckTools(t *testing.T) {
	t.Parallel()
	errDetect := errors.New("read /etc/os-release: permission denied")
	failingDetection := func() (platform.Platform, error) { return platform.Platform{}, errDetect }
	tests := []struct {
		name       string
		platform   func() (platform.Platform, error)
		content    string // after the [valise] section, from line 4
		wantCode   int
		wantStdout []string
		wantStderr []string
	}{
		{
			name:     "unknown tool",
			platform: fixedPlatform(debianTrixie),
			content:  "[tools]\nnodejs = \"22\"\n",
			wantCode: ExitInvalidManifest,
			wantStderr: []string{
				`{file}:5:1: tools.nodejs: unknown tool "nodejs"; did you mean "node"?`,
				"{file} is invalid: 1 error, 0 warnings",
			},
		},
		{
			name:     "unsupported versions and service",
			platform: fixedPlatform(debianTrixie),
			content:  "[tools]\ngit = \"lts\"\nbuild-essential = \"2\"\n\n[tools.node]\nversion = \"lts\"\nservice = true\n",
			wantCode: ExitInvalidManifest,
			wantStderr: []string{
				`{file}:5:1: tools.git: git has no LTS release; use "latest" or "system"`,
				`{file}:6:1: tools.build-essential: build-essential does not support version prefixes; use "latest" or "system"`,
				"{file}:10:1: tools.node.service: node has no service to enable",
				"{file} is invalid: 3 errors, 0 warnings",
			},
		},
		{
			name:     "an invalid tool id is not also unknown",
			platform: fixedPlatform(debianTrixie),
			content:  "[tools]\nNode = \"lts\"\n",
			wantCode: ExitInvalidManifest,
			wantStderr: []string{
				`{file}:5:1: tools.Node: invalid tool id "Node"; use lowercase letters, digits and single hyphens`,
				"{file} is invalid: 1 error, 0 warnings",
			},
		},
		{
			name:     "not installable on this machine",
			platform: fixedPlatform(macOS),
			content:  "[tools]\nbuild-essential = \"system\"\n\n[tools.node]\nversion = \"22.4\"\n",
			wantCode: ExitOK,
			wantStdout: []string{
				"{file} is valid (2 warnings)",
				"Comparing this machine with the file arrives in a later version.",
			},
			wantStderr: []string{
				"warning: {file}:5:1: tools.build-essential: build-essential is not available with brew on this platform",
				`warning: {file}:8:1: tools.node.version: brew cannot pin minor versions; use "22"`,
			},
		},
		{
			name:     "tool restricted to other platforms",
			platform: fixedPlatform(macOS),
			content:  "[tools.build-essential]\nplatforms = [\"linux\"]\n",
			wantCode: ExitOK,
			wantStdout: []string{
				"{file} is valid",
				"Comparing this machine with the file arrives in a later version.",
			},
		},
		{
			name:     "installable on this machine",
			platform: fixedPlatform(debianTrixie),
			content:  "[tools]\nbuild-essential = \"system\"\nnode = \"22.4\"\n",
			wantCode: ExitOK,
			wantStdout: []string{
				"{file} is valid",
				"Comparing this machine with the file arrives in a later version.",
			},
		},
		{
			name:     "detection fails",
			platform: failingDetection,
			content:  "[tools]\nbuild-essential = \"system\"\n",
			wantCode: ExitOK,
			wantStdout: []string{
				"{file} is valid",
				"Comparing this machine with the file arrives in a later version.",
			},
			wantStderr: []string{
				"warning: cannot check tools against this platform: read /etc/os-release: permission denied",
			},
		},
		{
			name:     "detection fails without tools",
			platform: failingDetection,
			content:  "[shell]\ndefault = \"zsh\"\n",
			wantCode: ExitOK,
			wantStdout: []string{
				"{file} is valid",
				"Comparing this machine with the file arrives in a later version.",
			},
		},
		{
			name:     "unsupported platform keeps the catalog errors",
			platform: fixedPlatform(fedora),
			content:  "[tools]\nnodejs = \"latest\"\n",
			wantCode: ExitInvalidManifest,
			wantStderr: []string{
				`{file}:5:1: tools.nodejs: unknown tool "nodejs"; did you mean "node"?`,
				"warning: cannot check tools against this platform: no supported package manager found (found: dnf)",
				"{file} is invalid: 1 error, 0 warnings",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n\n"+tt.content)
			r := runWith(t, dependencies{catalog: fakeCatalog, platform: tt.platform}, "check", "-f", path)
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

func TestCheckCatalogLoadError(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", validManifest)
	deps := dependencies{
		catalog:  func() (*catalog.Catalog, error) { return nil, errors.New("load the tool catalog: broken") },
		platform: fixedPlatform(debianTrixie),
	}
	r := runWith(t, deps, "check", "-f", path)
	if r.code != ExitError {
		t.Errorf("exit code = %d, want %d", r.code, ExitError)
	}
	if want := "valise: load the tool catalog: broken\n"; r.stderr != want {
		t.Errorf("stderr = %q, want %q", r.stderr, want)
	}
}

// TestCheckEmbeddedCatalog checks a manifest against the real catalog.
func TestCheckEmbeddedCatalog(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n\n[tools]\nnode = \"lts\"\ndocker = \"latest\"\n\n"+
		"[tools.postgresql]\nversion = \"16\"\nservice = true\n")
	r := run(t, "check", "-f", path)
	if r.code != ExitOK || r.stderr != "" {
		t.Errorf("exit code = %d, stderr:\n%s\nwant %d and no diagnostics", r.code, r.stderr, ExitOK)
	}
}

// TestCheckDefaultVersionPath checks that a problem with the default
// version of a tool written as a table without version is reported at the
// tool, which is in the file, rather than at its missing version key.
func TestCheckDefaultVersionPath(t *testing.T) {
	t.Parallel()
	bullseye := debianTrixie
	bullseye.Distro.VersionCodename = "bullseye"
	path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n\n[tools.docker]\nservice = true\n")
	r := runWith(t, dependencies{catalog: loadCatalog, platform: fixedPlatform(bullseye)}, "check", "-f", path)
	want := lines([]string{"warning: {file}:4:1: tools.docker: docker has no packages for bullseye; " +
		"installing docker.io from the distribution repositories instead"}, path)
	if r.code != ExitOK || r.stderr != want {
		t.Errorf("exit code = %d, stderr:\n%s\nwant %d and:\n%s", r.code, r.stderr, ExitOK, want)
	}
}

// TestRun checks that Run executes the command line with the real
// dependencies.
func TestRun(t *testing.T) {
	t.Parallel()
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"search", "postgres"}, strings.NewReader(""), &stdout, &stderr); code != ExitOK {
		t.Fatalf("exit code = %d, want %d; stderr:\n%s", code, ExitOK, stderr.String())
	}
	assertContains(t, "stdout", stdout.String(), "postgresql")
}
