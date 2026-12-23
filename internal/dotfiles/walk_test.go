package dotfiles_test

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/valise-dev/valise-cli/internal/dotfiles"
	"github.com/valise-dev/valise-cli/internal/manifest"
)

const root = "/home/jane/.dotfiles"

// repo is a dotfiles repository with every kind of entry Walk meets.
func repo() map[string]node {
	big := file(0o644)
	big.size = dotfiles.MaxCopySize + 1
	return map[string]node{
		root + "/.bashrc":                        file(0o644),
		root + "/.config/git/config":             file(0o600),
		root + "/.config/nvim/init.lua":          file(0o644),
		root + "/.config/empty":                  dir(),
		root + "/.config/foo/.gitignore":         file(0o644),
		root + "/.vim/pack/p/start/x/.git/HEAD":  file(0o644),
		root + "/.vim/pack/p/start/x/plugin.vim": file(0o644),
		root + "/.git/HEAD":                      file(0o644),
		root + "/.github/workflows/ci.yml":       file(0o644),
		root + "/.gitignore":                     file(0o644),
		root + "/.gitmodules":                    file(0o644),
		root + "/.gitattributes":                 file(0o644),
		root + "/README.md":                      file(0o644),
		root + "/install.sh":                     file(0o755),
		root + "/vim/vimrc":                      file(0o640),
		root + "/.big":                           big,
		// Links that stay inside the tree.
		root + "/.vimrc": symlink("vim/vimrc"),
		root + "/.chain": symlink(".vimrc"),
		root + "/.abs":   symlink(root + "/.bashrc"),
		root + "/.up":    symlink("vim/../.bashrc"),
		root + "/.stow":  symlink("../.dotfiles/.bashrc"),
		// Links left out.
		root + "/.profile":  symlink("/etc/profile"),
		root + "/.zshrc":    symlink("../other/zshrc"),
		root + "/.escape":   symlink("out/zshrc"),
		root + "/out":       symlink("/tmp"),
		root + "/.back":     symlink("/tmp/../home/jane/.dotfiles/.bashrc"),
		root + "/.dangle":   symlink("nope"),
		root + "/.updir":    symlink("out/../.bashrc"),
		root + "/.parent":   symlink(".."),
		root + "/.vimup":    symlink("vim/.."),
		root + "/.vimdir":   symlink("vim"),
		root + "/.root":     symlink("."),
		root + "/.loop":     symlink(".loop"),
		root + "/.through":  symlink(".bashrc/x"),
		root + "/.fifolink": symlink(".fifo"),
		// Special files.
		root + "/.fifo": {mode: fs.ModeNamedPipe | 0o644},
		root + "/.sock": {mode: fs.ModeSocket | 0o755},
		root + "/.dev":  {mode: fs.ModeDevice | fs.ModeCharDevice | 0o600},
	}
}

// entry is the expected Entry of rel, whose content comes from file
// (relative to root); size 10 unless given.
func entry(rel, file string, mode fs.FileMode) dotfiles.Entry {
	return dotfiles.Entry{Rel: rel, Path: root + "/" + rel, File: root + "/" + file, Mode: mode, Size: 10}
}

