package plan_test

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/rcblock"
	"github.com/valise-dev/valise-cli/internal/userconf"
)

// etcFiles is homeOnly with /etc/passwd and /etc/shells, when set.
type etcFiles struct {
	homeOnly
	accounts, shells string
	// readErr fails reading /etc/shells.
	readErr error
	// missing and noExec are shells listed that do not exist or are not
	// executable.
	missing, noExec []string
}

// fileInfo is a regular file with a mode.
type fileInfo fs.FileMode

func (fileInfo) Name() string        { return "f" }
func (fileInfo) Size() int64         { return 0 }
func (f fileInfo) Mode() fs.FileMode { return fs.FileMode(f) }
func (fileInfo) ModTime() time.Time  { return time.Time{} }
func (fileInfo) IsDir() bool         { return false }
func (fileInfo) Sys() any            { return nil }

// Lstat knows the shells of /etc/shells that are executable files: every
// one, unless missing; noExec ones have no execute bit.
func (e etcFiles) Lstat(p string) (fs.FileInfo, error) {
	switch {
	case p == "/usr" || p == "/bin" || p == "/usr/bin" || p == "/usr/local" || p == "/usr/local/bin":
		return dirInfo(p), nil
	case slices.Contains(e.missing, p):
	case slices.Contains(e.noExec, p):
		return fileInfo(0o644), nil
	case strings.Contains(e.shells, p+"\n"):
		return fileInfo(0o755), nil
	}
	return e.homeOnly.Lstat(p)
}

func (etcFiles) ReadDir(p string, _ int) ([]string, error) {
	return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
}

func (e etcFiles) ReadFile(p string) ([]byte, error) {
	switch {
	case p == plan.EtcPasswd && e.accounts != "":
		return []byte(e.accounts), nil
	case p == plan.EtcShells && e.readErr != nil:
		return nil, e.readErr
	case p == plan.EtcShells && e.shells != "":
		return []byte(e.shells), nil
	}
	return nil, fs.ErrNotExist
}

const (
	janeAccounts = "root:x:0:0:root:/root:/bin/bash\njane:x:1000:1000:Jane:/home/jane:/bin/bash\n"
	shellsZsh    = "# shells\n/bin/sh\n/bin/bash\n/usr/bin/bash\n/bin/zsh\n/usr/bin/zsh\n"
)

func janeContext() userconf.Context {
	return userconf.Context{
		Templates: manifest.TemplateValues{UserName: "jane", UserHome: "/home/jane"},
		Home:      "/home/jane", UID: 1000,
		Rc: rcblock.Env{Home: "/home/jane", Shell: "/bin/bash"}, GOOS: "linux",
	}
}

func shellManifest(name manifest.ShellName) *manifest.Manifest {
	return &manifest.Manifest{Shell: &manifest.Shell{Default: &name}}
}

