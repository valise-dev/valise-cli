package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/valise-dev/valise-cli/internal/platform"
)

// userNode is a file of fakeUserFiles: a directory, a regular file with
// data or a symbolic link to link.
type userNode struct {
	mode fs.FileMode
	data string
	link string
}

// fakeUserFiles is the account of jane (uid 1000, home /home/jane) as
// unpack reads and changes it, in memory. Parents of every node are
// directories.
type fakeUserFiles struct {
	nodes   map[string]userNode
	mkdirs  []string
	written []string
	// mkdirErr fails MkdirAll of these paths.
	mkdirErr map[string]error
	// onWrite, when set, is called after each WriteFileAtomic.
	onWrite func(path string)
	// writeErr fails Symlink and CopyFileAtomic of these paths.
	writeErr map[string]error
	// renamed are the renames done, as "old -> new".
	renamed []string
	// temps are the directories MkdirTemp made, removed those RemoveAll
	// removed.
	temps, removed []string
}

func newUserFiles(nodes map[string]userNode) *fakeUserFiles {
	all := map[string]userNode{"/": {mode: fs.ModeDir | 0o755}}
	add := func(p string, n userNode) {
		all[p] = n
		for d := path.Dir(p); d != "/"; d = path.Dir(d) {
			if _, ok := nodes[d]; !ok {
				all[d] = userNode{mode: fs.ModeDir | 0o755}
			}
		}
	}
	add("/home/jane", userNode{mode: fs.ModeDir | 0o755})
	for p, n := range nodes {
		add(p, n)
	}
	return &fakeUserFiles{nodes: all}
}

type userInfo struct {
	name string
	n    userNode
}

func (i userInfo) Name() string      { return i.name }
func (i userInfo) Size() int64       { return int64(len(i.n.data)) }
func (i userInfo) Mode() fs.FileMode { return i.n.mode }
func (userInfo) ModTime() time.Time  { return time.Time{} }
func (i userInfo) IsDir() bool       { return i.n.mode.IsDir() }
func (userInfo) Sys() any            { return nil }

func (f *fakeUserFiles) Lstat(p string) (fs.FileInfo, error) {
	n, ok := f.nodes[p]
	if !ok {
		return nil, &fs.PathError{Op: "lstat", Path: p, Err: fs.ErrNotExist}
	}
	return userInfo{path.Base(p), n}, nil
}

func (f *fakeUserFiles) Readlink(p string) (string, error) {
	if n, ok := f.nodes[p]; ok && n.mode&fs.ModeSymlink != 0 {
		return n.link, nil
	}
	return "", &fs.PathError{Op: "readlink", Path: p, Err: fs.ErrInvalid}
}

func (f *fakeUserFiles) ReadFile(p string) ([]byte, error) {
	n, ok := f.nodes[p]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
	}
	return []byte(n.data), nil
}

func (*fakeUserFiles) Owner(fs.FileInfo) (uint32, bool) { return 1000, true }

func (f *fakeUserFiles) MkdirAll(p string, _ fs.FileMode) error {
	if err := f.mkdirErr[p]; err != nil {
		return err
	}
	f.mkdirs = append(f.mkdirs, p)
	for d := p; d != "/"; d = path.Dir(d) {
		if _, ok := f.nodes[d]; !ok {
			f.nodes[d] = userNode{mode: fs.ModeDir | 0o755}
		}
	}
	return nil
}

func (f *fakeUserFiles) WriteFileAtomic(p string, data []byte, mode fs.FileMode) error {
	f.written = append(f.written, p)
	f.nodes[p] = userNode{mode: mode, data: string(data)}
	if f.onWrite != nil {
		f.onWrite(p)
	}
	return nil
}

func (f *fakeUserFiles) ReadDir(p string, n int) ([]string, error) {
	node, ok := f.nodes[p]
	switch {
	case !ok:
		return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
	case !node.mode.IsDir():
		return nil, &fs.PathError{Op: "open", Path: p, Err: syscall.ENOTDIR}
	}
	var names []string
	for q := range f.nodes {
		if q != p && path.Dir(q) == p && len(names) < n {
			names = append(names, path.Base(q))
		}
	}
	slices.Sort(names)
	return names, nil
}

