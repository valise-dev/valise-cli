//go:build linux || darwin

package platform

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
	"testing"
)

// pipe returns a pipe closed at the end of the test.
func pipe(t *testing.T) (r, w *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Both ends only serve the test: a failure to close them changes nothing.
		_ = r.Close()
		_ = w.Close()
	})
	return r, w
}

func TestExitSignal(t *testing.T) {
	t.Parallel()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skipf("no sh: %v", err)
	}
	run := func(script string) error {
		return OSSystem{}.Run(t.Context(), nil, io.Discard, io.Discard, sh, "-c", script)
	}
	if sig, ok := ExitSignal(run("kill -TERM $$")); !ok || sig != syscall.SIGTERM {
		t.Errorf("ExitSignal(killed by SIGTERM) = %v, %v; want SIGTERM, true", sig, ok)
	}
	if sig, ok := ExitSignal(run("exit 3")); ok {
		t.Errorf("ExitSignal(exit 3) = %v, true; want false", sig)
	}
	if sig, ok := ExitSignal(errors.New("exit status 1")); ok {
		t.Errorf("ExitSignal(plain error) = %v, true; want false", sig)
	}
	if _, ok := ExitSignal(nil); ok {
		t.Error("ExitSignal(nil) = true, want false")
	}
}

// TestOSSystemRunTerminatesOnCancel checks that the program run gets
// SIGTERM when the context of Run is done, and that Run waits for it.
func TestOSSystemRunTerminatesOnCancel(t *testing.T) {
	t.Parallel()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skipf("no sh: %v", err)
	}
	r, w := pipe(t)
	// The shell waits for a line on in, which never comes.
	in, _ := pipe(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- OSSystem{}.Run(ctx, in, w, io.Discard, sh, "-c", "echo ready; read line")
	}()
	if _, err := bufio.NewReader(r).ReadString('\n'); err != nil {
		t.Fatalf("read the output of the program: %v", err)
	}
	cancel()
	err = <-done
	if sig, ok := ExitSignal(err); !ok || sig != syscall.SIGTERM {
		t.Errorf("Run() after cancel = %v; want the program ended by SIGTERM", err)
	}
}

// TestOSSystemRunCancelledExitStatus checks that Run reports how the
// program ended after SIGTERM: no error when it handled the signal and
// exited 0, its exit status otherwise.
func TestOSSystemRunCancelledExitStatus(t *testing.T) {
	t.Parallel()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skipf("no sh: %v", err)
	}
	tests := []struct {
		name string
		// exit is the status the program exits with on SIGTERM.
		exit string
		// wantExit is the exit code of the *exec.ExitError wanted; 0
		// wants no error.
		wantExit int
	}{
		{name: "exits 0 on SIGTERM", exit: "0"},
		{name: "exits 3 on SIGTERM", exit: "3", wantExit: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r, w := pipe(t)
			// The shell waits for a line on in, which never comes.
			in, _ := pipe(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				done <- OSSystem{}.Run(ctx, in, w, io.Discard, sh, "-c", "trap 'exit "+tt.exit+"' TERM; echo ready; read line")
			}()
			if _, err := bufio.NewReader(r).ReadString('\n'); err != nil {
				t.Fatalf("read the output of the program: %v", err)
			}
			cancel()
			err := <-done
			if tt.wantExit == 0 {
				if err != nil {
					t.Errorf("Run() after cancel = %v; want nil for a program that exits 0", err)
				}
				return
			}
			exitErr, ok := errors.AsType[*exec.ExitError](err)
			if !ok || exitErr.ExitCode() != tt.wantExit {
				t.Errorf("Run() after cancel = %v; want exit status %d", err, tt.wantExit)
			}
		})
	}
}
