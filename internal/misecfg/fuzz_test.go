package misecfg

import (
	"slices"
	"strings"
	"testing"

	"github.com/valise-dev/valise-cli/internal/manifest"
)

// FuzzParseTools checks that ParseTools never panics nor hangs, and that
// every entry it returns is sorted and has either a version or a problem.
func FuzzParseTools(f *testing.F) {
	for _, seed := range []string{
		"", "[tools]\nnode = \"lts\"\n", "[tools]\npython = [\"3.13\", \"3.12\"]\n",
		"[tools]\njava = { version = \"21\", os = [\"linux\"] }\n", "[tools.node]\nversion = \"22\"\n",
		"[tools]\nnode.version = \"22\"\n", "[tools]\nnode = 22\nbun = []\nzig = [1]\n", "tools = 1\n",
		"[settings]\nx = 1\n[env]\nA = \"b\"\n", "[tools]\n\"npm:prettier\" = \"3\"\n", "[tools\n",
		"[tools]\nruby = { os = [\"linux\"] }\nerlang = { version = 27 }\n", "[tools]\nnode = 2026-12-22T00:00:00Z\n",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		tools, err := ParseTools(data)
		if err != nil {
			if tools != nil {
				t.Errorf("ParseTools() = %+v with error %v; want no tools", tools, err)
			}
			return
		}
		if !slices.IsSortedFunc(tools, func(a, b Tool) int { return strings.Compare(a.Name, b.Name) }) {
			t.Errorf("ParseTools() entries are not sorted: %+v", tools)
		}
		for _, tool := range tools {
			if tool.Problem != "" && tool.Version != "" {
				t.Errorf("tool %q has both a version %q and a problem %q", tool.Name, tool.Version, tool.Problem)
			}
		}
	})
}

// FuzzActivation checks that what Activation returns is one line that
// ParseActivation reads back to the same path, for every shell.
func FuzzActivation(f *testing.F) {
	for _, seed := range []string{
		"/usr/bin/mise", "/opt/it's/mise", `/a\b`, "/a b/$(id)/`x`", "/\u202e", "/a\nb", "relative", "", "/'\\'",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, path string) {
		for _, shell := range []manifest.ShellName{manifest.ShellBash, manifest.ShellZsh, manifest.ShellFish} {
			line, err := Activation(shell, path)
			if err != nil {
				continue
			}
			if strings.ContainsAny(line, "\n\r") {
				t.Fatalf("Activation(%s, %q) = %q spans several lines", shell, path, line)
			}
			if got, ok := ParseActivation(shell, line); !ok || got != path {
				t.Errorf("ParseActivation(%s, Activation(%q)) = %q, %v", shell, path, got, ok)
			}
		}
	})
}
