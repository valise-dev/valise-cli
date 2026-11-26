package cli

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
	"github.com/valise-dev/valise-cli/internal/termsafe"
)

// unpackOptions are the flags of valise unpack.
type unpackOptions struct {
	// yes applies the plan without asking (--yes). Hooks are still
	// confirmed.
	yes bool
	// allowHooks runs the hooks when stdin is not a terminal
	// (--allow-hooks). In a terminal, hooks are always confirmed.
	allowHooks bool
	// verify checks the packages with the package manager (no
	// --no-verify).
	verify bool
}

func newUnpackCommand(global *globalOptions, deps dependencies) *cobra.Command {
	var (
		opts     unpackOptions
		noVerify bool
	)
	cmd := &cobra.Command{
		Use:   "unpack",
		Short: "Install and configure everything in valise.toml, after confirmation",
		Long: `Install and configure everything in valise.toml.

unpack makes the same plan as 'valise plan', shows it, lists the steps
that run as root with sudo, with the absolute path of each program, and
asks "Apply this plan? [y/N]" before changing anything; --yes skips this
question. It then runs the steps in order: the commands that install the
packages, then the ones that enable services. When a step needs root,
sudo asks for your password once, before the first step (sudo -v), and
its cached credentials are dropped (sudo -k) after the last step that
needs root, whether it succeeded or failed. When standard input is not a
terminal, sudo never asks: unpack checks it with sudo -n true and, when
that fails, sudo -n -v, refuses before changing anything when both fail,
and runs every step with sudo -n. sudo and the programs it runs are
taken only from /usr/sbin, /usr/bin, /sbin and /bin, never from PATH,
and only when root owns them, the symbolic links to them and every
directory on the way, and nobody else may write them. Every command runs
without a shell, by absolute path, connected to your terminal. unpack
stops at the first step that fails and lists the steps done, failed and
not run; nothing is rolled back.

apt-get install runs with --no-remove: it stops instead of removing a
package that conflicts. unpack runs apt-get update only when it adds
repositories, so the package lists may be old: run 'sudo apt-get update'
first when they are.

Hooks (hooks.post_unpack) run last, only when every step succeeded and
after sudo -k drops any sudo credentials cached before, by you or by a
step (unless sudo is not installed); they never run when it fails. They
run one after the other with your shell
($SHELL -c, or /bin/sh when SHELL is not an absolute path) and without
sudo. They are shown as written and need a separate confirmation, which
--yes does not skip. When standard input is not a terminal they run only
with --allow-hooks; in a terminal they are always confirmed, with or
without --allow-hooks. A failing hook stops the ones after it. A plan with
only hooks needs no --yes: the hooks have their own confirmation. Before
each question, what was typed ahead in the terminal is discarded.

unpack refuses, before changing anything, when it runs as root, when
valise.toml is invalid, when the plan has errors, when the plan adds
third-party apt repositories (this version cannot add them yet: use
"system" or remove the tool), when sudo or a program it runs fails the
checks above and, when there are steps to run, when standard input is not
a terminal and --yes is not given. Sections other than tools and hooks
are not applied yet.

Ctrl-C stops unpack and the program it runs at once: this version prints
no summary of the steps done and does not drop the sudo credentials then
(run 'sudo -k' yourself).

On servers, a security checkpoint will ask how to handle ports, firewall
and network; in non-interactive mode it will need --security, which is
accepted but not used yet.

Exit status is 0 when the plan was applied or the confirmation declined,
3 when the plan has errors or adds repositories, 2 when valise.toml is
invalid and 1 when a step or a hook fails or unpack cannot run.`,
		Example: `  valise unpack
  valise unpack -f path/to/valise.toml
  valise unpack --yes                  # in a script: hooks are skipped
  valise unpack --yes --allow-hooks    # in a script, hooks included`,
		GroupID: groupCore,
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts.verify = !noVerify
			return runUnpack(global.file, opts, deps, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().BoolVar(&opts.yes, "yes", false, "apply the plan without asking for confirmation (hooks are still confirmed)")
	cmd.Flags().BoolVar(&opts.allowHooks, "allow-hooks", false,
		"run the hooks when standard input is not a terminal (in a terminal they are always confirmed)")
	cmd.Flags().BoolVar(&noVerify, "no-verify", false, "do not check packages and versions with the package manager")
	// The value must be apply, manual or keep; it is validated with the
	// security checkpoint (milestone 5). unpack does not use it yet.
	cmd.Flags().String("security", "", "security checkpoint decision in non-interactive mode: apply, manual or keep")
	return cmd
}

// runUnpack applies the plan of the manifest at path to the machine of
// deps, as opts says. The plan, the progress and the programs it runs
// write to stdout and stderr.
func runUnpack(path string, opts unpackOptions, deps dependencies, stdout, stderr io.Writer) error {
	if deps.euid() == 0 {
		return &failure{
			code: ExitError,
			err:  errors.New("unpack must not run as root; nothing was changed"),
			hint: "run it as your normal user: the steps that need root use sudo, and hooks would otherwise run as root",
		}
	}
	u := &unpacker{
		opts: opts, deps: deps, interactive: deps.interactive(),
		stdout: stdout, stderr: stderr,
		out: &lineWriter{w: stdout}, errOut: &lineWriter{w: stderr},
	}
	return u.run(path)
}

// unpacker applies one plan. Its methods share the options, the
// dependencies and the output.
type unpacker struct {
	opts        unpackOptions
	deps        dependencies
	interactive bool
	// stdout and stderr are given to the programs run.
	stdout, stderr io.Writer
	// out and errOut are what unpack writes itself.
	out, errOut *lineWriter
	// sudoDropped is true when the last program run was a successful
	// sudo -k: nothing ran since the sudo credentials were dropped.
	sudoDropped bool
}

// step is a command of the plan ready to run.
type step struct {
	// command is the command of the plan, as shown to the user.
	command plan.Command
	// name is the absolute path of the program run: sudo for a command
	// that runs as root.
	name string
	// args are the arguments of name: for sudo, sudoOptions, then the
	// absolute path of the program of command followed by its arguments.
	args []string
	// sudoOptions are the options given to sudo before the program, for a
	// command that runs as root.
	sudoOptions []string
}

func (u *unpacker) run(path string) error {
	planned, err := u.prepare(path)
	if err != nil {
		return err
	}
	pl := planned.plan
	if !pl.HasSteps() && len(pl.Hooks) == 0 {
		u.out.printf("\nNothing was changed.\n")
		return u.writeErr()
	}
	if pl.HasSteps() {
		applied, err := u.applySteps(pl.Steps(), planned.platform.PackageManager, len(pl.Hooks))
		if err != nil || !applied {
			return errors.Join(err, u.writeErr())
		}
	}
	if err := u.runHooks(pl.Hooks); err != nil {
		return err
	}
	return u.writeErr()
}

// writeErr returns the first error writing to stdout or stderr, if any.
func (u *unpacker) writeErr() error {
	return errors.Join(u.errOut.err, u.out.err)
}

// prepare makes the plan, prints it and refuses it when it cannot be
// applied.
func (u *unpacker) prepare(path string) (planned, error) {
	planned, err := makePlan(path, u.opts.verify, "cannot unpack on this machine", u.deps, u.errOut)
	if err != nil {
		return planned, err
	}
	printPlan(u.out, planned.platform, planned.plan, u.opts.verify, true)
	if reportProblems(u.errOut, planned.problems) {
		u.out.printf("\nNothing was changed. Fix the errors of this plan before applying it.\n")
		// The exit code alone tells the plan has errors, even if a write failed.
		return planned, &failure{code: ExitPlanErrors}
	}
	if repos := planned.plan.Repos; len(repos) > 0 {
		return planned, &failure{
			code: ExitPlanErrors,
			err: fmt.Errorf("the plan adds third-party apt repositories, for %s; nothing was changed",
				strings.Join(repoTools(repos), ", ")),
			hint: `third-party repositories are not supported by unpack yet; use "system" or remove the tool`,
		}
	}
	return planned, nil
}

// repoTools returns the ids of the tools that need repos, sorted, each once.
func repoTools(repos []plan.Repo) []string {
	var tools []string
	for _, r := range repos {
		tools = append(tools, r.Tools...)
	}
	slices.Sort(tools)
	return slices.Compact(tools)
}

// applySteps confirms and runs the commands of the plan, in order. applied
// is false when the user declined; hooks is how many hooks follow.
func (u *unpacker) applySteps(commands []plan.Command, pm platform.PackageManager, hooks int) (applied bool, err error) {
	if !u.opts.yes && !u.interactive {
		return false, &failure{
			code: ExitError,
			err:  errors.New("cannot ask for confirmation: standard input is not a terminal; nothing was changed"),
			hint: "pass --yes to apply the plan without asking",
		}
	}
	steps, sudo, err := u.resolve(commands, pm)
	if err != nil {
		return false, err
	}
	var check sudoCheck
	if sudo != "" {
		check = u.checkSudo()
		u.out.printf("\nThese steps run as root with sudo (%s):\n", termsafe.Escape(sudo))
		for _, s := range steps {
			if s.command.Sudo {
				u.out.printf("  %s\n", termsafe.Escape(s.shown()))
			}
		}
	}
	// Never apply a plan that could not be shown.
	if err := u.writeErr(); err != nil {
		return false, err
	}
	if !u.opts.yes {
		ok, err := u.confirm("Apply this plan?")
		if err != nil || !ok {
			if err == nil {
				u.out.printf("Cancelled. Nothing was changed.\n")
			}
			return false, err
		}
	}
	if err := u.runSteps(steps, sudo, check, hooks); err != nil {
		return false, err
	}
	u.out.printf("\nPlan applied.\n")
	return true, nil
}

// shown is the command of s with the absolute path of its program, as it
// runs: "sudo /usr/bin/apt-get install ..." for a command run as root, or
// "sudo -n /usr/bin/apt-get install ..." without a terminal.
func (s step) shown() string {
	if s.command.Sudo {
		return plan.Command{Sudo: true, Argv: s.args}.String()
	}
	return plan.Command{Argv: append([]string{s.name}, s.args...)}.String()
}

// heading is the command of the plan with the options given to sudo, as
// printed before it runs: "sudo -n apt-get install ..." without a terminal.
func (s step) heading() string {
	if !s.command.Sudo {
		return s.command.String()
	}
	return plan.Command{Sudo: true, Argv: append(slices.Clone(s.sudoOptions), s.command.Argv...)}.String()
}

// rootProgramsHint explains which programs unpack runs as root.
const rootProgramsHint = "sudo and the programs it runs are taken only from /usr/sbin, /usr/bin, /sbin and /bin, " +
	"and must be owned by root and writable by root alone"

// resolve turns commands into steps with absolute program paths. sudo is
// the path of sudo when a step needs it, else empty. sudo and the programs
// run with it come only from the system directories, never from PATH.
// Nothing runs when a program is missing or may not run as root.
func (u *unpacker) resolve(commands []plan.Command, pm platform.PackageManager) (steps []step, sudo string, err error) {
	sudoOptions := u.sudoOptions()
	for _, c := range commands {
		if len(c.Argv) == 0 {
			return nil, "", fmt.Errorf("the plan has an empty command; nothing was changed")
		}
		if !c.Sudo {
			program, err := u.programPath(c.Argv[0], pm)
			if err != nil {
				return nil, "", err
			}
			steps = append(steps, step{command: c, name: program, args: slices.Clone(c.Argv[1:])})
			continue
		}
		if sudo == "" {
			if sudo, err = u.rootProgramPath("sudo"); err != nil {
				return nil, "", err
			}
		}
		program, err := u.rootProgramPath(c.Argv[0])
		if err != nil {
			return nil, "", err
		}
		args := append(slices.Clone(sudoOptions), program)
		args = append(args, c.Argv[1:]...)
		steps = append(steps, step{command: c, name: sudo, args: args, sudoOptions: sudoOptions})
	}
	return steps, sudo, nil
}

// sudoOptions are the options given to sudo for every step. Without a
// terminal it is -n, so that a step sudo would ask a password for fails at
// once instead of trying to ask.
func (u *unpacker) sudoOptions() []string {
	if u.interactive {
		return nil
	}
	return []string{"-n"}
}

// rootProgramPath returns the absolute path of the program name for
// running it as root.
func (u *unpacker) rootProgramPath(name string) (string, error) {
	path, err := u.deps.runner.LookRootProgram(name)
	if err != nil {
		return "", &failure{
			code: ExitError,
			err:  fmt.Errorf("cannot run %s as root: %w; nothing was changed", name, err),
			hint: rootProgramsHint,
		}
	}
	return absolutePath(name, path)
}

// programPath returns the absolute path of the program name, run as the
// user: the path of the package manager when name is its executable, else
// the one found in PATH.
func (u *unpacker) programPath(name string, pm platform.PackageManager) (string, error) {
	path := pm.Path
	if path == "" || filepath.Base(path) != name {
		found, err := u.deps.runner.LookPath(name)
		if err != nil {
			return "", &failure{code: ExitError, err: fmt.Errorf("cannot find %s: %w; nothing was changed", name, err)}
		}
		path = found
	}
	return absolutePath(name, path)
}

// absolutePath returns path, the path found for the program name, when it
// is absolute.
func absolutePath(name, path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", &failure{
			code: ExitError,
			err:  fmt.Errorf("%s was found at %s, which is not an absolute path; nothing was changed", name, path),
		}
	}
	return path, nil
}

