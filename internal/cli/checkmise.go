package cli

import (
	"cmp"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/valise-dev/valise-cli/internal/machinecheck"
	"github.com/valise-dev/valise-cli/internal/packing"
	"github.com/valise-dev/valise-cli/internal/termsafe"
	"github.com/valise-dev/valise-cli/internal/toolscan"
)

// printMiseResults writes one line per [mise] tool of r, with the names
// aligned, and the errors that kept them from being compared. Every
// string is escaped: names come from the manifest, versions and paths
// from the files of mise.
func printMiseResults(out, errOut *lineWriter, r machinecheck.Report) {
	if len(r.Mise) == 0 {
		return
	}
	if r.MiseErr != nil {
		errOut.printf("error: mise: could not read the files of mise: %s\n", termsafe.Escape(r.MiseErr.Error()))
	}
	width := 0
	for _, m := range r.Mise {
		width = max(width, utf8.RuneCountInString(termsafe.Escape(m.Tool.Name)))
	}
	out.printf("\nmise tools:\n")
	for _, m := range r.Mise {
		name := termsafe.Escape(m.Tool.Name)
		if m.Err != nil {
			errOut.printf("error: %s: %s\n", termsafe.Escape(packing.FieldPath("mise.tools", m.Tool.Name)), termsafe.Escape(m.Err.Error()))
		}
		out.printf("  %-*s  %s\n", width, name, miseStatus(m))
	}
}

// miseStatus is what is shown next to a [mise] tool, escaped.
func miseStatus(m machinecheck.MiseResult) string {
	switch m.Status {
	case machinecheck.MiseOK:
		return "ok (" + termsafe.Escape(m.Installed) + ")"
	case machinecheck.MiseMissing:
		if m.Via.Found() {
			return "missing (requested " + termsafe.Escape(m.Tool.Version) + "; found " + foundViaText(m.Via) +
				" at " + termsafe.Escape(m.Via.Path) + ")"
		}
		return "missing (requested " + termsafe.Escape(m.Tool.Version) + ")"
	case machinecheck.MiseNotInConfig:
		configured := "the mise config does not have it"
		switch {
		case m.InConfig && m.Configured == "":
			configured = "the mise config has no version string for it"
		case m.InConfig:
			configured = "the mise config has " + termsafe.Escape(strconv.Quote(m.Configured))
		}
		return "not in the mise config (requested " + termsafe.Escape(m.Tool.Version) + ", installed " +
			termsafe.Escape(m.Installed) + "; " + configured + ")"
	}
	return "not checked (see the error)"
}

// readFoundVia looks for the tools installed without mise of the user of
// deps, as pack does (packing.DetectTools, read-only, running nothing),
// and returns where each was found (foundVia).
func readFoundVia(deps dependencies) map[string][]machinecheck.Install {
	getenv := deps.getenv
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	// No program names: a loose program in ~/.local/bin says nothing of
	// the manager it comes from.
	return foundVia(packing.DetectTools(deps.userFiles, getenv("HOME"), getenv, toolscan.Options{}))
}

// foundVia returns, by tool, where detections found it, with the
// directories of its programs: under a version manager or installed by
// hand, first the one pack would write when several found it (the order
// of toolscan.Merge). What could not be read, loose programs, uv tools and
// the npm and pipx globals are left out.
func foundVia(detections []toolscan.Detection) map[string][]machinecheck.Install {
	order := slices.Clone(detections)
	slices.SortStableFunc(order, func(a, b toolscan.Detection) int { return cmp.Compare(a.Source.Class(), b.Source.Class()) })
	via := map[string][]machinecheck.Install{}
	for _, d := range order {
		if d.Problem != "" {
			continue
		}
		install := machinecheck.Install{Dirs: slices.Clone(d.Dirs)}
		switch d.Source.Class() {
		case toolscan.ClassManager:
			install.Via = machinecheck.FoundVia{Source: string(d.Source), Path: d.Path}
		case toolscan.ClassManual:
			install.Via = machinecheck.FoundVia{Source: machinecheck.Manual, Path: d.Path}
		default:
			continue
		}
		via[d.Tool] = append(via[d.Tool], install)
	}
	return via
}

// foundViaText says, escaped, how a tool was found installed without
// mise: "via nvm", or "installed by hand".
func foundViaText(v machinecheck.FoundVia) string {
	if v.Source == machinecheck.Manual {
		return "installed by hand"
	}
	return "via " + termsafe.Escape(v.Source)
}

// declaredInMise reports whether the [mise] tools of r declare t, by its
// id or by its command.
func declaredInMise(r machinecheck.Report, t machinecheck.Tool) bool {
	return slices.ContainsFunc(r.Mise, func(m machinecheck.MiseResult) bool {
		return m.Tool.Name == t.ID || (t.Command != "" && m.Tool.Name == t.Command)
	})
}
