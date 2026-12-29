package cli

import (
	"errors"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/valise-dev/valise-cli/internal/machinecheck"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// chosenNames are the packages chosen by the user, or an error.
type chosenNames struct {
	names []string
	err   error
}

func (c chosenNames) Chosen() (map[plan.Query]bool, error) {
	out := map[plan.Query]bool{}
	for _, n := range c.names {
		out[plan.Query{Name: n}] = true
	}
	return out, c.err
}

func chosenOf(c chosenNames) func(platform.Platform) machinecheck.ChosenReader {
	return func(platform.Platform) machinecheck.ChosenReader { return c }
}

// presentManifest has a plain tool, one from a repository, one with a
// service and the tools of mise.
const presentManifest = `[valise]
schema = 1

[tools]
git = "latest"
node = "lts"

[tools.redis]
service = true

[mise]
tools = { jq = "1.7" }
`

// presentMachine has everything presentManifest asks for.
func presentMachine() fakeMachine {
	return fakeMachine{
		installed: map[plan.Query]string{
			{Name: "git"}: "1:2.47.3-0+deb13u1", {Name: "nodejs"}: "26.1.0-1nodesource1", {Name: "redis-server"}: "5:8.0.2-3",
		},
		services: map[string]machinecheck.ServiceState{"redis-server": {Enabled: true, Running: true}},
	}
}

func presentMiseHome() fstest.MapFS {
	return fstest.MapFS{
		"home/jane/.config/mise/config.toml":               &fstest.MapFile{Data: []byte("[tools]\njq = \"1.7\"\n")},
		"home/jane/.local/share/mise/installs/jq/1.7.1":    &fstest.MapFile{Mode: fs.ModeDir | 0o755},
		"home/jane/elsewhere/mise/config.toml":             &fstest.MapFile{Data: []byte("[tools]\n")},
		"home/jane/elsewhere/mise-data/installs/go/1.27.0": &fstest.MapFile{Mode: fs.ModeDir | 0o755},
	}
}

func presentDeps(t *testing.T, m fakeMachine, chosen chosenNames, runner *fakeRunner) dependencies {
	t.Helper()
	rc := "# >>> valise >>>\n# Written by valise unpack; this block is replaced on each unpack.\n" + miseBashLine + "\n# <<< valise <<<\n"
	files := newUserFiles(map[string]userNode{"/home/jane/.bashrc": {mode: 0o644, data: rc}})
	d := userEnv{unpackEnv: unpackEnv{runner: runner, packages: fakePackages{offered: trixiePackages}}, files: files}.deps()
	getenv := d.getenv
	d.getenv = func(key string) string {
		// What check reads; the mise that unpack runs gets none of them.
		switch key {
		case "MISE_CONFIG_DIR":
			return "/home/jane/elsewhere/mise"
		case "MISE_DATA_DIR":
			return "/home/jane/elsewhere/mise-data"
		}
		return getenv(key)
	}
	d.machine, d.chosen, d.userFiles = machineOf(m), chosenOf(chosen), presentMiseHome()
	return d
}

// presentOutput is what plan and unpack show of presentManifest when
// presentMachine has everything, before their last line.
const presentOutput = `Plan for Debian GNU/Linux 13 (trixie), apt, systemd

Nothing to change.

Already installed, left as they are:
  git    1:2.47.3-0+deb13u1
  node   26.1.0-1nodesource1
  redis  5:8.0.2-3
  redis  service redis-server, enabled and running
  jq     1.7.1 (mise)

The valise block of ~/.bashrc, written as your user:
  eval "$('/usr/bin/mise' activate bash)"  (activates mise, for [mise])
  The valise block of ~/.bashrc already activates mise: nothing to write.
`

func TestPlanEverythingInstalled(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", presentManifest)
	d := presentDeps(t, presentMachine(), chosenNames{names: []string{"git", "nodejs", "redis-server"}}, &fakeRunner{root: miseRootPrograms})
	r := runWith(t, d, "plan", "-f", path)
	want := presentOutput + "\nNothing was changed. 'valise unpack' has nothing to apply.\n"
	if r.code != ExitOK || r.stderr != "" || r.stdout != want {
		t.Errorf("exit code = %d; stderr:\n%s\nstdout:\n%s\nwant:\n%s", r.code, r.stderr, r.stdout, want)
	}
}

// A second unpack asks nothing and runs nothing: neither in a terminal nor
// without one, where a plan with changes needs --yes.
func TestUnpackEverythingInstalled(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", presentManifest)
	for _, interactive := range []bool{false, true} {
		for _, args := range [][]string{nil, {"--no-verify"}} {
			runner := &fakeRunner{root: miseRootPrograms}
			d := presentDeps(t, presentMachine(), chosenNames{names: []string{"git", "nodejs", "redis-server"}}, runner)
			d.interactive = func() bool { return interactive }
			r := runWith(t, d, append([]string{"unpack", "-f", path}, args...)...)
			want := presentOutput + "\nNothing was changed.\n"
			if r.code != ExitOK || r.stderr != "" || r.stdout != want {
				t.Errorf("%q: exit code = %d; stderr:\n%s\nstdout:\n%s\nwant:\n%s", args, r.code, r.stderr, r.stdout, want)
			}
			if len(runner.ran) != 0 {
				t.Errorf("%q: ran %q", args, runner.ran)
			}
		}
	}
}

// With everything installed, the hooks are still asked for on their own.
func TestUnpackEverythingInstalledHooks(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n[tools]\ngit = \"latest\"\n[hooks]\npost_unpack = [\"echo hi\"]\n")
	runner := &fakeRunner{root: miseRootPrograms}
	d := presentDeps(t, presentMachine(), chosenNames{names: []string{"git"}}, runner)
	r := runWith(t, d, "unpack", "-f", path)
	if r.code != ExitOK || len(runner.ran) != 0 {
		t.Fatalf("exit code = %d, ran %q; stderr:\n%s", r.code, runner.ran, r.stderr)
	}
	assertContains(t, "stdout", r.stdout, "\nNothing to change.\n", "\n  git  1:2.47.3-0+deb13u1\n")
	assertContains(t, "stderr", r.stderr, "warning: hooks.post_unpack: 1 hook not run")
}

