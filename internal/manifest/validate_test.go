package manifest

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func ptr[T any](v T) *T { return &v }

// base returns the smallest valid manifest.
func base() Manifest {
	return Manifest{Valise: &Valise{Schema: ptr[int64](1)}}
}

// render formats issues as "[warning: ]path: message" lines.
func render(issues Issues) []string {
	out := make([]string, 0, len(issues))
	for _, i := range issues {
		prefix := ""
		if i.Severity == Warning {
			prefix = "warning: "
		}
		out = append(out, prefix+i.Path+": "+i.Message)
	}
	return out
}

type validateCase struct {
	name   string
	mutate func(m *Manifest)
	want   []string // nil means valid
}

func runValidateCases(t *testing.T, cases []validateCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := base()
			tc.mutate(&m)
			got := render(m.Validate())
			if !slices.Equal(got, tc.want) {
				t.Errorf("Validate()\n got: %q\nwant: %q", got, tc.want)
			}
		})
	}
}

func TestValidateMinimal(t *testing.T) {
	if issues := base().Validate(); len(issues) != 0 {
		t.Fatalf("Validate() = %v, want no issues", issues)
	}
}

func TestValidateSchema(t *testing.T) {
	runValidateCases(t, []validateCase{
		{"missing", func(m *Manifest) { m.Valise.Schema = nil }, []string{"valise: missing required key schema"}},
		{"missing section", func(m *Manifest) {
			m.Valise = nil
			m.Shell = &Shell{Default: ptr(ShellName("cmd"))}
		}, []string{": missing section [valise]", `shell.default: invalid value "cmd"; use "bash", "zsh" or "fish"`}},
		{"too new stops validation", func(m *Manifest) {
			m.Valise.Schema = ptr[int64](2)
			m.Tools = map[string]Tool{"Bad": {Version: ptr("x")}}
		}, []string{"valise.schema: valise.toml uses schema 2; this valise supports up to 1. Upgrade valise."}},
		{"too old", func(m *Manifest) { m.Valise.Schema = ptr[int64](0) }, []string{"valise.schema: invalid schema 0; use 1"}},
	})
}

func TestValidateValise(t *testing.T) {
	runValidateCases(t, []validateCase{
		{"server type", func(m *Manifest) { m.Valise.Type = ptr(EnvServer) }, nil},
		{"bad type", func(m *Manifest) { m.Valise.Type = ptr(EnvType("laptop")) },
			[]string{`valise.type: invalid value "laptop"; use "dev" or "server"`}},
		{"name", func(m *Manifest) { m.Valise.Name = ptr("api-prod") }, nil},
		{"name of 64 characters", func(m *Manifest) { m.Valise.Name = ptr(strings.Repeat("ñ", 64)) }, nil},
		{"empty name", func(m *Manifest) { m.Valise.Name = ptr("") },
			[]string{"valise.name: must be between 1 and 64 characters long, got 0"}},
		{"long name", func(m *Manifest) { m.Valise.Name = ptr(strings.Repeat("a", 65)) },
			[]string{"valise.name: must be between 1 and 64 characters long, got 65"}},
		{"template in name", func(m *Manifest) { m.Valise.Name = ptr("{{ host.name }}") },
			[]string{"valise.name: templates are not allowed here; use them only in folders, env_vars and network.hostname"}},
	})
	if got := (Valise{}).EffectiveType(); got != EnvDev {
		t.Errorf("EffectiveType() default = %q, want dev", got)
	}
}

func TestValidateEnvs(t *testing.T) {
	runValidateCases(t, []validateCase{
		{"valid", func(m *Manifest) { m.Envs = &Envs{Include: []string{"node", "web-dev", "go2"}} }, nil},
		{"bad id", func(m *Manifest) { m.Envs = &Envs{Include: []string{"Node", "a--b", "-x"}} }, []string{
			`envs.include[0]: invalid environment id "Node"; use lowercase letters, digits and single hyphens`,
			`envs.include[1]: invalid environment id "a--b"; use lowercase letters, digits and single hyphens`,
			`envs.include[2]: invalid environment id "-x"; use lowercase letters, digits and single hyphens`,
		}},
		{"duplicate", func(m *Manifest) { m.Envs = &Envs{Include: []string{"node", "go", "node"}} },
			[]string{`envs.include[2]: duplicate environment id "node" (already at envs.include[0])`}},
	})
}

