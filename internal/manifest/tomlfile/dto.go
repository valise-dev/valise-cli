package tomlfile

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	toml "github.com/pelletier/go-toml/v2"

	"github.com/valise-dev/valise-cli/internal/manifest"
)

// The DTOs mirror the TOML layout of schema v1. Pointers tell absent values
// apart from empty ones; the domain applies defaults and validation.

type fileDTO struct {
	Valise   *valiseDTO         `toml:"valise"`
	Envs     *envsDTO           `toml:"envs"`
	Tools    map[string]toolDTO `toml:"tools"`
	Mise     *miseDTO           `toml:"mise"`
	Shell    *shellDTO          `toml:"shell"`
	Git      *gitDTO            `toml:"git"`
	Folders  map[string]string  `toml:"folders"`
	EnvVars  map[string]string  `toml:"env_vars"`
	Dotfiles *dotfilesDTO       `toml:"dotfiles"`
	Ports    *portsDTO          `toml:"ports"`
	Firewall *firewallDTO       `toml:"firewall"`
	Network  *networkDTO        `toml:"network"`
	Hooks    *hooksDTO          `toml:"hooks"`
}

type valiseDTO struct {
	Schema *int64  `toml:"schema"`
	Type   *string `toml:"type"`
	Name   *string `toml:"name"`
}

type envsDTO struct {
	Include []string `toml:"include"`
}

type toolTableDTO struct {
	Version   *string  `toml:"version"`
	Service   *bool    `toml:"service"`
	Platforms []string `toml:"platforms"`
}

type miseDTO struct {
	Tools map[string]string `toml:"tools"`
}

type shellDTO struct {
	Default *string `toml:"default"`
}

type gitDTO struct {
	Name          *string `toml:"name"`
	Email         *string `toml:"email"`
	DefaultBranch *string `toml:"default_branch"`
}

type dotfilesDTO struct {
	Source *string `toml:"source"`
	Mode   *string `toml:"mode"`
}

type portsDTO struct {
	Listen []listenDTO `toml:"listen"`
}

type listenDTO struct {
	Port     *int64  `toml:"port"`
	Protocol *string `toml:"protocol"`
	Service  *string `toml:"service"`
	Bind     *string `toml:"bind"`
}

type firewallDTO struct {
	Tool            *string           `toml:"tool"`
	DefaultIncoming *string           `toml:"default_incoming"`
	Rules           []firewallRuleDTO `toml:"rules"`
}

type firewallRuleDTO struct {
	Action   *string `toml:"action"`
	Port     *int64  `toml:"port"`
	Protocol *string `toml:"protocol"`
	From     *string `toml:"from"`
	Comment  *string `toml:"comment"`
}

type networkDTO struct {
	DNS      []string       `toml:"dns"`
	Hostname *string        `toml:"hostname"`
	Hosts    []hostEntryDTO `toml:"hosts"`
}

type hostEntryDTO struct {
	IP    *string  `toml:"ip"`
	Names []string `toml:"names"`
}

type hooksDTO struct {
	PostUnpack []string `toml:"post_unpack"`
}

// toolDTO accepts both forms of a [tools] entry: a version string
// (node = "22") or a table, inline or not, with toolTableDTO fields.
//
// Its UnmarshalTOML never fails: go-toml would stop the whole decode and
// report positions relative to the tool fragment, so problems are kept in
// problem and reported later with the tool id and a position in the file.
//
// Dotted keys (postgresql.service = true in [tools]) reach UnmarshalTOML one
// value at a time and would overwrite each other; checkKeys rejects them and
// hides whatever this type decoded for those tools.
type toolDTO struct {
	short   *string
	table   toolTableDTO
	problem *toolProblem
}

// toolProblem is a decoding problem inside one tool entry. segments is the
// path relative to the tool, quoted like index segments (empty for the tool
// itself, ["service"] for its service key).
type toolProblem struct {
	segments []string
	message  string
}

// valueKey is the key used to decode a single TOML value on its own.
const valueKey = "v"

// UnmarshalTOML implements unstable.Unmarshaler. data is either the raw value
// (a string or an inline table) or the key-values of a [tools.<id>] table.
func (t *toolDTO) UnmarshalTOML(data []byte) error {
	*t = toolDTO{}
	data = bytes.TrimSpace(data)
	asValue := append([]byte(valueKey+" = "), data...)

	var probe struct {
		V any `toml:"v"`
	}
	if err := toml.Unmarshal(asValue, &probe); err != nil {
		// Not a single value: the body of a [tools.<id>] table.
		if err := toml.Unmarshal(data, &t.table); err != nil {
			t.fail(err, data, 0)
		}
		return nil
	}
	switch v := probe.V.(type) {
	case string:
		t.short = &v
	case map[string]any:
		var inline struct {
			V toolTableDTO `toml:"v"`
		}
		if err := toml.Unmarshal(asValue, &inline); err != nil {
			t.fail(err, asValue, 1)
			return nil
		}
		t.table = inline.V
	default:
		t.problem = &toolProblem{message: fmt.Sprintf("expected a version string or a table, got %s", tomlKind(v))}
	}
	return nil
}

