package version

import "testing"

func TestDefaultsAndFormatting(t *testing.T) {
	if Name != "chantty" || Version != "0.1.0" {
		t.Fatalf("unexpected defaults: %s %s", Name, Version)
	}
	if Commit != "" || Date != "" {
		t.Fatalf("dev defaults should not carry build metadata: commit=%q date=%q", Commit, Date)
	}
	if got := String(); got != "chantty 0.1.0" {
		t.Fatalf("String() = %q, want chantty 0.1.0", got)
	}
	if got := UserAgent(); got != "chantty/0.1.0" {
		t.Fatalf("UserAgent() = %q", got)
	}

	// Simulate -ldflags -X overrides.
	oldV, oldC, oldD := Version, Commit, Date
	t.Cleanup(func() { Version, Commit, Date = oldV, oldC, oldD })
	Version, Commit, Date = "1.2.3-rc1", "abc1234", "2026-12-21T12:00:00Z"
	if got := String(); got != "chantty 1.2.3-rc1 (commit abc1234, built 2026-12-21T12:00:00Z)" {
		t.Errorf("String() = %q", got)
	}
	if got := UserAgent(); got != "chantty/1.2.3-rc1" {
		t.Errorf("UserAgent() = %q", got)
	}
	Commit, Date = " onlycommit ", ""
	if got := String(); got != "chantty 1.2.3-rc1 (commit onlycommit)" {
		t.Errorf("String() with commit only = %q", got)
	}
}
