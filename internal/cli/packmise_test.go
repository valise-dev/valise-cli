package cli

import (
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/valise-dev/valise-cli/internal/packing"
	"github.com/valise-dev/valise-cli/internal/toolscan"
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
					"  [x] node      lts\n  [x] opentofu  latest\n  [x] pnpm      latest\n" +
					"  [x] python    3.13   (only the first version is captured; 1 more left out)\n" +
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
		"\nmise tools (from ~/.config/mise/config.toml):\n  [x] node      lts\n  [x] opentofu  latest\n",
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
		Mise: []packing.MiseTool{
			{Name: "node", Version: "22", Note: "options left out: \"\x1b[2J\""},
			{Name: "go", Version: "1.27", Source: toolscan.SourceManual, From: "/usr/\x1b[2Jlocal", Notes: []string{"also \x1b[31m"}},
			{Name: "ruby", Version: "3.3", Source: "rb\x1b[0menv"},
		},
		MiseUncaptured:     []packing.MiseUncaptured{{Name: "npm:\x1b]0;x\a", Reason: "bad"}},
		DetectedUncaptured: []packing.DetectedUncaptured{{Name: "npm:\x1b[2J", Source: "n\apm", From: "/\x1b[1m", Reason: "\x1b[2J"}},
		MiseFile:           "~/.config/\x1b[31mmise/config.toml",
	}
	for _, o := range miseOptions(r) {
		if strings.ContainsAny(o.Label+o.Note, "\x1b\a") {
			t.Errorf("option %q holds an escape character", o.Label+o.Note)
		}
	}
	var b strings.Builder
	out := &lineWriter{w: &b}
	printMise(out, r, []packing.MiseTool{{Name: "rg", Version: "latest", Source: toolscan.SourceBinary, From: "~/\x1b[2J", Unchecked: true}})
	printMiseUncaptured(out, r)
	printDetectedUncaptured(out, r)
	printDetectedSummary(out, r.Mise)
	if strings.ContainsAny(b.String(), "\x1b\a") {
		t.Errorf("review holds control characters: %q", b.String())
	}
}

// detectFiles are the files of jane's tools installed without mise, next
// to miseConfig: node from nvm and python from pyenv (both also in the
// mise config), go installed by hand, rg in ~/.cargo/bin, jq in
// ~/.local/bin (also installed from apt) and an npm global.
func detectFiles() fstest.MapFS {
	dir := &fstest.MapFile{Mode: fs.ModeDir}
	return fstest.MapFS{
		"home/jane/.config/mise/config.toml":                &fstest.MapFile{Data: []byte(miseConfig)},
		"home/jane/.nvm/alias/default":                      &fstest.MapFile{Data: []byte("22\n")},
		"home/jane/.nvm/versions/node/v22.11.0":             dir,
		"home/jane/.pyenv/version":                          &fstest.MapFile{Data: []byte("3.12.4\n")},
		"home/jane/.pyenv/versions/3.12.4":                  dir,
		"usr/local/go/VERSION":                              &fstest.MapFile{Data: []byte("go1.27.5\ntime 2026-12-01\n")},
		"home/jane/.cargo/bin/rg":                           &fstest.MapFile{Data: []byte("ELF")},
		"home/jane/.local/bin/jq":                           &fstest.MapFile{Data: []byte("ELF")},
		"home/jane/.npm-global/lib/node_modules/prettier":   dir,
		"home/jane/.npm-global/lib/node_modules/npm":        dir,
		"home/jane/.npm-global/lib/node_modules/.bin/thing": &fstest.MapFile{Data: []byte("x")},
	}
}

// detectDeps are miseDeps with detectFiles.
func detectDeps(packer packing.Machine) dependencies {
	deps := miseDeps(packer)
	deps.userFiles = detectFiles()
	return deps
}

