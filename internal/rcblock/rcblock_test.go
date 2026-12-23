package rcblock_test

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/valise-dev/valise-cli/internal/rcblock"
	"github.com/valise-dev/valise-cli/internal/shellquote"
)

func TestLocate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		env      rcblock.Env
		wantFile string
		wantSyn  rcblock.Syntax
		wantOK   bool
	}{
		{"bash", rcblock.Env{Home: "/home/jane/", Shell: "/usr/bin/bash"}, "/home/jane/.bashrc", rcblock.POSIX, true},
		{"zsh", rcblock.Env{Home: "/home/jane", Shell: "/bin/zsh"}, "/home/jane/.zshrc", rcblock.POSIX, true},
		{"zsh in ZDOTDIR", rcblock.Env{Home: "/home/jane", Shell: "/bin/zsh", ZDotDir: "/home/jane/.config/zsh"}, "/home/jane/.config/zsh/.zshrc", rcblock.POSIX, true},
		{"zsh relative ZDOTDIR", rcblock.Env{Home: "/home/jane", Shell: "/bin/zsh", ZDotDir: "zsh"}, "/home/jane/.zshrc", rcblock.POSIX, true},
		{"fish", rcblock.Env{Home: "/home/jane", Shell: "/usr/bin/fish"}, "/home/jane/.config/fish/config.fish", rcblock.Fish, true},
		{"fish in XDG", rcblock.Env{Home: "/home/jane", Shell: "/usr/bin/fish", XDGConfigHome: "/xdg"}, "/xdg/fish/config.fish", rcblock.Fish, true},
		{"unknown shell", rcblock.Env{Home: "/home/jane", Shell: "/bin/tcsh"}, "", rcblock.POSIX, false},
		{"relative home", rcblock.Env{Home: "home/jane", Shell: "/bin/bash"}, "", rcblock.POSIX, false},
		{"no home", rcblock.Env{Shell: "/bin/bash"}, "", rcblock.POSIX, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			file, syn, ok := rcblock.Locate(tt.env)
			if file != tt.wantFile || syn != tt.wantSyn || ok != tt.wantOK {
				t.Errorf("Locate() = %q, %v, %v; want %q, %v, %v", file, syn, ok, tt.wantFile, tt.wantSyn, tt.wantOK)
			}
		})
	}
}

func TestParse(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		content   string
		syn       rcblock.Syntax
		want      map[string]string
		skipped   []int
		comments  []int
		wantNotes []string
	}{
		{name: "no block", content: "export A='b'\n", want: nil},
		{
			name: "bash",
			content: "echo hi\n  # >>> valise >>>\r\n" + rcblock.Comment + "\nexport EDITOR='nvim'\r\n# mine\n\n" +
				"export MSG='it'\\''s'\nexport BAD=x\nexport EDITOR='vi'\n  # <<< valise <<<  \nexport AFTER='x'\n",
			want:      map[string]string{"EDITOR": "vi", "MSG": "it's"},
			skipped:   []int{6},
			comments:  []int{3},
			wantNotes: []string{"line 6 of the valise block not understood; skipped"},
		},
		{
			name:      "fish",
			content:   "# >>> valise >>>\nset -gx EDITOR 'hx'\nset -gx MSG 'a\\'b'\nexport X='y'\n# <<< valise <<<\n",
			syn:       rcblock.Fish,
			want:      map[string]string{"EDITOR": "hx", "MSG": "a'b"},
			skipped:   []int{3},
			wantNotes: []string{"line 3 of the valise block not understood; skipped"},
		},
		{
			name:      "unterminated",
			content:   "# >>> valise >>>\nexport A='b'\n",
			wantNotes: []string{"the valise block has no end line (# <<< valise <<<); not read"},
		},
		{
			name:      "two blocks",
			content:   "# >>> valise >>>\nexport A='1'\n# <<< valise <<<\n# >>> valise >>>\nexport A='2'\n# <<< valise <<<\n",
			want:      map[string]string{"A": "1"},
			wantNotes: []string{"more than one valise block; only the first is read"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b, notes := rcblock.Parse(tt.content, tt.syn)
			if !maps.Equal(b.Vars, tt.want) || (b.Vars == nil) != (tt.want == nil) {
				t.Errorf("Vars = %v, want %v", b.Vars, tt.want)
			}
			if !slices.Equal(b.Skipped, tt.skipped) || !slices.Equal(b.Comments, tt.comments) {
				t.Errorf("Skipped, Comments = %v, %v; want %v, %v", b.Skipped, b.Comments, tt.skipped, tt.comments)
			}
			if !slices.Equal(notes, tt.wantNotes) {
				t.Errorf("notes = %q, want %q", notes, tt.wantNotes)
			}
		})
	}
}

