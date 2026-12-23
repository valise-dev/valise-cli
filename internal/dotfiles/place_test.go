package dotfiles_test

import (
	"errors"
	"io/fs"
	"slices"
	"testing"
	"time"

	"github.com/valise-dev/valise-cli/internal/dotfiles"
	"github.com/valise-dev/valise-cli/internal/manifest"
)

const home = "/home/jane"

func TestMap(t *testing.T) {
	t.Parallel()
	entries := []dotfiles.Entry{entry(".bashrc", ".bashrc", 0o644), entry(".config/git/config", ".config/git/config", 0o600)}
	got, err := dotfiles.Map(entries, root, home)
	want := []dotfiles.Item{
		{Entry: entries[0], Target: home + "/.bashrc"},
		{Entry: entries[1], Target: home + "/.config/git/config"},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Map() = %+v, %v; want %+v", got, err, want)
	}
	if got, err := dotfiles.Map(nil, root, home); err != nil || len(got) != 0 {
		t.Errorf("Map(nil) = %+v, %v; want no item", got, err)
	}
}

func TestMapErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		root, home string
		rel        string
	}{
		{"source is the home directory", home, home, ".bashrc"},
		{"source above the home directory", "/home", home, ".bashrc"},
		{"source is the root", "/", home, ".bashrc"},
		{"target inside the source", root, home, ".dotfiles/.bashrc"},
		{"target is the source", home + "/.config/dotfiles", home, ".config/dotfiles"},
		{"source below a target", home + "/.vim/dotfiles", home, ".vim"},
		{"relative home", root, "home/jane", ".bashrc"},
		{"unclean root", root + "/", home, ".bashrc"},
		{"rel goes up", root, home, "../etc/passwd"},
		{"absolute rel", root, home, "/etc/passwd"},
		{"dot rel", root, home, "."},
		{"empty rel", root, home, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := dotfiles.Entry{Rel: tt.rel, Path: tt.root + "/" + tt.rel, File: tt.root + "/" + tt.rel, Mode: 0o644}
			if got, err := dotfiles.Map([]dotfiles.Entry{e}, tt.root, tt.home); err == nil {
				t.Errorf("Map() = %+v, nil; want an error", got)
			}
		})
	}
}

