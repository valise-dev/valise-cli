// Package rcblock reads and writes the block of a shell rc file that
// valise manages: the lines between Start and End, which set the
// variables of [env_vars] and, when [mise] is planned, activate mise. It
// is pure: it works on strings and bytes and never touches the file
// system.
//
// The block holds only lines valise writes: export NAME='value' for sh,
// bash and zsh, set -gx NAME 'value' for fish, each value quoted with
// package shellquote, and after them the line misecfg.Activation returns.
// Parse reads them back strictly, never interpreting shell syntax; Splice
// replaces the block of a file and leaves every byte outside it as it
// was.
package rcblock

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/misecfg"
	"github.com/valise-dev/valise-cli/internal/shellquote"
)

// The lines that open and close the block, and the comment valise writes
// after Start.
const (
	Start   = "# >>> valise >>>"
	End     = "# <<< valise <<<"
	Comment = "# Written by valise unpack; this block is replaced on each unpack."
)

// MaxSize is the largest rc file valise reads or rewrites, in bytes.
const MaxSize = 1 << 20

// Env is what tells the rc file of the user's login shell.
type Env struct {
	// Home is the home directory ($HOME).
	Home string
	// XDGConfigHome is $XDG_CONFIG_HOME, or empty.
	XDGConfigHome string
	// Shell is the login shell ($SHELL).
	Shell string
	// ZDotDir is $ZDOTDIR, where zsh reads .zshrc from, or empty.
	ZDotDir string
}

// Syntax is the language of an rc file.
type Syntax int

// Syntaxes.
const (
	// POSIX is sh, bash and zsh: export NAME='value'.
	POSIX Syntax = iota
	// Fish is fish: set -gx NAME 'value'.
	Fish
)

// Locate returns the absolute path of the rc file of the login shell in
// env and its syntax: ~/.bashrc for bash, $ZDOTDIR/.zshrc (or ~/.zshrc)
// for zsh, $XDG_CONFIG_HOME/fish/config.fish (or
// ~/.config/fish/config.fish) for fish. ok is false when the shell is
// none of those or the home directory is empty or relative.
func Locate(env Env) (file string, syn Syntax, ok bool) {
	if env.Home == "" || !path.IsAbs(env.Home) {
		return "", POSIX, false
	}
	home := path.Clean(env.Home)
	switch path.Base(env.Shell) {
	case "bash":
		return path.Join(home, ".bashrc"), POSIX, true
	case "zsh":
		dir := home
		if env.ZDotDir != "" && path.IsAbs(env.ZDotDir) {
			dir = path.Clean(env.ZDotDir)
		}
		return path.Join(dir, ".zshrc"), POSIX, true
	case "fish":
		config := path.Join(home, ".config")
		if env.XDGConfigHome != "" && path.IsAbs(env.XDGConfigHome) {
			config = path.Clean(env.XDGConfigHome)
		}
		return path.Join(config, "fish", "config.fish"), Fish, true
	}
	return "", POSIX, false
}

// Var is a variable of the block.
type Var struct {
	Name, Value string
}

// Block is what Parse reads from the first block of an rc file.
type Block struct {
	// Vars are the variables set, the later of two lines with the same
	// name winning; nil when there is no complete block.
	Vars map[string]string
	// MisePath is the mise program of the line that activates mise, the
	// later of two winning; empty when the block has none.
	MisePath string
	// Skipped are the lines of the block that are not ones valise
	// writes, numbered from 1 for the first line after Start.
	Skipped []int
	// Comments are the comment lines of the block other than Comment,
	// numbered as Skipped. Parse skips them; Splice drops them.
	Comments []int
}