func TestRender(t *testing.T) {
	t.Parallel()
	vars := []rcblock.Var{
		{Name: "TAB", Value: "a\tb"},
		{Name: "EDITOR", Value: "code --wait"},
		{Name: "MSG", Value: `it's \ $(rm -rf ~) "x"`},
	}
	bash, err := rcblock.Render(vars, rcblock.POSIX)
	if err != nil {
		t.Fatal(err)
	}
	wantBash := "# >>> valise >>>\n" + rcblock.Comment + "\n" +
		"export EDITOR='code --wait'\n" +
		"export MSG='it'\\''s \\ $(rm -rf ~) \"x\"'\n" +
		"export TAB='a\tb'\n" +
		"# <<< valise <<<\n"
	if bash != wantBash {
		t.Errorf("bash block:\n%s\nwant:\n%s", bash, wantBash)
	}
	fish, err := rcblock.Render(vars, rcblock.Fish)
	if err != nil {
		t.Fatal(err)
	}
	wantFish := "# >>> valise >>>\n" + rcblock.Comment + "\n" +
		"set -gx EDITOR 'code --wait'\n" +
		"set -gx MSG 'it\\'s \\\\ $(rm -rf ~) \"x\"'\n" +
		"set -gx TAB 'a\tb'\n" +
		"# <<< valise <<<\n"
	if fish != wantFish {
		t.Errorf("fish block:\n%s\nwant:\n%s", fish, wantFish)
	}
	// Each block reads back as written.
	for syn, block := range map[rcblock.Syntax]string{rcblock.POSIX: bash, rcblock.Fish: fish} {
		b, notes := rcblock.Parse(block, syn)
		if len(notes) != 0 || len(b.Comments) != 0 || len(b.Vars) != len(vars) {
			t.Errorf("Parse(Render()) = %+v, %q", b, notes)
		}
	}
}

func TestRenderErrors(t *testing.T) {
	t.Parallel()
	const value = "visible\x00part"
	_, err := rcblock.Render([]rcblock.Var{{Name: "TOKEN", Value: value}}, rcblock.POSIX)
	if !errors.Is(err, shellquote.ErrNUL) || !strings.HasPrefix(err.Error(), "env_vars.TOKEN: ") || strings.Contains(err.Error(), "visible") {
		t.Errorf("Render() error = %v, want env_vars.TOKEN and ErrNUL without the value", err)
	}
	if _, err := rcblock.Render([]rcblock.Var{{Name: "lower", Value: "x"}}, rcblock.Fish); !errors.Is(err, rcblock.ErrInvalidName) {
		t.Errorf("Render() error = %v, want ErrInvalidName", err)
	}
	if _, err := rcblock.Render([]rcblock.Var{{Name: "A", Value: "1"}, {Name: "A", Value: "2"}}, rcblock.POSIX); err == nil {
		t.Error("Render() of a name set twice: no error")
	}
}

