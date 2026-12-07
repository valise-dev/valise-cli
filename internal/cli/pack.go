package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/catalogcheck"
	"github.com/valise-dev/valise-cli/internal/manifest/tomlfile"
	"github.com/valise-dev/valise-cli/internal/packing"
	"github.com/valise-dev/valise-cli/internal/platform"
	"github.com/valise-dev/valise-cli/internal/termsafe"
	"github.com/valise-dev/valise-cli/internal/version"
)

// packOptions are the options of valise pack.
type packOptions struct {
	// yes writes the file without asking (--yes).
	yes bool
	// force overwrites an existing file (--force).
	force bool
	// stdout prints the file instead of writing it (--stdout, or -f -).
	stdout bool
	// exclude are the tool ids left out (--exclude).
	exclude []string
	// redact anonymises the sections a later version captures (--redact).
	redact bool
	// noTUI asks with the plain-text review even on a terminal (--no-tui).
	noTUI bool
}

// stdoutFile is the --file value that prints the file instead of writing
// it.
const stdoutFile = "-"

// manifestMode is the mode of the file pack writes: valise.toml is meant
// to be read and shared, and holds no secrets.
const manifestMode fs.FileMode = 0o644

// maxNotCaptured bounds how many package names not in the catalog the
// review lists.
const maxNotCaptured = 40

