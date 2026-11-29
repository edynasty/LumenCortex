package session

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
)

// TestRunEpochFencesTerminalAndUsageWrites: two store handles on one database. A write from an earlier Run is
// refused once a newer BeginRun has taken the session, even through a handle that did not begin it, and a
// recreated session with the same id is isolated by its new run id as well as by the epoch.
func TestRunEpochFencesTerminalAndUsageWrites(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state")
	owner, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	peer, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()

	gapSession(t, owner, "s", "created", "")
	begin := func(store *Store, runID string) Session {
		t.Helper()
		admission, err := store.AdmitRun(ctx, "s", runID, CognitionInherit, nil)
		if err != nil {
			t.Fatal(err)
		}
		committed, _, err := store.BeginRun(ctx, "s", RunStart{RunID: runID, Admission: &admission})
		if err != nil {
			t.Fatal(err)
		}
		return committed
	}
	completed, stale := "completed", "stale final"
	usage := json.RawMessage(`{"input":1}`)

	run1 := begin(owner, "run-1")
	if run1.RunEpoch != 1 || run1.CurrentRunID != "run-1" {
		t.Fatalf("first begin: epoch=%d run=%q", run1.RunEpoch, run1.CurrentRunID)
	}
	if err := owner.Update(ctx, "s", Patch{Usage: &usage, Owner: &RunOwner{SessionID: "s", RunID: "run-1", Epoch: 1}}); err != nil {
		t.Fatalf("current epoch usage write: %v", err)
	}
	finish(t, owner, "s", "interrupted")

	run2 := begin(peer, "run-2")
	if run2.RunEpoch != 2 || run2.CurrentRunID != "run-2" {
		t.Fatalf("second begin through another handle: epoch=%d run=%q", run2.RunEpoch, run2.CurrentRunID)
	}
	if err := owner.Update(ctx, "s", Patch{Status: &completed, Final: &stale, Owner: &RunOwner{SessionID: "s", RunID: "run-1", Epoch: 1}}); !errors.Is(err, ErrRunSuperseded) {
		t.Fatalf("stale terminal write: %v, want ErrRunSuperseded", err)
	}
	if err := owner.Update(ctx, "s", Patch{Usage: &usage, Owner: &RunOwner{SessionID: "s", RunID: "run-1", Epoch: 1}}); !errors.Is(err, ErrRunSuperseded) {
		t.Fatalf("stale usage write: %v, want ErrRunSuperseded", err)
	}
	row, err := peer.Get(ctx, "s")
	if err != nil || row.Status != "running" || row.Final != nil || row.CurrentRunID != "run-2" {
		t.Fatalf("stale writes changed the successor: %+v %v", row, err)
	}
	if err := owner.Update(ctx, "s", Patch{Status: &completed, Owner: &RunOwner{SessionID: "other", RunID: "run-2", Epoch: 2}}); !errors.Is(err, ErrRunSuperseded) {
		t.Fatalf("wrong session id owner: %v, want ErrRunSuperseded", err)
	}
	if err := owner.Update(ctx, "s", Patch{Status: &completed, Owner: &RunOwner{}}); !errors.Is(err, ErrRunSuperseded) {
		t.Fatalf("zero owner: %v, want ErrRunSuperseded", err)
	}
	if err := peer.Update(ctx, "s", Patch{Status: &completed, Final: &stale, Owner: &RunOwner{SessionID: "s", RunID: "run-2", Epoch: 2}}); err != nil {
		t.Fatalf("current epoch terminal write: %v", err)
	}
	row, err = peer.Get(ctx, "s")
	if err != nil || row.Status != "completed" || row.Final == nil || *row.Final != stale {
		t.Fatalf("current owner's terminal write: %+v %v", row, err)
	}

	if err := peer.Delete(ctx, "s"); err != nil {
		t.Fatal(err)
	}
	gapSession(t, peer, "s", "created", "")
	run3 := begin(owner, "run-3")
	if run3.RunEpoch != 1 || run3.CurrentRunID != "run-3" {
		t.Fatalf("recreated session begin: epoch=%d run=%q", run3.RunEpoch, run3.CurrentRunID)
	}
	if err := owner.Update(ctx, "s", Patch{Status: &completed, Owner: &RunOwner{SessionID: "s", RunID: "run-1", Epoch: 1}}); !errors.Is(err, ErrRunSuperseded) {
		t.Fatalf("old run id against a recreated session with the same epoch: %v, want ErrRunSuperseded", err)
	}
}