// sudoCheck is how unpack makes sure, before the first step that needs
// root, that the steps can run as root.
type sudoCheck struct {
	// attempts run in order until one succeeds.
	attempts []sudoAttempt
	// failure explains a failure of every attempt; hint says what to do.
	failure, hint string
}

// sudoAttempt is a command run with sudo to check it.
type sudoAttempt struct {
	// args are the arguments of sudo.
	args []string
	// shown is the command as printed.
	shown string
}

// checkSudo returns the check to run before the first step that needs
// root. In a terminal it is sudo -v, which asks for the password once, up
// front. Without one, sudo must never ask: it is sudo -n true, which works
// when the user may run any program without a password, and when that
// fails sudo -n -v, which works when every sudoers entry of the user is
// NOPASSWD (verifypw=all, the default), such as rules that allow only
// apt-get and systemctl. sudo -v alone would need a password whenever one
// entry needs it, and true alone would fail with rules that do not allow
// it. sudo -n true is skipped when true cannot run as root.
func (u *unpacker) checkSudo() sudoCheck {
	if u.interactive {
		return sudoCheck{
			attempts: []sudoAttempt{{args: []string{"-v"}, shown: "sudo -v"}},
			failure:  "nothing was changed",
			hint:     "the steps marked sudo need root; check that your user may run sudo",
		}
	}
	var attempts []sudoAttempt
	// Without a safe true, sudo -n -v is enough to check sudo.
	if program, err := u.rootProgramPath("true"); err == nil {
		attempts = append(attempts, sudoAttempt{args: []string{"-n", program}, shown: "sudo -n true"})
	}
	attempts = append(attempts, sudoAttempt{args: []string{"-n", "-v"}, shown: "sudo -n -v"})
	return sudoCheck{
		attempts: attempts,
		failure:  "sudo cannot run without a password and there is no terminal to ask for one; nothing was changed",
		hint: "run 'valise unpack' from a terminal, or allow the programs listed above " +
			"to run with sudo without a password (NOPASSWD in sudoers)",
	}
}

