package tomlfile

import (
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/valise-dev/valise-cli/internal/manifest"
)

var update = flag.Bool("update", false, "rewrite the .golden files of testdata/invalid")

// fileName is the name shown in diagnostics, whatever the fixture is called.
const fileName = "valise.toml"

func TestDecodeValid(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "valid", "*.toml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no valid fixtures: %v", err)
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			m, diags := Decode(fileName, readFile(t, file))
			if diags.HasErrors() || m == nil {
				t.Fatalf("Decode() errors:\n%s", render(diags))
			}
		})
	}
}

func TestDecodeInvalid(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "invalid", "*.toml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no invalid fixtures: %v", err)
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			_, diags := Decode(fileName, readFile(t, file))
			got := render(diags)
			golden := strings.TrimSuffix(file, ".toml") + ".golden"
			if *update {
				if err := os.WriteFile(golden, []byte(got), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if want := string(readFile(t, golden)); got != want {
				t.Errorf("diagnostics mismatch\n--- got\n%s--- want\n%s", got, want)
			}
		})
	}
}

func TestDecodeReturnsManifest(t *testing.T) {
	m, diags := Decode(fileName, readFile(t, filepath.Join("testdata", "valid", "mixed-tools.toml")))
	if diags.HasErrors() {
		t.Fatalf("Decode() errors:\n%s", render(diags))
	}
	if got := *m.Tools["node"].Version; got != "22" {
		t.Errorf("tools.node version = %q, want %q", got, "22")
	}
	pg := m.Tools["postgresql"]
	if got := *pg.Version; got != "16" || !pg.Service {
		t.Errorf("tools.postgresql = %+v, want version 16 with service", pg)
	}
	redis := m.Tools["redis"]
	if redis.Version != nil || len(redis.Platforms) != 1 || redis.Platforms[0] != manifest.PlatformLinux {
		t.Errorf("tools.redis = %+v, want no version and platforms [linux]", redis)
	}
	if got := m.Valise.EffectiveType(); got != manifest.EnvDev {
		t.Errorf("EffectiveType() = %q, want %q", got, manifest.EnvDev)
	}
}

func TestDecodeMise(t *testing.T) {
	m, diags := Decode(fileName, readFile(t, filepath.Join("testdata", "valid", "mise.toml")))
	if diags.HasErrors() {
		t.Fatalf("Decode() errors:\n%s", render(diags))
	}
	want := []manifest.MiseTool{{Name: "k3s.io", Version: "1"}, {Name: "node", Version: "lts"},
		{Name: "opentofu", Version: "1.9"}, {Name: "pnpm", Version: "latest"}}
	if m.Mise == nil || !slices.Equal(m.Mise.Entries(), want) {
		t.Errorf("mise = %+v, want entries %v", m.Mise, want)
	}
	if m, _ := Decode(fileName, readFile(t, filepath.Join("testdata", "valid", "minimal.toml"))); m.Mise != nil {
		t.Errorf("mise = %+v without a [mise] section, want nil", m.Mise)
	}

	// An explicit backend is a warning: the manifest still loads.
	m, diags = Decode(fileName, []byte("[valise]\nschema = 1\n\n[mise]\ntools = { \"npm:prettier\" = \"3\" }\n"))
	if m == nil || diags.HasErrors() || len(diags) != 1 || diags[0].Severity != manifest.Warning {
		t.Fatalf("want a manifest and one warning, got manifest=%v diagnostics:\n%s", m != nil, render(diags))
	}
	if got := m.Mise.Entries(); len(got) != 0 {
		t.Errorf("Entries() = %v, want the backend skipped", got)
	}
}

func TestDecodeWarningsKeepManifest(t *testing.T) {
	m, diags := Decode(fileName, readFile(t, filepath.Join("testdata", "invalid", "firewall-ssh-warning.toml")))
	if m == nil || diags.HasErrors() || len(diags) != 1 || diags[0].Severity != manifest.Warning {
		t.Fatalf("want a manifest and one warning, got manifest=%v diagnostics:\n%s", m != nil, render(diags))
	}
}

func TestLoad(t *testing.T) {
	m, diags, err := Load(filepath.Join("testdata", "valid", "minimal.toml"))
	if err != nil || m == nil || len(diags) != 0 {
		t.Fatalf("Load() = %v, %v, %v", m, diags, err)
	}
	if _, _, err := Load(filepath.Join("testdata", "missing.toml")); err == nil {
		t.Fatal("Load() of a missing file: want an error")
	}
}

