package catalogfile

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/valise-dev/valise-cli/internal/catalog"
)

const (
	validVersionFile = `version = "2026.11.0"` + "\n"

	validPgdg = `[repo]
id = "pgdg"
name = "PostgreSQL Global Development Group"
homepage = "https://example.org/apt"

[key]
url = "https://example.org/keys/pgdg.asc"
fingerprint = "B97B0AFCAA1A47F044F244A07FCC7D46ACCC4CF8"

[source]
uris = ["https://example.org/apt"]
suite = "{codename}-pgdg"
components = ["main"]
architectures = ["amd64", "arm64"]
codenames = ["bookworm", "trixie"]
`

	validNodesource = `[repo]
id = "nodesource"
name = "NodeSource"

[key]
url = "https://example.org/keys/nodesource.asc"
fingerprint = "6F71F525282841EEDAF851B42F59B5F99B1BE0B4"

[source]
uris = ["https://example.org/node_{major}.x"]
suite = "nodistro"
components = ["main"]
architectures = ["amd64"]
`

	validDockerRepo = `[repo]
id = "docker"
name = "Docker"

[key]
url = "https://example.org/keys/docker.asc"
fingerprint = "9DC858229FC7DD38854AE2D88D81803C0EBFCD88"

[source]
uris = ["https://example.org/linux/{distro}"]
suite = "{codename}"
components = ["stable"]
architectures = ["amd64"]
codenames = ["trixie", "noble"]
`

	validPostgresql = `[tool]
id = "postgresql"
name = "PostgreSQL"
description = "Relational database"
homepage = "https://example.org"
category = "database"

[versions]
default = "latest"
majors = true

[service]
systemd = "postgresql"
brew = "{formula}"

[apt]
package = "postgresql"
versioned = "postgresql-{major}"
repo = "pgdg"

[brew]
formula = "postgresql@18"
versioned = "postgresql@{major}"
`

	validNode = `[tool]
id = "node"
name = "Node.js"
description = "JavaScript runtime"
category = "runtime"
command = "node"

[versions]
majors = true
lts = "26"

[apt]
package = "nodejs"
versioned = "nodejs"
repo = "nodesource"

[brew]
formula = "node"
versioned = "node@{major}"
platforms = ["darwin"]
`

	validDocker = `[tool]
id = "docker"
name = "Docker"
description = "Containers"
category = "container"

[apt]
package = "docker-ce"
latest = "repo"
repo = "docker"

[brew]
formula = "docker-desktop"
cask = true
platforms = ["darwin"]
`

	validNodeEnv = `[env]
id = "node"
title = "Node.js"
description = "JavaScript on the server"

[[group]]
name = "Runtime"
pick = "one"
items = [
  { id = "node", default = true },
]

[[group]]
name = "Containers"
pick = "any"
items = [
  { id = "docker", note = "for local services" },
]
`
)

// validFS returns a small valid catalog.
func validFS() fstest.MapFS {
	return fstest.MapFS{
		"catalog.toml":          {Data: []byte(validVersionFile)},
		"repos/pgdg.toml":       {Data: []byte(validPgdg)},
		"repos/nodesource.toml": {Data: []byte(validNodesource)},
		"repos/docker.toml":     {Data: []byte(validDockerRepo)},
		"tools/postgresql.toml": {Data: []byte(validPostgresql)},
		"tools/node.toml":       {Data: []byte(validNode)},
		"tools/docker.toml":     {Data: []byte(validDocker)},
		"envs/node.toml":        {Data: []byte(validNodeEnv)},
	}
}

// edit is a change to one file of validFS: each old string, which must be
// present, is replaced by its new string. With content set, the file is
// replaced (or added) instead; with remove, it is deleted.
type edit struct {
	file    string
	replace []string // old, new, old, new...
	content string
	remove  bool
}

func apply(t *testing.T, fsys fstest.MapFS, edits []edit) {
	t.Helper()
	for _, e := range edits {
		switch {
		case e.remove:
			delete(fsys, e.file)
			continue
		case e.content != "":
			fsys[e.file] = &fstest.MapFile{Data: []byte(e.content)}
			continue
		}
		f, ok := fsys[e.file]
		if !ok {
			t.Fatalf("edit of missing file %s", e.file)
		}
		data := string(f.Data)
		for i := 0; i+1 < len(e.replace); i += 2 {
			if !strings.Contains(data, e.replace[i]) {
				t.Fatalf("%s does not contain %q", e.file, e.replace[i])
			}
			data = strings.Replace(data, e.replace[i], e.replace[i+1], 1)
		}
		fsys[e.file] = &fstest.MapFile{Data: []byte(data)}
	}
}

// problemLines loads fsys and returns its problems as lines; nil when valid.
func problemLines(t *testing.T, fsys fstest.MapFS) []string {
	t.Helper()
	c, err := Load(fsys)
	if err == nil {
		if c == nil {
			t.Fatal("Load() returned a nil catalog without error")
		}
		return nil
	}
	if c != nil {
		t.Errorf("Load() returned a catalog together with an error")
	}
	var ps catalog.Problems
	if !errors.As(err, &ps) {
		t.Fatalf("Load() error %v is not catalog.Problems", err)
	}
	lines := make([]string, len(ps))
	for i, p := range ps {
		lines[i] = p.Error()
	}
	return lines
}

type loadCase struct {
	name  string
	edits []edit
	want  []string // nil means valid
}

func runLoadCases(t *testing.T, cases []loadCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fsys := validFS()
			apply(t, fsys, tc.edits)
			if got := problemLines(t, fsys); !slices.Equal(got, tc.want) {
				t.Errorf("Load() problems\n got: %q\nwant: %q", got, tc.want)
			}
		})
	}
}

func pg(replace ...string) []edit {
	return []edit{{file: "tools/postgresql.toml", replace: replace}}
}

func node(replace ...string) []edit {
	return []edit{{file: "tools/node.toml", replace: replace}}
}

func dockerTool(replace ...string) []edit {
	return []edit{{file: "tools/docker.toml", replace: replace}}
}