func TestSplice(t *testing.T) {
	t.Parallel()
	const block = "# >>> valise >>>\nexport A='1'\n# <<< valise <<<\n"
	tests := []struct {
		name         string
		content      string
		want         string
		wantReplaced bool
		wantErr      error
	}{
		{name: "empty", content: "", want: block},
		{name: "no trailing newline", content: "alias ll='ls -l'", want: "alias ll='ls -l'\n" + block},
		{name: "append", content: "alias ll='ls -l'\n", want: "alias ll='ls -l'\n" + block},
		{
			name:         "replace in the middle, CRLF outside kept",
			content:      "a\r\n# >>> valise >>>\r\nexport OLD='x'\r\n# <<< valise <<<\r\nb\r\n",
			want:         "a\r\n" + block + "b\r\n",
			wantReplaced: true,
		},
		{
			name:         "indented markers",
			content:      "a\n  # >>> valise >>>\n\texport OLD='x'\n\t# <<< valise <<<  \nb",
			want:         "a\n" + block + "b",
			wantReplaced: true,
		},
		{
			name:         "end line at the end of the file without newline",
			content:      "a\n# >>> valise >>>\n# <<< valise <<<",
			want:         "a\n" + block,
			wantReplaced: true,
		},
		{
			name:    "two blocks",
			content: block + "x\n" + block,
			wantErr: rcblock.ErrManyBlocks,
		},
		{
			name:    "nested start",
			content: "# >>> valise >>>\n# >>> valise >>>\n# <<< valise <<<\n",
			wantErr: rcblock.ErrManyBlocks,
		},
		{name: "unterminated", content: "a\n# >>> valise >>>\nexport A='1'\n", wantErr: rcblock.ErrUnterminated},
		{name: "stray end", content: "# <<< valise <<<\n", wantErr: rcblock.ErrStrayEnd},
		{name: "end after the block", content: block + "# <<< valise <<<\n", wantErr: rcblock.ErrStrayEnd},
		{name: "markers inside a line are not markers", content: "echo '# >>> valise >>>'\n", want: "echo '# >>> valise >>>'\n" + block},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out, replaced, err := rcblock.Splice([]byte(tt.content), block)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Splice() error = %v, want %v", err, tt.wantErr)
			}
			if string(out) != tt.want || replaced != tt.wantReplaced {
				t.Errorf("Splice() = %q, %v; want %q, %v", out, replaced, tt.want, tt.wantReplaced)
			}
			if err != nil {
				return
			}
			// Splicing the same block again changes nothing.
			again, replaced, err := rcblock.Splice(out, block)
			if err != nil || !replaced || string(again) != string(out) {
				t.Errorf("second Splice() = %q, %v, %v; want %q, true, nil", again, replaced, err, out)
			}
		})
	}
}

// FuzzRoundTrip checks that any value Render writes reads back unchanged,
// in both syntaxes, and that splicing the block twice is idempotent.
func FuzzRoundTrip(f *testing.F) {
	for _, s := range []string{"", "plain", "it's", `a\b`, "$(x) `y` ${z}", "a\tb", "\\'", "é ü"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, value string) {
		if strings.ContainsAny(value, "\x00\n\r") {
			t.Skip("values never hold NUL or line breaks")
		}
		for _, syn := range []rcblock.Syntax{rcblock.POSIX, rcblock.Fish} {
			block, err := rcblock.Render([]rcblock.Var{{Name: "V", Value: value}}, syn)
			if err != nil {
				t.Fatalf("Render() error = %v", err)
			}
			file := []byte("head\n")
			once, _, err := rcblock.Splice(file, block)
			if err != nil {
				t.Fatal(err)
			}
			twice, _, err := rcblock.Splice(once, block)
			if err != nil || string(twice) != string(once) {
				t.Fatalf("second Splice() = %q, %v; want %q", twice, err, once)
			}
			b, _ := rcblock.Parse(string(once), syn)
			if got, ok := b.Vars["V"]; !ok || got != value {
				t.Fatalf("Parse(Render(%q)) = %q, %v", value, got, ok)
			}
		}
	})
}

