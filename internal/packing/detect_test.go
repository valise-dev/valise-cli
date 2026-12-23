package packing_test

import (
	"io/fs"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/valise-dev/valise-cli/internal/misecfg"
	"github.com/valise-dev/valise-cli/internal/packing"
	"github.com/valise-dev/valise-cli/internal/toolscan"
)

func TestBuildDetected(t *testing.T) {
	t.Parallel()
	in := packing.Input{
		Installed: pkgs("nodejs 20.19.2+dfsg-1"),
		Home:      home,
		Mise: packing.MiseConfig{File: "~/.config/mise/config.toml", Tools: []misecfg.Tool{
			{Name: "python", Version: "3.13"},
		}},
		Detected: []toolscan.Detection{
			{Tool: "node", Version: "22", Source: toolscan.SourceNvm, Path: home + "/.nvm/alias/default"},
			{Tool: "python", Version: "3.11", Source: toolscan.SourcePyenv, Path: home + "/.pyenv/version"},
			{Tool: "go", Version: "1.27", Source: toolscan.SourceManual, Path: "/usr/local/go/VERSION"},
			{Tool: "ruby", Version: "3.3", Source: toolscan.SourceRbenv, Path: home + "/.rbenv/version", Notes: []string{"also installed: 3.2"}},
			{Tool: "ripgrep", Version: "latest", Source: toolscan.SourceBinary, Path: home + "/.cargo/bin/rg",
				Notes: []string{"found as the program rg"}, Unchecked: true},
			{Tool: "gh", Version: fakeToken, Source: toolscan.SourceBinary, Path: home + "/.local/bin/gh"},
			{Tool: "npm:prettier", Source: toolscan.SourceNpm, Path: home + "/.npm-global/lib/node_modules", Problem: toolscan.GlobalProblem},
			{Tool: "node", Version: "lts", Source: toolscan.SourceMise, Path: "/ignored"},
		},
	}
	r := packing.Build(embeddedCatalog(t), trixie, in)
	want := []packing.MiseTool{
		{Name: "go", Version: "1.27", Source: toolscan.SourceManual, From: "/usr/local/go/VERSION"},
		{Name: "python", Version: "3.13", Source: toolscan.SourceMise, Notes: []string{"also found via pyenv (3.11)"}},
		{Name: "ripgrep", Version: "latest", Source: toolscan.SourceBinary, From: "~/.cargo/bin/rg",
			Notes: []string{"found as the program rg"}, Unchecked: true},
		{Name: "ruby", Version: "3.3", Source: toolscan.SourceRbenv, From: "~/.rbenv/version", Notes: []string{"also installed: 3.2"}},
	}
	if !reflect.DeepEqual(r.Mise, want) {
		t.Errorf("Mise =\n%+v\nwant\n%+v", r.Mise, want)
	}
	if got := r.UncheckedMise(); !slices.Equal(got, []string{"ripgrep"}) {
		t.Errorf("UncheckedMise() = %q, want ripgrep", got)
	}
	wantLeft := []packing.DetectedUncaptured{
		{Name: "gh", Source: toolscan.SourceBinary, From: "~/.local/bin/gh", Reason: "looks like a GitHub token"},
		{Name: "npm:prettier", Source: toolscan.SourceNpm, From: "~/.npm-global/lib/node_modules", Reason: toolscan.GlobalProblem},
	}
	if !reflect.DeepEqual(r.DetectedUncaptured, wantLeft) {
		t.Errorf("DetectedUncaptured =\n%+v\nwant\n%+v", r.DetectedUncaptured, wantLeft)
	}
	wantNote := "mise: node is also installed via nvm; not added to [mise]"
	texts := noteTexts(r.Notes)
	if !slices.Contains(texts, wantNote) || slices.ContainsFunc(texts, func(s string) bool { return strings.Contains(s, "installed twice") }) {
		t.Errorf("notes = %q, want %q and no duplicate warning", texts, wantNote)
	}
	if strings.Contains(strings.Join(texts, "\n"), fakeToken) {
		t.Errorf("notes show the token: %q", texts)
	}
	m := r.Manifest()
	if m.Mise == nil || m.Mise.Tools["go"] != "1.27" || m.Mise.Tools["node"] != "" || !r.MiseAdded() {
		t.Errorf("manifest [mise] = %+v, MiseAdded = %v", m.Mise, r.MiseAdded())
	}
}

