package packing_test

import (
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/valise-dev/valise-cli/internal/packing"
)

// home is the home directory of the user in the file systems of these
// tests, which are rooted at "/".
const home = "/home/jane"

func file(data string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(data)} }

// fakeToken is a fake GitHub token, built so that secret scanners do not
// flag this file.
var fakeToken = "ghp_" + strings.Repeat("a1B2", 9)

func TestReadIdentity(t *testing.T) {
	t.Parallel()
	gitconfig := "[user]\n\tname = Jane Doe\n\temail = jane@example.com\n[init]\n\tdefaultBranch = main\n"
	tests := []struct {
		name  string
		fsys  fstest.MapFS
		env   packing.Env
		want  packing.Identity
		notes []string
	}{
		{
			name: "everything",
			fsys: fstest.MapFS{
				"home/jane/.gitconfig":             file(gitconfig),
				"home/jane/.dotfiles/.git/config":  file("[remote \"origin\"]\n\turl = https://example.com/jane/dotfiles.git\n"),
				"home/jane/dotfiles/.git/config":   file("[remote \"origin\"]\n\turl = https://example.com/other.git\n"),
				"home/jane/.config/git/config":     file("[user]\n\tname = Old Name\n"),
				"home/jane/.local/share/chezmoi/x": file(""),
			},
			env:   packing.Env{Home: home, Shell: "/usr/bin/zsh"},
			want:  packing.Identity{Shell: "zsh", GitName: "Jane Doe", GitEmail: "jane@example.com", GitDefaultBranch: "main", Dotfiles: "https://example.com/jane/dotfiles.git"},
			notes: []string{"dotfiles: found ~/.dotfiles; written only when checked or with --dotfiles"},
		},
		{
			name: "xdg config home wins over nothing, gitconfig over xdg",
			fsys: fstest.MapFS{
				"xdg/git/config":       file("[user]\n\tname = X\n\temail = x@example.com\n"),
				"home/jane/.gitconfig": file("[user]\n\tname = G\n"),
			},
			env:  packing.Env{Home: home, XDGConfigHome: "/xdg"},
			want: packing.Identity{GitName: "G", GitEmail: "x@example.com"},
		},
		{
			name: "relative xdg config home ignored",
			fsys: fstest.MapFS{"xdg/git/config": file("[user]\n\tname = X\n")},
			env:  packing.Env{Home: home, XDGConfigHome: "xdg"},
		},
		{
			name: "unsupported shell",
			env:  packing.Env{Home: home, Shell: "/bin/tcsh"},
			notes: []string{
				"shell: $SHELL is /bin/tcsh, which valise cannot set as the default shell (bash, zsh or fish); not captured",
			},
		},
		{
			name:  "include not followed",
			fsys:  fstest.MapFS{"home/jane/.gitconfig": file("[include]\n\tpath = ~/.gitconfig.local\n" + gitconfig)},
			env:   packing.Env{Home: home},
			want:  packing.Identity{GitName: "Jane Doe", GitEmail: "jane@example.com", GitDefaultBranch: "main"},
			notes: []string{"git: ~/.gitconfig: include.path not followed; values set only in included files are not captured"},
		},
		{
			name: "syntax error drops all of git",
			fsys: fstest.MapFS{
				"home/jane/.config/git/config": file("[user]\n\tname = Jane\n"),
				"home/jane/.gitconfig":         file("[user]\n\tname = \"Jane\n"),
			},
			env:   packing.Env{Home: home},
			notes: []string{"git: ~/.gitconfig: line 2: quoted value not closed with \"; [git] not captured"},
		},
		{
			name:  "not a regular file",
			fsys:  fstest.MapFS{"home/jane/.gitconfig": &fstest.MapFile{Mode: fs.ModeNamedPipe}},
			env:   packing.Env{Home: home},
			notes: []string{"git: ~/.gitconfig: not a regular file; [git] not captured"},
		},
		{
			name:  "too large",
			fsys:  fstest.MapFS{"home/jane/.gitconfig": file(strings.Repeat("#", 1<<20+1))},
			env:   packing.Env{Home: home},
			notes: []string{"git: ~/.gitconfig: larger than 1048576 bytes; [git] not captured"},
		},
		{
			name:  "relative home",
			fsys:  fstest.MapFS{},
			env:   packing.Env{Home: "jane"},
			notes: []string{"git: $HOME is not an absolute path, so git and dotfiles are not captured"},
		},
		{
			name:  "dotfiles without origin",
			fsys:  fstest.MapFS{"home/jane/.dotfiles/.git/config": file("[core]\n\tbare = false\n")},
			env:   packing.Env{Home: home},
			notes: []string{`dotfiles: ~/.dotfiles has no remote "origin"; not captured`},
		},
		{
			name:  "dotfiles with an unsupported URL",
			fsys:  fstest.MapFS{"home/jane/.dotfiles/.git/config": file("[remote \"origin\"]\n\turl = ssh://jane:pw@example.com/d\n")},
			env:   packing.Env{Home: home},
			notes: []string{"dotfiles: the origin of ~/.dotfiles is not an https:// URL or a git@ address; not captured"},
		},
		{
			name: "yadm bare repository",
			fsys: fstest.MapFS{"home/jane/.local/share/yadm/repo.git/config": file("[remote \"origin\"]\n\turl = git@example.com:jane/d.git\n")},
			env:  packing.Env{Home: home},
			want: packing.Identity{Dotfiles: "git@example.com:jane/d.git"},
			notes: []string{
				"dotfiles: found ~/.local/share/yadm/repo.git; written only when checked or with --dotfiles",
			},
		},
		{
			name: "chezmoi",
			fsys: fstest.MapFS{"home/jane/.local/share/chezmoi/.git/config": file("[remote \"origin\"]\n\turl = https://example.com/c.git\n")},
			env:  packing.Env{Home: home},
			want: packing.Identity{Dotfiles: "https://example.com/c.git"},
			notes: []string{
				"dotfiles: found ~/.local/share/chezmoi; written only when checked or with --dotfiles",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var fsys fs.FS
			if tt.fsys != nil {
				fsys = tt.fsys
			}
			got, notes := packing.ReadIdentity(fsys, tt.env)
			if got != tt.want {
				t.Errorf("identity = %+v, want %+v", got, tt.want)
			}
			if shown := noteTexts(notes); !slices.Equal(shown, tt.notes) {
				t.Errorf("notes = %q, want %q", shown, tt.notes)
			}
		})
	}
}

