package cli

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/packing"
	"github.com/valise-dev/valise-cli/internal/termsafe"
	"github.com/valise-dev/valise-cli/internal/toolscan"
)

// This file holds what valise pack does with the [mise] section: the
// --no-mise and --no-detect flags, the tools found installed without mise
// and their rows in the review.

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
	// from says where a detected tool comes from, such as "from nvm →
	// mise" or "~/.cargo/bin/rg → mise"; empty for the mise config.
	from string
	// notes are shown under the row, such as "also found via pyenv
	// (3.11)".
	notes []string
	// off is true for a row that starts unchecked: a loose program.
	off bool
}

// miseRows returns a row per tool of tools, the version quoted when
// asked, and the widths of the name and version columns, in characters.
func miseRows(tools []packing.MiseTool, quoteVersion bool) (rows []miseRow, nameWidth, versionWidth int) {
	for _, t := range tools {
		row := miseRow{name: termsafe.Escape(t.Name), version: termsafe.Escape(t.Version), from: miseFrom(t), off: t.Unchecked}
		if quoteVersion {
			row.version = `"` + row.version + `"`
		}
		if t.Note != "" {
			row.note = " (" + termsafe.Escape(t.Note) + ")"
		}
		for _, n := range t.Notes {
			row.notes = append(row.notes, termsafe.Escape(n))
		}
		nameWidth = max(nameWidth, utf8.RuneCountInString(row.name))
		versionWidth = max(versionWidth, utf8.RuneCountInString(row.version))
		rows = append(rows, row)
	}
	return rows, nameWidth, versionWidth
}

// miseFrom says where the detected tool t comes from, escaped: "from nvm
// → mise" for a version manager, its path for an install by hand or a
// loose program ("~/.cargo/bin/rg → mise"); empty for a tool of the mise
// config.
func miseFrom(t packing.MiseTool) string {
	if !t.Detected() {
		return ""
	}
	switch t.Source {
	case toolscan.SourceManual, toolscan.SourceBinary:
		return termsafe.Escape(t.From) + " → mise"
	}
	return "from " + termsafe.Escape(string(t.Source)) + " → mise"
}

// label returns the line of row, its name and version aligned to the
// widths, then where it comes from and its note.
func (row miseRow) label(nameWidth, versionWidth int) string {
	tail := row.note
	if row.from != "" {
		tail = "  " + row.from + row.note
	}
	if tail == "" {
		return fmt.Sprintf("%-*s  %s", nameWidth, row.name, row.version)
	}
	return fmt.Sprintf("%-*s  %-*s%s", nameWidth, row.name, versionWidth, row.version, tail)
}

