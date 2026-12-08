package manifest

import (
	"errors"
	"regexp"
	"slices"
	"strings"
)

// Template variables allowed inside {{ ... }}, with a sample value used to
// check the format of a templated field before the real value is known.
var templateSamples = map[string]string{
	"host.name": "host",
	"user.name": "user",
	"user.home": "/home/user",
	"os":        "linux",
	"arch":      "amd64",
}

const (
	templateOpen  = "{{"
	templateClose = "}}"
	secretOpen    = "${secret:"
	secretClose   = "}"
)

// EnvNamePattern is the format of the names of [env_vars] and of secret
// markers: ^[A-Z_][A-Z0-9_]*$.
var EnvNamePattern = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// markers says which placeholders a string field accepts.
type markers struct {
	templates bool
	secrets   bool
}

var (
	plainText     = markers{}
	templatedText = markers{templates: true}
	envVarValue   = markers{templates: true, secrets: true}
)

// checkMarkers validates the {{ template }} and ${secret:NAME} placeholders
// in s against what the field accepts. It returns false when it reported an
// error, so callers can skip format checks that would only add noise.
func (v *validator) checkMarkers(path, s string, allowed markers) bool {
	ok := v.checkTemplates(path, s, allowed.templates)
	return v.checkSecrets(path, s, allowed.secrets) && ok
}

func (v *validator) checkTemplates(path, s string, allowed bool) bool {
	ok := true
	rest := s
	for {
		start := strings.Index(rest, templateOpen)
		if start < 0 {
			return ok
		}
		if !allowed {
			v.errorf(path, "templates are not allowed here; use them only in folders, env_vars and network.hostname")
			return false
		}
		rest = rest[start+len(templateOpen):]
		end := strings.Index(rest, templateClose)
		if end < 0 {
			v.errorf(path, "unterminated template; close it with %q", templateClose)
			return false
		}
		name := strings.TrimSpace(rest[:end])
		if _, known := templateSamples[name]; !known {
			v.errorf(path, "unknown template variable %q; use host.name, user.name, user.home, os or arch", name)
			ok = false
		}
		rest = rest[end+len(templateClose):]
	}
}

func (v *validator) checkSecrets(path, s string, allowed bool) bool {
	ok := true
	rest := s
	for {
		start := strings.Index(rest, secretOpen)
		if start < 0 {
			return ok
		}
		if !allowed {
			v.errorf(path, "secret markers are only allowed in env_vars values")
			return false
		}
		rest = rest[start+len(secretOpen):]
		end := strings.Index(rest, secretClose)
		if end < 0 {
			v.errorf(path, "unterminated secret marker; use ${secret:NAME}")
			return false
		}
		if name := rest[:end]; !EnvNamePattern.MatchString(name) {
			v.errorf(path, "invalid secret name %q; use uppercase letters, digits and underscores, not starting with a digit", name)
			ok = false
		}
		rest = rest[end+len(secretClose):]
	}
}

// SegmentKind tells what a Segment of a string field is.
type SegmentKind int

// Segment kinds.
const (
	// Literal is text taken as written.
	Literal SegmentKind = iota
	// Template is a {{ variable }}; Segment.Text is the variable name,
	// without the braces and the spaces around it.
	Template
	// Secret is a ${secret:NAME} marker; Segment.Text is NAME.
	Secret
)

// Segment is a part of a string field: literal text, a template or a
// secret marker.
type Segment struct {
	Kind SegmentKind
	Text string
}

// Segments splits s into literal text, {{ templates }} and
// ${secret:NAME} markers, in one pass from left to right, so that the
// value of a template is never read as a marker. An unterminated
// placeholder is literal text; validation reports it. Adjacent literal
// text is one segment.
func Segments(s string) []Segment {
	var out []Segment
	literal := func(text string) {
		if text == "" {
			return
		}
		if n := len(out); n > 0 && out[n-1].Kind == Literal {
			out[n-1].Text += text
			return
		}
		out = append(out, Segment{Kind: Literal, Text: text})
	}
	rest := s
	for rest != "" {
		tpl, sec := strings.Index(rest, templateOpen), strings.Index(rest, secretOpen)
		switch {
		case tpl < 0 && sec < 0:
			literal(rest)
			return out
		case sec < 0 || (tpl >= 0 && tpl < sec):
			literal(rest[:tpl])
			body := rest[tpl+len(templateOpen):]
			end := strings.Index(body, templateClose)
			if end < 0 {
				literal(rest[tpl:])
				return out
			}
			out = append(out, Segment{Kind: Template, Text: strings.TrimSpace(body[:end])})
			rest = body[end+len(templateClose):]
		default:
			literal(rest[:sec])
			body := rest[sec+len(secretOpen):]
			end := strings.Index(body, secretClose)
			if end < 0 {
				literal(rest[sec:])
				return out
			}
			out = append(out, Segment{Kind: Secret, Text: body[:end]})
			rest = body[end+len(secretClose):]
		}
	}
	return out
}

