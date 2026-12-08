package packing_test

import (
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/valise-dev/valise-cli/internal/packing"
	"github.com/valise-dev/valise-cli/internal/rcblock"
)

func TestReadEnvVars(t *testing.T) {
	t.Parallel()
	block := "# >>> valise >>>\n" +
		"export EDITOR='nvim'\n" +
		"# a comment\n\n" +
		"export MSG='it'\\''s here'\n" +
		"export BAD=unquoted\n" +
		"alias ll='ls -l'\n" +
		"export lower='x'\n" +
		"# <<< valise <<<\n"
	fishBlock := "# >>> valise >>>\nset -gx EDITOR 'hx'\nset -gx MSG 'a\\'b \\\\ c'\nset -gx X \"y\"\n# <<< valise <<<\n"
	environ := map[string]string{"EDITOR": "vim", "LANG": "C.UTF-8", "PATH": "/usr/bin", "GITHUB_TOKEN": fakeToken, "PAGER": ""}
	tests := []struct {
		name      string
		files     fstest.MapFS
		env       packing.Env
		want      map[string]string
		wantNotes []string
	}{
		{
			name: "environment only, allowlisted names",
			env:  packing.Env{Home: home, Shell: "/bin/bash"},
			want: map[string]string{"EDITOR": "vim", "LANG": "C.UTF-8"},
		},
		{
			name:  "bash block wins over the environment",
			files: fstest.MapFS{"home/jane/.bashrc": file("echo hi\n" + block + "export AFTER='x'\n")},
			env:   packing.Env{Home: home, Shell: "/usr/bin/bash"},
			want:  map[string]string{"EDITOR": "nvim", "LANG": "C.UTF-8", "MSG": "it's here"},
			wantNotes: []string{
				"~/.bashrc: line 5 of the valise block not understood; skipped",
				"~/.bashrc: line 6 of the valise block not understood; skipped",
				"~/.bashrc: line 7 of the valise block not understood; skipped",
				"~/.bashrc: valise block read (EDITOR, MSG)",
			},
		},
		{
			name:      "zsh in ZDOTDIR",
			files:     fstest.MapFS{"home/jane/.config/zsh/.zshrc": file("# >>> valise >>>\nexport GOPATH='/home/jane/go'\n# <<< valise <<<\n")},
			env:       packing.Env{Home: home, Shell: "/bin/zsh", ZDotDir: "/home/jane/.config/zsh"},
			want:      map[string]string{"EDITOR": "vim", "LANG": "C.UTF-8", "GOPATH": "/home/jane/go"},
			wantNotes: []string{"~/.config/zsh/.zshrc: valise block read (GOPATH)"},
		},
		{
			name:  "fish",
			files: fstest.MapFS{"home/jane/.config/fish/config.fish": file(fishBlock)},
			env:   packing.Env{Home: home, Shell: "/usr/bin/fish"},
			want:  map[string]string{"EDITOR": "hx", "LANG": "C.UTF-8", "MSG": `a'b \ c`},
			wantNotes: []string{
				"~/.config/fish/config.fish: line 3 of the valise block not understood; skipped",
				"~/.config/fish/config.fish: valise block read (EDITOR, MSG)",
			},
		},
		{
			name:      "block without its end line",
			files:     fstest.MapFS{"home/jane/.bashrc": file("# >>> valise >>>\nexport EDITOR='nvim'\n")},
			env:       packing.Env{Home: home, Shell: "/bin/bash"},
			want:      map[string]string{"EDITOR": "vim", "LANG": "C.UTF-8"},
			wantNotes: []string{"~/.bashrc: the valise block has no end line (# <<< valise <<<); not read"},
		},
		{
			name: "two blocks",
			files: fstest.MapFS{"home/jane/.bashrc": file("# >>> valise >>>\nexport EDITOR='nvim'\n# <<< valise <<<\n" +
				"# >>> valise >>>\nexport EDITOR='ed'\n# <<< valise <<<\n")},
			env:  packing.Env{Home: home, Shell: "/bin/bash"},
			want: map[string]string{"EDITOR": "nvim", "LANG": "C.UTF-8"},
			wantNotes: []string{
				"~/.bashrc: more than one valise block; only the first is read",
				"~/.bashrc: valise block read (EDITOR)",
			},
		},
		{
			name:      "rc too large",
			files:     fstest.MapFS{"home/jane/.bashrc": file(strings.Repeat("#", rcblock.MaxSize+1))},
			env:       packing.Env{Home: home, Shell: "/bin/bash"},
			want:      map[string]string{"EDITOR": "vim", "LANG": "C.UTF-8"},
			wantNotes: []string{"~/.bashrc: larger than 1048576 bytes; its valise block is not read"},
		},
		{
			name:      "rc not a regular file",
			files:     fstest.MapFS{"home/jane/.bashrc": &fstest.MapFile{Mode: 0o755 | 1<<31}},
			env:       packing.Env{Home: home, Shell: "/bin/bash"},
			want:      map[string]string{"EDITOR": "vim", "LANG": "C.UTF-8"},
			wantNotes: []string{"~/.bashrc: not a regular file; its valise block is not read"},
		},
		{
			name:  "unsupported shell reads no rc",
			files: fstest.MapFS{"home/jane/.bashrc": file(block)},
			env:   packing.Env{Home: home, Shell: "/bin/tcsh"},
			want:  map[string]string{"EDITOR": "vim", "LANG": "C.UTF-8"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, notes := packing.ReadEnvVars(tt.files, tt.env, environ)
			if !maps.Equal(got, tt.want) {
				t.Errorf("vars = %v, want %v", got, tt.want)
			}
			var texts []string
			for _, n := range notes {
				if n.Section != "env" {
					t.Errorf("note section = %q, want env", n.Section)
				}
				texts = append(texts, n.Text)
			}
			for _, want := range tt.wantNotes {
				if !slices.Contains(texts, want) {
					t.Errorf("notes = %q, want %q", texts, want)
				}
			}
			if len(texts) != len(tt.wantNotes) {
				t.Errorf("notes = %q, want %q", texts, tt.wantNotes)
			}
			for _, n := range texts {
				if strings.Contains(n, "nvim") || strings.Contains(n, "unquoted") || strings.Contains(n, "ls -l") {
					t.Errorf("note %q shows a value", n)
				}
			}
		})
	}
}

