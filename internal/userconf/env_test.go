package userconf_test

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/rcblock"
	"github.com/valise-dev/valise-cli/internal/userconf"
)

// block is the valise block for the lines given.
func block(lines ...string) string {
	return rcblock.Start + "\n" + rcblock.Comment + "\n" + strings.Join(append(lines, rcblock.End), "\n") + "\n"
}

func TestPlanEnv(t *testing.T) {
	t.Parallel()
	vars := map[string]string{"EDITOR": "vim", "GOPATH": "{{ user.home }}/go"}
	current := block("export EDITOR='vim'", "export GOPATH='/home/jane/go'")
	fish := context()
	fish.Rc.Shell = "/usr/bin/fish"
	tcsh := context()
	tcsh.Rc.Shell = "/bin/tcsh"
	noHome := context()
	noHome.Rc.Home = ""
	other := file("x")
	other.uid = 0
	big := file("x")
	big.size = rcblock.MaxSize + 1
	tests := []struct {
		name      string
		vars      map[string]string
		ctx       userconf.Context
		nodes     map[string]node
		want      userconf.Env
		wantErrs  map[string]string
		wantWarns []string
	}{
		{
			name: "new file",
			vars: vars, ctx: context(), nodes: map[string]node{"/home/jane": dir()},
			want: userconf.Env{File: "/home/jane/.bashrc", Target: "/home/jane/.bashrc", Shown: "~/.bashrc", State: userconf.EnvCreateFile, Mode: 0o644},
		},
		{
			name: "new fish file with a secret",
			vars: map[string]string{"VAULT_X": "${secret:VAULT_X}"}, ctx: fish, nodes: map[string]node{"/home/jane": dir()},
			want: userconf.Env{
				File: "/home/jane/.config/fish/config.fish", Target: "/home/jane/.config/fish/config.fish", Shown: "~/.config/fish/config.fish",
				Syntax: rcblock.Fish, State: userconf.EnvCreateFile, Mode: 0o600,
			},
		},
		{
			name: "append",
			vars: vars, ctx: context(), nodes: map[string]node{"/home/jane/.bashrc": file("alias ll='ls -l'\n")},
			want: userconf.Env{File: "/home/jane/.bashrc", Target: "/home/jane/.bashrc", Shown: "~/.bashrc", State: userconf.EnvAppend, Mode: 0o644},
		},
		{
			name: "unchanged",
			vars: vars, ctx: context(), nodes: map[string]node{"/home/jane/.bashrc": file("x\n" + current)},
			want: userconf.Env{File: "/home/jane/.bashrc", Target: "/home/jane/.bashrc", Shown: "~/.bashrc", State: userconf.EnvUnchanged, Mode: 0o644},
		},
		{
			name: "replace, removed and dropped",
			vars: vars, ctx: context(),
			nodes: map[string]node{"/home/jane/.bashrc": modeFile(0o640, block("export OLD='1'", "# mine", "alias x=y", "export EDITOR='ed'"))},
			want: userconf.Env{
				File: "/home/jane/.bashrc", Target: "/home/jane/.bashrc", Shown: "~/.bashrc", State: userconf.EnvReplace,
				Removed: []string{"OLD"}, Dropped: 2, Mode: 0o640,
			},
			wantWarns: []string{"~/.bashrc: 2 lines of the valise block were not written by valise; unpack drops them when it replaces the block"},
		},
		{
			name: "after secrets, exposed",
			vars: map[string]string{"VAULT_X": "${secret:VAULT_X}"}, ctx: context(),
			nodes: map[string]node{"/home/jane/.bashrc": file(current)},
			want: userconf.Env{
				File: "/home/jane/.bashrc", Target: "/home/jane/.bashrc", Shown: "~/.bashrc", State: userconf.EnvAfterSecrets,
				Removed: []string{"EDITOR", "GOPATH"}, Exposed: true, Mode: 0o644,
			},
			wantWarns: []string{"~/.bashrc can be read by other users and a secret will be written to it; valise does not change its mode: run 'chmod 600 ~/.bashrc' to keep it private"},
		},
		{
			name: "link inside home",
			vars: vars, ctx: context(),
			nodes: map[string]node{"/home/jane/.bashrc": link("dotfiles/bashrc"), "/home/jane/dotfiles/bashrc": file("")},
			want:  userconf.Env{File: "/home/jane/.bashrc", Target: "/home/jane/dotfiles/bashrc", Shown: "~/.bashrc", State: userconf.EnvAppend, Mode: 0o644},
		},
		{
			name: "link outside home",
			vars: vars, ctx: context(),
			nodes: map[string]node{"/home/jane/.bashrc": link("/nix/store/abc-bashrc"), "/nix/store/abc-bashrc": file("")},
			wantErrs: map[string]string{"env_vars": "~/.bashrc is a symbolic link to /nix/store/abc-bashrc, outside your home directory; " +
				"valise does not write there. Add the variables to that file yourself, or remove [env_vars]"},
		},
		{
			name: "dangling link",
			vars: vars, ctx: context(),
			nodes:    map[string]node{"/home/jane/.bashrc": link("dotfiles/bashrc"), "/home/jane": dir()},
			wantErrs: map[string]string{"env_vars": "~/.bashrc is a symbolic link to /home/jane/dotfiles/bashrc, which does not exist"},
		},
		{
			name: "other owner",
			vars: vars, ctx: context(), nodes: map[string]node{"/home/jane/.bashrc": other},
			wantErrs: map[string]string{"env_vars": "~/.bashrc is owned by another user"},
		},
		{
			name: "fifo",
			vars: vars, ctx: context(), nodes: map[string]node{"/home/jane/.bashrc": {mode: fs.ModeNamedPipe | 0o644, uid: uid}},
			wantErrs: map[string]string{"env_vars": "~/.bashrc is not a regular file"},
		},
		{
			name: "too large",
			vars: vars, ctx: context(), nodes: map[string]node{"/home/jane/.bashrc": big},
			wantErrs: map[string]string{"env_vars": "~/.bashrc is larger than 1048576 bytes"},
		},
		{
			name: "two blocks",
			vars: vars, ctx: context(), nodes: map[string]node{"/home/jane/.bashrc": file(current + current)},
			wantErrs: map[string]string{"env_vars": "~/.bashrc has more than one valise block"},
		},
		{
			name: "unknown shell",
			vars: vars, ctx: tcsh,
			wantErrs: map[string]string{"env_vars": "your login shell ($SHELL) is /bin/tcsh"},
		},
		{
			name: "no home",
			vars: vars, ctx: noHome,
			wantErrs: map[string]string{"env_vars": "the home directory is not known"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, issues := userconf.PlanEnv(tt.vars, "", tt.ctx, newFS(tt.nodes))
			var errs manifest.Issues
			var warns []string
			for _, is := range issues {
				if is.Severity == manifest.Warning {
					warns = append(warns, is.Message)
					continue
				}
				errs = append(errs, is)
			}
			assertIssues(t, errs, tt.wantErrs)
			if !slices.Equal(warns, tt.wantWarns) {
				t.Errorf("warnings = %q, want %q", warns, tt.wantWarns)
			}
			if len(tt.wantErrs) > 0 {
				return
			}
			got.Vars = nil
			if !equalEnv(*got, tt.want) {
				t.Errorf("env =\n%+v\nwant\n%+v", *got, tt.want)
			}
		})
	}
}

