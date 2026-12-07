package packing

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/secrets"
)

// This file is the policy for [env_vars] and [folders]: what pack writes
// of the values read, and the folders it proposes.

// HomeTemplate is the template written for the home directory of the
// user in an [env_vars] value, so that neither the user name nor the home
// path of this machine is written.
const HomeTemplate = "{{ user.home }}"

// EnvVar is a variable pack writes to [env_vars].
type EnvVar struct {
	Name string
	// Value is the value written: with HomeTemplate for the home
	// directory, or the marker ${secret:NAME} when the value read looks
	// like a secret.
	Value string
	// Secret is the kind of secret found, when Value is the marker; empty
	// otherwise.
	Secret string
}

// SecretMarker returns the marker of a secret named name: ${secret:NAME}.
func SecretMarker(name string) string { return "${secret:" + name + "}" }

// Folder is a folder pack writes to [folders].
type Folder struct {
	Name string
	// Path is the path written: ~/… under the home directory.
	Path string
	// Detected is true for a folder of CommonFolders found, which is
	// proposed but written only when asked; false for one given with
	// --folder.
	Detected bool
}

// CommonFolders are the work folders pack looks for in the home
// directory, in order.
var CommonFolders = []string{"code", "projects", "Projects", "src", "dev", "work", "repos", "go"}

// ReadFolders returns the folders of CommonFolders that are directories
// in the home directory, or symbolic links to one, as ~/<folder>. The
// name is the folder in lower case; when two folders have the same name,
// such as ~/projects and ~/Projects, the second is the same directory on
// a file system that ignores case and is skipped, or else it gets the
// name with "-2". fsys is rooted at "/"; nil or a home that is not an
// absolute path finds none.
func ReadFolders(fsys fs.FS, home string) []Folder {
	if fsys == nil || home == "" || !path.IsAbs(home) {
		return nil
	}
	home = path.Clean(home)
	var out []Folder
	infos := map[string]fs.FileInfo{}
	for _, dir := range CommonFolders {
		info, err := fs.Stat(fsys, strings.TrimPrefix(path.Join(home, dir), "/"))
		if err != nil || !info.IsDir() {
			continue
		}
		name := strings.ToLower(dir)
		if seen, ok := infos[name]; ok {
			if os.SameFile(seen, info) {
				continue
			}
			name += "-2"
		}
		infos[name] = info
		out = append(out, Folder{Name: name, Path: "~/" + dir, Detected: true})
	}
	return out
}

// ParseFolder returns the folder of a NAME=PATH argument. An absolute
// path under home is written as ~/…; the path must be one valise.toml
// accepts in [folders]: absolute or starting with ~, without "..", not a
// system directory.
func ParseFolder(arg, home string) (Folder, error) {
	name, p, ok := strings.Cut(arg, "=")
	if !ok || name == "" || p == "" {
		return Folder{}, errors.New("use NAME=PATH, such as code=~/code")
	}
	if home != "" && path.IsAbs(home) && path.Clean(home) != "/" {
		home = path.Clean(home)
		if p == home {
			p = "~"
		} else if rel, ok := strings.CutPrefix(p, home+"/"); ok {
			p = "~/" + rel
		}
	}
	f := Folder{Name: name, Path: p}
	if reason := folderReason(f); reason != "" {
		m := sectionManifest()
		m.Folders = map[string]string{f.Name: f.Path}
		if msg := firstError(m, "folders"); msg != "" && utf8.ValidString(p) && !strings.HasPrefix(reason, "looks like") {
			// The value is the argument itself: the message may show it.
			reason = msg
		}
		return Folder{}, errors.New(reason)
	}
	return f, nil
}

// folderReason returns why f is not written, or "" when it is.
func folderReason(f Folder) string {
	switch {
	case !utf8.ValidString(f.Name) || !utf8.ValidString(f.Path):
		return "not valid UTF-8"
	case secretReason(f.Name) != "":
		return secretReason(f.Name)
	case secretReason(f.Path) != "":
		return secretReason(f.Path)
	}
	m := sectionManifest()
	m.Folders = map[string]string{f.Name: f.Path}
	if firstError(m, "folders") != "" {
		return "not a valid folder (an absolute path or one starting with ~, without \"..\", not a system directory)"
	}
	return ""
}

