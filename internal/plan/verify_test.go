package plan_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// fakeQuerier answers from offered, or fails with err, and records the
// queries it was asked.
type fakeQuerier struct {
	offered map[plan.Query][]plan.Available
	err     error
	asked   *[][]plan.Query
}

func (f fakeQuerier) Available(queries []plan.Query) (map[plan.Query][]plan.Available, error) {
	if f.asked != nil {
		*f.asked = append(*f.asked, slices.Clone(queries))
	}
	if f.err != nil {
		return nil, f.err
	}
	return f.offered, nil
}

const (
	debianURI   = "https://deb.debian.org/debian"
	securityURI = "https://security.debian.org/debian-security"
	pgdgURI     = "https://apt.postgresql.org/pub/repos/apt"
	node26URI   = "https://deb.nodesource.com/node_26.x"
)

func apt(name string) plan.Query { return plan.Query{Name: name} }

func offer(source string, versions ...string) []plan.Available {
	return offerFrom(source, "", versions...)
}

// offerFrom is offer with the suite that offers the versions.
func offerFrom(source, suite string, versions ...string) []plan.Available {
	out := make([]plan.Available, len(versions))
	for i, v := range versions {
		out[i] = plan.Available{Version: v, Source: source, Suite: suite}
	}
	return out
}

// checks returns "name status version" for each package of p.
func checks(p plan.Plan) []string {
	var out []string
	for _, pkg := range p.Packages {
		status := map[plan.CheckStatus]string{plan.NotChecked: "not-checked", plan.Verified: "verified", plan.AfterRepo: "after-repo"}
		out = append(out, pkg.Name+" "+status[pkg.Check.Status]+" "+pkg.Check.Version)
	}
	return out
}