// fail records err raised while decoding fragment. Its position is relative
// to the fragment, so it is turned into the path of the key it belongs to,
// dropping the first skip segments (the wrapper key of inline values).
func (t *toolDTO) fail(err error, fragment []byte, skip int) {
	var de *toml.DecodeError
	if !errors.As(err, &de) {
		t.problem = &toolProblem{message: err.Error()}
		return
	}
	line, col := de.Position()
	var segs []string
	if e, ok := buildIndex(fragment).entryAt(position{line: line, column: col}); ok && len(e.segments) > skip {
		segs = e.segments[skip:]
	}
	t.problem = &toolProblem{segments: segs, message: decodeMessage(de)}
}

func (t toolDTO) toDomain() manifest.Tool {
	if t.short != nil {
		return manifest.Tool{Version: t.short}
	}
	tool := manifest.Tool{Version: t.table.Version, LongForm: true}
	if t.table.Service != nil {
		tool.Service = *t.table.Service
	}
	tool.Platforms = convertAll[manifest.Platform](t.table.Platforms)
	return tool
}

// tomlKind names the TOML type of a value decoded into an interface.
func tomlKind(v any) string {
	switch v.(type) {
	case int64:
		return "integer"
	case float64:
		return "float"
	case bool:
		return "boolean"
	case []any:
		return "array"
	case map[string]any:
		return "table"
	case time.Time, toml.LocalDate, toml.LocalTime, toml.LocalDateTime:
		return "date-time"
	default:
		return fmt.Sprintf("%T", v)
	}
}

func (f fileDTO) toDomain() manifest.Manifest {
	m := manifest.Manifest{Folders: f.Folders, EnvVars: f.EnvVars}
	if f.Valise != nil {
		m.Valise = &manifest.Valise{
			Schema: f.Valise.Schema,
			Type:   (*manifest.EnvType)(f.Valise.Type),
			Name:   f.Valise.Name,
		}
	}
	if f.Envs != nil {
		m.Envs = &manifest.Envs{Include: f.Envs.Include}
	}
	if f.Tools != nil {
		m.Tools = make(map[string]manifest.Tool, len(f.Tools))
		for _, id := range slices.Sorted(maps.Keys(f.Tools)) {
			m.Tools[id] = f.Tools[id].toDomain()
		}
	}
	if f.Mise != nil {
		m.Mise = &manifest.Mise{Tools: f.Mise.Tools}
	}
	if f.Shell != nil {
		m.Shell = &manifest.Shell{Default: (*manifest.ShellName)(f.Shell.Default)}
	}
	if f.Git != nil {
		m.Git = &manifest.Git{Name: f.Git.Name, Email: f.Git.Email, DefaultBranch: f.Git.DefaultBranch}
	}
	if f.Dotfiles != nil {
		m.Dotfiles = &manifest.Dotfiles{Source: f.Dotfiles.Source, Mode: (*manifest.DotfilesMode)(f.Dotfiles.Mode)}
	}
	if f.Ports != nil {
		m.Ports = &manifest.Ports{}
		for _, l := range f.Ports.Listen {
			m.Ports.Listen = append(m.Ports.Listen, manifest.Listen{
				Port:     l.Port,
				Protocol: (*manifest.Protocol)(l.Protocol),
				Service:  l.Service,
				Bind:     l.Bind,
			})
		}
	}
	if f.Firewall != nil {
		m.Firewall = f.Firewall.toDomain()
	}
	if f.Network != nil {
		m.Network = &manifest.Network{DNS: f.Network.DNS, Hostname: f.Network.Hostname}
		for _, h := range f.Network.Hosts {
			m.Network.Hosts = append(m.Network.Hosts, manifest.HostEntry{IP: h.IP, Names: h.Names})
		}
	}
	if f.Hooks != nil {
		m.Hooks = &manifest.Hooks{PostUnpack: f.Hooks.PostUnpack}
	}
	return m
}

func (f firewallDTO) toDomain() *manifest.Firewall {
	fw := &manifest.Firewall{
		Tool:            f.Tool,
		DefaultIncoming: (*manifest.Action)(f.DefaultIncoming),
	}
	for _, r := range f.Rules {
		fw.Rules = append(fw.Rules, manifest.FirewallRule{
			Action:   (*manifest.Action)(r.Action),
			Port:     r.Port,
			Protocol: (*manifest.Protocol)(r.Protocol),
			From:     r.From,
			Comment:  r.Comment,
		})
	}
	return fw
}

func convertAll[T ~string](in []string) []T {
	if in == nil {
		return nil
	}
	out := make([]T, len(in))
	for i, s := range in {
		out[i] = T(s)
	}
	return out
}
