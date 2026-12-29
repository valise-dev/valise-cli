package userconf_test

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/userconf"
)

// tree is a dotfiles tree at /srv/dotfiles, with files that are not
// dotfiles.
func tree() map[string]node {
	return map[string]node{
		"/home/jane":                           dir(),
		"/srv/dotfiles/.bashrc":                file("export A=1\n"),
		"/srv/dotfiles/.config/git/config":     file("[user]\n"),
		"/srv/dotfiles/README.md":              file("readme"),
		"/srv/dotfiles/.git/config":            file("[core]\n"),
		"/srv/dotfiles/.config/nvim/init.lua":  modeFile(0o4755, "x"),
		"/srv/dotfiles/.config/nvim/.git/HEAD": file("ref"),
	}
}

// with returns nodes with more added.
func with(nodes map[string]node, more map[string]node) map[string]node {
	for p, n := range more {
		nodes[p] = n
	}
	return nodes
}

func source(s string, mode manifest.DotfilesMode) manifest.Dotfiles {
	return manifest.Dotfiles{Source: &s, Mode: &mode}
}

// states returns "rel=state" for each item of d.
func states(d *userconf.Dotfiles) []string {
	var out []string
	for _, it := range d.Items {
		out = append(out, it.Rel+"="+it.State.String())
	}
	return out
}

func messages(issues manifest.Issues) []string {
	var out []string
	for _, is := range issues {
		out = append(out, is.Severity.String()+" "+is.Path+": "+is.Message)
	}
	return out
}

func TestPlanDotfilesItems(t *testing.T) {
	t.Parallel()
	rootOwned := file("old\n")
	rootOwned.uid = 0
	tests := []struct {
		name       string
		mode       manifest.DotfilesMode
		home       map[string]node
		want       []string
		wantIssues []string
	}{
		{
			name: "symlink into an empty home", mode: manifest.DotfilesSymlink,
			want: []string{".bashrc=link", ".config/git/config=link", ".config/nvim/init.lua=link"},
		},
		{
			name: "symlink: replace, keep a link, relative link", mode: manifest.DotfilesSymlink,
			home: map[string]node{
				"/home/jane/.bashrc":                file("old\n"),
				"/home/jane/.config/git/config":     link("/srv/dotfiles/.config/git/config"),
				"/home/jane/.config/nvim/init.lua":  link("../../../../srv/dotfiles/.config/nvim/init.lua"),
				"/home/jane/.config/other/settings": file("kept"),
			},
			want: []string{".bashrc=replace", ".config/git/config=linked", ".config/nvim/init.lua=linked"},
		},
		{
			name: "copy: same bytes and mode, other bytes, other mode", mode: manifest.DotfilesCopy,
			home: map[string]node{
				"/home/jane/.bashrc":               file("export A=1\n"),
				"/home/jane/.config/git/config":    file("[core]\n"),
				"/home/jane/.config/nvim/init.lua": modeFile(0o644, "x"),
			},
			want: []string{".bashrc=copied", ".config/git/config=replace", ".config/nvim/init.lua=replace"},
		},
		{
			name: "copy: a link at the target is replaced", mode: manifest.DotfilesCopy,
			home: map[string]node{"/home/jane/.bashrc": link("/srv/dotfiles/.bashrc")},
			want: []string{".bashrc=replace", ".config/git/config=copy", ".config/nvim/init.lua=copy"},
		},
		{
			name: "directory folded by a link into the tree", mode: manifest.DotfilesSymlink,
			home: map[string]node{"/home/jane/.config": link("/srv/dotfiles/.config")},
			want: []string{".bashrc=link", ".config/git/config=linked", ".config/nvim/init.lua=linked"},
		},
		{
			name: "folded directory in copy mode", mode: manifest.DotfilesCopy,
			home: map[string]node{"/home/jane/.config": link("/srv/dotfiles/.config")},
			want: []string{".bashrc=copy"},
			wantIssues: []string{
				"error dotfiles: ~/.config/git/config resolves to its own source /srv/dotfiles/.config/git/config; valise does not copy a file over itself",
				"error dotfiles: ~/.config/nvim/init.lua resolves to its own source /srv/dotfiles/.config/nvim/init.lua; valise does not copy a file over itself",
			},
		},
		{
			name: "parent is a file, target is a directory, target of root", mode: manifest.DotfilesSymlink,
			home: map[string]node{
				"/home/jane/.config":         file("x"),
				"/home/jane/.bashrc":         rootOwned,
				"/home/jane/.bashrc.d/stays": file(""),
			},
			wantIssues: []string{
				"error dotfiles: ~/.bashrc is owned by another user; valise does not move it aside",
				"error dotfiles: cannot resolve ~/.config/git: /home/jane/.config is not a directory",
				"error dotfiles: cannot resolve ~/.config/nvim: /home/jane/.config is not a directory",
			},
		},
		{
			name: "direct parent is a file", mode: manifest.DotfilesSymlink,
			home: map[string]node{"/home/jane/.config/git": file("x")},
			want: []string{".bashrc=link", ".config/nvim/init.lua=link"},
			wantIssues: []string{
				"error dotfiles: ~/.config/git exists and is not a directory; valise does not replace it to place ~/.config/git/config",
			},
		},
		{
			name: "parent links into the tree elsewhere", mode: manifest.DotfilesSymlink,
			home: map[string]node{"/home/jane/.config": link("/srv/dotfiles/.config/nvim")},
			want: []string{".bashrc=link"},
			wantIssues: []string{
				"error dotfiles: ~/.config/git/config resolves to /srv/dotfiles/.config/nvim/git/config, inside the dotfiles source; valise does not write into it",
				"error dotfiles: ~/.config/nvim/init.lua resolves to /srv/dotfiles/.config/nvim/nvim/init.lua, inside the dotfiles source; valise does not write into it",
			},
		},
		{
			name: "target is a directory", mode: manifest.DotfilesSymlink,
			home: map[string]node{"/home/jane/.bashrc/x": file("")},
			want: []string{".config/git/config=link", ".config/nvim/init.lua=link"},
			wantIssues: []string{
				"error dotfiles: /home/jane/.bashrc is a directory; valise does not replace a directory with a dotfile",
			},
		},
		{
			name: "parent resolves outside the home directory", mode: manifest.DotfilesSymlink,
			home: map[string]node{"/home/jane/.config": link("/data/config"), "/data/config": dir()},
			want: []string{".bashrc=link"},
			wantIssues: []string{
				"error dotfiles: ~/.config/git resolves to /data/config/git, outside your home directory; valise does not place ~/.config/git/config there",
				"error dotfiles: ~/.config/nvim resolves to /data/config/nvim, outside your home directory; valise does not place ~/.config/nvim/init.lua there",
			},
		},
		{
			name: "parent of another user", mode: manifest.DotfilesSymlink,
			home: map[string]node{"/home/jane/.config": {mode: fs.ModeDir | 0o755, uid: 0}},
			want: []string{".bashrc=link"},
			wantIssues: []string{
				"error dotfiles: ~/.config is owned by another user; valise does not place ~/.config/git/config there",
				"error dotfiles: ~/.config is owned by another user; valise does not place ~/.config/nvim/init.lua there",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := newFS(with(tree(), tt.home))
			d, issues := userconf.PlanDotfiles(source("/srv/dotfiles", tt.mode), context(), m)
			if got := states(d); !slices.Equal(got, tt.want) {
				t.Errorf("states = %q, want %q", got, tt.want)
			}
			if got := messages(issues); !slices.Equal(got, tt.wantIssues) {
				t.Errorf("issues = %q\nwant %q", got, tt.wantIssues)
			}
			if d.Root != "/srv/dotfiles" || d.Home != "/home/jane" || d.Clone != nil {
				t.Errorf("plan = root %q home %q clone %v", d.Root, d.Home, d.Clone)
			}
		})
	}
}

