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