// verifySudo runs the attempts of check with sudo until one succeeds, and
// fails when none does.
func (u *unpacker) verifySudo(sudo string, check sudoCheck) error {
	var failed error
	for _, a := range check.attempts {
		u.out.printf("\n==> %s\n", a.shown)
		err := u.exec(sudo, a.args...)
		if err == nil {
			return nil
		}
		err = fmt.Errorf("%s: %w", a.shown, err)
		if failed != nil {
			// One line: errors are printed escaped, newlines included.
			err = fmt.Errorf("%w; %w", failed, err)
		}
		failed = err
	}
	return &failure{code: ExitError, err: fmt.Errorf("%w; %s", failed, check.failure), hint: check.hint}
}

// runSteps runs steps in order, after check when sudo is not empty, and
// stops at the first that fails. sudo -k drops the cached sudo credentials
// right after the last step run as root, or after a step run as root
// fails, so that nothing run later, hooks included, can use them. hooks is
// how many hooks would follow.
func (u *unpacker) runSteps(steps []step, sudo string, check sudoCheck, hooks int) error {
	lastSudo := -1
	for i, s := range steps {
		if s.command.Sudo {
			lastSudo = i
		}
	}
	if lastSudo >= 0 {
		if err := u.verifySudo(sudo, check); err != nil {
			return err
		}
	}
	for i, s := range steps {
		u.out.printf("\n==> %s\n", termsafe.Escape(s.heading()))
		err := u.exec(s.name, s.args...)
		var dropErr error
		if i == lastSudo || (err != nil && i < lastSudo) {
			dropErr = u.dropSudo(sudo)
		}
		if err != nil {
			u.printStopped(steps, i, hooks)
			err = fmt.Errorf("%s: %w", s.command, err)
			if dropErr != nil {
				// One line: errors are printed escaped, newlines included.
				err = fmt.Errorf("%w; also %w", err, dropErr)
			}
			return &failure{code: ExitError, err: err, hint: "fix the problem and run 'valise unpack' again"}
		}
		if dropErr != nil {
			return &failure{
				code: ExitError,
				err: fmt.Errorf("%w; the steps up to %s were applied, but the sudo credentials may still be cached, "+
					"so nothing else was run", dropErr, s.command),
				hint: "run 'sudo -k' yourself, then 'valise unpack' again to run the rest",
			}
		}
	}
	return nil
}