func (f *fakeUserFiles) Symlink(target, p string) error {
	if err := f.writeErr[p]; err != nil {
		return err
	}
	if n, ok := f.nodes[p]; ok && n.mode.IsDir() {
		return &fs.PathError{Op: "symlink", Path: p, Err: syscall.EISDIR}
	}
	f.written = append(f.written, p)
	f.nodes[p] = userNode{mode: fs.ModeSymlink | 0o777, link: target}
	return nil
}

func (f *fakeUserFiles) Rename(oldpath, newpath string) error {
	if _, ok := f.nodes[oldpath]; !ok {
		return &fs.PathError{Op: "rename", Path: oldpath, Err: fs.ErrNotExist}
	}
	f.renamed = append(f.renamed, oldpath+" -> "+newpath)
	for q, n := range f.nodes {
		if q == oldpath || strings.HasPrefix(q, oldpath+"/") {
			delete(f.nodes, q)
			f.nodes[newpath+strings.TrimPrefix(q, oldpath)] = n
		}
	}
	return nil
}

func (f *fakeUserFiles) CopyFileAtomic(src, p string, mode fs.FileMode, _ int64) error {
	if err := f.writeErr[p]; err != nil {
		return err
	}
	n, ok := f.nodes[src]
	if !ok || !n.mode.IsRegular() {
		return &fs.PathError{Op: "open", Path: src, Err: fs.ErrNotExist}
	}
	f.written = append(f.written, p)
	f.nodes[p] = userNode{mode: mode, data: n.data}
	return nil
}

func (f *fakeUserFiles) MkdirTemp(dir, pattern string) (string, error) {
	p := path.Join(dir, strings.Replace(pattern, "*", "1", 1))
	f.nodes[p] = userNode{mode: fs.ModeDir | 0o700}
	f.temps = append(f.temps, p)
	return p, nil
}

func (f *fakeUserFiles) RemoveAll(p string) error {
	f.removed = append(f.removed, p)
	for q := range f.nodes {
		if q == p || strings.HasPrefix(q, p+"/") {
			delete(f.nodes, q)
		}
	}
	return nil
}

func (f *fakeUserFiles) Chmod(p string, mode fs.FileMode) error {
	n, ok := f.nodes[p]
	if !ok || n.mode.Type() != mode.Type() {
		return &fs.PathError{Op: "open", Path: p, Err: fs.ErrInvalid}
	}
	n.mode = mode
	f.nodes[p] = n
	return nil
}

// fakeSecrets answers readSecret with values, in order. It records, in
// events, the terminal states saved ("save"), the reads started ("read")
// and the restores ("restore:<state saved>").
type fakeSecrets struct {
	values []string
	read   int
	mu     sync.Mutex
	events []string
	// block, when set, makes the read wait on it, as a person who has not
	// typed yet; signal is then sent: to quit for SIGQUIT and SIGHUP, else
	// to signals. With early, it is sent when the state is saved, before
	// the read starts.
	block   chan struct{}
	signals chan<- os.Signal
	quit    chan os.Signal
	signal  os.Signal
	early   bool
}

func (s *fakeSecrets) record(e string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, e)
}

func (s *fakeSecrets) send() {
	if s.signal == syscall.SIGQUIT || s.signal == syscall.SIGHUP {
		s.quit <- s.signal
		return
	}
	s.signals <- s.signal
}

func (s *fakeSecrets) saveTerminal() (func(), error) {
	s.record("save")
	state := fmt.Sprintf("state-%d", len(s.events))
	if s.block != nil && s.early {
		s.send()
	}
	return func() { s.record("restore:" + state) }, nil
}

func (s *fakeSecrets) readSecret() (string, error) {
	s.record("read")
	if s.block != nil {
		if !s.early {
			s.send()
		}
		<-s.block
		return "", errors.New("unblocked")
	}
	if s.read >= len(s.values) {
		return "", errors.New("no more secrets")
	}
	s.read++
	return s.values[s.read-1], nil
}