func equalEnv(a, b userconf.Env) bool {
	return a.File == b.File && a.Target == b.Target && a.Shown == b.Shown && a.Syntax == b.Syntax && a.State == b.State &&
		slices.Equal(a.Removed, b.Removed) && a.Dropped == b.Dropped && a.Exposed == b.Exposed && a.Mode == b.Mode
}

func TestPlanEnvVars(t *testing.T) {
	t.Parallel()
	vars := map[string]string{
		"URL":  "https://{{ user.name }}:${secret:PASS}@{{ host.name }}/${secret:PASS}",
		"PATH": "{{ user.home }}/bin:/usr/bin",
		"HOST": "{{ host.name }}",
	}
	ctx := context()
	env, issues := userconf.PlanEnv(vars, "", ctx, newFS(map[string]node{"/home/jane": dir()}))
	if len(issues) != 0 {
		t.Fatal(issues)
	}
	shown := map[string]string{}
	for _, v := range env.Vars {
		shown[v.Name] = v.Shown(rcblock.POSIX)
		if v.Name == "URL" && !slices.Equal(v.Secrets, []string{"PASS"}) {
			t.Errorf("URL secrets = %q", v.Secrets)
		}
		if (v.Name == "PATH") != (v.Risky != "") {
			t.Errorf("%s risky = %q", v.Name, v.Risky)
		}
	}
	want := map[string]string{
		"HOST": "export HOST='box'",
		"PATH": "export PATH='/home/jane/bin:/usr/bin'",
		"URL":  "export URL='https://jane:${secret:PASS}@box/${secret:PASS}'",
	}
	for k, v := range want {
		if shown[k] != v {
			t.Errorf("Shown(%s) = %q, want %q", k, shown[k], v)
		}
	}
	// A template whose value would add a line is refused.
	ctx.Templates.HostName = "box\nexport X=1"
	_, issues = userconf.PlanEnv(map[string]string{"HOST": "{{ host.name }}"}, "", ctx, newFS(map[string]node{"/home/jane": dir()}))
	if len(issues) != 1 || issues[0].Path != "env_vars.HOST" || strings.Contains(issues[0].Message, "export X") {
		t.Errorf("issues = %+v, want one error on env_vars.HOST without the value", issues)
	}
}

