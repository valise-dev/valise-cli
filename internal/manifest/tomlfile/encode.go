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
// lines ("# " and the line), then the [valise] section, the [envs] section
// when m has one and the [tools] section with one line per tool, sorted by id, then the [mise], [shell],
// [git], [folders], [env_vars] and [dotfiles] sections when m has them, the
// keys of [folders] and [env_vars] sorted. A tool is written as its
// version string (node = "22"), or as an inline table when it has a
// service or platforms (redis = { version = "latest", service = true }).
// [mise] is written as a [mise.tools] table with one line per tool, sorted
// by name (node = "lts"), and left out when it has no tool.
//
// Only what valise pack and valise init write is supported: a manifest
// with other sections is an error, and so is a header line or a value with
// control characters. The result is not validated; Decode it to check it.
func Encode(m *manifest.Manifest, header []string) ([]byte, error) {
	if m == nil || m.Valise == nil {
		return nil, errors.New("encode manifest: no [valise] section")
	}
	if m.Ports != nil || m.Firewall != nil || m.Network != nil || m.Hooks != nil {
		return nil, errors.New("encode manifest: only the [valise], [envs], [tools], [mise], [shell], [git], [folders], " +
			"[env_vars] and [dotfiles] sections are supported")
	}
	for name := range m.EnvVars {
		if !manifest.EnvNamePattern.MatchString(name) {
			return nil, fmt.Errorf("encode manifest: invalid env_vars name %q", name)
		}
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

	if m.Envs != nil && len(m.Envs.Include) > 0 {
		ids := make([]string, len(m.Envs.Include))
		for i, id := range m.Envs.Include {
			quoted, err := tomlString(id)
			if err != nil {
				return nil, err
			}
			ids[i] = quoted
		}
		b.WriteString("\n[envs]\ninclude = [" + strings.Join(ids, ", ") + "]\n")
	}

	b.WriteString("\n[tools]\n")
	for _, id := range slices.Sorted(maps.Keys(m.Tools)) {
		line, err := toolLine(id, m.Tools[id])
		if err != nil {
			return nil, err
		}
		b.WriteString(line + "\n")
	}
	if err := writeMise(&b, m.Mise); err != nil {
		return nil, err
	}
	if err := writeIdentity(&b, m); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// keyValue is a string key of a section; a nil value is not written.
type keyValue struct {
	key   string
	value *string
}

// sortedValues returns the entries of a map section as key values,
// sorted by key.
func sortedValues(section map[string]string) []keyValue {
	values := make([]keyValue, 0, len(section))
	for _, k := range slices.Sorted(maps.Keys(section)) {
		v := section[k]
		values = append(values, keyValue{k, &v})
	}
	return values
}

// writeIdentity writes the [shell], [git], [folders], [env_vars] and
// [dotfiles] sections of m, those it has.
func writeIdentity(b *bytes.Buffer, m *manifest.Manifest) error {
	var sections []struct {
		name   string
		values []keyValue
	}
	add := func(name string, values ...keyValue) {
		sections = append(sections, struct {
			name   string
			values []keyValue
		}{name, values})
	}
	if s := m.Shell; s != nil {
		add("shell", keyValue{"default", (*string)(s.Default)})
	}
	if g := m.Git; g != nil {
		add("git", keyValue{"name", g.Name}, keyValue{"email", g.Email}, keyValue{"default_branch", g.DefaultBranch})
	}
	if len(m.Folders) > 0 {
		add("folders", sortedValues(m.Folders)...)
	}
	if len(m.EnvVars) > 0 {
		add("env_vars", sortedValues(m.EnvVars)...)
	}
	if d := m.Dotfiles; d != nil {
		add("dotfiles", keyValue{"source", d.Source}, keyValue{"mode", (*string)(d.Mode)})
	}
	for _, section := range sections {
		if !slices.ContainsFunc(section.values, func(kv keyValue) bool { return kv.value != nil }) {
			// A section with no value, such as [git] without its fields,
			// is not written.
			continue
		}
		b.WriteString("\n[" + section.name + "]\n")
		for _, kv := range section.values {
			if kv.value == nil {
				continue
			}
			if err := writeKeyString(b, kv.key, *kv.value); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeMise writes the [mise] section, unless m is nil or has no tool.
func writeMise(b *bytes.Buffer, m *manifest.Mise) error {
	if m == nil || len(m.Tools) == 0 {
		return nil
	}
	var section bytes.Buffer
	section.WriteString("\n[mise.tools]\n")
	for _, name := range slices.Sorted(maps.Keys(m.Tools)) {
		if err := writeKeyString(&section, name, m.Tools[name]); err != nil {
			return err
		}
	}
	b.Write(section.Bytes())
	return nil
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
	k, err := tomlKey(key)
	if err != nil {
		return err
	}
	quoted, err := tomlString(value)
	if err != nil {
		return err
	}
	b.WriteString(k + " = " + quoted + "\n")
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
// refused rather than escaped: nothing valise writes has them.
func tomlString(s string) (string, error) {
	if strings.ContainsFunc(s, unicode.IsControl) {
		return "", fmt.Errorf("encode manifest: value %q has control characters", s)
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`, nil
}
