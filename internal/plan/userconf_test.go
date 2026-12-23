package plan_test

import (
	"io/fs"
	"path"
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
func (homeOnly) Readlink(string) (string, error)       { return "", fs.ErrInvalid }
func (homeOnly) ReadFile(string) ([]byte, error)       { return nil, fs.ErrNotExist }
func (homeOnly) ReadDir(string, int) ([]string, error) { return nil, fs.ErrNotExist }
func (homeOnly) Owner(fs.FileInfo) (uint32, bool)      { return 1000, true }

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
	pl, issues := plan.Configure(plan.Plan{}, m, ctx, homeOnly{}, nil, nil)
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
	withMise := *m
	withMise.Mise = &manifest.Mise{Tools: map[string]string{"node": "lts"}}
	if got := plan.PresentSections(&withMise); !slices.Equal(got, []string{"mise", "shell", "folders", "env_vars"}) {
		t.Errorf("PresentSections() with [mise] = %q", got)
	}
	// Without the sections nothing is read.
	empty, issues := plan.Configure(plan.Plan{}, &manifest.Manifest{}, userconf.Context{}, nil, nil, nil)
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

// treeMachine is a machine of nodes, by path: directories (mode with
// fs.ModeDir), regular files with their content and symbolic links to
// link. The parents of every node are directories; everything is the
// user's.
type treeMachine map[string]treeNode

type treeNode struct {
	mode fs.FileMode
	data string
	link string
}

type treeInfo struct {
	name string
	n    treeNode
}

func (i treeInfo) Name() string      { return i.name }
func (i treeInfo) Size() int64       { return int64(len(i.n.data)) }
func (i treeInfo) Mode() fs.FileMode { return i.n.mode }
func (treeInfo) ModTime() time.Time  { return time.Time{} }
func (i treeInfo) IsDir() bool       { return i.n.mode.IsDir() }
func (treeInfo) Sys() any            { return nil }

func newTree(nodes map[string]treeNode) treeMachine {
	m := treeMachine{"/": {mode: fs.ModeDir | 0o755}}
	for p, n := range nodes {
		m[p] = n
		for d := path.Dir(p); d != "/"; d = path.Dir(d) {
			if _, ok := nodes[d]; !ok {
				m[d] = treeNode{mode: fs.ModeDir | 0o755}
			}
		}
	}
	return m
}

func (m treeMachine) Lstat(p string) (fs.FileInfo, error) {
	if n, ok := m[p]; ok {
		return treeInfo{path.Base(p), n}, nil
	}
	return nil, &fs.PathError{Op: "lstat", Path: p, Err: fs.ErrNotExist}
}

func (m treeMachine) Readlink(p string) (string, error) {
	if n, ok := m[p]; ok && n.mode&fs.ModeSymlink != 0 {
		return n.link, nil
	}
	return "", &fs.PathError{Op: "readlink", Path: p, Err: fs.ErrInvalid}
}

func (m treeMachine) ReadFile(p string) ([]byte, error) {
	if n, ok := m[p]; ok && n.mode.IsRegular() {
		return []byte(n.data), nil
	}
	return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
}

func (m treeMachine) ReadDir(p string, n int) ([]string, error) {
	var names []string
	for q := range m {
		if q != p && path.Dir(q) == p && len(names) < n {
			names = append(names, path.Base(q))
		}
	}
	slices.Sort(names)
	return names, nil
}

func (treeMachine) Owner(fs.FileInfo) (uint32, bool) { return 1000, true }

// gitFinder finds git at its path, or nowhere when empty.
type gitFinder string

func (f gitFinder) LookRootProgram(name string) (string, error) {
	if f == "" || name != "git" {
		return "", fs.ErrNotExist
	}
	return string(f), nil
}

func TestConfigureDotfiles(t *testing.T) {
	t.Parallel()
	ctx := userconf.Context{
		Templates: manifest.TemplateValues{UserHome: "/home/jane"},
		Home:      "/home/jane", UID: 1000, ManifestDir: "/home/jane/env",
		Rc: rcblock.Env{Home: "/home/jane", Shell: "/bin/bash"}, GOOS: "linux",
	}
	str := func(s string) *string { return &s }
	tree := newTree(map[string]treeNode{
		"/home/jane/env/dots/.bashrc":    {mode: 0o644, data: "alias ll='ls -l'\n"},
		"/home/jane/env/dots/.gitconfig": {mode: 0o644, data: "[user]\n\tname = Jane\n"},
	})
	m := &manifest.Manifest{
		Dotfiles: &manifest.Dotfiles{Source: str("dots")},
		EnvVars:  map[string]string{"EDITOR": "vim"},
		Git:      &manifest.Git{Name: str("Jane")},
	}
	pl, issues := plan.Configure(plan.Plan{}, m, ctx, tree, gitFinder(""), nil)
	if len(issues) != 0 {
		t.Fatalf("issues = %+v", issues)
	}
	if pl.Dotfiles == nil || len(pl.Dotfiles.Items) != 2 || !pl.HasChanges() {
		t.Fatalf("dotfiles = %+v", pl.Dotfiles)
	}
	// env_vars and git are planned against the files the dotfiles link.
	if pl.Env.Target != "/home/jane/env/dots/.bashrc" || pl.Env.State != userconf.EnvAppend {
		t.Errorf("env = %+v, want the block appended to the linked rc file", pl.Env)
	}
	if pl.Git.Target != "/home/jane/env/dots/.gitconfig" || pl.Git.State != userconf.GitUnchanged {
		t.Errorf("git = %+v, want the linked file, already holding the name", pl.Git)
	}

	// Only the dotfiles: a change on their own.
	only, _ := plan.Configure(plan.Plan{}, &manifest.Manifest{Dotfiles: m.Dotfiles}, ctx, tree, nil, nil)
	if !only.HasChanges() || only.HasSteps() {
		t.Errorf("HasChanges() = %v, HasSteps() = %v; want true, false", only.HasChanges(), only.HasSteps())
	}
}

func TestConfigureDotfilesClone(t *testing.T) {
	t.Parallel()
	ctx := userconf.Context{Home: "/home/jane", UID: 1000, Rc: rcblock.Env{Home: "/home/jane", Shell: "/bin/bash"}, GOOS: "linux"}
	url := "https://example.com/jane/dots.git"
	m := &manifest.Manifest{Dotfiles: &manifest.Dotfiles{Source: &url}, EnvVars: map[string]string{"EDITOR": "vim"}}
	tree := newTree(map[string]treeNode{"/home/jane": {mode: fs.ModeDir | 0o755}})
	packages := []plan.Package{{ToolID: "git", Name: "git"}}
	pl, issues := plan.Configure(plan.Plan{Packages: packages}, m, ctx, tree, gitFinder(""), nil)
	if len(issues) != 0 || pl.Dotfiles.Clone == nil || !pl.Dotfiles.Clone.GitAfterInstall {
		t.Fatalf("clone = %+v, issues %+v; want git found after the packages", pl.Dotfiles.Clone, issues)
	}
	// Planned before the clone: the rc file as it is.
	if pl.Env.State != userconf.EnvCreateFile {
		t.Errorf("env = %+v", pl.Env)
	}
	// After the clone, ~/.bashrc is the one of the clone.
	tree["/home/jane/.dotfiles"] = treeNode{mode: fs.ModeDir | 0o755}
	tree["/home/jane/.dotfiles/.git"] = treeNode{mode: fs.ModeDir | 0o755}
	tree["/home/jane/.dotfiles/.git/config"] = treeNode{mode: 0o644, data: "[remote \"origin\"]\n\turl = " + url + "\n"}
	tree["/home/jane/.dotfiles/.bashrc"] = treeNode{mode: 0o644, data: "alias g=git\n"}
	again, issues := plan.ConfigureAfterClone(pl, m, ctx, tree, gitFinder(""))
	if len(issues) != 0 || again.Dotfiles.Clone != nil || len(again.Dotfiles.Items) != 1 {
		t.Fatalf("after the clone: dotfiles %+v, issues %+v", again.Dotfiles, issues)
	}
	if again.Env.Target != "/home/jane/.dotfiles/.bashrc" || again.Env.State != userconf.EnvAppend {
		t.Errorf("after the clone: env = %+v", again.Env)
	}
	// Without git anywhere, the clone is an error.
	if _, issues := plan.Configure(plan.Plan{}, m, ctx, newTree(map[string]treeNode{"/home/jane": {mode: fs.ModeDir | 0o755}}), gitFinder(""), nil); !issues.HasErrors() {
		t.Errorf("no git: issues = %+v, want an error", issues)
	}
}