// Only the mise tools that are missing are installed and counted.
func TestUnpackMisePartlyInstalled(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n[mise]\ntools = { jq = \"1.7\", yq = \"4\", \"npm:prettier\" = \"3\" }\n")
	const line = "/usr/bin/mise use --global yq@4"
	runner := &fakeRunner{root: miseRootPrograms}
	d := presentDeps(t, fakeMachine{}, chosenNames{}, runner)
	r := runWith(t, d, "unpack", "--yes", "-f", path)
	if r.code != ExitOK || len(runner.ran) != 0 {
		t.Fatalf("exit code = %d, ran %q; stderr:\n%s", r.code, runner.ran, r.stderr)
	}
	assertContains(t, "stdout", r.stdout, "\nAlready installed, left as they are:\n  jq  1.7.1 (mise)\n", "\n  "+line+"\n")
	assertContains(t, "stderr", r.stderr, "warning: mise: 1 tool not installed: standard input is not a terminal")

	r = runWith(t, d, "unpack", "--yes", "--allow-mise-install", "-f", path)
	if r.code != ExitOK || !slices.Equal(runner.ran, []string{line}) {
		t.Errorf("exit code = %d, ran %q, want only %q; stderr:\n%s", r.code, runner.ran, line, r.stderr)
	}
}

// The version comes from the package manager, the name from the file.
func TestPlanInstalledEscaped(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n[tools]\ngit = \"latest\"\n")
	m := presentMachine()
	m.installed[plan.Query{Name: "git"}] = "1\x1b[31m"
	r := runWith(t, presentDeps(t, m, chosenNames{names: []string{"git"}}, &fakeRunner{root: miseRootPrograms}), "plan", "-f", path)
	if strings.Contains(r.stdout, "\x1b") || !strings.Contains(r.stdout, "\n  git  1") {
		t.Errorf("stdout = %q", r.stdout)
	}
}

