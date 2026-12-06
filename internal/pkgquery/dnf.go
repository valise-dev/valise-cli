package pkgquery

import (
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/valise-dev/valise-cli/internal/evr"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// dnfCommand is the Fedora package manager; dnf5 on current releases.
const dnfCommand = "dnf"

// dnfTimeout bounds one dnf run: it loads the metadata of every repository
// from its cache, which takes a few seconds.
const dnfTimeout = 60 * time.Second

// dnfFormat prints one line per package: its name, architecture, version
// ([epoch:]version-release) and repository, separated by tabs. The tabs and
// the newline are real characters: dnf5 expands no escapes in --qf, and
// dnf4 adds a newline of its own, which only makes empty lines.
const dnfFormat = "%{name}\t%{arch}\t%{evr}\t%{repoid}\n"

// noarch is the RPM architecture of packages that run on any machine.
const noarch = "noarch"

// dnfNoCache is what dnf -C prints, lowercased, when it has no metadata
// cache for a repository.
const dnfNoCache = "cache-only enabled but no cache"

// DNF queries dnf for the versions it offers, with dnf -C repoquery: -C
// (--cacheonly) reads only the metadata cache, which root's dnf runs fill
// and every user can read, and never downloads metadata. --latest-limit=1
// keeps the newest version of each name and architecture, the one dnf
// install chooses. dnf comes from the system directories, never from PATH.
type DNF struct {
	Runner SystemRunner
	// Arch is the RPM architecture of the machine, such as "x86_64": only
	// its packages and noarch ones are kept, not the i686 ones that the
	// x86_64 repositories also list (multilib). Empty keeps every one.
	Arch string
}

var _ plan.Querier = DNF{}

// Available runs dnf once for all queries. Unknown packages are absent
// from the result.
func (d DNF) Available(queries []plan.Query) (map[plan.Query][]plan.Available, error) {
	if len(queries) == 0 {
		return map[plan.Query][]plan.Available{}, nil
	}
	names, err := plainNames(queries)
	if err != nil {
		return nil, err
	}
	path, err := d.Runner.LookRootProgram(dnfCommand)
	if err != nil {
		return nil, fmt.Errorf("%s not found: %w", dnfCommand, err)
	}
	// "--" ends the options: every following word is a package name.
	args := append([]string{"-C", "repoquery", "--latest-limit=1", "--qf=" + dnfFormat, "--"}, names...)
	out, err := d.Runner.OutputWith(platform.CommandOptions{Env: aptEnv, Timeout: dnfTimeout}, path, args...)
	if err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok &&
			strings.Contains(strings.ToLower(string(exitErr.Stderr)), dnfNoCache) {
			return nil, errors.New("dnf has no metadata cache to read; run 'sudo dnf makecache' first")
		}
		return nil, describe(err)
	}
	byName, err := d.parse(string(out))
	if err != nil {
		return nil, err
	}
	result := map[plan.Query][]plan.Available{}
	for _, q := range queries {
		if versions := byName[q.Name]; len(versions) > 0 {
			result[q] = versions
		}
	}
	return result, nil
}

// parse reads the output of dnf repoquery with dnfFormat, keeping the
// packages of d.Arch and noarch. Any line that does not have four fields,
// a plain name and a valid version makes the output unexpected.
func (d DNF) parse(out string) (map[string][]plan.Available, error) {
	result := map[string][]plan.Available{}
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\n")
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 4 || !plainField(fields[0]) || !plainField(fields[1]) || !evr.Valid(fields[2]) || !plainField(fields[3]) {
			return nil, fmt.Errorf("unexpected output from dnf repoquery: %q", line)
		}
		name, arch, version, repo := fields[0], fields[1], fields[2], fields[3]
		if d.Arch != "" && arch != d.Arch && arch != noarch {
			continue
		}
		result[name] = append(result[name], plan.Available{Version: version, Source: repo})
	}
	return result, nil
}

// rpmCommand reads the database of installed RPM packages.
const rpmCommand = "rpm"

// rpmTimeout bounds one rpm run; it reads a local database.
const rpmTimeout = 10 * time.Second

// rpmFormat prints one line per installed package: its name,
// architecture and version ([epoch:]version-release), separated by tabs.
const rpmFormat = "%{NAME}\t%{ARCH}\t%{EVR}\n"

