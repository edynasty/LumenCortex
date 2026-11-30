package session

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// SI15: a failing receipt write leaves no receipt and no change to the source, seen from a second open connection; once the
// fault is removed the same command writes its receipt, and the source outcome is still unknown after reopen.
func TestSR03InspectorSI15ReceiptWriteFailureLeavesNoTrace(t *testing.T) {
	ctx := context.Background()
	store, child := inspectorFixture(t)
	calls := 0
	cmd := ChildInspectionCommand{CommandID: "cmd-fault", RunID: "run1", RunEpoch: 1, ExecutionID: "witnessed-write"}
	if _, err := store.db.ExecContext(ctx, `CREATE TRIGGER refuse_receipt BEFORE INSERT ON hub_commands
		WHEN NEW.verb = 'effect.inspect' BEGIN SELECT RAISE(ABORT, 'fixture refused receipt'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.InspectChild(ctx, "p", child, cmd, fixedObserver(&calls)); err == nil || !strings.Contains(err.Error(), "fixture refused receipt") {
		t.Fatalf("refused receipt write = %v, want the fixture cause", err)
	}
	other, err := Open(filepath.Dir(store.Path()))
	if err != nil {
		t.Fatal(err)
	}
	var receipts int
	if err := other.db.QueryRowContext(ctx, `SELECT count(*) FROM hub_commands WHERE command_id = 'cmd-fault'`).Scan(&receipts); err != nil || receipts != 0 {
		t.Fatalf("a second connection sees %d receipts (%v) after a refused write", receipts, err)
	}
	var outcome string
	if err := other.db.QueryRowContext(ctx, `SELECT outcome FROM derived_origins WHERE execution_id = 'witnessed-write'`).Scan(&outcome); err != nil || outcome != "outcome_unknown" {
		t.Fatalf("the source outcome changed to %q (%v)", outcome, err)
	}
	if _, err := store.db.ExecContext(ctx, `DROP TRIGGER refuse_receipt`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.InspectChild(ctx, "p", child, cmd, fixedObserver(&calls)); err != nil {
		t.Fatalf("retry after the fault: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(filepath.Dir(store.Path()))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if r, err := reopened.GetChildInspection(ctx, "p", child, "run1", 1, "cmd-fault"); err != nil || r.Reason != "bounded_match" {
		t.Fatalf("receipt after reopen = %+v (%v)", r, err)
	}
	if err := reopened.db.QueryRowContext(ctx, `SELECT outcome FROM derived_origins WHERE execution_id = 'witnessed-write'`).Scan(&outcome); err != nil || outcome != "outcome_unknown" {
		t.Fatalf("the source outcome after reopen = %q (%v)", outcome, err)
	}
}

func TestSR03InspectorRejectsChangedSourceAndPrivateResult(t *testing.T) {
	ctx := context.Background()
	store, child := inspectorFixture(t)
	cmd := ChildInspectionCommand{CommandID: "immutable-source", RunID: "run1", RunEpoch: 1, ExecutionID: "witnessed-write"}
	calls := 0
	_, err := store.InspectChild(ctx, "p", child, cmd, func(ctx context.Context, src InspectorSource) (InspectorObservation, error) {
		if _, err := store.db.ExecContext(ctx, `UPDATE derived_origins SET args_digest=? WHERE execution_id=?`, sha("e"), src.ExecutionID); err != nil {
			t.Fatal(err)
		}
		return fixedObserver(&calls)(ctx, src)
	})
	if !errors.Is(err, ErrInvalid) || calls != 1 {
		t.Fatalf("changed source: err=%v calls=%d", err, calls)
	}
	_, err = store.InspectChild(ctx, "p", child, cmd, func(context.Context, InspectorSource) (InspectorObservation, error) {
		return InspectorObservation{Observation: "unverifiable", Decision: "needs_inspection", Reason: "fixture-private-body"}, nil
	})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("untyped private observation was not refused: %v", err)
	}
	if n := retryInt(t, store, `SELECT count(*) FROM hub_commands WHERE command_id=?`, cmd.CommandID); n != 0 {
		t.Fatal("failed observations left a receipt")
	}
}
