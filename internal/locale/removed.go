package locale

import (
	"slices"
	"strings"
)

// explode splits the locale name s into its parts as glibc does, without
// requiring the strict form of Parse: a base that is not language and
// territory, such as "en_US_custom", is kept whole in Language.
func explode(s string) Name {
	if n, ok := Parse(s); ok {
		return n
	}
	base, modifier, _ := strings.Cut(s, "@")
	base, codeset, _ := strings.Cut(base, ".")
	return Name{Language: base, Codeset: codeset, Modifier: modifier}
}

// NewSet returns the set of the locales names, in any form.
func NewSet(names []string) Set {
	set := Set{}
	for _, s := range names {
		set[explode(s).Key()] = true
	}
	return set
}

// ListNames returns the names of out, the output of locale -a, as it
// writes them, sorted and once each, without the built-in locales. Unlike
// ParseList, it keeps the ones that are not in the strict form.
func ListNames(out []byte) []string {
	var names []string
	for line := range strings.Lines(string(out)) {
		if s := strings.TrimSpace(line); s != "" && !IsBuiltin(s) {
			names = append(names, s)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// Aliases are the locales that other names stand for, by the Key of the
// other name.
type Aliases map[string]Name

// ParseAliases returns the aliases of data, the content of locale.alias:
// an alias and the locale it stands for per line, such as
// "ja_JP ja_JP.eucJP". locale-gen gives a locale its aliases when it
// generates it, and locale -a lists them too.
func ParseAliases(data []byte) Aliases {
	aliases := Aliases{}
	for line := range strings.Lines(string(data)) {
		fields := strings.Fields(line)
		if len(fields) != 2 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		aliases[explode(fields[0]).Key()] = explode(fields[1])
	}
	return aliases
}

// Resolve returns the locale n stands for, when n is an alias of a locale
// of listed, else n.
func (a Aliases) Resolve(n Name, listed Set) Name {
	if target, ok := a[n.Key()]; ok && listed.Has(target) {
		return target
	}
	return n
}

// Removed returns the locales of names (see ListNames) that locale-gen
// removes: the ones no enabled line of gen, the content of
// /etc/locale.gen, generates again and that are not in kept, the locales
// it leaves alone. A line gives a locale more than one name, and none of
// them is returned: "vi_VN UTF-8" gives vi_VN and vi_VN.utf8. An alias of
// another locale of names is never returned, only the locale.
func Removed(names []string, gen []byte, kept Set, aliases Aliases) []string {
	var enabled []Entry
	for line := range strings.Lines(string(gen)) {
		fields := strings.Fields(line)
		if len(fields) == 2 && !strings.HasPrefix(fields[0], "#") {
			enabled = append(enabled, Entry{Name: explode(fields[0]), Charset: fields[1]})
		}
	}
	listed := NewSet(names)
	var out []string
	for _, s := range names {
		n := explode(s)
		if kept.Has(n) || aliases.Resolve(n, listed) != n {
			continue
		}
		if !slices.ContainsFunc(enabled, func(e Entry) bool { return e.match(n) != noMatch }) {
			out = append(out, s)
		}
	}
	return out
}
