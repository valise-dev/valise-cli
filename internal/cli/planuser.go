package cli

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/valise-dev/valise-cli/internal/dotfiles"
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/termsafe"
	"github.com/valise-dev/valise-cli/internal/userconf"
)

// secretPrompt says whether unpack will ask the secrets of env_vars.
type secretPrompt int

const (
	// promptUnknown is for plan: unpack may run with or without a
	// terminal.
	promptUnknown secretPrompt = iota
	// promptTerminal means unpack asks the secrets in the terminal.
	promptTerminal
	// promptNone means unpack has no terminal: the secrets are not asked
	// and the variables that use them are left out.
	promptNone
)

// askedNote follows a variable whose value holds a secret marker.
func (p secretPrompt) askedNote() string {
	switch p {
	case promptNone:
		return "(${secret:...} not asked without a terminal: left out)"
	case promptTerminal:
		return "(${secret:...} asked during unpack, never shown)"
	}
	return "(${secret:...} asked during unpack in a terminal, never shown; left out without one)"
}

// printFolders writes the folders of the plan: the ones to create and
// the ones already there, with where a symbolic link leads. Paths come
// from the manifest and the machine: they are escaped.
func printFolders(out *lineWriter, folders []userconf.Folder) {
	if len(folders) == 0 {
		return
	}
	out.printf("\nFolders (folders), created as your user, without sudo:\n")
	for _, f := range folders {
		state := "create "
		if f.State == userconf.FolderExists {
			state = "present"
		}
		line := termsafe.Escape(f.Path)
		if f.Resolved != f.Path {
			line += " -> " + termsafe.Escape(f.Resolved)
		}
		out.printf("  %s  %s\n", state, line)
	}
}

// printEnv writes the plan of the valise block: the lines of env_vars,
// the line that activates mise ([mise]), the variables it no longer sets
// and what happens to the rc file, then the risky variables apart, with
// why each is risky. Secret markers are shown as written, never a value.
func printEnv(out *lineWriter, env *userconf.Env, prompt secretPrompt) {
	if env == nil || env.Target == "" {
		return
	}
	var plain, risky []userconf.EnvVar
	for _, v := range env.Vars {
		if v.Risky != "" {
			risky = append(risky, v)
		} else {
			plain = append(plain, v)
		}
	}
	shown := termsafe.Escape(env.Shown)
	if len(env.Vars) > 0 {
		out.printf("\nEnvironment variables (env_vars), in the valise block of %s, written as your user:\n", shown)
	} else {
		out.printf("\nThe valise block of %s, written as your user:\n", shown)
	}
	printEnvLines(out, plain, env, prompt, func(userconf.EnvVar) string { return "" })
	if env.Activation != "" {
		out.printf("  %s  (activates mise, for [mise])\n", termsafe.Escape(env.Activation))
	} else if len(plain) == 0 {
		out.printf("  (only the risky variables below)\n")
	}
	if len(env.Removed) > 0 {
		out.printf("  No longer set, removed from the block: %s\n", termsafe.Escape(strings.Join(env.Removed, ", ")))
	}
	if env.ActivationRemoved {
		out.printf("  The line that activates mise is removed from the block.\n")
	}
	out.printf("  %s\n", envStateText(env, shown, prompt))
	if len(risky) > 0 {
		out.printf("\nRisky variables (env_vars), shown as written; unpack asks a separate confirmation, " +
			"or needs --allow-risky-env without a terminal, before writing them:\n")
		printEnvLines(out, risky, env, prompt, func(v userconf.EnvVar) string { return "(" + v.Risky + ")" })
	}
}

// printEnvLines writes the line of the block of each of vars, aligned,
// followed by note(v) and by askedNote for a value with a secret.
func printEnvLines(out *lineWriter, vars []userconf.EnvVar, env *userconf.Env, prompt secretPrompt, note func(userconf.EnvVar) string) {
	type row struct{ line, note string }
	rows := make([]row, 0, len(vars))
	width := 0
	for _, v := range vars {
		line := termsafe.Escape(v.Shown(env.Syntax))
		notes := []string{}
		if n := note(v); n != "" {
			notes = append(notes, termsafe.Escape(n))
		}
		if len(v.Secrets) > 0 {
			notes = append(notes, prompt.askedNote())
		}
		r := row{line: line, note: strings.Join(notes, " ")}
		if r.note != "" {
			width = max(width, utf8.RuneCountInString(line))
		}
		rows = append(rows, r)
	}
	for _, r := range rows {
		if r.note == "" {
			out.printf("  %s\n", r.line)
			continue
		}
		out.printf("  %-*s  %s\n", width, r.line, r.note)
	}
}

