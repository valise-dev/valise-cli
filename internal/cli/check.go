package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/catalogcheck"
	"github.com/valise-dev/valise-cli/internal/machinecheck"
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/manifest/tomlfile"
	"github.com/valise-dev/valise-cli/internal/misecfg"
	"github.com/valise-dev/valise-cli/internal/packing"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
	"github.com/valise-dev/valise-cli/internal/termsafe"
)

func newCheckCommand(global *globalOptions, deps dependencies) *cobra.Command {
	return &cobra.Command{
		Use:   "check",
		Short: "Report what is missing or different on this machine",
		Long: `Report what is missing or different on this machine.

check first validates valise.toml and prints every problem as
"file:line:column: path: message".

The tools are checked against the tool catalog: an unknown tool, "lts" on
a tool without LTS, a version prefix on a tool without versions or a
service on a tool without one are errors. A tool that cannot be installed
on this machine (not available with its package manager, a minor version
with brew, a repository without packages for this release, "system" for a
tool the distribution does not ship) is only a warning, since the file may
be meant for another machine. So is "latest" of a tool from its own
repository when that repository has no packages for this release: the
distribution's package is installed instead. If this machine
cannot be detected or is not supported, one warning says so (when the
file has tools) and those checks are skipped.

When the file is valid and this machine is supported, check then compares
the machine with the file. It only reads: it changes nothing and runs no
sudo. Each tool maps to the same package and service as in 'valise plan'.
The package manager says which packages are installed: dpkg-query, which
reads the local dpkg database, with apt; rpm -q, which reads the local RPM
database, with dnf; pacman -Q, which reads the local database, with
pacman; brew list --versions, which reads the Cellar, with Homebrew
(auto-update off). check prints one line per tool, sorted by id:

  ok                 installed with the version asked for: any version
                     for "latest" and "system"; for "lts", "22" or "16.4"
                     the installed version starts with that number
  missing            not installed
  different version  installed with another version
  not managed        the package is not installed, but the program of
                     the tool is in PATH; only a warning
  managed by mise    the package is not installed, but the program of
                     the tool is in mise's installs or shims directory
                     and [mise] declares the tool
  found via nvm      the package is not installed, but the program of
                     the tool is in PATH and the tool was found under a
                     version manager (nvm, pyenv, ...) or installed by
                     hand in /usr/local, as pack finds them; only a
                     warning, which says when [mise] would manage it
                     after unpack
  skipped            its platforms leave out this system
  not available      cannot be installed on this machine (see the warning)

Services (service = true) are checked with systemctl is-enabled and
is-active, or brew services info on macOS: ok when enabled and running,
otherwise not enabled or not running. When systemd is not running, one
warning says so and services are not compared.

The tools of [mise] are compared without running mise: check reads the
[tools] of the global mise configuration ($MISE_GLOBAL_CONFIG_FILE, else
$MISE_CONFIG_DIR/config.toml, else
${XDG_CONFIG_HOME:-~/.config}/mise/config.toml) and the names in
<data dir>/installs/<tool>, where the data directory is $MISE_DATA_DIR,
else ${XDG_DATA_HOME:-~/.local/share}/mise. One line per tool, sorted:

  ok                     a version that satisfies the one asked for is
                         installed ("latest" and "lts": any; "22": 22 or
                         22.x, never 220), and the mise config asks for
                         the same version
  missing                no such version is installed; when the tool
                         was found under a version manager or installed
                         by hand, it says so ("found via nvm at ...")
  not in the mise config installed, but the mise config does not have the
                         tool or asks for another version (both shown)

To tell where a tool comes from, check looks for the tools installed
without mise as 'valise pack' does, reading files and directories only
(the files of nvm, fnm, volta, pyenv, rbenv, goenv, asdf, SDKMAN and
rustup, and /usr/local/go and /usr/local/include/node); it runs none of
them. A tool missing in [tools] also says where it was found.

Other sections of the file, such as shell or git, are listed as not
compared yet. For [env_vars], check still warns when LANG, LC_ALL or an
LC_ category (LC_CTYPE, LC_TIME...) names a locale this machine does not
have: locale -a does not list it and locale charmap, run with
LC_ALL=<name>, does not answer with its codeset (locale is taken from the
system directories). 'valise unpack' generates it when this system
supports it. The warning does not change the exit status.

dpkg-query, rpm, pacman and systemctl are taken only from /usr/sbin,
/usr/bin, /sbin and /bin, never from PATH. With apt, dnf and pacman the
comparison uses no network. With
Homebrew, brew may download its formula index when it has none cached,
and on older Homebrew versions, where brew services comes from the
homebrew/services tap, brew services info may first install that tap,
which downloads it.

Exit status is 0 when the file is valid (warnings allowed) and this
machine matches it, or cannot be compared because it is not detected or
not supported; 4 when a tool is missing or has a different version, a
service is not enabled or not running, or a [mise] tool is missing or not
in the mise config; 2 when the file is invalid; and 1
when it cannot be read, the catalog cannot be loaded or what is installed
(packages, services, the files of mise) cannot be read.`,
		GroupID: groupCore,
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runCheck(global.file, deps, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
}

// runCheck validates the manifest at path, with its tools checked against
// the catalog and the platform of deps, then compares the machine with it.
// Diagnostics go to stderr in the order the parser reports them, followed
// by a warning when the file has tools and the platform checks were
// skipped; the verdict goes to stdout when the file is valid and to stderr
// when it is not. The machine is compared only when the file is valid and
// the platform is supported.
func runCheck(path string, deps dependencies, stdout, stderr io.Writer) error {
	c, err := deps.catalog()
	if err != nil {
		return err
	}
	p, platformErr := detectSupported(deps.platform)
	checker := catalogcheck.Checker{Catalog: c}
	if platformErr == nil {
		t := catalog.TargetOf(p)
		checker.Target = &t
	}
	hasTools := false
	checkTools := func(m *manifest.Manifest) manifest.Issues {
		hasTools = len(m.Tools) > 0
		return checker.Check(m)
	}
	m, diags, err := tomlfile.Load(path, checkTools)
	if err != nil {
		return readFailure(path, err)
	}

	out, errOut := &lineWriter{w: stdout}, &lineWriter{w: stderr}
	for _, d := range diags {
		errOut.printf("%s\n", d)
	}
	if platformErr != nil && hasTools {
		errOut.printf("warning: cannot check tools against this platform: %s\n", termsafe.Escape(platformErr.Error()))
	}

	shown := termsafe.String(path)
	errs, warns := countBySeverity(diags, diagnosticSeverity)
	if errs > 0 {
		errOut.printf("%s is invalid: %s, %s\n", shown, plural(errs, "error"), plural(warns, "warning"))
		// The exit code alone tells the file is invalid, even if stderr failed.
		return &failure{code: ExitInvalidManifest}
	}

	if warns > 0 {
		out.printf("%s is valid (%s)\n", shown, plural(warns, "warning"))
	} else {
		out.printf("%s is valid\n", shown)
	}
	if platformErr != nil {
		return errors.Join(errOut.err, out.err)
	}
	readers := machineReaders{machine: deps.machine(p), mise: miseReaderOf(deps), foundVia: func() map[string][]machinecheck.Install {
		return readFoundVia(deps)
	}, locales: deps.locales}
	return compareMachine(m, c, p, readers, out, errOut)
}

// machineReaders are what check reads the machine with: the packages,
// services and PATH, the files of mise, and where the tools installed
// without mise are.
type machineReaders struct {
	machine machinecheck.Machine
	mise    miseReader
	// foundVia returns, by tool, where it was found installed without
	// mise; nil reads nothing.
	foundVia func() map[string][]machinecheck.Install
	// locales lists the locales of this machine, for the locale variables
	// of [env_vars]; nil checks none.
	locales plan.LocaleMachine
}

// miseReader is where the files of mise are and what reads them.
type miseReader struct {
	paths machinecheck.MisePaths
	// files is nil when the files of the user cannot be read.
	files machinecheck.MiseFiles
}

// miseReaderOf returns where the files of mise are for the user of deps,
// from $HOME and the variables of mise and XDG, and what reads them: the
// file system of the user, read-only.
func miseReaderOf(deps dependencies) miseReader {
	getenv := deps.getenv
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	home := getenv("HOME")
	r := miseReader{paths: machinecheck.MisePaths{
		Config: misecfg.GlobalConfigPath(getenv, home), DataDir: misecfg.DataDir(getenv, home),
	}}
	if deps.userFiles != nil {
		r.files = packing.MiseFiles{FS: deps.userFiles}
	}
	return r
}

// compareMachine compares the machine p, read through readers, with the
// valid manifest m, its tools resolved against the catalog c as plan does,
// and prints the result: one line per tool, per service and per [mise]
// tool to out, then the sections not compared and a summary; warnings and
// errors to errOut. It returns a failure with ExitError when something
// could not be read, with ExitMachineDiffers when the machine differs from
// m.
func compareMachine(m *manifest.Manifest, c *catalog.Catalog, p platform.Platform, readers machineReaders, out, errOut *lineWriter) error {
	// The problems of the plan are already reported by the catalog checks,
	// as warnings. Services are always planned: without systemd, check
	// skips them below with one warning instead of one per service.
	pl, _ := plan.Build(m, c, catalog.TargetOf(p), plan.Facts{Systemd: true, WSL: p.WSL})
	expected := machinecheck.Expect(m, c, pl)
	if p.PackageManager.Name.ManagesSystemdUnits() && !p.Systemd && len(expected.Services) > 0 {
		ids := make([]string, len(expected.Services))
		for i, s := range expected.Services {
			ids[i] = s.ToolID
		}
		errOut.printf("warning: systemd is not running, so services are not compared: %s\n", termsafe.Escape(strings.Join(ids, ", ")))
		expected.Services = nil
	}
	state := machinecheck.Inspect(expected, readers.machine)
	state.Mise = machinecheck.InspectMise(expected, readers.mise.paths, readers.mise.files)
	if readers.foundVia != nil && len(expected.Tools)+len(expected.Mise) > 0 {
		state.FoundVia = readers.foundVia()
	}
	report := machinecheck.Compare(expected, state)

	printToolResults(out, errOut, p, report)
	printServiceResults(out, errOut, report.Services)
	printMiseResults(out, errOut, report)
	warnMissingLocales(errOut, m.EnvVars, readers.locales, p.OS)
	if len(report.NotCompared) > 0 {
		out.printf("\nNot compared yet: %s. This version of check only compares tools, services and mise tools.\n",
			termsafe.Escape(strings.Join(report.NotCompared, ", ")))
	}
	tools, services := report.Differences()
	miseTools := report.MiseDifferences()
	differs := tools > 0 || services > 0 || miseTools > 0
	if differs {
		var parts []string
		if tools > 0 {
			parts = append(parts, plural(tools, "tool"))
		}
		if services > 0 {
			parts = append(parts, plural(services, "service"))
		}
		if miseTools > 0 {
			parts = append(parts, plural(miseTools, "mise tool"))
		}
		out.printf("\nThis machine differs from the file: %s.\n", strings.Join(parts, ", "))
	}
	// The exit code alone tells what happened, even if a write failed. A
	// query error wins over the differences: the comparison is incomplete.
	switch {
	case report.Failed():
		if differs {
			out.printf("Could not compare everything; see the errors.\n")
		} else {
			out.printf("\nCould not compare everything; see the errors.\n")
		}
		return &failure{code: ExitError}
	case differs:
		return &failure{code: ExitMachineDiffers}
	case len(report.Tools) == 0 && len(report.Mise) == 0:
		out.printf("\nNo tools to compare.\n")
	default:
		out.printf("\nThis machine matches the file.\n")
	}
	return errors.Join(errOut.err, out.err)
}

// warnMissingLocales warns, for each locale that the locale variables of
// vars (LANG, LC_ALL, LC_*) name and that this machine does not have, that
// programs will warn about it; [env_vars] is otherwise not compared yet.
// goos is the operating system, where unpack may not generate it.
func warnMissingLocales(errOut *lineWriter, vars map[string]string, m plan.LocaleMachine, goos string) {
	if len(vars) == 0 || m == nil {
		return
	}
	fix := "'valise unpack' generates it when this system supports it"
	if goos == platform.OSDarwin {
		fix = "valise does not generate locales on macOS"
	}
	missing, issues := plan.MissingLocales(vars, m)
	for _, l := range missing {
		issues = append(issues, manifest.Issue{
			Severity: manifest.Warning, Path: l.Path(),
			Message: fmt.Sprintf("the locale %s is not available on this machine (locale -a does not list it), "+
				"so programs warn that they cannot set it; %s", l.Name, fix),
		})
	}
	reportProblems(errOut, issues)
}

// printToolResults writes one line per tool, with the ids aligned, and the
// warnings and errors they raise. Every string is escaped: ids come from
// the manifest, versions and paths from the machine.
func printToolResults(out, errOut *lineWriter, p platform.Platform, r machinecheck.Report) {
	if r.InstalledErr != nil {
		errOut.printf("error: tools: could not read the installed packages: %s\n", termsafe.Escape(r.InstalledErr.Error()))
	}
	if len(r.Tools) == 0 {
		return
	}
	width := 0
	for _, t := range r.Tools {
		width = max(width, utf8.RuneCountInString(termsafe.Escape(t.Tool.ID)))
	}
	out.printf("\nTools:\n")
	for _, t := range r.Tools {
		id := termsafe.Escape(t.Tool.ID)
		out.printf("  %-*s  %s\n", width, id, toolStatus(t, p, declaredInMise(r, t.Tool)))
		switch t.Status {
		case machinecheck.NotManaged:
			errOut.printf("warning: tools.%s: %s is not installed, but %s was found at %s\n",
				termsafe.Escape(manifest.QuoteKey(t.Tool.ID)), packageLabel(t.Tool.Package, p.PackageManager.Name),
				termsafe.Escape(t.Tool.Command), termsafe.Escape(t.CommandPath))
		case machinecheck.FoundElsewhere:
			errOut.printf("warning: tools.%s: %s is not installed, but %s was found %s at %s\n",
				termsafe.Escape(manifest.QuoteKey(t.Tool.ID)), packageLabel(t.Tool.Package, p.PackageManager.Name),
				termsafe.Escape(t.Tool.Command), foundViaText(t.Via), termsafe.Escape(t.CommandPath))
		}
	}
}

// toolStatus is what is shown next to a tool, escaped. inMise is true
// when [mise] declares the tool.
func toolStatus(t machinecheck.ToolResult, p platform.Platform, inMise bool) string {
	switch t.Status {
	case machinecheck.OK:
		return "ok (" + termsafe.Escape(t.Installed) + ")"
	case machinecheck.Missing:
		if t.Via.Found() {
			return "missing (" + packageLabel(t.Tool.Package, p.PackageManager.Name) + "; found " + foundViaText(t.Via) +
				" at " + termsafe.Escape(t.Via.Path) + ")"
		}
		return "missing (" + packageLabel(t.Tool.Package, p.PackageManager.Name) + ")"
	case machinecheck.FoundElsewhere:
		then := packageLabel(t.Tool.Package, p.PackageManager.Name) + " is not installed"
		if inMise {
			then = "[mise] would manage it after unpack"
		}
		return "found " + foundViaText(t.Via) + " (" + termsafe.Escape(t.CommandPath) + "); " + then
	case machinecheck.DifferentVersion:
		return "different version: requested " + termsafe.Escape(t.Tool.Requested) + ", installed " + termsafe.Escape(t.Installed)
	case machinecheck.NotManaged:
		return "not managed (" + packageLabel(t.Tool.Package, p.PackageManager.Name) + " is not installed; " +
			termsafe.Escape(t.Tool.Command) + " found at " + termsafe.Escape(t.CommandPath) + ")"
	case machinecheck.Skipped:
		return "skipped (its platforms leave out " + termsafe.Escape(p.OS) + ")"
	case machinecheck.NotAvailable:
		return "not available on this machine (see the warning)"
	case machinecheck.ManagedByMise:
		return "managed by mise (" + termsafe.Escape(t.Tool.Command) + " found at " + termsafe.Escape(t.CommandPath) + ")"
	}
	return "not checked (see the error)"
}

// packageLabel names the package of a tool for manager, escaped, such as
// "package postgresql-16", "formula node@22" or "cask docker-desktop".
func packageLabel(q plan.Query, manager platform.ManagerName) string {
	kind := "package"
	switch {
	case q.Cask:
		kind = "cask"
	case manager == platform.ManagerBrew:
		kind = "formula"
	}
	return kind + " " + termsafe.Escape(q.Name)
}

// printServiceResults writes one line per service, named by its tool, with
// the ids aligned, and an error for each service whose state could not be
// read.
func printServiceResults(out, errOut *lineWriter, services []machinecheck.ServiceResult) {
	if len(services) == 0 {
		return
	}
	width := 0
	for _, s := range services {
		width = max(width, utf8.RuneCountInString(termsafe.Escape(s.Service.ToolID)))
	}
	out.printf("\nServices:\n")
	for _, s := range services {
		id, name := termsafe.Escape(s.Service.ToolID), termsafe.Escape(s.Service.Name)
		if s.Err != nil {
			errOut.printf("error: %s: could not read the state of %s: %s\n",
				termsafe.Escape(catalogcheck.ServicePath(s.Service.ToolID)), name, termsafe.Escape(s.Err.Error()))
			out.printf("  %-*s  not checked (see the error)\n", width, id)
			continue
		}
		out.printf("  %-*s  %s (%s: %s)\n", width, id, serviceStatus(s), name, termsafe.Escape(s.State.Detail))
	}
}

// serviceStatus is "ok" for a service enabled and running, otherwise what
// it is not.
func serviceStatus(s machinecheck.ServiceResult) string {
	if s.OK() {
		return "ok"
	}
	var problems []string
	if !s.State.Enabled {
		problems = append(problems, "not enabled")
	}
	if !s.State.Running {
		problems = append(problems, "not running")
	}
	return strings.Join(problems, ", ")
}

// detectSupported returns the platform detected, or an error saying why
// there is none: detection failed or valise does not support the machine.
func detectSupported(detect func() (platform.Platform, error)) (platform.Platform, error) {
	p, err := detect()
	if err != nil {
		return platform.Platform{}, err
	}
	if ok, reason := p.Supported(); !ok {
		return platform.Platform{}, errors.New(reason)
	}
	return p, nil
}

// readFailure describes an I/O error reading the manifest at path.
func readFailure(path string, err error) error {
	reason := err
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		reason = pathErr.Err
	}
	f := &failure{
		code: ExitError,
		err:  fmt.Errorf("cannot read %s: %w", termsafe.String(path), reason),
	}
	if errors.Is(err, fs.ErrNotExist) {
		f.hint = "run 'valise pack' or 'valise init --env=<id>' to create one"
	}
	return f
}

// countBySeverity counts the errors and warnings of items, such as
// diagnostics or issues, whose severity is given by severity.
func countBySeverity[T any](items []T, severity func(T) manifest.Severity) (errs, warns int) {
	for _, item := range items {
		if severity(item) == manifest.Warning {
			warns++
		} else {
			errs++
		}
	}
	return errs, warns
}

func diagnosticSeverity(d tomlfile.Diagnostic) manifest.Severity { return d.Severity }

func issueSeverity(i manifest.Issue) manifest.Severity { return i.Severity }

// plural formats n followed by noun, adding an "s" unless n is 1.
func plural(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return strconv.Itoa(n) + " " + noun
}