func noteTexts(notes []packing.Note) []string {
	var out []string
	for _, n := range notes {
		out = append(out, n.Section+": "+n.Text)
	}
	return out
}

func TestBuildIdentityPolicy(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	in := packing.Input{
		Identity: packing.Identity{
			Shell:            "bash",
			GitName:          "Jane Doe",
			GitEmail:         "not-an-email",
			GitDefaultBranch: fakeToken,
			Dotfiles:         "https://jane:" + fakeToken + "@example.com/jane/dotfiles.git",
		},
		Notes:  []packing.Note{{Section: "git", Text: "read"}},
		Header: []string{"Generated by valise pack.", "token " + fakeToken},
	}
	r := packing.Build(c, trixie, in)
	want := packing.Identity{Shell: "bash", GitName: "Jane Doe", Dotfiles: "https://example.com/jane/dotfiles.git"}
	if r.Identity != want {
		t.Errorf("identity = %+v, want %+v", r.Identity, want)
	}
	wantLeftOut := []packing.LeftOut{
		{Field: "header", Reason: "looks like a GitHub token"},
		{Field: "git.email", Reason: "not a valid email"},
		{Field: "git.default_branch", Reason: "looks like a GitHub token"},
	}
	if !slices.Equal(r.LeftOut, wantLeftOut) {
		t.Errorf("left out = %q, want %q", r.LeftOut, wantLeftOut)
	}
	if !slices.Equal(r.Header, []string{"Generated by valise pack."}) {
		t.Errorf("header = %q", r.Header)
	}
	wantNotes := []string{"git: read", "dotfiles: credentials removed from the source URL; they are never written"}
	if got := noteTexts(r.Notes); !slices.Equal(got, wantNotes) {
		t.Errorf("notes = %q, want %q", got, wantNotes)
	}
	for _, s := range []string{r.Identity.Dotfiles, strings.Join(r.Header, "\n")} {
		if strings.Contains(s, fakeToken) {
			t.Errorf("the token is kept in %q", s)
		}
	}
}

func TestBuildIdentityInvalid(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	r := packing.Build(c, trixie, packing.Input{Identity: packing.Identity{
		GitName: strings.Repeat("n", 101), GitDefaultBranch: "bad..branch", Dotfiles: "-x",
	}})
	if r.Identity != (packing.Identity{}) {
		t.Errorf("identity = %+v, want nothing kept", r.Identity)
	}
	var fields []string
	for _, l := range r.LeftOut {
		fields = append(fields, l.Field)
	}
	if want := []string{"git.name", "git.default_branch", "dotfiles.source"}; !slices.Equal(fields, want) {
		t.Errorf("left out = %v, want %v", r.LeftOut, want)
	}
}