func nodeEnv(replace ...string) []edit {
	return []edit{{file: "envs/node.toml", replace: replace}}
}

func pgdg(replace ...string) []edit {
	return []edit{{file: "repos/pgdg.toml", replace: replace}}
}

const (
	aptRule     = "use lowercase letters, digits and + . -, starting with a letter or digit and ending with a letter, digit or +"
	brewRule    = "use lowercase letters, digits and + . _ @ -, starting and ending with a letter or digit"
	unitRule    = "use letters, digits and @ . _ : -, starting with a letter or digit"
	commandRule = "use a program name of letters, digits and . _ + -, starting with a letter or digit, without a path"
	urlRule     = "use an https:// URL without credentials, query or fragment"
)

func TestLoadValid(t *testing.T) {
	t.Parallel()
	c, err := Load(validFS())
	if err != nil {
		t.Fatalf("Load() error:\n%v", err)
	}
	if c.Version != "2026.11.0" {
		t.Errorf("Version = %q, want 2026.11.0", c.Version)
	}
	if got, want := c.ToolIDs(), []string{"docker", "node", "postgresql"}; !slices.Equal(got, want) {
		t.Errorf("ToolIDs() = %q, want %q", got, want)
	}
	if len(c.Repos) != 3 {
		t.Errorf("len(Repos) = %d, want 3", len(c.Repos))
	}
	n, _ := c.Tool("node")
	if n.Versions.Default != catalog.DefaultLatest {
		t.Errorf("node default = %q, want the implicit %q", n.Versions.Default, catalog.DefaultLatest)
	}
	if n.Command != "node" {
		t.Errorf("node command = %q, want node", n.Command)
	}
	if pg, _ := c.Tool("postgresql"); pg.Command != "" {
		t.Errorf("postgresql command = %q, want none", pg.Command)
	}
	if n.APT.Latest != catalog.LatestFromDistro {
		t.Errorf("node apt.latest = %q, want the implicit %q", n.APT.Latest, catalog.LatestFromDistro)
	}
	if d, _ := c.Tool("docker"); d.APT.Latest != catalog.LatestFromRepo || d.APT.Distro != "" {
		t.Errorf("docker apt.latest, apt.distro = %q, %q; want %q and none", d.APT.Latest, d.APT.Distro, catalog.LatestFromRepo)
	}
	if got, want := c.EnvIDs(), []string{"node"}; !slices.Equal(got, want) {
		t.Errorf("EnvIDs() = %q, want %q", got, want)
	}
	wantEnv := catalog.Env{
		ID: "node", Title: "Node.js", Description: "JavaScript on the server",
		Groups: []catalog.Group{
			{Name: "Runtime", Pick: catalog.PickOne, Items: []catalog.EnvItem{{ID: "node", Default: true}}},
			{Name: "Containers", Pick: catalog.PickAny, Items: []catalog.EnvItem{{ID: "docker", Note: "for local services"}}},
		},
	}
	if env, _ := c.Env("node"); !reflect.DeepEqual(env, wantEnv) {
		t.Errorf("Env(node) = %+v, want %+v", env, wantEnv)
	}
}

