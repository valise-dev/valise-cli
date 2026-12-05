package cli

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/machinecheck"
	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
	"github.com/valise-dev/valise-cli/internal/version"
)

// result is the outcome of one Run call.
type result struct {
	code   int
	stdout string
	stderr string
}

// run executes the command line with testDependencies.
func run(t *testing.T, args ...string) result {
	t.Helper()
	return runWith(t, testDependencies(), args...)
}

func runWith(t *testing.T, deps dependencies, args ...string) result {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := execute(args, &stdout, &stderr, deps)
	return result{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

// testDependencies are the embedded catalog and a Debian trixie machine
// with apt, whatever machine runs the tests, whose package manager offers
// no package and has none installed, used by a normal user without a
// terminal and where no program can be found or run.
func testDependencies() dependencies {
	return dependencies{
		catalog: loadCatalog, platform: fixedPlatform(debianTrixie),
		packages:    func(platform.Platform) plan.Querier { return fakePackages{} },
		machine:     func(platform.Platform) machinecheck.Machine { return fakeMachine{} },
		stdin:       strings.NewReader(""),
		interactive: func() bool { return false },
		flushInput:  func() {},
		euid:        func() int { return 1000 },
		runner:      &fakeRunner{},
		getenv:      func(string) string { return "" },
	}
}

// debianTrixie is a supported Linux machine.
var debianTrixie = platform.Platform{
	OS: platform.OSLinux, Arch: "amd64", DebArch: "amd64",
	Distro:         platform.Distro{ID: "debian", Name: "Debian GNU/Linux", VersionID: "13", VersionCodename: "trixie"},
	PackageManager: platform.PackageManager{Name: platform.ManagerAPT, Path: "/usr/bin/apt-get", Supported: true},
}

// fixedPlatform returns a detection that always finds p.
func fixedPlatform(p platform.Platform) func() (platform.Platform, error) {
	return func() (platform.Platform, error) { return p, nil }
}

// writeManifest writes content to name inside a temporary directory and
// returns its path.
func writeManifest(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertContains(t *testing.T, stream, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("%s does not contain %q:\n%s", stream, w, got)
		}
	}
}

func TestVersion(t *testing.T) {
	t.Parallel()
	r := run(t, "--version")
	if r.code != ExitOK {
		t.Fatalf("exit code = %d, want %d; stderr:\n%s", r.code, ExitOK, r.stderr)
	}
	if want := version.String() + "\n"; r.stdout != want {
		t.Errorf("stdout = %q, want %q", r.stdout, want)
	}
}

func TestHelp(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		args []string
	}{
		{"no args", nil},
		{"--help", []string{"--help"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := run(t, tt.args...)
			if r.code != ExitOK {
				t.Fatalf("exit code = %d, want %d; stderr:\n%s", r.code, ExitOK, r.stderr)
			}
			assertContains(t, "stdout", r.stdout,
				"environment setup CLI",
				"Core Commands:", "init", "pack", "unpack", "check",
				"Advanced Commands:", "plan", "add", "remove", "search", "envs", "diff",
				"--file", "--env", "--version",
			)
			if strings.Index(r.stdout, "Core Commands:") > strings.Index(r.stdout, "Advanced Commands:") {
				t.Errorf("Core group should come before Advanced:\n%s", r.stdout)
			}
		})
	}
}

func TestNotImplemented(t *testing.T) {
	t.Parallel()
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"init"}, "init is not implemented yet"},
		{[]string{"init", "--env=node,python"}, "init is not implemented yet"},
		{[]string{"pack", "--redact"}, "pack is not implemented yet"},
		{[]string{"add", "fake-tool"}, "add is not implemented yet"},
		{[]string{"remove", "fake-tool"}, "remove is not implemented yet"},
		{[]string{"diff"}, "diff is not implemented yet"},
		{[]string{"--env", "node"}, "init is not implemented yet"},
		{[]string{"--env=node,python"}, "init is not implemented yet"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			t.Parallel()
			r := run(t, tt.args...)
			if r.code != ExitError {
				t.Errorf("exit code = %d, want %d", r.code, ExitError)
			}
			if want := "valise: " + tt.want + "\n"; r.stderr != want {
				t.Errorf("stderr = %q, want %q", r.stderr, want)
			}
			if r.stdout != "" {
				t.Errorf("stdout = %q, want empty", r.stdout)
			}
		})
	}
}

func TestUsageErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		args     []string
		wantHint string
	}{
		{[]string{"add"}, "run 'valise add --help' for usage"},
		{[]string{"remove", "a", "b"}, "run 'valise remove --help' for usage"},
		{[]string{"search"}, "run 'valise search --help' for usage"},
		{[]string{"check", "extra"}, "run 'valise check --help' for usage"},
		{[]string{"frobnicate"}, "run 'valise --help' for usage"},
		{[]string{"check", "--no-such-flag"}, "run 'valise check --help' for usage"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			t.Parallel()
			r := run(t, tt.args...)
			if r.code != ExitError {
				t.Errorf("exit code = %d, want %d", r.code, ExitError)
			}
			if !strings.HasPrefix(r.stderr, "valise: ") {
				t.Errorf("stderr should start with %q:\n%s", "valise: ", r.stderr)
			}
			assertContains(t, "stderr", r.stderr, "hint: "+tt.wantHint)
			if strings.Contains(r.stderr, "Usage:") {
				t.Errorf("usage should not be printed on errors:\n%s", r.stderr)
			}
		})
	}
}

const (
	validManifest = `[valise]
schema = 1
`
	warningManifest = `[valise]
schema = 1
type = "server"

[firewall]
tool = "ufw"
default_incoming = "deny"
rules = [
  { action = "allow", port = 443, comment = "https" },
]
`
	invalidManifest = `[valise]
schema = 1

[tools]
node = "22.x"

[tols]
fake = "1"
`
)

func TestCheck(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		file       string // file name inside the temporary directory
		content    string
		wantCode   int
		wantStdout []string // each line, {file} replaced by the path
		wantStderr []string
	}{
		{
			name:     "valid",
			file:     "valise.toml",
			content:  validManifest,
			wantCode: ExitOK,
			wantStdout: []string{
				"{file} is valid",
				"",
				"No tools to compare.",
			},
		},
		{
			name:     "warnings only",
			file:     "valise.toml",
			content:  warningManifest,
			wantCode: ExitOK,
			wantStdout: []string{
				"{file} is valid (1 warning)",
				"",
				"Not compared yet: firewall. This version of check only compares tools and services.",
				"",
				"No tools to compare.",
			},
			wantStderr: []string{
				"warning: {file}:5:1: firewall: incoming traffic is denied and port 22/tcp is not allowed; you may lose SSH access",
			},
		},
		{
			name:     "invalid",
			file:     "valise.toml",
			content:  invalidManifest,
			wantCode: ExitInvalidManifest,
			wantStderr: []string{
				`{file}:5:1: tools.node: invalid version "22.x"; use "latest", "lts", "system" or a number like "22" or "22.11"`,
				"{file}:7:1: unknown section [tols]; did you mean [tools]?",
				"{file} is invalid: 2 errors, 0 warnings",
			},
		},
		{
			name:     "custom file name",
			file:     "fake-server.toml",
			content:  warningManifest + "\n[tools]\nnode = \"22.x\"\n",
			wantCode: ExitInvalidManifest,
			wantStderr: []string{
				"warning: {file}:5:1: firewall: incoming traffic is denied and port 22/tcp is not allowed; you may lose SSH access",
				`{file}:13:1: tools.node: invalid version "22.x"; use "latest", "lts", "system" or a number like "22" or "22.11"`,
				"{file} is invalid: 1 error, 1 warning",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, tt.file, tt.content)
			r := run(t, "check", "--file", path)
			if r.code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", r.code, tt.wantCode)
			}
			if want := lines(tt.wantStdout, path); r.stdout != want {
				t.Errorf("stdout:\n%s\nwant:\n%s", r.stdout, want)
			}
			if want := lines(tt.wantStderr, path); r.stderr != want {
				t.Errorf("stderr:\n%s\nwant:\n%s", r.stderr, want)
			}
		})
	}
}

// lines joins want into newline-terminated lines, replacing {file} by path.
func lines(want []string, path string) string {
	var b strings.Builder
	for _, l := range want {
		b.WriteString(strings.ReplaceAll(l, "{file}", path))
		b.WriteByte('\n')
	}
	return b.String()
}

