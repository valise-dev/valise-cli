package plan_test

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
)

var ubuntu = platform.Distro{ID: "ubuntu", IDLike: []string{"debian"}}

// keepGen lists, all commented, the locales of these tests.
const keepGen = "# de_DE ISO-8859-1\n# de_DE.UTF-8 UTF-8\n# de_DE@euro ISO-8859-15\n# en_GB.UTF-8 UTF-8\n" +
	"# en_US ISO-8859-1\n# en_US.UTF-8 UTF-8\n# ja_JP.EUC-JP EUC-JP\n# vi_VN UTF-8\n"

// enable returns keepGen with the line of each of entries enabled.
func enable(entries ...string) string {
	gen := keepGen
	for _, e := range entries {
		gen = strings.Replace(gen, "# "+e+"\n", e+"\n", 1)
	}
	return gen
}

// keepMachine is a machine with the package locales, gen in
// /etc/locale.gen, and the locales of list besides the built-in ones; xx_YY
// is a locale added by hand, which nothing lists.
func keepMachine(gen, list string) *fakeLocales {
	files := map[string]string{
		plan.SupportedPath: strings.ReplaceAll(keepGen, "# ", ""), plan.LocaleGenPath: gen,
		plan.LocaleAliasPath: "# aliases\njapanese\tja_JP.eucJP\nja_JP\tja_JP.eucJP\nfrench\tfr_FR.ISO-8859-1\n",
	}
	for _, d := range []string{"de_DE", "en_GB", "en_US", "ja_JP", "vi_VN", "xx_YY"} {
		files[plan.LocaleDefinitions+"/"+d] = ""
	}
	return &fakeLocales{list: builtins + strings.ReplaceAll(list, " ", "\n") + "\n", files: files}
}

func removedWarning(names string) string {
	return "warning env_vars: locale-gen removes these locales of this machine unless /etc/locale.gen enables them: " + names
}

func lostWarning(variable, name, why string) string {
	return "warning env_vars." + variable + ": the locale " + name +
		" is available, but locale-gen removes it and valise cannot enable it in /etc/locale.gen: " + why
}

// keptEntries returns the locales of l that locale-gen would remove and
// unpack keeps, with the line that enables them.
func keptEntries(l *plan.Locales) []string {
	var out []string
	for _, o := range l.Others {
		if o.Keep {
			out = append(out, strings.TrimSpace(o.Name.String()+": "+o.Entry))
		}
	}
	return out
}

