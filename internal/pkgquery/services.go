package pkgquery

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/valise-dev/valise-cli/internal/machinecheck"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// systemctl is the systemd program that reads the state of units.
const systemctl = "systemctl"

// systemctlTimeout bounds one systemctl run.
const systemctlTimeout = 10 * time.Second

// systemctlEnv makes systemctl print untranslated output without a pager.
var systemctlEnv = []string{"LC_ALL=C", "SYSTEMD_PAGER=", "SYSTEMD_COLORS=0"}

// enabledStates are the answers of systemctl is-enabled for a unit that
// starts on its own, those for which it exits with status 0: "static" and
// "indirect" units have no install section and start when another unit
// needs them. Every other answer, such as "disabled", "masked" or
// "not-found", means not enabled.
var enabledStates = []string{"enabled", "enabled-runtime", "alias", "static", "indirect", "generated", "transient"}

// runningStates are the answers of systemctl is-active for a unit that is
// running. Every other answer, such as "inactive", "failed" or
// "activating", means not running.
var runningStates = []string{"active", "reloading", "refreshing"}

// stateWord is the form of one answer of systemctl is-enabled or
// is-active.
var stateWord = regexp.MustCompile(`^[a-z]+(-[a-z]+)*$`)

// Systemd reads the state of services with systemctl is-enabled and
// systemctl is-active, which only read. systemctl comes from the system
// directories, never from PATH.
type Systemd struct {
	Runner SystemRunner
}

// Service returns the state of the systemd unit name. A unit systemd does
// not know is neither enabled nor running.
func (s Systemd) Service(name string) (machinecheck.ServiceState, error) {
	if err := checkServiceName(name); err != nil {
		return machinecheck.ServiceState{}, err
	}
	path, err := s.Runner.LookRootProgram(systemctl)
	if err != nil {
		return machinecheck.ServiceState{}, fmt.Errorf("%s not found: %w", systemctl, err)
	}
	enabled, err := s.state(path, "is-enabled", name)
	if err != nil {
		return machinecheck.ServiceState{}, err
	}
	active, err := s.state(path, "is-active", name)
	if err != nil {
		return machinecheck.ServiceState{}, err
	}
	return machinecheck.ServiceState{
		Enabled: slices.Contains(enabledStates, enabled),
		Running: slices.Contains(runningStates, active),
		Detail:  enabled + ", " + active,
	}, nil
}

// state runs systemctl verb for the unit name and returns its answer, the
// first line of its standard output. systemctl exits with an error for
// every answer but "enabled" or "active", so the exit status is not an
// error when there is an answer. Older versions print no answer for a
// unit they do not know, only an error saying so: that is "not-found".
func (s Systemd) state(path, verb, name string) (string, error) {
	// "--" ends the options: the name is never taken as one.
	out, err := s.Runner.OutputWith(platform.CommandOptions{Env: systemctlEnv, Timeout: systemctlTimeout}, path, verb, "--", name)
	exitErr, exited := errors.AsType[*exec.ExitError](err)
	if err != nil && !exited {
		return "", fmt.Errorf("%s %s %s: %w", systemctl, verb, name, err)
	}
	answer, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	answer = strings.TrimSpace(answer)
	switch {
	case stateWord.MatchString(answer):
		return answer, nil
	case answer == "" && exited && unknownUnit(exitErr.Stderr):
		return "not-found", nil
	case answer == "" && exited:
		return "", fmt.Errorf("%s %s %s: %w", systemctl, verb, name, describe(err))
	}
	return "", fmt.Errorf("unexpected output from %s %s %s: %q", systemctl, verb, name, answer)
}

// unknownUnit reports whether the stderr of systemctl says the unit does
// not exist.
func unknownUnit(stderr []byte) bool {
	s := strings.ToLower(string(stderr))
	return strings.Contains(s, "no such file or directory") || strings.Contains(s, "not found") ||
		strings.Contains(s, "could not be found")
}

// BrewServices reads the state of services with brew services info
// --json, which only reads.
type BrewServices struct {
	Runner Runner
	// Path is the absolute path of brew.
	Path string
}

// Service returns the state of the brew service name. A name brew does not
// know is a service that is neither enabled nor running.
func (b BrewServices) Service(name string) (machinecheck.ServiceState, error) {
	if err := checkServiceName(name); err != nil {
		return machinecheck.ServiceState{}, err
	}
	// brew services info takes no "--" before the name; a name is never
	// taken as an option because names starting with "-" are rejected.
	out, err := b.Runner.OutputWith(platform.CommandOptions{Env: brewEnv, Timeout: brewTimeout},
		b.Path, "services", "info", "--json", name)
	if isUnknownName(err) {
		return machinecheck.ServiceState{Detail: "not installed"}, nil
	}
	if err != nil {
		return machinecheck.ServiceState{}, fmt.Errorf("brew services info %s: %w", name, describeBrew(err))
	}
	var infos []brewServiceInfo
	if err := json.Unmarshal(out, &infos); err != nil {
		return machinecheck.ServiceState{}, fmt.Errorf("unexpected output from brew services info: %w", err)
	}
	if len(infos) != 1 {
		return machinecheck.ServiceState{}, fmt.Errorf("unexpected output from brew services info: %d services for %s", len(infos), name)
	}
	return infos[0].state(), nil
}

// brewServiceInfo is the part of the output of brew services info --json
// that BrewServices reads.
type brewServiceInfo struct {
	Name    string `json:"name"`
	Running bool   `json:"running"`
	Loaded  bool   `json:"loaded"`
	// Registered is true when the service starts at login (brew services
	// start); brew services run starts it without registering it. Older
	// versions of brew do not have it.
	Registered *bool  `json:"registered"`
	Status     string `json:"status"`
}

func (i brewServiceInfo) state() machinecheck.ServiceState {
	enabled := i.Loaded
	if i.Registered != nil {
		enabled = *i.Registered
	}
	status := i.Status
	if status == "" {
		status = "unknown"
	}
	return machinecheck.ServiceState{Enabled: enabled, Running: i.Running, Detail: "status " + status}
}

// checkServiceName rejects names a program could take as an option, or
// that cannot be a service name, and names with glob characters, which
// systemctl would match against other units. The catalog already validates
// names; this guards the adapter on its own.
func checkServiceName(name string) error {
	if name == "" || strings.HasPrefix(name, "-") || strings.ContainsFunc(name, isSpaceOrControl) || strings.ContainsAny(name, globChars) {
		return fmt.Errorf("invalid service name %q", name)
	}
	return nil
}