func TestVerifyAPT(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	tests := []struct {
		name    string
		tools   map[string]manifest.Tool
		offered map[plan.Query][]plan.Available
		want    summary
		checks  []string
		issues  manifest.Issues
	}{
		{
			name:  "distribution packages found",
			tools: map[string]manifest.Tool{"git": short("latest"), "docker": long("system", true)},
			offered: map[plan.Query][]plan.Available{
				apt("git"): offer(debianURI, "1:2.47.3-0+deb13u1"),
				apt("docker.io"): append(offer(debianURI, "26.1.5+dfsg1-9+deb13u1"),
					offer(securityURI, "26.1.5+dfsg1-9+deb13u2")...),
			},
			want: summary{
				install:  []string{aptInstall + "docker.io git"},
				services: []string{"docker: sudo systemctl enable --now docker"},
			},
			checks: []string{"docker.io verified 26.1.5+dfsg1-9+deb13u2", "git verified 1:2.47.3-0+deb13u1"},
		},
		{
			name:    "distribution package missing",
			tools:   map[string]manifest.Tool{"git": short("latest"), "docker": long("system", true)},
			offered: map[plan.Query][]plan.Available{apt("git"): offer(debianURI, "1:2.47.3-0+deb13u1")},
			want:    summary{install: []string{aptInstall + "git"}},
			checks:  []string{"git verified 1:2.47.3-0+deb13u1"},
			issues: manifest.Issues{{Severity: manifest.Error, Path: "tools.docker",
				Message: "package docker.io is not available in the configured apt repositories"}},
		},
		{
			name:  "repositories not added yet",
			tools: map[string]manifest.Tool{"node": short("lts"), "postgresql": long("16.4", true)},
			offered: map[plan.Query][]plan.Available{
				apt("nodejs"): offer(securityURI, "20.19.2+dfsg-1+deb13u3"),
				// A URI that only shares a prefix with the repository's.
				apt("postgresql-16"): offer(pgdgURI+"-archive", "16.4-1.pgdg13+1"),
			},
			want: summary{
				repos:    []string{nodesourceRepo, pgdgRepo},
				update:   "sudo apt-get update",
				install:  []string{aptInstall + "nodejs postgresql-16"},
				services: []string{"postgresql: sudo systemctl enable --now postgresql"},
				minors:   map[string]string{"postgresql-16": "16.4"},
			},
			checks: []string{"nodejs after-repo ", "postgresql-16 after-repo "},
		},
		{
			name:  "repositories already configured",
			tools: map[string]manifest.Tool{"node": short("lts"), "postgresql": long("16.4", false)},
			offered: map[plan.Query][]plan.Available{
				apt("nodejs"): append(offer(securityURI, "20.19.2+dfsg-1+deb13u3"),
					offer(node26URI+"/", "26.13.1-1nodesource1")...),
				apt("postgresql-16"): offer(pgdgURI,
					"16.3-1.pgdg13+1", "16.4-1.pgdg13+1", "1:16.4-2.pgdg13+1", "16.40-1.pgdg13+1", "16.4~rc1-1", "bogus"),
			},
			want: summary{
				repos:   []string{nodesourceRepo, pgdgRepo},
				update:  "sudo apt-get update",
				install: []string{aptInstall + "nodejs postgresql-16=1:16.4-2.pgdg13+1"},
				minors:  map[string]string{"postgresql-16": "16.4"},
			},
			checks: []string{"nodejs verified 26.13.1-1nodesource1", "postgresql-16 verified 1:16.4-2.pgdg13+1"},
		},
		{
			name:  "no version of the minor prefix",
			tools: map[string]manifest.Tool{"postgresql": long("16.4", true), "git": short("latest")},
			offered: map[plan.Query][]plan.Available{
				apt("git"):           offer(debianURI, "1:2.47.3-0+deb13u1"),
				apt("postgresql-16"): offer(pgdgURI, "16.2-1.pgdg13+1", "16.3-1.pgdg13+1", "16.3-2.pgdg13+1", "16.40-1"),
			},
			want:   summary{install: []string{aptInstall + "git"}},
			checks: []string{"git verified 1:2.47.3-0+deb13u1"},
			issues: manifest.Issues{{Severity: manifest.Error, Path: "tools.postgresql.version",
				Message: "no 16.4 version of postgresql-16 is available; available: 16.2, 16.3, 16.40"}},
		},
		{
			name:    "no version of the minor prefix, short form",
			tools:   map[string]manifest.Tool{"postgresql": short("16.4")},
			offered: map[plan.Query][]plan.Available{apt("postgresql-16"): offer(pgdgURI, "16.3-1.pgdg13+1")},
			want:    summary{},
			issues: manifest.Issues{{Severity: manifest.Error, Path: "tools.postgresql",
				Message: "no 16.4 version of postgresql-16 is available; available: 16.3"}},
		},
		{
			name:  "backports newer than the release",
			tools: map[string]manifest.Tool{"git": short("latest")},
			offered: map[plan.Query][]plan.Available{
				apt("git"): append(offerFrom(debianURI, "trixie-backports", "1:2.51.0-1~bpo13+1"),
					offerFrom(debianURI, "trixie", "1:2.47.3-0+deb13u1")...),
			},
			want:   summary{install: []string{aptInstall + "git"}},
			checks: []string{"git verified 1:2.47.3-0+deb13u1"},
		},
		{
			name:  "backports newer than the repository, minor version",
			tools: map[string]manifest.Tool{"postgresql": long("16.4", false)},
			offered: map[plan.Query][]plan.Available{
				apt("postgresql-16"): append(offerFrom(debianURI, "trixie-backports", "16.4-3~bpo13+1"),
					offerFrom(pgdgURI, "trixie-pgdg", "16.4-1.pgdg13+1", "16.5-1.pgdg13+1")...),
			},
			want: summary{
				repos:   []string{pgdgRepo},
				update:  "sudo apt-get update",
				install: []string{aptInstall + "postgresql-16=16.4-1.pgdg13+1"},
				minors:  map[string]string{"postgresql-16": "16.4"},
			},
			checks: []string{"postgresql-16 verified 16.4-1.pgdg13+1"},
		},
		{
			name:  "only backports offer the minor version",
			tools: map[string]manifest.Tool{"postgresql": long("16.4", false)},
			offered: map[plan.Query][]plan.Available{
				apt("postgresql-16"): append(offerFrom(debianURI, "trixie-backports", "16.4-3~bpo13+1"),
					offerFrom(pgdgURI, "trixie-pgdg", "16.3-1.pgdg13+1", "16.5-1.pgdg13+1")...),
			},
			want: summary{
				repos:   []string{pgdgRepo},
				update:  "sudo apt-get update",
				install: []string{aptInstall + "'postgresql-16=16.4-3~bpo13+1'"},
				minors:  map[string]string{"postgresql-16": "16.4"},
			},
			checks: []string{"postgresql-16 verified 16.4-3~bpo13+1"},
		},
		{
			name:  "only backports offer the package",
			tools: map[string]manifest.Tool{"git": short("latest")},
			offered: map[plan.Query][]plan.Available{
				apt("git"): offerFrom(debianURI, "trixie-backports", "1:2.51.0-1~bpo13+1", "1:2.50.1-1~bpo13+1"),
			},
			want:   summary{install: []string{aptInstall + "git"}},
			checks: []string{"git verified 1:2.51.0-1~bpo13+1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			built, buildIssues := plan.Build(&manifest.Manifest{Tools: tt.tools}, c, trixie, withSystemd)
			if len(buildIssues) > 0 {
				t.Fatalf("Build issues: %+v", buildIssues)
			}
			p, issues := plan.Verify(built, fakeQuerier{offered: tt.offered})
			if got := summarize(p); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("plan =\n%+v\nwant\n%+v", got, tt.want)
			}
			if got := checks(p); !slices.Equal(got, tt.checks) {
				t.Errorf("checks = %q, want %q", got, tt.checks)
			}
			if !slices.Equal(issues, tt.issues) {
				t.Errorf("issues =\n%+v\nwant\n%+v", issues, tt.issues)
			}
			if !p.Checked {
				t.Error("Checked = false, want true")
			}
		})
	}
}

