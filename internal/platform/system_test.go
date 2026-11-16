package platform

import (
	"os"
	"strings"
	"testing"
)

func TestOSSystemOutputRejectsRelativeName(t *testing.T) {
	t.Parallel()
	if _, err := (OSSystem{}).Output("echo", "hi"); err == nil {
		t.Fatal(`Output("echo") error = nil, want an error for a relative name`)
	}
}

func TestOSSystemOutputRunsProgram(t *testing.T) {
	t.Parallel()
	const echo = "/bin/echo"
	if _, err := os.Stat(echo); err != nil {
		t.Skipf("%s not available: %v", echo, err)
	}
	out, err := (OSSystem{}).Output(echo, "hi")
	if err != nil {
		t.Fatalf("Output(%s) error: %v", echo, err)
	}
	if got := strings.TrimSpace(string(out)); got != "hi" {
		t.Errorf("Output(%s) = %q, want %q", echo, got, "hi")
	}
}

// TestDetectRealMachine runs detection on the machine running the tests. It
// only checks that nothing fails: the result depends on the machine.
func TestDetectRealMachine(t *testing.T) {
	t.Parallel()
	p, err := Detect(OSSystem{})
	if err != nil {
		t.Fatalf("Detect(OSSystem{}) error: %v", err)
	}
	if p.OS == "" || p.Arch == "" {
		t.Fatalf("Detect(OSSystem{}) = %+v, want OS and Arch", p)
	}
	ok, reason := p.Supported()
	t.Logf("platform: %s", p)
	t.Logf("supported: %v %s", ok, reason)
}
