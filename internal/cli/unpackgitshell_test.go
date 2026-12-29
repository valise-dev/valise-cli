package cli

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/valise-dev/valise-cli/internal/plan"
)

// gitShellManifest changes the login shell to zsh, sets [git] with a name
// that needs quoting and writes a variable to the rc file.
const gitShellManifest = `[valise]
schema = 1

[shell]
default = "zsh"

[git]
name = 'Jane "JD" #1'
email = "jane@example.com"

[env_vars]
EDITOR = "vim"
`

const (
	janeAccounts = "root:x:0:0:root:/root:/bin/bash\njane:x:1000:1000:Jane:/home/jane:/bin/bash\n"
	zshAccounts  = "root:x:0:0:root:/root:/bin/bash\njane:x:1000:1000:Jane:/home/jane:/usr/bin/zsh\n"
	shellsWith   = "/bin/sh\n/bin/bash\n/usr/bin/bash\n/bin/zsh\n/usr/bin/zsh\n"
	shellsNoZsh  = "/bin/sh\n/bin/bash\n"
	janeGitDone  = "[user]\n\tname = \"Jane \\\"JD\\\" #1\"\n\temail = jane@example.com\n"
	usermodNoTTY = "/usr/bin/sudo -n /usr/sbin/usermod --shell /usr/bin/zsh -- jane"
)

// gitShellFiles is the account of jane with /etc/passwd, /etc/shells and
// the nodes given.
func gitShellFiles(accounts, shells string, nodes map[string]userNode) *fakeUserFiles {
	all := map[string]userNode{
		"/etc/passwd": {mode: 0o644, data: accounts}, "/etc/shells": {mode: 0o644, data: shells},
		"/usr/bin/zsh": {mode: 0o755}, "/bin/zsh": {mode: 0o755},
	}
	maps.Copy(all, nodes)
	return newUserFiles(all)
}

// gitShellRunner may run usermod as root.
func gitShellRunner() *fakeRunner {
	root := maps.Clone(linuxRootPrograms)
	root["usermod"] = "/usr/sbin/usermod"
	return &fakeRunner{root: root}
}

func TestPlanGitShell(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", gitShellManifest)
	files := gitShellFiles(janeAccounts, shellsWith, map[string]userNode{"/home/jane/.gitconfig": {mode: 0o644, data: "# mine\n[user]\n\tname = Old\n"}})
	r := runWith(t, userEnv{files: files}.deps(), "plan", "--no-verify", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d; stderr:\n%s", r.code, r.stderr)
	}
	want := strings.Join([]string{
		"Plan for Debian GNU/Linux 13 (trixie), apt, systemd",
		"",
		"Login shell (shell.default), with sudo:",
		"  /bin/bash -> /usr/bin/zsh (sudo usermod --shell /usr/bin/zsh -- jane)",
		"",
		"Environment variables (env_vars), in the valise block of ~/.zshrc, written as your user:",
		"  export EDITOR='vim'",
		"  ~/.zshrc does not exist: unpack creates it with this block (mode 0644).",
		"",
		"Git (git), in ~/.gitconfig, written as your user, without sudo:",
		`  user.name: "Old" -> "Jane \"JD\" #1"`,
		`  user.email: (not set) -> "jane@example.com"`,
		"  unpack changes only these lines of ~/.gitconfig; the rest of the file is kept as it is.",
		"",
		"Nothing was changed. Run 'valise unpack' to apply this plan.",
		"",
	}, "\n")
	if r.stdout != want || r.stderr != "" {
		t.Errorf("stdout:\n%s\nwant:\n%s\nstderr:\n%s", r.stdout, want, r.stderr)
	}
	if len(files.written) != 0 {
		t.Errorf("plan wrote %q", files.written)
	}
}

func TestPlanGitShellProblems(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", gitShellManifest)
	tests := []struct {
		name     string
		files    *fakeUserFiles
		wantCode int
		want     []string
	}{
		{
			name: "shell not listed", files: gitShellFiles(janeAccounts, shellsNoZsh, nil), wantCode: ExitPlanErrors,
			want: []string{"error: shell.default: zsh is not in /etc/shells; add it to [tools], or install it first"},
		},
		{
			name: "user not in /etc/passwd", files: gitShellFiles("root:x:0:0:root:/root:/bin/bash\n", shellsWith, nil), wantCode: ExitOK,
			want: []string{"warning: shell.default: the login shell is not changed: jane is not in /etc/passwd"},
		},
		{
			name: "gitconfig link outside home", wantCode: ExitPlanErrors,
			files: gitShellFiles(janeAccounts, shellsWith, map[string]userNode{
				"/home/jane/.gitconfig": {mode: fs.ModeSymlink | 0o777, link: "/tmp/gc"}, "/tmp/gc": {mode: 0o644},
			}),
			want: []string{"error: git: ~/.gitconfig is a symbolic link to /tmp/gc, outside your home directory; valise does not write there."},
		},
		{
			name: "include warning", wantCode: ExitOK,
			files: gitShellFiles(janeAccounts, shellsWith, map[string]userNode{"/home/jane/.gitconfig": {mode: 0o644, data: "[include]\n\tpath = x\n"}}),
			want:  []string{"warning: git: ~/.gitconfig has [include] or [includeIf] sections"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := runWith(t, userEnv{files: tt.files}.deps(), "plan", "--no-verify", "-f", path)
			if r.code != tt.wantCode {
				t.Errorf("exit code = %d, want %d; stderr:\n%s", r.code, tt.wantCode, r.stderr)
			}
			assertContains(t, "stderr", r.stderr, tt.want...)
		})
	}
}

