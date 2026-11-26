package plan_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/plan"
)

// dockerRepo is the Docker repository resolved for trixie.
func dockerRepo() plan.Repo {
	return plan.Repo{ResolvedRepo: catalog.ResolvedRepo{
		ID: "docker", Name: "Docker",
		Key: catalog.RepoKey{
			URL: "https://download.docker.com/linux/debian/gpg", Fingerprint: "9DC858229FC7DD38854AE2D88D81803C0EBFCD88",
		},
		URIs: []string{"https://download.docker.com/linux/debian"}, Suite: "trixie",
		Components: []string{"stable"}, Architectures: []string{"amd64", "arm64", "armhf"},
	}, Tools: []string{"docker"}}
}

func TestRepoSources(t *testing.T) {
	t.Parallel()
	r := dockerRepo()
	if got, want := r.KeyringPath(), "/etc/apt/keyrings/valise-docker.gpg"; got != want {
		t.Errorf("KeyringPath() = %q, want %q", got, want)
	}
	if got, want := r.SourcesPath(), "/etc/apt/sources.list.d/valise-docker.sources"; got != want {
		t.Errorf("SourcesPath() = %q, want %q", got, want)
	}
	got, err := r.Sources("armhf")
	if err != nil {
		t.Fatalf("Sources() error: %v", err)
	}
	want := "# Added by valise unpack: repository docker.\n" +
		"Types: deb\n" +
		"URIs: https://download.docker.com/linux/debian\n" +
		"Suites: trixie\n" +
		"Components: stable\n" +
		"Architectures: armhf\n" +
		"Signed-By: /etc/apt/keyrings/valise-docker.gpg\n"
	if got != want {
		t.Errorf("Sources() =\n%s\nwant\n%s", got, want)
	}

	two := dockerRepo()
	two.URIs = []string{"https://a.example.org/apt", "https://b.example.org/apt"}
	two.Components = []string{"main", "contrib"}
	got, err = two.Sources("amd64")
	if err != nil {
		t.Fatalf("Sources() error: %v", err)
	}
	assertHasLines(t, got, "URIs: https://a.example.org/apt https://b.example.org/apt", "Components: main contrib")
}

func assertHasLines(t *testing.T, text string, want ...string) {
	t.Helper()
	lines := strings.Split(text, "\n")
	for _, w := range want {
		if !slices.Contains(lines, w) {
			t.Errorf("no line %q in:\n%s", w, text)
		}
	}
}

func TestRepoSourcesErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		change  func(r *plan.Repo)
		arch    string
		wantErr string
	}{
		{name: "architecture not published", arch: "riscv64", wantErr: "repository docker has no packages for riscv64"},
		{name: "unknown architecture", arch: "", wantErr: "unknown architecture"},
		{name: "id with a slash", change: func(r *plan.Repo) { r.ID = "../docker" }, arch: "amd64", wantErr: "not a valid file name"},
		{name: "newline in the suite", change: func(r *plan.Repo) { r.Suite = "trixie\nSigned-By: /tmp/k" }, arch: "amd64",
			wantErr: "Suites"},
		{name: "space in a URI", change: func(r *plan.Repo) { r.URIs = []string{"https://a.example.org/ x"} }, arch: "amd64",
			wantErr: "white space"},
		{name: "control character in a component", change: func(r *plan.Repo) { r.Components = []string{"main\x1b"} }, arch: "amd64",
			wantErr: "control"},
		{name: "no components", change: func(r *plan.Repo) { r.Components = nil }, arch: "amd64", wantErr: "Components is empty"},
		{name: "empty URI", change: func(r *plan.Repo) { r.URIs = []string{""} }, arch: "amd64", wantErr: "empty value"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := dockerRepo()
			if tt.change != nil {
				tt.change(&r)
			}
			got, err := r.Sources(tt.arch)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Sources() = %q, %v; want an error with %q", got, err, tt.wantErr)
			}
		})
	}
}