func TestKnownEnvVarsExcludeRisky(t *testing.T) {
	t.Parallel()
	for _, name := range packing.KnownEnvVars {
		if name == "PATH" || name == "DOCKER_HOST" || strings.Contains(name, "TOKEN") ||
			strings.Contains(name, "SECRET") || strings.Contains(name, "PASSWORD") || strings.Contains(name, "KEY") {
			t.Errorf("KnownEnvVars holds %s", name)
		}
	}
}

func TestBuildEnvVars(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	vars := map[string]string{
		"EDITOR":                         "code --wait",
		"GOPATH":                         "/home/jane/go",
		"PNPM_HOME":                      "/home/jane",
		"LIST":                           "/home/jane/a:/opt/x:/home/jane",
		"OTHER":                          "/home/janet/x",
		"FLAG":                           "--dir=/home/jane/x",
		"API_TOKEN":                      fakeToken,
		"NEWLINE":                        "a\nexport X=1",
		"TAB":                            "a\tb",
		"BAD_UTF8":                       "\xff",
		"TEMPLATE":                       "{{ host.name }}",
		"MARKER":                         "${secret:OTHER}",
		"WHO":                            "/srv/jane/data",
		"lower":                          "x",
		"AKIA" + strings.Repeat("Z7", 8): "x",
	}
	r := packing.Build(c, trixie, packing.Input{EnvVars: vars, Home: home})
	want := []packing.EnvVar{
		{Name: "API_TOKEN", Value: "${secret:API_TOKEN}", Secret: "GitHub token"},
		{Name: "EDITOR", Value: "code --wait"},
		{Name: "FLAG", Value: "--dir={{ user.home }}/x"},
		{Name: "GOPATH", Value: "{{ user.home }}/go"},
		{Name: "LIST", Value: "{{ user.home }}/a:/opt/x:{{ user.home }}"},
		{Name: "OTHER", Value: "/home/janet/x"},
		{Name: "PNPM_HOME", Value: "{{ user.home }}"},
		{Name: "WHO", Value: "/srv/jane/data"},
	}
	if !slices.Equal(r.EnvVars, want) {
		t.Errorf("EnvVars = %+v\nwant %+v", r.EnvVars, want)
	}
	wantLeftOut := map[string]string{
		"env_vars.BAD_UTF8": "not valid UTF-8",
		"env_vars.MARKER":   "holds {{ or ${secret:, which valise.toml would read as a template or a secret marker",
		"env_vars.NEWLINE":  "has line breaks or control characters",
		"env_vars.TAB":      "has line breaks or control characters",
		"env_vars.TEMPLATE": "holds {{ or ${secret:, which valise.toml would read as a template or a secret marker",
		"env_vars.lower":    "not a valid variable name",
		"env_vars":          "name looks like a AWS access key",
	}
	got := map[string]string{}
	for _, l := range r.LeftOut {
		got[l.Field] = l.Reason
	}
	if !maps.Equal(got, wantLeftOut) {
		t.Errorf("LeftOut = %v\nwant %v", got, wantLeftOut)
	}
	if !slices.Contains(r.Notes, packing.Note{Section: "env", Text: "API_TOKEN: looks like a GitHub token; written as ${secret:API_TOKEN}"}) {
		t.Errorf("Notes = %v, want the secret marker note", r.Notes)
	}
	m := r.Manifest()
	if m.EnvVars["GOPATH"] != "{{ user.home }}/go" || m.EnvVars["API_TOKEN"] != "${secret:API_TOKEN}" {
		t.Errorf("Manifest().EnvVars = %v", m.EnvVars)
	}
	for _, issue := range m.Validate() {
		t.Errorf("Manifest() issue: %v", issue)
	}

	redacted := packing.Build(c, trixie, packing.Input{EnvVars: vars, Home: home, RedactUser: "jane"})
	var names []string
	for _, v := range redacted.EnvVars {
		names = append(names, v.Name)
	}
	if want := []string{"API_TOKEN", "EDITOR", "FLAG", "GOPATH", "LIST", "OTHER", "PNPM_HOME"}; !slices.Equal(names, want) {
		t.Errorf("redacted EnvVars = %v, want %v", names, want)
	}
	if !slices.Contains(redacted.LeftOut, packing.LeftOut{Field: "env_vars.WHO", Reason: "contains the user name"}) {
		t.Errorf("redacted LeftOut = %v, want WHO", redacted.LeftOut)
	}
	// "user" in {{ user.home }} is not the user name "user".
	if r := packing.Build(c, trixie, packing.Input{EnvVars: map[string]string{"GOPATH": "/home/user/go"}, Home: "/home/user", RedactUser: "user"}); len(r.EnvVars) != 1 {
		t.Errorf("GOPATH of user left out: %v", r.LeftOut)
	}
}

