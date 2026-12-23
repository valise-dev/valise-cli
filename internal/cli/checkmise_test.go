package cli

import (
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/valise-dev/valise-cli/internal/plan"
)

// miseHome is the file system of a user whose global mise config asks for
// node lts, pnpm 9 and opentofu latest, with node 22.11.0 (and its lts
// alias), pnpm 10.2.0 and opentofu 1.9.0 installed.
func miseHome(config string) fstest.MapFS {
	dir := &fstest.MapFile{Mode: fs.ModeDir | 0o755}
	installs := "home/me/.local/share/mise/installs/"
	fsys := fstest.MapFS{
		installs + "node/22.11.0":    dir,
		installs + "node/lts":        dir,
		installs + "node/.mise.meta": &fstest.MapFile{},
		installs + "pnpm/10.2.0":     dir,
		installs + "opentofu/1.9.0":  dir,
	}
	if config != "" {
		fsys["home/me/.config/mise/config.toml"] = &fstest.MapFile{Data: []byte(config)}
	}
	return fsys
}

// managersHome is the file system of a user without mise, with node 22
// from nvm, python 3.12 from pyenv and go 1.27 installed by hand.
func managersHome() fstest.MapFS {
	dir := &fstest.MapFile{Mode: fs.ModeDir | 0o755}
	return fstest.MapFS{
		"home/me/.nvm/alias/default":                   &fstest.MapFile{Data: []byte("22\n")},
		"home/me/.nvm/versions/node/v22.11.0/bin/node": &fstest.MapFile{Mode: 0o755},
		"home/me/.pyenv/version":                       &fstest.MapFile{Data: []byte("3.12.4\n")},
		"home/me/.pyenv/versions/3.12.4":               dir,
		"usr/local/go/VERSION":                         &fstest.MapFile{Data: []byte("go1.27.5\n")},
	}
}

const miseUserConfig = "[tools]\nnode = \"lts\"\npnpm = \"9\"\nopentofu = \"latest\"\n"

