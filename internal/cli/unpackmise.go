package cli

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/valise-dev/valise-cli/internal/misecfg"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/termsafe"
)

// miseFailureHint is the hint of mise use that failed.
const miseFailureHint = "read the output of mise above, fix the problem and run 'valise unpack' again, " +
	"or run the mise command yourself"

// miseEnvPrefix starts the environment variables that mise reads; none of
// the ones valise inherits reaches mise use.
const miseEnvPrefix = "MISE_"

// miseEnv returns environ, the environment of valise, without the MISE_
// variables, which could make mise read another configuration, write
// elsewhere or run other programs, and with MISE_CEILING_PATHS set by
// valise to home, the directory mise runs in, so that mise does not look
// for project configuration files above it either. It is never nil, so
// that the program does not inherit the environment of valise.
func miseEnv(environ []string, home string) []string {
	env := make([]string, 0, len(environ)+1)
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, miseEnvPrefix) {
			continue
		}
		env = append(env, kv)
	}
	return append(env, misecfg.EnvCeilingPaths+"="+home)
}

// findMise looks for mise again, after the packages are installed, when
// the plan installs tools with it or activates it: only in the system directories (with
// Homebrew, next to brew), never in PATH. The line of the valise block
// that activates mise is set to the mise found, or left out with a warning
// when none is found; applyMise then stops, when it has tools to install.
func (u *unpacker) findMise() error {
	m := u.planned.plan.Mise
	if !m.Activates() {
		return nil
	}
	found, err := miseFinder(u.deps, u.planned.platform).FindMise()
	if err == nil && !filepath.IsAbs(found) {
		err = fmt.Errorf("mise was found at %s, which is not an absolute path", found)
	}
	u.misePath, u.miseErr = found, err
	env := u.planned.plan.Env
	if env == nil || env.Activation == "" {
		return u.writeErr()
	}
	if err == nil {
		err = env.SetMise(found)
	}
	if err != nil {
		u.errOut.printf("warning: mise: %s; the valise block does not activate mise\n", termsafe.Escape(err.Error()))
		_ = env.SetMise("") // Removing the line never fails.
	}
	return u.writeErr()
}

// applyMise installs the tools of [mise] as the user with mise use
// --global, after its own confirmation, which --yes does not skip; without
// a terminal only with --allow-mise-install, else the tools are left out
// with a warning. mise runs in the home directory, not in the current
// directory of valise, so that it reads no project configuration there,
// without the MISE_ variables of valise's environment, gets SIGTERM passed
// on, and a failure stops unpack before the hooks.
func (u *unpacker) applyMise(m *plan.Mise) error {
	if !m.HasChanges() {
		return nil
	}
	if u.interrupted() != nil {
		u.printNotDone("Interrupted.")
		return u.interruptedFailure(u.notApplied())
	}
	if !u.interactive && !u.opts.allowMiseInstall {
		u.errOut.printf("warning: mise: %s not installed: standard input is not a terminal; "+
			"pass --allow-mise-install to install them\n", plural(len(m.Tools), "tool"))
		u.done("mise")
		return u.writeErr()
	}
	if u.miseErr != nil {
		u.printNotDoneHooks("Stopped: mise was not found.")
		return &failure{
			code: ExitError,
			err:  fmt.Errorf("mise: cannot find mise after installing the packages: %w; %w", u.miseErr, errNoHook),
			hint: rootProgramsHint,
		}
	}
	cmd := plan.MiseCommand(u.misePath, m.Tools)
	if u.interactive {
		ok, err := u.confirmMise(m, cmd)
		if err != nil || !ok {
			return err
		}
	}
	if err := u.writeErr(); err != nil {
		return err
	}
	var environ []string
	if u.deps.environ != nil {
		environ = u.deps.environ()
	}
	u.out.printf("\n==> %s\n", termsafe.Escape(cmd.String()))
	if err := u.writeErr(); err != nil {
		return err
	}
	err := u.execEnv(u.deps.stdin, m.Dir, miseEnv(environ, m.Dir), cmd.Argv[0], cmd.Argv[1:]...)
	if u.noteExit(err) != nil {
		u.printNotDoneHooks("Interrupted while mise installed the tools.")
		return u.interruptedFailure("the mise tools may not all be installed")
	}
	if err != nil {
		u.printNotDoneHooks("Stopped: mise failed.")
		return &failure{
			code: ExitError,
			err:  fmt.Errorf("mise: %s: %w; %w", cmd.String(), err, errNoHook),
			hint: miseFailureHint,
		}
	}
	u.done("mise")
	u.out.printf("Open a new shell for mise to activate the tools.\n")
	return nil
}

// errNoHook ends the errors that stop unpack before the hooks.
var errNoHook = errors.New("no hook was run")

// confirmMise shows the command that installs the tools of m and asks for
// its own confirmation, which --yes and --allow-mise-install do not skip.
// Declining leaves the tools out.
func (u *unpacker) confirmMise(m *plan.Mise, cmd plan.Command) (bool, error) {
	u.out.printf("\nmise tools (mise), installed as your user, without sudo:\n")
	u.out.printf("  %s\n", termsafe.Escape(cmd.String()))
	u.out.printf("  mise downloads these tools from their publishers and runs their installers as your user")
	if m.ConfigShown != "" {
		u.out.printf("; it writes them to %s", termsafe.Escape(m.ConfigShown))
	}
	u.out.printf(".\n")
	if err := u.writeErr(); err != nil {
		return false, err
	}
	ok, err := u.confirm("Install these tools with mise?")
	if errors.Is(err, errInterrupted) {
		u.printNotDoneHooks("Interrupted. The mise tools were not installed.")
		return false, u.interruptedFailure("the mise tools were not installed")
	}
	if err != nil {
		return false, err
	}
	if !ok {
		u.out.printf("mise tools skipped.\n")
		u.done("mise")
	}
	return ok, nil
}

// printNotDoneHooks writes title and the sections not applied, as
// printNotDone, adding the hooks when the plan has some: they never run
// after a stop.
func (u *unpacker) printNotDoneHooks(title string) {
	notDone := u.later
	if len(u.planned.plan.Hooks) > 0 {
		notDone = append(notDone[:len(notDone):len(notDone)], "hooks")
	}
	u.out.printf("\n%s", title)
	if len(notDone) > 0 {
		u.out.printf(" Not done: %s.", strings.Join(notDone, ", "))
	}
	u.out.printf("\n")
}
