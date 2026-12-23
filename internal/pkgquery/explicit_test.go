package pkgquery

import (
	"reflect"
	"strings"
	"testing"

	"github.com/valise-dev/valise-cli/internal/machinecheck"
	"github.com/valise-dev/valise-cli/internal/packing"
	"github.com/valise-dev/valise-cli/internal/platform"
)

const (
	aptMarkCmd  = "/usr/bin/apt-mark showmanual"
	dpkgAllCmd  = "/usr/bin/dpkg-query -W --showformat=" + dpkgRecordFormat
	dnfUserCmd  = "/usr/bin/dnf -C repoquery --userinstalled --qf=" + dnfUserFormat
	pacmanQeCmd = "/usr/bin/pacman -Qe"
	leavesCmd   = brewPath + " leaves --installed-on-request"
	formulaeCmd = brewPath + " list --versions --formula"
	casksCmd    = brewPath + " list --versions --cask"
)

var explicitSystem = map[string]string{
	"apt-mark": "/usr/bin/apt-mark", "dpkg-query": "/usr/bin/dpkg-query",
	"dnf": "/usr/bin/dnf", "pacman": "/usr/bin/pacman",
}

func pkg(name, version string) packing.Package { return packing.Package{Name: name, Version: version} }

// base is a package of the base system or a shared library.
func base(name, version string) packing.Package {
	return packing.Package{Name: name, Version: version, Base: true}
}

func TestAPTMarkExplicit(t *testing.T) {
	t.Parallel()
	var calls []call
	r := fakeRunner{
		inSystem: explicitSystem,
		replies: map[string]reply{
			aptMarkCmd: {out: "jq\nlibc6:i386\nlibc6\nremoved-since\n\nhtop\nbash\napt\n" +
				"libfoo2\nzlib1g\nreadline-common\nnfs-common\nlocales\n"},
			dpkgAllCmd: {out: "htop\tinstall ok installed\t3.4.1-5\toptional\tutils\n" +
				"jq\tinstall ok installed\t1.7.1-6\toptional\tutils\n" +
				"libc6\tinstall ok installed\t2.41-12\toptional\tlibs\n" +
				"libc6\tinstall ok installed\t2.41-12\toptional\tlibs\n" +
				"removed-since\tdeinstall ok config-files\t1.0-1\toptional\tutils\n" +
				"libjq1\tinstall ok installed\t1.7.1-6\toptional\tlibs\n" +
				"bash\tinstall ok installed\t5.2.37-2\trequired\tshells\n" +
				"apt\tinstall ok installed\t3.0.3\timportant\tadmin\n" +
				"libfoo2\tinstall ok installed\t2.0-1\toptional\tcontrib/oldlibs\n" +
				"zlib1g\tinstall ok installed\t1:1.3.dfsg-3\toptional\tlibs\n" +
				"readline-common\tinstall ok installed\t8.2-6\toptional\tutils\n" +
				"nfs-common\tinstall ok installed\t1:2.8.3-1\toptional\tnet\n" +
				"locales\tinstall ok installed\t2.41-12\tstandard\tlocalization\n"},
		},
		calls: &calls,
	}
	got, err := APTMark{Runner: r}.Explicit()
	if err != nil {
		t.Fatalf("Explicit error: %v", err)
	}
	want := []packing.Package{
		base("apt", "3.0.3"), base("bash", "5.2.37-2"), pkg("htop", "3.4.1-5"), pkg("jq", "1.7.1-6"),
		base("libc6", "2.41-12"), base("libfoo2", "2.0-1"), pkg("locales", "2.41-12"), pkg("nfs-common", "1:2.8.3-1"),
		pkg("readline-common", "8.2-6"), base("zlib1g", "1:1.3.dfsg-3"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Explicit = %+v, want %+v", got, want)
	}
	for _, c := range calls {
		if c.opts.Timeout == 0 || len(c.opts.Env) == 0 || c.opts.Env[0] != "LC_ALL=C" {
			t.Errorf("run %q: options %+v, want LC_ALL=C and a timeout", c.argv, c.opts)
		}
	}
}

func TestAPTBase(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		priority, section string
		want              bool
	}{
		{"", "", false},
		{"", "libs", true},
		{"required", "", true},
		{"optional", "", false},
		{"", "contrib/", false},
		{"", "/", false},
		{"", "non-free/oldlibs", true},
		{"extra", "libdevel", false},
	} {
		if got := aptBase(c.priority, c.section); got != c.want {
			t.Errorf("aptBase(%q, %q) = %v, want %v", c.priority, c.section, got, c.want)
		}
	}
}