func TestRenderWithActivation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		syn        rcblock.Syntax
		activation string
		vars       []rcblock.Var
		want       string
	}{
		{
			name: "bash after the variables", syn: rcblock.POSIX,
			activation: `eval "$('/usr/bin/mise' activate bash)"`,
			vars:       []rcblock.Var{{Name: "PATH", Value: "/x"}},
			want: rcblock.Start + "\n" + rcblock.Comment + "\nexport PATH='/x'\n" +
				`eval "$('/usr/bin/mise' activate bash)"` + "\n" + rcblock.End + "\n",
		},
		{
			name: "zsh alone", syn: rcblock.POSIX,
			activation: `eval "$('/usr/bin/mise' activate zsh)"`,
			want:       rcblock.Start + "\n" + rcblock.Comment + "\n" + `eval "$('/usr/bin/mise' activate zsh)"` + "\n" + rcblock.End + "\n",
		},
		{
			name: "fish", syn: rcblock.Fish,
			activation: `'/opt/homebrew/bin/mise' activate fish | source`,
			vars:       []rcblock.Var{{Name: "EDITOR", Value: "vi"}},
			want: rcblock.Start + "\n" + rcblock.Comment + "\nset -gx EDITOR 'vi'\n" +
				`'/opt/homebrew/bin/mise' activate fish | source` + "\n" + rcblock.End + "\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := rcblock.RenderWith(tt.vars, tt.activation, tt.syn)
			if err != nil || got != tt.want {
				t.Fatalf("RenderWith() = %q, %v; want %q", got, err, tt.want)
			}
			block, notes := rcblock.Parse("echo before\n"+got, tt.syn)
			if len(notes) > 0 || len(block.Skipped) > 0 || block.MisePath == "" {
				t.Errorf("Parse() = %+v, %q; want the mise path and nothing skipped", block, notes)
			}
			if len(block.Vars) != len(tt.vars) {
				t.Errorf("Parse() vars = %v, want %v", block.Vars, tt.vars)
			}
		})
	}
}

func TestRenderWithBadActivation(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		syn  rcblock.Syntax
		line string
	}{
		{rcblock.POSIX, `'/usr/bin/mise' activate fish | source`},
		{rcblock.Fish, `eval "$('/usr/bin/mise' activate bash)"`},
		{rcblock.POSIX, `eval "$(/usr/bin/mise activate bash)"`},
		{rcblock.POSIX, `eval "$('/usr/bin/mise' activate bash)"; rm -rf ~`},
		{rcblock.POSIX, "export A='b'"},
	} {
		if got, err := rcblock.RenderWith(nil, tt.line, tt.syn); !errors.Is(err, rcblock.ErrInvalidActivation) {
			t.Errorf("RenderWith(%q) = %q, %v; want ErrInvalidActivation", tt.line, got, err)
		}
	}
}

func TestParseActivationStrict(t *testing.T) {
	t.Parallel()
	block := rcblock.Start + "\n" +
		`eval "$(/usr/bin/mise activate bash)"` + "\n" + // unquoted path: not what valise writes
		`eval "$('/usr/bin/mise' activate bash)" # x` + "\n" +
		`'/usr/bin/mise' activate fish | source` + "\n" + // fish line in a POSIX file
		rcblock.End + "\n"
	got, _ := rcblock.Parse(block, rcblock.POSIX)
	if got.MisePath != "" || !slices.Equal(got.Skipped, []int{1, 2, 3}) {
		t.Errorf("Parse() = %+v; want no mise path and lines 1-3 skipped", got)
	}
	zsh := rcblock.Start + "\n" + `eval "$('/usr/local/bin/mise' activate zsh)"` + "\n" + rcblock.End + "\n"
	if got, _ := rcblock.Parse(zsh, rcblock.POSIX); got.MisePath != "/usr/local/bin/mise" {
		t.Errorf("Parse(zsh) MisePath = %q", got.MisePath)
	}
}

func TestActivationOutside(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		content string
		line    int
		ok      bool
	}{
		{"none", "export A=b\n", 0, false},
		{"bash", "export A=b\neval \"$(~/.local/bin/mise activate bash)\"\n", 2, true},
		{"quoted", "\neval \"$(\"$HOME/.local/bin/mise\" activate zsh)\"\n", 2, true},
		{"fish", "mise activate fish | source\n", 1, true},
		{"comment", "# eval \"$(mise activate bash)\"\n", 0, false},
		{"inside the block only", rcblock.Start + "\neval \"$('/usr/bin/mise' activate bash)\"\n" + rcblock.End + "\n", 0, false},
		{"after the block", rcblock.Start + "\n" + rcblock.End + "\r\nmise activate bash\n", 3, true},
		{"other program", "promise activate\nmise-activate x\n", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if line, ok := rcblock.ActivationOutside([]byte(tt.content)); line != tt.line || ok != tt.ok {
				t.Errorf("ActivationOutside() = %d, %v; want %d, %v", line, ok, tt.line, tt.ok)
			}
		})
	}
}
