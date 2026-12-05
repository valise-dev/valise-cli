package pkgquery

import (
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// globChars are the characters of shell-style patterns, which dpkg-query
// -W and systemctl match against names.
const globChars = `*?[]\`

// dpkgQuery is the dpkg program that reads the database of installed
// packages.
const dpkgQuery = "dpkg-query"

// dpkgTimeout bounds one dpkg-query run; it reads a local file.
const dpkgTimeout = 10 * time.Second

// dpkgFormat prints one line per package: its name, its status (want,
// error flag and state, such as "install ok installed") and its version,
// separated by tabs. The tab and the newline are real characters: no shell
// or escape processing is involved.
const dpkgFormat = "${Package}\t${Status}\t${Version}\n"

// dpkgNotFound starts what dpkg-query -W prints to stderr, with LC_ALL=C,
// for a name that matches no package it knows.
const dpkgNotFound = "dpkg-query: no packages found matching "

// DPKG reads the installed apt packages with dpkg-query -W, which reads
// only the local dpkg database. dpkg-query comes from the system
// directories, never from PATH.
type DPKG struct {
	Runner SystemRunner
}

// Installed runs dpkg-query once for all queries and returns the version
// of each package that is installed: in state "installed", with no error
// flag, whether it is held or not. dpkg-query exits with an error when it
// knows none of a name, but still prints the others: those names are not
// installed. Any other failure fails the query.
func (d DPKG) Installed(queries []plan.Query) (map[plan.Query]string, error) {
	result := map[plan.Query]string{}
	if len(queries) == 0 {
		return result, nil
	}
	if err := checkNames(queries); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(queries))
	for _, q := range queries {
		// dpkg-query -W takes glob patterns: a name with a pattern
		// character would match other packages.
		if strings.ContainsAny(q.Name, globChars) {
			return nil, fmt.Errorf("invalid package name %q", q.Name)
		}
		names = append(names, q.Name)
	}
	slices.Sort(names)
	names = slices.Compact(names)
	path, err := d.Runner.LookRootProgram(dpkgQuery)
	if err != nil {
		return nil, fmt.Errorf("%s not found: %w", dpkgQuery, err)
	}
	// "--" ends the options: every following word is a package name.
	args := append([]string{"-W", "--showformat=" + dpkgFormat, "--"}, names...)
	out, err := d.Runner.OutputWith(platform.CommandOptions{Env: aptEnv, Timeout: dpkgTimeout}, path, args...)
	if err != nil && !onlyUnknownPackages(err) {
		return nil, describe(err)
	}
	installed, err := parseDpkg(string(out))
	if err != nil {
		return nil, err
	}
	for _, q := range queries {
		if v, ok := installed[q.Name]; ok {
			result[q] = v
		}
	}
	return result, nil
}

// onlyUnknownPackages reports whether err is dpkg-query exiting with an
// error only because it knows none of some of the names: every line of
// its stderr says so.
func onlyUnknownPackages(err error) bool {
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		return false
	}
	stderr := strings.TrimSpace(string(exitErr.Stderr))
	if stderr == "" {
		return false
	}
	for line := range strings.Lines(stderr) {
		if !strings.HasPrefix(strings.TrimSpace(line), dpkgNotFound) {
			return false
		}
	}
	return true
}

// parseDpkg returns the version of each installed package of the output
// of dpkg-query with dpkgFormat. A package listed once per architecture is
// installed when one of its lines says so. A line without three fields, or
// with a status that is not three words, makes the output unexpected.
func parseDpkg(out string) (map[string]string, error) {
	result := map[string]string{}
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\n")
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 3 {
			return nil, fmt.Errorf("unexpected output from %s: %q", dpkgQuery, line)
		}
		name, status, version := fields[0], strings.Fields(fields[1]), fields[2]
		if name == "" || len(status) != 3 || strings.ContainsFunc(name, isSpaceOrControl) {
			return nil, fmt.Errorf("unexpected output from %s: %q", dpkgQuery, line)
		}
		if status[1] == "ok" && status[2] == "installed" && version != "" {
			result[name] = version
		}
	}
	return result, nil
}
