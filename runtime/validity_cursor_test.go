package runtime

import "testing"

func TestH05EmptyValidityCarriesFenceCursor(t *testing.T) {
	ctx, e := t.Context(), openTestEngine(t)
	h := newTestSession(t, e, "ordinary conversation")
	version := taskStateOf(t, e, h.ID).Version
	var previous int64
	for range 2 {
		fenceSession(t, e, newTestSession(t, e, "unrelated").ID)
		cursor, err := e.store.FenceCursor(ctx)
		if err != nil || cursor <= previous {
			t.Fatalf("fence cursor = %d after %d: %v", cursor, previous, err)
		}
		o, err := e.observeValidity(ctx, h.ID, version)
		if err != nil || o.Text != "" || len(o.Refs) != 0 || o.Fence != cursor {
			t.Fatalf("empty observation = %+v, %v; want cursor %d", o, err, cursor)
		}
		previous = cursor
	}
}
