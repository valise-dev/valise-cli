package packing_test

import (
	"io/fs"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/valise-dev/valise-cli/internal/misecfg"
	"github.com/valise-dev/valise-cli/internal/packing"
	"github.com/valise-dev/valise-cli/internal/toolscan"
)

// miseEnv returns a getenv over kv, pairs of names and values.
func miseEnv(kv ...string) func(string) string {
	vars := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		vars[kv[i]] = kv[i+1]
	}
	return func(name string) string { return vars[name] }
}

func TestReadMiseConfig(t *testing.T) {
	t.Parallel()
	const config = "[env]\nTOKEN = \"x\"\n[tools]\nnode = \"lts\"\npnpm = \"latest\"\n"
	parsed := []misecfg.Tool{{Name: "node", Version: "lts"}, {Name: "pnpm", Version: "latest"}}
	tests := []struct {
		name      string
		fsys      fs.FS
		env       func(string) string
		home      string
		want      packing.MiseConfig
		wantNotes []string
	}{
		{"default path", fstest.MapFS{"home/jane/.config/mise/config.toml": file(config)}, miseEnv(), "/home/jane",
			packing.MiseConfig{File: "~/.config/mise/config.toml", Tools: parsed}, nil},
		{"global config file outside the home", fstest.MapFS{"etc/mise/g.toml": file(config)},
			miseEnv(misecfg.EnvGlobalConfigFile, "/etc/mise/g.toml"), "/home/jane",
			packing.MiseConfig{File: "/etc/mise/g.toml", Tools: parsed}, nil},
		{"xdg config home", fstest.MapFS{"home/jane/xdg/mise/config.toml": file(config)},
			miseEnv(misecfg.EnvXDGConfigHome, "/home/jane/xdg"), "/home/jane",
			packing.MiseConfig{File: "~/xdg/mise/config.toml", Tools: parsed}, nil},
		{"no file", fstest.MapFS{}, miseEnv(), "/home/jane", packing.MiseConfig{}, nil},
		{"no tools", fstest.MapFS{"home/jane/.config/mise/config.toml": file("[settings]\nx = 1\n")}, miseEnv(), "/home/jane",
			packing.MiseConfig{File: "~/.config/mise/config.toml"}, nil},
		{"nil file system", nil, miseEnv(), "/home/jane", packing.MiseConfig{}, nil},
		{"relative home", fstest.MapFS{}, miseEnv(), "home/jane", packing.MiseConfig{},
			[]string{"mise: $HOME is not an absolute path, so the global mise config is not read"}},
		{"fifo", fstest.MapFS{"home/jane/.config/mise/config.toml": &fstest.MapFile{Mode: fs.ModeNamedPipe}}, miseEnv(), "/home/jane",
			packing.MiseConfig{File: "~/.config/mise/config.toml"},
			[]string{"mise: ~/.config/mise/config.toml: not a regular file; [mise] not captured"}},
		{"too large", fstest.MapFS{"home/jane/.config/mise/config.toml": file(strings.Repeat("#", 1<<20+1))}, miseEnv(), "/home/jane",
			packing.MiseConfig{File: "~/.config/mise/config.toml"},
			[]string{"mise: ~/.config/mise/config.toml: larger than 1048576 bytes; [mise] not captured"}},
		{"tools is not a table", fstest.MapFS{"home/jane/.config/mise/config.toml": file("tools = 1\n")}, miseEnv(), "/home/jane",
			packing.MiseConfig{File: "~/.config/mise/config.toml"},
			[]string{`mise: ~/.config/mise/config.toml: parse mise config: "tools" is an integer, not a table; [mise] not captured`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, notes := packing.ReadMiseConfig(tt.fsys, tt.home, tt.env)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ReadMiseConfig() = %+v, want %+v", got, tt.want)
			}
			if texts := noteTexts(notes); !slices.Equal(texts, tt.wantNotes) {
				t.Errorf("notes = %q, want %q", texts, tt.wantNotes)
			}
		})
	}
}

