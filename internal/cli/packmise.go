package cli

import (
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/valise-dev/valise-cli/internal/packing"
	"github.com/valise-dev/valise-cli/internal/termsafe"
)

// This file holds what valise pack does with the [mise] section: the
// --no-mise flag and its rows in the review.

// readMise reads the global mise configuration of the user of deps for
// [mise], unless --no-mise.
func readMise(opts packOptions, deps dependencies) (packing.MiseConfig, []packing.Note) {
	if opts.noMise {
		return packing.MiseConfig{}, nil
	}
	getenv := deps.getenv
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	return packing.ReadMiseConfig(deps.userFiles, getenv("HOME"), getenv)
}

// miseOptionID is the checklist id of a [mise] tool: "@mise.tools." and
// its name, which no tool id can be.
func miseOptionID(name string) string { return "@mise.tools." + name }

// miseRow is a [mise] tool as the review shows it, escaped.
type miseRow struct {
	name    string
	version string
	// note is what of the entry was left out, in parentheses after a
	// space, or empty.
	note string
}

// miseRows returns a row per [mise] tool of r, the version quoted when
// asked, and the width of the name column, in characters.
func miseRows(r packing.Result, quoteVersion bool) (rows []miseRow, nameWidth, versionWidth int) {
	for _, t := range r.Mise {
		row := miseRow{name: termsafe.Escape(t.Name), version: termsafe.Escape(t.Version)}
		if quoteVersion {
			row.version = `"` + row.version + `"`
		}
		if t.Note != "" {
			row.note = " (" + termsafe.Escape(t.Note) + ")"
		}
		nameWidth = max(nameWidth, utf8.RuneCountInString(row.name))
		versionWidth = max(versionWidth, utf8.RuneCountInString(row.version))
		rows = append(rows, row)
	}
	return rows, nameWidth, versionWidth
}

// miseOptions returns the checklist options of the [mise] tools of r, all
// checked: `node  "lts"`.
func miseOptions(r packing.Result) []toolOption {
	rows, nameWidth, versionWidth := miseRows(r, true)
	options := make([]toolOption, 0, len(rows))
	for i, row := range rows {
		label := fmt.Sprintf("%-*s  %-*s%s", nameWidth, row.name, versionWidth, row.version, row.note)
		if row.note == "" {
			label = fmt.Sprintf("%-*s  %s", nameWidth, row.name, row.version)
		}
		options = append(options, toolOption{ID: miseOptionID(r.Mise[i].Name), Section: "mise", Label: label})
	}
	return options
}

// uncheckedMise returns the names of the [mise] tools of r whose options
// are not in kept.
func uncheckedMise(r packing.Result, kept []string) []string {
	var names []string
	for _, t := range r.Mise {
		if !slices.Contains(kept, miseOptionID(t.Name)) {
			names = append(names, t.Name)
		}
	}
	return names
}

// misePaths returns the paths in valise.toml of the [mise] tools names,
// such as mise.tools.node.
func misePaths(names []string) []string {
	paths := make([]string, 0, len(names))
	for _, n := range names {
		paths = append(paths, packing.FieldPath("mise.tools", n))
	}
	return paths
}

// printMise writes the [mise] tools of r, aligned, with the file they come
// from, and says when mise = "latest" is added to [tools].
func printMise(review *lineWriter, r packing.Result) {
	if len(r.Mise) == 0 {
		return
	}
	rows, nameWidth, versionWidth := miseRows(r, false)
	review.printf("\nmise tools (from %s):\n", termsafe.Escape(r.MiseFile))
	for _, row := range rows {
		if row.note == "" {
			review.printf("  %-*s  %s\n", nameWidth, row.name, row.version)
			continue
		}
		review.printf("  %-*s  %-*s%s\n", nameWidth, row.name, versionWidth, row.version, row.note)
	}
	if r.MiseAdded() {
		review.printf("  mise = \"latest\" is added to [tools]: [mise] needs mise, which is not installed from the packages\n")
	}
}

// printMiseUncaptured writes the entries of the mise configuration that
// are not written, with the reason.
func printMiseUncaptured(review *lineWriter, r packing.Result) {
	if len(r.MiseUncaptured) == 0 {
		return
	}
	review.printf("\nNot captured from %s:\n", termsafe.Escape(r.MiseFile))
	for _, u := range r.MiseUncaptured {
		review.printf("  %s: %s\n", termsafe.Escape(u.Name), termsafe.Escape(u.Reason))
	}
}
