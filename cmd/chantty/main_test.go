package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestMain lets the test binary double as the chantty CLI when the helper
// process environment variable is set. This keeps CLI tests hermetic (no
// interactive TUI is ever started).
func TestMain(m *testing.M) {
	if os.Getenv("CHANTTY_TEST_HELPER") == "1" {
		os.Exit(run(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func runHelper(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), "CHANTTY_TEST_HELPER=1")
	var out, errBuf strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return out.String(), errBuf.String(), ee.ExitCode()
		}
		t.Fatalf("run helper: %v", err)
	}
	return out.String(), errBuf.String(), 0
}

func TestVersionFlag(t *testing.T) {
	out, stderr, code := runHelper(t, "--version")
	if code != 0 {
		t.Fatalf("exit code = %d, stderr=%s", code, stderr)
	}
	if strings.TrimSpace(out) != "chantty 0.1.0" {
		t.Fatalf("output = %q, want chantty 0.1.0", out)
	}
}

func TestHelpFlag(t *testing.T) {
	out, stderr, code := runHelper(t, "--help")
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	usage := out + stderr
	for _, want := range []string{"--demo", "--board", "--config", "--version", "read-only"} {
		if !strings.Contains(usage, want) {
			t.Errorf("usage output missing %q:\n%s", want, usage)
		}
	}
}

func TestInvalidBoardRejected(t *testing.T) {
	for _, board := range []string{"../etc", "TOO-LONG-SLUG", "g/", "bad board"} {
		_, stderr, code := runHelper(t, "--demo", "--board", board, "--config", t.TempDir()+"/config.toml")
		if code != 2 {
			t.Errorf("board %q: exit code = %d, want 2 (stderr=%q)", board, code, stderr)
		}
		if !strings.Contains(stderr, "invalid board slug") {
			t.Errorf("board %q: stderr = %q", board, stderr)
		}
	}
}

func TestUnexpectedArgumentRejected(t *testing.T) {
	_, stderr, code := runHelper(t, "--demo", "extra-arg")
	if code != 2 {
		t.Fatalf("exit code = %d, want 2 (stderr=%q)", code, stderr)
	}
	if !strings.Contains(stderr, "unexpected argument") {
		t.Errorf("stderr = %q", stderr)
	}
}
