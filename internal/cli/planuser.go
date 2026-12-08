package cli

import (
	"fmt"
	"strings"
	"unicode/utf8"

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

// printEnv writes the plan of env_vars: the lines of the valise block,
// the variables it no longer sets and what happens to the rc file, then
// the risky variables apart, with why each is risky. Secret markers are
// shown as written, never a value.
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
	out.printf("\nEnvironment variables (env_vars), in the valise block of %s, written as your user:\n", shown)
	printEnvLines(out, plain, env, prompt, func(userconf.EnvVar) string { return "" })
	if len(plain) == 0 {
		out.printf("  (only the risky variables below)\n")
	}
	if len(env.Removed) > 0 {
		out.printf("  No longer set, removed from the block: %s\n", termsafe.Escape(strings.Join(env.Removed, ", ")))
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