func TestCheckShortFileFlag(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "other.toml", validManifest)
	r := run(t, "check", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d, want %d; stderr:\n%s", r.code, ExitOK, r.stderr)
	}
	assertContains(t, "stdout", r.stdout, path+" is valid\n")
}

func TestCheckDefaultFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, DefaultManifestFile), []byte(validManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	r := run(t, "check")
	if r.code != ExitOK {
		t.Fatalf("exit code = %d, want %d; stderr:\n%s", r.code, ExitOK, r.stderr)
	}
	assertContains(t, "stdout", r.stdout, "valise.toml is valid\n")
}

func TestCheckReadErrors(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	tests := []struct {
		name     string
		path     string
		wantHint bool
	}{
		{name: "missing file", path: filepath.Join(dir, "missing.toml"), wantHint: true},
		{name: "directory", path: dir},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			want := "valise: cannot read " + tt.path + ": " + readReason(t, tt.path) + "\n"
			if tt.wantHint {
				want += "hint: run 'valise init' to create one\n"
			}

			r := run(t, "check", "-f", tt.path)
			if r.code != ExitError {
				t.Errorf("exit code = %d, want %d", r.code, ExitError)
			}
			if r.stderr != want {
				t.Errorf("stderr = %q, want %q", r.stderr, want)
			}
			if r.stdout != "" {
				t.Errorf("stdout = %q, want empty", r.stdout)
			}
		})
	}
}

// TestCheckEscapesControlCharacters checks that neither the --file path nor
// the content of the manifest can send control characters to the terminal.
// A path with them is printed Go-quoted; ordinary paths stay bare.
func TestCheckEscapesControlCharacters(t *testing.T) {
	t.Parallel()
	const evilName = "evil\x1b[2J.toml"
	tests := []struct {
		name       string
		content    string // empty: the file is not created
		wantCode   int
		wantStdout []string // {file} is replaced by the quoted path
		wantStderr []string
	}{
		{
			name:     "valid",
			content:  validManifest,
			wantCode: ExitOK,
			wantStdout: []string{
				"{file} is valid",
				"",
				"No tools to compare.",
			},
		},
		{
			name:     "invalid",
			content:  "[valise]\nschema = 1\nname = \"a\\u001b[31m\"\n\"k\\u001b\" = 1\n",
			wantCode: ExitInvalidManifest,
			wantStderr: []string{
				"{file}:3:1: valise.name: value must not contain line breaks, control, bidirectional or invisible characters (found U+001B)",
				`{file}:4:1: valise: unknown key "k\x1b"`,
				"{file} is invalid: 2 errors, 0 warnings",
			},
		},
		{
			name:     "missing",
			wantCode: ExitError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), evilName)
			if tt.content != "" {
				path = writeManifest(t, evilName, tt.content)
			}
			shown := strconv.Quote(path)
			wantStderr := lines(tt.wantStderr, shown)
			if tt.content == "" {
				wantStderr = "valise: cannot read " + shown + ": " + readReason(t, path) + "\n" +
					"hint: run 'valise init' to create one\n"
			}

			r := run(t, "check", "-f", path)
			if r.code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", r.code, tt.wantCode)
			}
			if want := lines(tt.wantStdout, shown); r.stdout != want {
				t.Errorf("stdout:\n%q\nwant:\n%q", r.stdout, want)
			}
			if r.stderr != wantStderr {
				t.Errorf("stderr:\n%q\nwant:\n%q", r.stderr, wantStderr)
			}
			if strings.ContainsRune(r.stdout+r.stderr, '\x1b') {
				t.Errorf("output contains a raw ESC: %q", r.stdout+r.stderr)
			}
		})
	}
}

