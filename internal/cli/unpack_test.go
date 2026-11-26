package cli

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// fakeRunner finds the programs in paths (PATH) and root (programs that
// may run as root) and records the command lines it runs instead of
// running them. A program in rootErr may not run as root. A command line
// in fail fails with its error; output is written to stdout by every
// program run.
type fakeRunner struct {
	paths   map[string]string
	root    map[string]string
	rootErr map[string]error
	fail    map[string]error
	output  string
	ran     []string
}

func (f *fakeRunner) LookPath(name string) (string, error) {
	if path, ok := f.paths[name]; ok {
		return path, nil
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}

func (f *fakeRunner) LookRootProgram(name string) (string, error) {
	if err, ok := f.rootErr[name]; ok {
		return "", err
	}
	if path, ok := f.root[name]; ok {
		return path, nil
	}
	return "", &platform.RootProgramNotFoundError{Name: name}
}

func (f *fakeRunner) Run(_ io.Reader, stdout, _ io.Writer, name string, args ...string) error {
	line := strings.Join(append([]string{name}, args...), " ")
	f.ran = append(f.ran, line)
	if f.output != "" {
		if _, err := io.WriteString(stdout, f.output); err != nil {
			return err
		}
	}
	return f.fail[line]
}

// linuxRootPrograms are the programs unpack runs as root on Debian.
var linuxRootPrograms = map[string]string{
	"sudo": "/usr/bin/sudo", "apt-get": "/usr/bin/apt-get", "systemctl": "/usr/bin/systemctl", "true": "/usr/bin/true",
}

// unpackEnv is the machine and the session unpack runs in.
type unpackEnv struct {
	platform    platform.Platform
	packages    plan.Querier
	stdin       string
	interactive bool
	euid        int
	shell       string
	runner      *fakeRunner
	// flushes, when set, counts the flushes of the terminal input.
	flushes *int
}

func (e unpackEnv) deps() dependencies {
	return dependencies{
		catalog:     loadCatalog,
		platform:    fixedPlatform(e.platform),
		packages:    func(platform.Platform) plan.Querier { return e.packages },
		stdin:       strings.NewReader(e.stdin),
		interactive: func() bool { return e.interactive },
		flushInput: func() {
			if e.flushes != nil {
				*e.flushes++
			}
		},
		euid:   func() int { return e.euid },
		runner: e.runner,
		getenv: func(key string) string {
			if key == "SHELL" {
				return e.shell
			}
			return ""
		},
	}
}

// unpackManifest installs two packages, enables a service, has two hooks
// and a section unpack does not apply yet.
const unpackManifest = `[valise]
schema = 1

[shell]
default = "zsh"

[tools]
git = "latest"

[tools.redis]
service = true

[hooks]
post_unpack = ["git config --global init.defaultBranch main", "echo done"]
`

// Command lines unpack runs for unpackManifest on trixieSystemd. Without a
// terminal, sudo runs with -n: the NoPrompt ones.
const (
	sudoValidate         = "/usr/bin/sudo -v"
	sudoTrueNoPrompt     = "/usr/bin/sudo -n /usr/bin/true"
	sudoValidateNoPrompt = "/usr/bin/sudo -n -v"
	sudoDrop             = "/usr/bin/sudo -k"
	aptInstall           = "/usr/bin/sudo /usr/bin/apt-get install -y --no-remove --no-install-recommends git redis-server"
	aptInstallNoPrompt   = "/usr/bin/sudo -n /usr/bin/apt-get install -y --no-remove --no-install-recommends git redis-server"
	enableRedis          = "/usr/bin/sudo /usr/bin/systemctl enable --now redis-server"
	enableRedisNoPrompt  = "/usr/bin/sudo -n /usr/bin/systemctl enable --now redis-server"
	firstHook            = "/bin/zsh -c git config --global init.defaultBranch main"
	secondHook           = "/bin/zsh -c echo done"
)

func TestUnpackOutput(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", unpackManifest)
	runner := &fakeRunner{root: linuxRootPrograms}
	flushes := 0
	env := unpackEnv{
		platform: trixieSystemd, packages: fakePackages{offered: trixiePackages},
		stdin: "y\nYES\n", interactive: true, euid: 1000, shell: "/bin/zsh", runner: runner, flushes: &flushes,
	}
	r := runWith(t, env.deps(), "unpack", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d, want %d; stderr:\n%s", r.code, ExitOK, r.stderr)
	}
	want := lines([]string{
		"Plan for Debian GNU/Linux 13 (trixie), apt, systemd",
		"",
		"Packages:",
		"  sudo apt-get install -y --no-remove --no-install-recommends git redis-server",
		"  git           1:2.47.3-0+deb13u1",
		"  redis-server  5:8.0.2-3",
		"",
		"Services:",
		"  sudo systemctl enable --now redis-server",
		"",
		"Hooks (hooks.post_unpack), shown as written; unpack asks a separate confirmation, " +
			"or needs --allow-hooks without a terminal, before running them:",
		"  git config --global init.defaultBranch main",
		"  echo done",
		"",
		"Not applied yet: shell. This version of unpack only handles tools and hooks.",
		"",
		"These steps run as root with sudo (/usr/bin/sudo):",
		"  sudo /usr/bin/apt-get install -y --no-remove --no-install-recommends git redis-server",
		"  sudo /usr/bin/systemctl enable --now redis-server",
		"",
		"Apply this plan? [y/N] ",
		"==> sudo -v",
		"",
		"==> sudo apt-get install -y --no-remove --no-install-recommends git redis-server",
		"",
		"==> sudo systemctl enable --now redis-server",
		"",
		"==> sudo -k",
		"",
		"Plan applied.",
		"",
		"Hooks (hooks.post_unpack), run one by one with /bin/zsh as your user, without sudo:",
		"  git config --global init.defaultBranch main",
		"  echo done",
		"",
		"Run these hooks? [y/N] ",
		"==> git config --global init.defaultBranch main",
		"",
		"==> echo done",
		"",
		"Hooks done.",
	}, path)
	if r.stdout != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", r.stdout, want)
	}
	if r.stderr != "" {
		t.Errorf("stderr = %q, want empty", r.stderr)
	}
	if wantRan := []string{sudoValidate, aptInstall, enableRedis, sudoDrop, firstHook, secondHook}; !slices.Equal(runner.ran, wantRan) {
		t.Errorf("ran:\n%s\nwant:\n%s", strings.Join(runner.ran, "\n"), strings.Join(wantRan, "\n"))
	}
	// Each of the two questions discards the input typed ahead.
	if flushes != 2 {
		t.Errorf("input flushed %d times, want 2", flushes)
	}
}

