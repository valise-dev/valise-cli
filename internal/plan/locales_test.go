package plan_test

import (
	"errors"
	"io/fs"
	"maps"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/locale"
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// fakeLocales is a machine with the locales of list (locale -a), those of
// charmaps (locale charmap, by name; the C locale for others), the files
// of files (by path; a definition is any entry, and a directory is the
// entries under it) and /etc/locale.gen owned by uid and gid with mode.
type fakeLocales struct {
	list     string
	listErr  error
	charmaps map[string]string
	charErr  error
	files    map[string]string
	symlink  bool
	mode     fs.FileMode
	uid, gid uint32
	noOwner  bool
}

func (f *fakeLocales) AvailableLocales() ([]byte, error) { return []byte(f.list), f.listErr }

func (f *fakeLocales) LocaleCharmap(n locale.Name) ([]byte, error) {
	if c, ok := f.charmaps[n.String()]; ok {
		return []byte(c + "\n"), f.charErr
	}
	return []byte("ANSI_X3.4-1968\n"), f.charErr
}

func (f *fakeLocales) ReadFile(p string) ([]byte, error) {
	data, ok := f.files[p]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return []byte(data), nil
}

func (f *fakeLocales) ReadDir(dir string) ([]fs.DirEntry, error) {
	var entries []fs.DirEntry
	for _, p := range slices.Sorted(maps.Keys(f.files)) {
		if path.Dir(p) == dir {
			entries = append(entries, dirEntry(path.Base(p)))
		}
	}
	if entries == nil {
		return nil, fs.ErrNotExist
	}
	return entries, nil
}

// dirEntry is an entry of a directory, by its name.
type dirEntry string

func (d dirEntry) Name() string             { return string(d) }
func (dirEntry) IsDir() bool                { return false }
func (dirEntry) Type() fs.FileMode          { return 0 }
func (dirEntry) Info() (fs.FileInfo, error) { return fileInfo(0o644), nil }

func (f *fakeLocales) Lstat(p string) (fs.FileInfo, error) {
	if _, ok := f.files[p]; !ok {
		return nil, fs.ErrNotExist
	}
	if p == plan.LocaleGenPath && f.symlink {
		return fileInfo(fs.ModeSymlink | 0o777), nil
	}
	mode := f.mode
	if mode == 0 {
		mode = 0o644
	}
	return fileInfo(mode), nil
}

func (f *fakeLocales) Ownership(fs.FileInfo) (uid, gid uint32, ok bool) {
	return f.uid, f.gid, !f.noOwner
}

const (
	builtins     = "C\nC.utf8\nPOSIX\n"
	supportedTxt = "de_DE.UTF-8 UTF-8\nen_US.UTF-8 UTF-8\nen_US ISO-8859-1\n"
	debianGen    = "# This file lists locales that you wish to have built.\n\n# de_DE.UTF-8 UTF-8\n# en_US.UTF-8 UTF-8\n"
	enUSDef      = plan.LocaleDefinitions + "/en_US"
	deDEDef      = plan.LocaleDefinitions + "/de_DE"
)

var planTime = time.Date(2026, 12, 23, 10, 15, 0, 0, time.UTC)

const backupPath = "/etc/locale.gen.valise-backup-20261223-101500"

// debianWithLocales is Debian with the package locales installed.
func debianWithLocales() *fakeLocales {
	return &fakeLocales{list: builtins, files: map[string]string{
		plan.SupportedPath: supportedTxt, plan.LocaleGenPath: debianGen, enUSDef: "", deDEDef: "",
	}}
}

var (
	debian       = platform.Distro{ID: "debian"}
	dnfTarget    = catalog.Target{Manager: platform.ManagerDNF, OS: platform.OSLinux}
	pacmanTarget = catalog.Target{Manager: platform.ManagerPacman, OS: platform.OSLinux}
)

func planLocales(t *testing.T, target catalog.Target, vars map[string]string, m plan.LocaleMachine, q plan.Querier) (plan.Plan, manifest.Issues) {
	t.Helper()
	return plan.AddLocales(plan.Plan{Target: target}, vars, debian, m, q, nil, planTime)
}

// fakeInstalled are the packages installed, by name.
type fakeInstalled struct {
	names []string
	err   error
}

func (f fakeInstalled) Installed(queries []plan.Query) (map[plan.Query]string, error) {
	out := map[plan.Query]string{}
	for _, q := range queries {
		if slices.Contains(f.names, q.Name) {
			out[q] = "2.44-3.fc45"
		}
	}
	return out, f.err
}

func commandStrings(cmds []plan.Command) []string {
	out := make([]string, len(cmds))
	for i, c := range cmds {
		out[i] = c.String()
	}
	return out
}

func issueStrings(issues manifest.Issues) []string {
	var out []string
	for _, i := range issues {
		out = append(out, i.Severity.String()+" "+i.Path+": "+i.Message)
	}
	return out
}

func TestAddLocalesNothingToDo(t *testing.T) {
	tests := []struct {
		desc string
		vars map[string]string
		list string
	}{
		{"no locale variables", map[string]string{"EDITOR": "vim", "LC_TERMINAL": "iTerm2", "LANGUAGE": "en_US:en"}, builtins},
		{"built-in locales", map[string]string{"LANG": "C.UTF-8", "LC_ALL": "C", "LC_COLLATE": "POSIX"}, builtins},
		{"empty value", map[string]string{"LANG": ""}, builtins},
		{"already available", map[string]string{"LANG": "en_US.UTF-8", "LC_TIME": "en_US.utf8"}, builtins + "en_US.utf8\n"},
	}
	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			m := debianWithLocales()
			m.list = tt.list
			pl, issues := planLocales(t, trixie, tt.vars, m, nil)
			if pl.Locales != nil || len(issues) > 0 || len(pl.Install) > 0 || pl.HasSteps() {
				t.Errorf("AddLocales = %+v, %v, want nothing", pl.Locales, issues)
			}
		})
	}
}