func TestLoadToolRules(t *testing.T) {
	t.Parallel()
	const file = "tools/postgresql.toml: "
	runLoadCases(t, []loadCase{
		{"id differs from file name", pg(`id = "postgresql"`, `id = "postgres"`),
			[]string{file + `tool.id: must match the file name "postgresql", got "postgres"`}},
		{"invalid id", pg(`id = "postgresql"`, `id = "Postgre_SQL"`),
			[]string{file + `tool.id: invalid id "Postgre_SQL"; use lowercase letters and digits separated by single hyphens`}},
		{"missing id", pg(`id = "postgresql"`, ``),
			[]string{file + `tool.id: is required`}},
		{"missing name", pg(`name = "PostgreSQL"`, ``),
			[]string{file + `tool.name: is required`}},
		{"name of 80 characters", pg(`name = "PostgreSQL"`, `name = "`+strings.Repeat("ñ", 80)+`"`), nil},
		{"long description", pg(`description = "Relational database"`, `description = "`+strings.Repeat("a", 81)+`"`),
			[]string{file + `tool.description: must be at most 80 characters long, got 81`}},
		{"control character", pg(`description = "Relational database"`, `description = "Relational\tdatabase"`),
			[]string{file + `tool.description: must not contain control characters`}},
		{"http homepage", pg(`homepage = "https://example.org"`, `homepage = "http://example.org"`),
			[]string{file + `tool.homepage: invalid URL "http://example.org"; ` + urlRule}},
		{"homepage with credentials", pg(`homepage = "https://example.org"`, `homepage = "https://user:pw@example.org"`),
			[]string{file + `tool.homepage: invalid URL "https://user:pw@example.org"; ` + urlRule}},
		{"unknown category", pg(`category = "database"`, `category = "databse"`),
			[]string{file + `tool.category: invalid value "databse"; use "runtime", "database", "editor", "container", "vcs", "shell", "utility", "build" or "web-server"`}},
		{"missing category", pg(`category = "database"`, ``),
			[]string{file + `tool.category: is required`}},
		{"command", pg(`category = "database"`, "category = \"database\"\ncommand = \"psql\""), nil},
		{"command with digits and dots", pg(`category = "database"`, "category = \"database\"\ncommand = \"python3.13\""), nil},
		{"empty command", pg(`category = "database"`, "category = \"database\"\ncommand = \"\""),
			[]string{file + `tool.command: must not be empty; remove it when the tool puts no single program in PATH`}},
		{"command with a path", pg(`category = "database"`, "category = \"database\"\ncommand = \"/usr/bin/psql\""),
			[]string{file + `tool.command: invalid command "/usr/bin/psql"; ` + commandRule}},
		{"command starting with dash is an option", pg(`category = "database"`, "category = \"database\"\ncommand = \"-psql\""),
			[]string{file + `tool.command: invalid command "-psql"; ` + commandRule}},
		{"command with a space", pg(`category = "database"`, "category = \"database\"\ncommand = \"psql x\""),
			[]string{file + `tool.command: invalid command "psql x"; ` + commandRule}},
		{"command with a control character", pg(`category = "database"`, "category = \"database\"\ncommand = \"psql\\u0007\""),
			[]string{file + `tool.command: invalid command "psql\a"; ` + commandRule}},
		{"command dot-dot", pg(`category = "database"`, "category = \"database\"\ncommand = \"..\""),
			[]string{file + `tool.command: invalid command ".."; ` + commandRule}},
		{"long command", pg(`category = "database"`, "category = \"database\"\ncommand = \""+strings.Repeat("a", 65)+"\""),
			[]string{file + `tool.command: must be at most 64 characters long, got 65`}},
		{"unknown default", pg(`default = "latest"`, `default = "stable"`),
			[]string{file + `versions.default: invalid value "stable"; use "latest" or "system"`}},
		{"system default", pg(`default = "latest"`, `default = "system"`), nil},
		{"majors without versioned", pg(`versioned = "postgresql-{major}"`, ``, `versioned = "postgresql@{major}"`, ``),
			[]string{file + `versions.majors: requires apt.versioned, brew.versioned, or a [dnf] or [pacman] section`}},
		{"missing apt and brew", []edit{{file: "tools/postgresql.toml", content: "[tool]\nid = \"postgresql\"\nname = \"PostgreSQL\"\ndescription = \"Relational database\"\ncategory = \"database\"\n"}},
			[]string{file + `missing sections [apt], [dnf], [pacman] and [brew]; declare at least one`}},
		{"missing package", pg(`package = "postgresql"`, ``),
			[]string{file + `apt.package: is required`}},
		{"uppercase package", pg(`package = "postgresql"`, `package = "PostgreSQL"`),
			[]string{file + `apt.package: invalid name "PostgreSQL"; ` + aptRule}},
		{"package with shell characters", pg(`package = "postgresql"`, `package = "postgresql;rm"`),
			[]string{file + `apt.package: invalid name "postgresql;rm"; ` + aptRule}},
		{"apt package ending in dash removes it", pg(`package = "postgresql"`, `package = "openssh-server-"`),
			[]string{file + `apt.package: invalid name "openssh-server-"; ` + aptRule}},
		{"apt package starting with dash is an option", pg(`package = "postgresql"`, `package = "-pkg"`),
			[]string{file + `apt.package: invalid name "-pkg"; ` + aptRule}},
		{"apt package with @", pg(`package = "postgresql"`, `package = "pkg@1"`),
			[]string{file + `apt.package: invalid name "pkg@1"; ` + aptRule}},
		{"apt package ending in +", pg(`package = "postgresql"`, `package = "libstdc++"`), nil},
		{"invalid formula", pg(`formula = "postgresql@18"`, `formula = "-postgresql"`),
			[]string{file + `brew.formula: invalid name "-postgresql"; ` + brewRule}},
		{"formula ending in dash", pg(`formula = "postgresql@18"`, `formula = "postgresql-"`),
			[]string{file + `brew.formula: invalid name "postgresql-"; ` + brewRule}},
		{"apt versioned without major", pg(`versioned = "postgresql-{major}"`, `versioned = "postgresql-16"`),
			[]string{file + `apt.versioned: must contain {major}`}},
		{"brew versioned without major", pg(`versioned = "postgresql@{major}"`, `versioned = "postgresql@16"`),
			[]string{file + `brew.versioned: must contain {major}`}},
		{"versioned with another variable", pg(`versioned = "postgresql-{major}"`, `versioned = "postgresql-{major}-{arch}"`),
			[]string{file + `apt.versioned: unknown variable {arch}; use {major}`}},
		{"versioned with doubled braces", pg(`versioned = "postgresql-{major}"`, `versioned = "postgresql-{{major}}"`),
			[]string{file + `apt.versioned: unexpected brace; write variables as {name}`}},
		{"versioned with a stray brace", pg(`versioned = "postgresql@{major}"`, `versioned = "postgresql@{major}}"`),
			[]string{file + `brew.versioned: unexpected brace; write variables as {name}`}},
		{"versioned name checked after expansion", pg(`versioned = "postgresql-{major}"`, `versioned = "postgresql-{major}-"`),
			[]string{file + `apt.versioned: invalid name "postgresql-{major}-"; ` + aptRule}},
		{"versioned with @ in apt", pg(`versioned = "postgresql-{major}"`, `versioned = "postgresql@{major}"`),
			[]string{file + `apt.versioned: invalid name "postgresql@{major}"; ` + aptRule}},
		{"unknown repo", pg(`repo = "pgdg"`, `repo = "pgdgx"`),
			[]string{file + `apt.repo: unknown repository "pgdgx"; add repos/pgdgx.toml or use one of: docker, nodesource, pgdg`}},
		{"repo in brew", pg(`formula = "postgresql@18"`, "formula = \"postgresql@18\"\nrepo = \"pgdg\""),
			[]string{file + `brew.repo: unknown key`}},
		{"unknown platform", pg(`repo = "pgdg"`, "repo = \"pgdg\"\nplatforms = [\"linux\", \"windows\"]"),
			[]string{file + `apt.platforms[1]: invalid value "windows"; use "linux" or "darwin"`}},
		{"unknown brew platform", pg(`versioned = "postgresql@{major}"`, "versioned = \"postgresql@{major}\"\nplatforms = [\"macos\"]"),
			[]string{file + `brew.platforms[0]: invalid value "macos"; use "linux" or "darwin"`}},
		{"duplicate platform", pg(`repo = "pgdg"`, "repo = \"pgdg\"\nplatforms = [\"linux\", \"linux\"]"),
			[]string{file + `apt.platforms[1]: duplicate value "linux"`}},
		{"empty platforms", pg(`repo = "pgdg"`, "repo = \"pgdg\"\nplatforms = []"),
			[]string{file + `apt.platforms: must not be empty; remove it to allow every platform`}},
		{"empty service", pg(`systemd = "postgresql"`, ``, `brew = "{formula}"`, ``),
			[]string{file + `service: set systemd, brew or both, or the service of [dnf] or [pacman]`}},
		{"systemd only", pg(`brew = "{formula}"`, ``), nil},
		{"fixed brew service", pg(`brew = "{formula}"`, `brew = "postgresql@18"`), nil},
		{"invalid unit", pg(`systemd = "postgresql"`, `systemd = "postgresql;reboot"`),
			[]string{file + `service.systemd: invalid unit name "postgresql;reboot"; ` + unitRule}},
		{"unit starting with dash is an option", pg(`systemd = "postgresql"`, `systemd = "--force"`),
			[]string{file + `service.systemd: invalid unit name "--force"; ` + unitRule}},
		{"unit dot-dot", pg(`systemd = "postgresql"`, `systemd = ".."`),
			[]string{file + `service.systemd: invalid unit name ".."; ` + unitRule}},
		{"unit with major", pg(`systemd = "postgresql"`, `systemd = "postgresql@{major}"`),
			[]string{file + `service.systemd: invalid unit name "postgresql@{major}"; ` + unitRule}},
		{"brew service with major", pg(`brew = "{formula}"`, `brew = "postgresql@{major}"`),
			[]string{file + `service.brew: invalid value "postgresql@{major}"; use a fixed name or exactly {formula}`}},
		{"brew service with formula inside", pg(`brew = "{formula}"`, `brew = "{formula}-svc"`),
			[]string{file + `service.brew: invalid value "{formula}-svc"; use a fixed name or exactly {formula}`}},
		{"invalid brew service", pg(`brew = "{formula}"`, `brew = "-redis"`),
			[]string{file + `service.brew: invalid name "-redis"; ` + brewRule}},
		{"unknown key", pg(`category = "database"`, "category = \"database\"\nlicense = \"PostgreSQL\""),
			[]string{file + `tool.license: unknown key`}},
		{"unknown section", pg(`[versions]`, "[install]\nscript = \"x\"\n\n[versions]"),
			[]string{file + `install: unknown key`}},
		{"missing tool section", []edit{{file: "tools/postgresql.toml", content: "[apt]\npackage = \"postgresql\"\n"}},
			[]string{file + `missing section [tool]`}},
	})
}

