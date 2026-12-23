package cli

import (
	"strconv"
	"unicode/utf8"

	"github.com/valise-dev/valise-cli/internal/machinecheck"
	"github.com/valise-dev/valise-cli/internal/packing"
	"github.com/valise-dev/valise-cli/internal/termsafe"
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
