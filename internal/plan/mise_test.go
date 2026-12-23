package plan_test

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
	"github.com/valise-dev/valise-cli/internal/rcblock"
	"github.com/valise-dev/valise-cli/internal/userconf"
)

// fakeMise finds mise at found, or nowhere when found is empty, and says
// the package installs it at /usr/bin/mise. err replaces the error, and
// inPath is the mise found in PATH.
type fakeMise struct {
	found  string
	err    error
	inPath string
}

func (f fakeMise) FindMise() (string, error) {
	if f.err != nil {
		return "", f.err
	}
	if f.found == "" {
		return "", &fs.PathError{Op: "find", Path: "mise", Err: fs.ErrNotExist}
	}
	return f.found, nil
}

func (fakeMise) MiseInstallPath() string { return "/usr/bin/mise" }

func (f fakeMise) MiseInPath() string { return f.inPath }

// fakeBrewMise is fakeMise with Homebrew whose path is not known: where it
// installs mise cannot be told.
type fakeBrewMise struct{ fakeMise }

func (fakeBrewMise) MiseInstallPath() string { return "" }

func janeMiseContext(shell string) userconf.Context {
	return userconf.Context{
		Templates: manifest.TemplateValues{UserHome: "/home/jane"},
		Home:      "/home/jane", UID: 1000,
		Rc: rcblock.Env{Home: "/home/jane", Shell: shell}, GOOS: "linux",
	}
}

func miseManifest(tools map[string]string) *manifest.Manifest {
	return &manifest.Manifest{Tools: map[string]manifest.Tool{}, Mise: &manifest.Mise{Tools: tools}}
}

func TestConfigureMise(t *testing.T) {
	t.Parallel()
	tools := map[string]string{"node": "lts", "jq": "latest", "npm:prettier": "latest"}
	tests := []struct {
		name       string
		pl         plan.Plan
		inTools    bool
		finder     plan.MiseFinder
		wantPath   string
		wantAfter  bool
		wantErr    string
		activation string
	}{
		{
			name: "installed", finder: fakeMise{found: "/usr/bin/mise"}, wantPath: "/usr/bin/mise",
			activation: `eval "$('/usr/bin/mise' activate bash)"`,
		},
		{
			name: "installed by the packages", pl: plan.Plan{Packages: []plan.Package{{ToolID: "mise", Name: "mise"}}},
			inTools: true, finder: fakeMise{}, wantPath: "/usr/bin/mise", wantAfter: true,
			activation: `eval "$('/usr/bin/mise' activate bash)"`,
		},
		{name: "not installed", finder: fakeMise{}, wantErr: `add mise = "latest" to [tools]`},
		{
			name: "not installed, only outside the system directories", finder: fakeMise{inPath: "/home/jane/.local/bin/mise"},
			wantErr: "mise is at ~/.local/bin/mise, but not where valise runs it from (find mise: file does not exist); " +
				"valise only runs a mise installed there or by [tools], never one found in PATH: " +
				`add mise = "latest" to [tools]`,
		},
		{
			name: "brew installs it where it cannot tell", pl: plan.Plan{Packages: []plan.Package{{ToolID: "mise", Name: "mise"}}},
			inTools: true, finder: fakeBrewMise{}, wantErr: "cannot tell where brew installs it",
		},
		{
			name: "dnf", pl: plan.Plan{Target: catalog.Target{Manager: platform.ManagerDNF}}, inTools: true,
			finder: fakeMise{}, wantErr: "copr enable jdxcode/mise",
		},
		{name: "in tools with an error", inTools: true, finder: fakeMise{}, wantErr: "[tools] cannot install it here"},
		{name: "skipped by platforms", pl: plan.Plan{Skipped: []string{"mise"}}, inTools: true, finder: fakeMise{}, wantErr: "leaves it out"},
		{name: "unusable", finder: fakeMise{err: errors.New("owned by jane")}, wantErr: "mise cannot be used: owned by jane"},
		{name: "no finder", wantErr: "cannot look for mise"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := miseManifest(tools)
			if tt.inTools {
				m.Tools["mise"] = manifest.Tool{}
			}
			pl, issues := plan.Configure(tt.pl, m, janeMiseContext("/bin/bash"), homeOnly{}, nil, tt.finder)
			if tt.wantErr != "" {
				if len(issues) != 1 || issues[0].Path != "mise" || issues[0].Severity != manifest.Error ||
					!strings.Contains(issues[0].Message, tt.wantErr) {
					t.Fatalf("issues = %+v, want one error on mise with %q", issues, tt.wantErr)
				}
				if pl.Mise != nil || pl.Env != nil {
					t.Errorf("Mise = %+v, Env = %+v; want neither", pl.Mise, pl.Env)
				}
				return
			}
			if len(issues) != 0 {
				t.Fatalf("issues = %+v", issues)
			}
			mi := pl.Mise
			if mi == nil || mi.Path != tt.wantPath || mi.AfterInstall != tt.wantAfter || !mi.HasChanges() || !pl.HasChanges() {
				t.Fatalf("Mise = %+v", mi)
			}
			want := tt.wantPath + " use --global jq@latest node@lts"
			if got := mi.Command.String(); got != want || mi.Command.Sudo {
				t.Errorf("Command = %q, want %q without sudo", got, want)
			}
			if !slices.Equal(mi.Skipped, []string{"npm:prettier"}) {
				t.Errorf("Skipped = %q", mi.Skipped)
			}
			if mi.ConfigFile != "/home/jane/.config/mise/config.toml" || mi.ConfigShown != "~/.config/mise/config.toml" {
				t.Errorf("ConfigFile = %q, %q", mi.ConfigFile, mi.ConfigShown)
			}
			if mi.Dir != "/home/jane" {
				t.Errorf("Dir = %q, want the home directory", mi.Dir)
			}
			if pl.Env == nil || pl.Env.Activation != tt.activation || len(pl.Env.Vars) != 0 || pl.Env.State != userconf.EnvCreateFile {
				t.Errorf("Env = %+v, want the block with %q", pl.Env, tt.activation)
			}
		})
	}
}

