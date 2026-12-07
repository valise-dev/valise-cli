package gitconfig

import (
	"errors"
	"strings"
	"testing"
)

func TestParseGet(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		data     string
		section  string
		sub      string
		key      string
		want     string
		found    bool
		includes bool
	}{
		{name: "plain", data: "[user]\n\tname = Jane Doe\n", section: "user", key: "name", want: "Jane Doe", found: true},
		{name: "names without case", data: "[User]\nNAME = Jane\n", section: "user", key: "Name", want: "Jane", found: true},
		{name: "last wins", data: "[user]\nname = A\n[user]\nname = B\n", section: "user", key: "name", want: "B", found: true},
		{name: "missing", data: "[user]\nemail = a@b\n", section: "user", key: "name"},
		{name: "empty file", data: "", section: "user", key: "name"},
		{name: "comments", data: "# top\n; other\n[user] # here\nname = Jane # trailing\n", section: "user", key: "name", want: "Jane", found: true},
		{name: "semicolon comment", data: "[user]\nname = Jane;x\n", section: "user", key: "name", want: "Jane", found: true},
		{name: "quoted keeps comment chars", data: "[user]\nname = \"Jane # ; Doe\"\n", section: "user", key: "name", want: "Jane # ; Doe", found: true},
		{name: "quoted keeps spaces", data: "[user]\nname = \"  Jane  \"  \n", section: "user", key: "name", want: "  Jane  ", found: true},
		{name: "inner spaces kept", data: "[user]\nname =   Jane  Q   Doe   \n", section: "user", key: "name", want: "Jane  Q   Doe", found: true},
		{name: "escapes", data: `[user]` + "\n" + `name = "a\"b\\c\td"` + "\n", section: "user", key: "name", want: "a\"b\\c\td", found: true},
		{name: "newline escape", data: "[user]\nname = a\\nb\n", section: "user", key: "name", want: "a\nb", found: true},
		{name: "continuation", data: "[user]\nname = Jane \\\n  Doe\n", section: "user", key: "name", want: "Jane   Doe", found: true},
		{name: "crlf", data: "[user]\r\nname = Jane\r\n", section: "user", key: "name", want: "Jane", found: true},
		{name: "bom", data: "\xef\xbb\xbf[user]\nname = Jane\n", section: "user", key: "name", want: "Jane", found: true},
		{name: "key on header line", data: "[user] name = Jane\n", section: "user", key: "name", want: "Jane", found: true},
		{name: "empty value", data: "[user]\nname =\n", section: "user", key: "name", want: "", found: true},
		{name: "implicit skipped", data: "[user]\nname\n", section: "user", key: "name"},
		{name: "subsection", data: "[remote \"origin\"]\nurl = https://example.com/a.git\n", section: "remote", sub: "origin", key: "url", want: "https://example.com/a.git", found: true},
		{name: "subsection case kept", data: "[remote \"Origin\"]\nurl = x\n", section: "remote", sub: "origin", key: "url"},
		{name: "subsection escape", data: "[remote \"a\\\"b\"]\nurl = x\n", section: "remote", sub: "a\"b", key: "url", want: "x", found: true},
		{name: "old subsection", data: "[remote.Origin]\nurl = x\n", section: "remote", sub: "origin", key: "url", want: "x", found: true},
		{name: "subsection ignored for plain get", data: "[user \"work\"]\nname = W\n", section: "user", key: "name"},
		{name: "init", data: "[init]\n\tdefaultBranch = main\n", section: "init", key: "defaultbranch", want: "main", found: true},
		{name: "include", data: "[include]\npath = ~/.gitconfig.local\n[user]\nname = J\n", section: "user", key: "name", want: "J", found: true, includes: true},
		{name: "includeIf", data: "[includeIf \"gitdir:~/work/\"]\npath = w\n", section: "user", key: "name", includes: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := Parse([]byte(tt.data))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			got, found := cfg.Get(tt.section, tt.sub, tt.key)
			if got != tt.want || found != tt.found {
				t.Errorf("Get = %q, %v; want %q, %v", got, found, tt.want, tt.found)
			}
			if cfg.Includes != tt.includes {
				t.Errorf("Includes = %v, want %v", cfg.Includes, tt.includes)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		data string
		line int
	}{
		{name: "outside section", data: "name = x\n", line: 1},
		{name: "unclosed header", data: "[user\nname = x\n", line: 1},
		{name: "empty header", data: "[]\n", line: 1},
		{name: "unquoted subsection", data: "[remote origin]\n", line: 1},
		{name: "unclosed subsection", data: "[remote \"origin]\n", line: 1},
		{name: "unclosed quote", data: "[user]\nname = \"Jane\n", line: 2},
		{name: "unclosed quote at end", data: "[user]\nname = \"Jane", line: 2},
		{name: "bad escape", data: "[user]\n\nname = a\\qb\n", line: 3},
		{name: "backslash at end", data: "[user]\nname = a\\", line: 2},
		{name: "missing equals", data: "[user]\nname Jane\n", line: 2},
		{name: "bad character", data: "[user]\n=x\n", line: 2},
		{name: "line after continuation", data: "[user]\nname = a\\\nb\n%\n", line: 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := Parse([]byte(tt.data))
			var syntax *SyntaxError
			if !errors.As(err, &syntax) {
				t.Fatalf("Parse error = %v, want a SyntaxError", err)
			}
			if syntax.Line != tt.line {
				t.Errorf("line = %d, want %d (%v)", syntax.Line, tt.line, err)
			}
		})
	}
}

func TestParseLimits(t *testing.T) {
	t.Parallel()
	if _, err := Parse([]byte(strings.Repeat("#", MaxSize+1))); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Parse of a large file = %v, want ErrTooLarge", err)
	}
	if _, err := Parse([]byte("[user]\nname = a\x00b\n")); err == nil {
		t.Error("Parse of a file with NUL bytes succeeded")
	}
}
