// Package gitconfig reads values from a git configuration file, and sets
// some, without running git: valise pack takes the user name, email and
// default branch from the global configuration, and the origin URL of a
// dotfiles repository; valise unpack sets the user name, email and default
// branch with Set, which changes only the lines of those variables.
//
// The parser is strict and small. It follows the syntax of git-config(1):
// sections ([section], [section "subsection"] and the old
// [section.subsection]), case-insensitive section and key names,
// case-sensitive subsections, quoted values, the escapes \" \\ \n \t \b,
// comments starting with # or ; (also after a value, outside quotes) and
// lines continued with a backslash. Anything else is a syntax error, and
// the file is not used at all. [include] and [includeIf] sections are
// never followed: Config.Includes reports them.
package gitconfig

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
)

// MaxSize is the largest file Parse reads, in bytes. A git configuration
// is a few kilobytes; a larger file is not one.
const MaxSize = 1 << 20

// ErrTooLarge is returned for a file larger than MaxSize.
var ErrTooLarge = fmt.Errorf("larger than %d bytes", MaxSize)

// Entry is a variable of the file.
type Entry struct {
	// Section and Key are lower case; Subsection keeps its case.
	Section    string
	Subsection string
	Key        string
	Value      string
	// Implicit is true for a key without "=", which git reads as the
	// boolean true; Value is then empty.
	Implicit bool
	// Start is the byte offset of the key in the data given to Parse,
	// after the indentation; End is the offset just after the line end
	// of the last line of the value (continuations included), or the
	// length of the data when the file ends without one. Line is the
	// line of the key, from 1.
	Start, End, Line int
}

// Section is a section header and the lines up to the next header.
type Section struct {
	// Name is lower case; Subsection keeps its case, "" for none.
	Name       string
	Subsection string
	// HeaderStart is the byte offset of the "[" of the header in the data
	// given to Parse, HeaderEnd the offset just after its "]". End is
	// where the section ends: the start of the line of the next header
	// (its "[" when something else precedes it on its line), or the
	// length of the data.
	HeaderStart, HeaderEnd, End int
}

// Config is a parsed configuration file.
type Config struct {
	// Entries are the variables in the order of the file.
	Entries []Entry
	// Sections are the section headers in the order of the file; the same
	// section may appear more than once.
	Sections []Section
	// Includes is true when the file has an [include] or [includeIf]
	// section, whose files are not read.
	Includes bool
}

// Get returns the value of key in section and subsection: the last one in
// the file, as git does. Section and key are compared without case, the
// subsection exactly; "" is no subsection. Implicit values are skipped.
func (c Config) Get(section, subsection, key string) (string, bool) {
	section, key = strings.ToLower(section), strings.ToLower(key)
	for i := len(c.Entries) - 1; i >= 0; i-- {
		e := c.Entries[i]
		if e.Section == section && e.Subsection == subsection && e.Key == key && !e.Implicit {
			return e.Value, true
		}
	}
	return "", false
}

// SyntaxError is a line of the file git would not read either.
type SyntaxError struct {
	Line int
	Msg  string
}

func (e *SyntaxError) Error() string { return fmt.Sprintf("line %d: %s", e.Line, e.Msg) }

// Parse reads data, the content of a git configuration file.
func Parse(data []byte) (Config, error) {
	if len(data) > MaxSize {
		return Config{}, ErrTooLarge
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return Config{}, errors.New("not a text file: it has NUL bytes")
	}
	s := string(data)
	p := parser{s: strings.TrimPrefix(s, bom), line: 1}
	p.base = len(s) - len(p.s)
	if err := p.parse(); err != nil {
		return Config{}, err
	}
	p.closeSection(len(data))
	return p.cfg, nil
}

// bom is the UTF-8 byte order mark, which a file may start with.
const bom = "\xef\xbb\xbf"

// parser holds the position in the file and the current section.
type parser struct {
	s string
	// base is the length of the byte order mark left out of s: offsets
	// in s plus base are offsets in the data.
	base       int
	i          int
	line       int
	section    string
	subsection string
	cfg        Config
}

func (p *parser) errorf(format string, args ...any) error {
	return &SyntaxError{Line: p.line, Msg: fmt.Sprintf(format, args...)}
}

func (p *parser) eof() bool { return p.i >= len(p.s) }

func (p *parser) parse() error {
	for {
		p.skipSpace()
		if p.eof() {
			return nil
		}
		var err error
		switch c := p.s[p.i]; {
		case c == '#' || c == ';':
			p.skipComment()
		case c == '[':
			err = p.header()
		case isAlpha(c):
			err = p.variable()
		default:
			err = p.errorf("unexpected character %q", c)
		}
		if err != nil {
			return err
		}
	}
}

// skipSpace skips whitespace, line ends included.
func (p *parser) skipSpace() {
	for !p.eof() {
		switch p.s[p.i] {
		case '\n':
			p.line++
		case ' ', '\t', '\r', '\v', '\f':
		default:
			return
		}
		p.i++
	}
}

// skipBlank skips spaces and tabs within the line.
func (p *parser) skipBlank() {
	for !p.eof() && (p.s[p.i] == ' ' || p.s[p.i] == '\t') {
		p.i++
	}
}

// skipComment skips to the end of the line, which it leaves for
// skipSpace.
func (p *parser) skipComment() {
	if n := strings.IndexByte(p.s[p.i:], '\n'); n >= 0 {
		p.i += n
		return
	}
	p.i = len(p.s)
}

// closeSection sets the end of the last section read to end, an offset
// in the data.
func (p *parser) closeSection(end int) {
	if n := len(p.cfg.Sections); n > 0 {
		p.cfg.Sections[n-1].End = end
	}
}