func TestConfigureShell(t *testing.T) {
	t.Parallel()
	zsh := plan.Package{ToolID: "zsh", Name: "zsh"}
	mac := janeContext()
	mac.GOOS = "darwin"
	unknown := janeContext()
	unknown.Templates.UserName = "-oops"
	otherUID := janeContext()
	otherUID.UID = 1001
	tests := []struct {
		name     string
		shell    manifest.ShellName
		packages []plan.Package
		ctx      userconf.Context
		machine  etcFiles
		want     *plan.LoginShell
		wantWarn string
		wantErr  string
	}{
		{
			name: "change", shell: manifest.ShellZsh, ctx: janeContext(), machine: etcFiles{accounts: janeAccounts, shells: shellsZsh},
			want: &plan.LoginShell{
				Name: "zsh", Path: "/usr/bin/zsh", Current: "/bin/bash", User: "jane", State: plan.ShellChange,
				Command: plan.Command{Sudo: true, Argv: []string{"usermod", "--shell", "/usr/bin/zsh", "--", "jane"}},
			},
		},
		{
			name: "unchanged", shell: manifest.ShellBash, ctx: janeContext(), machine: etcFiles{accounts: janeAccounts, shells: shellsZsh},
			want: &plan.LoginShell{Name: "bash", Path: "/bin/bash", Current: "/bin/bash", User: "jane", State: plan.ShellUnchanged},
		},
		{
			name: "after install", shell: manifest.ShellZsh, packages: []plan.Package{zsh}, ctx: janeContext(),
			machine: etcFiles{accounts: janeAccounts, shells: "/bin/sh\n/bin/bash\n"},
			want: &plan.LoginShell{
				Name: "zsh", Path: "/usr/bin/zsh", Current: "/bin/bash", User: "jane", State: plan.ShellAfterInstall,
				Command: plan.Command{Sudo: true, Argv: []string{"usermod", "--shell", "/usr/bin/zsh", "--", "jane"}},
			},
		},
		{
			name: "after install without /etc/shells", shell: manifest.ShellFish, packages: []plan.Package{{ToolID: "fish"}},
			ctx: janeContext(), machine: etcFiles{accounts: janeAccounts},
			want: &plan.LoginShell{
				Name: "fish", Path: "/usr/bin/fish", Current: "/bin/bash", User: "jane", State: plan.ShellAfterInstall,
				Command: plan.Command{Sudo: true, Argv: []string{"usermod", "--shell", "/usr/bin/fish", "--", "jane"}},
			},
		},
		{
			name: "not listed", shell: manifest.ShellFish, ctx: janeContext(), machine: etcFiles{accounts: janeAccounts, shells: shellsZsh},
			wantErr: "fish is not in /etc/shells; add it to [tools], or install it first",
		},
		{
			name: "listed but missing", shell: manifest.ShellZsh, ctx: janeContext(),
			machine: etcFiles{accounts: janeAccounts, shells: shellsZsh, missing: []string{"/usr/bin/zsh"}},
			wantErr: "/etc/shells lists /usr/bin/zsh, but it does not exist; add zsh to [tools], or install it first",
		},
		{
			name: "listed but not executable", shell: manifest.ShellZsh, ctx: janeContext(),
			machine: etcFiles{accounts: janeAccounts, shells: shellsZsh, noExec: []string{"/usr/bin/zsh"}},
			wantErr: "/etc/shells lists /usr/bin/zsh, but it is not an executable file",
		},
		{
			name: "listed but missing, installed by the plan", shell: manifest.ShellZsh, packages: []plan.Package{zsh}, ctx: janeContext(),
			machine: etcFiles{accounts: janeAccounts, shells: shellsZsh, missing: []string{"/usr/bin/zsh"}},
			want: &plan.LoginShell{
				Name: "zsh", Path: "/usr/bin/zsh", Current: "/bin/bash", User: "jane", State: plan.ShellAfterInstall,
				Command: plan.Command{Sudo: true, Argv: []string{"usermod", "--shell", "/usr/bin/zsh", "--", "jane"}},
			},
		},
		{
			name: "cannot read /etc/shells", shell: manifest.ShellZsh, ctx: janeContext(),
			machine: etcFiles{accounts: janeAccounts, readErr: errors.New("permission denied")},
			wantErr: "cannot read /etc/shells: permission denied",
		},
		{
			name: "macOS", shell: manifest.ShellZsh, ctx: mac,
			wantWarn: "changing the login shell is not supported on macOS yet",
		},
		{
			name: "invalid user name", shell: manifest.ShellZsh, ctx: unknown, machine: etcFiles{accounts: janeAccounts, shells: shellsZsh},
			wantWarn: `your user name ("-oops") is not known or is not one usermod accepts`,
		},
		{
			name: "not in passwd", shell: manifest.ShellZsh, ctx: janeContext(),
			machine:  etcFiles{accounts: "root:x:0:0:root:/root:/bin/bash\n", shells: shellsZsh},
			wantWarn: "jane is not in /etc/passwd; change it with the tools of your directory service",
		},
		{
			name: "another uid", shell: manifest.ShellZsh, ctx: otherUID, machine: etcFiles{accounts: janeAccounts, shells: shellsZsh},
			wantWarn: "jane in /etc/passwd is not the user valise runs as",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pl, issues := plan.Configure(plan.Plan{Packages: tt.packages}, shellManifest(tt.shell), tt.ctx, tt.machine, nil, nil)
			var errs, warns []string
			for _, is := range issues {
				if is.Path != "shell.default" {
					t.Errorf("issue path = %q", is.Path)
				}
				if is.Severity == manifest.Warning {
					warns = append(warns, is.Message)
				} else {
					errs = append(errs, is.Message)
				}
			}
			if !matches(errs, tt.wantErr) || !matches(warns, tt.wantWarn) {
				t.Fatalf("errors = %q, warnings = %q; want %q, %q", errs, warns, tt.wantErr, tt.wantWarn)
			}
			switch {
			case tt.want == nil && pl.Shell != nil:
				t.Errorf("shell = %+v, want none", *pl.Shell)
			case tt.want != nil && (pl.Shell == nil || !equalShell(*pl.Shell, *tt.want)):
				t.Errorf("shell = %+v, want %+v", pl.Shell, *tt.want)
			}
			changes := tt.want != nil && tt.want.State != plan.ShellUnchanged
			if pl.HasSteps() != changes || pl.HasChanges() != changes {
				t.Errorf("HasSteps() = %v, HasChanges() = %v; want %v", pl.HasSteps(), pl.HasChanges(), changes)
			}
		})
	}
}

