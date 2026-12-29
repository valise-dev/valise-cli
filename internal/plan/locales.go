package plan

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/valise-dev/valise-cli/internal/dotfiles"
	"github.com/valise-dev/valise-cli/internal/locale"
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// The files the locales are planned from, and the ones unpack writes as
// root to generate them (Debian, Ubuntu, Arch Linux).
const (
	// LocaleGenPath lists the locales locale-gen generates.
	LocaleGenPath = "/etc/locale.gen"
	// SupportedPath lists the locales glibc supports (package locales on
	// Debian and Ubuntu, glibc on Arch Linux).
	SupportedPath = "/usr/share/i18n/SUPPORTED"
	// LocaleDefinitions holds the source of each locale, such as
	// /usr/share/i18n/locales/en_US, which locale-gen compiles.
	LocaleDefinitions = "/usr/share/i18n/locales"
	// LocaleGenTemp is where unpack writes the new /etc/locale.gen before
	// it renames it into place.
	LocaleGenTemp = LocaleGenPath + ".valise-new"
	// localeGenBackup starts the name of the copy of /etc/locale.gen made
	// before it is replaced, followed by the time of the plan.
	localeGenBackup = LocaleGenPath + ".valise-backup-"
	// localesPackage installs locale-gen and SUPPORTED with apt.
	localesPackage = "locales"
	// langpackPrefix starts the dnf package of the locales of a language,
	// such as glibc-langpack-en.
	langpackPrefix = "glibc-langpack-"
	// defaultLocaleGenMode is the mode of a new /etc/locale.gen.
	defaultLocaleGenMode fs.FileMode = 0o644
)

// LocaleMachine reads what planning the locales needs from the machine.
// platform.OSSystem implements it.
type LocaleMachine interface {
	// AvailableLocales returns the output of locale -a: the locales this
	// machine has, one per line.
	AvailableLocales() ([]byte, error)
	// LocaleCharmap returns the output of locale charmap run with n as
	// LC_ALL: the character set programs get when they set n, which is
	// the one of the C locale when this machine does not have n.
	LocaleCharmap(n locale.Name) ([]byte, error)
	// ReadFile returns the content of the file at path. A missing file is
	// an error wrapping fs.ErrNotExist.
	ReadFile(path string) ([]byte, error)
	// ReadDir returns the entries of the directory at path.
	ReadDir(path string) ([]fs.DirEntry, error)
	// Lstat describes the file at path without following a symbolic
	// link. A missing file is an error wrapping fs.ErrNotExist.
	Lstat(path string) (fs.FileInfo, error)
	// Ownership returns the user and group ids of the file described by
	// info; ok is false when they cannot be known.
	Ownership(info fs.FileInfo) (uid, gid uint32, ok bool)
}

// InstalledReader tells which packages are installed on this machine.
// machinecheck.Machine implements it.
type InstalledReader interface {
	// Installed returns the installed version of each of queries that is
	// installed; a package that is not installed is absent from the map.
	Installed(queries []Query) (map[Query]string, error)
}

// LocaleMethod is how a package manager's system gets a locale.
type LocaleMethod int

// Locale methods.
const (
	// LocaleGenMethod enables the locale in /etc/locale.gen and runs
	// locale-gen: apt (Debian, Ubuntu) and pacman (Arch Linux).
	LocaleGenMethod LocaleMethod = iota
	// LangpackMethod installs the glibc-langpack-<language> package that
	// holds it: dnf (Fedora).
	LangpackMethod
)

// Locale is a locale of [env_vars].
type Locale struct {
	// Name is the locale as written, such as en_US.UTF-8.
	Name locale.Name
	// Vars are the variables of [env_vars] set to it, sorted, such as
	// LANG.
	Vars []string
	// Available is true when this machine has it.
	Available bool
	// Keep is true when it is available and locale-gen would remove it: it
	// is enabled in /etc/locale.gen too.
	Keep bool
	// Lost, when not empty, says why it cannot be enabled there: it is
	// available and locale-gen removes it.
	Lost string
	// Entry is the line of /etc/locale.gen that enables it, such as
	// "en_US.UTF-8 UTF-8"; empty when it is read after the packages are
	// installed, with dnf, or when it is available and locale-gen does not
	// remove it.
	Entry string
	// Enabled is true when /etc/locale.gen already enables it: only
	// locale-gen is needed.
	Enabled bool
	// Package is the dnf package that holds it, such as glibc-langpack-en.
	Package string
}