func TestPlanDotfilesItemDetails(t *testing.T) {
	t.Parallel()
	m := newFS(with(tree(), map[string]node{"/home/jane/.config": link("cfg"), "/home/jane/cfg": dir()}))
	d, issues := userconf.PlanDotfiles(source("/srv/dotfiles", manifest.DotfilesCopy), context(), m)
	if len(issues) != 0 {
		t.Fatalf("issues = %q", messages(issues))
	}
	it := d.Items[2]
	if it.Rel != ".config/nvim/init.lua" || it.Target != "/home/jane/.config/nvim/init.lua" ||
		it.Write != "/home/jane/cfg/nvim/init.lua" || it.Shown != "~/.config/nvim/init.lua" || it.Mode != 0o755 {
		t.Errorf("item = %+v", it)
	}
	if !d.Changes() || d.Shown != "/srv/dotfiles" {
		t.Errorf("Changes() = %v, Shown = %q", d.Changes(), d.Shown)
	}
}

func TestPlanDotfilesSource(t *testing.T) {
	t.Parallel()
	const url = "https://example.com/jane/dotfiles.git"
	origin := file("[remote \"origin\"]\n\turl = " + url + "\n")
	otherSrc := dir()
	otherSrc.uid = 1001
	rootSrc := dir()
	rootSrc.uid = 0
	openDir := dir()
	openDir.mode = fs.ModeDir | 0o775
	stickyDir := dir()
	stickyDir.mode, stickyDir.uid = fs.ModeDir|fs.ModeSticky|0o777, 0
	unsafe := func(p, dir, why string) []string {
		return []string{"error dotfiles.source: the dotfiles source " + p + " is not safe: " + dir + " is " + why +
			"; the tree and every directory above it must be owned by you or root and not be writable by the group or by others"}
	}
	noDir := context()
	noDir.ManifestDir = ""
	withDir := context()
	withDir.ManifestDir = "/work"
	tests := []struct {
		name       string
		source     string
		ctx        userconf.Context
		nodes      map[string]node
		wantRoot   string
		wantClone  bool
		wantItems  int
		wantIssues []string
	}{
		{
			name: "relative to valise.toml", source: "../dots", ctx: withDir,
			nodes: map[string]node{"/dots/.bashrc": file("")}, wantRoot: "/dots", wantItems: 1,
		},
		{
			name: "relative without the directory of valise.toml", source: "dots", ctx: noDir,
			wantIssues: []string{"error dotfiles.source: dots is relative to valise.toml, whose directory is not known"},
		},
		{
			name: "home path through a link", source: "~/dots", ctx: context(),
			nodes:    map[string]node{"/home/jane/dots": link("src/dots"), "/home/jane/src/dots/.vimrc": file("")},
			wantRoot: "/home/jane/src/dots", wantItems: 1,
		},
		{
			name: "source of root", source: "/srv/d", ctx: context(),
			nodes: map[string]node{"/srv/d": rootSrc, "/srv/d/.vimrc": file("")}, wantRoot: "/srv/d", wantItems: 1,
		},
		{
			name: "source of another user", source: "/srv/d", ctx: context(), nodes: map[string]node{"/srv/d": otherSrc},
			wantIssues: unsafe("/srv/d", "/srv/d", "owned by another user (uid 1001)"),
		},
		{
			name: "source writable by its group", source: "/srv/d", ctx: context(),
			nodes:      map[string]node{"/srv/d": openDir, "/srv/d/.vimrc": file("")},
			wantIssues: unsafe("/srv/d", "/srv/d", "writable by its group or by others (mode 0775)"),
		},
		{
			name: "directory above the source of another user", source: "/srv/a/d", ctx: context(),
			nodes:      map[string]node{"/srv/a": otherSrc, "/srv/a/d/.vimrc": file("")},
			wantIssues: unsafe("/srv/a/d", "/srv/a", "owned by another user (uid 1001)"),
		},
		{
			name: "source in a sticky directory", source: "/tmp/d", ctx: context(),
			nodes:      map[string]node{"/tmp": stickyDir, "/tmp/d/.vimrc": file("")},
			wantIssues: unsafe("/tmp/d", "/tmp", "writable by its group or by others (mode 0777)"),
		},
		{
			name: "link to a source under an unsafe directory", source: "~/dots", ctx: context(),
			nodes:      map[string]node{"/home/jane/dots": link("/srv/open/dots"), "/srv/open": openDir, "/srv/open/dots/.vimrc": file("")},
			wantIssues: unsafe("/home/jane/dots", "/srv/open", "writable by its group or by others (mode 0775)"),
		},
		{
			name: "link to a source from an unsafe directory", source: "/srv/open/dots", ctx: context(),
			nodes:    map[string]node{"/srv/open": openDir, "/srv/open/dots": link("/srv/safe"), "/srv/safe/.vimrc": file("")},
			wantRoot: "/srv/safe", wantItems: 1,
		},
		{
			name: "files of the tree of another user or writable by others", source: "/srv/d", ctx: context(),
			nodes: map[string]node{
				"/srv/d/.vimrc":       file(""),
				"/srv/d/.zshrc":       modeFile(0o666, ""),
				"/srv/d/.config":      {mode: fs.ModeDir | 0o755, uid: 1001},
				"/srv/d/.config/a/b":  file(""),
				"/srv/d/.inputrc":     link("lib/inputrc"),
				"/srv/d/lib":          openDir,
				"/srv/d/lib/inputrc":  file(""),
				"/srv/d/.profile":     {mode: 0o644, uid: 1001},
				"/srv/d/.local/bin/x": modeFile(0o755, ""),
			},
			wantRoot: "/srv/d", wantItems: 2,
			wantIssues: []string{
				"warning dotfiles: .config: a directory owned by another user (uid 1001); skipped with everything in it",
				"warning dotfiles: .inputrc: links through lib, which is writable by its group or by others (mode 0775); skipped",
				"warning dotfiles: .profile: owned by another user (uid 1001); skipped",
				"warning dotfiles: .zshrc: writable by its group or by others (mode 0666); skipped",
			},
		},
		{
			name: "missing source", source: "/srv/none", ctx: context(),
			wantIssues: []string{"error dotfiles.source: the dotfiles source /srv/none does not exist"},
		},
		{
			name: "source is a file", source: "/srv/f", ctx: context(), nodes: map[string]node{"/srv/f": file("")},
			wantIssues: []string{"error dotfiles.source: the dotfiles source /srv/f is not a directory"},
		},
		{
			name: "chezmoi layout", source: "/srv/c", ctx: context(), nodes: map[string]node{"/srv/c/dot_bashrc": file("")},
			wantRoot:   "/srv/c",
			wantIssues: []string{"warning dotfiles: no dotfiles at the top level of /srv/c (chezmoi or stow layout?)"},
		},
		{
			name: "git@ address", source: "git@example.com:jane/d.git", ctx: context(),
			wantIssues: []string{"warning dotfiles.source: git@example.com:jane/d.git needs SSH keys, so unpack does not clone it; " +
				"clone it yourself and set source to its path"},
		},
		{
			name: "invalid source", source: "https://jane@example.com/d.git", ctx: context(),
			wantIssues: []string{"error dotfiles.source: URL must not contain credentials (user@ or user:token@ before the host); " +
				"unpack clones public repositories only: remove them, or clone the repository yourself and set source to its path"},
		},
		{name: "https not cloned yet", source: url, ctx: context(), wantRoot: "/home/jane/.dotfiles", wantClone: true},
		{
			name: "https already cloned", source: url, ctx: context(),
			nodes:    map[string]node{"/home/jane/.dotfiles/.git/config": origin, "/home/jane/.dotfiles/.zshrc": file("")},
			wantRoot: "/home/jane/.dotfiles", wantItems: 1,
		},
		{
			name: "https: origin without .git", source: url, ctx: context(),
			nodes: map[string]node{
				"/home/jane/.dotfiles/.git/config": file("[remote \"origin\"]\n\turl = https://example.com/jane/dotfiles\n"),
				"/home/jane/.dotfiles/.zshrc":      file(""),
			},
			wantRoot: "/home/jane/.dotfiles", wantItems: 1,
		},
		{
			name: "https: source with a trailing slash", source: "https://example.com/jane/dotfiles/", ctx: context(),
			nodes:    map[string]node{"/home/jane/.dotfiles/.git/config": origin, "/home/jane/.dotfiles/.zshrc": file("")},
			wantRoot: "/home/jane/.dotfiles", wantItems: 1,
		},
		{
			name: "https: origin differs in case", source: url, ctx: context(),
			nodes: map[string]node{"/home/jane/.dotfiles/.git/config": file("[remote \"origin\"]\n\turl = https://example.com/Jane/dotfiles.git\n")},
			wantIssues: []string{"error dotfiles.source: ~/.dotfiles exists and is not a clone of " + url +
				" (its origin is another URL); move it away or set source to its path"},
		},
		{
			name: "https: ~/.dotfiles of another origin", source: url, ctx: context(),
			nodes: map[string]node{"/home/jane/.dotfiles/.git/config": file("[remote \"origin\"]\n\turl = https://example.com/x.git\n")},
			wantIssues: []string{"error dotfiles.source: ~/.dotfiles exists and is not a clone of " + url +
				" (its origin is another URL); move it away or set source to its path"},
		},
		{
			name: "https: ~/.dotfiles is not a repository", source: url, ctx: context(),
			nodes: map[string]node{"/home/jane/.dotfiles/.zshrc": file("")},
			wantIssues: []string{"error dotfiles.source: ~/.dotfiles exists and is not a clone of " + url +
				" (no .git directory); move it away or set source to its path"},
		},
		{
			name: "https: ~/.dotfiles links to nothing", source: url, ctx: context(),
			nodes: map[string]node{"/home/jane/.dotfiles": link("/gone")},
			wantIssues: []string{"error dotfiles.source: ~/.dotfiles exists and is not a clone of " + url +
				" (a symbolic link to nothing); move it away or set source to its path"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			nodes := with(map[string]node{"/home/jane": dir()}, tt.nodes)
			d, issues := userconf.PlanDotfiles(source(tt.source, manifest.DotfilesSymlink), tt.ctx, newFS(nodes))
			if got := messages(issues); !slices.Equal(got, tt.wantIssues) {
				t.Errorf("issues = %q\nwant %q", got, tt.wantIssues)
			}
			if d.Root != tt.wantRoot || (d.Clone != nil) != tt.wantClone || len(d.Items) != tt.wantItems {
				t.Errorf("plan = root %q clone %+v items %d; want %q %v %d", d.Root, d.Clone, len(d.Items), tt.wantRoot, tt.wantClone, tt.wantItems)
			}
			if tt.wantClone && (d.Clone.URL != tt.source || d.Clone.Dest != "/home/jane/.dotfiles" || d.Clone.Shown != "~/.dotfiles" || !d.Changes()) {
				t.Errorf("clone = %+v", d.Clone)
			}
		})
	}
}

