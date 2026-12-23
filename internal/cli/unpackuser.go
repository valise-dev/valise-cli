package cli

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/termsafe"
	"github.com/valise-dev/valise-cli/internal/userconf"
)

// laterSections names the sections of pl that unpack applies after the
// steps, as the user: "dotfiles" when a clone or a dotfile is to be
// made, "folders" when one is to be created, "env_vars" when the rc file
// may change, "git" when the git configuration file changes, "mise" when
// tools are installed with mise.
func laterSections(pl plan.Plan) []string {
	var later []string
	if pl.Dotfiles.Changes() {
		later = append(later, "dotfiles")
	}
	if pl.FoldersToCreate() > 0 {
		later = append(later, "folders")
	}
	if pl.Env != nil && pl.Env.State != userconf.EnvUnchanged {
		later = append(later, "env_vars")
	}
	if pl.Git != nil && pl.Git.State != userconf.GitUnchanged {
		later = append(later, "git")
	}
	if pl.Mise.HasChanges() {
		later = append(later, "mise")
	}
	return later
}

// applyUserConfig places the dotfiles (after cloning them, when their
// source is an https:// URL not cloned yet), creates the folders, writes
// the valise block of the rc file, sets the values of [git], then installs
// the tools of [mise], as the user and never with sudo: the steps that
// needed sudo are done and its credentials dropped. A failure stops
// unpack before the sections after it and the hooks.
func (u *unpacker) applyUserConfig() error {
	pl := u.planned.plan
	if pl.Dotfiles == nil && len(pl.Folders) == 0 && pl.Env == nil && pl.Git == nil && !pl.Mise.HasChanges() {
		return nil
	}
	if u.interrupted() != nil {
		u.printNotDone("Interrupted.")
		return u.interruptedFailure(u.notApplied())
	}
	if err := u.applyDotfiles(); err != nil {
		return err
	}
	// The clone of the dotfiles plans the sections after it again.
	pl = u.planned.plan
	if u.interrupted() != nil {
		u.printNotDone("Interrupted.")
		return u.interruptedFailure(u.notApplied())
	}
	if err := u.applyFolders(pl.Folders); err != nil {
		return err
	}
	if u.interrupted() != nil {
		u.printNotDone("Interrupted.")
		return u.interruptedFailure(u.notApplied())
	}
	if err := u.findMise(); err != nil {
		return err
	}
	if err := u.applyEnv(pl.Env); err != nil {
		return err
	}
	if u.interrupted() != nil {
		u.printNotDone("Interrupted.")
		return u.interruptedFailure(u.notApplied())
	}
	if err := u.applyGit(pl.Git); err != nil {
		return err
	}
	return u.applyMise(pl.Mise)
}

// notApplied says which sections of u.later were not applied, as "not
// applied: env_vars, git", for an interruption.
func (u *unpacker) notApplied() string {
	if len(u.later) == 0 {
		return "nothing more was changed"
	}
	return "not applied: " + strings.Join(u.later, ", ")
}

// notWritten says what applyFolders leaves unwritten when it fails: the
// environment variables, and the git values when [git] changes the git
// configuration file.
func (u *unpacker) notWritten() string {
	if !slices.Contains(u.later, "git") {
		return "the environment variables were not written"
	}
	if slices.Contains(u.later, "env_vars") {
		return "the environment variables and the git values were not written"
	}
	return "the git values were not written"
}

// done removes section from the sections not applied yet.
func (u *unpacker) done(section string) {
	u.later = slices.DeleteFunc(u.later, func(s string) bool { return s == section })
}

// applyGit sets the values of [git] in the git configuration file, which
// is checked and read again first.
func (u *unpacker) applyGit(g *userconf.Git) error {
	if g == nil {
		return nil
	}
	shown := termsafe.Escape(g.Shown)
	changed, err := userconf.ApplyGit(g, u.planned.user, u.deps.userMachine, u.deps.userWriter)
	if err != nil {
		u.printNotDone("Stopped: the git values were not written.")
		return &failure{
			code: ExitError,
			err:  fmt.Errorf("git: %w; the file was not changed and no hook was run", err),
			hint: "fix the problem and run 'valise unpack' again",
		}
	}
	u.done("git")
	if !changed {
		u.out.printf("\n%s: already holds the git values; not written\n", shown)
		return nil
	}
	vars := make([]string, len(g.Keys))
	for i, k := range g.Keys {
		vars[i] = k.Variable()
	}
	u.out.printf("\n==> write %s in %s\n", termsafe.Escape(strings.Join(vars, ", ")), shown)
	return nil
}