func TestReadFolders(t *testing.T) {
	t.Parallel()
	dir := &fstest.MapFile{Mode: 0o755 | 1<<31}
	fsys := fstest.MapFS{
		"home/jane/code":     dir,
		"home/jane/projects": dir,
		"home/jane/Projects": dir,
		"home/jane/go":       dir,
		"home/jane/src":      file("a file, not a folder"),
	}
	got := packing.ReadFolders(fsys, home)
	want := []packing.Folder{
		{Name: "code", Path: "~/code", Detected: true},
		{Name: "projects", Path: "~/projects", Detected: true},
		{Name: "projects-2", Path: "~/Projects", Detected: true},
		{Name: "go", Path: "~/go", Detected: true},
	}
	if !slices.Equal(got, want) {
		t.Errorf("ReadFolders = %+v, want %+v", got, want)
	}
	if got := packing.ReadFolders(fsys, "relative"); got != nil {
		t.Errorf("ReadFolders(relative home) = %v", got)
	}
}

func TestParseFolder(t *testing.T) {
	t.Parallel()
	tests := []struct {
		arg, want, err string
	}{
		{arg: "code=~/code", want: "~/code"},
		{arg: "code=/home/jane/code", want: "~/code"},
		{arg: "home=/home/jane", want: "~"},
		{arg: "www=/var/www/app", want: "/var/www/app"},
		{arg: "other=/home/janet/x", want: "/home/janet/x"},
		{arg: "code", err: "use NAME=PATH"},
		{arg: "=~/x", err: "use NAME=PATH"},
		{arg: "x=relative", err: "must be an absolute path or start with ~"},
		{arg: "x=~/a/../b", err: `must not contain ".."`},
		{arg: "x=/etc/ssh", err: "system directory"},
		{arg: "x=/home/jane/" + fakeToken, err: "looks like a GitHub token"},
	}
	for _, tt := range tests {
		got, err := packing.ParseFolder(tt.arg, home)
		if tt.err != "" {
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Errorf("ParseFolder(%q) error = %v, want %q", tt.arg, err, tt.err)
			}
			continue
		}
		if err != nil || got.Path != tt.want || got.Detected {
			t.Errorf("ParseFolder(%q) = %+v, %v; want path %q", tt.arg, got, err, tt.want)
		}
	}
}

