package pkgquery

import (
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"

	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// notInstalledMessages are what brew list prints to stderr, lowercased,
// for a formula or cask that is not installed, besides unknownNameMessages
// for a name brew does not know at all.
var notInstalledMessages = []string{
	"no such keg",
	"is not installed",
}

// Installed returns the installed version of each formula and cask of
// queries that is installed (machinecheck.Machine), with brew list
// --versions, which reads only the Cellar and the Caskroom. When several
// versions are installed, the last one brew lists is taken.
//
// Brew asks for all formulae in one run and all casks in another. brew
// list exits with an error when a name is not installed; then, and for a
// name missing from its answer (an alias, listed under its canonical
// name), it asks for that name alone. A name is not installed only when
// brew says so: it exits with an error printing nothing, or a message that
// the name is not installed or unknown. Any other failure fails the query.
func (b Brew) Installed(queries []plan.Query) (map[plan.Query]string, error) {
	result := map[plan.Query]string{}
	if len(queries) == 0 {
		return result, nil
	}
	if err := checkNames(queries); err != nil {
		return nil, err
	}
	for _, cask := range []bool{false, true} {
		var names []string
		for _, q := range queries {
			if q.Cask == cask {
				names = append(names, q.Name)
			}
		}
		slices.Sort(names)
		found, err := b.installed(cask, slices.Compact(names))
		if err != nil {
			return nil, err
		}
		for name, version := range found {
			result[plan.Query{Name: name, Cask: cask}] = version
		}
	}
	return result, nil
}

// installed returns the installed version of each of names that is
// installed, all formulae or all casks.
func (b Brew) installed(cask bool, names []string) (map[string]string, error) {
	found := map[string]string{}
	if len(names) == 0 {
		return found, nil
	}
	missing := names
	if len(names) > 1 {
		listed, err := b.list(cask, names)
		if err != nil {
			return nil, err
		}
		missing = nil
		for _, n := range names {
			if v, ok := listed[n]; ok {
				found[n] = v
			} else {
				missing = append(missing, n)
			}
		}
	}
	for _, n := range missing {
		listed, err := b.list(cask, []string{n})
		if err != nil {
			return nil, err
		}
		// brew answered for this one name, maybe under its canonical name
		// if n is an alias.
		switch len(listed) {
		case 0:
		case 1:
			for _, v := range listed {
				found[n] = v
			}
		default:
			return nil, fmt.Errorf("unexpected output from brew list: %d entries for %s", len(listed), n)
		}
	}
	return found, nil
}

// list runs brew list --versions for names, all formulae or all casks, and
// returns the version listed for each name in its answer. A failure that
// only says that names are not installed is no error: the answer lists the
// installed ones.
func (b Brew) list(cask bool, names []string) (map[string]string, error) {
	kind := "--formula"
	if cask {
		kind = "--cask"
	}
	// brew list takes no "--" before names; names are never taken as
	// options because names starting with "-" are rejected.
	args := append([]string{"list", "--versions", kind}, names...)
	out, err := b.Runner.OutputWith(platform.CommandOptions{Env: brewEnv, Timeout: brewTimeout}, b.Path, args...)
	if err != nil && !isNotInstalled(err) {
		return nil, describe(err)
	}
	return parseBrewList(string(out))
}

// isNotInstalled reports whether err is brew list failing only because
// names are not installed: it printed nothing to stderr, or only lines
// saying that a name is not installed or unknown.
func isNotInstalled(err error) bool {
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		return false
	}
	known := append(slices.Clone(notInstalledMessages), unknownNameMessages...)
	for line := range strings.Lines(strings.ToLower(strings.TrimSpace(string(exitErr.Stderr)))) {
		if !slices.ContainsFunc(known, func(m string) bool { return strings.Contains(line, m) }) {
			return false
		}
	}
	return true
}

// parseBrewList parses the output of brew list --versions, one installed
// formula or cask per line: its name and its installed versions,
// separated by spaces, such as "node 22.11.0 26.1.0_1". The version is the
// last one listed.
func parseBrewList(out string) (map[string]string, error) {
	result := map[string]string{}
	for line := range strings.Lines(out) {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if len(fields) < 2 || strings.ContainsFunc(fields[0], isSpaceOrControl) {
			return nil, fmt.Errorf("unexpected output from brew list: %q", strings.TrimSpace(line))
		}
		result[fields[0]] = fields[len(fields)-1]
	}
	return result, nil
}