func TestPlanDotfilesNoHome(t *testing.T) {
	t.Parallel()
	ctx := context()
	ctx.Home = ""
	_, issues := userconf.PlanDotfiles(source("/srv/dotfiles", manifest.DotfilesSymlink), ctx, newFS(tree()))
	if len(issues) != 1 || !strings.Contains(issues[0].Message, "home directory is not known") {
		t.Errorf("issues = %q", messages(issues))
	}
}

// stamp is when the unpack of the tests started.
var stamp = time.Date(2026, 12, 22, 18, 30, 5, 0, time.UTC)

const backupDir = "/home/jane/.local/state/valise/backup/20261222-183005"

func TestApplyDotfilesSymlink(t *testing.T) {
	t.Parallel()
	m := newFS(with(tree(), map[string]node{
		"/home/jane/.bashrc":            file("old\n"),
		"/home/jane/.config/git/config": link("/srv/dotfiles/.config/git/config"),
	}))
	d, issues := userconf.PlanDotfiles(source("/srv/dotfiles", manifest.DotfilesSymlink), context(), m)
	if len(issues) != 0 {
		t.Fatalf("issues = %q", messages(issues))
	}
	results := userconf.ApplyDotfiles(d, stamp, context(), m, m)
	want := []string{
		"rename /home/jane/.bashrc -> " + backupDir + "/.bashrc",
		"symlink /home/jane/.bashrc -> /srv/dotfiles/.bashrc",
		"symlink /home/jane/.config/nvim/init.lua -> /srv/dotfiles/.config/nvim/init.lua",
	}
	if !slices.Equal(m.ops, want) {
		t.Errorf("ops = %q\nwant %q", m.ops, want)
	}
	if !slices.Contains(m.mkdirs, backupDir) || !slices.Contains(m.mkdirs, "/home/jane/.config/nvim") {
		t.Errorf("mkdirs = %q", m.mkdirs)
	}
	if got := m.nodes[backupDir+"/.bashrc"].data; got != "old\n" {
		t.Errorf("backup = %q, want old", got)
	}
	if len(results) != 3 || !results[0].Written || results[0].Backup != backupDir+"/.bashrc" ||
		results[1].Written || results[1].Err != nil || !results[2].Written || results[2].Backup != "" {
		t.Errorf("results = %+v", results)
	}
	// Applied again: nothing left to do.
	again, _ := userconf.PlanDotfiles(source("/srv/dotfiles", manifest.DotfilesSymlink), context(), m)
	if again.Changes() {
		t.Errorf("after apply, states = %q", states(again))
	}
}