// userEnv is unpackEnv with the account of jane: bash as login shell,
// her files and her secrets.
type userEnv struct {
	unpackEnv
	files   *fakeUserFiles
	secrets *fakeSecrets
	// loginShell is $SHELL; /bin/bash when empty.
	loginShell string
}

func (e userEnv) deps() dependencies {
	if e.runner == nil {
		e.runner = &fakeRunner{root: linuxRootPrograms}
	}
	if e.platform.OS == "" {
		e.platform = trixieSystemd
	}
	if e.packages == nil {
		e.packages = fakePackages{offered: trixiePackages}
	}
	if e.euid == 0 {
		e.euid = 1000
	}
	d := e.unpackEnv.deps()
	shell := e.loginShell
	if shell == "" {
		shell = "/bin/bash"
	}
	d.getenv = func(key string) string {
		switch key {
		case "HOME":
			return "/home/jane"
		case "SHELL":
			return shell
		}
		return ""
	}
	d.userName = func() string { return "jane" }
	d.hostname = func() (string, error) { return "box", nil }
	d.userMachine, d.userWriter = e.files, e.files
	if e.secrets != nil {
		d.saveTerminal, d.readSecret = e.secrets.saveTerminal, e.secrets.readSecret
		if e.secrets.quit == nil {
			e.secrets.quit = make(chan os.Signal, 1)
		}
		d.quitSignals = func() (<-chan os.Signal, func()) { return e.secrets.quit, func() {} }
	}
	return d
}

// testSecret is the value typed for a secret in the tests; it must never
// be printed.
var testSecret = "typed-" + strings.Repeat("v4lu3", 3)

// userManifest has folders, a plain variable, a template, a secret used
// twice and a risky variable.
const userManifest = `[valise]
schema = 1

[folders]
code = "~/code"
notes = "~/notes"

[env_vars]
EDITOR = "code --wait"
GOPATH = "{{ user.home }}/go"
DB_URL = "postgres://{{ user.name }}:${secret:DB_PASS}@{{ host.name }}/app"
DB_PASS = "${secret:DB_PASS}"
PATH = "/opt/tools/bin:/usr/bin"
`

func TestPlanUserConfig(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", userManifest)
	files := newUserFiles(map[string]userNode{
		"/home/jane/notes":   {mode: fs.ModeDir | 0o755},
		"/home/jane/.bashrc": {mode: 0o600, data: "alias ll='ls -l'\n# >>> valise >>>\nexport OLD='1'\n# mine\n# <<< valise <<<\n"},
	})
	r := runWith(t, userEnv{files: files}.deps(), "plan", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d; stderr:\n%s", r.code, r.stderr)
	}
	want := strings.Join([]string{
		"Plan for Debian GNU/Linux 13 (trixie), apt, systemd",
		"",
		"Folders (folders), created as your user, without sudo:",
		"  create   /home/jane/code",
		"  present  /home/jane/notes",
		"",
		"Environment variables (env_vars), in the valise block of ~/.bashrc, written as your user:",
		"  export DB_PASS='${secret:DB_PASS}'                         (${secret:...} asked during unpack in a terminal, never shown; left out without one)",
		"  export DB_URL='postgres://jane:${secret:DB_PASS}@box/app'  (${secret:...} asked during unpack in a terminal, never shown; left out without one)",
		"  export EDITOR='code --wait'",
		"  export GOPATH='/home/jane/go'",
		"  No longer set, removed from the block: OLD",
		"  unpack replaces the valise block of ~/.bashrc, unless the secrets entered leave it as it is " +
			"(without a terminal they are not asked, and the variables that use them are left out); " +
			"the rest of the file is kept as it is.",
		"",
		"Risky variables (env_vars), shown as written; unpack asks a separate confirmation, " +
			"or needs --allow-risky-env without a terminal, before writing them:",
		"  export PATH='/opt/tools/bin:/usr/bin'  (changes which programs run, or where your home and temporary files are)",
		"",
		"Nothing was changed. Run 'valise unpack' to apply this plan.",
		"",
	}, "\n")
	if r.stdout != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", r.stdout, want)
	}
	wantErr := "warning: env_vars: ~/.bashrc: 1 line of the valise block was not written by valise; unpack drops it when it replaces the block\n"
	if r.stderr != wantErr {
		t.Errorf("stderr:\n%s\nwant:\n%s", r.stderr, wantErr)
	}
	if len(files.written) != 0 || len(files.mkdirs) != 0 {
		t.Errorf("plan changed files: %q, %q", files.written, files.mkdirs)
	}
}

func TestPlanUserConfigErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		nodes map[string]userNode
		want  string
	}{
		{
			name:  "rc link outside home",
			nodes: map[string]userNode{"/home/jane/.bashrc": {mode: fs.ModeSymlink | 0o777, link: "/tmp/rc"}, "/tmp/rc": {mode: 0o644}},
			want:  "error: env_vars: ~/.bashrc is a symbolic link to /tmp/rc, outside your home directory; valise does not write there.",
		},
		{
			name:  "folder is a file",
			nodes: map[string]userNode{"/home/jane/code": {mode: 0o644}},
			want:  "error: folders.code: /home/jane/code exists and is not a directory",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n[folders]\ncode = \"~/code\"\n[env_vars]\nEDITOR = \"vim\"\n")
			for _, cmd := range [][]string{{"plan"}, {"unpack", "--yes"}} {
				files := newUserFiles(tt.nodes)
				r := runWith(t, userEnv{files: files}.deps(), append(cmd, "-f", path)...)
				if r.code != ExitPlanErrors {
					t.Errorf("%s: exit code = %d, want %d", cmd[0], r.code, ExitPlanErrors)
				}
				assertContains(t, "stderr", r.stderr, tt.want)
				if len(files.written) != 0 || len(files.mkdirs) != 0 {
					t.Errorf("%s changed files: %q, %q", cmd[0], files.written, files.mkdirs)
				}
			}
		})
	}
}