// TestLocalesKept covers what locale-gen would remove when it runs for
// en_GB.UTF-8, in the plan and, on the same machine, in Recheck.
func TestLocalesKept(t *testing.T) {
	const enGB = "en_GB.UTF-8 UTF-8"
	tests := []struct {
		desc   string
		vars   map[string]string
		gen    string
		list   string
		set    func(*fakeLocales)
		distro platform.Distro
		kept   []string
		// content is the new /etc/locale.gen.
		content string
		want    []string
	}{
		{
			desc: "a named one is enabled too", vars: map[string]string{"LC_TIME": "en_US.UTF-8"}, gen: keepGen, list: "en_US.utf8",
			kept: []string{"en_US.UTF-8: en_US.UTF-8 UTF-8"}, content: enable(enGB, "en_US.UTF-8 UTF-8"),
		},
		{
			desc: "a named one enabled already", vars: map[string]string{"LC_TIME": "en_US.UTF-8"}, gen: enable("en_US.UTF-8 UTF-8"), list: "en_US.utf8",
			content: enable(enGB, "en_US.UTF-8 UTF-8"),
		},
		{
			desc: "another one is only a warning", gen: keepGen, list: "en_US.utf8 de_DE.utf8", content: enable(enGB),
			want: []string{removedWarning("de_DE.utf8, en_US.utf8")},
		},
		{
			desc: "others enabled, with every name they have", gen: enable("vi_VN UTF-8", "de_DE@euro ISO-8859-15", "en_US.UTF-8 UTF-8", "ja_JP.EUC-JP EUC-JP"),
			list:    "vi_VN vi_VN.utf8 de_DE@euro de_DE.iso885915@euro en_US.utf8 ja_JP ja_JP.eucjp japanese",
			content: enable("vi_VN UTF-8", "de_DE@euro ISO-8859-15", "en_US.UTF-8 UTF-8", "ja_JP.EUC-JP EUC-JP", enGB),
		},
		{
			desc: "a named one with every name it has", vars: map[string]string{"LC_TIME": "vi_VN.UTF-8", "LC_PAPER": "de_DE@euro"}, gen: keepGen,
			list: "vi_VN vi_VN.utf8 de_DE@euro de_DE.iso885915@euro",
			kept: []string{"de_DE@euro: de_DE@euro ISO-8859-15", "vi_VN.UTF-8: vi_VN UTF-8"}, content: enable(enGB, "vi_VN UTF-8", "de_DE@euro ISO-8859-15"),
		},
		{
			desc: "a named alias", vars: map[string]string{"LC_TIME": "ja_JP"}, gen: keepGen, list: "ja_JP ja_JP.eucjp japanese",
			kept: []string{"ja_JP: ja_JP.EUC-JP EUC-JP"}, content: enable(enGB, "ja_JP.EUC-JP EUC-JP"),
		},
		{
			desc: "the same name with another charset", vars: map[string]string{"LC_TIME": "en_US.UTF-8"}, gen: keepGen, list: "en_US en_US.iso88591 en_US.utf8",
			kept: []string{"en_US.UTF-8: en_US.UTF-8 UTF-8"}, content: enable(enGB, "en_US.UTF-8 UTF-8"),
			want: []string{removedWarning("en_US, en_US.iso88591")},
		},
		{
			desc: "a named one valise cannot enable", vars: map[string]string{"LC_TIME": "xx_YY.UTF-8"}, gen: keepGen, list: "xx_YY.utf8", content: enable(enGB),
			want: []string{lostWarning("LC_TIME", "xx_YY.UTF-8", "/usr/share/i18n/SUPPORTED does not list it")},
		},
		{
			desc: "kept in directories", vars: map[string]string{"LC_TIME": "en_US.UTF-8", "LC_PAPER": "vi_VN.UTF-8"}, gen: keepGen,
			list: "en_US.utf8 vi_VN de_DE.UTF-8", content: enable(enGB),
			set: func(m *fakeLocales) {
				m.charmaps = map[string]string{"vi_VN.UTF-8": "UTF-8"}
				for _, d := range []string{"C.utf8", "de_DE.UTF-8", "en_US.utf8", "locale-archive", "vi_VN"} {
					m.files[plan.LocaleDir+"/"+d] = ""
				}
			},
		},
		{
			desc: "Ubuntu removes the directories", distro: ubuntu, vars: map[string]string{"LC_TIME": "en_US.UTF-8"}, gen: keepGen, list: "en_US.utf8 de_DE.utf8",
			set: func(m *fakeLocales) {
				m.files[plan.LocaleDir+"/en_US.utf8"], m.files[plan.LocaleDir+"/de_DE.utf8"] = "", ""
			},
			kept: []string{"en_US.UTF-8: en_US.UTF-8 UTF-8"}, content: enable(enGB, "en_US.UTF-8 UTF-8"),
			want: []string{removedWarning("de_DE.utf8")},
		},
		{
			desc: "Ubuntu reads the lists of the language packs", distro: ubuntu, vars: map[string]string{"LC_TIME": "en_US.UTF-8"}, gen: keepGen,
			list: "en_US.utf8 de_DE.utf8", content: enable(enGB),
			set: func(m *fakeLocales) {
				m.files[plan.UbuntuLocaleLists+"/de"], m.files[plan.UbuntuLocaleLists+"/en"] = "de_DE.UTF-8 UTF-8", "en_US.UTF-8 UTF-8\n"
			},
		},
		{
			desc: "Debian does not read them", vars: map[string]string{"LC_TIME": "en_US.UTF-8"}, gen: keepGen, list: "en_US.utf8",
			set:  func(m *fakeLocales) { m.files[plan.UbuntuLocaleLists+"/en"] = "en_US.UTF-8 UTF-8\n" },
			kept: []string{"en_US.UTF-8: en_US.UTF-8 UTF-8"}, content: enable(enGB, "en_US.UTF-8 UTF-8"),
		},
		{
			desc: "the missing one is enabled already", vars: map[string]string{"LC_TIME": "en_US.UTF-8"}, gen: enable(enGB), list: "en_US.utf8",
			kept: []string{"en_US.UTF-8: en_US.UTF-8 UTF-8"}, content: enable(enGB, "en_US.UTF-8 UTF-8"),
		},
	}
	for _, target := range []catalog.Target{trixie, pacmanTarget} {
		for _, tt := range tests {
			t.Run(string(target.Manager)+"/"+tt.desc, func(t *testing.T) {
				vars := map[string]string{"LANG": "en_GB.UTF-8"}
				maps.Copy(vars, tt.vars)
				m := keepMachine(tt.gen, tt.list)
				if tt.set != nil {
					tt.set(m)
				}
				pl, issues := plan.AddLocales(plan.Plan{Target: target}, vars, tt.distro, m, nil, nil, planTime)
				if got := issueStrings(issues); !slices.Equal(got, tt.want) {
					t.Errorf("AddLocales issues = %q, want %q", got, tt.want)
				}
				if pl.Locales == nil || len(pl.Locales.Missing) != 1 || !pl.Locales.Gen.Edit {
					t.Fatalf("Locales = %+v", pl.Locales)
				}
				if got := keptEntries(pl.Locales); !slices.Equal(got, tt.kept) {
					t.Errorf("kept = %q, want %q", got, tt.kept)
				}

				// The plan warned already.
				edit, issues, err := pl.Locales.Recheck(m)
				if err != nil || len(issues) > 0 || !edit.Generate || string(edit.Content) != tt.content {
					t.Fatalf("Recheck = %q, %q, %v, want %q", edit.Content, issueStrings(issues), err, tt.content)
				}
				if len(edit.Wanted) != len(vars) {
					t.Errorf("Wanted = %+v, want every locale of %v", edit.Wanted, vars)
				}

				// Generated: a second unpack does nothing and warns about
				// nothing, whatever locale-gen left enabled.
				m.files[plan.LocaleGenPath] = string(edit.Content)
				m.list += "en_GB.utf8\n"
				again, issues := plan.AddLocales(plan.Plan{Target: target}, vars, tt.distro, m, nil, nil, planTime)
				if again.Locales != nil || again.HasSteps() || len(issues) > 0 {
					t.Errorf("second unpack: %+v, %q", again.Locales, issueStrings(issues))
				}
			})
		}
	}
}