func TestCheckMise(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		content    string // after the [valise] section, from line 4
		fsys       fs.FS
		env        map[string]string
		machine    fakeMachine
		wantCode   int
		wantStdout []string
		wantStderr []string
	}{
		{
			name:     "matches",
			content:  "[mise.tools]\nnode = \"lts\"\nopentofu = \"latest\"\n",
			fsys:     miseHome(miseUserConfig),
			wantCode: ExitOK,
			wantStdout: []string{
				"{file} is valid",
				"",
				"mise tools:",
				"  node      ok (22.11.0)",
				"  opentofu  ok (1.9.0)",
				"",
				"This machine matches the file.",
			},
		},
		{
			name: "differs",
			content: "[tools]\nnode = \"lts\"\nripgrep = \"latest\"\n\n" +
				"[mise.tools]\nnode = \"lts\"\npnpm = \"latest\"\nopentofu = \"1.9\"\ngo = \"1.27\"\nbun = \"latest\"\n\"npm:prettier\" = \"3\"\n",
			fsys: miseHome(miseUserConfig),
			machine: fakeMachine{paths: map[string]string{
				"node": "/home/me/.local/share/mise/shims/node", "rg": "/home/me/.local/share/mise/shims/rg",
			}},
			wantCode: ExitMachineDiffers,
			wantStdout: []string{
				"{file} is valid (2 warnings)",
				"",
				"Tools:",
				"  node     managed by mise (node found at /home/me/.local/share/mise/shims/node)",
				"  ripgrep  not managed (package ripgrep is not installed; rg found at /home/me/.local/share/mise/shims/rg)",
				"",
				"mise tools:",
				"  bun       missing (requested latest)",
				"  go        missing (requested 1.27)",
				"  node      ok (22.11.0)",
				`  opentofu  not in the mise config (requested 1.9, installed 1.9.0; the mise config has "latest")`,
				`  pnpm      not in the mise config (requested latest, installed 10.2.0; the mise config has "9")`,
				"",
				"This machine differs from the file: 4 mise tools.",
			},
			wantStderr: []string{
				`warning: {file}:9:1: mise.tools.node: also in [tools]; it would be installed twice`,
				`warning: {file}:14:1: mise.tools."npm:prettier": explicit mise backends are not supported; ` +
					`use a mise registry short name such as "node"; the entry is skipped`,
				"warning: tools.ripgrep: package ripgrep is not installed, but rg was found at /home/me/.local/share/mise/shims/rg",
			},
		},
		{
			name: "found via a version manager",
			content: "[tools]\nnode = \"lts\"\nripgrep = \"latest\"\n\n" +
				"[mise.tools]\nnode = \"22\"\npython = \"3.12\"\ngo = \"1.27\"\n",
			fsys: managersHome(),
			machine: fakeMachine{paths: map[string]string{
				"node": "/home/me/.nvm/versions/node/v22.11.0/bin/node", "rg": "/usr/local/bin/rg",
			}},
			wantCode: ExitMachineDiffers,
			wantStdout: []string{
				"{file} is valid (1 warning)",
				"",
				"Tools:",
				"  node     found via nvm (/home/me/.nvm/versions/node/v22.11.0/bin/node); [mise] would manage it after unpack",
				"  ripgrep  not managed (package ripgrep is not installed; rg found at /usr/local/bin/rg)",
				"",
				"mise tools:",
				"  go      missing (requested 1.27; found installed by hand at /usr/local/go/VERSION)",
				"  node    missing (requested 22; found via nvm at /home/me/.nvm/alias/default)",
				"  python  missing (requested 3.12; found via pyenv at /home/me/.pyenv/version)",
				"",
				"This machine differs from the file: 3 mise tools.",
			},
			wantStderr: []string{
				`warning: {file}:9:1: mise.tools.node: also in [tools]; it would be installed twice`,
				"warning: tools.node: package nodejs-26 is not installed, but node was found via nvm at /home/me/.nvm/versions/node/v22.11.0/bin/node",
				"warning: tools.ripgrep: package ripgrep is not installed, but rg was found at /usr/local/bin/rg",
			},
		},
		{
			name:     "found via a version manager, not in PATH and not in [mise]",
			content:  "[tools]\nnode = \"lts\"\n",
			fsys:     managersHome(),
			wantCode: ExitMachineDiffers,
			wantStdout: []string{
				"{file} is valid",
				"",
				"Tools:",
				"  node  missing (package nodejs-26; found via nvm at /home/me/.nvm/alias/default)",
				"",
				"This machine differs from the file: 1 tool.",
			},
		},
		{
			name:     "found via a version manager, in PATH, not in [mise]",
			content:  "[tools]\nnode = \"lts\"\n",
			fsys:     managersHome(),
			machine:  fakeMachine{paths: map[string]string{"node": "/home/me/.nvm/versions/node/v22.11.0/bin/node"}},
			wantCode: ExitOK,
			wantStdout: []string{
				"{file} is valid",
				"",
				"Tools:",
				"  node  found via nvm (/home/me/.nvm/versions/node/v22.11.0/bin/node); package nodejs-26 is not installed",
				"",
				"This machine matches the file.",
			},
			wantStderr: []string{
				"warning: tools.node: package nodejs-26 is not installed, but node was found via nvm at /home/me/.nvm/versions/node/v22.11.0/bin/node",
			},
		},
		{
			name:     "found via a version manager, another node in PATH",
			content:  "[tools]\nnode = \"lts\"\n",
			fsys:     managersHome(),
			machine:  fakeMachine{paths: map[string]string{"node": "/usr/local/bin/node"}},
			wantCode: ExitOK,
			wantStdout: []string{
				"{file} is valid",
				"",
				"Tools:",
				"  node  not managed (package nodejs-26 is not installed; node found at /usr/local/bin/node)",
				"",
				"This machine matches the file.",
			},
			wantStderr: []string{
				"warning: tools.node: package nodejs-26 is not installed, but node was found at /usr/local/bin/node",
			},
		},
		{
			name:     "no mise config",
			content:  "[mise.tools]\nnode = \"22\"\ndeno = \"2\"\n",
			fsys:     miseHome(""),
			wantCode: ExitMachineDiffers,
			wantStdout: []string{
				"{file} is valid",
				"",
				"mise tools:",
				"  deno  missing (requested 2)",
				"  node  not in the mise config (requested 22, installed 22.11.0; the mise config does not have it)",
				"",
				"This machine differs from the file: 2 mise tools.",
			},
		},
		{
			name:     "files moved by the environment",
			content:  "[mise.tools]\nnode = \"20\"\n",
			fsys:     fstest.MapFS{"etc/mise.toml": &fstest.MapFile{Data: []byte("[tools]\nnode = \"20\"\n")}, "data/installs/node/20.18.1": &fstest.MapFile{Mode: fs.ModeDir}},
			env:      map[string]string{"MISE_GLOBAL_CONFIG_FILE": "/etc/mise.toml", "MISE_DATA_DIR": "/data"},
			wantCode: ExitOK,
			wantStdout: []string{
				"{file} is valid",
				"",
				"mise tools:",
				"  node  ok (20.18.1)",
				"",
				"This machine matches the file.",
			},
		},
		{
			name:     "config unreadable",
			content:  "[tools]\ngit = \"latest\"\n\n[mise.tools]\nnode = \"lts\"\n",
			fsys:     fstest.MapFS{"home/me/.config/mise/config.toml": &fstest.MapFile{Mode: fs.ModeNamedPipe}},
			machine:  fakeMachine{installed: map[plan.Query]string{{Name: "git"}: "1:2.47.3-0+deb13u1"}},
			wantCode: ExitError,
			wantStdout: []string{
				"{file} is valid",
				"",
				"Tools:",
				"  git  ok (1:2.47.3-0+deb13u1)",
				"",
				"mise tools:",
				"  node  not checked (see the error)",
				"",
				"Could not compare everything; see the errors.",
			},
			wantStderr: []string{
				"error: mise: could not read the files of mise: read /home/me/.config/mise/config.toml: not a regular file",
			},
		},
		{
			name:     "installs unreadable",
			content:  "[mise.tools]\nnode = \"lts\"\n",
			fsys:     fstest.MapFS{"home/me/.local/share/mise/installs/node": &fstest.MapFile{Data: []byte("x")}},
			wantCode: ExitError,
			wantStdout: []string{
				"{file} is valid",
				"",
				"mise tools:",
				"  node  not checked (see the error)",
				"",
				"Could not compare everything; see the errors.",
			},
			wantStderr: []string{
				"error: mise.tools.node: read /home/me/.local/share/mise/installs/node: not a directory",
			},
		},
		{
			name:     "names from the machine are escaped",
			content:  "[mise.tools]\nnode = \"lts\"\n",
			fsys:     fstest.MapFS{"home/me/.local/share/mise/installs/node/22.1\x1b[2J": &fstest.MapFile{Mode: fs.ModeDir}},
			wantCode: ExitMachineDiffers,
			wantStdout: []string{
				"{file} is valid",
				"",
				"mise tools:",
				`  node  not in the mise config (requested lts, installed 22.1\x1b[2J; the mise config does not have it)`,
				"",
				"This machine differs from the file: 1 mise tool.",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n\n"+tt.content)
			env := map[string]string{"HOME": "/home/me"}
			for k, v := range tt.env {
				env[k] = v
			}
			deps := dependencies{
				catalog: fakeCatalog, platform: fixedPlatform(trixieSystemd), machine: machineOf(tt.machine),
				userFiles: tt.fsys, getenv: func(k string) string { return env[k] },
			}
			r := runWith(t, deps, "check", "-f", path)
			if r.code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", r.code, tt.wantCode)
			}
			if want := lines(tt.wantStdout, path); r.stdout != want {
				t.Errorf("stdout:\n%s\nwant:\n%s", r.stdout, want)
			}
			if want := lines(tt.wantStderr, path); r.stderr != want {
				t.Errorf("stderr:\n%s\nwant:\n%s", r.stderr, want)
			}
		})
	}
}

func TestCheckMiseWithoutUserFiles(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n\n[mise.tools]\nnode = \"lts\"\n")
	deps := dependencies{catalog: fakeCatalog, platform: fixedPlatform(trixieSystemd), machine: machineOf(fakeMachine{})}
	r := runWith(t, deps, "check", "-f", path)
	want := lines([]string{"error: mise: could not read the files of mise: " +
		"the mise config and data directory are not known: $HOME is not an absolute path"}, path)
	if r.code != ExitError || r.stderr != want {
		t.Errorf("exit code = %d, stderr:\n%s\nwant %d and:\n%s", r.code, r.stderr, ExitError, want)
	}
}