// Path is where the problems about l point in the manifest: its first
// variable, such as "env_vars.LANG".
func (l Locale) Path() string { return "env_vars." + manifest.QuoteKey(l.Vars[0]) }

// Locales is the plan of the locales of [env_vars] that this machine
// does not have: unpack generates them, as root, after the packages.
type Locales struct {
	Method  LocaleMethod
	Missing []Locale
	// Others are the other locales of [env_vars] when locale-gen runs: the
	// ones this machine has (Available), of which it enables the ones to
	// Keep, and the ones left out because it does not support them.
	Others []Locale
	// Packages are installed with the packages of the plan: locales with
	// apt when it is not installed yet, the langpacks with dnf.
	Packages []string
	// Gen is the edit of /etc/locale.gen and locale-gen; nil with dnf.
	Gen *LocaleGen
}

// LocaleGen is how unpack generates the locales with locale-gen.
type LocaleGen struct {
	// Edit is true when /etc/locale.gen is written: a locale is not
	// enabled there, or it is read after the packages are installed.
	Edit bool
	// AfterInstall is true when the files are read after the packages are
	// installed (apt, package locales): which lines to enable, and whether
	// the locales are supported, is known only then.
	AfterInstall bool
	// Removed are the locales of this machine that the plan warned
	// locale-gen removes, as locale -a names them; Recheck warns only about
	// others.
	Removed []string
	// Ubuntu is true for Ubuntu and its derivatives, whose locale-gen
	// removes and generates other locales: see localeKeeper.
	Ubuntu bool
	// Backup is where /etc/locale.gen is copied before it is replaced.
	Backup string
	// Mode, UID and GID are those of /etc/locale.gen, kept when it is
	// replaced; 0644 and root for a new file.
	Mode     fs.FileMode
	UID, GID uint32
}

// HasSteps reports whether l has steps that run as root besides the
// packages.
func (l *Locales) HasSteps() bool { return l != nil && l.Gen != nil }

// packageNames returns the packages l adds to the install command.
func (l *Locales) packageNames() []string {
	if l == nil {
		return nil
	}
	return l.Packages
}

// Commands returns the steps of l, run as root after the packages, in
// order: when /etc/locale.gen is edited, its backup copy, the new file
// written beside it from standard input and renamed into place; then
// locale-gen.
func (l *Locales) Commands() []Command {
	if !l.HasSteps() {
		return nil
	}
	var cmds []Command
	if l.Gen.Edit {
		cmds = append(cmds,
			LocaleGenBackupCommand(l.Gen.Backup),
			LocaleGenWriteCommand(l.Gen.Mode, l.Gen.UID, l.Gen.GID),
			LocaleGenRenameCommand(),
		)
	}
	return append(cmds, LocaleGenerateCommand())
}

// LocaleGenBackupCommand copies /etc/locale.gen to backup, keeping its
// mode, owner and times.
func LocaleGenBackupCommand(backup string) Command {
	return Command{Sudo: true, Argv: []string{"cp", "-p", "--", LocaleGenPath, backup}}
}

// LocaleGenWriteCommand writes what it reads on standard input to
// LocaleGenTemp with mode, uid and gid, the ones of /etc/locale.gen.
func LocaleGenWriteCommand(mode fs.FileMode, uid, gid uint32) Command {
	return Command{Sudo: true, Argv: []string{
		"install", "-m", fmt.Sprintf("%04o", mode.Perm()), "-o", fmt.Sprint(uid), "-g", fmt.Sprint(gid),
		StdinPath, LocaleGenTemp,
	}}
}

// LocaleGenRenameCommand renames LocaleGenTemp to /etc/locale.gen, which
// replaces it in one step: readers see the old file or the new one.
func LocaleGenRenameCommand() Command {
	return Command{Sudo: true, Argv: []string{"mv", "-f", "-T", "--", LocaleGenTemp, LocaleGenPath}}
}

// LocaleGenerateCommand generates the locales /etc/locale.gen enables.
func LocaleGenerateCommand() Command {
	return Command{Sudo: true, Argv: []string{"locale-gen"}}
}

