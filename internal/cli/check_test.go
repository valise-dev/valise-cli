package cli

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/machinecheck"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// fakeCatalog is a small catalog that does not change with the embedded
// one.
func fakeCatalog() (*catalog.Catalog, error) {
	return &catalog.Catalog{
		Tools: map[string]catalog.Tool{
			"node": {
				ID: "node", Command: "node",
				Versions: catalog.Versions{Default: catalog.DefaultLatest, Majors: true, LTS: "26"},
				APT:      &catalog.APTPackage{Package: "nodejs", Latest: catalog.LatestFromDistro, Versioned: "nodejs-{major}"},
				Brew:     &catalog.BrewPackage{Formula: "node", Versioned: "node@{major}"},
			},
			"redis": {
				ID: "redis", Command: "redis-server",
				Versions: catalog.Versions{Default: catalog.DefaultLatest},
				Service:  &catalog.Service{Systemd: "redis-server", Brew: "redis"},
				APT:      &catalog.APTPackage{Package: "redis-server", Latest: catalog.LatestFromDistro},
				Brew:     &catalog.BrewPackage{Formula: "redis"},
			},
			"ripgrep": {
				ID: "ripgrep", Command: "rg",
				Versions: catalog.Versions{Default: catalog.DefaultLatest},
				APT:      &catalog.APTPackage{Package: "ripgrep", Latest: catalog.LatestFromDistro},
				Brew:     &catalog.BrewPackage{Formula: "ripgrep"},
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
	// rocky has dnf, which valise only uses on Fedora.
	rocky = platform.Platform{
		OS: platform.OSLinux, Arch: "amd64",
		Distro: platform.Distro{ID: "rocky", IDLike: []string{"rhel", "centos", "fedora"}, Name: "Rocky Linux"},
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
				"",
				"Tools:",
				"  build-essential  not available on this machine (see the warning)",
				"  node             not available on this machine (see the warning)",
				"",
				"This machine matches the file.",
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
				"",
				"Tools:",
				"  build-essential  skipped (its platforms leave out darwin)",
				"",
				"This machine matches the file.",
			},
		},
		{
			name:     "installable on this machine",
			platform: fixedPlatform(debianTrixie),
			content:  "[tools]\nbuild-essential = \"system\"\nnode = \"22.4\"\n",
			wantCode: ExitOK,
			wantStdout: []string{
				"{file} is valid",
				"",
				"Tools:",
				"  build-essential  ok (12.12)",
				"  node             ok (22.4.1-1nodesource1)",
				"",
				"This machine matches the file.",
			},
		},
		{
			name:       "detection fails",
			platform:   failingDetection,
			content:    "[tools]\nbuild-essential = \"system\"\n",
			wantCode:   ExitOK,
			wantStdout: []string{"{file} is valid"},
			wantStderr: []string{
				"warning: cannot check tools against this platform: read /etc/os-release: permission denied",
			},
		},
		{
			name:       "detection fails without tools",
			platform:   failingDetection,
			content:    "[shell]\ndefault = \"zsh\"\n",
			wantCode:   ExitOK,
			wantStdout: []string{"{file} is valid"},
		},
		{
			name:       "unsupported platform is not compared",
			platform:   fixedPlatform(rocky),
			content:    "[tools]\ngit = \"latest\"\n",
			wantCode:   ExitOK,
			wantStdout: []string{"{file} is valid"},
			wantStderr: []string{
				"warning: cannot check tools against this platform: no supported package manager found (found: dnf)",
			},
		},
		{
			name:     "unsupported platform keeps the catalog errors",
			platform: fixedPlatform(rocky),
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
			installed := fakeMachine{installed: map[plan.Query]string{
				{Name: "build-essential"}: "12.12", {Name: "nodejs-22"}: "22.4.1-1nodesource1",
			}}
			deps := dependencies{catalog: fakeCatalog, platform: tt.platform, machine: machineOf(installed)}
			r := runWith(t, deps, "check", "-f", path)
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

// TestCheckEmbeddedCatalog checks a manifest against the real catalog, on
// a machine that has what it asks for.
func TestCheckEmbeddedCatalog(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n\n[tools]\nnode = \"lts\"\ndocker = \"latest\"\n\n"+
		"[tools.postgresql]\nversion = \"16\"\nservice = true\n")
	machine := fakeMachine{
		installed: map[plan.Query]string{
			{Name: "nodejs"}:        "26.1.0-1nodesource1",
			{Name: "docker-ce"}:     "5:27.3.1-1~debian.13~trixie",
			{Name: "postgresql-16"}: "16.4-1.pgdg13+1",
		},
		services: map[string]machinecheck.ServiceState{"postgresql": {Enabled: true, Running: true, Detail: "enabled, active"}},
	}
	deps := dependencies{catalog: loadCatalog, platform: fixedPlatform(trixieSystemd), machine: machineOf(machine)}
	r := runWith(t, deps, "check", "-f", path)
	want := lines([]string{
		"{file} is valid",
		"",
		"Tools:",
		"  docker      ok (5:27.3.1-1~debian.13~trixie)",
		"  node        ok (26.1.0-1nodesource1)",
		"  postgresql  ok (16.4-1.pgdg13+1)",
		"",
		"Services:",
		"  postgresql  ok (postgresql: enabled, active)",
		"",
		"This machine matches the file.",
	}, path)
	if r.code != ExitOK || r.stderr != "" || r.stdout != want {
		t.Errorf("exit code = %d, stdout:\n%s\nstderr:\n%s\nwant %d, no diagnostics and:\n%s", r.code, r.stdout, r.stderr, ExitOK, want)
	}
}

// TestCheckDefaultVersionPath checks that a problem with the default
// version of a tool written as a table without version is reported at the
// tool, which is in the file, rather than at its missing version key.
func TestCheckDefaultVersionPath(t *testing.T) {
	t.Parallel()
	bullseye := trixieSystemd
	bullseye.Distro.VersionCodename = "bullseye"
	path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n\n[tools.docker]\nservice = true\n")
	machine := fakeMachine{
		installed: map[plan.Query]string{{Name: "docker.io"}: "20.10.24+dfsg1-1"},
		services:  map[string]machinecheck.ServiceState{"docker": {Enabled: true, Running: true}},
	}
	r := runWith(t, dependencies{catalog: loadCatalog, platform: fixedPlatform(bullseye), machine: machineOf(machine)}, "check", "-f", path)
	want := lines([]string{"warning: {file}:4:1: tools.docker: docker has no packages for bullseye; " +
		"installing docker.io from the distribution repositories instead"}, path)
	if r.code != ExitOK || r.stderr != want {
		t.Errorf("exit code = %d, stderr:\n%s\nwant %d and:\n%s", r.code, r.stderr, ExitOK, want)
	}
}

// fakeMachine answers what is installed from its fields: no package is
// installed, no command is in PATH and every service is stopped, unless
// they say otherwise.
type fakeMachine struct {
	installed  map[plan.Query]string
	err        error
	paths      map[string]string
	services   map[string]machinecheck.ServiceState
	serviceErr error
}

func (f fakeMachine) Installed([]plan.Query) (map[plan.Query]string, error) {
	return f.installed, f.err
}

func (f fakeMachine) Service(name string) (machinecheck.ServiceState, error) {
	if f.serviceErr != nil {
		return machinecheck.ServiceState{}, f.serviceErr
	}
	return f.services[name], nil
}

func (f fakeMachine) LookPath(name string) (string, error) {
	if p, ok := f.paths[name]; ok {
		return p, nil
	}
	return "", errors.New("executable file not found in $PATH")
}

// machineOf returns a machine dependency that always answers with m.
func machineOf(m fakeMachine) func(platform.Platform) machinecheck.Machine {
	return func(platform.Platform) machinecheck.Machine { return m }
}

func TestCheckCompare(t *testing.T) {
	t.Parallel()
	const differs = "[shell]\ndefault = \"zsh\"\n\n[tools]\ngit = \"latest\"\nnode = \"22.4\"\nripgrep = \"latest\"\n\n" +
		"[tools.redis]\nservice = true\n"
	tests := []struct {
		name       string
		platform   platform.Platform
		machine    fakeMachine
		content    string // after the [valise] section, from line 4
		wantCode   int
		wantStdout []string
		wantStderr []string
	}{
		{
			name:     "differs",
			platform: trixieSystemd,
			machine: fakeMachine{
				installed: map[plan.Query]string{{Name: "nodejs-22"}: "22.2.0-1nodesource1", {Name: "redis-server"}: "5:8.0.2-3"},
				paths:     map[string]string{"rg": "/usr/local/bin/rg", "git": "/opt/git/bin/git"},
				services:  map[string]machinecheck.ServiceState{"redis-server": {Enabled: true, Detail: "enabled, inactive"}},
			},
			content:  differs,
			wantCode: ExitMachineDiffers,
			wantStdout: []string{
				"{file} is valid",
				"",
				"Tools:",
				"  git      missing (package git)",
				"  node     different version: requested 22.4, installed 22.2.0-1nodesource1",
				"  redis    ok (5:8.0.2-3)",
				"  ripgrep  not managed (package ripgrep is not installed; rg found at /usr/local/bin/rg)",
				"",
				"Services:",
				"  redis  not running (redis-server: enabled, inactive)",
				"",
				"Not compared yet: shell. This version of check only compares tools, services and mise tools.",
				"",
				"This machine differs from the file: 2 tools, 1 service.",
			},
			wantStderr: []string{
				"warning: tools.ripgrep: package ripgrep is not installed, but rg was found at /usr/local/bin/rg",
			},
		},
		{
			name:     "only a service differs",
			platform: trixieSystemd,
			machine: fakeMachine{
				installed: map[plan.Query]string{{Name: "redis-server"}: "5:8.0.2-3"},
				services:  map[string]machinecheck.ServiceState{"redis-server": {Detail: "disabled, inactive"}},
			},
			content:  "[tools.redis]\nservice = true\n",
			wantCode: ExitMachineDiffers,
			wantStdout: []string{
				"{file} is valid",
				"",
				"Tools:",
				"  redis  ok (5:8.0.2-3)",
				"",
				"Services:",
				"  redis  not enabled, not running (redis-server: disabled, inactive)",
				"",
				"This machine differs from the file: 1 service.",
			},
		},
		{
			name:     "matches, with a tool not managed",
			platform: trixieSystemd,
			machine: fakeMachine{
				installed: map[plan.Query]string{{Name: "git"}: "1:2.47.3-0+deb13u1\x1b[2J"},
				paths:     map[string]string{"rg": "/home/u/.cargo/bin/rg\x1b[31m"},
			},
			content:  "[tools]\ngit = \"latest\"\nripgrep = \"latest\"\n",
			wantCode: ExitOK,
			wantStdout: []string{
				"{file} is valid",
				"",
				"Tools:",
				`  git      ok (1:2.47.3-0+deb13u1\x1b[2J)`,
				`  ripgrep  not managed (package ripgrep is not installed; rg found at /home/u/.cargo/bin/rg\x1b[31m)`,
				"",
				"This machine matches the file.",
			},
			wantStderr: []string{
				`warning: tools.ripgrep: package ripgrep is not installed, but rg was found at /home/u/.cargo/bin/rg\x1b[31m`,
			},
		},
		{
			name:     "no systemd",
			platform: debianTrixie,
			machine: fakeMachine{
				installed:  map[plan.Query]string{{Name: "redis-server"}: "5:8.0.2-3"},
				serviceErr: errors.New("must not be asked"),
			},
			content:  "[tools.redis]\nservice = true\n",
			wantCode: ExitOK,
			wantStdout: []string{
				"{file} is valid",
				"",
				"Tools:",
				"  redis  ok (5:8.0.2-3)",
				"",
				"This machine matches the file.",
			},
			wantStderr: []string{"warning: systemd is not running, so services are not compared: redis"},
		},
		{
			name:     "packages cannot be read",
			platform: trixieSystemd,
			machine: fakeMachine{
				err:      errors.New("dpkg-query not found"),
				paths:    map[string]string{"rg": "/usr/bin/rg"},
				services: map[string]machinecheck.ServiceState{"redis-server": {Enabled: true, Running: true, Detail: "enabled, active"}},
			},
			content:  "[tools]\nripgrep = \"latest\"\n\n[tools.redis]\nservice = true\n",
			wantCode: ExitError,
			wantStdout: []string{
				"{file} is valid",
				"",
				"Tools:",
				"  redis    not checked (see the error)",
				"  ripgrep  not checked (see the error)",
				"",
				"Services:",
				"  redis  ok (redis-server: enabled, active)",
				"",
				"Could not compare everything; see the errors.",
			},
			wantStderr: []string{"error: tools: could not read the installed packages: dpkg-query not found"},
		},
		{
			name:     "packages cannot be read and a service differs",
			platform: trixieSystemd,
			machine: fakeMachine{
				err:      errors.New("dpkg-query not found"),
				services: map[string]machinecheck.ServiceState{"redis-server": {Enabled: true, Detail: "enabled, failed"}},
			},
			content:  "[tools.redis]\nservice = true\n",
			wantCode: ExitError,
			wantStdout: []string{
				"{file} is valid",
				"",
				"Tools:",
				"  redis  not checked (see the error)",
				"",
				"Services:",
				"  redis  not running (redis-server: enabled, failed)",
				"",
				"This machine differs from the file: 1 service.",
				"Could not compare everything; see the errors.",
			},
			wantStderr: []string{"error: tools: could not read the installed packages: dpkg-query not found"},
		},
		{
			name:     "a service cannot be read",
			platform: trixieSystemd,
			machine: fakeMachine{
				installed:  map[plan.Query]string{},
				serviceErr: errors.New("systemctl not found"),
			},
			content:  "[tools.redis]\nservice = true\n",
			wantCode: ExitError,
			wantStdout: []string{
				"{file} is valid",
				"",
				"Tools:",
				"  redis  missing (package redis-server)",
				"",
				"Services:",
				"  redis  not checked (see the error)",
				"",
				"This machine differs from the file: 1 tool.",
				"Could not compare everything; see the errors.",
			},
			wantStderr: []string{"error: tools.redis.service: could not read the state of redis-server: systemctl not found"},
		},
		{
			name:     "macOS",
			platform: macOS,
			machine: fakeMachine{
				installed: map[plan.Query]string{{Name: "redis"}: "8.0.2_1"},
				services:  map[string]machinecheck.ServiceState{"redis": {Enabled: true, Running: true, Detail: "status started"}},
			},
			content:  "[tools]\nnode = \"22\"\nbuild-essential = \"system\"\n\n[tools.redis]\nservice = true\n",
			wantCode: ExitMachineDiffers,
			wantStdout: []string{
				"{file} is valid (1 warning)",
				"",
				"Tools:",
				"  build-essential  not available on this machine (see the warning)",
				"  node             missing (formula node@22)",
				"  redis            ok (8.0.2_1)",
				"",
				"Services:",
				"  redis  ok (redis: status started)",
				"",
				"This machine differs from the file: 1 tool.",
			},
			wantStderr: []string{
				"warning: {file}:6:1: tools.build-essential: build-essential is not available with brew on this platform",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n\n"+tt.content)
			deps := dependencies{catalog: fakeCatalog, platform: fixedPlatform(tt.platform), machine: machineOf(tt.machine)}
			r := runWith(t, deps, "check", "-f", path)
			if r.code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", r.code, tt.wantCode)
			}
			if want := lines(tt.wantStdout, path); r.stdout != want {
				t.Errorf("stdout:\n%s\nwant:\n%s", r.stdout, want)
			}
			if want := lines(tt.wantStderr, path); r.stderr != want {
				t.Errorf("stderr:\n%s\nwant:\n%s", r.stderr, want)
			}
			if strings.ContainsRune(r.stdout+r.stderr, '\x1b') {
				t.Errorf("output contains a raw ESC: %q", r.stdout+r.stderr)
			}
		})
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

// TestCheckNative compares Fedora and Arch machines with the embedded
// catalog: versions of rpm and pacman, with epoch and release, match a
// numeric version, and services are systemd units.
func TestCheckNative(t *testing.T) {
	t.Parallel()
	const content = "[valise]\nschema = 1\n\n[tools]\nnode = \"lts\"\ngo = \"latest\"\n\n[tools.nginx]\nservice = true\n"
	tests := []struct {
		name       string
		platform   platform.Platform
		installed  map[plan.Query]string
		wantCode   int
		wantStdout []string
		wantStderr []string
	}{
		{
			name:     "fedora matches",
			platform: fedora45,
			installed: map[plan.Query]string{
				{Name: "nodejs26-bin"}: "1:26.3.1-5.fc45", {Name: "golang"}: "1.27.4-2.fc45", {Name: "nginx"}: "2:1.30.8-2.fc45",
			},
			wantCode: ExitOK,
			wantStdout: []string{
				"{file} is valid",
				"",
				"Tools:",
				"  go     ok (1.27.4-2.fc45)",
				"  nginx  ok (2:1.30.8-2.fc45)",
				"  node   ok (1:26.3.1-5.fc45)",
				"",
				"Services:",
				"  nginx  ok (nginx: enabled, active)",
				"",
				"This machine matches the file.",
			},
		},
		{
			name:     "arch without systemd, another major",
			platform: archWSL,
			installed: map[plan.Query]string{
				{Name: "nodejs"}: "1:27.0.0-1", {Name: "nginx"}: "1.30.8-1",
			},
			wantCode: ExitMachineDiffers,
			wantStdout: []string{
				"{file} is valid",
				"",
				"Tools:",
				"  go     missing (package go)",
				"  nginx  ok (1.30.8-1)",
				"  node   different version: requested lts (26), installed 1:27.0.0-1",
				"",
				"This machine differs from the file: 2 tools.",
			},
			wantStderr: []string{"warning: systemd is not running, so services are not compared: nginx"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, "valise.toml", content)
			machine := fakeMachine{
				installed: tt.installed,
				services:  map[string]machinecheck.ServiceState{"nginx": {Enabled: true, Running: true, Detail: "enabled, active"}},
			}
			r := runWith(t, dependencies{catalog: loadCatalog, platform: fixedPlatform(tt.platform), machine: machineOf(machine)},
				"check", "-f", path)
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
