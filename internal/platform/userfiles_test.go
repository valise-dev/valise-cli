//go:build unix

package platform

import (
	"os"
	"path/filepath"
	"slices"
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

func TestUserFilesSymlink(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	files := UserFiles{}
	rc := filepath.Join(dir, ".bashrc")
	if err := files.Symlink("/src/one", rc); err != nil {
		t.Fatal(err)
	}
	// Over a link and over a regular file: replaced in one step.
	if err := files.Symlink("/src/two", rc); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(rc); err != nil || got != "/src/two" {
		t.Errorf("Readlink() = %q, %v; want /src/two", got, err)
	}
	plain := filepath.Join(dir, "plain")
	if err := os.WriteFile(plain, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := files.Symlink("/src/three", plain); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(plain); err != nil || got != "/src/three" {
		t.Errorf("Readlink() = %q, %v; want /src/three", got, err)
	}
	// Over a directory: an error, and no temporary link is left.
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := files.Symlink("/src/four", sub); err == nil {
		t.Error("Symlink() over a directory: no error")
	}
	assertOnly(t, dir, ".bashrc", "plain", "sub")
}

func TestUserFilesCopyFileAtomic(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	files := UserFiles{}
	src := filepath.Join(dir, "src")
	if err := os.WriteFile(src, []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "dst")
	if err := files.CopyFileAtomic(src, dst, 0o640, 6); err != nil {
		t.Fatal(err)
	}
	got, err := files.ReadFile(dst)
	if err != nil || string(got) != "hello\n" {
		t.Errorf("copy = %q, %v; want hello", got, err)
	}
	if info, err := os.Lstat(dst); err != nil || info.Mode() != 0o640 {
		t.Errorf("mode = %v, %v; want 0640", info.Mode(), err)
	}
	// Too large: nothing written, the old copy kept.
	if err := files.CopyFileAtomic(src, dst, 0o600, 5); err == nil || !strings.Contains(err.Error(), "larger than 5 bytes") {
		t.Errorf("CopyFileAtomic() of a large file error = %v, want larger than 5 bytes", err)
	}
	// A link as source: refused, never followed.
	link := filepath.Join(dir, "link")
	if err := os.Symlink("src", link); err != nil {
		t.Fatal(err)
	}
	if err := files.CopyFileAtomic(link, dst, 0o600, 100); err == nil {
		t.Error("CopyFileAtomic() from a link: no error")
	}
	assertOnly(t, dir, "dst", "link", "src")
	if got, _ := files.ReadFile(dst); string(got) != "hello\n" {
		t.Errorf("copy after failures = %q, want hello", got)
	}
}

func TestUserFilesRenameTempAndReadDir(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	files := UserFiles{}
	tmp, err := files.MkdirTemp(dir, ".dotfiles.valise-*")
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(tmp); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("MkdirTemp() mode = %v, %v; want 0700", info.Mode(), err)
	}
	for _, name := range []string{"a", "b", "c"} {
		if err := os.WriteFile(filepath.Join(tmp, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	names, err := files.ReadDir(tmp, 2)
	if err != nil || len(names) != 2 {
		t.Errorf("ReadDir(n=2) = %q, %v; want 2 names", names, err)
	}
	dest := filepath.Join(dir, ".dotfiles")
	if err := files.Rename(tmp, dest); err != nil {
		t.Fatal(err)
	}
	names, err = files.ReadDir(dest, 10)
	slices.Sort(names)
	if err != nil || strings.Join(names, " ") != "a b c" {
		t.Errorf("ReadDir() = %q, %v; want a b c", names, err)
	}
	empty := filepath.Join(dir, "empty")
	if err := os.Mkdir(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	if names, err := files.ReadDir(empty, 10); err != nil || len(names) != 0 {
		t.Errorf("ReadDir(empty) = %q, %v; want none", names, err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(".dotfiles", link); err != nil {
		t.Fatal(err)
	}
	if _, err := files.ReadDir(link, 10); err == nil {
		t.Error("ReadDir() of a link: no error")
	}
	if err := files.RemoveAll(dest); err != nil {
		t.Fatal(err)
	}
	assertOnly(t, dir, "empty", "link")
}

func TestUserFilesChmod(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	files := UserFiles{}
	sub := filepath.Join(dir, "sub")
	rc := filepath.Join(dir, "rc")
	kept := filepath.Join(dir, "kept")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{rc, kept} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// As git leaves them with umask 002 (os.Chmod ignores the umask).
	for p, m := range map[string]os.FileMode{sub: 0o775, rc: 0o664, kept: 0o664} {
		if err := os.Chmod(p, m); err != nil {
			t.Fatal(err)
		}
	}
	if err := files.Chmod(rc, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := files.Chmod(sub, os.ModeDir|0o755); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]os.FileMode{rc: 0o644, sub: os.ModeDir | 0o755} {
		if info, err := os.Lstat(p); err != nil || info.Mode() != want {
			t.Errorf("mode of %s = %v, %v; want %v", p, info.Mode(), err, want)
		}
	}
	// A link is never followed; a file of another type than mode tells
	// is not changed.
	link := filepath.Join(dir, "link")
	if err := os.Symlink("kept", link); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path string
		mode os.FileMode
	}{
		{link, 0o644},
		{link, os.ModeDir | 0o755},
		{kept, os.ModeDir | 0o644},
		{sub, 0o700},
		{kept, os.ModeSymlink | 0o644},
		// A mode that adds a bit is refused: the file at the path may
		// have been swapped since it was examined.
		{kept, 0o666},
		{sub, os.ModeDir | 0o775},
	} {
		if err := files.Chmod(c.path, c.mode); err == nil {
			t.Errorf("Chmod(%s, %v): no error", c.path, c.mode)
		}
	}
	if info, err := os.Lstat(kept); err != nil || info.Mode() != 0o664 {
		t.Errorf("mode of kept = %v, %v; want 0664", info.Mode(), err)
	}
	if info, err := os.Lstat(sub); err != nil || info.Mode() != os.ModeDir|0o755 {
		t.Errorf("mode of sub = %v, %v; want drwxr-xr-x", info.Mode(), err)
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	// It must not block, and the FIFO is not a regular file.
	if err := files.Chmod(fifo, 0o644); err == nil || !strings.Contains(err.Error(), "expected type") {
		t.Errorf("Chmod() of a FIFO error = %v, want not of the expected type", err)
	}
	if info, err := os.Lstat(fifo); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode of fifo = %v, %v; want 0600", info.Mode(), err)
	}
}