const (
	dnfRule    = "use letters, digits and + . _ -, starting with a letter or digit and not ending in .rpm"
	pacmanRule = "use lowercase letters, digits and @ . _ + -, not starting with - . or @"
)

// withNative adds sections, such as a [dnf] section, before [brew] in the
// postgresql tool, after the replacements of replace.
func withNative(sections string, replace ...string) []edit {
	return pg(append(slices.Clone(replace), "[brew]", sections+"\n\n[brew]")...)
}

func TestLoadNativeRules(t *testing.T) {
	t.Parallel()
	const file = "tools/postgresql.toml: "
	runLoadCases(t, []loadCase{
		{"dnf and pacman", withNative("[dnf]\npackage = \"postgresql-server\"\nversioned = \"postgresql{major}-server\"\n\n" +
			"[pacman]\npackage = \"postgresql\"\nservice = \"postgresql\""), nil},
		{"dnf only", []edit{{file: "tools/postgresql.toml", content: "[tool]\nid = \"postgresql\"\nname = \"PostgreSQL\"\n" +
			"description = \"Relational database\"\ncategory = \"database\"\n\n[versions]\nmajors = true\n\n" +
			"[service]\n\n[dnf]\npackage = \"postgresql-server\"\nservice = \"postgresql\"\n"}}, nil},
		{"dnf package required", withNative("[dnf]\nversioned = \"postgresql{major}-server\""),
			[]string{file + `dnf.package: is required`}},
		{"dnf package with uppercase and +", withNative("[dnf]\npackage = \"ImageMagick-c++\""), nil},
		{"dnf package starting with dash", withNative("[dnf]\npackage = \"-y\""),
			[]string{file + `dnf.package: invalid name "-y"; ` + dnfRule}},
		{"dnf group", withNative("[dnf]\npackage = \"@development-tools\""),
			[]string{file + `dnf.package: invalid name "@development-tools"; ` + dnfRule}},
		{"dnf glob", withNative("[dnf]\npackage = \"postgresql*\""),
			[]string{file + `dnf.package: invalid name "postgresql*"; ` + dnfRule}},
		{"dnf file path", withNative("[dnf]\npackage = \"/usr/bin/psql\""),
			[]string{file + `dnf.package: invalid name "/usr/bin/psql"; ` + dnfRule}},
		{"dnf versioned without major", withNative("[dnf]\npackage = \"postgresql-server\"\nversioned = \"postgresql17-server\""),
			[]string{file + `dnf.versioned: must contain {major}`}},
		{"dnf invalid unit", withNative("[dnf]\npackage = \"postgresql-server\"\nservice = \"--now\""),
			[]string{file + `dnf.service: invalid unit name "--now"; ` + unitRule}},
		{"dnf unit without a service section", withNative("[dnf]\npackage = \"postgresql-server\"\nservice = \"postgresql\"",
			`[service]`, ``, `systemd = "postgresql"`, ``, `brew = "{formula}"`, ``),
			[]string{file + `dnf.service: requires a [service] section`}},
		{"dnf platforms are unknown", withNative("[dnf]\npackage = \"postgresql-server\"\nplatforms = [\"linux\"]"),
			[]string{file + `dnf.platforms: unknown key`}},
		{"dnf package file", withNative("[dnf]\npackage = \"postgresql-server.rpm\""),
			[]string{file + `dnf.package: invalid name "postgresql-server.rpm"; ` + dnfRule}},
		{"dnf package file in uppercase", withNative("[dnf]\npackage = \"postgresql-server.RPM\""),
			[]string{file + `dnf.package: invalid name "postgresql-server.RPM"; ` + dnfRule}},
		{"dnf versioned package file", withNative("[dnf]\npackage = \"postgresql-server\"\nversioned = \"postgresql{major}.Rpm\""),
			[]string{file + `dnf.versioned: invalid name "postgresql{major}.Rpm"; ` + dnfRule}},
		{"dnf name with rpm inside", withNative("[dnf]\npackage = \"rpm-build\""), nil},
		{"dnf note and reason", withNative("[dnf]\npackage = \"postgresql-server\"\n" +
			"note = \"Fedora installs PostgreSQL from its own repositories.\"\n" +
			"no_service_reason = \"initialise the cluster with postgresql-setup --initdb first\""), nil},
		{"dnf note too long", withNative("[dnf]\npackage = \"postgresql-server\"\nnote = \"" + strings.Repeat("x", 201) + "\""),
			[]string{file + `dnf.note: must be at most 200 characters long, got 201`}},
		{"pacman note with a control character", withNative("[pacman]\npackage = \"postgresql\"\nnote = \"a\\u001bb\""),
			[]string{file + `pacman.note: must not contain control characters`}},
		{"pacman reason with a service", withNative("[pacman]\npackage = \"postgresql\"\nservice = \"postgresql\"\n" +
			"no_service_reason = \"run initdb first\""),
			[]string{file + `pacman.no_service_reason: must not be set with pacman.service`}},
		{"dnf reason without a service section", withNative("[dnf]\npackage = \"postgresql-server\"\nno_service_reason = \"run initdb\"",
			`[service]`, ``, `systemd = "postgresql"`, ``, `brew = "{formula}"`, ``),
			[]string{file + `dnf.no_service_reason: requires a [service] section`}},
		{"pacman leading at", withNative("[pacman]\npackage = \"@base\""),
			[]string{file + `pacman.package: invalid name "@base"; ` + pacmanRule}},
		{"pacman at inside", withNative("[pacman]\npackage = \"lib32-x@y\""), nil},
		{"pacman repository prefix", withNative("[pacman]\npackage = \"extra/postgresql\""),
			[]string{file + `pacman.package: invalid name "extra/postgresql"; ` + pacmanRule}},
		{"pacman uppercase", withNative("[pacman]\npackage = \"PostgreSQL\""),
			[]string{file + `pacman.package: invalid name "PostgreSQL"; ` + pacmanRule}},
		{"pacman leading dot", withNative("[pacman]\npackage = \".hidden\""),
			[]string{file + `pacman.package: invalid name ".hidden"; ` + pacmanRule}},
		{"pacman versioned with another variable", withNative("[pacman]\npackage = \"postgresql\"\nversioned = \"postgresql{codename}\""),
			[]string{file + `pacman.versioned: must contain {major}`}},
		{"service only with pacman", withNative("[pacman]\npackage = \"postgresql\"\nservice = \"postgresql\"",
			`systemd = "postgresql"`, ``, `brew = "{formula}"`, ``), nil},
	})
}

