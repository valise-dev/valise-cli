package packing

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/shellquote"
)

// KnownEnvVars are the only variables of the process environment that
// pack reads into [env_vars]: editors and pagers, locale and time zone,
// and where language toolchains keep their files. Nothing else of the
// environment is ever read: PATH and variables such as *_TOKEN or
// DOCKER_HOST may hold secrets, hosts or machine-specific paths.
// Variables the user wants beyond these go in the valise block of the rc
// file (see ReadEnvVars).
var KnownEnvVars = []string{
	"EDITOR", "VISUAL", "PAGER", "MANPAGER",
	"LANG", "LANGUAGE", "LC_ALL", "LC_CTYPE", "LC_MESSAGES", "LC_TIME", "LC_NUMERIC", "LC_COLLATE", "LC_MONETARY",
	"TZ",
	"GOPATH", "GOBIN", "GOPROXY", "GOPRIVATE", "GOFLAGS",
	"PNPM_HOME", "NPM_CONFIG_PREFIX",
	"PYENV_ROOT", "PIPX_HOME",
	"CARGO_HOME", "RUSTUP_HOME",
	"JAVA_HOME",
}

// secretNameWords mark a variable whose value is a secret by its name,
// whatever the value looks like: a name that holds one of them, ignoring
// case, or ends with one of secretNameSuffixes, is written as the marker
// ${secret:NAME}. notSecretNames are the exceptions: GOPRIVATE lists
// module paths, not a secret.
var (
	secretNameWords = []string{
		"TOKEN", "SECRET", "PASSWORD", "PASSWD", "PASSPHRASE", "CREDENTIAL", "PRIVATE", "AUTH",
		"API_KEY", "APIKEY", "ACCESS_KEY",
	}
	secretNameSuffixes = []string{"_KEY", "_PASS", "_PWD"}
	notSecretNames     = []string{"GOPRIVATE"}
)

// IsSecretName reports whether the variable name says that its value is
// a secret (secretNameWords).
func IsSecretName(name string) bool {
	up := strings.ToUpper(name)
	if slices.Contains(notSecretNames, up) {
		return false
	}
	return slices.ContainsFunc(secretNameWords, func(w string) bool { return strings.Contains(up, w) }) ||
		slices.ContainsFunc(secretNameSuffixes, func(s string) bool { return strings.HasSuffix(up, s) })
}

// The lines that open and close the block of an rc file that valise
// manages.
const (
	BlockStart = "# >>> valise >>>"
	BlockEnd   = "# <<< valise <<<"
)

// MaxRCSize is the largest rc file pack reads, in bytes.
const MaxRCSize = 1 << 20

// errRCTooLarge is returned for an rc file larger than MaxRCSize.
var errRCTooLarge = fmt.Errorf("larger than %d bytes", MaxRCSize)

// ReadEnvVars returns the variables pack proposes for [env_vars], as read:
//
//   - from environ, the process environment, only the names of
//     KnownEnvVars, and only those that are not empty;
//   - from the valise block (BlockStart … BlockEnd) of the rc file of the
//     login shell in env.Shell: ~/.bashrc for bash, $ZDOTDIR/.zshrc (or
//     ~/.zshrc) for zsh, $XDG_CONFIG_HOME/fish/config.fish (or
//     ~/.config/fish/config.fish) for fish. A value of the block wins
//     over the environment.
//
// The block is read strictly: only the lines valise would write, export
// NAME='value' for bash and zsh and set -gx NAME 'value' for fish, with
// the quoting of package shellquote. Blank lines and comments are
// skipped; any other line is skipped with a note that never shows it.
// fsys is the file system rooted at "/"; nil reads no file. It runs no
// program and never fails: what cannot be read is noted. Build checks
// the values.
func ReadEnvVars(fsys fs.FS, env Env, environ map[string]string) (map[string]string, []Note) {
	vars := map[string]string{}
	for _, name := range KnownEnvVars {
		if v := environ[name]; v != "" {
			vars[name] = v
		}
	}
	rc, fish := rcFile(env)
	if fsys == nil || rc == "" {
		return vars, nil
	}
	data, found, err := readRegular(fsys, rc, MaxRCSize, errRCTooLarge)
	shown := reader{home: path.Clean(env.Home)}.shown(rc)
	switch {
	case err != nil:
		return vars, []Note{{"env", fmt.Sprintf("%s: %s; its valise block is not read", shown, err)}}
	case !found:
		return vars, nil
	}
	block, notes := parseBlock(string(data), fish)
	for i := range notes {
		notes[i].Text = shown + ": " + notes[i].Text
	}
	if len(block) > 0 {
		notes = append(notes, Note{"env", fmt.Sprintf("%s: valise block read (%s)", shown, shownNames(block))})
	}
	maps.Copy(vars, block)
	return vars, notes
}

