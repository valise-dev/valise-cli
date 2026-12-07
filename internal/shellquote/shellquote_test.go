package shellquote

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// payloads are values a shell would expand, split or use to break out of
// the quotes if they were not quoted properly, with the expected word for
// each shell.
var payloads = []struct {
	name  string
	in    string
	posix string
	fish  string
}{
	{"plain", "vim", `'vim'`, `'vim'`},
	{"empty", "", `''`, `''`},
	{"spaces", "code --wait", `'code --wait'`, `'code --wait'`},
	{"tab", "a\tb", "'a\tb'", "'a\tb'"},
	{"command substitution", "$(id)", `'$(id)'`, `'$(id)'`},
	{"fish command substitution", "(id)", `'(id)'`, `'(id)'`},
	{"backticks", "`id`", "'`id`'", "'`id`'"},
	{"variable", "$HOME/bin", `'$HOME/bin'`, `'$HOME/bin'`},
	{"double quote", `say "hi"`, `'say "hi"'`, `'say "hi"'`},
	{"backslashes", `C:\dir\`, `'C:\dir\'`, `'C:\\dir\\'`},
	{"trailing backslash", `x\`, `'x\'`, `'x\\'`},
	{"single quote", "it's", `'it'\''s'`, `'it\'s'`},
	{"only a single quote", "'", `''\'''`, `'\''`},
	{"escaped quote", `\'`, `'\'\'''`, `'\\\''`},
	{"breakout attempt", "'; id; echo '", `''\''; id; echo '\'''`, `'\'; id; echo \''`},
	{"separators", "; id; echo ", `'; id; echo '`, `'; id; echo '`},
	{"glob, braces and redirections", "*{a,b} ~ & id | id > /tmp/x", `'*{a,b} ~ & id | id > /tmp/x'`, `'*{a,b} ~ & id | id > /tmp/x'`},
}

func TestQuote(t *testing.T) {
	for _, tt := range payloads {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := Quote(tt.in); err != nil || got != tt.posix {
				t.Errorf("Quote(%q) = %q, %v; want %q", tt.in, got, err, tt.posix)
			}
			if got, err := QuoteFish(tt.in); err != nil || got != tt.fish {
				t.Errorf("QuoteFish(%q) = %q, %v; want %q", tt.in, got, err, tt.fish)
			}
		})
	}
}

func TestQuoteRejectsNUL(t *testing.T) {
	for name, quote := range map[string]func(string) (string, error){"Quote": Quote, "QuoteFish": QuoteFish} {
		if got, err := quote("a\x00b"); !errors.Is(err, ErrNUL) || got != "" {
			t.Errorf("%s(NUL) = %q, %v; want ErrNUL", name, got, err)
		}
	}
}

// TestQuoteRoundTrip checks with a real POSIX sh that every quoted word is
// read back as the original value, without expansion or command execution.
func TestQuoteRoundTrip(t *testing.T) {
	roundTrip(t, "sh", func(ctx context.Context) *exec.Cmd { return exec.CommandContext(ctx, "sh", "-s") }, Quote)
}

// TestQuoteFishRoundTrip is TestQuoteRoundTrip for fish.
func TestQuoteFishRoundTrip(t *testing.T) {
	roundTrip(t, "fish", func(ctx context.Context) *exec.Cmd { return exec.CommandContext(ctx, "fish", "--no-config") }, QuoteFish)
}

// roundTrip runs printf with each quoted payload in the shell started by
// newShell and compares the output with the payload. The script goes
// through stdin so that the command line stays constant; printf prints its
// argument without interpreting it.
func roundTrip(t *testing.T, shell string, newShell func(context.Context) *exec.Cmd, quote func(string) (string, error)) {
	t.Helper()
	if _, err := exec.LookPath(shell); err != nil {
		t.Skipf("no %s on PATH", shell)
	}
	for _, tt := range payloads {
		t.Run(tt.name, func(t *testing.T) {
			word, err := quote(tt.in)
			if err != nil {
				t.Fatal(err)
			}
			cmd := newShell(t.Context())
			cmd.Stdin = strings.NewReader("printf '%s' " + word + "\n")
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("%s: %v; stderr: %s", shell, err, stderr.String())
			}
			if got := stdout.String(); got != tt.in {
				t.Errorf("%s read %q, want %q", shell, got, tt.in)
			}
		})
	}
}

func TestUnquoteRoundTrip(t *testing.T) {
	t.Parallel()
	extra := []string{"'", "''", `\'`, `'\''`, "a'b'c", `\\`, "é ñ 日本", "${secret:X}", "{{ user.home }}"}
	values := extra
	for _, p := range payloads {
		values = append(values, p.in)
	}
	for _, v := range values {
		w, err := Quote(v)
		if err != nil {
			continue
		}
		if got, err := Unquote(w); err != nil || got != v {
			t.Errorf("Unquote(Quote(%q)) = %q, %v; want %q", v, got, err, v)
		}
		fw, err := QuoteFish(v)
		if err != nil {
			t.Fatalf("QuoteFish(%q): %v", v, err)
		}
		if got, err := UnquoteFish(fw); err != nil || got != v {
			t.Errorf("UnquoteFish(QuoteFish(%q)) = %q, %v; want %q", v, got, err, v)
		}
	}
}

func TestUnquoteRejects(t *testing.T) {
	t.Parallel()
	posix := []string{"", "'", "vim", `"vim"`, "'vim", "vim'", "'a'b'", `'a\'b'`, "'a'\\''", "'a\x00'", "'a' 'b'", `$'a'`}
	for _, w := range posix {
		if got, err := Unquote(w); !errors.Is(err, ErrNotQuoted) {
			t.Errorf("Unquote(%q) = %q, %v; want ErrNotQuoted", w, got, err)
		}
	}
	fish := []string{"", "'", "vim", `"vim"`, "'a'b'", `'a\b'`, `'a\'`, `'\'`, "'a\x00'", "'a' 'b'"}
	for _, w := range fish {
		if got, err := UnquoteFish(w); !errors.Is(err, ErrNotQuoted) {
			t.Errorf("UnquoteFish(%q) = %q, %v; want ErrNotQuoted", w, got, err)
		}
	}
}

// FuzzUnquote checks that every word Unquote and UnquoteFish accept is
// exactly what Quote and QuoteFish write for the value returned.
func FuzzUnquote(f *testing.F) {
	for _, s := range []string{"'vim'", `''\'''`, `'\\'`, `'a\'b'`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, w string) {
		if v, err := Unquote(w); err == nil {
			if back, _ := Quote(v); back != w {
				t.Errorf("Quote(Unquote(%q)) = %q", w, back)
			}
		}
		if v, err := UnquoteFish(w); err == nil {
			if back, _ := QuoteFish(v); back != w {
				t.Errorf("QuoteFish(UnquoteFish(%q)) = %q", w, back)
			}
		}
	})
}