func TestUnpackUserConfig(t *testing.T) {
	t.Parallel()
	const oldBlock = "# >>> valise >>>\nexport DB_PASS='kept'\nexport PATH='/usr/bin'\n# <<< valise <<<\n"
	tests := []struct {
		name        string
		args        []string
		stdin       string
		interactive bool
		secrets     []string
		rc          string // ~/.bashrc; none when empty
		wantCode    int
		wantStdout  []string
		wantStderr  []string
		notStdout   []string
		// wantRC is ~/.bashrc afterwards, nil when not written.
		wantRC     []string
		wantMkdirs []string
	}{
		{
			name:       "no terminal without --yes",
			wantCode:   ExitError,
			wantStderr: []string{"cannot ask for confirmation: standard input is not a terminal; nothing was changed"},
		},
		{
			name:       "--yes without a terminal skips risky and secret variables",
			args:       []string{"--yes"},
			rc:         "alias ll='ls -l'\n" + oldBlock,
			wantCode:   ExitOK,
			wantMkdirs: []string{"/home/jane/code"},
			wantStdout: []string{"==> mkdir -p /home/jane/code", "/home/jane/notes: already present", "==> write the valise block of ~/.bashrc", "Plan applied."},
			wantStderr: []string{
				"warning: env_vars: 1 risky variable not written (PATH): standard input is not a terminal; pass --allow-risky-env to write them",
				"warning: env_vars.DB_PASS: not written: its secrets are asked in a terminal",
				"warning: env_vars.DB_URL: not written: its secrets are asked in a terminal",
			},
			wantRC: []string{
				"alias ll='ls -l'", "# >>> valise >>>", "# Written by valise unpack; this block is replaced on each unpack.",
				"export DB_PASS='kept'", "export EDITOR='code --wait'", "export GOPATH='/home/jane/go'", "export PATH='/usr/bin'", "# <<< valise <<<",
			},
		},
		{
			name:       "--allow-risky-env",
			args:       []string{"--yes", "--allow-risky-env"},
			wantCode:   ExitOK,
			wantMkdirs: []string{"/home/jane/code", "/home/jane"},
			wantRC: []string{
				"# >>> valise >>>", "# Written by valise unpack; this block is replaced on each unpack.",
				"export EDITOR='code --wait'", "export GOPATH='/home/jane/go'", "export PATH='/opt/tools/bin:/usr/bin'", "# <<< valise <<<",
			},
		},
		{
			name:        "terminal: risky asked under --yes, secrets once per name",
			args:        []string{"--yes", "--allow-risky-env"},
			interactive: true,
			stdin:       "y\n",
			secrets:     []string{testSecret},
			rc:          oldBlock,
			wantCode:    ExitOK,
			wantMkdirs:  []string{"/home/jane/code"},
			wantStdout: []string{
				"Write these risky variables? [y/N] ",
				"Value of secret DB_PASS (not shown; empty keeps the current value): \n",
				"==> write the valise block of ~/.bashrc",
			},
			notStdout: []string{"Apply this plan?"},
			wantRC: []string{
				"# >>> valise >>>", "# Written by valise unpack; this block is replaced on each unpack.",
				"export DB_PASS='" + testSecret + "'", "export DB_URL='postgres://jane:" + testSecret + "@box/app'",
				"export EDITOR='code --wait'", "export GOPATH='/home/jane/go'", "export PATH='/opt/tools/bin:/usr/bin'", "# <<< valise <<<",
			},
		},
		{
			name:        "terminal: risky declined, empty secret keeps the current value",
			interactive: true,
			stdin:       "y\nn\n",
			secrets:     []string{""},
			rc:          oldBlock,
			wantCode:    ExitOK,
			wantMkdirs:  []string{"/home/jane/code"},
			wantStdout:  []string{"Apply this plan? [y/N] ", "Risky variables skipped"},
			wantRC: []string{
				"# >>> valise >>>", "# Written by valise unpack; this block is replaced on each unpack.",
				"export DB_PASS='kept'", "export EDITOR='code --wait'", "export GOPATH='/home/jane/go'", "export PATH='/usr/bin'", "# <<< valise <<<",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, "valise.toml", userManifest)
			nodes := map[string]userNode{"/home/jane/notes": {mode: fs.ModeDir | 0o755}}
			if tt.rc != "" {
				nodes["/home/jane/.bashrc"] = userNode{mode: 0o600, data: tt.rc}
			}
			files := newUserFiles(nodes)
			secrets := &fakeSecrets{values: tt.secrets}
			e := userEnv{unpackEnv: unpackEnv{stdin: tt.stdin, interactive: tt.interactive}, files: files, secrets: secrets}
			r := runWith(t, e.deps(), append([]string{"unpack", "-f", path}, tt.args...)...)
			if r.code != tt.wantCode {
				t.Fatalf("exit code = %d, want %d; stderr:\n%s", r.code, tt.wantCode, r.stderr)
			}
			assertContains(t, "stdout", r.stdout, tt.wantStdout...)
			assertContains(t, "stderr", r.stderr, tt.wantStderr...)
			for _, s := range append(tt.notStdout, testSecret, "'kept'") {
				if strings.Contains(r.stdout, s) || strings.Contains(r.stderr, s) {
					t.Errorf("output contains %q:\n%s\n%s", s, r.stdout, r.stderr)
				}
			}
			if secrets.read != len(tt.secrets) {
				t.Errorf("secrets read %d times, want %d", secrets.read, len(tt.secrets))
			}
			rc, written := files.nodes["/home/jane/.bashrc"]
			switch {
			case tt.wantRC == nil && slices.Contains(files.written, "/home/jane/.bashrc"):
				t.Errorf("~/.bashrc written:\n%s", rc.data)
			case tt.wantRC != nil && (!written || rc.data != strings.Join(tt.wantRC, "\n")+"\n"):
				t.Errorf("~/.bashrc:\n%s\nwant:\n%s", rc.data, strings.Join(tt.wantRC, "\n"))
			}
			if !slices.Equal(files.mkdirs, tt.wantMkdirs) {
				t.Errorf("MkdirAll calls = %q, want %q", files.mkdirs, tt.wantMkdirs)
			}
		})
	}
}