func TestLoadNative(t *testing.T) {
	t.Parallel()
	fsys := validFS()
	apply(t, fsys, withNative("[dnf]\npackage = \"postgresql-server\"\nversioned = \"postgresql{major}-server\"\n"+
		"no_service_reason = \"run postgresql-setup --initdb\"\n\n"+
		"[pacman]\npackage = \"postgresql\"\nservice = \"postgresql\"\nnote = \"a note\""))
	c, err := Load(fsys)
	if err != nil {
		t.Fatalf("Load() error:\n%v", err)
	}
	pg, _ := c.Tool("postgresql")
	if want := (&catalog.NativePackage{
		Package: "postgresql-server", Versioned: "postgresql{major}-server", NoServiceReason: "run postgresql-setup --initdb",
	}); !reflect.DeepEqual(pg.DNF, want) {
		t.Errorf("DNF = %+v, want %+v", pg.DNF, want)
	}
	if want := (&catalog.NativePackage{Package: "postgresql", Service: "postgresql", Note: "a note"}); !reflect.DeepEqual(pg.Pacman, want) {
		t.Errorf("Pacman = %+v, want %+v", pg.Pacman, want)
	}
	if n, _ := c.Tool("node"); n.DNF != nil || n.Pacman != nil {
		t.Errorf("node DNF, Pacman = %+v, %+v; want nil", n.DNF, n.Pacman)
	}
}

func TestLoadAptLatestAndCask(t *testing.T) {
	t.Parallel()
	const file = "tools/docker.toml: "
	runLoadCases(t, []loadCase{
		{"unknown latest", dockerTool(`latest = "repo"`, `latest = "newest"`),
			[]string{file + `apt.latest: invalid value "newest"; use "distro" or "repo"`}},
		{"latest from repo without repo", dockerTool(`repo = "docker"`, ``),
			[]string{file + `apt.latest: "repo" requires apt.repo`}},
		{"latest from distro", dockerTool(`latest = "repo"`, `latest = "distro"`), nil},
		{"distro package", dockerTool(`repo = "docker"`, "repo = \"docker\"\ndistro = \"docker.io\""), nil},
		{"distro package without latest from repo",
			dockerTool(`latest = "repo"`, "latest = \"distro\"\ndistro = \"docker.io\""),
			[]string{file + `apt.distro: only applies when apt.latest is "repo"; otherwise apt.package already comes from the distribution`}},
		{"distro package without repo",
			dockerTool(`latest = "repo"`, `distro = "docker.io"`, `repo = "docker"`, ``),
			[]string{file + `apt.distro: only applies when apt.latest is "repo"; otherwise apt.package already comes from the distribution`}},
		{"invalid distro package", dockerTool(`repo = "docker"`, "repo = \"docker\"\ndistro = \"-docker\""),
			[]string{file + `apt.distro: invalid name "-docker"; ` + aptRule}},
		{"cask without platforms", dockerTool(`platforms = ["darwin"]`, ``),
			[]string{file + `brew.cask: casks are macOS only; set brew.platforms = ["darwin"]`}},
		{"cask on linux", dockerTool(`platforms = ["darwin"]`, `platforms = ["darwin", "linux"]`),
			[]string{file + `brew.cask: casks are macOS only; set brew.platforms = ["darwin"]`}},
	})
}

