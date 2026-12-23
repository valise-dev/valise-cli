package toolscan

import (
	"slices"
	"testing"
)

func TestManual(t *testing.T) {
	t.Parallel()
	runDetector(t, scanner.manual, []detectorCase{
		{"nothing", nil, map[string]node{}, nil},
		{"go and node", nil, map[string]node{
			goVersionFile:   file("go1.27.5\ntime 2026-12-01T00:00:00Z\n"),
			nodeProgram:     file("ELF"),
			nodeVersionFile: file("#ifndef SRC_NODE_VERSION_H_\n#define NODE_MAJOR_VERSION 22\n#define NODE_MINOR_VERSION 11\n"),
		}, []string{"manual go 1.27 " + goVersionFile, "manual node 22 " + nodeVersionFile}},
		{"node header without the program", nil, map[string]node{nodeVersionFile: file("#define NODE_MAJOR_VERSION 22\n")}, nil},
		{"node program without the header", nil, map[string]node{nodeProgram: file("ELF")},
			[]string{"manual node  " + nodeProgram + " problem=node_version.h is missing, so the version is not known"}},
		{"node linked into nvm is not manual", nil, map[string]node{
			nodeProgram:     link("/home/u/.nvm/versions/node/v22.11.0/bin/node"),
			nodeVersionFile: file("#define NODE_MAJOR_VERSION 22\n"),
		}, nil},
		{"node linked elsewhere is manual", nil, map[string]node{
			nodeProgram:     link("../lib/node-v22/bin/node"),
			nodeVersionFile: file("# define NODE_MAJOR_VERSION 22\r\n"),
		}, []string{"manual node 22 " + nodeVersionFile}},
		{"header without the define", nil, map[string]node{nodeProgram: file("ELF"), nodeVersionFile: file("#define NODE_MAJOR_VERSION x\n")},
			[]string{"manual node  " + nodeVersionFile + " problem=no NODE_MAJOR_VERSION"}},
		{"odd go version", nil, map[string]node{goVersionFile: file("devel go1.28-abc\n")},
			[]string{"manual go  " + goVersionFile + " problem=the first line is not a go version"}},
		{"go version unreadable", nil, map[string]node{goVersionFile: failing(errDenied)},
			[]string{"manual go  " + goVersionFile + " problem=permission denied"}},
	})
}

