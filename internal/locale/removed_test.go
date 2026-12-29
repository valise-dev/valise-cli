package locale

import (
	"slices"
	"strings"
	"testing"
)

func TestListNames(t *testing.T) {
	got := ListNames([]byte("C\nC.utf8\nPOSIX\nfrench\nen_US.utf8\r\nde_DE@euro\n\nen_US.utf8\nen_US_custom\n"))
	if want := []string{"de_DE@euro", "en_US.utf8", "en_US_custom", "french"}; !slices.Equal(got, want) {
		t.Errorf("ListNames = %q, want %q", got, want)
	}
}

// aliasFile is an extract of /usr/share/locale/locale.alias.
const aliasFile = `# Locale name alias data base.
#	bokmaal		nb_NO.ISO-8859-1

french		fr_FR.ISO-8859-1
japanese.euc	ja_JP.eucJP
ja_JP		ja_JP.eucJP
ja_JP.ujis	ja_JP.eucJP
bad line here
`

func TestAliasesResolve(t *testing.T) {
	aliases := ParseAliases([]byte(aliasFile))
	if len(aliases) != 4 {
		t.Errorf("ParseAliases = %v, want 4 aliases", aliases)
	}
	listed := NewSet([]string{"ja_JP", "ja_JP.eucjp", "en_US.utf8"})
	for in, want := range map[string]string{
		"ja_JP": "ja_JP.eucJP", "ja_JP.ujis": "ja_JP.eucJP", "ja_JP.UTF-8": "ja_JP.UTF-8", "en_US.UTF-8": "en_US.UTF-8",
		// The locale it stands for is not listed.
		"french": "french",
	} {
		if got := aliases.Resolve(explode(in), listed).String(); got != want {
			t.Errorf("Resolve(%s) = %s, want %s", in, got, want)
		}
	}
}

// TestRemoved lists what locale-gen gives for each line, as read on
// debian:trixie.
func TestRemoved(t *testing.T) {
	tests := []struct {
		desc, names, gen string
		kept             []string
		want             []string
	}{
		{desc: "not enabled", names: "en_US.utf8", gen: "# en_US.UTF-8 UTF-8\nen_GB.UTF-8 UTF-8\n", want: []string{"en_US.utf8"}},
		{desc: "enabled", names: "en_US.utf8", gen: "en_US.UTF-8 UTF-8  \n"},
		{desc: "empty list", names: "en_US.utf8 de_DE", want: []string{"de_DE", "en_US.utf8"}},
		{desc: "without the codeset", names: "vi_VN vi_VN.utf8", gen: "vi_VN UTF-8\n"},
		{desc: "modifier", names: "de_DE@euro de_DE.iso885915@euro", gen: "de_DE@euro ISO-8859-15\n"},
		{desc: "modifier and UTF-8", names: "sr_RS@latin sr_RS.utf8@latin", gen: "sr_RS@latin UTF-8\n"},
		{desc: "other modifier", names: "de_DE de_DE.iso88591", gen: "de_DE@euro ISO-8859-15\n", want: []string{"de_DE", "de_DE.iso88591"}},
		{desc: "other charset of the same name", names: "en_US en_US.iso88591 en_US.utf8", gen: "en_US.UTF-8 UTF-8\n", want: []string{"en_US", "en_US.iso88591"}},
		{desc: "charsets", names: "ka_GE ka_GE.georgianps zh_HK zh_HK.big5hkscs", gen: "ka_GE GEORGIAN-PS\nzh_HK BIG5-HKSCS\n"},
		{desc: "aliases of an enabled one", names: "french fr_FR fr_FR.iso88591 ja_JP ja_JP.eucjp ja_JP.ujis japanese.euc", gen: "fr_FR ISO-8859-1\nja_JP.EUC-JP EUC-JP\n"},
		{desc: "aliases of a removed one", names: "ja_JP ja_JP.eucjp ja_JP.ujis japanese.euc", want: []string{"ja_JP.eucjp"}},
		{desc: "name not in the strict form", names: "en_US_a en_US_a.utf8 en_US_b.utf8", gen: "en_US_a UTF-8\n", want: []string{"en_US_b.utf8"}},
		{desc: "kept", names: "en_GB.UTF-8 en_US.utf8 xx_custom", kept: []string{"en_GB.UTF-8", "xx_custom"}, want: []string{"en_US.utf8"}},
	}
	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			names := ListNames([]byte("C\nC.utf8\nPOSIX\n" + strings.ReplaceAll(tt.names, " ", "\n") + "\n"))
			got := Removed(names, []byte(tt.gen), NewSet(tt.kept), ParseAliases([]byte(aliasFile)))
			if !slices.Equal(got, tt.want) {
				t.Errorf("Removed = %q, want %q", got, tt.want)
			}
		})
	}
}
