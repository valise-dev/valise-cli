package cli

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/valise-dev/valise-cli/internal/packing"
)

// envDeps are packDeps for jane with EDITOR and GOPATH in the
// environment, a ~/.bashrc with a valise block holding a quoted value
// and a token, and the work folders ~/code and ~/projects.
func envDeps() dependencies {
	deps := packDeps(trixieSystemd, packMachine)
	env := map[string]string{
		"HOME": "/home/jane", "SHELL": "/bin/bash", "EDITOR": "vim", "GOPATH": "/home/jane/go",
		"PATH": "/home/jane/bin:/usr/bin", "GITHUB_TOKEN": fakeToken,
	}
	deps.getenv = func(k string) string { return env[k] }
	deps.userName = func() string { return "jane" }
	dir := &fstest.MapFile{Mode: 0o755 | 1<<31}
	deps.userFiles = fstest.MapFS{
		"home/jane/.bashrc": &fstest.MapFile{Data: []byte("alias ll='ls -l'\n# >>> valise >>>\n" +
			"export MSG='it'\\''s ok'\nexport API_TOKEN='" + fakeToken + "'\nexport DATA='/srv/jane'\nexport X=bare\n# <<< valise <<<\n")},
		"home/jane/code":     dir,
		"home/jane/projects": dir,
	}
	return deps
}

func TestPackEnvAndFolders(t *testing.T) {
	t.Parallel()
	const env = "\n[env_vars]\nAPI_TOKEN = \"${secret:API_TOKEN}\"\nDATA = \"/srv/jane\"\nEDITOR = \"vim\"\n" +
		"GOPATH = \"{{ user.home }}/go\"\nMSG = \"it's ok\"\n"
	const folders = "\n[folders]\ncode = \"~/code\"\nprojects = \"~/projects\"\n"
	tests := []struct {
		name    string
		args    []string
		want    string
		wantNot []string
		review  []string
	}{
		{
			name: "folders detected not written",
			want: env,
			review: []string{
				"\nEnvironment variables and folders:\n  env      API_TOKEN ${secret:API_TOKEN}\n",
				"  env      EDITOR \"vim\"\n",
				"  folders  code \"~/code\"  (unchecked; pass --folders to write it)\n",
				"env: API_TOKEN: looks like a GitHub token; written as ${secret:API_TOKEN}",
				"env: ~/.bashrc: line 4 of the valise block not understood; skipped",
				"with 3 tools and [shell], [env_vars].",
			},
			wantNot: []string{"[folders]", "\nPATH ", "GITHUB_TOKEN", "/home/jane"},
		},
		{
			name:    "with --folders",
			args:    []string{"--folders"},
			want:    folders + env,
			review:  []string{"  folders  code \"~/code\"\n", "with 3 tools and [shell], [folders], [env_vars]."},
			wantNot: []string{"/home/jane"},
		},
		{
			name: "with --folder",
			args: []string{"--no-folders", "--folder", "www=/var/www/app", "--folder", "notes=/home/jane/Notes"},
			want: "\n[folders]\nnotes = \"~/Notes\"\nwww = \"/var/www/app\"\n" + env,
		},
		{
			name:    "--no-env --no-folders",
			args:    []string{"--no-env", "--no-folders"},
			want:    "\n[shell]\ndefault = \"bash\"\n",
			wantNot: []string{"[env_vars]", "[folders]", "EDITOR"},
		},
		{
			name:    "redact",
			args:    []string{"--redact", "--folders"},
			want:    folders + "\n[env_vars]\nAPI_TOKEN = \"${secret:API_TOKEN}\"\nEDITOR = \"vim\"\nGOPATH = \"{{ user.home }}/go\"\nMSG = \"it's ok\"\n",
			wantNot: []string{"DATA", "jane"},
			review:  []string{"env_vars.DATA: contains the user name"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "valise.toml")
			r := runWith(t, envDeps(), append([]string{"pack", "--yes", "-f", path}, tt.args...)...)
			if r.code != ExitOK {
				t.Fatalf("exit code = %d, want 0; stderr:\n%s", r.code, r.stderr)
			}
			got := readFile(t, path)
			if !strings.HasSuffix(got, tt.want) {
				t.Errorf("file =\n%s\nwant it to end with\n%s", got, tt.want)
			}
			for _, s := range append([]string{fakeToken, "bare", "ls -l"}, tt.wantNot...) {
				if strings.Contains(got, s) {
					t.Errorf("file holds %q:\n%s", s, got)
				}
			}
			if strings.Contains(r.stdout+r.stderr, fakeToken) {
				t.Errorf("output holds the token:\n%s%s", r.stdout, r.stderr)
			}
			assertContains(t, "stdout", r.stdout, tt.review...)
		})
	}
}