func TestReadMiseConfigSyntaxError(t *testing.T) {
	t.Parallel()
	fsys := fstest.MapFS{"home/jane/.config/mise/config.toml": file("[tools\nnode = \"22\"\n")}
	got, notes := packing.ReadMiseConfig(fsys, "/home/jane", miseEnv())
	texts := noteTexts(notes)
	if len(got.Tools) != 0 || len(texts) != 1 ||
		!strings.HasPrefix(texts[0], "mise: ~/.config/mise/config.toml: parse mise config: ") ||
		!strings.HasSuffix(texts[0], "; [mise] not captured") {
		t.Errorf("ReadMiseConfig() = %+v, notes %q", got, texts)
	}
}

func TestBuildMise(t *testing.T) {
	t.Parallel()
	token := fakeToken
	in := packing.Input{Mise: packing.MiseConfig{File: "~/.config/mise/config.toml", Tools: []misecfg.Tool{
		{Name: "Node", Version: "22"},
		{Name: "go", Version: "ref:master"},
		{Name: "gh", Version: token},
		{Name: "node", Version: "lts"},
		{Name: "npm:prettier", Version: "3"},
		{Name: "pnpm", Version: "latest"},
		{Name: "python", Version: "3.13", Note: "only the first version is captured; 2 more left out"},
		{Name: "ruby", Problem: "the table has no version"},
	}}}
	r := packing.Build(embeddedCatalog(t), trixie, in)
	wantTools := []packing.MiseTool{
		{Name: "node", Version: "lts", Source: toolscan.SourceMise},
		{Name: "pnpm", Version: "latest", Source: toolscan.SourceMise},
		{Name: "python", Version: "3.13", Note: "only the first version is captured; 2 more left out", Source: toolscan.SourceMise},
	}
	if !reflect.DeepEqual(r.Mise, wantTools) {
		t.Errorf("Mise = %+v, want %+v", r.Mise, wantTools)
	}
	wantUncaptured := []string{
		`Node: invalid mise tool name "Node"`,
		`go: unsupported version "ref:master"`,
		"gh: looks like a ",
		"npm:prettier: explicit mise backends are not supported",
		"ruby: the table has no version",
	}
	if len(r.MiseUncaptured) != len(wantUncaptured) {
		t.Fatalf("MiseUncaptured = %+v, want %d entries", r.MiseUncaptured, len(wantUncaptured))
	}
	for i, u := range r.MiseUncaptured {
		if got := u.Name + ": " + u.Reason; !strings.HasPrefix(got, wantUncaptured[i]) {
			t.Errorf("MiseUncaptured[%d] = %q, want it to start with %q", i, got, wantUncaptured[i])
		}
		if strings.Contains(u.Reason, token) {
			t.Errorf("MiseUncaptured[%d] shows the secret: %q", i, u.Reason)
		}
	}
	if r.MiseFile != "~/.config/mise/config.toml" || r.Empty() {
		t.Errorf("MiseFile = %q, Empty() = %v", r.MiseFile, r.Empty())
	}
}

func TestResultMiseManifest(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	config := packing.MiseConfig{Tools: []misecfg.Tool{{Name: "node", Version: "lts"}, {Name: "pnpm", Version: "latest"}}}
	wantMise := map[string]string{"node": "lts", "pnpm": "latest"}
	tests := []struct {
		name      string
		in        packing.Input
		wantMise  string // version of tools.mise, or empty when absent
		wantAdded bool
	}{
		{"mise added when not installed from packages", packing.Input{Mise: config}, "latest", true},
		{"mise from apt is kept", packing.Input{Installed: pkgs("mise 2026.12.14"), Mise: config}, "latest", false},
		{"mise excluded with --exclude", packing.Input{Installed: pkgs("mise 2026.12.14"), Exclude: []string{"mise"}, Mise: config}, "", false},
		{"mise excluded and not installed", packing.Input{Exclude: []string{"mise"}, Mise: config}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := packing.Build(c, trixie, tt.in)
			if r.MiseAdded() != tt.wantAdded {
				t.Errorf("MiseAdded() = %v, want %v", r.MiseAdded(), tt.wantAdded)
			}
			m := r.Manifest()
			got := ""
			if tool, ok := m.Tools["mise"]; ok && tool.Version != nil {
				got = *tool.Version
			}
			if got != tt.wantMise {
				t.Errorf("tools.mise = %q, want %q", got, tt.wantMise)
			}
			if m.Mise == nil || !maps.Equal(m.Mise.Tools, wantMise) {
				t.Errorf("Manifest().Mise = %+v, want %v", m.Mise, wantMise)
			}
		})
	}
}