func TestAddLocalesInvalidValue(t *testing.T) {
	_, issues := planLocales(t, trixie, map[string]string{"LANG": "$HOME/en", "LC_TIME": "en_US.UTF-8;x"}, debianWithLocales(), nil)
	got := issueStrings(issues)
	if len(got) != 2 || !strings.HasPrefix(got[0], "warning env_vars.LANG: \"$HOME/en\" is not checked or generated") ||
		!strings.HasPrefix(got[1], "warning env_vars.LC_TIME:") {
		t.Errorf("issues = %q", got)
	}
}

func TestAddLocalesDebianBeforeLocalesPackage(t *testing.T) {
	m := &fakeLocales{list: builtins, files: map[string]string{}}
	base := plan.Plan{Target: trixie, Packages: []plan.Package{{ToolID: "jq", Name: "jq"}}}
	pl, issues := plan.AddLocales(base, map[string]string{"LANG": "en_US.UTF-8", "LC_ALL": "en_US.utf8"}, debian, m, nil, nil, planTime)
	if len(issues) > 0 {
		t.Fatalf("issues = %v", issues)
	}
	l := pl.Locales
	if l == nil || l.Gen == nil || !l.Gen.Edit || !l.Gen.AfterInstall || !reflect.DeepEqual(l.Packages, []string{"locales"}) {
		t.Fatalf("Locales = %+v", l)
	}
	if len(l.Missing) != 1 || !reflect.DeepEqual(l.Missing[0].Vars, []string{"LANG", "LC_ALL"}) || l.Missing[0].Entry != "" {
		t.Errorf("Missing = %+v", l.Missing)
	}
	wantInstall := []string{"sudo apt-get install -y --no-remove --no-install-recommends jq locales"}
	if got := commandStrings(pl.Install); !reflect.DeepEqual(got, wantInstall) {
		t.Errorf("Install = %q, want %q", got, wantInstall)
	}
	want := []string{
		"sudo apt-get install -y --no-remove --no-install-recommends jq locales",
		"sudo cp -p -- /etc/locale.gen " + backupPath,
		"sudo install -m 0644 -o 0 -g 0 /dev/stdin /etc/locale.gen.valise-new",
		"sudo mv -f -T -- /etc/locale.gen.valise-new /etc/locale.gen",
		"sudo locale-gen",
	}
	if got := commandStrings(pl.Steps()); !reflect.DeepEqual(got, want) {
		t.Errorf("Steps = %q, want %q", got, want)
	}
	if !pl.HasSteps() || !pl.HasChanges() {
		t.Error("the plan has no steps")
	}
}