// AddLocales adds to pl the locales that the locale variables of vars
// ([env_vars] LANG, LC_ALL, LC_CTYPE...) name and that this machine,
// read with m, does not have, and returns the problems found. q, when not
// nil, checks that the package manager offers the packages they need;
// installed, when not nil, tells which langpacks dnf installed already;
// now names the backup of /etc/locale.gen. pl must be built (and
// verified) first: the install commands are made again with the packages
// of the locales.
//
// The built-in locales (C, C.UTF-8, POSIX) need nothing. Every problem is
// a warning at the variable, and the locale is left out: a value that is
// not a locale name in the strict form, a locale this machine does not
// support (SUPPORTED, or /etc/locale.gen without it, does not list it, or
// its definition is missing; dnf offers no langpack for it, or the one
// installed does not have it), macOS, where valise does not generate
// locales, and a machine whose locales cannot be listed. A package that
// could not be checked is a warning too, but stays in the plan. dnf does
// not tell which locales a langpack has: see Locales.Unavailable.
//
// locale-gen (apt, pacman) removes the locales /etc/locale.gen does not
// enable, on distro as localeKeeper says. When it runs, the locales of
// vars it would remove are enabled too, and one warning names the others,
// which are left as they are.
func AddLocales(pl Plan, vars map[string]string, distro platform.Distro, m LocaleMachine, q Querier, installed InstalledReader, now time.Time) (Plan, manifest.Issues) {
	missing, available, issues := splitLocales(vars, m)
	if len(missing) == 0 {
		return pl, issues
	}
	warn := func(p, format string, args ...any) {
		issues = append(issues, manifest.Issue{Severity: manifest.Warning, Path: p, Message: fmt.Sprintf(format, args...)})
	}
	var (
		locales  *Locales
		problems manifest.Issues
	)
	switch pl.Target.Manager {
	case platform.ManagerAPT, platform.ManagerPacman:
		locales, problems = planLocaleGen(missing, available, pl.Target.Manager, distro.IsUbuntuBased(), now)
	case platform.ManagerDNF:
		locales, problems = planLangpacks(missing, installed)
	default:
		for _, l := range missing {
			warn(l.Path(), "the locale %s is not available on this machine; valise does not generate locales on %s",
				l.Name, pl.Target.OS)
		}
	}
	issues = append(issues, problems...)
	if locales != nil && q != nil {
		locales, problems = locales.withOffered(pl.Target.Manager, q)
		issues = append(issues, problems...)
	}
	if locales != nil && locales.Gen != nil && len(locales.Gen.Removed) > 0 {
		issues = append(issues, removedIssue(locales.Gen.Removed))
	}
	pl.Locales = locales
	pl.Install = pl.installCommands(pl.Packages)
	return pl, issues
}

// MissingLocales returns the locales that the locale variables of vars
// (LANG, LC_ALL, LC_CTYPE...) name and that this machine, read with m
// (see availableLocales), does not have, sorted by name, with a warning
// for each value that is not a locale name in the strict form, and one
// when the locales cannot be listed. The built-in locales (C, C.UTF-8,
// POSIX) are never missing.
func MissingLocales(vars map[string]string, m LocaleMachine) ([]Locale, manifest.Issues) {
	missing, _, issues := splitLocales(vars, m)
	return missing, issues
}

// splitLocales returns the locales of MissingLocales, with its warnings,
// and the locales of the machine, with the ones of vars in wanted.
func splitLocales(vars map[string]string, m LocaleMachine) (missing []Locale, available availableLocales, issues manifest.Issues) {
	wanted, issues := localeVars(vars)
	if len(wanted) == 0 {
		return nil, availableLocales{}, issues
	}
	available, err := readAvailable(m)
	if err != nil {
		return nil, availableLocales{}, append(issues, manifest.Issue{
			Severity: manifest.Warning, Path: "env_vars",
			Message: fmt.Sprintf("%s, so they are not checked or generated", err),
		})
	}
	missing, available.wanted = available.split(wanted)
	return missing, available, issues
}

// availableLocales tells which locales a machine has.
type availableLocales struct {
	machine LocaleMachine
	// names are the locales locale -a lists, as it writes them, and listed
	// the same as a set.
	names  []string
	listed locale.Set
	// wanted are the locales of [env_vars] the machine has.
	wanted []Locale
}