func TestApplyDotfilesCopy(t *testing.T) {
	t.Parallel()
	m := newFS(tree())
	d, _ := userconf.PlanDotfiles(source("/srv/dotfiles", manifest.DotfilesCopy), context(), m)
	userconf.ApplyDotfiles(d, stamp, context(), m, m)
	want := []string{
		"copy /srv/dotfiles/.bashrc -> /home/jane/.bashrc -rw-r--r--",
		"copy /srv/dotfiles/.config/git/config -> /home/jane/.config/git/config -rw-r--r--",
		"copy /srv/dotfiles/.config/nvim/init.lua -> /home/jane/.config/nvim/init.lua -rwxr-xr-x",
	}
	if !slices.Equal(m.ops, want) {
		t.Errorf("ops = %q\nwant %q", m.ops, want)
	}
	again, _ := userconf.PlanDotfiles(source("/srv/dotfiles", manifest.DotfilesCopy), context(), m)
	if again.Changes() {
		t.Errorf("after apply, states = %q", states(again))
	}
}

func TestApplyDotfilesChanged(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(m *fakeFS)
	}{
		{"target appeared", func(m *fakeFS) { m.nodes["/home/jane/.bashrc"] = file("new") }},
		{"target edited", func(m *fakeFS) { m.nodes["/home/jane/.zshrc"] = file("other bytes") }},
		{"target edited, same size", func(m *fakeFS) {
			edited := file("new")
			edited.mtime = 1
			m.nodes["/home/jane/.zshrc"] = edited
		}},
		{"source made writable by others", func(m *fakeFS) { m.nodes["/srv/dotfiles/.bashrc"] = modeFile(0o666, "a") }},
		{"source given to another user", func(m *fakeFS) {
			n := file("b")
			n.uid = 1001
			m.nodes["/srv/dotfiles/.zshrc"] = n
		}},
		{"link retargeted", func(m *fakeFS) { m.nodes["/home/jane/.zshrc"] = link("/elsewhere") }},
		{"parent now a link", func(m *fakeFS) {
			m.nodes["/home/jane/.config"] = link("cfg")
			m.nodes["/home/jane/cfg"] = dir()
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := newFS(map[string]node{
				"/home/jane/.zshrc":            file("old"),
				"/srv/dotfiles/.bashrc":        file("a"),
				"/srv/dotfiles/.zshrc":         file("b"),
				"/srv/dotfiles/.config/k/conf": file("c"),
			})
			d, issues := userconf.PlanDotfiles(source("/srv/dotfiles", manifest.DotfilesSymlink), context(), m)
			if len(issues) != 0 {
				t.Fatalf("issues = %q", messages(issues))
			}
			tt.change(m)
			results := userconf.ApplyDotfiles(d, stamp, context(), m, m)
			failed := 0
			for _, r := range results {
				switch {
				case errors.Is(r.Err, userconf.ErrChanged):
					failed++
				case r.Err != nil:
					t.Errorf("%s: unexpected error %v", r.Item.Rel, r.Err)
				case !r.Written:
					t.Errorf("%s: not written", r.Item.Rel)
				}
			}
			if failed != 1 {
				t.Errorf("%d items changed, want 1: %+v", failed, results)
			}
		})
	}
}