func TestValidateTools(t *testing.T) {
	runValidateCases(t, []validateCase{
		{"valid", func(m *Manifest) {
			m.Tools = map[string]Tool{
				"git":        {Version: ptr("latest")},
				"node":       {Version: ptr("22")},
				"postgresql": {Version: ptr("16"), Service: true, Platforms: []Platform{PlatformLinux, PlatformDarwin}},
				"redis":      {},
			}
		}, nil},
		{"bad ids in sorted order", func(m *Manifest) {
			m.Tools = map[string]Tool{"Zed": {}, "-a": {}, "my_tool": {}}
		}, []string{
			`tools.-a: invalid tool id "-a"; use lowercase letters, digits and single hyphens`,
			`tools.Zed: invalid tool id "Zed"; use lowercase letters, digits and single hyphens`,
			`tools.my_tool: invalid tool id "my_tool"; use lowercase letters, digits and single hyphens`,
		}},
		{"dotted id is quoted", func(m *Manifest) { m.Tools = map[string]Tool{"a.b": {}} },
			[]string{`tools."a.b": invalid tool id "a.b"; use lowercase letters, digits and single hyphens`}},
		{"bad version", func(m *Manifest) { m.Tools = map[string]Tool{"node": {Version: ptr("22.x")}} },
			[]string{`tools.node: invalid version "22.x"; use "latest", "lts", "system" or a number like "22" or "22.11"`}},
		{"bad version in long form", func(m *Manifest) { m.Tools = map[string]Tool{"pg": {Version: ptr("^16"), LongForm: true}} },
			[]string{`tools.pg.version: invalid version "^16"; use "latest", "lts", "system" or a number like "22" or "22.11"`}},
		{"long form without version", func(m *Manifest) { m.Tools = map[string]Tool{"pg": {LongForm: true}} }, nil},
		{"bad platform", func(m *Manifest) {
			m.Tools = map[string]Tool{"node": {Platforms: []Platform{"linux", "windows", "linux"}}}
		}, []string{
			`tools.node.platforms[1]: invalid value "windows"; use "linux" or "darwin"`,
			`tools.node.platforms[2]: duplicate platform "linux"`,
		}},
	})
}

func TestValidateShell(t *testing.T) {
	runValidateCases(t, []validateCase{
		{"valid", func(m *Manifest) { m.Shell = &Shell{Default: ptr(ShellFish)} }, nil},
		{"empty section", func(m *Manifest) { m.Shell = &Shell{} }, nil},
		{"bad", func(m *Manifest) { m.Shell = &Shell{Default: ptr(ShellName("powershell"))} },
			[]string{`shell.default: invalid value "powershell"; use "bash", "zsh" or "fish"`}},
	})
}

func TestValidateGit(t *testing.T) {
	runValidateCases(t, []validateCase{
		{"valid", func(m *Manifest) {
			m.Git = &Git{Name: ptr("Jane Doe"), Email: ptr("jane@example.com"), DefaultBranch: ptr("release/v1")}
		}, nil},
		{"long name", func(m *Manifest) { m.Git = &Git{Name: ptr(strings.Repeat("a", 101))} },
			[]string{"git.name: must be between 1 and 100 characters long, got 101"}},
		{"bad email", func(m *Manifest) { m.Git = &Git{Email: ptr("jane.example.com")} },
			[]string{`git.email: invalid email "jane.example.com"`}},
		{"secret in email", func(m *Manifest) { m.Git = &Git{Email: ptr("${secret:EMAIL}")} },
			[]string{"git.email: secret markers are only allowed in env_vars values"}},
	})
	for _, bad := range []string{"", "has space", "a..b", "-main", "/main", "main/", "main.lock", "a:b", "a~1", "x@{y}", "@"} {
		m := base()
		m.Git = &Git{DefaultBranch: ptr(bad)}
		want := []string{`git.default_branch: invalid branch name "` + bad + `"`}
		if got := render(m.Validate()); !slices.Equal(got, want) {
			t.Errorf("branch %q: got %q, want %q", bad, got, want)
		}
	}
}

