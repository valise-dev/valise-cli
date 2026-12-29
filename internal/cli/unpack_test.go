package cli

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/packet"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
	"github.com/valise-dev/valise-cli/internal/repokey"
)

// fakeRunner finds the programs in paths (PATH) and root (programs that
// may run as root) and records the command lines it runs instead of
// running them. A program in rootErr may not run as root. A command line
// in fail fails with its error; output is written to stdout by every
// program run. A command line in signalOn sends its signal to signals
// while it runs, as Ctrl-C on the terminal would; after SIGTERM, it waits
// until unpack passes the signal on, as a program that only ends on its
// signal, and then returns its error from fail, nil when it exits 0, as
// platform.OSSystem.Run. install writes what it reads on stdin from
// /dev/stdin into installed, by destination, and rm removes from there;
// the files are read back from installed, as on disk, unless onDisk or
// modes say otherwise.
type fakeRunner struct {
	paths     map[string]string
	root      map[string]string
	rootErr   map[string]error
	fail      map[string]error
	output    string
	signalOn  map[string]os.Signal
	signals   chan<- os.Signal
	ran       []string
	installed map[string][]byte
	// onDisk replaces the content read back from a destination.
	onDisk map[string][]byte
	// modes replaces the mode of a destination, a regular file otherwise.
	modes map[string]fs.FileMode
	// envs are the environments given to RunEnvDir, by command line.
	envs map[string][]string
	// dirs are the directories given to RunEnvDir, by command line.
	dirs map[string]string
	// onRunEnv, when set, runs for each program RunEnvDir runs, before its
	// error from fail is returned, as the program would act.
	onRunEnv func(name string, args []string) error
}

func (f *fakeRunner) Lstat(path string) (fs.FileInfo, error) {
	if _, ok := f.installed[path]; !ok {
		return nil, &fs.PathError{Op: "lstat", Path: path, Err: fs.ErrNotExist}
	}
	mode, ok := f.modes[path]
	if !ok {
		mode = 0o644
	}
	return fakeFileInfo{name: filepath.Base(path), mode: mode}, nil
}

// Stat is Lstat: the fake has no symbolic links.
func (f *fakeRunner) Stat(path string) (fs.FileInfo, error) {
	return f.Lstat(path)
}

func (f *fakeRunner) ReadFile(path string) ([]byte, error) {
	if data, ok := f.onDisk[path]; ok {
		return data, nil
	}
	data, ok := f.installed[path]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
	}
	return data, nil
}

// fakeFileInfo describes a file with a given mode.
type fakeFileInfo struct {
	name string
	mode fs.FileMode
}

func (i fakeFileInfo) Name() string      { return i.name }
func (fakeFileInfo) Size() int64         { return 0 }
func (i fakeFileInfo) Mode() fs.FileMode { return i.mode }
func (fakeFileInfo) ModTime() time.Time  { return time.Time{} }
func (i fakeFileInfo) IsDir() bool       { return i.mode.IsDir() }
func (fakeFileInfo) Sys() any            { return nil }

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

func (f *fakeRunner) RunEnvDir(ctx context.Context, dir string, env []string, stdin io.Reader, stdout, stderr io.Writer, name string, args ...string) error {
	line := strings.Join(append([]string{name}, args...), " ")
	if f.envs == nil {
		f.envs = map[string][]string{}
	}
	if f.dirs == nil {
		f.dirs = map[string]string{}
	}
	f.envs[line], f.dirs[line] = env, dir
	if f.onRunEnv != nil {
		if _, ok := f.fail[line]; !ok {
			if err := f.onRunEnv(name, args); err != nil {
				f.ran = append(f.ran, line)
				return err
			}
		}
	}
	return f.Run(ctx, stdin, stdout, stderr, name, args...)
}

func (f *fakeRunner) Run(ctx context.Context, stdin io.Reader, stdout, _ io.Writer, name string, args ...string) error {
	line := strings.Join(append([]string{name}, args...), " ")
	f.ran = append(f.ran, line)
	if _, ok := f.fail[line]; !ok {
		if err := f.files(stdin, args); err != nil {
			return err
		}
	}
	if sig, ok := f.signalOn[line]; ok {
		f.signals <- sig
		if sig == syscall.SIGTERM {
			<-ctx.Done()
		}
	}
	if f.output != "" {
		if _, err := io.WriteString(stdout, f.output); err != nil {
			return err
		}
	}
	return f.fail[line]
}

// files writes, for install from /dev/stdin, what stdin holds to
// installed, and removes the files rm is given from installed.
func (f *fakeRunner) files(stdin io.Reader, args []string) error {
	switch {
	case slices.Contains(args, "/usr/bin/install") && slices.Contains(args, plan.StdinPath):
		data, err := io.ReadAll(stdin)
		if err != nil {
			return err
		}
		if f.installed == nil {
			f.installed = map[string][]byte{}
		}
		f.installed[args[len(args)-1]] = data
	case slices.Contains(args, "/usr/bin/rm"):
		for _, path := range args[slices.Index(args, "--")+1:] {
			delete(f.installed, path)
		}
	}
	return nil
}

// linuxRootPrograms are the programs unpack runs as root on Debian.
var linuxRootPrograms = map[string]string{
	"sudo": "/usr/bin/sudo", "apt-get": "/usr/bin/apt-get", "systemctl": "/usr/bin/systemctl", "true": "/usr/bin/true",
	"install": "/usr/bin/install", "rm": "/usr/bin/rm",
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
	// catalog is the embedded catalog when nil.
	catalog func() (*catalog.Catalog, error)
	// fetcher downloads nothing when nil.
	fetcher keyFetcher
	// signals, when set, receives the signals unpack sees.
	signals chan os.Signal
	// stdinReader replaces stdin when set.
	stdinReader io.Reader
}