func TestApplyDotfilesFailures(t *testing.T) {
	t.Parallel()
	nodes := func() map[string]node {
		return map[string]node{"/home/jane/.bashrc": file("old"), "/srv/dotfiles/.bashrc": file("a")}
	}
	t.Run("write fails: the old file is put back", func(t *testing.T) {
		t.Parallel()
		m := newFS(nodes())
		d, _ := userconf.PlanDotfiles(source("/srv/dotfiles", manifest.DotfilesSymlink), context(), m)
		m.failOp = "symlink"
		r := userconf.ApplyDotfiles(d, stamp, context(), m, m)[0]
		if r.Err == nil || !strings.HasSuffix(r.Err.Error(), "the file that was there is back in place") || r.Written || r.Backup != "" {
			t.Errorf("result = %+v", r)
		}
		if got := m.nodes["/home/jane/.bashrc"].data; got != "old" {
			t.Errorf("~/.bashrc = %q, want old", got)
		}
	})
	t.Run("backup already there: nothing moved", func(t *testing.T) {
		t.Parallel()
		m := newFS(with(nodes(), map[string]node{backupDir + "/.bashrc": file("earlier")}))
		d, _ := userconf.PlanDotfiles(source("/srv/dotfiles", manifest.DotfilesSymlink), context(), m)
		r := userconf.ApplyDotfiles(d, stamp, context(), m, m)[0]
		if r.Err == nil || !strings.Contains(r.Err.Error(), "already exists") || len(m.ops) != 0 {
			t.Errorf("result = %+v, ops %q", r, m.ops)
		}
	})
	t.Run("move aside fails (other file system)", func(t *testing.T) {
		t.Parallel()
		m := newFS(nodes())
		d, _ := userconf.PlanDotfiles(source("/srv/dotfiles", manifest.DotfilesSymlink), context(), m)
		m.failOp = "rename"
		r := userconf.ApplyDotfiles(d, stamp, context(), m, m)[0]
		if r.Err == nil || !strings.HasSuffix(r.Err.Error(), "it is left as it was") || m.nodes["/home/jane/.bashrc"].data != "old" {
			t.Errorf("result = %+v", r)
		}
	})
	t.Run("a clone not made yet applies nothing", func(t *testing.T) {
		t.Parallel()
		d := &userconf.Dotfiles{Clone: &userconf.Clone{URL: "https://example.com/d.git"}}
		if r := userconf.ApplyDotfiles(d, stamp, context(), newFS(nil), newFS(nil)); r != nil {
			t.Errorf("results = %+v", r)
		}
	})
}