// printNotDone writes title and the sections not applied, from the first
// of u.later not done yet.
func (u *unpacker) printNotDone(title string) {
	u.out.printf("\n%s", title)
	if len(u.later) > 0 {
		u.out.printf(" Not done: %s.", strings.Join(u.later, ", "))
	}
	u.out.printf("\n")
}

// applyFolders creates the folders that do not exist yet, checking each
// one again, and says which were already there. When one fails, the
// others are still created, and unpack stops.
func (u *unpacker) applyFolders(folders []userconf.Folder) error {
	if len(folders) == 0 {
		return nil
	}
	results := userconf.ApplyFolders(folders, u.planned.user, u.deps.userMachine, u.deps.userWriter)
	failed := 0
	for _, r := range results {
		path := termsafe.Escape(r.Folder.Resolved)
		switch {
		case r.Err != nil:
			failed++
			u.errOut.printf("error: folders.%s: %s\n", termsafe.Escape(manifest.QuoteKey(r.Folder.Name)), termsafe.Escape(r.Err.Error()))
		case r.Created:
			u.out.printf("\n==> mkdir -p %s\n", path)
		default:
			u.out.printf("\n%s: already present\n", path)
		}
	}
	u.done("folders")
	if failed == 0 {
		return nil
	}
	u.printNotDone(fmt.Sprintf("Stopped: %s could not be created.", plural(failed, "folder")))
	return &failure{
		code: ExitError,
		err:  fmt.Errorf("%s could not be created; %s and no hook was run", plural(failed, "folder"), u.notWritten()),
		hint: "fix the problem and run 'valise unpack' again",
	}
}

// applyEnv writes the valise block of the rc file: after the risky
// variables are confirmed and the secrets asked, in a terminal. A
// variable left out keeps the value it has in the block, if any.
func (u *unpacker) applyEnv(env *userconf.Env) error {
	if env == nil {
		return nil
	}
	if len(env.Vars) == 0 && env.Activation == "" {
		// The block only activated mise, which was not found: it is left
		// as it is.
		u.done("env_vars")
		return nil
	}
	include, err := u.confirmRisky(env)
	if err != nil {
		return err
	}
	secrets, err := u.askSecrets(env, include)
	if err != nil {
		return err
	}
	shown := termsafe.Escape(env.Shown)
	result, err := userconf.ApplyEnv(env, userconf.EnvInput{Secrets: secrets, Include: include},
		u.planned.user, u.deps.userMachine, u.deps.userWriter)
	if err != nil {
		u.printNotDone("Stopped: the environment variables were not written.")
		return &failure{
			code: ExitError,
			err:  fmt.Errorf("env_vars: %w; the file was not changed and no hook was run", err),
			hint: "fix the problem and run 'valise unpack' again",
		}
	}
	u.done("env_vars")
	switch result {
	case userconf.EnvNotChanged:
		if len(env.Vars) == 0 {
			u.out.printf("\n%s: the valise block already activates mise; not written\n", shown)
			return nil
		}
		u.out.printf("\n%s: the valise block already holds these variables; not written\n", shown)
		return nil
	case userconf.EnvAllLeftOut:
		u.out.printf("\n%s: nothing written: every variable was left out\n", shown)
		return nil
	case userconf.EnvVarsLeftOut:
		u.out.printf("\n%s: every variable was left out, and the valise block, which activates mise, does not change; "+
			"not written\n", shown)
		return nil
	}
	u.out.printf("\n==> write the valise block of %s\n", shown)
	if len(env.Vars) == 0 {
		u.out.printf("Open a new shell for mise to be activated.\n")
		return nil
	}
	u.out.printf("Open a new shell for the variables to take effect.\n")
	return nil
}

// confirmRisky returns which variables of env to write: in a terminal,
// the risky ones only after their own confirmation, which --yes and
// --allow-risky-env do not skip; without a terminal, only with
// --allow-risky-env, else they are left out with a warning. nil writes
// them all.
func (u *unpacker) confirmRisky(env *userconf.Env) (include func(string) bool, err error) {
	var risky []userconf.EnvVar
	for _, v := range env.Vars {
		if v.Risky != "" {
			risky = append(risky, v)
		}
	}
	if len(risky) == 0 {
		return nil, nil
	}
	names := make([]string, len(risky))
	for i, v := range risky {
		names[i] = v.Name
	}
	skip := func(string) bool { return true }
	if !u.interactive {
		if u.opts.allowRiskyEnv {
			return nil, nil
		}
		u.errOut.printf("warning: env_vars: %s not written (%s): standard input is not a terminal; "+
			"pass --allow-risky-env to write them\n", plural(len(risky), "risky variable"), termsafe.Escape(strings.Join(names, ", ")))
		return exclude(names), u.writeErr()
	}
	u.out.printf("\nRisky variables (env_vars), to write to the valise block of %s:\n", termsafe.Escape(env.Shown))
	printEnvLines(u.out, risky, env, promptTerminal, func(v userconf.EnvVar) string { return "(" + v.Risky + ")" })
	if err := u.writeErr(); err != nil {
		return skip, err
	}
	ok, err := u.confirm("Write these risky variables?")
	if errors.Is(err, errInterrupted) {
		u.printNotDone("Interrupted. The environment variables were not written.")
		return skip, u.interruptedFailure("env_vars were not written")
	}
	if err != nil {
		return skip, err
	}
	if !ok {
		u.out.printf("Risky variables skipped; they keep the value they have in the block, if any.\n")
		return exclude(names), nil
	}
	return nil, nil
}