// RPM reads the installed packages of dnf with rpm -q, which reads only
// the local RPM database. rpm comes from the system directories, never
// from PATH.
type RPM struct {
	Runner SystemRunner
	// Arch is the RPM architecture of the machine, such as "x86_64": when
	// a name is installed for several architectures (multilib), its
	// version or the noarch one is preferred to the others. Empty prefers
	// none.
	Arch string
}

// Installed runs rpm once for all queries and returns the version of each
// package that is installed. rpm prints "package <name> is not installed"
// on its standard output for the others and exits with an error; that is
// not a failure when every name not listed as installed was named in such
// a line. When a name is installed more than once, the last version listed
// for r.Arch or noarch is taken, else the last one listed for another
// architecture. Any other output fails the query.
func (r RPM) Installed(queries []plan.Query) (map[plan.Query]string, error) {
	result := map[plan.Query]string{}
	if len(queries) == 0 {
		return result, nil
	}
	names, err := plainNames(queries)
	if err != nil {
		return nil, err
	}
	path, err := r.Runner.LookRootProgram(rpmCommand)
	if err != nil {
		return nil, fmt.Errorf("%s not found: %w", rpmCommand, err)
	}
	// "--" ends the options: every following word is a package name.
	args := append([]string{"-q", "--qf", rpmFormat, "--"}, names...)
	out, runErr := r.Runner.OutputWith(platform.CommandOptions{Env: aptEnv, Timeout: rpmTimeout}, path, args...)
	exitErr, exited := errors.AsType[*exec.ExitError](runErr)
	if runErr != nil && (!exited || strings.TrimSpace(string(exitErr.Stderr)) != "") {
		return nil, describe(runErr)
	}
	installed, missing, err := r.parse(string(out), names)
	if err != nil {
		return nil, err
	}
	if runErr != nil && len(missing) == 0 {
		return nil, describe(runErr)
	}
	for _, n := range names {
		if _, ok := installed[n]; !ok && !missing[n] {
			return nil, fmt.Errorf("unexpected output from rpm: nothing about %s", n)
		}
	}
	for _, q := range queries {
		if v, ok := installed[q.Name]; ok {
			result[q] = v
		}
	}
	return result, nil
}

// parse reads the output of rpm -q with rpmFormat for names: the version
// of each installed one, preferring r.Arch and noarch, and those rpm says
// are not installed. A line of any other form, or about another name,
// makes it unexpected.
func (r RPM) parse(out string, names []string) (installed map[string]string, missing map[string]bool, err error) {
	installed, missing = map[string]string{}, map[string]bool{}
	otherArch := map[string]string{}
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\n")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if rest, ok := strings.CutPrefix(line, "package "); ok {
			if name, ok := strings.CutSuffix(rest, " is not installed"); ok && slices.Contains(names, name) {
				missing[name] = true
				continue
			}
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 3 || !slices.Contains(names, fields[0]) || !plainField(fields[1]) || !evr.Valid(fields[2]) {
			return nil, nil, fmt.Errorf("unexpected output from rpm: %q", line)
		}
		name, arch, version := fields[0], fields[1], fields[2]
		if r.Arch == "" || arch == r.Arch || arch == noarch {
			installed[name] = version
		} else {
			otherArch[name] = version
		}
	}
	for name, version := range otherArch {
		if _, ok := installed[name]; !ok {
			installed[name] = version
		}
	}
	return installed, missing, nil
}

// plainNames returns the names of queries, sorted and without duplicates,
// after checking that none could be taken as an option or a pattern: rpm
// and pacman match some arguments as patterns, and dnf takes globs, groups
// (a leading "@"), paths ("/") and package files (a name ending in ".rpm",
// in any case) besides names. Pacman names may hold "@" after their first
// character.
func plainNames(queries []plan.Query) ([]string, error) {
	if err := checkNames(queries); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(queries))
	for _, q := range queries {
		if strings.ContainsAny(q.Name, globChars+"/") || strings.HasPrefix(q.Name, "@") ||
			strings.HasSuffix(strings.ToLower(q.Name), ".rpm") {
			return nil, fmt.Errorf("invalid package name %q", q.Name)
		}
		names = append(names, q.Name)
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

// plainField reports whether s is a non-empty field without white space or
// control characters.
func plainField(s string) bool {
	return s != "" && !strings.ContainsFunc(s, isSpaceOrControl)
}
