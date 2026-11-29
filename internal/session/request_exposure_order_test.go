package session

import (
	"context"
	"reflect"
	"testing"
)

// Admission order is independent of both wall-clock precision and the request IDs.
func TestRequestsExposingKeepsAdmissionOrder(t *testing.T) {
	ctx := context.Background()
	store := provStore(t)
	gapSession(t, store, "s", "idle", "")
	want := []string{"z-first", "m-second", "a-third"}
	for i, stamp := range []string{"2026-01-02T03:04:05.1Z", "2026-01-02T03:04:05.100001Z", "2026-01-02T03:04:05.100001Z"} {
		admit(t, store, mainAdmission("s", want[i]))
		if _, err := store.db.ExecContext(ctx, `UPDATE request_envelopes SET created_at=? WHERE request_id=?`, stamp, want[i]); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.RequestsExposing(ctx, "s", 0, "")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("exposure lookup lost admission order: got %v (%v), want %v", got, err, want)
	}
}