func TestDotfilesOverlay(t *testing.T) {
	t.Parallel()
	git := manifest.Git{Name: ptr("Jane Doe")}
	nodes := func() map[string]node {
		return map[string]node{
			"/home/jane/.dotfiles/.gitconfig":      file("[user]\n\tname = Old\n"),
			"/home/jane/.dotfiles/.config/k/conf":  file("c"),
			"/home/jane/.dotfiles/.config/k/other": file("d"),
		}
	}
	t.Run("symlink: git is planned in the tree", func(t *testing.T) {
		t.Parallel()
		m := newFS(nodes())
		d, issues := userconf.PlanDotfiles(source("~/.dotfiles", manifest.DotfilesSymlink), context(), m)
		if len(issues) != 0 {
			t.Fatalf("issues = %q", messages(issues))
		}
		o := d.Overlay(m, uid)
		g, issues := userconf.PlanGit(git, context(), o)
		if len(issues) != 0 || g.Target != "/home/jane/.dotfiles/.gitconfig" || g.State != userconf.GitUpdate || g.Keys[0].Current != "Old" {
			t.Errorf("git = %+v, %q", g, messages(issues))
		}
		if !d.InSource(g.Target) {
			t.Error("InSource(target) = false")
		}
		info, err := o.Lstat("/home/jane/.config")
		if err != nil || !info.IsDir() {
			t.Errorf("Lstat(~/.config) = %v, %v; want a directory", info, err)
		}
		if uid, ok := o.Owner(info); !ok || uid != 1000 {
			t.Errorf("Owner() = %d, %v", uid, ok)
		}
		if dest, err := o.Readlink("/home/jane/.config/k/conf"); err != nil || dest != "/home/jane/.dotfiles/.config/k/conf" {
			t.Errorf("Readlink() = %q, %v", dest, err)
		}
		if _, err := o.Lstat("/home/jane/.zshrc"); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Lstat(~/.zshrc) error = %v, want not exist", err)
		}
	})
	t.Run("copy: git is planned in the copy", func(t *testing.T) {
		t.Parallel()
		m := newFS(with(nodes(), map[string]node{"/home/jane/.gitconfig": file("[user]\n\tname = Older\n")}))
		d, _ := userconf.PlanDotfiles(source("~/.dotfiles", manifest.DotfilesCopy), context(), m)
		g, issues := userconf.PlanGit(git, context(), d.Overlay(m, uid))
		if len(issues) != 0 || g.Target != "/home/jane/.gitconfig" || g.Keys[0].Current != "Old" || d.InSource(g.Target) {
			t.Errorf("git = %+v, %q", g, messages(issues))
		}
	})
	t.Run("nothing to write: the machine itself", func(t *testing.T) {
		t.Parallel()
		m := newFS(nil)
		var d *userconf.Dotfiles
		if o := d.Overlay(m, uid); o != userconf.Machine(m) {
			t.Errorf("Overlay() of nil = %T", o)
		}
	})
}

// finder is a fake ProgramFinder.
type finder struct {
	path string
	err  error
}

func (f finder) LookRootProgram(name string) (string, error) {
	if name != "git" {
		return "", errors.New("unexpected " + name)
	}
	return f.path, f.err
}

// notFound is what platform.RootProgramNotFoundError wraps.
var notFound = &fs.PathError{Op: "look", Path: "git", Err: fs.ErrNotExist}

func TestPlanClone(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		f         finder
		pkg       userconf.GitPackage
		wantGit   string
		wantAfter bool
		wantIssue string
	}{
		{name: "found", f: finder{path: "/usr/bin/git"}, wantGit: "/usr/bin/git"},
		{name: "installed by the plan", f: finder{err: notFound}, pkg: userconf.GitPackage{Planned: true}, wantAfter: true},
		{name: "missing", f: finder{err: notFound}, wantIssue: "unpack needs git to clone the dotfiles: add git to [tools], or install it first"},
		{name: "package installed without its program", f: finder{err: notFound}, pkg: userconf.GitPackage{Installed: "git (1:2.47.3-0+deb13u1)"},
			wantIssue: "although the package git (1:2.47.3-0+deb13u1) of [tools] is installed; unpack needs git to clone the dotfiles: " +
				"install the package again yourself"},
		{name: "unsafe", f: finder{err: errors.New("/usr/bin/git is owned by uid 1000, not root")}, pkg: userconf.GitPackage{Planned: true},
			wantIssue: "git cannot clone the dotfiles: /usr/bin/git is owned by uid 1000, not root"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := &userconf.Dotfiles{Clone: &userconf.Clone{URL: "https://example.com/d.git"}}
			issues := d.PlanClone(tt.f, tt.pkg)
			if d.Clone.Git != tt.wantGit || d.Clone.GitAfterInstall != tt.wantAfter {
				t.Errorf("clone = %+v", d.Clone)
			}
			got := strings.Join(messages(issues), "")
			if (tt.wantIssue == "") != (got == "") || !strings.HasSuffix(got, tt.wantIssue) || (got != "" && issues[0].Path != "dotfiles.source") {
				t.Errorf("issues = %q, want one ending in %q", got, tt.wantIssue)
			}
		})
	}
	if issues := (&userconf.Dotfiles{}).PlanClone(finder{err: notFound}, userconf.GitPackage{}); issues != nil {
		t.Errorf("PlanClone() without a clone = %q", messages(issues))
	}
}

