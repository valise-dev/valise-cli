package userconf_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/userconf"
)

func TestResolve(t *testing.T) {
	t.Parallel()
	loop := map[string]node{"/a": link("/b"), "/b": link("/a")}
	chain := map[string]node{"/l0": dir()}
	for i := 1; i <= 41; i++ {
		chain[fmt.Sprintf("/l%d", i)] = link(fmt.Sprintf("l%d", i-1))
	}
	tests := []struct {
		name    string
		nodes   map[string]node
		path    string
		want    string
		exists  bool
		wantErr string
	}{
		{name: "plain dir", nodes: map[string]node{"/home/jane": dir()}, path: "/home/jane", want: "/home/jane", exists: true},
		{name: "root", path: "/", want: "/", exists: true},
		{name: "missing tail kept", nodes: map[string]node{"/home/jane": dir()}, path: "/home/jane/a/b", want: "/home/jane/a/b"},
		{
			name:  "absolute link",
			nodes: map[string]node{"/home/jane/code": link("/data/code"), "/data/code": dir()},
			path:  "/home/jane/code/go", want: "/data/code/go",
		},
		{
			name:  "relative link with ..",
			nodes: map[string]node{"/home/jane/.bashrc": link("dotfiles/../dots/bashrc"), "/home/jane/dots/bashrc": file("x"), "/home/jane/dotfiles": dir()},
			path:  "/home/jane/.bashrc", want: "/home/jane/dots/bashrc", exists: true,
		},
		{
			name:  ".. after a link goes up from its destination",
			nodes: map[string]node{"/home/jane/l": link("/srv/a/b"), "/srv/a/b": dir(), "/srv/a/c": dir()},
			path:  "/home/jane/l/../c", want: "/srv/a/c", exists: true,
		},
		{name: "loop", nodes: loop, path: "/a", wantErr: "too many levels of symbolic links"},
		{name: "40 links", nodes: chain, path: "/l40", want: "/l0", exists: true},
		{name: "41 links", nodes: chain, path: "/l41", wantErr: "too many levels of symbolic links"},
		{name: "file on the way", nodes: map[string]node{"/home/f": file("x")}, path: "/home/f/x", wantErr: "/home/f is not a directory"},
		{name: "missing then ..", path: "/nope/../etc", wantErr: "does not exist"},
		{name: "relative", path: "home", wantErr: "not an absolute path"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, info, err := userconf.Resolve(newFS(tt.nodes), tt.path)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Resolve() error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want || (info != nil) != tt.exists {
				t.Errorf("Resolve() = %q, %v, %v; want %q, exists %v", got, info, err, tt.want, tt.exists)
			}
		})
	}
}