// envStateText says what unpack does with the rc file of env; shown is
// its escaped path.
func envStateText(env *userconf.Env, shown string, prompt secretPrompt) string {
	switch env.State {
	case userconf.EnvCreateFile:
		mode := "mode 0644"
		if env.HasSecrets() && prompt != promptNone {
			mode = "mode 0600 when a secret is written to it, else 0644"
		}
		return fmt.Sprintf("%s does not exist: unpack creates it with this block (%s).", shown, mode)
	case userconf.EnvAppend:
		return fmt.Sprintf("unpack adds this block at the end of %s; the rest of the file is kept as it is.", shown)
	case userconf.EnvUnchanged:
		if len(env.Vars) == 0 {
			return fmt.Sprintf("The valise block of %s already activates mise: nothing to write.", shown)
		}
		return fmt.Sprintf("The valise block of %s already holds these variables: nothing to write.", shown)
	case userconf.EnvAfterSecrets:
		switch prompt {
		case promptNone:
			return fmt.Sprintf("unpack replaces the valise block of %s; without a terminal the secrets are not asked, and "+
				"the variables that use them keep the value they have in the block, if any. The rest of the file is kept as it is.", shown)
		case promptTerminal:
			return fmt.Sprintf("unpack replaces the valise block of %s, unless the secrets you enter leave it as it is; "+
				"the rest of the file is kept as it is.", shown)
		}
		return fmt.Sprintf("unpack replaces the valise block of %s, unless the secrets entered leave it as it is "+
			"(without a terminal they are not asked, and the variables that use them are left out); "+
			"the rest of the file is kept as it is.", shown)
	default:
		return fmt.Sprintf("unpack replaces the valise block of %s; the rest of the file is kept as it is.", shown)
	}
}

// printShell writes the plan of the login shell: the change and the
// command that makes it, as root, or that it is already the one asked
// for. The paths come from /etc/passwd and /etc/shells: they are escaped.
func printShell(out *lineWriter, sh *plan.LoginShell) {
	if sh == nil {
		return
	}
	current, target := termsafe.Escape(sh.Current), termsafe.Escape(sh.Path)
	switch sh.State {
	case plan.ShellUnchanged:
		out.printf("\nLogin shell (shell.default):\n  already %s (%s)\n", termsafe.Escape(sh.Name), current)
	case plan.ShellAfterInstall:
		name := termsafe.Escape(sh.Name)
		out.printf("\nLogin shell (shell.default), with sudo, after installing %s:\n", name)
		out.printf("  %s -> %s (%s)\n", current, target, termsafe.Escape(sh.Command.String()))
		out.printf("  The path is read again from %s once %s is installed; unpack stops if it is not listed there.\n",
			plan.EtcShells, name)
	default:
		out.printf("\nLogin shell (shell.default), with sudo:\n")
		out.printf("  %s -> %s (%s)\n", current, target, termsafe.Escape(sh.Command.String()))
	}
}

// printGit writes the plan of [git]: each value with the one it
// replaces, and what happens to the git configuration file. Values come
// from the manifest and the file: they are quoted and escaped.
func printGit(out *lineWriter, g *userconf.Git) {
	if g == nil || g.Target == "" {
		return
	}
	shown := termsafe.Escape(g.Shown)
	out.printf("\nGit (git), in %s, written as your user, without sudo:\n", shown)
	for _, k := range g.Keys {
		want := termsafe.Escape(strconv.Quote(k.Want))
		switch {
		case !k.HasCurrent:
			out.printf("  %s: (not set) -> %s\n", termsafe.Escape(k.Variable()), want)
		case k.Current == k.Want:
			out.printf("  %s: %s (unchanged)\n", termsafe.Escape(k.Variable()), want)
		default:
			out.printf("  %s: %s -> %s\n", termsafe.Escape(k.Variable()), termsafe.Escape(strconv.Quote(k.Current)), want)
		}
	}
	switch g.State {
	case userconf.GitCreateFile:
		out.printf("  %s does not exist: unpack creates it (mode 0644).\n", shown)
	case userconf.GitUnchanged:
		out.printf("  %s already holds these values: nothing to write.\n", shown)
	default:
		out.printf("  unpack changes only these lines of %s; the rest of the file is kept as it is.\n", shown)
	}
}

