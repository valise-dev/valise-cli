package locale

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		in   string
		want Name
		ok   bool
	}{
		{"en_US.UTF-8", Name{Language: "en", Territory: "US", Codeset: "UTF-8"}, true},
		{"de_DE@euro", Name{Language: "de", Territory: "DE", Modifier: "euro"}, true},
		{"sr_RS.UTF-8@latin", Name{Language: "sr", Territory: "RS", Codeset: "UTF-8", Modifier: "latin"}, true},
		{"eo", Name{Language: "eo"}, true},
		{"ast_ES.utf8", Name{Language: "ast", Territory: "ES", Codeset: "utf8"}, true},
		{"C", Name{}, false},
		{"C.UTF-8", Name{}, false},
		{"POSIX", Name{}, false},
		{"", Name{}, false},
		{"en_us.UTF-8", Name{}, false},
		{"en_US.UTF-8 UTF-8", Name{}, false},
		{"en_US.UTF-8;rm", Name{}, false},
		{"$LANG", Name{}, false},
		{"../en_US", Name{}, false},
		{"en_US.UTF-8\n", Name{}, false},
		{"-en_US", Name{}, false},
	}
	for _, tt := range tests {
		got, ok := Parse(tt.in)
		if ok != tt.ok || got != tt.want {
			t.Errorf("Parse(%q) = %+v, %v, want %+v, %v", tt.in, got, ok, tt.want, tt.ok)
		}
		if ok && got.String() != tt.in {
			t.Errorf("Parse(%q).String() = %q", tt.in, got.String())
		}
	}
}

