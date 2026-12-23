package manifest

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func miseTools(kv ...string) func(m *Manifest) {
	return func(m *Manifest) {
		tools := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			tools[kv[i]] = kv[i+1]
		}
		m.Mise = &Mise{Tools: tools}
	}
}

func TestValidateMise(t *testing.T) {
	const (
		backend = `explicit mise backends are not supported; use a mise registry short name such as "node"; the entry is skipped`
		badName = `; use a mise registry short name: lowercase letters and digits, separated by single hyphens, underscores or dots`
	)
	runValidateCases(t, []validateCase{
		{"keywords and versions", miseTools("node", "lts", "pnpm", "latest", "opentofu", "1.9.0", "go", "1.27", "python", "3.13.1"), nil},
		{"versions with letters and signs", miseTools("java", "temurin-21.0.5+11", "erlang", "27.1_rc2", "bun", "system"), nil},
		{"names with separators and digits", miseTools("cmake-format", "latest", "dotnet_core", "8", "k3s.io", "1", "1password", "2"), nil},
		{"name of 64 characters", miseTools(strings.Repeat("a", 64), "1"), nil},
		{"version of 64 characters", miseTools("node", strings.Repeat("1", 64)), nil},
		{"missing tools", func(m *Manifest) { m.Mise = &Mise{} }, []string{"mise: missing required key tools"}},
		{"empty tools", miseTools(), []string{"mise.tools: must list at least one tool"}},
		{"npm backend is skipped with a warning", miseTools("npm:prettier", "latest", "node", "lts"),
			[]string{`warning: mise.tools."npm:prettier": ` + backend}},
		{"github backend", miseTools("github:cli/cli", "2"),
			[]string{`warning: mise.tools."github:cli/cli": ` + backend}},
		{"owner/repo shorthand", miseTools("jdx/mise", "latest"),
			[]string{`warning: mise.tools."jdx/mise": ` + backend}},
		{"backend version is not checked", miseTools("cargo:ripgrep", "ref:main"),
			[]string{`warning: mise.tools."cargo:ripgrep": ` + backend}},
		{"uppercase name", miseTools("Node", "22"), []string{`mise.tools.Node: invalid mise tool name "Node"` + badName}},
		{"double separator", miseTools("cmake--format", "1"), []string{`mise.tools.cmake--format: invalid mise tool name "cmake--format"` + badName}},
		{"leading separator", miseTools("-node", "1"), []string{`mise.tools.-node: invalid mise tool name "-node"` + badName}},
		{"trailing dot", miseTools("node.", "1"), []string{`mise.tools."node.": invalid mise tool name "node."` + badName}},
		{"name with a space", miseTools("no de", "1"), []string{`mise.tools."no de": invalid mise tool name "no de"` + badName}},
		{"empty name", miseTools("", "1"), []string{`mise.tools."": invalid mise tool name ""` + badName}},
		{"long name", miseTools(strings.Repeat("a", 65), "1"),
			[]string{"mise.tools." + strings.Repeat("a", 65) + ": mise tool name must be at most 64 characters long, got 65"}},
		{"empty version", miseTools("node", ""),
			[]string{`mise.tools.node: version must not be empty; use "latest", "lts" or a version like "22"`}},
		{"long version", miseTools("node", strings.Repeat("1", 65)),
			[]string{"mise.tools.node: version must be at most 64 characters long, got 65"}},
		{"ref version", miseTools("node", "ref:main"),
			[]string{`mise.tools.node: unsupported version "ref:main"; ref:, path:, prefix: and sub- versions are not allowed: use "latest", "lts" or a version like "22"`}},
		{"path version", miseTools("node", "path:/opt/node"),
			[]string{`mise.tools.node: unsupported version "path:/opt/node"; ref:, path:, prefix: and sub- versions are not allowed: use "latest", "lts" or a version like "22"`}},
		{"sub version", miseTools("node", "sub-1:lts"),
			[]string{`mise.tools.node: unsupported version "sub-1:lts"; ref:, path:, prefix: and sub- versions are not allowed: use "latest", "lts" or a version like "22"`}},
		{"version with a space", miseTools("node", "22 --x"),
			[]string{`mise.tools.node: invalid version "22 --x"; use "latest", "lts" or a version like "22" or "1.9.0"`}},
		{"version starting with a dash", miseTools("node", "-22"),
			[]string{`mise.tools.node: invalid version "-22"; use "latest", "lts" or a version like "22" or "1.9.0"`}},
		{"version with shell characters", miseTools("node", "$(id)"),
			[]string{`mise.tools.node: invalid version "$(id)"; use "latest", "lts" or a version like "22" or "1.9.0"`}},
		{"version with a template", miseTools("node", "{{ os }}"),
			[]string{`mise.tools.node: invalid version "{{ os }}"; use "latest", "lts" or a version like "22" or "1.9.0"`}},
		{"control characters in name and value", miseTools("node\x1b", "22\n"),
			[]string{controlIssue(`mise.tools."node\x1b"`, "name", 0x1b), controlIssue(`mise.tools."node\x1b"`, "value", '\n')}},
		{"control character in the value", miseTools("node", "22\u202e"),
			[]string{controlIssue("mise.tools.node", "value", 0x202e)}},
		{"also in tools", func(m *Manifest) {
			miseTools("node", "lts", "pnpm", "latest")(m)
			m.Tools = map[string]Tool{"node": {Version: ptr("22")}, "jq": {}}
		}, []string{"warning: mise.tools.node: also in [tools]; it would be installed twice"}},
		{"mise itself in tools is not a duplicate", func(m *Manifest) {
			miseTools("node", "lts")(m)
			m.Tools = map[string]Tool{"mise": {}}
		}, nil},
		{"invalid version in both is reported as an error and a warning", func(m *Manifest) {
			miseTools("node", "$(id)")(m)
			m.Tools = map[string]Tool{"node": {}}
		}, []string{`mise.tools.node: invalid version "$(id)"; use "latest", "lts" or a version like "22" or "1.9.0"`,
			"warning: mise.tools.node: also in [tools]; it would be installed twice"}},
	})
}