func TestWalk(t *testing.T) {
	t.Parallel()
	common := []dotfiles.Entry{
		entry(".abs", ".bashrc", 0o644),
		entry(".bashrc", ".bashrc", 0o644),
		entry(".chain", "vim/vimrc", 0o640),
		entry(".config/foo/.gitignore", ".config/foo/.gitignore", 0o644),
		entry(".config/git/config", ".config/git/config", 0o600),
		entry(".config/nvim/init.lua", ".config/nvim/init.lua", 0o644),
		entry(".stow", ".bashrc", 0o644),
		entry(".up", ".bashrc", 0o644),
		entry(".vim/pack/p/start/x/plugin.vim", ".vim/pack/p/start/x/plugin.vim", 0o644),
		entry(".vimrc", "vim/vimrc", 0o640),
	}
	bigEntry := entry(".big", ".big", 0o644)
	bigEntry.Size = dotfiles.MaxCopySize + 1
	warns := []string{
		".back: links outside the dotfiles tree; skipped",
		".dangle: links to a file that does not exist; skipped",
		".dev: not a regular file (character device); skipped",
		".escape: links outside the dotfiles tree; skipped",
		".fifo: not a regular file (named pipe); skipped",
		".fifolink: links to a file that is not a regular file (named pipe); skipped",
		".loop: too many levels of symbolic links; skipped",
		".parent: links outside the dotfiles tree; skipped",
		".profile: links outside the dotfiles tree; skipped",
		".root: links to a directory, which is not followed; skipped",
		".sock: not a regular file (socket); skipped",
		".through: links through a file that is not a directory; skipped",
		".updir: links outside the dotfiles tree; skipped",
		".vimdir: links to a directory, which is not followed; skipped",
		".vimup: links to a directory, which is not followed; skipped",
		".zshrc: links outside the dotfiles tree; skipped",
	}
	tests := []struct {
		mode      manifest.DotfilesMode
		want      []dotfiles.Entry
		wantWarns []string
	}{
		{manifest.DotfilesSymlink, sortEntries(append(slices.Clone(common), bigEntry)), warns},
		{manifest.DotfilesCopy, common, sortStrings(append(slices.Clone(warns), ".big: larger than 16 MiB, not copied; skipped"))},
	}
	for _, tt := range tests {
		t.Run(string(tt.mode), func(t *testing.T) {
			t.Parallel()
			got, gotWarns, err := dotfiles.Walk(newTree(repo()), root, tt.mode, me)
			if err != nil {
				t.Fatalf("Walk() error = %v", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Walk() entries:\n%s\nwant:\n%s", fmtEntries(got), fmtEntries(tt.want))
			}
			if gw := sortStrings(warnStrings(gotWarns)); !slices.Equal(gw, tt.wantWarns) {
				t.Errorf("Walk() warnings:\n%q\nwant:\n%q", gw, tt.wantWarns)
			}
		})
	}
}

func TestWalkTrust(t *testing.T) {
	t.Parallel()
	const other = 1001
	nodes := map[string]node{
		root:                         owned(dir(), me),
		root + "/.mine":              owned(file(0o644), me),
		root + "/.root":              file(0o600),
		root + "/.other":             owned(file(0o644), other),
		root + "/.unknown":           owned(file(0o644), noOwner),
		root + "/.groupw":            file(0o664),
		root + "/.otherw":            file(0o646),
		root + "/.setuid":            file(fs.ModeSetuid | 0o755),
		root + "/.shared":            {mode: fs.ModeDir | 0o775},
		root + "/.shared/a":          file(0o644),
		root + "/.theirs":            owned(dir(), other),
		root + "/.theirs/b":          owned(file(0o644), me),
		root + "/.sticky":            {mode: fs.ModeDir | fs.ModeSticky | 0o777},
		root + "/.sticky/c":          file(0o644),
		root + "/.ok/d":              file(0o644),
		root + "/.linkother":         owned(symlink(".mine"), other),
		root + "/.tobad":             symlink("vim/bad"),
		root + "/.throughdir":        symlink("open/good"),
		root + "/.throughlink":       symlink(".linkother"),
		root + "/.tonested":          symlink(".shared/a"),
		root + "/.good":              symlink("vim/good"),
		root + "/vim/bad":            file(0o666),
		root + "/vim/good":           file(0o644),
		root + "/open":               {mode: fs.ModeDir | 0o777},
		root + "/open/good":          file(0o644),
		root + "/.config/x/settings": owned(file(0o640), me),
	}
	got, warns, err := dotfiles.Walk(newTree(nodes), root, manifest.DotfilesCopy, me)
	if err != nil {
		t.Fatalf("Walk() error = %v", err)
	}
	wantRels := []string{".config/x/settings", ".good", ".mine", ".ok/d", ".root", ".setuid"}
	var rels []string
	for _, e := range got {
		rels = append(rels, e.Rel)
	}
	if !slices.Equal(rels, wantRels) {
		t.Errorf("Walk() entries = %q, want %q", rels, wantRels)
	}
	wantWarns := []string{
		".groupw: writable by its group or by others (mode 0664); skipped",
		".linkother: owned by another user (uid 1001); skipped",
		".other: owned by another user (uid 1001); skipped",
		".otherw: writable by its group or by others (mode 0646); skipped",
		".shared: a directory writable by its group or by others (mode 0775); skipped with everything in it",
		".sticky: a directory writable by its group or by others (mode 0777); skipped with everything in it",
		".theirs: a directory owned by another user (uid 1001); skipped with everything in it",
		".throughdir: links through open, which is writable by its group or by others (mode 0777); skipped",
		".throughlink: links through .linkother, which is owned by another user (uid 1001); skipped",
		".tobad: links to vim/bad, which is writable by its group or by others (mode 0666); skipped",
		".tonested: links through .shared, which is writable by its group or by others (mode 0775); skipped",
		".unknown: owned by a user that cannot be known; skipped",
	}
	if gw := sortStrings(warnStrings(warns)); !slices.Equal(gw, wantWarns) {
		t.Errorf("Walk() warnings:\n%q\nwant:\n%q", gw, wantWarns)
	}
}

func TestWalkUntrustedRoot(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		root node
		want string
	}{
		{"of another user", owned(dir(), 1001), root + " is owned by another user (uid 1001)"},
		{"group writable", node{mode: fs.ModeDir | 0o775}, root + " is writable by its group or by others (mode 0775)"},
		{"owner unknown", owned(dir(), noOwner), root + " is owned by a user that cannot be known"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tree := newTree(map[string]node{root: tt.root, root + "/.bashrc": file(0o644)})
			got, warns, err := dotfiles.Walk(tree, root, manifest.DotfilesSymlink, me)
			if err == nil || err.Error() != tt.want || got != nil || warns != nil {
				t.Errorf("Walk() = %v, %v, %v; want error %q", got, warns, err, tt.want)
			}
		})
	}
}