func TestAddLocalesDebianInstalled(t *testing.T) {
	m := debianWithLocales()
	m.mode, m.uid, m.gid = 0o640, 0, 42
	pl, issues := planLocales(t, trixie, map[string]string{"LANG": "en_US.UTF-8"}, m, nil)
	if len(issues) > 0 {
		t.Fatalf("issues = %v", issues)
	}
	l := pl.Locales
	if l == nil || len(l.Packages) > 0 || len(pl.Install) > 0 || l.Gen.AfterInstall || !l.Gen.Edit {
		t.Fatalf("Locales = %+v", l)
	}
	if l.Missing[0].Entry != "en_US.UTF-8 UTF-8" || l.Missing[0].Enabled {
		t.Errorf("Missing = %+v", l.Missing)
	}
	if got := commandStrings(pl.Steps())[1]; got != "sudo install -m 0640 -o 0 -g 42 /dev/stdin /etc/locale.gen.valise-new" {
		t.Errorf("write = %q", got)
	}
}

func TestAddLocalesEnabledNotGenerated(t *testing.T) {
	m := debianWithLocales()
	m.files[plan.LocaleGenPath] = "en_US.UTF-8 UTF-8\n"
	pl, issues := planLocales(t, trixie, map[string]string{"LANG": "en_US.UTF-8"}, m, nil)
	if len(issues) > 0 {
		t.Fatalf("issues = %v", issues)
	}
	if got := commandStrings(pl.Steps()); !reflect.DeepEqual(got, []string{"sudo locale-gen"}) {
		t.Errorf("Steps = %q", got)
	}
	if !pl.Locales.Missing[0].Enabled || pl.Locales.Gen.Edit {
		t.Errorf("Locales = %+v", pl.Locales)
	}
}

func TestAddLocalesNotSupported(t *testing.T) {
	tests := []struct {
		desc   string
		target catalog.Target
		m      func() *fakeLocales
		value  string
		want   string
	}{
		{"not in SUPPORTED", trixie, debianWithLocales, "fr_FR.UTF-8", "/usr/share/i18n/SUPPORTED does not list it"},
		{
			"definition missing", trixie, func() *fakeLocales {
				m := debianWithLocales()
				delete(m.files, deDEDef)
				return m
			}, "de_DE.UTF-8", "its definition /usr/share/i18n/locales/de_DE is missing",
		},
		{
			"arch without SUPPORTED, not listed", pacmanTarget, func() *fakeLocales {
				return &fakeLocales{list: builtins, files: map[string]string{plan.LocaleGenPath: "#en_US.UTF-8 UTF-8  \n", deDEDef: ""}}
			}, "de_DE.UTF-8", "neither /usr/share/i18n/SUPPORTED nor /etc/locale.gen lists it",
		},
		{
			"locale.gen is a link", trixie, func() *fakeLocales {
				m := debianWithLocales()
				m.symlink = true
				return m
			}, "en_US.UTF-8", "/etc/locale.gen is not a regular file",
		},
	}
	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			pl, issues := planLocales(t, tt.target, map[string]string{"LANG": tt.value}, tt.m(), nil)
			got := issueStrings(issues)
			if pl.Locales != nil || len(got) != 1 || !strings.HasPrefix(got[0], "warning env_vars.LANG: the locale "+tt.value+" is not generated") ||
				!strings.Contains(got[0], tt.want) {
				t.Errorf("AddLocales = %+v, %q, want a warning with %q", pl.Locales, got, tt.want)
			}
			if pl.HasSteps() {
				t.Error("the plan has steps")
			}
		})
	}
}

func TestAddLocalesArch(t *testing.T) {
	m := &fakeLocales{list: builtins, files: map[string]string{plan.LocaleGenPath: "#en_US.UTF-8 UTF-8  \n", enUSDef: ""}}
	pl, issues := planLocales(t, pacmanTarget, map[string]string{"LANG": "en_US.UTF-8"}, m, nil)
	if len(issues) > 0 {
		t.Fatalf("issues = %v", issues)
	}
	l := pl.Locales
	if l == nil || len(l.Packages) > 0 || len(pl.Install) > 0 || l.Missing[0].Entry != "en_US.UTF-8 UTF-8" || len(l.Commands()) != 4 {
		t.Errorf("Locales = %+v", l)
	}
}