// readAvailable lists the locales of m.
func readAvailable(m LocaleMachine) (availableLocales, error) {
	out, err := m.AvailableLocales()
	if err != nil {
		return availableLocales{}, fmt.Errorf("cannot list the locales of this machine with locale -a: %w", err)
	}
	return availableLocales{machine: m, names: locale.ListNames(out), listed: locale.ParseList(out)}, nil
}

// has reports whether the machine has the locale n: locale -a lists it,
// or programs that set it get its codeset. locale -a may list a locale
// only without its codeset, although both names work: the langpacks of
// Fedora hold vi_VN, which is vi_VN.UTF-8. When the codeset cannot be
// read, n is not available.
func (a availableLocales) has(n locale.Name) bool {
	if a.listed.Has(n) {
		return true
	}
	if n.Codeset == "" {
		return false
	}
	out, err := a.machine.LocaleCharmap(n)
	return err == nil && locale.CharmapMatches(out, n)
}

// split returns the locales of wanted the machine does not have and the
// ones it has, with Available set as it is now.
func (a availableLocales) split(wanted []Locale) (missing, have []Locale) {
	for _, l := range wanted {
		if l.Available = a.has(l.Name); l.Available {
			have = append(have, l)
		} else {
			missing = append(missing, l)
		}
	}
	return missing, have
}

// missing returns the locales of wanted the machine does not have.
func (a availableLocales) missing(wanted []Locale) []Locale {
	missing, _ := a.split(wanted)
	return missing
}

// localeVars returns the locales the locale variables of vars name, one
// per locale, sorted by name, with the warnings about values that are not
// locale names.
func localeVars(vars map[string]string) ([]Locale, manifest.Issues) {
	var (
		issues manifest.Issues
		byKey  = map[string]*Locale{}
	)
	for _, name := range slices.Sorted(maps.Keys(vars)) {
		v := vars[name]
		if !locale.IsVariable(name) || v == "" || locale.IsBuiltin(v) {
			continue
		}
		n, ok := locale.Parse(v)
		if !ok {
			issues = append(issues, manifest.Issue{
				Severity: manifest.Warning, Path: "env_vars." + manifest.QuoteKey(name),
				Message: fmt.Sprintf("%q is not checked or generated: it is not a locale name such as en_US.UTF-8 "+
					"(language[_TERRITORY][.codeset][@modifier])", v),
			})
			continue
		}
		if l, ok := byKey[n.Key()]; ok {
			l.Vars = append(l.Vars, name)
			continue
		}
		byKey[n.Key()] = &Locale{Name: n, Vars: []string{name}}
	}
	out := make([]Locale, 0, len(byKey))
	for _, k := range slices.Sorted(maps.Keys(byKey)) {
		out = append(out, *byKey[k])
	}
	return out, issues
}

// planLangpacks plans the langpacks of missing with dnf. A langpack that
// installed says is installed already does not have the locale, which is
// left out with a warning: installing it again would change nothing. When
// installed fails, the langpacks stay in the plan, with a warning.
func planLangpacks(missing []Locale, installed InstalledReader) (*Locales, manifest.Issues) {
	planned := slices.Clone(missing)
	var queries []Query
	for i := range planned {
		planned[i].Package = langpackPrefix + strings.ToLower(planned[i].Name.Language)
		queries = append(queries, Query{Name: planned[i].Package})
	}
	slices.SortFunc(queries, compareQueries)
	queries = slices.Compact(queries)
	var (
		issues manifest.Issues
		have   map[Query]string
	)
	if installed != nil {
		var err error
		if have, err = installed.Installed(queries); err != nil {
			have = nil
			for _, m := range planned {
				issues = append(issues, manifest.Issue{
					Severity: manifest.Warning, Path: m.Path(),
					Message: fmt.Sprintf("could not check whether the package %s is installed: %v", m.Package, err),
				})
			}
		}
	}
	l := &Locales{Method: LangpackMethod}
	for _, m := range planned {
		if _, ok := have[Query{Name: m.Package}]; ok {
			issues = append(issues, m.notInLangpack())
			continue
		}
		l.Missing = append(l.Missing, m)
	}
	for _, q := range queries {
		if _, ok := have[q]; !ok {
			l.Packages = append(l.Packages, q.Name)
		}
	}
	if len(l.Missing) == 0 {
		return nil, issues
	}
	return l, issues
}

