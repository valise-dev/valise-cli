package cli

// This file is the terminal shell of the interactive checklist of valise
// pack and init: raw mode, keys and drawing, around the state machine of
// checklist.go. It uses golang.org/x/term only, on purpose: no terminal
// library that runs programs from PATH or does work when valise starts.

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"
)

// escapeTimeout is how long a lone Esc waits for the rest of an escape
// sequence (an arrow key) before it counts as Esc.
const escapeTimeout = 50 * time.Millisecond

// defaultWidth and defaultWindow are the width of a line and the rows of
// items when the terminal does not report its size. chromeRows are the
// lines around the items: title, help, position, and one left free.
const (
	defaultWidth  = 80
	defaultWindow = 10
	chromeRows    = 4
)

// Escape sequences of the shell: hide and show the cursor, and clear from
// the cursor to the end of the screen.
const (
	ansiHideCursor = "\x1b[?25l"
	ansiShowCursor = "\x1b[?25h"
	ansiClearDown  = "\x1b[J"
)

// terminalReviewer is the packReviewer of a terminal: it reads keys from
// in, in raw mode, and draws on out.
//
// Once it has asked a question, a goroutine of its own reads in until the
// process ends: nothing else in the process may read in after that, and
// any later question must go through the reviewer. pack and init ask nothing
// else once the first question is asked.
type terminalReviewer struct {
	in  io.Reader
	out io.Writer
	// signals receives SIGINT and SIGTERM while a question is asked. nil
	// means none is received.
	signals func() (ch <-chan os.Signal, stop func())
	// makeRaw puts the terminal of in in raw mode and returns what
	// restores it. nil leaves it as it is (tests).
	makeRaw func() (restore func(), err error)
	// size returns the width and height of the terminal of out. nil, or an
	// error, means unknown.
	size func() (width, height int, err error)
	// styled shows the row under the cursor in reverse video (NO_COLOR
	// unset).
	styled bool

	// chunks delivers what is read from in, each read with its time, from
	// the goroutine started by the first question; it is closed when a
	// read fails, after readErr is set.
	chunks    chan inputChunk
	readErr   error
	readStart sync.Once
}

// inputChunk is what one read of in returned, and when.
type inputChunk struct {
	b  []byte
	at time.Time
}

// terminalReviewerFor returns the reviewer of stdin and stdout when both
// are terminals (isTerminal, platform.IsTerminal outside tests), else nil.
// A terminal with TERM=dumb gets nil too: it cannot redraw in place, and
// the plain-text review of pack suits it.
func terminalReviewerFor(stdin io.Reader, stdout io.Writer, isTerminal func(*os.File) bool,
	getenv func(string) string, signals func() (<-chan os.Signal, func()),
) packReviewer {
	in, ok := stdin.(*os.File)
	if !ok || !isTerminal(in) {
		return nil
	}
	out, ok := stdout.(*os.File)
	if !ok || !isTerminal(out) || getenv("TERM") == "dumb" {
		return nil
	}
	inFd, ok := fdOf(in)
	if !ok {
		return nil
	}
	outFd, ok := fdOf(out)
	if !ok {
		return nil
	}
	return &terminalReviewer{
		in: in, out: out, signals: signals,
		makeRaw: func() (func(), error) {
			state, err := term.MakeRaw(inFd)
			if err != nil {
				return nil, fmt.Errorf("set the terminal in raw mode: %w", err)
			}
			return func() {
				// Best effort: there is nothing else to do when the terminal
				// cannot be restored, and the error of the question, if any,
				// matters more.
				_ = term.Restore(inFd, state)
			}, nil
		},
		size:   func() (int, int, error) { return term.GetSize(outFd) },
		styled: getenv("NO_COLOR") == "",
	}
}

// fdOf returns the descriptor of f as an int, which golang.org/x/term
// takes.
func fdOf(f *os.File) (int, bool) {
	fd := f.Fd()
	if fd > math.MaxInt32 {
		return 0, false
	}
	return int(fd), true
}

