package gitconfig

import (
	"errors"
	"strings"
	"testing"
)

func TestOffsets(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		data     string
		entries  []string // the bytes from Start to End of each entry
		lines    []int
		sections []string // the bytes from HeaderStart to End of each section
	}{
		{
			name:     "plain",
			data:     "# top\n[user]\n\tname = J\n\temail = j@x # c\n\n[core]\n  editor\n",
			entries:  []string{"name = J\n", "email = j@x # c\n", "editor\n"},
			lines:    []int{3, 4, 7},
			sections: []string{"[user]\n\tname = J\n\temail = j@x # c\n\n", "[core]\n  editor\n"},
		},
		{
			name:     "bom and crlf",
			data:     "\xef\xbb\xbf[user]\r\nname = J\r\n",
			entries:  []string{"name = J\r\n"},
			lines:    []int{2},
			sections: []string{"[user]\r\nname = J\r\n"},
		},
		{
			name:     "continuation and no final newline",
			data:     "[user]\nname = a \\\n  b\n[x]  [y] k = v",
			entries:  []string{"name = a \\\n  b\n", "k = v"},
			lines:    []int{2, 4},
			sections: []string{"[user]\nname = a \\\n  b\n", "[x]  ", "[y] k = v"},
		},
		{
			name:     "indented header and key on header line",
			data:     "[a] k = 1\n  [b]\n",
			entries:  []string{"k = 1\n"},
			lines:    []int{1},
			sections: []string{"[a] k = 1\n", "[b]\n"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := Parse([]byte(tt.data))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if len(cfg.Entries) != len(tt.entries) {
				t.Fatalf("%d entries, want %d", len(cfg.Entries), len(tt.entries))
			}
			for i, e := range cfg.Entries {
				if got := tt.data[e.Start:e.End]; got != tt.entries[i] || e.Line != tt.lines[i] {
					t.Errorf("entry %d = %q at line %d, want %q at line %d", i, got, e.Line, tt.entries[i], tt.lines[i])
				}
			}
			if len(cfg.Sections) != len(tt.sections) {
				t.Fatalf("%d sections, want %d", len(cfg.Sections), len(tt.sections))
			}
			for i, s := range cfg.Sections {
				if got := tt.data[s.HeaderStart:s.End]; got != tt.sections[i] {
					t.Errorf("section %d = %q, want %q", i, got, tt.sections[i])
				}
				if tt.data[s.HeaderStart] != '[' || tt.data[s.HeaderEnd-1] != ']' {
					t.Errorf("section %d header = %q", i, tt.data[s.HeaderStart:s.HeaderEnd])
				}
			}
		})
	}
}

