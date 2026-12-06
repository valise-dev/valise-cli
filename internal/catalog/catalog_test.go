package catalog

import (
	"slices"
	"testing"

	"github.com/valise-dev/valise-cli/internal/platform"
)

func postgresqlTool() Tool {
	return Tool{
		ID:       "postgresql",
		Versions: Versions{Default: DefaultLatest, Majors: true},
		Service:  &Service{Systemd: "postgresql", Brew: FormulaVar},
		APT:      &APTPackage{Package: "postgresql", Versioned: "postgresql-{major}", Repo: "pgdg"},
		Brew:     &BrewPackage{Formula: "postgresql@18", Versioned: "postgresql@{major}"},
	}
}

// nativeTool has [dnf] and [pacman] sections: a versioned package and a
// unit on dnf only.
func nativeTool() Tool {
	return Tool{
		ID:       "redis",
		Versions: Versions{Default: DefaultLatest, Majors: true},
		Service:  &Service{},
		DNF:      &NativePackage{Package: "valkey", Versioned: "valkey{major}", Service: "valkey"},
		Pacman:   &NativePackage{Package: "valkey"},
	}
}

func TestCatalogTool(t *testing.T) {
	t.Parallel()
	c := &Catalog{Tools: map[string]Tool{"zsh": {ID: "zsh"}, "git": {ID: "git"}, "node": {ID: "node"}}}
	if got, want := c.ToolIDs(), []string{"git", "node", "zsh"}; !slices.Equal(got, want) {
		t.Errorf("ToolIDs() = %q, want %q", got, want)
	}
	if tool, ok := c.Tool("node"); !ok || tool.ID != "node" {
		t.Errorf("Tool(node) = %v, %v; want node, true", tool, ok)
	}
	if _, ok := c.Tool("nodejs"); ok {
		t.Error("Tool(nodejs) found, want missing")
	}
	if _, ok := c.Repo("pgdg"); ok {
		t.Error("Repo(pgdg) found in a catalog without repos")
	}
}

func TestToolSupports(t *testing.T) {
	t.Parallel()
	aptOnly := Tool{APT: &APTPackage{Package: "build-essential"}}
	cask := Tool{
		APT:  &APTPackage{Package: "code", Platforms: []string{"linux"}},
		Brew: &BrewPackage{Formula: "visual-studio-code", Cask: true, Platforms: []string{"darwin"}},
	}
	tests := []struct {
		name    string
		tool    Tool
		manager platform.ManagerName
		os      string
		want    bool
	}{
		{"apt section", postgresqlTool(), platform.ManagerAPT, platform.OSLinux, true},
		{"brew section", postgresqlTool(), platform.ManagerBrew, platform.OSDarwin, true},
		{"brew without platforms on linux", postgresqlTool(), platform.ManagerBrew, platform.OSLinux, true},
		{"apt only on brew", aptOnly, platform.ManagerBrew, platform.OSDarwin, false},
		{"apt only on apt", aptOnly, platform.ManagerAPT, platform.OSLinux, true},
		{"cask on darwin", cask, platform.ManagerBrew, platform.OSDarwin, true},
		{"cask on linux", cask, platform.ManagerBrew, platform.OSLinux, false},
		{"linux-only apt on darwin", cask, platform.ManagerAPT, platform.OSDarwin, false},
		{"unsupported manager", postgresqlTool(), platform.ManagerYum, platform.OSLinux, false},
		{"no dnf section", postgresqlTool(), platform.ManagerDNF, platform.OSLinux, false},
		{"dnf section", nativeTool(), platform.ManagerDNF, platform.OSLinux, true},
		{"pacman section", nativeTool(), platform.ManagerPacman, platform.OSLinux, true},
		{"pacman on darwin", nativeTool(), platform.ManagerPacman, platform.OSDarwin, false},
		{"no apt section", nativeTool(), platform.ManagerAPT, platform.OSLinux, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.tool.Supports(tt.manager, tt.os); got != tt.want {
				t.Errorf("Supports(%s, %s) = %v, want %v", tt.manager, tt.os, got, tt.want)
			}
		})
	}
}

