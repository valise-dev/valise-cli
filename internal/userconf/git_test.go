package userconf_test

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/userconf"
)

func ptr(s string) *string { return &s }

// janeGit sets the three values of [git].
var janeGit = manifest.Git{Name: ptr("Jane Doe"), Email: ptr("jane@example.com"), DefaultBranch: ptr("main")}

func TestPlanGit(t *testing.T) {
	t.Parallel()
	const current = "[user]\n\tname = Jane Doe\n\temail = jane@example.com\n[init]\n\tdefaultBranch = main\n"
	xdg := context()
	xdg.Rc.XDGConfigHome = "/home/jane/xdg"
	noHome := context()
	noHome.Home = ""
	other := file("[user]\n")
	other.uid = 0
	big := file("")
	big.size = 1<<20 + 1
	tests := []struct {
		name      string
		git       manifest.Git
		ctx       userconf.Context
		nodes     map[string]node
		want      userconf.Git
		current   []string
		wantErr   string
		wantWarns []string
	}{
		{
			name: "new file", git: janeGit, ctx: context(), nodes: map[string]node{"/home/jane": dir()},
			want: userconf.Git{File: "/home/jane/.gitconfig", Target: "/home/jane/.gitconfig", Shown: "~/.gitconfig", State: userconf.GitCreateFile, Mode: 0o644},
		},
		{
			name: "home file wins over xdg", git: janeGit, ctx: context(),
			nodes:   map[string]node{"/home/jane/.gitconfig": modeFile(0o600, "[user]\n\tname = Old\n"), "/home/jane/.config/git/config": file(current)},
			want:    userconf.Git{File: "/home/jane/.gitconfig", Target: "/home/jane/.gitconfig", Shown: "~/.gitconfig", State: userconf.GitUpdate, Mode: 0o600},
			current: []string{"Old"},
		},
		{
			name: "default xdg file", git: janeGit, ctx: context(), nodes: map[string]node{"/home/jane/.config/git/config": file(current)},
			want: userconf.Git{
				File: "/home/jane/.config/git/config", Target: "/home/jane/.config/git/config", Shown: "~/.config/git/config",
				State: userconf.GitUnchanged, Mode: 0o644,
			},
			current: []string{"Jane Doe", "jane@example.com", "main"},
		},
		{
			name: "XDG_CONFIG_HOME", git: manifest.Git{Name: ptr("Jane Doe")}, ctx: xdg,
			nodes: map[string]node{"/home/jane/xdg/git/config": file(""), "/home/jane/.config/git/config": file("")},
			want: userconf.Git{
				File: "/home/jane/xdg/git/config", Target: "/home/jane/xdg/git/config", Shown: "~/xdg/git/config",
				State: userconf.GitUpdate, Mode: 0o644,
			},
		},
		{
			name: "link inside home", git: janeGit, ctx: context(),
			nodes: map[string]node{"/home/jane/.gitconfig": link("dotfiles/gitconfig"), "/home/jane/dotfiles/gitconfig": file(current)},
			want: userconf.Git{
				File: "/home/jane/.gitconfig", Target: "/home/jane/dotfiles/gitconfig", Shown: "~/.gitconfig",
				State: userconf.GitUnchanged, Mode: 0o644,
			},
			current: []string{"Jane Doe", "jane@example.com", "main"},
		},
		{
			name: "includes", git: manifest.Git{Email: ptr("jane@example.com")}, ctx: context(),
			nodes: map[string]node{"/home/jane/.gitconfig": file("[include]\n\tpath = ~/.gitconfig.local\n")},
			want:  userconf.Git{File: "/home/jane/.gitconfig", Target: "/home/jane/.gitconfig", Shown: "~/.gitconfig", State: userconf.GitUpdate, Mode: 0o644},
			wantWarns: []string{"~/.gitconfig has [include] or [includeIf] sections; valise does not read the files they include, " +
				"which may set these values again"},
		},
		{
			name: "link outside home", git: janeGit, ctx: context(),
			nodes:   map[string]node{"/home/jane": dir(), "/home/jane/.gitconfig": link("/tmp/gc"), "/tmp/gc": file("")},
			wantErr: "~/.gitconfig is a symbolic link to /tmp/gc, outside your home directory; valise does not write there",
		},
		{
			name: "dangling link", git: janeGit, ctx: context(),
			nodes:   map[string]node{"/home/jane/.gitconfig": link("gone")},
			wantErr: "~/.gitconfig is a symbolic link to /home/jane/gone, which does not exist",
		},
		{
			name: "other owner", git: janeGit, ctx: context(), nodes: map[string]node{"/home/jane/.gitconfig": other},
			wantErr: "~/.gitconfig is owned by another user",
		},
		{
			name: "too large", git: janeGit, ctx: context(), nodes: map[string]node{"/home/jane/.gitconfig": big},
			wantErr: "~/.gitconfig is larger than 1048576 bytes",
		},
		{
			name: "syntax error", git: janeGit, ctx: context(), nodes: map[string]node{"/home/jane/.gitconfig": file("[user]\n\tname = \"x\n")},
			wantErr: "~/.gitconfig line 2: quoted value not closed with \"; valise does not rewrite a file git would not read",
		},
		{
			name: "set twice", git: janeGit, ctx: context(),
			nodes:   map[string]node{"/home/jane/.gitconfig": file("[user]\n\tname = A\n[user]\n\tname = B\n")},
			wantErr: "~/.gitconfig: user.name is set more than once",
		},
		{
			name: "no home", git: janeGit, ctx: noHome, nodes: map[string]node{},
			wantErr: "the home directory is not known",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, issues := userconf.PlanGit(tt.git, tt.ctx, newFS(tt.nodes))
			var errs, warns []string
			for _, is := range issues {
				if is.Path != "git" {
					t.Errorf("issue path = %q", is.Path)
				}
				if is.Severity == manifest.Warning {
					warns = append(warns, is.Message)
				} else {
					errs = append(errs, is.Message)
				}
			}
			if tt.wantErr != "" {
				if len(errs) != 1 || !strings.Contains(errs[0], tt.wantErr) {
					t.Errorf("errors = %q, want %q", errs, tt.wantErr)
				}
				return
			}
			if len(errs) > 0 || !slices.Equal(warns, tt.wantWarns) {
				t.Fatalf("errors = %q, warnings = %q; want %q", errs, warns, tt.wantWarns)
			}
			var currents []string
			for _, k := range got.Keys {
				if k.HasCurrent {
					currents = append(currents, k.Current)
				}
			}
			if !slices.Equal(currents, tt.current) {
				t.Errorf("current values = %q, want %q", currents, tt.current)
			}
			if got.File != tt.want.File || got.Target != tt.want.Target || got.Shown != tt.want.Shown ||
				got.State != tt.want.State || got.Mode != tt.want.Mode || got.Includes != (tt.wantWarns != nil) {
				t.Errorf("git = %+v, want %+v", *got, tt.want)
			}
		})
	}
	if g, issues := userconf.PlanGit(manifest.Git{}, context(), newFS(nil)); g != nil || issues != nil {
		t.Errorf("PlanGit() without values = %+v, %v", g, issues)
	}
}