func TestDistrust(t *testing.T) {
	t.Parallel()
	tree := newTree(map[string]node{
		"/a/mine":   owned(file(0o600), me),
		"/a/root":   file(0o755),
		"/a/link":   owned(symlink("x"), me),
		"/a/rlink":  symlink("x"),
		"/a/olink":  owned(symlink("x"), 1001),
		"/a/gw":     owned(file(0o620), me),
		"/a/ow":     file(0o602),
		"/a/sticky": {mode: fs.ModeDir | fs.ModeSticky | 0o777},
	})
	for p, want := range map[string]string{
		"/a/mine":   "",
		"/a/root":   "",
		"/a/link":   "",
		"/a/rlink":  "",
		"/a/olink":  "owned by another user (uid 1001)",
		"/a/gw":     "writable by its group or by others (mode 0620)",
		"/a/ow":     "writable by its group or by others (mode 0602)",
		"/a/sticky": "writable by its group or by others (mode 0777)",
	} {
		fi, err := tree.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		if got := dotfiles.Distrust(fi, tree.Owner, me); got != want {
			t.Errorf("Distrust(%s) = %q, want %q", p, got, want)
		}
	}
}

func TestWalkNoTopLevelDotfiles(t *testing.T) {
	t.Parallel()
	for name, nodes := range map[string]map[string]node{
		"chezmoi": {root + "/dot_bashrc": file(0o644), root + "/private_dot_ssh/config": file(0o600), root + "/README.md": file(0o644)},
		"stow":    {root + "/bash/.bashrc": file(0o644), root + "/git/.config/git/config": file(0o644)},
		"git only": {root + "/.git/HEAD": file(0o644), root + "/.gitignore": file(0o644), root + "/.github/x": file(0o644),
			root + "/.gitmodules": file(0o644), root + "/.gitattributes": file(0o644)},
		"empty": {root: dir()},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, warns, err := dotfiles.Walk(newTree(nodes), root, manifest.DotfilesSymlink, me)
			want := []string{"no dotfiles at the top level of " + root + " (chezmoi or stow layout?)"}
			if err != nil || got != nil || !slices.Equal(warnStrings(warns), want) {
				t.Errorf("Walk() = %v, %q, %v; want no entry and %q", got, warnStrings(warns), err, want)
			}
		})
	}
}

