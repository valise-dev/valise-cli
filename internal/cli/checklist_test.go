package cli

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestChecklistUpdate(t *testing.T) {
	t.Parallel()
	items := []toolOption{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}, {ID: "e"}}
	tests := []struct {
		name     string
		keys     []checklistKey
		window   int
		cursor   int
		offset   int
		selected []string
	}{
		{"all checked at first", nil, 5, 0, 0, []string{"a", "b", "c", "d", "e"}},
		{"up stops at the first", []checklistKey{keyUp, keyUp}, 5, 0, 0, []string{"a", "b", "c", "d", "e"}},
		{"down stops at the last", slices.Repeat([]checklistKey{keyDown}, 9), 5, 4, 0, []string{"a", "b", "c", "d", "e"}},
		{"toggle", []checklistKey{keyDown, keyToggle, keyDown, keyDown, keyToggle}, 5, 3, 0, []string{"a", "c", "e"}},
		{"toggle twice", []checklistKey{keyToggle, keyToggle}, 5, 0, 0, []string{"a", "b", "c", "d", "e"}},
		{"all unchecks all", []checklistKey{keyAll}, 5, 0, 0, []string{}},
		{"all checks all when one is unchecked", []checklistKey{keyToggle, keyAll}, 5, 0, 0, []string{"a", "b", "c", "d", "e"}},
		{"scrolls down", []checklistKey{keyDown, keyDown, keyDown}, 2, 3, 2, []string{"a", "b", "c", "d", "e"}},
		{"scrolls back up", []checklistKey{keyDown, keyDown, keyDown, keyUp, keyUp, keyUp}, 2, 0, 0, []string{"a", "b", "c", "d", "e"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := newChecklist(items)
			for _, k := range tt.keys {
				c.update(k, tt.window)
			}
			if c.cursor != tt.cursor || c.offset != tt.offset {
				t.Errorf("cursor, offset = %d, %d; want %d, %d", c.cursor, c.offset, tt.cursor, tt.offset)
			}
			if got := c.selected(); !slices.Equal(got, tt.selected) {
				t.Errorf("selected = %q, want %q", got, tt.selected)
			}
			if c.done || c.cancelled {
				t.Errorf("done %t, cancelled %t; want neither", c.done, c.cancelled)
			}
		})
	}
	c := newChecklist(items)
	c.update(keyConfirm, 5)
	if !c.done || c.cancelled {
		t.Errorf("after enter: done %t, cancelled %t", c.done, c.cancelled)
	}
	c = newChecklist(items)
	c.update(keyCancel, 5)
	if c.done || !c.cancelled {
		t.Errorf("after esc: done %t, cancelled %t", c.done, c.cancelled)
	}
}

func TestChecklistEmpty(t *testing.T) {
	t.Parallel()
	c := newChecklist(nil)
	for _, k := range []checklistKey{keyUp, keyDown, keyToggle, keyAll, keyConfirm} {
		c.update(k, 3)
	}
	if c.cursor != 0 || c.offset != 0 || len(c.selected()) != 0 || !c.done {
		t.Errorf("empty checklist = %+v", c)
	}
	want := []string{"Tools", checklistHelp, "  (nothing to select)"}
	if got := c.view("Tools", 80, 3, true); !slices.Equal(got, want) {
		t.Errorf("view = %q, want %q", got, want)
	}
}

func TestChecklistView(t *testing.T) {
	t.Parallel()
	items := []toolOption{{ID: "a", Label: "alpha"}, {ID: "b", Label: "beta"}, {ID: "c", Label: "a very long label indeed"}}
	c := newChecklist(items)
	c.update(keyToggle, 2)
	want := []string{"Tools", checklistHelp, "> [ ] alpha", "  [x] beta", "  1-2 of 3"}
	if got := c.view("Tools", 80, 2, false); !slices.Equal(got, want) {
		t.Errorf("plain view = %q, want %q", got, want)
	}
	c.update(keyDown, 2)
	c.update(keyDown, 2)
	want = []string{"Tools", "space toggle · a all…", "  [x] beta", ansiReverse + "> [x] a very long la…" + ansiReset, "  2-3 of 3"}
	if got := c.view("Tools", 21, 2, true); !slices.Equal(got, want) {
		t.Errorf("styled view = %q, want %q", got, want)
	}
	// Everything fits: no position line.
	if got := c.view("Tools", 80, 3, false); len(got) != 5 || got[2] != "  [ ] alpha" || strings.Contains(got[4], " of ") {
		t.Errorf("view without scrolling = %q", got)
	}
}