func newPackCommand(global *globalOptions, deps dependencies) *cobra.Command {
	var opts packOptions
	cmd := &cobra.Command{
		Use:   "pack",
		Short: "Scan this machine and write valise.toml (never captures secrets)",
		Long: `Scan this machine and write valise.toml.

pack reads the packages installed explicitly (not those installed as
dependencies) and writes the ones the tool catalog knows as [tools]. It
only reads, without network and without sudo: apt-mark showmanual and
dpkg-query with apt; dnf -C repoquery --userinstalled with dnf; pacman -Qe
with pacman; brew leaves --installed-on-request and brew list with
Homebrew. apt-mark, dpkg-query, dnf, pacman and systemctl are taken only
from /usr/sbin, /usr/bin, /sbin and /bin, never from PATH.

A package maps back to its tool also when the distribution names it
differently (valkey for redis, moby-engine for docker, base-devel for
build-essential) or when the name holds the major version (postgresql-16,
nodejs22-bin, node@22). The version written is the major of the installed
version for tools with majors (node = "22"), else "latest", or "system"
when only that installs the same package (docker.io on Debian). It is
always one that installs that very package again on this machine, so
'valise check' finds it; a package no version installs again is listed as
not captured. "lts" is never written.

For a captured tool with a service, service = true is written when the
service is enabled (systemctl is-enabled; brew services info on macOS).
When systemd is not running, no service is captured.

Secrets are never captured: this version writes only [valise] and
[tools]. Shell, git, dotfiles and the other sections come in a later
version, with --redact.

Before writing, pack shows the tools with their version and the package
they come from, the tools left out with --exclude and the packages not
captured, then asks "Write <file>?". On a terminal the tools are shown as
a checklist, all checked: space toggles a tool, enter confirms and esc
cancels; an unchecked tool is left out as with --exclude. --no-tui asks
with plain text instead. Without a terminal it needs --yes.
The file is checked as 'valise check' does before it is written, then
written atomically with mode 0644. An existing file is only replaced
with --force; a symbolic link is never written through. --stdout (or
-f -) prints the file instead, with the review on stderr.

Exit status is 0 when the file was written or printed, or the
confirmation declined; 1 on any error, such as an unsupported machine,
an existing file without --force or packages that cannot be read.`,
		Example: `  valise pack
  valise pack --exclude docker,vscode -f dev.toml
  valise pack --stdout > valise.toml
  valise pack --yes --force         # in a script`,
		GroupID: groupCore,
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runPack(global.file, opts, deps, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().BoolVar(&opts.yes, "yes", false, "write the file without asking for confirmation")
	cmd.Flags().BoolVar(&opts.force, "force", false, "overwrite the file if it exists")
	cmd.Flags().BoolVar(&opts.stdout, "stdout", false, "print the file to stdout instead of writing it (same as -f -)")
	cmd.Flags().StringSliceVar(&opts.exclude, "exclude", nil, "tool ids to leave out (e.g. docker,vscode)")
	cmd.Flags().BoolVar(&opts.noTUI, "no-tui", false, "review with plain text instead of the interactive checklist")
	cmd.Flags().BoolVar(&opts.redact, "redact", false,
		"anonymize ports, IPs and firewall rules before sharing the file (not implemented yet)")
	return cmd
}

// runPack captures the tools and services of the machine of deps, shows
// them and writes them to path, or prints them to stdout.
func runPack(path string, opts packOptions, deps dependencies, stdout, stderr io.Writer) error {
	// --redact anonymises sections this version does not capture yet.
	// Accepting it silently would let a script believe the file was
	// redacted, so it is refused until it exists.
	if opts.redact {
		return &failure{
			code: ExitError,
			err:  errors.New("pack --redact is not implemented yet; nothing was written"),
			hint: "this version of pack only writes [valise] and [tools], which hold nothing to redact",
		}
	}
	toStdout := opts.stdout || path == stdoutFile
	c, err := deps.catalog()
	if err != nil {
		return err
	}
	if err := checkExcludes(c, opts.exclude); err != nil {
		return err
	}
	p, err := detectSupported(deps.platform)
	if err != nil {
		return &failure{
			code: ExitError,
			err:  fmt.Errorf("cannot pack this machine: %w", err),
			hint: "valise supports Debian-based Linux with apt, Fedora with dnf, Arch-based Linux with pacman " +
				"and macOS with Homebrew",
		}
	}
	if !toStdout {
		if err := checkDestination(path, opts.force); err != nil {
			return err
		}
	}

	target := catalog.TargetOf(p)
	services := p.PackageManager.Name == platform.ManagerBrew || p.Systemd
	result, serviceErrs, err := packing.Capture(c, target, deps.packer(p), services, opts.exclude)
	if err != nil {
		return &failure{code: ExitError, err: fmt.Errorf("%w; nothing was written", err)}
	}
	out, errOut := &lineWriter{w: stdout}, &lineWriter{w: stderr}
	// With no tool captured there is nothing to check: the plain-text
	// question is asked, as without a terminal.
	if useChecklist(opts, toStdout, deps) && len(result.Tools) > 0 {
		printPackContext(out, errOut, p, result, serviceErrs, services)
		return reviewAndWrite(path, packedMachine{catalog: c, target: target, platform: p, result: result}, opts, deps, out, errOut)
	}
	data, err := encodePacked(c, target, p, result, deps.now)
	if err != nil {
		return err
	}

	review := out
	if toStdout {
		review = errOut
	}
	printPackReview(review, errOut, p, result, serviceErrs, services)
	if toStdout {
		if _, err := stdout.Write(data); err != nil {
			return fmt.Errorf("write output: %w", err)
		}
		return errors.Join(errOut.err)
	}
	return confirmAndWrite(path, data, len(result.Tools), opts, deps, out, errOut)
}

// packReviewer asks a person on a terminal which of the captured tools
// pack writes and whether to write the file. The labels and questions it
// is given are already escaped for the terminal.
type packReviewer interface {
	// SelectTools shows options as a checklist titled title, all checked,
	// and returns the ids of the options left checked. It returns
	// errReviewCancelled when the person cancels.
	SelectTools(title string, options []toolOption) ([]string, error)
	// Confirm asks question, no by default. It returns errReviewCancelled
	// when the person cancels.
	Confirm(question string) (bool, error)
}

// toolOption is a tool of the checklist: its id and the line shown.
type toolOption struct {
	ID    string
	Label string
}

// errReviewCancelled is returned by a packReviewer when the person
// cancels the review: nothing is written, and pack still exits 0.
var errReviewCancelled = errors.New("review cancelled")

// useChecklist reports whether pack reviews with the interactive
// checklist of deps.reviewer rather than with plain text: only on a
// terminal, and never with --yes, --stdout (or -f -) or --no-tui.
func useChecklist(opts packOptions, toStdout bool, deps dependencies) bool {
	return deps.reviewer != nil && !opts.yes && !toStdout && !opts.noTUI
}

// packedMachine is what pack captured from a machine, with what it needs
// to encode it.
type packedMachine struct {
	catalog  *catalog.Catalog
	target   catalog.Target
	platform platform.Platform
	result   packing.Result
}

// reviewAndWrite shows the tools of packed as a checklist, leaves out
// those unchecked as --exclude does, asks whether to write path and
// writes it. Cancelling either question writes nothing and is no error.
// The signals of the write start only after the questions end, so they
// never compete with the terminal handling of the reviewer.
func reviewAndWrite(path string, packed packedMachine, opts packOptions, deps dependencies, out, errOut *lineWriter) error {
	shown := termsafe.String(path)
	// Never ask about a review that could not be shown.
	if err := errors.Join(out.err, errOut.err); err != nil {
		return err
	}
	result := packed.result
	if len(result.Tools) > 0 {
		kept, err := deps.reviewer.SelectTools(
			fmt.Sprintf("Tools to write to %s", shown),
			checklistOptions(result.Tools))
		if errors.Is(err, errReviewCancelled) {
			out.printf("\nCancelled. Nothing was written.\n")
			return out.err
		}
		if err != nil {
			return err
		}
		var unchecked []string
		for _, t := range result.Tools {
			if !slices.Contains(kept, t.ID) {
				unchecked = append(unchecked, t.ID)
			}
		}
		result = result.Without(unchecked)
		if len(result.Tools) == 0 {
			out.printf("\nNo tools selected; nothing was written.\n")
			return out.err
		}
		printSelection(out, result.Tools, unchecked)
	}
	data, err := encodePacked(packed.catalog, packed.target, packed.platform, result, deps.now)
	if err != nil {
		return err
	}
	if err := out.err; err != nil {
		return err
	}
	ok, err := deps.reviewer.Confirm(fmt.Sprintf("Write %s?", shown))
	if err != nil && !errors.Is(err, errReviewCancelled) {
		return err
	}
	if !ok || err != nil {
		out.printf("Cancelled. Nothing was written.\n")
		return out.err
	}
	return writePacked(path, data, len(result.Tools), opts, deps, out, errOut)
}

// checklistOptions returns one option per tool, labelled with its id, the
// version written and the package it comes from, aligned, then why the
// major was not written and the other packages of the tool.
func checklistOptions(tools []packing.Tool) []toolOption {
	rows, idWidth, versionWidth := toolRows(tools, true)
	options := make([]toolOption, 0, len(rows))
	for _, r := range rows {
		label := fmt.Sprintf("%-*s  %-*s  (%s)%s", idWidth, r.id, versionWidth, r.version, r.from, r.notes)
		options = append(options, toolOption{ID: r.toolID, Label: label})
	}
	return options
}

// toolRow is a tool as the review shows it, every string escaped: names
// and versions come from the package manager.
type toolRow struct {
	// toolID is the id unescaped, to identify the tool.
	toolID string
	id     string
	// version is the version written, quoted when asked, with ", service"
	// when its service is captured.
	version string
	// from is the package and installed version the tool comes from.
	from string
	// notes is why the major was not written and the other packages of
	// the tool, each in parentheses after a space, or empty.
	notes string
}

// toolRows returns the rows of tools and the widths of their id and
// version columns, in characters.
func toolRows(tools []packing.Tool, quoteVersion bool) (rows []toolRow, idWidth, versionWidth int) {
	rows = make([]toolRow, 0, len(tools))
	for _, t := range tools {
		v := termsafe.Escape(t.Version)
		if quoteVersion {
			v = `"` + v + `"`
		}
		if t.Service {
			v += ", service"
		}
		from := termsafe.Escape(strings.TrimSpace(t.Package.Name + " " + t.Package.Version))
		if t.Package.Cask {
			from = "cask " + from
		}
		var notes string
		if t.VersionNote != "" {
			notes += " (" + termsafe.Escape(t.VersionNote) + ")"
		}
		if len(t.Others) > 0 {
			notes += " (also installed: " + termsafe.Escape(strings.Join(t.Others, ", ")) + ")"
		}
		r := toolRow{toolID: t.ID, id: termsafe.Escape(t.ID), version: v, from: from, notes: notes}
		idWidth = max(idWidth, utf8.RuneCountInString(r.id))
		versionWidth = max(versionWidth, utf8.RuneCountInString(r.version))
		rows = append(rows, r)
	}
	return rows, idWidth, versionWidth
}

// printSelection writes what the checklist left: the tools to write and
// those unchecked, which the checklist no longer shows once it ends.
func printSelection(out *lineWriter, tools []packing.Tool, unchecked []string) {
	printPackedTools(out, tools)
	if len(unchecked) > 0 {
		out.printf("\nExcluded (unchecked): %s\n", termsafe.Escape(strings.Join(unchecked, ", ")))
	}
}

// confirmAndWrite asks whether to write data to path, unless opts.yes,
// and writes it.
func confirmAndWrite(path string, data []byte, tools int, opts packOptions, deps dependencies, out, errOut *lineWriter) error {
	shown := termsafe.String(path)
	if !opts.yes && !deps.interactive() {
		return &failure{
			code: ExitError,
			err:  errors.New("cannot ask for confirmation: standard input is not a terminal; nothing was written"),
			hint: "pass --yes to write the file without asking, or --stdout to print it",
		}
	}
	// Never write a file whose review could not be shown.
	if err := errors.Join(out.err, errOut.err); err != nil {
		return err
	}
	if !opts.yes {
		ok, err := confirmLine(out, deps, fmt.Sprintf("Write %s?", shown))
		if err != nil {
			return err
		}
		if !ok {
			out.printf("Cancelled. Nothing was written.\n")
			return out.err
		}
	}
	return writePacked(path, data, tools, opts, deps, out, errOut)
}

// writePacked writes data, the file of tools tools, to path and says so.
func writePacked(path string, data []byte, tools int, opts packOptions, deps dependencies, out, errOut *lineWriter) error {
	shown := termsafe.String(path)
	if err := writeManifestFile(path, data, opts.force, deps.signals); err != nil {
		return err
	}
	out.printf("\nWrote %s with %s. Review it before sharing; 'valise check -f %s' compares a machine with it.\n",
		shown, plural(tools, "tool"), shown)
	return errors.Join(errOut.err, out.err)
}

// checkExcludes rejects --exclude ids that are not catalog tools, with
// the closest id as suggestion.
func checkExcludes(c *catalog.Catalog, exclude []string) error {
	for _, id := range exclude {
		if err := c.CheckRequest(id, catalog.Request{}); err != nil {
			return &failure{
				code: ExitError,
				err:  fmt.Errorf("--exclude: %w", err),
				hint: "run 'valise search' to list the tool ids",
			}
		}
	}
	return nil
}

// encodePacked returns the valise.toml content of result, with a header
// naming valise, the date and the machine, after checking it as check
// would on this machine: a file pack writes must load without errors.
func encodePacked(c *catalog.Catalog, target catalog.Target, p platform.Platform, result packing.Result, now func() time.Time) ([]byte, error) {
	if now == nil {
		now = time.Now
	}
	header := []string{
		fmt.Sprintf("Generated by valise pack %s on %s from %s.",
			version.Version, now().Format(time.DateOnly), termsafe.Escape(machineName(p))),
		"Review it before sharing: it lists the tools installed on that machine.",
	}
	data, err := tomlfile.Encode(result.Manifest(), header)
	if err != nil {
		return nil, fmt.Errorf("internal error: %w; nothing was written", err)
	}
	checker := catalogcheck.Checker{Catalog: c, Target: &target}
	if _, diags := tomlfile.Decode("valise.toml", data, checker.Check); diags.HasErrors() {
		return nil, fmt.Errorf("internal error: the file pack generated is invalid (%s); nothing was written", diags[0])
	}
	return data, nil
}

// printPackReview writes what pack captured to review, and the warnings
// about services to errOut. Every string is escaped: names and versions
// come from the package manager.
func printPackReview(review, errOut *lineWriter, p platform.Platform, r packing.Result, serviceErrs map[string]error, services bool) {
	printPackSummary(review, errOut, p, r, serviceErrs, services, true)
}

// printPackContext is printPackReview without the list of tools, which
// the checklist shows: the machine, the tools left out, the packages not
// captured and the notes and warnings stay visible above it.
func printPackContext(review, errOut *lineWriter, p platform.Platform, r packing.Result, serviceErrs map[string]error, services bool) {
	printPackSummary(review, errOut, p, r, serviceErrs, services, false)
}

// printPackSummary writes what pack captured, with the list of tools when
// listTools is true.
func printPackSummary(review, errOut *lineWriter, p platform.Platform, r packing.Result, serviceErrs map[string]error, services, listTools bool) {
	review.printf("Pack for %s\n", termsafe.Escape(machineSummary(p)))
	switch {
	case len(r.Tools) == 0:
		review.printf("\nNo tools captured: no package installed explicitly is in the catalog.\n")
	case listTools:
		printPackedTools(review, r.Tools)
	}
	if len(r.Excluded) > 0 {
		review.printf("\nExcluded (--exclude): %s\n", termsafe.Escape(strings.Join(r.Excluded, ", ")))
	}
	var unwritable []packing.Uncaptured
	for _, u := range r.Uncaptured {
		if u.ToolID != "" {
			unwritable = append(unwritable, u)
		}
	}
	if len(unwritable) > 0 {
		review.printf("\nNot captured, no version installs them again on this machine:\n")
		for _, u := range unwritable {
			review.printf("  %s (%s): %s\n", termsafe.Escape(u.Package.Name), termsafe.Escape(u.ToolID), termsafe.Escape(u.Reason))
		}
	}
	if notInCatalog := r.NotInCatalog(); len(notInCatalog) > 0 {
		review.printf("\nNot captured, not in the catalog (%s installed explicitly):\n", plural(len(notInCatalog), "package"))
		printNameList(review, notInCatalog)
	}
	if !services {
		review.printf("\nsystemd is not running, so no service is captured.\n")
	}
	for _, t := range r.Tools {
		if err, ok := serviceErrs[t.ID]; ok {
			errOut.printf("warning: %s: could not read the state of %s, so its service is not captured: %s\n",
				termsafe.Escape(catalogcheck.ServicePath(t.ID)), termsafe.Escape(t.ServiceName), termsafe.Escape(err.Error()))
		}
	}
}

// printPackedTools writes one line per tool: its id, the version written
// and the package it comes from, aligned, with why the major was not
// written for a tool with majors and the other packages of the tool.
func printPackedTools(review *lineWriter, tools []packing.Tool) {
	rows, idWidth, versionWidth := toolRows(tools, false)
	review.printf("\nTools (from the packages installed explicitly):\n")
	for _, r := range rows {
		review.printf("  %-*s  %-*s  from %s%s\n", idWidth, r.id, versionWidth, r.version, r.from, r.notes)
	}
}

// printNameList writes the names of pkgs, comma-separated and wrapped,
// at most maxNotCaptured of them, then how many more there are.
func printNameList(review *lineWriter, pkgs []packing.Package) {
	const width = 76
	line := " "
	for i, p := range pkgs {
		if i == maxNotCaptured {
			break
		}
		name := termsafe.Escape(p.Name)
		if i < len(pkgs)-1 {
			name += ","
		}
		if utf8.RuneCountInString(line)+1+utf8.RuneCountInString(name) > width && line != " " {
			review.printf("%s\n", line)
			line = " "
		}
		line += " " + name
	}
	if line != " " {
		review.printf("%s\n", strings.TrimSuffix(line, ","))
	}
	if more := len(pkgs) - maxNotCaptured; more > 0 {
		review.printf("  ... and %d more\n", more)
	}
}

// confirmLine asks question on out and reads the answer from the stdin of
// deps. Only "y" or "yes", in any case, is a yes; anything else, end of
// input included, is a no.
func confirmLine(out *lineWriter, deps dependencies, question string) (bool, error) {
	out.printf("\n%s [y/N] ", question)
	if out.err != nil {
		return false, out.err
	}
	// Only what is typed after the question answers it.
	deps.flushInput()
	line, complete, err := readLine(deps.stdin)
	if err != nil {
		return false, fmt.Errorf("read the answer: %w", err)
	}
	if !complete {
		// End of input: end the prompt line.
		out.printf("\n")
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true, nil
	}
	return false, nil
}

// checkDestination reports why pack cannot write path: it is a symbolic
// link, which is never followed; it is not a regular file; or it exists
// and force is false.
func checkDestination(path string, force bool) error {
	shown := termsafe.String(path)
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return &failure{code: ExitError, err: fmt.Errorf("cannot write %s: %w", shown, err)}
	case info.Mode()&fs.ModeSymlink != 0:
		return &failure{code: ExitError, err: fmt.Errorf("%s is a symbolic link; pack never writes through one", shown),
			hint: "remove the link or pass another path with -f"}
	case !info.Mode().IsRegular():
		return &failure{code: ExitError, err: fmt.Errorf("%s exists and is not a regular file", shown)}
	case !force:
		return &failure{code: ExitError, err: fmt.Errorf("%s already exists; nothing was written", shown),
			hint: "pass --force to replace it, or another path with -f"}
	}
	return nil
}

// writeManifestFile writes data to path atomically: to a temporary file
// in the same directory, with mode manifestMode, flushed to disk, then put
// in place by publishFile. While it runs, SIGINT and SIGTERM are delivered
// to the channel of signals instead of ending the process, so that the
// temporary file is always removed: a signal received before the file is
// in place stops pack with nothing written, one received after it says
// the file was written. nil signals delivers none.
func writeManifestFile(path string, data []byte, force bool, signals func() (<-chan os.Signal, func())) (err error) {
	var caught <-chan os.Signal
	if signals != nil {
		ch, stop := signals()
		defer stop()
		caught = ch
	}
	shown := termsafe.String(path)
	tmp, err := os.CreateTemp(filepath.Dir(path), ".valise-pack-*.toml")
	if err != nil {
		return &failure{code: ExitError, err: fmt.Errorf("cannot write %s: %w", shown, err)}
	}
	tmpName := tmp.Name()
	defer func() {
		if err != nil {
			// Best effort: the temporary file is left behind only if it
			// cannot be removed either; err already says what failed. After
			// a successful link it is already gone.
			_ = os.Remove(tmpName)
		}
	}()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(manifestMode)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return &failure{code: ExitError, err: fmt.Errorf("cannot write %s: %w", shown, err)}
	}
	if sig := received(caught); sig != nil {
		return signalFailure(sig, "nothing was written")
	}
	if err = publishFile(tmpName, path, force, os.Link); err != nil {
		return err
	}
	if sig := received(caught); sig != nil {
		return signalFailure(sig, shown+" was written")
	}
	return nil
}