func TestPlanFolders(t *testing.T) {
	t.Parallel()
	darwin := context()
	darwin.GOOS = "darwin"
	darwin.Home = "/Users/jane"
	noHome := context()
	noHome.Home = ""
	noHost := context()
	noHost.Templates.HostName = ""
	tests := []struct {
		name     string
		folders  map[string]string
		ctx      userconf.Context
		nodes    map[string]node
		want     []userconf.Folder
		wantErrs map[string]string
	}{
		{
			name:    "home, templates, exists and create",
			folders: map[string]string{"code": "~/code", "notes": "{{ user.home }}/notes/{{ host.name }}", "home": "~", "www": "/var/www/app"},
			ctx:     context(),
			nodes:   map[string]node{"/home/jane/code": dir()},
			want: []userconf.Folder{
				{Name: "home", Raw: "~", Path: "/home/jane", Resolved: "/home/jane", State: userconf.FolderExists},
				{Name: "code", Raw: "~/code", Path: "/home/jane/code", Resolved: "/home/jane/code", State: userconf.FolderExists},
				{Name: "notes", Raw: "{{ user.home }}/notes/{{ host.name }}", Path: "/home/jane/notes/box", Resolved: "/home/jane/notes/box"},
				{Name: "www", Raw: "/var/www/app", Path: "/var/www/app", Resolved: "/var/www/app"},
			},
		},
		{
			name:     "not a directory",
			folders:  map[string]string{"code": "~/code"},
			ctx:      context(),
			nodes:    map[string]node{"/home/jane/code": file("x")},
			wantErrs: map[string]string{"folders.code": "/home/jane/code exists and is not a directory"},
		},
		{
			name:     "link into /etc",
			folders:  map[string]string{"cfg": "~/cfg"},
			ctx:      context(),
			nodes:    map[string]node{"/home/jane/cfg": link("/etc/app")},
			wantErrs: map[string]string{"folders.cfg": "/home/jane/cfg resolves to /etc/app, inside a system directory (/etc); folders cannot be system paths"},
		},
		{
			name:    "darwin /private/var is /var",
			folders: map[string]string{"www": "/var/www/app"},
			ctx:     darwin,
			nodes:   map[string]node{"/var": link("private/var"), "/private/var/www": dir()},
			want:    []userconf.Folder{{Name: "www", Raw: "/var/www/app", Path: "/var/www/app", Resolved: "/var/www/app"}},
		},
		{
			name:     "darwin /private/etc refused",
			folders:  map[string]string{"cfg": "~/cfg"},
			ctx:      darwin,
			nodes:    map[string]node{"/Users/jane/cfg": link("/private/etc/x")},
			wantErrs: map[string]string{"folders.cfg": "resolves to /etc/x, inside a system directory (/etc)"},
		},
		{
			name:     "linux /private refused",
			folders:  map[string]string{"cfg": "~/cfg"},
			ctx:      context(),
			nodes:    map[string]node{"/home/jane/cfg": link("/private/var/x")},
			wantErrs: map[string]string{"folders.cfg": "inside a system directory (/private)"},
		},
		{
			name:     "empty HOME",
			folders:  map[string]string{"code": "~/code"},
			ctx:      noHome,
			wantErrs: map[string]string{"folders.code": "the home directory is not known"},
		},
		{
			name:     "template without value",
			folders:  map[string]string{"code": "/srv/{{ host.name }}"},
			ctx:      noHost,
			wantErrs: map[string]string{"folders.code": "{{ host.name }} has no value on this machine"},
		},
		{
			name:     "user name with ..",
			folders:  map[string]string{"code": "/srv/{{ user.name }}/x"},
			ctx:      func() userconf.Context { c := context(); c.Templates.UserName = ".."; return c }(),
			wantErrs: map[string]string{"folders.code": `must not contain ".."`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, issues := userconf.PlanFolders(tt.folders, tt.ctx, newFS(tt.nodes))
			if !slices.Equal(got, tt.want) {
				t.Errorf("folders =\n%+v\nwant\n%+v", got, tt.want)
			}
			assertIssues(t, issues, tt.wantErrs)
		})
	}
}

// assertIssues checks that issues are errors with the paths of want, each
// holding its text.
func assertIssues(t *testing.T, issues manifest.Issues, want map[string]string) {
	t.Helper()
	if len(issues) != len(want) {
		t.Errorf("issues = %+v, want %v", issues, want)
	}
	for _, is := range issues {
		if is.Severity != manifest.Error || !strings.Contains(is.Message, want[is.Path]) || want[is.Path] == "" {
			t.Errorf("issue %+v, want error %q", is, want[is.Path])
		}
	}
}

func TestApplyFolders(t *testing.T) {
	t.Parallel()
	ctx := context()
	m := newFS(map[string]node{"/home/jane/code": dir()})
	folders, issues := userconf.PlanFolders(map[string]string{"a": "~/code", "b": "~/new/deep", "c": "~/moved", "d": "~/file"}, ctx, m)
	if len(issues) != 0 {
		t.Fatal(issues)
	}
	// After the plan: ~/moved becomes a link elsewhere, ~/file a file.
	m.nodes["/home/jane/moved"] = link("/srv/other")
	m.nodes["/home/jane/file"] = file("x")
	results := userconf.ApplyFolders(folders, ctx, m, m)
	got := map[string]string{}
	for _, r := range results {
		switch {
		case r.Err != nil:
			got[r.Folder.Name] = "error: " + r.Err.Error()
		case r.Created:
			got[r.Folder.Name] = "created"
		default:
			got[r.Folder.Name] = "present"
		}
	}
	want := map[string]string{
		"a": "present",
		"b": "created",
		"c": "error: /home/jane/moved now resolves to /srv/other, not /home/jane/moved as planned",
		"d": "error: /home/jane/file exists and is not a directory",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("folder %s: %q, want %q", k, got[k], v)
		}
	}
	if !slices.Equal(m.mkdirs, []string{"/home/jane/new/deep"}) {
		t.Errorf("MkdirAll calls = %q", m.mkdirs)
	}
	m.writeErr = errors.New("permission denied")
	delete(m.nodes, "/home/jane/new/deep")
	results = userconf.ApplyFolders(folders[1:2], ctx, m, m)
	if results[0].Err == nil || results[0].Created {
		t.Errorf("result with a failing MkdirAll = %+v", results[0])
	}
}