func TestValidateFolders(t *testing.T) {
	runValidateCases(t, []validateCase{
		{"valid", func(m *Manifest) {
			m.Folders = map[string]string{
				"home": "~", "code": "~/code", "srv": "/srv/app", "www": "/var/www/app",
				"cache": "{{ user.home }}/.cache", "per-host": "~/hosts/{{ host.name }}",
				"etcetera": "/etcetera", "libexec": "/opt/lib", "variant": "/variant",
			}
		}, nil},
		{"rules", func(m *Manifest) {
			m.Folders = map[string]string{
				"a-relative": "code",
				"b-dotdot":   "~/code/../../x",
				"c-etc":      "/etc",
				"d-under":    "/usr/local/x",
				"e-root":     "/",
				"f-var":      "/var/",
				"g-tilde":    "~root/x",
				"h-template": "{{ os }}/x",
				"i-unknown":  "~/{{ nope }}",
				"j-marker":   "~/${secret:DIR}",
				"k.dotted":   "relative",
				"l-upper":    "/ETC/x",
				"m-private":  "/private/etc/x",
				"n-unclean":  "//usr/./local",
				"o-macos":    "/library/caches/x",
				"p-lib64":    "/lib64",
			}
		}, []string{
			`folders.a-relative: "code" must be an absolute path or start with ~`,
			`folders.b-dotdot: "~/code/../../x" must not contain ".."`,
			`folders.c-etc: "/etc" is a system directory; folders cannot be system paths`,
			`folders.d-under: "/usr/local/x" is inside a system directory (/usr); folders cannot be system paths`,
			`folders.e-root: "/" is a system directory; folders cannot be system paths`,
			`folders.f-var: "/var/" is a system directory; folders cannot be system paths`,
			`folders.g-tilde: "~root/x" must be an absolute path or start with ~`,
			`folders.h-template: "{{ os }}/x" must be an absolute path or start with ~`,
			`folders.i-unknown: unknown template variable "nope"; use host.name, user.name, user.home, os or arch`,
			`folders.j-marker: secret markers are only allowed in env_vars values`,
			`folders."k.dotted": "relative" must be an absolute path or start with ~`,
			`folders.l-upper: "/ETC/x" is inside a system directory (/etc); folders cannot be system paths`,
			`folders.m-private: "/private/etc/x" is inside a system directory (/private); folders cannot be system paths`,
			`folders.n-unclean: "//usr/./local" is inside a system directory (/usr); folders cannot be system paths`,
			`folders.o-macos: "/library/caches/x" is inside a system directory (/Library); folders cannot be system paths`,
			`folders.p-lib64: "/lib64" is a system directory; folders cannot be system paths`,
		}},
	})
}

func TestValidateEnvVars(t *testing.T) {
	runValidateCases(t, []validateCase{
		{"valid", func(m *Manifest) {
			m.EnvVars = map[string]string{ //nolint:gosec // fake secret marker, not a credential
				"EDITOR": "code --wait", "_X1": "", "API_TOKEN": "${secret:API_TOKEN}",
				"PATH_EXTRA": "{{ user.home }}/bin:${secret:A}${secret:B_2}",
			}
		}, nil},
		{"bad names", func(m *Manifest) { m.EnvVars = map[string]string{"lower": "x", "1ABC": "x", "A-B": "x"} }, []string{
			`env_vars.1ABC: invalid variable name "1ABC"; use uppercase letters, digits and underscores, not starting with a digit`,
			`env_vars.A-B: invalid variable name "A-B"; use uppercase letters, digits and underscores, not starting with a digit`,
			`env_vars.lower: invalid variable name "lower"; use uppercase letters, digits and underscores, not starting with a digit`,
		}},
		{"bad markers", func(m *Manifest) {
			m.EnvVars = map[string]string{
				"A": "${secret:lower}", "B": "${secret:OPEN", "C": "{{ user.name", "D": "{{ shell }}", "E": "${secret:}",
			}
		}, []string{
			`env_vars.A: invalid secret name "lower"; use uppercase letters, digits and underscores, not starting with a digit`,
			`env_vars.B: unterminated secret marker; use ${secret:NAME}`,
			`env_vars.C: unterminated template; close it with "}}"`,
			`env_vars.D: unknown template variable "shell"; use host.name, user.name, user.home, os or arch`,
			`env_vars.E: invalid secret name ""; use uppercase letters, digits and underscores, not starting with a digit`,
		}},
		{"tab is allowed", func(m *Manifest) { m.EnvVars = map[string]string{"SEP": "a\tb"} }, nil},
		{"control characters", func(m *Manifest) {
			m.EnvVars = map[string]string{"A": "x\nrm -rf ~", "B": "x\r", "C": "x\x00", "D": "\x1b[31m", "E": "x\u0085"}
		}, []string{
			controlIssue("env_vars.A", "value", '\n'),
			controlIssue("env_vars.B", "value", '\r'),
			controlIssue("env_vars.C", "value", 0),
			controlIssue("env_vars.D", "value", 0x1b),
			controlIssue("env_vars.E", "value", 0x85),
		}},
	})
}