func TestWalkEmptyDotDirectory(t *testing.T) {
	t.Parallel()
	got, warns, err := dotfiles.Walk(newTree(map[string]node{root + "/.config": dir()}), root, manifest.DotfilesCopy, me)
	if err != nil || got != nil || warns != nil {
		t.Errorf("Walk() = %v, %v, %v; want nothing", got, warns, err)
	}
}

func TestWalkLimits(t *testing.T) {
	t.Parallel()
	atMost := map[string]node{}
	for i := range dotfiles.MaxEntries - 1 {
		atMost[fmt.Sprintf("%s/.d/f%05d", root, i)] = file(0o644)
	}
	// .d and its files: MaxEntries entries.
	tooMany := maps.Clone(atMost)
	tooMany[root+"/.d/extra"] = file(0o644)
	tests := []struct {
		name    string
		nodes   map[string]node
		entries int
		wantErr error
	}{
		{"depth at the limit", map[string]node{deep(root, dotfiles.MaxDepth): file(0o644)}, 1, nil},
		{"too deep", map[string]node{deep(root, dotfiles.MaxDepth+1): file(0o644)}, 0, dotfiles.ErrTooDeep},
		{"entries at the limit", atMost, dotfiles.MaxEntries - 1, nil},
		{"too many entries", tooMany, 0, dotfiles.ErrTooManyEntries},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tree := newTree(tt.nodes)
			got, _, err := dotfiles.Walk(tree, root, manifest.DotfilesSymlink, me)
			if !errors.Is(err, tt.wantErr) || len(got) != tt.entries {
				t.Errorf("Walk() = %d entries, %v; want %d, %v", len(got), err, tt.entries, tt.wantErr)
			}
			if tree.maxN > dotfiles.MaxEntries+1 {
				t.Errorf("ReadDir called with n = %d, more than MaxEntries+1", tree.maxN)
			}
		})
	}
}

func TestWalkErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		nodes map[string]node
		root  string
	}{
		{"relative root", map[string]node{root + "/.bashrc": file(0o644)}, "home/jane/.dotfiles"},
		{"unclean root", map[string]node{root + "/.bashrc": file(0o644)}, root + "/"},
		{"missing root", map[string]node{"/home/jane/.bashrc": file(0o644)}, root},
		{"root is a file", map[string]node{root: file(0o644)}, root},
		{"root is a link", map[string]node{root: symlink("/srv/dotfiles")}, root},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got, _, err := dotfiles.Walk(newTree(tt.nodes), tt.root, manifest.DotfilesSymlink, me); err == nil {
				t.Errorf("Walk() = %v, nil; want an error", got)
			}
		})
	}
}

func TestWalkInvalidName(t *testing.T) {
	t.Parallel()
	tree := newTree(map[string]node{root + "/.config/a": file(0o644)})
	bad := &badNames{fakeTree: tree}
	if _, _, err := dotfiles.Walk(bad, root, manifest.DotfilesSymlink, me); err == nil {
		t.Error("Walk() with an entry name holding \"/\" = nil error")
	}
}

// badNames is a tree whose ReadDir returns a name with "/".
type badNames struct{ *fakeTree }

func (b *badNames) ReadDir(p string, n int) ([]string, error) {
	names, err := b.fakeTree.ReadDir(p, n)
	if p == root+"/.config" {
		names = append(names, "../../etc")
	}
	return names, err
}

func sortEntries(es []dotfiles.Entry) []dotfiles.Entry {
	slices.SortFunc(es, func(a, b dotfiles.Entry) int { return strings.Compare(a.Rel, b.Rel) })
	return es
}

func sortStrings(s []string) []string {
	slices.Sort(s)
	return s
}

func warnStrings(ws []dotfiles.Warning) []string {
	var out []string
	for _, w := range ws {
		out = append(out, w.String())
	}
	return out
}

func fmtEntries(es []dotfiles.Entry) string {
	var s string
	for _, e := range es {
		s += fmt.Sprintf("  %+v\n", e)
	}
	return s
}