func TestExplicitFailsClosed(t *testing.T) {
	t.Parallel()
	exitErr := reply{exit: true, stderr: "E: something broke"}
	tests := []struct {
		name    string
		reader  func(r fakeRunner) explicitReader
		replies map[string]reply
		system  map[string]string
		want    string
	}{
		{"apt-mark not in the system directories", aptReader, nil, map[string]string{}, "apt-mark not found"},
		{"apt-mark fails", aptReader, map[string]reply{aptMarkCmd: exitErr}, nil, "something broke"},
		{"apt-mark prints an option", aptReader, map[string]reply{aptMarkCmd: {out: "-rf\n"}}, nil, "unexpected output from apt-mark"},
		{"apt-mark prints spaces", aptReader, map[string]reply{aptMarkCmd: {out: "two words\n"}}, nil, "unexpected output from apt-mark"},
		{"apt-mark prints a glob", aptReader, map[string]reply{aptMarkCmd: {out: "lib*\n"}}, nil, "unexpected output from apt-mark"},
		{"dpkg-query prints garbage", aptReader, map[string]reply{
			aptMarkCmd: {out: "jq\n"}, dpkgAllCmd: {out: "jq\tinstall ok installed\t1.7.1-6\n"},
		}, nil, "unexpected output from dpkg-query"},
		{"dpkg-query prints a bad version", aptReader, map[string]reply{
			aptMarkCmd: {out: "jq\n"}, dpkgAllCmd: {out: "jq\tinstall ok installed\t1.7 $(x)\toptional\tutils\n"},
		}, nil, `unexpected output from dpkg-query: version "1.7 $(x)" of jq`},
		{"dnf fails", dnfReader, map[string]reply{dnfUserCmd: exitErr}, nil, "something broke"},
		{"dnf prints two fields", dnfReader, map[string]reply{dnfUserCmd: {out: "jq\tx86_64\n"}}, nil, "unexpected output from dnf"},
		{"dnf prints a bad version", dnfReader, map[string]reply{dnfUserCmd: {out: "jq\tx86_64\t1.7 1\n"}}, nil, "unexpected output from dnf"},
		{"pacman fails", pacmanReader, map[string]reply{pacmanQeCmd: exitErr}, nil, "something broke"},
		{"pacman prints three fields", pacmanReader, map[string]reply{pacmanQeCmd: {out: "jq 1.7.1-1 extra\n"}}, nil, "unexpected output from pacman -Qe"},
		{"pacman prints a version without release", pacmanReader, map[string]reply{pacmanQeCmd: {out: "jq 1.7.1\n"}}, nil, "unexpected output from pacman -Qe"},
		{"brew leaves fails", brewReader, map[string]reply{leavesCmd: exitErr}, nil, "something broke"},
		{"brew leaf without a version", brewReader, map[string]reply{
			leavesCmd: {out: "jq\n"}, formulaeCmd: {out: "oniguruma 6.9.9\n"}, casksCmd: {},
		}, nil, "jq is a leaf but brew list does not list it"},
		{"brew list prints a name alone", brewReader, map[string]reply{
			leavesCmd: {out: "jq\n"}, formulaeCmd: {out: "jq\n"}, casksCmd: {},
		}, nil, "unexpected output from brew list"},
		{"brew leaves prints an option", brewReader, map[string]reply{
			leavesCmd: {out: "--force\n"}, formulaeCmd: {}, casksCmd: {},
		}, nil, "unexpected output from brew leaves"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			system := tt.system
			if system == nil {
				system = explicitSystem
			}
			_, err := tt.reader(fakeRunner{inSystem: system, replies: tt.replies}).Explicit()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Explicit error = %v, want %q", err, tt.want)
			}
		})
	}
}

// explicitReader is an adapter that reads the packages installed
// explicitly.
type explicitReader interface {
	Explicit() ([]packing.Package, error)
}

func aptReader(r fakeRunner) explicitReader {
	return APTMark{Runner: r}
}

func dnfReader(r fakeRunner) explicitReader {
	return DNFUserInstalled{Runner: r, Arch: "x86_64"}
}

func pacmanReader(r fakeRunner) explicitReader {
	return Pacman{Runner: r}
}