func TestValidateDotfiles(t *testing.T) {
	runValidateCases(t, []validateCase{
		{"relative path", func(m *Manifest) { m.Dotfiles = &Dotfiles{Source: ptr("./dotfiles")} }, nil},
		{"git ssh", func(m *Manifest) {
			m.Dotfiles = &Dotfiles{Source: ptr("git@example.com:jane/dotfiles.git"), Mode: ptr(DotfilesCopy)}
		}, nil},
		{"https", func(m *Manifest) { m.Dotfiles = &Dotfiles{Source: ptr("https://example.com/jane/dotfiles.git")} }, nil},
		{"missing source", func(m *Manifest) { m.Dotfiles = &Dotfiles{} }, []string{"dotfiles: missing required key source"}},
		{"empty source", func(m *Manifest) { m.Dotfiles = &Dotfiles{Source: ptr(" ")} }, []string{"dotfiles.source: must not be empty"}},
		{"leading space", func(m *Manifest) { m.Dotfiles = &Dotfiles{Source: ptr(" ~/dotfiles")} },
			[]string{"dotfiles.source: must not have leading or trailing spaces"}},
		{"trailing space", func(m *Manifest) { m.Dotfiles = &Dotfiles{Source: ptr("https://example.com/d.git ")} },
			[]string{"dotfiles.source: must not have leading or trailing spaces"}},
		{"option-like source", func(m *Manifest) { m.Dotfiles = &Dotfiles{Source: ptr("--upload-pack=touch /tmp/x")} },
			[]string{`dotfiles.source: source must not start with "-"`}},
		{"git transport source", func(m *Manifest) { m.Dotfiles = &Dotfiles{Source: ptr("ext::sh -c x")} },
			[]string{`dotfiles.source: unsupported source "ext::sh -c x"; git transport syntax ("::") is not allowed`}},
		{"http source", func(m *Manifest) { m.Dotfiles = &Dotfiles{Source: ptr("http://example.com/d.git")} },
			[]string{`dotfiles.source: unsupported URL "http://example.com/d.git"; use a path, an https:// URL or a git@ address`}},
		{"home path", func(m *Manifest) { m.Dotfiles = &Dotfiles{Source: ptr("~/src/dotfiles")} }, nil},
		{"absolute path with space", func(m *Manifest) { m.Dotfiles = &Dotfiles{Source: ptr("/srv/my dotfiles")} }, nil},
		{"https with space", func(m *Manifest) { m.Dotfiles = &Dotfiles{Source: ptr("https://example.com/a b.git")} },
			[]string{`dotfiles.source: URL "https://example.com/a b.git" must not contain white space`}},
		{"https without host", func(m *Manifest) { m.Dotfiles = &Dotfiles{Source: ptr("https:///d.git")} },
			[]string{`dotfiles.source: URL "https:///d.git" has no host`}},
		{"https with user", func(m *Manifest) { m.Dotfiles = &Dotfiles{Source: ptr("https://jane@example.com/d.git")} },
			[]string{"dotfiles.source: " + credentialsMessage}},
		{"https with token", func(m *Manifest) { m.Dotfiles = &Dotfiles{Source: ptr("https://jane:token1@example.com/d.git")} },
			[]string{"dotfiles.source: " + credentialsMessage}},
		{"https with token and space", func(m *Manifest) { m.Dotfiles = &Dotfiles{Source: ptr("https://jane:a b@example.com/d.git")} },
			[]string{"dotfiles.source: " + credentialsMessage}},
		{"https with slash in password", func(m *Manifest) { m.Dotfiles = &Dotfiles{Source: ptr("https://jane:pa/ss@example.com/d.git")} },
			[]string{"dotfiles.source: " + credentialsMessage}},
		{"https with at in fragment", func(m *Manifest) { m.Dotfiles = &Dotfiles{Source: ptr("https://example.com/d.git#v@1")} }, nil},
		{"git ssh with space", func(m *Manifest) { m.Dotfiles = &Dotfiles{Source: ptr("git@example.com:a b")} },
			[]string{`dotfiles.source: address "git@example.com:a b" must not contain white space`}},
		{"git ssh without path", func(m *Manifest) { m.Dotfiles = &Dotfiles{Source: ptr("git@example.com/jane/d.git")} },
			[]string{`dotfiles.source: invalid git address "git@example.com/jane/d.git"; use git@host:path`}},
		{"other user's home", func(m *Manifest) { m.Dotfiles = &Dotfiles{Source: ptr("~jane/dotfiles")} },
			[]string{`dotfiles.source: unsupported source "~jane/dotfiles"; ~ stands only for your home directory: ` +
				`use ~/path, an absolute path or a path relative to valise.toml`}},
		{"bad mode", func(m *Manifest) { m.Dotfiles = &Dotfiles{Source: ptr("d"), Mode: ptr(DotfilesMode("hardlink"))} },
			[]string{`dotfiles.mode: invalid value "hardlink"; use "symlink" or "copy"`}},
	})
	if got := (Dotfiles{}).EffectiveMode(); got != DotfilesSymlink {
		t.Errorf("EffectiveMode() default = %q, want symlink", got)
	}
}

// credentialsMessage is the error of a dotfiles URL with credentials.
const credentialsMessage = "URL must not contain credentials (user@ or user:token@ before the host); " +
	"unpack clones public repositories only: remove them, or clone the repository yourself and set source to its path"