// indexQuerier is a fakeQuerier whose package manager reports whether its
// package lists are empty.
type indexQuerier struct {
	fakeQuerier
	empty bool
}

func (q indexQuerier) IndexEmpty() bool { return q.empty }

func TestVerifyEmptyPackageLists(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	tools := map[string]manifest.Tool{"git": short("latest"), "jq": short("latest")}
	notAvailable := func(name string) manifest.Issue {
		return manifest.Issue{Severity: manifest.Error, Path: "tools." + name,
			Message: "package " + name + " is not available in the configured apt repositories"}
	}
	hint := manifest.Issue{Severity: manifest.Error, Path: "tools",
		Message: "the apt package lists are empty; run 'sudo apt-get update' first"}
	gitOnly := map[plan.Query][]plan.Available{apt("git"): offer(debianURI, "1:2.47.3-0+deb13u1")}
	tests := []struct {
		name   string
		target catalog.Target
		q      plan.Querier
		issues manifest.Issues
	}{
		{
			name:   "apt with empty lists: one hint after the packages",
			target: trixie,
			q:      indexQuerier{empty: true},
			issues: manifest.Issues{notAvailable("git"), notAvailable("jq"), hint},
		},
		{
			name:   "apt with lists: no hint",
			target: trixie,
			q:      indexQuerier{fakeQuerier: fakeQuerier{offered: gitOnly}},
			issues: manifest.Issues{notAvailable("jq")},
		},
		{
			name:   "apt without a way to tell: no hint",
			target: trixie,
			q:      fakeQuerier{},
			issues: manifest.Issues{notAvailable("git"), notAvailable("jq")},
		},
		{
			name:   "apt with every package offered: no hint",
			target: trixie,
			q: indexQuerier{empty: true, fakeQuerier: fakeQuerier{offered: map[plan.Query][]plan.Available{
				apt("git"): offer(debianURI, "1:2.47.3-0+deb13u1"), apt("jq"): offer(debianURI, "1.7.1-6"),
			}}},
		},
		{
			name:   "dnf: the apt hint never applies",
			target: fedora,
			q:      indexQuerier{empty: true},
			issues: manifest.Issues{
				{Severity: manifest.Error, Path: "tools.git", Message: "package git is not available in the dnf repositories; " +
					"valise reads the dnf metadata cache; if the package should exist, refresh it with 'sudo dnf makecache'"},
				{Severity: manifest.Error, Path: "tools.jq", Message: "package jq is not available in the dnf repositories; " +
					"valise reads the dnf metadata cache; if the package should exist, refresh it with 'sudo dnf makecache'"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			built, buildIssues := plan.Build(&manifest.Manifest{Tools: tools}, c, tt.target, withSystemd)
			if len(buildIssues) > 0 {
				t.Fatalf("Build issues: %+v", buildIssues)
			}
			_, issues := plan.Verify(built, tt.q)
			if !slices.Equal(issues, tt.issues) {
				t.Errorf("issues =\n%+v\nwant\n%+v", issues, tt.issues)
			}
		})
	}
}

func TestVerifyBrew(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	m := &manifest.Manifest{Tools: map[string]manifest.Tool{
		"git": short("latest"), "docker": short("latest"), "postgresql": long("16", true),
	}}
	built, _ := plan.Build(m, c, macOS, plan.Facts{})
	var asked [][]plan.Query
	q := fakeQuerier{asked: &asked, offered: map[plan.Query][]plan.Available{
		{Name: "git"}: {{Version: "2.51.0"}},
		// docker-desktop is a cask: a formula of the same name does not count.
		{Name: "docker-desktop"}: {{Version: "4.37.1"}},
	}}
	p, issues := plan.Verify(built, q)
	wantAsked := [][]plan.Query{{{Name: "docker-desktop", Cask: true}, {Name: "git"}, {Name: "postgresql@16"}}}
	if !reflect.DeepEqual(asked, wantAsked) {
		t.Errorf("queries = %+v, want %+v", asked, wantAsked)
	}
	if got, want := checks(p), []string{"git verified 2.51.0"}; !slices.Equal(got, want) {
		t.Errorf("checks = %q, want %q", got, want)
	}
	wantIssues := manifest.Issues{
		{Severity: manifest.Error, Path: "tools.docker", Message: "cask docker-desktop is not available with brew"},
		{Severity: manifest.Error, Path: "tools.postgresql", Message: "formula postgresql@16 is not available with brew"},
	}
	if !slices.Equal(issues, wantIssues) {
		t.Errorf("issues =\n%+v\nwant\n%+v", issues, wantIssues)
	}
	if got, want := summarize(p), (summary{install: []string{"brew install git"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("plan =\n%+v\nwant\n%+v", got, want)
	}
}

func TestVerifyQueryFails(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	m := &manifest.Manifest{Tools: map[string]manifest.Tool{"git": short("latest"), "postgresql": short("16.4")}}
	built, _ := plan.Build(m, c, trixie, withSystemd)
	p, issues := plan.Verify(built, fakeQuerier{err: errors.New("apt-cache not found")})
	want := manifest.Issues{{Severity: manifest.Warning, Path: "tools",
		Message: "could not check packages with apt-cache: apt-cache not found"}}
	if !slices.Equal(issues, want) {
		t.Errorf("issues = %+v, want %+v", issues, want)
	}
	if p.Checked {
		t.Error("Checked = true, want false")
	}
	if !reflect.DeepEqual(summarize(p), summarize(built)) || !slices.Equal(checks(p), checks(built)) {
		t.Errorf("plan changed:\n%+v\nwant\n%+v", summarize(p), summarize(built))
	}
}

func TestVerifyNothingToCheck(t *testing.T) {
	t.Parallel()
	var asked [][]plan.Query
	p, issues := plan.Verify(plan.Plan{Target: trixie}, fakeQuerier{asked: &asked})
	if len(asked) > 0 || len(issues) > 0 || !p.Checked {
		t.Errorf("asked %v, issues %v, Checked %v; want no query, no issue, Checked", asked, issues, p.Checked)
	}
}

// TestVerifyNativeQueryFails checks that with dnf and pacman a package
// asked with a version is an error when the query fails: it would be
// installed with whatever version the repositories offer. With pacman
// every package is: pacman.conf may ignore it.
func TestVerifyNativeQueryFails(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	m := &manifest.Manifest{Tools: map[string]manifest.Tool{"node": long("24", false), "git": short("latest")}}
	ignoredGit := manifest.Issue{Severity: manifest.Error, Path: "tools.git", Message: "cannot check whether " +
		"pacman.conf ignores git (IgnorePkg, IgnoreGroup), and valise does not install it with pacman without that check"}
	for _, tt := range []struct {
		target catalog.Target
		tool   string
		pkg    string
		others manifest.Issues
	}{
		{fedora, "dnf", "nodejs24-bin", nil},
		{arch, "pacman", "nodejs", manifest.Issues{ignoredGit}},
	} {
		built, _ := plan.Build(m, c, tt.target, withSystemd)
		p, issues := plan.Verify(built, fakeQuerier{err: errors.New("no cache")})
		want := append(manifest.Issues{
			{Severity: manifest.Warning, Path: "tools", Message: "could not check packages with " + tt.tool + ": no cache"},
		}, tt.others...)
		want = append(want, manifest.Issue{Severity: manifest.Error, Path: "tools.node.version", Message: "cannot check that " +
			tt.tool + " offers a 24 version of " + tt.pkg + ", and valise does not install it with " + tt.tool +
			" without that check"})
		if !slices.Equal(issues, want) {
			t.Errorf("%s: issues =\n%+v\nwant\n%+v", tt.tool, issues, want)
		}
		if p.Checked {
			t.Errorf("%s: Checked = true, want false", tt.tool)
		}
	}
}

// TestVerifyKeepsInput checks that Verify does not modify the plan it is
// given when it leaves a tool out.
func TestVerifyKeepsInput(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	m := &manifest.Manifest{Tools: map[string]manifest.Tool{"postgresql": long("16.4", true), "node": short("lts")}}
	built, _ := plan.Build(m, c, trixie, withSystemd)
	before := summarize(built)
	_, issues := plan.Verify(built, fakeQuerier{offered: map[plan.Query][]plan.Available{
		apt("postgresql-16"): offer(pgdgURI, "16.3-1"),
	}})
	if len(issues) != 1 {
		t.Fatalf("issues = %+v, want one", issues)
	}
	if got := summarize(built); !reflect.DeepEqual(got, before) {
		t.Errorf("input plan changed:\n%+v\nwant\n%+v", got, before)
	}
}

var (
	fedora = catalog.Target{Manager: platform.ManagerDNF, OS: platform.OSLinux}
	arch   = catalog.Target{Manager: platform.ManagerPacman, OS: platform.OSLinux}
)

func TestBuildNative(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	tools := map[string]manifest.Tool{
		"node":   short("lts"),
		"git":    short("latest"),
		"nginx":  long("", true),
		"redis":  long("latest", true),
		"vscode": short("latest"),
	}
	tests := []struct {
		name     string
		target   catalog.Target
		facts    plan.Facts
		want     summary
		versions map[string]string
		issues   manifest.Issues
	}{
		{
			name:   "dnf: one install line, systemd units, no repository",
			target: fedora,
			facts:  withSystemd,
			want: summary{
				install: []string{"sudo dnf install -y --setopt=install_weak_deps=False -- git nginx nodejs26-bin valkey"},
				services: []string{
					"nginx: sudo systemctl enable --now nginx",
					"redis: sudo systemctl enable --now valkey",
				},
			},
			versions: map[string]string{"nodejs26-bin": "26"},
			issues: manifest.Issues{
				{Severity: manifest.Warning, Path: "tools.redis.version", Message: "Fedora ships Valkey, a Redis-compatible " +
					"fork, instead of Redis: valise installs valkey and its valkey service. The redis-server and " +
					"redis-cli names come with valkey-compat-redis."},
				{Severity: manifest.Error, Path: "tools.vscode", Message: "vscode is not available with dnf on this platform"},
			},
		},
		{
			name:   "pacman without systemd on WSL",
			target: arch,
			facts:  wslNoInit,
			want: summary{
				install: []string{"sudo pacman -S --needed --noconfirm -- git nginx nodejs valkey"},
			},
			versions: map[string]string{"nodejs": "26"},
			issues: manifest.Issues{
				{Severity: manifest.Warning, Path: "tools.nginx.service",
					Message: "systemd is not running, so nginx is not enabled; turn systemd on in /etc/wsl.conf " +
						"([boot] systemd=true), restart WSL and run: sudo systemctl enable --now nginx"},
				{Severity: manifest.Warning, Path: "tools.redis.version", Message: "Arch Linux ships Valkey, a " +
					"Redis-compatible fork, instead of Redis: valise installs valkey, which also provides redis-server " +
					"and the redis service."},
				{Severity: manifest.Warning, Path: "tools.redis.service",
					Message: "systemd is not running, so valkey is not enabled; turn systemd on in /etc/wsl.conf " +
						"([boot] systemd=true), restart WSL and run: sudo systemctl enable --now valkey"},
				{Severity: manifest.Error, Path: "tools.vscode",
					Message: "vscode is not available with pacman on this platform"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p, issues := plan.Build(&manifest.Manifest{Tools: tools}, c, tt.target, tt.facts)
			if got := summarize(p); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("plan =\n%+v\nwant\n%+v", got, tt.want)
			}
			versions := map[string]string{}
			for _, pkg := range p.Packages {
				if pkg.VersionPrefix != "" {
					versions[pkg.Name] = pkg.VersionPrefix
				}
			}
			if !reflect.DeepEqual(versions, tt.versions) {
				t.Errorf("version prefixes = %v, want %v", versions, tt.versions)
			}
			if !slices.Equal(issues, tt.issues) {
				t.Errorf("issues =\n%+v\nwant\n%+v", issues, tt.issues)
			}
		})
	}
}

func TestVerifyNative(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	tests := []struct {
		name    string
		target  catalog.Target
		tools   map[string]manifest.Tool
		offered map[plan.Query][]plan.Available
		install []string
		checks  []string
		issues  manifest.Issues
	}{
		{
			name:   "dnf: versions checked, none pinned",
			target: fedora,
			tools:  map[string]manifest.Tool{"node": short("24.22"), "git": short("latest")},
			offered: map[plan.Query][]plan.Available{
				apt("nodejs24-bin"): offer("updates", "1:24.22.3-1.fc45"),
				apt("git"):          offer("updates", "2.56.1-1.fc45"),
			},
			install: []string{"sudo dnf install -y --setopt=install_weak_deps=False -- git nodejs24-bin"},
			checks:  []string{"git verified 2.56.1-1.fc45", "nodejs24-bin verified 1:24.22.3-1.fc45"},
		},
		{
			name:   "dnf: a major the repositories do not have",
			target: fedora,
			tools:  map[string]manifest.Tool{"postgresql": long("17", false), "git": short("latest")},
			offered: map[plan.Query][]plan.Available{
				apt("postgresql-server"): offer("fedora", "18.3-12.fc45"),
				apt("git"):               offer("updates", "2.56.1-1.fc45"),
			},
			install: []string{"sudo dnf install -y --setopt=install_weak_deps=False -- git"},
			checks:  []string{"git verified 2.56.1-1.fc45"},
			issues: manifest.Issues{{Severity: manifest.Error, Path: "tools.postgresql.version",
				Message: "no 17 version of postgresql-server is available; dnf offers 18.3 and valise cannot pin another version with dnf"}},
		},
		{
			name:   "pacman: a package pacman.conf ignores",
			target: arch,
			tools:  map[string]manifest.Tool{"jq": short("latest"), "git": short("latest")},
			offered: map[plan.Query][]plan.Available{
				apt("jq"):  {{Version: "1.8.2-1", Source: "extra", Blocked: "pacman.conf ignores it (IgnorePkg j*)"}},
				apt("git"): offer("extra", "2.56.1-1"),
			},
			install: []string{"sudo pacman -S --needed --noconfirm -- git"},
			checks:  []string{"git verified 2.56.1-1"},
			issues: manifest.Issues{{Severity: manifest.Error, Path: "tools.jq",
				Message: "valise does not install jq with pacman: pacman.conf ignores it (IgnorePkg j*)"}},
		},
		{
			name:    "dnf: package not in the cache",
			target:  fedora,
			tools:   map[string]manifest.Tool{"jq": short("latest")},
			offered: map[plan.Query][]plan.Available{},
			issues: manifest.Issues{{Severity: manifest.Error, Path: "tools.jq",
				Message: "package jq is not available in the dnf repositories; valise reads the dnf metadata cache; " +
					"if the package should exist, refresh it with 'sudo dnf makecache'"}},
		},
		{
			name:   "pacman: the first repository wins, epoch ignored",
			target: arch,
			tools:  map[string]manifest.Tool{"node": short("lts")},
			offered: map[plan.Query][]plan.Available{
				apt("nodejs"): append(offer("extra", "1:26.14.0-1"), offer("extra-testing", "1:27.0.0-1")...),
			},
			install: []string{"sudo pacman -S --needed --noconfirm -- nodejs"},
			checks:  []string{"nodejs verified 1:26.14.0-1"},
		},
		{
			name:   "pacman: prefix does not match a longer number",
			target: arch,
			tools:  map[string]manifest.Tool{"node": short("2")},
			offered: map[plan.Query][]plan.Available{
				apt("nodejs"): offer("extra", "26.14.0-1"),
			},
			issues: manifest.Issues{{Severity: manifest.Error, Path: "tools.node",
				Message: "no 2 version of nodejs is available; pacman offers 26.14.0 and valise cannot pin another version with pacman"}},
		},
		{
			name:    "pacman: unknown package hints at a full upgrade",
			target:  arch,
			tools:   map[string]manifest.Tool{"jq": short("latest")},
			offered: map[plan.Query][]plan.Available{},
			issues: manifest.Issues{{Severity: manifest.Error, Path: "tools.jq",
				Message: "package jq is not available in the pacman repositories; valise reads the pacman sync databases; " +
					"if the package should exist, update the system with 'sudo pacman -Syu' first"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			built, problems := plan.Build(&manifest.Manifest{Tools: tt.tools}, c, tt.target, withSystemd)
			if len(problems) > 0 {
				t.Fatalf("Build() problems: %+v", problems)
			}
			p, issues := plan.Verify(built, fakeQuerier{offered: tt.offered})
			if got := summarize(p).install; !slices.Equal(got, tt.install) {
				t.Errorf("install = %q, want %q", got, tt.install)
			}
			if got := checks(p); !slices.Equal(got, tt.checks) {
				t.Errorf("checks = %q, want %q", got, tt.checks)
			}
			if !slices.Equal(issues, tt.issues) {
				t.Errorf("issues =\n%+v\nwant\n%+v", issues, tt.issues)
			}
		})
	}
}

func TestQueryTool(t *testing.T) {
	t.Parallel()
	for m, want := range map[platform.ManagerName]string{
		platform.ManagerAPT: "apt-cache", platform.ManagerDNF: "dnf", platform.ManagerPacman: "pacman", platform.ManagerBrew: "brew",
	} {
		if got := plan.QueryTool(m); got != want {
			t.Errorf("QueryTool(%s) = %q, want %q", m, got, want)
		}
	}
}
