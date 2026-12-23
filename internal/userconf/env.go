package userconf

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/misecfg"
	"github.com/valise-dev/valise-cli/internal/rcblock"
)

// EnvState is what unpack does with the rc file.
type EnvState int

// Env states.
const (
	// EnvCreateFile means the rc file does not exist: unpack creates it
	// with the block.
	EnvCreateFile EnvState = iota
	// EnvAppend means the rc file has no block: unpack adds it at the end.
	EnvAppend
	// EnvReplace means unpack replaces the block of the rc file.
	EnvReplace
	// EnvUnchanged means the block already holds these variables.
	EnvUnchanged
	// EnvAfterSecrets means unpack replaces the block, and whether it
	// changes depends on the secrets asked during unpack.
	EnvAfterSecrets
)

// EnvVar is a variable of [env_vars], planned for this machine.
type EnvVar struct {
	// Name is the variable name.
	Name string
	// Raw is the value as written in the manifest.
	Raw string
	// Segments are the value with its templates expanded: only literal
	// text and secret markers.
	Segments []manifest.Segment
	// Secrets are the names of the secret markers of the value, sorted:
	// unpack asks for their values.
	Secrets []string
	// Risky is why setting the variable is risky (RiskyReason), or "".
	Risky string
}

// Shown returns the line of the block that sets v in syn, for display:
// the secret markers stay as written, never a value.
func (v EnvVar) Shown(syn rcblock.Syntax) string {
	var b strings.Builder
	for _, seg := range v.Segments {
		if seg.Kind == manifest.Secret {
			b.WriteString("${secret:" + seg.Text + "}")
			continue
		}
		b.WriteString(seg.Text)
	}
	line, err := rcblock.Line(rcblock.Var{Name: v.Name, Value: b.String()}, syn)
	if err != nil {
		// Validated values never get here.
		return v.Name + " (cannot be shown)"
	}
	return line
}

// value returns the value of v with the secrets given, and false when one
// of its secrets has no value.
func (v EnvVar) value(secrets map[string]string) (string, bool) {
	var b strings.Builder
	for _, seg := range v.Segments {
		if seg.Kind != manifest.Secret {
			b.WriteString(seg.Text)
			continue
		}
		s := secrets[seg.Text]
		if s == "" {
			return "", false
		}
		b.WriteString(s)
	}
	return b.String(), true
}

// Env is the plan of the valise block of the rc file of the login shell:
// the variables of [env_vars] and, when [mise] is planned, the line that
// activates mise.
type Env struct {
	// File is the rc file of the login shell.
	File string
	// Target is File with its symbolic links resolved: the file written.
	Target string
	// Shown is File for display, with ~ for the home directory.
	Shown  string
	Syntax rcblock.Syntax
	// Shell is the login shell the rc file is for: bash, zsh or fish.
	Shell manifest.ShellName
	// Vars are the variables of the block, sorted by name.
	Vars []EnvVar
	// Activation is the line of the block that activates mise
	// (misecfg.Activation), after the variables; empty without [mise].
	Activation string
	// ActivationRemoved is true when the current block activates mise
	// and the new one does not.
	ActivationRemoved bool
	State             EnvState
	// Removed are the variables of the current block that [env_vars] no
	// longer has, sorted: the new block leaves them out.
	Removed []string
	// Dropped is how many lines of the current block valise did not
	// write: the new block leaves them out.
	Dropped int
	// Exposed is true when the rc file exists, others may read it and a
	// secret will be written to it. valise never changes its mode.
	Exposed bool
	// Mode is the mode of the file once written: the mode it has, or for
	// a new file 0644, 0600 when it holds a secret.
	Mode fs.FileMode
	// section is where the problems of the block point: "env_vars", or
	// "mise" when the block only activates mise.
	section string
}

// SetMise sets the line of e that activates mise to the one for the mise
// program at misePath, or removes it when misePath is empty: unpack calls
// it with the mise found after the packages are installed, which may not
// be where the plan expected it.
func (e *Env) SetMise(misePath string) error {
	if misePath == "" {
		e.Activation = ""
		return nil
	}
	line, err := misecfg.Activation(e.Shell, misePath)
	if err != nil {
		return fmt.Errorf("mise: %w", err)
	}
	e.Activation = line
	return nil
}