func TestAddLocalesFedora(t *testing.T) {
	m := &fakeLocales{list: builtins}
	vars := map[string]string{"LANG": "en_US.UTF-8", "LC_TIME": "en_GB.UTF-8", "LC_PAPER": "de_DE.UTF-8"}
	q := fakeQuerier{offered: map[plan.Query][]plan.Available{
		{Name: "glibc-langpack-en"}: offer("fedora", "2.44-3.fc45"),
	}}
	pl, issues := planLocales(t, dnfTarget, vars, m, q)
	got := issueStrings(issues)
	if len(got) != 1 || got[0] != "warning env_vars.LC_PAPER: the locale de_DE.UTF-8 is not generated: dnf does not offer the package glibc-langpack-de" {
		t.Errorf("issues = %q", got)
	}
	l := pl.Locales
	if l == nil || l.Gen != nil || l.Method != plan.LangpackMethod || !reflect.DeepEqual(l.Packages, []string{"glibc-langpack-en"}) || len(l.Missing) != 2 {
		t.Fatalf("Locales = %+v", l)
	}
	want := []string{"sudo dnf install -y --setopt=install_weak_deps=False -- glibc-langpack-en"}
	if got := commandStrings(pl.Steps()); !reflect.DeepEqual(got, want) {
		t.Errorf("Steps = %q, want %q", got, want)
	}

	// Unchecked: both packages; with a warning when dnf cannot be queried,
	// without one when it is not (--no-verify).
	for _, tt := range []struct {
		q    plan.Querier
		want []string
	}{
		{nil, nil},
		{fakeQuerier{err: errors.New("no cache")}, []string{
			"warning env_vars.LC_PAPER: could not check the package glibc-langpack-de, which the locale de_DE.UTF-8 needs, with dnf: no cache",
			"warning env_vars.LC_TIME: could not check the package glibc-langpack-en, which the locale en_GB.UTF-8 needs, with dnf: no cache",
			"warning env_vars.LANG: could not check the package glibc-langpack-en, which the locale en_US.UTF-8 needs, with dnf: no cache",
		}},
	} {
		pl, issues = planLocales(t, dnfTarget, vars, m, tt.q)
		if got := issueStrings(issues); !slices.Equal(got, tt.want) {
			t.Errorf("unchecked: issues = %q, want %q", got, tt.want)
		}
		if !reflect.DeepEqual(pl.Locales.Packages, []string{"glibc-langpack-de", "glibc-langpack-en"}) || len(pl.Locales.Missing) != 3 {
			t.Errorf("unchecked: %+v", pl.Locales)
		}
	}
}

// TestLocalesFedoraUnsupported follows two runs of unpack with a locale
// glibc does not have: dnf offers the langpack of its language, which is
// installed once.
func TestLocalesFedoraUnsupported(t *testing.T) {
	vars := map[string]string{"LANG": "en_XX.UTF-8", "LC_TIME": "en_US.UTF-8"}
	q := fakeQuerier{offered: map[plan.Query][]plan.Available{
		{Name: "glibc-langpack-en"}: offer("fedora", "2.44-3.fc45"),
	}}
	const warning = "warning env_vars.LANG: the locale en_XX.UTF-8 is not supported: glibc-langpack-en is installed and does not have it"
	m := &fakeLocales{list: builtins}

	first, issues := plan.AddLocales(plan.Plan{Target: dnfTarget}, vars, debian, m, q, fakeInstalled{}, planTime)
	if len(issues) > 0 || first.Locales == nil || !slices.Equal(first.Locales.Packages, []string{"glibc-langpack-en"}) {
		t.Fatalf("first: %+v, %v", first.Locales, issues)
	}
	m.list += "en_US\nen_US.utf8\n"
	if got := issueStrings(first.Locales.Unavailable(m)); !slices.Equal(got, []string{warning}) {
		t.Errorf("after the install: %q, want %q", got, warning)
	}

	second, issues := plan.AddLocales(plan.Plan{Target: dnfTarget}, vars, debian, m, q, fakeInstalled{names: []string{"glibc-langpack-en"}}, planTime)
	if got := issueStrings(issues); !slices.Equal(got, []string{warning}) {
		t.Errorf("second: issues = %q, want %q", got, warning)
	}
	if second.Locales != nil || second.HasSteps() {
		t.Errorf("second: %+v, %v, want nothing", second.Locales, second.Install)
	}
}

