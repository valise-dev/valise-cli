package cli

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/termsafe"
	"github.com/valise-dev/valise-cli/internal/userconf"
)

// cloneHint is the hint of a clone that failed: only public repositories
// clone.
const cloneHint = "unpack clones public https repositories only, without credentials; for a private one, " +
	"clone it yourself and set [dotfiles] source to its path, then run 'valise unpack' again"

// applyDotfiles applies the plan of [dotfiles]: first the clone, when the
// source is an https:// URL not cloned yet, after its own confirmation;
// then the links or copies. After a clone, the dotfiles and the sections
// after them are planned again and shown, and in a terminal confirmed
// again (unless --yes) when there is something to place or they changed.
// A clone left out or declined places nothing, and unpack goes on with
// the sections after it, as planned.
func (u *unpacker) applyDotfiles() error {
	d := u.planned.plan.Dotfiles
	if d == nil {
		return nil
	}
	if d.Clone != nil {
		cloned, err := u.cloneDotfiles(d.Clone)
		if err != nil || !cloned {
			return err
		}
		if err := u.planAfterClone(); err != nil {
			return err
		}
		d = u.planned.plan.Dotfiles
		if u.interrupted() != nil {
			u.printNotDone("Interrupted.")
			return u.interruptedFailure(u.notApplied())
		}
	}
	return u.placeDotfiles(d)
}

// cloneDotfiles confirms and makes the clone c: git clones into a new
// directory next to ~/.dotfiles, which is renamed into place once it is
// checked, or removed when git fails or a signal stops it. cloned is false
// when the clone was left out (no terminal, no --allow-dotfiles-clone) or
// declined: the dotfiles are then not placed.
func (u *unpacker) cloneDotfiles(c *userconf.Clone) (cloned bool, err error) {
	url, shown := termsafe.Escape(c.URL), termsafe.Escape(c.Shown)
	if !u.interactive && !u.opts.allowDotfilesClone {
		u.errOut.printf("warning: dotfiles: %s not cloned: standard input is not a terminal; pass --allow-dotfiles-clone "+
			"to clone it; the dotfiles were not placed\n", url)
		u.done("dotfiles")
		return false, u.writeErr()
	}
	git := c.Git
	if git == "" {
		if git, err = userconf.FindCloneGit(u.deps.runner); err != nil {
			u.printNotDone("Stopped: the dotfiles were not cloned.")
			return false, &failure{
				code: ExitError,
				err:  fmt.Errorf("dotfiles: cannot find git to clone the dotfiles: %w; no hook was run", err),
				hint: rootProgramsHint,
			}
		}
	}
	if u.interactive {
		ok, err := u.confirmClone(c, git)
		if err != nil || !ok {
			return false, err
		}
	}
	if err := u.writeErr(); err != nil {
		return false, err
	}
	var environ []string
	if u.deps.environ != nil {
		environ = u.deps.environ()
	}
	run, err := userconf.StartClone(c, git, environ, u.planned.user, u.deps.userMachine, u.deps.userWriter)
	if err != nil {
		u.printNotDone("Stopped: the dotfiles were not cloned.")
		return false, &failure{
			code: ExitError,
			err:  fmt.Errorf("dotfiles: %w; no hook was run", err),
			hint: "fix the problem and run 'valise unpack' again",
		}
	}
	u.out.printf("\n==> git clone %s %s\n", url, shown)
	if err := u.writeErr(); err != nil {
		return false, withAbort(err, run.Abort(u.deps.userWriter))
	}
	err = u.execEnv(nil, "", run.Command.Env, run.Command.Path, run.Command.Args...)
	if u.noteExit(err) != nil {
		abortErr := run.Abort(u.deps.userWriter)
		u.printNotDone("Interrupted while cloning the dotfiles.")
		return false, withAbort(u.interruptedFailure("the dotfiles were not cloned"), abortErr)
	}
	if err != nil {
		abortErr := run.Abort(u.deps.userWriter)
		u.printNotDone("Stopped: the dotfiles could not be cloned.")
		return false, withAbort(&failure{
			code: ExitError,
			err:  fmt.Errorf("dotfiles: git clone %s: %w; %s was not created and no hook was run", c.URL, err, c.Shown),
			hint: cloneHint,
		}, abortErr)
	}
	if err := run.Finish(u.planned.user, u.deps.userMachine, u.deps.userWriter); err != nil {
		abortErr := run.Abort(u.deps.userWriter)
		u.printNotDone("Stopped: the clone of the dotfiles was not kept.")
		return false, withAbort(&failure{
			code: ExitError,
			err:  fmt.Errorf("dotfiles: %w; the clone was removed and no hook was run", err),
			hint: "fix the problem and run 'valise unpack' again",
		}, abortErr)
	}
	return true, nil
}

// confirmClone shows the clone c, made with the git at git, and asks for
// its own confirmation, which --yes and --allow-dotfiles-clone do not
// skip.
func (u *unpacker) confirmClone(c *userconf.Clone, git string) (bool, error) {
	u.out.printf("\nClone of the dotfiles (dotfiles.source), as your user, without sudo:\n")
	u.out.printf("  %s clone %s %s\n", termsafe.Escape(git), termsafe.Escape(c.URL), termsafe.Escape(c.Shown))
	u.out.printf("  Public https repositories only: no credential helper, no prompt, no hooks, no submodules.\n")
	if err := u.writeErr(); err != nil {
		return false, err
	}
	ok, err := u.confirm("Clone this repository?")
	if errors.Is(err, errInterrupted) {
		u.printNotDone("Interrupted. The dotfiles were not cloned.")
		return false, u.interruptedFailure("the dotfiles were not cloned")
	}
	if err != nil {
		return false, err
	}
	if !ok {
		u.out.printf("Clone skipped; the dotfiles were not placed.\n")
		u.done("dotfiles")
	}
	return ok, nil
}