func TestUnpackGitShell(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", gitShellManifest)
	files := gitShellFiles(janeAccounts, shellsWith, nil)
	runner := gitShellRunner()
	e := userEnv{unpackEnv: unpackEnv{runner: runner}, files: files}
	r := runWith(t, e.deps(), "unpack", "--yes", "--no-verify", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d; stdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
	}
	if want := []string{sudoTrueNoEnv, usermodNoTTY, sudoDrop}; !slices.Equal(runner.ran, want) {
		t.Errorf("ran:\n%s\nwant:\n%s", strings.Join(runner.ran, "\n"), strings.Join(want, "\n"))
	}
	assertContains(t, "stdout", r.stdout,
		"These steps run as root with sudo (/usr/bin/sudo):\n  sudo -n /usr/sbin/usermod --shell /usr/bin/zsh -- jane\n",
		"==> sudo -n usermod --shell /usr/bin/zsh -- jane\n",
		"The login shell is now /usr/bin/zsh: log out and back in for it to take effect.\n",
		"==> write the valise block of ~/.zshrc\n",
		"==> write user.name, user.email in ~/.gitconfig\n",
		"Plan applied.\n")
	if got := files.nodes["/home/jane/.gitconfig"]; got.data != janeGitDone || got.mode != 0o644 {
		t.Errorf("~/.gitconfig (%v):\n%q\nwant:\n%q", got.mode, got.data, janeGitDone)
	}
	if _, ok := files.nodes["/home/jane/.zshrc"]; !ok {
		t.Error("~/.zshrc not written")
	}

	// A second unpack, the shell changed, changes nothing.
	files.nodes["/etc/passwd"] = userNode{mode: 0o644, data: zshAccounts}
	files.written = nil
	runner.ran = nil
	e.loginShell = "/usr/bin/zsh"
	r = runWith(t, e.deps(), "unpack", "--yes", "--no-verify", "-f", path)
	if r.code != ExitOK || len(runner.ran) != 0 || len(files.written) != 0 {
		t.Fatalf("second unpack: exit %d, ran %q, wrote %q; stderr:\n%s", r.code, runner.ran, files.written, r.stderr)
	}
	assertContains(t, "stdout", r.stdout, "Nothing to change.\n", "  already zsh (/usr/bin/zsh)\n",
		`  user.name: "Jane \"JD\" #1" (unchanged)`, "~/.gitconfig already holds these values: nothing to write.", "Nothing was changed.\n")
}

func TestUnpackShellNotListedAfterInstall(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", gitShellManifest+"\n[tools]\nzsh = \"latest\"\n")
	files := gitShellFiles(janeAccounts, shellsNoZsh, nil)
	runner := gitShellRunner()
	r := runWith(t, userEnv{unpackEnv: unpackEnv{runner: runner}, files: files}.deps(), "unpack", "--yes", "--no-verify", "-f", path)
	if r.code != ExitError {
		t.Fatalf("exit code = %d; stdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
	}
	want := []string{sudoTrueNoPrompt, "/usr/bin/sudo -n DEBIAN_FRONTEND=noninteractive /usr/bin/apt-get install -y --no-remove --no-install-recommends zsh", sudoDrop}
	if !slices.Equal(runner.ran, want) {
		t.Errorf("ran:\n%s\nwant:\n%s", strings.Join(runner.ran, "\n"), strings.Join(want, "\n"))
	}
	assertContains(t, "stdout", r.stdout,
		"Login shell (shell.default), with sudo, after installing zsh:\n  /bin/bash -> /usr/bin/zsh (sudo usermod --shell /usr/bin/zsh -- jane)\n",
		"Stopped: zsh is not in /etc/shells after installing it. Nothing was rolled back.\n",
		"Not run:\n  sudo usermod --shell /usr/bin/zsh -- jane\nNot done: shell, env_vars, git.\n")
	assertContains(t, "stderr", r.stderr, "valise: shell.default: zsh is not in /etc/shells; the login shell was not changed")
	if len(files.written) != 0 {
		t.Errorf("wrote %q", files.written)
	}
}