// miseOptions returns the checklist options of the [mise] tools of r,
// checked but loose programs: `node  "lts"`, `node  "22"  from nvm →
// mise`, with their notes.
func miseOptions(r packing.Result) []toolOption {
	rows, nameWidth, versionWidth := miseRows(r.Mise, true)
	options := make([]toolOption, 0, len(rows))
	for i, row := range rows {
		options = append(options, toolOption{
			ID: miseOptionID(r.Mise[i].Name), Section: "mise", Label: row.label(nameWidth, versionWidth),
			Off: row.off, Note: strings.Join(row.notes, "; "),
		})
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

// printMise writes the [mise] tools of r, aligned, marked [x], then those
// of notWritten marked [ ] with why, each with its notes under it, and
// says when mise = "latest" is added to [tools].
func printMise(review *lineWriter, r packing.Result, notWritten []packing.MiseTool) {
	if len(r.Mise)+len(notWritten) == 0 {
		return
	}
	all := slices.Concat(r.Mise, notWritten)
	rows, nameWidth, versionWidth := miseRows(all, false)
	review.printf("\nmise tools%s:\n", miseSources(r.MiseFile, all))
	for i, row := range rows {
		mark, why := "[x]", ""
		if i >= len(r.Mise) {
			mark, why = "[ ]", "  (unchecked: the name may be a false positive; check it in the checklist on a terminal or pass --include-loose)"
		}
		review.printf("  %s %s%s\n", mark, row.label(nameWidth, versionWidth), why)
		for _, n := range row.notes {
			review.printf("        %s\n", n)
		}
	}
	if r.MiseAdded() {
		review.printf("  mise = \"latest\" is added to [tools]: [mise] needs mise, which is not installed from the packages\n")
	}
}

// miseSources says where the tools come from, for the title of the
// [mise] tools: " (from FILE)", " (from FILE and installed without
// mise)", " (installed without mise)".
func miseSources(file string, tools []packing.MiseTool) string {
	config := file != "" && slices.ContainsFunc(tools, func(t packing.MiseTool) bool { return !t.Detected() })
	detected := slices.ContainsFunc(tools, packing.MiseTool.Detected)
	switch {
	case config && detected:
		return " (from " + termsafe.Escape(file) + " and installed without mise)"
	case config:
		return " (from " + termsafe.Escape(file) + ")"
	case detected:
		return " (installed without mise)"
	}
	return ""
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

// printDetectedSummary counts the tools of tools found installed without
// mise, by source: "Found 3 tools installed without mise: 1 from nvm, 1
// installed by hand, 1 loose program."
func printDetectedSummary(review *lineWriter, tools []packing.MiseTool) {
	counts := map[toolscan.Source]int{}
	var sources []toolscan.Source
	total := 0
	for _, t := range tools {
		if !t.Detected() {
			continue
		}
		if counts[t.Source] == 0 {
			sources = append(sources, t.Source)
		}
		counts[t.Source]++
		total++
	}
	if total == 0 {
		return
	}
	slices.SortFunc(sources, func(a, b toolscan.Source) int {
		return cmp.Or(cmp.Compare(a.Class(), b.Class()), cmp.Compare(a, b))
	})
	parts := make([]string, 0, len(sources))
	for _, src := range sources {
		n := counts[src]
		switch src {
		case toolscan.SourceManual:
			parts = append(parts, fmt.Sprintf("%d installed by hand", n))
		case toolscan.SourceBinary:
			parts = append(parts, plural(n, "loose program"))
		default:
			parts = append(parts, fmt.Sprintf("%d from %s", n, termsafe.Escape(string(src))))
		}
	}
	review.printf("\nFound %s installed without mise: %s; proposed for [mise].\n", plural(total, "tool"), strings.Join(parts, ", "))
}

// printDetectedUncaptured writes the tools found installed without mise
// that are not written, grouped by source, place and reason, at most
// maxNotCaptured names per group.
func printDetectedUncaptured(review *lineWriter, r packing.Result) {
	if len(r.DetectedUncaptured) == 0 {
		return
	}
	type group struct {
		source toolscan.Source
		from   string
		reason string
	}
	var order []group
	names := map[group][]string{}
	for _, u := range r.DetectedUncaptured {
		g := group{u.Source, u.From, u.Reason}
		if _, ok := names[g]; !ok {
			order = append(order, g)
			names[g] = nil
		}
		if u.Name != "" {
			names[g] = append(names[g], termsafe.Escape(u.Name))
		}
	}
	review.printf("\nNot captured, installed without mise:\n")
	for _, g := range order {
		where := termsafe.Escape(string(g.source)) + ", " + termsafe.Escape(g.from)
		list := names[g]
		if more := len(list) - maxNotCaptured; more > 0 {
			list = append(list[:maxNotCaptured], fmt.Sprintf("and %d more", more))
		}
		if len(list) == 0 {
			review.printf("  %s: %s\n", where, termsafe.Escape(g.reason))
			continue
		}
		review.printf("  %s (%s): %s\n", strings.Join(list, ", "), where, termsafe.Escape(g.reason))
	}
}

// readDetected looks for the tools installed without mise of the user of
// deps (packing.DetectTools), with the program names and the mise names
// of the curated list of c, unless --no-detect or --no-mise.
func readDetected(opts packOptions, deps dependencies, c *catalog.Catalog) []toolscan.Detection {
	if opts.noMise || opts.noDetect {
		return nil
	}
	getenv := deps.getenv
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	return packing.DetectTools(deps.userFiles, getenv("HOME"), getenv, toolscan.Options{Commands: c.MiseCommands(), Names: c.MiseNames()})
}
