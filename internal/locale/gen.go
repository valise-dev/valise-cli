package locale

import (
	"errors"
	"fmt"
	"strings"
)

// GenState is what /etc/locale.gen says about a locale.
type GenState int

// States of a locale in /etc/locale.gen.
const (
	// GenAbsent means no line lists the locale.
	GenAbsent GenState = iota
	// GenCommented means a commented line lists it, as Debian, Ubuntu and
	// Arch Linux list every supported locale: Enable uncomments it.
	GenCommented
	// GenEnabled means a line enables it: locale-gen generates it.
	GenEnabled
)

// ErrNotListed is returned by Enable when neither /etc/locale.gen nor
// SUPPORTED lists the locale.
var ErrNotListed = errors.New("is not listed in /etc/locale.gen or /usr/share/i18n/SUPPORTED")

// genLine is a line of /etc/locale.gen that lists a locale.
type genLine struct {
	// start and end are the byte offsets of the line, newline included.
	start, end int
	entry      Entry
	// fit is how well entry fits the locale looked for.
	fit       match
	commented bool
	// text is the line without its comment mark and the blanks around
	// it, newline included: what uncommenting it writes.
	text string
}

// genLines returns the lines of data, the content of /etc/locale.gen,
// that list the locale n, enabled or commented ("# en_US.UTF-8 UTF-8" on
// Debian and Ubuntu, "#en_US.UTF-8 UTF-8  " on Arch Linux). A commented
// line must hold exactly an entry after the "#": the comments that
// explain the file are never taken for one. A line may name n without its
// codeset, when that is its charset: "# vi_VN UTF-8" lists vi_VN.UTF-8.
func genLines(data []byte, n Name) []genLine {
	var out []genLine
	offset := 0
	for line := range strings.Lines(string(data)) {
		start := offset
		offset += len(line)
		text := strings.TrimLeft(line, " \t")
		commented := false
		if rest, ok := strings.CutPrefix(text, "#"); ok {
			commented, text = true, strings.TrimLeft(rest, " \t")
		}
		e, ok := parseEntry(text)
		if !ok {
			continue
		}
		fit := e.match(n)
		if fit == noMatch {
			continue
		}
		out = append(out, genLine{start: start, end: offset, entry: e, fit: fit, commented: commented, text: text})
	}
	return out
}

// GenStatus returns what data, the content of /etc/locale.gen, says about
// the locale n.
func GenStatus(data []byte, n Name) GenState {
	state := GenAbsent
	for _, l := range genLines(data, n) {
		if !l.commented {
			return GenEnabled
		}
		state = GenCommented
	}
	return state
}

// Candidate returns the entry of the line of data, the content of
// /etc/locale.gen, that enables the locale n, else the one Enable would
// uncomment; ok is false when no line lists n.
func Candidate(data []byte, n Name) (e Entry, ok bool) {
	l, ok := candidate(genLines(data, n))
	return l.entry, ok
}

// candidate returns the line of lines that enables n, else the commented
// one Enable uncomments; of several, the one that fits n best, else the
// first.
func candidate(lines []genLine) (best genLine, ok bool) {
	for _, l := range lines {
		switch {
		case best.fit == noMatch, best.commented && !l.commented, best.commented == l.commented && l.fit > best.fit:
			best = l
		}
	}
	return best, best.fit != noMatch
}

// Enable returns data, the content of /etc/locale.gen, with the locale n
// enabled, and whether it changed:
//
//   - unchanged when a line already enables n;
//   - else the commented line that lists n uncommented: the "#" and the
//     blanks around it removed, the rest of the line kept. Of several, a
//     line named n wins over one named without its codeset, and then one
//     whose charset is that codeset;
//   - else, when supported is not nil (the entry of SUPPORTED), that
//     entry added as a new line at the end, spelled as there.
//
// Every other byte of data is kept as it was. The error wraps
// ErrNotListed when n is in neither file.
func Enable(data []byte, n Name, supported *Entry) (out []byte, changed bool, err error) {
	if l, ok := candidate(genLines(data, n)); ok {
		if !l.commented {
			return data, false, nil
		}
		out = make([]byte, 0, len(data))
		out = append(out, data[:l.start]...)
		out = append(out, l.text...)
		out = append(out, data[l.end:]...)
		return out, true, nil
	}
	if supported == nil {
		return data, false, fmt.Errorf("%s %w", n, ErrNotListed)
	}
	out = append([]byte(nil), data...)
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	out = append(out, supported.String()+"\n"...)
	return out, true, nil
}