// dropSudo runs sudo -k, which drops the cached sudo credentials without
// asking for a password.
func (u *unpacker) dropSudo(sudo string) error {
	u.out.printf("\n==> sudo -k\n")
	if err := u.exec(sudo, "-k"); err != nil {
		return fmt.Errorf("sudo -k: %w", err)
	}
	u.sudoDropped = true
	return nil
}

// dropSudoBeforeHooks drops the sudo credentials that the user, or a
// program run before, may have cached, so that hooks cannot use them. It
// runs sudo -k unless nothing ran since the last one, and does nothing when
// sudo is not installed. Hooks must not run when it fails.
func (u *unpacker) dropSudoBeforeHooks() error {
	if u.sudoDropped {
		return nil
	}
	sudo, err := u.deps.runner.LookRootProgram("sudo")
	var notFound *platform.RootProgramNotFoundError
	if errors.As(err, &notFound) {
		return nil
	}
	if err == nil && !filepath.IsAbs(sudo) {
		err = fmt.Errorf("sudo was found at %s, which is not an absolute path", sudo)
	}
	if err != nil {
		return &failure{
			code: ExitError,
			err:  fmt.Errorf("cannot drop the sudo credentials before the hooks: %w; no hook was run", err),
			hint: rootProgramsHint,
		}
	}
	if err := u.dropSudo(sudo); err != nil {
		return &failure{
			code: ExitError,
			err:  fmt.Errorf("%w; the sudo credentials may still be cached, so no hook was run", err),
			hint: "run 'sudo -k' yourself, then 'valise unpack' again to run the hooks",
		}
	}
	return nil
}

