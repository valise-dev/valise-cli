package termsafe

import "testing"

func TestString(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain path", "valise.toml", "valise.toml"},
		{"absolute path with spaces", "/home/me/my files/valise.toml", "/home/me/my files/valise.toml"},
		{"non-ASCII letters", "/home/ñandú/valise.toml", "/home/ñandú/valise.toml"},
		{"empty", "", ""},
		{"escape sequence", "x\x1b[2Jy.toml", `"x\x1b[2Jy.toml"`},
		{"line break", "a\nb", `"a\nb"`},
		{"tab", "a\tb", `"a\tb"`},
		{"C1 control", "a\u009bb", `"a\u009bb"`},
		{"bidi override", "a\u202eb", `"a\u202eb"`},
		{"invalid UTF-8", "a\xffb", `"a\xffb"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := String(tt.in); got != tt.want {
				t.Errorf("String(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestEscape(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain message", `tools.node: invalid version "22.x"`, `tools.node: invalid version "22.x"`},
		{"quoted escapes stay as they are", `tools."a\x1bb": bad`, `tools."a\x1bb": bad`},
		{"non-ASCII letters", "año ñandú", "año ñandú"},
		{"empty", "", ""},
		{"escape sequence", "key a\x1b[2Jb is already defined", `key a\x1b[2Jb is already defined`},
		{"line break and tab", "a\nb\tc", `a\nb\tc`},
		{"NUL and DEL", "a\x00b\x7f", `a\x00b\x7f`},
		{"C1 control", "a" + string(rune(0x9b)) + "b", `a\u009bb`},
		{"bidi override", "a" + string(rune(0x202e)) + "b", `a\u202eb`},
		{"tag character", "a" + string(rune(0xe0041)), `a\U000e0041`},
		{"invalid UTF-8", "a\xff\xfeb", `a\xff\xfeb`},
		{"replacement character is printable", "a" + string(rune(0xfffd)), "a" + string(rune(0xfffd))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Escape(tt.in); got != tt.want {
				t.Errorf("Escape(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
