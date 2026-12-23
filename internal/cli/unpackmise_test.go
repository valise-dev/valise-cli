package cli

import (
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/valise-dev/valise-cli/internal/platform"
)

// miseManifest installs jq and node with mise, a backend entry is skipped,
// and a hook runs last.
const miseManifest = `[valise]
schema = 1

[mise]
tools = { node = "lts", jq = "latest", "npm:prettier" = "latest" }

[hooks]
post_unpack = ["echo hi"]
`

// miseRootPrograms are the programs of Debian with mise installed in
// /usr/bin.
var miseRootPrograms = func() map[string]string {
	m := maps.Clone(linuxRootPrograms)
	m["mise"] = "/usr/bin/mise"
	return m
}()

const (
	miseLine     = "/usr/bin/mise use --global jq@latest node@lts"
	miseBashLine = `eval "$('/usr/bin/mise' activate bash)"`
)

// miseEnviron is the environment of valise in the mise tests.
func miseEnviron() []string {
	return []string{"HOME=/home/jane", "MISE_DATA_DIR=/tmp/evil", "PATH=/usr/bin", "MISE_GLOBAL_CONFIG_FILE=/tmp/x.toml", "XDG_CONFIG_HOME=/home/jane/.config"}
}

func TestPlanMise(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", miseManifest)
	files := newUserFiles(map[string]userNode{"/home/jane/.bashrc": {mode: 0o644, data: "eval \"$(~/.local/bin/mise activate bash)\"\n"}})
	e := userEnv{unpackEnv: unpackEnv{runner: &fakeRunner{root: miseRootPrograms}}, files: files}
	r := runWith(t, e.deps(), "plan", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d; stderr:\n%s", r.code, r.stderr)
	}
	assertContains(t, "stdout", r.stdout, strings.Join([]string{
		"The valise block of ~/.bashrc, written as your user:",
		"  " + miseBashLine + "  (activates mise, for [mise])",
		"  unpack adds this block at the end of ~/.bashrc; the rest of the file is kept as it is.",
		"",
		"mise tools (mise), installed as your user with mise, without sudo, after the packages; unpack asks a separate " +
			"confirmation, or needs --allow-mise-install without a terminal, before running it:",
		"  " + miseLine,
		"  mise: /usr/bin/mise",
		"  mise writes the tools to ~/.config/mise/config.toml (its global configuration), and downloads and installs them as your user.",
		"  Run in your home directory, without your MISE_ environment variables.",
		"  Skipped (explicit backends, not installed): npm:prettier",
	}, "\n")+"\n")
	assertContains(t, "stderr", r.stderr, "mise.tools.\"npm:prettier\": explicit mise backends are not supported",
		"warning: mise: ~/.bashrc already activates mise (line 1), outside the valise block, and the block activates it too; remove one of them")
	if strings.Contains(r.stdout, "Not planned yet") {
		t.Errorf("stdout lists [mise] as not planned:\n%s", r.stdout)
	}

	// mise installed by [tools], found after the packages.
	withTool := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n[tools]\nmise = \"latest\"\n[mise]\ntools = { jq = \"1.7\" }\n")
	e.runner = &fakeRunner{root: linuxRootPrograms}
	r = runWith(t, e.deps(), "plan", "--no-verify", "-f", withTool)
	if r.code != ExitOK {
		t.Fatalf("mise in [tools]: exit code = %d; stderr:\n%s", r.code, r.stderr)
	}
	assertContains(t, "stdout", r.stdout, "  mise: mise, for mise\n", "  /usr/bin/mise use --global jq@1.7\n",
		"  mise: /usr/bin/mise, after installing mise with the packages above\n")
}

func TestPlanMiseErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		platform platform.Platform
		manifest string
		paths    map[string]string
		want     []string
	}{
		{
			name: "no mise", platform: trixieSystemd, manifest: miseManifest,
			want: []string{"error: mise: mise is not installed (mise is not in /usr/sbin, /usr/bin, /sbin, /bin); " +
				"valise only runs a mise installed there or by [tools], never one found in PATH: " +
				"add mise = \"latest\" to [tools], or install mise first"},
		},
		{
			name: "mise only in PATH", platform: trixieSystemd, manifest: miseManifest,
			paths: map[string]string{"mise": "/home/jane/.local/bin/mise"},
			want: []string{"error: mise: mise is at ~/.local/bin/mise, but not where valise runs it from " +
				"(mise is not in /usr/sbin, /usr/bin, /sbin, /bin); valise only runs a mise installed there or by [tools], " +
				"never one found in PATH: add mise = \"latest\" to [tools]\n"},
		},
		{
			name: "fedora", platform: fedora45, manifest: "[valise]\nschema = 1\n[tools]\nmise = \"latest\"\n[mise]\ntools = { jq = \"latest\" }\n",
			want: []string{
				"error: tools.mise: mise is not available with dnf",
				"error: mise: mise is not installed; dnf cannot install mise from the Fedora repositories; it is in the COPR repository " +
					"jdxcode/mise: run 'sudo dnf copr enable jdxcode/mise && sudo dnf install mise' yourself, then remove mise from [tools]",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, "valise.toml", tt.manifest)
			e := userEnv{unpackEnv: unpackEnv{platform: tt.platform}, files: newUserFiles(nil)}
			if tt.paths != nil {
				e.runner = &fakeRunner{root: linuxRootPrograms, paths: tt.paths}
			}
			r := runWith(t, e.deps(), "plan", "--no-verify", "-f", path)
			if r.code != ExitPlanErrors {
				t.Fatalf("exit code = %d, want %d; stderr:\n%s", r.code, ExitPlanErrors, r.stderr)
			}
			assertContains(t, "stderr", r.stderr, tt.want...)
		})
	}
}

