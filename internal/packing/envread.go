package packing

import (
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/valise-dev/valise-cli/internal/rcblock"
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

// rcLimit is the size limit of an rc file: rcblock.MaxSize.
var rcLimit = sizeLimit{max: rcblock.MaxSize, tooLarge: fmt.Errorf("larger than %d bytes", rcblock.MaxSize)}

// ReadEnvVars returns the variables pack proposes for [env_vars], as read:
//
//   - from environ, the process environment, only the names of
//     KnownEnvVars, and only those that are not empty;
//   - from the valise block (rcblock.Start … rcblock.End) of the rc file of the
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
	rc, syn, ok := rcblock.Locate(rcblock.Env(env))
	if fsys == nil || !ok {
		return vars, nil
	}
	data, found, err := readRegular(fsys, rc, rcLimit)
	shown := reader{home: path.Clean(env.Home)}.shown(rc)
	switch {
	case err != nil:
		return vars, []Note{{"env", fmt.Sprintf("%s: %s; its valise block is not read", shown, err)}}
	case !found:
		return vars, nil
	}
	parsed, texts := rcblock.Parse(string(data), syn)
	block := parsed.Vars
	notes := make([]Note, 0, len(texts)+1)
	for _, text := range texts {
		notes = append(notes, Note{"env", shown + ": " + text})
	}
	if len(block) > 0 {
		notes = append(notes, Note{"env", fmt.Sprintf("%s: valise block read (%s)", shown, shownNames(block))})
	}
	maps.Copy(vars, block)
	if len(notes) == 0 {
		return vars, nil
	}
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