func TestLoadVersionRules(t *testing.T) {
	t.Parallel()
	const file = "tools/node.toml: "
	runLoadCases(t, []loadCase{
		{"lts not a number", node(`lts = "26"`, `lts = "v26"`),
			[]string{file + `versions.lts: invalid value "v26"; use a major version such as "22"`}},
		{"lts without brew versioned", node(`versioned = "node@{major}"`, ``),
			[]string{file + `versions.lts: requires brew.versioned`}},
		{"major-specific repo without versioned", node(`versioned = "nodejs"`, ``),
			[]string{
				file + `versions.lts: requires apt.versioned`,
				file + `apt.versioned: is required: repository "nodesource" selects the major version in its URIs`,
			}},
		{"versioned without major outside a major-specific repo", node(`repo = "nodesource"`, `repo = "pgdg"`),
			[]string{file + `apt.versioned: must contain {major}`}},
		{"versioned with major in a major-specific repo", node(`versioned = "nodejs"`, `versioned = "nodejs-{major}"`), nil},
		{"latest from a major-specific repo", node(`repo = "nodesource"`, "repo = \"nodesource\"\nlatest = \"repo\""),
			[]string{file + `apt.latest: "repo" needs a repository that is not split by major; "nodesource" selects the major version in its URIs`}},
	})
}

func TestLoadRepoRules(t *testing.T) {
	t.Parallel()
	const file = "repos/pgdg.toml: "
	runLoadCases(t, []loadCase{
		{"id differs from file name", pgdg(`id = "pgdg"`, `id = "postgresql"`),
			[]string{
				file + `repo.id: must match the file name "pgdg", got "postgresql"`,
				`tools/postgresql.toml: apt.repo: unknown repository "pgdg"; add repos/pgdg.toml or use one of: docker, nodesource`,
			}},
		{"invalid id", pgdg(`id = "pgdg"`, `id = "PGDG"`),
			[]string{
				file + `repo.id: invalid id "PGDG"; use lowercase letters and digits separated by single hyphens`,
				`tools/postgresql.toml: apt.repo: unknown repository "pgdg"; add repos/pgdg.toml or use one of: docker, nodesource`,
			}},
		{"missing name", pgdg(`name = "PostgreSQL Global Development Group"`, ``),
			[]string{file + `repo.name: is required`}},
		{"http homepage", pgdg(`homepage = "https://example.org/apt"`, `homepage = "http://example.org/apt"`),
			[]string{file + `repo.homepage: invalid URL "http://example.org/apt"; ` + urlRule}},
		{"http key", pgdg(`url = "https://example.org/keys/pgdg.asc"`, `url = "http://example.org/keys/pgdg.asc"`),
			[]string{file + `key.url: invalid URL "http://example.org/keys/pgdg.asc"; ` + urlRule}},
		{"missing key url", pgdg(`url = "https://example.org/keys/pgdg.asc"`, ``),
			[]string{file + `key.url: is required`}},
		{"variable in key url", pgdg(`url = "https://example.org/keys/pgdg.asc"`, `url = "https://example.org/keys/{codename}.asc"`),
			[]string{file + `key.url: unknown variable {codename}; variables are not allowed here`}},
		{"brace in key url", pgdg(`url = "https://example.org/keys/pgdg.asc"`, `url = "https://example.org/keys/{pgdg.asc"`),
			[]string{file + `key.url: unexpected brace; write variables as {name}`}},
		{"missing fingerprint", pgdg(`fingerprint = "B97B0AFCAA1A47F044F244A07FCC7D46ACCC4CF8"`, ``),
			[]string{file + `key.fingerprint: is required`}},
		{"short fingerprint", pgdg(`B97B0AFCAA1A47F044F244A07FCC7D46ACCC4CF8`, `ACCC4CF8`),
			[]string{file + `key.fingerprint: invalid fingerprint "ACCC4CF8"; use the full 40 uppercase hexadecimal digits, without spaces`}},
		{"lowercase fingerprint", pgdg(`B97B0AFCAA1A47F044F244A07FCC7D46ACCC4CF8`, `b97b0afcaa1a47f044f244a07fcc7d46accc4cf8`),
			[]string{file + `key.fingerprint: invalid fingerprint "b97b0afcaa1a47f044f244a07fcc7d46accc4cf8"; use the full 40 uppercase hexadecimal digits, without spaces`}},
		{"fingerprint with spaces", pgdg(`B97B0AFCAA1A47F044F244A07FCC7D46ACCC4CF8`, `B97B 0AFC AA1A 47F0 44F2 44A0 7FCC 7D46 ACCC 4CF8`),
			[]string{file + `key.fingerprint: invalid fingerprint "B97B 0AFC AA1A 47F0 44F2 44A0 7FCC 7D46 ACCC 4CF8"; use the full 40 uppercase hexadecimal digits, without spaces`}},
		{"no uris", pgdg(`uris = ["https://example.org/apt"]`, `uris = []`),
			[]string{file + `source.uris: must not be empty`}},
		{"http uri", pgdg(`uris = ["https://example.org/apt"]`, `uris = ["https://example.org/apt", "http://example.org/apt"]`),
			[]string{file + `source.uris[1]: invalid URL "http://example.org/apt"; ` + urlRule}},
		{"uri with query", pgdg(`uris = ["https://example.org/apt"]`, `uris = ["https://example.org/apt?x=1"]`),
			[]string{file + `source.uris[0]: invalid URL "https://example.org/apt?x=1"; ` + urlRule}},
		{"uri with credentials", pgdg(`uris = ["https://example.org/apt"]`, `uris = ["https://u:p@example.org/apt"]`),
			[]string{file + `source.uris[0]: invalid URL "https://u:p@example.org/apt"; ` + urlRule}},
		{"duplicate uri", pgdg(`uris = ["https://example.org/apt"]`, `uris = ["https://example.org/apt", "https://example.org/apt"]`),
			[]string{file + `source.uris[1]: duplicate value "https://example.org/apt"`}},
		{"codename in uri", pgdg(`uris = ["https://example.org/apt"]`, `uris = ["https://example.org/{codename}"]`),
			[]string{file + `source.uris[0]: unknown variable {codename}; use {major} or {distro}`}},
		{"missing suite", pgdg(`suite = "{codename}-pgdg"`, ``),
			[]string{file + `source.suite: is required`}},
		{"invalid suite", pgdg(`suite = "{codename}-pgdg"`, `suite = "{codename} main"`),
			[]string{file + `source.suite: invalid suite "{codename} main"; use lowercase letters, digits and . _ -`}},
		{"unknown variable in suite", pgdg(`suite = "{codename}-pgdg"`, `suite = "{release}-pgdg"`),
			[]string{file + `source.suite: unknown variable {release}; use {codename}`}},
		{"doubled braces in suite", pgdg(`suite = "{codename}-pgdg"`, `suite = "{{codename}}-pgdg"`),
			[]string{file + `source.suite: unexpected brace; write variables as {name}`}},
		{"no components", pgdg(`components = ["main"]`, `components = []`),
			[]string{file + `source.components: must not be empty`}},
		{"invalid component", pgdg(`components = ["main"]`, `components = ["main contrib"]`),
			[]string{file + `source.components[0]: invalid component "main contrib"; use lowercase letters, digits and . _ -`}},
		{"duplicate component", pgdg(`components = ["main"]`, `components = ["main", "main"]`),
			[]string{file + `source.components[1]: duplicate value "main"`}},
		{"no architectures", pgdg(`architectures = ["amd64", "arm64"]`, ``),
			[]string{file + `source.architectures: must not be empty`}},
		{"unknown architecture", pgdg(`architectures = ["amd64", "arm64"]`, `architectures = ["amd64", "s390x"]`),
			[]string{file + `source.architectures[1]: invalid value "s390x"; use "amd64", "arm64", "armhf" or "i386"`}},
		{"duplicate architecture", pgdg(`architectures = ["amd64", "arm64"]`, `architectures = ["amd64", "amd64"]`),
			[]string{file + `source.architectures[1]: duplicate value "amd64"`}},
		{"codename suite without codenames", pgdg(`codenames = ["bookworm", "trixie"]`, ``),
			[]string{file + `source.codenames: is required when the suite uses {codename} or the URIs use {distro}`}},
		{"invalid codename", pgdg(`"bookworm", "trixie"`, `"bookworm", "Trixie"`),
			[]string{file + `source.codenames[1]: invalid codename "Trixie"; use lowercase letters, digits and -`}},
		{"duplicate codename", pgdg(`"bookworm", "trixie"`, `"bookworm", "trixie", "bookworm"`),
			[]string{file + `source.codenames[2]: duplicate value "bookworm"`}},
		{"unknown key", pgdg(`suite = "{codename}-pgdg"`, "suite = \"{codename}-pgdg\"\nsigned_by = \"/usr/share/keyrings/x.gpg\""),
			[]string{file + `source.signed_by: unknown key`}},
		{"missing sections", []edit{{file: "repos/pgdg.toml", content: "[repo]\nid = \"pgdg\"\nname = \"PGDG\"\n"}},
			[]string{
				file + `missing section [key]`,
				file + `missing section [source]`,
				`tools/postgresql.toml: apt.repo: unknown repository "pgdg"; add repos/pgdg.toml or use one of: docker, nodesource`,
			}},
	})
}