func TestValidatePorts(t *testing.T) {
	runValidateCases(t, []validateCase{
		{"valid", func(m *Manifest) {
			m.Ports = &Ports{Listen: []Listen{
				{Port: ptr[int64](1), Service: ptr("a")},
				{Port: ptr[int64](65535), Bind: ptr("::1")},
				{Port: ptr[int64](53), Protocol: ptr(ProtocolUDP), Bind: ptr("127.0.0.1")},
				{Port: ptr[int64](53)},
			}}
		}, nil},
		{"rules", func(m *Manifest) {
			m.Ports = &Ports{Listen: []Listen{
				{Port: ptr[int64](0)},
				{Port: ptr[int64](65536)},
				{},
				{Port: ptr[int64](80), Protocol: ptr(Protocol("sctp"))},
				{Port: ptr[int64](81), Service: ptr("")},
				{Port: ptr[int64](82), Service: ptr(strings.Repeat("s", 65))},
				{Port: ptr[int64](83), Bind: ptr("localhost")},
			}}
		}, []string{
			"ports.listen[0].port: 0 is out of range (1-65535)",
			"ports.listen[1].port: 65536 is out of range (1-65535)",
			"ports.listen[2]: missing required key port",
			`ports.listen[3].protocol: invalid value "sctp"; use "tcp" or "udp"`,
			"ports.listen[4].service: must be between 1 and 64 characters long, got 0",
			"ports.listen[5].service: must be between 1 and 64 characters long, got 65",
			`ports.listen[6].bind: invalid IP address "localhost"`,
		}},
		{"duplicate with default protocol", func(m *Manifest) {
			m.Ports = &Ports{Listen: []Listen{{Port: ptr[int64](5432)}, {Port: ptr[int64](5432), Protocol: ptr(ProtocolTCP)}}}
		}, []string{"ports.listen[1]: duplicate port 5432/tcp (already at ports.listen[0])"}},
	})
}

func sshRule() FirewallRule {
	return FirewallRule{Action: ptr(ActionAllow), Port: ptr[int64](22)}
}

func TestValidateFirewall(t *testing.T) {
	const sshWarning = "warning: firewall: incoming traffic is denied and port 22/tcp is not allowed; you may lose SSH access"
	runValidateCases(t, []validateCase{
		{"valid", func(m *Manifest) {
			m.Firewall = &Firewall{Tool: ptr("ufw"), DefaultIncoming: ptr(ActionDeny), Rules: []FirewallRule{
				sshRule(),
				{Action: ptr(ActionAllow), Port: ptr[int64](5432), From: ptr("198.51.100.0/24"), Comment: ptr("db")},
				{Action: ptr(ActionDeny), Port: ptr[int64](53), Protocol: ptr(ProtocolUDP), From: ptr("203.0.113.5")},
				{Action: ptr(ActionAllow), Port: ptr[int64](443), From: ptr("any")},
			}}
		}, nil},
		{"allow by default needs no ssh rule", func(m *Manifest) {
			m.Firewall = &Firewall{Tool: ptr("ufw"), DefaultIncoming: ptr(ActionAllow)}
		}, nil},
		{"missing tool", func(m *Manifest) { m.Firewall = &Firewall{Rules: []FirewallRule{sshRule()}} },
			[]string{"firewall: missing required key tool"}},
		{"unsupported tool", func(m *Manifest) { m.Firewall = &Firewall{Tool: ptr("nftables"), Rules: []FirewallRule{sshRule()}} },
			[]string{`firewall.tool: unsupported firewall tool "nftables"; valise supports only "ufw"`}},
		{"rules", func(m *Manifest) {
			m.Firewall = &Firewall{Tool: ptr("ufw"), DefaultIncoming: ptr(Action("reject")), Rules: []FirewallRule{
				{Action: ptr(Action("permit")), Port: ptr[int64](70000), Protocol: ptr(Protocol("icmp")), From: ptr("everywhere")},
				{},
				{Action: ptr(ActionAllow), Port: ptr[int64](1), Comment: ptr("{{ os }}")},
			}}
		}, []string{
			`firewall.default_incoming: invalid value "reject"; use "allow" or "deny"`,
			`firewall.rules[0].action: invalid value "permit"; use "allow" or "deny"`,
			"firewall.rules[0].port: 70000 is out of range (1-65535)",
			`firewall.rules[0].protocol: invalid value "icmp"; use "tcp" or "udp"`,
			`firewall.rules[0].from: invalid source "everywhere"; use "any", an IP address or a CIDR range`,
			"firewall.rules[1]: missing required key action",
			"firewall.rules[1]: missing required key port",
			"firewall.rules[2].comment: templates are not allowed here; use them only in folders, env_vars and network.hostname",
		}},
		{"deny by default without rules warns", func(m *Manifest) { m.Firewall = &Firewall{Tool: ptr("ufw")} },
			[]string{sshWarning}},
		{"ssh over udp does not count", func(m *Manifest) {
			m.Firewall = &Firewall{Tool: ptr("ufw"), Rules: []FirewallRule{
				{Action: ptr(ActionAllow), Port: ptr[int64](22), Protocol: ptr(ProtocolUDP)},
				{Action: ptr(ActionDeny), Port: ptr[int64](22)},
			}}
		}, []string{sshWarning}},
	})
}