// TestDecodeChecks checks that the issues of extra checks are located like
// those of the domain rules, and left out under a path that already has an
// error.
func TestDecodeChecks(t *testing.T) {
	const content = "[valise]\nschema = 1\n\n[tools]\nNode = \"lts\"\n\n[tools.git]\nversion = \"lts\"\n"
	calls := 0
	check := func(m *manifest.Manifest) manifest.Issues {
		calls++
		if _, ok := m.Tools["git"]; !ok {
			t.Errorf("the check got a manifest without tools.git: %+v", m.Tools)
		}
		return manifest.Issues{
			{Severity: manifest.Error, Path: "tools.git.version", Message: "no LTS"},
			{Severity: manifest.Warning, Path: "tools.git.service", Message: "located at its tool"},
			{Severity: manifest.Error, Path: "tools.Node", Message: "already invalid"},
			{Severity: manifest.Warning, Path: "tools.Node.version", Message: "under an invalid tool"},
		}
	}
	m, diags := Decode(fileName, []byte(content), check)
	want := `valise.toml:5:1: tools.Node: invalid tool id "Node"; use lowercase letters, digits and single hyphens
warning: valise.toml:7:1: tools.git.service: located at its tool
valise.toml:8:1: tools.git.version: no LTS
`
	if got := render(diags); got != want {
		t.Errorf("diagnostics mismatch\n--- got\n%s--- want\n%s", got, want)
	}
	if m != nil || calls != 1 {
		t.Errorf("manifest = %v, check calls = %d; want nil and 1", m, calls)
	}

	// An unknown key in the tool table is a parser problem: it does not
	// hide the issues of the checks about the tool.
	unknownTool := func(*manifest.Manifest) manifest.Issues {
		return manifest.Issues{{Severity: manifest.Error, Path: "tools.nodejs", Message: "unknown tool"}}
	}
	_, diags = Decode(fileName, []byte("[valise]\nschema = 1\n\n[tools.nodejs]\nverson = \"22\"\n"), unknownTool)
	want = `valise.toml:4:1: tools.nodejs: unknown tool
valise.toml:5:1: tools.nodejs: unknown key verson; did you mean version?
`
	if got := render(diags); got != want {
		t.Errorf("diagnostics with an unknown key mismatch\n--- got\n%s--- want\n%s", got, want)
	}

	calls = 0
	if _, diags := Decode(fileName, []byte("[valise\n"), check); calls != 0 || !diags.HasErrors() {
		t.Errorf("after a syntax error: check calls = %d, diagnostics:\n%s; want no call and an error", calls, render(diags))
	}
}

func TestLoadChecks(t *testing.T) {
	warn := func(*manifest.Manifest) manifest.Issues {
		return manifest.Issues{{Severity: manifest.Warning, Path: "valise", Message: "checked"}}
	}
	m, diags, err := Load(filepath.Join("testdata", "valid", "minimal.toml"), warn)
	if err != nil || m == nil || len(diags) != 1 || diags[0].Message != "checked" || diags[0].Line != 1 {
		t.Fatalf("Load() = %v, %v, %v; want a manifest and the warning of the check at line 1", m, render(diags), err)
	}
}

func TestDiagnosticString(t *testing.T) {
	tests := []struct {
		d    Diagnostic
		want string
	}{
		{Diagnostic{File: "valise.toml", Line: 12, Column: 9, Path: "tools.node", Message: "bad"}, "valise.toml:12:9: tools.node: bad"},
		{Diagnostic{File: "valise.toml", Line: 1, Column: 1, Message: "bad"}, "valise.toml:1:1: bad"},
		{Diagnostic{File: "valise.toml", Line: 2, Column: 1, Severity: manifest.Warning, Path: "firewall", Message: "careful"}, "warning: valise.toml:2:1: firewall: careful"},
		{Diagnostic{File: "/tmp/my dir/valise.toml", Line: 3, Column: 2, Message: "bad"}, "/tmp/my dir/valise.toml:3:2: bad"},
		{Diagnostic{File: "evil\x1b[2J.toml", Line: 1, Column: 1, Message: "bad"}, `"evil\x1b[2J.toml":1:1: bad`},
	}
	for _, tt := range tests {
		if got := tt.d.String(); got != tt.want {
			t.Errorf("String() = %q, want %q", got, tt.want)
		}
	}
}

func TestIndexPositions(t *testing.T) {
	src := `[valise]
schema = 1

[[firewall.rules]]
action = "allow"
port = 22

[[firewall.rules]]
port = 443

[ports]
listen = [
  { port = 1 },
  { port = 2 },
]

[folders]
"my.dir" = "~/x"
`
	idx := buildIndex([]byte(src))
	tests := map[string]position{
		"valise":                  {1, 1},
		"valise.schema":           {2, 1},
		"firewall.rules[0].port":  {6, 1},
		"firewall.rules[1]":       {8, 1},
		"firewall.rules[1].port":  {9, 1},
		"ports.listen[1]":         {14, 3},
		"ports.listen[1].port":    {14, 5},
		`folders."my.dir"`:        {18, 1},
		"ports.listen[7].port":    {12, 1}, // falls back to ports.listen
		"not.there":               {1, 1},
		"firewall.rules[1].other": {8, 1},
	}
	for path, want := range tests {
		if got := idx.lookup(path); got != want {
			t.Errorf("lookup(%q) = %v, want %v", path, got, want)
		}
	}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func render(diags Diagnostics) string {
	var b strings.Builder
	for _, d := range diags {
		b.WriteString(d.String())
		b.WriteByte('\n')
	}
	return b.String()
}
