package pkgquery

import (
	"errors"
	"fmt"
	"os/exec"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/valise-dev/valise-cli/internal/evr"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// pacmanCommand is the Arch Linux package manager.
const pacmanCommand = "pacman"

// pacmanTimeout bounds one pacman run; it reads local databases.
const pacmanTimeout = 30 * time.Second

// pacmanConfCommand prints the settings of pacman.conf, from the pacman
// package.
const pacmanConfCommand = "pacman-conf"

// pacmanConfTimeout bounds one pacman-conf run; it reads pacman.conf.
const pacmanConfTimeout = 10 * time.Second

// pacmanNotFound starts and ends what pacman prints to stderr, with
// LC_ALL=C, for a name it does not know: "error: package 'x' was not
// found".
const (
	pacmanNotFoundStart = "error: package '"
	pacmanNotFoundEnd   = "' was not found"
)

// pacmanNoDatabase starts and ends the warning pacman prints for a sync
// database that was never downloaded: "warning: database file for 'core'
// does not exist (use '-Sy' to download)".
const (
	pacmanNoDatabaseStart = "warning: database file for '"
	pacmanNoDatabaseEnd   = "' does not exist (use '-Sy' to download)"
)

// Pacman queries pacman: pacman -Si for the versions the sync databases
// offer (plan.Querier), with pacman-conf for the packages pacman.conf
// ignores, and pacman -Q for the installed ones (Installed). Both
// only read the local databases; valise never refreshes the sync
// databases (pacman -Sy), because installing after a refresh without a
// full upgrade is a partial upgrade, which Arch does not support. pacman
// comes from the system directories, never from PATH.
type Pacman struct {
	Runner SystemRunner
}

var _ plan.Querier = Pacman{}

// Available runs pacman -Si once for all queries and returns, for each
// name the sync databases know, the version of each repository that has
// it, in the order of pacman.conf: pacman -S installs the first one.
// Unknown names are absent from the result. Without sync databases it
// fails, with a hint to run a full upgrade first.
//
// A version is Blocked when pacman.conf ignores its package: its name
// matches an IgnorePkg pattern, or one of its groups an IgnoreGroup one.
// pacman -S --noconfirm would install it anyway. Only the packages asked
// for are checked, not the dependencies pacman would add.
func (p Pacman) Available(queries []plan.Query) (map[plan.Query][]plan.Available, error) {
	if len(queries) == 0 {
		return map[plan.Query][]plan.Available{}, nil
	}
	out, stderr, err := p.run(queries, "-Si")
	if err != nil {
		return nil, err
	}
	for _, line := range stderr {
		if isNoDatabase(line) {
			return nil, errors.New("pacman has no sync databases to read; run 'sudo pacman -Syu' first")
		}
	}
	records, err := parsePacmanInfo(out)
	if err != nil {
		return nil, err
	}
	result := map[plan.Query][]plan.Available{}
	if len(records) == 0 {
		return result, nil
	}
	ignored, err := p.ignored()
	if err != nil {
		return nil, err
	}
	for _, q := range queries {
		for _, r := range records {
			if r.name == q.Name {
				result[q] = append(result[q], plan.Available{Version: r.version, Source: r.repo, Blocked: ignored.why(r)})
			}
		}
	}
	return result, nil
}

// pacmanIgnores holds the IgnorePkg and IgnoreGroup patterns of
// pacman.conf.
type pacmanIgnores struct {
	packages, groups []string
}

// ignored reads the IgnorePkg and IgnoreGroup settings with pacman-conf,
// which resolves the Include files of pacman.conf.
func (p Pacman) ignored() (pacmanIgnores, error) {
	packages, err := p.confList("IgnorePkg")
	if err != nil {
		return pacmanIgnores{}, err
	}
	groups, err := p.confList("IgnoreGroup")
	if err != nil {
		return pacmanIgnores{}, err
	}
	return pacmanIgnores{packages: packages, groups: groups}, nil
}

// confList runs pacman-conf for one list directive, which prints one value
// per line, and nothing when the list is empty.
func (p Pacman) confList(directive string) ([]string, error) {
	program, err := p.Runner.LookRootProgram(pacmanConfCommand)
	if err != nil {
		return nil, fmt.Errorf("%s not found: %w", pacmanConfCommand, err)
	}
	out, err := p.Runner.OutputWith(platform.CommandOptions{Env: aptEnv, Timeout: pacmanConfTimeout}, program, directive)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", pacmanConfCommand, directive, describe(err))
	}
	var list []string
	for line := range strings.Lines(string(out)) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !plainField(line) {
			return nil, fmt.Errorf("unexpected output from %s %s: %q", pacmanConfCommand, directive, line)
		}
		list = append(list, line)
	}
	return list, nil
}

// why says why pacman.conf ignores the package of r, or "" when it does
// not.
func (ig pacmanIgnores) why(r pacmanRecord) string {
	if pattern, ok := matchAny(ig.packages, r.name); ok {
		return fmt.Sprintf("pacman.conf ignores it (IgnorePkg %s)", pattern)
	}
	for _, g := range r.groups {
		if pattern, ok := matchAny(ig.groups, g); ok {
			return fmt.Sprintf("pacman.conf ignores its group %s (IgnoreGroup %s)", g, pattern)
		}
	}
	return ""
}

// matchAny returns the first of patterns that matches name, as pacman does
// with fnmatch: "*", "?" and brackets are wildcards. A pattern that is not
// valid only matches itself.
func matchAny(patterns []string, name string) (string, bool) {
	for _, pattern := range patterns {
		if ok, err := path.Match(pattern, name); ok || (err != nil && pattern == name) {
			return pattern, true
		}
	}
	return "", false
}