// checkFolders returns the folders of in that pack writes, sorted by
// name, the later of two with the same name winning, and those it leaves
// out.
func checkFolders(in []Folder) ([]Folder, []LeftOut) {
	byName := map[string]Folder{}
	for _, f := range in {
		byName[f.Name] = f
	}
	var kept []Folder
	var leftOut []LeftOut
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		f := byName[name]
		if reason := folderReason(f); reason != "" {
			leftOut = append(leftOut, LeftOut{Field: FieldPath("folders", name), Reason: reason})
			continue
		}
		kept = append(kept, f)
	}
	return kept, leftOut
}

// checkEnvVars returns the variables of vars that pack writes, sorted by
// name, those it leaves out and notes. The home directory home is
// replaced by HomeTemplate; a value that looks like a secret is written
// as its marker, with a note; a value with control characters, invalid
// UTF-8 or the text of a template or a marker is left out. When
// redactUser is not empty, a value that still holds it as a word is left
// out too.
//
// A variable whose name says it is a secret (IsSecretName), or whose value
// is a URL with user information, is written as its marker too. With
// redact, GOPRIVATE and a GOPROXY or NPM_CONFIG_PREFIX naming a host
// other than the public ones are left out: they may reveal internal
// hosts; when redactUser is empty a note says the values were not
// checked for the user name.
func checkEnvVars(vars map[string]string, home string, redact bool, redactUser string) ([]EnvVar, []LeftOut, []Note) {
	var kept []EnvVar
	var leftOut []LeftOut
	var notes []Note
	if redact && redactUser == "" && len(vars) > 0 {
		notes = append(notes, Note{"env", "user name unknown: values were not checked for it"})
	}
	for _, name := range slices.Sorted(maps.Keys(vars)) {
		v := vars[name]
		reason := ""
		var kind string
		switch {
		case !manifest.EnvNamePattern.MatchString(name):
			reason = "not a valid variable name"
		case secretReason(name) != "":
			reason = "name " + secretReason(name)
		case IsSecretName(name):
			kind = KindByName
			if found := secrets.Scan(v); len(found) > 0 {
				kind = string(found[0].Kind)
			}
			v = SecretMarker(name)
		case !utf8.ValidString(v):
			reason = "not valid UTF-8"
		case strings.ContainsFunc(v, unicode.IsControl):
			reason = "has line breaks or control characters"
		case strings.Contains(v, "{{") || strings.Contains(v, "${secret:"):
			reason = "holds {{ or ${secret:, which valise.toml would read as a template or a secret marker"
		default:
			if found := secrets.Scan(v); len(found) > 0 {
				kind = string(found[0].Kind)
				v = SecretMarker(name)
			} else if urlUserinfo.MatchString(v) {
				kind = KindURLUserinfo
				v = SecretMarker(name)
			} else {
				if redact && revealsHost(name, v) {
					reason = "may reveal internal hosts"
				}
				v = withHomeTemplate(v, home)
			}
		}
		if reason == "" && redactUser != "" && hasWord(literalText(v, name), redactUser) {
			reason = "contains the user name"
		}
		if reason == "" {
			m := sectionManifest()
			m.EnvVars = map[string]string{name: v}
			if firstError(m, "env_vars") != "" {
				reason = "not a valid env_vars value"
			}
		}
		if reason != "" {
			leftOut = append(leftOut, LeftOut{Field: FieldPath("env_vars", name), Reason: reason})
			continue
		}
		if kind != "" {
			notes = append(notes, Note{"env", fmt.Sprintf("%s: looks like a %s; written as %s", name, kind, SecretMarker(name))})
		}
		kept = append(kept, EnvVar{Name: name, Value: v, Secret: kind})
	}
	return kept, leftOut, notes
}

// The kinds of EnvVar.Secret besides those of package secrets: a
// variable whose name says it is a secret, and a URL with user
// information.
const (
	KindByName      = "secret by its name"
	KindURLUserinfo = "URL with credentials"
)