func TestApplyEnv(t *testing.T) {
	t.Parallel()
	vars := map[string]string{"EDITOR": "vim", "VAULT_X": "${secret:VAULT_X}", "PATH": "/opt/bin"}
	const secret = "s3cr3t-value"
	tests := []struct {
		name        string
		nodes       map[string]node
		ctx         func(userconf.Context) userconf.Context
		in          userconf.EnvInput
		want        userconf.EnvResult
		wantContent string
		wantMode    fs.FileMode
		wantErr     string
	}{
		{
			name:        "new file with a secret is 0600",
			nodes:       map[string]node{"/home/jane": dir()},
			in:          userconf.EnvInput{Secrets: map[string]string{"VAULT_X": secret}},
			want:        userconf.EnvWritten,
			wantContent: block("export EDITOR='vim'", "export PATH='/opt/bin'", "export VAULT_X='"+secret+"'"),
			wantMode:    0o600,
		},
		{
			name:        "new file without secrets written is 0644",
			nodes:       map[string]node{"/home/jane": dir()},
			in:          userconf.EnvInput{Include: func(n string) bool { return n != "PATH" }},
			want:        userconf.EnvWritten,
			wantContent: block("export EDITOR='vim'"),
			wantMode:    0o644,
		},
		{
			name: "skipped keep their value, mode kept",
			nodes: map[string]node{"/home/jane/.bashrc": modeFile(0o640, "a\r\n"+
				block("export VAULT_X='old'", "export PATH='/usr/bin'", "export GONE='x'")+"b")},
			in:          userconf.EnvInput{Include: func(n string) bool { return n != "PATH" }},
			want:        userconf.EnvWritten,
			wantContent: "a\r\n" + block("export EDITOR='vim'", "export PATH='/usr/bin'", "export VAULT_X='old'") + "b",
			wantMode:    0o640,
		},
		{
			name:        "unchanged is not written",
			nodes:       map[string]node{"/home/jane/.bashrc": file(block("export EDITOR='vim'", "export PATH='/opt/bin'", "export VAULT_X='"+secret+"'"))},
			in:          userconf.EnvInput{Secrets: map[string]string{"VAULT_X": secret}},
			want:        userconf.EnvNotChanged,
			wantContent: block("export EDITOR='vim'", "export PATH='/opt/bin'", "export VAULT_X='"+secret+"'"),
			wantMode:    0o644,
		},
		{
			name:  "every variable left out",
			nodes: map[string]node{"/home/jane": dir()},
			in:    userconf.EnvInput{Include: func(string) bool { return false }},
			want:  userconf.EnvAllLeftOut,
		},
		{
			name:    "secret with a control character",
			nodes:   map[string]node{"/home/jane": dir()},
			in:      userconf.EnvInput{Secrets: map[string]string{"VAULT_X": secret + "\x1b[2J"}},
			wantErr: "env_vars.VAULT_X: the value must not contain",
		},
		{
			name:    "rc became a link outside home",
			nodes:   map[string]node{"/home/jane/.bashrc": link("/tmp/rc"), "/tmp/rc": file("")},
			wantErr: "~/.bashrc is a symbolic link to /tmp/rc, outside your home directory",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context()
			m := newFS(map[string]node{"/home/jane": dir()})
			env, issues := userconf.PlanEnv(vars, "", ctx, m)
			if issues.HasErrors() {
				t.Fatal(issues)
			}
			m = newFS(tt.nodes)
			got, err := userconf.ApplyEnv(env, tt.in, ctx, m, m)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("ApplyEnv() error = %v, want %q", err, tt.wantErr)
				}
				if strings.Contains(err.Error(), secret) {
					t.Errorf("error %q shows the secret", err)
				}
				if len(m.written) != 0 {
					t.Errorf("written = %v after an error", m.written)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("ApplyEnv() = %v, %v; want %v", got, err, tt.want)
			}
			rc := m.nodes["/home/jane/.bashrc"]
			if rc.data != tt.wantContent || rc.mode.Perm() != tt.wantMode {
				t.Errorf("~/.bashrc (%v):\n%q\nwant (%v):\n%q", rc.mode, rc.data, tt.wantMode, tt.wantContent)
			}
			if _, wrote := m.written["/home/jane/.bashrc"]; wrote != (tt.want == userconf.EnvWritten) {
				t.Errorf("written = %v, result %v", m.written, tt.want)
			}
		})
	}
}

