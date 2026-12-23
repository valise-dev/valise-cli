package toolscan

import (
	"slices"
	"strings"
	"testing"
)

type detectorCase struct {
	name  string
	vars  map[string]string
	nodes map[string]node
	want  []string
}

// runDetector runs the detector of s chosen by pick on each case.
func runDetector(t *testing.T, pick func(scanner) []Detection, cases []detectorCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := scanner{fsys: newFS(tc.nodes), env: env(tc.vars)}
			if got := briefs(pick(s)); !slices.Equal(got, tc.want) {
				t.Errorf("detections\n got: %q\nwant: %q", got, tc.want)
			}
		})
	}
}

const nvmDir = "/home/u/.nvm"

func TestNvm(t *testing.T) {
	t.Parallel()
	const def = nvmDir + "/alias/default"
	versions := map[string]node{
		nvmDir + "/versions/node/v20.18.1": dir(),
		nvmDir + "/versions/node/v22.11.0": dir(),
		nvmDir + "/versions/node/v22.1.0":  dir(),
		nvmDir + "/versions/node/README":   file("x"),
		nvmDir + "/versions/node/garbage":  dir(),
	}
	with := func(extra map[string]node) map[string]node {
		m := map[string]node{}
		for k, v := range versions {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	runDetector(t, scanner.nvm, []detectorCase{
		{"not installed", nil, map[string]node{}, nil},
		{"version", nil, with(map[string]node{def: file("22\n")}),
			[]string{"nvm node 22 " + def + " notes=also installed: 20"}},
		{"full version", nil, with(map[string]node{def: file("v20.18.1")}),
			[]string{"nvm node 20 " + def + " notes=also installed: 22"}},
		{"lts star", nil, with(map[string]node{def: file("lts/*\n")}),
			[]string{"nvm node lts " + def + " notes=also installed: 22, 20"}},
		{"node is latest", nil, map[string]node{def: file("node")},
			[]string{"nvm node latest " + def}},
		{"lts codename from its alias file", nil, map[string]node{def: file("lts/iron"), nvmDir + "/alias/lts/iron": file("v20.18.1\n")},
			[]string{"nvm node 20 " + def}},
		{"lts codename without its alias file", nil, map[string]node{def: file("lts/jod")},
			[]string{"nvm node 22 " + def}},
		{"unknown lts codename", nil, map[string]node{def: file("lts/zzz")},
			[]string{`nvm node  ` + def + ` problem=default alias: it points to an unknown LTS line`}},
		{"alias chain", nil, map[string]node{def: file("work"), nvmDir + "/alias/work": file("lts/*")},
			[]string{"nvm node lts " + def}},
		{"alias loop", nil, map[string]node{def: file("a"), nvmDir + "/alias/a": file("b"), nvmDir + "/alias/b": file("a")},
			[]string{"nvm node  " + def + " problem=default alias: more than 4 aliases in a row"}},
		{"missing alias", nil, map[string]node{def: file("work")},
			[]string{`nvm node  ` + def + ` problem=default alias: it points to a missing alias`}},
		{"alias that is a link is not followed", nil, map[string]node{def: file("work"), nvmDir + "/alias/work": link("/etc/hostname"), "/etc/hostname": file("22")},
			[]string{`nvm node  ` + def + ` problem=default alias: it points to an alias that is not a regular file`}},
		{"lts alias that is a link is not followed", nil, map[string]node{def: file("lts/iron"), nvmDir + "/alias/lts/iron": link("/etc/hostname"), "/etc/hostname": file("22")},
			[]string{`nvm node  ` + def + ` problem=default alias: it points to an alias that is not a regular file`}},
		{"alias that cannot be read", nil, map[string]node{def: file("work"), nvmDir + "/alias/work": failing(errDenied)},
			[]string{`nvm node  ` + def + ` problem=default alias: permission denied`}},
		{"alias with a path is refused", nil, map[string]node{def: file("../../../etc/passwd")},
			[]string{"nvm node  " + def + " problem=default alias: the alias is not a node version"}},
		{"system", nil, with(map[string]node{def: file("system")}),
			[]string{"nvm node  " + def + " problem=the default alias is system: the node of the system is used notes=also installed: 22, 20"}},
		{"iojs", nil, map[string]node{def: file("iojs")},
			[]string{"nvm node  " + def + " problem=default alias: io.js is not translated to [mise]"}},
		{"no default", nil, with(nil),
			[]string{"nvm node 22 " + nvmDir + "/versions/node notes=no default alias; the newest installed version | also installed: 20"}},
		{"oversized alias", nil, map[string]node{def: file(strings.Repeat("x", MaxFileSize+1))},
			[]string{"nvm node  " + def + " problem=default alias: too large"}},
		{"unreadable versions", nil, map[string]node{nvmDir + "/versions/node": failingDir(errDenied)},
			[]string{"nvm node  " + nvmDir + " problem=versions/node: permission denied"}},
		{"NVM_DIR", map[string]string{"NVM_DIR": "/opt/nvm"}, map[string]node{"/opt/nvm/alias/default": file("18")},
			[]string{"nvm node 18 /opt/nvm/alias/default"}},
		{"relative NVM_DIR is ignored", map[string]string{"NVM_DIR": "nvm"}, map[string]node{def: file("18"), "nvm/alias/default": file("20")},
			[]string{"nvm node 18 " + def}},
	})
}

func TestParseNvmAlias(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in   string
		want nvmAlias
	}{
		{"22", nvmAlias{aliasVersion, "22"}},
		{"v22.11.0\n", nvmAlias{aliasVersion, "22"}},
		{" 022 ", nvmAlias{aliasVersion, "22"}},
		{"stable", nvmAlias{kind: aliasLatest}},
		{"lts/*", nvmAlias{kind: aliasLTS}},
		{"lts/hydrogen", nvmAlias{aliasCodename, "hydrogen"}},
		{"lts/-1", nvmAlias{aliasInvalid, "the LTS alias is not translated to [mise]"}},
		{"lts/../x", nvmAlias{aliasInvalid, "the LTS alias is not translated to [mise]"}},
		{"system", nvmAlias{kind: aliasSystem}},
		{"my_alias-2", nvmAlias{aliasOther, "my_alias-2"}},
		{".hidden", nvmAlias{aliasInvalid, "the alias is not a node version"}},
		{"", nvmAlias{aliasInvalid, "the alias is empty"}},
	} {
		if got := parseNvmAlias(tc.in); got != tc.want {
			t.Errorf("parseNvmAlias(%q) = %+v, want %+v", tc.in, got, tc.want)
		}
	}
}

func TestFnm(t *testing.T) {
	t.Parallel()
	const fnmDir = "/home/u/.local/share/fnm"
	const def = fnmDir + "/aliases/default"
	runDetector(t, scanner.fnm, []detectorCase{
		{"not installed", nil, map[string]node{}, nil},
		{"default link", nil, map[string]node{
			def: link(fnmDir + "/node-versions/v22.11.0/installation"),
			fnmDir + "/node-versions/v22.11.0/installation": dir(),
			fnmDir + "/node-versions/v20.1.0/installation":  dir(),
		}, []string{"fnm node 22 " + def + " notes=also installed: 20"}},
		{"relative link", nil, map[string]node{def: link("../node-versions/v18.20.0/installation")},
			[]string{"fnm node 18 " + def}},
		{"link outside is only read", nil, map[string]node{def: link("/etc/shadow")},
			[]string{"fnm node  " + def + " problem=the default alias does not point to a node version"}},
		{"not a link", nil, map[string]node{def: dir()},
			[]string{"fnm node  " + def + " problem=default alias: not a symbolic link"}},
		{"no default", nil, map[string]node{fnmDir + "/node-versions/v20.1.0/installation": dir()},
			[]string{"fnm node 20 " + fnmDir + "/node-versions notes=no default alias; the newest installed version"}},
		{"FNM_DIR", map[string]string{"FNM_DIR": "/srv/fnm"}, map[string]node{"/srv/fnm/aliases/default": link("/srv/fnm/node-versions/v24.0.0/installation")},
			[]string{"fnm node 24 /srv/fnm/aliases/default"}},
		{"XDG_DATA_HOME", map[string]string{"XDG_DATA_HOME": "/data"}, map[string]node{"/data/fnm/aliases/default": link("/data/fnm/node-versions/v24.0.0/installation")},
			[]string{"fnm node 24 /data/fnm/aliases/default"}},
		{"legacy ~/.fnm", nil, map[string]node{"/home/u/.fnm/aliases/default": link("/home/u/.fnm/node-versions/v20.3.0/installation")},
			[]string{"fnm node 20 /home/u/.fnm/aliases/default"}},
		{"~/.local/share/fnm before ~/.fnm", nil, map[string]node{
			def:                            link(fnmDir + "/node-versions/v22.1.0/installation"),
			"/home/u/.fnm/aliases/default": link("/home/u/.fnm/node-versions/v20.3.0/installation"),
		}, []string{"fnm node 22 " + def}},
		{"FNM_DIR hides ~/.fnm", map[string]string{"FNM_DIR": "/srv/fnm"}, map[string]node{
			"/home/u/.fnm/aliases/default": link("/home/u/.fnm/node-versions/v20.3.0/installation"),
		}, nil},
	})
}

func TestVolta(t *testing.T) {
	t.Parallel()
	const v = "/home/u/.volta"
	const platform = v + "/tools/user/platform.json"
	runDetector(t, scanner.volta, []detectorCase{
		{"not installed", nil, map[string]node{}, nil},
		{"defaults", nil, map[string]node{
			platform:                        file(`{"node":{"runtime":"22.11.0","npm":null},"pnpm":"9.15.0","yarn":null}`),
			v + "/tools/image/node/22.11.0": dir(),
			v + "/tools/image/node/20.1.0":  dir(),
			v + "/tools/image/pnpm/9.15.0":  dir(),
			v + "/tools/image/yarn/1.22.19": dir(),
			v + "/tools/image/yarn/4.5.0":   dir(),
		}, []string{
			"volta node 22 " + platform + " notes=also installed: 20",
			"volta pnpm 9 " + platform,
			"volta yarn 4 " + v + "/tools/image/yarn notes=no default version; the newest installed version | also installed: 1",
		}},
		{"invalid json", nil, map[string]node{platform: file(`{"node":`), v + "/tools/image/node/22.11.0": dir()},
			[]string{"volta node 22 " + v + "/tools/image/node notes=platform.json: not valid JSON; the newest installed version"}},
		{"invalid default", nil, map[string]node{platform: file(`{"node":{"runtime":"22.x"}}`)},
			[]string{`volta node  ` + platform + ` problem=default: version "22.x" is not translated to [mise]`}},
		{"unsafe default is not shown", nil, map[string]node{platform: file(`{"node":{"runtime":"$(id)"}}`)},
			[]string{`volta node  ` + platform + ` problem=default: version (unreadable) is not translated to [mise]`}},
		{"VOLTA_HOME", map[string]string{"VOLTA_HOME": "/v"}, map[string]node{"/v/tools/image/pnpm/10.0.0": dir()},
			[]string{"volta pnpm 10 /v/tools/image/pnpm notes=no default version; the newest installed version"}},
	})
}
