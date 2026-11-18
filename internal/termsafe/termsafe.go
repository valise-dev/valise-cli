// Package termsafe prepares untrusted text, such as a file path given on the
// command line, for printing to a terminal.
package termsafe

import (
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

func isUnprintable(r rune) bool {
	return !unicode.IsPrint(r)
}