func TestApplyEnvTargetChanged(t *testing.T) {
	t.Parallel()
	ctx := context()
	m := newFS(map[string]node{"/home/jane/.bashrc": link("a/rc"), "/home/jane/a/rc": file("")})
	env, issues := userconf.PlanEnv(map[string]string{"EDITOR": "vim"}, "", ctx, m)
	if issues.HasErrors() {
		t.Fatal(issues)
	}
	m.nodes["/home/jane/.bashrc"] = link("b/rc")
	m.nodes["/home/jane/b"], m.nodes["/home/jane/b/rc"] = dir(), file("")
	if _, err := userconf.ApplyEnv(env, userconf.EnvInput{}, ctx, m, m); !errors.Is(err, userconf.ErrChanged) {
		t.Errorf("ApplyEnv() error = %v, want ErrChanged", err)
	}
	if len(m.written) != 0 {
		t.Errorf("written = %v", m.written)
	}
}

func TestPlanEnvMiseActivation(t *testing.T) {
	t.Parallel()
	const bashLine = `eval "$('/usr/bin/mise' activate bash)"`
	block := func(lines ...string) string {
		return rcblock.Start + "\n" + rcblock.Comment + "\n" + strings.Join(lines, "\n") + "\n" + rcblock.End + "\n"
	}
	tests := []struct {
		name        string
		vars        map[string]string
		rc          *string
		misePath    string
		wantState   userconf.EnvState
		wantRemoved bool
		wantIssue   string
	}{
		{name: "new file, activation only", misePath: "/usr/bin/mise", wantState: userconf.EnvCreateFile},
		{name: "already there", rc: ptr("echo hi\n" + block(bashLine)), misePath: "/usr/bin/mise", wantState: userconf.EnvUnchanged},
		{name: "other path", rc: ptr(block(`eval "$('/usr/local/bin/mise' activate bash)"`)), misePath: "/usr/bin/mise", wantState: userconf.EnvReplace},
		{
			name: "removed when [mise] goes", vars: map[string]string{"EDITOR": "vim"},
			rc: ptr(block("export EDITOR='vim'", bashLine)), wantState: userconf.EnvReplace, wantRemoved: true,
		},
		{
			name: "activated outside the block", rc: ptr("eval \"$(mise activate bash)\"\n"), misePath: "/usr/bin/mise",
			wantState: userconf.EnvAppend, wantIssue: "~/.bashrc already activates mise (line 1)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			nodes := map[string]node{"/home/jane": dir()}
			if tt.rc != nil {
				nodes["/home/jane/.bashrc"] = file(*tt.rc)
			}
			env, issues := userconf.PlanEnv(tt.vars, tt.misePath, context(), newFS(nodes))
			if env == nil || env.State != tt.wantState || env.ActivationRemoved != tt.wantRemoved {
				t.Fatalf("PlanEnv() = %+v, want state %v, removed %v", env, tt.wantState, tt.wantRemoved)
			}
			if tt.misePath != "" && env.Activation != bashLine {
				t.Errorf("Activation = %q", env.Activation)
			}
			switch {
			case tt.wantIssue == "" && len(issues) != 0:
				t.Errorf("issues = %+v", issues)
			case tt.wantIssue != "" && (len(issues) != 1 || issues[0].Path != "mise" || !strings.Contains(issues[0].Message, tt.wantIssue)):
				t.Errorf("issues = %+v, want %q", issues, tt.wantIssue)
			}
		})
	}
}