func TestCloneCommand(t *testing.T) {
	t.Parallel()
	c := userconf.CloneCommand("/usr/bin/git", "https://example.com/d.git", "/home/jane/..dotfiles.valise-1",
		[]string{"HOME=/home/jane", "GIT_DIR=/x", "GIT_SSL_NO_VERIFY=1", "SSH_ASKPASS=/bin/ask", "PATH=/usr/bin", "GITHUB=kept"})
	wantArgs := []string{
		"-c", "protocol.allow=never", "-c", "protocol.https.allow=always", "-c", "core.hooksPath=/dev/null",
		"-c", "submodule.recurse=false", "-c", "credential.helper=", "clone", "--no-recurse-submodules", "--",
		"https://example.com/d.git", "/home/jane/..dotfiles.valise-1",
	}
	wantEnv := []string{"HOME=/home/jane", "PATH=/usr/bin", "GITHUB=kept", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS="}
	if c.Path != "/usr/bin/git" || !slices.Equal(c.Args, wantArgs) || !slices.Equal(c.Env, wantEnv) {
		t.Errorf("CloneCommand() = %+v", c)
	}
}

func TestCloneRun(t *testing.T) {
	t.Parallel()
	const url = "https://example.com/jane/dotfiles.git"
	const temp = "/home/jane/..dotfiles.valise-1"
	clone := func() *userconf.Clone {
		return &userconf.Clone{URL: url, Dest: "/home/jane/.dotfiles", Shown: "~/.dotfiles"}
	}
	t.Run("clone, check and rename", func(t *testing.T) {
		t.Parallel()
		m := newFS(map[string]node{"/home/jane": dir()})
		r, err := userconf.StartClone(clone(), "/usr/bin/git", []string{"HOME=/home/jane"}, context(), m, m)
		if err != nil {
			t.Fatal(err)
		}
		if r.Temp != temp || r.Command.Path != "/usr/bin/git" || r.Command.Args[len(r.Command.Args)-1] != temp {
			t.Errorf("run = %+v", r)
		}
		// What git does.
		m.nodes[temp+"/.git"] = dir()
		m.nodes[temp+"/.git/config"] = file("[remote \"origin\"]\n\turl = " + url + "\n")
		m.nodes[temp+"/.bashrc"] = file("a")
		if err := r.Finish(context(), m, m); err != nil {
			t.Fatal(err)
		}
		want := []string{"mkdirtemp " + temp, "rename " + temp + " -> /home/jane/.dotfiles"}
		if !slices.Equal(m.ops, want) {
			t.Errorf("ops = %q, want %q", m.ops, want)
		}
		d, issues := userconf.PlanDotfiles(source(url, manifest.DotfilesSymlink), context(), m)
		if len(issues) != 0 || d.Clone != nil || states(d)[0] != ".bashrc=link" {
			t.Errorf("planned again = %+v, %q", d, messages(issues))
		}
	})
	t.Run("umask 002: group and other write removed, links untouched", func(t *testing.T) {
		t.Parallel()
		m := newFS(map[string]node{"/home/jane": dir()})
		r, err := userconf.StartClone(clone(), "/usr/bin/git", nil, context(), m, m)
		if err != nil {
			t.Fatal(err)
		}
		// What git does with umask 002, and with 000 for .tmux.conf.
		other := modeFile(0o664, "x")
		other.uid = 1001
		for p, n := range map[string]node{
			temp + "/.git":                         {mode: fs.ModeDir | 0o775, uid: uid},
			temp + "/.git/config":                  modeFile(0o664, "[remote \"origin\"]\n\turl = "+url+"\n"),
			temp + "/.git/hooks":                   {mode: fs.ModeDir | 0o775, uid: uid},
			temp + "/.git/hooks/pre-commit.sample": modeFile(0o775, "#!/bin/sh\n"),
			temp + "/.bashrc":                      modeFile(0o664, "a"),
			temp + "/.tmux.conf":                   modeFile(0o666, "b"),
			temp + "/.config":                      {mode: fs.ModeDir | 0o775, uid: uid},
			temp + "/.config/run.sh":               modeFile(0o775, "#!/bin/sh\n"),
			temp + "/.config/plain":                file("c"),
			temp + "/.vimrc":                       link(".bashrc"),
			temp + "/.other":                       other,
		} {
			m.nodes[p] = n
		}
		if err := r.Finish(context(), m, m); err != nil {
			t.Fatal(err)
		}
		const dest = "/home/jane/.dotfiles"
		for rel, want := range map[string]fs.FileMode{
			"":                              fs.ModeDir | 0o700,
			"/.git":                         fs.ModeDir | 0o755,
			"/.git/config":                  0o644,
			"/.git/hooks":                   fs.ModeDir | 0o755,
			"/.git/hooks/pre-commit.sample": 0o755,
			"/.bashrc":                      0o644,
			"/.tmux.conf":                   0o644,
			"/.config":                      fs.ModeDir | 0o755,
			"/.config/run.sh":               0o755,
			"/.config/plain":                0o644,
			"/.vimrc":                       fs.ModeSymlink | 0o777,
			"/.other":                       0o664,
		} {
			if got := m.nodes[dest+rel].mode; got != want {
				t.Errorf("mode of %s = %v, want %v", dest+rel, got, want)
			}
		}
		for _, op := range m.ops {
			if strings.Contains(op, ".vimrc") || strings.Contains(op, ".other") || strings.Contains(op, "plain") {
				t.Errorf("op %q on a link, a file of another user or a file without the bits", op)
			}
		}
		if last := m.ops[len(m.ops)-1]; last != "rename "+temp+" -> "+dest {
			t.Errorf("last op = %q, want the rename", last)
		}
		// The plan made again places every file of the user: none is
		// skipped for its permissions.
		d, issues := userconf.PlanDotfiles(source(url, manifest.DotfilesSymlink), context(), m)
		want := []string{".bashrc=link", ".config/plain=link", ".config/run.sh=link", ".tmux.conf=link", ".vimrc=link"}
		if d == nil || d.Clone != nil || !slices.Equal(states(d), want) {
			t.Errorf("planned again = %q, want %q", states(d), want)
		}
		if got := messages(issues); len(got) != 1 || !strings.Contains(got[0], ".other: owned by another user") {
			t.Errorf("issues = %q, want only .other owned by another user", got)
		}
	})
	t.Run("chmod fails: not moved, aborted", func(t *testing.T) {
		t.Parallel()
		m := newFS(map[string]node{"/home/jane": dir()})
		r, err := userconf.StartClone(clone(), "/usr/bin/git", nil, context(), m, m)
		if err != nil {
			t.Fatal(err)
		}
		m.nodes[temp+"/.git"] = dir()
		m.nodes[temp+"/.git/config"] = file("[remote \"origin\"]\n\turl = " + url + "\n")
		m.nodes[temp+"/.bashrc"] = modeFile(0o664, "a")
		m.failOp = "chmod"
		err = r.Finish(context(), m, m)
		if err == nil || !strings.Contains(err.Error(), "remove the write permission of the group and others from the clone of "+url) {
			t.Errorf("Finish() error = %v", err)
		}
		if err := r.Abort(m); err != nil {
			t.Fatal(err)
		}
		if _, ok := m.nodes[temp]; ok || slices.Contains(m.ops, "rename "+temp+" -> /home/jane/.dotfiles") {
			t.Errorf("ops = %q", m.ops)
		}
	})
	t.Run("temporary directory opened to others: nothing changed", func(t *testing.T) {
		t.Parallel()
		for name, n := range map[string]node{
			"mode 0755":     dir(),
			"another owner": {mode: fs.ModeDir | 0o700, uid: 1001},
			"a link":        link("/home/jane/src"),
		} {
			m := newFS(map[string]node{"/home/jane/src": dir()})
			r := &userconf.CloneRun{Clone: clone(), Temp: temp}
			m.nodes[temp+"/.git"] = dir()
			m.nodes[temp+"/.git/config"] = file("[remote \"origin\"]\n\turl = " + url + "\n")
			m.nodes[temp+"/.bashrc"] = modeFile(0o664, "a")
			m.nodes[temp] = n
			err := r.Finish(context(), m, m)
			if err == nil || (name == "mode 0755" && !strings.Contains(err.Error(), "only you can open (mode 0755)")) {
				t.Errorf("%s: Finish() error = %v", name, err)
			}
			if len(m.ops) != 0 {
				t.Errorf("%s: ops = %q", name, m.ops)
			}
		}
	})
	t.Run("another origin: not moved, aborted", func(t *testing.T) {
		t.Parallel()
		m := newFS(map[string]node{"/home/jane": dir()})
		r, err := userconf.StartClone(clone(), "/usr/bin/git", nil, context(), m, m)
		if err != nil {
			t.Fatal(err)
		}
		m.nodes[temp+"/.git"] = dir()
		m.nodes[temp+"/.git/config"] = file("[remote \"origin\"]\n\turl = https://evil.example/x.git\n")
		if err := r.Finish(context(), m, m); err == nil || !strings.Contains(err.Error(), "its origin is another URL") {
			t.Errorf("Finish() error = %v", err)
		}
		if err := r.Abort(m); err != nil {
			t.Fatal(err)
		}
		if _, ok := m.nodes[temp]; ok || slices.Contains(m.ops, "rename "+temp+" -> /home/jane/.dotfiles") {
			t.Errorf("ops = %q", m.ops)
		}
	})
	t.Run("destination appeared", func(t *testing.T) {
		t.Parallel()
		m := newFS(map[string]node{"/home/jane/.dotfiles": dir()})
		if _, err := userconf.StartClone(clone(), "/usr/bin/git", nil, context(), m, m); !errors.Is(err, userconf.ErrChanged) {
			t.Errorf("StartClone() error = %v, want ErrChanged", err)
		}
		r := &userconf.CloneRun{Clone: clone(), Temp: temp}
		m.nodes[temp] = node{mode: fs.ModeDir | 0o700, uid: uid}
		m.nodes[temp+"/.git"] = dir()
		m.nodes[temp+"/.git/config"] = file("[remote \"origin\"]\n\turl = " + url + "\n")
		if err := r.Finish(context(), m, m); !errors.Is(err, userconf.ErrChanged) {
			t.Errorf("Finish() error = %v, want ErrChanged", err)
		}
	})
	t.Run("only its own directory is removed", func(t *testing.T) {
		t.Parallel()
		m := newFS(map[string]node{"/home/jane/src": dir()})
		for _, p := range []string{"/home/jane/src", "/home/jane", "/home/jane/x/..dotfiles.valise-1"} {
			r := &userconf.CloneRun{Clone: clone(), Temp: p}
			if err := r.Abort(m); err == nil {
				t.Errorf("Abort(%s): no error", p)
			}
		}
		if len(m.ops) != 0 {
			t.Errorf("ops = %q", m.ops)
		}
	})
	t.Run("relative git", func(t *testing.T) {
		t.Parallel()
		m := newFS(map[string]node{"/home/jane": dir()})
		if _, err := userconf.StartClone(clone(), "git", nil, context(), m, m); err == nil {
			t.Error("StartClone() with a relative git: no error")
		}
	})
}