func TestValidateNetwork(t *testing.T) {
	runValidateCases(t, []validateCase{
		{"valid", func(m *Manifest) {
			m.Network = &Network{
				DNS:      []string{"1.1.1.1", "9.9.9.9", "2001:db8::1"},
				Hostname: ptr("web-01.example.com"),
				Hosts:    []HostEntry{{IP: ptr("203.0.113.10"), Names: []string{"db.example.com", "db"}}},
			}
		}, nil},
		{"templated hostname", func(m *Manifest) { m.Network = &Network{Hostname: ptr("{{ host.name }}")} }, nil},
		{"partly templated hostname", func(m *Manifest) { m.Network = &Network{Hostname: ptr("dev-{{ user.name }}")} }, nil},
		{"rules", func(m *Manifest) {
			m.Network = &Network{
				DNS:      []string{"1.1.1.1", "8.8.8.8", "9.9.9.9", "resolver"},
				Hostname: ptr("bad_host"),
				Hosts: []HostEntry{
					{IP: ptr("203.0.113.300"), Names: nil},
					{Names: []string{"ok.example.com", "-bad"}},
				},
			}
		}, []string{
			"network.dns: at most 3 DNS servers are allowed, got 4",
			`network.dns[3]: invalid IP address "resolver"`,
			`network.hostname: invalid host name "bad_host"`,
			`network.hosts[0].ip: invalid IP address "203.0.113.300"`,
			"network.hosts[0].names: must list at least one host name",
			"network.hosts[1]: missing required key ip",
			`network.hosts[1].names[1]: invalid host name "-bad"`,
		}},
		{"secret in hostname", func(m *Manifest) { m.Network = &Network{Hostname: ptr("${secret:HOST}")} },
			[]string{"network.hostname: secret markers are only allowed in env_vars values"}},
	})
}

func TestValidateHooks(t *testing.T) {
	runValidateCases(t, []validateCase{
		{"valid", func(m *Manifest) {
			m.Hooks = &Hooks{PostUnpack: []string{"git config --global init.defaultBranch main", "docker ps --format '{{.Names}}'"}}
		}, nil},
		{"rules", func(m *Manifest) {
			m.Hooks = &Hooks{PostUnpack: []string{"", "echo ${secret:TOKEN}", "echo {{ nope"}}
		}, []string{
			"hooks.post_unpack[0]: command must not be empty",
			"hooks.post_unpack[1]: secret markers are only allowed in env_vars values",
		}},
	})
}

// controlIssue is the rendered issue for a control character r in the value
// or name (what) of the field at path.
func controlIssue(path, what string, r rune) string {
	return fmt.Sprintf("%s: %s must not contain line breaks, control, bidirectional or invisible characters (found %U)", path, what, r)
}

// technologist is the emoji sequence woman + zero-width joiner + laptop.
var technologist = string([]rune{0x1f469, 0x200d, 0x1f4bb})

// hostsInjection would add a line to /etc/hosts if the zone text were
// accepted: netip.ParseAddr takes anything after "%" as the zone.
const hostsInjection = "fe80::1%x\n6.6.6.6 github.com"

