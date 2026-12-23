package cli

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// This file is the core of the interactive checklist of valise pack: a
// state machine (checklist) and the decoder of the keys typed in raw mode
// (keyDecoder). Neither reads or writes the terminal, so both are tested
// without one; tui.go is the thin shell around them.

// checklistKey is a key of the checklist, decoded from the bytes typed.
type checklistKey int

const (
	keyUp checklistKey = iota + 1
	keyDown
	keyToggle
	keyAll
	keyConfirm
	keyCancel
)

// Bytes the checklist reads in raw mode.
const (
	byteCtrlC  = 0x03
	byteEscape = 0x1b
)

// checklistHelp is the line under the title.
const checklistHelp = "space toggle · a all · enter confirm · esc cancel"

// Escape sequences the checklist writes. Every one is a plain ANSI
// sequence, understood by any terminal valise supports.
const (
	ansiReverse = "\x1b[7m"
	ansiReset   = "\x1b[0m"
)

// checklist is the state of a checklist: its items, which are checked,
// the item under the cursor and the first item shown.
type checklist struct {
	items   []toolOption
	checked []bool
	cursor  int
	offset  int
	// done is set when the selection is confirmed, cancelled when it is
	// cancelled; either ends the checklist.
	done      bool
	cancelled bool
}

// newChecklist returns a checklist of items, each checked unless its Off
// is set, with the cursor on the first one.
func newChecklist(items []toolOption) *checklist {
	checked := make([]bool, len(items))
	for i, item := range items {
		checked[i] = !item.Off
	}
	return &checklist{items: items, checked: checked}
}

// update applies key to c, then scrolls so that the cursor stays within
// the window rows shown.
func (c *checklist) update(key checklistKey, window int) {
	n := len(c.items)
	switch key {
	case keyUp:
		c.cursor = max(c.cursor-1, 0)
	case keyDown:
		c.cursor = max(min(c.cursor+1, n-1), 0)
	case keyToggle:
		if n > 0 {
			c.checked[c.cursor] = !c.checked[c.cursor]
		}
	case keyAll:
		// Checks every item, or unchecks them all when all are checked.
		all := !c.allChecked()
		for i := range c.checked {
			c.checked[i] = all
		}
	case keyConfirm:
		c.done = true
	case keyCancel:
		c.cancelled = true
	}
	c.follow(window)
}

// allChecked reports whether every item is checked.
func (c *checklist) allChecked() bool {
	for _, on := range c.checked {
		if !on {
			return false
		}
	}
	return true
}

// follow moves the window of window rows so that it holds the cursor and
// is as full as the items allow.
func (c *checklist) follow(window int) {
	window = max(window, 1)
	if c.cursor < c.offset {
		c.offset = c.cursor
	}
	if c.cursor >= c.offset+window {
		c.offset = c.cursor - window + 1
	}
	c.offset = max(min(c.offset, len(c.items)-window), 0)
}

// selected returns the ids of the checked items, in order.
func (c *checklist) selected() []string {
	ids := make([]string, 0, len(c.items))
	for i, item := range c.items {
		if c.checked[i] {
			ids = append(ids, item.ID)
		}
	}
	return ids
}

// noteIndent starts the line of the note of the item under the cursor.
const noteIndent = "      "

// hasNotes reports whether any of items has a Note: the checklist then
// needs one more line, under the item under the cursor.
func hasNotes(items []toolOption) bool {
	for _, item := range items {
		if item.Note != "" {
			return true
		}
	}
	return false
}

// view returns the lines of c: title, help, the window rows of items from
// the first one shown, with the Note of the item under the cursor on a
// line under it, and their position when they do not all fit. Each
// line is cut to width characters. When an item has a Section, every row
// starts with its section, aligned. With styled, the row under the cursor
// is shown in reverse video; it is always marked with ">".
func (c *checklist) view(title string, width, window int, styled bool) []string {
	window = max(window, 1)
	lines := []string{truncate(title, width), truncate(checklistHelp, width)}
	if len(c.items) == 0 {
		return append(lines, truncate("  (nothing to select)", width))
	}
	sectionWidth := 0
	for _, item := range c.items {
		sectionWidth = max(sectionWidth, utf8.RuneCountInString(item.Section))
	}
	start := max(min(c.offset, len(c.items)-window), 0)
	end := min(start+window, len(c.items))
	for i := start; i < end; i++ {
		pointer, mark := "  ", "[ ]"
		if i == c.cursor {
			pointer = "> "
		}
		if c.checked[i] {
			mark = "[x]"
		}
		label := c.items[i].Label
		if sectionWidth > 0 {
			label = fmt.Sprintf("%-*s  %s", sectionWidth, c.items[i].Section, label)
		}
		line := truncate(pointer+mark+" "+label, width)
		if styled && i == c.cursor {
			line = ansiReverse + line + ansiReset
		}
		lines = append(lines, line)
		if i == c.cursor && c.items[i].Note != "" {
			lines = append(lines, truncate(noteIndent+c.items[i].Note, width))
		}
	}
	if len(c.items) > window {
		lines = append(lines, truncate(fmt.Sprintf("  %d-%d of %d", start+1, end, len(c.items)), width))
	}
	return lines
}

