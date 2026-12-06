package pkgquery

import (
	"errors"
	"io/fs"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// call is one program run by fakeRunner.
type call struct {
	opts platform.CommandOptions
	argv []string
}

// reply is what fakeRunner answers to a command line.
type reply struct {
	out    string
	err    error
	stderr string // with exit: an *exec.ExitError holding it
	exit   bool
}

// fakeRunner answers command lines ("path arg ...") from replies and
// records the runs. It finds programs in PATH from onPath and in the
// system directories from inSystem.
type fakeRunner struct {
	onPath map[string]string
	// inSystem are the programs found in the system directories.
	inSystem map[string]string
	replies  map[string]reply
	calls    *[]call
	// files are the files of the machine, at their paths without the
	// leading '/', for ReadDir; dirErr, when set, is the error of every
	// ReadDir.
	files  fstest.MapFS
	dirErr error
}

func (f fakeRunner) ReadDir(path string) ([]fs.DirEntry, error) {
	if f.dirErr != nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: f.dirErr}
	}
	return fs.ReadDir(f.files, strings.TrimPrefix(path, "/"))
}

func (f fakeRunner) LookRootProgram(name string) (string, error) {
	if p, ok := f.inSystem[name]; ok {
		return p, nil
	}
	return "", &platform.RootProgramNotFoundError{Name: name}
}

