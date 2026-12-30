package pkgquery

import (
	"errors"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/valise-dev/valise-cli/internal/machinecheck"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
)

const dpkgCmd = "/usr/bin/dpkg-query -W --showformat=${Package}\t${Status}\t${Version}\n --"

func TestDPKGInstalled(t *testing.T) {
	t.Parallel()
	var calls []call
	r := fakeRunner{
		// dpkg-query in PATH is never used.
		onPath:   map[string]string{"dpkg-query": "/home/u/bin/dpkg-query"},
		inSystem: map[string]string{"dpkg-query": "/usr/bin/dpkg-query"},
		replies: map[string]reply{
			// dpkg-query prints the packages it knows and exits with 1 for
			// the others.
			dpkgCmd + " git libc6 nodejs nope postgresql-16 ripgrep tmux": {
				out: "git\tinstall ok installed\t1:2.47.3-0+deb13u1\n" +
					"libc6\tinstall ok installed\t2.41-12\n" +
					"libc6\tdeinstall ok config-files\t2.40-1\n" +
					"nodejs\thold ok installed\t20.19.2+dfsg-1\n" +
					"postgresql-16\tdeinstall ok config-files\t16.2-1\n" +
					"ripgrep\tunknown ok not-installed\t\n" +
					"tmux\tinstall reinstreq half-installed\t3.5a-3\n",
				exit:   true,
				stderr: "dpkg-query: no packages found matching nope\n",
			},
		},
		calls: &calls,
	}
	queries := []plan.Query{{Name: "git"}, {Name: "nodejs"}, {Name: "postgresql-16"}, {Name: "ripgrep"},
		{Name: "nope"}, {Name: "libc6"}, {Name: "tmux"}, {Name: "git"}}
	got, err := DPKG{Runner: r}.Installed(queries)
	if err != nil {
		t.Fatalf("Installed error: %v", err)
	}
	want := map[plan.Query]string{
		{Name: "git"}:    "1:2.47.3-0+deb13u1",
		{Name: "libc6"}:  "2.41-12",
		{Name: "nodejs"}: "20.19.2+dfsg-1",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Installed =\n%+v\nwant\n%+v", got, want)
	}
	if len(calls) != 1 || !slices.Equal(calls[0].opts.Env, []string{"LC_ALL=C"}) || calls[0].opts.Timeout != 10*time.Second {
		t.Errorf("calls = %+v, want one run with LC_ALL=C and 10s", calls)
	}
}

