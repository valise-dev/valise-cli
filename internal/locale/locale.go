// Package locale reads what generating a locale depends on: the locale
// names of the environment variables LANG, LC_ALL and LC_*, the locales a
// machine has (as locale -a lists them, or locale charmap shows), the
// locales glibc supports (/usr/share/i18n/SUPPORTED) and the list of
// locales to generate (/etc/locale.gen), which it edits. It is pure: it
// reads the content of those files and the output of locale, given by the
// caller, and runs nothing; valise unpack writes /etc/locale.gen and runs
// locale-gen as root.
package locale

import (
	"regexp"
	"slices"
	"strings"
)

// Variables are the environment variables whose value is a locale name:
// LANG, LC_ALL and the categories of POSIX and glibc. Other LC_ names,
// such as LC_TERMINAL, which terminals set, are not locales.
var Variables = []string{
	"LANG", "LC_ALL", "LC_ADDRESS", "LC_COLLATE", "LC_CTYPE", "LC_IDENTIFICATION", "LC_MEASUREMENT",
	"LC_MESSAGES", "LC_MONETARY", "LC_NAME", "LC_NUMERIC", "LC_PAPER", "LC_TELEPHONE", "LC_TIME",
}

// IsVariable reports whether the environment variable name holds a
// locale name.
func IsVariable(name string) bool {
	return slices.Contains(Variables, name)
}

// Name is a locale name: language[_TERRITORY][.codeset][@modifier], such
// as "en_US.UTF-8" or "de_DE@euro".
type Name struct {
	// Language is two or three letters, such as "en".
	Language string
	// Territory is two upper case letters, such as "US"; empty when the
	// name has none.
	Territory string
	// Codeset is the character set as written, such as "UTF-8"; empty
	// when the name has none.
	Codeset string
	// Modifier follows "@", such as "euro"; empty when the name has none.
	Modifier string
}

// namePattern is the strict form of a locale name valise generates. Every
// part is letters and digits (and "-" in the codeset), so a valid name is
// safe in a file name and as a program argument.
var namePattern = regexp.MustCompile(`^([A-Za-z]{2,3})(?:_([A-Z]{2}))?(?:\.([A-Za-z0-9-]+))?(?:@([A-Za-z0-9]+))?$`)

// Parse returns the locale name s; ok is false when s is not one in the
// strict form valise generates. The built-in locales (see IsBuiltin) are
// not names Parse accepts.
func Parse(s string) (n Name, ok bool) {
	m := namePattern.FindStringSubmatch(s)
	if m == nil {
		return Name{}, false
	}
	return Name{Language: m[1], Territory: m[2], Codeset: m[3], Modifier: m[4]}, true
}

// String returns the name as written.
func (n Name) String() string {
	s := n.Base()
	if n.Codeset != "" {
		s += "." + n.Codeset
	}
	if n.Modifier != "" {
		s += "@" + n.Modifier
	}
	return s
}

// Base returns the language and territory, such as "en_US": the name of
// the locale definition file in /usr/share/i18n/locales.
func (n Name) Base() string {
	if n.Territory == "" {
		return n.Language
	}
	return n.Language + "_" + n.Territory
}

// Key returns the name as glibc compares it: the codeset normalized
// (letters in lower case, digits kept, anything else dropped, "iso"
// before a codeset of digits only), so that "en_US.UTF-8" and
// "en_US.utf8" are the same locale.
func (n Name) Key() string {
	k := n.Base()
	if n.Codeset != "" {
		k += "." + NormalizeCodeset(n.Codeset)
	}
	if n.Modifier != "" {
		k += "@" + n.Modifier
	}
	return k
}

// NormalizeCodeset normalizes a codeset as glibc does
// (_nl_normalize_codeset): "UTF-8" is "utf8", "ISO-8859-1" is
// "iso88591" and "88591" is "iso88591".
func NormalizeCodeset(codeset string) string {
	var b strings.Builder
	digitsOnly := true
	for _, r := range codeset {
		switch {
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r - 'A' + 'a')
			digitsOnly = false
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
			digitsOnly = false
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		}
	}
	if digitsOnly && b.Len() > 0 {
		return "iso" + b.String()
	}
	return b.String()
}

// IsBuiltin reports whether s is a locale every system has without
// generating it: C, POSIX and C.UTF-8 (in any spelling of its codeset).
func IsBuiltin(s string) bool {
	if s == "C" || s == "POSIX" {
		return true
	}
	codeset, ok := strings.CutPrefix(s, "C.")
	return ok && NormalizeCodeset(codeset) == "utf8"
}