func TestPackFolderInvalid(t *testing.T) {
	t.Parallel()
	for _, arg := range []string{"code", "x=relative", "x=/etc", "x=~/../y"} {
		r := runWith(t, envDeps(), "pack", "--stdout", "--folder", arg)
		if r.code != ExitError || r.stdout != "" || !strings.Contains(r.stderr, "valise: --folder ") {
			t.Errorf("--folder %s: exit code %d, stdout %q, stderr %q; want exit 1 with a --folder error", arg, r.code, r.stdout, r.stderr)
		}
	}
}

func TestPackChecklistEnvAndFolders(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "valise.toml")
	reviewer := &fakeReviewer{
		uncheck: []string{"@env_vars.EDITOR"}, check: []string{"@folders.code"}, confirm: true,
	}
	deps := envDeps()
	deps.reviewer = reviewer
	r := runWith(t, deps, "pack", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d, want 0; stderr:\n%s", r.code, r.stderr)
	}
	want := []toolOption{
		{ID: "@env_vars.API_TOKEN", Section: "env", Label: "API_TOKEN ${secret:API_TOKEN}"},
		{ID: "@env_vars.DATA", Section: "env", Label: `DATA "/srv/jane"`},
		{ID: "@env_vars.EDITOR", Section: "env", Label: `EDITOR "vim"`},
		{ID: "@env_vars.GOPATH", Section: "env", Label: `GOPATH "{{ user.home }}/go"`},
		{ID: "@env_vars.MSG", Section: "env", Label: `MSG "it's ok"`},
		{ID: "@folders.code", Section: "folders", Label: `code "~/code"`, Off: true},
		{ID: "@folders.projects", Section: "folders", Label: `projects "~/projects"`, Off: true},
	}
	if n := len(reviewer.options); n < len(want) || !slices.Equal(reviewer.options[n-len(want):], want) {
		t.Errorf("options = %+v, want them to end with %+v", reviewer.options, want)
	}
	got := readFile(t, path)
	if !strings.Contains(got, "\n[folders]\ncode = \"~/code\"\n\n[env_vars]\nAPI_TOKEN") || strings.Contains(got, "EDITOR") ||
		strings.Contains(got, "projects") {
		t.Errorf("file =\n%s\nwant folders code and env_vars without EDITOR", got)
	}
	assertContains(t, "stdout", r.stdout, "\nLeft out (unchecked): env_vars.EDITOR, folders.projects\n")
}

func TestEnvFolderRowsEscaped(t *testing.T) {
	t.Parallel()
	rows := slices.Concat(
		envRows([]packing.EnvVar{{Name: "EDITOR", Value: "vim\x1b[31m\u202e"}, {Name: "T", Value: "${secret:T}\x1b]0;x\a", Secret: "k"}}),
		folderRows([]packing.Folder{{Name: "co\x1bde", Path: "~/co\u202ede"}}),
	)
	if len(rows) != 3 {
		t.Fatalf("rows = %v, want 3", rows)
	}
	for _, r := range rows {
		if strings.ContainsAny(r.label, "\x1b\a\u202e") {
			t.Errorf("label %q holds a control or bidi character", r.label)
		}
	}
}

func TestPackFoldersAndNoFolders(t *testing.T) {
	t.Parallel()
	r := runWith(t, envDeps(), "pack", "--stdout", "--folders", "--no-folders")
	if r.code != ExitError || !strings.Contains(r.stderr, "--folders and --no-folders cannot be used together") ||
		!strings.Contains(r.stderr, "--help") {
		t.Errorf("exit code %d, stderr %q; want a usage error", r.code, r.stderr)
	}
}

func TestPackRedactUnknownUser(t *testing.T) {
	t.Parallel()
	deps := envDeps()
	deps.userName = func() string { return "" }
	r := runWith(t, deps, "pack", "--stdout", "--redact", "--no-folders")
	if r.code != ExitOK {
		t.Fatalf("exit code = %d; stderr:\n%s", r.code, r.stderr)
	}
	assertContains(t, "stdout", r.stdout, "# "+redactedLineNoUser+"\n", "DATA = \"/srv/jane\"")
	assertContains(t, "stderr", r.stderr, "env: user name unknown: values were not checked for it")
}