// notInLangpack is the warning about l when its langpack is installed and
// this machine still does not have it.
func (l Locale) notInLangpack() manifest.Issue {
	return manifest.Issue{
		Severity: manifest.Warning, Path: l.Path(),
		Message: fmt.Sprintf("the locale %s is not supported: %s is installed and does not have it", l.Name, l.Package),
	}
}

// Unavailable reads the locales of this machine again, with m, after the
// packages of l are installed, and returns a warning for each locale of l
// that their langpacks do not have: the plan knows only that dnf offers
// the langpack of the language. When the locales cannot be listed, it
// returns one warning that says so. It returns nothing for LocaleGenMethod,
// whose unsupported locales Recheck returns, nor for a nil l.
func (l *Locales) Unavailable(m LocaleMachine) manifest.Issues {
	if l == nil || l.Method != LangpackMethod {
		return nil
	}
	available, err := readAvailable(m)
	if err != nil {
		return manifest.Issues{{
			Severity: manifest.Warning, Path: "env_vars",
			Message: fmt.Sprintf("%s, so the locales installed are not checked", err),
		}}
	}
	var issues manifest.Issues
	for _, missing := range available.missing(l.Missing) {
		issues = append(issues, missing.notInLangpack())
	}
	return issues
}

// withOffered returns l without the packages the package manager does
// not offer, through q, and without the locales that need them, with a
// warning for each. When q fails, l is returned unchecked, with a warning
// for each locale that needs a package. When the apt package lists are
// empty, the warnings say how to download them.
func (l *Locales) withOffered(manager platform.ManagerName, q Querier) (*Locales, manifest.Issues) {
	if len(l.Packages) == 0 {
		return l, nil
	}
	queries := make([]Query, 0, len(l.Packages))
	for _, p := range l.Packages {
		queries = append(queries, Query{Name: p})
	}
	hint := ""
	if manager == platform.ManagerAPT && indexEmpty(q) {
		hint = "; " + emptyAPTListsHint
	}
	var issues manifest.Issues
	offered, err := q.Available(queries)
	if err != nil {
		for _, m := range l.Missing {
			issues = append(issues, manifest.Issue{
				Severity: manifest.Warning, Path: m.Path(),
				Message: fmt.Sprintf("could not check the package %s, which the locale %s needs, with %s: %v%s",
					l.packageOf(m), m.Name, QueryTool(manager), err, hint),
			})
		}
		return l, issues
	}
	out := *l
	out.Packages, out.Missing = nil, nil
	for _, p := range l.Packages {
		if len(offered[Query{Name: p}]) > 0 {
			out.Packages = append(out.Packages, p)
		}
	}
	for _, m := range l.Missing {
		need := l.packageOf(m)
		if slices.Contains(out.Packages, need) {
			out.Missing = append(out.Missing, m)
			continue
		}
		issues = append(issues, manifest.Issue{
			Severity: manifest.Warning, Path: m.Path(),
			Message: fmt.Sprintf("the locale %s is not generated: %s does not offer the package %s%s",
				m.Name, QueryTool(manager), need, hint),
		})
	}
	if len(out.Missing) == 0 {
		return nil, issues
	}
	return &out, issues
}

// packageOf returns the package of l.Packages the locale m needs: its
// langpack with dnf, locales with apt.
func (l *Locales) packageOf(m Locale) string {
	if l.Method == LangpackMethod {
		return m.Package
	}
	return localesPackage
}

// genFiles are the files the locales are generated from, as read.
type genFiles struct {
	// supported is SUPPORTED; haveSupported is false when it does not
	// exist.
	supported     []byte
	haveSupported bool
	// gen is /etc/locale.gen; info is nil when it does not exist.
	gen  []byte
	info fs.FileInfo
}

// specialModes are the setuid, setgid and sticky bits of a file.
const specialModes = fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky

// errNotEdited is wrapped by the errors of readGenFiles about an
// /etc/locale.gen valise does not replace: a new file would not be the
// same kind of file.
var errNotEdited = errors.New("so valise does not edit it")