func TestToolServiceName(t *testing.T) {
	t.Parallel()
	redis := Tool{Service: &Service{Systemd: "redis-server", Brew: "redis"}}
	docker := Tool{Service: &Service{Systemd: "docker"}}
	tests := []struct {
		name    string
		tool    Tool
		manager platform.ManagerName
		formula string
		want    string
		wantOK  bool
	}{
		{"systemd unit", postgresqlTool(), platform.ManagerAPT, "", "postgresql", true},
		{"installed formula", postgresqlTool(), platform.ManagerBrew, "postgresql@16", "postgresql@16", true},
		{"formula needed", postgresqlTool(), platform.ManagerBrew, "", "", false},
		{"invalid formula", postgresqlTool(), platform.ManagerBrew, "--all", "", false},
		{"fixed brew name", redis, platform.ManagerBrew, "redis", "redis", true},
		{"no brew service", docker, platform.ManagerBrew, "docker-desktop", "", false},
		{"no service", Tool{}, platform.ManagerAPT, "", "", false},
		{"unsupported manager", redis, platform.ManagerYum, "", "", false},
		{"no dnf section", redis, platform.ManagerDNF, "", "", false},
		{"dnf unit", nativeTool(), platform.ManagerDNF, "", "valkey", true},
		{"pacman without unit", nativeTool(), platform.ManagerPacman, "", "", false},
		{"apt unit is not the dnf one", nativeTool(), platform.ManagerAPT, "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := tt.tool.ServiceName(tt.manager, tt.formula)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("ServiceName(%s, %q) = %q, %v; want %q, %v", tt.manager, tt.formula, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestBuildRegistersOnlyMatchingIDs(t *testing.T) {
	t.Parallel()
	git := Tool{ID: "git", Name: "Git", Description: "VCS", Category: CategoryVCS, Versions: Versions{Default: DefaultLatest},
		APT: &APTPackage{Package: "git", Latest: LatestFromDistro}}
	c, problems := Build(Files{Tools: []ToolFile{{File: "tools/git.toml", Tool: git}}})
	if len(problems) != 0 || c == nil {
		t.Fatalf("Build() = %v, %v; want a catalog", c, problems)
	}
	if _, ok := c.Tool("git"); !ok {
		t.Error("git is not registered")
	}
	_, problems = Build(Files{Tools: []ToolFile{
		{File: "tools/git.toml", Tool: git},
		{File: "tools/git2.toml", Tool: git},
	}})
	want := Problems{{File: "tools/git2.toml", Path: "tool.id", Message: `must match the file name "git2", got "git"`}}
	if !slices.Equal(problems, want) {
		t.Errorf("Build() problems = %v, want %v", problems, want)
	}
}

func TestProblemError(t *testing.T) {
	t.Parallel()
	if got, want := (Problem{File: "tools/x.toml", Message: "missing section [tool]"}).Error(), "tools/x.toml: missing section [tool]"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if got, want := (Problem{File: "tools/x.toml", Path: "apt.package", Message: "is required"}).Error(), "tools/x.toml: apt.package: is required"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if got, want := (Problems{{File: "a", Message: "x"}, {File: "b", Message: "y"}}).Error(), "a: x\nb: y"; got != want {
		t.Errorf("Problems.Error() = %q, want %q", got, want)
	}
}

func TestToolHasService(t *testing.T) {
	t.Parallel()
	if !postgresqlTool().HasService() {
		t.Error("postgresql HasService() = false, want true")
	}
	if (Tool{ID: "git"}).HasService() {
		t.Error("git HasService() = true, want false")
	}
}

func TestToolVersionedPackage(t *testing.T) {
	t.Parallel()
	node := Tool{
		APT:  &APTPackage{Package: "nodejs", Versioned: "nodejs", Repo: "nodesource"},
		Brew: &BrewPackage{Formula: "node", Versioned: "node@{major}"},
	}
	git := Tool{APT: &APTPackage{Package: "git"}, Brew: &BrewPackage{Formula: "git"}}
	tests := []struct {
		name    string
		tool    Tool
		manager platform.ManagerName
		major   string
		want    string
		wantOK  bool
	}{
		{"apt template", postgresqlTool(), platform.ManagerAPT, "16", "postgresql-16", true},
		{"brew template", postgresqlTool(), platform.ManagerBrew, "17", "postgresql@17", true},
		{"major chosen by the repo", node, platform.ManagerAPT, "22", "nodejs", true},
		{"node brew", node, platform.ManagerBrew, "24", "node@24", true},
		{"no versioned package", git, platform.ManagerAPT, "2", "", false},
		{"no section", Tool{APT: &APTPackage{Package: "build-essential"}}, platform.ManagerBrew, "12", "", false},
		{"unsupported manager", postgresqlTool(), platform.ManagerYum, "16", "", false},
		{"no dnf section", postgresqlTool(), platform.ManagerDNF, "16", "", false},
		{"dnf template", nativeTool(), platform.ManagerDNF, "9", "valkey9", true},
		{"pacman without versioned package", nativeTool(), platform.ManagerPacman, "9", "", false},
		{"minor version", postgresqlTool(), platform.ManagerAPT, "16.4", "", false},
		{"empty major", postgresqlTool(), platform.ManagerAPT, "", "", false},
		{"injection", postgresqlTool(), platform.ManagerAPT, "16 ; rm", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := tt.tool.VersionedPackage(tt.manager, tt.major)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("VersionedPackage(%s, %q) = %q, %v; want %q, %v", tt.manager, tt.major, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestRepoSuite(t *testing.T) {
	t.Parallel()
	pgdg := Repo{Source: RepoSource{Suite: "{codename}-pgdg", Codenames: []string{"bookworm", "trixie"}}}
	stable := Repo{Source: RepoSource{Suite: "stable"}}
	restricted := Repo{Source: RepoSource{Suite: "stable", Codenames: []string{"noble"}}}
	tests := []struct {
		name     string
		repo     Repo
		codename string
		want     string
		wantOK   bool
	}{
		{"listed codename", pgdg, "trixie", "trixie-pgdg", true},
		{"unlisted codename", pgdg, "noble", "", false},
		{"empty codename", pgdg, "", "", false},
		{"fixed suite, any codename", stable, "trixie", "stable", true},
		{"fixed suite, unknown codename", stable, "", "stable", true},
		{"fixed suite restricted to codenames", restricted, "trixie", "", false},
		{"fixed suite with listed codename", restricted, "noble", "stable", true},
		{"codename suite without codenames", Repo{Source: RepoSource{Suite: "{codename}"}}, "trixie", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := tt.repo.Suite(tt.codename)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("Suite(%q) = %q, %v; want %q, %v", tt.codename, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestRepoURIs(t *testing.T) {
	t.Parallel()
	docker := Repo{Source: RepoSource{
		URIs: []string{"https://download.docker.com/linux/{distro}"}, Suite: "{codename}",
		Codenames: []string{"trixie", "noble"},
	}}
	nodesource := Repo{Source: RepoSource{URIs: []string{"https://deb.nodesource.com/node_{major}.x"}, Suite: "nodistro"}}
	plain := Repo{Source: RepoSource{URIs: []string{"https://apt.example.org"}, Suite: "{codename}", Codenames: []string{"trixie"}}}
	tests := []struct {
		name     string
		repo     Repo
		codename string
		major    string
		want     []string
		wantOK   bool
	}{
		{"debian codename", docker, "trixie", "", []string{"https://download.docker.com/linux/debian"}, true},
		{"ubuntu codename", docker, "noble", "", []string{"https://download.docker.com/linux/ubuntu"}, true},
		{"unlisted codename", docker, "jammy", "", nil, false},
		{"major", nodesource, "trixie", "22", []string{"https://deb.nodesource.com/node_22.x"}, true},
		{"missing major", nodesource, "trixie", "", nil, false},
		{"invalid major", nodesource, "trixie", "22.x", nil, false},
		{"no variables", plain, "trixie", "", []string{"https://apt.example.org"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := tt.repo.URIs(tt.codename, tt.major)
			if !slices.Equal(got, tt.want) || ok != tt.wantOK {
				t.Errorf("URIs(%q, %q) = %q, %v; want %q, %v", tt.codename, tt.major, got, ok, tt.want, tt.wantOK)
			}
		})
	}
	if !nodesource.MajorSpecific() || docker.MajorSpecific() {
		t.Error("MajorSpecific() should be true only for URIs with {major}")
	}
}

// searchCatalog is a small catalog for the search tests.
func searchCatalog() *Catalog {
	tools := []Tool{
		{ID: "node", Name: "Node.js", Description: "JavaScript runtime", Category: CategoryRuntime},
		{ID: "python", Name: "Python", Description: "Python 3 interpreter", Category: CategoryRuntime},
		{ID: "postgresql", Name: "PostgreSQL", Description: "Relational database", Category: CategoryDatabase},
		{ID: "redis", Name: "Redis", Description: "In-memory key-value database", Category: CategoryDatabase},
		{ID: "git", Name: "Git", Description: "Distributed version control system", Category: CategoryVCS},
	}
	c := &Catalog{Tools: map[string]Tool{}}
	for _, t := range tools {
		c.Tools[t.ID] = t
	}
	return c
}

func TestCatalogSearch(t *testing.T) {
	t.Parallel()
	all := []string{"git", "node", "postgresql", "python", "redis"}
	tests := []struct {
		name  string
		query Query
		want  []string
	}{
		{"text in id", Query{Text: "postgres"}, []string{"postgresql"}},
		{"text in name", Query{Text: "node.js"}, []string{"node"}},
		{"text in description", Query{Text: "interpreter"}, []string{"python"}},
		{"text in category", Query{Text: "vcs"}, []string{"git"}},
		{"ignores case", Query{Text: "PyThOn"}, []string{"python"}},
		{"trims spaces", Query{Text: "  redis\t"}, []string{"redis"}},
		{"empty text", Query{}, all},
		{"blank text", Query{Text: "   "}, all},
		{"category", Query{Category: CategoryDatabase}, []string{"postgresql", "redis"}},
		{"text and category", Query{Text: "key", Category: CategoryDatabase}, []string{"redis"}},
		{"text outside the category", Query{Text: "python", Category: CategoryDatabase}, nil},
		{"category without tools", Query{Category: CategoryEditor}, nil},
		{"no match", Query{Text: "xyz"}, nil},
		{"sorted by id", Query{Text: "on"}, []string{"git", "postgresql", "python"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := searchCatalog().Search(tt.query)
			ids := make([]string, len(got))
			for i, tool := range got {
				ids[i] = tool.ID
			}
			if !slices.Equal(ids, tt.want) {
				t.Errorf("Search(%+v) = %q, want %q", tt.query, ids, tt.want)
			}
		})
	}
}

func TestCategories(t *testing.T) {
	t.Parallel()
	want := []Category{
		CategoryRuntime, CategoryDatabase, CategoryEditor, CategoryContainer, CategoryVCS,
		CategoryShell, CategoryUtility, CategoryBuild, CategoryWebServer,
	}
	got := Categories()
	if !slices.Equal(got, want) {
		t.Fatalf("Categories() = %q, want %q", got, want)
	}
	got[0] = "changed"
	if Categories()[0] != CategoryRuntime {
		t.Error("changing the result of Categories() changed the catalog categories")
	}
}

func TestCategoryValid(t *testing.T) {
	t.Parallel()
	tests := []struct {
		category Category
		want     bool
	}{
		{CategoryDatabase, true},
		{CategoryWebServer, true},
		{"Database", false},
		{"nope", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := tt.category.Valid(); got != tt.want {
			t.Errorf("Category(%q).Valid() = %v, want %v", tt.category, got, tt.want)
		}
	}
}
