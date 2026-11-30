package session

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// inspectorFixture is an interrupted native child with one unknown effect carrying a witness, admitted before the crash.
func inspectorFixture(t *testing.T) (*Store, string) {
	t.Helper()
	ctx := context.Background()
	store, child := reconcileFixture(t)
	settledFixture(t, store, child)
	witnessed := execAdmission(child, "witnessed-write", "from-model")
	witnessed.ToolName, witnessed.ToolCallID, witnessed.PreRef = "write_file", "t2", "files:1:"+sha("a")
	witnessed.InspectionPre = []byte(`{"version":1,"tier":"files"}`)
	if err := store.AdmitExecution(ctx, witnessed); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReconcileNativeChild(ctx, "p", child); err != nil {
		t.Fatal(err)
	}
	return store, child
}

func fixedObserver(calls *int) func(context.Context, InspectorSource) (InspectorObservation, error) {
	return func(context.Context, InspectorSource) (InspectorObservation, error) {
		*calls++
		return InspectorObservation{Observation: "unchanged", Decision: "needs_inspection", Reason: "bounded_match", CurrentDigest: "sha256:" + strings.Repeat("a", 64)}, nil
	}
}

// SI12 and SI13: the same command returns the stored receipt without observing again; a reused id naming another subject is refused.
func TestSR03InspectorSI12CommandReplay(t *testing.T) {
	ctx := context.Background()
	store, child := inspectorFixture(t)
	cmd := ChildInspectionCommand{CommandID: "cmd-1", RunID: "run1", RunEpoch: 1, ExecutionID: "witnessed-write"}
	calls := 0
	first, err := store.InspectChild(ctx, "p", child, cmd, fixedObserver(&calls))
	if err != nil || calls != 1 || first.Kind != verbInspect || first.Reason != "bounded_match" || first.CurrentDigest == "" {
		t.Fatalf("first inspection = %+v (%v) after %d observations", first, err, calls)
	}
	again, err := store.InspectChild(ctx, "p", child, cmd, fixedObserver(&calls))
	if err != nil || again != first || calls != 1 {
		t.Fatalf("replay = %+v (%v), observations %d; want the stored receipt with no new observation", again, err, calls)
	}
	t.Run("SI13_conflicting_execution", func(t *testing.T) {
		other := cmd
		other.ExecutionID = "pending-write"
		if _, err := store.InspectChild(ctx, "p", child, other, fixedObserver(&calls)); !errors.Is(err, ErrInvalid) || calls != 1 {
			t.Fatalf("reused id for another effect: %v after %d observations", err, calls)
		}
	})
	stored, err := store.GetChildInspection(ctx, "p", child, "run1", 1, "cmd-1")
	if err != nil || stored != first {
		t.Fatalf("get = %+v (%v), want the stored receipt", stored, err)
	}
	if _, err := store.GetChildInspection(ctx, "p", child, "run1", 2, "cmd-1"); !errors.Is(err, ErrRunSuperseded) {
		t.Fatalf("get under another epoch: %v, want the run to be superseded", err)
	}
}