func TestCheckMiseTool(t *testing.T) {
	t.Parallel()
	if err := CheckMiseTool("npm:prettier"); !errors.Is(err, ErrMiseBackend) {
		t.Errorf("CheckMiseTool(npm:prettier) = %v, want ErrMiseBackend", err)
	}
	if err := CheckMiseTool("node"); err != nil {
		t.Errorf("CheckMiseTool(node) = %v, want nil", err)
	}
	if err := CheckMiseTool("No"); err == nil || errors.Is(err, ErrMiseBackend) {
		t.Errorf("CheckMiseTool(No) = %v, want an error other than ErrMiseBackend", err)
	}
	for _, v := range []string{MiseLatest, MiseLTS, "22", "22.11.0", "1.0.0-rc.1", "temurin-21"} {
		if err := CheckMiseVersion(v); err != nil {
			t.Errorf("CheckMiseVersion(%q) = %v, want nil", v, err)
		}
	}
}

func TestMiseEntries(t *testing.T) {
	t.Parallel()
	m := Mise{Tools: map[string]string{"pnpm": "latest", "npm:prettier": "3", "node": "lts", "aqua:cli/cli": "2", "opentofu": "1.9"}}
	want := []MiseTool{{"node", "lts"}, {"opentofu", "1.9"}, {"pnpm", "latest"}}
	if got := m.Entries(); !slices.Equal(got, want) {
		t.Errorf("Entries() = %v, want %v", got, want)
	}
	if got, want := m.Skipped(), []string{"aqua:cli/cli", "npm:prettier"}; !slices.Equal(got, want) {
		t.Errorf("Skipped() = %q, want %q", got, want)
	}
	if got := (Mise{}).Entries(); len(got) != 0 {
		t.Errorf("Entries() of an empty section = %v, want none", got)
	}
	if got, want := want[0].Spec(), "node@lts"; got != want {
		t.Errorf("Spec() = %q, want %q", got, want)
	}
}