// Installed runs pacman -Q once for all queries and returns the version of
// each package that is installed (machinecheck.Machine). pacman must answer
// for every name, with its version or with "was not found" on its standard
// error; a line about a name not asked for, or a name without an answer,
// fails the query.
func (p Pacman) Installed(queries []plan.Query) (map[plan.Query]string, error) {
	result := map[plan.Query]string{}
	if len(queries) == 0 {
		return result, nil
	}
	names, err := plainNames(queries)
	if err != nil {
		return nil, err
	}
	out, stderr, err := p.run(queries, "-Q")
	if err != nil {
		return nil, err
	}
	installed := map[string]string{}
	for line := range strings.Lines(out) {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if len(fields) != 2 || !slices.Contains(names, fields[0]) || !evr.Valid(fields[1]) {
			return nil, fmt.Errorf("unexpected output from pacman -Q: %q", strings.TrimSpace(line))
		}
		installed[fields[0]] = fields[1]
	}
	missing := map[string]bool{}
	for _, line := range stderr {
		if name, ok := notFoundName(line); ok {
			if !slices.Contains(names, name) {
				return nil, fmt.Errorf("unexpected output from pacman -Q: %q", line)
			}
			missing[name] = true
		}
	}
	for _, n := range names {
		if _, ok := installed[n]; !ok && !missing[n] {
			return nil, fmt.Errorf("unexpected output from pacman -Q: nothing about %s", n)
		}
	}
	for _, q := range queries {
		if v, ok := installed[q.Name]; ok {
			result[q] = v
		}
	}
	return result, nil
}

// run runs pacman with the operation op ("-Si" or "-Q") for the names of
// queries and returns its standard output and the lines of its standard
// error. pacman exits with an error when it does not know a name, but
// still answers for the others: that is no error when every line of its
// standard error says a name was not found, or a sync database is
// missing. Any other failure is an error.
func (p Pacman) run(queries []plan.Query, op string) (out string, stderr []string, err error) {
	names, err := plainNames(queries)
	if err != nil {
		return "", nil, err
	}
	program, err := p.Runner.LookRootProgram(pacmanCommand)
	if err != nil {
		return "", nil, fmt.Errorf("%s not found: %w", pacmanCommand, err)
	}
	// "--" ends the options: every following word is a package name.
	args := append([]string{op, "--"}, names...)
	stdout, runErr := p.Runner.OutputWith(platform.CommandOptions{Env: aptEnv, Timeout: pacmanTimeout}, program, args...)
	if runErr == nil {
		return string(stdout), nil, nil
	}
	exitErr, ok := errors.AsType[*exec.ExitError](runErr)
	if !ok {
		return "", nil, runErr
	}
	for line := range strings.Lines(strings.TrimSpace(string(exitErr.Stderr))) {
		line = strings.TrimSpace(line)
		if !isNotFound(line) && !isNoDatabase(line) {
			return "", nil, describe(runErr)
		}
		stderr = append(stderr, line)
	}
	if len(stderr) == 0 {
		return "", nil, describe(runErr)
	}
	return string(stdout), stderr, nil
}

func isNotFound(line string) bool {
	_, ok := notFoundName(line)
	return ok
}

// notFoundName returns the name of a "was not found" line of pacman.
func notFoundName(line string) (string, bool) {
	rest, ok := strings.CutPrefix(line, pacmanNotFoundStart)
	if !ok {
		return "", false
	}
	return strings.CutSuffix(rest, pacmanNotFoundEnd)
}

func isNoDatabase(line string) bool {
	return strings.HasPrefix(line, pacmanNoDatabaseStart) && strings.HasSuffix(line, pacmanNoDatabaseEnd)
}

// pacmanRecord is one package of the output of pacman -Si.
type pacmanRecord struct {
	repo, name, version string
	// groups are the groups of the package; empty for none.
	groups []string
}

// parsePacmanInfo reads the output of pacman -Si: one record per package
// and repository, separated by empty lines, with one "Key : value" field
// per line, such as "Version         : 1.8.2-1". Only Repository, Name,
// Version and Groups ("None" or names separated by white space) are read;
// continuation lines (starting with white space) are skipped. A record without these three fields, or with an invalid name or
// version, makes the output unexpected.
func parsePacmanInfo(out string) ([]pacmanRecord, error) {
	var records []pacmanRecord
	var cur pacmanRecord
	inRecord := false
	flush := func() error {
		if !inRecord {
			return nil
		}
		if cur.repo == "" || !plainField(cur.name) || !evr.Valid(cur.version) || !plainField(cur.repo) ||
			slices.ContainsFunc(cur.groups, func(g string) bool { return !plainField(g) }) {
			return fmt.Errorf("unexpected output from pacman -Si: record %+v", cur)
		}
		records = append(records, cur)
		cur, inRecord = pacmanRecord{}, false
		return nil
	}
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\n")
		if strings.TrimSpace(line) == "" {
			if err := flush(); err != nil {
				return nil, err
			}
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			continue
		}
		key, value, ok := strings.Cut(line, " : ")
		if !ok {
			return nil, fmt.Errorf("unexpected output from pacman -Si: %q", line)
		}
		inRecord = true
		switch strings.TrimSpace(key) {
		case "Repository":
			cur.repo = strings.TrimSpace(value)
		case "Name":
			cur.name = strings.TrimSpace(value)
		case "Version":
			cur.version = strings.TrimSpace(value)
		case "Groups":
			if groups := strings.Fields(value); !slices.Equal(groups, []string{"None"}) {
				cur.groups = groups
			}
		}
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return records, nil
}