// urlUserinfo matches a URL with user information: scheme://…@host, with
// or without a password.
var urlUserinfo = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^/?#\s]*@`)

// publicHosts are the hosts of GOPROXY and NPM_CONFIG_PREFIX that --redact
// keeps: the public Go module proxy and npm registry.
var publicHosts = []string{"proxy.golang.org", "registry.npmjs.org"}

// revealsHost reports whether the value v of name may reveal an internal
// host: any GOPRIVATE, and a GOPROXY or NPM_CONFIG_PREFIX naming a host
// other than publicHosts (direct and off name none; a path names none).
func revealsHost(name, v string) bool {
	switch name {
	case "GOPRIVATE":
		return v != ""
	case "GOPROXY", "NPM_CONFIG_PREFIX":
	default:
		return false
	}
	for _, el := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == '|' }) {
		el = strings.TrimSpace(el)
		var host string
		switch _, rest, isURL := strings.Cut(el, "://"); {
		case el == "direct" || el == "off":
			continue
		case isURL:
			host, _, _ = strings.Cut(rest, "/")
		case name == "GOPROXY":
			host, _, _ = strings.Cut(el, "/")
		default:
			continue
		}
		if i := strings.LastIndexByte(host, ':'); i >= 0 {
			host = host[:i]
		}
		if host != "" && !slices.Contains(publicHosts, strings.ToLower(host)) {
			return true
		}
	}
	return false
}

// FieldPath returns the path of the key name of section for the review,
// such as env_vars.EDITOR, or only the section when the name itself looks
// like a secret.
func FieldPath(section, name string) string {
	if secretReason(name) != "" || !utf8.ValidString(name) {
		return section
	}
	return section + "." + manifest.QuoteKey(name)
}

// withHomeTemplate returns v with home replaced by HomeTemplate where it
// is a whole path: at the start of v, after ':', '=', ',', a space or the
// "file://" of a URL, and followed by the end, '/', ':', ',' or a space. "/home/janet" is not under
// "/home/jane". A home of "/" is never replaced.
func withHomeTemplate(v, home string) string {
	if home == "" || !path.IsAbs(home) || path.Clean(home) == "/" {
		return v
	}
	home = path.Clean(home)
	var b strings.Builder
	last := 0
	for i := 0; i < len(v); {
		j := strings.Index(v[i:], home)
		if j < 0 {
			break
		}
		start, end := i+j, i+j+len(home)
		left := start == 0 || strings.IndexByte(":= ,", v[start-1]) >= 0 || strings.HasSuffix(v[:start], "file://")
		if left && (end == len(v) || strings.IndexByte("/: ,", v[end]) >= 0) {
			b.WriteString(v[last:start])
			b.WriteString(HomeTemplate)
			last, i = end, end
			continue
		}
		i = start + 1
	}
	b.WriteString(v[last:])
	return b.String()
}

// literalText is v without the templates and the secret marker of name
// that pack writes, which hold no data of the user.
func literalText(v, name string) string {
	return strings.NewReplacer(HomeTemplate, " ", SecretMarker(name), " ").Replace(v)
}

// hasWord reports whether word appears in s, ignoring case, between
// characters that are not letters or digits.
func hasWord(s, word string) bool {
	s, word = strings.ToLower(s), strings.ToLower(word)
	for i := 0; ; {
		j := strings.Index(s[i:], word)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(word)
		before, _ := utf8.DecodeLastRuneInString(s[:start])
		after, _ := utf8.DecodeRuneInString(s[end:])
		if (start == 0 || !isWordRune(before)) && (end == len(s) || !isWordRune(after)) {
			return true
		}
		i = start + 1
	}
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// sectionManifest returns an empty manifest of schema 1.
func sectionManifest() *manifest.Manifest {
	schema := int64(manifest.SupportedSchema)
	return &manifest.Manifest{Valise: &manifest.Valise{Schema: &schema}}
}

// firstError returns the message of the first error valise.toml reports
// for m under section, or "".
func firstError(m *manifest.Manifest, section string) string {
	for _, issue := range m.Validate() {
		if issue.Severity == manifest.Error && strings.HasPrefix(issue.Path, section) {
			return issue.Message
		}
	}
	return ""
}