func TestLocalesFedoraInstalled(t *testing.T) {
	vars := map[string]string{"LANG": "en_XX.UTF-8", "LC_TIME": "vi_VN.UTF-8"}
	m := &fakeLocales{list: builtins}
	tests := []struct {
		desc      string
		installed plan.InstalledReader
		packages  []string
		want      []string
	}{
		{
			"one of two langpacks", fakeInstalled{names: []string{"glibc-langpack-en"}}, []string{"glibc-langpack-vi"},
			[]string{"warning env_vars.LANG: the locale en_XX.UTF-8 is not supported: glibc-langpack-en is installed and does not have it"},
		},
		{
			"rpm fails", fakeInstalled{err: errors.New("no rpm")}, []string{"glibc-langpack-en", "glibc-langpack-vi"},
			[]string{
				"warning env_vars.LANG: could not check whether the package glibc-langpack-en is installed: no rpm",
				"warning env_vars.LC_TIME: could not check whether the package glibc-langpack-vi is installed: no rpm",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			pl, issues := plan.AddLocales(plan.Plan{Target: dnfTarget}, vars, debian, m, nil, tt.installed, planTime)
			if got := issueStrings(issues); !slices.Equal(got, tt.want) {
				t.Errorf("issues = %q, want %q", got, tt.want)
			}
			if pl.Locales == nil || !slices.Equal(pl.Locales.Packages, tt.packages) || len(pl.Locales.Missing) != len(tt.packages) {
				t.Errorf("Locales = %+v, want the packages %q", pl.Locales, tt.packages)
			}
		})
	}
}

func TestLocalesUnavailable(t *testing.T) {
	var none *plan.Locales
	m := &fakeLocales{listErr: errors.New("boom")}
	if issues := none.Unavailable(m); issues != nil {
		t.Errorf("nil: %v", issues)
	}
	pl, _ := planLocales(t, trixie, map[string]string{"LANG": "en_US.UTF-8"}, debianWithLocales(), nil)
	if issues := pl.Locales.Unavailable(debianWithLocales()); issues != nil {
		t.Errorf("locale-gen: %v", issues)
	}
	pl, _ = planLocales(t, dnfTarget, map[string]string{"LANG": "en_US.UTF-8"}, &fakeLocales{list: builtins}, nil)
	want := []string{"warning env_vars: cannot list the locales of this machine with locale -a: boom, so the locales installed are not checked"}
	if got := issueStrings(pl.Locales.Unavailable(m)); !slices.Equal(got, want) {
		t.Errorf("list error: %q, want %q", got, want)
	}
}