// TestCheckEscapesParserMessages checks that messages of the TOML parser,
// which echo keys verbatim, reach the terminal escaped.
func TestCheckEscapesParserMessages(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{
			name:    "duplicate key",
			content: "[valise]\nschema = 1\n\n[tools]\n\"a\\u001b[2Jb\" = \"latest\"\n\"a\\u001b[2Jb\" = \"latest\"\n",
			want:    `{file}:6:1: key a\x1b[2Jb is already defined`,
		},
		{
			name:    "table defined twice",
			content: "[valise]\nschema = 1\n\n[\"a\\u001b[2Jb\"]\nx = 1\n\n[\"a\\u001b[2Jb\"]\ny = 2\n",
			want:    `{file}:7:2: table a\x1b[2Jb already exists`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, "valise.toml", tt.content)
			r := run(t, "check", "-f", path)
			if r.code != ExitInvalidManifest {
				t.Errorf("exit code = %d, want %d", r.code, ExitInvalidManifest)
			}
			if want := lines([]string{tt.want, "{file} is invalid: 1 error, 0 warnings"}, path); r.stderr != want {
				t.Errorf("stderr:\n%q\nwant:\n%q", r.stderr, want)
			}
			if strings.ContainsRune(r.stdout+r.stderr, '\x1b') {
				t.Errorf("output contains a raw ESC: %q", r.stdout+r.stderr)
			}
		})
	}
}

// TestReportEscapes checks that no error or hint reaches stderr with raw
// control characters, whatever the command that produced it.
func TestReportEscapes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"plain error", errors.New("bad \x1b[2J input"), "valise: bad \\x1b[2J input\n"},
		{"failure with hint", &failure{code: ExitError, err: errors.New("bad\narg"), hint: "try \x07again"},
			"valise: bad\\narg\nhint: try \\aagain\n"},
		{"ordinary failure", &failure{code: ExitError, err: errors.New(`cannot read "x\x1b"`), hint: "run 'valise init'"},
			"valise: cannot read \"x\\x1b\"\nhint: run 'valise init'\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var stderr bytes.Buffer
			if code := report(tt.err, &stderr); code != ExitError {
				t.Errorf("exit code = %d, want %d", code, ExitError)
			}
			if got := stderr.String(); got != tt.want {
				t.Errorf("stderr = %q, want %q", got, tt.want)
			}
		})
	}
}

// readReason returns the reason the operating system gives for failing to
// read path, so that tests do not depend on its wording.
func readReason(t *testing.T, path string) string {
	t.Helper()
	_, err := os.ReadFile(filepath.Clean(path))
	if err == nil {
		t.Fatalf("reading %s should fail", path)
	}
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		return pathErr.Err.Error()
	}
	return err.Error()
}

// failingWriter fails every write, like a closed pipe.
type failingWriter struct{}

var errFakeWrite = errors.New("fake broken pipe")

func (failingWriter) Write([]byte) (int, error) { return 0, errFakeWrite }

func TestCheckWriteErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		content       string
		failStdout    bool
		failStderr    bool
		wantCode      int
		wantStderrHas string // checked only when stderr works
	}{
		{
			name:       "invalid file, stderr fails",
			content:    invalidManifest,
			failStderr: true,
			wantCode:   ExitInvalidManifest,
		},
		{
			name:          "valid file, stdout fails",
			content:       validManifest,
			failStdout:    true,
			wantCode:      ExitError,
			wantStderrHas: "valise: write output: " + errFakeWrite.Error() + "\n",
		},
		{
			name:       "warnings only, stderr fails",
			content:    warningManifest,
			failStderr: true,
			wantCode:   ExitError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, "valise.toml", tt.content)
			var stdout, stderr bytes.Buffer
			var out, errOut io.Writer = &stdout, &stderr
			if tt.failStdout {
				out = failingWriter{}
			}
			if tt.failStderr {
				errOut = failingWriter{}
			}

			if code := execute([]string{"check", "-f", path}, out, errOut, testDependencies()); code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			if tt.wantStderrHas != "" {
				assertContains(t, "stderr", stderr.String(), tt.wantStderrHas)
			}
		})
	}
}