// TestUnpackUserConfigNewSecretFile checks that a new rc file holding a
// secret is created 0600, and that a second unpack writes nothing.
func TestUnpackUserConfigNewSecretFile(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n[env_vars]\nAPI_PIN = \"${secret:API_PIN}\"\n")
	files := newUserFiles(nil)
	e := userEnv{unpackEnv: unpackEnv{interactive: true, stdin: "y\n"}, files: files, secrets: &fakeSecrets{values: []string{testSecret}}}
	if r := runWith(t, e.deps(), "unpack", "-f", path); r.code != ExitOK {
		t.Fatalf("exit code = %d; stderr:\n%s", r.code, r.stderr)
	}
	if rc := files.nodes["/home/jane/.bashrc"]; rc.mode != 0o600 || !strings.Contains(rc.data, "export API_PIN='"+testSecret+"'") {
		t.Errorf("~/.bashrc = %v %q", rc.mode, rc.data)
	}
	e.secrets = &fakeSecrets{values: []string{testSecret}}
	e.stdin = "y\n"
	r := runWith(t, e.deps(), "unpack", "-f", path)
	if r.code != ExitOK || len(files.written) != 1 {
		t.Errorf("second unpack: exit %d, written %q", r.code, files.written)
	}
	assertContains(t, "stdout", r.stdout, "~/.bashrc: the valise block already holds these variables; not written")
}

func TestUnpackUserConfigFailures(t *testing.T) {
	t.Parallel()
	t.Run("failed step: folders and env_vars not done", func(t *testing.T) {
		t.Parallel()
		path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n[tools]\ngit = \"latest\"\n[folders]\ncode = \"~/code\"\n"+
			"[env_vars]\nEDITOR = \"vim\"\n[hooks]\npost_unpack = [\"echo hi\"]\n")
		files := newUserFiles(nil)
		runner := &fakeRunner{root: linuxRootPrograms, fail: map[string]error{
			"/usr/bin/sudo -n DEBIAN_FRONTEND=noninteractive /usr/bin/apt-get install -y --no-remove --no-install-recommends git": errors.New("exit status 100"),
		}}
		e := userEnv{unpackEnv: unpackEnv{runner: runner}, files: files}
		r := runWith(t, e.deps(), "unpack", "--yes", "--allow-hooks", "-f", path)
		if r.code != ExitError {
			t.Errorf("exit code = %d, want %d", r.code, ExitError)
		}
		assertContains(t, "stdout", r.stdout, "Not done: folders, env_vars.\nHooks not run: 1 hook.")
		if len(files.mkdirs)+len(files.written) != 0 {
			t.Errorf("files changed: %q %q", files.mkdirs, files.written)
		}
	})
	t.Run("failed folder: no env_vars, no hooks", func(t *testing.T) {
		t.Parallel()
		path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n[folders]\ncode = \"~/code\"\n[env_vars]\nEDITOR = \"vim\"\n"+
			"[hooks]\npost_unpack = [\"echo hi\"]\n")
		files := newUserFiles(nil)
		files.mkdirErr = map[string]error{"/home/jane/code": &fs.PathError{Op: "mkdir", Path: "/home/jane/code", Err: syscall.EACCES}}
		runner := &fakeRunner{root: linuxRootPrograms}
		e := userEnv{unpackEnv: unpackEnv{runner: runner}, files: files}
		r := runWith(t, e.deps(), "unpack", "--yes", "--allow-hooks", "-f", path)
		if r.code != ExitError {
			t.Errorf("exit code = %d, want %d", r.code, ExitError)
		}
		assertContains(t, "stderr", r.stderr, "error: folders.code: create /home/jane/code: mkdir /home/jane/code: permission denied",
			"valise: 1 folder could not be created; the environment variables were not written and no hook was run")
		assertContains(t, "stdout", r.stdout, "Stopped: 1 folder could not be created. Not done: env_vars.")
		if len(files.written) != 0 || len(runner.ran) != 0 {
			t.Errorf("written %q, ran %q", files.written, runner.ran)
		}
	})
}