// Parse returns the variables of the first block of content and notes
// about what it skipped, which never show a line: a line not understood,
// a second block, a block without End.
func Parse(content string, syn Syntax) (Block, []string) {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	start := slices.IndexFunc(lines, func(l string) bool { return strings.TrimSpace(l) == Start })
	if start < 0 {
		return Block{}, nil
	}
	b := Block{Vars: map[string]string{}}
	var notes []string
	for i, line := range lines[start+1:] {
		line = strings.TrimSpace(line)
		switch {
		case line == End:
			if slices.ContainsFunc(lines[start+i+2:], func(l string) bool { return strings.TrimSpace(l) == Start }) {
				notes = append(notes, "more than one valise block; only the first is read")
			}
			return b, notes
		case line == "":
			continue
		case strings.HasPrefix(line, "#") && line != Start:
			if line != Comment {
				b.Comments = append(b.Comments, i+1)
			}
			continue
		}
		if misePath, ok := parseActivation(line, syn); ok {
			b.MisePath = misePath
			continue
		}
		name, value, err := parseLine(line, syn)
		if err != nil {
			b.Skipped = append(b.Skipped, i+1)
			notes = append(notes, fmt.Sprintf("line %d of the valise block not understood; skipped", i+1))
			continue
		}
		b.Vars[name] = value
	}
	return Block{}, []string{"the valise block has no end line (" + End + "); not read"}
}

// activationShells are the shells whose activation line an rc file of
// each syntax may hold.
var activationShells = map[Syntax][]manifest.ShellName{
	POSIX: {manifest.ShellBash, manifest.ShellZsh},
	Fish:  {manifest.ShellFish},
}

// parseActivation returns the mise path of line when it is exactly a line
// misecfg.Activation returns for a shell of syn.
func parseActivation(line string, syn Syntax) (string, bool) {
	for _, shell := range activationShells[syn] {
		if p, ok := misecfg.ParseActivation(shell, line); ok {
			return p, true
		}
	}
	return "", false
}

// errNotUnderstood is a line of the block that is not one valise writes.
var errNotUnderstood = errors.New("not understood")