// TestLocalesKeptNothingGenerated checks that nothing is enabled or warned
// about when locale-gen does not run.
func TestLocalesKeptNothingGenerated(t *testing.T) {
	vars := map[string]string{"LC_TIME": "en_US.UTF-8"}
	for desc, lang := range map[string]string{"none missing": "en_US.UTF-8", "the missing one is not supported": "xx_YY.UTF-8"} {
		t.Run(desc, func(t *testing.T) {
			vars := maps.Clone(vars)
			vars["LANG"] = lang
			pl, issues := planLocales(t, trixie, vars, keepMachine(keepGen, "en_US.utf8 de_DE.utf8"), nil)
			if pl.Locales != nil || pl.HasSteps() || strings.Contains(strings.Join(issueStrings(issues), "\n"), "removes") {
				t.Errorf("AddLocales = %+v, %q", pl.Locales, issueStrings(issues))
			}
		})
	}

	// The package locales is not offered.
	m := &fakeLocales{list: builtins + "en_US.utf8\nde_DE.utf8\n", files: map[string]string{}}
	vars["LANG"] = "en_GB.UTF-8"
	pl, issues := planLocales(t, trixie, vars, m, fakeQuerier{offered: map[plan.Query][]plan.Available{}})
	if pl.Locales != nil || len(issues) != 1 || !strings.Contains(issues[0].Message, "does not offer the package locales") {
		t.Errorf("not offered: %+v, %q", pl.Locales, issueStrings(issues))
	}
}

