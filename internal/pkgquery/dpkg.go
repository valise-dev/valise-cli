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
	records, err := parseDpkgRecords(out, 3)
	if err != nil {
		return nil, err
	}
	result := make(map[string]string, len(records))
	for name, fields := range records {
		result[name] = fields[2]
	}
	return result, nil
}

// dpkgRecordFormat is dpkgFormat with, after the version, the priority
// (such as "required" or "optional") and the section (such as "libs" or
// "contrib/libs") of each package.
const dpkgRecordFormat = "${Package}\t${Status}\t${Version}\t${Priority}\t${Section}\n"

// parseDpkgRecords returns the fields of each installed package of the
// output of dpkg-query with a format of n tab-separated fields whose first
// three are those of dpkgFormat. A package listed once per architecture is
// installed when one of its lines says so; the first such line is kept. A
// line without n fields, or with a status that is not three words, makes
// the output unexpected.
func parseDpkgRecords(out string, n int) (map[string][]string, error) {
	result := map[string][]string{}
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\n")
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != n {
			return nil, fmt.Errorf("unexpected output from %s: %q", dpkgQuery, line)
		}
		name, status, version := fields[0], strings.Fields(fields[1]), fields[2]
		if name == "" || len(status) != 3 || strings.ContainsFunc(name, isSpaceOrControl) {
			return nil, fmt.Errorf("unexpected output from %s: %q", dpkgQuery, line)
		}
		if _, seen := result[name]; seen {
			continue
		}
		if status[1] == "ok" && status[2] == "installed" && version != "" {
			result[name] = fields
		}
	}
	return result, nil
}

// aptBase reports whether a package of the given dpkg priority and
// section belongs to the base system or is a shared library, rather than
// a choice of the user: priority required or important (Debian policy
// 2.5: what a working system needs), or section libs or oldlibs, with or
// without an archive area prefix such as "contrib/" (policy 2.4: libraries
// other packages depend on). Name patterns (lib*, *-common, *-data) are
// not used: they also match programs users choose, such as nfs-common.
func aptBase(priority, section string) bool {
	switch priority {
	case "required", "important":
		return true
	}
	switch section[strings.LastIndexByte(section, '/')+1:] {
	case "libs", "oldlibs":
		return true
	}
	return false
}