func TestRiskyReason(t *testing.T) {
	t.Parallel()
	groups := map[string][]string{
		"code into every program": {"LD_PRELOAD", "ld_library_path", "DYLD_INSERT_LIBRARIES"},
		"git configuration":       {"GIT_CONFIG_GLOBAL", "GIT_CONFIG_COUNT"},
		"shell starts": {
			"BASH_ENV", "ENV", "PROMPT_COMMAND", "PS1", "IFS", "ZDOTDIR", "CDPATH",
			"PROMPT", "PROMPT2", "PROMPT3", "PROMPT4", "RPROMPT", "RPS1", "RPS2", "SPROMPT",
		},
		"which programs run": {"PATH", "HOME", "SHELL", "TMPDIR"},
		"language runtime": {
			"NODE_OPTIONS", "PYTHONPATH", "PERL5OPT", "RUBYOPT", "JAVA_TOOL_OPTIONS", "_JAVA_OPTIONS", "GOFLAGS",
			"GCONV_PATH", "PYTHONWARNINGS", "PYTHONUSERBASE", "NODE_REPL_EXTERNAL_MODULE", "LUA_INIT", "RUSTC_WRAPPER",
			"RUSTC", "RUSTC_WORKSPACE_WRAPPER", "CARGO_BUILD_RUSTC", "CARGO_BUILD_RUSTC_WRAPPER", "LUA_INIT_5_4", "LUA_PATH", "LUA_CPATH", "LUA_PATH_5_4", "LUA_CPATH_5_4",
		},
		"uses OpenSSL":        {"OPENSSL_CONF", "OPENSSL_MODULES", "OPENSSL_ENGINES"},
		"their configuration": {"XDG_CONFIG_HOME", "XDG_CONFIG_DIRS", "XDG_DATA_HOME", "XDG_DATA_DIRS"},
		"Homebrew":            {"HOMEBREW_BOTTLE_DOMAIN", "HOMEBREW_API_DOMAIN", "HOMEBREW_CORE_GIT_REMOTE"},
		"locale data":         {"LOCPATH", "locpath", "NLSPATH", "PATH_LOCALE"},
		"for git, ssh or sudo": {
			"GIT_SSH_COMMAND", "GIT_ASKPASS", "SSH_AUTH_SOCK", "SUDO_ASKPASS",
			"GIT_EXTERNAL_DIFF", "GIT_PAGER", "GIT_EDITOR", "GIT_SEQUENCE_EDITOR",
		},
		"less opens": {"LESSOPEN", "LESSCLOSE"},
		"mise":       {"MISE_DATA_DIR", "MISE_CONFIG_FILE", "MISE_GLOBAL_CONFIG_FILE", "MISE_SHIMS_DIR", "mise_env"},
		"TLS certificates": {
			"HTTPS_PROXY", "http_proxy", "all_proxy", "SSL_CERT_FILE", "NODE_TLS_REJECT_UNAUTHORIZED",
			"GIT_SSL_NO_VERIFY", "GIT_SSL_CAINFO", "GIT_SSL_CAPATH",
		},
		"packages and modules": {
			"GOPROXY", "GOSUMDB", "GONOSUMDB", "GONOSUMCHECK", "GOINSECURE", "GOTOOLCHAIN",
			"NPM_CONFIG_REGISTRY", "npm_config_registry", "NPM_CONFIG_PREFIX",
			"PIP_INDEX_URL", "PIP_EXTRA_INDEX_URL", "PIP_TRUSTED_HOST", "PIP_CONFIG_FILE", "UV_INDEX_URL",
			"UV_INDEX", "UV_DEFAULT_INDEX", "UV_EXTRA_INDEX_URL", "UV_INSECURE_HOST", "UV_CONFIG_FILE",
			"UV_FIND_LINKS", "PIP_FIND_LINKS", "UV_PYTHON_INSTALL_MIRROR",
		},
	}
	for want, names := range groups {
		for _, name := range names {
			if r := userconf.RiskyReason(name); !strings.Contains(r, want) {
				t.Errorf("RiskyReason(%s) = %q, want the reason with %q", name, r, want)
			}
		}
	}
	for _, name := range []string{"EDITOR", "VISUAL", "PAGER", "MANPAGER", "LANG", "GOPATH", "GOPRIVATE", "JAVA_HOME", "API_KEYX", "NO_PROXY", "PATHS", "PROMPTS", "MISE", "XMISE_DATA_DIR", "XDG_CACHE_HOME", "HOMEBREW", "LUA", "PIPX_HOME", "CARGO_HOME"} {
		if r := userconf.RiskyReason(name); r != "" {
			t.Errorf("RiskyReason(%s) = %q, want none", name, r)
		}
	}
}