// header reads a section header from its "[".
func (p *parser) header() error {
	open := p.i
	lineStart := strings.LastIndexByte(p.s[:open], '\n') + 1
	if strings.Trim(p.s[lineStart:open], " \t\r\v\f") != "" {
		lineStart = open
	}
	p.closeSection(lineStart + p.base)
	p.i++
	start := p.i
	for !p.eof() && (isAlnum(p.s[p.i]) || p.s[p.i] == '-' || p.s[p.i] == '.') {
		p.i++
	}
	name := p.s[start:p.i]
	if name == "" {
		return p.errorf("empty section name")
	}
	subsection := ""
	if !p.eof() && (p.s[p.i] == ' ' || p.s[p.i] == '\t') {
		p.skipBlank()
		sub, err := p.quotedSubsection()
		if err != nil {
			return err
		}
		subsection = sub
	} else if dot := strings.IndexByte(name, '.'); dot >= 0 {
		// The old [section.subsection] form: its subsection has no case.
		name, subsection = name[:dot], strings.ToLower(name[dot+1:])
	}
	if p.eof() || p.s[p.i] != ']' {
		return p.errorf("section header not closed with ]")
	}
	p.i++
	if strings.Contains(name, ".") || name == "" {
		return p.errorf("invalid section name %q", name)
	}
	p.section, p.subsection = strings.ToLower(name), subsection
	p.cfg.Sections = append(p.cfg.Sections, Section{
		Name: p.section, Subsection: subsection, HeaderStart: open + p.base, HeaderEnd: p.i + p.base,
	})
	if p.section == "include" || p.section == "includeif" {
		p.cfg.Includes = true
	}
	return nil
}

// quotedSubsection reads "subsection" from its opening quote.
func (p *parser) quotedSubsection() (string, error) {
	if p.eof() || p.s[p.i] != '"' {
		return "", p.errorf("subsection must be quoted")
	}
	p.i++
	var b strings.Builder
	for !p.eof() {
		c := p.s[p.i]
		p.i++
		switch c {
		case '"':
			return b.String(), nil
		case '\n':
			return "", p.errorf("subsection not closed with \"")
		case '\\':
			if p.eof() || p.s[p.i] == '\n' {
				return "", p.errorf("subsection not closed with \"")
			}
			c = p.s[p.i]
			p.i++
		}
		b.WriteByte(c)
	}
	return "", p.errorf("subsection not closed with \"")
}

// variable reads "key = value", or a key alone, from its first letter.
func (p *parser) variable() error {
	if p.section == "" {
		return p.errorf("variable outside a section")
	}
	start := p.i
	for !p.eof() && (isAlnum(p.s[p.i]) || p.s[p.i] == '-') {
		p.i++
	}
	e := Entry{
		Section: p.section, Subsection: p.subsection, Key: strings.ToLower(p.s[start:p.i]),
		Start: start + p.base, Line: p.line,
	}
	p.skipBlank()
	switch {
	case p.eof() || p.s[p.i] == '\n' || p.s[p.i] == '\r' || p.s[p.i] == '#' || p.s[p.i] == ';':
		e.Implicit = true
		p.skipComment()
	case p.s[p.i] == '=':
		p.i++
		v, err := p.value()
		if err != nil {
			return err
		}
		e.Value = v
	default:
		return p.errorf("expected \"=\" after key %q", e.Key)
	}
	// The value ends at its line end, which skipSpace consumes, or at the
	// end of the file.
	e.End = min(p.i+1, len(p.s)) + p.base
	p.cfg.Entries = append(p.cfg.Entries, e)
	return nil
}

// value reads a value after its "=", up to the end of its last line,
// which it leaves for skipSpace. Whitespace around it is dropped, and so
// is whitespace inside it outside quotes only at its end.
func (p *parser) value() (string, error) {
	var b, pending strings.Builder
	quoted, started := false, false
	flush := func() {
		b.WriteString(pending.String())
		pending.Reset()
		started = true
	}
	for !p.eof() {
		c := p.s[p.i]
		switch {
		case c == '\n':
			if quoted {
				return "", p.errorf("quoted value not closed with \"")
			}
			return b.String(), nil
		case c == '\r' && p.i+1 < len(p.s) && p.s[p.i+1] == '\n':
		case !quoted && (c == ' ' || c == '\t'):
			if started {
				pending.WriteByte(c)
			}
		case !quoted && (c == '#' || c == ';'):
			p.skipComment()
			return b.String(), nil
		case c == '"':
			flush()
			quoted = !quoted
		case c == '\\':
			p.i++
			if p.eof() {
				return "", p.errorf("backslash at the end of the file")
			}
			if p.s[p.i] == '\r' && p.i+1 < len(p.s) && p.s[p.i+1] == '\n' {
				p.i++
			}
			if p.s[p.i] == '\n' {
				// A continued line: the backslash and the line end vanish.
				p.line++
				break
			}
			r, ok := escapes[p.s[p.i]]
			if !ok {
				return "", p.errorf("invalid escape \\%c", p.s[p.i])
			}
			flush()
			b.WriteByte(r)
		default:
			flush()
			b.WriteByte(c)
		}
		p.i++
	}
	if quoted {
		return "", p.errorf("quoted value not closed with \"")
	}
	return b.String(), nil
}

// escapes are the escape sequences of a value, by the character after
// the backslash.
var escapes = map[byte]byte{'"': '"', '\\': '\\', 'n': '\n', 't': '\t', 'b': '\b'}

func isAlpha(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

func isAlnum(c byte) bool { return isAlpha(c) || (c >= '0' && c <= '9') }