// TestLocalesKeptAfterInstall covers apt without the package locales: its
// installation runs locale-gen, so the locales of the machine may be gone
// when Recheck runs.
func TestLocalesKeptAfterInstall(t *testing.T) {
	vars := map[string]string{"LANG": "en_GB.UTF-8", "LC_TIME": "vi_VN.UTF-8", "LC_PAPER": "de_DE.UTF-8", "LC_NAME": "xx_YY.UTF-8"}
	const list = "vi_VN\nvi_VN.utf8\nde_DE.utf8\nen_US\nen_US.iso88591\nxx_YY.utf8\n"
	before := &fakeLocales{list: builtins + list, charmaps: map[string]string{"vi_VN": "UTF-8", "en_US": "ISO-8859-1"}, files: map[string]string{
		plan.LocaleDir + "/de_DE.utf8": "",
	}}
	pl, issues := planLocales(t, trixie, vars, before, nil)
	if got, want := issueStrings(issues), []string{removedWarning("en_US, en_US.iso88591")}; !slices.Equal(got, want) {
		t.Errorf("issues = %q, want %q", got, want)
	}
	if got, want := keptEntries(pl.Locales), []string{"vi_VN.UTF-8:", "xx_YY.UTF-8:"}; !pl.Locales.Gen.AfterInstall || !slices.Equal(got, want) {
		t.Fatalf("kept = %q, want %q", got, want)
	}

	t.Run("removed by the installation", func(t *testing.T) {
		after := keepMachine(keepGen, "de_DE.utf8")
		after.files[plan.LocaleDir+"/de_DE.utf8"] = ""
		edit, issues, err := pl.Locales.Recheck(after)
		want := []string{"warning env_vars.LC_NAME: the locale xx_YY.UTF-8 is not generated: this machine does not support it (/usr/share/i18n/SUPPORTED does not list it)"}
		if got := issueStrings(issues); err != nil || !slices.Equal(got, want) {
			t.Errorf("Recheck = %q, %v, want %q", got, err, want)
		}
		if want := enable("en_GB.UTF-8 UTF-8", "vi_VN UTF-8"); string(edit.Content) != want || !edit.Generate || len(edit.Wanted) != 4 {
			t.Errorf("Recheck = %q, %+v, want %q", edit.Content, edit.Wanted, want)
		}
	})
	t.Run("the missing one came with the packages", func(t *testing.T) {
		after := keepMachine(keepGen, "en_GB.utf8 de_DE.utf8 xx_YY.utf8")
		edit, _, err := pl.Locales.Recheck(after)
		if want := enable("en_GB.UTF-8 UTF-8", "de_DE.UTF-8 UTF-8", "vi_VN UTF-8"); err != nil || string(edit.Content) != want {
			t.Errorf("Recheck = %q, %v, want %q", edit.Content, err, want)
		}
	})
	t.Run("not removed", func(t *testing.T) {
		after := keepMachine(enable("vi_VN UTF-8"), strings.ReplaceAll(strings.TrimSpace(list), "\n", " ")+" ja_JP.eucjp")
		edit, issues, err := pl.Locales.Recheck(after)
		want := []string{
			// Its directory, which locale-gen leaves alone, is gone since the plan.
			"warning env_vars.LC_PAPER: this machine changed since the plan, which did not show it: " +
				`the locale de_DE.UTF-8 is enabled in /etc/locale.gen too ("de_DE.UTF-8 UTF-8")`,
			lostWarning("LC_NAME", "xx_YY.UTF-8", "/usr/share/i18n/SUPPORTED does not list it"), removedWarning("ja_JP.eucjp"),
		}
		if got := issueStrings(issues); err != nil || !slices.Equal(got, want) {
			t.Errorf("Recheck = %q, %v, want %q", got, err, want)
		}
		if want := enable("en_GB.UTF-8 UTF-8", "vi_VN UTF-8", "de_DE.UTF-8 UTF-8"); string(edit.Content) != want {
			t.Errorf("Recheck = %q, want %q", edit.Content, want)
		}
	})
}

// TestLocalesKeptChanged covers changes between the plan and Recheck.
func TestLocalesKeptChanged(t *testing.T) {
	vars := map[string]string{"LANG": "en_GB.UTF-8", "LC_TIME": "en_US.UTF-8"}
	enabled := enable("en_GB.UTF-8 UTF-8", "en_US.UTF-8 UTF-8")
	m := keepMachine(enabled, "en_US.utf8")
	pl, issues := planLocales(t, trixie, vars, m, nil)
	if len(issues) > 0 || pl.Locales.Gen.Edit {
		t.Fatalf("AddLocales = %+v, %q, want no edit", pl.Locales, issueStrings(issues))
	}

	// The plan did not say that /etc/locale.gen is written.
	m.files[plan.LocaleGenPath] = enable("en_GB.UTF-8 UTF-8")
	if _, _, err := pl.Locales.Recheck(m); !errors.Is(err, plan.ErrLocaleGenChanged) {
		t.Errorf("Recheck error = %v, want ErrLocaleGenChanged", err)
	}

	// A locale made since the plan.
	m.files[plan.LocaleGenPath] = enabled
	m.list += "de_DE.utf8\n"
	edit, issues, err := pl.Locales.Recheck(m)
	if got, want := issueStrings(issues), []string{removedWarning("de_DE.utf8")}; err != nil || !slices.Equal(got, want) {
		t.Errorf("Recheck = %q, %v, want %q", got, err, want)
	}
	if edit.Content != nil || !edit.Generate {
		t.Errorf("Recheck = %+v, want only locale-gen", edit)
	}
}