func TestRepoFiles(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	target := trixie
	target.Arch = "arm64"
	m := &manifest.Manifest{Tools: map[string]manifest.Tool{"docker": short("latest"), "postgresql": short("16")}}
	p, issues := plan.Build(m, c, target, withSystemd)
	if len(issues) > 0 {
		t.Fatalf("Build issues: %+v", issues)
	}
	files, err := p.RepoFiles()
	if err != nil {
		t.Fatalf("RepoFiles() error: %v", err)
	}
	var got []string
	for _, f := range files {
		got = append(got, f.Repo.ID+" "+f.Name()+" "+f.Path)
		if (f.Kind == plan.SourcesFile) != (f.Content != "") {
			t.Errorf("%s: kind %d with content %q", f.Path, f.Kind, f.Content)
		}
	}
	want := []string{
		"docker valise-docker.gpg /etc/apt/keyrings/valise-docker.gpg",
		"docker valise-docker.sources /etc/apt/sources.list.d/valise-docker.sources",
		"pgdg valise-pgdg.gpg /etc/apt/keyrings/valise-pgdg.gpg",
		"pgdg valise-pgdg.sources /etc/apt/sources.list.d/valise-pgdg.sources",
	}
	if !slices.Equal(got, want) {
		t.Errorf("RepoFiles() =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	assertHasLines(t, files[3].Content, "Suites: trixie-pgdg", "Architectures: arm64",
		"Signed-By: /etc/apt/keyrings/valise-pgdg.gpg")

	// Without the architecture of the machine, no file can be written.
	p.Target.Arch = ""
	if _, err := p.RepoFiles(); err == nil {
		t.Error("RepoFiles() without an architecture: error = nil, want one")
	}

	rm := "sudo rm -f -- /etc/apt/sources.list.d/valise-docker.sources /etc/apt/keyrings/valise-docker.gpg " +
		"/etc/apt/sources.list.d/valise-pgdg.sources /etc/apt/keyrings/valise-pgdg.gpg"
	if got := plan.RemoveFilesCommand(files).String(); got != rm {
		t.Errorf("RemoveFilesCommand() = %q, want %q", got, rm)
	}

	// The same repository twice would write its files twice.
	twice := plan.Plan{Target: target, Repos: []plan.Repo{dockerRepo(), dockerRepo()}}
	twice.Target.Arch = "amd64"
	if files, err := twice.RepoFiles(); err == nil || !strings.Contains(err.Error(), "repository docker is listed twice") {
		t.Errorf("RepoFiles() with a repository twice = %d files, %v; want an error", len(files), err)
	}
}

func TestRepoCommands(t *testing.T) {
	t.Parallel()
	if got, want := plan.KeyringDirCommand().String(), "sudo install -d -m 0755 /etc/apt/keyrings"; got != want {
		t.Errorf("KeyringDirCommand() = %q, want %q", got, want)
	}
	got := plan.InstallFileCommand("/etc/apt/keyrings/valise-docker.gpg").String()
	if want := "sudo install -m 0644 -o root -g root /dev/stdin /etc/apt/keyrings/valise-docker.gpg"; got != want {
		t.Errorf("InstallFileCommand() = %q, want %q", got, want)
	}
}

func TestWithoutConfiguredRepos(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	tools := map[string]manifest.Tool{"node": short("lts"), "postgresql": short("16"), "git": short("latest")}
	git := offer(debianURI, "1:2.47.3-0+deb13u1")
	tests := []struct {
		name           string
		offered        map[plan.Query][]plan.Available
		queryErr       error
		wantRepos      []string
		wantConfigured []string
		wantUpdate     bool
	}{
		{
			name: "none configured",
			offered: map[plan.Query][]plan.Available{
				apt("git"): git, apt("nodejs"): offer(securityURI, "20.19.2+dfsg-1+deb13u3"),
			},
			wantRepos: []string{"nodesource", "pgdg"}, wantUpdate: true,
		},
		{
			name: "one configured",
			offered: map[plan.Query][]plan.Available{
				apt("git"): git, apt("postgresql-16"): offer(pgdgURI, "16.4-1.pgdg13+1"),
			},
			wantRepos: []string{"nodesource"}, wantConfigured: []string{"pgdg"}, wantUpdate: true,
		},
		{
			name: "all configured",
			offered: map[plan.Query][]plan.Available{
				apt("git"): git, apt("postgresql-16"): offer(pgdgURI, "16.4-1.pgdg13+1"),
				apt("nodejs"): offer(node26URI, "26.13.1-1nodesource1"),
			},
			wantConfigured: []string{"nodesource", "pgdg"},
		},
		{
			name:      "not checked",
			queryErr:  errors.New("apt-cache not found"),
			wantRepos: []string{"nodesource", "pgdg"}, wantUpdate: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			built, _ := plan.Build(&manifest.Manifest{Tools: tools}, c, trixie, withSystemd)
			checked, _ := plan.Verify(built, fakeQuerier{offered: tt.offered, err: tt.queryErr})
			before := summarize(checked)
			got := checked.WithoutConfiguredRepos()
			if ids := repoIDs(got.Repos); !slices.Equal(ids, tt.wantRepos) {
				t.Errorf("Repos = %q, want %q", ids, tt.wantRepos)
			}
			if ids := repoIDs(got.Configured); !slices.Equal(ids, tt.wantConfigured) {
				t.Errorf("Configured = %q, want %q", ids, tt.wantConfigured)
			}
			if (got.Update != nil) != tt.wantUpdate {
				t.Errorf("Update = %v, want present: %v", got.Update, tt.wantUpdate)
			}
			if !reflect.DeepEqual(summarize(checked), before) {
				t.Error("WithoutConfiguredRepos changed its input")
			}
		})
	}
}