func TestBuildFolders(t *testing.T) {
	t.Parallel()
	r := packing.Build(embeddedCatalog(t), trixie, packing.Input{Folders: []packing.Folder{
		{Name: "projects", Path: "~/projects", Detected: true},
		{Name: "code", Path: "~/code", Detected: true},
		{Name: "code", Path: "~/src/code"},
		{Name: "bad", Path: "/usr/local/x"},
	}})
	want := []packing.Folder{{Name: "code", Path: "~/src/code"}, {Name: "projects", Path: "~/projects", Detected: true}}
	if !slices.Equal(r.Folders, want) {
		t.Errorf("Folders = %+v, want %+v", r.Folders, want)
	}
	if len(r.LeftOut) != 1 || r.LeftOut[0].Field != "folders.bad" {
		t.Errorf("LeftOut = %v, want folders.bad", r.LeftOut)
	}
	if got := r.WithoutFolders("code").Folders; len(got) != 1 || len(r.Folders) != 2 {
		t.Errorf("WithoutFolders = %v (r.Folders %v)", got, r.Folders)
	}
	if r.Manifest().Folders["code"] != "~/src/code" {
		t.Errorf("Manifest().Folders = %v", r.Manifest().Folders)
	}
	if r.Empty() || !r.WithoutFolders("code", "projects").Empty() {
		t.Error("Empty is wrong")
	}
}

func TestBuildEnvVarsSecretNamesAndURLs(t *testing.T) {
	t.Parallel()
	vars := map[string]string{
		"DB_PASSWORD":       "hunter2",
		"NPM_AUTH":          "x",
		"SIGNING_KEY":       "abc",
		"SMTP_PASS":         "abc",
		"GOPRIVATE":         "*.corp.example",
		"GOPROXY":           "https://u:p@goproxy.corp.example,direct",
		"NPM_CONFIG_PREFIX": "https://u@registry.corp.example/npm",
		"GOFLAGS":           "-mod=mod",
	}
	r := packing.Build(embeddedCatalog(t), trixie, packing.Input{EnvVars: vars, Home: home})
	want := []packing.EnvVar{
		{Name: "DB_PASSWORD", Value: packing.SecretMarker("DB_PASSWORD"), Secret: packing.KindByName},
		{Name: "GOFLAGS", Value: "-mod=mod"},
		{Name: "GOPRIVATE", Value: "*.corp.example"},
		{Name: "GOPROXY", Value: packing.SecretMarker("GOPROXY"), Secret: "password in a URL"},
		{Name: "NPM_AUTH", Value: packing.SecretMarker("NPM_AUTH"), Secret: packing.KindByName},
		{Name: "NPM_CONFIG_PREFIX", Value: packing.SecretMarker("NPM_CONFIG_PREFIX"), Secret: packing.KindURLUserinfo},
		{Name: "SIGNING_KEY", Value: packing.SecretMarker("SIGNING_KEY"), Secret: packing.KindByName},
		{Name: "SMTP_PASS", Value: packing.SecretMarker("SMTP_PASS"), Secret: packing.KindByName},
	}
	if !slices.Equal(r.EnvVars, want) {
		t.Errorf("EnvVars = %+v\nwant %+v", r.EnvVars, want)
	}
	if !slices.Contains(r.Notes, packing.Note{Section: "env", Text: "DB_PASSWORD: looks like a secret by its name; written as ${secret:DB_PASSWORD}"}) {
		t.Errorf("Notes = %v", r.Notes)
	}
	for _, n := range r.Notes {
		if strings.Contains(n.Text, "hunter2") || strings.Contains(n.Text, "corp.example") {
			t.Errorf("note %q shows a value", n.Text)
		}
	}
	if packing.IsSecretName("GOPRIVATE") || !packing.IsSecretName("my_api_key") || packing.IsSecretName("EDITOR") {
		t.Error("IsSecretName is wrong")
	}
}