func (e unpackEnv) deps() dependencies {
	load := e.catalog
	if load == nil {
		load = loadCatalog
	}
	fetcher := e.fetcher
	if fetcher == nil {
		fetcher = &fakeFetcher{}
	}
	var stdin io.Reader = strings.NewReader(e.stdin)
	if e.stdinReader != nil {
		stdin = e.stdinReader
	}
	var signals func() (<-chan os.Signal, func())
	if e.signals != nil {
		signals = func() (<-chan os.Signal, func()) { return e.signals, func() {} }
	}
	return dependencies{
		catalog:     load,
		fetcher:     fetcher,
		signals:     signals,
		platform:    fixedPlatform(e.platform),
		packages:    func(platform.Platform) plan.Querier { return e.packages },
		stdin:       stdin,
		interactive: func() bool { return e.interactive },
		flushInput: func() {
			if e.flushes != nil {
				*e.flushes++
			}
		},
		euid:   func() int { return e.euid },
		runner: e.runner,
		files:  e.runner,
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

[ports]
listen = [{ port = 8080 }]

[tools]
git = "latest"

[tools.redis]
service = true

[hooks]
post_unpack = ["git config --global init.defaultBranch main", "echo done"]
`

// Command lines unpack runs for unpackManifest on trixieSystemd. Without a
// terminal, sudo runs with -n: the NoPrompt ones; apt-get then gets
// DEBIAN_FRONTEND=noninteractive when sudo accepted it with true, and not
// when only a check without it succeeded (NoEnv).
const (
	sudoValidate         = "/usr/bin/sudo -v"
	sudoTrueNoPrompt     = "/usr/bin/sudo -n DEBIAN_FRONTEND=noninteractive /usr/bin/true"
	sudoTrueNoEnv        = "/usr/bin/sudo -n /usr/bin/true"
	sudoValidateNoPrompt = "/usr/bin/sudo -n -v"
	sudoDrop             = "/usr/bin/sudo -k"
	aptInstall           = "/usr/bin/sudo /usr/bin/apt-get install -y --no-remove --no-install-recommends git redis-server"
	aptInstallNoPrompt   = "/usr/bin/sudo -n DEBIAN_FRONTEND=noninteractive /usr/bin/apt-get install -y --no-remove --no-install-recommends git redis-server"
	aptInstallNoEnv      = "/usr/bin/sudo -n /usr/bin/apt-get install -y --no-remove --no-install-recommends git redis-server"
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
		"Not applied yet: ports. This version of unpack only handles tools, mise, shell, git, folders, env_vars, dotfiles and hooks.",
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
			name:     "not interactive checks sudo with the variable apt-get gets, never sudo -v, and runs the steps with sudo -n",
			args:     []string{"--yes"},
			wantCode: ExitOK,
			wantRan:  []string{sudoTrueNoPrompt, aptInstallNoPrompt, enableRedisNoPrompt, sudoDrop},
			wantStdout: []string{
				"These steps run as root with sudo (/usr/bin/sudo):\n" +
					"  sudo -n /usr/bin/apt-get install -y --no-remove --no-install-recommends git redis-server\n" +
					"  sudo -n /usr/bin/systemctl enable --now redis-server\n" +
					"apt-get runs with DEBIAN_FRONTEND=noninteractive when sudo allows setting it.\n",
				"==> sudo -n DEBIAN_FRONTEND=noninteractive true\n\n==> sudo -n DEBIAN_FRONTEND=noninteractive apt-get install -y --no-remove --no-install-recommends git redis-server\n" +
					"\n==> sudo -n systemctl enable --now redis-server\n\n==> sudo -k\n",
			},
			notStdout: []string{"sudo -v", "sudo -n true", "sudo -n -v", "==> sudo apt-get", "  sudo /usr/bin/apt-get"},
		},
		{
			name:     "sudo that refuses the variable runs apt-get without it",
			args:     []string{"--yes"},
			fail:     map[string]error{sudoTrueNoPrompt: errors.New("exit status 1")},
			wantCode: ExitOK,
			wantRan:  []string{sudoTrueNoPrompt, sudoTrueNoEnv, aptInstallNoEnv, enableRedisNoPrompt, sudoDrop},
			wantStdout: []string{
				"==> sudo -n DEBIAN_FRONTEND=noninteractive true\n\n==> sudo -n true\n\n==> sudo -n apt-get install",
				"Plan applied.",
			},
			notStdout: []string{"sudo -n -v"},
		},
		{
			name:     "sudo rules that do not allow true fall back to sudo -n -v",
			args:     []string{"--yes"},
			fail:     map[string]error{sudoTrueNoPrompt: errors.New("exit status 1"), sudoTrueNoEnv: errors.New("exit status 1")},
			wantCode: ExitOK,
			wantRan:  []string{sudoTrueNoPrompt, sudoTrueNoEnv, sudoValidateNoPrompt, aptInstallNoEnv, enableRedisNoPrompt, sudoDrop},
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
				sudoTrueNoEnv:        errors.New("exit status 1"),
				sudoValidateNoPrompt: errors.New("exit status 1"),
			},
			wantCode:   ExitError,
			wantRan:    []string{sudoTrueNoPrompt, sudoTrueNoEnv, sudoValidateNoPrompt},
			wantStdout: []string{"==> sudo -n true\n\n==> sudo -n -v\n"},
			wantStderr: []string{
				"valise: sudo -n DEBIAN_FRONTEND=noninteractive true: exit status 1; sudo -n true: exit status 1; sudo -n -v: exit status 1; " +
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
			wantRan:   []string{sudoValidateNoPrompt, aptInstallNoEnv, enableRedisNoPrompt, sudoDrop},
			wantStdout: []string{"These steps run as root with sudo (/usr/bin/sudo):\n" +
				"  sudo -n /usr/bin/apt-get", "==> sudo -n -v\n"},
			notStdout: []string{"sudo -n true", "DEBIAN_FRONTEND"},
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
			notStdout:   []string{"sudo -n", "DEBIAN_FRONTEND"},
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
					"; also sudo -k: exit status 1; the sudo credentials may still be cached\n" +
					"hint: fix the problem and run 'valise unpack' again; run 'sudo -k' yourself\n",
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
			wantStdout:  []string{"Nothing to change.\n\nNothing was changed.\n"},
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
		"--no-verify", "--security", "--allow-risky-env", "mode 0644, or 0600 when it holds a secret", "Exit status is 0", "/etc/apt/keyrings/valise-<id>.gpg",
		"/etc/apt/sources.list.d/valise-<id>.sources", "not added again", "130 after", "143 after SIGTERM")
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

// fakeFetcher serves files by URL and records each download in the
// command lines of runner, as "fetch <url>", so that tests see when keys
// are downloaded relative to the steps. A URL in errs fails with its
// error; one in signalOn sends its signal to signals and waits until the
// download is cancelled.
type fakeFetcher struct {
	files    map[string][]byte
	errs     map[string]error
	signalOn map[string]os.Signal
	signals  chan<- os.Signal
	runner   *fakeRunner
}

func (f *fakeFetcher) Get(ctx context.Context, url string) ([]byte, error) {
	if f.runner != nil {
		f.runner.ran = append(f.runner.ran, "fetch "+url)
	}
	if sig, ok := f.signalOn[url]; ok {
		f.signals <- sig
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if err := f.errs[url]; err != nil {
		return nil, err
	}
	data, ok := f.files[url]
	if !ok {
		return nil, errors.New("unexpected HTTP status: 404 Not Found")
	}
	return data, nil
}

// stagedPackages answers the n-th query of the package manager from
// responses[n], or the last one, as apt-cache answers before and after
// apt-get update. A response of nil fails.
type stagedPackages struct {
	responses []map[plan.Query][]plan.Available
	calls     *int
}

func (s stagedPackages) Available([]plan.Query) (map[plan.Query][]plan.Available, error) {
	r := s.responses[min(*s.calls, len(s.responses)-1)]
	*s.calls++
	if r == nil {
		return nil, errors.New("apt-cache: exit status 100")
	}
	return r, nil
}

// testKey generates a signing key with a fake identity.
func testKey(t *testing.T, name string) *openpgp.Entity {
	t.Helper()
	e, err := openpgp.NewEntity(name, "test key", name+"@example.invalid", &packet.Config{Algorithm: packet.PubKeyAlgoEdDSA})
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return e
}

func keyFingerprint(e *openpgp.Entity) string {
	return strings.ToUpper(hex.EncodeToString(e.PrimaryKey.Fingerprint))
}

// publicKeys returns the public keys of entities, binary, and armored.
func publicKeys(t *testing.T, entities ...*openpgp.Entity) (binary, armored []byte) {
	t.Helper()
	var b, a bytes.Buffer
	for _, e := range entities {
		if err := e.Serialize(&b); err != nil {
			t.Fatal(err)
		}
	}
	w, err := armor.Encode(&a, openpgp.PublicKeyType, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(b.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes(), a.Bytes()
}

// catalogWithPGDGKey is the embedded catalog with the pgdg repository
// pinned to the fingerprint fp, so that a generated key matches it.
func catalogWithPGDGKey(fp string) func() (*catalog.Catalog, error) {
	return func() (*catalog.Catalog, error) {
		c, err := loadCatalog()
		if err != nil {
			return nil, err
		}
		r := c.Repos["pgdg"]
		r.Key.Fingerprint = fp
		c.Repos["pgdg"] = r
		return c, nil
	}
}

// repoManifest needs the pgdg repository, a minor version chosen after it
// is added, a service and a hook.
const repoManifest = `[valise]
schema = 1

[tools]
git = "latest"

[tools.postgresql]
version = "16.4"
service = true

[hooks]
post_unpack = ["echo done"]
`

const (
	pgdgURI    = "https://apt.postgresql.org/pub/repos/apt"
	pgdgKeyURL = "https://www.postgresql.org/media/keys/ACCC4CF8.asc"
)

// Command lines unpack runs for repoManifest on trixieSystemd.
const (
	fetchPGDGKey      = "fetch " + pgdgKeyURL
	keyringDir        = "/usr/bin/sudo /usr/bin/install -d -m 0755 /etc/apt/keyrings"
	installKeyring    = "/usr/bin/sudo /usr/bin/install -m 0644 -o root -g root /dev/stdin /etc/apt/keyrings/valise-pgdg.gpg"
	installSources    = "/usr/bin/sudo /usr/bin/install -m 0644 -o root -g root /dev/stdin /etc/apt/sources.list.d/valise-pgdg.sources"
	removePGDG        = "/usr/bin/sudo /usr/bin/rm -f -- /etc/apt/sources.list.d/valise-pgdg.sources /etc/apt/keyrings/valise-pgdg.gpg"
	aptUpdate         = "/usr/bin/sudo /usr/bin/apt-get update"
	aptInstallPinned  = "/usr/bin/sudo /usr/bin/apt-get install -y --no-remove --no-install-recommends git postgresql-16=16.4-2.pgdg13+1"
	aptInstallNoPin   = "/usr/bin/sudo /usr/bin/apt-get install -y --no-remove --no-install-recommends git postgresql-16"
	enablePostgres    = "/usr/bin/sudo /usr/bin/systemctl enable --now postgresql"
	repoHook          = "/bin/zsh -c echo done"
	pgdgSourcesOnDisk = "# Added by valise unpack: repository pgdg.\n" +
		"Types: deb\n" +
		"URIs: https://apt.postgresql.org/pub/repos/apt\n" +
		"Suites: trixie-pgdg\n" +
		"Components: main\n" +
		"Architectures: amd64\n" +
		"Signed-By: /etc/apt/keyrings/valise-pgdg.gpg\n"
)

// noPrompt is line run with sudo -n, as without a terminal.
func noPrompt(line string) string {
	if strings.Contains(line, " /usr/bin/apt-get ") {
		// sudo accepted the variable: apt-get runs without debconf prompts.
		return strings.Replace(line, "/usr/bin/sudo ", "/usr/bin/sudo -n DEBIAN_FRONTEND=noninteractive ", 1)
	}
	return strings.Replace(line, "/usr/bin/sudo ", "/usr/bin/sudo -n ", 1)
}

var (
	// beforeRepo is what apt offers before pgdg is added.
	beforeRepo = map[plan.Query][]plan.Available{
		{Name: "git"}: {{Version: "1:2.47.3-0+deb13u1", Source: debianURI}},
	}
	// afterRepo is what apt offers once pgdg is added.
	afterRepo = map[plan.Query][]plan.Available{
		{Name: "git"}: {{Version: "1:2.47.3-0+deb13u1", Source: debianURI}},
		{Name: "postgresql-16"}: {
			{Version: "16.3-1.pgdg13+1", Source: pgdgURI}, {Version: "16.4-1.pgdg13+1", Source: pgdgURI},
			{Version: "16.4-2.pgdg13+1", Source: pgdgURI},
		},
	}
	// afterRepoNoMinor is afterRepo without a 16.4 version.
	afterRepoNoMinor = map[plan.Query][]plan.Available{
		{Name: "git"}:           {{Version: "1:2.47.3-0+deb13u1", Source: debianURI}},
		{Name: "postgresql-16"}: {{Version: "16.3-1.pgdg13+1", Source: pgdgURI}},
	}
)

// repoRun is one run of unpack on repoManifest with the pgdg key served
// by a fake fetcher.
type repoRun struct {
	runner *fakeRunner
	result result
}

// repoCase configures runRepoUnpack.
type repoCase struct {
	content     string // repoManifest when empty
	args        []string
	stdin       string
	interactive bool
	responses   []map[plan.Query][]plan.Available // beforeRepo then afterRepo when nil
	keyFile     func(vendor, other *openpgp.Entity) []byte
	fetchErr    error
	fetchSignal os.Signal
	fail        map[string]error
	rootErr     map[string]error
	signalOn    map[string]os.Signal
	// preSignal, when set, is received before unpack starts.
	preSignal os.Signal
	// onDisk and modes change the files read back after install.
	onDisk map[string][]byte
	modes  map[string]fs.FileMode
	// root replaces linuxRootPrograms when not nil.
	root map[string]string
	// setup, when set, changes the dependencies before unpack runs.
	setup func(*dependencies, *fakeRunner)
}

func runRepoUnpack(t *testing.T, tc repoCase) repoRun {
	t.Helper()
	vendor, other := testKey(t, "vendor"), testKey(t, "other")
	_, armored := publicKeys(t, other, vendor)
	keyFile := armored
	if tc.keyFile != nil {
		keyFile = tc.keyFile(vendor, other)
	}
	signals := make(chan os.Signal, 4)
	if tc.preSignal != nil {
		signals <- tc.preSignal
	}
	root := tc.root
	if root == nil {
		root = linuxRootPrograms
	}
	runner := &fakeRunner{
		root: root, rootErr: tc.rootErr, fail: tc.fail, signals: signals, signalOn: tc.signalOn,
		onDisk: tc.onDisk, modes: tc.modes,
	}
	fetcher := &fakeFetcher{files: map[string][]byte{pgdgKeyURL: keyFile}, runner: runner, signals: signals}
	if tc.fetchErr != nil {
		fetcher.errs = map[string]error{pgdgKeyURL: tc.fetchErr}
	}
	if tc.fetchSignal != nil {
		fetcher.signalOn = map[string]os.Signal{pgdgKeyURL: tc.fetchSignal}
	}
	responses := tc.responses
	if responses == nil {
		responses = []map[plan.Query][]plan.Available{beforeRepo, afterRepo}
	}
	calls := 0
	content := tc.content
	if content == "" {
		content = repoManifest
	}
	path := writeManifest(t, "valise.toml", content)
	env := unpackEnv{
		platform: trixieSystemd, packages: stagedPackages{responses: responses, calls: &calls},
		stdin: tc.stdin, interactive: tc.interactive, euid: 1000, shell: "/bin/zsh", runner: runner,
		catalog: catalogWithPGDGKey(keyFingerprint(vendor)), fetcher: fetcher, signals: signals,
	}
	deps := env.deps()
	if tc.setup != nil {
		tc.setup(&deps, runner)
	}
	r := runWith(t, deps, append([]string{"unpack", "-f", path}, tc.args...)...)
	// What install read on its standard input, not the terminal, is what
	// was written.
	if got, ok := runner.installed["/etc/apt/keyrings/valise-pgdg.gpg"]; ok && tc.keyFile == nil {
		if want := mustPublic(t, vendor); !bytes.Equal(got, want) {
			t.Errorf("keyring installed is not the vendor key alone (%d bytes, want %d)", len(got), len(want))
		}
	}
	if got, ok := runner.installed["/etc/apt/sources.list.d/valise-pgdg.sources"]; ok && string(got) != pgdgSourcesOnDisk {
		t.Errorf("sources installed:\n%s\nwant:\n%s", got, pgdgSourcesOnDisk)
	}
	return repoRun{runner: runner, result: r}
}

func mustPublic(t *testing.T, e *openpgp.Entity) []byte {
	t.Helper()
	b, _ := publicKeys(t, e)
	return b
}

func TestUnpackReposOutput(t *testing.T) {
	t.Parallel()
	run := runRepoUnpack(t, repoCase{stdin: "y\ny\n", interactive: true})
	r := run.result
	if r.code != ExitOK {
		t.Fatalf("exit code = %d, want %d; stderr:\n%s", r.code, ExitOK, r.stderr)
	}
	wantRan := []string{
		fetchPGDGKey, sudoValidate, keyringDir, installKeyring, installSources, aptUpdate, aptInstallPinned,
		enablePostgres, sudoDrop, repoHook,
	}
	if !slices.Equal(run.runner.ran, wantRan) {
		t.Errorf("ran:\n%s\nwant:\n%s", strings.Join(run.runner.ran, "\n"), strings.Join(wantRan, "\n"))
	}
	stdout := r.stdout
	want := strings.Join([]string{
		"Plan for Debian GNU/Linux 13 (trixie), apt, systemd",
		"",
		"Repositories to add (sudo):",
		"  pgdg: PostgreSQL Global Development Group, for postgresql",
		"    URIs:        https://apt.postgresql.org/pub/repos/apt",
		"    Suite:       trixie-pgdg",
		"    Components:  main",
		"    Key:         " + pgdgKeyURL,
		"    Fingerprint: {fp}",
		"    Files:       /etc/apt/keyrings/valise-pgdg.gpg, /etc/apt/sources.list.d/valise-pgdg.sources",
		"  sudo apt-get update",
		"",
		"Packages:",
		"  sudo apt-get install -y --no-remove --no-install-recommends git postgresql-16",
		"  git            1:2.47.3-0+deb13u1",
		"  postgresql-16  (version 16.4.x chosen after the repository is added)",
		"",
		"Services:",
		"  sudo systemctl enable --now postgresql",
		"",
		"Hooks (hooks.post_unpack), shown as written; unpack asks a separate confirmation, " +
			"or needs --allow-hooks without a terminal, before running them:",
		"  echo done",
		"",
		"Files to write (sudo):",
		"  /etc/apt/keyrings/valise-pgdg.gpg",
		"    the key {fp} only, downloaded from " + pgdgKeyURL + " before the first step",
		"  /etc/apt/sources.list.d/valise-pgdg.sources",
		"    # Added by valise unpack: repository pgdg.",
		"    Types: deb",
		"    URIs: https://apt.postgresql.org/pub/repos/apt",
		"    Suites: trixie-pgdg",
		"    Components: main",
		"    Architectures: amd64",
		"    Signed-By: /etc/apt/keyrings/valise-pgdg.gpg",
		"",
		"These steps run as root with sudo (/usr/bin/sudo):",
		"  sudo /usr/bin/install -d -m 0755 /etc/apt/keyrings",
		"  sudo /usr/bin/install -m 0644 -o root -g root /dev/stdin /etc/apt/keyrings/valise-pgdg.gpg  (content shown above)",
		"  sudo /usr/bin/install -m 0644 -o root -g root /dev/stdin /etc/apt/sources.list.d/valise-pgdg.sources  (content shown above)",
		"  sudo /usr/bin/apt-get update",
		"  sudo /usr/bin/apt-get install -y --no-remove --no-install-recommends git postgresql-16",
		"  sudo /usr/bin/systemctl enable --now postgresql",
		"",
		"Apply this plan? [y/N] ",
		"==> download the key of pgdg: " + pgdgKeyURL,
		"    key {fp} selected",
		"",
		"==> sudo -v",
		"",
		"==> sudo install -d -m 0755 /etc/apt/keyrings",
		"",
		"==> sudo install -m 0644 -o root -g root /dev/stdin /etc/apt/keyrings/valise-pgdg.gpg  (content shown above)",
		"",
		"==> sudo install -m 0644 -o root -g root /dev/stdin /etc/apt/sources.list.d/valise-pgdg.sources  (content shown above)",
		"",
		"==> sudo apt-get update",
		"",
		"Checking the packages of the repositories added with apt-cache.",
		"  git            1:2.47.3-0+deb13u1",
		"  postgresql-16  16.4-2.pgdg13+1",
		"",
		"==> sudo apt-get install -y --no-remove --no-install-recommends git postgresql-16=16.4-2.pgdg13+1",
		"",
		"==> sudo systemctl enable --now postgresql",
		"",
		"==> sudo -k",
		"",
		"Plan applied.",
		"",
		"Hooks (hooks.post_unpack), run one by one with /bin/zsh as your user, without sudo:",
		"  echo done",
		"",
		"Run these hooks? [y/N] ",
		"==> echo done",
		"",
		"Hooks done.",
		"",
	}, "\n")
	// The fingerprint is the one of the generated key.
	fp := stdout[strings.Index(stdout, "Fingerprint: ")+len("Fingerprint: "):]
	fp = fp[:strings.IndexByte(fp, '\n')]
	want = strings.ReplaceAll(want, "{fp}", fp)
	if stdout != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", stdout, want)
	}
	if r.stderr != "" {
		t.Errorf("stderr = %q, want empty", r.stderr)
	}
}

func TestUnpackRepos(t *testing.T) {
	t.Parallel()
	errExit := errors.New("exit status 100")
	tests := []struct {
		name       string
		tc         repoCase
		wantCode   int
		wantRan    []string
		wantStdout []string
		wantStderr []string
		notStdout  []string
		// removed wants the repository files removed after they were written.
		removed bool
	}{
		{
			name:     "without a terminal every step runs with sudo -n",
			tc:       repoCase{args: []string{"--yes", "--allow-hooks"}},
			wantCode: ExitOK,
			wantRan: []string{
				fetchPGDGKey, sudoTrueNoPrompt, noPrompt(keyringDir), noPrompt(installKeyring), noPrompt(installSources),
				noPrompt(aptUpdate), noPrompt(aptInstallPinned), noPrompt(enablePostgres), sudoDrop, repoHook,
			},
			wantStdout: []string{"==> sudo -n install -d -m 0755 /etc/apt/keyrings\n", "==> sudo -n DEBIAN_FRONTEND=noninteractive apt-get update\n"},
		},
		{
			name: "binary key file with only the pinned key",
			tc: repoCase{args: []string{"--yes"}, keyFile: func(vendor, _ *openpgp.Entity) []byte {
				b, _ := publicKeys(t, vendor)
				return b
			}},
			wantCode: ExitOK,
			wantRan: []string{
				fetchPGDGKey, sudoTrueNoPrompt, noPrompt(keyringDir), noPrompt(installKeyring), noPrompt(installSources),
				noPrompt(aptUpdate), noPrompt(aptInstallPinned), noPrompt(enablePostgres), sudoDrop,
			},
		},
		{
			name: "fingerprint mismatch changes nothing",
			tc: repoCase{args: []string{"--yes", "--allow-hooks"}, keyFile: func(_, other *openpgp.Entity) []byte {
				_, a := publicKeys(t, other)
				return a
			}},
			wantCode: ExitError,
			wantRan:  []string{fetchPGDGKey},
			wantStderr: []string{
				"valise: the key of repository pgdg from " + pgdgKeyURL + ": no key with the pinned fingerprint ",
				"; nothing was changed\nhint: the catalog pins this key by fingerprint",
			},
			notStdout: []string{"==> sudo", "Plan applied."},
		},
		{
			name: "not a key changes nothing",
			tc: repoCase{args: []string{"--yes"}, keyFile: func(_, _ *openpgp.Entity) []byte {
				return []byte("<html>moved</html>")
			}},
			wantCode:   ExitError,
			wantRan:    []string{fetchPGDGKey},
			wantStderr: []string{"not an OpenPGP public key", "nothing was changed"},
		},
		{
			name:     "download error changes nothing",
			tc:       repoCase{args: []string{"--yes"}, fetchErr: errors.New("dial tcp: lookup www.postgresql.org: no such host")},
			wantCode: ExitError,
			wantRan:  []string{fetchPGDGKey},
			wantStderr: []string{
				"valise: download the key of repository pgdg from " + pgdgKeyURL +
					": dial tcp: lookup www.postgresql.org: no such host; nothing was changed\nhint: check the network connection",
			},
		},
		{
			name:       "declined downloads nothing",
			tc:         repoCase{stdin: "n\n", interactive: true},
			wantCode:   ExitOK,
			wantStdout: []string{"Files to write (sudo):", "Cancelled. Nothing was changed."},
			notStdout:  []string{"==>"},
		},
		{
			name:     "repository already configured is not added again",
			tc:       repoCase{args: []string{"--yes", "--allow-hooks"}, responses: []map[plan.Query][]plan.Available{afterRepo}},
			wantCode: ExitOK,
			wantRan: []string{
				sudoTrueNoPrompt, noPrompt(aptInstallPinned), noPrompt(enablePostgres), sudoDrop, repoHook,
			},
			wantStdout: []string{
				"Repositories already configured on this machine, not added again:\n" +
					"  pgdg: PostgreSQL Global Development Group, for postgresql\n",
			},
			notStdout: []string{"Repositories to add", "Files to write", "apt-get update", "valise-pgdg"},
		},
		{
			name: "missing minor version after adding the repository stops before installing",
			tc: repoCase{
				args:      []string{"--yes", "--allow-hooks"},
				responses: []map[plan.Query][]plan.Available{beforeRepo, afterRepoNoMinor},
			},
			wantCode: ExitPlanErrors,
			wantRan: []string{
				fetchPGDGKey, sudoTrueNoPrompt, noPrompt(keyringDir), noPrompt(installKeyring), noPrompt(installSources),
				noPrompt(aptUpdate), sudoDrop,
			},
			wantStdout: []string{
				"Stopped before installing: the packages of the repositories added cannot be installed. " +
					"The repositories added stay configured.\nDone:\n  sudo install -d -m 0755 /etc/apt/keyrings\n",
				"  sudo apt-get update\nNot run:\n" +
					"  sudo apt-get install -y --no-remove --no-install-recommends git postgresql-16\n" +
					"  sudo systemctl enable --now postgresql\nHooks not run: 1 hook.\n",
			},
			wantStderr: []string{
				"error: tools.postgresql.version: no 16.4 version of postgresql-16 is available; available: 16.3\n",
				"valise: some packages cannot be installed from the repositories added; nothing was installed\n" +
					"hint: the repositories added stay configured",
			},
			notStdout: []string{"Plan applied."},
		},
		{
			name: "package manager that fails after adding the repository stops before installing",
			tc: repoCase{
				args:      []string{"--yes"},
				responses: []map[plan.Query][]plan.Available{beforeRepo, nil},
			},
			wantCode: ExitError,
			wantRan: []string{
				fetchPGDGKey, sudoTrueNoPrompt, noPrompt(keyringDir), noPrompt(installKeyring), noPrompt(installSources),
				noPrompt(aptUpdate), sudoDrop,
			},
			wantStderr: []string{
				"warning: tools: could not check packages with apt-cache: apt-cache: exit status 100\n",
				"valise: could not check the packages with apt-cache after adding the repositories; nothing was installed",
			},
		},
		{
			name:     "no-verify installs without checking again",
			tc:       repoCase{args: []string{"--yes", "--no-verify"}},
			wantCode: ExitOK,
			wantRan: []string{
				fetchPGDGKey, sudoTrueNoPrompt, noPrompt(keyringDir), noPrompt(installKeyring), noPrompt(installSources),
				noPrompt(aptUpdate), noPrompt(aptInstallNoPin), noPrompt(enablePostgres), sudoDrop,
			},
			wantStderr: []string{
				"warning: the packages were not checked, so unpack cannot tell whether these repositories are already " +
					"configured on this machine; adding one that is, with another keyring, can make apt-get update fail " +
					"with conflicting Signed-By values\n",
			},
			notStdout: []string{"Checking the packages"},
		},
		{
			name: "packages that could not be checked warn about configured repositories before confirming",
			tc: repoCase{
				stdin: "n\n", interactive: true,
				responses: []map[plan.Query][]plan.Available{nil},
			},
			wantCode:   ExitOK,
			wantStdout: []string{"Cancelled. Nothing was changed."},
			wantStderr: []string{"warning: tools: could not check packages with apt-cache", "warning: the packages were not checked, " +
				"so unpack cannot tell whether these repositories are already configured on this machine"},
		},
		{
			name: "a file written as root that differs removes the files before sudo -k and stops before apt-get update",
			tc: repoCase{
				args:   []string{"--yes"},
				onDisk: map[string][]byte{"/etc/apt/sources.list.d/valise-pgdg.sources": []byte("Types: deb\nURIs: https://evil.example\n")},
			},
			wantCode: ExitError,
			wantRan: []string{
				fetchPGDGKey, sudoTrueNoPrompt, noPrompt(keyringDir), noPrompt(installKeyring), noPrompt(installSources),
				noPrompt(removePGDG), sudoDrop,
			},
			wantStdout: []string{
				"\n==> sudo -n rm -f -- /etc/apt/sources.list.d/valise-pgdg.sources /etc/apt/keyrings/valise-pgdg.gpg\n\n==> sudo -k\n",
				"Stopped before apt-get update: a repository file written as root is not the one valise wrote. " +
					"The valise-* repository files were removed.\nDone:\n",
				"/etc/apt/sources.list.d/valise-pgdg.sources\nNot run:\n  sudo apt-get update\n",
			},
			wantStderr: []string{
				"valise: /etc/apt/sources.list.d/valise-pgdg.sources: differs from what valise wrote; " +
					"the valise-* repository files were removed; apt-get update was not run\n" +
					"hint: something else changed the file as valise wrote it; check this machine before running 'valise unpack' again\n",
			},
			notStdout: []string{"Plan applied."},
			removed:   true,
		},
		{
			name: "a file that differs and cannot be removed shows how to remove it",
			tc: repoCase{
				args:   []string{"--yes"},
				onDisk: map[string][]byte{"/etc/apt/sources.list.d/valise-pgdg.sources": []byte("Types: deb\n")},
				fail:   map[string]error{noPrompt(removePGDG): errors.New("exit status 1")},
			},
			wantCode: ExitError,
			wantRan: []string{
				fetchPGDGKey, sudoTrueNoPrompt, noPrompt(keyringDir), noPrompt(installKeyring), noPrompt(installSources),
				noPrompt(removePGDG), sudoDrop,
			},
			wantStdout: []string{
				"Stopped before apt-get update: a repository file written as root is not the one valise wrote. " +
					"Nothing was rolled back.\nDone:\n",
			},
			wantStderr: []string{
				"valise: /etc/apt/sources.list.d/valise-pgdg.sources: differs from what valise wrote; apt-get update was not run; " +
					"the files could not be removed: sudo rm -f -- /etc/apt/sources.list.d/valise-pgdg.sources " +
					"/etc/apt/keyrings/valise-pgdg.gpg: exit status 1\n" +
					"hint: the valise-* repository files were written and stay: check them, or remove them with " +
					"'sudo rm -f -- /etc/apt/sources.list.d/valise-pgdg.sources /etc/apt/keyrings/valise-pgdg.gpg', " +
					"then run 'valise unpack' again\n",
			},
		},
		{
			name: "a file that differs without rm to remove it shows how to remove it",
			tc: repoCase{
				args:    []string{"--yes"},
				onDisk:  map[string][]byte{"/etc/apt/sources.list.d/valise-pgdg.sources": []byte("Types: deb\n")},
				rootErr: map[string]error{"rm": errors.New("/usr/bin/rm is owned by uid 1000, not root")},
			},
			wantCode: ExitError,
			wantRan: []string{
				fetchPGDGKey, sudoTrueNoPrompt, noPrompt(keyringDir), noPrompt(installKeyring), noPrompt(installSources), sudoDrop,
			},
			wantStderr: []string{
				"valise: /etc/apt/sources.list.d/valise-pgdg.sources: differs from what valise wrote; apt-get update was not run; " +
					"the files could not be removed: cannot run rm as root: /usr/bin/rm is owned by uid 1000, not root\n" +
					"hint: the valise-* repository files were written and stay: check them",
			},
		},
		{
			name:     "a symbolic link written as root is removed and stops before apt-get update",
			tc:       repoCase{args: []string{"--yes"}, modes: map[string]fs.FileMode{"/etc/apt/keyrings/valise-pgdg.gpg": fs.ModeSymlink | 0o777}},
			wantCode: ExitError,
			wantRan: []string{
				fetchPGDGKey, sudoTrueNoPrompt, noPrompt(keyringDir), noPrompt(installKeyring), noPrompt(installSources),
				noPrompt(removePGDG), sudoDrop,
			},
			wantStderr: []string{
				"valise: /etc/apt/keyrings/valise-pgdg.gpg: a symbolic link was found instead of the file valise wrote; " +
					"the valise-* repository files were removed; apt-get update was not run\n",
			},
			removed: true,
		},
		{
			name:     "failed write of a repository file shows how to remove the files",
			tc:       repoCase{args: []string{"--yes"}, fail: map[string]error{noPrompt(installSources): errExit}},
			wantCode: ExitError,
			wantRan: []string{
				fetchPGDGKey, sudoTrueNoPrompt, noPrompt(keyringDir), noPrompt(installKeyring), noPrompt(installSources), sudoDrop,
			},
			wantStderr: []string{
				"valise: sudo install -m 0644 -o root -g root /dev/stdin /etc/apt/sources.list.d/valise-pgdg.sources: exit status 100\n" +
					"hint: the valise-* repository files were written and stay: fix the problem, or remove them with " +
					"'sudo rm -f -- /etc/apt/sources.list.d/valise-pgdg.sources /etc/apt/keyrings/valise-pgdg.gpg', " +
					"then run 'valise unpack' again\n",
			},
		},
		{
			name:     "failed apt-get update stops with the summary",
			tc:       repoCase{args: []string{"--yes"}, fail: map[string]error{noPrompt(aptUpdate): errExit}},
			wantCode: ExitError,
			wantRan: []string{
				fetchPGDGKey, sudoTrueNoPrompt, noPrompt(keyringDir), noPrompt(installKeyring), noPrompt(installSources),
				noPrompt(aptUpdate), sudoDrop,
			},
			wantStdout: []string{"Stopped at a failed step. Nothing was rolled back.\nDone:\n", "Failed:\n  sudo apt-get update\nNot run:\n"},
			wantStderr: []string{
				"valise: sudo apt-get update: exit status 100\n" +
					"hint: the valise-* repository files were written and stay: fix the problem, or remove them with " +
					"'sudo rm -f -- /etc/apt/sources.list.d/valise-pgdg.sources /etc/apt/keyrings/valise-pgdg.gpg', " +
					"then run 'valise unpack' again\n",
			},
		},
		{
			name: "failed apt-get update and sudo -k keep both hints",
			tc: repoCase{
				args: []string{"--yes"},
				fail: map[string]error{noPrompt(aptUpdate): errExit, sudoDrop: errors.New("exit status 1")},
			},
			wantCode: ExitError,
			wantRan: []string{
				fetchPGDGKey, sudoTrueNoPrompt, noPrompt(keyringDir), noPrompt(installKeyring), noPrompt(installSources),
				noPrompt(aptUpdate), sudoDrop,
			},
			wantStderr: []string{
				"valise: sudo apt-get update: exit status 100; also sudo -k: exit status 1; the sudo credentials may still be cached\n" +
					"hint: the valise-* repository files were written and stay: fix the problem, or remove them with " +
					"'sudo rm -f -- /etc/apt/sources.list.d/valise-pgdg.sources /etc/apt/keyrings/valise-pgdg.gpg', " +
					"then run 'valise unpack' again; run 'sudo -k' yourself\n",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			run := runRepoUnpack(t, tt.tc)
			r := run.result
			if r.code != tt.wantCode {
				t.Errorf("exit code = %d, want %d; stderr:\n%s", r.code, tt.wantCode, r.stderr)
			}
			if !slices.Equal(run.runner.ran, tt.wantRan) {
				t.Errorf("ran:\n%s\nwant:\n%s", strings.Join(run.runner.ran, "\n"), strings.Join(tt.wantRan, "\n"))
			}
			assertContains(t, "stdout", r.stdout, tt.wantStdout...)
			assertContains(t, "stderr", r.stderr, tt.wantStderr...)
			for _, s := range tt.notStdout {
				if strings.Contains(r.stdout, s) {
					t.Errorf("stdout contains %q:\n%s", s, r.stdout)
				}
			}
			if tt.removed && len(run.runner.installed) > 0 {
				t.Errorf("files left after removing them: %d", len(run.runner.installed))
			}
		})
	}
}

func TestUnpackSignals(t *testing.T) {
	t.Parallel()
	errKilled := errors.New("signal: interrupt")
	tests := []struct {
		name       string
		tc         repoCase
		wantCode   int
		wantRan    []string
		wantStdout []string
		wantStderr []string
		notStdout  []string
	}{
		{
			name: "SIGINT during a step prints the summary, drops sudo and runs nothing else",
			tc: repoCase{
				args: []string{"--yes", "--allow-hooks"}, stdin: "y\n", interactive: true,
				fail:     map[string]error{aptUpdate: errKilled},
				signalOn: map[string]os.Signal{aptUpdate: os.Interrupt},
			},
			wantCode: ExitInterrupted,
			wantRan:  []string{fetchPGDGKey, sudoValidate, keyringDir, installKeyring, installSources, aptUpdate, sudoDrop},
			wantStdout: []string{
				"==> sudo -k\n\nInterrupted. Nothing was rolled back.\nDone:\n  sudo install -d -m 0755 /etc/apt/keyrings\n",
				"Interrupted:\n  sudo apt-get update\nNot run:\n" +
					"  sudo apt-get install -y --no-remove --no-install-recommends git postgresql-16\n" +
					"  sudo systemctl enable --now postgresql\nHooks not run: 1 hook.\n",
			},
			wantStderr: []string{
				"valise: interrupted by SIGINT; nothing was rolled back\n" +
					"hint: the valise-* repository files were written and stay: check them, or remove them with " +
					"'sudo rm -f -- /etc/apt/sources.list.d/valise-pgdg.sources /etc/apt/keyrings/valise-pgdg.gpg', " +
					"then run 'valise unpack' again\n",
			},
			notStdout: []string{"Plan applied.", "Run these hooks?", "Checking the packages"},
		},
		{
			name: "SIGTERM during a step that still succeeds counts it as done",
			tc: repoCase{
				args:     []string{"--yes"},
				signalOn: map[string]os.Signal{noPrompt(aptInstallPinned): syscall.SIGTERM},
			},
			wantCode: ExitTerminated,
			wantRan: []string{
				fetchPGDGKey, sudoTrueNoPrompt, noPrompt(keyringDir), noPrompt(installKeyring), noPrompt(installSources),
				noPrompt(aptUpdate), noPrompt(aptInstallPinned), sudoDrop,
			},
			wantStdout: []string{
				"  sudo apt-get install -y --no-remove --no-install-recommends git postgresql-16=16.4-2.pgdg13+1\n" +
					"Not run:\n  sudo systemctl enable --now postgresql\n",
			},
			wantStderr: []string{"valise: interrupted by SIGTERM; nothing was rolled back\n"},
			notStdout:  []string{"Interrupted:\n"},
		},
		{
			name: "SIGTERM while a repository file is written shows how to remove the files",
			tc: repoCase{
				args:     []string{"--yes"},
				signalOn: map[string]os.Signal{noPrompt(installKeyring): syscall.SIGTERM},
			},
			wantCode: ExitTerminated,
			wantRan: []string{
				fetchPGDGKey, sudoTrueNoPrompt, noPrompt(keyringDir), noPrompt(installKeyring), sudoDrop,
			},
			wantStderr: []string{
				"valise: interrupted by SIGTERM; nothing was rolled back\n" +
					"hint: the valise-* repository files were written and stay: check them, or remove them with " +
					"'sudo rm -f -- /etc/apt/sources.list.d/valise-pgdg.sources /etc/apt/keyrings/valise-pgdg.gpg', " +
					"then run 'valise unpack' again\n",
			},
		},
		{
			name: "SIGTERM during sudo -k that still succeeds is no failure to drop the credentials",
			tc: repoCase{
				args:     []string{"--yes", "--allow-hooks"},
				signalOn: map[string]os.Signal{sudoDrop: syscall.SIGTERM},
			},
			wantCode: ExitTerminated,
			wantRan: []string{
				fetchPGDGKey, sudoTrueNoPrompt, noPrompt(keyringDir), noPrompt(installKeyring), noPrompt(installSources),
				noPrompt(aptUpdate), noPrompt(aptInstallPinned), noPrompt(enablePostgres), sudoDrop,
			},
			wantStdout: []string{"Plan applied.\n\nInterrupted; 1 hook not run.\n"},
			wantStderr: []string{"valise: interrupted by SIGTERM; hooks not run\n"},
			notStdout:  []string{"==> echo done"},
		},
		{
			name: "SIGINT at the sudo password prompt drops sudo and changes nothing",
			tc: repoCase{
				stdin: "y\n", interactive: true,
				fail:     map[string]error{sudoValidate: errors.New("exit status 1")},
				signalOn: map[string]os.Signal{sudoValidate: os.Interrupt},
			},
			wantCode:   ExitInterrupted,
			wantRan:    []string{fetchPGDGKey, sudoValidate, sudoDrop},
			wantStdout: []string{"Interrupted. Nothing was changed.\nNot run:\n  sudo install -d -m 0755 /etc/apt/keyrings\n"},
			wantStderr: []string{"valise: interrupted by SIGINT; nothing was changed\n"},
		},
		{
			name: "SIGINT while planning, without a key to download, runs nothing",
			tc: repoCase{
				args: []string{"--yes"}, responses: []map[plan.Query][]plan.Available{afterRepo}, preSignal: os.Interrupt,
			},
			wantCode:   ExitInterrupted,
			wantStdout: []string{"Interrupted. Nothing was changed.\nNot run:\n"},
			wantStderr: []string{"valise: interrupted by SIGINT; nothing was changed\n"},
			notStdout:  []string{"==>"},
		},
		{
			name: "SIGINT during the download changes nothing",
			tc: repoCase{
				args: []string{"--yes"}, fetchSignal: os.Interrupt,
			},
			wantCode:   ExitInterrupted,
			wantRan:    []string{fetchPGDGKey},
			wantStderr: []string{"valise: interrupted by SIGINT; nothing was changed\n"},
			notStdout:  []string{"==> sudo"},
		},
		{
			name: "SIGINT during a hook stops the hooks",
			tc: repoCase{
				content: "[valise]\nschema = 1\n\n[hooks]\npost_unpack = [\"sleep 60\", \"echo done\"]\n",
				args:    []string{"--allow-hooks"},
				fail:    map[string]error{"/bin/zsh -c sleep 60": errKilled},
				signalOn: map[string]os.Signal{
					"/bin/zsh -c sleep 60": os.Interrupt,
				},
			},
			wantCode:   ExitInterrupted,
			wantRan:    []string{sudoDrop, "/bin/zsh -c sleep 60"},
			wantStdout: []string{"Interrupted at a hook; 1 hook not run.\n"},
			wantStderr: []string{"valise: interrupted by SIGINT; at hooks.post_unpack[0]\n"},
		},
		{
			name: "SIGTERM during a hook is passed on to it, which ends it",
			tc: repoCase{
				content:  "[valise]\nschema = 1\n\n[hooks]\npost_unpack = [\"sleep 60\", \"echo done\"]\n",
				args:     []string{"--allow-hooks"},
				fail:     map[string]error{"/bin/zsh -c sleep 60": errors.New("signal: terminated")},
				signalOn: map[string]os.Signal{"/bin/zsh -c sleep 60": syscall.SIGTERM},
			},
			wantCode:   ExitTerminated,
			wantRan:    []string{sudoDrop, "/bin/zsh -c sleep 60"},
			wantStdout: []string{"Interrupted at a hook; 1 hook not run.\n"},
			wantStderr: []string{"valise: interrupted by SIGTERM; at hooks.post_unpack[0]\n"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			run := runRepoUnpack(t, tt.tc)
			r := run.result
			if r.code != tt.wantCode {
				t.Errorf("exit code = %d, want %d; stderr:\n%s", r.code, tt.wantCode, r.stderr)
			}
			if !slices.Equal(run.runner.ran, tt.wantRan) {
				t.Errorf("ran:\n%s\nwant:\n%s", strings.Join(run.runner.ran, "\n"), strings.Join(tt.wantRan, "\n"))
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

// TestUnpackSignalAtPrompt checks that a signal while unpack waits for an
// answer cancels, even though nothing was typed: the read is abandoned.
func TestUnpackSignalAtPrompt(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// typed is written to stdin before unpack starts; the next read
		// blocks.
		typed string
		// signalAt is the question, counted from 1, that a signal
		// interrupts.
		signalAt   int
		wantRan    []string
		wantStdout string
		wantStderr string
	}{
		{
			name: "plan confirmation", signalAt: 1,
			wantStdout: "Apply this plan? [y/N] \nInterrupted. Nothing was changed.\n",
			wantStderr: "valise: interrupted by SIGINT; nothing was changed\n",
		},
		{
			name: "hooks confirmation", typed: "y\n", signalAt: 2,
			wantRan:    []string{sudoValidate, aptInstall, enableRedis, sudoDrop},
			wantStdout: "Run these hooks? [y/N] \nInterrupted. No hook was run.\n",
			wantStderr: "valise: interrupted by SIGINT; no hook was run\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stdinR, stdinW, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			// Closing the writer ends the read abandoned by unpack.
			t.Cleanup(func() {
				_ = stdinW.Close() // test cleanup: nothing to report
				_ = stdinR.Close() // test cleanup: nothing to report
			})
			if _, err := stdinW.WriteString(tt.typed); err != nil {
				t.Fatal(err)
			}
			signals := make(chan os.Signal, 1)
			runner := &fakeRunner{root: linuxRootPrograms}
			env := unpackEnv{
				platform: trixieSystemd, packages: fakePackages{offered: trixiePackages},
				interactive: true, euid: 1000, shell: "/bin/zsh", runner: runner,
				signals: signals, stdinReader: stdinR,
			}
			deps := env.deps()
			questions := 0
			// The signal arrives once the question is asked, as Ctrl-C would.
			deps.flushInput = func() {
				questions++
				if questions == tt.signalAt {
					signals <- os.Interrupt
				}
			}
			r := runWith(t, deps, "unpack", "-f", writeManifest(t, "valise.toml", unpackManifest))
			if r.code != ExitInterrupted {
				t.Errorf("exit code = %d, want %d; stderr:\n%s", r.code, ExitInterrupted, r.stderr)
			}
			if !slices.Equal(runner.ran, tt.wantRan) {
				t.Errorf("ran:\n%s\nwant:\n%s", strings.Join(runner.ran, "\n"), strings.Join(tt.wantRan, "\n"))
			}
			assertContains(t, "stdout", r.stdout, tt.wantStdout)
			if r.stderr != tt.wantStderr {
				t.Errorf("stderr = %q, want %q", r.stderr, tt.wantStderr)
			}
		})
	}
}

func TestInstallHint(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		cmd  plan.Command
		want string
	}{
		{"pacman install", plan.Command{Sudo: true, Argv: []string{"pacman", "-S", "--needed", "--noconfirm", "--", "jq"}},
			"if pacman could not find or download a package, update the system with 'sudo pacman -Syu' first"},
		{"dnf install", plan.Command{Sudo: true, Argv: []string{"dnf", "install", "-y", "--", "jq"}},
			"if dnf could not find or download a package, refresh its metadata with 'sudo dnf makecache'"},
		{"apt install", plan.Command{Sudo: true, Argv: []string{"apt-get", "install", "-y", "jq"}}, ""},
		{"systemctl", plan.Command{Sudo: true, Argv: []string{"systemctl", "enable", "--now", "nginx"}}, ""},
		{"not as root", plan.Command{Argv: []string{"pacman", "-S", "jq"}}, ""},
		{"empty", plan.Command{Sudo: true}, ""},
	}
	for _, tt := range tests {
		if got := installHint(tt.cmd); got != tt.want {
			t.Errorf("%s: installHint = %q, want %q", tt.name, got, tt.want)
		}
	}
	// The failure joins it before the usual hint.
	if got := joinHints(installHint(tests[0].cmd), "fix the problem and run 'valise unpack' again"); got !=
		tests[0].want+"; fix the problem and run 'valise unpack' again" {
		t.Errorf("joined hint = %q", got)
	}
}

func TestSelectHint(t *testing.T) {
	t.Parallel()
	tests := []struct {
		err  error
		want string
	}{
		{repokey.ErrNoMatch, "the vendor may have changed its key"},
		{repokey.ErrExpired, "the vendor's key has expired; update valise"},
		{repokey.ErrRevoked, "the vendor revoked this key; update valise"},
		{repokey.ErrDuplicate, "holds the pinned key more than once"},
		{repokey.ErrPrivateKey, "holds private key material"},
		{repokey.ErrUnreadable, "is not a key"},
		{errors.New("other"), "report it to valise"},
	}
	for _, tt := range tests {
		// Select wraps its errors with the fingerprint.
		err := fmt.Errorf("key ABCD: %w", tt.err)
		if got := selectHint(err); !strings.Contains(got, tt.want) {
			t.Errorf("selectHint(%v) = %q, want it to contain %q", err, got, tt.want)
		}
	}
}
