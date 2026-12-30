package pkgquery

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// brewTimeout bounds one brew run: brew starts Ruby and may read a large
// local index.
const brewTimeout = 30 * time.Second

// brewEnv keeps brew info quiet and from updating: no auto-update (which
// would fetch from the network; brew may still download its formula index
// when it has none cached), no analytics, no hints, no colors.
var brewEnv = []string{
	"HOMEBREW_NO_AUTO_UPDATE=1",
	"HOMEBREW_NO_ANALYTICS=1",
	"HOMEBREW_NO_ENV_HINTS=1",
	"HOMEBREW_NO_COLOR=1",
}

// unknownNameMessages are what brew info prints to stderr, lowercased, when
// it does not know a formula or cask.
var unknownNameMessages = []string{
	"no available formula",
	"no available cask",
	"no cask with this name",
	"no formulae or casks found",
	"is unavailable",
}

// Brew queries Homebrew with brew info --json=v2 for the versions it offers
// (plan.Querier), and with brew list --versions for the installed ones
// (Installed, in brewlist.go).
//
// brew info fails as a whole when one of the names it is given is unknown,
// so Brew asks for all formulae in one run and all casks in another, and
// when a run fails, or a name is missing from its answer, asks for those
// names one by one. A single name that brew reports as unknown is absent
// from the result; any other failure fails the query.
//
// brew info takes no "--" before names; names are never taken as options
// because names starting with "-" are rejected.
type Brew struct {
	Runner Runner
	// Path is the absolute path of brew.
	Path string
}

var _ plan.Querier = Brew{}

// Available returns the stable version of each formula and the version of
// each cask of queries that brew knows.
func (b Brew) Available(queries []plan.Query) (map[plan.Query][]plan.Available, error) {
	result := map[plan.Query][]plan.Available{}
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
		found, err := b.lookup(cask, slices.Compact(names))
		if err != nil {
			return nil, err
		}
		for name, version := range found {
			result[plan.Query{Name: name, Cask: cask}] = []plan.Available{{Version: version}}
		}
	}
	return result, nil
}

// lookup returns the version of each of names that brew knows, all
// formulae or all casks.
func (b Brew) lookup(cask bool, names []string) (map[string]string, error) {
	found := map[string]string{}
	if len(names) == 0 {
		return found, nil
	}
	missing := names
	if len(names) > 1 {
		info, err := b.info(cask, names)
		switch {
		case err == nil:
			missing = nil
			for _, n := range names {
				if v, ok := info.version(cask, n); ok {
					found[n] = v
				} else {
					missing = append(missing, n)
				}
			}
		case !isExitError(err):
			return nil, err
		}
	}
	for _, n := range missing {
		info, err := b.info(cask, []string{n})
		if isUnknownName(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		// brew answered for this one name, maybe under its canonical
		// name if n is an alias.
		if v, ok := info.only(cask); ok {
			found[n] = v
		}
	}
	return found, nil
}

// info runs brew info for names, all formulae or all casks.
func (b Brew) info(cask bool, names []string) (brewInfo, error) {
	kind := "--formula"
	if cask {
		kind = "--cask"
	}
	return b.runInfo(brewTimeout, append([]string{kind}, names...)...)
}

// runInfo runs brew info --json=v2 with args, for timeout at most.
func (b Brew) runInfo(timeout time.Duration, args ...string) (brewInfo, error) {
	args = append([]string{"info", "--json=v2"}, args...)
	out, err := b.Runner.OutputWith(platform.CommandOptions{Env: brewEnv, Timeout: timeout}, b.Path, args...)
	if err != nil {
		return brewInfo{}, describeBrew(err)
	}
	var info brewInfo
	if err := json.Unmarshal(out, &info); err != nil {
		return brewInfo{}, fmt.Errorf("unexpected output from brew info: %w", err)
	}
	return info, nil
}

func isExitError(err error) bool {
	_, ok := errors.AsType[*exec.ExitError](err)
	return ok
}

// isUnknownName reports whether err is brew info failing because it does
// not know the name it was given.
func isUnknownName(err error) bool {
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		return false
	}
	stderr := strings.ToLower(string(exitErr.Stderr))
	return slices.ContainsFunc(unknownNameMessages, func(m string) bool { return strings.Contains(stderr, m) })
}

// brewInfo is the part of the output of brew info --json=v2 that Brew
// reads.
type brewInfo struct {
	Formulae []brewFormula `json:"formulae"`
	Casks    []brewCask    `json:"casks"`
}

type brewFormula struct {
	Name     string   `json:"name"`
	FullName string   `json:"full_name"`
	Aliases  []string `json:"aliases"`
	OldNames []string `json:"oldnames"`
	Versions struct {
		Stable string `json:"stable"`
	} `json:"versions"`
	// Installed are the versions installed on this machine.
	Installed []brewKeg `json:"installed"`
}

// brewKeg is an installed version of a formula.
type brewKeg struct {
	// OnRequest is false when it was installed only as a dependency.
	OnRequest bool `json:"installed_on_request"`
}

// names returns the names f answers to: its name, full name, aliases and
// old names.
func (f brewFormula) names() []string {
	return slices.Concat([]string{f.Name, f.FullName}, f.Aliases, f.OldNames)
}

type brewCask struct {
	Token     string   `json:"token"`
	FullToken string   `json:"full_token"`
	OldTokens []string `json:"old_tokens"`
	Version   string   `json:"version"`
}

// version returns the version of the formula or cask that answers to name:
// by its name, full name, an alias or an old name.
func (i brewInfo) version(cask bool, name string) (string, bool) {
	if cask {
		for _, c := range i.Casks {
			if c.Token == name || c.FullToken == name || slices.Contains(c.OldTokens, name) {
				return c.Version, true
			}
		}
		return "", false
	}
	for _, f := range i.Formulae {
		if slices.Contains(f.names(), name) {
			return f.Versions.Stable, true
		}
	}
	return "", false
}

// only returns the version of the single formula or cask of the answer.
func (i brewInfo) only(cask bool) (string, bool) {
	if cask {
		if len(i.Casks) == 1 {
			return i.Casks[0].Version, true
		}
		return "", false
	}
	if len(i.Formulae) == 1 {
		return i.Formulae[0].Versions.Stable, true
	}
	return "", false
}