// printStopped lists the steps done, the one that failed and the ones not
// run.
func (u *unpacker) printStopped(steps []step, failed, hooks int) {
	u.out.printf("\nStopped at a failed step. Nothing was rolled back.\n")
	list := func(title string, steps []step) {
		if len(steps) == 0 {
			return
		}
		u.out.printf("%s:\n", title)
		for _, s := range steps {
			u.out.printf("  %s\n", termsafe.Escape(s.command.String()))
		}
	}
	list("Done", steps[:failed])
	list("Failed", steps[failed:failed+1])
	list("Not run", steps[failed+1:])
	if hooks > 0 {
		u.out.printf("Hooks not run: %s.\n", plural(hooks, "hook"))
	}
}

// runHooks confirms and runs hooks, in order, with the shell of the user,
// after dropping the cached sudo credentials, and stops at the first that
// fails.
func (u *unpacker) runHooks(hooks []string) error {
	if len(hooks) == 0 {
		return nil
	}
	shell := u.shell()
	if !u.interactive {
		if !u.opts.allowHooks {
			u.errOut.printf("warning: hooks.post_unpack: %s not run: standard input is not a terminal; "+
				"pass --allow-hooks to run them\n", plural(len(hooks), "hook"))
			return u.writeErr()
		}
	} else {
		u.out.printf("\nHooks (hooks.post_unpack), run one by one with %s as your user, without sudo:\n",
			termsafe.Escape(shell))
		for _, h := range hooks {
			u.out.printf("  %s\n", termsafe.Escape(h))
		}
		if err := u.writeErr(); err != nil {
			return err
		}
		ok, err := u.confirm("Run these hooks?")
		if err != nil {
			return err
		}
		if !ok {
			u.out.printf("Hooks skipped.\n")
			return u.writeErr()
		}
	}
	// Never run hooks when the plan, which shows them, could not be shown.
	if err := u.writeErr(); err != nil {
		return err
	}
	if err := u.dropSudoBeforeHooks(); err != nil {
		return err
	}
	for i, h := range hooks {
		u.out.printf("\n==> %s\n", termsafe.Escape(h))
		if err := u.exec(shell, "-c", h); err != nil {
			if rest := len(hooks) - i - 1; rest > 0 {
				u.out.printf("\nStopped at a failed hook; %s not run.\n", plural(rest, "hook"))
			}
			return &failure{code: ExitError, err: fmt.Errorf("hooks.post_unpack[%d]: %w", i, err)}
		}
	}
	u.out.printf("\nHooks done.\n")
	return u.writeErr()
}

