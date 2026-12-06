package pkgquery

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/valise-dev/valise-cli/internal/plan"
)

const (
	dnfPath    = "/usr/bin/dnf"
	rpmPath    = "/usr/bin/rpm"
	pacmanPath = "/usr/bin/pacman"
	confPath   = "/usr/bin/pacman-conf"
	// dnfCmd is the dnf command line before the names; the format holds
	// real tabs and a newline.
	dnfCmd = dnfPath + " -C repoquery --latest-limit=1 --qf=%{name}\t%{arch}\t%{evr}\t%{repoid}\n --"
	rpmCmd = rpmPath + " -q --qf %{NAME}\t%{ARCH}\t%{EVR}\n --"
)

var nativeSystem = map[string]string{"dnf": dnfPath, "rpm": rpmPath, "pacman": pacmanPath, "pacman-conf": confPath}

// noIgnores are the replies of pacman-conf for a pacman.conf that ignores
// nothing.
var noIgnores = map[string]reply{confPath + " IgnorePkg": {}, confPath + " IgnoreGroup": {}}

// withReplies returns base with more replies added.
func withReplies(base map[string]reply, more map[string]reply) map[string]reply {
	out := map[string]reply{}
	for _, m := range []map[string]reply{base, more} {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func queries(names ...string) []plan.Query {
	out := make([]plan.Query, len(names))
	for i, n := range names {
		out[i] = plan.Query{Name: n}
	}
	return out
}

const repoqueryOutput = "jq\ti686\t1.8.2-5.fc45\tfedora\n" +
	"jq\tx86_64\t1.8.2-5.fc45\tfedora\n" +
	"nodejs24-bin\tnoarch\t1:24.22.3-1.fc45\tupdates\n" +
	"\n" +
	"valkey\tx86_64\t9.1.4-1.fc45\tupdates\n"

func TestDNFAvailable(t *testing.T) {
	t.Parallel()
	var calls []call
	r := fakeRunner{inSystem: nativeSystem, calls: &calls, replies: map[string]reply{
		dnfCmd + " jq nodejs24-bin nosuch valkey": {out: repoqueryOutput},
	}}
	got, err := DNF{Runner: r, Arch: "x86_64"}.Available(queries("valkey", "jq", "nosuch", "nodejs24-bin", "jq"))
	if err != nil {
		t.Fatalf("Available error: %v", err)
	}
	want := map[plan.Query][]plan.Available{
		{Name: "jq"}:           {{Version: "1.8.2-5.fc45", Source: "fedora"}},
		{Name: "nodejs24-bin"}: {{Version: "1:24.22.3-1.fc45", Source: "updates"}},
		{Name: "valkey"}:       {{Version: "9.1.4-1.fc45", Source: "updates"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Available =\n%+v\nwant\n%+v", got, want)
	}
	if len(calls) != 1 || !reflect.DeepEqual(calls[0].opts.Env, []string{"LC_ALL=C"}) || calls[0].opts.Timeout != time.Minute {
		t.Errorf("calls = %+v, want one with LC_ALL=C and a timeout of one minute", calls)
	}
}

func TestDNFAvailableWithoutArch(t *testing.T) {
	t.Parallel()
	r := fakeRunner{inSystem: nativeSystem, replies: map[string]reply{dnfCmd + " jq": {out: repoqueryOutput}}}
	got, err := DNF{Runner: r}.Available(queries("jq"))
	if err != nil {
		t.Fatalf("Available error: %v", err)
	}
	if n := len(got[plan.Query{Name: "jq"}]); n != 2 {
		t.Errorf("jq versions = %d, want both architectures without a filter", n)
	}
}

func TestDNFAvailableFails(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		runner  fakeRunner
		names   []string
		wantErr string
	}{
		{"no dnf in the system directories", fakeRunner{}, []string{"jq"}, "dnf not found"},
		{"no metadata cache", fakeRunner{inSystem: nativeSystem, replies: map[string]reply{
			dnfCmd + " jq": {exit: true, stderr: "Updating and loading repositories:\nCache-only enabled but no cache for repository \"fedora\"\n"},
		}}, []string{"jq"}, "dnf has no metadata cache to read; run 'sudo dnf makecache' first"},
		{"other failure", fakeRunner{inSystem: nativeSystem, replies: map[string]reply{
			dnfCmd + " jq": {exit: true, stderr: "Failed to load repositories\n"},
		}}, []string{"jq"}, "Failed to load repositories"},
		{"missing field", fakeRunner{inSystem: nativeSystem, replies: map[string]reply{
			dnfCmd + " jq": {out: "jq\tx86_64\t1.8.2-5.fc45\n"},
		}}, []string{"jq"}, "unexpected output from dnf repoquery"},
		{"invalid version", fakeRunner{inSystem: nativeSystem, replies: map[string]reply{
			dnfCmd + " jq": {out: "jq\tx86_64\t1.8.2\tfedora\n"},
		}}, []string{"jq"}, "unexpected output from dnf repoquery"},
		{"option as a name", fakeRunner{inSystem: nativeSystem}, []string{"-y"}, `invalid package name "-y"`},
		{"glob", fakeRunner{inSystem: nativeSystem}, []string{"jq*"}, `invalid package name "jq*"`},
		{"group", fakeRunner{inSystem: nativeSystem}, []string{"@core"}, `invalid package name "@core"`},
		{"path", fakeRunner{inSystem: nativeSystem}, []string{"/usr/bin/jq"}, `invalid package name "/usr/bin/jq"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := DNF{Runner: tt.runner, Arch: "x86_64"}.Available(queries(tt.names...))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Available error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestRPMInstalled(t *testing.T) {
	t.Parallel()
	r := fakeRunner{inSystem: nativeSystem, replies: map[string]reply{
		// rpm exits with the number of names not installed, and says so on
		// its standard output.
		// jq is installed for x86_64 and i686 (multilib): the x86_64 one
		// counts, wherever it is listed.
		rpmCmd + " git jq nodejs24-bin zlib": {exit: true, out: "jq\tx86_64\t1.8.2-5.fc45\n" +
			"jq\ti686\t1.8.1-1.fc45\n" +
			"package git is not installed\n" +
			"nodejs24-bin\tnoarch\t1:24.18.0-4.fc45\n" +
			"nodejs24-bin\tnoarch\t1:24.22.3-1.fc45\n" +
			"zlib\ti686\t1.3.1-2.fc45\n"},
		rpmCmd + " bash": {out: "bash\tx86_64\t5.3.15-2.fc45\n"},
	}}
	got, err := RPM{Runner: r, Arch: "x86_64"}.Installed(queries("jq", "git", "nodejs24-bin", "zlib"))
	if err != nil {
		t.Fatalf("Installed error: %v", err)
	}
	// zlib is only installed for another architecture: it still counts.
	want := map[plan.Query]string{
		{Name: "jq"}: "1.8.2-5.fc45", {Name: "nodejs24-bin"}: "1:24.22.3-1.fc45", {Name: "zlib"}: "1.3.1-2.fc45",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Installed = %+v, want %+v", got, want)
	}
	if got, err := (RPM{Runner: r}).Installed(queries("bash")); err != nil || got[plan.Query{Name: "bash"}] != "5.3.15-2.fc45" {
		t.Errorf("Installed(bash) = %+v, %v", got, err)
	}
}

func TestRPMInstalledFails(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		reply   reply
		wantErr string
	}{
		{"error on stderr", reply{exit: true, stderr: "error: rpmdb open failed\n"}, "rpmdb open failed"},
		{"exit without a missing package", reply{exit: true, out: "jq\tx86_64\t1.8.2-5.fc45\ngit\tx86_64\t2.56.1-1.fc45\n"}, ""},
		{"unexpected line", reply{out: "jq\tx86_64\t1.8.2-5.fc45\nsomething else\n"}, `unexpected output from rpm: "something else"`},
		{"another name", reply{out: "jq\tx86_64\t1.8.2-5.fc45\ngit\tx86_64\t2.56.1-1.fc45\nbash\tx86_64\t5.3-1\n"}, `unexpected output from rpm: "bash`},
		{"invalid version", reply{out: "jq\tx86_64\t(none)\ngit\tx86_64\t2.56.1-1.fc45\n"}, `unexpected output from rpm: "jq\tx86_64\t(none)"`},
		{"without an architecture", reply{out: "jq\t1.8.2-5.fc45\ngit\tx86_64\t2.56.1-1.fc45\n"},
			`unexpected output from rpm: "jq\t1.8.2-5.fc45"`},
		{"a name not answered", reply{out: "jq\tx86_64\t1.8.2-5.fc45\n"}, "nothing about git"},
		{"not installed for another name", reply{exit: true, out: "jq\tx86_64\t1.8.2-5.fc45\npackage bash is not installed\n"},
			`unexpected output from rpm: "package bash is not installed"`},
		{"not an exit error", reply{err: errors.New("timed out")}, "timed out"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := fakeRunner{inSystem: nativeSystem, replies: map[string]reply{rpmCmd + " git jq": tt.reply}}
			_, err := RPM{Runner: r}.Installed(queries("jq", "git"))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Installed error = %v, want %q", err, tt.wantErr)
			}
		})
	}
	if _, err := (RPM{Runner: fakeRunner{}}).Installed(queries("jq")); err == nil || !strings.Contains(err.Error(), "rpm not found") {
		t.Errorf("Installed without rpm error = %v, want rpm not found", err)
	}
}

const pacmanInfoOutput = `Repository      : extra
Name            : jq
Version         : 1.8.2-1
Description     : Command-line JSON processor
Groups          : None
Architecture    : x86_64
Optional Deps   : None
Validated By    : SHA-256 Sum  Signature

Repository      : extra
Name            : nodejs
Version         : 26.14.0-1
Optional Deps   : npm: nodejs package manager
                  corepack: package manager manager
Build Date      : Tue Dec  1 20:55:22 2026

Repository      : extra-testing
Name            : nodejs
Version         : 1:27.0.0-1
Groups          : js-stack  testing-stack

`

const (
	pacmanNotFoundLine = "error: package 'nosuch' was not found"
	pacmanNoCore       = "warning: database file for 'core' does not exist (use '-Sy' to download)"
)

func TestPacmanAvailable(t *testing.T) {
	t.Parallel()
	r := fakeRunner{inSystem: nativeSystem, replies: withReplies(noIgnores, map[string]reply{
		pacmanPath + " -Si -- jq nodejs nosuch": {exit: true, out: pacmanInfoOutput, stderr: pacmanNotFoundLine + "\n"},
	})}
	got, err := Pacman{Runner: r}.Available(queries("nodejs", "nosuch", "jq"))
	if err != nil {
		t.Fatalf("Available error: %v", err)
	}
	want := map[plan.Query][]plan.Available{
		{Name: "jq"}:     {{Version: "1.8.2-1", Source: "extra"}},
		{Name: "nodejs"}: {{Version: "26.14.0-1", Source: "extra"}, {Version: "1:27.0.0-1", Source: "extra-testing"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Available =\n%+v\nwant\n%+v", got, want)
	}
}

func TestPacmanAvailableIgnored(t *testing.T) {
	t.Parallel()
	si := map[string]reply{pacmanPath + " -Si -- jq nodejs": {out: pacmanInfoOutput}}
	tests := []struct {
		name       string
		pkgs, grps string
		jq, nodejs []string // Blocked of each version
	}{
		{"nothing ignored", "", "", []string{""}, []string{"", ""}},
		{"a package", "jq\n", "", []string{"pacman.conf ignores it (IgnorePkg jq)"}, []string{"", ""}},
		{"a pattern", "node*\nzsh\n", "", []string{""},
			[]string{"pacman.conf ignores it (IgnorePkg node*)", "pacman.conf ignores it (IgnorePkg node*)"}},
		{"a group of one repository", "", "testing-*\n", []string{""},
			[]string{"", "pacman.conf ignores its group testing-stack (IgnoreGroup testing-*)"}},
		{"an invalid pattern matches itself", "[jq\n", "", []string{""}, []string{"", ""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := fakeRunner{inSystem: nativeSystem, replies: withReplies(si, map[string]reply{
				confPath + " IgnorePkg": {out: tt.pkgs}, confPath + " IgnoreGroup": {out: tt.grps},
			})}
			got, err := Pacman{Runner: r}.Available(queries("jq", "nodejs"))
			if err != nil {
				t.Fatalf("Available error: %v", err)
			}
			for name, want := range map[string][]string{"jq": tt.jq, "nodejs": tt.nodejs} {
				var blocked []string
				for _, a := range got[plan.Query{Name: name}] {
					blocked = append(blocked, a.Blocked)
				}
				if !reflect.DeepEqual(blocked, want) {
					t.Errorf("%s Blocked = %q, want %q", name, blocked, want)
				}
			}
		})
	}
}

func TestPacmanAvailableFails(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		reply   reply
		wantErr string
	}{
		{"no sync databases", reply{exit: true, stderr: pacmanNoCore + "\n" + "error: package 'jq' was not found\n"},
			"pacman has no sync databases to read; run 'sudo pacman -Syu' first"},
		{"other error", reply{exit: true, stderr: "error: failed to initialize alpm library\n"}, "failed to initialize alpm library"},
		{"exit without stderr", reply{exit: true}, ""},
		{"record without version", reply{out: "Repository      : extra\nName            : jq\n"}, "unexpected output from pacman -Si"},
		{"line without a field", reply{out: "Repository      : extra\nsomething\n"}, `unexpected output from pacman -Si: "something"`},
		{"invalid version", reply{out: "Repository : extra\nName : jq\nVersion : 1.8.2\n"}, "unexpected output from pacman -Si"},
		{"invalid group", reply{out: "Repository : extra\nName : jq\nVersion : 1.8.2-1\nGroups : a\x1bb\n"},
			"unexpected output from pacman -Si"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := fakeRunner{inSystem: nativeSystem, replies: withReplies(noIgnores, map[string]reply{pacmanPath + " -Si -- jq": tt.reply})}
			_, err := Pacman{Runner: r}.Available(queries("jq"))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Available error = %v, want %q", err, tt.wantErr)
			}
		})
	}
	if _, err := (Pacman{Runner: fakeRunner{}}).Available(queries("jq")); err == nil || !strings.Contains(err.Error(), "pacman not found") {
		t.Errorf("Available without pacman error = %v, want pacman not found", err)
	}
	if _, err := (Pacman{Runner: fakeRunner{inSystem: nativeSystem}}).Available(queries("extra/jq")); err == nil {
		t.Error("Available(extra/jq) error = nil, want an invalid name")
	}
	si := map[string]reply{pacmanPath + " -Si -- jq": {out: pacmanInfoOutput}}
	for name, tt := range map[string]struct {
		system  map[string]string
		replies map[string]reply
		wantErr string
	}{
		"without pacman-conf": {map[string]string{"pacman": pacmanPath}, si, "pacman-conf not found"},
		"pacman-conf fails": {nativeSystem, withReplies(si, map[string]reply{
			confPath + " IgnorePkg": {exit: true, stderr: "error parsing '/etc/pacman.conf'\n"},
		}), "pacman-conf IgnorePkg"},
		"group list fails": {nativeSystem, withReplies(si, map[string]reply{
			confPath + " IgnorePkg": {}, confPath + " IgnoreGroup": {err: errors.New("timed out")},
		}), "pacman-conf IgnoreGroup: timed out"},
		"unexpected pacman-conf output": {nativeSystem, withReplies(si, map[string]reply{
			confPath + " IgnorePkg": {out: "a b\n"},
		}), `unexpected output from pacman-conf IgnorePkg: "a b"`},
	} {
		r := fakeRunner{inSystem: tt.system, replies: tt.replies}
		if _, err := (Pacman{Runner: r}).Available(queries("jq")); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
			t.Errorf("%s: Available error = %v, want %q", name, err, tt.wantErr)
		}
	}
}

