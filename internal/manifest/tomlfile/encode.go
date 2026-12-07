package tomlfile

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/valise-dev/valise-cli/internal/manifest"
)

// Encode writes m as the content of a valise.toml file: header as comment
// lines ("# " and the line), then the [valise] section and the [tools]
// section with one line per tool, sorted by id. A tool is written as its
// version string (node = "22"), or as an inline table when it has a
// service or platforms (redis = { version = "latest", service = true }).
//
// Only what valise pack captures is supported: a manifest with other
// sections is an error, and so is a header line or a value with control
// characters. The result is not validated; Decode it to check it.
func Encode(m *manifest.Manifest, header []string) ([]byte, error) {
	if m == nil || m.Valise == nil {
		return nil, errors.New("encode manifest: no [valise] section")
	}
	if m.Envs != nil || m.Shell != nil || m.Git != nil || len(m.Folders) > 0 || len(m.EnvVars) > 0 ||
		m.Dotfiles != nil || m.Ports != nil || m.Firewall != nil || m.Network != nil || m.Hooks != nil {
		return nil, errors.New("encode manifest: only the [valise] and [tools] sections are supported")
	}
	var b bytes.Buffer
	for _, line := range header {
		if strings.ContainsFunc(line, unicode.IsControl) {
			return nil, fmt.Errorf("encode manifest: header line %q has control characters", line)
		}
		b.WriteString(strings.TrimRight("# "+line, " ") + "\n")
	}
	if len(header) > 0 {
		b.WriteString("\n")
	}

	b.WriteString("[valise]\n")
	v := m.Valise
	if v.Schema != nil {
		fmt.Fprintf(&b, "schema = %d\n", *v.Schema)
	}
	if v.Type != nil {
		if err := writeKeyString(&b, "type", string(*v.Type)); err != nil {
			return nil, err
		}
	}
	if v.Name != nil {
		if err := writeKeyString(&b, "name", *v.Name); err != nil {
			return nil, err
		}
	}

	b.WriteString("\n[tools]\n")
	for _, id := range slices.Sorted(maps.Keys(m.Tools)) {
		line, err := toolLine(id, m.Tools[id])
		if err != nil {
			return nil, err
		}
		b.WriteString(line + "\n")
	}
	return b.Bytes(), nil
}

// toolLine is the line of the tool id in [tools].
func toolLine(id string, t manifest.Tool) (string, error) {
	key, err := tomlKey(id)
	if err != nil {
		return "", err
	}
	version := "latest"
	if t.Version != nil {
		version = *t.Version
	}
	quoted, err := tomlString(version)
	if err != nil {
		return "", err
	}
	if !t.Service && len(t.Platforms) == 0 {
		return key + " = " + quoted, nil
	}
	fields := []string{"version = " + quoted}
	if t.Service {
		fields = append(fields, "service = true")
	}
	if len(t.Platforms) > 0 {
		platforms := make([]string, len(t.Platforms))
		for i, p := range t.Platforms {
			if platforms[i], err = tomlString(string(p)); err != nil {
				return "", err
			}
		}
		fields = append(fields, "platforms = ["+strings.Join(platforms, ", ")+"]")
	}
	return key + " = { " + strings.Join(fields, ", ") + " }", nil
}

func writeKeyString(b *bytes.Buffer, key, value string) error {
	quoted, err := tomlString(value)
	if err != nil {
		return err
	}
	b.WriteString(key + " = " + quoted + "\n")
	return nil
}

// tomlKey returns k as a TOML key: bare when it can be, else quoted.
func tomlKey(k string) (string, error) {
	if k != "" && manifest.QuoteKey(k) == k {
		return k, nil
	}
	return tomlString(k)
}

// tomlString returns s as a TOML basic string. Control characters are
// refused rather than escaped: nothing valise pack writes has them.
func tomlString(s string) (string, error) {
	if strings.ContainsFunc(s, unicode.IsControl) {
		return "", fmt.Errorf("encode manifest: value %q has control characters", s)
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`, nil
}