func TestSet(t *testing.T) {
	t.Parallel()
	name := Edit{Section: "user", Key: "name", Value: "Jane Doe"}
	email := Edit{Section: "user", Key: "email", Value: "jane@example.com"}
	branch := Edit{Section: "init", Key: "defaultBranch", Value: "main"}
	tests := []struct {
		name  string
		data  string
		edits []Edit
		want  string
	}{
		{name: "empty file", data: "", edits: []Edit{name, email, branch},
			want: "[user]\n\tname = Jane Doe\n\temail = jane@example.com\n[init]\n\tdefaultBranch = main\n"},
		{name: "replace keeps indentation and key spelling", data: "# mine\n[User]\n    Name=Old # was\n[core]\n\teditor = vim\n",
			edits: []Edit{name}, want: "# mine\n[User]\n    Name = Jane Doe\n[core]\n\teditor = vim\n"},
		{name: "unchanged value keeps the line", data: "[user]\n  name=Jane Doe # me\n", edits: []Edit{name},
			want: "[user]\n  name=Jane Doe # me\n"},
		{name: "implicit replaced", data: "[user]\n\tname\n", edits: []Edit{name}, want: "[user]\n\tname = Jane Doe\n"},
		{name: "insert after the last variable", data: "[user]\n\tname = Jane Doe\n\n# next\n[core]\n\teditor = vim\n",
			edits: []Edit{name, email}, want: "[user]\n\tname = Jane Doe\n\temail = jane@example.com\n\n# next\n[core]\n\teditor = vim\n"},
		{name: "insert into the last block", data: "[user]\n\tname = Jane Doe\n[core]\n\tx = 1\n[user]\n\tsigningkey = K\n[alias]\n",
			edits: []Edit{email}, want: "[user]\n\tname = Jane Doe\n[core]\n\tx = 1\n[user]\n\tsigningkey = K\n\temail = jane@example.com\n[alias]\n"},
		{name: "insert after an empty header with a comment", data: "[user] # me\n# c\n[core]\n",
			edits: []Edit{email}, want: "[user] # me\n\temail = jane@example.com\n# c\n[core]\n"},
		{name: "no trailing newline", data: "[user]\n\tname = Old", edits: []Edit{name, email, branch},
			want: "[user]\n\tname = Jane Doe\n\temail = jane@example.com\n[init]\n\tdefaultBranch = main\n"},
		{name: "header without newline", data: "[user]", edits: []Edit{name, email},
			want: "[user]\n\tname = Jane Doe\n\temail = jane@example.com\n"},
		{name: "new section after a file without newline", data: "[core]\n\tx = 1", edits: []Edit{branch},
			want: "[core]\n\tx = 1\n[init]\n\tdefaultBranch = main\n"},
		{name: "crlf kept", data: "[user]\r\n\tname = Old\r\n", edits: []Edit{name, email},
			want: "[user]\r\n\tname = Jane Doe\r\n\temail = jane@example.com\r\n"},
		{name: "crlf for a new section", data: "[core]\r\n\tx = 1\r\n", edits: []Edit{branch},
			want: "[core]\r\n\tx = 1\r\n[init]\r\n\tdefaultBranch = main\r\n"},
		{name: "subsection ignored", data: "[user \"work\"]\n\tname = W\n", edits: []Edit{name},
			want: "[user \"work\"]\n\tname = W\n[user]\n\tname = Jane Doe\n"},
		{name: "continuation replaced", data: "[user]\n\tname = a \\\n  b\n\temail = e\n", edits: []Edit{name},
			want: "[user]\n\tname = Jane Doe\n\temail = e\n"},
		{name: "bom kept", data: "\xef\xbb\xbf[user]\n\tname = Old\n", edits: []Edit{name},
			want: "\xef\xbb\xbf[user]\n\tname = Jane Doe\n"},
		{name: "quoted value", data: "[user]\n", edits: []Edit{{Section: "user", Key: "name", Value: `O"Brien #1; \x`}},
			want: "[user]\n\tname = \"O\\\"Brien #1; \\\\x\"\n"},
		{name: "include kept", data: "[include]\n\tpath = ~/.gitconfig.local\n", edits: []Edit{name},
			want: "[include]\n\tpath = ~/.gitconfig.local\n[user]\n\tname = Jane Doe\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := Set([]byte(tt.data), tt.edits)
			if err != nil {
				t.Fatalf("Set: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("Set =\n%q\nwant\n%q", got, tt.want)
			}
			again, err := Set(got, tt.edits)
			if err != nil || string(again) != string(got) {
				t.Errorf("Set again = %q, %v; want no change", again, err)
			}
		})
	}
}

func TestSetErrors(t *testing.T) {
	t.Parallel()
	name := Edit{Section: "user", Key: "name", Value: "secret-ish value"}
	tests := []struct {
		name     string
		data     string
		edits    []Edit
		multiple bool
	}{
		{name: "twice in a block", data: "[user]\n\tname = A\n\tname = B\n", edits: []Edit{name}, multiple: true},
		{name: "twice in two blocks", data: "[user]\n\tname = A\n[USER]\n\tNAME = B\n", edits: []Edit{name}, multiple: true},
		{name: "syntax error", data: "[user\n", edits: []Edit{name}},
		{name: "control character", data: "", edits: []Edit{{Section: "user", Key: "name", Value: "a\nb"}}},
		{name: "same edit twice", data: "", edits: []Edit{name, name}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := Set([]byte(tt.data), tt.edits)
			if err == nil {
				t.Fatal("Set succeeded")
			}
			if errors.Is(err, ErrMultiple) != tt.multiple {
				t.Errorf("Set error = %v, ErrMultiple %v", err, tt.multiple)
			}
			if strings.Contains(err.Error(), "secret-ish") {
				t.Errorf("the error shows the value: %v", err)
			}
		})
	}
}

func TestQuote(t *testing.T) {
	t.Parallel()
	tests := []struct{ in, want string }{
		{"Jane Doe", "Jane Doe"},
		{"jane@example.com", "jane@example.com"},
		{"", `""`},
		{" lead", `" lead"`},
		{"trail ", `"trail "`},
		{"a#b", `"a#b"`},
		{"a;b", `"a;b"`},
		{`say "hi"`, `"say \"hi\""`},
		{`back\slash`, `"back\\slash"`},
		{"Zoë", "Zoë"},
	}
	for _, tt := range tests {
		got, err := Quote(tt.in)
		if err != nil || got != tt.want {
			t.Errorf("Quote(%q) = %q, %v; want %q", tt.in, got, err, tt.want)
		}
		cfg, err := Parse([]byte("[user]\nname = " + got + "\n"))
		if v, _ := cfg.Get("user", "", "name"); err != nil || v != tt.in {
			t.Errorf("Quote(%q) reads back as %q, %v", tt.in, v, err)
		}
	}
	for _, bad := range []string{"a\nb", "a\tb", "a\x7fb", "a\u0085b"} {
		if _, err := Quote(bad); err == nil {
			t.Errorf("Quote(%q) succeeded", bad)
		}
	}
}