// backupShown is where the files the dotfiles replace go, for display.
const backupShown = "~/" + dotfiles.BackupRoot + "/<timestamp>/"

// printDotfiles writes the plan of [dotfiles]: the source and the mode,
// the clone to make first, the links or copies to write (the files they
// replace apart, with where they go), how many are already in place, and
// a note when env_vars or git then write into the dotfiles repository.
// The source and the paths come from the manifest, the tree and the
// machine: they are escaped.
func printDotfiles(out *lineWriter, pl plan.Plan) {
	d := pl.Dotfiles
	if d == nil {
		return
	}
	out.printf("\nDotfiles (dotfiles), from %s, %s mode, placed as your user, without sudo:\n",
		termsafe.Escape(d.Source), termsafe.Escape(string(d.Mode)))
	if d.Root == "" {
		out.printf("  nothing placed; see the problems of the plan.\n")
		return
	}
	if c := d.Clone; c != nil {
		git := "git, found after installing it"
		if !c.GitAfterInstall {
			git = termsafe.Escape(c.Git)
		}
		out.printf("  clone  %s into %s with %s\n", termsafe.Escape(c.URL), termsafe.Escape(c.Shown), git)
		out.printf("  Public https repositories only: no credential helper, no prompt, no hooks, no submodules. unpack asks a " +
			"separate confirmation, or needs --allow-dotfiles-clone without a terminal, before cloning; " +
			"the files to place are planned after the clone.\n")
		return
	}
	var placed, replaced []userconf.DotfileItem
	inPlace := 0
	for _, it := range d.Items {
		switch it.State {
		case dotfiles.DotLink, dotfiles.DotCopy:
			placed = append(placed, it)
		case dotfiles.DotReplace:
			replaced = append(replaced, it)
		default:
			inPlace++
		}
	}
	for _, it := range placed {
		out.printf("  %s\n", dotfileLine(d, it))
	}
	for _, it := range replaced {
		out.printf("  %s (replaces the file there)\n", dotfileLine(d, it))
	}
	if len(replaced) > 0 {
		out.printf("  The files replaced are moved first to %s (mode 0700), under their path in the home directory.\n",
			termsafe.Escape(backupShown))
	}
	switch {
	case len(d.Items) == 0:
		out.printf("  no file to place.\n")
	case inPlace > 0:
		out.printf("  %s already in place.\n", plural(inPlace, "file"))
	}
	if pl.Env != nil && d.InSource(pl.Env.Target) {
		out.printf("  Note: env_vars writes into the dotfiles repository: %s is %s.\n",
			termsafe.Escape(pl.Env.Shown), termsafe.Escape(shownIn(d, pl.Env.Target)))
	}
	if pl.Git != nil && d.InSource(pl.Git.Target) {
		out.printf("  Note: git writes into the dotfiles repository: %s is %s.\n",
			termsafe.Escape(pl.Git.Shown), termsafe.Escape(shownIn(d, pl.Git.Target)))
	}
}

// dotfileLine is an item of d to write, escaped: "link  ~/.bashrc ->
// ~/.dotfiles/.bashrc" or "copy  ~/.bashrc from ~/.dotfiles/.bashrc
// (mode 0644)".
func dotfileLine(d *userconf.Dotfiles, it userconf.DotfileItem) string {
	shown := termsafe.Escape(it.Shown)
	if d.Mode == manifest.DotfilesCopy {
		return fmt.Sprintf("copy  %s from %s (mode %04o)", shown, termsafe.Escape(shownIn(d, it.File)), it.Mode.Perm())
	}
	return fmt.Sprintf("link  %s -> %s", shown, termsafe.Escape(shownIn(d, it.Path)))
}

// shownIn returns the path p of the dotfiles tree of d for display: from
// d.Shown, which has ~ for the home directory.
func shownIn(d *userconf.Dotfiles, p string) string {
	if rel, ok := strings.CutPrefix(p, d.Root+"/"); ok {
		return d.Shown + "/" + rel
	}
	return p
}

// printAfterClone notes, after the section just printed when shown is
// true, that it is planned again after the clone of the dotfiles, which
// may place its file.
func printAfterClone(out *lineWriter, pl plan.Plan, shown bool) {
	if shown && pl.Dotfiles != nil && pl.Dotfiles.Clone != nil {
		out.printf("  Planned again after the clone of the dotfiles, which may place this file; unpack shows it again " +
			"if it changes.\n")
	}
}