func TestLocaleEditNotGenerated(t *testing.T) {
	m := debianWithLocales()
	pl, _ := planLocales(t, trixie, map[string]string{"LANG": "en_US.UTF-8"}, m, nil)
	edit, issues, err := pl.Locales.Recheck(m)
	if err != nil || len(issues) > 0 || len(edit.Wanted) != 1 {
		t.Fatalf("Recheck = %+v, %v, %v", edit, issues, err)
	}
	tests := []struct {
		name string
		edit plan.LocaleEdit
		m    *fakeLocales
		want []string
	}{
		{"generated", edit, &fakeLocales{list: builtins + "en_US.utf8\n"}, nil},
		{"still missing", edit, &fakeLocales{list: builtins}, []string{
			"warning env_vars.LANG: the locale en_US.UTF-8 is not generated: locale-gen ran and this machine still does not have it (see its output)",
		}},
		{"list error", edit, &fakeLocales{listErr: errors.New("boom")}, []string{
			"warning env_vars: cannot list the locales of this machine with locale -a: boom, so the locales generated are not checked",
		}},
		{"nothing to generate", plan.LocaleEdit{}, &fakeLocales{listErr: errors.New("boom")}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := issueStrings(tt.edit.NotGenerated(tt.m)); !slices.Equal(got, tt.want) {
				t.Errorf("NotGenerated = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestMissingLocalesCharmap covers the locales locale -a lists without
// their codeset.
func TestMissingLocalesCharmap(t *testing.T) {
	fedora := func() *fakeLocales {
		return &fakeLocales{list: builtins + "en_US\nen_US.utf8\nsr_RS\nsr_RS@latin\nvi_VN\n", charmaps: map[string]string{
			"vi_VN.UTF-8": "UTF-8", "en_US.ISO-8859-1": "ISO-8859-1", "sr_RS.UTF-8@latin": "UTF-8",
			// Not what the codeset asks for.
			"de_DE.ISO-8859-15": "ISO-8859-1", "eo": "UTF-8",
		}}
	}
	tests := []struct {
		name    string
		charErr error
		missing bool
	}{
		{name: "vi_VN.UTF-8"},
		{name: "vi_VN"},
		{name: "en_US.UTF-8"},
		{name: "en_US.ISO-8859-1"},
		{name: "sr_RS.UTF-8@latin"},
		{name: "vi_VN.UTF-8", charErr: errors.New("boom"), missing: true},
		{name: "en_US.UTF-8", charErr: errors.New("boom")},
		{name: "en_XX.UTF-8", missing: true},
		{name: "en_XX.ANSI-X341968", missing: true},
		{name: "de_DE.ISO-8859-15", missing: true},
		{name: "eo", missing: true},
	}
	for _, tt := range tests {
		m := fedora()
		m.charErr = tt.charErr
		missing, issues := plan.MissingLocales(map[string]string{"LANG": tt.name}, m)
		if len(issues) > 0 || (len(missing) == 1) != tt.missing {
			t.Errorf("MissingLocales(%s, error %v) = %v, %v, want missing %v", tt.name, tt.charErr, missing, issues, tt.missing)
		}
	}
}

// TestAddLocalesWithoutCodeset covers the locales SUPPORTED lists without
// the codeset in their name.
func TestAddLocalesWithoutCodeset(t *testing.T) {
	const (
		supported = "en_US.UTF-8 UTF-8\nen_US ISO-8859-1\nsr_RS@latin UTF-8\nsr_RS UTF-8\nvi_VN UTF-8\n"
		gen       = "# en_US ISO-8859-1\n# en_US.UTF-8 UTF-8\n# sr_RS UTF-8\n# sr_RS@latin UTF-8\n# vi_VN UTF-8\n"
	)
	for name, entry := range map[string]string{
		"vi_VN.UTF-8":       "vi_VN UTF-8",
		"en_US.ISO-8859-1":  "en_US ISO-8859-1",
		"en_US.UTF-8":       "en_US.UTF-8 UTF-8",
		"sr_RS.UTF-8@latin": "sr_RS@latin UTF-8",
	} {
		t.Run(name, func(t *testing.T) {
			m := &fakeLocales{list: builtins, files: map[string]string{
				plan.SupportedPath: supported, plan.LocaleGenPath: gen, enUSDef: "",
				plan.LocaleDefinitions + "/sr_RS": "", plan.LocaleDefinitions + "/vi_VN": "",
			}}
			vars := map[string]string{"LANG": name}
			pl, issues := planLocales(t, trixie, vars, m, nil)
			if len(issues) > 0 || pl.Locales == nil || pl.Locales.Missing[0].Entry != entry {
				t.Fatalf("AddLocales = %+v, %v, want the entry %q", pl.Locales, issues, entry)
			}
			edit, issues, err := pl.Locales.Recheck(m)
			want := strings.Replace(gen, "# "+entry+"\n", entry+"\n", 1)
			if err != nil || len(issues) > 0 || !edit.Generate || string(edit.Content) != want {
				t.Errorf("Recheck = %+v (%q), %v, %v, want %q", edit, edit.Content, issues, err, want)
			}

			// Generated: a second unpack does nothing.
			m.files[plan.LocaleGenPath] = want
			m.charmaps = map[string]string{name: strings.Fields(entry)[1]}
			if again, issues := planLocales(t, trixie, vars, m, nil); again.Locales != nil || len(issues) > 0 {
				t.Errorf("second run: %+v, %v", again.Locales, issues)
			}
			edit, issues, err = pl.Locales.Recheck(m)
			if err != nil || len(issues) > 0 || !edit.AllAvailable || edit.Generate || edit.Content != nil {
				t.Errorf("Recheck when generated = %+v, %v, %v", edit, issues, err)
			}
		})
	}

	// "en_US ISO-8859-1" is not en_US.UTF-8.
	m := &fakeLocales{list: builtins, files: map[string]string{
		plan.SupportedPath: "en_US ISO-8859-1\n", plan.LocaleGenPath: "en_US ISO-8859-1\n", enUSDef: "",
	}}
	pl, issues := planLocales(t, trixie, map[string]string{"LANG": "en_US.UTF-8"}, m, nil)
	if pl.Locales != nil || len(issues) != 1 || !strings.Contains(issues[0].Message, "SUPPORTED does not list it") {
		t.Errorf("only en_US ISO-8859-1: %+v, %v", pl.Locales, issues)
	}
}

func TestAddLocalesAptPackageNotOffered(t *testing.T) {
	m := &fakeLocales{list: builtins, files: map[string]string{}}
	pl, issues := planLocales(t, trixie, map[string]string{"LANG": "en_US.UTF-8"}, m, fakeQuerier{offered: map[plan.Query][]plan.Available{}})
	got := issueStrings(issues)
	if pl.Locales != nil || len(pl.Install) > 0 || len(got) != 1 ||
		got[0] != "warning env_vars.LANG: the locale en_US.UTF-8 is not generated: apt-cache does not offer the package locales" {
		t.Errorf("AddLocales = %+v, %q", pl.Locales, got)
	}
}

func TestAddLocalesAptUnchecked(t *testing.T) {
	const (
		hint       = "; the apt package lists are empty; run 'sudo apt-get update' first"
		notOffered = "warning env_vars.LANG: the locale en_US.UTF-8 is not generated: apt-cache does not offer the package locales"
		failed     = "warning env_vars.LANG: could not check the package locales, which the locale en_US.UTF-8 needs, with apt-cache: boom"
	)
	tests := []struct {
		desc    string
		q       plan.Querier
		want    string
		planned bool
	}{
		{"empty lists", indexQuerier{empty: true}, notOffered + hint, false},
		{"lists present", indexQuerier{}, notOffered, false},
		{"query fails", fakeQuerier{err: errors.New("boom")}, failed, true},
		{"query fails with empty lists", indexQuerier{fakeQuerier: fakeQuerier{err: errors.New("boom")}, empty: true}, failed + hint, true},
	}
	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			m := &fakeLocales{list: builtins, files: map[string]string{}}
			pl, issues := planLocales(t, trixie, map[string]string{"LANG": "en_US.UTF-8"}, m, tt.q)
			if got := issueStrings(issues); !slices.Equal(got, []string{tt.want}) {
				t.Errorf("issues = %q, want %q", got, tt.want)
			}
			if (pl.Locales != nil) != tt.planned || pl.HasSteps() != tt.planned {
				t.Errorf("Locales = %+v, want planned %v", pl.Locales, tt.planned)
			}
		})
	}
}

// TestLocalesGenNotEdited covers the /etc/locale.gen valise does not
// replace, found by the plan or only by Recheck.
func TestLocalesGenNotEdited(t *testing.T) {
	tests := []struct {
		desc string
		set  func(*fakeLocales)
		why  string
	}{
		{"setuid", func(m *fakeLocales) { m.mode = 0o644 | fs.ModeSetuid }, "has the setuid, setgid or sticky bit"},
		{"setgid", func(m *fakeLocales) { m.mode = 0o644 | fs.ModeSetgid }, "has the setuid, setgid or sticky bit"},
		{"sticky", func(m *fakeLocales) { m.mode = 0o644 | fs.ModeSticky }, "has the setuid, setgid or sticky bit"},
		{"link", func(m *fakeLocales) { m.symlink = true }, "is not a regular file"},
	}
	vars := map[string]string{"LANG": "en_US.UTF-8"}
	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			want := []string{"warning env_vars.LANG: the locale en_US.UTF-8 is not generated: /etc/locale.gen " + tt.why + ", so valise does not edit it"}
			m := debianWithLocales()
			before, _ := planLocales(t, trixie, vars, m, nil)
			tt.set(m)
			pl, issues := planLocales(t, trixie, vars, m, nil)
			if got := issueStrings(issues); pl.Locales != nil || !slices.Equal(got, want) {
				t.Errorf("AddLocales = %+v, %q, want %q", pl.Locales, got, want)
			}
			edit, issues, err := before.Locales.Recheck(m)
			if got := issueStrings(issues); err != nil || !slices.Equal(got, want) {
				t.Errorf("Recheck = %q, %v, want %q", got, err, want)
			}
			if edit.Content != nil || edit.Generate || edit.AllAvailable {
				t.Errorf("Recheck = %+v, want nothing to do", edit)
			}

			// Available now: the file does not matter.
			m.list += "en_US.utf8\n"
			edit, issues, err = before.Locales.Recheck(m)
			if err != nil || len(issues) > 0 || !edit.AllAvailable {
				t.Errorf("Recheck when available = %+v, %v, %v", edit, issues, err)
			}
		})
	}
}

