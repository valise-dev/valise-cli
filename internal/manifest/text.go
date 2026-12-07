package manifest

import (
	"regexp"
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

// expandSamples replaces every known template with its sample value. It must
// only be called on strings that passed checkTemplates.
func expandSamples(s string) string {
	var b strings.Builder
	rest := s
	for {
		start := strings.Index(rest, templateOpen)
		if start < 0 {
			b.WriteString(rest)
			return b.String()
		}
		b.WriteString(rest[:start])
		rest = rest[start+len(templateOpen):]
		end := strings.Index(rest, templateClose)
		if end < 0 {
			b.WriteString(templateOpen + rest)
			return b.String()
		}
		b.WriteString(templateSamples[strings.TrimSpace(rest[:end])])
		rest = rest[end+len(templateClose):]
	}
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

// systemDir returns the system directory that the cleaned absolute path p is
// or lies under, and whether p is that directory itself. The comparison
// ignores case, as macOS file systems usually do.
func systemDir(p string) (dir string, exact bool) {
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
