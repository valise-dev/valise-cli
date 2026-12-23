package misecfg

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/shellquote"
)

// ErrBadPath is returned by Activation for a mise path that cannot be
// written on a line of a shell rc file.
var ErrBadPath = errors.New("the mise path must be absolute and must not contain control characters")

// ErrUnsupportedShell is returned by Activation for a shell other than
// bash, zsh and fish.
var ErrUnsupportedShell = errors.New("mise activation is supported only for bash, zsh and fish")

// Activation returns the line of the shell rc block that activates mise,
// the program at misePath, in shell:
//
//	bash: eval "$('/usr/bin/mise' activate bash)"
//	zsh:  eval "$('/usr/bin/mise' activate zsh)"
//	fish: '/usr/bin/mise' activate fish | source
//
// The text is fixed by valise; only the path varies, and it is quoted as
// one literal shell word (package shellquote), so nothing in it is
// expanded. misePath must be absolute and free of control, bidirectional
// and invisible characters, which could break the line or hide what it
// runs.
func Activation(shell manifest.ShellName, misePath string) (string, error) {
	if !strings.HasPrefix(misePath, "/") || strings.ContainsFunc(misePath, isUnsafe) {
		return "", ErrBadPath
	}
	switch shell {
	case manifest.ShellBash, manifest.ShellZsh:
		quoted, err := shellquote.Quote(misePath)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf(`eval "$(%s activate %s)"`, quoted, shell), nil
	case manifest.ShellFish:
		quoted, err := shellquote.QuoteFish(misePath)
		if err != nil {
			return "", err
		}
		return quoted + " activate fish | source", nil
	default:
		return "", ErrUnsupportedShell
	}
}

// ParseActivation is the inverse of Activation: it returns the mise path of
// a line Activation returns for shell, and false for any other line. It
// accepts only that exact form, never interpreting shell syntax.
func ParseActivation(shell manifest.ShellName, line string) (string, bool) {
	var word string
	switch shell {
	case manifest.ShellBash, manifest.ShellZsh:
		rest, ok := strings.CutPrefix(line, `eval "$(`)
		if !ok {
			return "", false
		}
		if word, ok = strings.CutSuffix(rest, " activate "+string(shell)+`)"`); !ok {
			return "", false
		}
	case manifest.ShellFish:
		var ok bool
		if word, ok = strings.CutSuffix(line, " activate fish | source"); !ok {
			return "", false
		}
	default:
		return "", false
	}
	unquote := shellquote.Unquote
	if shell == manifest.ShellFish {
		unquote = shellquote.UnquoteFish
	}
	path, err := unquote(word)
	if err != nil {
		return "", false
	}
	if again, err := Activation(shell, path); err != nil || again != line {
		return "", false
	}
	return path, true
}

// isUnsafe reports the characters a mise path may not contain: control
// characters, line and paragraph separators, and invisible format
// characters such as the bidirectional controls.
func isUnsafe(r rune) bool {
	return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp, unicode.Cf)
}