func TestLocalesRecheckNoneSupported(t *testing.T) {
	pl, _ := planLocales(t, trixie, map[string]string{"LANG": "fr_FR.UTF-8"}, &fakeLocales{list: builtins, files: map[string]string{}}, nil)
	edit, issues, err := pl.Locales.Recheck(debianWithLocales())
	if err != nil || len(issues) != 1 || edit.Generate || edit.AllAvailable || edit.Content != nil {
		t.Errorf("Recheck = %+v, %v, %v, want one warning and nothing to do", edit, issues, err)
	}
}

func TestAddLocalesMacOSAndListError(t *testing.T) {
	_, issues := planLocales(t, macOS, map[string]string{"LANG": "en_US.UTF-8"}, &fakeLocales{list: "C\nPOSIX\n"}, nil)
	if got := issueStrings(issues); len(got) != 1 || got[0] != "warning env_vars.LANG: the locale en_US.UTF-8 is not available on this machine; valise does not generate locales on darwin" {
		t.Errorf("macOS issues = %q", got)
	}
	pl, issues := planLocales(t, trixie, map[string]string{"LANG": "en_US.UTF-8"}, &fakeLocales{listErr: errors.New("boom")}, nil)
	if got := issueStrings(issues); pl.Locales != nil || len(got) != 1 || !strings.HasPrefix(got[0], "warning env_vars: cannot list the locales") {
		t.Errorf("list error issues = %q", got)
	}
}

