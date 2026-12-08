package gitconfig

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// Edit sets the variable Key of the section Section, without subsection,
// to Value.
type Edit struct {
	Section, Key, Value string
}

// name returns the variable as git names it, such as "user.name".
func (e Edit) name() string { return strings.ToLower(e.Section) + "." + strings.ToLower(e.Key) }

// ErrMultiple is wrapped by the error of Set when a variable to set
// appears more than once: valise does not choose which one to change.
var ErrMultiple = errors.New("is set more than once")

// Set returns data, the content of a git configuration file, with the
// variables of edits set to their values, changing as little as it can:
//
//   - a variable set once keeps its line when it already has the value;
//     otherwise the line, from the key to its line end, is replaced with
//     "key = value", keeping the indentation, the spelling of the key and
//     the line end (\r\n or \n);
//   - a variable not set is added after the last variable of the last
//     [section] of its section, or after its header when it has none;
//   - a variable whose section is missing is added in a new section at
//     the end of the file.
//
// Every other byte is kept as it was. Only sections without a subsection
// are edited; section and key names are compared without case. A
// variable set more than once is an error wrapping ErrMultiple, and so is
// a file Parse refuses. The result is parsed again, and must hold each
// value once. Errors name the variables, never their values.
func Set(data []byte, edits []Edit) ([]byte, error) {
	cfg, err := Parse(data)
	if err != nil {
		return nil, err
	}
	nl := lineEnd(string(data))
	var splices []splice
	appended := map[string][]string{}
	var newSections []string
	for i, e := range edits {
		if slices.ContainsFunc(edits[:i], func(o Edit) bool { return o.name() == e.name() }) {
			return nil, fmt.Errorf("%s: set twice", e.name())
		}
		q, err := Quote(e.Value)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.name(), err)
		}
		section, key := strings.ToLower(e.Section), strings.ToLower(e.Key)
		found := cfg.find(section, key)
		switch {
		case len(found) > 1:
			return nil, fmt.Errorf("%s %w; valise does not choose which one to change", e.name(), ErrMultiple)
		case len(found) == 1:
			entry := found[0]
			if !entry.Implicit && entry.Value == e.Value {
				continue
			}
			end := string(data[entry.Start:entry.End])
			lineEnd := ""
			switch {
			case strings.HasSuffix(end, "\r\n"):
				lineEnd = "\r\n"
			case strings.HasSuffix(end, "\n"):
				lineEnd = "\n"
			}
			text := string(data[entry.Start:entry.Start+len(key)]) + " = " + q + lineEnd
			splices = append(splices, splice{start: entry.Start, end: entry.End, text: text, order: i})
		default:
			line := "\t" + e.Key + " = " + q
			if at, ok := cfg.insertAt(data, section); ok {
				ending := nl
				if at >= 2 && string(data[at-2:at]) == "\r\n" {
					ending = "\r\n"
				} else if at >= 1 && data[at-1] == '\n' {
					ending = "\n"
				}
				text := line + ending
				if at > 0 && data[at-1] != '\n' && !endsWithInsert(splices, at) {
					text = ending + text
				}
				splices = append(splices, splice{start: at, end: at, text: text, order: i})
				continue
			}
			if _, ok := appended[section]; !ok {
				newSections = append(newSections, section)
			}
			appended[section] = append(appended[section], line)
		}
	}
	if len(newSections) > 0 {
		var b strings.Builder
		for _, s := range newSections {
			b.WriteString("[" + s + "]" + nl)
			for _, line := range appended[s] {
				b.WriteString(line + nl)
			}
		}
		text := b.String()
		if n := len(data); n > 0 && data[n-1] != '\n' && !endsWithInsert(splices, n) {
			text = nl + text
		}
		splices = append(splices, splice{start: len(data), end: len(data), text: text, order: len(edits)})
	}
	out := apply(data, splices)
	if err := check(cfg, out, edits); err != nil {
		return nil, err
	}
	return out, nil
}

// splice replaces the bytes from start to end with text. Splices at the
// same offset are applied in order.
type splice struct {
	start, end int
	text       string
	order      int
}