func TestResultWithoutMise(t *testing.T) {
	t.Parallel()
	config := packing.MiseConfig{Tools: []misecfg.Tool{{Name: "node", Version: "lts"}, {Name: "pnpm", Version: "latest"}}}
	r := packing.Build(embeddedCatalog(t), trixie, packing.Input{Mise: config})
	one := r.WithoutMise("pnpm")
	if len(one.Mise) != 1 || one.Mise[0].Name != "node" || len(r.Mise) != 2 {
		t.Errorf("WithoutMise(pnpm) = %+v; original %+v", one.Mise, r.Mise)
	}
	none := r.WithoutMise("node", "pnpm")
	if !none.Empty() || none.MiseAdded() || none.Manifest().Mise != nil {
		t.Errorf("WithoutMise(all): Empty() = %v, MiseAdded() = %v, Mise = %+v", none.Empty(), none.MiseAdded(), none.Manifest().Mise)
	}
	if _, ok := none.Manifest().Tools["mise"]; ok {
		t.Error("mise added to [tools] without [mise]")
	}
}

func TestBuildMiseDuplicateNote(t *testing.T) {
	t.Parallel()
	config := packing.MiseConfig{Tools: []misecfg.Tool{{Name: "node", Version: "lts"}}}
	r := packing.Build(embeddedCatalog(t), trixie, packing.Input{Installed: pkgs("nodejs 20.19.2+dfsg-1"), Mise: config})
	want := "mise: node is also captured in [tools] from nodejs; it would be installed twice: leave one of them out"
	if !slices.Contains(noteTexts(r.Notes), want) {
		t.Errorf("notes = %q, want %q", noteTexts(r.Notes), want)
	}
}

func TestMiseFiles(t *testing.T) {
	t.Parallel()
	dir := &fstest.MapFile{Mode: fs.ModeDir | 0o755}
	files := packing.MiseFiles{FS: fstest.MapFS{
		"home/me/.config/mise/config.toml":             file("[tools]\nnode = \"lts\"\n"),
		"home/me/.local/share/mise/installs/node":      dir,
		"home/me/.local/share/mise/installs/node/22.1": dir,
		"home/me/.local/share/mise/installs/node/lts":  file(""),
		"home/me/.local/share/mise/installs/pnpm":      file("not a directory"),
		"home/me/fifo": &fstest.MapFile{Mode: fs.ModeNamedPipe},
	}}
	data, found, err := files.ReadFile("/home/me/.config/mise/config.toml")
	if err != nil || !found || string(data) != "[tools]\nnode = \"lts\"\n" {
		t.Errorf("ReadFile(config) = %q, %v, %v", data, found, err)
	}
	if _, found, err := files.ReadFile("/home/me/missing.toml"); found || err != nil {
		t.Errorf("ReadFile(missing) = %v, %v; want not found", found, err)
	}
	if _, _, err := files.ReadFile("/home/me/fifo"); err == nil || err.Error() != "not a regular file" {
		t.Errorf("ReadFile(fifo) error = %v, want not a regular file", err)
	}
	if _, _, err := files.ReadFile("home/me/.config/mise/config.toml"); err == nil {
		t.Error("ReadFile(relative) succeeded")
	}
	names, found, err := files.ReadDirNames("/home/me/.local/share/mise/installs/node/")
	if err != nil || !found || !slices.Equal(names, []string{"22.1", "lts"}) {
		t.Errorf("ReadDirNames(node) = %q, %v, %v", names, found, err)
	}
	if _, found, err := files.ReadDirNames("/home/me/.local/share/mise/installs/go"); found || err != nil {
		t.Errorf("ReadDirNames(missing) = %v, %v; want not found", found, err)
	}
	if _, _, err := files.ReadDirNames("/home/me/.local/share/mise/installs/pnpm"); err == nil || err.Error() != "not a directory" {
		t.Errorf("ReadDirNames(file) error = %v, want not a directory", err)
	}
	if _, _, err := files.ReadDirNames("relative/dir"); err == nil {
		t.Error("ReadDirNames(relative) succeeded")
	}
}
