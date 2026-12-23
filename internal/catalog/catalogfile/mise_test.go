package catalogfile

import (
	"reflect"
	"testing"

	"github.com/valise-dev/valise-cli/internal/catalog"
)

func miseNames(content string) []edit {
	return []edit{{file: "mise-names.txt", content: content}}
}

func TestLoadMiseNames(t *testing.T) {
	t.Parallel()
	fsys := validFS()
	apply(t, fsys, miseNames("# header\n\nbat\ngithub-cli gh # the GitHub CLI\nripgrep rg\n  terraform  \n"))
	c, err := Load(fsys)
	if err != nil {
		t.Fatalf("Load() error:\n%v", err)
	}
	want := []catalog.MiseName{
		{Name: "bat", Commands: []string{"bat"}},
		{Name: "github-cli", Commands: []string{"gh"}},
		{Name: "ripgrep", Commands: []string{"rg"}},
		{Name: "terraform", Commands: []string{"terraform"}},
	}
	if !reflect.DeepEqual(c.MiseRegistry, want) {
		t.Errorf("MiseRegistry = %+v, want %+v", c.MiseRegistry, want)
	}
	if got, want := c.MiseNames(), []string{"bat", "github-cli", "ripgrep", "terraform"}; !reflect.DeepEqual(got, want) {
		t.Errorf("MiseNames() = %q, want %q", got, want)
	}
	wantCommands := map[string]string{"bat": "bat", "gh": "github-cli", "rg": "ripgrep", "terraform": "terraform"}
	commands := c.MiseCommands()
	if !reflect.DeepEqual(commands, wantCommands) {
		t.Errorf("MiseCommands() = %v, want %v", commands, wantCommands)
	}
	commands["x"] = "y"
	if _, ok := c.MiseCommands()["x"]; ok {
		t.Error("MiseCommands() returned a map shared between calls")
	}
}

func TestLoadWithoutMiseNames(t *testing.T) {
	t.Parallel()
	c, err := Load(validFS())
	if err != nil {
		t.Fatalf("Load() error:\n%v", err)
	}
	if len(c.MiseRegistry) != 0 || len(c.MiseCommands()) != 0 {
		t.Errorf("MiseRegistry = %+v, want none without mise-names.txt", c.MiseRegistry)
	}
}

func TestLoadMiseNamesRules(t *testing.T) {
	t.Parallel()
	const file = "mise-names.txt: "
	runLoadCases(t, []loadCase{
		{"empty list", miseNames("# only comments\n"), nil},
		{"out of order", miseNames("terraform\nbat\n"),
			[]string{file + `line 2: "bat" is out of order; sort the names`}},
		{"duplicate", miseNames("bat\nbat\n"),
			[]string{file + `line 2: duplicate name "bat"`}},
		{"invalid name", miseNames("Bat\nnpm:prettier\n"),
			[]string{
				file + `line 1: invalid name "Bat"; use a mise registry short name: lowercase letters and digits separated by single - _ or .`,
				file + `line 2: invalid name "npm:prettier"; use a mise registry short name: lowercase letters and digits separated by single - _ or .`,
			}},
		{"long name", miseNames("a234567890123456789012345678901234567890123456789012345678901234x\n"),
			[]string{file + `line 1: name must be at most 64 characters long, got 65`}},
		{"invalid command", miseNames("bat ../bin/bat\nfd -x\n"),
			[]string{
				file + `line 1: invalid command "../bin/bat"; ` + commandRule,
				file + `line 2: invalid command "-x"; ` + commandRule,
			}},
		{"command of two tools", miseNames("fd fd\nripgrep rg fd\n"),
			[]string{file + `line 2: command "fd" already belongs to "fd"`}},
	})
}
