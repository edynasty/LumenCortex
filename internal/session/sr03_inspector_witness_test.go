package session

import (
	"context"
	"testing"
)

// TestSR03InspectorLegacyHasNoWitness: a legacy fixture admits a pending write with a synthetic pre-ref and no captured
// witness. It must stay witness-free: nothing backfills or guesses a recovery witness from a pre-ref alone.
func TestSR03InspectorLegacyHasNoWitness(t *testing.T) {
	ctx := context.Background()
	store, child := reconcileFixture(t)
	settledFixture(t, store, child)
	var witnessed int
	if err := store.db.QueryRowContext(ctx, `SELECT count(*) FROM derived_origins WHERE execution_id = 'pending-write' AND inspection_pre_json IS NOT NULL`).Scan(&witnessed); err != nil {
		t.Fatal(err)
	}
	if witnessed != 0 {
		t.Fatal("a legacy pending write acquired a witness it was never captured with")
	}
}
