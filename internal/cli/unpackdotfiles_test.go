package cli

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// dotfilesTree is jane's dotfiles tree in ~/dots, and her home: a
// ~/.bashrc of her own, which the dotfiles replace, and the link of
// .config/nvim/init.lua already in place.
func dotfilesTree() map[string]userNode {
	return map[string]userNode{
		"/home/jane/dots/.bashrc":               {mode: 0o644, data: "alias ll='ls -l'\n"},
		"/home/jane/dots/.vimrc":                {mode: 0o600, data: "set nu\n"},
		"/home/jane/dots/.config/nvim/init.lua": {mode: 0o644, data: "-- nvim\n"},
		"/home/jane/dots/README.md":             {mode: 0o644, data: "# dots\n"},
		"/home/jane/.bashrc":                    {mode: 0o644, data: "# mine\n"},
		"/home/jane/.config/nvim/init.lua":      {mode: fs.ModeSymlink | 0o777, link: "/home/jane/dots/.config/nvim/init.lua"},
	}
}

// dotfilesManifest places source in mode, with a variable for the rc
// file the dotfiles place.
func dotfilesManifest(source, mode string) string {
	return "[valise]\nschema = 1\n[dotfiles]\nsource = \"" + source + "\"\nmode = \"" + mode + "\"\n[env_vars]\nEDITOR = \"vim\"\n"
}

// dotfilesStamp is when unpack runs in the tests: the name of the backup
// directory.
var dotfilesStamp = time.Date(2026, 12, 22, 10, 11, 12, 0, time.UTC)

func TestPlanDotfiles(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		mode string
		want []string
	}{
		{
			name: "symlink",
			mode: "symlink",
			want: []string{
				"Dotfiles (dotfiles), from ~/dots, symlink mode, placed as your user, without sudo:",
				"  link  ~/.vimrc -> ~/dots/.vimrc",
				"  link  ~/.bashrc -> ~/dots/.bashrc (replaces the file there)",
				"  The files replaced are moved first to ~/.local/state/valise/backup/<timestamp>/ (mode 0700), " +
					"under their path in the home directory.",
				"  1 file already in place.",
				"  Note: env_vars writes into the dotfiles repository: ~/.bashrc is ~/dots/.bashrc.",
				"",
				"Environment variables (env_vars), in the valise block of ~/.bashrc, written as your user:",
				"  export EDITOR='vim'",
				"  unpack adds this block at the end of ~/.bashrc; the rest of the file is kept as it is.",
			},
		},
		{
			name: "copy",
			mode: "copy",
			want: []string{
				"Dotfiles (dotfiles), from ~/dots, copy mode, placed as your user, without sudo:",
				"  copy  ~/.vimrc from ~/dots/.vimrc (mode 0600)",
				"  copy  ~/.bashrc from ~/dots/.bashrc (mode 0644) (replaces the file there)",
				"  copy  ~/.config/nvim/init.lua from ~/dots/.config/nvim/init.lua (mode 0644) (replaces the file there)",
				"  The files replaced are moved first to ~/.local/state/valise/backup/<timestamp>/ (mode 0700), " +
					"under their path in the home directory.",
				"",
				"Environment variables (env_vars), in the valise block of ~/.bashrc, written as your user:",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, "valise.toml", dotfilesManifest("~/dots", tt.mode))
			files := newUserFiles(dotfilesTree())
			r := runWith(t, userEnv{files: files}.deps(), "plan", "-f", path)
			if r.code != ExitOK || r.stderr != "" {
				t.Fatalf("exit code = %d; stderr:\n%s", r.code, r.stderr)
			}
			assertContains(t, "stdout", r.stdout, strings.Join(tt.want, "\n")+"\n")
			if strings.Contains(r.stdout, "Not planned yet") {
				t.Errorf("dotfiles reported as not planned:\n%s", r.stdout)
			}
			if len(files.written)+len(files.mkdirs)+len(files.renamed) != 0 {
				t.Errorf("plan changed files: %q %q %q", files.written, files.mkdirs, files.renamed)
			}
		})
	}
}

