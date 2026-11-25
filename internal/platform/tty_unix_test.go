//go:build linux || darwin

package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsTerminal(t *testing.T) {
	t.Parallel()
	pipeR, pipeW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = pipeR.Close() // test cleanup: nothing to report
		_ = pipeW.Close() // test cleanup: nothing to report
	})
	regular, err := os.Create(filepath.Join(t.TempDir(), "file"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = regular.Close() }) // test cleanup: nothing to report
	files := map[string]*os.File{"pipe": pipeR, "regular file": regular}
	if devNull, err := os.Open(os.DevNull); err == nil {
		t.Cleanup(func() { _ = devNull.Close() }) // test cleanup: nothing to report
		files["/dev/null"] = devNull
	} else {
		t.Logf("skipping /dev/null: %v", err)
	}
	for name, f := range files {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if IsTerminal(f) {
				t.Errorf("IsTerminal(%s) = true, want false", name)
			}
			if err := FlushInput(f); err == nil {
				t.Errorf("FlushInput(%s) = nil, want an error: it is not a terminal", name)
			}
		})
	}
}

func TestIsTerminalClosedFile(t *testing.T) {
	t.Parallel()
	f, err := os.Create(filepath.Join(t.TempDir(), "file"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if IsTerminal(f) {
		t.Error("IsTerminal(closed file) = true, want false")
	}
}