func TestUnpack(t *testing.T) {
	t.Parallel()
	errExit := errors.New("exit status 100")
	tests := []struct {
		name        string
		platform    platform.Platform // trixieSystemd when zero
		content     string            // unpackManifest when empty
		args        []string
		stdin       string
		interactive bool
		root        bool
		shell       string            // "/bin/zsh" when empty; "-" for unset
		paths       map[string]string // PATH; empty when nil
		rootPaths   map[string]string // linuxRootPrograms when nil
		rootErr     map[string]error
		fail        map[string]error
		wantCode    int
		wantRan     []string
		wantStdout  []string // each must appear in stdout
		wantStderr  []string // each must appear in stderr
		notStdout   []string // none may appear in stdout
	}{
		{
			name:        "yes runs sudo -v, steps in order, then asks for hooks",
			args:        []string{"--yes"},
			stdin:       "n\n",
			interactive: true,
			wantCode:    ExitOK,
			wantRan:     []string{sudoValidate, aptInstall, enableRedis, sudoDrop},
			wantStdout:  []string{"Plan applied.", "Run these hooks? [y/N] ", "Hooks skipped."},
			notStdout:   []string{"Apply this plan?"},
		},
		{
			name:        "declined plan runs nothing",
			stdin:       "n\n",
			interactive: true,
			wantCode:    ExitOK,
			wantStdout:  []string{"Apply this plan? [y/N] Cancelled. Nothing was changed."},
			notStdout:   []string{"==>", "Run these hooks?"},
		},
		{
			name:        "end of input declines",
			interactive: true,
			wantCode:    ExitOK,
			wantStdout:  []string{"Apply this plan? [y/N] \nCancelled. Nothing was changed."},
		},
		{
			name:        "only y or yes accept",
			stdin:       "yep\n",
			interactive: true,
			wantCode:    ExitOK,
			wantStdout:  []string{"Cancelled. Nothing was changed."},
		},
		{
			name:       "not interactive without --yes refuses",
			stdin:      "y\n",
			wantCode:   ExitError,
			wantStderr: []string{"valise: cannot ask for confirmation: standard input is not a terminal; nothing was changed\nhint: pass --yes"},
			notStdout:  []string{"Apply this plan?"},
		},
		{
			name:        "root refuses",
			args:        []string{"--yes"},
			interactive: true,
			root:        true,
			wantCode:    ExitError,
			wantStderr:  []string{"valise: unpack must not run as root; nothing was changed\nhint: run it as your normal user"},
		},
		{
			name:        "repositories refuse and name their tools",
			content:     "[valise]\nschema = 1\n\n[tools]\ngit = \"latest\"\nnode = \"lts\"\npostgresql = \"16\"\n",
			args:        []string{"--yes"},
			interactive: true,
			wantCode:    ExitPlanErrors,
			wantStderr: []string{
				"valise: the plan adds third-party apt repositories, for node, postgresql; nothing was changed\n" +
					`hint: third-party repositories are not supported by unpack yet; use "system" or remove the tool`,
			},
			wantStdout: []string{"Repositories to add (sudo):"},
		},
		{
			name:        "plan errors run nothing",
			content:     "[valise]\nschema = 1\n\n[tools]\ngit = \"latest\"\n\n[tools.docker]\nversion = \"system\"\n",
			args:        []string{"--yes", "--allow-hooks"},
			interactive: true,
			wantCode:    ExitPlanErrors,
			wantStdout:  []string{"Nothing was changed. Fix the errors of this plan before applying it."},
			wantStderr:  []string{"error: tools.docker: package docker.io is not available", "the plan has 1 error, 0 warnings"},
		},
		{
			name:     "invalid file",
			content:  "[valise]\nschema = 1\n\n[tools]\nnodejs = \"22\"\n",
			args:     []string{"--yes"},
			wantCode: ExitInvalidManifest,
		},
		{
			name:        "failed install stops before services and hooks",
			args:        []string{"--yes", "--allow-hooks"},
			stdin:       "y\n",
			interactive: true,
			fail:        map[string]error{aptInstall: errExit},
			wantCode:    ExitError,
			wantRan:     []string{sudoValidate, aptInstall, sudoDrop},
			wantStdout: []string{
				"==> sudo -k\n\nStopped at a failed step. Nothing was rolled back.\n" +
					"Failed:\n  sudo apt-get install -y --no-remove --no-install-recommends git redis-server\n" +
					"Not run:\n  sudo systemctl enable --now redis-server\n" +
					"Hooks not run: 2 hooks.\n",
			},
			wantStderr: []string{
				"valise: sudo apt-get install -y --no-remove --no-install-recommends git redis-server: exit status 100\n" +
					"hint: fix the problem and run 'valise unpack' again",
			},
			notStdout: []string{"Run these hooks?", "Plan applied."},
		},
		{
			name:     "failed service lists the install as done",
			args:     []string{"--yes"},
			fail:     map[string]error{enableRedisNoPrompt: errExit},
			wantCode: ExitError,
			wantRan:  []string{sudoTrueNoPrompt, aptInstallNoPrompt, enableRedisNoPrompt, sudoDrop},
			wantStdout: []string{
				"Done:\n  sudo apt-get install -y --no-remove --no-install-recommends git redis-server\n" +
					"Failed:\n  sudo systemctl enable --now redis-server\n",
			},
		},
		{
			name:        "failed sudo -v runs nothing else",
			args:        []string{"--yes"},
			interactive: true,
			fail:        map[string]error{sudoValidate: errors.New("exit status 1")},
			wantCode:    ExitError,
			wantRan:     []string{sudoValidate},
			wantStderr: []string{
				"valise: sudo -v: exit status 1; nothing was changed\n" +
					"hint: the steps marked sudo need root; check that your user may run sudo",
			},
		},
		{
			name:     "not interactive checks sudo with sudo -n true, never sudo -v, and runs the steps with sudo -n",
			args:     []string{"--yes"},
			wantCode: ExitOK,
			wantRan:  []string{sudoTrueNoPrompt, aptInstallNoPrompt, enableRedisNoPrompt, sudoDrop},
			wantStdout: []string{
				"These steps run as root with sudo (/usr/bin/sudo):\n" +
					"  sudo -n /usr/bin/apt-get install -y --no-remove --no-install-recommends git redis-server\n" +
					"  sudo -n /usr/bin/systemctl enable --now redis-server\n",
				"==> sudo -n true\n\n==> sudo -n apt-get install -y --no-remove --no-install-recommends git redis-server\n" +
					"\n==> sudo -n systemctl enable --now redis-server\n\n==> sudo -k\n",
			},
			notStdout: []string{"sudo -v", "sudo -n -v", "==> sudo apt-get", "  sudo /usr/bin/apt-get"},
		},
		{
			name:     "sudo rules that do not allow true fall back to sudo -n -v",
			args:     []string{"--yes"},
			fail:     map[string]error{sudoTrueNoPrompt: errors.New("exit status 1")},
			wantCode: ExitOK,
			wantRan:  []string{sudoTrueNoPrompt, sudoValidateNoPrompt, aptInstallNoPrompt, enableRedisNoPrompt, sudoDrop},
			wantStdout: []string{
				"==> sudo -n true\n\n==> sudo -n -v\n\n==> sudo -n apt-get install",
				"Plan applied.",
			},
		},
		{
			name: "sudo that needs a password without a terminal runs nothing else",
			args: []string{"--yes", "--allow-hooks"},
			fail: map[string]error{
				sudoTrueNoPrompt:     errors.New("exit status 1"),
				sudoValidateNoPrompt: errors.New("exit status 1"),
			},
			wantCode:   ExitError,
			wantRan:    []string{sudoTrueNoPrompt, sudoValidateNoPrompt},
			wantStdout: []string{"==> sudo -n true\n\n==> sudo -n -v\n"},
			wantStderr: []string{
				"valise: sudo -n true: exit status 1; sudo -n -v: exit status 1; " +
					"sudo cannot run without a password and there is no terminal to ask for one; nothing was changed\n" +
					"hint: run 'valise unpack' from a terminal, or allow the programs listed above " +
					"to run with sudo without a password (NOPASSWD in sudoers)",
			},
			notStdout: []string{"Plan applied.", "==> sudo -k", "==> sudo -n apt-get"},
		},
		{
			name:      "true that cannot run as root is skipped for sudo -n -v",
			args:      []string{"--yes"},
			rootPaths: map[string]string{"sudo": "/usr/bin/sudo", "apt-get": "/usr/bin/apt-get", "systemctl": "/usr/bin/systemctl"},
			wantCode:  ExitOK,
			wantRan:   []string{sudoValidateNoPrompt, aptInstallNoPrompt, enableRedisNoPrompt, sudoDrop},
			wantStdout: []string{"These steps run as root with sudo (/usr/bin/sudo):\n" +
				"  sudo -n /usr/bin/apt-get", "==> sudo -n -v\n"},
			notStdout: []string{"sudo -n true"},
		},
		{
			name:       "true that is not safe is skipped, and failed sudo -n -v runs nothing else",
			args:       []string{"--yes"},
			rootErr:    map[string]error{"true": errors.New("/usr/bin/true is owned by uid 1000, not root")},
			fail:       map[string]error{sudoValidateNoPrompt: errors.New("exit status 1")},
			wantCode:   ExitError,
			wantRan:    []string{sudoValidateNoPrompt},
			wantStderr: []string{"valise: sudo -n -v: exit status 1; sudo cannot run without a password"},
			notStdout:  []string{"sudo -n true", "==> sudo -k"},
		},
		{
			name:        "in a terminal, true is not needed and steps run without -n",
			args:        []string{"--yes"},
			interactive: true,
			rootPaths:   map[string]string{"sudo": "/usr/bin/sudo", "apt-get": "/usr/bin/apt-get", "systemctl": "/usr/bin/systemctl"},
			wantCode:    ExitOK,
			wantRan:     []string{sudoValidate, aptInstall, enableRedis, sudoDrop},
			wantStdout:  []string{"  sudo /usr/bin/apt-get install", "==> sudo -v\n\n==> sudo apt-get install"},
			notStdout:   []string{"sudo -n"},
		},
		{
			name:        "failed sudo -k after the last step runs no hooks",
			args:        []string{"--yes", "--allow-hooks"},
			stdin:       "y\n",
			interactive: true,
			fail:        map[string]error{sudoDrop: errors.New("exit status 1")},
			wantCode:    ExitError,
			wantRan:     []string{sudoValidate, aptInstall, enableRedis, sudoDrop},
			wantStderr: []string{
				"valise: sudo -k: exit status 1; the steps up to sudo systemctl enable --now redis-server were applied, " +
					"but the sudo credentials may still be cached, so nothing else was run\n" +
					"hint: run 'sudo -k' yourself",
			},
			notStdout: []string{"Run these hooks?", "Plan applied."},
		},
		{
			name:     "failed sudo -k after a failed step is reported too",
			args:     []string{"--yes", "--allow-hooks"},
			fail:     map[string]error{aptInstallNoPrompt: errExit, sudoDrop: errors.New("exit status 1")},
			wantCode: ExitError,
			wantRan:  []string{sudoTrueNoPrompt, aptInstallNoPrompt, sudoDrop},
			wantStderr: []string{
				"valise: sudo apt-get install -y --no-remove --no-install-recommends git redis-server: exit status 100" +
					"; also sudo -k: exit status 1\n",
			},
		},
		{
			name:      "missing program runs nothing",
			args:      []string{"--yes"},
			rootPaths: map[string]string{"sudo": "/usr/bin/sudo", "apt-get": "/usr/bin/apt-get"},
			wantCode:  ExitError,
			wantStderr: []string{
				"valise: cannot run systemctl as root: systemctl is not in /usr/sbin, /usr/bin, /sbin, /bin; nothing was changed\n" +
					"hint: sudo and the programs it runs are taken only from /usr/sbin, /usr/bin, /sbin and /bin",
			},
			notStdout: []string{"These steps run as root", "Apply this plan?"},
		},
		{
			name:        "program run as root that a user may change runs nothing",
			stdin:       "y\n",
			interactive: true,
			rootErr:     map[string]error{"apt-get": errors.New("/usr/bin/apt-get is owned by uid 1000, not root")},
			wantCode:    ExitError,
			wantStderr: []string{
				"valise: cannot run apt-get as root: /usr/bin/apt-get is owned by uid 1000, not root; nothing was changed",
			},
			notStdout: []string{"These steps run as root", "Apply this plan?"},
		},
		{
			name:        "sudo that a user may change runs nothing",
			stdin:       "y\n",
			interactive: true,
			rootErr:     map[string]error{"sudo": errors.New("/usr/bin/sudo is writable by its group or others (mode -rwxrwxrwx)")},
			wantCode:    ExitError,
			wantStderr:  []string{"valise: cannot run sudo as root: /usr/bin/sudo is writable by its group or others"},
			notStdout:   []string{"Apply this plan?"},
		},
		{
			name:       "relative program path runs nothing",
			args:       []string{"--yes"},
			rootPaths:  map[string]string{"sudo": "bin/sudo", "apt-get": "/usr/bin/apt-get", "systemctl": "/usr/bin/systemctl"},
			wantCode:   ExitError,
			wantStderr: []string{"valise: sudo was found at bin/sudo, which is not an absolute path; nothing was changed"},
		},
		{
			name:      "programs run as root never come from PATH",
			args:      []string{"--yes"},
			paths:     map[string]string{"sudo": "/home/me/bin/sudo", "apt-get": "/home/me/bin/apt-get"},
			wantCode:  ExitOK,
			wantRan:   []string{sudoTrueNoPrompt, aptInstallNoPrompt, enableRedisNoPrompt, sudoDrop},
			notStdout: []string{"/home/me"},
		},
		{
			name:        "hooks confirmed run with the shell",
			args:        []string{"--yes"},
			stdin:       "Y\n",
			interactive: true,
			wantCode:    ExitOK,
			wantRan:     []string{sudoValidate, aptInstall, enableRedis, sudoDrop, firstHook, secondHook},
		},
		{
			name:        "allow-hooks still asks in a terminal",
			args:        []string{"--yes", "--allow-hooks"},
			stdin:       "no\n",
			interactive: true,
			wantCode:    ExitOK,
			wantRan:     []string{sudoValidate, aptInstall, enableRedis, sudoDrop},
			wantStdout:  []string{"Run these hooks? [y/N] Hooks skipped."},
		},
		{
			name:       "not interactive skips hooks with a warning",
			args:       []string{"--yes"},
			wantCode:   ExitOK,
			wantRan:    []string{sudoTrueNoPrompt, aptInstallNoPrompt, enableRedisNoPrompt, sudoDrop},
			wantStderr: []string{"warning: hooks.post_unpack: 2 hooks not run: standard input is not a terminal; pass --allow-hooks to run them"},
			notStdout:  []string{"Run these hooks?"},
		},
		{
			name:      "not interactive with allow-hooks runs them without asking",
			args:      []string{"--yes", "--allow-hooks"},
			wantCode:  ExitOK,
			wantRan:   []string{sudoTrueNoPrompt, aptInstallNoPrompt, enableRedisNoPrompt, sudoDrop, firstHook, secondHook},
			notStdout: []string{"Run these hooks?"},
		},
		{
			name:       "failed hook stops the next ones",
			args:       []string{"--yes", "--allow-hooks"},
			fail:       map[string]error{firstHook: errors.New("exit status 2")},
			wantCode:   ExitError,
			wantRan:    []string{sudoTrueNoPrompt, aptInstallNoPrompt, enableRedisNoPrompt, sudoDrop, firstHook},
			wantStdout: []string{"Stopped at a failed hook; 1 hook not run."},
			wantStderr: []string{"valise: hooks.post_unpack[0]: exit status 2"},
		},
		{
			name:     "relative SHELL falls back to /bin/sh",
			content:  "[valise]\nschema = 1\n\n[hooks]\npost_unpack = [\"echo hi\"]\n",
			args:     []string{"--allow-hooks"},
			shell:    "zsh",
			wantCode: ExitOK,
			wantRan:  []string{sudoDrop, "/bin/sh -c echo hi"},
		},
		{
			name:     "unset SHELL falls back to /bin/sh",
			content:  "[valise]\nschema = 1\n\n[hooks]\npost_unpack = [\"echo hi\"]\n",
			args:     []string{"--allow-hooks"},
			shell:    "-",
			wantCode: ExitOK,
			wantRan:  []string{sudoDrop, "/bin/sh -c echo hi"},
		},
		{
			name:        "only hooks need no --yes",
			content:     "[valise]\nschema = 1\n\n[hooks]\npost_unpack = [\"echo hi\"]\n",
			stdin:       "y\n",
			interactive: true,
			wantCode:    ExitOK,
			wantRan:     []string{sudoDrop, "/bin/zsh -c echo hi"},
			wantStdout:  []string{"Run these hooks? [y/N] \n==> sudo -k\n\n==> echo hi\n"},
			notStdout:   []string{"Apply this plan?", "These steps run as root", "==> sudo -v"},
		},
		{
			name:        "declined hooks drop nothing",
			content:     "[valise]\nschema = 1\n\n[hooks]\npost_unpack = [\"echo hi\"]\n",
			stdin:       "n\n",
			interactive: true,
			wantCode:    ExitOK,
			wantStdout:  []string{"Hooks skipped."},
			notStdout:   []string{"==> sudo"},
		},
		{
			name:      "without sudo, hooks run without sudo -k",
			content:   "[valise]\nschema = 1\n\n[hooks]\npost_unpack = [\"echo hi\"]\n",
			args:      []string{"--allow-hooks"},
			rootPaths: map[string]string{},
			wantCode:  ExitOK,
			wantRan:   []string{"/bin/zsh -c echo hi"},
			notStdout: []string{"==> sudo"},
		},
		{
			name:     "failed sudo -k before hooks runs no hook",
			content:  "[valise]\nschema = 1\n\n[hooks]\npost_unpack = [\"echo hi\"]\n",
			args:     []string{"--allow-hooks"},
			fail:     map[string]error{sudoDrop: errors.New("exit status 1")},
			wantCode: ExitError,
			wantRan:  []string{sudoDrop},
			wantStderr: []string{
				"valise: sudo -k: exit status 1; the sudo credentials may still be cached, so no hook was run\n" +
					"hint: run 'sudo -k' yourself, then 'valise unpack' again to run the hooks",
			},
			notStdout: []string{"==> echo hi", "Hooks done."},
		},
		{
			name:     "sudo that a user may change runs no hook",
			content:  "[valise]\nschema = 1\n\n[hooks]\npost_unpack = [\"echo hi\"]\n",
			args:     []string{"--allow-hooks"},
			rootErr:  map[string]error{"sudo": errors.New("/usr/bin/sudo is owned by uid 1000, not root")},
			wantCode: ExitError,
			wantStderr: []string{
				"valise: cannot drop the sudo credentials before the hooks: /usr/bin/sudo is owned by uid 1000, not root; " +
					"no hook was run\nhint: sudo and the programs it runs are taken only from",
			},
			notStdout: []string{"==> echo hi"},
		},
		{
			name:        "nothing to do",
			content:     validManifest,
			interactive: true,
			wantCode:    ExitOK,
			wantStdout:  []string{"Nothing to install.\n\nNothing was changed.\n"},
		},
		{
			name:        "brew runs without sudo",
			platform:    macOS,
			content:     "[valise]\nschema = 1\n\n[tools]\ngit = \"latest\"\n\n[tools.redis]\nservice = true\n",
			args:        []string{"--no-verify"},
			stdin:       "y\n",
			interactive: true,
			wantCode:    ExitOK,
			wantRan:     []string{"/opt/homebrew/bin/brew install git redis", "/opt/homebrew/bin/brew services start redis"},
			notStdout:   []string{"sudo"},
		},
		{
			name:     "brew steps then sudo -k before hooks",
			platform: macOS,
			content: "[valise]\nschema = 1\n\n[tools]\ngit = \"latest\"\n\n" +
				"[hooks]\npost_unpack = [\"echo hi\"]\n",
			args:       []string{"--no-verify", "--yes", "--allow-hooks"},
			wantCode:   ExitOK,
			wantRan:    []string{"/opt/homebrew/bin/brew install git", sudoDrop, "/bin/zsh -c echo hi"},
			wantStdout: []string{"Plan applied.\n\n==> sudo -k\n\n==> echo hi\n"},
		},
		{
			name:        "service without systemd is a warning",
			platform:    debianTrixie,
			content:     "[valise]\nschema = 1\n\n[tools.redis]\nservice = true\n",
			args:        []string{"--yes"},
			interactive: true,
			wantCode:    ExitOK,
			wantRan: []string{
				sudoValidate, "/usr/bin/sudo /usr/bin/apt-get install -y --no-remove --no-install-recommends redis-server", sudoDrop,
			},
			wantStderr: []string{"warning: tools.redis.service: systemd is not running"},
		},
		{
			name:        "security is accepted and not used",
			args:        []string{"--yes", "--security=manual"},
			interactive: true,
			wantCode:    ExitOK,
			wantRan:     []string{sudoValidate, aptInstall, enableRedis, sudoDrop},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			content := tt.content
			if content == "" {
				content = unpackManifest
			}
			path := writeManifest(t, "valise.toml", content)
			p := tt.platform
			if p.OS == "" {
				p = trixieSystemd
			}
			shell := tt.shell
			switch shell {
			case "":
				shell = "/bin/zsh"
			case "-":
				shell = ""
			}
			rootPaths := tt.rootPaths
			if rootPaths == nil {
				rootPaths = linuxRootPrograms
			}
			euid := 1000
			if tt.root {
				euid = 0
			}
			runner := &fakeRunner{paths: tt.paths, root: rootPaths, rootErr: tt.rootErr, fail: tt.fail}
			env := unpackEnv{
				platform: p, packages: fakePackages{offered: trixiePackages},
				stdin: tt.stdin, interactive: tt.interactive, euid: euid, shell: shell, runner: runner,
			}
			r := runWith(t, env.deps(), append([]string{"unpack", "-f", path}, tt.args...)...)
			if r.code != tt.wantCode {
				t.Errorf("exit code = %d, want %d; stderr:\n%s", r.code, tt.wantCode, r.stderr)
			}
			if !slices.Equal(runner.ran, tt.wantRan) {
				t.Errorf("ran:\n%s\nwant:\n%s", strings.Join(runner.ran, "\n"), strings.Join(tt.wantRan, "\n"))
			}
			assertContains(t, "stdout", r.stdout, tt.wantStdout...)
			assertContains(t, "stderr", r.stderr, tt.wantStderr...)
			for _, s := range tt.notStdout {
				if strings.Contains(r.stdout, s) {
					t.Errorf("stdout contains %q:\n%s", s, r.stdout)
				}
			}
		})
	}
}