// readGenFiles reads SUPPORTED and /etc/locale.gen with m. The error wraps
// errNotEdited when /etc/locale.gen is not a regular file or has the
// setuid, setgid or sticky bit.
func readGenFiles(m LocaleMachine) (genFiles, error) {
	var f genFiles
	data, err := m.ReadFile(SupportedPath)
	switch {
	case err == nil:
		f.supported, f.haveSupported = data, true
	case !errors.Is(err, fs.ErrNotExist):
		return f, fmt.Errorf("cannot read %s: %w", SupportedPath, err)
	}
	info, err := m.Lstat(LocaleGenPath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return f, nil
	case err != nil:
		return f, fmt.Errorf("cannot read %s: %w", LocaleGenPath, err)
	case !info.Mode().IsRegular():
		return f, fmt.Errorf("%s is not a regular file, %w", LocaleGenPath, errNotEdited)
	case info.Mode()&specialModes != 0:
		return f, fmt.Errorf("%s has the setuid, setgid or sticky bit, %w", LocaleGenPath, errNotEdited)
	}
	if f.gen, err = m.ReadFile(LocaleGenPath); err != nil {
		return f, fmt.Errorf("cannot read %s: %w", LocaleGenPath, err)
	}
	f.info = info
	return f, nil
}

// entryOf returns the line of /etc/locale.gen that enables n, from
// SUPPORTED when it exists, else from a commented line of
// /etc/locale.gen; why says why n is not supported when it is not.
func (f genFiles) entryOf(n locale.Name, m LocaleMachine) (entry *locale.Entry, why string) {
	if f.haveSupported {
		e, ok := locale.Supported(f.supported, n)
		if !ok {
			return nil, SupportedPath + " does not list it"
		}
		entry = &e
	} else if locale.GenStatus(f.gen, n) == locale.GenAbsent {
		return nil, "neither " + SupportedPath + " nor " + LocaleGenPath + " lists it"
	}
	definition := path.Join(LocaleDefinitions, n.Base())
	if _, err := m.Lstat(definition); err != nil {
		return nil, "its definition " + definition + " is missing"
	}
	return entry, ""
}

// notGenerated is the warning that l is not generated because of why.
func (l Locale) notGenerated(why string) manifest.Issue {
	return manifest.Issue{
		Severity: manifest.Warning, Path: l.Path(),
		Message: fmt.Sprintf("the locale %s is not generated: %s", l.Name, why),
	}
}

// notSupported is the warning that this machine does not support l
// because of why.
func (l Locale) notSupported(why string) manifest.Issue {
	return l.notGenerated("this machine does not support it (" + why + ")")
}

// planLocaleGen plans missing with /etc/locale.gen and locale-gen, and
// what locale-gen does to the locales of available. ubuntu is
// LocaleGen.Ubuntu.
func planLocaleGen(missing []Locale, available availableLocales, manager platform.ManagerName, ubuntu bool, now time.Time) (*Locales, manifest.Issues) {
	m := available.machine
	var issues manifest.Issues
	files, err := readGenFiles(m)
	if err != nil {
		for _, l := range missing {
			issues = append(issues, l.notGenerated(err.Error()))
		}
		return nil, issues
	}
	gen := &LocaleGen{Ubuntu: ubuntu, Backup: localeGenBackup + now.Format(dotfiles.StampLayout), Mode: defaultLocaleGenMode}
	if files.info != nil {
		gen.Mode = files.info.Mode().Perm()
		uid, gid, ok := m.Ownership(files.info)
		if !ok {
			for _, l := range missing {
				issues = append(issues, l.notGenerated("cannot tell the owner of "+LocaleGenPath))
			}
			return nil, issues
		}
		gen.UID, gen.GID = uid, gid
	}
	out := &Locales{Method: LocaleGenMethod, Gen: gen}
	keeper := readKeeper(m, available, ubuntu)
	if manager == platform.ManagerAPT && !files.haveSupported {
		// The package locales installs locale-gen, SUPPORTED and the
		// definitions, and writes /etc/locale.gen: they are read after it.
		gen.Edit, gen.AfterInstall = true, true
		out.Packages = []string{localesPackage}
		out.Missing = missing
		// Which locales it enables is not known either: none is taken as
		// enabled, and Recheck decides.
		out.Others = slices.Clone(available.wanted)
		for i, l := range out.Others {
			out.Others[i].Keep = !keeper.survives(keeper.aliases.Resolve(l.Name, available.listed), nil)
		}
		gen.Removed = keeper.removed(nil, available.wanted)
		return out, issues
	}
	content := files.gen
	for _, l := range missing {
		entry, why := files.entryOf(l.Name, m)
		if why == "" {
			content, _, err = locale.Enable(content, l.Name, entry)
			if err != nil {
				why = err.Error()
			}
		}
		if why != "" {
			issues = append(issues, l.notSupported(why))
			out.Others = append(out.Others, l)
			continue
		}
		l.Enabled = locale.GenStatus(files.gen, l.Name) == locale.GenEnabled
		if e, ok := locale.Candidate(files.gen, l.Name); ok {
			l.Entry = e.String()
		} else if entry != nil {
			l.Entry = entry.String()
		}
		out.Missing = append(out.Missing, l)
	}
	if len(out.Missing) == 0 {
		return nil, issues
	}
	kept, content := keeper.keepLocales(available.wanted, content, files)
	lost := lostLocales(kept)
	for _, l := range lost {
		issues = append(issues, l.lostIssue())
	}
	out.Others = append(out.Others, kept...)
	gen.Edit = !bytes.Equal(content, files.gen)
	gen.Removed = keeper.removed(content, lost)
	return out, issues
}