// Modes of a new rc file.
const (
	newRCMode       fs.FileMode = 0o644
	newRCSecretMode fs.FileMode = 0o600
	// rcDirMode is the mode of the directories created for a new rc file,
	// such as ~/.config/fish, before the umask.
	rcDirMode fs.FileMode = 0o755
)

// HasSecrets reports whether a variable of e has a secret marker.
func (e *Env) HasSecrets() bool {
	return slices.ContainsFunc(e.Vars, func(v EnvVar) bool { return len(v.Secrets) > 0 })
}

// PlanEnv returns the plan of the valise block for this machine: the
// variables of [env_vars] and, when misePath is not empty, the line that
// activates the mise program at misePath ([mise]). It is nil when there
// are neither, and returns its problems. Errors: a template without a
// value, no rc file valise can write (unknown shell or home directory),
// an rc file outside the home directory once its links are resolved, not
// a regular file, owned by another user or larger than rcblock.MaxSize, a
// symbolic link to nothing, or a file whose valise markers are broken.
// Without variables, an rc file valise cannot find is only a warning: the
// block is not planned and mise is not activated. Warnings: lines of the
// block valise did not write, a secret going to a file others may read,
// and a line of the rc file, outside the block, that already activates
// mise.
func PlanEnv(vars map[string]string, misePath string, ctx Context, m Machine) (*Env, manifest.Issues) {
	if len(vars) == 0 && misePath == "" {
		return nil, nil
	}
	var issues manifest.Issues
	problem := func(sev manifest.Severity, p, format string, args ...any) {
		issues = append(issues, manifest.Issue{Severity: sev, Path: p, Message: fmt.Sprintf(format, args...)})
	}
	e := &Env{section: "env_vars"}
	if len(vars) == 0 {
		e.section = miseSection
	}
	for _, name := range slices.Sorted(maps.Keys(vars)) {
		v, err := planVar(name, vars[name], ctx.Templates)
		if err != nil {
			problem(manifest.Error, "env_vars."+manifest.QuoteKey(name), "%s", err)
			continue
		}
		e.Vars = append(e.Vars, v)
	}
	file, syn, ok := rcblock.Locate(ctx.Rc)
	if !ok {
		if len(vars) == 0 {
			problem(manifest.Warning, miseSection, "%s", noRCReasonMise(ctx.Rc))
			return nil, issues
		}
		problem(manifest.Error, "env_vars", "%s", noRCReason(ctx.Rc))
		return e, issues
	}
	e.File, e.Syntax, e.Shown = file, syn, ShownPath(file, ctx.Rc.Home)
	e.Shell = manifest.ShellName(path.Base(ctx.Rc.Shell))
	if err := e.SetMise(misePath); err != nil {
		problem(manifest.Error, miseSection, "%s", strings.TrimPrefix(err.Error(), "mise: "))
		return e, issues
	}
	rc, err := readRC(e, ctx, m)
	if err != nil {
		problem(manifest.Error, e.section, "%s", err)
		return e, issues
	}
	e.Target = rc.target
	if err := e.planBlock(rc); err != nil {
		problem(manifest.Error, e.section, "%s", err)
		return e, issues
	}
	if line, ok := rcblock.ActivationOutside(rc.content); ok && e.Activation != "" {
		problem(manifest.Warning, miseSection, "%s already activates mise (line %d), outside the valise block, "+
			"and the block activates it too; remove one of them", e.Shown, line)
	}
	if e.Dropped > 0 {
		problem(manifest.Warning, e.section, "%s: %s of the valise block %s not written by valise; unpack drops %s when it replaces the block",
			e.Shown, plural(e.Dropped, "line"), wasWere(e.Dropped), itThem(e.Dropped))
	}
	if e.Exposed {
		problem(manifest.Warning, e.section, "%s can be read by other users and a secret will be written to it; "+
			"valise does not change its mode: run 'chmod 600 %s' to keep it private", e.Shown, e.Shown)
	}
	return e, issues
}

// planVar plans the variable name with the value raw: its templates are
// expanded now, its secret markers kept.
func planVar(name, raw string, tv manifest.TemplateValues) (EnvVar, error) {
	v := EnvVar{Name: name, Raw: raw, Secrets: manifest.SecretNames(raw), Risky: RiskyReason(name)}
	for _, seg := range manifest.Segments(raw) {
		if seg.Kind == manifest.Template {
			value, err := templateValue(seg.Text, tv)
			if err != nil {
				return EnvVar{}, err
			}
			seg = manifest.Segment{Kind: manifest.Literal, Text: value}
		}
		if n := len(v.Segments); n > 0 && seg.Kind == manifest.Literal && v.Segments[n-1].Kind == manifest.Literal {
			v.Segments[n-1].Text += seg.Text
			continue
		}
		v.Segments = append(v.Segments, seg)
	}
	return v, nil
}