func TestResultIdentityManifest(t *testing.T) {
	t.Parallel()
	r := packing.Result{Identity: packing.Identity{Shell: "fish", GitEmail: "j@example.com", Dotfiles: "~/dotfiles"}}
	m := r.Manifest()
	if issues := m.Validate(); len(issues) > 0 {
		t.Fatalf("Validate = %v", issues)
	}
	if m.Shell == nil || string(*m.Shell.Default) != "fish" || m.Git == nil || m.Git.Name != nil ||
		*m.Git.Email != "j@example.com" || m.Dotfiles == nil || *m.Dotfiles.Source != "~/dotfiles" || m.Dotfiles.Mode != nil {
		t.Errorf("manifest = %+v %+v %+v", m.Shell, m.Git, m.Dotfiles)
	}
	omitted := r.Omit(packing.FieldGitEmail, packing.FieldDotfiles).Manifest()
	if omitted.Git != nil || omitted.Dotfiles != nil || omitted.Shell == nil {
		t.Errorf("Omit manifest = %+v %+v %+v", omitted.Shell, omitted.Git, omitted.Dotfiles)
	}
	if r.Identity.GitEmail == "" {
		t.Error("Omit modified r")
	}
}

func TestBuildIdentityUnsafeValues(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	for _, tt := range []struct {
		name   string
		id     packing.Identity
		field  string
		reason string
	}{
		{"latin-1 name", packing.Identity{GitName: "Jos\xe9"}, "git.name", "not valid UTF-8"},
		{"query", packing.Identity{Dotfiles: "https://example.com/d.git?token=" + fakeToken[4:]}, "dotfiles.source", "URL has a query or fragment"},
		{"fragment", packing.Identity{Dotfiles: "https://example.com/d.git#x"}, "dotfiles.source", "URL has a query or fragment"},
	} {
		r := packing.Build(c, trixie, packing.Input{Identity: tt.id})
		want := []packing.LeftOut{{Field: tt.field, Reason: tt.reason}}
		if r.Identity != (packing.Identity{}) || !slices.Equal(r.LeftOut, want) {
			t.Errorf("%s: identity %+v, left out %q; want nothing kept, %q", tt.name, r.Identity, r.LeftOut, want)
		}
	}
	// An "@" after the authority is never rewritten: the source is left
	// out. Credentials in the authority are removed.
	for _, source := range []string{
		"https://u:pa/ss@example.com/d.git", "https://host/npm/@scope/x", "https://github.com/me/@evil.com/x",
	} {
		r := packing.Build(c, trixie, packing.Input{Identity: packing.Identity{Dotfiles: source}})
		want := []packing.LeftOut{{Field: "dotfiles.source", Reason: "URL is ambiguous: it may contain credentials"}}
		if r.Identity.Dotfiles != "" || !slices.Equal(r.LeftOut, want) {
			t.Errorf("%s: dotfiles %q, left out %q; want %q", source, r.Identity.Dotfiles, r.LeftOut, want)
		}
	}
	for source, want := range map[string]string{
		"https://u:" + "pw" + "@example.com/d.git": "https://example.com/d.git",
		"git@example.com:me/x":                     "git@example.com:me/x",
	} {
		r := packing.Build(c, trixie, packing.Input{Identity: packing.Identity{Dotfiles: source}})
		if r.Identity.Dotfiles != want {
			t.Errorf("%s: dotfiles %q, want %q", source, r.Identity.Dotfiles, want)
		}
	}
}

func TestReadIdentityDotfilesCandidates(t *testing.T) {
	t.Parallel()
	origin := file("[remote \"origin\"]\n\turl = https://example.com/d.git\n")
	env := packing.Env{Home: home}
	// A candidate that cannot be read is skipped without a note when a
	// later one is found.
	id, notes := packing.ReadIdentity(fstest.MapFS{
		"home/jane/.dotfiles/.git/config": &fstest.MapFile{Mode: fs.ModeNamedPipe},
		"home/jane/dotfiles/.git/config":  origin,
	}, env)
	if id.Dotfiles != "https://example.com/d.git" || len(notes) != 1 || !strings.HasPrefix(notes[0].Text, "found ~/dotfiles") {
		t.Errorf("skipped candidate: %+v, %q", id, noteTexts(notes))
	}
	// Noted when none is found.
	_, notes = packing.ReadIdentity(fstest.MapFS{"home/jane/.dotfiles/.git/config": &fstest.MapFile{Mode: fs.ModeNamedPipe}}, env)
	if want := []string{"dotfiles: ~/.dotfiles/.git/config: not a regular file; not captured"}; !slices.Equal(noteTexts(notes), want) {
		t.Errorf("notes = %q, want %q", noteTexts(notes), want)
	}
	// A .git file (gitdir:) is not followed.
	id, notes = packing.ReadIdentity(fstest.MapFS{
		"home/jane/.dotfiles/.git":                   file("gitdir: /elsewhere\n"),
		"home/jane/.local/share/chezmoi/.git/config": origin,
	}, env)
	want := []string{
		"dotfiles: ~/.dotfiles/.git is a file: gitdir file not followed",
		"dotfiles: found ~/.local/share/chezmoi; written only when checked or with --dotfiles",
	}
	if id.Dotfiles != "https://example.com/d.git" || !slices.Equal(noteTexts(notes), want) {
		t.Errorf("gitdir: %+v, %q; want %q", id, noteTexts(notes), want)
	}
}