func TestUnpackSecretInterrupted(t *testing.T) {
	t.Parallel()
	tests := []struct {
		sig   os.Signal
		early bool
		want  int
	}{
		{os.Interrupt, false, ExitInterrupted},
		{os.Interrupt, true, ExitInterrupted},
		{syscall.SIGTERM, false, ExitTerminated},
		{syscall.SIGQUIT, false, ExitQuit},
		{syscall.SIGHUP, true, ExitHangup},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%v early=%v", tt.sig, tt.early), func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n[env_vars]\nAPI_PIN = \"${secret:API_PIN}\"\n"+
				"[hooks]\npost_unpack = [\"echo hi\"]\n")
			files := newUserFiles(nil)
			signals := make(chan os.Signal, 1)
			secrets := &fakeSecrets{block: make(chan struct{}), signals: signals, signal: tt.sig, early: tt.early}
			defer close(secrets.block)
			runner := &fakeRunner{root: linuxRootPrograms}
			e := userEnv{unpackEnv: unpackEnv{interactive: true, stdin: "y\n", signals: signals, runner: runner}, files: files, secrets: secrets}
			r := runWith(t, e.deps(), "unpack", "-f", path)
			if r.code != tt.want {
				t.Errorf("exit code = %d, want %d; stderr:\n%s", r.code, tt.want, r.stderr)
			}
			assertContains(t, "stdout", r.stdout, "Interrupted. The environment variables were not written. Not done: env_vars.")
			if len(files.written) != 0 || len(runner.ran) != 0 {
				t.Errorf("written %q, ran %q", files.written, runner.ran)
			}
			// The state saved before the read is the one restored, once.
			secrets.mu.Lock()
			events := slices.Clone(secrets.events)
			secrets.mu.Unlock()
			restores := slices.DeleteFunc(slices.Clone(events), func(e string) bool { return !strings.HasPrefix(e, "restore:") })
			if len(events) == 0 || events[0] != "save" || !slices.Equal(restores, []string{"restore:state-1"}) {
				t.Errorf("terminal events = %q, want save first and one restore of state-1", events)
			}
		})
	}
}

// TestUserContext checks the context built from the environment.
func TestUserContext(t *testing.T) {
	t.Parallel()
	d := userEnv{files: newUserFiles(nil)}.deps()
	ctx := userContext(d, platform.Platform{OS: platform.OSLinux, Arch: "arm64"})
	if ctx.Home != "/home/jane" || ctx.UID != 1000 || ctx.Rc.Shell != "/bin/bash" || ctx.Templates.HostName != "box" ||
		ctx.Templates.UserName != "jane" || ctx.Templates.Arch != "arm64" || ctx.GOOS != "linux" {
		t.Errorf("userContext() = %+v", ctx)
	}
}

// TestUnpackUserConfigAllLeftOut checks that without a terminal the plan
// says the secrets are left out, and that unpack then says nothing was
// written rather than that the block holds the variables.
func TestUnpackUserConfigAllLeftOut(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n[env_vars]\nAPI_PIN = \"${secret:API_PIN}\"\n")
	files := newUserFiles(nil)
	r := runWith(t, userEnv{files: files}.deps(), "unpack", "--yes", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d; stderr:\n%s", r.code, r.stderr)
	}
	assertContains(t, "stdout", r.stdout,
		"export API_PIN='${secret:API_PIN}'  (${secret:...} not asked without a terminal: left out)",
		"~/.bashrc does not exist: unpack creates it with this block (mode 0644).",
		"~/.bashrc: nothing written: every variable was left out")
	if len(files.written) != 0 {
		t.Errorf("written %q", files.written)
	}
}