func TestPlanLeavesOutInstalled(t *testing.T) {
	t.Parallel()
	all := chosenNames{names: []string{"git", "nodejs", "redis-server"}}
	const install = "  sudo apt-get install -y --no-remove --no-install-recommends "
	tests := []struct {
		name     string
		change   func(m *fakeMachine)
		chosen   chosenNames
		platform platform.Platform
		want     []string
		not      []string
		stderr   []string
	}{
		{
			name: "another version", chosen: all,
			change: func(m *fakeMachine) { m.installed[plan.Query{Name: "nodejs"}] = "20.19.2+dfsg-1" },
			want:   []string{"  nodesource: NodeSource Node.js, for node\n", "  sudo apt-get update\n", install + "nodejs\n"},
			not:    []string{"systemctl"},
		},
		{
			name: "only a dependency", chosen: chosenNames{names: []string{"nodejs", "redis-server"}},
			want: []string{
				install + "git\n  git  1:2.47.3-0+deb13u1 (installed as a dependency; installing it marks it as chosen by you)\n",
				"\nAlready installed, left as they are:\n  node   26.1.0-1nodesource1\n",
			},
			not: []string{"Repositories to add", "apt-get update", "systemctl", "Nothing to change"},
		},
		{
			name: "stopped service", chosen: all,
			change: func(m *fakeMachine) { m.services = nil },
			want:   []string{"  sudo systemctl enable --now redis-server\n"}, not: []string{"apt-get"},
		},
		{
			name: "packages not read", chosen: all,
			change: func(m *fakeMachine) { m.installed, m.err = nil, errors.New("dpkg-query not found") },
			want:   []string{install + "git nodejs redis-server\n", "  sudo systemctl enable --now redis-server\n", "apt-get update"},
			stderr: []string{"warning: tools: could not read the installed packages, so the plan installs them all: dpkg-query not found\n"},
		},
		{
			name: "reasons not read", chosen: chosenNames{err: errors.New("apt-mark not found")},
			want:   []string{install + "git nodejs redis-server\n", "\nAlready installed, left as they are:\n  jq  1.7.1 (mise)\n"},
			not:    []string{"installed as a dependency"},
			stderr: []string{"warning: tools: could not read which packages were installed only as dependencies"},
		},
		{
			name: "service not read", chosen: all,
			change: func(m *fakeMachine) { m.serviceErr = errors.New("timed out") },
			want:   []string{"  sudo systemctl enable --now redis-server\n"}, not: []string{"apt-get"},
			stderr: []string{"warning: tools.redis.service: could not read the state of redis-server, so the plan enables it: timed out\n"},
		},
		{
			name: "without systemd no service is read", chosen: all, platform: debianTrixie,
			change: func(m *fakeMachine) { m.serviceErr = errors.New("must not be asked") },
			want:   []string{"\nNothing to change.\n"}, not: []string{"apt-get", "sudo systemctl"},
			stderr: []string{"systemd is not running, so redis-server is not enabled"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, "valise.toml", presentManifest)
			m := presentMachine()
			if tt.change != nil {
				tt.change(&m)
			}
			d := presentDeps(t, m, tt.chosen, &fakeRunner{root: miseRootPrograms})
			if tt.platform.OS != "" {
				d.platform = fixedPlatform(tt.platform)
			}
			r := runWith(t, d, "plan", "-f", path)
			if r.code != ExitOK {
				t.Fatalf("exit code = %d; stderr:\n%s", r.code, r.stderr)
			}
			assertContains(t, "stdout", r.stdout, tt.want...)
			assertContains(t, "stderr", r.stderr, tt.stderr...)
			if len(tt.stderr) == 0 && r.stderr != "" {
				t.Errorf("stderr:\n%s", r.stderr)
			}
			for _, s := range tt.not {
				if strings.Contains(r.stdout, s) {
					t.Errorf("stdout contains %q:\n%s", s, r.stdout)
				}
			}
		})
	}
}

// An installed package apt no longer offers is not an error.
func TestPlanInstalledNotOffered(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n[tools]\ngit = \"latest\"\n")
	d := presentDeps(t, presentMachine(), chosenNames{names: []string{"git"}}, &fakeRunner{root: miseRootPrograms})
	d.packages = func(platform.Platform) plan.Querier { return fakePackages{} }
	r := runWith(t, d, "plan", "-f", path)
	if r.code != ExitOK || r.stderr != "" {
		t.Errorf("exit code = %d; stderr:\n%s", r.code, r.stderr)
	}
}

