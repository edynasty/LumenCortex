package session

import (
	"context"
	"errors"
	"testing"
)

// TestSR03InspectorLedgerAuth pins the ledger's authorization order: a duplicate command id is never disclosed before the
// subject is pinned, a review's disposition is part of its identity, and a review is readable through the same getter.
func TestSR03InspectorLedgerAuth(t *testing.T) {
	ctx := context.Background()
	t.Run("replay under a foreign parent is refused", func(t *testing.T) {
		store, child := inspectorFixture(t)
		cmd := ChildInspectionCommand{CommandID: "cmd-a", RunID: "run1", RunEpoch: 1, ExecutionID: "witnessed-write"}
		calls := 0
		if _, err := store.InspectChild(ctx, "p", child, cmd, fixedObserver(&calls)); err != nil {
			t.Fatal(err)
		}
		if r, err := store.InspectChild(ctx, "other", child, cmd, fixedObserver(&calls)); err == nil || r != (ChildInspectionReceipt{}) {
			t.Fatalf("replay under a foreign parent disclosed a receipt (%v)", err)
		}
	})
	t.Run("replay after revocation is refused", func(t *testing.T) {
		store, child := inspectorFixture(t)
		cmd := ChildInspectionCommand{CommandID: "cmd-b", RunID: "run1", RunEpoch: 1, ExecutionID: "witnessed-write"}
		calls := 0
		if _, err := store.InspectChild(ctx, "p", child, cmd, fixedObserver(&calls)); err != nil {
			t.Fatal(err)
		}
		if _, err := store.RevokeSession(ctx, child, "fixture"); err != nil {
			t.Fatal(err)
		}
		if r, err := store.InspectChild(ctx, "p", child, cmd, fixedObserver(&calls)); !errors.Is(err, ErrFenced) || r != (ChildInspectionReceipt{}) {
			t.Fatalf("replay after revocation = %+v (%v), want ErrFenced and no receipt", r, err)
		}
	})
	t.Run("review with a different disposition is a conflict", func(t *testing.T) {
		store, child := inspectorFixture(t)
		calls := 0
		target, err := store.InspectChild(ctx, "p", child, ChildInspectionCommand{CommandID: "cmd-c", RunID: "run1", RunEpoch: 1, ExecutionID: "witnessed-write"}, fixedObserver(&calls))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.ReviewChildInspection(ctx, "p", child, ChildInspectionReview{CommandID: "rev-1", RunID: "run1", RunEpoch: 1, InspectionID: target.CommandID, Disposition: InspectDisposeAck}); err != nil {
			t.Fatal(err)
		}
		if r, err := store.ReviewChildInspection(ctx, "p", child, ChildInspectionReview{CommandID: "rev-1", RunID: "run1", RunEpoch: 1, InspectionID: target.CommandID, Disposition: InspectDisposeRepair}); !errors.Is(err, ErrInvalid) || r != (ChildInspectionReceipt{}) {
			t.Fatalf("a different disposition under the same review id = %+v (%v), want ErrInvalid", r, err)
		}
	})
	t.Run("get returns a stored review", func(t *testing.T) {
		store, child := inspectorFixture(t)
		calls := 0
		target, err := store.InspectChild(ctx, "p", child, ChildInspectionCommand{CommandID: "cmd-d", RunID: "run1", RunEpoch: 1, ExecutionID: "witnessed-write"}, fixedObserver(&calls))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.ReviewChildInspection(ctx, "p", child, ChildInspectionReview{CommandID: "rev-2", RunID: "run1", RunEpoch: 1, InspectionID: target.CommandID, Disposition: InspectDisposeAck}); err != nil {
			t.Fatal(err)
		}
		if r, err := store.GetChildInspection(ctx, "p", child, "run1", 1, "rev-2"); err != nil || r.Kind != verbReview || r.InspectionID != target.CommandID {
			t.Fatalf("get of a stored review = %+v (%v), want the review", r, err)
		}
	})
}
