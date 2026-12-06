package platform

import (
	"bufio"
	"bytes"
	"fmt"
	"strings"
)

// Defaults that os-release(5) specifies for missing keys.
const (
	defaultOSReleaseID   = "linux"
	defaultOSReleaseName = "Linux"
)

// ParseOSRelease parses the content of an os-release file as specified by
// os-release(5): one KEY=value assignment per line, with the value optionally
// enclosed in single or double quotes. Inside double quotes, \", \\, \$ and \`
// are unescaped. Blank lines, comments, unknown keys and malformed lines,
// including keys that are not uppercase, are ignored; when a key repeats, the
// last value wins. Missing ID, NAME and PRETTY_NAME take the defaults of the
// specification ("linux", "Linux", "Linux").
//
// It only fails when the content cannot be read, such as a line that is too
// long.
func ParseOSRelease(data []byte) (Distro, error) {
	vars := make(map[string]string)
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		key, value, ok := parseOSReleaseLine(sc.Text())
		if ok {
			vars[key] = value
		}
	}
	if err := sc.Err(); err != nil {
		return Distro{}, fmt.Errorf("parse os-release: %w", err)
	}

	d := Distro{
		ID:              strings.ToLower(vars["ID"]),
		Name:            vars["NAME"],
		VersionID:       vars["VERSION_ID"],
		VersionCodename: vars["VERSION_CODENAME"],
		PrettyName:      vars["PRETTY_NAME"],
		VariantID:       strings.ToLower(vars["VARIANT_ID"]),
	}
	if like := strings.Fields(strings.ToLower(vars["ID_LIKE"])); len(like) > 0 {
		d.IDLike = like
	}
	if d.ID == "" {
		d.ID = defaultOSReleaseID
	}
	if d.Name == "" {
		d.Name = defaultOSReleaseName
	}
	if d.PrettyName == "" {
		d.PrettyName = defaultOSReleaseName
	}
	return d, nil
}

// parseOSReleaseLine parses one line. ok is false for blank lines, comments
// and malformed lines.
func parseOSReleaseLine(line string) (key, value string, ok bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", false
	}
	key, raw, found := strings.Cut(line, "=")
	if !found || !isOSReleaseKey(key) {
		return "", "", false
	}
	value, ok = unquoteOSReleaseValue(raw)
	return key, value, ok
}

// unquoteOSReleaseValue returns the value of an assignment. Unquoted values
// are taken literally.
func unquoteOSReleaseValue(raw string) (string, bool) {
	if raw == "" {
		return "", true
	}
	switch raw[0] {
	case '\'':
		inner, ok := strings.CutSuffix(raw[1:], "'")
		if !ok || strings.Contains(inner, "'") {
			return "", false
		}
		return inner, true
	case '"':
		return unquoteDouble(raw[1:])
	default:
		return raw, true
	}
}

// unquoteDouble unescapes the text after an opening double quote. The closing
// quote must end the line.
func unquoteDouble(s string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '"':
			return b.String(), i == len(s)-1
		case '\\':
			if i+1 < len(s) && strings.IndexByte("\"\\$`", s[i+1]) >= 0 {
				i++
				b.WriteByte(s[i])
			} else {
				b.WriteByte(c)
			}
		default:
			b.WriteByte(c)
		}
	}
	return "", false
}

// isOSReleaseKey reports whether s is a valid key: an uppercase letter
// followed by uppercase letters, digits and underscores. Every key defined by
// os-release(5) has this form, so a line with any other name is malformed.
func isOSReleaseKey(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'A' && r <= 'Z':
		case (r == '_' || r >= '0' && r <= '9') && i > 0:
		default:
			return false
		}
	}
	return true
}