func TestBuildDetectedOnlyAddsMise(t *testing.T) {
	t.Parallel()
	r := packing.Build(embeddedCatalog(t), trixie, packing.Input{Detected: []toolscan.Detection{
		{Tool: "node", Version: "22", Source: toolscan.SourceFnm, Path: "/fnm"},
		{Tool: "node", Version: "20", Source: toolscan.SourceManual, Path: "/usr/local/include/node/node_version.h"},
	}})
	want := []packing.MiseTool{{Name: "node", Version: "22", Source: toolscan.SourceFnm, From: "/fnm",
		Notes: []string{"also found via manual (20)"}}}
	if !reflect.DeepEqual(r.Mise, want) || !r.MiseAdded() || r.Empty() {
		t.Errorf("Mise = %+v, MiseAdded = %v; want %+v and mise added", r.Mise, r.MiseAdded(), want)
	}
	if !r.Mise[0].Detected() || (packing.MiseTool{}).Detected() {
		t.Error("Detected() is wrong")
	}
}

func TestBuildDetectedLooseInTools(t *testing.T) {
	t.Parallel()
	r := packing.Build(embeddedCatalog(t), trixie, packing.Input{
		Installed: pkgs("jq 1.7.1-6"), Home: home,
		Detected: []toolscan.Detection{{Tool: "jq", Version: "latest", Source: toolscan.SourceBinary, Path: home + "/.local/bin/jq", Unchecked: true}},
	})
	if len(r.Mise) != 0 {
		t.Errorf("Mise = %+v, want none", r.Mise)
	}
	if want := "mise: jq is also installed at ~/.local/bin/jq; not added to [mise]"; !slices.Contains(noteTexts(r.Notes), want) {
		t.Errorf("notes = %q, want %q", noteTexts(r.Notes), want)
	}
}

// TestBuildDetectedCatalogMiseName checks that a catalog tool and a mise
// name of another spelling are the same tool through the curated list: gh
// from apt and github-cli, whose program is gh.
func TestBuildDetectedCatalogMiseName(t *testing.T) {
	t.Parallel()
	t.Run("detected", func(t *testing.T) {
		t.Parallel()
		r := packing.Build(embeddedCatalog(t), trixie, packing.Input{
			Installed: pkgs("gh 2.46.0-3"), Home: home,
			Detected: []toolscan.Detection{{Tool: "github-cli", Version: "latest", Source: toolscan.SourceBinary,
				Path: home + "/.local/bin/gh", Unchecked: true}},
		})
		if len(r.Tools) != 1 || r.Tools[0].ID != "gh" {
			t.Fatalf("Tools = %+v, want gh", r.Tools)
		}
		if len(r.Mise) != 0 {
			t.Errorf("Mise = %+v, want none", r.Mise)
		}
		if want := "mise: github-cli is also installed at ~/.local/bin/gh; not added to [mise]"; !slices.Contains(noteTexts(r.Notes), want) {
			t.Errorf("notes = %q, want %q", noteTexts(r.Notes), want)
		}
	})
	t.Run("mise config", func(t *testing.T) {
		t.Parallel()
		r := packing.Build(embeddedCatalog(t), trixie, packing.Input{
			Installed: pkgs("gh 2.46.0-3"), Home: home,
			Mise: packing.MiseConfig{File: "~/.config/mise/config.toml", Tools: []misecfg.Tool{{Name: "github-cli", Version: "latest"}}},
		})
		want := "mise: github-cli is also captured in [tools] from gh; it would be installed twice: leave one of them out"
		if !slices.Contains(noteTexts(r.Notes), want) {
			t.Errorf("notes = %q, want %q", noteTexts(r.Notes), want)
		}
	})
}

