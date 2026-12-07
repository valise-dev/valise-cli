package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/valise-dev/valise-cli/internal/platform"
)

// driveReviewer runs ask on a terminalReviewer whose input is keys,
// written to a pipe that stays open until ask returns, as a terminal
// would, one write (one read) per part separated by "|", and whose output
// is discarded into a buffer.
func driveReviewer(t *testing.T, keys string, signals func() (<-chan os.Signal, func()), ask func(*terminalReviewer) error) error {
	t.Helper()
	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pr.Close() })
	go func() {
		// The pipe is closed when the question ends; a write to a closed
		// pipe only fails.
		for _, part := range strings.Split(keys, "|") {
			if _, err := pw.Write([]byte(part)); err != nil {
				return
			}
		}
	}()
	out := &syncBuffer{}
	r := &terminalReviewer{in: pr, out: out, signals: signals}
	done := make(chan error, 1)
	go func() { done <- ask(r) }()
	select {
	case err := <-done:
		_ = pw.Close()
		return err
	case <-time.After(10 * time.Second):
		t.Fatalf("the question did not end; output:\n%q", out.String())
		return nil
	}
}

func TestTerminalReviewerSelectTools(t *testing.T) {
	options := []toolOption{{ID: "jq", Label: "jq"}, {ID: "node", Label: "node"}, {ID: "redis", Label: "redis"}}
	tests := []struct {
		name string
		keys string
		want []string
		err  error
	}{
		{"enter keeps all", "\r", []string{"jq", "node", "redis"}, nil},
		{"space unchecks", "j \r", []string{"jq", "redis"}, nil},
		{"x unchecks", "jjx\r", []string{"jq", "node"}, nil},
		{"unknown keys ignored", "/zé\x1b[1;5Cj \r", []string{"jq", "redis"}, nil},
		{"arrows", "\x1b[B\x1bOB\x1b[A \r", []string{"jq", "redis"}, nil},
		{"a unchecks all", "a\r", []string{}, nil},
		{"esc cancels", "j \x1b", nil, errReviewCancelled},
		{"q cancels", "q", nil, errReviewCancelled},
		{"ctrl-c cancels", "\x03", nil, errReviewCancelled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			err := driveReviewer(t, tt.keys, nil, func(r *terminalReviewer) error {
				var err error
				got, err = r.SelectTools("Tools", options)
				return err
			})
			if !errors.Is(err, tt.err) {
				t.Fatalf("error = %v, want %v", err, tt.err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("selected = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTerminalReviewerConfirm(t *testing.T) {
	tests := []struct {
		name string
		keys string
		want bool
		err  error
	}{
		{"enter is no", "\r", false, nil},
		{"n is no", "n", false, nil},
		{"y is yes", "y", true, nil},
		{"other keys ignored", "z|1| |Y", true, nil},
		{"arrow does not cancel", "\x1b[D|y", true, nil},
		{"split arrow does not cancel", "\x1b|[A|n", false, nil},
		{"pasted text ignored", "hey|yes|n", false, nil},
		{"q cancels", "q", false, errReviewCancelled},
		{"esc cancels", "\x1b", false, errReviewCancelled},
		{"ctrl-c cancels", "\x03", false, errReviewCancelled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got bool
			err := driveReviewer(t, tt.keys, nil, func(r *terminalReviewer) error {
				var err error
				got, err = r.Confirm("Write valise.toml?")
				return err
			})
			if !errors.Is(err, tt.err) {
				t.Fatalf("error = %v, want %v", err, tt.err)
			}
			if got != tt.want {
				t.Errorf("answer = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestTerminalReviewerFor(t *testing.T) {
	t.Parallel()
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := devNull.Close(); err != nil {
			t.Error(err)
		}
	})
	always := func(*os.File) bool { return true }
	term := func(value string) func(string) string {
		return func(key string) string {
			if key == "TERM" {
				return value
			}
			return ""
		}
	}
	tests := []struct {
		name       string
		in         io.Reader
		out        io.Writer
		isTerminal func(*os.File) bool
		term       string
		want       bool
	}{
		{"terminal", devNull, devNull, always, "xterm-256color", true},
		{"TERM=dumb", devNull, devNull, always, "dumb", false},
		{"not a terminal", devNull, devNull, platform.IsTerminal, "xterm", false},
		{"not a file", strings.NewReader(""), io.Discard, always, "xterm", false},
		{"stdout not a file", devNull, io.Discard, always, "xterm", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := terminalReviewerFor(tt.in, tt.out, tt.isTerminal, term(tt.term), nil)
			if got := r != nil; got != tt.want {
				t.Errorf("reviewer = %v, want one: %t", r, tt.want)
			}
		})
	}
}

func TestTerminalReviewerSignalBeforeListening(t *testing.T) {
	// A signal caught while the question completes stops pack all the
	// same.
	signals := func() (<-chan os.Signal, func()) {
		ch := make(chan os.Signal, 1)
		ch <- syscall.SIGTERM
		return ch, func() {}
	}
	err := driveReviewer(t, "y", signals, func(r *terminalReviewer) error {
		_, err := r.Confirm("Write valise.toml?")
		return err
	})
	if code := report(err, io.Discard); code != ExitTerminated {
		t.Errorf("error = %v (exit %d), want exit %d", err, code, ExitTerminated)
	}
}

// syncBuffer is a bytes.Buffer safe for the form goroutine to write while
// the test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *syncBuffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Len()
}

func TestTerminalReviewerSignals(t *testing.T) {
	// Not parallel: it sends real signals to the test process.
	tests := []struct {
		sig  syscall.Signal
		code int
	}{
		{syscall.SIGINT, ExitInterrupted},
		{syscall.SIGTERM, ExitTerminated},
	}
	for _, tt := range tests {
		t.Run(tt.sig.String(), func(t *testing.T) {
			// Keeps the signals from ending the test process before and
			// after the reviewer listens to them.
			guard := make(chan os.Signal, 16)
			signal.Notify(guard, syscall.SIGINT, syscall.SIGTERM)
			defer signal.Stop(guard)

			pr, pw := io.Pipe()
			// Closing a pipe never fails.
			defer func() { _ = pw.Close() }()
			out := &syncBuffer{}
			r := &terminalReviewer{in: pr, out: out, signals: notifySignals}
			done := make(chan error, 1)
			go func() {
				_, err := r.Confirm("Write valise.toml?")
				done <- err
			}()
			// Send the signal once the question is drawn, until it ends.
			tick := time.NewTicker(20 * time.Millisecond)
			defer tick.Stop()
			deadline := time.After(10 * time.Second)
			var err error
		wait:
			for {
				select {
				case err = <-done:
					break wait
				case <-tick.C:
					if out.Len() > 0 {
						if kerr := syscall.Kill(os.Getpid(), tt.sig); kerr != nil {
							t.Fatal(kerr)
						}
					}
				case <-deadline:
					t.Fatal("the question did not end on the signal")
				}
			}
			if code := report(err, io.Discard); code != tt.code {
				t.Errorf("error = %v (exit %d), want exit %d", err, code, tt.code)
			}
		})
	}
}

func TestTerminalReviewerDrawing(t *testing.T) {
	options := []toolOption{{ID: "a", Label: "alpha"}, {ID: "b", Label: "beta"}, {ID: "c", Label: "gamma"}}
	pr, pw := io.Pipe()
	defer func() { _ = pr.Close() }()
	out := &syncBuffer{}
	restored := false
	r := &terminalReviewer{
		in: pr, out: out, styled: true,
		makeRaw: func() (func(), error) { return func() { restored = true }, nil },
		size:    func() (int, int, error) { return 20, 6, nil },
	}
	go func() {
		// One write per key, so that the list is drawn after each.
		for _, k := range []string{"j", "\r"} {
			if _, err := pw.Write([]byte(k)); err != nil {
				return
			}
		}
	}()
	got, err := r.SelectTools("Tools to write to valise.toml", options)
	if err != nil || !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Fatalf("SelectTools = %q, %v", got, err)
	}
	if !restored {
		t.Error("the terminal was not restored")
	}
	s := out.String()
	// Six rows leave two for items: the list scrolls, lines are cut to 19
	// characters, the cursor row is in reverse video, and the list is
	// cleared at the end.
	for _, want := range []string{
		ansiHideCursor,
		"Tools to write to …\r\nspace toggle · a a…\r\n" + ansiReverse + "> [x] alpha" + ansiReset + "\r\n  [x] beta\r\n  1-2 of 3",
		"\r\x1b[4A\x1b[J",
		"  [x] alpha\r\n" + ansiReverse + "> [x] beta" + ansiReset,
		ansiShowCursor,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("output does not contain %q:\n%q", want, s)
		}
	}
	if !strings.HasSuffix(s, "\r\x1b[4A\x1b[J"+ansiShowCursor) {
		t.Errorf("output does not end clearing the list:\n%q", s)
	}
}

// failingReader fails every read with err.
type failingReader struct{ err error }

func (f failingReader) Read([]byte) (int, error) { return 0, f.err }

func TestTerminalReviewerInputEnd(t *testing.T) {
	t.Parallel()
	options := []toolOption{{ID: "jq", Label: "jq"}}
	tests := []struct {
		name   string
		in     io.Reader
		cancel bool
	}{
		{"end of input cancels", strings.NewReader(""), true},
		{"read error fails", failingReader{syscall.EIO}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := &terminalReviewer{in: tt.in, out: io.Discard}
			_, err := r.SelectTools("Tools", options)
			if tt.cancel {
				if !errors.Is(err, errReviewCancelled) {
					t.Errorf("error = %v, want cancelled", err)
				}
				return
			}
			if !errors.Is(err, syscall.EIO) || errors.Is(err, errReviewCancelled) || report(err, io.Discard) != ExitError {
				t.Errorf("error = %v, want the read error with exit 1", err)
			}
			if _, err := r.Confirm("Write?"); !errors.Is(err, syscall.EIO) {
				t.Errorf("Confirm error = %v, want the read error", err)
			}
		})
	}
}

func TestTerminalReviewerPanicRestores(t *testing.T) {
	t.Parallel()
	out := &syncBuffer{}
	restored := false
	r := &terminalReviewer{
		in: strings.NewReader(""), out: out,
		makeRaw: func() (func(), error) { return func() { restored = true }, nil },
	}
	func() {
		defer func() {
			if p := recover(); p != "boom" {
				t.Errorf("recovered %v, want the panic", p)
			}
		}()
		_ = r.session(func(*session) error { panic("boom") })
	}()
	if !restored || !strings.HasSuffix(out.String(), ansiShowCursor) {
		t.Errorf("after a panic: restored %t, output %q; want the terminal restored and the cursor shown", restored, out.String())
	}
}