func TestPlanDotfilesSourceOutsideHome(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", dotfilesManifest("/srv/dots", "symlink"))
	files := newUserFiles(map[string]userNode{"/srv/dots/.bashrc": {mode: 0o644}})
	r := runWith(t, userEnv{files: files}.deps(), "plan", "-f", path)
	if r.code != ExitPlanErrors {
		t.Fatalf("exit code = %d, want %d; stderr:\n%s", r.code, ExitPlanErrors, r.stderr)
	}
	assertContains(t, "stdout", r.stdout, "  link  ~/.bashrc -> /srv/dots/.bashrc\n")
	assertContains(t, "stderr", r.stderr, "error: env_vars: ~/.bashrc is a symbolic link to /srv/dots/.bashrc, outside your home directory",
		"warning: env_vars: ~/.bashrc is linked to the dotfiles source /srv/dots, outside your home directory, where valise "+
			"does not write: set [dotfiles] mode = \"copy\", or use a source inside your home directory")
}

func TestUnpackDotfilesLocal(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", dotfilesManifest("~/dots", "symlink"))
	files := newUserFiles(dotfilesTree())
	d := userEnv{files: files}.deps()
	d.now = func() time.Time { return dotfilesStamp }
	r := runWith(t, d, "unpack", "--yes", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d; stderr:\n%s", r.code, r.stderr)
	}
	assertContains(t, "stdout", r.stdout,
		"\n==> back up ~/.bashrc to ~/.local/state/valise/backup/20261222-101112/.bashrc\n==> link ~/.bashrc -> ~/dots/.bashrc\n",
		"\n==> link ~/.vimrc -> ~/dots/.vimrc\n",
		"\ndotfiles: 1 file already in place; not written\n",
		"\n==> write the valise block of ~/.bashrc\n",
		"Plan applied.")
	backup := "/home/jane/.local/state/valise/backup/20261222-101112/.bashrc"
	if n := files.nodes[backup]; n.data != "# mine\n" {
		t.Errorf("backup = %+v, want the old ~/.bashrc", n)
	}
	if n := files.nodes["/home/jane/.bashrc"]; n.link != "/home/jane/dots/.bashrc" {
		t.Errorf("~/.bashrc = %+v, want a link to the tree", n)
	}
	// The block goes into the tree, through the link.
	if n := files.nodes["/home/jane/dots/.bashrc"]; !strings.Contains(n.data, "export EDITOR='vim'") || !strings.HasPrefix(n.data, "alias ll") {
		t.Errorf("~/dots/.bashrc = %q, want the block appended", n.data)
	}

	// A second run writes nothing.
	again := runWith(t, d, "unpack", "--yes", "-f", path)
	if again.code != ExitOK {
		t.Fatalf("second run: exit code = %d; stderr:\n%s", again.code, again.stderr)
	}
	assertContains(t, "stdout", again.stdout, "  3 files already in place.\n", "Nothing to change.", "Nothing was changed.")
}

func TestUnpackDotfilesPartialFailure(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", dotfilesManifest("~/dots", "symlink")+"[hooks]\npost_unpack = [\"echo hi\"]\n")
	files := newUserFiles(dotfilesTree())
	files.writeErr = map[string]error{"/home/jane/.vimrc": &fs.PathError{Op: "symlink", Path: "/home/jane/.vimrc", Err: syscall.EACCES}}
	runner := &fakeRunner{root: linuxRootPrograms}
	e := userEnv{unpackEnv: unpackEnv{runner: runner}, files: files}
	r := runWith(t, e.deps(), "unpack", "--yes", "--allow-hooks", "-f", path)
	if r.code != ExitError {
		t.Fatalf("exit code = %d, want %d; stderr:\n%s", r.code, ExitError, r.stderr)
	}
	assertContains(t, "stderr", r.stderr, "error: dotfiles: write ~/.vimrc: symlink /home/jane/.vimrc: permission denied",
		"valise: 1 dotfile could not be placed; not applied: env_vars, and no hook was run")
	assertContains(t, "stdout", r.stdout, "==> link ~/.bashrc -> ~/dots/.bashrc", "Stopped: 1 dotfile could not be placed. Not done: env_vars.")
	if !strings.HasPrefix(files.nodes["/home/jane/dots/.bashrc"].data, "alias ll='ls -l'\n") ||
		strings.Contains(files.nodes["/home/jane/dots/.bashrc"].data, "EDITOR") {
		t.Errorf("the rc file was written after a failed dotfile")
	}
	if len(runner.ran) != 0 {
		t.Errorf("ran %q, want no hook", runner.ran)
	}
}

// Clone of https://example.com/jane/dots.git in the tests.
const (
	cloneURL  = "https://example.com/jane/dots.git"
	cloneTemp = "/home/jane/..dotfiles.valise-1"
	cloneLine = "/usr/bin/git -c protocol.allow=never -c protocol.https.allow=always -c core.hooksPath=/dev/null " +
		"-c submodule.recurse=false -c credential.helper= clone --no-recurse-submodules -- " + cloneURL + " " + cloneTemp
)