func TestParseNodeVersionH(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"#define NODE_MAJOR_VERSION 24\n":                             "24",
		"  #  define\tNODE_MAJOR_VERSION   022  \n":                   "22",
		"#define NODE_MINOR_VERSION 1\n#define NODE_MAJOR_VERSION 20": "20",
		"#define NODE_MAJOR_VERSION 22 // x\n":                        "",
		"#define NODE_MAJOR_VERSIONS 22\n":                            "",
		"":                                                            "",
	} {
		got, ok := parseNodeVersionH(in)
		if got != want || ok != (want != "") {
			t.Errorf("parseNodeVersionH(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}

var commands = map[string]string{
	"rg": "ripgrep", "terraform": "terraform", "gh": "github-cli", "mise": "mise", "kubectl": "kubectl",
	"ruff": "ruff", "fd": "fd", "fzf": "fzf", "BAD": "Not Valid", "aws": "aws-cli", "helm": "helm",
}

func TestLoose(t *testing.T) {
	t.Parallel()
	const local = "/home/u/.local/bin"
	const cargo = "/home/u/.cargo/bin"
	const gobin = "/home/u/go/bin"
	cases := []detectorCase{
		{"nothing", nil, map[string]node{}, nil},
		{"programs", nil, map[string]node{
			local + "/terraform": file("ELF"),
			local + "/gh":        link("/home/u/apps/gh/bin/gh"),
			local + "/kubectl":   link("/usr/bin/kubectl"),
			local + "/fzf":       link("/usr/local/fzf/bin/fzf"),
			local + "/node":      link("/home/u/.nvm/versions/node/v22.11.0/bin/node"),
			local + "/ruff":      link("../share/pipx/venvs/ruff/bin/ruff"),
			local + "/mise":      file("ELF"),
			local + "/fd":        dir(),
			local + "/BAD":       file("x"),
			local + "/unknown":   file("x"),
			cargo + "/rg":        file("ELF"),
			gobin + "/terraform": file("ELF"),
		}, []string{
			"binary fzf latest " + local + "/fzf unchecked",
			"binary github-cli latest " + local + "/gh notes=found as the program gh unchecked",
			"binary terraform latest " + local + "/terraform unchecked",
			"binary ripgrep latest " + cargo + "/rg notes=found as the program rg unchecked",
		}},
		{"link into mise", map[string]string{"MISE_DATA_DIR": "/m"}, map[string]node{local + "/rg": link("/m/installs/ripgrep/14/rg")}, nil},
		{"CARGO_HOME and GOBIN", map[string]string{"CARGO_HOME": "/c", "GOBIN": "/g"}, map[string]node{
			"/c/bin/rg": file("ELF"), "/g/terraform": file("ELF"), cargo + "/gh": file("ELF"),
		}, []string{
			"binary ripgrep latest /c/bin/rg notes=found as the program rg unchecked",
			"binary terraform latest /g/terraform unchecked",
		}},
		{"GOPATH", map[string]string{"GOPATH": "/gp:/other"}, map[string]node{"/gp/bin/terraform": file("ELF")},
			[]string{"binary terraform latest /gp/bin/terraform unchecked"}},
		{"unreadable directory", nil, map[string]node{local: failingDir(errDenied)},
			[]string{"binary   " + local + " problem=permission denied"}},
		{"uv tools are reported", nil, map[string]node{
			local + "/rg":        link("/home/u/.local/share/uv/tools/ripgrep/bin/rg"),
			local + "/terraform": link("../share/uv/tools/terraform/bin/terraform"),
			cargo + "/rg":        file("ELF"),
		}, []string{
			"uv ripgrep  /home/u/.local/share/uv/tools problem=" + UvToolProblem,
			"uv terraform  /home/u/.local/share/uv/tools problem=" + UvToolProblem,
		}},
		{"UV_TOOL_DIR and XDG_DATA_HOME", map[string]string{"UV_TOOL_DIR": "/uvt", "XDG_DATA_HOME": "/data"}, map[string]node{
			local + "/rg":        link("/uvt/ripgrep/bin/rg"),
			local + "/terraform": link("/data/uv/tools/terraform/bin/terraform"),
		}, []string{
			"uv ripgrep  /uvt problem=" + UvToolProblem,
			"binary terraform latest " + local + "/terraform unchecked",
		}},
		{"relative UV_TOOL_DIR is ignored", map[string]string{"UV_TOOL_DIR": "uvt"}, map[string]node{
			local + "/rg": link("/home/u/.local/share/uv/tools/ripgrep/bin/rg"),
		}, []string{"uv ripgrep  /home/u/.local/share/uv/tools problem=" + UvToolProblem}},
		{"/usr/local/bin", nil, map[string]node{
			localBinDir + "/aws":       link("/usr/local/aws-cli/v2/current/bin/aws"),
			localBinDir + "/kubectl":   file("ELF"),
			localBinDir + "/terraform": link("../Cellar/terraform/1.9.0/bin/terraform"),
			localBinDir + "/helm":      link("/Applications/Docker.app/Contents/Resources/bin/helm"),
			localBinDir + "/fzf":       link("/usr/bin/fzf"),
			localBinDir + "/gh":        link("/usr/local/lib/node_modules/gh/bin/gh"),
			localBinDir + "/rg":        file("ELF"),
			local + "/rg":              file("ELF"),
		}, []string{
			"binary ripgrep latest " + local + "/rg notes=found as the program rg unchecked",
			"binary aws-cli latest " + localBinDir + "/aws notes=found as the program aws unchecked",
			"binary kubectl latest " + localBinDir + "/kubectl unchecked",
		}},
		{"links out of WSL are reported", nil, map[string]node{
			localBinDir + "/kubectl":   link("/mnt/wsl/docker-desktop/cli-tools/usr/local/bin/kubectl"),
			localBinDir + "/helm":      link("/mnt/c/Program Files/Docker/Docker/resources/bin/helm"),
			localBinDir + "/terraform": link("/mnt/D/tools/terraform"),
			localBinDir + "/aws":       link("/usr/local/aws-cli/v2/current/bin/aws"),
			localBinDir + "/gh":        link("/mnt/data/gh/bin/gh"),
			localBinDir + "/fzf":       link("/mntc/fzf"),
		}, []string{
			"binary aws-cli latest " + localBinDir + "/aws notes=found as the program aws unchecked",
			"binary fzf latest " + localBinDir + "/fzf unchecked",
			"binary github-cli latest " + localBinDir + "/gh notes=found as the program gh unchecked",
			"binary helm  " + localBinDir + "/helm problem=" + WSLProblem,
			"binary kubectl  " + localBinDir + "/kubectl problem=" + WSLProblem,
			"binary terraform  " + localBinDir + "/terraform problem=" + WSLProblem,
		}},
		{"unreadable /usr/local/bin", nil, map[string]node{localBinDir: failingDir(errDenied)},
			[]string{"binary   " + localBinDir + " problem=permission denied"}},
	}
	runDetector(t, func(s scanner) []Detection { return s.loose(commands) }, cases)
	runDetector(t, func(s scanner) []Detection { return s.loose(nil) }, []detectorCase{
		{"no list", nil, map[string]node{local + "/terraform": file("ELF")}, nil},
	})
}

func TestGlobals(t *testing.T) {
	t.Parallel()
	runDetector(t, func(s scanner) []Detection { return append(s.npm(), s.pipx()...) }, []detectorCase{
		{"nothing", nil, map[string]node{}, nil},
		{"npm and pipx", map[string]string{"NPM_CONFIG_PREFIX": "/home/u/.npm-packages"}, map[string]node{
			"/home/u/.npm-packages/lib/node_modules/prettier/package.json":       file("{}"),
			"/home/u/.npm-packages/lib/node_modules/@biomejs/biome/package.json": file("{}"),
			"/home/u/.npm-packages/lib/node_modules/npm/package.json":            file("{}"),
			"/home/u/.npm-packages/lib/node_modules/.bin/prettier":               link("../prettier/bin"),
			"/home/u/.npm-packages/lib/node_modules/.package-lock.json":          file("{}"),
			"/home/u/.npm-packages/lib/node_modules/Bad Name/package.json":       file("{}"),
			"/home/u/.local/share/pipx/venvs/black/pyvenv.cfg":                   file(""),
			"/home/u/.local/share/pipx/venvs/.trash/x":                           file(""),
		}, []string{
			"npm npm:@biomejs/biome  /home/u/.npm-packages/lib/node_modules problem=" + GlobalProblem,
			"npm npm:prettier  /home/u/.npm-packages/lib/node_modules problem=" + GlobalProblem,
			"pipx pipx:black  /home/u/.local/share/pipx/venvs problem=" + GlobalProblem,
		}},
		{"npm-global and PIPX_HOME", map[string]string{"PIPX_HOME": "/p"}, map[string]node{
			"/home/u/.npm-global/lib/node_modules/eslint/package.json": file("{}"),
			"/p/venvs/poetry/pyvenv.cfg":                               file(""),
		}, []string{
			"npm npm:eslint  /home/u/.npm-global/lib/node_modules problem=" + GlobalProblem,
			"pipx pipx:poetry  /p/venvs problem=" + GlobalProblem,
		}},
		{"node installed by hand", nil, map[string]node{
			"/usr/local/lib/node_modules/typescript/package.json": file("{}"),
			"/usr/local/lib/node_modules/corepack/package.json":   file("{}"),
		}, []string{"npm npm:typescript  /usr/local/lib/node_modules problem=" + GlobalProblem}},
		{"prefix /usr/local once", map[string]string{"NPM_CONFIG_PREFIX": "/usr/local"}, map[string]node{
			"/usr/local/lib/node_modules/typescript/package.json": file("{}"),
		}, []string{"npm npm:typescript  /usr/local/lib/node_modules problem=" + GlobalProblem}},
	})
}

// TestLooseLinkIntoUsrLocal checks that /usr/local, read for the npm
// globals, is not a directory of a version manager: a program linked into
// it is still a loose one.
func TestLooseLinkIntoUsrLocal(t *testing.T) {
	t.Parallel()
	s := scanner{fsys: newFS(map[string]node{
		"/home/u/.local/bin/terraform":  link("/usr/local/bin/terraform"),
		"/usr/local/lib/node_modules/x": dir(),
	}), env: env(nil)}
	got := briefs(s.loose(map[string]string{"terraform": "terraform"}))
	if want := []string{"binary terraform latest /home/u/.local/bin/terraform unchecked"}; !slices.Equal(got, want) {
		t.Errorf("detections\n got: %q\nwant: %q", got, want)
	}
}

func TestScanNeverReadsNpmrc(t *testing.T) {
	t.Parallel()
	fsys := newFS(map[string]node{
		"/home/u/.npmrc":                           file("//registry.npmjs.org/:_authToken=x"),
		"/home/u/.nvm/alias/default":               file("22"),
		"/home/u/.npm-global/lib/node_modules/x/a": file(""),
		"/home/u/.local/bin/terraform":             file("ELF"),
	})
	Scan(fsys, env(nil), Options{Commands: commands})
	if slices.Contains(fsys.reads, "/home/u/.npmrc") {
		t.Error("Scan read ~/.npmrc")
	}
}

func TestScanDirs(t *testing.T) {
	t.Parallel()
	fsys := newFS(map[string]node{
		"/home/u/.nvm/alias/default":               file("22"),
		"/home/u/.local/share/fnm/aliases/default": link("/home/u/.local/share/fnm/node-versions/v20.1.0/installation"),
		"/home/u/.rustup/settings.toml":            file(`default_toolchain = "stable"`),
		goVersionFile:                              file("go1.27.5"),
		nodeProgram:                                file("ELF"),
		nodeVersionFile:                            file("#define NODE_MAJOR_VERSION 24\n"),
		"/home/u/.local/bin/terraform":             file("ELF"),
		"/home/u/.tool-versions":                   file("ruby system\n"),
	})
	got := map[string][]string{}
	for _, d := range Scan(fsys, env(map[string]string{"CARGO_HOME": "/c"}), Options{Commands: commands}) {
		got[string(d.Source)+" "+d.Tool] = d.Dirs
	}
	want := map[string][]string{
		"nvm node": {"/home/u/.nvm"},
		"fnm node": {"/home/u/.local/share/fnm", "/home/u/.fnm", "/home/u/.local/state/fnm_multishells",
			"/home/u/Library/Caches/fnm_multishells"},
		"rustup rust":      {"/home/u/.rustup", "/c/bin"},
		"manual go":        {"/usr/local/go", "/usr/local/bin/go"},
		"manual node":      {nodeProgram},
		"binary terraform": {"/home/u/.local/bin/terraform"},
		"asdf ruby":        nil,
	}
	for k, w := range want {
		if !slices.Equal(got[k], w) {
			t.Errorf("Dirs of %s = %q, want %q", k, got[k], w)
		}
	}
}
