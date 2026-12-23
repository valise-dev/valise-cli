package toolscan

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
)

// node is a file of fakeFS.
type node struct {
	kind   Kind
	data   string
	target string
	err    error
}

func file(data string) node     { return node{kind: KindFile, data: data} }
func dir() node                 { return node{kind: KindDir} }
func link(target string) node   { return node{kind: KindLink, target: target} }
func failing(err error) node    { return node{kind: KindFile, err: err} }
func failingDir(err error) node { return node{kind: KindDir, err: err} }

var (
	errDenied     = errors.New("permission denied")
	errTooLarge   = errors.New("too large")
	errNotLink    = errors.New("not a symbolic link")
	errNotRegular = errors.New("not a regular file")
)

// fakeFS is an in-memory FS: absolute paths to nodes. The parents of every
// path are directories. It records the files read.
type fakeFS struct {
	nodes map[string]node
	reads []string
}

func newFS(nodes map[string]node) *fakeFS {
	return &fakeFS{nodes: nodes}
}

// lookup returns the node at p, an implicit directory for a parent of a
// node, or false.
func (f *fakeFS) lookup(p string) (node, bool) {
	if n, ok := f.nodes[p]; ok {
		return n, true
	}
	for k := range f.nodes {
		if strings.HasPrefix(k, p+"/") {
			return dir(), true
		}
	}
	return node{}, false
}

func (f *fakeFS) ReadFile(file string, limit int64) ([]byte, bool, error) {
	f.reads = append(f.reads, file)
	p := file
	for range 8 {
		n, ok := f.lookup(p)
		switch {
		case !ok:
			return nil, false, nil
		case n.err != nil:
			return nil, false, n.err
		case n.kind == KindLink:
			p = resolveLink(path.Dir(p), n.target)
			continue
		case n.kind != KindFile:
			return nil, false, errNotRegular
		case int64(len(n.data)) > limit:
			return nil, false, errTooLarge
		}
		return []byte(n.data), true, nil
	}
	return nil, false, errors.New("too many links")
}

func (f *fakeFS) ReadDir(d string, limit int) ([]Entry, bool, error) {
	n, ok := f.lookup(d)
	switch {
	case !ok:
		return nil, false, nil
	case n.err != nil:
		return nil, false, n.err
	case n.kind != KindDir:
		return nil, false, errors.New("not a directory")
	}
	kinds := map[string]Kind{}
	for k, n := range f.nodes {
		rest, ok := strings.CutPrefix(k, d+"/")
		if !ok {
			continue
		}
		name, deeper, _ := strings.Cut(rest, "/")
		if deeper != "" {
			kinds[name] = KindDir
		} else {
			kinds[name] = n.kind
		}
	}
	var entries []Entry
	for _, name := range slices.Sorted(maps.Keys(kinds)) {
		if len(entries) == limit {
			break
		}
		entries = append(entries, Entry{Name: name, Kind: kinds[name]})
	}
	return entries, true, nil
}

func (f *fakeFS) Lstat(file string) (Kind, bool, error) {
	n, ok := f.lookup(file)
	if !ok {
		return KindOther, false, nil
	}
	if n.err != nil && n.kind == KindDir {
		// A directory that cannot be listed can still be seen.
		return KindDir, true, nil
	}
	return n.kind, true, nil
}

func (f *fakeFS) Readlink(file string) (string, bool, error) {
	n, ok := f.lookup(file)
	switch {
	case !ok:
		return "", false, nil
	case n.err != nil:
		return "", false, n.err
	case n.kind != KindLink:
		return "", false, errNotLink
	}
	return n.target, true, nil
}

// env returns an Env for the home directory /home/u and the variables
// vars.
func env(vars map[string]string) Env {
	return Env{Home: "/home/u", Getenv: func(k string) string { return vars[k] }}
}

// brief returns a detection as one line, for comparisons.
func brief(d Detection) string {
	s := fmt.Sprintf("%s %s %s %s", d.Source, d.Tool, d.Version, d.Path)
	if d.Problem != "" {
		s += " problem=" + d.Problem
	}
	if len(d.Notes) > 0 {
		s += " notes=" + strings.Join(d.Notes, " | ")
	}
	if d.Unchecked {
		s += " unchecked"
	}
	return s
}

func briefs(ds []Detection) []string {
	out := make([]string, len(ds))
	for i, d := range ds {
		out[i] = brief(d)
	}
	return out
}