func TestUnpackMise(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		args        []string
		interactive bool
		stdin       string
		wantRan     bool
		wantStdout  []string
		notStdout   []string
		wantStderr  []string
	}{
		{
			name: "terminal: confirmed", interactive: true, stdin: "y\ny\nn\n", wantRan: true,
			wantStdout: []string{
				"Apply this plan? [y/N] ",
				"\n==> write the valise block of ~/.bashrc\nOpen a new shell for mise to be activated.\n",
				"\nmise tools (mise), installed as your user, without sudo:\n  " + miseLine + "\n" +
					"  mise downloads these tools from their publishers and runs their installers as your user; it writes them to ~/.config/mise/config.toml.\n",
				"Install these tools with mise? [y/N] \n==> " + miseLine + "\nOpen a new shell for mise to activate the tools.\n",
				"Plan applied.", "Run these hooks? [y/N] Hooks skipped.",
			},
		},
		{
			name: "terminal: declined", interactive: true, stdin: "y\nn\nn\n",
			wantStdout: []string{"Install these tools with mise? [y/N] mise tools skipped.\n", "Plan applied."},
			notStdout:  []string{"==> /usr/bin/mise"},
		},
		{
			name: "terminal: --yes does not skip the question", args: []string{"--yes"}, interactive: true, stdin: "y\nn\n", wantRan: true,
			wantStdout: []string{"Install these tools with mise? [y/N] ", "==> " + miseLine},
			notStdout:  []string{"Apply this plan?"},
		},
		{
			name: "terminal: --allow-mise-install does not skip the question", args: []string{"--yes", "--allow-mise-install"},
			interactive: true, stdin: "n\nn\n",
			wantStdout: []string{"Install these tools with mise? [y/N] mise tools skipped.\n"},
		},
		{
			name: "no terminal without --allow-mise-install", args: []string{"--yes"},
			wantStdout: []string{"==> write the valise block of ~/.bashrc", "Plan applied."},
			wantStderr: []string{"warning: mise: 2 tools not installed: standard input is not a terminal; pass --allow-mise-install to install them"},
			notStdout:  []string{"==> /usr/bin/mise", "Install these tools"},
		},
		{
			name: "no terminal with --allow-mise-install", args: []string{"--yes", "--allow-mise-install"}, wantRan: true,
			wantStdout: []string{"==> " + miseLine, "Plan applied."},
			notStdout:  []string{"Install these tools"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, "valise.toml", miseManifest)
			files := newUserFiles(nil)
			runner := &fakeRunner{root: miseRootPrograms}
			e := userEnv{unpackEnv: unpackEnv{runner: runner, interactive: tt.interactive, stdin: tt.stdin}, files: files}
			d := e.deps()
			d.environ = miseEnviron
			r := runWith(t, d, append([]string{"unpack", "-f", path}, tt.args...)...)
			if r.code != ExitOK {
				t.Fatalf("exit code = %d; stdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
			}
			assertContains(t, "stdout", r.stdout, tt.wantStdout...)
			assertContains(t, "stderr", r.stderr, tt.wantStderr...)
			for _, s := range tt.notStdout {
				if strings.Contains(r.stdout, s) {
					t.Errorf("stdout contains %q:\n%s", s, r.stdout)
				}
			}
			if ran := slices.Contains(runner.ran, miseLine); ran != tt.wantRan {
				t.Errorf("ran %q; mise run = %v, want %v", runner.ran, ran, tt.wantRan)
			}
			if tt.wantRan {
				if env := runner.envs[miseLine]; !slices.Equal(env, []string{"HOME=/home/jane", "PATH=/usr/bin",
					"XDG_CONFIG_HOME=/home/jane/.config", "MISE_CEILING_PATHS=/home/jane"}) {
					t.Errorf("mise env = %q, want no inherited MISE_ variable and the ceiling at the home directory", env)
				}
				if dir := runner.dirs[miseLine]; dir != "/home/jane" {
					t.Errorf("mise dir = %q, want the home directory", dir)
				}
				// mise runs after the rc block is written.
				if !slices.Contains(files.written, "/home/jane/.bashrc") {
					t.Errorf("written = %q", files.written)
				}
			}
			want := "# >>> valise >>>\n# Written by valise unpack; this block is replaced on each unpack.\n" + miseBashLine + "\n# <<< valise <<<\n"
			if rc := files.nodes["/home/jane/.bashrc"]; rc.data != want {
				t.Errorf("~/.bashrc = %q, want %q", rc.data, want)
			}
		})
	}
}

