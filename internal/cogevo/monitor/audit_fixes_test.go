package monitor

import "testing"

// TestAuditFixesReadOnlyResetAndGoPythonClass verifies CE-07 and Carbon's monitor audit fixes.
func TestAuditFixesReadOnlyResetAndGoPythonClass(t *testing.T) {
	if !readOnly["search_text"] {
		t.Fatalf("expected search_text to be classified read-only")
	}
	// CE-07: ResetOnOK prevents red-green-refactor cycles from triggering repeat alerts.
	m := New(Mode{ResetOnOK: true, IgnoreDenied: true})
	cFail := Call{Tool: "bash", Args: "go test ./...", Result: "--- FAIL: TestFoo (0.01s)\nFAIL\tpkg/a\t0.02s", Outcome: Failed}
	cOK := Call{Tool: "bash", Args: "go test ./...", Result: "ok\tpkg/a\t0.02s", Outcome: OK}
	if _, ok := m.Observe(0, cFail); ok {
		t.Fatalf("first failure should not alert")
	}
	m.Observe(1, cOK)
	if _, ok := m.Observe(2, cFail); ok {
		t.Fatalf("CE-07 regression: failure after OK reset should not alert")
	}
	cDenied := Call{Tool: "bash", Args: "rm -rf /", Outcome: Denied}
	m.Observe(3, cDenied)
	if _, ok := m.Observe(4, cDenied); ok {
		t.Fatalf("CE-07 regression: IgnoreDenied should skip policy denials")
	}
	// Python exception line extracted past traceback header; Go --- FAIL extracted past ok line.
	pyCall := Call{Tool: "bash", Args: "python3 a.py", Result: "Traceback (most recent call last):\n  File \"a.py\", line 1\nKeyError: 'missing'", Outcome: Failed}
	if got := DiagnosticFailureLine(pyCall); got != "KeyError: 'missing'" {
		t.Fatalf("expected Python exception line, got %q", got)
	}
	goCall := Call{Tool: "bash", Args: "go test ./...", Result: "ok\tpkg/cached\t(cached)\n--- FAIL: TestBar (0.00s)\nFAIL\tpkg/bar", Outcome: Failed}
	if got := DiagnosticFailureLine(goCall); got != "--- FAIL: TestBar (0.00s)" {
		t.Fatalf("expected Go --- FAIL line, got %q", got)
	}
}