func TestBuildExcludeMiseName(t *testing.T) {
	t.Parallel()
	r := packing.Build(embeddedCatalog(t), trixie, packing.Input{
		Home: home, Exclude: []string{"opentofu", "nope"},
		Mise: packing.MiseConfig{File: "~/.config/mise/config.toml", Tools: []misecfg.Tool{
			{Name: "opentofu", Version: "1"}, {Name: "pnpm", Version: "9"},
		}},
	})
	if want := []packing.MiseTool{{Name: "pnpm", Version: "9", Source: toolscan.SourceMise}}; !reflect.DeepEqual(r.Mise, want) {
		t.Errorf("Mise = %+v, want %+v", r.Mise, want)
	}
	if want := []string{"opentofu"}; !slices.Equal(r.Excluded, want) {
		t.Errorf("Excluded = %q, want %q", r.Excluded, want)
	}
	texts := noteTexts(r.Notes)
	want := "mise: --exclude nope: no catalog tool and no [mise] tool has this name; nothing was left out"
	if !slices.Contains(texts, want) || slices.ContainsFunc(texts, func(s string) bool { return strings.Contains(s, "--exclude opentofu") }) {
		t.Errorf("notes = %q, want %q only", texts, want)
	}
}

func TestBuildExcludeMise(t *testing.T) {
	t.Parallel()
	r := packing.Build(embeddedCatalog(t), trixie, packing.Input{
		Installed: pkgs("nodejs 20.19.2+dfsg-1", "jq 1.7.1-6"), Home: home, Exclude: []string{"node", "python", "go"},
		Mise: packing.MiseConfig{File: "~/.config/mise/config.toml", Tools: []misecfg.Tool{
			{Name: "python", Version: "3.13"}, {Name: "pnpm", Version: "9"},
		}},
		Detected: []toolscan.Detection{
			{Tool: "node", Version: "22", Source: toolscan.SourceNvm, Path: home + "/.nvm/alias/default"},
			{Tool: "go", Version: "1.27", Source: toolscan.SourceManual, Path: "/usr/local/go/VERSION"},
		},
	})
	want := []packing.MiseTool{{Name: "pnpm", Version: "9", Source: toolscan.SourceMise}}
	if !reflect.DeepEqual(r.Mise, want) {
		t.Errorf("Mise = %+v, want %+v", r.Mise, want)
	}
	if wantExcluded := []string{"go", "node", "python"}; !slices.Equal(r.Excluded, wantExcluded) {
		t.Errorf("Excluded = %q, want %q", r.Excluded, wantExcluded)
	}
	if texts := noteTexts(r.Notes); slices.ContainsFunc(texts, func(s string) bool { return strings.Contains(s, "node") }) {
		t.Errorf("notes = %q, want none about the excluded node", texts)
	}
}

func TestWithUncheckedMise(t *testing.T) {
	t.Parallel()
	r := packing.Build(embeddedCatalog(t), trixie, packing.Input{Home: home, Detected: []toolscan.Detection{
		{Tool: "ripgrep", Version: "latest", Source: toolscan.SourceBinary, Path: home + "/.cargo/bin/rg", Unchecked: true},
		{Tool: "go", Version: "1.27", Source: toolscan.SourceManual, Path: "/usr/local/go/VERSION"},
	}})
	got := r.WithUncheckedMise()
	if len(got.UncheckedMise()) != 0 || len(got.Mise) != 2 {
		t.Errorf("WithUncheckedMise().Mise = %+v, want both checked", got.Mise)
	}
	if !slices.Equal(r.UncheckedMise(), []string{"ripgrep"}) {
		t.Errorf("r was modified: UncheckedMise() = %q", r.UncheckedMise())
	}
}

func link(target string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte(target), Mode: fs.ModeSymlink}
}