func TestBuildEnvVarsRedactHosts(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	tests := []struct {
		name, value, want string
	}{
		{"GOPRIVATE", "*.corp.example", ""},
		{"GOPROXY", "https://proxy.golang.org,direct", "https://proxy.golang.org,direct"},
		{"GOPROXY", "off", "off"},
		{"GOPROXY", "https://goproxy.corp.example|https://proxy.golang.org", ""},
		{"GOPROXY", "goproxy.corp.example:8080", ""},
		{"GOPROXY", "file:///home/jane/goproxy,direct", "file://{{ user.home }}/goproxy,direct"},
		{"NPM_CONFIG_PREFIX", "/home/jane/.npm-global", "{{ user.home }}/.npm-global"},
		{"NPM_CONFIG_PREFIX", "https://registry.npmjs.org/", "https://registry.npmjs.org/"},
		{"NPM_CONFIG_PREFIX", "https://npm.corp.example/", ""},
	}
	for _, tt := range tests {
		r := packing.Build(c, trixie, packing.Input{EnvVars: map[string]string{tt.name: tt.value}, Home: home, Redact: true, RedactUser: "jane"})
		got := ""
		if len(r.EnvVars) == 1 {
			got = r.EnvVars[0].Value
		}
		if got != tt.want {
			t.Errorf("%s=%s with redact: written %q, want %q (left out %v)", tt.name, tt.value, got, tt.want, r.LeftOut)
		}
		if tt.want == "" && !slices.Contains(r.LeftOut, packing.LeftOut{Field: "env_vars." + tt.name, Reason: "may reveal internal hosts"}) {
			t.Errorf("%s=%s: LeftOut = %v", tt.name, tt.value, r.LeftOut)
		}
	}
	r := packing.Build(c, trixie, packing.Input{EnvVars: map[string]string{"EDITOR": "vim"}, Redact: true})
	if !slices.Contains(r.Notes, packing.Note{Section: "env", Text: "user name unknown: values were not checked for it"}) {
		t.Errorf("Notes = %v, want the unknown user note", r.Notes)
	}
}

func TestBuildEnvVarsHomeBoundaries(t *testing.T) {
	t.Parallel()
	tests := map[string]string{
		"file:///home/jane/goproxy": "file://{{ user.home }}/goproxy",
		"a,/home/jane/x,b":          "a,{{ user.home }}/x,b",
		"/home/jane,direct":         "{{ user.home }},direct",
		"x/home/jane/y":             "x/home/jane/y",
		"https://h/home/jane":       "https://h/home/jane",
		"/home/jane2,/home/jane":    "/home/jane2,{{ user.home }}",
	}
	for in, want := range tests {
		r := packing.Build(embeddedCatalog(t), trixie, packing.Input{EnvVars: map[string]string{"GOFLAGS": in}, Home: home})
		if len(r.EnvVars) != 1 || r.EnvVars[0].Value != want {
			t.Errorf("%q: EnvVars = %v, want %q", in, r.EnvVars, want)
		}
	}
}

func TestReadEnvVarsFishXDGAndHiddenNames(t *testing.T) {
	t.Parallel()
	secretName := "AKIA" + strings.Repeat("Z7", 8)
	fsys := fstest.MapFS{"home/jane/xdg/fish/config.fish": file("# >>> valise >>>\nset -gx EDITOR 'hx'\nset -gx " +
		secretName + " 'x'\n# <<< valise <<<\n")}
	got, notes := packing.ReadEnvVars(fsys, packing.Env{Home: home, Shell: "/usr/bin/fish", XDGConfigHome: "/home/jane/xdg"}, nil)
	if got["EDITOR"] != "hx" {
		t.Errorf("vars = %v, want EDITOR from $XDG_CONFIG_HOME/fish/config.fish", got)
	}
	want := packing.Note{Section: "env", Text: "~/xdg/fish/config.fish: valise block read (EDITOR, 1 name hidden: it looks like a secret)"}
	if !slices.Equal(notes, []packing.Note{want}) {
		t.Errorf("notes = %v, want %v", notes, want)
	}
}

// TestReadmeListsKnownEnvVars ties the list of the README to
// KnownEnvVars, the single source of the allowlist.
func TestReadmeListsKnownEnvVars(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := string(data)
	start := strings.Index(readme, "only a fixed list of variables")
	end := strings.Index(readme, "(empty ones are skipped)")
	if start < 0 || end < start {
		t.Fatal("README has no list of the environment variables pack reads")
	}
	var listed []string
	for _, m := range regexp.MustCompile("`([A-Z_][A-Z0-9_]*)`").FindAllStringSubmatch(readme[start:end], -1) {
		listed = append(listed, m[1])
	}
	known := slices.Sorted(slices.Values(packing.KnownEnvVars))
	if slices.Sort(listed); !slices.Equal(listed, known) {
		t.Errorf("README lists %v, KnownEnvVars is %v", listed, known)
	}
}
