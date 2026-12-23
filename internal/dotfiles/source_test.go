package dotfiles_test

import (
	"strings"
	"testing"
	"unicode"

	"github.com/valise-dev/valise-cli/internal/dotfiles"
)

func TestClassify(t *testing.T) {
	t.Parallel()
	tests := []struct {
		source  string
		want    dotfiles.Kind
		wantErr bool
	}{
		{"dotfiles", dotfiles.Relative, false},
		{"./dotfiles", dotfiles.Relative, false},
		{"../shared/dotfiles", dotfiles.Relative, false},
		{"my dotfiles", dotfiles.Relative, false},
		{"/srv/dotfiles", dotfiles.Absolute, false},
		{"~", dotfiles.Home, false},
		{"~/.dotfiles", dotfiles.Home, false},
		{"https://example.com/jane/dotfiles.git", dotfiles.HTTPS, false},
		{"https://example.com:8443/jane/dotfiles", dotfiles.HTTPS, false},
		{"git@example.com:jane/dotfiles.git", dotfiles.SSH, false},
		{"", 0, true},
		{"  ", 0, true},
		{"-u", 0, true},
		{" --upload-pack=x", 0, true},
		{" ~/dotfiles", 0, true},
		{"/srv/dotfiles ", 0, true},
		{"dotfiles\u00a0", 0, true},
		{"ext::sh -c x", 0, true},
		{"http://example.com/d.git", 0, true},
		{"file:///srv/dotfiles", 0, true},
		{"ssh://git@example.com/d.git", 0, true},
		{"https://", 0, true},
		{"https:///d.git", 0, true},
		{"https://example.com/a b", 0, true},
		{"https://example.com/a\tb", 0, true},
		{"git@", 0, true},
		{"git@example.com", 0, true},
		{"git@example.com:", 0, true},
		{"git@:jane/d.git", 0, true},
		{"git@example.com/jane:d.git", 0, true},
		{"git@example.com:a b", 0, true},
		{"~jane/dotfiles", 0, true},
		{"{{ user.home }}/dotfiles", 0, true},
		{"${secret:TOKEN}", 0, true},
		{"dot\nfiles", 0, true},
		{"dot\u202efiles", 0, true},
	}
	for _, tt := range tests {
		got, err := dotfiles.Classify(tt.source)
		if got != tt.want || (err != nil) != tt.wantErr {
			t.Errorf("Classify(%q) = %v, %v; want %v, error %v", tt.source, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestKindString(t *testing.T) {
	t.Parallel()
	for k, want := range map[dotfiles.Kind]string{
		dotfiles.Relative: "relative path", dotfiles.Absolute: "absolute path", dotfiles.Home: "home path",
		dotfiles.HTTPS: "https URL", dotfiles.SSH: "git@ address", dotfiles.Kind(0): "unknown",
	} {
		if got := k.String(); got != want {
			t.Errorf("Kind(%d).String() = %q, want %q", int(k), got, want)
		}
	}
}

// FuzzClassify checks that Classify never panics and that what it
// accepts keeps the invariants unpack relies on: no option-like or git
// transport source, no leading or trailing white space, no URL but https,
// no white space in a URL or an address.
func FuzzClassify(f *testing.F) {
	for _, seed := range []string{
		"dotfiles", "/srv/d", "~", "~/d", "https://example.com/d.git", "git@example.com:d.git", "-x", "ext::sh",
		"http://x", "https://", "git@x", "~u/d", "https://a b", "git@h:a b", " https://x", "{{ os }}",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		kind, err := dotfiles.Classify(s)
		if err != nil {
			if kind != 0 {
				t.Errorf("Classify(%q) = %v with error %v", s, kind, err)
			}
			return
		}
		trimmed := strings.TrimSpace(s)
		if trimmed == "" || strings.HasPrefix(trimmed, "-") || strings.Contains(s, "::") {
			t.Errorf("Classify(%q) accepted an empty, option-like or transport source", s)
		}
		if trimmed != s {
			t.Errorf("Classify(%q) accepted leading or trailing white space", s)
		}
		switch kind {
		case dotfiles.HTTPS, dotfiles.SSH:
			if strings.ContainsFunc(s, unicode.IsSpace) {
				t.Errorf("Classify(%q) = %v with white space", s, kind)
			}
		case dotfiles.Absolute, dotfiles.Home, dotfiles.Relative:
			if strings.Contains(s, "://") {
				t.Errorf("Classify(%q) = %v for a URL", s, kind)
			}
		default:
			t.Errorf("Classify(%q) = unknown kind %d", s, kind)
		}
		if kind == dotfiles.HTTPS && !strings.HasPrefix(s, "https://") {
			t.Errorf("Classify(%q) = https without the scheme", s)
		}
	})
}