// SI15: a receipt is immutable in the database, and the reserved verbs are closed to generic command paths.
func TestSR03InspectorReceiptsAreImmutableAndClosed(t *testing.T) {
	ctx := context.Background()
	store, child := inspectorFixture(t)
	calls := 0
	if _, err := store.InspectChild(ctx, "p", child, ChildInspectionCommand{CommandID: "cmd-2", RunID: "run1", RunEpoch: 1, ExecutionID: "witnessed-write"}, fixedObserver(&calls)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE hub_commands SET result = '{}' WHERE command_id = 'cmd-2'`); err == nil || !strings.Contains(err.Error(), "immutable inspection receipt") {
		t.Fatalf("receipt rewrite: %v, want the immutability refusal", err)
	}
	if _, _, err := store.ReserveHubCommand(ctx, HubCommandRecord{CommandID: "cmd-3", SessionID: child, Verb: verbInspect, Result: []byte(`{}`)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("generic reserve of a reserved verb: %v", err)
	}
	if err := store.CompleteHubCommand(ctx, HubCommandRecord{CommandID: "cmd-2", SessionID: child, Verb: verbInspect, Result: []byte(`{}`)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("generic complete of a receipt: %v", err)
	}
}

// SI11: an external call is never observed; it is refused as needing authorization with no workspace read.
func TestSR03InspectorSI11ExternalCallNeverObserved(t *testing.T) {
	ctx := context.Background()
	store, child := reconcileFixture(t)
	settledFixture(t, store, child)
	mcp := execAdmission(child, "mcp-effect", "from-model")
	mcp.ToolName, mcp.ToolCallID = "mcp__search__write", "t3"
	if err := store.AdmitExecution(ctx, mcp); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReconcileNativeChild(ctx, "p", child); err != nil {
		t.Fatal(err)
	}
	calls := 0
	r, err := store.InspectChild(ctx, "p", child, ChildInspectionCommand{CommandID: "cmd-4", RunID: "run1", RunEpoch: 1, ExecutionID: "mcp-effect"}, fixedObserver(&calls))
	if err != nil || calls != 0 || r.Decision != "needs_authorization" || r.Reason != "external_call" {
		t.Fatalf("external call = %+v (%v) after %d observations", r, err, calls)
	}
}

// Retention: ordinary commands are capped at 1000 per session, and inspection receipts are never evicted by that cap.
func TestSR03InspectorSI17RetentionAndOriginalOutcome(t *testing.T) {
	ctx := context.Background()
	store, child := inspectorFixture(t)
	calls := 0
	if _, err := store.InspectChild(ctx, "p", child, ChildInspectionCommand{CommandID: "cmd-keep", RunID: "run1", RunEpoch: 1, ExecutionID: "witnessed-write"}, fixedObserver(&calls)); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1005; i++ {
		id := fmt.Sprintf("ordinary-%04d", i)
		if _, _, err := store.ReserveHubCommand(ctx, HubCommandRecord{CommandID: id, SessionID: child, Verb: "control", Result: []byte(`{}`)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.GetChildInspection(ctx, "p", child, "run1", 1, "cmd-keep"); err != nil {
		t.Fatalf("receipt evicted by ordinary retention: %v", err)
	}
	review := ChildInspectionReview{CommandID: "audit-keep", RunID: "run1", RunEpoch: 1, InspectionID: "cmd-keep", Disposition: InspectDisposeRepair}
	if _, err := store.ReviewChildInspection(ctx, "p", child, review); err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= 200; i++ {
		if _, err := store.AppendCheckpoint(ctx, child, "inspector.fixture", nil); err != nil {
			t.Fatal(err)
		}
	}
	if n := retryInt(t, store, `SELECT count(*) FROM session_checkpoints WHERE session_id=? AND reason='inspector.fixture'`, child); n != 200 {
		t.Fatalf("fixture did not exercise checkpoint pruning: %d remain", n)
	}
	p, err := store.ListChildInspections(ctx, "p", child, ChildInspectionQuery{RunID: "run1", RunEpoch: 1, Limit: 1})
	if err != nil || len(p.Inspections) != 1 || p.Inspections[0].CommandID != "audit-keep" || p.Next != "audit-keep" {
		t.Fatalf("first evidence page %v, %v", p, err)
	}
	p, err = store.ListChildInspections(ctx, "p", child, ChildInspectionQuery{RunID: "run1", RunEpoch: 1, Limit: 1, After: p.Next})
	if err != nil || len(p.Inspections) != 1 || p.Inspections[0].CommandID != "cmd-keep" || p.Next != "" {
		t.Fatalf("second evidence page %v, %v", p, err)
	}
	x, err := store.Execution(ctx, "witnessed-write")
	if err != nil || x.Outcome != OutcomeUnknown {
		t.Fatalf("review rewrote original outcome: %v, %v", x.Outcome, err)
	}
}