func TestSearch(t *testing.T) {
	t.Parallel()
	const (
		nodeTable = "ID    CATEGORY  DESCRIPTION\n" +
			"node  runtime   JavaScript runtime\n"
		databaseTable = "ID          CATEGORY  DESCRIPTION\n" +
			"postgresql  database  Relational database\n" +
			"redis       database  In-memory key-value database\n"
		usageHint = "hint: run 'valise search --help' for usage\n"
	)
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{name: "text", args: []string{"search", "node"}, wantCode: ExitOK, wantStdout: nodeTable},
		{name: "ignores case", args: []string{"search", "NODE"}, wantCode: ExitOK, wantStdout: nodeTable},
		{name: "trims spaces", args: []string{"search", " node "}, wantCode: ExitOK, wantStdout: nodeTable},
		{name: "category", args: []string{"search", "--category", "database"}, wantCode: ExitOK, wantStdout: databaseTable},
		{name: "category and text", args: []string{"search", "--category", "runtime", "node"}, wantCode: ExitOK, wantStdout: nodeTable},
		{
			name:       "no match",
			args:       []string{"search", "xyz"},
			wantCode:   ExitOK,
			wantStderr: "no tools match \"xyz\"\n",
		},
		{
			name:       "no match in category",
			args:       []string{"search", "--category=database", "node"},
			wantCode:   ExitOK,
			wantStderr: "no tools match \"node\" in category database\n",
		},
		{
			name:     "unknown category",
			args:     []string{"search", "--category", "nope"},
			wantCode: ExitError,
			wantStderr: `valise: unknown category "nope"; use one of: ` +
				"runtime, database, editor, container, vcs, shell, utility, build, web-server\n" + usageHint,
		},
		{
			name:       "blank text",
			args:       []string{"search", "  "},
			wantCode:   ExitError,
			wantStderr: "valise: give a text to search for or --category\n" + usageHint,
		},
		{
			name:       "two texts",
			args:       []string{"search", "a", "b"},
			wantCode:   ExitError,
			wantStderr: "valise: accepts at most 1 arg(s), received 2\n" + usageHint,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := run(t, tt.args...)
			if r.code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", r.code, tt.wantCode)
			}
			if r.stdout != tt.wantStdout {
				t.Errorf("stdout:\n%s\nwant:\n%s", r.stdout, tt.wantStdout)
			}
			if r.stderr != tt.wantStderr {
				t.Errorf("stderr = %q, want %q", r.stderr, tt.wantStderr)
			}
		})
	}
}

// fakeSearcher returns the same tools for every query.
type fakeSearcher []catalog.Tool

func (f fakeSearcher) Search(catalog.Query) []catalog.Tool { return f }

func TestRunSearch(t *testing.T) {
	t.Parallel()
	node := catalog.Tool{ID: "node", Category: catalog.CategoryRuntime, Description: "JavaScript runtime"}
	tests := []struct {
		name       string
		found      fakeSearcher
		query      catalog.Query
		failStdout bool
		failStderr bool
		wantStdout string
		wantStderr string
		wantErr    error
	}{
		{
			name:       "empty category",
			query:      catalog.Query{Category: catalog.CategoryEditor},
			wantStderr: "no tools in category editor\n",
		},
		{
			name:       "no match, stderr fails",
			query:      catalog.Query{Text: "xyz"},
			failStderr: true,
			wantErr:    errFakeWrite,
		},
		{
			name:       "matches, stdout fails",
			found:      fakeSearcher{node},
			query:      catalog.Query{Text: "node"},
			failStdout: true,
			wantErr:    errFakeWrite,
		},
		{
			name:       "matches",
			found:      fakeSearcher{node},
			query:      catalog.Query{Text: "node"},
			wantStdout: "ID    CATEGORY  DESCRIPTION\nnode  runtime   JavaScript runtime\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			var out, errOut io.Writer = &stdout, &stderr
			if tt.failStdout {
				out = failingWriter{}
			}
			if tt.failStderr {
				errOut = failingWriter{}
			}

			err := runSearch(tt.found, tt.query, out, errOut)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("runSearch() error = %v, want %v", err, tt.wantErr)
			}
			if stdout.String() != tt.wantStdout {
				t.Errorf("stdout:\n%s\nwant:\n%s", stdout.String(), tt.wantStdout)
			}
			if stderr.String() != tt.wantStderr {
				t.Errorf("stderr = %q, want %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}

func TestEnvs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{
			name:     "list",
			args:     []string{"envs"},
			wantCode: ExitOK,
			wantStdout: "ID      TITLE    DESCRIPTION\n" +
				"go      Go       Go services, CLIs and tooling\n" +
				"node    Node.js  JavaScript and TypeScript on the server\n" +
				"python  Python   Python applications, scripts and data work\n",
		},
		{
			name:     "extra argument",
			args:     []string{"envs", "extra"},
			wantCode: ExitError,
			wantStderr: `valise: unknown command "extra" for "valise envs"` + "\n" +
				"hint: run 'valise envs --help' for usage\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := run(t, tt.args...)
			if r.code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", r.code, tt.wantCode)
			}
			if r.stdout != tt.wantStdout {
				t.Errorf("stdout:\n%s\nwant:\n%s", r.stdout, tt.wantStdout)
			}
			if r.stderr != tt.wantStderr {
				t.Errorf("stderr = %q, want %q", r.stderr, tt.wantStderr)
			}
		})
	}
}