func TestDecide(t *testing.T) {
	t.Parallel()
	it := dotfiles.Item{Entry: entry(".bashrc", ".bashrc", 0o644), Target: home + "/.bashrc"}
	writable := dotfiles.Item{Entry: entry(".bashrc", ".bashrc", 0o666), Target: home + "/.bashrc"}
	suid := dotfiles.Item{Entry: entry(".local/bin/x", ".local/bin/x", fs.ModeSetuid|fs.ModeSticky|0o755), Target: home + "/.local/bin/x"}
	info := func(m fs.FileMode) fs.FileInfo { return fakeInfo{name: "t", node: node{mode: m}} }
	link := info(fs.ModeSymlink | 0o777)
	symlinkMode, copyMode := manifest.DotfilesSymlink, manifest.DotfilesCopy
	tests := []struct {
		name    string
		mode    manifest.DotfilesMode
		it      dotfiles.Item
		cur     dotfiles.Target
		want    dotfiles.State
		wantErr error
	}{
		{"link: nothing there", symlinkMode, it, dotfiles.Target{}, dotfiles.DotLink, nil},
		{"link: already linked", symlinkMode, it, dotfiles.Target{Info: link, Link: root + "/.bashrc"}, dotfiles.DotLinkOK, nil},
		{"link: unclean absolute link", symlinkMode, it, dotfiles.Target{Info: link, Link: "/home/jane//.dotfiles/./.bashrc"}, dotfiles.DotLinkOK, nil},
		{"link: relative link (stow)", symlinkMode, it, dotfiles.Target{Info: link, Link: ".dotfiles/.bashrc"}, dotfiles.DotLinkOK, nil},
		{"link: link elsewhere", symlinkMode, it, dotfiles.Target{Info: link, Link: "/etc/skel/.bashrc"}, dotfiles.DotReplace, nil},
		{"link: link to the resolved file", symlinkMode,
			dotfiles.Item{Entry: entry(".vimrc", "vim/vimrc", 0o644), Target: home + "/.vimrc"},
			dotfiles.Target{Info: link, Link: root + "/vim/vimrc"}, dotfiles.DotReplace, nil},
		{"link: empty link", symlinkMode, it, dotfiles.Target{Info: link}, dotfiles.DotReplace, nil},
		{"link: regular file", symlinkMode, it, dotfiles.Target{Info: info(0o644), SameContent: true}, dotfiles.DotReplace, nil},
		{"link: directory", symlinkMode, it, dotfiles.Target{Info: info(fs.ModeDir | 0o755)}, 0, dotfiles.ErrTargetDirectory},
		{"link: fifo", symlinkMode, it, dotfiles.Target{Info: info(fs.ModeNamedPipe | 0o644)}, 0, dotfiles.ErrTargetSpecial},
		{"copy: nothing there", copyMode, it, dotfiles.Target{}, dotfiles.DotCopy, nil},
		{"copy: same content and mode", copyMode, it, dotfiles.Target{Info: info(0o644), SameContent: true}, dotfiles.DotCopyOK, nil},
		{"copy: same content, other mode", copyMode, it, dotfiles.Target{Info: info(0o600), SameContent: true}, dotfiles.DotReplace, nil},
		{"copy: other content", copyMode, it, dotfiles.Target{Info: info(0o644)}, dotfiles.DotReplace, nil},
		{"copy: setuid dropped", copyMode, suid, dotfiles.Target{Info: info(0o755), SameContent: true}, dotfiles.DotCopyOK, nil},
		{"copy: group and other write dropped", copyMode, writable, dotfiles.Target{Info: info(0o644), SameContent: true}, dotfiles.DotCopyOK, nil},
		{"copy: group writable target", copyMode, writable, dotfiles.Target{Info: info(0o666), SameContent: true}, dotfiles.DotReplace, nil},
		{"copy: link to the entry", copyMode, it, dotfiles.Target{Info: link, Link: root + "/.bashrc", SameContent: true}, dotfiles.DotReplace, nil},
		{"copy: directory", copyMode, it, dotfiles.Target{Info: info(fs.ModeDir | 0o700)}, 0, dotfiles.ErrTargetDirectory},
		{"copy: socket", copyMode, it, dotfiles.Target{Info: info(fs.ModeSocket | 0o600)}, 0, dotfiles.ErrTargetSpecial},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := dotfiles.Decide(tt.mode, tt.it, tt.cur)
			if got != tt.want || !errors.Is(err, tt.wantErr) {
				t.Errorf("Decide() = %v, %v; want %v, %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
	if _, err := dotfiles.Decide("hardlink", it, dotfiles.Target{}); err == nil {
		t.Error("Decide(hardlink) = nil error")
	}
}

func TestCopyMode(t *testing.T) {
	t.Parallel()
	for m, want := range map[fs.FileMode]fs.FileMode{
		0o644: 0o644, 0o4755 | fs.ModeSetuid: 0o755, fs.ModeSetgid | 0o2750: 0o750, fs.ModeSticky | 0o777: 0o755,
		0o666: 0o644, 0o777: 0o755, 0o775: 0o755, 0o620: 0o600, 0o602: 0o600, 0o700: 0o700,
	} {
		if got := dotfiles.CopyMode(m); got != want {
			t.Errorf("CopyMode(%v) = %v, want %v", m, got, want)
		}
	}
}

func TestBackupPath(t *testing.T) {
	t.Parallel()
	stamp := time.Date(2026, 12, 22, 9, 5, 7, 0, time.UTC)
	if got, want := dotfiles.BackupDir(home, stamp), "/home/jane/.local/state/valise/backup/20261222-090507"; got != want {
		t.Errorf("BackupDir() = %q, want %q", got, want)
	}
	if got, want := dotfiles.BackupPath(home, stamp, ".config/git/config"),
		"/home/jane/.local/state/valise/backup/20261222-090507/.config/git/config"; got != want {
		t.Errorf("BackupPath() = %q, want %q", got, want)
	}
}

func TestStateString(t *testing.T) {
	t.Parallel()
	for s, want := range map[dotfiles.State]string{
		dotfiles.DotLink: "link", dotfiles.DotLinkOK: "linked", dotfiles.DotCopy: "copy", dotfiles.DotCopyOK: "copied",
		dotfiles.DotReplace: "replace", dotfiles.State(99): "unknown",
	} {
		if got := s.String(); got != want {
			t.Errorf("State(%d).String() = %q, want %q", int(s), got, want)
		}
	}
}
