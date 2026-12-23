package manifest

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// Mise is the [mise] section: tools that valise installs as the user with
// mise (mise use --global), after the system packages.
type Mise struct {
	// Tools maps mise registry short names (node, pnpm, opentofu) to the
	// version asked for, as written: "latest", "lts" or a version or
	// prefix. It is nil when the key is absent. Entries with an explicit
	// backend (npm:prettier, cargo:ripgrep, owner/repo) are kept here but
	// skipped by Entries; Validate reports them as warnings.
	Tools map[string]string
}

// MiseTool is one installable entry of [mise] tools.
type MiseTool struct {
	// Name is the mise registry short name, such as "node".
	Name string
	// Version is "latest", "lts" or a version or prefix, such as "22".
	Version string
}

// Spec returns the tool as mise use takes it: name@version.
func (t MiseTool) Spec() string {
	return t.Name + "@" + t.Version
}

// Entries returns the tools of the section that valise installs, sorted by
// name: every entry but those with an explicit backend (see IsMiseBackend).
// It does not validate the entries; call it on a validated manifest.
func (m Mise) Entries() []MiseTool {
	tools := make([]MiseTool, 0, len(m.Tools))
	for _, name := range slices.Sorted(maps.Keys(m.Tools)) {
		if IsMiseBackend(name) {
			continue
		}
		tools = append(tools, MiseTool{Name: name, Version: m.Tools[name]})
	}
	return tools
}

// Skipped returns the names of the entries with an explicit backend, which
// valise does not install, sorted.
func (m Mise) Skipped() []string {
	var names []string
	for _, name := range slices.Sorted(maps.Keys(m.Tools)) {
		if IsMiseBackend(name) {
			names = append(names, name)
		}
	}
	return names
}

// Versions of a [mise] tool that are keywords rather than versions.
const (
	MiseLatest = "latest"
	MiseLTS    = "lts"
)

// MaxMiseLen is the maximum length of a [mise] tool name or version, in
// bytes.
const MaxMiseLen = 64

var (
	// miseNamePattern is the format of a mise registry short name.
	miseNamePattern = regexp.MustCompile(`^[a-z0-9]+([-_.][a-z0-9]+)*$`)
	// miseVersionPattern is the format of a [mise] version: letters,
	// digits and . + _ -, starting with a letter or a digit. It leaves
	// out ":" on purpose, so mise's ref:, path:, prefix: and sub-N:
	// versions, which build from sources or local paths, are refused.
	miseVersionPattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_-]*$`)
)

// ErrMiseBackend is returned by CheckMiseTool for a tool with an explicit
// backend, which valise does not install.
var ErrMiseBackend = errors.New("explicit mise backends are not supported; use a mise registry short name such as \"node\"; the entry is skipped")

// IsMiseBackend reports whether name selects an explicit mise backend
// (npm:prettier, cargo:ripgrep, aqua:cli/cli, ubi:owner/repo) or a path
// rather than a mise registry short name: it holds ":" or "/".
func IsMiseBackend(name string) bool {
	return strings.ContainsAny(name, ":/")
}

// CheckMiseTool returns why name may not be a [mise] tool, or nil when it
// is a mise registry short name: lowercase letters and digits in groups
// separated by single "-", "_" or ".", at most MaxMiseLen bytes. A name
// with an explicit backend returns ErrMiseBackend.
func CheckMiseTool(name string) error {
	switch {
	case IsMiseBackend(name):
		return ErrMiseBackend
	case len(name) > MaxMiseLen:
		return fmt.Errorf("mise tool name must be at most %d characters long, got %d", MaxMiseLen, len(name))
	case !miseNamePattern.MatchString(name):
		return fmt.Errorf("invalid mise tool name %q; use a mise registry short name: lowercase letters and digits, "+
			"separated by single hyphens, underscores or dots", name)
	}
	return nil
}

// CheckMiseVersion returns why v may not be the version of a [mise] tool,
// or nil when it may: "latest", "lts" or a version or prefix made of
// letters, digits and . + _ -, starting with a letter or a digit, at most
// MaxMiseLen bytes.
func CheckMiseVersion(v string) error {
	switch {
	case v == "":
		return errors.New("version must not be empty; use \"latest\", \"lts\" or a version like \"22\"")
	case len(v) > MaxMiseLen:
		return fmt.Errorf("version must be at most %d characters long, got %d", MaxMiseLen, len(v))
	case strings.Contains(v, ":"):
		return fmt.Errorf("unsupported version %q; ref:, path:, prefix: and sub- versions are not allowed: "+
			"use \"latest\", \"lts\" or a version like \"22\"", v)
	case !miseVersionPattern.MatchString(v):
		return fmt.Errorf("invalid version %q; use \"latest\", \"lts\" or a version like \"22\" or \"1.9.0\"", v)
	}
	return nil
}

// miseInToolsText is the warning for a [mise] tool whose name is also a
// [tools] id: both would install it.
const miseInToolsText = "also in [tools]; it would be installed twice"

// mise checks the [mise] section; tools is the [tools] section, whose ids
// are compared with the [mise] tool names.
func (v *validator) mise(m Mise, tools map[string]Tool) {
	if m.Tools == nil {
		v.errorf("mise", "missing required key tools")
		return
	}
	if len(m.Tools) == 0 {
		v.errorf("mise.tools", "must list at least one tool")
		return
	}
	for _, name := range slices.Sorted(maps.Keys(m.Tools)) {
		p := child("mise.tools", name)
		version := m.Tools[name]
		nameOK := v.noControl(p, "name", name)
		versionOK := v.noControl(p, "value", version)
		if !nameOK {
			continue
		}
		if err := CheckMiseTool(name); err != nil {
			if errors.Is(err, ErrMiseBackend) {
				v.issues = append(v.issues, Issue{Severity: Warning, Path: p, Message: err.Error()})
			} else {
				v.errorf(p, "%s", err)
			}
			continue
		}
		if !versionOK {
			continue
		}
		if err := CheckMiseVersion(version); err != nil {
			v.errorf(p, "%s", err)
		}
		if _, ok := tools[name]; ok {
			v.issues = append(v.issues, Issue{Severity: Warning, Path: p, Message: miseInToolsText})
		}
	}
}
