package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/catalogcheck"
	"github.com/valise-dev/valise-cli/internal/manifest/tomlfile"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
	"github.com/valise-dev/valise-cli/internal/termsafe"
)

func newPlanCommand(global *globalOptions, deps dependencies) *cobra.Command {
	return &cobra.Command{
		Use:   "plan",
		Short: "Show what unpack would do, without changing anything",
		Long: `Show what unpack would do on this machine, without changing anything.

plan reads valise.toml, resolves its tools against the tool catalog for
this machine and prints, in order: the third-party apt repositories to
add (with their signing key fingerprint) and the apt-get update after
them, the commands that install the packages, the services to enable,
the tools skipped because their platforms leave out this system, the
hooks exactly as written (unpack asks a separate confirmation before
running them) and the sections plan does not handle yet. Steps that run
as root are shown with sudo.

The package managers are not queried yet: plan does not check that a
version exists, and a minor version such as "16.4" is chosen when
unpack runs.

Problems go to stderr: errors for what cannot be installed here (a tool
not available with this package manager, a minor version with brew, a
repository without packages for this release) and warnings, such as a
service that cannot be enabled because systemd is not running.

Exit status is 0 when the plan has no errors (warnings allowed), 3 when
it has errors, 2 when valise.toml is invalid and 1 when the file cannot
be read, the catalog cannot be loaded or this machine is not supported.`,
		GroupID: groupAdvanced,
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runPlan(global.file, deps, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
}

// runPlan prints the plan of the manifest at path for the machine of deps:
// the plan to stdout, the diagnostics of the file and the problems of the
// plan to stderr.
func runPlan(path string, deps dependencies, stdout, stderr io.Writer) error {
	c, err := deps.catalog()
	if err != nil {
		return err
	}
	p, err := detectSupported(deps.platform)
	if err != nil {
		return &failure{
			code: ExitError,
			err:  fmt.Errorf("cannot plan for this machine: %w", err),
			hint: "valise supports Debian-based Linux with apt and macOS with Homebrew; 'valise check' still validates the file",
		}
	}
	// Only the checks that do not depend on the platform make the file
	// invalid; plan.Build reports the others as problems of the plan.
	checker := catalogcheck.Checker{Catalog: c}
	m, diags, err := tomlfile.Load(path, checker.Check)
	if err != nil {
		return readFailure(path, err)
	}

	out, errOut := &lineWriter{w: stdout}, &lineWriter{w: stderr}
	for _, d := range diags {
		errOut.printf("%s\n", d)
	}
	if diags.HasErrors() {
		errs, warns := countBySeverity(diags, diagnosticSeverity)
		errOut.printf("%s is invalid: %s, %s\n", termsafe.String(path), plural(errs, "error"), plural(warns, "warning"))
		return &failure{code: ExitInvalidManifest}
	}

	pl, problems := plan.Build(m, c, catalog.TargetOf(p), plan.Facts{Systemd: p.Systemd, WSL: p.WSL})
	printPlan(out, p, pl, problems.HasErrors())
	for _, pr := range problems {
		errOut.printf("%s: %s: %s\n", pr.Severity, termsafe.Escape(pr.Path), termsafe.Escape(pr.Message))
	}
	if problems.HasErrors() {
		errs, warns := countBySeverity(problems, issueSeverity)
		errOut.printf("the plan has %s, %s\n", plural(errs, "error"), plural(warns, "warning"))
		// The exit code alone tells the plan has errors, even if a write failed.
		return &failure{code: ExitPlanErrors}
	}
	return errors.Join(errOut.err, out.err)
}

// printPlan writes the sections of pl that have content, between a header
// naming the machine and a footer saying nothing changed. Every string is
// escaped: tool ids and hooks come from the manifest, the rest from the
// catalog and the machine.
func printPlan(out *lineWriter, p platform.Platform, pl plan.Plan, hasErrors bool) {
	out.printf("%s\n", termsafe.Escape(planHeader(p)))
	if !pl.HasSteps() {
		out.printf("\nNothing to install.\n")
	}
	if len(pl.Repos) > 0 {
		out.printf("\nRepositories to add (sudo):\n")
		for _, r := range pl.Repos {
			printRepo(out, r)
		}
		if pl.Update != nil {
			out.printf("  %s\n", termsafe.Escape(pl.Update.String()))
		}
	}
	if len(pl.Install) > 0 {
		out.printf("\nPackages:\n")
		for _, cmd := range pl.Install {
			out.printf("  %s\n", termsafe.Escape(cmd.String()))
		}
		for _, pkg := range pl.Packages {
			if pkg.MinorPrefix != "" {
				out.printf("  %s: version %s chosen during unpack\n",
					termsafe.Escape(pkg.Name), termsafe.Escape(minorPattern(pkg.MinorPrefix)))
			}
		}
	}
	if len(pl.Services) > 0 {
		out.printf("\nServices:\n")
		for _, s := range pl.Services {
			out.printf("  %s\n", termsafe.Escape(s.Command.String()))
		}
	}
	if len(pl.Skipped) > 0 {
		out.printf("\nSkipped (their platforms leave out %s):\n", termsafe.Escape(p.OS))
		for _, id := range pl.Skipped {
			out.printf("  %s\n", termsafe.Escape(id))
		}
	}
	if len(pl.Hooks) > 0 {
		out.printf("\nHooks (hooks.post_unpack), shown as written; unpack asks a separate confirmation before running them:\n")
		for _, h := range pl.Hooks {
			out.printf("  %s\n", termsafe.Escape(h))
		}
	}
	if len(pl.NotPlanned) > 0 {
		out.printf("\nNot planned yet: %s. This version of plan only handles tools and hooks.\n",
			termsafe.Escape(strings.Join(pl.NotPlanned, ", ")))
	}
	if hasErrors {
		out.printf("\nNothing was changed. Fix the errors of this plan before applying it with 'valise unpack', once it is available.\n")
	} else {
		out.printf("\nNothing was changed. 'valise unpack' will apply this plan once it is available.\n")
	}
}

// printRepo writes a repository to add with its source and pinned key.
func printRepo(out *lineWriter, r plan.Repo) {
	out.printf("  %s: %s, for %s\n", termsafe.Escape(r.ID), termsafe.Escape(r.Name), termsafe.Escape(strings.Join(r.Tools, ", ")))
	out.printf("    URIs:        %s\n", termsafe.Escape(strings.Join(r.URIs, " ")))
	out.printf("    Suite:       %s\n", termsafe.Escape(r.Suite))
	out.printf("    Components:  %s\n", termsafe.Escape(strings.Join(r.Components, " ")))
	out.printf("    Key:         %s\n", termsafe.Escape(r.Key.URL))
	out.printf("    Fingerprint: %s\n", termsafe.Escape(r.Key.Fingerprint))
}

// planHeader names the machine the plan is for, such as
// "Plan for Debian GNU/Linux 13 (trixie), apt, systemd".
func planHeader(p platform.Platform) string {
	name := strings.TrimSpace(p.Distro.Name + " " + p.Distro.VersionID)
	if name == "" {
		name = p.OS
	}
	if codename := p.Distro.VersionCodename; codename != "" {
		name += " (" + codename + ")"
	}
	if p.WSL {
		name += " on WSL"
	}
	parts := []string{name, string(p.PackageManager.Name)}
	if p.OS == platform.OSLinux {
		if p.Systemd {
			parts = append(parts, "systemd")
		} else {
			parts = append(parts, "no systemd")
		}
	}
	return "Plan for " + strings.Join(parts, ", ")
}

// minorPattern shows the versions a minor prefix selects: "16.4.x" for a
// minor, the prefix itself for a patch.
func minorPattern(prefix string) string {
	if strings.Count(prefix, ".") == 1 {
		return prefix + ".x"
	}
	return prefix
}
