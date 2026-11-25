package plan_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/plan"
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