// TestUnpackEscapes checks that text unpack prints about what it runs, and
// errors from the programs, cannot send control characters to the
// terminal.
func TestUnpackEscapes(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml",
		"[valise]\nschema = 1\n\n[tools]\ngit = \"latest\"\n\n[hooks]\npost_unpack = [\"printf '%s' \\\"$HOME\\\"\"]\n")
	evil := trixieSystemd
	evil.Distro.Name = "Debian\x1b[2J"
	install := "/usr/bin/sudo /usr/bin/apt-get install -y --no-remove --no-install-recommends git"
	runner := &fakeRunner{root: linuxRootPrograms, fail: map[string]error{
		"/bin/\x1b]0;x\x07sh -c printf '%s' \"$HOME\"": errors.New("exit\x1b[31m 1"),
	}}
	env := unpackEnv{
		platform: evil, packages: fakePackages{offered: trixiePackages},
		stdin: "y\ny\n", interactive: true, euid: 1000, shell: "/bin/\x1b]0;x\x07sh", runner: runner,
	}
	r := runWith(t, env.deps(), "unpack", "-f", path)
	if r.code != ExitError {
		t.Errorf("exit code = %d, want %d; stderr:\n%s", r.code, ExitError, r.stderr)
	}
	if want := []string{sudoValidate, install, sudoDrop, "/bin/\x1b]0;x\x07sh -c printf '%s' \"$HOME\""}; !slices.Equal(runner.ran, want) {
		t.Errorf("ran = %q, want %q", runner.ran, want)
	}
	if strings.ContainsAny(r.stdout+r.stderr, "\x1b\x07") {
		t.Errorf("output has raw control characters:\n%q", r.stdout+r.stderr)
	}
	assertContains(t, "stdout", r.stdout,
		`Plan for Debian\x1b[2J 13 (trixie), apt, systemd`,
		`run one by one with /bin/\x1b]0;x\ash as your user`,
		`==> printf '%s' "$HOME"`,
	)
	assertContains(t, "stderr", r.stderr, `valise: hooks.post_unpack[0]: exit\x1b[31m 1`)
}

