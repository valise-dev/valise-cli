// Package termsafe prepares untrusted text, such as a file path given on the
// command line, for printing to a terminal.
package termsafe

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// String returns s unchanged when every character is printable, so ordinary
// text keeps its usual form (a path in "file:line:column" stays bare).
// Otherwise it returns s Go-quoted, with control characters, invalid UTF-8
// and other non-printable characters escaped, so that they cannot move the
// cursor, clear the screen or hide text.
func String(s string) string {
	if utf8.ValidString(s) && !strings.ContainsFunc(s, isUnprintable) {
		return s
	}
	return strconv.Quote(s)
}

// Escape returns s with every character that is not printable replaced by
// its Go escape (\n, \x1b, \u202e, \U000e0041) and every invalid UTF-8 byte
// by \xNN, without adding quotes. Printable text, backslashes included, is
// kept byte for byte, so it suits whole messages that may embed untrusted
// text: ordinary messages print exactly as before.
func Escape(s string) string {
	if utf8.ValidString(s) && !strings.ContainsFunc(s, isUnprintable) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case isUnprintable(r):
			q := strconv.QuoteRune(r)
			b.WriteString(q[1 : len(q)-1])
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

func isUnprintable(r rune) bool {
	return !unicode.IsPrint(r)
}
