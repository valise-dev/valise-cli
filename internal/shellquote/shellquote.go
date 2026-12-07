// Package shellquote turns arbitrary strings into literal shell words, so
// that values from a manifest can be written to a shell rc file without
// being expanded or run. Quote is for POSIX shells (sh, bash, zsh) and
// QuoteFish for fish, whose single quotes follow different rules.
//
// Both keep line breaks literal inside the quotes, so a quoted value is still
// one word; a value written on its own line of an rc file must not contain
// them anyway, and manifest validation rejects them before quoting. NUL
// cannot be passed to a shell at all and is reported as ErrNUL.
package shellquote

import (
	"errors"
	"strings"
)

// ErrNUL is returned for strings that contain a NUL character, which no
// shell word can hold.
var ErrNUL = errors.New("shellquote: a shell word cannot contain a NUL character")

// Quote returns s as one POSIX shell word that sh, bash and zsh read back
// exactly as s. s is wrapped in single quotes, and each single quote inside
// becomes the sequence below (close the quoted part, an escaped quote,
// reopen):
//
//	'\''
//
// Nothing in the result is expanded: $(...), backticks, $VAR, backslashes,
// double quotes and spaces stay literal. The empty string becomes a pair of
// single quotes.
func Quote(s string) (string, error) {
	if strings.ContainsRune(s, 0) {
		return "", ErrNUL
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'", nil
}

// fishEscaper escapes the only two characters that are special inside fish
// single quotes.
var fishEscaper = strings.NewReplacer(`\`, `\\`, `'`, `\'`)

// QuoteFish returns s as one fish word that fish reads back exactly as s.
// Inside fish single quotes a backslash escapes a backslash or a single
// quote, so s is wrapped in single quotes with \ written as \\ and ' as \'.
// Nothing else is expanded: $VAR, (command), {a,b}, * and ~ stay literal.
func QuoteFish(s string) (string, error) {
	if strings.ContainsRune(s, 0) {
		return "", ErrNUL
	}
	return "'" + fishEscaper.Replace(s) + "'", nil
}

// ErrNotQuoted is returned by Unquote and UnquoteFish for a string that
// is not exactly what Quote or QuoteFish return for some value.
var ErrNotQuoted = errors.New("shellquote: not a single-quoted word as valise writes it")

// Unquote is the inverse of Quote: it returns the value of a word Quote
// returned, and ErrNotQuoted for anything else. It accepts only that
// form, a pair of single quotes whose single quotes inside are written as
// the sequence of Quote, so Quote(Unquote(w)) == w for every word it
// accepts; a word sh
// would read the same way but Quote never writes, such as an unquoted one
// or one in double quotes, is refused rather than interpreted.
func Unquote(w string) (string, error) {
	if len(w) < 2 || w[0] != '\'' || w[len(w)-1] != '\'' || strings.ContainsRune(w, 0) {
		return "", ErrNotQuoted
	}
	var b strings.Builder
	rest := w[1 : len(w)-1]
	for rest != "" {
		i := strings.IndexByte(rest, '\'')
		if i < 0 {
			b.WriteString(rest)
			break
		}
		b.WriteString(rest[:i])
		after, ok := strings.CutPrefix(rest[i:], `'\''`)
		if !ok {
			return "", ErrNotQuoted
		}
		b.WriteByte('\'')
		rest = after
	}
	return b.String(), nil
}

// UnquoteFish is the inverse of QuoteFish: it returns the value of a word
// QuoteFish returned, and ErrNotQuoted for anything else. Inside the
// single quotes a backslash must escape a backslash or a single quote,
// and a single quote must be escaped, so QuoteFish(UnquoteFish(w)) == w
// for every word it accepts.
func UnquoteFish(w string) (string, error) {
	if len(w) < 2 || w[0] != '\'' || w[len(w)-1] != '\'' || strings.ContainsRune(w, 0) {
		return "", ErrNotQuoted
	}
	var b strings.Builder
	body := w[1 : len(w)-1]
	for i := 0; i < len(body); i++ {
		switch c := body[i]; c {
		case '\'':
			return "", ErrNotQuoted
		case '\\':
			if i+1 == len(body) || (body[i+1] != '\\' && body[i+1] != '\'') {
				return "", ErrNotQuoted
			}
			i++
			b.WriteByte(body[i])
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), nil
}