// LocaleEdit is what unpack does with /etc/locale.gen, decided by
// Recheck right before the steps of Locales.Gen run.
type LocaleEdit struct {
	// Content is the new /etc/locale.gen; nil when no line changes.
	Content []byte
	// Exists is true when /etc/locale.gen exists: it is copied to the
	// backup first.
	Exists bool
	// Write is the command that writes Content beside /etc/locale.gen,
	// with its mode and owner as they are now.
	Write Command
	// Generate is true when a locale still missing can be generated:
	// locale-gen runs.
	Generate bool
	// Wanted are the locales of [env_vars] when locale-gen runs, with
	// Available as it is right before: see NotGenerated.
	Wanted []Locale
	// AllAvailable is true when this machine has every locale of the plan
	// now, so nothing is left to do. When both it and Generate are false,
	// none of the locales still missing can be generated: each has a
	// warning that says why.
	AllAvailable bool
}

// NotGenerated reads the locales of this machine again, with m, after
// locale-gen ran, and returns a warning for each locale of [env_vars] it
// does not have, whether it was missing before or locale-gen removed it:
// locale-gen may end with status 0 when it cannot compile one, such as
// when the definition includes another that is not installed. When the
// locales cannot be listed, it returns one warning that says so.
func (e LocaleEdit) NotGenerated(m LocaleMachine) manifest.Issues {
	if len(e.Wanted) == 0 {
		return nil
	}
	available, err := readAvailable(m)
	if err != nil {
		return manifest.Issues{{
			Severity: manifest.Warning, Path: "env_vars",
			Message: fmt.Sprintf("%s, so the locales generated are not checked", err),
		}}
	}
	var issues manifest.Issues
	for _, l := range e.Wanted {
		switch {
		case available.has(l.Name):
		case l.Available:
			issues = append(issues, manifest.Issue{
				Severity: manifest.Warning, Path: l.Path(),
				Message: fmt.Sprintf("the locale %s was available, but locale-gen ran and this machine does not have it now (see its output)", l.Name),
			})
		default:
			issues = append(issues, l.notGenerated("locale-gen ran and this machine still does not have it (see its output)"))
		}
	}
	return issues
}

// ErrLocaleGenChanged is returned by Recheck when /etc/locale.gen must
// now be written but the plan did not write it.
var ErrLocaleGenChanged = errors.New(LocaleGenPath + " changed since the plan")

