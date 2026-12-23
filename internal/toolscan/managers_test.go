package toolscan

import (
	"reflect"
	"strings"
	"testing"
)

func TestPyenv(t *testing.T) {
	t.Parallel()
	const root = "/home/u/.pyenv"
	const version = root + "/version"
	installed := map[string]node{
		root + "/versions/3.12.4":          dir(),
		root + "/versions/3.11.9":          dir(),
		root + "/versions/3.12.1":          dir(),
		root + "/versions/pypy3.10-7.3.12": dir(),
	}
	with := func(k string, n node) map[string]node {
		m := map[string]node{k: n}
		for k, v := range installed {
			m[k] = v
		}
		return m
	}
	runDetector(t, scanner.pyenv, []detectorCase{
		{"not installed", nil, map[string]node{}, nil},
		{"global version", nil, with(version, file("# comment\n3.12.4\n")),
			[]string{"pyenv python 3.12 " + version + " notes=also installed: 3.11"}},
		{"several versions", nil, with(version, file("3.11.9 3.12.4\n")),
			[]string{"pyenv python 3.11 " + version + " notes=only the first version is captured; 1 more left out | also installed: 3.12"}},
		{"system", nil, with(version, file("system\n")),
			[]string{"pyenv python  " + version + " problem=the global version is system: the python of the system is used notes=also installed: 3.12, 3.11"}},
		{"not cpython", nil, map[string]node{version: file("pypy3.10-7.3.12")},
			[]string{`pyenv python  ` + version + ` problem=version "pypy3.10-7.3.12" is not translated to [mise]`}},
		{"no version file", nil, installed,
			[]string{"pyenv python 3.12 " + root + "/versions notes=no global version; the newest installed version | also installed: 3.11"}},
		{"empty version file", nil, with(version, file("\n# none\n")),
			[]string{"pyenv python 3.12 " + root + "/versions notes=the global version file is empty; the newest installed version | also installed: 3.11"}},
		{"unreadable", nil, map[string]node{version: failing(errDenied)},
			[]string{"pyenv python  " + version + " problem=permission denied"}},
		{"oversized", nil, map[string]node{version: file(strings.Repeat("3", MaxFileSize+1))},
			[]string{"pyenv python  " + version + " problem=too large"}},
		{"PYENV_ROOT", map[string]string{"PYENV_ROOT": "/opt/pyenv"}, map[string]node{"/opt/pyenv/version": file("3.13.1")},
			[]string{"pyenv python 3.13 /opt/pyenv/version"}},
	})
}

func TestRbenvAndGoenv(t *testing.T) {
	t.Parallel()
	runDetector(t, scanner.rbenv, []detectorCase{
		{"rbenv", nil, map[string]node{"/home/u/.rbenv/version": file("3.3.6\n")},
			[]string{"rbenv ruby 3.3 /home/u/.rbenv/version"}},
		{"RBENV_ROOT", map[string]string{"RBENV_ROOT": "/r"}, map[string]node{"/r/versions/3.4.1": dir()},
			[]string{"rbenv ruby 3.4 /r/versions notes=no global version; the newest installed version"}},
	})
	runDetector(t, scanner.goenv, []detectorCase{
		{"goenv", nil, map[string]node{"/home/u/.goenv/version": file("1.23.4\n")},
			[]string{"goenv go 1.23 /home/u/.goenv/version"}},
	})
}

func TestAsdf(t *testing.T) {
	t.Parallel()
	const tv = "/home/u/.tool-versions"
	content := strings.Join([]string{
		"# global tools",
		"nodejs 22.11.0 20.18.1",
		"golang 1.23.4 # comment",
		"python 3.12.4",
		"java temurin-21.0.5+11.0.LTS",
		"terraform 1.9.8",
		"ruby system",
		"rust ref:abc123",
		"Bad_Name 1.0",
		"kubectl",
		"helm 3.x.y",
		"my-plugin 1.2.0",
		"",
	}, "\n")
	known := func(s scanner) []Detection { return s.asdf([]string{"terraform", "helm", "kubectl"}) }
	unknown := " notes=" + asdfUnknownNote + " unchecked"
	runDetector(t, known, []detectorCase{
		{"no file", nil, map[string]node{}, nil},
		{"entries", nil, map[string]node{tv: file(content)}, []string{
			"asdf node 22 " + tv + " notes=only the first version is captured; 1 more left out",
			"asdf go 1.23 " + tv,
			"asdf python 3.12 " + tv,
			"asdf java 21 " + tv + " notes=vendor temurin dropped; mise installs its default java",
			"asdf terraform 1 " + tv,
			"asdf ruby  " + tv + " problem=line 7: system: the ruby of the system is used",
			"asdf rust  " + tv + " problem=line 8: ref: and path: versions are not translated to [mise]",
			"asdf   " + tv + " problem=line 9: the tool is not a mise registry short name",
			"asdf kubectl  " + tv + " problem=line 10: no version",
			`asdf helm  ` + tv + ` problem=line 11: version "3.x.y" is not translated to [mise]`,
			"asdf my-plugin 1 " + tv + unknown,
		}},
		{"names not known are unchecked", nil, map[string]node{tv: file("terraform 1.9.8\nnode 22\naws-cli 2.0\n")}, []string{
			"asdf terraform 1 " + tv,
			"asdf node 22 " + tv,
			"asdf aws-cli 2 " + tv + unknown,
		}},
		{"link to a dotfiles repository is followed", nil, map[string]node{tv: link("/home/u/dotfiles/tool-versions"), "/home/u/dotfiles/tool-versions": file("deno 2.1.4\n")},
			[]string{"asdf deno 2 " + tv}},
		{"relative home reads nothing", nil, nil, nil},
	})
	s := scanner{fsys: newFS(map[string]node{"x/.tool-versions": file("deno 2")}), env: Env{Home: "x"}}
	if got := s.asdf(nil); got != nil {
		t.Errorf("asdf() with a relative home = %q, want nothing", briefs(got))
	}
}

