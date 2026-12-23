package dotfiles_test

import (
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
	"time"
)

// node is a file of a fake tree: a directory, a regular file, a link
// (link holds its destination) or a special file, owned by uid (root
// unless set; noOwner when its owner cannot be known).
type node struct {
	mode fs.FileMode
	size int64
	link string
	uid  uint32
}

// me is the user Walk runs for in the tests.
const me = 1000

// noOwner is the uid of a node whose owner cannot be known.
const noOwner = 1<<32 - 1

// owned returns n owned by uid.
func owned(n node, uid uint32) node {
	n.uid = uid
	return n
}

func dir() node                  { return node{mode: fs.ModeDir | 0o755} }
func file(perm fs.FileMode) node { return node{mode: perm, size: 10} }
func symlink(dest string) node   { return node{mode: fs.ModeSymlink | 0o777, link: dest} }

// fakeTree is a TreeReader over nodes by absolute path. The parents of a
// node are directories unless listed otherwise.
type fakeTree struct {
	nodes map[string]node
	// maxN is the largest n ReadDir was called with.
	maxN int
}

// newTree returns a tree with nodes, whose missing parents are added as
// directories.
func newTree(nodes map[string]node) *fakeTree {
	t := &fakeTree{nodes: maps.Clone(nodes)}
	for p := range nodes {
		for d := path.Dir(p); d != "/"; d = path.Dir(d) {
			if _, ok := t.nodes[d]; !ok {
				t.nodes[d] = dir()
			}
		}
	}
	return t
}

func (t *fakeTree) Lstat(p string) (fs.FileInfo, error) {
	n, ok := t.nodes[p]
	if !ok {
		return nil, &fs.PathError{Op: "lstat", Path: p, Err: fs.ErrNotExist}
	}
	return fakeInfo{name: path.Base(p), node: n}, nil
}

func (t *fakeTree) Readlink(p string) (string, error) {
	n, ok := t.nodes[p]
	if !ok || n.mode&fs.ModeSymlink == 0 {
		return "", &fs.PathError{Op: "readlink", Path: p, Err: fs.ErrInvalid}
	}
	return n.link, nil
}

func (*fakeTree) Owner(info fs.FileInfo) (uint32, bool) {
	fi, ok := info.(fakeInfo)
	if !ok || fi.node.uid == noOwner {
		return 0, false
	}
	return fi.node.uid, true
}

func (t *fakeTree) ReadDir(p string, n int) ([]string, error) {
	t.maxN = max(t.maxN, n)
	var names []string
	for q := range t.nodes {
		if path.Dir(q) == p && q != p {
			names = append(names, path.Base(q))
		}
	}
	// Reverse order: Walk must sort.
	slices.Sort(names)
	slices.Reverse(names)
	if len(names) > n {
		names = names[:n]
	}
	return names, nil
}

type fakeInfo struct {
	name string
	node node
}

func (i fakeInfo) Name() string       { return i.name }
func (i fakeInfo) Size() int64        { return i.node.size }
func (i fakeInfo) Mode() fs.FileMode  { return i.node.mode }
func (i fakeInfo) ModTime() time.Time { return time.Time{} }
func (i fakeInfo) IsDir() bool        { return i.node.mode.IsDir() }
func (i fakeInfo) Sys() any           { return nil }

// deep returns the path of a file depth levels below root: .d/d/d/.../f.
func deep(root string, depth int) string {
	elems := []string{root, ".d"}
	for range depth - 2 {
		elems = append(elems, "d")
	}
	return strings.Join(append(elems, "f"), "/")
}