// Recheck reads again, with m, the locales of this machine,
// /etc/locale.gen and SUPPORTED, after the packages are installed and
// right before the steps of l.Gen run, and returns what to do now, with
// a warning for each locale this machine does not support (left out), or
// for each one missing when valise does not edit /etc/locale.gen (see
// readGenFiles). The locales of [env_vars] available now need nothing when
// none is missing; when locale-gen runs, the ones it would remove are
// enabled too, and there is a warning for the ones that cannot be and one
// for the other locales it removes, unless the plan gave it. A locale of
// [env_vars] enabled now that the plan did not show as enabled in
// /etc/locale.gen has a warning with its line.
func (l *Locales) Recheck(m LocaleMachine) (LocaleEdit, manifest.Issues, error) {
	var edit LocaleEdit
	if !l.HasSteps() {
		return edit, nil, nil
	}
	available, err := readAvailable(m)
	if err != nil {
		return edit, nil, err
	}
	missing, have := available.split(l.planned())
	if len(missing) == 0 {
		edit.AllAvailable = true
		return edit, nil, nil
	}
	var issues manifest.Issues
	files, err := readGenFiles(m)
	if errors.Is(err, errNotEdited) {
		for _, want := range missing {
			issues = append(issues, want.notGenerated(err.Error()))
		}
		return edit, issues, nil
	}
	if err != nil {
		return edit, nil, err
	}
	mode, uid, gid := defaultLocaleGenMode, uint32(0), uint32(0)
	if files.info != nil {
		edit.Exists = true
		mode = files.info.Mode().Perm()
		var ok bool
		if uid, gid, ok = m.Ownership(files.info); !ok {
			return edit, nil, fmt.Errorf("cannot tell the owner of %s", LocaleGenPath)
		}
	}
	content := files.gen
	for _, want := range missing {
		entry, why := files.entryOf(want.Name, m)
		if why != "" {
			issues = append(issues, want.notSupported(why))
			continue
		}
		var changed bool
		if content, changed, err = locale.Enable(content, want.Name, entry); err != nil {
			return edit, nil, err
		}
		if e, ok := locale.Candidate(content, want.Name); ok && changed && !l.announced(want.Name) {
			issues = append(issues, want.addedIssue(e.String()))
		}
		edit.Generate = true
	}
	if edit.Generate {
		var problems manifest.Issues
		content, problems = l.keepRest(available, have, content, files)
		issues = append(issues, problems...)
		missing, have = available.split(slices.Concat(l.Missing, l.Others))
		edit.Wanted = slices.Concat(missing, have)
	}
	if !bytes.Equal(content, files.gen) {
		if !l.Gen.Edit {
			return edit, nil, ErrLocaleGenChanged
		}
		edit.Content = content
		edit.Write = LocaleGenWriteCommand(mode, uid, gid)
	}
	return edit, issues, nil
}

// planned returns the locales of [env_vars] that l generates or that this
// machine had when it was planned: not the ones the plan warned that it
// does not support.
func (l *Locales) planned() []Locale {
	had := slices.DeleteFunc(slices.Clone(l.Others), func(o Locale) bool { return !o.Available })
	return slices.Concat(l.Missing, had)
}

// announced reports whether the plan said that n is enabled in
// /etc/locale.gen.
func (l *Locales) announced(n locale.Name) bool {
	return slices.ContainsFunc(l.Missing, func(o Locale) bool { return o.Name == n && !o.Enabled }) ||
		slices.ContainsFunc(l.Others, func(o Locale) bool { return o.Name == n && o.Keep })
}

// addedIssue is the warning that l is enabled in /etc/locale.gen with the
// line entry, which the plan did not show.
func (l Locale) addedIssue(entry string) manifest.Issue {
	return manifest.Issue{
		Severity: manifest.Warning, Path: l.Path(),
		Message: fmt.Sprintf("this machine changed since the plan, which did not show it: the locale %s is enabled in %s too (%q)",
			l.Name, LocaleGenPath, entry),
	}
}

// keepRest is the part of Recheck about the locales locale-gen removes:
// content is /etc/locale.gen with the missing locales enabled, and have the
// locales of [env_vars] available now. It returns content with the ones of
// have that locale-gen would remove enabled too, and the warnings that the
// plan did not give: the locales enabled that it did not show, and the
// ones locale-gen removes.
func (l *Locales) keepRest(available availableLocales, have []Locale, content []byte, files genFiles) ([]byte, manifest.Issues) {
	keeper := readKeeper(available.machine, available, l.Gen.Ubuntu)
	kept, content := keeper.keepLocales(have, content, files)
	lost := lostLocales(kept)
	var issues manifest.Issues
	for _, now := range kept {
		if now.Keep && !l.announced(now.Name) {
			issues = append(issues, now.addedIssue(now.Entry))
		}
	}
	for _, now := range lost {
		if !slices.ContainsFunc(lostLocales(l.Others), func(o Locale) bool { return o.Name == now.Name }) {
			issues = append(issues, now.lostIssue())
		}
	}
	removed := slices.DeleteFunc(keeper.removed(content, lost), func(name string) bool {
		return slices.Contains(l.Gen.Removed, name)
	})
	if len(removed) > 0 {
		issues = append(issues, removedIssue(removed))
	}
	return content, issues
}