func TestPackDetect(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		args    []string
		want    string
		review  []string
		wantNot []string
	}{
		{
			name: "detected",
			want: "[tools]\njq = \"latest\"\nmise = \"latest\"\nnode = \"20\"\nredis = { version = \"latest\", service = true }\n\n" +
				"[mise.tools]\ngo = \"1.27\"\nnode = \"lts\"\nopentofu = \"latest\"\npnpm = \"latest\"\npython = \"3.13\"\n",
			review: []string{
				"\nFound 2 tools installed without mise: 1 installed by hand, 1 loose program; proposed for [mise].\n",
				"\nmise tools (from ~/.config/mise/config.toml and installed without mise):\n" +
					"  [x] go        1.27    /usr/local/go/VERSION → mise\n" +
					"  [x] node      lts\n        also found via nvm (22)\n  [x] opentofu  latest\n  [x] pnpm      latest\n" +
					"  [x] python    3.13   (only the first version is captured; 1 more left out)\n" +
					"        also found via pyenv (3.12)\n" +
					"  [ ] ripgrep   latest  ~/.cargo/bin/rg → mise  (unchecked: the name may be a false positive; check it in the checklist on a terminal or pass --include-loose)\n" +
					"        found as the program rg\n" +
					"  mise = \"latest\" is added to [tools]",
				"\nNot captured, installed without mise:\n  npm:prettier (npm, ~/.npm-global/lib/node_modules): " + toolscan.GlobalProblem + "\n",
				"mise: jq is also installed at ~/.local/bin/jq; not added to [mise]",
				"mise: node is also captured in [tools] from nodejs; it would be installed twice",
				"with 4 tools and [mise].",
			},
			wantNot: []string{"ripgrep", "prettier"},
		},
		{
			name: "--include-loose",
			args: []string{"--include-loose"},
			want: "[mise.tools]\ngo = \"1.27\"\nnode = \"lts\"\nopentofu = \"latest\"\npnpm = \"latest\"\npython = \"3.13\"\nripgrep = \"latest\"\n",
			review: []string{
				"  [x] ripgrep   latest  ~/.cargo/bin/rg → mise\n        found as the program rg\n",
			},
			wantNot: []string{"prettier"},
		},
		{
			name: "--exclude leaves out of [mise] too",
			args: []string{"--exclude", "node,go"},
			want: "[tools]\njq = \"latest\"\nmise = \"latest\"\nredis = { version = \"latest\", service = true }\n\n" +
				"[mise.tools]\nopentofu = \"latest\"\npnpm = \"latest\"\npython = \"3.13\"\n",
			review:  []string{"\nExcluded (--exclude): go, node\n"},
			wantNot: []string{"node =", "go =", "ripgrep"},
		},
		{
			name:    "--exclude takes mise names",
			args:    []string{"--exclude", "opentofu,pnpm"},
			want:    "[mise.tools]\ngo = \"1.27\"\nnode = \"lts\"\npython = \"3.13\"\n",
			review:  []string{"\nExcluded (--exclude): opentofu, pnpm\n"},
			wantNot: []string{"opentofu =", "pnpm =", "nothing was left out"},
		},
		{
			name:    "--no-detect",
			args:    []string{"--no-detect"},
			want:    packedMise,
			review:  []string{"\nmise tools (from ~/.config/mise/config.toml):\n  [x] node      lts\n"},
			wantNot: []string{"go =", "ripgrep"},
		},
		{
			name:    "--no-mise",
			args:    []string{"--no-mise"},
			want:    "[tools]\njq = \"latest\"\nnode = \"20\"\nredis = { version = \"latest\", service = true }\n",
			wantNot: []string{"[mise", "go =", "ripgrep"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "valise.toml")
			r := runWith(t, detectDeps(packMachine), append([]string{"pack", "--yes", "-f", path}, tt.args...)...)
			if r.code != ExitOK {
				t.Fatalf("exit code = %d, want 0; stderr:\n%s", r.code, r.stderr)
			}
			got := readFile(t, path)
			if !strings.HasSuffix(got, tt.want) {
				t.Errorf("file =\n%s\nwant it to end with\n%s", got, tt.want)
			}
			for _, s := range tt.wantNot {
				if strings.Contains(got, s) {
					t.Errorf("file holds %q:\n%s", s, got)
				}
			}
			assertContains(t, "stdout", r.stdout, tt.review...)
			if strings.HasPrefix(tt.name, "--no-") && strings.Contains(r.stdout, "installed without mise") {
				t.Errorf("%s review mentions tools installed without mise:\n%s", tt.name, r.stdout)
			}
		})
	}
}