func TestToolFiles(t *testing.T) {
	t.Parallel()
	fsys := fstest.MapFS{
		"home/jane/.nvm/alias/default":           file("22\n"),
		"home/jane/.nvm/versions/node/v22.1.0":   &fstest.MapFile{Mode: fs.ModeDir},
		"home/jane/.nvm/versions/node/v20.3.0":   &fstest.MapFile{Mode: fs.ModeDir},
		"home/jane/.local/bin/rg":                file("ELF"),
		"home/jane/.local/bin/tofu":              link("/usr/local/bin/tofu"),
		"home/jane/.local/share/fnm/aliases/big": file(strings.Repeat("x", 100)),
	}
	tf := packing.ToolFiles{FS: fsys}

	if data, found, err := tf.ReadFile("/home/jane/.nvm/alias/default", 64); string(data) != "22\n" || !found || err != nil {
		t.Errorf("ReadFile = %q, %v, %v", data, found, err)
	}
	if _, found, err := tf.ReadFile("/home/jane/missing", 64); found || err != nil {
		t.Errorf("ReadFile of a missing file = %v, %v", found, err)
	}
	if _, _, err := tf.ReadFile("/home/jane/.local/share/fnm/aliases/big", 10); err == nil || !strings.Contains(err.Error(), "larger than 10 bytes") {
		t.Errorf("ReadFile over the limit: err = %v", err)
	}
	if _, _, err := tf.ReadFile("/home/jane/.nvm", 64); err == nil {
		t.Error("ReadFile of a directory: no error")
	}
	if _, _, err := tf.ReadFile("relative", 64); err == nil {
		t.Error("ReadFile of a relative path: no error")
	}

	entries, found, err := tf.ReadDir("/home/jane/.nvm/versions/node", 10)
	want := []toolscan.Entry{{Name: "v20.3.0", Kind: toolscan.KindDir}, {Name: "v22.1.0", Kind: toolscan.KindDir}}
	if !slices.Equal(entries, want) || !found || err != nil {
		t.Errorf("ReadDir = %+v, %v, %v; want %+v", entries, found, err, want)
	}
	if entries, _, _ := tf.ReadDir("/home/jane/.nvm/versions/node", 1); len(entries) != 1 {
		t.Errorf("ReadDir with limit 1 = %+v, want one entry", entries)
	}
	if _, found, err := tf.ReadDir("/home/jane/nothing", 10); found || err != nil {
		t.Errorf("ReadDir of a missing directory = %v, %v", found, err)
	}
	if _, _, err := tf.ReadDir("/home/jane/.nvm/alias/default", 10); err == nil {
		t.Error("ReadDir of a file: no error")
	}

	// fstest.MapFS reads links, as platform.RootFS does: Lstat and
	// Readlink never follow them.
	lt := tf
	entries, _, _ = lt.ReadDir("/home/jane/.local/bin", 10)
	wantBin := []toolscan.Entry{{Name: "rg", Kind: toolscan.KindFile}, {Name: "tofu", Kind: toolscan.KindLink}}
	if !slices.Equal(entries, wantBin) {
		t.Errorf("ReadDir(~/.local/bin) = %+v, want %+v", entries, wantBin)
	}
	if kind, found, err := lt.Lstat("/home/jane/.local/bin/tofu"); kind != toolscan.KindLink || !found || err != nil {
		t.Errorf("Lstat(link) = %v, %v, %v", kind, found, err)
	}
	if kind, found, err := lt.Lstat("/home/jane/.nvm"); kind != toolscan.KindDir || !found || err != nil {
		t.Errorf("Lstat(dir) = %v, %v, %v", kind, found, err)
	}
	if _, found, err := lt.Lstat("/home/jane/none"); found || err != nil {
		t.Errorf("Lstat(missing) = %v, %v", found, err)
	}
	if target, found, err := lt.Readlink("/home/jane/.local/bin/tofu"); target != "/usr/local/bin/tofu" || !found || err != nil {
		t.Errorf("Readlink = %q, %v, %v", target, found, err)
	}
	if _, _, err := lt.Readlink("/home/jane/.local/bin/rg"); err == nil {
		t.Error("Readlink of a regular file: no error")
	}
	if _, found, err := lt.Readlink("/home/jane/none"); found || err != nil {
		t.Errorf("Readlink(missing) = %v, %v", found, err)
	}
}

// noLinksFS is a file system that cannot read links.
type noLinksFS struct{ fs fs.FS }

