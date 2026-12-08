package plan_test

import (
	"io/fs"
	"slices"
	"testing"
	"time"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/rcblock"
	"github.com/valise-dev/valise-cli/internal/userconf"
)

// homeOnly is a machine where only /home/jane exists, a directory of the
// user.
type homeOnly struct{}

type dirInfo string

func (d dirInfo) Name() string     { return string(d) }
func (dirInfo) Size() int64        { return 0 }
func (dirInfo) Mode() fs.FileMode  { return fs.ModeDir | 0o755 }
func (dirInfo) ModTime() time.Time { return time.Time{} }
func (dirInfo) IsDir() bool        { return true }
func (dirInfo) Sys() any           { return nil }

func (homeOnly) Lstat(p string) (fs.FileInfo, error) {
	switch p {
	case "/", "/home", "/home/jane":
		return dirInfo(p), nil
	}
	return nil, fs.ErrNotExist
}
func (homeOnly) Readlink(string) (string, error)  { return "", fs.ErrInvalid }
func (homeOnly) ReadFile(string) ([]byte, error)  { return nil, fs.ErrNotExist }
func (homeOnly) Owner(fs.FileInfo) (uint32, bool) { return 1000, true }

func TestConfigure(t *testing.T) {
	t.Parallel()
	ctx := userconf.Context{
		Templates: manifest.TemplateValues{UserHome: "/home/jane"},
		Home:      "/home/jane", UID: 1000,
		Rc: rcblock.Env{Home: "/home/jane", Shell: "/bin/bash"}, GOOS: "linux",
	}
	m := &manifest.Manifest{
		Folders: map[string]string{"code": "~/code", "home": "~", "bad": "/etc/x"},
		EnvVars: map[string]string{"EDITOR": "vim"},
		Shell:   &manifest.Shell{},
	}
	pl, issues := plan.Configure(plan.Plan{}, m, ctx, homeOnly{})
	if len(issues) != 1 || issues[0].Path != "folders.bad" {
		t.Errorf("issues = %+v, want one on folders.bad", issues)
	}
	if len(pl.Folders) != 2 || pl.FoldersToCreate() != 1 {
		t.Errorf("folders = %+v, want 2 with 1 to create", pl.Folders)
	}
	if pl.Env == nil || pl.Env.State != userconf.EnvCreateFile || pl.Env.Shown != "~/.bashrc" {
		t.Errorf("env = %+v, want ~/.bashrc created", pl.Env)
	}
	if !pl.HasChanges() || pl.HasSteps() {
		t.Errorf("HasChanges() = %v, HasSteps() = %v; want true, false", pl.HasChanges(), pl.HasSteps())
	}
	if got := plan.PresentSections(m); !slices.Equal(got, []string{"shell", "folders", "env_vars"}) {
		t.Errorf("PresentSections() = %q", got)
	}
	// Without the sections nothing is read.
	empty, issues := plan.Configure(plan.Plan{}, &manifest.Manifest{}, userconf.Context{}, nil)
	if len(issues) != 0 || empty.Env != nil || empty.Folders != nil || empty.HasChanges() {
		t.Errorf("Configure() of an empty manifest = %+v, %+v", empty, issues)
	}
}

func TestHasChanges(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		pl   plan.Plan
		want bool
	}{
		{"empty", plan.Plan{}, false},
		{"hooks only", plan.Plan{Hooks: []string{"echo"}}, false},
		{"install", plan.Plan{Install: []plan.Command{{Argv: []string{"x"}}}}, true},
		{"folders present", plan.Plan{Folders: []userconf.Folder{{State: userconf.FolderExists}}}, false},
		{"folder to create", plan.Plan{Folders: []userconf.Folder{{State: userconf.FolderCreate}}}, true},
		{"env unchanged", plan.Plan{Env: &userconf.Env{State: userconf.EnvUnchanged}}, false},
		{"env after secrets", plan.Plan{Env: &userconf.Env{State: userconf.EnvAfterSecrets}}, true},
	}
	for _, tt := range tests {
		if got := tt.pl.HasChanges(); got != tt.want {
			t.Errorf("%s: HasChanges() = %v, want %v", tt.name, got, tt.want)
		}
	}
}
