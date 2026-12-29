package platform

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/valise-dev/valise-cli/internal/locale"
)

func TestOSSystemAvailableLocales(t *testing.T) {
	t.Parallel()
	out, err := (OSSystem{}).AvailableLocales()
	var notFound *RootProgramNotFoundError
	if errors.As(err, &notFound) {
		t.Skipf("locale is not installed: %v", err)
	}
	if err != nil {
		t.Fatalf("AvailableLocales: %v", err)
	}
	if !strings.Contains(string(out), "POSIX") && !strings.Contains(string(out), "C") {
		t.Errorf("AvailableLocales = %q, want the built-in locales", out)
	}
}

// TestOSSystemLocaleCharmap asks for a locale no machine has: whatever
// charmap the system prints, it does not show the locale.
func TestOSSystemLocaleCharmap(t *testing.T) {
	t.Parallel()
	n, ok := locale.Parse("xx_XX.UTF-8")
	if !ok {
		t.Fatal("Parse failed")
	}
	out, err := (OSSystem{}).LocaleCharmap(n)
	var notFound *RootProgramNotFoundError
	if errors.As(err, &notFound) {
		t.Skipf("locale is not installed: %v", err)
	}
	if err == nil && (len(out) == 0 || locale.CharmapMatches(out, n)) {
		t.Errorf("LocaleCharmap(%s) = %q, want the character set of the C locale", n, out)
	}
}

func TestOSSystemOwnership(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("ownership is known on Linux and macOS only")
	}
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	uid, gid, ok := (OSSystem{}).Ownership(info)
	if !ok || int(uid) != os.Getuid() || int(gid) != os.Getegid() {
		t.Errorf("Ownership = %d, %d, %v, want %d, %d", uid, gid, ok, os.Getuid(), os.Getegid())
	}
	if _, _, ok := (OSSystem{}).Ownership(fakeInfo{}); ok {
		t.Error("Ownership of a FileInfo without Stat_t: ok")
	}
}

// fakeInfo is a FileInfo without system data.
type fakeInfo struct{ fs.FileInfo }

func (fakeInfo) Sys() any { return nil }
