package platform

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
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

func TestOSSystemOutputWithEnv(t *testing.T) {
	const env = "/usr/bin/env"
	if _, err := os.Stat(env); err != nil {
		t.Skipf("%s not available: %v", env, err)
	}
	t.Setenv("VALISE_TEST_INHERITED", "yes")
	t.Setenv("LC_ALL", "en_US.UTF-8")
	out, err := (OSSystem{}).OutputWith(CommandOptions{Env: []string{"LC_ALL=C", "VALISE_TEST_ADDED=1"}}, env)
	if err != nil {
		t.Fatalf("OutputWith(%s) error: %v", env, err)
	}
	vars := strings.Split(strings.TrimSpace(string(out)), "\n")
	for _, want := range []string{"VALISE_TEST_INHERITED=yes", "VALISE_TEST_ADDED=1", "LC_ALL=C"} {
		if !slices.Contains(vars, want) {
			t.Errorf("environment does not contain %q:\n%s", want, out)
		}
	}
	if slices.Contains(vars, "LC_ALL=en_US.UTF-8") {
		t.Errorf("environment keeps the inherited LC_ALL:\n%s", out)
	}
}

func TestOSSystemOutputWithTimeout(t *testing.T) {
	t.Parallel()
	const sleep = "/bin/sleep"
	if _, err := os.Stat(sleep); err != nil {
		t.Skipf("%s not available: %v", sleep, err)
	}
	_, err := (OSSystem{}).OutputWith(CommandOptions{Timeout: 50 * time.Millisecond}, sleep, "10")
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("OutputWith(%s 10) error = %v, want ErrTimeout", sleep, err)
	}
	if !strings.Contains(err.Error(), "timed out after 50ms") {
		t.Errorf("error = %q, want it to say how long it waited", err)
	}
}

func TestOSSystemOutputWithRejects(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		opts CommandOptions
		prog string
	}{
		{"relative name", CommandOptions{}, "echo"},
		{"entry without =", CommandOptions{Env: []string{"LC_ALL"}}, "/bin/echo"},
		{"entry without name", CommandOptions{Env: []string{"=C"}}, "/bin/echo"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := (OSSystem{}).OutputWith(tt.opts, tt.prog, "hi"); err == nil {
				t.Errorf("OutputWith(%+v, %q) error = nil, want an error", tt.opts, tt.prog)
			}
		})
	}
}

func TestOSSystemOutputWithExitError(t *testing.T) {
	t.Parallel()
	const sh = "/bin/sh"
	if _, err := os.Stat(sh); err != nil {
		t.Skipf("%s not available: %v", sh, err)
	}
	_, err := (OSSystem{}).OutputWith(CommandOptions{}, sh, "-c", "echo oops >&2; exit 3")
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		t.Fatalf("error = %v, want an *exec.ExitError", err)
	}
	if exitErr.ExitCode() != 3 || strings.TrimSpace(string(exitErr.Stderr)) != "oops" {
		t.Errorf("exit code %d, stderr %q; want 3 and \"oops\"", exitErr.ExitCode(), exitErr.Stderr)
	}
}

func TestOSSystemRunRejectsRelativeName(t *testing.T) {
	t.Parallel()
	var stdout, stderr bytes.Buffer
	err := (OSSystem{}).Run(t.Context(), strings.NewReader(""), &stdout, &stderr, "echo", "hi")
	if err == nil {
		t.Fatal(`Run("echo") error = nil, want an error for a relative name`)
	}
	if stdout.Len() > 0 || stderr.Len() > 0 {
		t.Errorf("Run(\"echo\") wrote %q and %q, want nothing", stdout.String(), stderr.String())
	}
}

func TestOSSystemRunConnectsStreams(t *testing.T) {
	t.Parallel()
	const sh = "/bin/sh"
	if _, err := os.Stat(sh); err != nil {
		t.Skipf("%s not available: %v", sh, err)
	}
	var stdout, stderr bytes.Buffer
	err := (OSSystem{}).Run(t.Context(), strings.NewReader("typed\n"), &stdout, &stderr, sh, "-c", "read line; echo \"got $line\"; echo oops >&2")
	if err != nil {
		t.Fatalf("Run(%s) error: %v", sh, err)
	}
	if got := stdout.String(); got != "got typed\n" {
		t.Errorf("stdout = %q, want %q", got, "got typed\n")
	}
	if got := stderr.String(); got != "oops\n" {
		t.Errorf("stderr = %q, want %q", got, "oops\n")
	}
}

func TestOSSystemRunExitError(t *testing.T) {
	t.Parallel()
	const sh = "/bin/sh"
	if _, err := os.Stat(sh); err != nil {
		t.Skipf("%s not available: %v", sh, err)
	}
	var stdout, stderr bytes.Buffer
	err := (OSSystem{}).Run(t.Context(), strings.NewReader(""), &stdout, &stderr, sh, "-c", "exit 4")
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		t.Fatalf("error = %v, want an *exec.ExitError", err)
	}
	if exitErr.ExitCode() != 4 {
		t.Errorf("exit code = %d, want 4", exitErr.ExitCode())
	}
}

func TestOSSystemRunEnvDir(t *testing.T) {
	// Not parallel: t.Setenv changes the environment of the process.
	const sh = "/bin/sh"
	if _, err := os.Stat(sh); err != nil {
		t.Skipf("%s not available: %v", sh, err)
	}
	t.Setenv("VALISE_TEST_INHERITED", "inherited")
	var stdout, stderr bytes.Buffer
	err := (OSSystem{}).RunEnvDir(t.Context(), "", []string{"ONLY=this"}, strings.NewReader(""), &stdout, &stderr, sh, "-c",
		`echo "$ONLY:${VALISE_TEST_INHERITED:-unset}"`)
	if err != nil {
		t.Fatalf("RunEnvDir() error: %v", err)
	}
	if got := stdout.String(); got != "this:unset\n" {
		t.Errorf("stdout = %q, want %q: env must be the whole environment", got, "this:unset\n")
	}
	if err := (OSSystem{}).RunEnvDir(t.Context(), "", []string{"=x"}, nil, &stdout, &stderr, sh, "-c", "true"); err == nil {
		t.Error("RunEnvDir() with an invalid entry: error = nil")
	}
}

func TestOSSystemRunEnvDirDirectory(t *testing.T) {
	t.Parallel()
	const sh = "/bin/sh"
	if _, err := os.Stat(sh); err != nil {
		t.Skipf("%s not available: %v", sh, err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if err := (OSSystem{}).RunEnvDir(t.Context(), dir, []string{}, nil, &stdout, &stderr, sh, "-c", "pwd -P"); err != nil {
		t.Fatalf("RunEnvDir() error: %v; stderr: %s", err, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != dir {
		t.Errorf("working directory = %q, want %q", got, dir)
	}
	if err := (OSSystem{}).RunEnvDir(t.Context(), "relative", nil, nil, &stdout, &stderr, sh, "-c", "true"); err == nil {
		t.Error("RunEnvDir() with a relative directory: error = nil")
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