func TestPlanGitKeys(t *testing.T) {
	t.Parallel()
	g, issues := userconf.PlanGit(manifest.Git{DefaultBranch: ptr("trunk"), Name: ptr("J")}, context(), newFS(map[string]node{"/home/jane": dir()}))
	if len(issues) != 0 {
		t.Fatal(issues)
	}
	var got []string
	for _, k := range g.Keys {
		got = append(got, k.Path+"="+k.Variable()+"="+k.Want)
	}
	if want := []string{"git.name=user.name=J", "git.default_branch=init.defaultBranch=trunk"}; !slices.Equal(got, want) {
		t.Errorf("keys = %q, want %q", got, want)
	}
}

func TestApplyGit(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		nodes       map[string]node
		file        string
		wantContent string
		wantMode    fs.FileMode
		wantChanged bool
	}{
		{
			name: "new file", nodes: map[string]node{"/home/jane": dir()}, file: "/home/jane/.gitconfig",
			wantContent: "[user]\n\tname = Jane Doe\n\temail = jane@example.com\n[init]\n\tdefaultBranch = main\n",
			wantMode:    0o644, wantChanged: true,
		},
		{
			name:  "edit in place, mode kept",
			nodes: map[string]node{"/home/jane/.gitconfig": modeFile(0o600, "# mine\n[user]\n\tname = Old\n[alias]\n\tst = status\n")},
			file:  "/home/jane/.gitconfig",
			wantContent: "# mine\n[user]\n\tname = Jane Doe\n\temail = jane@example.com\n[alias]\n\tst = status\n" +
				"[init]\n\tdefaultBranch = main\n",
			wantMode: 0o600, wantChanged: true,
		},
		{
			name:  "xdg through a link",
			nodes: map[string]node{"/home/jane/.config/git/config": link("../../dots/git"), "/home/jane/dots/git": file("[core]\n\teditor = vim\n")},
			file:  "/home/jane/dots/git",
			wantContent: "[core]\n\teditor = vim\n[user]\n\tname = Jane Doe\n\temail = jane@example.com\n" +
				"[init]\n\tdefaultBranch = main\n",
			wantMode: 0o644, wantChanged: true,
		},
		{
			name:        "unchanged",
			nodes:       map[string]node{"/home/jane/.gitconfig": file("[user]\nname=Jane Doe\nemail=jane@example.com\n[init]\ndefaultbranch=main\n")},
			file:        "/home/jane/.gitconfig",
			wantContent: "[user]\nname=Jane Doe\nemail=jane@example.com\n[init]\ndefaultbranch=main\n",
			wantMode:    0o644,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context()
			m := newFS(tt.nodes)
			g, issues := userconf.PlanGit(janeGit, ctx, m)
			if issues.HasErrors() {
				t.Fatal(issues)
			}
			changed, err := userconf.ApplyGit(g, ctx, m, m)
			if err != nil || changed != tt.wantChanged {
				t.Fatalf("ApplyGit() = %v, %v; want %v", changed, err, tt.wantChanged)
			}
			n := m.nodes[tt.file]
			if n.data != tt.wantContent || n.mode.Perm() != tt.wantMode {
				t.Errorf("%s (%v):\n%q\nwant (%v):\n%q", tt.file, n.mode, n.data, tt.wantMode, tt.wantContent)
			}
			if _, wrote := m.written[tt.file]; wrote != tt.wantChanged || len(m.written) > 1 {
				t.Errorf("written = %v", m.written)
			}
			// A second run changes nothing.
			if g2, _ := userconf.PlanGit(janeGit, ctx, m); g2.State != userconf.GitUnchanged {
				t.Errorf("state after apply = %v", g2.State)
			}
			if changed, err := userconf.ApplyGit(g, ctx, m, m); changed || err != nil {
				t.Errorf("ApplyGit() again = %v, %v", changed, err)
			}
		})
	}
}