func TestKey(t *testing.T) {
	tests := []struct{ in, want string }{
		{"en_US.UTF-8", "en_US.utf8"},
		{"en_US.utf8", "en_US.utf8"},
		{"en_US.ISO-8859-15", "en_US.iso885915"},
		{"en_US.88591", "en_US.iso88591"},
		{"de_DE@euro", "de_DE@euro"},
		{"en_US", "en_US"},
	}
	for _, tt := range tests {
		n, ok := Parse(tt.in)
		if !ok {
			t.Fatalf("Parse(%q) failed", tt.in)
		}
		if got := n.Key(); got != tt.want {
			t.Errorf("Key(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
	if got := (Name{Language: "en", Territory: "US", Codeset: "UTF-8"}).Base(); got != "en_US" {
		t.Errorf("Base = %q", got)
	}
}

func TestIsBuiltin(t *testing.T) {
	for _, s := range []string{"C", "POSIX", "C.UTF-8", "C.utf8"} {
		if !IsBuiltin(s) {
			t.Errorf("IsBuiltin(%q) = false", s)
		}
	}
	for _, s := range []string{"", "c", "C.ISO-8859-1", "en_US.UTF-8", "C.", "POSIX.UTF-8"} {
		if IsBuiltin(s) {
			t.Errorf("IsBuiltin(%q) = true", s)
		}
	}
}

func TestIsVariable(t *testing.T) {
	for _, s := range []string{"LANG", "LC_ALL", "LC_TIME", "LC_CTYPE"} {
		if !IsVariable(s) {
			t.Errorf("IsVariable(%q) = false", s)
		}
	}
	for _, s := range []string{"LANGUAGE", "LC_TERMINAL", "LC_TERMINAL_VERSION", "lang"} {
		if IsVariable(s) {
			t.Errorf("IsVariable(%q) = true", s)
		}
	}
}

func TestParseList(t *testing.T) {
	set := ParseList([]byte("C\nC.utf8\nPOSIX\nen_US.utf8\nde_DE@euro\r\nbad name\n"))
	for _, s := range []string{"en_US.UTF-8", "en_US.utf8", "de_DE@euro"} {
		n, _ := Parse(s)
		if !set.Has(n) {
			t.Errorf("ParseList: %s missing", s)
		}
	}
	n, _ := Parse("de_DE.UTF-8")
	if set.Has(n) {
		t.Error("ParseList: de_DE.UTF-8 present")
	}
	if len(set) != 2 {
		t.Errorf("ParseList = %v, want 2 locales", set)
	}
}

const supported = `aa_DJ.UTF-8 UTF-8
de_DE.UTF-8 UTF-8
de_DE ISO-8859-1
de_DE@euro ISO-8859-15
en_US.UTF-8 UTF-8
en_US ISO-8859-1
# en_GB.UTF-8 UTF-8
`

func TestSupported(t *testing.T) {
	tests := []struct {
		name, want string
		ok         bool
	}{
		{"en_US.UTF-8", "en_US.UTF-8 UTF-8", true},
		{"en_US.utf8", "en_US.UTF-8 UTF-8", true},
		{"en_US", "en_US ISO-8859-1", true},
		{"de_DE@euro", "de_DE@euro ISO-8859-15", true},
		{"en_GB.UTF-8", "", false},
		{"fr_FR.UTF-8", "", false},
	}
	for _, tt := range tests {
		n, _ := Parse(tt.name)
		e, ok := Supported([]byte(supported), n)
		if ok != tt.ok || (ok && e.String() != tt.want) {
			t.Errorf("Supported(%s) = %q, %v, want %q, %v", tt.name, e, ok, tt.want, tt.ok)
		}
	}
}

func TestSupportedPrefersCodeset(t *testing.T) {
	data := []byte("xx_YY.UTF-8 ISO-8859-1\nxx_YY.UTF-8 UTF-8\n")
	n, _ := Parse("xx_YY.UTF-8")
	e, ok := Supported(data, n)
	if !ok || e.Charset != "UTF-8" {
		t.Errorf("Supported = %v, %v, want the UTF-8 entry", e, ok)
	}
}

const debianGen = `# This file lists locales that you wish to have built. You can find a list
# of valid supported locales at /usr/share/i18n/SUPPORTED, and you can add
# user defined locales to /usr/local/share/i18n/SUPPORTED. If you change
# this file, you need to rerun locale-gen.


# C.UTF-8 UTF-8
# de_DE.UTF-8 UTF-8
# en_US ISO-8859-1
# en_US.ISO-8859-15 ISO-8859-15
# en_US.UTF-8 UTF-8
`

const archGen = "#  en_US.UTF-8 UTF-8  \n#en_US.UTF-8 UTF-8  \n#en_US ISO-8859-1  \n"

func TestGenStatus(t *testing.T) {
	tests := []struct {
		data, name string
		want       GenState
	}{
		{debianGen, "en_US.UTF-8", GenCommented},
		{debianGen, "fr_FR.UTF-8", GenAbsent},
		{"en_US.UTF-8 UTF-8\n", "en_US.utf8", GenEnabled},
		{"# en_US.UTF-8 UTF-8\nen_US.UTF-8 UTF-8\n", "en_US.UTF-8", GenEnabled},
		{"# you can enable en_US.UTF-8 UTF-8 here\n", "en_US.UTF-8", GenAbsent},
		{"", "en_US.UTF-8", GenAbsent},
	}
	for _, tt := range tests {
		n, _ := Parse(tt.name)
		if got := GenStatus([]byte(tt.data), n); got != tt.want {
			t.Errorf("GenStatus(%q, %s) = %v, want %v", tt.data, tt.name, got, tt.want)
		}
	}
}

func TestEnable(t *testing.T) {
	enUS := &Entry{Name: Name{Language: "en", Territory: "US", Codeset: "UTF-8"}, Charset: "UTF-8"}
	tests := []struct {
		desc, data, name string
		supported        *Entry
		want             string
		changed          bool
	}{
		{
			desc: "debian uncomments", data: debianGen, name: "en_US.UTF-8",
			want: strings.Replace(debianGen, "# en_US.UTF-8 UTF-8\n", "en_US.UTF-8 UTF-8\n", 1), changed: true,
		},
		{
			desc: "codeset spelled otherwise", data: debianGen, name: "en_US.utf8",
			want: strings.Replace(debianGen, "# en_US.UTF-8 UTF-8\n", "en_US.UTF-8 UTF-8\n", 1), changed: true,
		},
		{
			desc: "arch keeps trailing blanks", data: archGen, name: "en_US.UTF-8",
			want: "en_US.UTF-8 UTF-8  \n#en_US.UTF-8 UTF-8  \n#en_US ISO-8859-1  \n", changed: true,
		},
		{
			desc: "already enabled", data: "# en_US.UTF-8 UTF-8\nen_US.UTF-8 UTF-8\n", name: "en_US.UTF-8",
			want: "# en_US.UTF-8 UTF-8\nen_US.UTF-8 UTF-8\n",
		},
		{
			desc: "appended from SUPPORTED", data: "# header\nde_DE.UTF-8 UTF-8", name: "en_US.UTF-8", supported: enUS,
			want: "# header\nde_DE.UTF-8 UTF-8\nen_US.UTF-8 UTF-8\n", changed: true,
		},
		{
			desc: "new file", data: "", name: "en_US.UTF-8", supported: enUS,
			want: "en_US.UTF-8 UTF-8\n", changed: true,
		},
		{
			desc: "crlf kept", data: "a\r\n# en_US.UTF-8 UTF-8\r\nb\r\n", name: "en_US.UTF-8",
			want: "a\r\nen_US.UTF-8 UTF-8\r\nb\r\n", changed: true,
		},
		{
			desc: "prefers the codeset", data: "# en_US.UTF-8 ISO-8859-1\n# en_US.UTF-8 UTF-8\n", name: "en_US.UTF-8",
			want: "# en_US.UTF-8 ISO-8859-1\nen_US.UTF-8 UTF-8\n", changed: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			n, _ := Parse(tt.name)
			got, changed, err := Enable([]byte(tt.data), n, tt.supported)
			if err != nil {
				t.Fatalf("Enable: %v", err)
			}
			if string(got) != tt.want || changed != tt.changed {
				t.Errorf("Enable = %q, %v, want %q, %v", got, changed, tt.want, tt.changed)
			}
			if GenStatus(got, n) != GenEnabled {
				t.Errorf("GenStatus after Enable is not GenEnabled")
			}
		})
	}
}

func TestEnableNotListed(t *testing.T) {
	n, _ := Parse("fr_FR.UTF-8")
	got, changed, err := Enable([]byte(debianGen), n, nil)
	if !errors.Is(err, ErrNotListed) || changed || string(got) != debianGen {
		t.Errorf("Enable = %q, %v, %v, want unchanged and ErrNotListed", got, changed, err)
	}
	if strings.Contains(err.Error(), "\n") {
		t.Errorf("error %q has a newline", err)
	}
}

// TestWithoutCodeset covers the entries glibc names without their codeset.
func TestWithoutCodeset(t *testing.T) {
	const data = "en_US.UTF-8 UTF-8\nen_US ISO-8859-1\nsr_RS UTF-8\nsr_RS@latin UTF-8\nvi_VN UTF-8\nvi_VN.TCVN TCVN5712-1\nde_DE@euro ISO-8859-15\n"
	tests := []struct{ name, want string }{
		{"vi_VN.UTF-8", "vi_VN UTF-8"},
		{"vi_VN.utf8", "vi_VN UTF-8"},
		{"vi_VN", "vi_VN UTF-8"},
		{"en_US.ISO-8859-1", "en_US ISO-8859-1"},
		{"en_US.88591", "en_US ISO-8859-1"},
		{"en_US.UTF-8", "en_US.UTF-8 UTF-8"},
		{"sr_RS.UTF-8@latin", "sr_RS@latin UTF-8"},
		{"sr_RS.UTF-8", "sr_RS UTF-8"},
		{"de_DE.ISO-8859-15@euro", "de_DE@euro ISO-8859-15"},
		{"de_DE.ISO-8859-15", ""},
		{"de_DE.UTF-8@euro", ""},
		{"sr_RS.UTF-8@cyrillic", ""},
		{"vi_VN.ISO-8859-1", ""},
		{"vi.UTF-8", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, ok := Parse(tt.name)
			if !ok {
				t.Fatal("Parse failed")
			}
			e, ok := Supported([]byte(data), n)
			if ok != (tt.want != "") || (ok && e.String() != tt.want) {
				t.Fatalf("Supported = %q, %v, want %q", e, ok, tt.want)
			}
			commented := "# " + strings.ReplaceAll(strings.TrimSuffix(data, "\n"), "\n", "\n# ") + "\n"
			if !ok {
				for _, gen := range []string{data, commented} {
					if got := GenStatus([]byte(gen), n); got != GenAbsent {
						t.Errorf("GenStatus(%q) = %v, want GenAbsent", gen, got)
					}
				}
				return
			}
			if got := GenStatus([]byte(data), n); got != GenEnabled {
				t.Errorf("GenStatus = %v, want GenEnabled", got)
			}
			got, changed, err := Enable([]byte(commented), n, nil)
			if want := strings.Replace(commented, "# "+tt.want+"\n", tt.want+"\n", 1); err != nil || !changed || string(got) != want {
				t.Errorf("Enable = %q, %v, %v, want %q", got, changed, err, want)
			}
			got, changed, err = Enable([]byte("# header\n"), n, &e)
			if want := "# header\n" + tt.want + "\n"; err != nil || !changed || string(got) != want {
				t.Errorf("Enable from SUPPORTED = %q, %v, %v, want %q", got, changed, err, want)
			}
		})
	}
}

// TestExactNameFirst covers a locale listed both with and without its
// codeset: the line named as asked wins, whatever their order.
func TestExactNameFirst(t *testing.T) {
	n, _ := Parse("vi_VN.UTF-8")
	for _, lines := range [][]string{
		{"vi_VN UTF-8", "vi_VN.UTF-8 UTF-8"},
		{"vi_VN.UTF-8 UTF-8", "vi_VN UTF-8"},
	} {
		if e, ok := Supported([]byte(strings.Join(lines, "\n")), n); !ok || e.String() != "vi_VN.UTF-8 UTF-8" {
			t.Errorf("Supported(%q) = %q, %v", lines, e, ok)
		}
		data := "#" + strings.Join(lines, "\n#") + "\n"
		if e, ok := Candidate([]byte(data), n); !ok || e.String() != "vi_VN.UTF-8 UTF-8" {
			t.Errorf("Candidate(%q) = %q, %v", data, e, ok)
		}
		want := strings.Replace(data, "#vi_VN.UTF-8 UTF-8\n", "vi_VN.UTF-8 UTF-8\n", 1)
		if got, changed, err := Enable([]byte(data), n, nil); err != nil || !changed || string(got) != want {
			t.Errorf("Enable(%q) = %q, %v, %v, want %q", data, got, changed, err, want)
		}
	}

	// A line that enables it is enough, however it names it.
	enabled := "# vi_VN.UTF-8 UTF-8\nvi_VN UTF-8\n"
	if got, changed, err := Enable([]byte(enabled), n, nil); err != nil || changed || string(got) != enabled {
		t.Errorf("Enable(%q) = %q, %v, %v, want unchanged", enabled, got, changed, err)
	}
}

func TestCharmapMatches(t *testing.T) {
	tests := []struct {
		out, name string
		want      bool
	}{
		{"UTF-8\n", "vi_VN.UTF-8", true},
		{"UTF-8\n", "vi_VN.utf8", true},
		{"ISO-8859-1\n", "en_US.ISO-8859-1", true},
		{"ISO-8859-1\n", "en_US.88591", true},
		{"UTF-8\n", "sr_RS.UTF-8@latin", true},
		{"ANSI_X3.4-1968\n", "en_XX.UTF-8", false},
		{"ANSI_X3.4-1968\n", "en_XX.ANSI-X341968", false},
		{"US-ASCII\n", "en_XX.US-ASCII", false},
		{"ISO-8859-1\n", "en_US.UTF-8", false},
		{"UTF-8\n", "vi_VN", false},
		{"", "en_US.UTF-8", false},
		{"", "en_US.-", false},
		{"UTF-8\nUTF-8\n", "en_US.UTF-8", false},
	}
	for _, tt := range tests {
		n, ok := Parse(tt.name)
		if !ok {
			t.Fatalf("Parse(%q) failed", tt.name)
		}
		if got := CharmapMatches([]byte(tt.out), n); got != tt.want {
			t.Errorf("CharmapMatches(%q, %s) = %v, want %v", tt.out, tt.name, got, tt.want)
		}
	}
}

func FuzzEnable(f *testing.F) {
	f.Add([]byte(debianGen), "en_US.UTF-8", false)
	f.Add([]byte(archGen), "en_US.utf8", false)
	f.Add([]byte("en_US.UTF-8 UTF-8"), "de_DE@euro", false)
	f.Add([]byte("#\n# \n#en_US\n"), "en_US", false)
	f.Add([]byte("# vi_VN UTF-8\n#vi_VN.UTF-8 UTF-8\n"), "vi_VN.UTF-8", true)
	f.Add([]byte("en_US ISO-8859-1\n"), "en_US.UTF-8", true)
	f.Add([]byte("# sr_RS UTF-8\n# sr_RS@latin UTF-8"), "sr_RS.UTF-8@latin", true)
	f.Fuzz(func(t *testing.T, data []byte, name string, withoutCodeset bool) {
		n, ok := Parse(name)
		if !ok {
			return
		}
		// The entry of SUPPORTED, which may name n without its codeset.
		e := &Entry{Name: n, Charset: "UTF-8"}
		if withoutCodeset && NormalizeCodeset(n.Codeset) != "" && charsetPattern.MatchString(n.Codeset) {
			e.Name.Codeset, e.Charset = "", n.Codeset
		}
		out, changed, err := Enable(data, n, e)
		if err != nil {
			t.Fatalf("Enable with an entry: %v", err)
		}
		if GenStatus(out, n) != GenEnabled {
			t.Fatalf("Enable(%q, %s) = %q: not enabled", data, name, out)
		}
		if changed == bytes.Equal(out, data) {
			t.Fatalf("Enable(%q, %s) = %q, changed %v", data, name, out, changed)
		}
		again, changedAgain, err := Enable(out, n, e)
		if err != nil || changedAgain || !bytes.Equal(again, out) {
			t.Fatalf("Enable is not idempotent: %q", again)
		}
		if changed {
			checkOneLineEnabled(t, data, out, n, e)
		}
		enabled, ok := Candidate(out, n)
		if !ok || !listsLocale(enabled, n) {
			t.Fatalf("Enable(%q, %s) = %q: enabled by %q", data, name, out, enabled)
		}
	})
}

// listsLocale says, apart from Entry.match, whether the entry e is the
// locale n: the same key, or e without the codeset, which is its charset.
func listsLocale(e Entry, n Name) bool {
	if e.Name.Codeset == "" && n.Codeset != "" {
		if NormalizeCodeset(e.Charset) != NormalizeCodeset(n.Codeset) {
			return false
		}
		e.Name.Codeset = n.Codeset
	}
	return e.Name.Key() == n.Key()
}

// checkOneLineEnabled checks that out is data with one commented line
// that lists n uncommented, the one named as n when there is one, or else
// with e added as the last line; every other byte is the same.
func checkOneLineEnabled(t *testing.T, data, out []byte, n Name, e *Entry) {
	t.Helper()
	before, after := strings.SplitAfter(string(data), "\n"), strings.SplitAfter(string(out), "\n")
	listed, named := false, false
	for _, line := range before {
		entry, ok := parseEntry(strings.TrimPrefix(strings.TrimLeft(line, " \t"), "#"))
		listed = listed || (ok && listsLocale(entry, n))
		named = named || (ok && entry.Name.Key() == n.Key())
	}
	if !listed {
		want := string(data)
		if want != "" && !strings.HasSuffix(want, "\n") {
			want += "\n"
		}
		if want += e.String() + "\n"; string(out) != want {
			t.Fatalf("Enable(%q, %s) = %q, want %q", data, n, out, want)
		}
		return
	}
	if len(before) != len(after) {
		t.Fatalf("Enable(%q, %s) = %q: lines %d -> %d", data, n, out, len(before), len(after))
	}
	changed := 0
	for i, line := range before {
		if line == after[i] {
			continue
		}
		changed++
		mark, ok := strings.CutSuffix(line, after[i])
		entry, valid := parseEntry(after[i])
		if !ok || strings.Trim(mark, " \t") != "#" || !valid || !listsLocale(entry, n) {
			t.Fatalf("Enable(%q, %s) = %q: line %q became %q", data, n, out, line, after[i])
		}
		if named && entry.Name.Key() != n.Key() {
			t.Fatalf("Enable(%q, %s) = %q: enabled %q, not the line with its name", data, n, out, entry)
		}
	}
	if changed != 1 {
		t.Fatalf("Enable(%q, %s) = %q: %d lines changed", data, n, out, changed)
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{"en_US.UTF-8", "de_DE@euro", "C", "eo", "x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		n, ok := Parse(s)
		if !ok {
			return
		}
		if n.String() != s {
			t.Fatalf("Parse(%q).String() = %q", s, n.String())
		}
		if strings.ContainsAny(s, " \t\n/\\'\"$;`") || strings.HasPrefix(s, "-") {
			t.Fatalf("Parse accepted %q", s)
		}
		if IsBuiltin(s) {
			t.Fatalf("Parse accepted the built-in %q", s)
		}
	})
}