func (n noLinksFS) Open(name string) (fs.File, error) { return n.fs.Open(name) }

func TestToolFilesWithoutLinks(t *testing.T) {
	t.Parallel()
	tf := packing.ToolFiles{FS: noLinksFS{fstest.MapFS{"a": file("x")}}}
	if _, _, err := tf.Lstat("/a"); err == nil {
		t.Error("Lstat on a file system without links: no error")
	}
	if _, _, err := tf.Readlink("/a"); err == nil {
		t.Error("Readlink on a file system without links: no error")
	}
}

func TestDetectTools(t *testing.T) {
	t.Parallel()
	fsys := fstest.MapFS{
		"home/jane/.nvm/alias/default":         file("22\n"),
		"home/jane/.nvm/versions/node/v22.1.0": &fstest.MapFile{Mode: fs.ModeDir},
		"srv/pyenv/version":                    file("3.12.4\n"),
		"srv/pyenv/versions/3.12.4":            &fstest.MapFile{Mode: fs.ModeDir},
		"home/jane/.local/bin/rg":              file("ELF"),
		"usr/local/lib/node_modules/tsx":       &fstest.MapFile{Mode: fs.ModeDir},
	}
	env := map[string]string{"PYENV_ROOT": "/srv/pyenv", "HOME": "/elsewhere"}
	got := packing.DetectTools(fsys, home, func(k string) string { return env[k] }, toolscan.Options{Commands: map[string]string{"rg": "ripgrep"}})
	var briefs []string
	for _, d := range got {
		briefs = append(briefs, string(d.Source)+" "+d.Tool+" "+d.Version)
	}
	want := []string{"nvm node 22", "pyenv python 3.12", "binary ripgrep latest", "npm npm:tsx "}
	if !slices.Equal(briefs, want) {
		t.Errorf("DetectTools() = %q, want %q", briefs, want)
	}
	if packing.DetectTools(nil, home, nil, toolscan.Options{}) != nil {
		t.Error("DetectTools(nil) found tools")
	}
}

// TestDetectToolsReadsOnlyLocatorEnvVars checks that toolscan asks for no
// variable outside LocatorEnvVars, and that none of those is one pack
// captures into [env_vars] by mistake of the list: the two lists are
// separate.
func TestDetectToolsReadsOnlyLocatorEnvVars(t *testing.T) {
	t.Parallel()
	var asked []string
	getenv := func(k string) string {
		asked = append(asked, k)
		return ""
	}
	toolscan.Scan(packing.ToolFiles{FS: fstest.MapFS{}}, toolscan.Env{Home: home, Getenv: getenv},
		toolscan.Options{Commands: map[string]string{"rg": "ripgrep"}})
	for _, k := range asked {
		if !slices.Contains(packing.LocatorEnvVars, k) {
			t.Errorf("toolscan reads %s, which is not in LocatorEnvVars", k)
		}
	}
	var restricted []string
	packing.DetectTools(fstest.MapFS{}, home, func(k string) string {
		restricted = append(restricted, k)
		return ""
	}, toolscan.Options{})
	for _, k := range restricted {
		if !slices.Contains(packing.LocatorEnvVars, k) {
			t.Errorf("DetectTools asks for %s", k)
		}
	}
}

// TestReadmeListsLocatorEnvVars ties the list of the README to
// LocatorEnvVars.
func TestReadmeListsLocatorEnvVars(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := string(data)
	start := strings.Index(readme, "only to find where tools are installed")
	end := strings.Index(readme, "The detection never writes them")
	if start < 0 || end < start {
		t.Fatal("README has no list of the environment variables pack reads to find tools")
	}
	var listed []string
	for _, m := range regexp.MustCompile("`([A-Za-z_][A-Za-z0-9_]*)`").FindAllStringSubmatch(readme[start:end], -1) {
		listed = append(listed, m[1])
	}
	known := slices.Sorted(slices.Values(packing.LocatorEnvVars))
	if slices.Sort(listed); !slices.Equal(listed, known) {
		t.Errorf("README lists %v, LocatorEnvVars is %v", listed, known)
	}
}
