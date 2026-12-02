package session

import (
	"context"
	"errors"
	"testing"
)

func TestDBIncarnationPersistsAcrossReopenAndChangesOnRebuild(t *testing.T) {
	dir1 := t.TempDir()
	s1, err := Open(dir1)
	if err != nil {
		t.Fatal(err)
	}
	inc1 := s1.DBIncarnation()
	if inc1 == "" {
		t.Fatal("DBIncarnation was empty")
	}
	if err := s1.Close(); err != nil {
		t.Fatal(err)
	}

	s2, err := Open(dir1)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if s2.DBIncarnation() != inc1 {
		t.Fatalf("DBIncarnation changed across reopen: %q -> %q", inc1, s2.DBIncarnation())
	}

	dir2 := t.TempDir()
	s3, err := Open(dir2)
	if err != nil {
		t.Fatal(err)
	}
	defer s3.Close()
	if s3.DBIncarnation() == "" || s3.DBIncarnation() == inc1 {
		t.Fatalf("fresh DB got duplicate incarnation %q", s3.DBIncarnation())
	}
}

func TestDurableHostReceiptsAtomicBeginRunDeleteReconcileAndCompaction(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	nsA, err := store.EnsureActiveHostNamespace(ctx, "cli-a", "ws-1")
	if err != nil {
		t.Fatal(err)
	}
	nsA2, err := store.EnsureActiveHostNamespace(ctx, "cli-a", "ws-1")
	if err != nil || nsA2.Namespace != nsA.Namespace {
		t.Fatalf("EnsureActiveHostNamespace was not idempotent: %+v vs %+v (err=%v)", nsA, nsA2, err)
	}

	// Create a session and start a Run with atomic HostReceipt inside BeginRun.
	if err := store.Create(ctx, Session{ID: "sess-1", Status: "created", Goal: "atomic-run"}); err != nil {
		t.Fatal(err)
	}
	runRec := HostCommandReceipt{
		Namespace:    nsA.Namespace,
		CommandID:    "cmd-run-1",
		PrincipalID:  "cli-a",
		WorkspaceID:  "ws-1",
		Method:       "execution.startIntent",
		IntentDigest: "sha256:run1",
	}
	committed, _, err := store.BeginRun(ctx, "sess-1", RunStart{
		RunID:       "run-1",
		HostReceipt: &runRec,
	})
	if err != nil {
		t.Fatalf("BeginRun with HostReceipt failed: %v", err)
	}

	// Receipt exists atomically with admitted phase, exact RunID & RunEpoch!
	got, err := store.GetHostReceipt(ctx, nsA.Namespace, "cmd-run-1", "cli-a", "ws-1")
	if err != nil || got.Phase != HostReceiptAdmitted || got.RunID != "run-1" || got.RunEpoch != committed.RunEpoch {
		t.Fatalf("admitted run receipt = %+v err=%v", got, err)
	}

	// Cross-principal read refused!
	if _, err := store.GetHostReceipt(ctx, nsA.Namespace, "cmd-run-1", "cli-b", "ws-1"); !errors.Is(err, ErrHostReceiptForbidden) {
		t.Fatalf("cross-principal read: got %v, want ErrHostReceiptForbidden", err)
	}

	// V12-04 monotonicity: attempting to overwrite admitted receipt with rejected must NOT regress it!
	if err := store.CommitHostReceipt(ctx, HostCommandReceipt{
		Namespace:    nsA.Namespace,
		CommandID:    "cmd-run-1",
		PrincipalID:  "cli-a",
		WorkspaceID:  "ws-1",
		Method:       "execution.startIntent",
		IntentDigest: "sha256:run1",
		Phase:        HostReceiptRejected,
		ErrorJSON:    `{"code":"INTERNAL"}`,
	}); err != nil {
		t.Fatal(err)
	}
	gotAfter, err := store.GetHostReceipt(ctx, nsA.Namespace, "cmd-run-1", "cli-a", "ws-1")
	if err != nil || gotAfter.Phase != HostReceiptAdmitted {
		t.Fatalf("admitted receipt regressed to %q", gotAfter.Phase)
	}

	// Intent conflict on same commandID refused with ErrHostReceiptConflict.
	if _, _, err := store.ReserveHostReceipt(ctx, HostCommandReceipt{
		Namespace:    nsA.Namespace,
		CommandID:    "cmd-run-1",
		PrincipalID:  "cli-a",
		WorkspaceID:  "ws-1",
		Method:       "execution.startIntent",
		IntentDigest: "sha256:DIFFERENT",
	}); !errors.Is(err, ErrHostReceiptConflict) {
		t.Fatalf("intent conflict: got %v, want ErrHostReceiptConflict", err)
	}

	// Simulate run finishing in DB then crash before SettleRunReceipt -> ReconcileOrphanedHostReceipts settles it!
	completed := "completed"
	if err := store.Update(ctx, "sess-1", Patch{Status: &completed}); err != nil {
		t.Fatal(err)
	}

	// Simulate pre-effect delete reservation crash (phase='reserved' left on disk).
	delCrash := HostCommandReceipt{
		Namespace:    nsA.Namespace,
		CommandID:    "cmd-del-crash",
		PrincipalID:  "cli-a",
		WorkspaceID:  "ws-1",
		Method:       "session.delete",
		IntentDigest: "sha256:del-crash",
		SessionID:    "sess-1",
	}
	if existing, created, err := store.ReserveHostReceipt(ctx, delCrash); err != nil || !created || existing != nil {
		t.Fatalf("ReserveHostReceipt = (%+v, %v, %v)", existing, created, err)
	}

	n, err := store.ReconcileOrphanedHostReceipts(ctx)
	if err != nil || n < 2 {
		t.Fatalf("ReconcileOrphanedHostReceipts = (%d, %v), want >= 2", n, err)
	}
	runSettled, err := store.GetHostReceipt(ctx, nsA.Namespace, "cmd-run-1", "cli-a", "ws-1")
	if err != nil || runSettled.Phase != HostReceiptSettled || runSettled.Outcome != "succeeded" {
		t.Fatalf("reconciled run receipt = %+v err=%v", runSettled, err)
	}
	delUnknown, err := store.GetHostReceipt(ctx, nsA.Namespace, "cmd-del-crash", "cli-a", "ws-1")
	if err != nil || delUnknown.Phase != HostReceiptSettled || delUnknown.Disposition != HostDispositionOutcomeUnknown {
		t.Fatalf("reconciled crashed delete reservation = %+v err=%v", delUnknown, err)
	}

	// Disposition monotonicity: outcome_unknown never downgrades.
	if err := store.AttachHostReceiptDisposition(ctx, nsA.Namespace, "cmd-del-crash", HostDispositionNone); err != nil {
		t.Fatal(err)
	}
	delUnknown2, _ := store.GetHostReceipt(ctx, nsA.Namespace, "cmd-del-crash", "cli-a", "ws-1")
	if delUnknown2.Disposition != HostDispositionOutcomeUnknown {
		t.Fatalf("outcome_unknown downgraded to %q", delUnknown2.Disposition)
	}

	// Atomic BeginPrivacyDeletionWithReceipt commits privacy fence + admitted/cleanup_pending receipt.
	if err := store.Create(ctx, Session{ID: "sess-del", Status: "created", Goal: "delete-me"}); err != nil {
		t.Fatal(err)
	}
	delOK := HostCommandReceipt{
		Namespace:    nsA.Namespace,
		CommandID:    "cmd-del-ok",
		PrincipalID:  "cli-a",
		WorkspaceID:  "ws-1",
		Method:       "session.delete",
		IntentDigest: "sha256:del-ok",
		SessionID:    "sess-del",
	}
	if _, _, err := store.ReserveHostReceipt(ctx, delOK); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.BeginPrivacyDeletionWithReceipt(ctx, []string{"sess-del"}, &delOK); err != nil {
		t.Fatal(err)
	}
	delAdmitted, err := store.GetHostReceipt(ctx, nsA.Namespace, "cmd-del-ok", "cli-a", "ws-1")
	if err != nil || delAdmitted.Phase != HostReceiptAdmitted || delAdmitted.Disposition != HostDispositionCleanupPending {
		t.Fatalf("delete admitted receipt = %+v err=%v", delAdmitted, err)
	}

	// Rotate namespace: new command in retired namespace fails; existing command replays; compaction tombstones settled but spares admitted & outcome_unknown!
	nsNew, err := store.RotateHostNamespace(ctx, "cli-a", "ws-1")
	if err != nil || nsNew.Namespace == nsA.Namespace {
		t.Fatalf("RotateHostNamespace = %+v err=%v", nsNew, err)
	}
	if _, _, err := store.ReserveHostReceipt(ctx, HostCommandReceipt{
		Namespace:    nsA.Namespace,
		CommandID:    "brand-new-in-retired",
		PrincipalID:  "cli-a",
		WorkspaceID:  "ws-1",
		Method:       "session.create",
		IntentDigest: "sha256:new",
	}); !errors.Is(err, ErrHostNamespaceUnknown) {
		t.Fatalf("new cmd in retired namespace: got %v, want ErrHostNamespaceUnknown", err)
	}
	compacted, err := store.CompactRetiredHostReceipts(ctx, 0)
	if err != nil || compacted != 1 {
		t.Fatalf("CompactRetiredHostReceipts = (%d, %v), want 1 (only cmd-run-1)", compacted, err)
	}
	tomb, err := store.GetHostReceipt(ctx, nsA.Namespace, "cmd-run-1", "cli-a", "ws-1")
	if err != nil || tomb.Phase != HostReceiptTombstone {
		t.Fatalf("compacted cmd-run-1 = %+v err=%v", tomb, err)
	}
	// Replay of tombstoned command STILL hits replay fence cleanly (returns existing, never re-executes!).
	replayed, created, err := store.ReserveHostReceipt(ctx, runRec)
	if err != nil || created || replayed == nil || replayed.Phase != HostReceiptTombstone {
		t.Fatalf("replay against tombstone = (%+v, %v, %v)", replayed, created, err)
	}
	// Admitted & outcome_unknown receipts in retired namespace were NOT tombstoned!
	stillUnknown, _ := store.GetHostReceipt(ctx, nsA.Namespace, "cmd-del-crash", "cli-a", "ws-1")
	stillAdmitted, _ := store.GetHostReceipt(ctx, nsA.Namespace, "cmd-del-ok", "cli-a", "ws-1")
	if stillUnknown.Phase != HostReceiptSettled || stillUnknown.Disposition != HostDispositionOutcomeUnknown {
		t.Fatalf("outcome_unknown receipt was compacted: %+v", stillUnknown)
	}
	if stillAdmitted.Phase != HostReceiptAdmitted {
		t.Fatalf("admitted receipt was compacted: %+v", stillAdmitted)
	}
}