// A dependency apt cannot install again does not make the plan fail:
// check of the same file exits 0.
func TestPlanDependencyNotOffered(t *testing.T) {
	t.Parallel()
	const pgVersion = "16.4-1.pgdg13+1"
	path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n[tools]\ngit = \"latest\"\n[tools.postgresql]\nversion = \"16.4\"\nservice = true\n")
	m := presentMachine()
	m.installed[plan.Query{Name: "postgresql-16"}] = pgVersion
	m.services["postgresql"] = machinecheck.ServiceState{Enabled: true, Running: true}
	const left = "; it is installed already (" + pgVersion + "), as a dependency of another package: unpack leaves it as it is " +
		"and does not mark it as chosen by you; to mark it, run 'sudo apt-mark manual postgresql-16'\n"
	for _, tt := range []struct {
		name     string
		packages plan.Querier
		stderr   string
	}{
		{
			"the pinned version is gone", fakePackages{offered: map[plan.Query][]plan.Available{
				{Name: "postgresql-16"}: {{Version: "16.9-1.pgdg13+1", Source: pgdgURI}},
			}},
			"warning: tools.postgresql.version: no 16.4 version of postgresql-16 is available; available: 16.9" + left,
		},
		{
			"no package lists", emptyLists{}, "warning: tools.postgresql: cannot look up package postgresql-16: the apt package lists are empty" + left,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runner := &fakeRunner{root: miseRootPrograms}
			d := presentDeps(t, m, chosenNames{names: []string{"git"}}, runner)
			d.packages = func(platform.Platform) plan.Querier { return tt.packages }
			for _, command := range []string{"plan", "unpack", "check"} {
				r := runWith(t, d, command, "-f", path)
				if r.code != ExitOK || len(runner.ran) != 0 {
					t.Errorf("%s: exit code = %d, ran %q; stderr:\n%s", command, r.code, runner.ran, r.stderr)
				}
				if command == "check" {
					continue
				}
				if r.stderr != tt.stderr {
					t.Errorf("%s: stderr:\n%s\nwant:\n%s", command, r.stderr, tt.stderr)
				}
				assertContains(t, "stdout", r.stdout, "\nNothing to change.\n", "\n  postgresql  "+pgVersion+"\n",
					"\n  postgresql  service postgresql, enabled and running\n")
			}
		})
	}
}

// A dependency asked with a version is never installed again unchecked, nor
// out of that version: plan and unpack leave it alone, and check of the
// same file exits 0.
func TestPlanDependencyLeftInItsVersion(t *testing.T) {
	t.Parallel()
	const (
		pgVersion   = "16.4-1.pgdg13+1"
		nodeVersion = "22.11.0-1nodesource1"
		postgresql  = "postgresql = \"16.4\"\n"
		node        = "node = \"22\"\n"
		failed      = "warning: tools: could not check packages with apt-cache: exit status 100\n"
	)
	left := func(tool, problem, version, pkg string) string {
		return "warning: tools." + tool + ": " + problem + "; it is installed already (" + version + "), as a dependency of another package: " +
			"unpack leaves it as it is and does not mark it as chosen by you; to mark it, run 'sudo apt-mark manual " + pkg + "'\n"
	}
	notChecked := left("postgresql", "it was not checked that apt offers a 16.4 version of postgresql-16", pgVersion, "postgresql-16")
	nodeNotChecked := left("node", "it was not checked that apt offers a 22 version of nodejs", nodeVersion, "nodejs")
	offers := func(version string) fakePackages {
		return fakePackages{offered: map[plan.Query][]plan.Available{{Name: "nodejs"}: {{Version: version, Source: debianURI}}}}
	}
	m := fakeMachine{installed: map[plan.Query]string{{Name: "postgresql-16"}: pgVersion, {Name: "nodejs"}: nodeVersion}}
	for _, tt := range []struct {
		name     string
		tools    string
		args     []string
		packages plan.Querier
		stderr   string
	}{
		{"minor, query fails", postgresql, nil, fakePackages{err: errors.New("exit status 100")}, failed + notChecked},
		{"minor, not verified", postgresql, []string{"--no-verify"}, fakePackages{}, notChecked},
		{"major, query fails", node, nil, fakePackages{err: errors.New("exit status 100")}, failed + nodeNotChecked},
		{"major, not verified", node, []string{"--no-verify"}, fakePackages{}, nodeNotChecked},
		{"major, a newer one offered", node, nil, offers("24.1.0-1"),
			left("node", "no 22 version of nodejs is available; available: 24", nodeVersion, "nodejs")},
		{"major, an older one offered", node, nil, offers("20.19.2-1"),
			left("node", "no 22 version of nodejs is available; available: 20", nodeVersion, "nodejs")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n[tools]\n"+tt.tools)
			runner := &fakeRunner{root: miseRootPrograms}
			d := presentDeps(t, m, chosenNames{}, runner)
			d.packages = func(platform.Platform) plan.Querier { return tt.packages }
			for _, command := range []string{"plan", "unpack"} {
				r := runWith(t, d, append([]string{command, "-f", path}, tt.args...)...)
				if r.code != ExitOK || len(runner.ran) != 0 || r.stderr != tt.stderr {
					t.Errorf("%s: exit code = %d, ran %q; stderr:\n%s\nwant:\n%s", command, r.code, runner.ran, r.stderr, tt.stderr)
				}
				assertContains(t, "stdout", r.stdout, "\nNothing to change.\n", "\nAlready installed, left as they are:\n")
			}
			if r := runWith(t, d, "check", "-f", path); r.code != ExitOK {
				t.Errorf("check: exit code = %d; stderr:\n%s", r.code, r.stderr)
			}
		})
	}
}

