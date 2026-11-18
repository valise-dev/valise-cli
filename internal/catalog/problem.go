package catalog

import "strings"

// Problem is an error in one catalog file.
type Problem struct {
	// File is the path of the file inside the catalog, such as
	// "tools/node.toml".
	File string
	// Path is the dotted key the problem is about, such as "apt.versioned",
	// or empty when it is not tied to a key.
	Path    string
	Message string
}

// Error formats the problem as "file: path: message", leaving out the path
// when it is empty.
func (p Problem) Error() string {
	if p.Path == "" {
		return p.File + ": " + p.Message
	}
	return p.File + ": " + p.Path + ": " + p.Message
}

// Problems is every problem found while loading a catalog, in a
// deterministic order: catalog.toml, then repos, tools and environment
// packages by file name.
type Problems []Problem

// Error lists the problems, one per line.
func (ps Problems) Error() string {
	lines := make([]string, len(ps))
	for i, p := range ps {
		lines[i] = p.Error()
	}
	return strings.Join(lines, "\n")
}