func TestApplyEnvMiseActivation(t *testing.T) {
	t.Parallel()
	ctx := context()
	m := newFS(map[string]node{"/home/jane": dir()})
	env, issues := userconf.PlanEnv(nil, "/usr/bin/mise", ctx, m)
	if len(issues) != 0 || env == nil {
		t.Fatalf("PlanEnv() = %+v, %+v", env, issues)
	}
	// unpack finds mise elsewhere after the packages.
	if err := env.SetMise("/usr/local/bin/mise"); err != nil {
		t.Fatal(err)
	}
	got, err := userconf.ApplyEnv(env, userconf.EnvInput{}, ctx, m, m)
	if err != nil || got != userconf.EnvWritten {
		t.Fatalf("ApplyEnv() = %v, %v", got, err)
	}
	want := rcblock.Start + "\n" + rcblock.Comment + "\n" + `eval "$('/usr/local/bin/mise' activate bash)"` + "\n" + rcblock.End + "\n"
	if rc := m.nodes["/home/jane/.bashrc"]; rc.data != want || rc.mode.Perm() != 0o644 {
		t.Errorf("~/.bashrc (%v) = %q, want %q", rc.mode, rc.data, want)
	}
	if got, err := userconf.ApplyEnv(env, userconf.EnvInput{}, ctx, m, m); err != nil || got != userconf.EnvNotChanged {
		t.Errorf("ApplyEnv() again = %v, %v; want EnvNotChanged", got, err)
	}
	if err := env.SetMise("relative/mise"); err == nil {
		t.Error("SetMise(relative) = nil, want an error")
	}
	if err := env.SetMise(""); err != nil || env.Activation != "" {
		t.Errorf("SetMise(\"\") = %v, Activation %q", err, env.Activation)
	}
}

func TestApplyEnvVarsLeftOutWithActivation(t *testing.T) {
	t.Parallel()
	const bashLine = `eval "$('/usr/bin/mise' activate bash)"`
	ctx := context()
	rc := block(bashLine)
	m := newFS(map[string]node{"/home/jane/.bashrc": file(rc)})
	env, issues := userconf.PlanEnv(map[string]string{"PATH": "/opt/bin"}, "/usr/bin/mise", ctx, m)
	if issues.HasErrors() || env == nil {
		t.Fatalf("PlanEnv() = %+v, %+v", env, issues)
	}
	got, err := userconf.ApplyEnv(env, userconf.EnvInput{Include: func(string) bool { return false }}, ctx, m, m)
	if err != nil || got != userconf.EnvVarsLeftOut {
		t.Fatalf("ApplyEnv() = %v, %v; want EnvVarsLeftOut", got, err)
	}
	if len(m.written) != 0 || m.nodes["/home/jane/.bashrc"].data != rc {
		t.Errorf("written = %v, ~/.bashrc = %q; want it unchanged", m.written, m.nodes["/home/jane/.bashrc"].data)
	}
}

func TestPlanEnvMiseNoShell(t *testing.T) {
	t.Parallel()
	ctx := context()
	ctx.Rc.Shell = "/bin/tcsh"
	env, issues := userconf.PlanEnv(nil, "/usr/bin/mise", ctx, newFS(map[string]node{"/home/jane": dir()}))
	if env != nil || len(issues) != 1 || issues[0].Severity != manifest.Warning || issues[0].Path != "mise" {
		t.Errorf("PlanEnv() = %+v, %+v; want no block and a warning on mise", env, issues)
	}
	if env, issues := userconf.PlanEnv(nil, "", ctx, nil); env != nil || issues != nil {
		t.Errorf("PlanEnv() without vars and mise = %+v, %+v", env, issues)
	}
}
