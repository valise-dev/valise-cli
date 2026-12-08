package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/term"
)

// maxSecret bounds the length of a secret typed for env_vars, in bytes.
const maxSecret = 4096

// errNoTerminal is returned when a secret is read without a terminal.
var errNoTerminal = errors.New("standard input is not a terminal")

// secretTerminal returns how unpack reads a secret from the terminal of
// stdin: save saves the state of the terminal, on the calling goroutine,
// before the read starts, and returns what puts it back; read reads one
// line without echo (term.ReadPassword). ReadPassword turns echo back on
// only when it returns, and unpack does not wait for it after a signal:
// it restores the state saved before. Without a terminal both fail.
func secretTerminal(stdin io.Reader) (save func() (restore func(), err error), read func() (string, error)) {
	noTerminal := func() (func(), error) { return nil, errNoTerminal }
	noRead := func() (string, error) { return "", errNoTerminal }
	f, ok := stdin.(*os.File)
	if !ok || !isTerminal(f) {
		return noTerminal, noRead
	}
	fd, ok := fdOf(f)
	if !ok {
		return noTerminal, noRead
	}
	save = func() (func(), error) {
		state, err := term.GetState(fd)
		if err != nil {
			return nil, fmt.Errorf("read the terminal state: %w", err)
		}
		return func() {
			// Best effort: nothing else can be done when the terminal
			// cannot be restored, and unpack is exiting.
			_ = term.Restore(fd, state)
		}, nil
	}
	read = func() (string, error) {
		b, err := term.ReadPassword(fd)
		if err != nil {
			return "", fmt.Errorf("read the secret: %w", err)
		}
		if len(b) > maxSecret {
			return "", fmt.Errorf("the secret is longer than %d bytes", maxSecret)
		}
		return string(b), nil
	}
	return save, read
}

// notifyQuitSignals delivers SIGQUIT and SIGHUP to the returned channel
// until stop is called, while unpack waits for a secret with echo off, so
// that it can turn echo back on before it exits.
func notifyQuitSignals() (ch <-chan os.Signal, stop func()) {
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGQUIT, syscall.SIGHUP)
	return c, func() { signal.Stop(c) }
}