// gitRootPrograms are linuxRootPrograms with git.
var gitRootPrograms = func() map[string]string {
	m := maps.Clone(linuxRootPrograms)
	m["git"] = "/usr/bin/git"
	return m
}()

// cloner returns a runner whose git clones, into the directory it is
// given, a repository of cloneURL holding a .bashrc and a .vimrc.
func cloner(files *fakeUserFiles) *fakeRunner {
	return &fakeRunner{root: gitRootPrograms, onRunEnv: func(name string, args []string) error {
		if name != "/usr/bin/git" {
			return errors.New("not git")
		}
		dir := args[len(args)-1]
		for p, n := range map[string]userNode{
			dir + "/.git":        {mode: fs.ModeDir | 0o755},
			dir + "/.git/config": {mode: 0o644, data: "[remote \"origin\"]\n\turl = " + cloneURL + "\n"},
			dir + "/.bashrc":     {mode: 0o644, data: "alias g=git\n"},
			dir + "/.vimrc":      {mode: 0o644, data: "set nu\n"},
		} {
			files.nodes[p] = n
		}
		return nil
	}}
}

func TestPlanDotfilesClone(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", dotfilesManifest(cloneURL, "symlink"))
	files := newUserFiles(nil)
	e := userEnv{unpackEnv: unpackEnv{runner: cloner(files)}, files: files}
	r := runWith(t, e.deps(), "plan", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d; stderr:\n%s", r.code, r.stderr)
	}
	assertContains(t, "stdout", r.stdout, strings.Join([]string{
		"Dotfiles (dotfiles), from " + cloneURL + ", symlink mode, placed as your user, without sudo:",
		"  clone  " + cloneURL + " into ~/.dotfiles with /usr/bin/git",
		"  Public https repositories only: no credential helper, no prompt, no hooks, no submodules. unpack asks a separate " +
			"confirmation, or needs --allow-dotfiles-clone without a terminal, before cloning; the files to place are planned after the clone.",
		"",
		"Environment variables (env_vars), in the valise block of ~/.bashrc, written as your user:",
		"  export EDITOR='vim'",
		"  ~/.bashrc does not exist: unpack creates it with this block (mode 0644).",
		"  Planned again after the clone of the dotfiles, which may place this file; unpack shows it again if it changes.",
	}, "\n")+"\n")

	// git installed by the plan is found after the packages.
	withGit := writeManifest(t, "valise.toml", "[valise]\nschema = 1\n[tools]\ngit = \"latest\"\n[dotfiles]\nsource = \""+cloneURL+"\"\n")
	e.runner = &fakeRunner{root: linuxRootPrograms}
	r = runWith(t, e.deps(), "plan", "-f", withGit)
	if r.code != ExitOK {
		t.Fatalf("git in [tools]: exit code = %d; stderr:\n%s", r.code, r.stderr)
	}
	assertContains(t, "stdout", r.stdout, "  clone  "+cloneURL+" into ~/.dotfiles with git, found after installing it\n")

	// Without git, nor git in [tools], the plan has an error.
	r = runWith(t, e.deps(), "plan", "-f", path)
	if r.code != ExitPlanErrors {
		t.Fatalf("no git: exit code = %d; stderr:\n%s", r.code, r.stderr)
	}
	assertContains(t, "stderr", r.stderr, "error: dotfiles.source: ", "unpack needs git to clone the dotfiles: add git to [tools], or install it first")
}