// Set is a set of locales, by Key.
type Set map[string]bool

// Has reports whether the locale n is in s.
func (s Set) Has(n Name) bool { return s[n.Key()] }

// ParseList returns the locales of out, the output of locale -a: one name
// per line. Lines that are not a locale name in the strict form, such as
// the built-in ones, are skipped.
func ParseList(out []byte) Set {
	set := Set{}
	for line := range strings.Lines(string(out)) {
		if n, ok := Parse(strings.TrimSpace(line)); ok {
			set[n.Key()] = true
		}
	}
	return set
}

// charsetPattern is the charset of an entry of SUPPORTED or
// /etc/locale.gen, such as "UTF-8" or "ISO-8859-15".
var charsetPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// Entry is a line of SUPPORTED or /etc/locale.gen: a locale and its
// charset, such as "en_US.UTF-8 UTF-8".
type Entry struct {
	Name    Name
	Charset string
}

// String returns the entry as a line of /etc/locale.gen, without the
// newline: "en_US.UTF-8 UTF-8".
func (e Entry) String() string { return e.Name.String() + " " + e.Charset }

// parseEntry returns the entry of the text of a line, without its
// comment mark: exactly a locale name and a charset, separated by
// blanks.
func parseEntry(text string) (Entry, bool) {
	fields := strings.Fields(text)
	if len(fields) != 2 || !charsetPattern.MatchString(fields[1]) {
		return Entry{}, false
	}
	n, ok := Parse(fields[0])
	if !ok {
		return Entry{}, false
	}
	return Entry{Name: n, Charset: fields[1]}, true
}

// match is how well an entry fits a locale name, from noMatch up: the
// greatest one is chosen among several entries.
type match int

const (
	noMatch match = iota
	// charsetMatch is an entry without a codeset in its name, whose
	// charset is the codeset asked for: "vi_VN UTF-8" is vi_VN.UTF-8.
	// glibc finds the locale by both names once it is generated.
	charsetMatch
	// keyMatch is an entry with the same Key.
	keyMatch
	// exactMatch is a keyMatch whose charset is the codeset asked for.
	exactMatch
)

// match returns how well e fits the locale n. "en_US ISO-8859-1" fits
// en_US and en_US.ISO-8859-1, never en_US.UTF-8.
func (e Entry) match(n Name) match {
	sameCharset := n.Codeset != "" && NormalizeCodeset(e.Charset) == NormalizeCodeset(n.Codeset)
	switch {
	case e.Name.Key() == n.Key():
		if sameCharset {
			return exactMatch
		}
		return keyMatch
	case sameCharset && e.Name.Codeset == "" && e.Name.Base() == n.Base() && e.Name.Modifier == n.Modifier:
		return charsetMatch
	}
	return noMatch
}

// Supported returns the entry of the locale n in data, the content of
// /usr/share/i18n/SUPPORTED, as glibc spells it there; ok is false when
// SUPPORTED does not list it. An entry named n (its codeset in any
// spelling) wins over one named without the codeset, such as
// "vi_VN UTF-8" for vi_VN.UTF-8, and then one whose charset is the
// codeset of n; the first one of equal entries is taken.
func Supported(data []byte, n Name) (e Entry, ok bool) {
	best := noMatch
	for line := range strings.Lines(string(data)) {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		candidate, valid := parseEntry(line)
		if !valid {
			continue
		}
		if fit := candidate.match(n); fit > best {
			e, best = candidate, fit
		}
	}
	return e, best != noMatch
}

// asciiCharsets are the normalized names of ASCII, the character set of
// the C locale: "ANSI_X3.4-1968" with glibc, "US-ASCII" on macOS.
var asciiCharsets = []string{"ansix341968", "usascii", "ascii"}

// CharmapMatches reports whether out, the output of locale charmap run
// with the locale n, shows that this machine has n: the codeset of n.
// Programs fall back to the C locale, whose character set is ASCII, when
// they cannot set n, so ASCII never shows it, nor does a name without a
// codeset.
func CharmapMatches(out []byte, n Name) bool {
	charset := NormalizeCodeset(strings.TrimSpace(string(out)))
	return n.Codeset != "" && charset != "" && charset == NormalizeCodeset(n.Codeset) &&
		!slices.Contains(asciiCharsets, charset)
}