// SecretNames returns the names of the secret markers of s, sorted and
// without duplicates.
func SecretNames(s string) []string {
	var names []string
	for _, seg := range Segments(s) {
		if seg.Kind == Secret {
			names = append(names, seg.Text)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// TemplateValues are the values of the template variables on the machine
// a manifest is applied to.
type TemplateValues struct {
	HostName, UserName, UserHome, OS, Arch string
}

// Lookup returns the value of the template variable name, such as
// "user.home", and false when name is not a template variable. The value
// may be empty when the machine does not know it.
func (tv TemplateValues) Lookup(name string) (string, bool) {
	switch name {
	case "host.name":
		return tv.HostName, true
	case "user.name":
		return tv.UserName, true
	case "user.home":
		return tv.UserHome, true
	case "os":
		return tv.OS, true
	case "arch":
		return tv.Arch, true
	}
	return "", false
}

// expandSamples replaces every known template with its sample value and
// keeps secret markers as written. It must only be called on strings that
// passed checkTemplates.
func expandSamples(s string) string {
	var b strings.Builder
	for _, seg := range Segments(s) {
		switch seg.Kind {
		case Template:
			b.WriteString(templateSamples[seg.Text])
		case Secret:
			b.WriteString(secretOpen + seg.Text + secretClose)
		default:
			b.WriteString(seg.Text)
		}
	}
	return b.String()
}

// ErrUnsafeValue is returned by CheckEnvValue.
var ErrUnsafeValue = errors.New("must not contain line breaks, control, bidirectional or invisible characters")

// CheckEnvValue returns ErrUnsafeValue when s holds a character an
// env_vars value may not hold (all those of the manifest rules but tab),
// such as a secret typed during unpack or the value of a template. The
// error never shows s.
func CheckEnvValue(s string) error {
	if strings.ContainsFunc(s, isEnvValueControl) {
		return ErrUnsafeValue
	}
	return nil
}

// isHostname reports whether s is a valid RFC 1123 host name.
func isHostname(s string) bool {
	const maxName, maxLabel = 253, 63
	if s == "" || len(s) > maxName {
		return false
	}
	for label := range strings.SplitSeq(s, ".") {
		if label == "" || len(label) > maxLabel || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !isAlnum(r) && r != '-' {
				return false
			}
		}
	}
	return true
}

func isAlnum(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

// isBranchName applies the git ref name rules that matter for a branch name
// (see git-check-ref-format).
func isBranchName(s string) bool {
	if s == "" || s == "@" ||
		strings.HasPrefix(s, "-") || strings.HasPrefix(s, "/") ||
		strings.HasSuffix(s, "/") || strings.HasSuffix(s, ".lock") || strings.HasSuffix(s, ".") ||
		strings.Contains(s, "..") || strings.Contains(s, "@{") || strings.Contains(s, "//") {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool {
		return r <= ' ' || r == 0x7f || strings.ContainsRune(`~^:?*[\`, r)
	})
}

// System directories that may never be used as folders. Those in
// systemDirsTree are rejected together with everything under them; "/" and
// "/var" only as themselves, so that /var/www/app stays possible.
var (
	systemDirsTree  = []string{"/etc", "/usr", "/bin", "/sbin", "/lib", "/lib64", "/boot", "/sys", "/proc", "/dev", "/private", "/System", "/Library"}
	systemDirsExact = []string{"/", "/var"}
)

// SystemDir returns the system directory that the cleaned absolute path p is
// or lies under, and whether p is that directory itself; empty when p is
// none. The comparison ignores case, as macOS file systems usually do.
// Folders may not be any of them, except /var and / only as themselves:
// see schema section 3.6.
func SystemDir(p string) (dir string, exact bool) {
	for _, d := range systemDirsExact {
		if strings.EqualFold(p, d) {
			return d, true
		}
	}
	for _, d := range systemDirsTree {
		if strings.EqualFold(p, d) {
			return d, true
		}
		if len(p) > len(d) && p[len(d)] == '/' && strings.EqualFold(p[:len(d)], d) {
			return d, false
		}
	}
	return "", false
}