// shownNames lists the names of vars for the review, sorted, without
// those that look like a secret themselves (as FieldPath), which are
// only counted.
func shownNames(vars map[string]string) string {
	var names []string
	hidden := 0
	for _, name := range slices.Sorted(maps.Keys(vars)) {
		if secretReason(name) != "" {
			hidden++
			continue
		}
		names = append(names, name)
	}
	if hidden > 0 {
		names = append(names, fmt.Sprintf("%d name hidden: it looks like a secret", hidden))
	}
	return strings.Join(names, ", ")
}

// rcFile returns the absolute path of the rc file of the login shell in
// env, and whether it is fish; empty when the shell or the home directory
// is not known.
func rcFile(env Env) (file string, fish bool) {
	if env.Home == "" || !path.IsAbs(env.Home) {
		return "", false
	}
	home := path.Clean(env.Home)
	switch path.Base(env.Shell) {
	case "bash":
		return path.Join(home, ".bashrc"), false
	case "zsh":
		dir := home
		if env.ZDotDir != "" && path.IsAbs(env.ZDotDir) {
			dir = path.Clean(env.ZDotDir)
		}
		return path.Join(dir, ".zshrc"), false
	case "fish":
		config := path.Join(home, ".config")
		if env.XDGConfigHome != "" && path.IsAbs(env.XDGConfigHome) {
			config = path.Clean(env.XDGConfigHome)
		}
		return path.Join(config, "fish", "config.fish"), true
	}
	return "", false
}

// errNotUnderstood is a line of the block that is not one valise writes.
var errNotUnderstood = errors.New("not understood")

// parseBlock returns the variables of the first valise block of rc, the
// later of two with the same name winning, and notes about the lines it
// skipped, numbered from 1 for the first line inside the block.
func parseBlock(rc string, fish bool) (map[string]string, []Note) {
	lines := strings.Split(strings.ReplaceAll(rc, "\r\n", "\n"), "\n")
	start := slices.IndexFunc(lines, func(l string) bool { return strings.TrimSpace(l) == BlockStart })
	if start < 0 {
		return nil, nil
	}
	vars := map[string]string{}
	var notes []Note
	for i, line := range lines[start+1:] {
		line = strings.TrimSpace(line)
		switch {
		case line == BlockEnd:
			if slices.ContainsFunc(lines[start+i+2:], func(l string) bool { return strings.TrimSpace(l) == BlockStart }) {
				notes = append(notes, Note{"env", "more than one valise block; only the first is read"})
			}
			return vars, notes
		case line == "" || (strings.HasPrefix(line, "#") && line != BlockStart):
			continue
		}
		name, value, err := parseLine(line, fish)
		if err != nil {
			notes = append(notes, Note{"env", fmt.Sprintf("line %d of the valise block not understood; skipped", i+1)})
			continue
		}
		vars[name] = value
	}
	return nil, []Note{{"env", "the valise block has no end line (" + BlockEnd + "); not read"}}
}

// parseLine returns the variable a line of the block sets: export
// NAME='value' for sh, set -gx NAME 'value' for fish.
func parseLine(line string, fish bool) (name, value string, err error) {
	var word string
	if fish {
		rest, ok := strings.CutPrefix(line, "set -gx ")
		if !ok {
			return "", "", errNotUnderstood
		}
		name, word, ok = strings.Cut(rest, " ")
		if !ok {
			return "", "", errNotUnderstood
		}
		value, err = shellquote.UnquoteFish(word)
	} else {
		rest, ok := strings.CutPrefix(line, "export ")
		if !ok {
			return "", "", errNotUnderstood
		}
		name, word, ok = strings.Cut(rest, "=")
		if !ok {
			return "", "", errNotUnderstood
		}
		value, err = shellquote.Unquote(word)
	}
	if err != nil || !manifest.EnvNamePattern.MatchString(name) {
		return "", "", errNotUnderstood
	}
	return name, value, nil
}
