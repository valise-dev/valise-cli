// Package userconf plans and applies the configuration of the user's own
// account that valise unpack makes without sudo: the [dotfiles] it links
// or copies into the home directory, the [folders] it creates, the
// [env_vars] it writes to the valise block of the shell rc file and the
// values of [git].
//
// It is application logic over two ports, defined here: Machine reads the
// file system and Writer changes it, both as the user; package platform
// implements them, tests use fakes. Plans are data that plan shows and
// unpack applies; Apply functions check the machine again before they
// change it, since it may have changed after the plan was shown.
package userconf

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/rcblock"
)

// Context is what the plan needs to know about the user and the machine.
type Context struct {
	// Templates are the values of {{ }} templates on this machine.
	Templates manifest.TemplateValues
	// Home is the home directory of the user ($HOME), which ~ stands for.
	Home string
	// UID is the user id valise runs as: the rc file must be the user's.
	UID int
	// Rc tells the rc file of the login shell.
	Rc rcblock.Env
	// GOOS is the operating system, as runtime.GOOS.
	GOOS string
	// GitConfigGlobal is $GIT_CONFIG_GLOBAL, the file git reads instead
	// of the global configuration files when set; valise does not write
	// it.
	GitConfigGlobal string
	// ManifestDir is the absolute directory of the valise.toml, which a
	// relative [dotfiles] source is relative to; empty when unknown.
	ManifestDir string
}

// Machine reads the file system as the user.
type Machine interface {
	// Lstat describes the file at path without following a symbolic
	// link. A missing file is an error wrapping fs.ErrNotExist.
	Lstat(path string) (fs.FileInfo, error)
	// Readlink returns the destination of the symbolic link at path.
	Readlink(path string) (string, error)
	// ReadFile returns the content of the file at path.
	ReadFile(path string) ([]byte, error)
	// Owner returns the user id of the owner of the file described by
	// info; ok is false when it cannot be known.
	Owner(info fs.FileInfo) (uid uint32, ok bool)
}

// Writer changes the file system as the user.
type Writer interface {
	// MkdirAll creates the directory at path and the missing ones above
	// it, with mode (before the umask); an existing directory is no
	// error.
	MkdirAll(path string, mode fs.FileMode) error
	// WriteFileAtomic replaces the file at path with data and mode in one
	// step: readers see the old content or the new one, never a part.
	WriteFileAtomic(path string, data []byte, mode fs.FileMode) error
}

// maxLinks is how many symbolic links Resolve follows, as Linux does.
const maxLinks = 40

// ErrTooManyLinks is returned by Resolve after maxLinks symbolic links.
var ErrTooManyLinks = errors.New("too many levels of symbolic links")

// Resolve returns the absolute path p with every symbolic link on the way
// resolved, one at a time: a relative link from the directory that holds
// it, ".." from the directory resolved so far. info describes the file at
// the result, nil when it does not exist: the part of p from the first
// missing name on is kept as written. A file on the way that is not a
// directory, more than maxLinks links, or a missing name followed by ".."
// is an error.
func Resolve(m Machine, p string) (resolved string, info fs.FileInfo, err error) {
	if !path.IsAbs(p) {
		return "", nil, fmt.Errorf("%s is not an absolute path", p)
	}
	pending := strings.Split(p, "/")
	cur, links := "/", 0
	for len(pending) > 0 {
		name := pending[0]
		pending = pending[1:]
		switch name {
		case "", ".":
			continue
		case "..":
			cur = path.Dir(cur)
			continue
		}
		next := path.Join(cur, name)
		fi, err := m.Lstat(next)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			rest := append([]string{next}, pending...)
			for _, r := range pending {
				if r == ".." {
					return "", nil, fmt.Errorf("%s does not exist, and the path goes back up from it", next)
				}
			}
			return path.Join(rest...), nil, nil
		case err != nil:
			return "", nil, err
		case fi.Mode()&fs.ModeSymlink != 0:
			links++
			if links > maxLinks {
				return "", nil, fmt.Errorf("%s: %w", p, ErrTooManyLinks)
			}
			dest, err := m.Readlink(next)
			if err != nil {
				return "", nil, err
			}
			if path.IsAbs(dest) {
				cur = "/"
			}
			pending = append(strings.Split(dest, "/"), pending...)
		case !fi.IsDir() && hasName(pending):
			return "", nil, fmt.Errorf("%s is not a directory", next)
		default:
			cur = next
		}
	}
	fi, err := m.Lstat(cur)
	if err != nil {
		return "", nil, err
	}
	return cur, fi, nil
}

// hasName reports whether the path elements hold a name, not only empty
// elements and ".".
func hasName(elems []string) bool {
	for _, e := range elems {
		if e != "" && e != "." {
			return true
		}
	}
	return false
}

// under reports whether p lies inside the directory dir.
func under(dir, p string) bool {
	if dir == "/" {
		return p != "/" && path.IsAbs(p)
	}
	return strings.HasPrefix(p, dir+"/")
}

// unprivate maps, on macOS, the resolved /private/var, /private/tmp and
// /private/etc, which /var, /tmp and /etc link to, back to those names, so
// that the system directory barrier judges the path the user wrote.
func unprivate(goos, p string) string {
	if goos != "darwin" {
		return p
	}
	for _, d := range []string{"/var", "/tmp", "/etc"} {
		priv := "/private" + d
		if p == priv || strings.HasPrefix(p, priv+"/") {
			return d + p[len(priv):]
		}
	}
	return p
}

// systemBarrier returns why the cleaned absolute path p may not be a
// folder, or "" when it may.
func systemBarrier(p string) string {
	sys, exact := manifest.SystemDir(p)
	switch {
	case sys == "":
		return ""
	case exact:
		return fmt.Sprintf("%s is a system directory", p)
	default:
		return fmt.Sprintf("%s is inside a system directory (%s)", p, sys)
	}
}

// expand returns s with its templates replaced by their values in ctx.
// Secret markers are an error: only env_vars values may hold them, and
// those are expanded by segments.
func expand(s string, tv manifest.TemplateValues) (string, error) {
	var b strings.Builder
	for _, seg := range manifest.Segments(s) {
		switch seg.Kind {
		case manifest.Template:
			v, err := templateValue(seg.Text, tv)
			if err != nil {
				return "", err
			}
			b.WriteString(v)
		case manifest.Secret:
			return "", errors.New("secret markers are only allowed in env_vars values")
		default:
			b.WriteString(seg.Text)
		}
	}
	return b.String(), nil
}

// templateValue returns the value of the template variable name, which
// must be known and not empty on this machine.
func templateValue(name string, tv manifest.TemplateValues) (string, error) {
	v, ok := tv.Lookup(name)
	switch {
	case !ok:
		return "", fmt.Errorf("unknown template variable %q", name)
	case v == "":
		return "", fmt.Errorf("{{ %s }} has no value on this machine", name)
	case manifest.CheckEnvValue(v) != nil || strings.Contains(v, "\t"):
		return "", fmt.Errorf("the value of {{ %s }} on this machine %w", name, manifest.ErrUnsafeValue)
	}
	return v, nil
}