// exclude returns an include function that leaves out names.
func exclude(names []string) func(string) bool {
	return func(name string) bool { return !slices.Contains(names, name) }
}

// askSecrets asks, in a terminal, the value of each secret that the
// variables to write use, once per name, in order, without echo. Without
// a terminal it asks nothing and warns, for each variable with a secret,
// that it keeps its current value. A value is never printed.
func (u *unpacker) askSecrets(env *userconf.Env, include func(string) bool) (map[string]string, error) {
	var (
		names []string
		vars  []string
	)
	for _, v := range env.Vars {
		if len(v.Secrets) == 0 || (include != nil && !include(v.Name)) {
			continue
		}
		vars = append(vars, v.Name)
		names = append(names, v.Secrets...)
	}
	if len(names) == 0 {
		return nil, nil
	}
	slices.Sort(names)
	names = slices.Compact(names)
	if !u.interactive {
		for _, name := range vars {
			u.errOut.printf("warning: env_vars.%s: not written: its secrets are asked in a terminal, and standard input "+
				"is not one; it keeps the value it has in the block, if any\n", termsafe.Escape(name))
		}
		return nil, u.writeErr()
	}
	u.out.printf("\nSecrets of env_vars, asked once each; what you type is not shown and never printed.\n")
	secrets := map[string]string{}
	for _, name := range names {
		u.out.printf("Value of secret %s (not shown; empty keeps the current value): ", termsafe.Escape(name))
		if err := u.writeErr(); err != nil {
			return nil, err
		}
		if u.interrupted() != nil {
			u.out.printf("\n")
			u.printNotDone("Interrupted. The environment variables were not written.")
			return nil, u.interruptedFailure("env_vars were not written")
		}
		u.deps.flushInput()
		value, interrupted, err := u.readSecretValue()
		// The terminal does not echo the end of the line either.
		u.out.printf("\n")
		switch {
		case interrupted:
			u.printNotDone("Interrupted. The environment variables were not written.")
			return nil, u.interruptedFailure("env_vars were not written")
		case err != nil:
			return nil, &failure{code: ExitError, err: fmt.Errorf("secret %s: %w; the environment variables were not written", name, err)}
		}
		if err := manifest.CheckEnvValue(value); err != nil {
			return nil, &failure{
				code: ExitError,
				err:  fmt.Errorf("secret %s: the value %w; the environment variables were not written", name, err),
				hint: "run 'valise unpack' again and type the value without control characters",
			}
		}
		secrets[name] = value
	}
	return secrets, nil
}

// readSecretValue reads a secret with readSecret, unless a signal arrives
// first: SIGINT, SIGTERM, or while the secret is read SIGQUIT and SIGHUP;
// interrupted is then true and the terminal is put back in the state
// saved before the read started. The read runs in a goroutine that, after
// a signal, stays blocked until the next line; unpack exits right after a
// signal, so nothing else reads stdin.
func (u *unpacker) readSecretValue() (value string, interrupted bool, err error) {
	if u.deps.readSecret == nil || u.deps.saveTerminal == nil {
		return "", false, errNoTerminal
	}
	// Saved here, before the read starts, so that a signal arriving at any
	// time restores the state the terminal had with echo on.
	restore, err := u.deps.saveTerminal()
	if err != nil {
		return "", false, err
	}
	var quit <-chan os.Signal
	if u.deps.quitSignals != nil {
		ch, stop := u.deps.quitSignals()
		defer stop()
		quit = ch
	}
	read := make(chan answer, 1)
	go func() {
		v, err := u.deps.readSecret()
		read <- answer{line: v, err: err}
	}()
	select {
	case a := <-read:
		return a.line, false, a.err
	case sig := <-u.signals:
		u.caught = sig
	case sig := <-quit:
		u.caught = sig
	}
	restore()
	return "", true, nil
}
