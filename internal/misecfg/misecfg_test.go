package misecfg

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/valise-dev/valise-cli/internal/manifest"
)

func TestParseTools(t *testing.T) {
	t.Parallel()
	const config = `# global mise config
[settings]
experimental = true

[env]
NODE_ENV = "development"

[tools]
node = "lts"
opentofu = "latest"
pnpm = "latest"
python = ["3.13", "3.12", "3.11"]
go = ["1.27"]
"npm:prettier" = "3"
java = { version = "temurin-21", os = ["linux"], install_env = { A = "1" } }
ruby = { os = ["linux"] }
erlang = { version = 27 }
deno = 2
bun = []
zig = ["0.13", 1]

[tasks.build]
run = "make"
`
	got, err := ParseTools([]byte(config))
	if err != nil {
		t.Fatalf("ParseTools() error: %v", err)
	}
	want := []Tool{
		{Name: "bun", Problem: "the array of versions is empty"},
		{Name: "deno", Problem: "expected a version string, an array of versions or a table, got an integer"},
		{Name: "erlang", Problem: "expected a version string, got an integer"},
		{Name: "go", Version: "1.27"},
		{Name: "java", Version: "temurin-21", Note: `options left out: "install_env", "os"`},
		{Name: "node", Version: "lts"},
		{Name: "npm:prettier", Version: "3"},
		{Name: "opentofu", Version: "latest"},
		{Name: "pnpm", Version: "latest"},
		{Name: "python", Version: "3.13", Note: "only the first version is captured; 2 more left out"},
		{Name: "ruby", Note: `options left out: "os"`, Problem: "the table has no version"},
		{Name: "zig", Problem: "expected an array of version strings, found an integer"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("ParseTools() =\n%+v\nwant\n%+v", got, want)
	}
}

func TestParseToolsForms(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		config  string
		want    []Tool
		wantErr string
	}{
		{"empty file", "", nil, ""},
		{"no tools", "[settings]\nexperimental = true\n", nil, ""},
		{"empty tools", "[tools]\n", []Tool{}, ""},
		{"tool tables", "[tools.node]\nversion = \"22\"\n[tools.go]\nversion = \"1.27\"\n",
			[]Tool{{Name: "go", Version: "1.27"}, {Name: "node", Version: "22"}}, ""},
		{"dotted keys", "[tools]\nnode.version = \"22\"\n", []Tool{{Name: "node", Version: "22"}}, ""},
		{"date value", "[tools]\nnode = 2026-12-22\n",
			[]Tool{{Name: "node", Problem: "expected a version string, an array of versions or a table, got a date-time"}}, ""},
		{"tools is a string", "tools = \"node\"\n", nil, `parse mise config: "tools" is a string, not a table`},
		{"tools is an array", "tools = [\"node\"]\n", nil, `parse mise config: "tools" is an array, not a table`},
		{"syntax error", "[tools\nnode = \"22\"\n", nil, "parse mise config: "},
		{"duplicate key", "[tools]\nnode = \"22\"\nnode = \"20\"\n", nil, "parse mise config: "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseTools([]byte(tt.config))
			if tt.wantErr != "" {
				if err == nil || !strings.HasPrefix(err.Error(), tt.wantErr) {
					t.Fatalf("ParseTools() = %+v, %v; want error %q", got, err, tt.wantErr)
				}
				return
			}
			if err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("ParseTools() = %+v, %v; want %+v", got, err, tt.want)
			}
		})
	}
}