// truncate cuts s to width characters, ending it with "…" when it is cut.
// It counts runes: a wide character, such as a CJK one, takes two columns
// on the terminal but counts as one here.
func truncate(s string, width int) string {
	width = max(width, 1)
	if utf8.RuneCountInString(s) <= width {
		return s
	}
	runes := []rune(s)
	return string(runes[:width-1]) + "…"
}

// maxCSI bounds the bytes of a CSI sequence after "ESC [": a longer one
// is garbage and is dropped.
const maxCSI = 32

// keyEvent is what the bytes typed in raw mode decode to: an arrow, a
// lone Esc, or a plain byte. Other escape sequences decode to nothing.
type keyEvent struct {
	arrow checklistKey
	esc   bool
	b     byte
}

// checklistKeyOf returns the checklist key of e, or false when e is none.
func checklistKeyOf(e keyEvent) (checklistKey, bool) {
	switch {
	case e.arrow != 0:
		return e.arrow, true
	case e.esc:
		return keyCancel, true
	}
	return plainKey(e.b)
}

// decoderState is where a keyDecoder is in an escape sequence.
type decoderState int

const (
	stateGround decoderState = iota
	// stateEscape follows ESC.
	stateEscape
	// stateCSI follows "ESC [".
	stateCSI
	// stateSS3 follows "ESC O".
	stateSS3
)

// keyDecoder turns the bytes typed in raw mode into key events, one byte
// at a time, so that an escape sequence may arrive split across reads and
// nothing is copied again. Arrows are ESC [ A/B and ESC O A/B. Any other
// CSI sequence (ESC [, parameter and intermediate bytes 0x20-0x3f, a final
// byte 0x40-0x7e) is skipped whole; one longer than maxCSI bytes is
// dropped, and one interrupted by any other byte is abandoned and that
// byte decoded afresh. ESC followed by another byte (Alt and a key) is
// skipped with that byte. A lone ESC becomes an event only on flush.
type keyDecoder struct {
	state  decoderState
	csiLen int
}

// feed decodes b, after what came before, and returns its events.
func (d *keyDecoder) feed(b []byte) []keyEvent {
	var events []keyEvent
	for _, c := range b {
		if e, ok := d.step(c); ok {
			events = append(events, e)
		}
	}
	return events
}

// step decodes one byte.
func (d *keyDecoder) step(c byte) (keyEvent, bool) {
	switch d.state {
	case stateEscape:
		d.state = stateGround
		switch c {
		case '[':
			d.state, d.csiLen = stateCSI, 0
		case 'O':
			d.state = stateSS3
		}
		return keyEvent{}, false
	case stateSS3:
		d.state = stateGround
		if k := arrowKey(c); k != 0 {
			return keyEvent{arrow: k}, true
		}
		return keyEvent{}, false
	case stateCSI:
		switch {
		case c >= 0x40 && c <= 0x7e:
			d.state = stateGround
			if k := arrowKey(c); k != 0 && d.csiLen == 0 {
				return keyEvent{arrow: k}, true
			}
			return keyEvent{}, false
		case c >= 0x20 && c <= 0x3f:
			d.csiLen++
			if d.csiLen > maxCSI {
				d.state = stateGround
			}
			return keyEvent{}, false
		}
		// Not part of a CSI sequence: abandon it and decode c afresh.
		d.state = stateGround
	}
	if c == byteEscape {
		d.state = stateEscape
		return keyEvent{}, false
	}
	return keyEvent{b: c}, true
}

// waiting reports whether an escape sequence has started and not ended.
func (d *keyDecoder) waiting() bool { return d.state != stateGround }

// flush ends what is pending when no more bytes came: a lone ESC is an
// Esc event; an incomplete sequence is dropped.
func (d *keyDecoder) flush() []keyEvent {
	lone := d.state == stateEscape
	d.state = stateGround
	if lone {
		return []keyEvent{{esc: true}}
	}
	return nil
}

// plainKey returns the checklist key of the byte b outside an escape
// sequence.
func plainKey(b byte) (checklistKey, bool) {
	switch b {
	case 'k':
		return keyUp, true
	case 'j':
		return keyDown, true
	case ' ', 'x':
		return keyToggle, true
	case 'a':
		return keyAll, true
	case '\r', '\n':
		return keyConfirm, true
	case 'q', byteCtrlC:
		return keyCancel, true
	}
	return 0, false
}

// arrowKey returns the key of the final byte of an arrow sequence, 0 for
// any other.
func arrowKey(final byte) checklistKey {
	switch final {
	case 'A':
		return keyUp
	case 'B':
		return keyDown
	}
	return 0
}

// confirmAnswer is the answer an event at a yes/no question gives: y is
// yes; n and Enter are no; a lone Esc, q and Ctrl-C cancel. ok is false
// for any other event, arrows included, which is ignored.
func confirmAnswer(e keyEvent) (yes, cancel, ok bool) {
	if e.esc {
		return false, true, true
	}
	if e.arrow != 0 {
		return false, false, false
	}
	switch e.b {
	case 'y', 'Y':
		return true, false, true
	case 'n', 'N', '\r', '\n':
		return false, false, true
	case 'q', byteCtrlC:
		return false, true, true
	}
	return false, false, false
}

// joinLines joins lines for a terminal in raw mode, where "\n" only moves
// down: every line starts at the first column.
func joinLines(lines []string) string { return strings.Join(lines, "\r\n") }
