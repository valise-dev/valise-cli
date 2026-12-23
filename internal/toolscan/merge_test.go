package toolscan

import (
	"slices"
	"testing"

	catalogdata "github.com/valise-dev/valise-cli/catalog"
	"github.com/valise-dev/valise-cli/internal/catalog/catalogfile"
	"github.com/valise-dev/valise-cli/internal/manifest"
)

func TestMerge(t *testing.T) {
	t.Parallel()
	found := []Detection{
		{Tool: "terraform", Version: "latest", Source: SourceBinary, Path: "/b/terraform", Unchecked: true},
		{Tool: "node", Version: "22", Source: SourceManual, Path: "/m"},
		{Tool: "node", Version: "20", Source: SourceNvm, Path: "/nvm", Notes: []string{"also installed: 18"}},
		{Tool: "node", Version: "lts", Source: SourceFnm, Path: "/fnm"},
		{Tool: "python", Source: SourcePyenv, Path: "/pyenv", Problem: "the global version is system"},
		{Tool: "python", Version: "3.12", Source: SourceAsdf, Path: "/tv"},
		{Tool: "ruby", Source: SourceRbenv, Path: "/rbenv", Problem: "unreadable"},
		{Tool: "npm:prettier", Source: SourceNpm, Path: "/npm", Problem: GlobalProblem},
		{Tool: "node", Version: "24", Source: SourceMise, Path: "/mise"},
		{Source: SourceAsdf, Path: "/tv", Problem: "line 3: bad"},
	}
	before := slices.Clone(found[2].Notes)
	tools, uncaptured := Merge(found)
	wantTools := []string{
		"mise node 24 /mise notes=also found via nvm (20) | also found via fnm (lts) | also found via manual (22)",
		"asdf python 3.12 /tv notes=pyenv: the global version is system",
		"binary terraform latest /b/terraform unchecked",
	}
	if got := briefs(tools); !slices.Equal(got, wantTools) {
		t.Errorf("Merge() tools\n got: %q\nwant: %q", got, wantTools)
	}
	wantUncaptured := []string{
		"rbenv ruby  /rbenv problem=unreadable",
		"npm npm:prettier  /npm problem=" + GlobalProblem,
		"asdf   /tv problem=line 3: bad",
	}
	if got := briefs(uncaptured); !slices.Equal(got, wantUncaptured) {
		t.Errorf("Merge() uncaptured\n got: %q\nwant: %q", got, wantUncaptured)
	}
	if !slices.Equal(found[2].Notes, before) {
		t.Errorf("Merge() modified its input: %q", found[2].Notes)
	}
}

func TestMergeManagerBeforeLoose(t *testing.T) {
	t.Parallel()
	tools, _ := Merge([]Detection{
		{Tool: "pnpm", Version: "latest", Source: SourceBinary, Unchecked: true},
		{Tool: "pnpm", Version: "9", Source: SourceVolta},
	})
	if got, want := briefs(tools), []string{"volta pnpm 9  notes=also found via binary (latest)"}; !slices.Equal(got, want) {
		t.Errorf("Merge() = %q, want %q", got, want)
	}
}

func TestScan(t *testing.T) {
	t.Parallel()
	fsys := newFS(map[string]node{
		"/home/u/.nvm/alias/default":                       file("22"),
		"/home/u/.pyenv/version":                           file("3.12.4"),
		"/home/u/.tool-versions":                           file("nodejs 20.1.0\nterraform 1.9.8\n"),
		"/home/u/.sdkman/candidates/java/current":          link("21.0.5-tem"),
		"/home/u/.rustup/settings.toml":                    file(`default_toolchain = "stable"`),
		goVersionFile:                                      file("go1.27.5"),
		"/home/u/.local/bin/terraform":                     file("ELF"),
		"/home/u/.npm-global/lib/node_modules/x/a":         file(""),
		"/home/u/.local/share/pipx/venvs/black/pyvenv.cfg": file(""),
	})
	found := Scan(fsys, env(nil), Options{Commands: commands, Names: []string{"terraform"}})
	want := []string{
		"nvm node 22 /home/u/.nvm/alias/default",
		"pyenv python 3.12 /home/u/.pyenv/version",
		"asdf node 20 /home/u/.tool-versions",
		"asdf terraform 1 /home/u/.tool-versions",
		"sdkman java 21 /home/u/.sdkman/candidates/java/current notes=vendor tem dropped; mise installs its default java",
		"rustup rust stable /home/u/.rustup/settings.toml",
		"manual go 1.27 " + goVersionFile,
		"binary terraform latest /home/u/.local/bin/terraform unchecked",
		"npm npm:x  /home/u/.npm-global/lib/node_modules problem=" + GlobalProblem,
		"pipx pipx:black  /home/u/.local/share/pipx/venvs problem=" + GlobalProblem,
	}
	if got := briefs(found); !slices.Equal(got, want) {
		t.Errorf("Scan()\n got: %q\nwant: %q", got, want)
	}
	tools, _ := Merge(found)
	for _, d := range tools {
		if err := manifest.CheckMiseTool(d.Tool); err != nil {
			t.Errorf("tool %q: %v", d.Tool, err)
		}
		if err := manifest.CheckMiseVersion(d.Version); err != nil {
			t.Errorf("version %q of %s: %v", d.Version, d.Tool, err)
		}
	}
	if Scan(nil, env(nil), Options{}) != nil {
		t.Error("Scan(nil) found something")
	}
}

// TestEmbeddedMiseNames checks the curated list of the catalog with the
// rules of [mise]: internal/catalog cannot import internal/manifest.
func TestEmbeddedMiseNames(t *testing.T) {
	t.Parallel()
	c, err := catalogfile.Load(catalogdata.FS())
	if err != nil {
		t.Fatalf("embedded catalog: %v", err)
	}
	for _, name := range c.MiseNames() {
		if err := manifest.CheckMiseTool(name); err != nil {
			t.Errorf("mise-names.txt: %v", err)
		}
	}
}