func TestTruncate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		s     string
		width int
		want  string
	}{
		{"short", 10, "short"},
		{"exactly", 7, "exactly"},
		{"too long", 5, "too …"},
		{"ñandú café", 6, "ñandú…"},
		{"x", 0, "x"},
	}
	for _, tt := range tests {
		if got := truncate(tt.s, tt.width); got != tt.want {
			t.Errorf("truncate(%q, %d) = %q, want %q", tt.s, tt.width, got, tt.want)
		}
	}
}

func TestKeyDecoder(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		chunks  []string
		flush   bool
		want    []checklistKey
		pending bool
	}{
		{"plain keys", []string{"kj x a\r\nq\x03"}, false,
			[]checklistKey{keyUp, keyDown, keyToggle, keyToggle, keyToggle, keyAll, keyConfirm, keyConfirm, keyCancel, keyCancel}, false},
		{"unknown bytes ignored", []string{"zZ1/\t\x7fé"}, false, nil, false},
		{"CSI arrows", []string{"\x1b[A\x1b[B"}, false, []checklistKey{keyUp, keyDown}, false},
		{"SS3 arrows", []string{"\x1bOA\x1bOB"}, false, []checklistKey{keyUp, keyDown}, false},
		{"other CSI skipped whole", []string{"\x1b[1;5Cj\x1b[200~"}, false, []checklistKey{keyDown}, false},
		{"left and right ignored", []string{"\x1b[C\x1b[D"}, false, nil, false},
		{"alt and a key ignored", []string{"\x1bjk"}, false, []checklistKey{keyUp}, false},
		{"split after ESC", []string{"\x1b", "[B"}, false, []checklistKey{keyDown}, false},
		{"split after ESC [", []string{"\x1b[", "A"}, false, []checklistKey{keyUp}, false},
		{"split inside CSI", []string{"\x1b[1;", "5A", "j"}, false, []checklistKey{keyDown}, false},
		{"split SS3", []string{"\x1bO", "B"}, false, []checklistKey{keyDown}, false},
		{"long CSI dropped", []string{"\x1b[" + strings.Repeat("1;", 20) + "A"}, false, nil, false},
		{"garbage CSI abandoned at a C0 byte", []string{"\x1b[12\x03"}, false, []checklistKey{keyCancel}, false},
		{"CSI abandoned at a byte >= 0x80", []string{"\x1b[1\xc3\xa9j"}, false, []checklistKey{keyDown}, false},
		{"CSI abandoned at ESC starts a new one", []string{"\x1b[1\x1b[B"}, false, []checklistKey{keyDown}, false},
		{"CSI with intermediate bytes", []string{"\x1b[ q", "k"}, false, []checklistKey{keyUp}, false},
		{"lone ESC waits", []string{"j\x1b"}, false, []checklistKey{keyDown}, true},
		{"lone ESC flushed cancels", []string{"\x1b"}, true, []checklistKey{keyCancel}, false},
		{"incomplete sequence flushed is dropped", []string{"\x1b["}, true, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var d keyDecoder
			var events []keyEvent
			for _, chunk := range tt.chunks {
				events = append(events, d.feed([]byte(chunk))...)
			}
			if tt.flush {
				events = append(events, d.flush()...)
			}
			var got []checklistKey
			for _, e := range events {
				if k, ok := checklistKeyOf(e); ok {
					got = append(got, k)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("keys = %v, want %v", got, tt.want)
			}
			if d.waiting() != tt.pending {
				t.Errorf("waiting = %t, want %t", d.waiting(), tt.pending)
			}
		})
	}
}

func TestConfirmAnswer(t *testing.T) {
	t.Parallel()
	tests := []struct {
		e               keyEvent
		yes, cancel, ok bool
	}{
		{keyEvent{b: 'y'}, true, false, true},
		{keyEvent{b: 'Y'}, true, false, true},
		{keyEvent{b: 'n'}, false, false, true},
		{keyEvent{b: 'N'}, false, false, true},
		{keyEvent{b: '\r'}, false, false, true},
		{keyEvent{b: '\n'}, false, false, true},
		{keyEvent{esc: true}, false, true, true},
		{keyEvent{b: 'q'}, false, true, true},
		{keyEvent{b: byteCtrlC}, false, true, true},
		{keyEvent{arrow: keyUp}, false, false, false},
		{keyEvent{b: 'z'}, false, false, false},
		{keyEvent{b: ' '}, false, false, false},
	}
	for _, tt := range tests {
		if yes, cancel, ok := confirmAnswer(tt.e); yes != tt.yes || cancel != tt.cancel || ok != tt.ok {
			t.Errorf("%+v: yes %t cancel %t ok %t; want %t %t %t", tt.e, yes, cancel, ok, tt.yes, tt.cancel, tt.ok)
		}
	}
}

