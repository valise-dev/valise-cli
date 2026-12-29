package pkgquery

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
)

func TestChosenFor(t *testing.T) {
	t.Parallel()
	r := fakeRunner{inSystem: explicitSystem, replies: map[string]reply{aptMarkCmd: {out: "jq\nlibc6:i386\nlibc6\n\nhtop\n"}}}
	on := func(m platform.ManagerName) platform.Platform {
		return platform.Platform{PackageManager: platform.PackageManager{Name: m}}
	}
	apt := ChosenFor(r, on(platform.ManagerAPT))
	if apt == nil {
		t.Fatal("ChosenFor(apt) = nil")
	}
	got, err := apt.Chosen()
	want := map[plan.Query]bool{{Name: "jq"}: true, {Name: "libc6"}: true, {Name: "htop"}: true}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Chosen() = %v, %v; want %v", got, err, want)
	}
	// Their install command does not change the reason of an installed
	// package: every run would plan it again.
	for _, m := range []platform.ManagerName{platform.ManagerDNF, platform.ManagerPacman} {
		if c := ChosenFor(r, on(m)); c != nil {
			t.Errorf("ChosenFor(%s) = %v, want nil", m, c)
		}
	}
	bad := fakeRunner{inSystem: explicitSystem, replies: map[string]reply{aptMarkCmd: {out: "-rf\n"}}}
	if got, err := ChosenFor(bad, on(platform.ManagerAPT)).Chosen(); err == nil || got != nil || !strings.Contains(err.Error(), "unexpected output") {
		t.Errorf("Chosen() = %v, %v; want an error", got, err)
	}
}

const brewInstalledCmd = brewPath + " info --json=v2 --formula --installed"

// brewInstalledJSON is the output of brew info of Homebrew 4.6.20, cut to a
// few of its fields, after brew install jq, which brings oniguruma, with a
// formula of a tap, one known by other names and one with two versions.
const brewInstalledJSON = `{"formulae": [
  {"name": "jq", "full_name": "jq", "tap": "homebrew/core", "oldnames": [], "aliases": [], "versions": {"stable": "1.8.2"},
   "installed": [{"version": "1.8.2", "runtime_dependencies": [{"full_name": "oniguruma", "version": "6.9.10"}],
     "installed_as_dependency": false, "installed_on_request": true}], "linked_keg": "1.8.2"},
  {"name": "oniguruma", "full_name": "oniguruma", "tap": "homebrew/core", "oldnames": [], "aliases": [], "versions": {"stable": "6.9.10"},
   "installed": [{"version": "6.9.10", "installed_as_dependency": true, "installed_on_request": false}], "linked_keg": "6.9.10"},
  {"name": "terraform", "full_name": "hashicorp/tap/terraform", "tap": "hashicorp/tap", "oldnames": [], "aliases": [],
   "installed": [{"version": "1.14.0", "installed_as_dependency": false, "installed_on_request": true}]},
  {"name": "postgresql@18", "full_name": "postgresql@18", "oldnames": ["postgresql-old"], "aliases": ["postgres", "postgresql"],
   "installed": [{"version": "18.0", "installed_on_request": true}, {"version": "18.1", "installed_on_request": false}]},
  {"name": "python@3.13", "full_name": "python@3.13", "oldnames": [], "aliases": ["python"], "installed": []}
], "casks": []}`

func TestBrewChosen(t *testing.T) {
	t.Parallel()
	brew := platform.Platform{PackageManager: platform.PackageManager{Name: platform.ManagerBrew, Path: brewPath}}
	var calls []call
	got, err := ChosenFor(fakeRunner{replies: map[string]reply{brewInstalledCmd: {out: brewInstalledJSON}}, calls: &calls}, brew).Chosen()
	want := map[plan.Query]bool{}
	for _, n := range []string{"jq", "terraform", "hashicorp/tap/terraform", "postgresql@18", "postgresql-old", "postgres", "postgresql"} {
		want[plan.Query{Name: n}] = true
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Chosen() = %v, %v; want %v", got, err, want)
	}
	if len(calls) != 1 || !slices.Equal(calls[0].opts.Env, brewEnv) || calls[0].opts.Timeout == 0 {
		t.Errorf("calls = %+v, want one, without auto-update and with a timeout", calls)
	}
	for name, tt := range map[string]struct {
		reply reply
		want  string
	}{
		"brew fails":               {reply{exit: true, stderr: "Error: something broke"}, "something broke"},
		"not JSON":                 {reply{out: "jq\n"}, "unexpected output from brew info"},
		"a formula without a name": {reply{out: `{"formulae": [{"installed": [{"installed_on_request": true}]}]}`}, "a formula without a name"},
	} {
		got, err := ChosenFor(fakeRunner{replies: map[string]reply{brewInstalledCmd: tt.reply}}, brew).Chosen()
		if err == nil || got != nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: Chosen() = %v, %v; want an error with %q", name, got, err, tt.want)
		}
	}
}
