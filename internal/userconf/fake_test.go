package userconf_test

import (
	"io/fs"
	"path"
	"time"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/rcblock"
	"github.com/valise-dev/valise-cli/internal/userconf"
)

// node is a file of fakeFS: a directory, a regular file with data, a
// symbolic link to link, or any other mode.
type node struct {
	mode fs.FileMode
	data string
	link string
	uid  uint32
	// size, when not zero, replaces the length of data.
	size int64
}

func dir() node                             { return node{mode: fs.ModeDir | 0o755, uid: uid} }
func file(data string) node                 { return node{mode: 0o644, data: data, uid: uid} }
func modeFile(m fs.FileMode, d string) node { return node{mode: m, data: d, uid: uid} }
func link(to string) node                   { return node{mode: fs.ModeSymlink | 0o777, link: to, uid: uid} }

// uid is the user valise runs as in the tests.
const uid = 1000

// fakeFS is a file system of absolute paths, read through the Machine
// port and changed through the Writer port. "/" always exists.
type fakeFS struct {
	nodes map[string]node
	// written records the WriteFileAtomic calls: path and mode.
	written map[string]fs.FileMode
	// mkdirs records the MkdirAll calls.
	mkdirs []string
	// writeErr fails every write.
	writeErr error
}

func newFS(nodes map[string]node) *fakeFS {
	all := map[string]node{"/": dir()}
	for p, n := range nodes {
		all[p] = n
		// Parents of a node are directories unless given.
		for d := path.Dir(p); d != "/"; d = path.Dir(d) {
			if _, ok := nodes[d]; !ok {
				all[d] = dir()
			}
		}
	}
	return &fakeFS{nodes: all, written: map[string]fs.FileMode{}}
}

type fakeInfo struct {
	name string
	n    node
}

func (i fakeInfo) Name() string { return i.name }
func (i fakeInfo) Size() int64 {
	if i.n.size != 0 {
		return i.n.size
	}
	return int64(len(i.n.data))
}
func (i fakeInfo) Mode() fs.FileMode { return i.n.mode }
func (fakeInfo) ModTime() time.Time  { return time.Time{} }
func (i fakeInfo) IsDir() bool       { return i.n.mode.IsDir() }
func (i fakeInfo) Sys() any          { return i.n }

func (f *fakeFS) Lstat(p string) (fs.FileInfo, error) {
	n, ok := f.nodes[p]
	if !ok {
		return nil, &fs.PathError{Op: "lstat", Path: p, Err: fs.ErrNotExist}
	}
	return fakeInfo{name: path.Base(p), n: n}, nil
}

func (f *fakeFS) Readlink(p string) (string, error) {
	n, ok := f.nodes[p]
	if !ok || n.mode&fs.ModeSymlink == 0 {
		return "", &fs.PathError{Op: "readlink", Path: p, Err: fs.ErrInvalid}
	}
	return n.link, nil
}

func (f *fakeFS) ReadFile(p string) ([]byte, error) {
	n, ok := f.nodes[p]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
	}
	return []byte(n.data), nil
}

func (*fakeFS) Owner(info fs.FileInfo) (uint32, bool) {
	n, ok := info.Sys().(node)
	return n.uid, ok
}

func (f *fakeFS) MkdirAll(p string, _ fs.FileMode) error {
	if f.writeErr != nil {
		return f.writeErr
	}
	f.mkdirs = append(f.mkdirs, p)
	for d := p; d != "/"; d = path.Dir(d) {
		if _, ok := f.nodes[d]; !ok {
			f.nodes[d] = dir()
		}
	}
	return nil
}

func (f *fakeFS) WriteFileAtomic(p string, data []byte, mode fs.FileMode) error {
	if f.writeErr != nil {
		return f.writeErr
	}
	f.written[p] = mode
	f.nodes[p] = node{mode: mode, data: string(data), uid: uid}
	return nil
}

// context is a bash user jane on Linux.
func context() userconf.Context {
	return userconf.Context{
		Templates: manifest.TemplateValues{HostName: "box", UserName: "jane", UserHome: "/home/jane", OS: "linux", Arch: "amd64"},
		Home:      "/home/jane",
		UID:       uid,
		Rc:        rcblock.Env{Home: "/home/jane", Shell: "/bin/bash"},
		GOOS:      "linux",
	}
}