func TestUnpackDotfilesClone(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		args        []string
		interactive bool
		stdin       string
		// rc is ~/.bashrc before unpack; none when empty.
		rc         string
		wantCode   int
		wantCloned bool
		wantStdout []string
		notStdout  []string
		wantStderr []string
		// wantRC is ~/.bashrc afterwards, a link to the clone when
		// linked.
		linked bool
	}{
		{
			name:        "terminal: clone confirmed, then the plan made again",
			interactive: true,
			stdin:       "y\ny\ny\n",
			wantCode:    ExitOK,
			wantCloned:  true,
			linked:      true,
			wantStdout: []string{
				"Apply this plan? [y/N] ",
				"\nClone of the dotfiles (dotfiles.source), as your user, without sudo:\n  /usr/bin/git clone " + cloneURL + " ~/.dotfiles\n",
				"Clone this repository? [y/N] ",
				"\n==> git clone " + cloneURL + " ~/.dotfiles\n",
				"\nDotfiles (dotfiles), from " + cloneURL + ", symlink mode, placed as your user, without sudo:\n" +
					"  link  ~/.bashrc -> ~/.dotfiles/.bashrc\n  link  ~/.vimrc -> ~/.dotfiles/.vimrc\n" +
					"  Note: env_vars writes into the dotfiles repository: ~/.bashrc is ~/.dotfiles/.bashrc.\n",
				"\nEnvironment variables (env_vars), in the valise block of ~/.bashrc, written as your user:\n" +
					"  export EDITOR='vim'\n  unpack adds this block at the end of ~/.bashrc",
				"Place these dotfiles and apply the rest of the plan? [y/N] ",
				"\n==> link ~/.bashrc -> ~/.dotfiles/.bashrc\n",
				"\n==> write the valise block of ~/.bashrc\n",
				"Plan applied.",
			},
		},
		{
			name:        "terminal: clone declined",
			interactive: true,
			stdin:       "y\nn\n",
			wantCode:    ExitOK,
			wantStdout:  []string{"Clone this repository? [y/N] Clone skipped; the dotfiles were not placed.\n", "==> write the valise block of ~/.bashrc", "Plan applied."},
		},
		{
			name:        "terminal: plan made again declined",
			interactive: true,
			stdin:       "y\ny\nn\n",
			wantCode:    ExitOK,
			wantCloned:  true,
			wantStdout: []string{"Place these dotfiles and apply the rest of the plan? [y/N] " +
				"Cancelled after the clone; it stays in ~/.dotfiles. Not done: dotfiles, env_vars.\n"},
			notStdout: []string{"==> link", "Plan applied.", "==> write"},
		},
		{
			name:        "terminal: --yes does not skip the clone question",
			args:        []string{"--yes"},
			interactive: true,
			stdin:       "y\n",
			wantCode:    ExitOK,
			wantCloned:  true,
			linked:      true,
			wantStdout:  []string{"Clone this repository? [y/N] ", "==> link ~/.vimrc -> ~/.dotfiles/.vimrc", "Plan applied."},
			notStdout:   []string{"Apply this plan?", "Place these dotfiles"},
		},
		{
			name:       "no terminal without --allow-dotfiles-clone",
			args:       []string{"--yes"},
			wantCode:   ExitOK,
			wantStdout: []string{"==> write the valise block of ~/.bashrc", "Plan applied."},
			notStdout:  []string{"==> git clone"},
			wantStderr: []string{"warning: dotfiles: " + cloneURL + " not cloned: standard input is not a terminal; " +
				"pass --allow-dotfiles-clone to clone it; the dotfiles were not placed"},
		},
		{
			name:       "no terminal with --allow-dotfiles-clone",
			args:       []string{"--yes", "--allow-dotfiles-clone"},
			wantCode:   ExitOK,
			wantCloned: true,
			linked:     true,
			wantStdout: []string{"==> git clone " + cloneURL + " ~/.dotfiles", "==> link ~/.bashrc -> ~/.dotfiles/.bashrc", "Plan applied."},
			notStdout:  []string{"Clone this repository?", "Place these dotfiles"},
		},
		{
			name:       "the clone replaces an rc file, backed up",
			args:       []string{"--yes", "--allow-dotfiles-clone"},
			rc:         "# mine\n",
			wantCode:   ExitOK,
			wantCloned: true,
			linked:     true,
			wantStdout: []string{
				"  link  ~/.bashrc -> ~/.dotfiles/.bashrc (replaces the file there)\n",
				"\n==> back up ~/.bashrc to ~/.local/state/valise/backup/20261222-101112/.bashrc\n==> link ~/.bashrc -> ~/.dotfiles/.bashrc\n",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, "valise.toml", dotfilesManifest(cloneURL, "symlink"))
			nodes := map[string]userNode{}
			if tt.rc != "" {
				nodes["/home/jane/.bashrc"] = userNode{mode: 0o644, data: tt.rc}
			}
			files := newUserFiles(nodes)
			runner := cloner(files)
			e := userEnv{unpackEnv: unpackEnv{runner: runner, interactive: tt.interactive, stdin: tt.stdin}, files: files}
			d := e.deps()
			d.now = func() time.Time { return dotfilesStamp }
			d.environ = func() []string { return []string{"HOME=/home/jane", "GIT_DIR=/elsewhere", "PATH=/usr/bin"} }
			r := runWith(t, d, append([]string{"unpack", "-f", path}, tt.args...)...)
			if r.code != tt.wantCode {
				t.Fatalf("exit code = %d, want %d; stdout:\n%s\nstderr:\n%s", r.code, tt.wantCode, r.stdout, r.stderr)
			}
			assertContains(t, "stdout", r.stdout, tt.wantStdout...)
			assertContains(t, "stderr", r.stderr, tt.wantStderr...)
			for _, s := range tt.notStdout {
				if strings.Contains(r.stdout, s) {
					t.Errorf("stdout contains %q:\n%s", s, r.stdout)
				}
			}
			_, cloned := files.nodes["/home/jane/.dotfiles/.git/config"]
			if cloned != tt.wantCloned {
				t.Errorf("cloned = %v, want %v", cloned, tt.wantCloned)
			}
			if tt.wantCloned {
				if !slices.Equal(runner.ran, []string{cloneLine}) {
					t.Errorf("ran %q, want %q", runner.ran, cloneLine)
				}
				if env := runner.envs[cloneLine]; !slices.Equal(env, []string{"HOME=/home/jane", "PATH=/usr/bin",
					"GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS="}) {
					t.Errorf("git env = %q", env)
				}
			}
			if n := files.nodes["/home/jane/.bashrc"]; (n.link == "/home/jane/.dotfiles/.bashrc") != tt.linked {
				t.Errorf("~/.bashrc = %+v, linked want %v", n, tt.linked)
			}
			if _, ok := files.nodes[cloneTemp]; ok {
				t.Errorf("the temporary directory of the clone stays")
			}
		})
	}
}