func TestConfigureMiseNoHome(t *testing.T) {
	t.Parallel()
	ctx := janeMiseContext("/bin/bash")
	ctx.Home = "relative"
	pl, issues := plan.Configure(plan.Plan{}, miseManifest(map[string]string{"node": "22"}), ctx, homeOnly{}, nil,
		fakeMise{found: "/usr/bin/mise"})
	if pl.Mise != nil || !issues.HasErrors() || !strings.Contains(issues[0].Message, "cannot tell the home directory") {
		t.Errorf("Configure() = %+v, %+v; want an error about the home directory", pl.Mise, issues)
	}
}

func TestConfigureMiseOnlyBackends(t *testing.T) {
	t.Parallel()
	pl, issues := plan.Configure(plan.Plan{}, miseManifest(map[string]string{"cargo:ripgrep": "latest"}),
		janeMiseContext("/bin/bash"), homeOnly{}, nil, fakeMise{})
	if len(issues) != 0 || pl.Mise == nil || pl.Mise.HasChanges() || pl.Env != nil || pl.HasChanges() {
		t.Errorf("Configure() = %+v, %+v; want [mise] with nothing to install and no error", pl.Mise, issues)
	}
	if pl.NotPlanned != nil {
		t.Errorf("NotPlanned = %q", pl.NotPlanned)
	}
}

func TestConfigureMiseConfigFile(t *testing.T) {
	t.Parallel()
	ctx := janeMiseContext("/usr/bin/fish")
	ctx.Rc.XDGConfigHome = "/home/jane/xdg"
	pl, issues := plan.Configure(plan.Plan{}, miseManifest(map[string]string{"go": "1.25"}), ctx, homeOnly{}, nil,
		fakeMise{found: "/usr/bin/mise"})
	if len(issues) != 0 || pl.Mise == nil {
		t.Fatalf("Configure() = %+v, %+v", pl.Mise, issues)
	}
	if pl.Mise.ConfigFile != "/home/jane/xdg/mise/config.toml" {
		t.Errorf("ConfigFile = %q", pl.Mise.ConfigFile)
	}
	if want := `'/usr/bin/mise' activate fish | source`; pl.Env == nil || pl.Env.Activation != want ||
		pl.Env.Shown != "~/xdg/fish/config.fish" {
		t.Errorf("Env = %+v, want %q in config.fish", pl.Env, want)
	}
}

func TestConfigureMiseWithEnvVars(t *testing.T) {
	t.Parallel()
	m := miseManifest(map[string]string{"node": "22"})
	m.EnvVars = map[string]string{"EDITOR": "vim"}
	rc := rcblock.Start + "\n" + rcblock.Comment + "\nexport EDITOR='vim'\n" +
		`eval "$('/usr/bin/mise' activate zsh)"` + "\n" + rcblock.End + "\neval \"$(~/.local/bin/mise activate zsh)\"\n"
	tree := newTree(map[string]treeNode{"/home/jane/.zshrc": {mode: 0o644, data: rc}})
	pl, issues := plan.Configure(plan.Plan{}, m, janeMiseContext("/bin/zsh"), tree, nil, fakeMise{found: "/usr/bin/mise"})
	if pl.Env == nil || pl.Env.State != userconf.EnvUnchanged || len(pl.Env.Vars) != 1 {
		t.Fatalf("Env = %+v, want the block unchanged", pl.Env)
	}
	if len(issues) != 1 || issues[0].Path != "mise" || issues[0].Severity != manifest.Warning ||
		!strings.Contains(issues[0].Message, "~/.zshrc already activates mise (line 6)") ||
		!strings.Contains(issues[0].Message, "remove one of them") {
		t.Errorf("issues = %+v, want the warning about line 6", issues)
	}
}

func TestConfigureMiseUnknownShell(t *testing.T) {
	t.Parallel()
	pl, issues := plan.Configure(plan.Plan{}, miseManifest(map[string]string{"node": "22"}), janeMiseContext("/bin/tcsh"),
		homeOnly{}, nil, fakeMise{found: "/usr/bin/mise"})
	if pl.Env != nil || pl.Mise == nil || !pl.Mise.HasChanges() {
		t.Errorf("Configure() = %+v, %+v; want mise planned without the block", pl.Mise, pl.Env)
	}
	if len(issues) != 1 || issues[0].Severity != manifest.Warning || issues[0].Path != "mise" ||
		!strings.Contains(issues[0].Message, "mise is not activated") {
		t.Errorf("issues = %+v", issues)
	}
}

func TestMiseCommand(t *testing.T) {
	t.Parallel()
	got := plan.MiseCommand("/usr/bin/mise", []manifest.MiseTool{{Name: "node", Version: "lts"}, {Name: "pnpm", Version: "10"}})
	if want := []string{"/usr/bin/mise", "use", "--global", "node@lts", "pnpm@10"}; !slices.Equal(got.Argv, want) || got.Sudo {
		t.Errorf("MiseCommand() = %+v, want %q", got, want)
	}
	var nilMise *plan.Mise
	if nilMise.HasChanges() {
		t.Error("nil Mise has changes")
	}
}
