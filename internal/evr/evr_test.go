package evr

import "testing"

func TestParse(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in   string
		want EVR
	}{
		{"1:22.23.1-4.fc45", EVR{Epoch: "1", Version: "22.23.1", Release: "4.fc45"}},
		{"18.3-12.fc45", EVR{Version: "18.3", Release: "12.fc45"}},
		{"2.47.0-1", EVR{Version: "2.47.0", Release: "1"}},
		{"2:1.27.4-1", EVR{Epoch: "2", Version: "1.27.4", Release: "1"}},
		{"1-2", EVR{Version: "1", Release: "2"}},
		{"1.0~rc1^git20261201.abc-0.1.fc45", EVR{Version: "1.0~rc1^git20261201.abc", Release: "0.1.fc45"}},
		{"0:5.3.15-2.fc45", EVR{Epoch: "0", Version: "5.3.15", Release: "2.fc45"}},
	}
	for _, tt := range tests {
		got, err := Parse(tt.in)
		if err != nil {
			t.Errorf("Parse(%q) error: %v", tt.in, err)
			continue
		}
		if got != tt.want {
			t.Errorf("Parse(%q) = %+v, want %+v", tt.in, got, tt.want)
		}
		if !Valid(tt.in) {
			t.Errorf("Valid(%q) = false", tt.in)
		}
	}
}

func TestParseInvalid(t *testing.T) {
	t.Parallel()
	for _, in := range []string{
		"",
		"1.2.3",          // no release
		"1.2.3-",         // empty release
		"-1",             // empty version
		":1.2-1",         // empty epoch
		"a:1.2-1",        // epoch not a number
		"1234567890:1-1", // epoch too long
		"1:2:3-1",        // ':' in the version
		"1.2 3-1",        // space
		"1.2-1\n",        // control character
		"1.2;rm-1",       // shell metacharacter
		"1.2/3-1",        // slash
		"(none)",         // what rpm prints for a missing tag
	} {
		if _, err := Parse(in); err == nil {
			t.Errorf("Parse(%q) succeeded, want an error", in)
		}
		if Valid(in) {
			t.Errorf("Valid(%q) = true", in)
		}
	}
}

func TestUpstream(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"1:2.3.4-5.fc43": "2.3.4",
		"2.47.0-1":       "2.47.0",
		"2:1.27.4-1":     "1.27.4",
		"9.1.4-1.fc45":   "9.1.4",
		"not a version":  "not a version",
	} {
		if got := Upstream(in); got != want {
			t.Errorf("Upstream(%q) = %q, want %q", in, got, want)
		}
	}
}
