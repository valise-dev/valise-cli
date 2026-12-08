//go:build unix

package platform

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestUserFilesWriteFileAtomic(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	rc := filepath.Join(dir, ".bashrc")
	files := UserFiles{}
	if err := files.WriteFileAtomic(rc, []byte("one\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := files.WriteFileAtomic(rc, []byte("two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := files.ReadFile(rc)
	if err != nil || string(got) != "two\n" {
		t.Errorf("ReadFile() = %q, %v; want two", got, err)
	}
	info, err := os.Stat(rc)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, %v; want 0600", info.Mode(), err)
	}
	if uid, ok := files.Owner(info); !ok || int(uid) != os.Getuid() {
		t.Errorf("Owner() = %d, %v; want %d", uid, ok, os.Getuid())
	}
	assertOnly(t, dir, ".bashrc")

	// A rename over a directory fails: the temporary file is removed.
	sub := filepath.Join(dir, "sub")
	if err := files.MkdirAll(filepath.Join(sub, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	err = files.WriteFileAtomic(sub, []byte("secret-data"), 0o600)
	if err == nil || strings.Contains(err.Error(), "secret-data") {
		t.Errorf("WriteFileAtomic() over a directory error = %v, want one without the data", err)
	}
	assertOnly(t, dir, ".bashrc", "sub")
}

// assertOnly checks that dir holds exactly names.
func assertOnly(t *testing.T, dir string, names ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if strings.Join(got, " ") != strings.Join(names, " ") {
		t.Errorf("%s holds %q, want %q", dir, got, names)
	}
}

func TestUserFilesLinksAndSpecialFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(dir, "rc")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink("rc", link); err != nil {
		t.Fatal(err)
	}
	files := UserFiles{}
	if got, err := files.Readlink(link); err != nil || got != "rc" {
		t.Errorf("Readlink() = %q, %v; want rc", got, err)
	}
	if _, err := files.ReadFile(link); err == nil {
		t.Error("ReadFile() of a symbolic link: no error")
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	// It must not block.
	if _, err := files.ReadFile(fifo); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("ReadFile() of a FIFO error = %v, want not a regular file", err)
	}
}