func TestValidateControlCharacters(t *testing.T) {
	cases := []validateCase{
		{"valise name", func(m *Manifest) { m.Valise.Name = ptr("prod\x1b]0;pwned\x07") },
			[]string{controlIssue("valise.name", "value", 0x1b)}},
		{"envs include", func(m *Manifest) { m.Envs = &Envs{Include: []string{"node\n"}} },
			[]string{controlIssue("envs.include[0]", "value", '\n')}},
		{"tool id and version", func(m *Manifest) { m.Tools = map[string]Tool{"node\x1b": {Version: ptr("22\r")}} },
			[]string{controlIssue(`tools."node\x1b"`, "name", 0x1b), controlIssue(`tools."node\x1b"`, "value", '\r')}},
		{"tool version in long form", func(m *Manifest) { m.Tools = map[string]Tool{"pg": {Version: ptr("16\n"), LongForm: true}} },
			[]string{controlIssue("tools.pg.version", "value", '\n')}},
		{"git name adds a config section", func(m *Manifest) { m.Git = &Git{Name: ptr("x\n[core]\nsshCommand = evil")} },
			[]string{controlIssue("git.name", "value", '\n')}},
		{"git email with escape and NUL", func(m *Manifest) { m.Git = &Git{Email: ptr("a\x1b[2J\x00@b")} },
			[]string{controlIssue("git.email", "value", 0x1b)}},
		{"git branch with C1 control", func(m *Manifest) { m.Git = &Git{DefaultBranch: ptr("main\u009b")} },
			[]string{controlIssue("git.default_branch", "value", 0x9b)}},
		{"folder name and path", func(m *Manifest) { m.Folders = map[string]string{"a\tb": "~/x", "code": "~/code\n"} },
			[]string{controlIssue(`folders."a\tb"`, "name", '\t'), controlIssue("folders.code", "value", '\n')}},
		{"env var name and value", func(m *Manifest) {
			m.EnvVars = map[string]string{"A\x1bB": "x", "EVIL": "x\nexport PATH=/tmp", "SEP": "a\tb"}
		}, []string{controlIssue(`env_vars."A\x1bB"`, "name", 0x1b), controlIssue("env_vars.EVIL", "value", '\n')}},
		{"dotfiles source", func(m *Manifest) {
			m.Dotfiles = &Dotfiles{Source: ptr("https://example.com/d.git\n--upload-pack=x")}
		}, []string{controlIssue("dotfiles.source", "value", '\n')}},
		{"port service and bind", func(m *Manifest) {
			m.Ports = &Ports{Listen: []Listen{{Port: ptr[int64](80), Service: ptr("web\x1b[31m"), Bind: ptr("127.0.0.1\n")}}}
		}, []string{controlIssue("ports.listen[0].service", "value", 0x1b), controlIssue("ports.listen[0].bind", "value", '\n')}},
		{"firewall comments", func(m *Manifest) {
			ssh := sshRule()
			ssh.Comment = ptr("ssh\nallow all")
			m.Firewall = &Firewall{Tool: ptr("ufw"), Rules: []FirewallRule{
				ssh, {Action: ptr(ActionAllow), Port: ptr[int64](443), Comment: ptr("https\x1b[8m")},
			}}
		}, []string{controlIssue("firewall.rules[0].comment", "value", '\n'), controlIssue("firewall.rules[1].comment", "value", 0x1b)}},
		{"firewall source with zone and line break", func(m *Manifest) {
			ssh := sshRule()
			ssh.From = ptr(hostsInjection)
			m.Firewall = &Firewall{Tool: ptr("ufw"), Rules: []FirewallRule{ssh}}
		}, []string{controlIssue("firewall.rules[0].from", "value", '\n')}},
		{"network", func(m *Manifest) {
			m.Network = &Network{
				DNS:      []string{hostsInjection},
				Hostname: ptr("web\x00"),
				Hosts:    []HostEntry{{IP: ptr(hostsInjection), Names: []string{"github.com\r"}}},
			}
		}, []string{
			controlIssue("network.dns[0]", "value", '\n'),
			controlIssue("network.hostname", "value", 0),
			controlIssue("network.hosts[0].ip", "value", '\n'),
			controlIssue("network.hosts[0].names[0]", "value", '\r'),
		}},
		{"hooks rewrite the terminal", func(m *Manifest) {
			m.Hooks = &Hooks{PostUnpack: []string{"echo ok\x1b[2K\r\x1b[1A", "echo\tok"}}
		}, []string{controlIssue("hooks.post_unpack[0]", "value", 0x1b), controlIssue("hooks.post_unpack[1]", "value", '\t')}},
		{"hook reordered by a bidi override", func(m *Manifest) {
			m.Hooks = &Hooks{PostUnpack: []string{"echo safe #" + string(rune(0x202e)) + " ;hs.live | lruc"}}
		}, []string{controlIssue("hooks.post_unpack[0]", "value", 0x202e)}},
		{"git name with a line separator", func(m *Manifest) { m.Git = &Git{Name: ptr("Jane" + string(rune(0x2028)) + "Doe")} },
			[]string{controlIssue("git.name", "value", 0x2028)}},
		{"other separators and bidi controls", func(m *Manifest) {
			m.Hooks = &Hooks{PostUnpack: []string{
				"a" + string(rune(0x2029)), "a" + string(rune(0x202a)), "a" + string(rune(0x2066)),
				"a" + string(rune(0x2069)), "a" + string(rune(0x200e)), "a" + string(rune(0x200f)), "a" + string(rune(0x061c)),
			}}
		}, []string{
			controlIssue("hooks.post_unpack[0]", "value", 0x2029),
			controlIssue("hooks.post_unpack[1]", "value", 0x202a),
			controlIssue("hooks.post_unpack[2]", "value", 0x2066),
			controlIssue("hooks.post_unpack[3]", "value", 0x2069),
			controlIssue("hooks.post_unpack[4]", "value", 0x200e),
			controlIssue("hooks.post_unpack[5]", "value", 0x200f),
			controlIssue("hooks.post_unpack[6]", "value", 0x061c),
		}},
		{"env var value with bidi control, tab still allowed", func(m *Manifest) {
			m.EnvVars = map[string]string{"A": "a\tb" + string(rune(0x202e)), "B": "a\tb"}
		}, []string{controlIssue("env_vars.A", "value", 0x202e)}},
		{"invisible characters in hooks", func(m *Manifest) {
			m.Hooks = &Hooks{PostUnpack: []string{
				"rm -rf ./build" + string(rune(0x200b)), string(rune(0xfeff)) + "echo ok",
				"echo ok" + string(rune(0xe0041)), "echo " + technologist,
			}}
		}, []string{
			controlIssue("hooks.post_unpack[0]", "value", 0x200b),
			controlIssue("hooks.post_unpack[1]", "value", 0xfeff),
			controlIssue("hooks.post_unpack[2]", "value", 0xe0041),
			controlIssue("hooks.post_unpack[3]", "value", 0x200d),
		}},
		{"soft hyphen in free text", func(m *Manifest) { m.Valise.Name = ptr("api" + string(rune(0xad)) + "prod") },
			[]string{controlIssue("valise.name", "value", 0xad)}},
		{"emoji joiner sequence in free text", func(m *Manifest) {
			m.Git = &Git{Name: ptr("Jane " + technologist)}
			m.Valise.Name = ptr(technologist + " workstation")
		}, nil},
	}
	runValidateCases(t, cases)

	// Issues are printed to the terminal: they must never carry the raw
	// characters they report.
	for _, tc := range cases {
		m := base()
		tc.mutate(&m)
		for _, line := range render(m.Validate()) {
			if strings.ContainsFunc(line, isUnsafe) {
				t.Errorf("%s: issue contains a raw unsafe character: %q", tc.name, line)
			}
		}
	}
}