// The version shown next to a dependency is the installed one, and the one
// offered only when it would be installed.
func TestPlanDependencyVersions(t *testing.T) {
	t.Parallel()
	const note = " (installed as a dependency; installing it marks it as chosen by you)\n"
	for _, tt := range []struct {
		name, tool, pkg, installed, offered string
		args                                []string
		want                                string
	}{
		{"any version, older offered", `git = "latest"`, "git", "1:2.47.3-1", "1:2.40.0-1", nil, " git\n  git  1:2.47.3-1" + note},
		{"any version, newer offered", `git = "latest"`, "git", "1:2.47.3-1", "1:2.50.0-1", nil, " git\n  git  1:2.47.3-1 -> 1:2.50.0-1" + note},
		{"any version, not verified", `git = "latest"`, "git", "1:2.47.3-1", "", []string{"--no-verify"}, " git\n  git  1:2.47.3-1" + note},
		{"same major", `node = "22"`, "nodejs", "22.11.0-1", "22.12.0-1", nil, " nodejs=22.12.0-1\n  nodejs  22.11.0-1 -> 22.12.0-1" + note},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n[tools]\n"+tt.tool+"\n")
			q := plan.Query{Name: tt.pkg}
			d := presentDeps(t, fakeMachine{installed: map[plan.Query]string{q: tt.installed}}, chosenNames{}, &fakeRunner{root: miseRootPrograms})
			d.packages = func(platform.Platform) plan.Querier {
				return fakePackages{offered: map[plan.Query][]plan.Available{q: {{Version: tt.offered, Source: debianURI}}}}
			}
			r := runWith(t, d, append([]string{"plan", "-f", path}, tt.args...)...)
			if r.code != ExitOK || r.stderr != "" {
				t.Errorf("exit code = %d; stderr:\n%s", r.code, r.stderr)
			}
			assertContains(t, "stdout", r.stdout, tt.want)
		})
	}
}

// emptyLists is apt without package lists.
type emptyLists struct{ fakePackages }

func (emptyLists) IndexEmpty() bool { return true }