func TestMatch(t *testing.T) {
	t.Parallel()
	installs := []string{".mise.backend", "20.18.1", "22.9.0", "22.11.0", "220.0.0", "latest", "lts"}
	tests := []struct {
		name      string
		spec      string
		installed []string
		want      string
		ok        bool
	}{
		{"major matches the highest minor", "22", installs, "22.11.0", true},
		{"major does not match a longer number", "220", []string{"2200.1"}, "", false},
		{"220 is its own major", "220", installs, "220.0.0", true},
		{"minor", "22.9", installs, "22.9.0", true},
		{"exact", "20.18.1", installs, "20.18.1", true},
		{"prefix of a component is not a match", "22.1", installs, "", false},
		{"missing major", "18", installs, "", false},
		{"latest matches any version", manifest.MiseLatest, []string{"1.9.0", "1.10.1"}, "1.10.1", true},
		{"lts matches an alias", manifest.MiseLTS, []string{"lts"}, "lts", true},
		{"a version wins over an alias", manifest.MiseLTS, []string{"22.11.0", "latest", "lts"}, "22.11.0", true},
		{"latest prefers a version", manifest.MiseLatest, []string{"lts", "1.9.0"}, "1.9.0", true},
		{"latest needs an install", manifest.MiseLatest, nil, "", false},
		{"hidden and empty names are ignored", manifest.MiseLatest, []string{".mise.backend", "", ".downloads"}, "", false},
		{"dash separator", "temurin-21", []string{"temurin-21.0.5+11", "temurin-17.0.1"}, "temurin-21.0.5+11", true},
		{"plus separator", "1.2.3", []string{"1.2.3+build.4"}, "1.2.3+build.4", true},
		{"letters do not separate", "1.0", []string{"1.0rc1"}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := Match(tt.spec, tt.installed)
			if got != tt.want || ok != tt.ok {
				t.Errorf("Match(%q, %q) = %q, %v; want %q, %v", tt.spec, tt.installed, got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestCompareVersions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		a, b string
		want int // sign
	}{
		{"22.9.0", "22.11.0", -1},
		{"22.11.0", "22.11.0", 0},
		{"1.10", "1.9", 1},
		{"1.0", "1.0.1", -1},
		{"007", "7", 0},
		{"1.0-rc1", "1.0-rc2", -1},
		{"lts", "22.0.0", 1},
	}
	for _, tt := range tests {
		got := compareVersions(tt.a, tt.b)
		if sign(got) != tt.want {
			t.Errorf("compareVersions(%q, %q) = %d, want sign %d", tt.a, tt.b, got, tt.want)
		}
	}
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	default:
		return 0
	}
}

func TestActivation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		shell manifest.ShellName
		path  string
		want  string
	}{
		{manifest.ShellBash, "/usr/bin/mise", `eval "$('/usr/bin/mise' activate bash)"`},
		{manifest.ShellZsh, "/usr/bin/mise", `eval "$('/usr/bin/mise' activate zsh)"`},
		{manifest.ShellFish, "/usr/bin/mise", `'/usr/bin/mise' activate fish | source`},
		{manifest.ShellBash, "/home/linuxbrew/.linuxbrew/bin/mise", `eval "$('/home/linuxbrew/.linuxbrew/bin/mise' activate bash)"`},
		{manifest.ShellBash, "/opt/my $(evil)/it's/mise", `eval "$('/opt/my $(evil)/it'\''s/mise' activate bash)"`},
		{manifest.ShellFish, `/opt/it's \ (x)/mise`, `'/opt/it\'s \\ (x)/mise' activate fish | source`},
	}
	for _, tt := range tests {
		got, err := Activation(tt.shell, tt.path)
		if err != nil || got != tt.want {
			t.Errorf("Activation(%s, %q) = %q, %v; want %q", tt.shell, tt.path, got, err, tt.want)
			continue
		}
		if path, ok := ParseActivation(tt.shell, got); !ok || path != tt.path {
			t.Errorf("ParseActivation(%s, %q) = %q, %v; want %q", tt.shell, got, path, ok, tt.path)
		}
	}
}

func TestActivationErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		shell manifest.ShellName
		path  string
		want  error
	}{
		{manifest.ShellBash, "mise", ErrBadPath},
		{manifest.ShellBash, "", ErrBadPath},
		{manifest.ShellBash, "~/.local/bin/mise", ErrBadPath},
		{manifest.ShellBash, "/usr/bin/mise\necho pwned", ErrBadPath},
		{manifest.ShellZsh, "/usr/bin/mi\x00se", ErrBadPath},
		{manifest.ShellFish, "/usr/bin/\u202emise", ErrBadPath},
		{manifest.ShellName("tcsh"), "/usr/bin/mise", ErrUnsupportedShell},
		{manifest.ShellName(""), "/usr/bin/mise", ErrUnsupportedShell},
	}
	for _, tt := range tests {
		if got, err := Activation(tt.shell, tt.path); !errors.Is(err, tt.want) {
			t.Errorf("Activation(%q, %q) = %q, %v; want %v", tt.shell, tt.path, got, err, tt.want)
		}
	}
}

func TestParseActivationRejects(t *testing.T) {
	t.Parallel()
	tests := []struct {
		shell manifest.ShellName
		line  string
	}{
		{manifest.ShellBash, `eval "$(/usr/bin/mise activate bash)"`},           // not quoted as valise writes it
		{manifest.ShellBash, `eval "$('/usr/bin/mise' activate zsh)"`},          // another shell
		{manifest.ShellZsh, `eval "$('/usr/bin/mise' activate zsh)"; id`},       // trailing command
		{manifest.ShellBash, ` eval "$('/usr/bin/mise' activate bash)"`},        // leading space
		{manifest.ShellBash, `eval "$('mise' activate bash)"`},                  // relative path
		{manifest.ShellBash, `eval "$('/a' 'b' activate bash)"`},                // two words
		{manifest.ShellFish, `/usr/bin/mise activate fish | source`},            // not quoted
		{manifest.ShellFish, `'/usr/bin/mise' activate fish | source; id`},      // trailing command
		{manifest.ShellFish, `eval "$('/usr/bin/mise' activate bash)"`},         // POSIX line for fish
		{manifest.ShellName("tcsh"), `eval "$('/usr/bin/mise' activate tcsh)"`}, // unsupported shell
	}
	for _, tt := range tests {
		if path, ok := ParseActivation(tt.shell, tt.line); ok {
			t.Errorf("ParseActivation(%s, %q) = %q, true; want false", tt.shell, tt.line, path)
		}
	}
}
