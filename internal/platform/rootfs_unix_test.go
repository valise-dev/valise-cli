//go:build unix

package platform

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRootFSFIFODoesNotBlock(t *testing.T) {
	t.Parallel()
	fifo := filepath.Join(t.TempDir(), "gitconfig")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	name := strings.TrimPrefix(fifo, "/")
	if info, err := fs.Stat(RootFS{}, name); err != nil || info.Mode().IsRegular() {
		t.Fatalf("Stat = %v, %v; want a FIFO", info, err)
	}
	done := make(chan fs.FileMode, 1)
	go func() {
		f, err := RootFS{}.Open(name)
		if err != nil {
			done <- 0
			return
		}
		defer func() { _ = f.Close() }()
		info, err := f.Stat()
		if err != nil {
			done <- 0
			return
		}
		done <- info.Mode()
	}()
	select {
	case mode := <-done:
		if mode&fs.ModeNamedPipe == 0 {
			t.Errorf("mode of the opened FIFO = %v, want a named pipe", mode)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Open blocked on a FIFO")
	}
}

func TestRootFSRegularFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte("[user]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := fs.ReadFile(RootFS{}, strings.TrimPrefix(path, "/"))
	if err != nil || string(data) != "[user]\n" {
		t.Errorf("ReadFile = %q, %v", data, err)
	}
	if _, err := (RootFS{}).Open(strings.TrimPrefix(path, "/") + "-missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Open of a missing file = %v, want ErrNotExist", err)
	}
	if _, err := (RootFS{}).Open("/abs"); !errors.Is(err, fs.ErrInvalid) {
		t.Errorf("Open of an invalid path = %v, want ErrInvalid", err)
	}
}