// withAbort adds to err the failure to remove the directory of a clone
// that was not kept, if any.
func withAbort(err, abortErr error) error {
	if abortErr == nil {
		return err
	}
	if f, ok := errors.AsType[*failure](err); ok {
		return &failure{code: f.code, err: fmt.Errorf("%w; %w", f.err, abortErr), hint: f.hint}
	}
	return fmt.Errorf("%w; %w", err, abortErr)
}

// planAfterClone plans the dotfiles, folders, env_vars, git and which mise
// tools are left out again now that the dotfiles are cloned, shows the dotfiles and the sections that
// changed, and in a terminal, unless --yes, asks again when there is
// something to place or a section changed. A plan with errors stops
// unpack; declining returns errCancelled.
func (u *unpacker) planAfterClone() error {
	shown := u.planned.plan
	pl, problems := plan.ConfigureAfterClone(shown, u.planned.manifest, u.planned.user, u.deps.userMachine, u.deps.runner)
	printDotfiles(u.out, pl)
	changed := false
	if !reflect.DeepEqual(shown.Folders, pl.Folders) {
		changed = true
		printFolders(u.out, pl.Folders)
	}
	if !reflect.DeepEqual(shown.Env, pl.Env) {
		changed = true
		printEnv(u.out, pl.Env, promptFor(u.interactive))
	}
	if !reflect.DeepEqual(shown.Git, pl.Git) {
		changed = true
		printGit(u.out, pl.Git)
	}
	if !reflect.DeepEqual(shown.Mise, pl.Mise) {
		// The dotfiles write the mise configuration: its tools are no
		// longer known to be there.
		changed = true
		printMisePlan(u.out, pl.Mise)
	}
	if reportProblems(u.errOut, problems) {
		u.printNotDone("Stopped: the plan made again after the clone of the dotfiles has errors.")
		return &failure{
			code: ExitPlanErrors,
			err: fmt.Errorf("the plan after the clone has errors; the clone stays in %s, nothing else was changed and no hook was run",
				shown.Dotfiles.Clone.Shown),
			hint: "fix the errors and run 'valise unpack' again",
		}
	}
	u.planned.plan = pl
	u.later = laterSections(pl)
	if !u.interactive || u.opts.yes || (!pl.Dotfiles.Changes() && !changed) {
		return u.writeErr()
	}
	if err := u.writeErr(); err != nil {
		return err
	}
	ok, err := u.confirm("Place these dotfiles and apply the rest of the plan?")
	if errors.Is(err, errInterrupted) {
		u.printNotDone("Interrupted after the clone of the dotfiles.")
		return u.interruptedFailure(u.notApplied())
	}
	if err != nil {
		return err
	}
	if !ok {
		u.out.printf("Cancelled after the clone; it stays in %s.", termsafe.Escape(shown.Dotfiles.Clone.Shown))
		if len(u.later) > 0 {
			u.out.printf(" Not done: %s.", strings.Join(u.later, ", "))
		}
		u.out.printf("\n")
		return errCancelled
	}
	return nil
}

// promptFor returns how the secrets of env_vars are asked: in the
// terminal, or not at all.
func promptFor(interactive bool) secretPrompt {
	if interactive {
		return promptTerminal
	}
	return promptNone
}

// placeDotfiles writes the links or copies of d that are not in place,
// moving aside first the files they replace, and says how many were
// already in place. When one fails, the others are still placed, and
// unpack stops.
func (u *unpacker) placeDotfiles(d *userconf.Dotfiles) error {
	results := userconf.ApplyDotfiles(d, u.deps.currentTime(), u.planned.user, u.deps.userMachine, u.deps.userWriter)
	failed, inPlace := 0, 0
	for _, r := range results {
		it := r.Item
		switch {
		case r.Err != nil:
			failed++
			u.errOut.printf("error: dotfiles: %s\n", termsafe.Escape(r.Err.Error()))
		case r.Written:
			if r.Backup != "" {
				u.out.printf("\n==> back up %s to %s\n", termsafe.Escape(it.Shown), termsafe.Escape(homeShown(d.Home, r.Backup)))
			} else {
				u.out.printf("\n")
			}
			if d.Mode == manifest.DotfilesCopy {
				u.out.printf("==> copy %s to %s\n", termsafe.Escape(shownIn(d, it.File)), termsafe.Escape(it.Shown))
			} else {
				u.out.printf("==> link %s -> %s\n", termsafe.Escape(it.Shown), termsafe.Escape(shownIn(d, it.Path)))
			}
		default:
			inPlace++
		}
	}
	if inPlace > 0 {
		u.out.printf("\ndotfiles: %s already in place; not written\n", plural(inPlace, "file"))
	}
	u.done("dotfiles")
	if failed == 0 {
		return nil
	}
	u.printNotDone(fmt.Sprintf("Stopped: %s could not be placed.", plural(failed, "dotfile")))
	return &failure{
		code: ExitError,
		err:  fmt.Errorf("%s could not be placed; %s, and no hook was run", plural(failed, "dotfile"), u.notApplied()),
		hint: "fix the problem and run 'valise unpack' again",
	}
}

// homeShown returns p with ~ for the home directory home, for display.
func homeShown(home, p string) string {
	if rel, ok := strings.CutPrefix(p, home+"/"); ok {
		return "~/" + rel
	}
	return p
}