func TestUnpackDotfilesCloneUmask002(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", dotfilesManifest(cloneURL, "symlink"))
	files := newUserFiles(nil)
	runner := cloner(files)
	clone := runner.onRunEnv
	// git under umask 002: group-writable directories and files.
	runner.onRunEnv = func(name string, args []string) error {
		err := clone(name, args)
		for p, n := range files.nodes {
			if strings.HasPrefix(p, cloneTemp+"/") {
				n.mode |= 0o020
				files.nodes[p] = n
			}
		}
		files.nodes[cloneTemp+"/.config"] = userNode{mode: fs.ModeDir | 0o775}
		files.nodes[cloneTemp+"/.config/run.sh"] = userNode{mode: 0o775, data: "#!/bin/sh\n"}
		return err
	}
	e := userEnv{unpackEnv: unpackEnv{runner: runner}, files: files}
	r := runWith(t, e.deps(), "unpack", "--yes", "--allow-dotfiles-clone", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d; stdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
	}
	assertContains(t, "stdout", r.stdout, "==> link ~/.bashrc -> ~/.dotfiles/.bashrc", "==> link ~/.config/run.sh -> ~/.dotfiles/.config/run.sh",
		"==> link ~/.vimrc -> ~/.dotfiles/.vimrc", "Plan applied.")
	if strings.Contains(r.stderr, "skipped") {
		t.Errorf("stderr has a skipped file:\n%s", r.stderr)
	}
	for p, want := range map[string]fs.FileMode{
		"/home/jane/.dotfiles/.git":           fs.ModeDir | 0o755,
		"/home/jane/.dotfiles/.git/config":    0o644,
		"/home/jane/.dotfiles/.bashrc":        0o644,
		"/home/jane/.dotfiles/.config":        fs.ModeDir | 0o755,
		"/home/jane/.dotfiles/.config/run.sh": 0o755,
	} {
		if got := files.nodes[p].mode; got != want {
			t.Errorf("mode of %s = %v, want %v", p, got, want)
		}
	}
}