// SelectTools shows options as a checklist titled title, each checked
// unless its Off is set:
// arrows or j/k move, space or x toggles, a toggles all, enter confirms,
// esc, q or Ctrl-C cancel. The list scrolls when it does not fit; it is
// redrawn after each key, at the size the terminal has then, and cleared
// when the checklist ends.
func (r *terminalReviewer) SelectTools(title string, options []toolOption) ([]string, error) {
	c := newChecklist(options)
	err := r.session(func(s *session) error {
		// The list is cleared however the checklist ends, a signal
		// included, so that what pack prints next starts on a clean line.
		defer s.clear()
		var dec keyDecoder
		changed := true
		for {
			width, window, height := r.layout(len(options), hasNotes(options))
			if changed {
				s.draw(fitHeight(c.view(title, width, window, r.styled), height))
			}
			events, err := s.next(&dec)
			if err != nil {
				return err
			}
			changed = len(events) > 0
			for _, e := range events {
				k, ok := checklistKeyOf(e)
				if !ok {
					continue
				}
				c.update(k, window)
				if c.cancelled {
					return errReviewCancelled
				}
				if c.done {
					return nil
				}
			}
		}
	})
	if err != nil {
		return nil, err
	}
	return c.selected(), nil
}

// Confirm asks question with a one-key answer, no by default: y is yes,
// n or enter no, and a lone esc, q or Ctrl-C cancel. Other keys, arrows
// and escape sequences are ignored, and so is a read of several bytes
// that is not an escape sequence, such as pasted text: pasting "yes" does
// not answer.
func (r *terminalReviewer) Confirm(question string) (bool, error) {
	yes := false
	err := r.session(func(s *session) error {
		s.write(question + " [y/N] ")
		var dec keyDecoder
		for {
			b, err := s.nextBytes(dec.waiting())
			if err != nil {
				// End the question line before the error is printed.
				s.write("\r\n")
				return err
			}
			var events []keyEvent
			if b == nil {
				events = dec.flush()
			} else {
				events = dec.feed(b)
				if len(b) > 1 {
					// An escape sequence, or pasted text: never an answer.
					continue
				}
			}
			for _, e := range events {
				y, cancel, ok := confirmAnswer(e)
				if !ok {
					continue
				}
				if y {
					s.write("yes\r\n")
				} else {
					s.write("no\r\n")
				}
				if cancel {
					return errReviewCancelled
				}
				yes = y
				return nil
			}
		}
	})
	if err != nil {
		return false, err
	}
	return yes, nil
}

// layout returns the width of a line, the rows of items the checklist of
// n items gets and the height of the terminal (0 when unknown). With a
// known size, the items take what the title, help and position lines,
// and the line of a note when notes is true, leave, at least one row;
// defaultWindow otherwise.
func (r *terminalReviewer) layout(n int, notes bool) (width, window, height int) {
	width, window = defaultWidth, defaultWindow
	chrome := chromeRows
	if notes {
		chrome++
	}
	if r.size != nil {
		if w, h, err := r.size(); err == nil && w > 0 && h > 0 {
			// The last column is left empty, so that no line wraps.
			width, height = w-1, h
			window = max(h-chrome, 1)
		}
	}
	return width, max(min(n, window), 1), height
}

// fitHeight drops the first lines that do not fit a terminal of height
// rows, so that drawing never scrolls it and the list can be redrawn in
// place. height 0 (unknown) keeps every line.
func fitHeight(lines []string, height int) []string {
	if height > 0 && len(lines) > height {
		return lines[len(lines)-height:]
	}
	return lines
}

// session is one question asked with the terminal in raw mode.
type session struct {
	r *terminalReviewer
	// start is when the question was asked: what was read before it is
	// dropped.
	start time.Time
	// caught receives SIGINT and SIGTERM; nil when none can arrive.
	caught <-chan os.Signal
	// lines is how many lines draw last wrote.
	lines int
	err   error
}