func TestLayout(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                  string
		size                  func() (int, int, error)
		n                     int
		notes                 bool
		width, window, height int
	}{
		{"unknown", nil, 40, false, defaultWidth, defaultWindow, 0},
		{"error", func() (int, int, error) { return 0, 0, errors.New("no tty") }, 40, false, defaultWidth, defaultWindow, 0},
		{"tall", func() (int, int, error) { return 100, 30, nil }, 40, false, 99, 26, 30},
		{"tall with notes", func() (int, int, error) { return 100, 30, nil }, 40, true, 99, 25, 30},
		{"few items", func() (int, int, error) { return 100, 30, nil }, 3, false, 99, 3, 30},
		{"four rows", func() (int, int, error) { return 100, 4, nil }, 40, false, 99, 1, 4},
		{"two rows", func() (int, int, error) { return 100, 2, nil }, 40, false, 99, 1, 2},
	}
	for _, tt := range tests {
		r := &terminalReviewer{size: tt.size}
		if w, win, h := r.layout(tt.n, tt.notes); w != tt.width || win != tt.window || h != tt.height {
			t.Errorf("%s: layout = %d, %d, %d; want %d, %d, %d", tt.name, w, win, h, tt.width, tt.window, tt.height)
		}
	}
	lines := []string{"title", "help", "item", "1-1 of 3"}
	if got := fitHeight(lines, 2); !slices.Equal(got, lines[2:]) {
		t.Errorf("fitHeight(2) = %q", got)
	}
	if got := fitHeight(lines, 0); !slices.Equal(got, lines) {
		t.Errorf("fitHeight(0) = %q", got)
	}
}

func TestChecklistDefaultsAndSections(t *testing.T) {
	t.Parallel()
	c := newChecklist([]toolOption{
		{ID: "jq", Section: "tools", Label: "jq"},
		{ID: "@dotfiles.source", Section: "dotfiles", Label: "https://example.com/d", Off: true},
	})
	if got := c.selected(); !slices.Equal(got, []string{"jq"}) {
		t.Errorf("selected = %q, want only jq", got)
	}
	want := []string{
		"t", checklistHelp,
		"> [x] tools     jq",
		"  [ ] dotfiles  https://example.com/d",
	}
	if got := c.view("t", 80, 5, false); !slices.Equal(got, want) {
		t.Errorf("view =\n%q\nwant\n%q", got, want)
	}
	c.update(keyDown, 5)
	c.update(keyToggle, 5)
	if got := c.selected(); !slices.Equal(got, []string{"jq", "@dotfiles.source"}) {
		t.Errorf("selected after toggle = %q", got)
	}
}

func TestChecklistNoteUnderCursor(t *testing.T) {
	t.Parallel()
	items := []toolOption{
		{ID: "@mise.tools.node", Section: "mise", Label: `node  "22"  from nvm → mise`, Note: "also found via manual (20)"},
		{ID: "@mise.tools.ripgrep", Section: "mise", Label: `ripgrep  "latest"  ~/.cargo/bin/rg → mise`, Off: true},
	}
	if !hasNotes(items) || hasNotes(items[1:]) {
		t.Error("hasNotes is wrong")
	}
	c := newChecklist(items)
	want := []string{
		"t", checklistHelp,
		`> [x] mise  node  "22"  from nvm → mise`,
		"      also found via manual (20)",
		`  [ ] mise  ripgrep  "latest"  ~/.cargo/bin/rg → mise`,
	}
	if got := c.view("t", 80, 5, false); !slices.Equal(got, want) {
		t.Errorf("view =\n%q\nwant\n%q", got, want)
	}
	c.update(keyDown, 5)
	want = []string{
		"t", checklistHelp,
		`  [x] mise  node  "22"  from nvm → mise`,
		`> [ ] mise  ripgrep  "latest"  ~/.cargo/bin/rg → mise`,
	}
	if got := c.view("t", 80, 5, false); !slices.Equal(got, want) {
		t.Errorf("view after down =\n%q\nwant\n%q", got, want)
	}
}