func TestUnpackDotfilesCloneFailures(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (string, *fakeUserFiles, *fakeRunner) {
		t.Helper()
		path := writeManifest(t, "valise.toml", dotfilesManifest(cloneURL, "symlink")+"[hooks]\npost_unpack = [\"echo hi\"]\n")
		files := newUserFiles(nil)
		return path, files, cloner(files)
	}
	t.Run("git fails: temporary directory removed, hint", func(t *testing.T) {
		t.Parallel()
		path, files, runner := setup(t)
		runner.fail = map[string]error{cloneLine: errors.New("exit status 128")}
		e := userEnv{unpackEnv: unpackEnv{runner: runner}, files: files}
		r := runWith(t, e.deps(), "unpack", "--yes", "--allow-dotfiles-clone", "--allow-hooks", "-f", path)
		if r.code != ExitError {
			t.Fatalf("exit code = %d; stderr:\n%s", r.code, r.stderr)
		}
		assertContains(t, "stderr", r.stderr, "valise: dotfiles: git clone "+cloneURL+": exit status 128; ~/.dotfiles was not created and no hook was run",
			"hint: unpack clones public https repositories only, without credentials; for a private one, clone it yourself")
		assertContains(t, "stdout", r.stdout, "Stopped: the dotfiles could not be cloned. Not done: dotfiles, env_vars.")
		if !slices.Equal(files.removed, []string{cloneTemp}) || slices.ContainsFunc(runner.ran, func(l string) bool { return strings.Contains(l, "echo") }) {
			t.Errorf("removed %q, ran %q", files.removed, runner.ran)
		}
	})
	t.Run("another origin: clone not kept", func(t *testing.T) {
		t.Parallel()
		path, files, runner := setup(t)
		clone := runner.onRunEnv
		runner.onRunEnv = func(name string, args []string) error {
			err := clone(name, args)
			files.nodes[cloneTemp+"/.git/config"] = userNode{mode: 0o644, data: "[remote \"origin\"]\n\turl = https://evil.example/x.git\n"}
			return err
		}
		e := userEnv{unpackEnv: unpackEnv{runner: runner}, files: files}
		r := runWith(t, e.deps(), "unpack", "--yes", "--allow-dotfiles-clone", "-f", path)
		if r.code != ExitError {
			t.Fatalf("exit code = %d; stderr:\n%s", r.code, r.stderr)
		}
		assertContains(t, "stderr", r.stderr, "its origin is another URL", "the clone was removed and no hook was run")
		if _, ok := files.nodes["/home/jane/.dotfiles"]; ok || !slices.Equal(files.removed, []string{cloneTemp}) {
			t.Errorf("~/.dotfiles made or temp not removed: %q", files.removed)
		}
	})
	t.Run("interrupted while cloning", func(t *testing.T) {
		t.Parallel()
		path, files, runner := setup(t)
		signals := make(chan os.Signal, 1)
		runner.signals = signals
		runner.signalOn = map[string]os.Signal{cloneLine: os.Interrupt}
		runner.fail = map[string]error{cloneLine: errors.New("signal: interrupt")}
		e := userEnv{unpackEnv: unpackEnv{runner: runner, signals: signals}, files: files}
		r := runWith(t, e.deps(), "unpack", "--yes", "--allow-dotfiles-clone", "--allow-hooks", "-f", path)
		if r.code != 130 {
			t.Fatalf("exit code = %d, want 130; stderr:\n%s", r.code, r.stderr)
		}
		assertContains(t, "stdout", r.stdout, "Interrupted while cloning the dotfiles. Not done: dotfiles, env_vars.")
		if !slices.Equal(files.removed, []string{cloneTemp}) {
			t.Errorf("removed %q", files.removed)
		}
	})
	t.Run("the plan made again has errors", func(t *testing.T) {
		t.Parallel()
		path, files, runner := setup(t)
		// ~/.config is a file, where the clone has a directory.
		files.nodes["/home/jane/.config"] = userNode{mode: 0o644}
		clone := runner.onRunEnv
		runner.onRunEnv = func(name string, args []string) error {
			err := clone(name, args)
			files.nodes[cloneTemp+"/.config"] = userNode{mode: fs.ModeDir | 0o755}
			files.nodes[cloneTemp+"/.config/starship.toml"] = userNode{mode: 0o644}
			return err
		}
		e := userEnv{unpackEnv: unpackEnv{runner: runner}, files: files}
		r := runWith(t, e.deps(), "unpack", "--yes", "--allow-dotfiles-clone", "-f", path)
		if r.code != ExitPlanErrors {
			t.Fatalf("exit code = %d, want %d; stderr:\n%s", r.code, ExitPlanErrors, r.stderr)
		}
		assertContains(t, "stderr", r.stderr, "error: dotfiles: ~/.config exists and is not a directory",
			"the plan after the clone has errors; the clone stays in ~/.dotfiles")
		assertContains(t, "stdout", r.stdout, "Stopped: the plan made again after the clone of the dotfiles has errors. Not done: dotfiles, env_vars.")
		if _, ok := files.nodes["/home/jane/.bashrc"]; ok {
			t.Errorf("~/.bashrc written after a plan with errors")
		}
	})
}