// session runs ask with what was typed before dropped, SIGINT and SIGTERM
// caught, the terminal in raw mode and the cursor hidden. Both are
// restored when ask returns, also on a signal, which ends ask with its
// failure (exit 130 or 143, nothing written), and on a panic. A signal
// caught while ask completed ends the session with that failure too.
func (r *terminalReviewer) session(ask func(*session) error) (err error) {
	// Only what is typed after the question answers it: the terminal
	// input is flushed, and what the reading goroutine read before now is
	// dropped by nextBytes.
	flushTerminalInput(r.in)
	s := &session{r: r, start: time.Now()}
	if r.signals != nil {
		ch, stop := r.signals()
		defer stop()
		s.caught = ch
	}
	if r.makeRaw != nil {
		restore, err := r.makeRaw()
		if err != nil {
			return fmt.Errorf("review: %w", err)
		}
		defer restore()
	}
	s.write(ansiHideCursor)
	defer func() {
		s.write(ansiShowCursor)
		if err == nil {
			err = s.err
		}
	}()
	err = ask(s)
	if sig := received(s.caught); sig != nil {
		return signalFailure(sig, "nothing was written")
	}
	return err
}

// write writes text, keeping the first error.
func (s *session) write(text string) {
	if s.err != nil {
		return
	}
	if _, err := io.WriteString(s.r.out, text); err != nil {
		s.err = fmt.Errorf("write output: %w", err)
	}
}

// draw replaces what draw wrote last with lines.
func (s *session) draw(lines []string) {
	var b strings.Builder
	s.erase(&b)
	b.WriteString(joinLines(lines))
	s.lines = len(lines)
	s.write(b.String())
}

// clear removes what draw wrote last, leaving the cursor where it began.
func (s *session) clear() {
	var b strings.Builder
	s.erase(&b)
	s.lines = 0
	s.write(b.String())
}

// erase adds to b what moves the cursor back to the start of the lines
// draw wrote and clears them.
func (s *session) erase(b *strings.Builder) {
	if s.lines == 0 {
		return
	}
	b.WriteString("\r")
	if s.lines > 1 {
		fmt.Fprintf(b, "\x1b[%dA", s.lines-1)
	}
	b.WriteString(ansiClearDown)
}

// next returns the events of the next bytes typed, decoded by dec. A
// lone Esc becomes an event when nothing follows it within escapeTimeout.
func (s *session) next(dec *keyDecoder) ([]keyEvent, error) {
	b, err := s.nextBytes(dec.waiting())
	if err != nil {
		return nil, err
	}
	if b == nil {
		return dec.flush(), nil
	}
	return dec.feed(b), nil
}

// nextBytes returns the next bytes typed after the session started. With
// wait, it returns nil when none come within escapeTimeout. A signal
// returns its failure; the end of input cancels the question, and any
// other read error fails it.
func (s *session) nextBytes(wait bool) ([]byte, error) {
	if err := s.err; err != nil {
		return nil, err
	}
	var timeout <-chan time.Time
	if wait {
		timer := time.NewTimer(escapeTimeout)
		defer timer.Stop()
		timeout = timer.C
	}
	chunks := s.r.input()
	for {
		select {
		case sig := <-s.caught:
			return nil, signalFailure(sig, "nothing was written")
		case c, ok := <-chunks:
			if !ok {
				return nil, s.r.inputEnd()
			}
			if c.at.Before(s.start) {
				continue
			}
			return c.b, nil
		case <-timeout:
			return nil, nil
		}
	}
}

// input returns the channel of what is read from in, starting the
// goroutine that reads it on the first call.
func (r *terminalReviewer) input() <-chan inputChunk {
	r.readStart.Do(func() {
		r.chunks = make(chan inputChunk, 16)
		go func() {
			buf := make([]byte, 256)
			for {
				n, err := r.in.Read(buf)
				if n > 0 {
					r.chunks <- inputChunk{b: append([]byte(nil), buf[:n]...), at: time.Now()}
				}
				if err != nil {
					r.readErr = err
					close(r.chunks)
					return
				}
			}
		}()
	})
	return r.chunks
}

// inputEnd returns why the input ended, once its channel is closed: the
// end of input cancels the question; any other error fails it.
func (r *terminalReviewer) inputEnd() error {
	if errors.Is(r.readErr, io.EOF) || errors.Is(r.readErr, io.ErrClosedPipe) {
		return errReviewCancelled
	}
	return fmt.Errorf("read the keys: %w", r.readErr)
}