func TestValidateIPZones(t *testing.T) {
	const zones = `zones like "%eth0" are not allowed`
	runValidateCases(t, []validateCase{
		{"addresses without zone", func(m *Manifest) {
			m.Ports = &Ports{Listen: []Listen{{Port: ptr[int64](80), Bind: ptr("fe80::1")}}}
			from := sshRule()
			from.From = ptr("fe80::/10")
			m.Firewall = &Firewall{Tool: ptr("ufw"), Rules: []FirewallRule{from}}
			m.Network = &Network{DNS: []string{"fe80::1"}, Hosts: []HostEntry{{IP: ptr("fe80::2"), Names: []string{"db"}}}}
		}, nil},
		{"zones", func(m *Manifest) {
			m.Ports = &Ports{Listen: []Listen{{Port: ptr[int64](80), Bind: ptr("fe80::1%eth0")}}}
			addr, prefix := sshRule(), sshRule()
			addr.From = ptr("fe80::1%eth0")
			prefix.From = ptr("fe80::%eth0/64")
			m.Firewall = &Firewall{Tool: ptr("ufw"), Rules: []FirewallRule{addr, prefix}}
			m.Network = &Network{
				DNS:   []string{"fe80::1%eth0", "10.0.0.1%1"},
				Hosts: []HostEntry{{IP: ptr("fe80::1%x 6.6.6.6 github.com"), Names: []string{"db"}}},
			}
		}, []string{
			`ports.listen[0].bind: invalid IP address "fe80::1%eth0"; ` + zones,
			`firewall.rules[0].from: invalid source "fe80::1%eth0"; ` + zones,
			`firewall.rules[1].from: invalid source "fe80::%eth0/64"; ` + zones,
			`network.dns[0]: invalid IP address "fe80::1%eth0"; ` + zones,
			`network.dns[1]: invalid IP address "10.0.0.1%1"; ` + zones,
			`network.hosts[0].ip: invalid IP address "fe80::1%x 6.6.6.6 github.com"; ` + zones,
		}},
	})
}

func TestIssuesHasErrors(t *testing.T) {
	if (Issues{{Severity: Warning}}).HasErrors() {
		t.Error("warnings only: HasErrors() = true")
	}
	if !(Issues{{Severity: Warning}, {Severity: Error}}).HasErrors() {
		t.Error("with an error: HasErrors() = false")
	}
}

func TestQuoteKey(t *testing.T) {
	tests := map[string]string{"node": "node", "API_TOKEN": "API_TOKEN", "a.b": `"a.b"`, "": `""`, "my dir": `"my dir"`}
	for in, want := range tests {
		if got := QuoteKey(in); got != want {
			t.Errorf("QuoteKey(%q) = %q, want %q", in, got, want)
		}
	}
}
