package platform

import (
	"errors"
	"io/fs"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// File modes for fakeSystem.stats.
const (
	modeExecutable fs.FileMode = 0o755
	modeReadOnly   fs.FileMode = 0o644
	modeDir                    = fs.ModeDir | 0o755
)

// fakeSystem is a System described by maps, for tests.
type fakeSystem struct {
	goos, goarch string
	// files maps a path to its content.
	files map[string]string
	// fileErrs maps a path to the error ReadFile returns for it.
	fileErrs map[string]error
	// onPath maps an executable name to its path on PATH.
	onPath map[string]string
	// stats maps a path to the mode Stat reports for it.
	stats map[string]fs.FileMode
	// outputs maps a command line ("name arg ...") to its output.
	outputs map[string]string
	// env maps an environment variable to its value.
	env map[string]string
}

var _ System = fakeSystem{}

func (s fakeSystem) GOOS() string   { return s.goos }
func (s fakeSystem) GOARCH() string { return s.goarch }

func (s fakeSystem) ReadFile(path string) ([]byte, error) {
	if err, ok := s.fileErrs[path]; ok {
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	content, ok := s.files[path]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
	}
	return []byte(content), nil
}

func (s fakeSystem) LookPath(name string) (string, error) {
	if path, ok := s.onPath[name]; ok {
		return path, nil
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}

func (s fakeSystem) Stat(path string) (fs.FileInfo, error) {
	if mode, ok := s.stats[path]; ok {
		return fakeFileInfo{name: filepath.Base(path), mode: mode}, nil
	}
	return nil, &fs.PathError{Op: "stat", Path: path, Err: fs.ErrNotExist}
}

func (s fakeSystem) Output(name string, args ...string) ([]byte, error) {
	if !filepath.IsAbs(name) {
		return nil, errors.New("program path must be absolute")
	}
	line := strings.Join(append([]string{name}, args...), " ")
	if out, ok := s.outputs[line]; ok {
		return []byte(out), nil
	}
	return nil, &exec.Error{Name: name, Err: exec.ErrNotFound}
}

func (s fakeSystem) Getenv(key string) string { return s.env[key] }

// fakeFileInfo describes a file with a given mode.
type fakeFileInfo struct {
	name string
	mode fs.FileMode
}

func (f fakeFileInfo) Name() string      { return f.name }
func (fakeFileInfo) Size() int64         { return 0 }
func (f fakeFileInfo) Mode() fs.FileMode { return f.mode }
func (fakeFileInfo) ModTime() time.Time  { return time.Time{} }
func (f fakeFileInfo) IsDir() bool       { return f.mode.IsDir() }
func (fakeFileInfo) Sys() any            { return nil }