// TestUnpackWriteError checks that a plan that could not be shown is never
// applied, and its hooks never run.
func TestUnpackWriteError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		content     string
		args        []string
		interactive bool
	}{
		{name: "steps", content: unpackManifest, args: []string{"--yes"}, interactive: true},
		{
			name:    "hooks without a terminal",
			content: "[valise]\nschema = 1\n\n[hooks]\npost_unpack = [\"echo hi\"]\n",
			args:    []string{"--allow-hooks"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, "valise.toml", tt.content)
			runner := &fakeRunner{root: linuxRootPrograms}
			env := unpackEnv{
				platform: trixieSystemd, packages: fakePackages{offered: trixiePackages},
				interactive: tt.interactive, euid: 1000, shell: "/bin/zsh", runner: runner,
			}
			var stderr strings.Builder
			code := execute(append([]string{"unpack", "-f", path}, tt.args...), failingWriter{}, &stderr, env.deps())
			if code != ExitError {
				t.Errorf("exit code = %d, want %d", code, ExitError)
			}
			if len(runner.ran) > 0 {
				t.Errorf("ran %q, want nothing", runner.ran)
			}
			assertContains(t, "stderr", stderr.String(), "valise: write output: "+errFakeWrite.Error())
		})
	}
}

// TestUnpackDevNull checks unpack with /dev/null as standard input, which
// is a character device but not a terminal: it asks nothing.
func TestUnpackDevNull(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantRan    []string
		wantStderr string
	}{
		{
			name: "without --yes refuses", wantCode: ExitError,
			wantStderr: "valise: cannot ask for confirmation: standard input is not a terminal; nothing was changed",
		},
		{
			name: "--yes --allow-hooks runs the hooks", args: []string{"--yes", "--allow-hooks"}, wantCode: ExitOK,
			wantRan: []string{sudoTrueNoPrompt, aptInstallNoPrompt, enableRedisNoPrompt, sudoDrop, firstHook, secondHook},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			devNull, err := os.Open(os.DevNull)
			if err != nil {
				t.Skipf("cannot open %s: %v", os.DevNull, err)
			}
			t.Cleanup(func() { _ = devNull.Close() }) // test cleanup: nothing to report
			path := writeManifest(t, "valise.toml", unpackManifest)
			runner := &fakeRunner{root: linuxRootPrograms}
			flushes := 0
			env := unpackEnv{
				platform: trixieSystemd, packages: fakePackages{offered: trixiePackages},
				euid: 1000, shell: "/bin/zsh", runner: runner, flushes: &flushes,
			}
			deps := env.deps()
			deps.stdin = devNull
			deps.interactive = func() bool { return isTerminal(devNull) }
			r := runWith(t, deps, append([]string{"unpack", "-f", path}, tt.args...)...)
			if r.code != tt.wantCode {
				t.Errorf("exit code = %d, want %d; stderr:\n%s", r.code, tt.wantCode, r.stderr)
			}
			if !slices.Equal(runner.ran, tt.wantRan) {
				t.Errorf("ran:\n%s\nwant:\n%s", strings.Join(runner.ran, "\n"), strings.Join(tt.wantRan, "\n"))
			}
			assertContains(t, "stderr", r.stderr, tt.wantStderr)
			if strings.Contains(r.stdout, "[y/N]") || flushes > 0 {
				t.Errorf("asked a question (%d flushes):\n%s", flushes, r.stdout)
			}
		})
	}
}

