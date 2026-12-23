// Package misecfg reads what valise needs from a mise configuration file
// and renders what valise writes for mise: the [tools] of the global
// config (ParseTools), whether an installed version satisfies a version
// asked for (Match), and the line of the shell rc block that activates
// mise (Activation).
//
// It is pure: it works on bytes and strings, and never reads files, runs
// mise or touches the network. Callers find and read the files.
package misecfg

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	toml "github.com/pelletier/go-toml/v2"
)

// Tool is one entry of the [tools] table of a mise configuration file.
type Tool struct {
	// Name is the key of the entry as written, such as "node" or
	// "npm:prettier". It is not validated here.
	Name string
	// Version is the version captured from the entry, or empty when none
	// could be (Problem says why). It is not validated here.
	Version string
	// Note explains what of the entry was left out, such as the versions
	// after the first one of an array or the options of a table, or is
	// empty.
	Note string
	// Problem says why no version could be captured, or is empty.
	Problem string
}

// toolsKey is the table of a mise configuration file that lists the tools.
const toolsKey = "tools"

// versionKey is the key of a tool table that holds its version.
const versionKey = "version"

// ParseTools returns the entries of the [tools] table of data, the content
// of a mise configuration file, sorted by name. Everything else in the
// file ([env], [settings], [tasks]...) is ignored. It is lenient about each
// entry, as mise allows several forms:
//
//   - a string (node = "22") is the version;
//   - an array of strings (node = ["22", "20"]) gives its first element,
//     with a Note that the other versions are left out;
//   - a table (node = { version = "22", os = ["linux"] }) gives its
//     "version" string, with a Note naming the other keys, which are left
//     out.
//
// Any other value is kept as a Tool with a Problem. The error is only for a
// file that is not TOML or whose "tools" is not a table; a file without
// [tools] has no entries.
func ParseTools(data []byte) ([]Tool, error) {
	var doc map[string]any
	if err := toml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse mise config: %w", err)
	}
	raw, ok := doc[toolsKey]
	if !ok {
		return nil, nil
	}
	table, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("parse mise config: %q is %s, not a table", toolsKey, kind(raw))
	}
	tools := make([]Tool, 0, len(table))
	for _, name := range slices.Sorted(maps.Keys(table)) {
		tools = append(tools, parseTool(name, table[name]))
	}
	return tools, nil
}

// parseTool reads the value of the tool name.
func parseTool(name string, value any) Tool {
	t := Tool{Name: name}
	switch v := value.(type) {
	case string:
		t.Version = v
	case []any:
		t.Version, t.Note, t.Problem = fromArray(v)
	case map[string]any:
		t.Version, t.Note, t.Problem = fromTable(v)
	default:
		t.Problem = fmt.Sprintf("expected a version string, an array of versions or a table, got %s", kind(v))
	}
	return t
}

// fromArray reads an array of versions: its first one is captured.
func fromArray(values []any) (version, note, problem string) {
	if len(values) == 0 {
		return "", "", "the array of versions is empty"
	}
	for _, v := range values {
		if _, ok := v.(string); !ok {
			return "", "", fmt.Sprintf("expected an array of version strings, found %s", kind(v))
		}
	}
	first, _ := values[0].(string) // checked above
	if len(values) > 1 {
		note = fmt.Sprintf("only the first version is captured; %d more left out", len(values)-1)
	}
	return first, note, ""
}

// fromTable reads a tool table: its version key is captured and any other
// key is left out.
func fromTable(table map[string]any) (version, note, problem string) {
	others := make([]string, 0, len(table))
	for _, k := range slices.Sorted(maps.Keys(table)) {
		if k != versionKey {
			others = append(others, fmt.Sprintf("%q", k))
		}
	}
	if len(others) > 0 {
		note = "options left out: " + strings.Join(others, ", ")
	}
	raw, ok := table[versionKey]
	if !ok {
		return "", note, "the table has no version"
	}
	v, ok := raw.(string)
	if !ok {
		return "", note, fmt.Sprintf("expected a version string, got %s", kind(raw))
	}
	return v, note, ""
}

// kind names the TOML type of a decoded value.
func kind(v any) string {
	switch v.(type) {
	case string:
		return "a string"
	case int64:
		return "an integer"
	case float64:
		return "a float"
	case bool:
		return "a boolean"
	case []any:
		return "an array"
	case map[string]any:
		return "a table"
	default:
		return "a date-time"
	}
}