// noRCReason says why there is no rc file to write to.
func noRCReason(env rcblock.Env) string {
	if env.Home == "" || !path.IsAbs(env.Home) {
		return "the home directory is not known ($HOME is empty or not an absolute path), so valise cannot find your shell rc file"
	}
	shell := env.Shell
	if shell == "" {
		shell = "not set"
	}
	return fmt.Sprintf("valise writes the variables to the rc file of bash, zsh or fish, and your login shell ($SHELL) is %s; "+
		"set them yourself, or remove [env_vars]", shell)
}

// miseSection is where the problems of a block that only activates mise
// point.
const miseSection = "mise"

// noRCReasonMise says why the line that activates mise cannot be written.
func noRCReasonMise(env rcblock.Env) string {
	if env.Home == "" || !path.IsAbs(env.Home) {
		return "the home directory is not known ($HOME is empty or not an absolute path), so valise cannot find your " +
			"shell rc file: mise is not activated; activate it yourself (mise activate)"
	}
	shell := env.Shell
	if shell == "" {
		shell = "not set"
	}
	return fmt.Sprintf("valise writes the line that activates mise to the rc file of bash, zsh or fish, and your login "+
		"shell ($SHELL) is %s: mise is not activated; activate it yourself (mise activate)", shell)
}

// ShownPath returns file with ~ for the home directory, when it is inside
// the absolute directory home.
func ShownPath(file, home string) string {
	if home != "" && path.IsAbs(home) {
		if rel, ok := strings.CutPrefix(file, path.Clean(home)+"/"); ok {
			return "~/" + rel
		}
	}
	return file
}

// Endings of the errors about an rc file valise refuses.
const (
	errDoesNotWrite     = "valise does not write there. Add the variables to that file yourself, or remove [env_vars]"
	errDoesNotWriteMise = "valise does not write there. Activate mise in that file yourself (mise activate)"
)

// readRC resolves and reads the rc file of e, which must be a regular file
// of the user inside the home directory, or not exist yet.
func readRC(e *Env, ctx Context, m Machine) (userFile, error) {
	ending := errDoesNotWrite
	if e.section == miseSection {
		ending = errDoesNotWriteMise
	}
	return readUserFile(ctx.Rc.Home, e.File, e.Shown, ending, ctx, m)
}

// planBlock sets the state, the variables removed and the lines dropped,
// the exposure and the mode of e from the rc file as read.
func (e *Env) planBlock(rc userFile) error {
	secrets := e.HasSecrets()
	switch {
	case rc.info == nil && secrets:
		e.Mode = newRCSecretMode
	case rc.info == nil:
		e.Mode = newRCMode
	default:
		e.Mode = rc.info.Mode().Perm()
	}
	e.Exposed = rc.info != nil && secrets && e.Mode&0o044 != 0
	vars := make([]rcblock.Var, 0, len(e.Vars))
	for _, v := range e.Vars {
		value, ok := v.value(nil)
		if !ok {
			value = "secret"
		}
		vars = append(vars, rcblock.Var{Name: v.Name, Value: value})
	}
	block, err := rcblock.RenderWith(vars, e.Activation, e.Syntax)
	if err != nil {
		return err
	}
	out, replaced, err := rcblock.Splice(rc.content, block)
	if err != nil {
		return fmt.Errorf("%s %w; fix it by hand, keeping at most one valise block", e.Shown, err)
	}
	current, _ := rcblock.Parse(string(rc.content), e.Syntax)
	for _, name := range slices.Sorted(maps.Keys(current.Vars)) {
		if !slices.ContainsFunc(e.Vars, func(v EnvVar) bool { return v.Name == name }) {
			e.Removed = append(e.Removed, name)
		}
	}
	e.Dropped = len(current.Skipped) + len(current.Comments)
	e.ActivationRemoved = current.MisePath != "" && e.Activation == ""
	switch {
	case rc.info == nil:
		e.State = EnvCreateFile
	case !replaced:
		e.State = EnvAppend
	case secrets:
		e.State = EnvAfterSecrets
	case bytes.Equal(out, rc.content):
		e.State = EnvUnchanged
	default:
		e.State = EnvReplace
	}
	return nil
}

