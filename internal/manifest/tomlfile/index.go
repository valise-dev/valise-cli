package tomlfile

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/pelletier/go-toml/v2/unstable"

	"github.com/valise-dev/valise-cli/internal/manifest"
)

// position is a 1-based line and column in the file (columns count bytes).
type position struct {
	line, column int
}

func (p position) after(q position) bool {
	return p.line > q.line || (p.line == q.line && p.column > q.column)
}

// keyKind tells how a key was written in the file.
type keyKind int

const (
	plainKey    keyKind = iota // key = value, or a key inside an inline table
	tableHeader                // [table]
	arrayHeader                // [[array.of.tables]]
	arrayItem                  // an element of an array value
)

// entry is a key, table header or array element found in the file.
type entry struct {
	// segments are the path segments, quoted with manifest.QuoteKey, with
	// array indices appended ("listen[0]").
	segments []string
	kind     keyKind
	// pos is where the entry starts: the key, the "[" of a header or the
	// first byte of an array element.
	pos position
	// keyStart is the number of leading segments that come from the
	// enclosing table header or inline table. For a plain key, the segments
	// from keyStart on were written as one (possibly dotted) key.
	keyStart int
}

// isDotted reports whether a plain key was written with dots (a.b = 1).
func (e entry) isDotted() bool {
	return e.kind == plainKey && len(e.segments)-e.keyStart > 1
}

func (e entry) path() string {
	return strings.Join(e.segments, ".")
}

// positionIndex maps manifest paths (as used in manifest.Issue.Path) to their
// position in the file.
type positionIndex struct {
	entries []entry // in document order
	byPath  map[string]position
	// values holds the position of the value of each key-value.
	values map[string]position
}

// buildIndex walks the document with the go-toml parser. The document must be
// syntactically valid; parsing stops at the first error otherwise.
func buildIndex(data []byte) *positionIndex {
	b := &indexBuilder{
		idx:    &positionIndex{byPath: map[string]position{}, values: map[string]position{}},
		data:   data,
		arrays: map[string]int{},
	}
	b.p.Reset(data)
	var prefix []string
	for b.p.NextExpression() {
		e := b.p.Expression()
		switch e.Kind {
		case unstable.Table:
			keys, first := keyOf(e)
			prefix = b.resolve(keys)
			b.addHeader(prefix, first, tableHeader)
		case unstable.ArrayTable:
			keys, first := keyOf(e)
			parent := b.resolve(keys[:len(keys)-1])
			base := strings.Join(append(append([]string{}, parent...), manifest.QuoteKey(keys[len(keys)-1])), ".")
			n := b.arrays[base]
			b.arrays[base] = n + 1
			parent = append(parent, fmt.Sprintf("%s[%d]", manifest.QuoteKey(keys[len(keys)-1]), n))
			prefix = parent
			b.addHeader(prefix, first, arrayHeader)
		case unstable.KeyValue:
			b.addKeyValue(prefix, e)
		}
	}
	return b.idx
}

type indexBuilder struct {
	idx  *positionIndex
	p    unstable.Parser
	data []byte
	// arrays counts the elements of each array of tables, keyed by its path
	// without the trailing index.
	arrays map[string]int
}

// resolve quotes header keys and points segments that name an array of
// tables at its last element, as TOML does.
func (b *indexBuilder) resolve(keys []string) []string {
	segs := make([]string, 0, len(keys))
	for _, k := range keys {
		segs = append(segs, manifest.QuoteKey(k))
		if n, ok := b.arrays[strings.Join(segs, ".")]; ok {
			segs[len(segs)-1] += fmt.Sprintf("[%d]", n-1)
		}
	}
	return segs
}

func (b *indexBuilder) addHeader(segs []string, first *unstable.Node, kind keyKind) {
	keyPos := b.start(first.Raw)
	// Report headers at their opening bracket rather than at the key.
	offset := int(first.Raw.Offset)
	start := offset
	for start > 0 && (b.data[start-1] == '[' || b.data[start-1] == ' ' || b.data[start-1] == '\t') {
		start--
	}
	pos := position{line: keyPos.line, column: keyPos.column - (offset - start)}
	b.add(entry{segments: segs, kind: kind, pos: pos, keyStart: len(segs)})
}