func TestLoadDistroRepo(t *testing.T) {
	t.Parallel()
	const file = "repos/docker.toml: "
	docker := func(replace ...string) []edit { return []edit{{file: "repos/docker.toml", replace: replace}} }
	runLoadCases(t, []loadCase{
		{"distro without codenames", docker(`codenames = ["trixie", "noble"]`, ``),
			[]string{file + `source.codenames: is required when the suite uses {codename} or the URIs use {distro}`}},
		{"distro with an unknown codename", docker(`"trixie", "noble"`, `"trixie", "sid"`),
			[]string{file + `source.codenames[1]: unknown codename "sid" for {distro}; use bookworm, bullseye, focal, jammy, noble, trixie`}},
		{"fixed suite with codenames", []edit{{file: "repos/nodesource.toml", replace: []string{`suite = "nodistro"`, "suite = \"nodistro\"\ncodenames = [\"trixie\"]"}}}, nil},
	})
}

func TestLoadCatalogFile(t *testing.T) {
	t.Parallel()
	runLoadCases(t, []loadCase{
		{"missing catalog.toml", []edit{{file: "catalog.toml", remove: true}},
			[]string{`catalog.toml: cannot read: open catalog.toml: file does not exist`}},
		{"missing version", []edit{{file: "catalog.toml", content: "# empty\n"}},
			[]string{`catalog.toml: version: is required`}},
		{"invalid version", []edit{{file: "catalog.toml", content: `version = "v1"`}},
			[]string{`catalog.toml: version: invalid version "v1"; use YEAR.MONTH.PATCH such as "2026.11.0"`}},
		{"unknown key", []edit{{file: "catalog.toml", content: "version = \"2026.11.0\"\nchannel = \"stable\"\n"}},
			[]string{`catalog.toml: channel: unknown key`}},
		{"no tools", []edit{{file: "tools/node.toml", remove: true}, {file: "tools/postgresql.toml", remove: true}, {file: "tools/docker.toml", remove: true}},
			[]string{
				`tools: no .toml files found`,
				`envs/node.toml: group[0].items[0].id: unknown tool "node"; add tools/node.toml`,
				`envs/node.toml: group[1].items[0].id: unknown tool "docker"; add tools/docker.toml`,
			}},
		{"no envs", []edit{{file: "envs/node.toml", remove: true}},
			[]string{`envs: no .toml files found`}},
		{"no repos", []edit{{file: "repos/pgdg.toml", remove: true}, {file: "repos/nodesource.toml", remove: true}, {file: "repos/docker.toml", remove: true}},
			[]string{
				`repos: no .toml files found`,
				`tools/docker.toml: apt.repo: unknown repository "docker"; add repos/docker.toml`,
				`tools/node.toml: apt.repo: unknown repository "nodesource"; add repos/nodesource.toml`,
				`tools/postgresql.toml: apt.repo: unknown repository "pgdg"; add repos/pgdg.toml`,
			}},
		{"other files are ignored", []edit{{file: "tools/README.md", content: "# Tools"}, {file: "envs/README.md", content: "# Envs"}}, nil},
	})
}