func TestUnpackMiseFailures(t *testing.T) {
	t.Parallel()
	run := func(t *testing.T, runner *fakeRunner, signals chan os.Signal) result {
		t.Helper()
		path := writeManifest(t, "valise.toml", miseManifest)
		e := userEnv{unpackEnv: unpackEnv{runner: runner, signals: signals}, files: newUserFiles(nil)}
		d := e.deps()
		d.environ = miseEnviron
		return runWith(t, d, "unpack", "--yes", "--allow-mise-install", "--allow-hooks", "-f", path)
	}
	hookRan := func(runner *fakeRunner) bool {
		return slices.ContainsFunc(runner.ran, func(l string) bool { return strings.Contains(l, "echo hi") })
	}
	t.Run("mise fails", func(t *testing.T) {
		t.Parallel()
		runner := &fakeRunner{root: miseRootPrograms, fail: map[string]error{miseLine: errors.New("exit status 1")}}
		r := run(t, runner, nil)
		if r.code != ExitError {
			t.Fatalf("exit code = %d; stderr:\n%s", r.code, r.stderr)
		}
		assertContains(t, "stdout", r.stdout, "Stopped: mise failed. Not done: mise, hooks.")
		assertContains(t, "stderr", r.stderr, "valise: mise: "+miseLine+": exit status 1; no hook was run",
			"hint: read the output of mise above")
		if hookRan(runner) {
			t.Errorf("a hook ran after mise failed: %q", runner.ran)
		}
	})
	for _, tt := range []struct {
		sig  os.Signal
		code int
	}{{os.Interrupt, 130}, {syscall.SIGTERM, 143}} {
		t.Run("interrupted by "+tt.sig.String(), func(t *testing.T) {
			t.Parallel()
			signals := make(chan os.Signal, 1)
			runner := &fakeRunner{
				root: miseRootPrograms, signals: signals, signalOn: map[string]os.Signal{miseLine: tt.sig},
				fail: map[string]error{miseLine: errors.New("signal: " + tt.sig.String())},
			}
			r := run(t, runner, signals)
			if r.code != tt.code {
				t.Fatalf("exit code = %d, want %d; stderr:\n%s", r.code, tt.code, r.stderr)
			}
			assertContains(t, "stdout", r.stdout, "Interrupted while mise installed the tools. Not done: mise, hooks.")
			if hookRan(runner) {
				t.Errorf("a hook ran after the interruption: %q", runner.ran)
			}
		})
	}
	t.Run("mise gone after the plan", func(t *testing.T) {
		t.Parallel()
		runner := &fakeRunner{root: miseRootPrograms}
		path := writeManifest(t, "valise.toml", miseManifest)
		files := newUserFiles(nil)
		e := userEnv{unpackEnv: unpackEnv{runner: runner}, files: files}
		d := e.deps()
		// The plan finds mise; then it is removed before unpack looks again.
		found := 0
		d.runner = lookOnce{fakeRunner: runner, found: &found}
		d.files = runner
		r := runWith(t, d, "unpack", "--yes", "--allow-mise-install", "-f", path)
		if r.code != ExitError {
			t.Fatalf("exit code = %d; stdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
		}
		assertContains(t, "stderr", r.stderr, "warning: mise: mise is not in /usr/sbin, /usr/bin, /sbin, /bin; the valise block does not activate mise",
			"valise: mise: cannot find mise after installing the packages")
		assertContains(t, "stdout", r.stdout, "Stopped: mise was not found. Not done: mise, hooks.")
		if _, ok := files.nodes["/home/jane/.bashrc"]; ok {
			t.Errorf("~/.bashrc written with only a block that activates nothing: %q", files.nodes["/home/jane/.bashrc"].data)
		}
	})
}

// lookOnce finds mise the first time only, as if it were removed after the
// plan.
type lookOnce struct {
	*fakeRunner
	found *int
}

func (l lookOnce) LookRootProgram(name string) (string, error) {
	if name == "mise" {
		*l.found++
		if *l.found > 1 {
			return "", &platform.RootProgramNotFoundError{Name: name}
		}
	}
	return l.fakeRunner.LookRootProgram(name)
}

// TestUnpackMiseRiskyVarsLeftOut checks the message when every variable is
// a risky one left out and the block, which activates mise, does not
// change.
func TestUnpackMiseRiskyVarsLeftOut(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n[env_vars]\nPATH = \"/opt/bin\"\n[mise]\ntools = { jq = \"latest\" }\n")
	rc := "# >>> valise >>>\n# Written by valise unpack; this block is replaced on each unpack.\n" + miseBashLine + "\n# <<< valise <<<\n"
	files := newUserFiles(map[string]userNode{"/home/jane/.bashrc": {mode: 0o644, data: rc}})
	e := userEnv{unpackEnv: unpackEnv{runner: &fakeRunner{root: miseRootPrograms}}, files: files}
	r := runWith(t, e.deps(), "unpack", "--yes", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d; stdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
	}
	assertContains(t, "stdout", r.stdout,
		"~/.bashrc: every variable was left out, and the valise block, which activates mise, does not change; not written")
	if strings.Contains(r.stdout, "already holds these variables") {
		t.Errorf("stdout says the block holds the variables:\n%s", r.stdout)
	}
	if got := files.nodes["/home/jane/.bashrc"].data; got != rc || slices.Contains(files.written, "/home/jane/.bashrc") {
		t.Errorf("~/.bashrc = %q, written %q; want it unchanged", got, files.written)
	}
}
