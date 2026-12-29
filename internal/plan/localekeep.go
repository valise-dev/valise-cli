package plan

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/valise-dev/valise-cli/internal/locale"
	"github.com/valise-dev/valise-cli/internal/manifest"
)

// What locale-gen removes and generates again, besides /etc/locale.gen.
const (
	// LocaleDir holds the locales of the system: the archive most are in,
	// and a directory for each of the others.
	LocaleDir = "/usr/lib/locale"
	// LocaleAliasPath lists other names of the locales.
	LocaleAliasPath = "/usr/share/locale/locale.alias"
	// UbuntuLocaleLists holds lists of locales, written by the language
	// packs, that the locale-gen of Ubuntu generates too.
	UbuntuLocaleLists = "/var/lib/locales/supported.d"
)

// localeKeeper tells which locales of a machine are lost when locale-gen
// runs. Without arguments, it removes the archive of LocaleDir and
// generates only the locales its lists enable. On Debian and Arch Linux it
// leaves the locales kept in directories alone, and its list is
// /etc/locale.gen; on Ubuntu it removes those directories too, and also
// reads the lists of UbuntuLocaleLists.
type localeKeeper struct {
	available availableLocales
	aliases   locale.Aliases
	// kept are the locales locale-gen leaves alone.
	kept locale.Set
	// lists are the lines of the lists read besides /etc/locale.gen.
	lists []byte
}

// readKeeper reads with m what tells which locales of available locale-gen
// removes. A file or directory that cannot be read counts as empty: more
// locales are then enabled or warned about, never fewer.
func readKeeper(m LocaleMachine, available availableLocales, ubuntu bool) localeKeeper {
	k := localeKeeper{available: available}
	if data, err := m.ReadFile(LocaleAliasPath); err == nil {
		k.aliases = locale.ParseAliases(data)
	}
	if ubuntu {
		for _, name := range entryNames(m, UbuntuLocaleLists) {
			if data, err := m.ReadFile(path.Join(UbuntuLocaleLists, name)); err == nil {
				k.lists = append(append(k.lists, data...), '\n')
			}
		}
		return k
	}
	k.kept = locale.NewSet(entryNames(m, LocaleDir))
	return k
}

// entryNames returns the names of the entries of the directory dir that
// are not hidden; none when it cannot be read.
func entryNames(m LocaleMachine, dir string) []string {
	entries, err := m.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	return names
}

// enabled returns the lines that locale-gen generates locales from when
// /etc/locale.gen holds gen.
func (k localeKeeper) enabled(gen []byte) []byte {
	return slices.Concat(gen, []byte("\n"), k.lists)
}

// survives reports whether the machine still has n, which it has now,
// after locale-gen runs with gen in /etc/locale.gen.
func (k localeKeeper) survives(n locale.Name, gen []byte) bool {
	if k.kept.Has(n) || locale.GenStatus(k.enabled(gen), n) == locale.GenEnabled {
		return true
	}
	// The archive holds a locale with and without its codeset, so one that
	// only locale charmap shows comes from a directory without it.
	bare := n
	bare.Codeset = ""
	return !k.available.listed.Has(n) && k.kept.Has(bare)
}

// keepLocales enables in gen, the content of /etc/locale.gen, each locale
// of have, which the machine has, that locale-gen would remove. It returns
// the new content and have, with Keep and Entry set in the ones enabled and
// Lost in the ones that cannot be.
func (k localeKeeper) keepLocales(have []Locale, gen []byte, files genFiles) (kept []Locale, content []byte) {
	content = gen
	kept = slices.Clone(have)
	for i := range kept {
		l := &kept[i]
		n := k.aliases.Resolve(l.Name, k.available.listed)
		if k.survives(n, content) {
			continue
		}
		var entry *locale.Entry
		if entry, l.Lost = files.entryOf(n, k.available.machine); l.Lost != "" {
			continue
		}
		enabled, _, err := locale.Enable(content, n, entry)
		if err != nil {
			l.Lost = err.Error()
			continue
		}
		content, l.Keep = enabled, true
		if e, ok := locale.Candidate(content, n); ok {
			l.Entry = e.String()
		}
	}
	return kept, content
}

// lostLocales returns the locales of have with Lost set.
func lostLocales(have []Locale) []Locale {
	return slices.DeleteFunc(slices.Clone(have), func(l Locale) bool { return l.Lost == "" })
}

// lostIssue is the warning that locale-gen removes l and valise cannot
// enable it, because of l.Lost.
func (l Locale) lostIssue() manifest.Issue {
	return manifest.Issue{
		Severity: manifest.Warning, Path: l.Path(),
		Message: fmt.Sprintf("the locale %s is available, but locale-gen removes it and valise cannot enable it in %s: %s",
			l.Name, LocaleGenPath, l.Lost),
	}
}

// removed returns the locales of the machine that locale-gen removes when
// /etc/locale.gen holds gen, as locale -a names them, without the ones of
// named, which have their own line or warning.
func (k localeKeeper) removed(gen []byte, named []Locale) []string {
	return locale.Removed(k.available.names, slices.Concat(k.enabled(gen), k.available.lines(named)), k.kept, k.aliases)
}

// lines returns lines of /etc/locale.gen that would give the locales of
// have all the names locale -a lists them with: "vi_VN UTF-8" for
// vi_VN.UTF-8 when the machine has vi_VN with that codeset. They stand for
// the real ones when those are not known.
func (a availableLocales) lines(have []Locale) []byte {
	var out []byte
	for _, l := range have {
		n, charset := l.Name, l.Name.Codeset
		bare := n
		bare.Codeset = ""
		if a.listed.Has(bare) {
			charmap, err := a.machine.LocaleCharmap(bare)
			if err == nil && (n.Codeset == "" || locale.CharmapMatches(charmap, n)) {
				n, charset = bare, strings.TrimSpace(string(charmap))
			}
		}
		if charset == "" {
			charset = "unknown"
		}
		out = append(out, locale.Entry{Name: n, Charset: charset}.String()+"\n"...)
	}
	return out
}

// removedIssue is the warning about names, the locales locale-gen removes.
func removedIssue(names []string) manifest.Issue {
	return manifest.Issue{
		Severity: manifest.Warning, Path: "env_vars",
		Message: fmt.Sprintf("locale-gen removes these locales of this machine unless %s enables them: %s",
			LocaleGenPath, strings.Join(names, ", ")),
	}
}