func TestNativeRejectsPackageFiles(t *testing.T) {
	t.Parallel()
	r := fakeRunner{inSystem: nativeSystem}
	for _, name := range []string{"jq.rpm", "jq-1.8.2-5.fc45.x86_64.RPM", "x.Rpm"} {
		if _, err := (DNF{Runner: r}).Available(queries(name)); err == nil || !strings.Contains(err.Error(), "invalid package name") {
			t.Errorf("DNF.Available(%s) error = %v, want an invalid name", name, err)
		}
		if _, err := (RPM{Runner: r}).Installed(queries(name)); err == nil || !strings.Contains(err.Error(), "invalid package name") {
			t.Errorf("RPM.Installed(%s) error = %v, want an invalid name", name, err)
		}
	}
}

func TestPacmanInstalled(t *testing.T) {
	t.Parallel()
	r := fakeRunner{inSystem: nativeSystem, replies: map[string]reply{
		// Without sync databases pacman -Q still answers, with warnings.
		pacmanPath + " -Q -- bash nosuch valkey": {exit: true, out: "bash 5.3.20-1\nvalkey 9.2.1-1\n",
			stderr: pacmanNoCore + "\n" + pacmanNotFoundLine + "\n"},
	}}
	got, err := Pacman{Runner: r}.Installed(queries("valkey", "bash", "nosuch"))
	if err != nil {
		t.Fatalf("Installed error: %v", err)
	}
	want := map[plan.Query]string{{Name: "bash"}: "5.3.20-1", {Name: "valkey"}: "9.2.1-1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Installed = %+v, want %+v", got, want)
	}
}