func TestParseToolVersions(t *testing.T) {
	t.Parallel()
	got := parseToolVersions("node 22 20\r\n\n  # c\npython\t3.12 # x\nlone\n")
	want := []toolVersionsLine{
		{Line: 1, Name: "node", Versions: []string{"22", "20"}},
		{Line: 4, Name: "python", Versions: []string{"3.12"}},
		{Line: 5, Name: "lone", Versions: []string{}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseToolVersions() = %+v, want %+v", got, want)
	}
}

func TestSDKMAN(t *testing.T) {
	t.Parallel()
	const c = "/home/u/.sdkman/candidates"
	runDetector(t, scanner.sdkman, []detectorCase{
		{"not installed", nil, map[string]node{}, nil},
		{"candidates", nil, map[string]node{
			c + "/java/current":   link("21.0.5-tem"),
			c + "/gradle/current": link(c + "/gradle/8.11.1"),
			c + "/maven/current":  link("/somewhere/else/3.9.9"),
			c + "/kotlin/2.1.0":   dir(),
			c + "/scala/current":  link("3.5.2"),
		}, []string{
			"sdkman java 21 " + c + "/java/current notes=vendor tem dropped; mise installs its default java",
			"sdkman gradle 8 " + c + "/gradle/current",
			"sdkman maven 3 " + c + "/maven/current",
		}},
		{"current is a directory", nil, map[string]node{c + "/java/current/bin/java": file("x")},
			[]string{"sdkman java  " + c + "/java/current problem=not a symbolic link"}},
		{"odd target", nil, map[string]node{c + "/java/current": link("/x/$(id)")},
			[]string{"sdkman java  " + c + "/java/current problem=current does not point to a version"}},
		{"SDKMAN_DIR", map[string]string{"SDKMAN_DIR": "/s"}, map[string]node{"/s/candidates/java/current": link("17.0.13-zulu")},
			[]string{"sdkman java 17 /s/candidates/java/current notes=vendor zulu dropped; mise installs its default java"}},
	})
}

func TestRustup(t *testing.T) {
	t.Parallel()
	const settings = "/home/u/.rustup/settings.toml"
	runDetector(t, scanner.rustup, []detectorCase{
		{"not installed", nil, map[string]node{}, nil},
		{"stable", nil, map[string]node{settings: file("version = \"12\"\ndefault_toolchain = \"stable-x86_64-unknown-linux-gnu\"\n\n[overrides]\n")},
			[]string{"rustup rust stable " + settings}},
		{"version", nil, map[string]node{settings: file(`default_toolchain = "1.83.0-x86_64-unknown-linux-gnu"`)},
			[]string{"rustup rust 1.83 " + settings}},
		{"dated nightly", nil, map[string]node{settings: file(`default_toolchain = "nightly-2026-01-02-aarch64-apple-darwin"`)},
			[]string{"rustup rust nightly " + settings + " notes=the date of the toolchain is dropped"}},
		{"custom toolchain", nil, map[string]node{settings: file(`default_toolchain = "my toolchain"`)},
			[]string{"rustup rust  " + settings + " problem=the default toolchain is not a channel or a version"}},
		{"no default", nil, map[string]node{settings: file(`version = "12"`)}, nil},
		{"invalid toml", nil, map[string]node{settings: file(`default_toolchain = "secret`)},
			[]string{"rustup rust  " + settings + " problem=not valid TOML"}},
		{"RUSTUP_HOME", map[string]string{"RUSTUP_HOME": "/r"}, map[string]node{"/r/settings.toml": file(`default_toolchain = "beta"`)},
			[]string{"rustup rust beta /r/settings.toml"}},
	})
}

func TestNormalise(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		tool, in, want, note string
		bad                  bool
	}{
		{tool: "node", in: "v22.11.0", want: "22"},
		{tool: "node", in: "lts", want: "lts"},
		{tool: "python", in: "3", want: "3"},
		{tool: "python", in: "3.13.0rc1", bad: true},
		{tool: "go", in: "1.027.5", want: "1.27"},
		{tool: "rust", in: "nightly", want: "nightly"},
		{tool: "node", in: "nightly", bad: true},
		{tool: "java", in: "openjdk-21", want: "21", note: "vendor openjdk dropped; mise installs its default java"},
		{tool: "java", in: "8.0.432-tem", want: "8", note: "vendor tem dropped; mise installs its default java"},
		{tool: "java", in: "21", want: "21"},
		{tool: "java", in: "graalvm-community-23.0.1", want: "23", note: "vendor graalvm-community dropped; mise installs its default java"},
		{tool: "java", in: "-21", bad: true},
		{tool: "node", in: "99999999999", bad: true},
	} {
		got, note, p := normalise(tc.tool, tc.in)
		if tc.bad {
			if p == "" {
				t.Errorf("normalise(%q, %q) = %q, want a problem", tc.tool, tc.in, got)
			}
			continue
		}
		if got != tc.want || note != tc.note || p != "" {
			t.Errorf("normalise(%q, %q) = %q, %q, %q; want %q, %q", tc.tool, tc.in, got, note, p, tc.want, tc.note)
		}
	}
}