// A plan with one thing of each kind, checked again after the repository
// is added: the installed tool stays out of the install command, which
// gets the pinned minor and the package of the locale.
func TestUnpackPartlyInstalledWithRepository(t *testing.T) {
	t.Parallel()
	const manifest = repoManifest + "\n[env_vars]\nLANG = \"en_US.UTF-8\"\n"
	withLocales := func(offered map[plan.Query][]plan.Available) map[plan.Query][]plan.Available {
		out := maps.Clone(offered)
		out[plan.Query{Name: "locales"}] = []plan.Available{{Version: "2.41-12", Source: debianURI}}
		return out
	}
	before, after := withLocales(beforeRepo), withLocales(afterRepo)
	files := newUserFiles(nil)
	run := runRepoUnpack(t, repoCase{
		content: manifest, args: []string{"--yes"}, root: localeRootPrograms,
		// The packages, the one of the locale, and both after apt-get update.
		responses: []map[plan.Query][]plan.Available{before, before, after},
		setup: func(d *dependencies, runner *fakeRunner) {
			user := userEnv{files: files}.deps()
			d.getenv, d.userName, d.hostname, d.userMachine, d.userWriter = user.getenv, user.userName, user.hostname, files, files
			d.machine, d.chosen = machineOf(presentMachine()), chosenOf(chosenNames{names: []string{"git"}})
			d.locales = &fakeLocaleMachine{runner: runner}
			d.now = func() time.Time { return time.Date(2026, 12, 23, 10, 15, 0, 0, time.UTC) }
		},
	})
	r := run.result
	if r.code != ExitOK {
		t.Fatalf("exit code = %d; stdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
	}
	const install = "/usr/bin/sudo /usr/bin/apt-get install -y --no-remove --no-install-recommends locales postgresql-16=16.4-2.pgdg13+1"
	want := []string{
		fetchPGDGKey, "/usr/bin/sudo -n DEBIAN_FRONTEND=noninteractive /usr/bin/true",
		noPrompt(keyringDir), noPrompt(installKeyring), noPrompt(installSources), noPrompt(aptUpdate), noPrompt(install),
		localeBackupCmd, localeWriteCmd, localeRenameCmd, localeGenerateCmd, noPrompt(enablePostgres), sudoDrop,
	}
	if !slices.Equal(run.runner.ran, want) {
		t.Errorf("ran:\n%s\nwant:\n%s", strings.Join(run.runner.ran, "\n"), strings.Join(want, "\n"))
	}
	assertContains(t, "stdout", r.stdout, "\nAlready installed, left as they are:\n  git  1:2.47.3-0+deb13u1\n",
		"\nChecking the packages of the repositories added with apt-cache.\n  postgresql-16  16.4-2.pgdg13+1\n", "Plan applied.")
}

// miseByAPT finds mise once apt-get install has run.
type miseByAPT struct{ *fakeRunner }

func (r miseByAPT) LookRootProgram(name string) (string, error) {
	if name == "mise" && slices.ContainsFunc(r.ran, func(s string) bool { return strings.Contains(s, "apt-get install") }) {
		return "/usr/bin/mise", nil
	}
	return r.fakeRunner.LookRootProgram(name)
}

// The mise tools are installed, but the package mise is not: the line that
// activates it is checked again after the packages, and mise is not run.
func TestUnpackMiseToolsInstalledWithoutMise(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n[tools]\nmise = \"latest\"\n[mise]\ntools = { jq = \"1.7\" }\n")
	for _, tt := range []struct {
		name  string
		found bool
		want  string
	}{
		{"found after the packages", true, miseBashLine},
		{"not found", false, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runner := &fakeRunner{root: linuxRootPrograms}
			d := presentDeps(t, fakeMachine{}, chosenNames{}, runner)
			d.packages = func(platform.Platform) plan.Querier {
				return fakePackages{offered: map[plan.Query][]plan.Available{
					{Name: "mise"}: {{Version: "2026.12.1", Source: "https://mise.jdx.dev/deb"}},
				}}
			}
			if tt.found {
				d.runner = miseByAPT{runner}
			}
			files := newUserFiles(nil)
			d.userMachine, d.userWriter = files, files
			r := runWith(t, d, "unpack", "--yes", "-f", path)
			if r.code != ExitOK {
				t.Fatalf("exit code = %d; stdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
			}
			if rc := files.nodes["/home/jane/.bashrc"].data; strings.Contains(rc, "activate") != tt.found || !strings.Contains(rc, tt.want) {
				t.Errorf("~/.bashrc = %q, want %q", rc, tt.want)
			}
			if warned := strings.Contains(r.stderr, "the valise block does not activate mise"); warned == tt.found {
				t.Errorf("stderr:\n%s", r.stderr)
			}
			if slices.ContainsFunc(runner.ran, func(s string) bool { return strings.Contains(s, "mise use") }) {
				t.Errorf("ran %q, want mise not run", runner.ran)
			}
		})
	}
}