func TestPacmanInstalledFails(t *testing.T) {
	t.Parallel()
	for name, rep := range map[string]reply{
		"unexpected line":           {out: "bash\n"},
		"invalid version":           {out: "bash 5.3.20\n"},
		"other error":               {exit: true, stderr: "error: could not open database\n"},
		"not exit error":            {err: errors.New("timed out")},
		"exit, no message":          {exit: true},
		"a name not asked":          {out: "bash 5.3.20-1\nzsh 5.9-5\n"},
		"not found for another one": {exit: true, stderr: "error: package 'zsh' was not found\n"},
		"no answer":                 {out: ""},
		"no answer, only a warning": {exit: true, stderr: pacmanNoCore + "\n"},
	} {
		r := fakeRunner{inSystem: nativeSystem, replies: map[string]reply{pacmanPath + " -Q -- bash": rep}}
		if _, err := (Pacman{Runner: r}).Installed(queries("bash")); err == nil {
			t.Errorf("%s: Installed error = nil, want an error", name)
		}
	}
}

func TestNativeNothingToQuery(t *testing.T) {
	t.Parallel()
	r := fakeRunner{}
	if got, err := (DNF{Runner: r}).Available(nil); err != nil || len(got) != 0 {
		t.Errorf("DNF.Available(nil) = %v, %v", got, err)
	}
	if got, err := (RPM{Runner: r}).Installed(nil); err != nil || len(got) != 0 {
		t.Errorf("RPM.Installed(nil) = %v, %v", got, err)
	}
	if got, err := (Pacman{Runner: r}).Available(nil); err != nil || len(got) != 0 {
		t.Errorf("Pacman.Available(nil) = %v, %v", got, err)
	}
	if got, err := (Pacman{Runner: r}).Installed(nil); err != nil || len(got) != 0 {
		t.Errorf("Pacman.Installed(nil) = %v, %v", got, err)
	}
}
