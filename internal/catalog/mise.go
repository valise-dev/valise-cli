package catalog

import (
	"fmt"
	"regexp"
)

// MiseName is an entry of the curated list of mise registry short names
// (catalog/mise-names.txt) that valise pack looks for as loose programs,
// such as a terraform binary in ~/.local/bin.
type MiseName struct {
	// Name is the mise registry short name, such as "ripgrep".
	Name string
	// Commands are the programs the tool puts in PATH, such as "rg"; the
	// list gives Name when it names none.
	Commands []string
}

// MiseNameLine is an entry of the list as decoded, with its line number
// (from 1) for the problems.
type MiseNameLine struct {
	Line int
	MiseName
}

// MiseNames returns the mise registry short names of the curated list,
// sorted.
func (c *Catalog) MiseNames() []string {
	names := make([]string, len(c.MiseRegistry))
	for i, m := range c.MiseRegistry {
		names[i] = m.Name
	}
	return names
}

// MiseCommands returns, for each program of the curated list, the mise
// registry short name of the tool that puts it in PATH. The map is a new
// one on each call.
func (c *Catalog) MiseCommands() map[string]string {
	commands := make(map[string]string, len(c.MiseRegistry))
	for _, m := range c.MiseRegistry {
		for _, cmd := range m.Commands {
			commands[cmd] = m.Name
		}
	}
	return commands
}

// maxMiseNameLen is the maximum length of a mise registry short name, in
// bytes: manifest.MaxMiseLen.
const maxMiseNameLen = 64

// miseNamePattern is the format of a mise registry short name, the same as
// the one manifest.CheckMiseTool accepts in [mise] (internal/catalog and
// internal/manifest never import each other; a test of internal/toolscan
// checks the embedded list with manifest.CheckMiseTool).
var miseNamePattern = regexp.MustCompile(`^[a-z0-9]+([-_.][a-z0-9]+)*$`)

const miseNameRule = "use a mise registry short name: lowercase letters and digits separated by single - _ or ."

// validateMiseNames checks the curated list of file: valid names sorted
// with no duplicates, valid commands, each command in one entry only.
func validateMiseNames(file string, entries []MiseNameLine) Problems {
	var problems Problems
	add := func(line int, format string, args ...any) {
		problems = append(problems, Problem{File: file, Path: fmt.Sprintf("line %d", line), Message: fmt.Sprintf(format, args...)})
	}
	commands := map[string]string{}
	prev := ""
	for _, e := range entries {
		nameOK := false
		switch {
		case len(e.Name) > maxMiseNameLen:
			add(e.Line, "name must be at most %d characters long, got %d", maxMiseNameLen, len(e.Name))
		case !miseNamePattern.MatchString(e.Name):
			add(e.Line, "invalid name %q; %s", e.Name, miseNameRule)
		case e.Name == prev:
			add(e.Line, "duplicate name %q", e.Name)
		case e.Name < prev:
			add(e.Line, "%q is out of order; sort the names", e.Name)
		default:
			nameOK = true
		}
		prev = e.Name
		if !nameOK {
			// Its commands would only repeat the problem of the name.
			continue
		}
		if len(e.Commands) == 0 {
			add(e.Line, "%q has no commands", e.Name)
		}
		for _, cmd := range e.Commands {
			switch {
			case len(cmd) > maxCommandLen:
				add(e.Line, "command must be at most %d characters long, got %d", maxCommandLen, len(cmd))
			case !commandPattern.MatchString(cmd):
				add(e.Line, "invalid command %q; %s", cmd, commandRule)
			case commands[cmd] != "":
				add(e.Line, "command %q already belongs to %q", cmd, commands[cmd])
			default:
				commands[cmd] = e.Name
			}
		}
	}
	return problems
}