func TestLoadEnvRules(t *testing.T) {
	t.Parallel()
	const file = "envs/node.toml: "
	runLoadCases(t, []loadCase{
		{"id differs from file name", nodeEnv(`id = "node"`, `id = "nodejs"`),
			[]string{file + `env.id: must match the file name "node", got "nodejs"`}},
		{"missing title", nodeEnv(`title = "Node.js"`, ``),
			[]string{file + `env.title: is required`}},
		{"missing description", nodeEnv(`description = "JavaScript on the server"`, ``),
			[]string{file + `env.description: is required`}},
		{"missing env section", []edit{{file: "envs/node.toml", content: "[[group]]\nname = \"Runtime\"\npick = \"one\"\nitems = [{ id = \"node\", default = true }]\n"}},
			[]string{file + `missing section [env]`}},
		{"no groups", []edit{{file: "envs/node.toml", content: "[env]\nid = \"node\"\ntitle = \"Node.js\"\ndescription = \"JavaScript\"\n"}},
			[]string{file + `missing section [[group]]; declare at least one`}},
		{"unknown pick", nodeEnv(`pick = "any"`, `pick = "some"`),
			[]string{file + `group[1].pick: invalid value "some"; use "one" or "any"`}},
		{"unknown tool", nodeEnv(`{ id = "docker", note`, `{ id = "pnpm", note`),
			[]string{file + `group[1].items[0].id: unknown tool "pnpm"; add tools/pnpm.toml`}},
		{"pick one without default", nodeEnv(`{ id = "node", default = true }`, `{ id = "node" }`),
			[]string{file + `group[0].items: pick "one" needs exactly one item with default = true, got 0`}},
		{"unknown key in env", nodeEnv(`title = "Node.js"`, "title = \"Node.js\"\nicon = \"node\""),
			[]string{file + `env.icon: unknown key`}},
		{"unknown key in group", nodeEnv(`name = "Runtime"`, "name = \"Runtime\"\nmin = 1"),
			[]string{file + `group.min: unknown key`}},
		// go-toml leaves the array of inline tables out of the key path.
		{"unknown key in item", nodeEnv(`{ id = "node", default = true }`, `{ id = "node", default = true, version = "22" }`),
			[]string{file + `group.version: unknown key`}},
		{"unknown section", nodeEnv(`[env]`, "[envs]\nid = \"node\"\n\n[env]"),
			[]string{file + `envs: unknown key`}},
		{"type error", nodeEnv(`default = true`, `default = "yes"`),
			[]string{file + `group.items: line 10, column 28: cannot decode TOML string into struct field catalogfile.envItemDTO.Default of type bool`}},
		{"tool left out", node(`id = "node"`, `id = "nodejs"`),
			[]string{
				`tools/node.toml: tool.id: must match the file name "node", got "nodejs"`,
				file + `group[0].items[0].id: unknown tool "node"; add tools/node.toml`,
			}},
	})
}

func TestLoadDecodeErrors(t *testing.T) {
	t.Parallel()
	runLoadCases(t, []loadCase{
		{"type error", pg(`majors = true`, `majors = "yes"`),
			[]string{`tools/postgresql.toml: versions.majors: line 10, column 10: cannot decode TOML string into struct field catalogfile.versionsDTO.Majors of type bool`}},
		{"syntax error", pg(`[apt]`, `[apt`),
			[]string{`tools/postgresql.toml: line 16, column 5: expected ']' to close table name`}},
		{"duplicate id is reported on the file that does not match", []edit{{file: "tools/postgres.toml", content: validPostgresql}},
			[]string{`tools/postgres.toml: tool.id: must match the file name "postgres", got "postgresql"`}},
	})
}

func TestLoadAggregatesProblems(t *testing.T) {
	t.Parallel()
	fsys := validFS()
	apply(t, fsys, []edit{
		{file: "catalog.toml", content: `version = "next"`},
		{file: "repos/pgdg.toml", replace: []string{`B97B0AFCAA1A47F044F244A07FCC7D46ACCC4CF8`, `ACCC4CF8`}},
		{file: "tools/node.toml", replace: []string{`lts = "26"`, `lts = "lts"`, `formula = "node"`, `formula = "Node"`}},
		{file: "tools/postgresql.toml", replace: []string{`versioned = "postgresql-{major}"`, `versioned = "postgresql"`, `category = "database"`, "category = \"database\"\nlicense = \"x\""}},
		{file: "envs/node.toml", replace: []string{`pick = "any"`, `pick = "all"`}},
		{file: "envs/a-first.toml", content: "[env]\nid = \"a-first\"\n"},
	})
	_, err := Load(fsys)
	want := []string{
		`catalog.toml: version: invalid version "next"; use YEAR.MONTH.PATCH such as "2026.11.0"`,
		`repos/pgdg.toml: key.fingerprint: invalid fingerprint "ACCC4CF8"; use the full 40 uppercase hexadecimal digits, without spaces`,
		`tools/node.toml: versions.lts: invalid value "lts"; use a major version such as "22"`,
		`tools/node.toml: brew.formula: invalid name "Node"; ` + brewRule,
		`tools/postgresql.toml: tool.license: unknown key`,
		`tools/postgresql.toml: apt.versioned: must contain {major}`,
		`envs/a-first.toml: env.title: is required`,
		`envs/a-first.toml: env.description: is required`,
		`envs/a-first.toml: missing section [[group]]; declare at least one`,
		`envs/node.toml: group[1].pick: invalid value "all"; use "one" or "any"`,
	}
	if err == nil {
		t.Fatal("Load() error = nil, want problems")
	}
	if got := err.Error(); got != strings.Join(want, "\n") {
		t.Errorf("Load() error\n got: %s\nwant: %s", got, strings.Join(want, "\n"))
	}
}