// matches reports whether got is empty when want is, else one message
// holding want.
func matches(got []string, want string) bool {
	if want == "" {
		return len(got) == 0
	}
	return len(got) == 1 && strings.Contains(got[0], want)
}

func equalShell(a, b plan.LoginShell) bool {
	return a.Name == b.Name && a.Path == b.Path && a.Current == b.Current && a.User == b.User && a.State == b.State &&
		a.Command.Sudo == b.Command.Sudo && slices.Equal(a.Command.Argv, b.Command.Argv)
}

func TestShellSteps(t *testing.T) {
	t.Parallel()
	shell := &plan.LoginShell{State: plan.ShellChange, Command: plan.ShellCommand("/usr/bin/zsh", "jane")}
	pl := plan.Plan{
		Install:  []plan.Command{{Sudo: true, Argv: []string{"apt-get", "install"}}},
		Services: []plan.Service{{Command: plan.Command{Sudo: true, Argv: []string{"systemctl", "enable"}}}},
		Shell:    shell,
	}
	var got []string
	for _, c := range pl.Steps() {
		got = append(got, c.Argv[0])
	}
	if want := []string{"apt-get", "systemctl", "usermod"}; !slices.Equal(got, want) {
		t.Errorf("Steps() = %q, want %q", got, want)
	}
	if s := shell.Command.String(); s != "sudo usermod --shell /usr/bin/zsh -- jane" {
		t.Errorf("command = %q", s)
	}
	pl.Shell = &plan.LoginShell{State: plan.ShellUnchanged}
	if steps := pl.Steps(); len(steps) != 2 {
		t.Errorf("Steps() with the shell unchanged = %+v", steps)
	}
}

func TestShellRecheck(t *testing.T) {
	t.Parallel()
	change := &plan.LoginShell{Name: "zsh", Path: "/bin/zsh", State: plan.ShellChange}
	after := &plan.LoginShell{Name: "zsh", Path: "/usr/bin/zsh", State: plan.ShellAfterInstall}
	tests := []struct {
		shell      *plan.LoginShell
		shells     string
		missing    []string
		want       string
		notListed  bool
		wantErrMsg string
	}{
		{shell: change, shells: "/bin/zsh\n/usr/bin/zsh\n", want: "/bin/zsh"},
		{shell: change, shells: "/usr/bin/zsh\n", notListed: true},
		{shell: change, shells: "/bin/zsh\n", missing: []string{"/bin/zsh"}, wantErrMsg: "/etc/shells lists /bin/zsh, but it does not exist"},
		{shell: after, shells: "/bin/sh\n/bin/zsh\n", want: "/bin/zsh"},
		{shell: after, shells: "/bin/sh\n", notListed: true},
	}
	for _, tt := range tests {
		got, err := tt.shell.Recheck([]byte(tt.shells), etcFiles{shells: tt.shells, missing: tt.missing})
		switch {
		case tt.notListed || tt.wantErrMsg != "":
			if err == nil || errors.Is(err, plan.ErrNotListed) != tt.notListed || !strings.Contains(err.Error(), tt.wantErrMsg) {
				t.Errorf("Recheck(%q) for %v error = %v", tt.shells, tt.shell.State, err)
			}
		case err != nil || got != tt.want:
			t.Errorf("Recheck(%q) for %v = %q, %v; want %q", tt.shells, tt.shell.State, got, err, tt.want)
		}
	}
}

