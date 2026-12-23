package cli

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/valise-dev/valise-cli/internal/packing"
)

// miseConfig is a global mise config with tools valise writes, one with an
// array of versions, an explicit backend and an [env] with a token.
var miseConfig = "[env]\nGITHUB_TOKEN = \"" + fakeToken + "\"\n\n[tools]\nnode = \"lts\"\nopentofu = \"latest\"\n" +
	"pnpm = \"latest\"\npython = [\"3.13\", \"3.12\"]\n\"npm:prettier\" = \"3\"\n"

// miseDeps are packDeps for jane on packer, with miseConfig as her global
// mise config.
func miseDeps(packer packing.Machine) dependencies {
	deps := packDeps(trixieSystemd, packer)
	env := map[string]string{"HOME": "/home/jane"}
	deps.getenv = func(k string) string { return env[k] }
	deps.userFiles = fstest.MapFS{"home/jane/.config/mise/config.toml": &fstest.MapFile{Data: []byte(miseConfig)}}
	return deps
}

const packedMise = "\n[mise.tools]\nnode = \"lts\"\nopentofu = \"latest\"\npnpm = \"latest\"\npython = \"3.13\"\n"

func TestPackMise(t *testing.T) {
	t.Parallel()
	withMise := fakePacker{
		installed: append(slices.Clone(packMachine.installed), packing.Package{Name: "mise", Version: "2026.12.14"}),
		enabled:   packMachine.enabled,
	}
	tests := []struct {
		name    string
		packer  packing.Machine
		args    []string
		want    string
		wantNot []string
		review  []string
	}{
		{
			name:   "mise added to tools",
			packer: packMachine,
			want:   "[tools]\njq = \"latest\"\nmise = \"latest\"\nnode = \"20\"\nredis = { version = \"latest\", service = true }\n" + packedMise,
			review: []string{
				"\nmise tools (from ~/.config/mise/config.toml):\n" +
					"  node      lts\n  opentofu  latest\n  pnpm      latest\n" +
					"  python    3.13   (only the first version is captured; 1 more left out)\n" +
					"  mise = \"latest\" is added to [tools]: [mise] needs mise, which is not installed from the packages\n",
				"\nNot captured from ~/.config/mise/config.toml:\n  npm:prettier: explicit mise backends are not supported",
				"mise: node is also captured in [tools] from nodejs; it would be installed twice: leave one of them out",
				"with 4 tools and [mise].",
			},
			wantNot: []string{"prettier"},
		},
		{
			name:    "mise from apt kept",
			packer:  withMise,
			want:    "mise = \"latest\"\nnode = \"20\"\nredis = { version = \"latest\", service = true }\n" + packedMise,
			review:  []string{"  mise   latest           from mise 2026.12.14\n", "with 4 tools and [mise]."},
			wantNot: []string{"prettier"},
		},
		{
			name:    "--no-mise",
			packer:  packMachine,
			args:    []string{"--no-mise"},
			want:    "[tools]\njq = \"latest\"\nnode = \"20\"\nredis = { version = \"latest\", service = true }\n",
			wantNot: []string{"[mise", "mise =", "opentofu"},
		},
		{
			name:   "--redact keeps mise",
			packer: packMachine,
			args:   []string{"--redact"},
			want:   packedMise,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "valise.toml")
			r := runWith(t, miseDeps(tt.packer), append([]string{"pack", "--yes", "-f", path}, tt.args...)...)
			if r.code != ExitOK {
				t.Fatalf("exit code = %d, want 0; stderr:\n%s", r.code, r.stderr)
			}
			got := readFile(t, path)
			if !strings.HasSuffix(got, tt.want) {
				t.Errorf("file =\n%s\nwant it to end with\n%s", got, tt.want)
			}
			for _, s := range append([]string{fakeToken, "GITHUB_TOKEN"}, tt.wantNot...) {
				if strings.Contains(got, s) {
					t.Errorf("file holds %q:\n%s", s, got)
				}
			}
			if strings.Contains(r.stdout+r.stderr, fakeToken) {
				t.Errorf("output holds the token:\n%s%s", r.stdout, r.stderr)
			}
			assertContains(t, "stdout", r.stdout, tt.review...)
			if slices.Contains(tt.args, "--no-mise") && (strings.Contains(r.stdout, "mise tools") || strings.Contains(r.stdout, "config.toml")) {
				t.Errorf("--no-mise review mentions mise:\n%s", r.stdout)
			}
		})
	}
}