func repoIDs(repos []plan.Repo) []string {
	var ids []string
	for _, r := range repos {
		ids = append(ids, r.ID)
	}
	return ids
}

func TestVerifyAdded(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	tools := map[string]manifest.Tool{"node": short("lts"), "postgresql": short("16.4"), "git": short("latest")}
	before := map[plan.Query][]plan.Available{
		apt("git"):    offer(debianURI, "1:2.47.3-0+deb13u1"),
		apt("nodejs"): offer(securityURI, "20.19.2+dfsg-1+deb13u3"),
	}
	built, _ := plan.Build(&manifest.Manifest{Tools: tools}, c, trixie, withSystemd)
	checked, issues := plan.Verify(built, fakeQuerier{offered: before})
	if len(issues) > 0 {
		t.Fatalf("Verify issues: %+v", issues)
	}

	tests := []struct {
		name        string
		offered     map[plan.Query][]plan.Available
		queryErr    error
		wantInstall []string
		wantChecks  []string
		wantIssues  []string
		wantChecked bool
	}{
		{
			name: "repositories offer the packages",
			offered: map[plan.Query][]plan.Available{
				apt("nodejs"):        offer(node26URI, "26.13.1-1nodesource1"),
				apt("postgresql-16"): offer(pgdgURI, "16.3-1.pgdg13+1", "16.4-1.pgdg13+1", "16.4-2.pgdg13+1"),
			},
			wantInstall: []string{aptInstall + "git nodejs postgresql-16=16.4-2.pgdg13+1"},
			wantChecks: []string{
				"git verified 1:2.47.3-0+deb13u1", "nodejs verified 26.13.1-1nodesource1", "postgresql-16 verified 16.4-2.pgdg13+1",
			},
			wantChecked: true,
		},
		{
			name: "minor version missing",
			offered: map[plan.Query][]plan.Available{
				apt("nodejs"):        offer(node26URI, "26.13.1-1nodesource1"),
				apt("postgresql-16"): offer(pgdgURI, "16.3-1.pgdg13+1"),
			},
			wantIssues:  []string{"tools.postgresql: no 16.4 version of postgresql-16 is available; available: 16.3"},
			wantChecked: true,
		},
		{
			name: "repository does not offer the package",
			offered: map[plan.Query][]plan.Available{
				apt("nodejs"):        offer(securityURI, "20.19.2+dfsg-1+deb13u3"),
				apt("postgresql-16"): offer(pgdgURI, "16.4-1.pgdg13+1"),
			},
			wantIssues:  []string{"tools.node: package nodejs is not offered by its repository, even after adding it"},
			wantChecked: true,
		},
		{
			name:       "query fails",
			queryErr:   errors.New("apt-cache: exit status 100"),
			wantIssues: []string{"tools: could not check packages with apt-cache: apt-cache: exit status 100"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var asked [][]plan.Query
			got, issues := plan.VerifyAdded(checked, fakeQuerier{offered: tt.offered, err: tt.queryErr, asked: &asked})
			var gotIssues []string
			for _, i := range issues {
				gotIssues = append(gotIssues, i.Path+": "+i.Message)
			}
			if !slices.Equal(gotIssues, tt.wantIssues) {
				t.Errorf("issues = %q, want %q", gotIssues, tt.wantIssues)
			}
			if got.Checked != tt.wantChecked {
				t.Errorf("Checked = %v, want %v", got.Checked, tt.wantChecked)
			}
			// git was verified before: it is not asked again.
			wantAsked := [][]plan.Query{{apt("nodejs"), apt("postgresql-16")}}
			if !reflect.DeepEqual(asked, wantAsked) {
				t.Errorf("queries = %+v, want %+v", asked, wantAsked)
			}
			if tt.wantInstall != nil {
				if s := summarize(got); !slices.Equal(s.install, tt.wantInstall) {
					t.Errorf("install = %q, want %q", s.install, tt.wantInstall)
				}
				if c := checks(got); !slices.Equal(c, tt.wantChecks) {
					t.Errorf("checks = %q, want %q", c, tt.wantChecks)
				}
			}
		})
	}
}