// parseLine returns the variable a line of the block sets.
func parseLine(line string, syn Syntax) (name, value string, err error) {
	var word string
	if syn == Fish {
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

// ErrInvalidName is returned by Line and Render for a name that is not
// ^[A-Z_][A-Z0-9_]*$.
var ErrInvalidName = errors.New("invalid variable name")

// Line returns the line that sets v in syn, with the value quoted by
// package shellquote. The error never holds the value: for a value with a
// NUL it is "env_vars.NAME: " followed by shellquote.ErrNUL.
func Line(v Var, syn Syntax) (string, error) {
	if !manifest.EnvNamePattern.MatchString(v.Name) {
		return "", ErrInvalidName
	}
	if syn == Fish {
		q, err := shellquote.QuoteFish(v.Value)
		if err != nil {
			return "", fmt.Errorf("env_vars.%s: %w", v.Name, err)
		}
		return "set -gx " + v.Name + " " + q, nil
	}
	q, err := shellquote.Quote(v.Value)
	if err != nil {
		return "", fmt.Errorf("env_vars.%s: %w", v.Name, err)
	}
	return "export " + v.Name + "=" + q, nil
}

// ErrInvalidActivation is returned by RenderWith for an activation line
// that is not one misecfg.Activation returns for a shell of the syntax.
var ErrInvalidActivation = errors.New("not a mise activation line valise writes")

// Render returns the block that sets vars, sorted by name, with a
// trailing newline: Start, Comment, one Line per variable, End. Two vars
// with the same name are an error.
func Render(vars []Var, syn Syntax) (string, error) {
	return RenderWith(vars, "", syn)
}

// RenderWith returns the block Render returns with, when activation is not
// empty, the line that activates mise after the variables, so that it sees
// them (PATH among them). activation must be exactly a line
// misecfg.Activation returns for a shell of syn (bash or zsh for POSIX,
// fish for Fish), else the error is ErrInvalidActivation.
func RenderWith(vars []Var, activation string, syn Syntax) (string, error) {
	if activation != "" {
		if _, ok := parseActivation(activation, syn); !ok {
			return "", ErrInvalidActivation
		}
	}
	sorted := slices.SortedFunc(slices.Values(vars), func(a, b Var) int { return strings.Compare(a.Name, b.Name) })
	var sb strings.Builder
	sb.WriteString(Start + "\n" + Comment + "\n")
	for i, v := range sorted {
		if i > 0 && sorted[i-1].Name == v.Name {
			return "", fmt.Errorf("env_vars.%s: set twice", v.Name)
		}
		line, err := Line(v, syn)
		if err != nil {
			return "", err
		}
		sb.WriteString(line + "\n")
	}
	if activation != "" {
		sb.WriteString(activation + "\n")
	}
	sb.WriteString(End + "\n")
	return sb.String(), nil
}

// Vars returns m as a list of Var, sorted by name.
func Vars(m map[string]string) []Var {
	out := make([]Var, 0, len(m))
	for _, name := range slices.Sorted(maps.Keys(m)) {
		out = append(out, Var{Name: name, Value: m[name]})
	}
	return out
}

// miseActivate matches a line that runs "mise activate", such as
// eval "$(~/.local/bin/mise activate bash)" or mise activate fish | source.
var miseActivate = regexp.MustCompile(`(?:^|[^A-Za-z0-9_.-])mise['"]?[ \t]+activate\b`)

// ActivationOutside returns the number, from 1, of the first line of
// content outside the valise block that runs "mise activate", and true;
// comment lines are not counted. It is a hint, not a parser: it never
// interprets shell syntax.
func ActivationOutside(content []byte) (line int, ok bool) {
	inBlock := false
	for i, l := range strings.Split(strings.ReplaceAll(string(content), "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(l)
		switch {
		case t == Start:
			inBlock = true
		case t == End:
			inBlock = false
		case !inBlock && !strings.HasPrefix(t, "#") && miseActivate.MatchString(t):
			return i + 1, true
		}
	}
	return 0, false
}

// Errors of Splice about the markers already in a file.
var (
	ErrManyBlocks   = errors.New("has more than one valise block (" + Start + ")")
	ErrUnterminated = errors.New("has a valise block without its end line (" + End + ")")
	ErrStrayEnd     = errors.New("has a valise end line (" + End + ") without its start line")
)

// Splice returns content with its block replaced by block, and replaced
// true; or, without a block, block appended at the end, after a newline
// when content does not end with one. A marker line is one that is Start
// or End once white space around it is removed. The bytes outside the
// block, line endings included, are kept exactly. Two blocks, a block
// without End, or an End before Start are an error, and content is not
// changed.
func Splice(content []byte, block string) (out []byte, replaced bool, err error) {
	from, to, found, err := locateBlock(content)
	if err != nil {
		return nil, false, err
	}
	if found {
		out = make([]byte, 0, len(content)-(to-from)+len(block))
		out = append(out, content[:from]...)
		out = append(out, block...)
		return append(out, content[to:]...), true, nil
	}
	out = make([]byte, 0, len(content)+1+len(block))
	out = append(out, content...)
	if len(content) > 0 && content[len(content)-1] != '\n' {
		out = append(out, '\n')
	}
	return append(out, block...), false, nil
}

// locateBlock returns the offsets of the block of content: from the start
// of its Start line to after the end of line of its End line.
func locateBlock(content []byte) (from, to int, found bool, err error) {
	open := -1
	for off := 0; off < len(content); {
		next := len(content)
		if i := bytes.IndexByte(content[off:], '\n'); i >= 0 {
			next = off + i + 1
		}
		line := string(bytes.TrimSpace(content[off:next]))
		switch line {
		case Start:
			if open >= 0 || found {
				return 0, 0, false, ErrManyBlocks
			}
			open = off
		case End:
			if open < 0 {
				return 0, 0, false, ErrStrayEnd
			}
			from, to, found, open = open, next, true, -1
		}
		off = next
	}
	if open >= 0 {
		return 0, 0, false, ErrUnterminated
	}
	return from, to, found, nil
}