func (b *indexBuilder) addKeyValue(prefix []string, kv *unstable.Node) {
	keys, first := keyOf(kv)
	segs := append([]string{}, prefix...)
	for _, k := range keys {
		segs = append(segs, manifest.QuoteKey(k))
	}
	e := entry{segments: segs, kind: plainKey, pos: b.start(first.Raw), keyStart: len(prefix)}
	b.add(e)
	if v := kv.Value(); v.Raw.Length > 0 {
		if _, seen := b.idx.values[e.path()]; !seen {
			b.idx.values[e.path()] = b.start(v.Raw)
		}
	}
	b.walkValue(segs, kv.Value())
}

func (b *indexBuilder) walkValue(segs []string, v *unstable.Node) {
	switch v.Kind {
	case unstable.InlineTable:
		it := v.Children()
		for it.Next() {
			b.addKeyValue(segs, it.Node())
		}
	case unstable.Array:
		it := v.Children()
		for i := 0; it.Next(); i++ {
			elem := it.Node()
			elemSegs := append([]string{}, segs[:len(segs)-1]...)
			elemSegs = append(elemSegs, fmt.Sprintf("%s[%d]", segs[len(segs)-1], i))
			if elem.Raw.Length > 0 {
				pos := b.start(elem.Raw)
				b.add(entry{segments: elemSegs, kind: arrayItem, pos: pos, keyStart: len(elemSegs)})
				b.idx.values[strings.Join(elemSegs, ".")] = pos
			}
			b.walkValue(elemSegs, elem)
		}
	}
}

func (b *indexBuilder) add(e entry) {
	b.idx.entries = append(b.idx.entries, e)
	if _, seen := b.idx.byPath[e.path()]; !seen {
		b.idx.byPath[e.path()] = e.pos
	}
}

func (b *indexBuilder) start(r unstable.Range) position {
	s := b.p.Shape(r).Start
	return position{line: s.Line, column: s.Column}
}

// keyOf returns the parts of the key of a table header or key-value node, and
// the node of its first part.
func keyOf(n *unstable.Node) ([]string, *unstable.Node) {
	var parts []string
	var first *unstable.Node
	it := n.Key()
	for it.Next() {
		k := it.Node()
		if first == nil {
			first = k
		}
		parts = append(parts, string(k.Data))
	}
	return parts, first
}

// lookup returns the position of path, or of its closest ancestor present in
// the file, or 1:1 when none is.
func (x *positionIndex) lookup(path string) position {
	for p := path; p != ""; p = parentPath(p) {
		if pos, ok := x.byPath[p]; ok {
			return pos
		}
	}
	return position{line: 1, column: 1}
}

// valueOf returns the position of the value at path, falling back to
// lookup when the value is not in the file.
func (x *positionIndex) valueOf(path string) position {
	if pos, ok := x.values[path]; ok {
		return pos
	}
	return x.lookup(path)
}

// entryAt returns the last entry that starts at or before pos. It locates
// errors that go-toml reports at a value rather than at its key.
func (x *positionIndex) entryAt(pos position) (entry, bool) {
	var found entry
	ok := false
	for _, e := range x.entries {
		if e.pos.after(pos) {
			break
		}
		found, ok = e, true
	}
	return found, ok
}

// pathAt returns the path of entryAt(pos), or "" when there is none.
func (x *positionIndex) pathAt(pos position) string {
	if e, ok := x.entryAt(pos); ok {
		return e.path()
	}
	return ""
}

// within reports whether path is prefix or a path under it.
func within(path, prefix string) bool {
	return path == prefix || strings.HasPrefix(path, prefix+".") || strings.HasPrefix(path, prefix+"[")
}

// parentPath removes the last segment or array index of a path. Quoted
// segments may contain dots and brackets.
func parentPath(p string) string {
	cut := 0
	inQuote := false
	for i := 0; i < len(p); i++ {
		switch c := p[i]; {
		case inQuote && c == '\\':
			i++
		case c == '"':
			inQuote = !inQuote
		case !inQuote && (c == '.' || c == '['):
			cut = i
		}
	}
	return p[:cut]
}

var trailingIndex = regexp.MustCompile(`(\[\d+\])+$`)

// unindexed removes array indices from a path segment.
func unindexed(seg string) string {
	return trailingIndex.ReplaceAllString(seg, "")
}
