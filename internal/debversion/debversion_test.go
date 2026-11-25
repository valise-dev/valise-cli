package debversion_test

import (
	"testing"

	"github.com/valise-dev/valise-cli/internal/debversion"
)

func TestCompare(t *testing.T) {
	t.Parallel()
	tests := []struct {
		a, b string
		want int
	}{
		{"1.0", "1.0", 0},
		{"1.0", "1.1", -1},
		{"1.10", "1.9", 1},
		{"001", "1", 0},
		{"1.0", "1.0-0", 0},
		{"1.0-1", "1.0-2", -1},
		{"1.0-10", "1.0-9", 1},
		{"1:0.1", "2.0", 1},
		{"0:2.0", "2.0", 0},
		{"1.0~rc1", "1.0", -1},
		{"1.0~~", "1.0~", -1},
		{"1.0~~a", "1.0~~", 1},
		{"1.0", "1.0~", 1},
		{"1.0a", "1.0", 1},
		{"1.0a", "1.0b", -1},
		{"1.0+b1", "1.0", 1},
		{"1.0.1", "1.0+b1", 1},
		{"1.0a", "1.0+", -1},
		{"16.4", "16.40", -1},
		{"20.19.2+dfsg-1+deb13u3", "20.19.2+dfsg-1+deb13u2", 1},
		{"1:2.47.3-0+deb13u1", "2.48", 1},
		{"17.11-0+deb13u1", "16.4-1.pgdg13+1", 1},
		{"26.13.1-1nodesource1", "20.19.2+dfsg-1+deb13u3", 1},
		{"2.30.0-1~bpo12+1", "2.30.0-1", -1},
	}
	for _, tt := range tests {
		a, err := debversion.Parse(tt.a)
		if err != nil {
			t.Fatalf("Parse(%q) error: %v", tt.a, err)
		}
		b, err := debversion.Parse(tt.b)
		if err != nil {
			t.Fatalf("Parse(%q) error: %v", tt.b, err)
		}
		if got := a.Compare(b); got != tt.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
		if got := b.Compare(a); got != -tt.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", tt.b, tt.a, got, -tt.want)
		}
	}
}

func TestParse(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in   string
		want debversion.Version
	}{
		{"1.0", debversion.Version{Upstream: "1.0"}},
		{"1:2.47.3-0+deb13u1", debversion.Version{Epoch: 1, Upstream: "2.47.3", Revision: "0+deb13u1"}},
		{"1.2-3-4", debversion.Version{Upstream: "1.2-3", Revision: "4"}},
		{"2:1.0:1-1", debversion.Version{Epoch: 2, Upstream: "1.0:1", Revision: "1"}},
		{"4.37.1~rc2", debversion.Version{Upstream: "4.37.1~rc2"}},
	}
	for _, tt := range tests {
		got, err := debversion.Parse(tt.in)
		if err != nil {
			t.Errorf("Parse(%q) error: %v", tt.in, err)
			continue
		}
		if got != tt.want {
			t.Errorf("Parse(%q) = %+v, want %+v", tt.in, got, tt.want)
		}
	}
}

func TestParseRejects(t *testing.T) {
	t.Parallel()
	for _, in := range []string{
		"",
		"a1.0",
		":1.0",
		"x:1.0",
		"1234567890:1.0",
		"1.0-",
		"-1",
		"1.0:1",
		"1.0 1",
		"1.0_1",
		"1.0-1_2",
		"1.0\x1b[2J",
		"1.0-1\n",
		"--help",
	} {
		if debversion.Valid(in) {
			t.Errorf("Valid(%q) = true, want false", in)
		}
	}
}