// miseClone is a machine where jq is installed with mise, whose
// configuration the dotfiles replace once they are cloned.
func miseClone(t *testing.T) (path string, d dependencies, runner *fakeRunner) {
	t.Helper()
	path = writeManifest(t, "valise.toml", "[valise]\nschema = 1\n[dotfiles]\nsource = \""+cloneURL+"\"\n[mise]\ntools = { jq = \"1.7\" }\n")
	files := newUserFiles(map[string]userNode{"/home/jane/.config/mise/config.toml": {mode: 0o644, data: "[tools]\njq = \"1.7\"\n"}})
	runner = cloner(files)
	runner.root = map[string]string{"git": "/usr/bin/git", "mise": "/usr/bin/mise"}
	clone := runner.onRunEnv
	runner.onRunEnv = func(name string, args []string) error {
		if name != "/usr/bin/git" {
			return nil
		}
		dir := args[len(args)-1] + "/.config"
		files.nodes[dir] = userNode{mode: fs.ModeDir | 0o755}
		files.nodes[dir+"/mise"] = userNode{mode: fs.ModeDir | 0o755}
		files.nodes[dir+"/mise/config.toml"] = userNode{mode: 0o644, data: "[tools]\n"}
		return clone(name, args)
	}
	d = presentDeps(t, fakeMachine{}, chosenNames{}, runner)
	d.userMachine, d.userWriter = files, files
	return path, d, runner
}

// miseAgain installs the tool of miseClone again.
const miseAgain = "/usr/bin/mise use --global jq@1.7"

// The dotfiles cloned write the mise configuration the tools were found
// in: they are planned, shown and installed again.
func TestUnpackMiseConfigFromClone(t *testing.T) {
	t.Parallel()
	const line = miseAgain
	path, d, runner := miseClone(t)
	r := runWith(t, d, "plan", "-f", path)
	if r.code != ExitOK || strings.Contains(r.stdout, line) {
		t.Fatalf("plan: exit code = %d; stdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
	}
	assertContains(t, "stdout", r.stdout, "\n  jq  1.7.1 (mise)\n  The mise tools are planned again after the clone of the dotfiles")
	r = runWith(t, d, "unpack", "--yes", "--allow-dotfiles-clone", "--allow-mise-install", "-f", path)
	if r.code != ExitOK || !slices.Contains(runner.ran, line) {
		t.Fatalf("unpack: exit code = %d, ran %q; stdout:\n%s\nstderr:\n%s", r.code, runner.ran, r.stdout, r.stderr)
	}
	assertContains(t, "stdout", r.stdout, "after the packages; unpack asks a separate confirmation", "\n  "+line+"\n", "\n==> "+line+"\n", "Plan applied.")
}

// The tools that come back into the plan after the clone need their own
// confirmation, as if they had been there from the start.
func TestUnpackMiseConfigFromCloneNotConfirmed(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name        string
		interactive bool
		stdin       string
		args        []string
		stdout      []string
		stderr      string
	}{
		{
			name: "no terminal and no --allow-mise-install", args: []string{"--allow-dotfiles-clone"},
			stderr: "warning: mise: 1 tool not installed: standard input is not a terminal; pass --allow-mise-install to install them\n",
		},
		{
			// The first answer is for the clone.
			name: "declined in a terminal", interactive: true, stdin: "y\nn\n",
			stdout: []string{"Clone this repository? [y/N] ", "Install these tools with mise? [y/N] mise tools skipped.\n"},
		},
		{
			name: "--allow-mise-install does not answer in a terminal", interactive: true, stdin: "y\nn\n", args: []string{"--allow-mise-install"},
			stdout: []string{"Install these tools with mise? [y/N] mise tools skipped.\n"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path, d, runner := miseClone(t)
			d.interactive = func() bool { return tt.interactive }
			d.stdin = strings.NewReader(tt.stdin)
			r := runWith(t, d, append([]string{"unpack", "--yes", "-f", path}, tt.args...)...)
			if r.code != ExitOK || r.stderr != tt.stderr {
				t.Errorf("exit code = %d; stderr:\n%s\nwant:\n%s", r.code, r.stderr, tt.stderr)
			}
			// Cloned, so the tool was planned again and shown.
			if !slices.Contains(runner.ran, cloneLine) {
				t.Errorf("ran %q, want the clone", runner.ran)
			}
			assertContains(t, "stdout", r.stdout, append(tt.stdout, "\n  "+miseAgain+"\n", "Plan applied.")...)
			if slices.ContainsFunc(runner.ran, func(s string) bool { return strings.Contains(s, "mise use") }) {
				t.Errorf("ran %q, want mise not run", runner.ran)
			}
		})
	}
}