func brewReader(r fakeRunner) explicitReader {
	return Brew{Runner: r, Path: brewPath}
}

func TestDNFUserInstalledExplicit(t *testing.T) {
	t.Parallel()
	r := fakeRunner{inSystem: explicitSystem, replies: map[string]reply{
		dnfUserCmd: {out: "valkey\tx86_64\t8.1.1-2.fc45\n" +
			"glibc\ti686\t2.42-1.fc45\n" +
			"glibc\tx86_64\t2.42-2.fc45\n" +
			"wine-core\ti686\t10.0-1.fc45\n" +
			"\n" +
			"nodejs22-bin\tx86_64\t1:22.11.0-1.fc45\n" +
			"fonts\tnoarch\t1.0-1.fc45\n"},
	}}
	got, err := DNFUserInstalled{Runner: r, Arch: "x86_64"}.Explicit()
	if err != nil {
		t.Fatalf("Explicit error: %v", err)
	}
	want := []packing.Package{
		pkg("fonts", "1.0-1.fc45"), pkg("glibc", "2.42-2.fc45"), pkg("nodejs22-bin", "1:22.11.0-1.fc45"),
		pkg("valkey", "8.1.1-2.fc45"), pkg("wine-core", "10.0-1.fc45"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Explicit = %+v, want %+v", got, want)
	}
}

func TestPacmanExplicit(t *testing.T) {
	t.Parallel()
	r := fakeRunner{inSystem: explicitSystem, replies: map[string]reply{
		pacmanQeCmd: {out: "base-devel 1-2\nvalkey 8.1.1-1\n\ngithub-cli 2.63.0-1\nbase 3-3\n"},
	}}
	got, err := Pacman{Runner: r}.Explicit()
	if err != nil {
		t.Fatalf("Explicit error: %v", err)
	}
	want := []packing.Package{base("base", "3-3"), pkg("base-devel", "1-2"), pkg("github-cli", "2.63.0-1"), pkg("valkey", "8.1.1-1")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Explicit = %+v, want %+v", got, want)
	}
}

func TestBrewExplicit(t *testing.T) {
	t.Parallel()
	r := fakeRunner{replies: map[string]reply{
		leavesCmd:   {out: "node@22\nripgrep\nhashicorp/tap/terraform\n"},
		formulaeCmd: {out: "node@22 22.11.0\nripgrep 14.1.1\nterraform 1.10.0\npcre2 10.44\n"},
		casksCmd:    {out: "docker-desktop 4.37.0,178610\n"},
	}}
	got, err := Brew{Runner: r, Path: brewPath}.Explicit()
	if err != nil {
		t.Fatalf("Explicit error: %v", err)
	}
	want := []packing.Package{
		pkg("hashicorp/tap/terraform", "1.10.0"), pkg("node@22", "22.11.0"), pkg("ripgrep", "14.1.1"),
		{Name: "docker-desktop", Version: "4.37.0,178610", Cask: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Explicit = %+v, want %+v", got, want)
	}
}

func TestPackerFor(t *testing.T) {
	t.Parallel()
	r := fakeRunner{
		inSystem: map[string]string{"systemctl": "/usr/bin/systemctl", "pacman": "/usr/bin/pacman"},
		replies: map[string]reply{
			pacmanQeCmd: {out: "valkey 8.1.1-1\n"},
			"/usr/bin/systemctl is-enabled -- valkey": {out: "enabled\n"},
			"/usr/bin/systemctl is-active -- valkey":  {out: "inactive\n", exit: true},
		},
	}
	arch := platform.Platform{OS: platform.OSLinux, PackageManager: platform.PackageManager{Name: platform.ManagerPacman}}
	m := PackerFor(r, arch)
	got, err := m.Explicit()
	if err != nil || !reflect.DeepEqual(got, []packing.Package{pkg("valkey", "8.1.1-1")}) {
		t.Errorf("Explicit = %+v, %v", got, err)
	}
	state, err := m.Service("valkey")
	if want := (machinecheck.ServiceState{Enabled: true, Detail: "enabled, inactive"}); err != nil || state != want {
		t.Errorf("Service = %+v, %v; want %+v", state, err, want)
	}

	zypper := platform.Platform{OS: platform.OSLinux, PackageManager: platform.PackageManager{Name: platform.ManagerZypper}}
	if _, err := PackerFor(r, zypper).Explicit(); err == nil {
		t.Error("Explicit with zypper: no error, want one")
	}
}