func (f fakeRunner) LookPath(name string) (string, error) {
	if p, ok := f.onPath[name]; ok {
		return p, nil
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}

func (f fakeRunner) OutputWith(opts platform.CommandOptions, name string, args ...string) ([]byte, error) {
	argv := append([]string{name}, args...)
	if f.calls != nil {
		*f.calls = append(*f.calls, call{opts: opts, argv: argv})
	}
	r, ok := f.replies[strings.Join(argv, " ")]
	switch {
	case !ok:
		return nil, errors.New("unexpected command " + strings.Join(argv, " "))
	case r.exit:
		// Like exec.Cmd.Output, the standard output read so far comes with
		// the error.
		return []byte(r.out), &exec.ExitError{Stderr: []byte(r.stderr)}
	}
	return []byte(r.out), r.err
}

const madisonOutput = `       git | 1:2.47.3-0+deb13u1 | https://deb.debian.org/debian trixie/main amd64 Packages
 docker.io | 26.1.5+dfsg1-9+deb13u1 | https://deb.debian.org/debian trixie/main amd64 Packages
 docker.io | 26.1.5+dfsg1-9+deb13u1 | https://security.debian.org/debian-security trixie-security/main amd64 Packages
       git | 1:2.47.3-0+deb13u1 | https://deb.debian.org/debian trixie/main Sources
    nodejs | 20.19.2+dfsg-1+deb13u3 | https://security.debian.org/debian-security trixie-security/main amd64 Packages
    nodejs |   20.19.2+dfsg-1+deb13u2   |   https://deb.debian.org/debian   trixie/main amd64 Packages
garbage line without fields
    nodejs | not a version | https://example.org/apt x/main amd64 Packages
    nodejs | 1.0 | https://example.org/apt
`

func TestAPTAvailable(t *testing.T) {
	t.Parallel()
	var calls []call
	r := fakeRunner{
		onPath: map[string]string{"apt-cache": "/usr/bin/apt-cache"},
		replies: map[string]reply{
			"/usr/bin/apt-cache madison -- docker.io git nodejs postgresql-16": {out: madisonOutput},
		},
		calls: &calls,
	}
	queries := []plan.Query{{Name: "nodejs"}, {Name: "git"}, {Name: "docker.io"}, {Name: "postgresql-16"}, {Name: "git"}}
	got, err := APT{Runner: r}.Available(queries)
	if err != nil {
		t.Fatalf("Available error: %v", err)
	}
	const debian, security = "https://deb.debian.org/debian", "https://security.debian.org/debian-security"
	want := map[plan.Query][]plan.Available{
		{Name: "git"}: {{Version: "1:2.47.3-0+deb13u1", Source: debian, Suite: "trixie"}},
		{Name: "docker.io"}: {
			{Version: "26.1.5+dfsg1-9+deb13u1", Source: debian, Suite: "trixie"},
			{Version: "26.1.5+dfsg1-9+deb13u1", Source: security, Suite: "trixie-security"},
		},
		{Name: "nodejs"}: {
			{Version: "20.19.2+dfsg-1+deb13u3", Source: security, Suite: "trixie-security"},
			{Version: "20.19.2+dfsg-1+deb13u2", Source: debian, Suite: "trixie"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Available =\n%+v\nwant\n%+v", got, want)
	}
	if len(calls) != 1 {
		t.Fatalf("%d runs, want 1", len(calls))
	}
	if opts := calls[0].opts; !slices.Equal(opts.Env, []string{"LC_ALL=C"}) || opts.Timeout != 10*time.Second {
		t.Errorf("options = %+v, want LC_ALL=C and 10s", opts)
	}
}

func TestAPTAvailableFails(t *testing.T) {
	t.Parallel()
	onPath := map[string]string{"apt-cache": "/usr/bin/apt-cache"}
	const cmd = "/usr/bin/apt-cache madison -- git"
	tests := []struct {
		name    string
		runner  fakeRunner
		queries []plan.Query
		wantErr string
	}{
		{
			name:    "apt-cache missing",
			runner:  fakeRunner{},
			queries: []plan.Query{{Name: "git"}},
			wantErr: "apt-cache not found: exec: \"apt-cache\": executable file not found in $PATH",
		},
		{
			name:    "name taken as an option",
			runner:  fakeRunner{onPath: onPath},
			queries: []plan.Query{{Name: "git"}, {Name: "-o=Dir::Etc=/tmp"}},
			wantErr: `invalid package name "-o=Dir::Etc=/tmp"`,
		},
		{
			name:    "name with spaces",
			runner:  fakeRunner{onPath: onPath},
			queries: []plan.Query{{Name: "git curl"}},
			wantErr: `invalid package name "git curl"`,
		},
		{
			name:    "exit status",
			runner:  fakeRunner{onPath: onPath, replies: map[string]reply{cmd: {exit: true, stderr: "E: broken cache\nmore\n"}}},
			queries: []plan.Query{{Name: "git"}},
			wantErr: "<nil>: E: broken cache", // a fake ExitError has no process state
		},
		{
			name: "timeout",
			runner: fakeRunner{onPath: onPath, replies: map[string]reply{
				cmd: {err: errors.New("run /usr/bin/apt-cache: timed out after 10s")},
			}},
			queries: []plan.Query{{Name: "git"}},
			wantErr: "run /usr/bin/apt-cache: timed out after 10s",
		},
		{
			name:    "unexpected output",
			runner:  fakeRunner{onPath: onPath, replies: map[string]reply{cmd: {out: "Usage: apt-cache [options] command\n"}}},
			queries: []plan.Query{{Name: "git"}},
			wantErr: "unexpected output from apt-cache madison",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := APT{Runner: tt.runner}.Available(tt.queries)
			if err == nil || err.Error() != tt.wantErr {
				t.Errorf("error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestParseMadison(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		out  string
		want map[string][]plan.Available
	}{
		{name: "empty: unknown packages", out: "", want: map[string][]plan.Available{}},
		{name: "blank lines", out: "\n  \n", want: map[string][]plan.Available{}},
		{
			name: "only source packages",
			out:  "git | 1:2.47.3-0+deb13u1 | https://deb.debian.org/debian trixie/main Sources\n",
			want: map[string][]plan.Available{},
		},
		{
			name: "no trailing newline, flat repository",
			out:  "code | 1.105.0-1759933565 | https://packages.microsoft.com/repos/code stable/main arm64 Packages",
			want: map[string][]plan.Available{"code": {{
				Version: "1.105.0-1759933565", Source: "https://packages.microsoft.com/repos/code", Suite: "stable",
			}}},
		},
		{
			name: "suites, backports among them",
			out: "git | 1:2.51.0-1~bpo13+1 | https://deb.debian.org/debian trixie-backports/main amd64 Packages\n" +
				"git | 1:2.47.3-0+deb13u1 | https://deb.debian.org/debian trixie/main amd64 Packages\n",
			want: map[string][]plan.Available{"git": {
				{Version: "1:2.51.0-1~bpo13+1", Source: "https://deb.debian.org/debian", Suite: "trixie-backports"},
				{Version: "1:2.47.3-0+deb13u1", Source: "https://deb.debian.org/debian", Suite: "trixie"},
			}},
		},
		{
			name: "no suite field",
			out:  "git | 1.0 | https://x Packages\n",
			want: map[string][]plan.Available{"git": {{Version: "1.0", Source: "https://x"}}},
		},
		{
			name: "control characters are not versions",
			out:  "git | 1.0\x1b[2J | https://x y Packages\ngit | 1.0 | https://x y Packages\n",
			want: map[string][]plan.Available{"git": {{Version: "1.0", Source: "https://x", Suite: "y"}}},
		},
	}
	for _, tt := range tests {
		got, err := parseMadison(tt.out)
		if err != nil {
			t.Errorf("%s: error %v", tt.name, err)
			continue
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: got %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

const (
	brewPath       = "/opt/homebrew/bin/brew"
	brewFormulaCmd = brewPath + " info --json=v2 --formula"
	brewCaskCmd    = brewPath + " info --json=v2 --cask"
)

func TestBrewAvailable(t *testing.T) {
	t.Parallel()
	var calls []call
	r := fakeRunner{calls: &calls, replies: map[string]reply{
		// node@26 is an alias of node: brew answers with the canonical name.
		brewFormulaCmd + " git node@26": {out: `{"formulae":[
			{"name":"git","full_name":"git","aliases":[],"oldnames":[],"versions":{"stable":"2.51.0","head":"HEAD"}},
			{"name":"node","full_name":"node","aliases":["node@26"],"versions":{"stable":"26.1.0"}}],"casks":[]}`},
		brewCaskCmd + " docker-desktop nope": {exit: true, stderr: "Error: Cask 'nope' is unavailable: No Cask with this name exists.\n"},
		brewCaskCmd + " docker-desktop":      {out: `{"formulae":[],"casks":[{"token":"docker-desktop","version":"4.37.1,178610"}]}`},
		brewCaskCmd + " nope":                {exit: true, stderr: "Error: Cask 'nope' is unavailable: No Cask with this name exists.\n"},
	}}
	queries := []plan.Query{{Name: "node@26"}, {Name: "git"}, {Name: "nope", Cask: true}, {Name: "docker-desktop", Cask: true}}
	got, err := Brew{Runner: r, Path: brewPath}.Available(queries)
	if err != nil {
		t.Fatalf("Available error: %v", err)
	}
	want := map[plan.Query][]plan.Available{
		{Name: "git"}:                        {{Version: "2.51.0"}},
		{Name: "node@26"}:                    {{Version: "26.1.0"}},
		{Name: "docker-desktop", Cask: true}: {{Version: "4.37.1,178610"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Available =\n%+v\nwant\n%+v", got, want)
	}
	wantEnv := []string{"HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_ANALYTICS=1", "HOMEBREW_NO_ENV_HINTS=1", "HOMEBREW_NO_COLOR=1"}
	var runs []string
	for _, c := range calls {
		runs = append(runs, strings.Join(c.argv, " "))
		if !slices.Equal(c.opts.Env, wantEnv) || c.opts.Timeout != 30*time.Second {
			t.Errorf("options of %q = %+v, want the brew environment and 30s", c.argv, c.opts)
		}
	}
	wantRuns := []string{brewFormulaCmd + " git node@26", brewCaskCmd + " docker-desktop nope", brewCaskCmd + " docker-desktop", brewCaskCmd + " nope"}
	if !slices.Equal(runs, wantRuns) {
		t.Errorf("runs =\n%q\nwant\n%q", runs, wantRuns)
	}
}

func TestBrewAvailableFails(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		replies map[string]reply
		wantErr string
	}{
		{
			name:    "brew fails for another reason",
			replies: map[string]reply{brewFormulaCmd + " git": {exit: true, stderr: "Error: Permission denied @ rb_sysopen\n"}},
			wantErr: "<nil>: Error: Permission denied @ rb_sysopen", // a fake ExitError has no process state
		},
		{
			name:    "timeout",
			replies: map[string]reply{brewFormulaCmd + " git": {err: errors.New("run " + brewPath + ": timed out after 30s")}},
			wantErr: "run " + brewPath + ": timed out after 30s",
		},
		{
			name:    "not JSON",
			replies: map[string]reply{brewFormulaCmd + " git": {out: "==> git: stable 2.51.0\n"}},
			wantErr: "unexpected output from brew info: invalid character '=' looking for beginning of value",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := Brew{Runner: fakeRunner{replies: tt.replies}, Path: brewPath}.Available([]plan.Query{{Name: "git"}})
			if err == nil || err.Error() != tt.wantErr {
				t.Errorf("error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestBrewUnknownFormula(t *testing.T) {
	t.Parallel()
	r := fakeRunner{replies: map[string]reply{
		brewFormulaCmd + " nope": {exit: true, stderr: "Error: No available formula with the name \"nope\".\n"},
	}}
	got, err := Brew{Runner: r, Path: brewPath}.Available([]plan.Query{{Name: "nope"}})
	if err != nil || len(got) != 0 {
		t.Errorf("Available = %+v, %v; want nothing and no error", got, err)
	}
}

func TestFor(t *testing.T) {
	t.Parallel()
	r := fakeRunner{}
	on := func(name platform.ManagerName, path string) platform.Platform {
		return platform.Platform{Arch: "arm64", PackageManager: platform.PackageManager{Name: name, Path: path}}
	}
	if q, ok := For(r, on(platform.ManagerAPT, "/usr/bin/apt-get")).(APT); !ok || q.Runner == nil || q.Lists == nil {
		t.Errorf("For(apt) = %T, want APT", q)
	}
	if q, ok := For(r, on(platform.ManagerDNF, "/usr/bin/dnf")).(DNF); !ok || q.Runner == nil || q.Arch != "aarch64" {
		t.Errorf("For(dnf) = %+v, want DNF for aarch64", q)
	}
	if q, ok := For(r, on(platform.ManagerPacman, "/usr/bin/pacman")).(Pacman); !ok || q.Runner == nil {
		t.Errorf("For(pacman) = %T, want Pacman", q)
	}
	if q, ok := For(r, on(platform.ManagerBrew, brewPath)).(Brew); !ok || q.Path != brewPath {
		t.Errorf("For(brew) = %+v, want Brew at %s", q, brewPath)
	}
	if _, err := For(r, on(platform.ManagerZypper, "/usr/bin/zypper")).Available([]plan.Query{{Name: "git"}}); err == nil {
		t.Error("For(zypper).Available error = nil, want an error")
	}
}

func TestAPTIndexEmpty(t *testing.T) {
	t.Parallel()
	list := func(names ...string) fstest.MapFS {
		files := fstest.MapFS{}
		for _, n := range names {
			files["var/lib/apt/lists/"+n] = &fstest.MapFile{}
		}
		return files
	}
	tests := []struct {
		name  string
		lists DirReader
		want  bool
	}{
		{name: "lists of a Debian mirror", want: false, lists: fakeRunner{files: list(
			"deb.debian.org_debian_dists_trixie_InRelease",
			"deb.debian.org_debian_dists_trixie_main_binary-amd64_Packages.lz4",
			"lock", "partial/x")}},
		{name: "uncompressed list", want: false, lists: fakeRunner{files: list(
			"archive.ubuntu.com_ubuntu_dists_noble_main_binary-amd64_Packages")}},
		{name: "lists removed", want: true, lists: fakeRunner{files: list("lock", "partial/x")}},
		{name: "release files only", want: true, lists: fakeRunner{files: list(
			"deb.debian.org_debian_dists_trixie_InRelease")}},
		{name: "no lists directory", want: true, lists: fakeRunner{}},
		{name: "unreadable lists directory", want: false, lists: fakeRunner{dirErr: syscall.EACCES}},
		{name: "no way to read it", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := (APT{Lists: tt.lists}).IndexEmpty(); got != tt.want {
				t.Errorf("IndexEmpty = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestAPTRealMachine queries apt-cache on the machine running the tests,
// when it has one. It only checks that the query works.
func TestAPTRealMachine(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("apt-cache"); err != nil {
		t.Skip("apt-cache not available")
	}
	got, err := APT{Runner: platform.OSSystem{}}.Available([]plan.Query{{Name: "valise-no-such-package"}})
	if err != nil {
		t.Fatalf("Available error: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("Available = %+v, want nothing for an unknown package", got)
	}
}