// EnvInput is what the user decided during unpack.
type EnvInput struct {
	// Secrets are the values of the secret markers, by name. A missing or
	// empty value skips the variables that use it.
	Secrets map[string]string
	// Include reports whether a variable is written; nil writes them
	// all. Used to leave out risky variables the user declined.
	Include func(name string) bool
}

// EnvResult is what ApplyEnv did with the rc file.
type EnvResult int

// Results of ApplyEnv.
const (
	// EnvWritten means the rc file was written.
	EnvWritten EnvResult = iota
	// EnvNotChanged means the block already held what was to be written.
	EnvNotChanged
	// EnvAllLeftOut means every variable was left out (risky declined,
	// secrets without value) and the file was not changed.
	EnvAllLeftOut
	// EnvVarsLeftOut means every variable was left out, and the block,
	// which activates mise, already held what was to be written: the file
	// was not changed.
	EnvVarsLeftOut
)

// ErrChanged is wrapped by the error of ApplyEnv when the rc file resolves
// elsewhere than in the plan.
var ErrChanged = errors.New("changed since the plan")

// ApplyEnv writes the valise block of the rc file of e as the user, with
// the secrets of in and the line that activates mise, if any, and reports
// what it did. The rc file is
// resolved, checked and read again first. A variable left out by
// in.Include, or with a secret without value, keeps the value it has in
// the current block, if any. The file is written atomically, keeping its
// mode, and not at all when its content would not change; a new file
// gets e.Mode's rule (0600 when it holds a secret). Errors never hold a
// value.
func ApplyEnv(e *Env, in EnvInput, ctx Context, m Machine, w Writer) (EnvResult, error) {
	rc, err := readRC(e, ctx, m)
	if err != nil {
		return EnvNotChanged, err
	}
	if rc.target != e.Target {
		return EnvNotChanged, fmt.Errorf("%s now resolves to %s: %w", e.Shown, rc.target, ErrChanged)
	}
	current, _ := rcblock.Parse(string(rc.content), e.Syntax)
	var (
		vars   []rcblock.Var
		secret bool
		// given counts the variables written from the manifest, not kept.
		given int
	)
	for _, v := range e.Vars {
		value, ok := v.value(in.Secrets)
		if in.Include != nil && !in.Include(v.Name) {
			ok = false
		}
		if ok {
			if err := manifest.CheckEnvValue(value); err != nil {
				return EnvNotChanged, fmt.Errorf("env_vars.%s: the value %w", v.Name, err)
			}
			given++
		} else if value, ok = current.Vars[v.Name]; !ok {
			continue
		}
		secret = secret || len(v.Secrets) > 0
		vars = append(vars, rcblock.Var{Name: v.Name, Value: value})
	}
	unchanged := EnvNotChanged
	switch {
	case given == 0 && e.Activation == "":
		unchanged = EnvAllLeftOut
	case given == 0 && len(e.Vars) > 0:
		unchanged = EnvVarsLeftOut
	}
	if rc.info == nil && len(vars) == 0 && e.Activation == "" {
		return unchanged, nil
	}
	block, err := rcblock.RenderWith(vars, e.Activation, e.Syntax)
	if err != nil {
		return EnvNotChanged, err
	}
	out, _, err := rcblock.Splice(rc.content, block)
	if err != nil {
		return EnvNotChanged, fmt.Errorf("%s %w", e.Shown, err)
	}
	mode := newRCMode
	switch {
	case rc.info != nil:
		if bytes.Equal(out, rc.content) {
			return unchanged, nil
		}
		mode = rc.info.Mode().Perm()
	case secret:
		mode = newRCSecretMode
	}
	if rc.info == nil {
		if err := w.MkdirAll(path.Dir(rc.target), rcDirMode); err != nil {
			return EnvNotChanged, fmt.Errorf("create the directory of %s: %w", e.Shown, err)
		}
	}
	if err := w.WriteFileAtomic(rc.target, out, mode); err != nil {
		return EnvNotChanged, fmt.Errorf("write %s: %w", e.Shown, err)
	}
	return EnvWritten, nil
}

// plural returns "1 line" or "n lines".
func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func wasWere(n int) string { return cond(n == 1, "was", "were") }

func itThem(n int) string { return cond(n == 1, "it", "them") }

func cond[T any](ok bool, yes, no T) T {
	if ok {
		return yes
	}
	return no
}