// fallbackShell runs the hooks when SHELL is not an absolute path.
const fallbackShell = "/bin/sh"

// shell returns the shell of the user, from SHELL, when it is an absolute
// path; else fallbackShell.
func (u *unpacker) shell() string {
	if s := u.deps.getenv("SHELL"); filepath.IsAbs(s) {
		return s
	}
	return fallbackShell
}

// exec runs the program at the absolute path name with args, connected to
// the streams of valise.
func (u *unpacker) exec(name string, args ...string) error {
	u.sudoDropped = false
	return u.deps.runner.Run(u.deps.stdin, u.stdout, u.stderr, name, args...)
}

// confirm asks question on stdout and reads the answer from stdin. Only
// "y" or "yes", in any case, is a yes; anything else, end of input
// included, is a no.
func (u *unpacker) confirm(question string) (bool, error) {
	u.out.printf("\n%s [y/N] ", question)
	if err := u.out.err; err != nil {
		return false, err
	}
	// Only what is typed after the question answers it.
	u.deps.flushInput()
	answer, complete, err := readLine(u.deps.stdin)
	if err != nil {
		return false, fmt.Errorf("read the answer: %w", err)
	}
	if !complete {
		// End of input: end the prompt line.
		u.out.printf("\n")
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return true, nil
	}
	return false, nil
}

// maxAnswer bounds how much of an answer readLine keeps.
const maxAnswer = 64

// readLine reads one line from r, one byte at a time so that nothing after
// it is consumed: the programs run next read the same stdin. It keeps the
// first maxAnswer bytes. complete is false when the input ended before a
// newline.
func readLine(r io.Reader) (line string, complete bool, err error) {
	if r == nil {
		return "", false, nil
	}
	var kept []byte
	buf := make([]byte, 1)
	for {
		n, err := r.Read(buf)
		if n == 1 {
			if buf[0] == '\n' {
				return string(kept), true, nil
			}
			if len(kept) < maxAnswer {
				kept = append(kept, buf[0])
			}
		}
		if errors.Is(err, io.EOF) {
			return string(kept), false, nil
		}
		if err != nil {
			return string(kept), false, err
		}
	}
}
