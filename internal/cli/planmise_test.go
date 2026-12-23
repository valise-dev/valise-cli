package cli

import (
	"errors"
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/valise-dev/valise-cli/internal/platform"
)

// linkedFiles is a fileReader whose Stat follows links: a path in links
// resolves to its target, which must be in modes to exist.
type linkedFiles struct {
	modes map[string]fs.FileMode
	links map[string]string
}

func (f linkedFiles) Lstat(path string) (fs.FileInfo, error) {
	if _, ok := f.links[path]; ok {
		return fakeFileInfo{name: filepath.Base(path), mode: fs.ModeSymlink | 0o777}, nil
	}
	return f.Stat(path)
}

func (f linkedFiles) Stat(path string) (fs.FileInfo, error) {
	if target, ok := f.links[path]; ok {
		path = target
	}
	mode, ok := f.modes[path]
	if !ok {
		return nil, &fs.PathError{Op: "stat", Path: path, Err: fs.ErrNotExist}
	}
	return fakeFileInfo{name: filepath.Base(path), mode: mode}, nil
}

func (linkedFiles) ReadFile(path string) ([]byte, error) {
	return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
}

func TestMiseLocatorBrew(t *testing.T) {
	t.Parallel()
	const (
		brew   = "/opt/homebrew/bin/brew"
		mise   = "/opt/homebrew/bin/mise"
		target = "/opt/homebrew/Cellar/mise/2026.12.0/bin/mise"
	)
	tests := []struct {
		name     string
		files    linkedFiles
		wantPath string
	}{
		{name: "regular executable", files: linkedFiles{modes: map[string]fs.FileMode{mise: 0o755}}, wantPath: mise},
		{
			name:     "link to an executable",
			files:    linkedFiles{modes: map[string]fs.FileMode{target: 0o755}, links: map[string]string{mise: target}},
			wantPath: mise,
		},
		{name: "dangling link", files: linkedFiles{links: map[string]string{mise: target}}},
		{
			name:  "link to a directory",
			files: linkedFiles{modes: map[string]fs.FileMode{target: fs.ModeDir | 0o755}, links: map[string]string{mise: target}},
		},
		{name: "not executable", files: linkedFiles{modes: map[string]fs.FileMode{mise: 0o644}}},
		{name: "missing", files: linkedFiles{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			l := miseLocator{files: tt.files, pm: platform.PackageManager{Name: platform.ManagerBrew, Path: brew}}
			got, err := l.FindMise()
			if tt.wantPath != "" {
				if err != nil || got != tt.wantPath {
					t.Errorf("FindMise() = %q, %v; want %q", got, err, tt.wantPath)
				}
				return
			}
			if !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("FindMise() = %q, %v; want an error wrapping fs.ErrNotExist", got, err)
			}
		})
	}
}

func TestMiseLocatorBrewUnknownPath(t *testing.T) {
	t.Parallel()
	l := miseLocator{files: linkedFiles{}, pm: platform.PackageManager{Name: platform.ManagerBrew, Path: "brew"}}
	if p := l.MiseInstallPath(); p != "" {
		t.Errorf("MiseInstallPath() = %q, want empty for a relative brew", p)
	}
	if _, err := l.FindMise(); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("FindMise() error = %v, want fs.ErrNotExist", err)
	}
}

func TestMiseLocatorInPath(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		runner commandRunner
		want   string
	}{
		{name: "found", runner: &fakeRunner{paths: map[string]string{"mise": "/home/jane/.local/bin/mise"}}, want: "/home/jane/.local/bin/mise"},
		{name: "relative", runner: &fakeRunner{paths: map[string]string{"mise": "bin/mise"}}},
		{name: "not found", runner: &fakeRunner{}},
		{name: "no runner"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := (miseLocator{runner: tt.runner}).MiseInPath(); got != tt.want {
				t.Errorf("MiseInPath() = %q, want %q", got, tt.want)
			}
		})
	}
}
