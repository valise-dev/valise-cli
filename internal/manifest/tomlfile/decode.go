// Package tomlfile reads valise.toml files into a manifest.Manifest and
// reports problems as diagnostics with line and column.
//
// Decoding runs in stages: TOML syntax, schema version, unknown keys and
// sections (with "did you mean" suggestions), types, and finally the domain
// rules of manifest.Validate, followed by the extra checks the caller passes
// (such as the tool catalog checks). Problems are accumulated and sorted by
// position. A syntax error or a schema newer than supported stops decoding;
// a type error only leaves its section out of the domain validation.
//
// Positions are 1-based; columns count bytes.
package tomlfile

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	toml "github.com/pelletier/go-toml/v2"

	"github.com/valise-dev/valise-cli/internal/manifest"
)

// Check is an extra validation of a decoded manifest, such as the checks of
// its tools against the catalog. Its issues are located in the file like
// those of manifest.Validate. It must not change the manifest.
type Check func(*manifest.Manifest) manifest.Issues

// Load reads and decodes the manifest at path, running checks after the
// domain rules. The error is only for I/O problems; problems in the content
// are returned as diagnostics, see Decode.
func Load(path string, checks ...Check) (*manifest.Manifest, Diagnostics, error) {
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, nil, fmt.Errorf("read manifest: %w", err)
	}
	m, diags := Decode(path, data, checks...)
	return m, diags, nil
}

// Decode decodes and validates the content of a valise.toml file. filename
// is only used in diagnostics.
//
// checks run, in order, after manifest.Validate whenever the file could be
// decoded (no syntax error, a supported schema), even if earlier stages
// found errors, so that every problem is reported at once. An issue of a
// check is left out when manifest.Validate reported an error at its path or
// a parent of it (an invalid tool id is not also reported as an unknown
// tool), or when it is under a section that failed to decode.
//
// The manifest is nil when the diagnostics contain errors; warnings alone do
// not prevent loading it.
func Decode(filename string, data []byte, checks ...Check) (*manifest.Manifest, Diagnostics) {
	d := &decoding{file: filename, data: data, checks: checks}
	m := d.run()
	d.diags.sort()
	if d.diags.HasErrors() {
		return nil, d.diags
	}
	return m, d.diags
}

// decoding holds the state of one Decode call.
type decoding struct {
	file   string
	data   []byte
	checks []Check
	index  *positionIndex
	diags  Diagnostics
	// suppressed paths already have an error that makes their decoded value
	// unreliable (a broken section, a tool written with dotted keys); other
	// problems under them are not reported.
	suppressed []string
}

func (d *decoding) run() *manifest.Manifest {
	var doc map[string]any
	if err := toml.Unmarshal(d.data, &doc); err != nil {
		d.syntaxError(err)
		return nil
	}
	d.index = buildIndex(d.data)

	// A newer schema may have keys this version does not know: report only
	// the schema problem.
	if schema, ok := schemaOf(doc); ok && schema > manifest.SupportedSchema {
		m := manifest.Manifest{Valise: &manifest.Valise{Schema: &schema}}
		d.addIssues(m.Validate())
		return nil
	}

	d.checkKeys()
	dto := d.decodeSections(doc)
	d.toolProblems(dto.Tools)

	m := dto.toDomain()
	validated := m.Validate()
	d.addIssues(validated)
	for _, check := range d.checks {
		d.addIssues(withoutErrorsAbove(check(&m), validated))
	}
	return &m
}

// withoutErrorsAbove leaves out the issues whose path, or a parent of it,
// has an error in validated, the issues of manifest.Validate. Diagnostics of
// the parser, such as an unknown key in a tool table, do not hide them: the
// key says nothing about whether the tool exists.
func withoutErrorsAbove(issues, validated manifest.Issues) manifest.Issues {
	kept := make(manifest.Issues, 0, len(issues))
	for _, is := range issues {
		if !slices.ContainsFunc(validated, func(v manifest.Issue) bool {
			return v.Severity == manifest.Error && v.Path != "" && within(is.Path, v.Path)
		}) {
			kept = append(kept, is)
		}
	}
	return kept
}

func newDecoder(data []byte) *toml.Decoder {
	return toml.NewDecoder(bytes.NewReader(data)).EnableUnmarshalerInterface()
}

// schemaOf returns valise.schema when it is an integer.
func schemaOf(doc map[string]any) (int64, bool) {
	valise, ok := doc["valise"].(map[string]any)
	if !ok {
		return 0, false
	}
	schema, ok := valise["schema"].(int64)
	return schema, ok
}

// decodeSections decodes the file into the DTOs. go-toml stops at the first
// type error and leaves no usable result, so when the whole file does not
// decode, each section is decoded on its own (re-encoded from the generic
// document) and only the sections with type errors are left out. The first
// type error of each broken section is reported (go-toml stops at the first
// one in a fragment); the very first at the exact position given by go-toml,
// the others at the position of their value in the index.
func (d *decoding) decodeSections(doc map[string]any) fileDTO {
	var dto fileDTO
	err := newDecoder(d.data).Decode(&dto)
	if err == nil {
		return dto
	}
	first := d.typeError(err)

	dto = fileDTO{}
	for _, section := range allowedKeys[""] {
		value, ok := doc[section]
		if !ok {
			continue
		}
		fragment, err := toml.Marshal(map[string]any{section: value})
		if err == nil {
			var probe fileDTO
			if err = newDecoder(fragment).Decode(&probe); err == nil {
				err = newDecoder(fragment).Decode(&dto)
			}
		}
		if err != nil {
			if section != first {
				d.fragmentTypeError(fragment, err)
			}
			d.suppress(section)
		}
	}
	if dto.Valise == nil && slices.Contains(d.suppressed, "valise") {
		// The section exists but is broken: do not report it as missing.
		dto.Valise = &valiseDTO{}
	}
	return dto
}