func TestApplyGitFailures(t *testing.T) {
	t.Parallel()
	ctx := context()
	m := newFS(map[string]node{"/home/jane/.gitconfig": link("a"), "/home/jane/a": file("")})
	g, issues := userconf.PlanGit(janeGit, ctx, m)
	if issues.HasErrors() {
		t.Fatal(issues)
	}
	m.nodes["/home/jane/.gitconfig"] = link("b")
	m.nodes["/home/jane/b"] = file("")
	if _, err := userconf.ApplyGit(g, ctx, m, m); !errors.Is(err, userconf.ErrChanged) {
		t.Errorf("ApplyGit() error = %v, want ErrChanged", err)
	}
	// The file became one git would not read.
	m.nodes["/home/jane/.gitconfig"] = file("[user\n")
	g.Target = "/home/jane/.gitconfig"
	if _, err := userconf.ApplyGit(g, ctx, m, m); err == nil || strings.Contains(err.Error(), "Jane") {
		t.Errorf("ApplyGit() error = %v", err)
	}
	m.nodes["/home/jane/.gitconfig"] = file("")
	m.writeErr = errors.New("disk full")
	if _, err := userconf.ApplyGit(g, ctx, m, m); err == nil || !strings.Contains(err.Error(), "write ~/.gitconfig") {
		t.Errorf("ApplyGit() error = %v", err)
	}
	if len(m.written) != 0 {
		t.Errorf("written = %v", m.written)
	}
}

func TestPlanGitConfigGlobal(t *testing.T) {
	t.Parallel()
	ctx := context()
	ctx.GitConfigGlobal = "/home/jane/work.gitconfig"
	g, issues := userconf.PlanGit(janeGit, ctx, newFS(map[string]node{"/home/jane": dir()}))
	want := "GIT_CONFIG_GLOBAL is set: git reads /home/jane/work.gitconfig instead of your global configuration files, " +
		"and valise writes these values to ~/.gitconfig"
	if len(issues) != 1 || issues[0].Severity != manifest.Warning || issues[0].Message != want || g.File != "/home/jane/.gitconfig" {
		t.Errorf("PlanGit() = %+v, %+v; want a warning %q", g, issues, want)
	}
}