// fakeEnvs lists the environment packages it holds.
type fakeEnvs map[string]catalog.Env

func (f fakeEnvs) EnvIDs() []string { return slices.Sorted(maps.Keys(f)) }

func (f fakeEnvs) Env(id string) (catalog.Env, bool) {
	e, ok := f[id]
	return e, ok
}

func TestRunEnvs(t *testing.T) {
	t.Parallel()
	envs := fakeEnvs{
		"python": {ID: "python", Title: "Python", Description: "Python applications"},
		"go":     {ID: "go", Title: "Go", Description: "Go services"},
	}
	tests := []struct {
		name       string
		envs       fakeEnvs
		failStdout bool
		failStderr bool
		wantStdout string
		wantStderr string
		wantErr    error
	}{
		{
			name:       "no environment packages",
			wantStderr: "no environment packages in the catalog\n",
		},
		{
			name:       "no environment packages, stderr fails",
			failStderr: true,
			wantErr:    errFakeWrite,
		},
		{
			name:       "environment packages, stdout fails",
			envs:       envs,
			failStdout: true,
			wantErr:    errFakeWrite,
		},
		{
			name: "environment packages sorted by id",
			envs: envs,
			wantStdout: "ID      TITLE   DESCRIPTION\n" +
				"go      Go      Go services\n" +
				"python  Python  Python applications\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			var out, errOut io.Writer = &stdout, &stderr
			if tt.failStdout {
				out = failingWriter{}
			}
			if tt.failStderr {
				errOut = failingWriter{}
			}

			err := runEnvs(tt.envs, out, errOut)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("runEnvs() error = %v, want %v", err, tt.wantErr)
			}
			if stdout.String() != tt.wantStdout {
				t.Errorf("stdout:\n%s\nwant:\n%s", stdout.String(), tt.wantStdout)
			}
			if stderr.String() != tt.wantStderr {
				t.Errorf("stderr = %q, want %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}

func TestUnknownCommand(t *testing.T) {
	t.Parallel()
	tests := []struct {
		arg  string
		want string
	}{
		{"chek", `valise: unknown command "chek"; did you mean check?`},
		{"frobnicate", `valise: unknown command "frobnicate"`},
	}
	for _, tt := range tests {
		t.Run(tt.arg, func(t *testing.T) {
			t.Parallel()
			r := run(t, tt.arg)
			if r.code != ExitError {
				t.Errorf("exit code = %d, want %d", r.code, ExitError)
			}
			want := tt.want + "\nhint: run 'valise --help' for usage\n"
			if r.stderr != want {
				t.Errorf("stderr = %q, want %q", r.stderr, want)
			}
		})
	}
}

func TestHelpCommand(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{name: "root", args: []string{"help"}, wantCode: ExitOK, wantStdout: "Core Commands:"},
		{name: "command", args: []string{"help", "check"}, wantCode: ExitOK, wantStdout: "valise check [flags]"},
		{
			name:       "unknown topic",
			args:       []string{"help", "frobnicate"},
			wantCode:   ExitError,
			wantStderr: `valise: unknown help topic "frobnicate"` + "\nhint: run 'valise --help' for usage\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := run(t, tt.args...)
			if r.code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", r.code, tt.wantCode)
			}
			if tt.wantStdout != "" {
				assertContains(t, "stdout", r.stdout, tt.wantStdout)
			}
			if r.stderr != tt.wantStderr {
				t.Errorf("stderr = %q, want %q", r.stderr, tt.wantStderr)
			}
		})
	}
}