// publishFile puts the complete temporary file tmp in place at path.
//
// Without force it never replaces a file: link (os.Link) gives tmp the
// name path, which fails atomically when path exists, even as a symbolic
// link, which it does not follow; tmp is then removed. On file systems
// without hard links (link fails with EPERM, ENOTSUP or EXDEV, as on some
// FUSE, network or FAT file systems) it falls back to checking path again
// and renaming tmp over it, which leaves a short window in which a file
// created at path would be replaced.
//
// With force it checks that path is not a symbolic link or anything but
// a regular file, then renames tmp over it. Rename replaces a symbolic
// link created in between; it never writes through it.
func publishFile(tmp, path string, force bool, link func(oldname, newname string) error) error {
	shown := termsafe.String(path)
	if !force {
		err := link(tmp, path)
		switch {
		case err == nil:
			if err := os.Remove(tmp); err != nil {
				return &failure{code: ExitError,
					err: fmt.Errorf("%s was written, but the temporary file %s could not be removed: %w", shown, termsafe.String(tmp), err)}
			}
			return nil
		case errors.Is(err, fs.ErrExist):
			return &failure{code: ExitError, err: fmt.Errorf("%s already exists; nothing was written", shown),
				hint: "pass --force to replace it, or another path with -f"}
		case !linkUnsupported(err):
			return &failure{code: ExitError, err: fmt.Errorf("cannot write %s: %w", shown, err)}
		}
	}
	if err := checkDestination(path, force); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return &failure{code: ExitError, err: fmt.Errorf("cannot write %s: %w", shown, err)}
	}
	return nil
}

// linkUnsupported reports whether err is a hard link refused because the
// file system does not support them.
func linkUnsupported(err error) bool {
	return errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.ENOTSUP) ||
		errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.EXDEV)
}

// received returns the signal waiting on ch, or nil when there is none or
// ch is nil.
func received(ch <-chan os.Signal) os.Signal {
	select {
	case sig := <-ch:
		return sig
	default:
		return nil
	}
}

// signalFailure is the failure of a command stopped by sig: exit code
// ExitTerminated for SIGTERM, ExitInterrupted otherwise, and what was
// done.
func signalFailure(sig os.Signal, what string) error {
	code, name := ExitInterrupted, "SIGINT"
	if sig == syscall.SIGTERM {
		code, name = ExitTerminated, "SIGTERM"
	}
	return &failure{code: code, err: fmt.Errorf("interrupted by %s; %s", name, what)}
}