// suppress hides further problems under path.
func (d *decoding) suppress(path string) {
	d.suppressed = append(d.suppressed, path)
}

func (d *decoding) isSuppressed(path string) bool {
	return slices.ContainsFunc(d.suppressed, func(p string) bool { return within(path, p) })
}

// toolProblems reports values of [tools] that could not be decoded.
func (d *decoding) toolProblems(tools map[string]toolDTO) {
	for _, id := range slices.Sorted(maps.Keys(tools)) {
		pr := tools[id].problem
		if pr == nil {
			continue
		}
		segs := []string{"tools", manifest.QuoteKey(id)}
		segs = append(segs, pr.segments...)
		path := strings.Join(segs, ".")
		if d.isSuppressed(path) {
			continue
		}
		d.add(d.diagnostic(d.index.lookup(path), path, pr.message))
	}
}

func (d *decoding) syntaxError(err error) {
	var de *toml.DecodeError
	if errors.As(err, &de) {
		line, col := de.Position()
		d.add(d.diagnostic(position{line: line, column: col}, "", strings.TrimPrefix(de.Error(), "toml: ")))
		return
	}
	d.add(d.diagnostic(position{line: 1, column: 1}, "", err.Error()))
}

// typeError reports a value whose TOML type does not match the schema and
// returns the top-level section it belongs to ("" if unknown). go-toml
// reports the position of the value; the path is the key that precedes it.
func (d *decoding) typeError(err error) string {
	var de *toml.DecodeError
	if !errors.As(err, &de) {
		d.add(d.diagnostic(position{line: 1, column: 1}, "", err.Error()))
		return ""
	}
	line, col := de.Position()
	pos := position{line: line, column: col}
	e, ok := d.index.entryAt(pos)
	if !ok {
		d.add(d.diagnostic(pos, "", decodeMessage(de)))
		return ""
	}
	d.add(d.diagnostic(pos, e.path(), decodeMessage(de)))
	return unindexed(e.segments[0])
}

// fragmentTypeError reports a type error found while decoding one section
// re-encoded as fragment: the error position is relative to the fragment, so
// it is turned into a path and located in the file through the index.
func (d *decoding) fragmentTypeError(fragment []byte, err error) {
	var de *toml.DecodeError
	if !errors.As(err, &de) {
		d.add(d.diagnostic(position{line: 1, column: 1}, "", err.Error()))
		return
	}
	line, col := de.Position()
	path := buildIndex(fragment).pathAt(position{line: line, column: col})
	d.add(d.diagnostic(d.index.valueOf(path), path, decodeMessage(de)))
}

var (
	mismatchMessage = regexp.MustCompile(`^cannot decode TOML (.+?) into (?:struct field \S+ of type )?(\S+)$`)
	storeMessage    = regexp.MustCompile(`^cannot store an? (.+?) in an? (\S+)$`)
)

// decodeMessage rewrites go-toml type errors in schema terms, for example
// "expected an integer, got string".
func decodeMessage(de *toml.DecodeError) string {
	msg := strings.TrimPrefix(de.Error(), "toml: ")
	if m := mismatchMessage.FindStringSubmatch(msg); m != nil {
		return fmt.Sprintf("expected %s, got %s", goTypeName(m[2]), m[1])
	}
	if m := storeMessage.FindStringSubmatch(msg); m != nil {
		return fmt.Sprintf("expected %s, got %s", goTypeName(m[2]), m[1])
	}
	return msg
}

// goTypeName names a Go type from a go-toml message as a TOML type.
func goTypeName(t string) string {
	t = strings.TrimLeft(t, "*")
	switch {
	case strings.HasPrefix(t, "[]"), t == "slice":
		return "an array"
	case strings.HasPrefix(t, "map["), t == "struct", t == "map", strings.Contains(t, "."):
		return "a table"
	case strings.HasPrefix(t, "int"), strings.HasPrefix(t, "uint"):
		return "an integer"
	case strings.HasPrefix(t, "float"):
		return "a float"
	case t == "bool":
		return "a boolean"
	case t == "string":
		return "a string"
	default:
		return t
	}
}

func (d *decoding) addIssues(issues manifest.Issues) {
	for _, is := range issues {
		if is.Path != "" && d.isSuppressed(is.Path) {
			continue
		}
		diag := d.diagnostic(d.index.lookup(is.Path), is.Path, is.Message)
		diag.Severity = is.Severity
		d.add(diag)
	}
}

func (d *decoding) diagnostic(pos position, path, msg string) Diagnostic {
	return Diagnostic{File: d.file, Line: pos.line, Column: pos.column, Severity: manifest.Error, Path: path, Message: msg}
}

func (d *decoding) add(diag Diagnostic) {
	d.diags = append(d.diags, diag)
}
