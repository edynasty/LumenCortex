package attention

import (
	"testing"

	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
)

// TestResolveExcludesSameBatchSiblingAndFailedChange verifies CE-08 and Carbon audit fixes:
// (1) a parallel sibling call emitted in the same assistant batch cannot count as post-failure
// resolution; (2) a failed mutating call does not overwrite a real OK mutating Change.
func TestResolveExcludesSameBatchSiblingAndFailedChange(t *testing.T) {
	sameBatch := []monitor.Call{
		{Batch: 1, Tool: "read_file", Args: "path: a.go", Result: "error: missing", Outcome: monitor.Failed},
		{Batch: 1, Tool: "read_file", Args: "path: a.go", Result: "ok", Outcome: monitor.OK},
	}
	if r := Resolve(sameBatch, 0); r.Resolved {
		t.Fatalf("CE-08 regression: same-batch sibling call must not count as post-failure resolution")
	}

	laterBatch := []monitor.Call{
		{Batch: 1, Tool: "bash", Args: "pytest tests/a.py", Result: "AssertionError: boom", Outcome: monitor.Failed, Mutating: true},
		{Batch: 2, Tool: "edit_file", Args: "path: a.py", Result: "ok", Outcome: monitor.OK, Mutating: true},
		{Batch: 3, Tool: "bash", Args: "rm /nonexistent", Result: "error: no such file", Outcome: monitor.Failed, Mutating: true},
		{Batch: 4, Tool: "bash", Args: "pytest tests/a.py", Result: "1 passed", Outcome: monitor.OK, Mutating: true},
	}
	r := Resolve(laterBatch, 0)
	if !r.Resolved || r.Success != 3 || r.Change != 1 {
		t.Fatalf("expected resolved=true success=3 change=1 (not failed call 2), got %+v", r)
	}
}