func TestRecheckShell(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		state    plan.ShellState
		planned  string
		shells   string
		readErr  bool
		wantArgs string
		wantErr  string
	}{
		{name: "after install takes the listed path", state: plan.ShellAfterInstall, planned: "/usr/bin/zsh", shells: "/bin/zsh\n",
			wantArgs: "-n /usr/sbin/usermod --shell /bin/zsh -- jane"},
		{name: "change still listed", state: plan.ShellChange, planned: "/usr/bin/zsh", shells: shellsWith,
			wantArgs: "-n /usr/sbin/usermod --shell /usr/bin/zsh -- jane"},
		{name: "change no longer listed", state: plan.ShellChange, planned: "/usr/bin/zsh", shells: "/bin/zsh\n",
			wantErr: "zsh is not in /etc/shells"},
		{name: "listed but missing", state: plan.ShellAfterInstall, planned: "/usr/bin/zsh", shells: "/usr/local/bin/zsh\n",
			wantErr: "/etc/shells lists /usr/local/bin/zsh, but it does not exist"},
		{name: "cannot read", state: plan.ShellChange, planned: "/usr/bin/zsh", readErr: true, wantErr: "cannot read /etc/shells"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			nodes := map[string]userNode{"/etc/shells": {mode: 0o644, data: tt.shells}, "/bin/zsh": {mode: 0o755}, "/usr/bin/zsh": {mode: 0o755}}
			if tt.readErr {
				nodes = nil
			}
			cmd := plan.ShellCommand(tt.planned, "jane")
			sh := &plan.LoginShell{Name: "zsh", Path: tt.planned, User: "jane", State: tt.state, Command: cmd}
			u := &unpacker{deps: dependencies{userMachine: newUserFiles(nodes)}, planned: planned{plan: plan.Plan{Shell: sh}}}
			s := step{command: cmd, name: "/usr/bin/sudo", sudoOptions: []string{"-n"},
				args: append([]string{"-n", "/usr/sbin/usermod"}, cmd.Argv[1:]...), checksShell: true}
			_, err := u.recheckShell(&s)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || strings.Join(s.args, " ") != tt.wantArgs {
				t.Errorf("args = %q, %v; want %q", s.args, err, tt.wantArgs)
			}
			if got := fmt.Sprint(s.command.Argv); got != fmt.Sprint(append([]string{"usermod"}, strings.Fields(tt.wantArgs)[2:]...)) {
				t.Errorf("command = %s", got)
			}
		})
	}
}

func TestUnpackGitPendingMessages(t *testing.T) {
	t.Parallel()
	const gitOnly = "[git]\nemail = \"jane@example.com\"\n"
	tests := []struct {
		name       string
		sections   string
		wantStderr string
		wantStdout string
	}{
		{
			name:       "env and git pending",
			sections:   "[env_vars]\nEDITOR = \"vim\"\n" + gitOnly,
			wantStderr: "valise: 1 folder could not be created; the environment variables and the git values were not written and no hook was run",
			wantStdout: "Stopped: 1 folder could not be created. Not done: env_vars, git.",
		},
		{
			name:       "git pending",
			sections:   gitOnly,
			wantStderr: "valise: 1 folder could not be created; the git values were not written and no hook was run",
			wantStdout: "Stopped: 1 folder could not be created. Not done: git.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n[folders]\ncode = \"~/code\"\n"+tt.sections)
			files := newUserFiles(nil)
			files.mkdirErr = map[string]error{"/home/jane/code": &fs.PathError{Op: "mkdir", Path: "/home/jane/code", Err: syscall.EACCES}}
			r := runWith(t, userEnv{files: files}.deps(), "unpack", "--yes", "-f", path)
			if r.code != ExitError {
				t.Errorf("exit code = %d, want %d", r.code, ExitError)
			}
			assertContains(t, "stderr", r.stderr, tt.wantStderr)
			assertContains(t, "stdout", r.stdout, tt.wantStdout)
			if len(files.written) != 0 {
				t.Errorf("written %q", files.written)
			}
		})
	}
}

func TestUnpackInterruptedBeforeGit(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n[env_vars]\nEDITOR = \"vim\"\n[git]\nemail = \"jane@example.com\"\n")
	files := newUserFiles(nil)
	signals := make(chan os.Signal, 1)
	// Ctrl-C arrives while the rc file is written: git is not applied.
	files.onWrite = func(string) { signals <- os.Interrupt }
	r := runWith(t, userEnv{unpackEnv: unpackEnv{signals: signals}, files: files}.deps(), "unpack", "--yes", "-f", path)
	if r.code != ExitInterrupted {
		t.Errorf("exit code = %d, want %d; stderr:\n%s", r.code, ExitInterrupted, r.stderr)
	}
	assertContains(t, "stdout", r.stdout, "==> write the valise block of ~/.bashrc", "Interrupted. Not done: git.")
	assertContains(t, "stderr", r.stderr, "valise: interrupted by SIGINT; not applied: git")
	if !slices.Equal(files.written, []string{"/home/jane/.bashrc"}) {
		t.Errorf("written %q", files.written)
	}
}

func TestUserContextGitConfigGlobal(t *testing.T) {
	t.Parallel()
	deps := dependencies{getenv: func(key string) string {
		if key == "GIT_CONFIG_GLOBAL" {
			return "/home/jane/other"
		}
		return ""
	}}
	if got := userContext(deps, trixieSystemd).GitConfigGlobal; got != "/home/jane/other" {
		t.Errorf("GitConfigGlobal = %q", got)
	}
}