func TestIsTerminal(t *testing.T) {
	t.Parallel()
	pipeR, pipeW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = pipeR.Close() // test cleanup: nothing to report
		_ = pipeW.Close() // test cleanup: nothing to report
	})
	readers := map[string]io.Reader{"pipe": pipeR, "string": strings.NewReader("y\n"), "nil": nil}
	if devNull, err := os.Open(os.DevNull); err == nil {
		t.Cleanup(func() { _ = devNull.Close() }) // test cleanup: nothing to report
		readers["/dev/null"] = devNull
	}
	for name, r := range readers {
		if isTerminal(r) {
			t.Errorf("isTerminal(%s) = true, want false", name)
		}
		flushTerminalInput(r) // does nothing, and must not fail, when r is not a terminal
	}
}

func TestUnpackHelp(t *testing.T) {
	t.Parallel()
	r := run(t, "unpack", "--help")
	if r.code != ExitOK {
		t.Fatalf("exit code = %d, want %d", r.code, ExitOK)
	}
	assertContains(t, "stdout", r.stdout, "Apply this plan? [y/N]", "sudo -v", "sudo -n true", "sudo -n -v", "sudo -k", "/usr/sbin, /usr/bin, /sbin and /bin",
		"--no-remove", "apt-get update", "Ctrl-C", "only hooks needs no --yes", "--yes", "--allow-hooks",
		"--no-verify", "--security", "Exit status is 0")
}

func TestReadLine(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		input        string
		wantLine     string
		wantComplete bool
		wantRest     string
	}{
		{name: "line", input: "yes\nnext", wantLine: "yes", wantComplete: true, wantRest: "next"},
		{name: "end of input", input: "y", wantLine: "y"},
		{name: "empty", input: ""},
		{
			name: "long line is cut", input: strings.Repeat("y", maxAnswer+10) + "\nrest",
			wantLine: strings.Repeat("y", maxAnswer), wantComplete: true, wantRest: "rest",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := strings.NewReader(tt.input)
			line, complete, err := readLine(r)
			if err != nil {
				t.Fatalf("readLine() error: %v", err)
			}
			if line != tt.wantLine || complete != tt.wantComplete {
				t.Errorf("readLine() = %q, %v; want %q, %v", line, complete, tt.wantLine, tt.wantComplete)
			}
			rest, err := io.ReadAll(r)
			if err != nil {
				t.Fatal(err)
			}
			if string(rest) != tt.wantRest {
				t.Errorf("left %q unread, want %q", rest, tt.wantRest)
			}
		})
	}
}