func TestPackChecklistMise(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "valise.toml")
	reviewer := &fakeReviewer{uncheck: []string{"@mise.tools.pnpm", "node"}, confirm: true}
	deps := miseDeps(packMachine)
	deps.interactive = func() bool { return true }
	deps.reviewer = reviewer
	r := runWith(t, deps, "pack", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d, want 0; stderr:\n%s", r.code, r.stderr)
	}
	want := []toolOption{
		{ID: "@mise.tools.node", Section: "mise", Label: `node      "lts"`},
		{ID: "@mise.tools.opentofu", Section: "mise", Label: `opentofu  "latest"`},
		{ID: "@mise.tools.pnpm", Section: "mise", Label: `pnpm      "latest"`},
		{ID: "@mise.tools.python", Section: "mise", Label: `python    "3.13"   (only the first version is captured; 1 more left out)`},
	}
	start := slices.IndexFunc(reviewer.options, func(o toolOption) bool { return o.Section == "mise" })
	if start < 0 || len(reviewer.options) < start+len(want) || !slices.Equal(reviewer.options[start:start+len(want)], want) {
		t.Errorf("options = %+v, want them to hold %+v", reviewer.options, want)
	}
	if reviewer.options[0].Section != "tools" {
		t.Errorf("first option = %+v, want the tools first, with their section", reviewer.options[0])
	}
	got := readFile(t, path)
	wantFile := "[tools]\njq = \"latest\"\nmise = \"latest\"\nredis = { version = \"latest\", service = true }\n\n" +
		"[mise.tools]\nnode = \"lts\"\nopentofu = \"latest\"\npython = \"3.13\"\n"
	if !strings.HasSuffix(got, wantFile) {
		t.Errorf("file =\n%s\nwant it to end with\n%s", got, wantFile)
	}
	// The context before the checklist lists what is not captured; the
	// selection after it lists the [mise] tools kept and those unchecked.
	assertContains(t, "stdout", r.stdout,
		"\nNot captured from ~/.config/mise/config.toml:\n  npm:prettier: ",
		"\nmise tools (from ~/.config/mise/config.toml):\n  node      lts\n  opentofu  latest\n",
		"\nExcluded (unchecked): node\n",
		"\nLeft out (unchecked): mise.tools.pnpm\n",
		"with 3 tools and [mise].",
	)
}

func TestPackChecklistMiseOnly(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "valise.toml")
	reviewer := &fakeReviewer{confirm: true}
	deps := miseDeps(fakePacker{})
	deps.interactive = func() bool { return true }
	deps.reviewer = reviewer
	r := runWith(t, deps, "pack", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d, want 0; stderr:\n%s", r.code, r.stderr)
	}
	if got := readFile(t, path); !strings.HasSuffix(got, "[tools]\nmise = \"latest\"\n"+packedMise) {
		t.Errorf("file =\n%s\nwant mise in [tools] and [mise]", got)
	}
	assertContains(t, "stdout", r.stdout, "with 1 tool and [mise].")
}

func TestMiseRowsEscaped(t *testing.T) {
	t.Parallel()
	r := packing.Result{
		Mise:           []packing.MiseTool{{Name: "node", Version: "22", Note: "options left out: \"\x1b[2J\""}},
		MiseUncaptured: []packing.MiseUncaptured{{Name: "npm:\x1b]0;x\a", Reason: "bad"}},
		MiseFile:       "~/.config/\x1b[31mmise/config.toml",
	}
	for _, o := range miseOptions(r) {
		if strings.ContainsRune(o.Label, '\x1b') {
			t.Errorf("label %q holds an escape character", o.Label)
		}
	}
	var b strings.Builder
	out := &lineWriter{w: &b}
	printMise(out, r)
	printMiseUncaptured(out, r)
	if strings.ContainsAny(b.String(), "\x1b\a") {
		t.Errorf("review holds control characters: %q", b.String())
	}
}