// TestPackDetectAsdfNames checks that an asdf entry is proposed checked
// only when it is a runtime or in the curated list of the catalog.
func TestPackDetectAsdfNames(t *testing.T) {
	t.Parallel()
	deps := detectDeps(packMachine)
	files := detectFiles()
	files["home/jane/.tool-versions"] = &fstest.MapFile{Data: []byte("terraform 1.9.0\ndeno 2.1.0\nmy-plugin 1.0.0\n")}
	deps.userFiles = files
	path := filepath.Join(t.TempDir(), "valise.toml")
	r := runWith(t, deps, "pack", "--yes", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d, want 0; stderr:\n%s", r.code, r.stderr)
	}
	got := readFile(t, path)
	assertContains(t, "file", got, "deno = \"2\"\n", "terraform = \"1\"\n")
	if strings.Contains(got, "my-plugin") {
		t.Errorf("file holds the unknown asdf entry:\n%s", got)
	}
	assertContains(t, "stdout", r.stdout, "  [ ] my-plugin ",
		"        not in valise's list of mise registry names; check it is the same tool before including it\n")

	path = filepath.Join(t.TempDir(), "valise.toml")
	r = runWith(t, deps, "pack", "--yes", "--include-loose", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("--include-loose: exit code = %d, want 0; stderr:\n%s", r.code, r.stderr)
	}
	assertContains(t, "file", readFile(t, path), "my-plugin = \"1\"\n")
}

func TestPackChecklistIncludeLoose(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "valise.toml")
	reviewer := &fakeReviewer{confirm: true}
	deps := detectDeps(packMachine)
	deps.interactive = func() bool { return true }
	deps.reviewer = reviewer
	r := runWith(t, deps, "pack", "--include-loose", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d, want 0; stderr:\n%s", r.code, r.stderr)
	}
	i := slices.IndexFunc(reviewer.options, func(o toolOption) bool { return o.ID == "@mise.tools.ripgrep" })
	if i < 0 || reviewer.options[i].Off {
		t.Errorf("options = %+v, want ripgrep checked", reviewer.options)
	}
	if got := readFile(t, path); !strings.HasSuffix(got, "ripgrep = \"latest\"\n") {
		t.Errorf("file =\n%s\nwant ripgrep in [mise]", got)
	}
}

func TestPackChecklistDetect(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "valise.toml")
	reviewer := &fakeReviewer{check: []string{"@mise.tools.ripgrep"}, uncheck: []string{"@mise.tools.go"}, confirm: true}
	deps := detectDeps(packMachine)
	deps.interactive = func() bool { return true }
	deps.reviewer = reviewer
	r := runWith(t, deps, "pack", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d, want 0; stderr:\n%s", r.code, r.stderr)
	}
	want := []toolOption{
		{ID: "@mise.tools.go", Section: "mise", Label: `go        "1.27"    /usr/local/go/VERSION → mise`},
		{ID: "@mise.tools.node", Section: "mise", Label: `node      "lts"`, Note: "also found via nvm (22)"},
		{ID: "@mise.tools.opentofu", Section: "mise", Label: `opentofu  "latest"`},
		{ID: "@mise.tools.pnpm", Section: "mise", Label: `pnpm      "latest"`},
		{ID: "@mise.tools.python", Section: "mise", Label: `python    "3.13"   (only the first version is captured; 1 more left out)`,
			Note: "also found via pyenv (3.12)"},
		{ID: "@mise.tools.ripgrep", Section: "mise", Label: `ripgrep   "latest"  ~/.cargo/bin/rg → mise`, Off: true,
			Note: "found as the program rg"},
	}
	start := slices.IndexFunc(reviewer.options, func(o toolOption) bool { return o.Section == "mise" })
	if start < 0 || len(reviewer.options) < start+len(want) || !slices.Equal(reviewer.options[start:start+len(want)], want) {
		t.Errorf("options = %+v, want them to hold %+v", reviewer.options, want)
	}
	got := readFile(t, path)
	wantFile := "[mise.tools]\nnode = \"lts\"\nopentofu = \"latest\"\npnpm = \"latest\"\npython = \"3.13\"\nripgrep = \"latest\"\n"
	if !strings.HasSuffix(got, wantFile) {
		t.Errorf("file =\n%s\nwant it to end with\n%s", got, wantFile)
	}
	assertContains(t, "stdout", r.stdout,
		"\nFound 2 tools installed without mise: 1 installed by hand, 1 loose program; proposed for [mise].\n",
		"\nNot captured, installed without mise:\n  npm:prettier (npm, ~/.npm-global/lib/node_modules): ",
		"\nLeft out (unchecked): mise.tools.go\n",
	)
}
