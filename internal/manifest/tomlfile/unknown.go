package tomlfile

import (
	"fmt"
	"slices"
	"strings"
)

// toolsAnyID stands for any tool id in allowedKeys.
const toolsAnyID = "*"

// allowedKeys lists the keys of each table of schema v1, keyed by the table
// path without array indices. Tables missing from it are leaves, except for
// the free-form maps in freeFormTables and [tools], whose keys are ids.
// TestAllowedKeysMatchDTO keeps it in sync with the DTO struct tags.
var allowedKeys = map[string][]string{
	"":                    {"valise", "envs", "tools", "shell", "git", "folders", "env_vars", "dotfiles", "ports", "firewall", "network", "hooks"},
	"valise":              {"schema", "type", "name"},
	"envs":                {"include"},
	"tools." + toolsAnyID: {"version", "service", "platforms"},
	"shell":               {"default"},
	"git":                 {"name", "email", "default_branch"},
	"dotfiles":            {"source", "mode"},
	"ports":               {"listen"},
	"ports.listen":        {"port", "protocol", "service", "bind"},
	"firewall":            {"tool", "default_incoming", "rules"},
	"firewall.rules":      {"action", "port", "protocol", "from", "comment"},
	"network":             {"dns", "hostname", "hosts"},
	"network.hosts":       {"ip", "names"},
	"hooks":               {"post_unpack"},
}

// freeFormTables accept any key; their values are checked by the domain.
var freeFormTables = []string{"folders", "env_vars"}

// dottedToolKeyMessage is reported for dotted keys in [tools]; tool is the
// tool path, e.g. "tools.postgresql".
func dottedToolKeyMessage(tool string) string {
	return "dotted keys are not supported in [tools]; use a table [" + tool + "] or an inline table"
}

// schemaPath turns path segments into an allowedKeys key: indices removed and
// the tool id replaced by toolsAnyID.
func schemaPath(segs []string) string {
	out := make([]string, len(segs))
	for i, s := range segs {
		out[i] = unindexed(s)
	}
	if len(out) > 1 && out[0] == "tools" {
		out[1] = toolsAnyID
	}
	return strings.Join(out, ".")
}

// isDottedToolKey reports whether e is a key under tools.<id> written as a
// dotted key (postgresql.service = true in [tools], or tools.x.version = ...
// at the root). go-toml cannot hand such keys to the tool decoder without
// losing fields, so they are rejected.
func isDottedToolKey(e entry) bool {
	return e.isDotted() && len(e.segments) >= 3 && e.segments[0] == "tools" && e.keyStart <= 1
}

// isToolArrayTable reports whether e is a [[tools.<id>]] header. go-toml hands
// each occurrence to the tool decoder separately and the last one wins, so
// they are rejected instead of silently dropping data.
func isToolArrayTable(e entry) bool {
	return e.kind == arrayHeader && len(e.segments) == 2 && e.segments[0] == "tools"
}

// checkKeys reports dotted keys in [tools] and every key or section that is
// not part of schema v1, using only the position index so that it works even
// when the file has type errors. An unknown key is reported once, trimmed to
// its first unknown segment.
func (d *decoding) checkKeys() {
	reported := map[string]bool{}
	for _, e := range d.index.entries {
		if e.kind == arrayItem {
			continue
		}
		if isDottedToolKey(e) {
			tool := strings.Join(e.segments[:2], ".")
			d.suppress(tool)
			d.add(d.diagnostic(e.pos, tool, dottedToolKeyMessage(tool)))
			continue
		}
		if isToolArrayTable(e) {
			tool := "tools." + unindexed(e.segments[1])
			d.suppress(tool)
			d.add(d.diagnostic(e.pos, tool, "arrays of tables are not supported in [tools]; use a single table ["+tool+"]"))
			continue
		}
		n, ok := firstUnknown(e.segments)
		if !ok {
			continue
		}
		trimmed := e
		trimmed.segments = slices.Clone(e.segments[:n+1])
		if reported[trimmed.path()] {
			continue
		}
		reported[trimmed.path()] = true
		d.add(d.unknownKeyDiagnostic(trimmed))
	}
}

// firstUnknown returns the index of the first segment that is not an allowed
// key of its parent table.
func firstUnknown(segs []string) (int, bool) {
	for i := range segs {
		parent := schemaPath(segs[:i])
		if slices.Contains(freeFormTables, parent) {
			return 0, false
		}
		if parent == "tools" {
			continue // tool ids are checked by the domain
		}
		allowed, isTable := allowedKeys[parent]
		if !isTable {
			return 0, false // below a value: a type error, not an unknown key
		}
		if !slices.Contains(allowed, unindexed(segs[i])) {
			return i, true
		}
	}
	return 0, false
}

// unknownKeyDiagnostic describes the unknown key or section e.
func (d *decoding) unknownKeyDiagnostic(e entry) Diagnostic {
	parentSegs := e.segments[:len(e.segments)-1]
	name := unindexed(e.segments[len(e.segments)-1])
	suggestion, found := closest(name, allowedKeys[schemaPath(parentSegs)])

	var msg string
	if e.kind == tableHeader || e.kind == arrayHeader {
		open, closing := "[", "]"
		if e.kind == arrayHeader && len(e.segments) == e.keyStart {
			open, closing = "[[", "]]"
		}
		header := func(last string) string {
			plain := make([]string, 0, len(e.segments))
			for _, s := range parentSegs {
				plain = append(plain, unindexed(s))
			}
			return open + strings.Join(append(plain, last), ".") + closing
		}
		msg = "unknown section " + header(name)
		if found {
			msg += fmt.Sprintf("; did you mean %s?", header(suggestion))
		}
	} else {
		msg = "unknown key " + name
		if found {
			msg += fmt.Sprintf("; did you mean %s?", suggestion)
		}
	}
	return d.diagnostic(e.pos, strings.Join(parentSegs, "."), msg)
}

// maxSuggestionDistance is the largest edit distance for a suggestion.
const maxSuggestionDistance = 2

// closest returns the candidate nearest to name within
// maxSuggestionDistance; ties go to the first candidate.
func closest(name string, candidates []string) (string, bool) {
	best, bestDist := "", maxSuggestionDistance+1
	for _, c := range candidates {
		if dist := levenshtein(name, c); dist < bestDist {
			best, bestDist = c, dist
		}
	}
	return best, best != ""
}

// levenshtein returns the edit distance between a and b, counted in runes.
func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}
