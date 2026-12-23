package toolscan

import (
	"strings"
	"testing"

	"github.com/valise-dev/valise-cli/internal/manifest"
)

// FuzzParseNvmAlias checks that parseNvmAlias never panics, that a version
// it returns is valid for [mise] and that a codename or alias name it
// returns is safe to join to a path.
func FuzzParseNvmAlias(f *testing.F) {
	for _, seed := range []string{
		"22", "v22.11.0\n", "lts/*", "lts/iron", "lts/-1", "node", "stable", "system", "iojs", "default",
		"../x", "lts/../../etc", "a/b", "", " \n22", "99999999999", "v1.2.3.4", "\x00", "lts/",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, content string) {
		a := parseNvmAlias(content)
		switch a.kind {
		case aliasVersion:
			if err := manifest.CheckMiseVersion(a.value); err != nil {
				t.Errorf("parseNvmAlias(%q) version %q: %v", content, a.value, err)
			}
		case aliasCodename, aliasOther:
			if a.value == "" || strings.Contains(a.value, "/") || strings.HasPrefix(a.value, ".") {
				t.Errorf("parseNvmAlias(%q) name %q is not safe in a path", content, a.value)
			}
		case aliasInvalid:
			if a.value == "" {
				t.Errorf("parseNvmAlias(%q) is invalid without a reason", content)
			}
		}
	})
}

// FuzzToolVersions checks that every detection asdf makes of a
// .tool-versions file has a valid tool and version, or a problem.
func FuzzToolVersions(f *testing.F) {
	for _, seed := range []string{
		"nodejs 22.11.0 20\n", "golang 1.23.4 # c\n", "java temurin-21.0.5+11.0.LTS\n", "ruby system\n",
		"rust ref:abc\n", "Bad 1\n", "kubectl\n", "#only\n", "a b c d\r\n", "npm:prettier 3\n", "\x00 \x01\n",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, content string) {
		lines := parseToolVersions(content)
		for _, l := range lines {
			if l.Name == "" || l.Line < 1 {
				t.Fatalf("parseToolVersions(%q) returned %+v", content, l)
			}
			d := asdfEntry("/home/u/.tool-versions", l)
			if d.Problem != "" {
				if d.Version != "" {
					t.Errorf("entry %+v has a version and a problem", d)
				}
				continue
			}
			if err := manifest.CheckMiseTool(d.Tool); err != nil {
				t.Errorf("entry %+v: %v", d, err)
			}
			if err := manifest.CheckMiseVersion(d.Version); err != nil {
				t.Errorf("entry %+v: %v", d, err)
			}
		}
	})
}

// FuzzParseNodeVersionH checks that parseNodeVersionH never panics and
// returns only versions valid for [mise].
func FuzzParseNodeVersionH(f *testing.F) {
	for _, seed := range []string{
		"#define NODE_MAJOR_VERSION 22\n", "# define NODE_MAJOR_VERSION 022\r\n", "#define NODE_MAJOR_VERSION\n",
		"#define NODE_MAJOR_VERSION 99999999999\n", "", "#define NODE_MINOR_VERSION 1\n",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, content string) {
		major, ok := parseNodeVersionH(content)
		if !ok {
			if major != "" {
				t.Errorf("parseNodeVersionH(%q) = %q without ok", content, major)
			}
			return
		}
		if err := manifest.CheckMiseVersion(major); err != nil {
			t.Errorf("parseNodeVersionH(%q) = %q: %v", content, major, err)
		}
	})
}