func TestDPKGInstalledFails(t *testing.T) {
	t.Parallel()
	inSystem := map[string]string{"dpkg-query": "/usr/bin/dpkg-query"}
	cmd := dpkgCmd + " git"
	tests := []struct {
		name    string
		runner  fakeRunner
		queries []plan.Query
		wantErr string
	}{
		{"dpkg-query only in PATH", fakeRunner{onPath: map[string]string{"dpkg-query": "/home/u/bin/dpkg-query"}}, []plan.Query{{Name: "git"}},
			"dpkg-query not found: dpkg-query is not in /usr/sbin, /usr/bin, /sbin, /bin"},
		{"option-like name", fakeRunner{inSystem: inSystem}, []plan.Query{{Name: "--admindir=/tmp"}},
			`invalid package name "--admindir=/tmp"`},
		{"pattern name", fakeRunner{inSystem: inSystem}, []plan.Query{{Name: "git*"}},
			`invalid package name "git*"`},
		{"other dpkg-query error", fakeRunner{inSystem: inSystem, replies: map[string]reply{
			cmd: {exit: true, stderr: "dpkg-query: error: parsing file '/var/lib/dpkg/status'\n"}}},
			[]plan.Query{{Name: "git"}},
			"<nil>: dpkg-query: error: parsing file '/var/lib/dpkg/status'"},
		{"unknown package and another error", fakeRunner{inSystem: inSystem, replies: map[string]reply{
			cmd: {exit: true, stderr: "dpkg-query: no packages found matching git\ndpkg-query: error: broken\n"}}},
			[]plan.Query{{Name: "git"}},
			"<nil>: dpkg-query: no packages found matching git"},
		{"exit without stderr", fakeRunner{inSystem: inSystem, replies: map[string]reply{cmd: {exit: true}}},
			[]plan.Query{{Name: "git"}}, "<nil>"},
		{"unexpected output", fakeRunner{inSystem: inSystem, replies: map[string]reply{cmd: {out: "git install ok installed 2.47\n"}}},
			[]plan.Query{{Name: "git"}}, `unexpected output from dpkg-query: "git install ok installed 2.47"`},
		{"short status", fakeRunner{inSystem: inSystem, replies: map[string]reply{cmd: {out: "git\tinstalled\t2.47\n"}}},
			[]plan.Query{{Name: "git"}}, `unexpected output from dpkg-query: "git\tinstalled\t2.47"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := DPKG{Runner: tt.runner}.Installed(tt.queries)
			if err == nil || err.Error() != tt.wantErr {
				t.Errorf("error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestDPKGNothingToQuery(t *testing.T) {
	t.Parallel()
	got, err := DPKG{Runner: fakeRunner{}}.Installed(nil)
	if err != nil || len(got) != 0 {
		t.Errorf("Installed(nil) = %v, %v; want nothing", got, err)
	}
}

const (
	brewListCmd     = brewPath + " list --versions --formula"
	brewListCaskCmd = brewPath + " list --versions --cask"
)

func TestBrewInstalled(t *testing.T) {
	t.Parallel()
	var calls []call
	r := fakeRunner{calls: &calls, replies: map[string]reply{
		// brew list prints the installed ones and exits with an error,
		// printing nothing, for the others.
		brewListCmd + " git node@26 postgresql@16 wget": {
			out: "git 2.50.1 2.51.0\nwget 1.25.0\n", exit: true,
		},
		// node@26 is an alias of node: alone, brew lists it under its
		// canonical name.
		brewListCmd + " node@26":       {out: "node 26.0.0_1\n"},
		brewListCmd + " postgresql@16": {exit: true},
		brewListCaskCmd + " docker-desktop visual-studio-code": {
			out: "docker-desktop 4.36.0,175267\n", exit: true,
			stderr: "Error: Cask 'visual-studio-code' is not installed.\n",
		},
		brewListCaskCmd + " visual-studio-code": {exit: true, stderr: "Error: Cask 'visual-studio-code' is not installed.\n"},
	}}
	queries := []plan.Query{{Name: "git"}, {Name: "node@26"}, {Name: "postgresql@16"}, {Name: "wget"},
		{Name: "docker-desktop", Cask: true}, {Name: "visual-studio-code", Cask: true}}
	got, err := Brew{Runner: r, Path: brewPath}.Installed(queries)
	if err != nil {
		t.Fatalf("Installed error: %v", err)
	}
	want := map[plan.Query]string{
		{Name: "git"}:                        "2.51.0",
		{Name: "node@26"}:                    "26.0.0_1",
		{Name: "wget"}:                       "1.25.0",
		{Name: "docker-desktop", Cask: true}: "4.36.0,175267",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Installed =\n%+v\nwant\n%+v", got, want)
	}
	var runs []string
	for _, c := range calls {
		runs = append(runs, strings.Join(c.argv, " "))
		if !slices.Contains(c.opts.Env, "HOMEBREW_NO_AUTO_UPDATE=1") || c.opts.Timeout != 30*time.Second {
			t.Errorf("options of %q = %+v, want auto-update off and 30s", c.argv, c.opts)
		}
	}
	wantRuns := []string{
		brewListCmd + " git node@26 postgresql@16 wget", brewListCmd + " node@26", brewListCmd + " postgresql@16",
		brewListCaskCmd + " docker-desktop visual-studio-code", brewListCaskCmd + " visual-studio-code",
	}
	if !slices.Equal(runs, wantRuns) {
		t.Errorf("runs =\n%q\nwant\n%q", runs, wantRuns)
	}
}

func TestBrewInstalledNotInstalled(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		reply reply
	}{
		{"silent error", reply{exit: true}},
		{"no such keg", reply{exit: true, stderr: "Error: No such keg: /opt/homebrew/Cellar/nope\n"}},
		{"unknown formula", reply{exit: true, stderr: "Error: No available formula with the name \"nope\".\n"}},
		// An empty Homebrew cache: brew downloads its index first.
		{"index downloaded", reply{exit: true, stderr: "==> Downloading Homebrew API data\n✔︎ JSON API packages.arm64_tahoe.jws.json\n"}},
		{"index downloaded and no such keg", reply{exit: true, stderr: "==> Downloading Homebrew API data\n✔︎ JSON API packages.arm64_tahoe.jws.json\nError: No such keg: /opt/homebrew/Cellar/nope\n"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := fakeRunner{replies: map[string]reply{brewListCmd + " nope": tt.reply}}
			got, err := Brew{Runner: r, Path: brewPath}.Installed([]plan.Query{{Name: "nope"}})
			if err != nil || len(got) != 0 {
				t.Errorf("Installed = %v, %v; want nothing and no error", got, err)
			}
		})
	}
}

func TestBrewInstalledFails(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		queries []plan.Query
		replies map[string]reply
		wantErr string
	}{
		{"other brew error", []plan.Query{{Name: "git"}},
			map[string]reply{brewListCmd + " git": {exit: true, stderr: "Error: Permission denied @ rb_sysopen\n"}},
			"<nil>: Error: Permission denied @ rb_sysopen"},
		{"index downloaded and another error", []plan.Query{{Name: "git"}},
			map[string]reply{brewListCmd + " git": {exit: true, stderr: "==> Downloading Homebrew API data\n✔︎ JSON API packages.arm64_tahoe.jws.json\nError: Permission denied @ rb_sysopen\n"}},
			"<nil>: Error: Permission denied @ rb_sysopen"},
		{"index download failed", []plan.Query{{Name: "git"}},
			map[string]reply{brewListCmd + " git": {exit: true, stderr: "==> Downloading Homebrew API data\n✘ JSON API packages.arm64_tahoe.jws.json\n"}},
			"<nil>: ✘ JSON API packages.arm64_tahoe.jws.json"},
		{"not installed and another error", []plan.Query{{Name: "git"}, {Name: "nope"}},
			map[string]reply{brewListCmd + " git nope": {exit: true, stderr: "Error: No such keg: /x/nope\nError: Permission denied\n"}},
			"<nil>: Error: No such keg: /x/nope"},
		{"timeout", []plan.Query{{Name: "git"}},
			map[string]reply{brewListCmd + " git": {err: errors.New("run " + brewPath + ": timed out after 30s")}},
			"run " + brewPath + ": timed out after 30s"},
		{"unexpected output", []plan.Query{{Name: "git"}},
			map[string]reply{brewListCmd + " git": {out: "git\n"}},
			`unexpected output from brew list: "git"`},
		{"several entries for one name", []plan.Query{{Name: "git"}},
			map[string]reply{brewListCmd + " git": {out: "git 2.51.0\ngit-lfs 3.6.0\n"}},
			"unexpected output from brew list: 2 entries for git"},
		{"option-like name", []plan.Query{{Name: "-v"}}, nil, `invalid package name "-v"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := Brew{Runner: fakeRunner{replies: tt.replies}, Path: brewPath}.Installed(tt.queries)
			if err == nil || err.Error() != tt.wantErr {
				t.Errorf("error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

// TestBrewInstalledKilled checks that a brew killed while it downloads its
// index does not count as an answer.
func TestBrewInstalledKilled(t *testing.T) {
	t.Parallel()
	_, err := exec.Command("sh", "-c", "kill -9 $$").Output()
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		t.Fatalf("error = %v, want an *exec.ExitError", err)
	}
	exitErr.Stderr = []byte("==> Downloading Homebrew API data\n")
	r := fakeRunner{replies: map[string]reply{brewListCmd + " git": {err: exitErr}}}
	got, err := Brew{Runner: r, Path: brewPath}.Installed([]plan.Query{{Name: "git"}})
	if err == nil {
		t.Errorf("Installed = %v and no error, want an error", got)
	}
}

func TestSystemdService(t *testing.T) {
	t.Parallel()
	inSystem := map[string]string{"systemctl": "/usr/bin/systemctl"}
	enabled, active := "/usr/bin/systemctl is-enabled -- postgresql", "/usr/bin/systemctl is-active -- postgresql"
	tests := []struct {
		name    string
		replies map[string]reply
		want    machinecheck.ServiceState
	}{
		{"enabled and active", map[string]reply{enabled: {out: "enabled\n"}, active: {out: "active\n"}},
			machinecheck.ServiceState{Enabled: true, Running: true, Detail: "enabled, active"}},
		// is-enabled and is-active exit with an error for every other answer.
		{"disabled and inactive", map[string]reply{enabled: {out: "disabled\n", exit: true}, active: {out: "inactive\n", exit: true}},
			machinecheck.ServiceState{Detail: "disabled, inactive"}},
		{"enabled and failed", map[string]reply{enabled: {out: "enabled\n"}, active: {out: "failed\n", exit: true}},
			machinecheck.ServiceState{Enabled: true, Detail: "enabled, failed"}},
		{"static", map[string]reply{enabled: {out: "static\n"}, active: {out: "active\n"}},
			machinecheck.ServiceState{Enabled: true, Running: true, Detail: "static, active"}},
		{"masked", map[string]reply{enabled: {out: "masked\n", exit: true}, active: {out: "inactive\n", exit: true}},
			machinecheck.ServiceState{Detail: "masked, inactive"}},
		{"unknown unit, newer systemd", map[string]reply{enabled: {out: "not-found\n", exit: true}, active: {out: "inactive\n", exit: true}},
			machinecheck.ServiceState{Detail: "not-found, inactive"}},
		{"unknown unit, older systemd", map[string]reply{
			enabled: {exit: true, stderr: "Failed to get unit file state for postgresql.service: No such file or directory\n"},
			active:  {out: "inactive\n", exit: true}},
			machinecheck.ServiceState{Detail: "not-found, inactive"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var calls []call
			got, err := Systemd{Runner: fakeRunner{inSystem: inSystem, replies: tt.replies, calls: &calls}}.Service("postgresql")
			if err != nil || got != tt.want {
				t.Errorf("Service = %+v, %v; want %+v", got, err, tt.want)
			}
			for _, c := range calls {
				if !slices.Contains(c.opts.Env, "LC_ALL=C") || c.opts.Timeout != 10*time.Second {
					t.Errorf("options of %q = %+v, want LC_ALL=C and 10s", c.argv, c.opts)
				}
			}
		})
	}
}

func TestSystemdServiceFails(t *testing.T) {
	t.Parallel()
	inSystem := map[string]string{"systemctl": "/usr/bin/systemctl"}
	enabled := "/usr/bin/systemctl is-enabled -- postgresql"
	tests := []struct {
		name    string
		runner  fakeRunner
		unit    string
		wantErr string
	}{
		{"systemctl only in PATH", fakeRunner{onPath: map[string]string{"systemctl": "/home/u/bin/systemctl"}}, "postgresql",
			"systemctl not found: systemctl is not in /usr/sbin, /usr/bin, /sbin, /bin"},
		{"option-like unit", fakeRunner{inSystem: inSystem}, "--root=/x", `invalid service name "--root=/x"`},
		{"unit with a space", fakeRunner{inSystem: inSystem}, "a b", `invalid service name "a b"`},
		{"unit pattern", fakeRunner{inSystem: inSystem}, "postgres*", `invalid service name "postgres*"`},
		{"unit with brackets", fakeRunner{inSystem: inSystem}, "redis[12]", `invalid service name "redis[12]"`},
		{"unit with a question mark", fakeRunner{inSystem: inSystem}, "redis?", `invalid service name "redis?"`},
		{"unit with a backslash", fakeRunner{inSystem: inSystem}, `redis\x2d`, `invalid service name "redis\\x2d"`},
		{"no bus", fakeRunner{inSystem: inSystem, replies: map[string]reply{
			enabled: {exit: true, stderr: "Failed to connect to bus: Host is down\n"}}}, "postgresql",
			"systemctl is-enabled postgresql: <nil>: Failed to connect to bus: Host is down"},
		{"timeout", fakeRunner{inSystem: inSystem, replies: map[string]reply{
			enabled: {err: errors.New("run /usr/bin/systemctl: timed out after 10s")}}}, "postgresql",
			"systemctl is-enabled postgresql: run /usr/bin/systemctl: timed out after 10s"},
		{"unexpected output", fakeRunner{inSystem: inSystem, replies: map[string]reply{
			enabled: {out: "Enabled!\n"}}}, "postgresql",
			`unexpected output from systemctl is-enabled postgresql: "Enabled!"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := Systemd{Runner: tt.runner}.Service(tt.unit)
			if err == nil || err.Error() != tt.wantErr {
				t.Errorf("error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestBrewServicesService(t *testing.T) {
	t.Parallel()
	cmd := brewPath + " services info --json postgresql@16"
	tests := []struct {
		name    string
		reply   reply
		want    machinecheck.ServiceState
		wantErr string
	}{
		{"started", reply{out: `[{"name":"postgresql@16","running":true,"loaded":true,"registered":true,"status":"started"}]`},
			machinecheck.ServiceState{Enabled: true, Running: true, Detail: "status started"}, ""},
		{"run without registering", reply{out: `[{"name":"postgresql@16","running":true,"loaded":true,"registered":false,"status":"started"}]`},
			machinecheck.ServiceState{Running: true, Detail: "status started"}, ""},
		{"stopped", reply{out: `[{"name":"postgresql@16","running":false,"loaded":false,"registered":false,"status":"none"}]`},
			machinecheck.ServiceState{Detail: "status none"}, ""},
		{"older brew without registered", reply{out: `[{"name":"postgresql@16","running":false,"loaded":true,"status":"error"}]`},
			machinecheck.ServiceState{Enabled: true, Detail: "status error"}, ""},
		{"formula not installed", reply{exit: true, stderr: "Error: No available formula with the name \"postgresql@16\".\n"},
			machinecheck.ServiceState{Detail: "not installed"}, ""},
		{"other failure", reply{exit: true, stderr: "Error: Permission denied\n"},
			machinecheck.ServiceState{}, "brew services info postgresql@16: <nil>: Error: Permission denied"},
		{"other failure after downloading the index", reply{exit: true, stderr: "==> Downloading Homebrew API data\nError: Permission denied\n"},
			machinecheck.ServiceState{}, "brew services info postgresql@16: <nil>: Error: Permission denied"},
		{"not JSON", reply{out: "postgresql@16 started"},
			machinecheck.ServiceState{}, "unexpected output from brew services info: invalid character 'p' looking for beginning of value"},
		{"no service", reply{out: `[]`},
			machinecheck.ServiceState{}, "unexpected output from brew services info: 0 services for postgresql@16"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var calls []call
			r := fakeRunner{replies: map[string]reply{cmd: tt.reply}, calls: &calls}
			got, err := BrewServices{Runner: r, Path: brewPath}.Service("postgresql@16")
			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			if got != tt.want || gotErr != tt.wantErr {
				t.Errorf("Service = %+v, %q; want %+v, %q", got, gotErr, tt.want, tt.wantErr)
			}
			if len(calls) != 1 || !slices.Contains(calls[0].opts.Env, "HOMEBREW_NO_AUTO_UPDATE=1") {
				t.Errorf("calls = %+v, want one run with auto-update off", calls)
			}
		})
	}
	if _, err := (BrewServices{Runner: fakeRunner{}, Path: brewPath}).Service("-x"); err == nil {
		t.Error("Service(-x) error = nil, want an invalid name")
	}
}

// onPlatform is an arm64 Linux platform with the package manager pm.
func onPlatform(pm platform.PackageManager) platform.Platform {
	return platform.Platform{OS: platform.OSLinux, Arch: "arm64", PackageManager: pm}
}

func TestMachineFor(t *testing.T) {
	t.Parallel()
	r := fakeRunner{onPath: map[string]string{"rg": "/usr/bin/rg"}}
	apt := MachineFor(r, onPlatform(platform.PackageManager{Name: platform.ManagerAPT, Path: "/usr/bin/apt-get"})).(machine)
	if _, ok := apt.packages.(DPKG); !ok {
		t.Errorf("apt packages = %T, want DPKG", apt.packages)
	}
	if _, ok := apt.services.(Systemd); !ok {
		t.Errorf("apt services = %T, want Systemd", apt.services)
	}
	brew := MachineFor(r, onPlatform(platform.PackageManager{Name: platform.ManagerBrew, Path: brewPath})).(machine)
	if b, ok := brew.packages.(Brew); !ok || b.Path != brewPath {
		t.Errorf("brew packages = %+v, want Brew at %s", brew.packages, brewPath)
	}
	if s, ok := brew.services.(BrewServices); !ok || s.Path != brewPath {
		t.Errorf("brew services = %+v, want BrewServices at %s", brew.services, brewPath)
	}
	dnf := MachineFor(r, onPlatform(platform.PackageManager{Name: platform.ManagerDNF, Path: "/usr/bin/dnf"})).(machine)
	if p, ok := dnf.packages.(RPM); !ok || p.Arch != "aarch64" {
		t.Errorf("dnf packages = %+v, want RPM for aarch64", dnf.packages)
	}
	if _, ok := dnf.services.(Systemd); !ok {
		t.Errorf("dnf services = %T, want Systemd", dnf.services)
	}
	pacman := MachineFor(r, onPlatform(platform.PackageManager{Name: platform.ManagerPacman, Path: "/usr/bin/pacman"})).(machine)
	if _, ok := pacman.packages.(Pacman); !ok {
		t.Errorf("pacman packages = %T, want Pacman", pacman.packages)
	}
	if _, ok := pacman.services.(Systemd); !ok {
		t.Errorf("pacman services = %T, want Systemd", pacman.services)
	}
	zypper := MachineFor(r, onPlatform(platform.PackageManager{Name: platform.ManagerZypper}))
	if _, err := zypper.Installed([]plan.Query{{Name: "git"}}); err == nil {
		t.Error("zypper Installed error = nil, want an error")
	}
	if _, err := zypper.Service("nginx"); err == nil {
		t.Error("zypper Service error = nil, want an error")
	}
	if p, err := apt.LookPath("rg"); err != nil || p != "/usr/bin/rg" {
		t.Errorf("LookPath(rg) = %q, %v; want /usr/bin/rg", p, err)
	}
	for _, name := range []string{"", "-rg", "./rg", "/usr/bin/rg", "r g"} {
		if _, err := apt.LookPath(name); err == nil || !strings.Contains(err.Error(), "invalid command name") {
			t.Errorf("LookPath(%q) error = %v, want an invalid name", name, err)
		}
	}
}

// TestDPKGRealMachine queries dpkg-query on the machine running the tests,
// when it has one: an unknown package must not fail the query.
func TestDPKGRealMachine(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("dpkg-query"); err != nil {
		t.Skip("dpkg-query not available")
	}
	got, err := DPKG{Runner: platform.OSSystem{}}.Installed([]plan.Query{{Name: "valise-no-such-package"}, {Name: "dpkg"}})
	if err != nil {
		t.Fatalf("Installed error: %v", err)
	}
	if _, ok := got[plan.Query{Name: "valise-no-such-package"}]; ok || got[plan.Query{Name: "dpkg"}] == "" {
		t.Errorf("Installed = %+v, want dpkg and not the unknown package", got)
	}
}

// TestSystemdRealMachine asks systemctl on the machine running the tests,
// when it runs systemd, about a unit that does not exist.
func TestSystemdRealMachine(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("systemctl"); err != nil {
		t.Skip("systemctl not available")
	}
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		t.Skip("systemd is not running")
	}
	got, err := Systemd{Runner: platform.OSSystem{}}.Service("valise-no-such-unit.service")
	if err != nil {
		t.Fatalf("Service error: %v", err)
	}
	if got.Enabled || got.Running {
		t.Errorf("Service = %+v, want neither enabled nor running", got)
	}
}
