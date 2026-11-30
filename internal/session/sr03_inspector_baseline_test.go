package session

import (
	"context"
	"testing"
)

// TestSR03InspectorBaseline is the red for SR-03: an unknown native child effect with a real pre-ref has no recoverable
// witness row to authenticate it. The schema must carry one, and it must hold a witness for the pending write.
func TestSR03InspectorBaseline(t *testing.T) {
	ctx := context.Background()
	store, child := reconcileFixture(t)
	settledFixture(t, store, child)
	if _, err := store.ReconcileNativeChild(ctx, "p", child); err != nil {
		t.Fatal(err)
	}
	pre := store.db.QueryRowContext(ctx, `SELECT count(*) FROM pragma_table_info('derived_origins') WHERE name = 'inspection_pre_json'`)
	var columns int
	if err := pre.Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if columns != 1 {
		t.Fatal("pending-write has a pre-ref but derived_origins records no inspection witness for it")
	}
}