func TestConfigureEnvOnNewShell(t *testing.T) {
	t.Parallel()
	m := shellManifest(manifest.ShellZsh)
	m.EnvVars = map[string]string{"EDITOR": "vim"}
	m.Git = &manifest.Git{}
	pl, issues := plan.Configure(plan.Plan{}, m, janeContext(), etcFiles{accounts: janeAccounts, shells: shellsZsh}, nil, nil)
	if len(issues) != 0 {
		t.Fatal(issues)
	}
	if pl.Env == nil || pl.Env.Shown != "~/.zshrc" {
		t.Errorf("env = %+v, want ~/.zshrc", pl.Env)
	}
	if pl.Git != nil {
		t.Errorf("git without values = %+v", pl.Git)
	}
	// Unchanged shell: the rc file of $SHELL.
	m = shellManifest(manifest.ShellBash)
	m.EnvVars = map[string]string{"EDITOR": "vim"}
	pl, _ = plan.Configure(plan.Plan{}, m, janeContext(), etcFiles{accounts: janeAccounts, shells: shellsZsh}, nil, nil)
	if pl.Env == nil || pl.Env.Shown != "~/.bashrc" {
		t.Errorf("env = %+v, want ~/.bashrc", pl.Env)
	}
	// Already zsh in /etc/passwd, $SHELL still bash (no new login yet):
	// the rc file of zsh.
	m = shellManifest(manifest.ShellZsh)
	m.EnvVars = map[string]string{"EDITOR": "vim"}
	zshAccount := strings.Replace(janeAccounts, "/home/jane:/bin/bash", "/home/jane:/usr/bin/zsh", 1)
	pl, _ = plan.Configure(plan.Plan{}, m, janeContext(), etcFiles{accounts: zshAccount, shells: shellsZsh}, nil, nil)
	if pl.Shell == nil || pl.Shell.State != plan.ShellUnchanged || pl.Env == nil || pl.Env.Shown != "~/.zshrc" {
		t.Errorf("shell = %+v, env = %+v; want unchanged, ~/.zshrc", pl.Shell, pl.Env)
	}
	// No shell planned (not in /etc/passwd): $SHELL.
	pl, _ = plan.Configure(plan.Plan{}, m, janeContext(), etcFiles{accounts: "root:x:0:0::/root:/bin/bash\n", shells: shellsZsh}, nil, nil)
	if pl.Shell != nil || pl.Env == nil || pl.Env.Shown != "~/.bashrc" {
		t.Errorf("shell = %+v, env = %+v; want none, ~/.bashrc", pl.Shell, pl.Env)
	}
}

func TestConfigureGit(t *testing.T) {
	t.Parallel()
	name := "Jane"
	m := &manifest.Manifest{Git: &manifest.Git{Name: &name}}
	pl, issues := plan.Configure(plan.Plan{}, m, janeContext(), homeOnly{}, nil, nil)
	if len(issues) != 0 {
		t.Fatal(issues)
	}
	if pl.Git == nil || pl.Git.State != userconf.GitCreateFile || !pl.HasChanges() || pl.HasSteps() {
		t.Errorf("git = %+v, HasChanges() = %v", pl.Git, pl.HasChanges())
	}
	if pl, _ := plan.Configure(plan.Plan{}, m, janeContext(), homeOnly{}, nil, nil); pl.NotPlanned != nil {
		t.Errorf("NotPlanned = %q", pl.NotPlanned)
	}
	unchanged := plan.Plan{Git: &userconf.Git{State: userconf.GitUnchanged}}
	if unchanged.HasChanges() {
		t.Error("HasChanges() with git unchanged")
	}
}
