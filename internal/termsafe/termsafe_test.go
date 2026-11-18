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