func TestLocalesRecheck(t *testing.T) {
	// Planned before the package locales was installed.
	before := &fakeLocales{list: builtins, files: map[string]string{}}
	vars := map[string]string{"LANG": "en_US.UTF-8", "LC_TIME": "fr_FR.UTF-8"}
	pl, _ := planLocales(t, trixie, vars, before, nil)
	if pl.Locales == nil || len(pl.Locales.Missing) != 2 {
		t.Fatalf("Locales = %+v", pl.Locales)
	}

	after := debianWithLocales()
	after.uid, after.gid = 0, 0
	edit, issues, err := pl.Locales.Recheck(after)
	if err != nil {
		t.Fatalf("Recheck: %v", err)
	}
	if got := issueStrings(issues); len(got) != 1 || !strings.Contains(got[0], "fr_FR.UTF-8 is not generated: this machine does not support it") {
		t.Errorf("issues = %q", got)
	}
	want := strings.Replace(debianGen, "# en_US.UTF-8 UTF-8\n", "en_US.UTF-8 UTF-8\n", 1)
	if string(edit.Content) != want || !edit.Exists || !edit.Generate ||
		edit.Write.String() != "sudo install -m 0644 -o 0 -g 0 /dev/stdin /etc/locale.gen.valise-new" {
		t.Errorf("Recheck = %+v", edit)
	}

	// Enabled already: nothing to write, still generated.
	after.files[plan.LocaleGenPath] = want
	edit, _, err = pl.Locales.Recheck(after)
	if err != nil || edit.Content != nil || !edit.Generate || edit.AllAvailable {
		t.Errorf("enabled: %+v, %v", edit, err)
	}

	// Available now: nothing at all, but fr_FR.UTF-8 is still missing.
	after.list = builtins + "en_US.utf8\n"
	edit, _, err = pl.Locales.Recheck(after)
	if err != nil || edit.Content != nil || edit.Generate || edit.AllAvailable {
		t.Errorf("available: %+v, %v", edit, err)
	}

	// No /etc/locale.gen: a new one from SUPPORTED, with no backup.
	after.list = builtins
	delete(after.files, plan.LocaleGenPath)
	edit, _, err = pl.Locales.Recheck(after)
	if err != nil || string(edit.Content) != "en_US.UTF-8 UTF-8\n" || edit.Exists || !edit.Generate {
		t.Errorf("new file: %+v, %v", edit, err)
	}
}

func TestLocalesRecheckChanged(t *testing.T) {
	m := debianWithLocales()
	m.files[plan.LocaleGenPath] = "en_US.UTF-8 UTF-8\n"
	pl, _ := planLocales(t, trixie, map[string]string{"LANG": "en_US.UTF-8"}, m, nil)
	m.files[plan.LocaleGenPath] = debianGen
	if _, _, err := pl.Locales.Recheck(m); !errors.Is(err, plan.ErrLocaleGenChanged) {
		t.Errorf("Recheck error = %v, want ErrLocaleGenChanged", err)
	}
	m.noOwner = true
	if _, _, err := pl.Locales.Recheck(m); err == nil {
		t.Error("Recheck without the owner: no error")
	}
}

func TestStepsOrderWithLocales(t *testing.T) {
	m := &fakeLocales{list: builtins, files: map[string]string{}}
	base := plan.Plan{
		Target:   trixie,
		Packages: []plan.Package{{ToolID: "redis", Name: "redis-server"}},
		Services: []plan.Service{{ToolID: "redis", Name: "redis-server", Command: plan.Command{Sudo: true, Argv: []string{"systemctl", "enable", "--now", "redis-server"}}}},
	}
	pl, _ := plan.AddLocales(base, map[string]string{"LANG": "en_US.UTF-8"}, debian, m, nil, nil, planTime)
	got := commandStrings(pl.Steps())
	if len(got) != 6 || got[4] != "sudo locale-gen" || got[5] != "sudo systemctl enable --now redis-server" {
		t.Errorf("Steps = %q", got)
	}
}