// apply returns data with the splices, which do not overlap, applied.
func apply(data []byte, splices []splice) []byte {
	slices.SortStableFunc(splices, func(a, b splice) int {
		return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(a.order, b.order))
	})
	out := make([]byte, 0, len(data)+64)
	at := 0
	for _, s := range splices {
		out = append(out, data[at:s.start]...)
		out = append(out, s.text...)
		at = s.end
	}
	return append(out, data[at:]...)
}

// endsWithInsert reports whether one of splices already inserts text,
// which ends with a line end, at offset n.
func endsWithInsert(splices []splice, n int) bool {
	return slices.ContainsFunc(splices, func(s splice) bool { return s.start == n && s.end == n })
}

// check parses out, data with edits applied, and checks that it sets each
// variable of edits once, to its value, and that every other variable of
// before, the parsed data, is read back as it was.
func check(before Config, out []byte, edits []Edit) error {
	after, err := Parse(out)
	if err != nil {
		return fmt.Errorf("the file edited would not be read back: %w", err)
	}
	for _, e := range edits {
		found := after.find(strings.ToLower(e.Section), strings.ToLower(e.Key))
		if len(found) != 1 || found[0].Implicit || found[0].Value != e.Value {
			return fmt.Errorf("%s: the file edited would not hold the value set", e.name())
		}
	}
	if !slices.EqualFunc(others(before, edits), others(after, edits), sameEntry) || before.Includes != after.Includes {
		return errors.New("the file edited would not keep its other variables as they are")
	}
	return nil
}

// others returns the entries of c that edits do not set.
func others(c Config, edits []Edit) []Entry {
	var out []Entry
	for _, e := range c.Entries {
		if !slices.ContainsFunc(edits, func(ed Edit) bool {
			return e.Subsection == "" && e.Section == strings.ToLower(ed.Section) && e.Key == strings.ToLower(ed.Key)
		}) {
			out = append(out, e)
		}
	}
	return out
}

// sameEntry reports whether a and b are the same variable with the same
// value.
func sameEntry(a, b Entry) bool {
	return a.Section == b.Section && a.Subsection == b.Subsection && a.Key == b.Key && a.Value == b.Value && a.Implicit == b.Implicit
}

// find returns the entries of key, lower case, in section, lower case,
// without subsection.
func (c Config) find(section, key string) []Entry {
	var found []Entry
	for _, e := range c.Entries {
		if e.Section == section && e.Subsection == "" && e.Key == key {
			found = append(found, e)
		}
	}
	return found
}

// insertAt returns where a variable of section, lower case, is added to
// data: after the last variable of the last header of section without
// subsection, or after the line of that header, its comment included,
// when it has none. ok is false when the section has no header.
func (c Config) insertAt(data []byte, section string) (at int, ok bool) {
	var last *Section
	for i := range c.Sections {
		if s := &c.Sections[i]; s.Name == section && s.Subsection == "" {
			last = s
		}
	}
	if last == nil {
		return 0, false
	}
	at = -1
	for _, e := range c.Entries {
		if e.Start >= last.HeaderEnd && e.Start < last.End {
			at = max(at, e.End)
		}
	}
	if at >= 0 {
		return at, true
	}
	if i := strings.IndexByte(string(data[last.HeaderEnd:last.End]), '\n'); i >= 0 {
		return last.HeaderEnd + i + 1, true
	}
	return last.End, true
}

// lineEnd returns the line end of content: "\r\n" when its first line
// ends with one, else "\n".
func lineEnd(content string) string {
	if i := strings.IndexByte(content, '\n'); i > 0 && content[i-1] == '\r' {
		return "\r\n"
	}
	return "\n"
}

// Quote returns value as it is written after "key = ", so that git reads
// it back as value: as it is, or between double quotes, with \ and "
// escaped, when it is empty, starts or ends with a space or a tab, or
// holds #, ;, " or \. Control characters, a newline or a tab included,
// are an error: valise never writes them.
func Quote(value string) (string, error) {
	for _, r := range value {
		if unicode.IsControl(r) {
			return "", errors.New("the value has a control character")
		}
	}
	if value != "" && !strings.HasPrefix(value, " ") && !strings.HasSuffix(value, " ") && !strings.ContainsAny(value, "#;\"\\") {
		return value, nil
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + r.Replace(value) + `"`, nil
}