// TestLocalesAddedSincePlan covers the lines Recheck adds to an edit of
// /etc/locale.gen the plan showed, for a locale it did not show there.
func TestLocalesAddedSincePlan(t *testing.T) {
	vars := map[string]string{"LANG": "en_GB.UTF-8", "LC_TIME": "en_US.UTF-8"}
	const added = "warning env_vars.LC_TIME: this machine changed since the plan, which did not show it: " +
		`the locale en_US.UTF-8 is enabled in /etc/locale.gen too ("en_US.UTF-8 UTF-8")`
	for _, tt := range []struct {
		desc, gen, list string
		want            []string
		content         string
	}{
		{"nothing changed", enable("en_US.UTF-8 UTF-8"), "en_US.utf8\n", nil, enable("en_GB.UTF-8 UTF-8", "en_US.UTF-8 UTF-8")},
		{"no longer enabled", keepGen, "en_US.utf8\n", []string{added}, enable("en_GB.UTF-8 UTF-8", "en_US.UTF-8 UTF-8")},
		{"no longer enabled nor available", keepGen, "", []string{added}, enable("en_GB.UTF-8 UTF-8", "en_US.UTF-8 UTF-8")},
	} {
		t.Run(tt.desc, func(t *testing.T) {
			m := keepMachine(enable("en_US.UTF-8 UTF-8"), "en_US.utf8")
			pl, issues := planLocales(t, trixie, vars, m, nil)
			if len(issues) > 0 || !pl.Locales.Gen.Edit {
				t.Fatalf("AddLocales = %+v, %q, want an edit", pl.Locales, issueStrings(issues))
			}
			m.files[plan.LocaleGenPath], m.list = tt.gen, builtins+tt.list
			edit, issues, err := pl.Locales.Recheck(m)
			if got := issueStrings(issues); err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("Recheck = %q, %v, want %q", got, err, tt.want)
			}
			if string(edit.Content) != tt.content {
				t.Errorf("Recheck content = %q, want %q", edit.Content, tt.content)
			}
		})
	}
}

// TestNotGeneratedChecksEveryLocale covers the locales of [env_vars] that
// were not missing: available before locale-gen, or not supported.
func TestNotGeneratedChecksEveryLocale(t *testing.T) {
	vars := map[string]string{"LANG": "en_GB.UTF-8", "LC_TIME": "en_US.UTF-8", "LC_PAPER": "xx_YY.UTF-8"}
	m := keepMachine(keepGen, "en_US.utf8")
	pl, _ := planLocales(t, trixie, vars, m, nil)
	edit, issues, err := pl.Locales.Recheck(m)
	if err != nil || len(issues) > 0 {
		t.Fatalf("Recheck = %q, %v, want no warning the plan gave", issueStrings(issues), err)
	}
	const notSupported = "warning env_vars.LC_PAPER: the locale xx_YY.UTF-8 is not generated: locale-gen ran and this machine still does not have it (see its output)"
	for _, tt := range []struct {
		desc, list string
		want       []string
	}{
		{"every one", "en_GB.utf8\nen_US.utf8\nxx_YY.utf8\n", nil},
		{"the supported ones", "en_GB.utf8\nen_US.utf8\n", []string{notSupported}},
		{"none", "", []string{
			"warning env_vars.LANG: the locale en_GB.UTF-8 is not generated: locale-gen ran and this machine still does not have it (see its output)",
			notSupported,
			"warning env_vars.LC_TIME: the locale en_US.UTF-8 was available, but locale-gen ran and this machine does not have it now (see its output)",
		}},
	} {
		t.Run(tt.desc, func(t *testing.T) {
			if got := issueStrings(edit.NotGenerated(&fakeLocales{list: builtins + tt.list})); !slices.Equal(got, tt.want) {
				t.Errorf("NotGenerated = %q, want %q", got, tt.want)
			}
		})
	}
}
