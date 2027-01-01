package session

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/config"
)

func TestHostRecoveryAuthorizationReceiptRetainedUntilNativeDebit(t *testing.T) {
	ctx := context.Background()
	store, c := recoveryTree(t, config.Budget{}, nil)
	c = exhaustFaults(t, store, c)
	ns, err := store.EnsureActiveHostNamespace(ctx, "h1-principal", "h1-workspace")
	if err != nil {
		t.Fatal(err)
	}
	rec := HostCommandReceipt{Namespace: ns.Namespace, CommandID: "h1", PrincipalID: ns.PrincipalID, WorkspaceID: ns.WorkspaceID, Method: "recovery.child.authorize", IntentDigest: reconcileDigest, SessionID: c.ChildID, RunID: c.RunID, RunEpoch: c.Epoch}
	c.CommandID = NativeCommandID(rec, store.DBIncarnation())
	if _, created, err := store.ReserveHostReceipt(ctx, rec); err != nil || !created {
		t.Fatalf("reserve H1 (%v, %v)", created, err)
	}
	if got, err := store.GetHostReceipt(ctx, rec.Namespace, rec.CommandID, rec.PrincipalID, rec.WorkspaceID); err != nil || got.RunID != c.RunID || got.RunEpoch != c.Epoch || got.SessionID != c.ChildID {
		t.Fatalf("reserved subject link missing: %+v (%v)", got, err)
	}
	if err := store.AuthorizeChildRecovery(WithHostRecovery(ctx, c), c, ""); err != nil {
		t.Fatal(err)
	}
	if state, err := store.NativeChildGrant(ctx, c, true); state != "recorded" || err != nil {
		t.Fatalf("grant did not start recorded: %s (%v)", state, err)
	}
	rec.Phase, rec.Outcome, rec.ResultJSON = HostReceiptSettled, "succeeded", `{"decision":"recorded"}`
	if err := store.CommitHostReceipt(ctx, rec); err != nil {
		t.Fatal(err)
	}
	// A zero retired-retention bound proves H1 does not consume a normal
	// retired slot and would have been deleted absent active-grant protection.
	policy := DefaultHostReceiptRetentionPolicy()
	policy.MaxRetiredReceipts = 0
	store.SetHostReceiptRetentionPolicy(policy)
	if _, err := store.RotateHostNamespace(ctx, ns.PrincipalID, ns.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.MaintainHostReceipts(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := store.GetHostReceipt(ctx, rec.Namespace, rec.CommandID, rec.PrincipalID, rec.WorkspaceID); err != nil || got.Phase != HostReceiptSettled {
		t.Fatalf("live H1 evicted: %+v (%v)", got, err)
	}
	r, err := recoveryBegin(t, store, c, "sixth")
	if err != nil || r.RunEpoch != c.Epoch+1 {
		t.Fatalf("matching continuation failed: %+v (%v)", r, err)
	}
	if state, err := store.NativeChildGrant(ctx, c, true); state != "consumed" || err != nil {
		t.Fatalf("expected consumed, got %s (%v)", state, err)
	}
	if _, err := store.MaintainHostReceipts(ctx); err != nil {
		t.Fatal(err)
	}
	if n := retryInt(t, store, `SELECT count(*) FROM host_command_receipts WHERE namespace=? AND command_id=?`, rec.Namespace, rec.CommandID); n != 0 {
		t.Fatalf("consumed H1 was not reclaimable: %d receipts", n)
	}
}

func TestApplyReceiptMaintenanceAndRecovery(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ns, err := store.EnsureActiveHostNamespace(ctx, "principal", "workspace")
	if err != nil {
		t.Fatal(err)
	}
	rec := HostCommandReceipt{Namespace: ns.Namespace, PrincipalID: ns.PrincipalID, WorkspaceID: ns.WorkspaceID,
		CommandID: "apply", Method: "worktrees.verifyAndApply", IntentDigest: "sha256:apply"}
	if _, created, err := store.ReserveHostReceipt(ctx, rec); !created || err != nil {
		t.Fatal(created, err)
	}
	if _, err := store.db.Exec(`UPDATE host_command_receipts SET phase='admitted', disposition='cleanup_pending',
		apply_checkout='checkout', apply_state='issuing', apply_proof='{"branch":"main"}' WHERE command_id='apply'`); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if n, err := store.ReconcileOrphanedHostReceipts(ctx); err != nil || n != 0 {
		t.Fatalf("generic startup consumed no-Run apply: %d %v", n, err)
	}
	if n := retryInt(t, store, `SELECT count(*) FROM host_command_receipts WHERE phase='admitted' AND run_id IS NULL AND apply_state='issuing' AND apply_proof='{"branch":"main"}'`); n != 1 {
		t.Fatal("startup lost the original checkout proof")
	}
	if _, err := store.db.Exec(`UPDATE host_command_receipts SET session_id='gone',run_id='run',run_epoch=1 WHERE command_id='apply'`); err != nil {
		t.Fatal(err)
	}
	if err := store.SettleRunReceipt(ctx, "gone", "run", 1, "succeeded", ""); err != nil {
		t.Fatalf("run settlement tried to overwrite checkout state: %v", err)
	}
	if n, err := store.ReconcileOrphanedHostReceipts(ctx); err != nil || n != 0 {
		t.Fatalf("generic startup consumed Run-bound apply: %d %v", n, err)
	}
	if _, err := store.db.Exec(`UPDATE host_command_receipts SET phase='settled',disposition='outcome_unknown',outcome='outcome_unknown',
		result_json='{"state":"partial"}',apply_state='partial' WHERE command_id='apply'`); err != nil {
		t.Fatal(err)
	}
	for i := range 4 {
		clean := rec
		clean.CommandID, clean.Method = fmt.Sprintf("clean-%d", i), "session.create"
		clean.Phase, clean.Outcome, clean.ResultJSON = HostReceiptSettled, "succeeded", `{"ok":true}`
		if err := store.CommitHostReceipt(ctx, clean); err != nil {
			t.Fatal(err)
		}
	}
	active, err := store.RotateHostNamespace(ctx, ns.PrincipalID, ns.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AcknowledgeHostReceiptOutcomeUnknown(ctx, rec.Namespace, rec.CommandID, rec.PrincipalID, rec.WorkspaceID); !errors.Is(err, ErrHostReceiptNotAcknowledgeable) {
		t.Fatalf("generic ACK must refuse partial apply before SQL mutation: %v", err)
	}
	if n, err := store.CompactRetiredHostReceipts(ctx, 0); err != nil || n != 4 {
		t.Fatalf("compact four clean rows alongside hold: %d %v", n, err)
	}
	policy := DefaultHostReceiptRetentionPolicy()
	policy.MaxRetiredReceipts, policy.MaxRetiredNamespaces = 0, 0
	policy.MaxTotalReceipts, policy.MaxUnresolvedPerPrincipal, policy.MaxUnresolvedTotal = 1, 1, 2
	store.SetHostReceiptRetentionPolicy(policy)
	if res, err := store.MaintainHostReceipts(ctx); err != nil || res.DeletedRetiredReceipts != 4 {
		t.Fatalf("GC failed to reclaim exactly four clean rows: %+v %v", res, err)
	}
	if stats, err := store.HostReceiptStats(ctx); err != nil || stats.TotalReceipts != 1 || stats.ProtectedReceipts != 1 || stats.RetiredReceipts != 1 {
		t.Fatalf("partial counted incorrectly: %+v %v", stats, err)
	}
	fresh := rec
	fresh.Namespace, fresh.CommandID = active.Namespace, "new"
	for _, tc := range []struct {
		principal, total int
		want             error
	}{{1, 2, ErrHostUnresolvedCapacityExceeded}, {2, 1, ErrHostUnresolvedCapacityExceeded}, {2, 2, ErrHostStoreCapacityExceeded}} {
		policy.MaxUnresolvedPerPrincipal, policy.MaxUnresolvedTotal = tc.principal, tc.total
		store.SetHostReceiptRetentionPolicy(policy)
		if _, created, err := store.ReserveHostReceipt(ctx, fresh); !errors.Is(err, tc.want) || created {
			t.Fatalf("capacity %d/%d: created=%v err=%v", tc.principal, tc.total, created, err)
		}
	}
	if replay, created, err := store.ReserveHostReceipt(ctx, rec); err != nil || created || replay == nil || replay.ResultJSON != `{"state":"partial"}` || replay.Disposition != HostDispositionOutcomeUnknown {
		t.Fatalf("lost original replay at capacity: %+v %v %v", replay, created, err)
	}
	// Resolution in another active namespace must not lose its command fence
	// just because the original execution namespace was retired first.
	if _, err := store.db.Exec(`UPDATE host_command_receipts SET apply_state='resolved',disposition='',
		result_json=json_set(result_json,'$.resolution',json_object('namespace',?,'commandId','resolve','actor','principal','intentDigest','digest','result',json('{}'))) WHERE command_id='apply'`, active.Namespace); err != nil {
		t.Fatal(err)
	}
	if n, err := store.CompactRetiredHostReceipts(ctx, 0); n != 0 || err != nil {
		t.Fatalf("compacted a live resolution: %d %v", n, err)
	}
	if _, err := store.MaintainHostReceipts(ctx); err != nil {
		t.Fatal(err)
	}
	fresh.CommandID = "resolve"
	if got, err := store.GetHostReceipt(ctx, fresh.Namespace, fresh.CommandID, fresh.PrincipalID, fresh.WorkspaceID); err != nil || got.Method != "worktrees.resolveApply" || got.IntentDigest != "digest" || got.Phase != HostReceiptSettled || got.Outcome != "succeeded" {
		t.Fatalf("inline resolution not replayable through command.receipt: %+v %v", got, err)
	}
	if _, created, err := store.ReserveHostReceipt(ctx, fresh); created || !errors.Is(err, ErrHostReceiptConflict) {
		t.Fatalf("reused live resolution id: %v %v", created, err)
	}
	fresh.CommandID = "next"
	if _, created, err := store.ReserveHostReceipt(ctx, fresh); created || !errors.Is(err, ErrHostNamespaceRotatedByReclaim) {
		t.Fatalf("resolved receipt stranded the last store slot: %v %v", created, err)
	}
}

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

// TestWPB1WorkspaceReceiptsBoundedRetentionRotationReplayFenceAndRestart verifies all WP-B1
// invariants on the workspace receipt store:
//   - Hard storage bounds: active namespace saturation auto-rotates, excess retired receipts and
//     empty retired namespaces are truly DELETED (no unbounded tombstone growth).
//   - Protected receipts (admitted, outcome_unknown, cleanup_pending) are never pruned.
//   - Deleted retired receipts & deleted retired namespaces preserve the replay fence: both
//     ReserveHostReceipt and GetHostReceipt fail closed with ErrHostNamespaceUnknown
//     (RECONCILIATION_REQUIRED) rather than re-executing or returning misleading NOT_FOUND.
//   - Concurrent rotation + Reserve/Commit linearizes cleanly under -race.
//   - Restart and fresh DB rebuild never restore execution eligibility for retired namespaces.
func TestWPB1WorkspaceReceiptsBoundedRetentionRotationReplayFenceAndRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	policy := HostReceiptRetentionPolicy{
		MaxActiveReceiptsPerNamespace: 4,
		MaxRetiredReceipts:            3,
		MaxRetiredNamespaces:          2,
	}
	store.SetHostReceiptRetentionPolicy(policy)

	firstNS, err := store.EnsureActiveHostNamespace(ctx, "cli-b1", "ws-b1")
	if err != nil {
		t.Fatal(err)
	}
	// Seed one admitted and one outcome_unknown receipt in firstNS: GC must NEVER delete them.
	admittedRec := HostCommandReceipt{
		Namespace:    firstNS.Namespace,
		CommandID:    "keep-admitted",
		PrincipalID:  "cli-b1",
		WorkspaceID:  "ws-b1",
		Method:       "execution.startIntent",
		IntentDigest: "sha256:keep-admitted",
		Phase:        HostReceiptAdmitted,
		RunID:        "run-keep",
		RunEpoch:     1,
	}
	if err := store.CommitHostReceipt(ctx, admittedRec); err != nil {
		t.Fatal(err)
	}
	unknownRec := HostCommandReceipt{
		Namespace:    firstNS.Namespace,
		CommandID:    "keep-unknown",
		PrincipalID:  "cli-b1",
		WorkspaceID:  "ws-b1",
		Method:       "session.create",
		IntentDigest: "sha256:keep-unknown",
		Phase:        HostReceiptSettled,
		Outcome:      "outcome_unknown",
		Disposition:  HostDispositionOutcomeUnknown,
	}
	if err := store.CommitHostReceipt(ctx, unknownRec); err != nil {
		t.Fatal(err)
	}

	// Commit 20 terminal receipts; runtime auto-rotation + deletion GC must trigger automatically.
	var retiredOldCmds []struct{ ns, cid string }
	var retiredNSList []string
	curNS := firstNS.Namespace
	for i := 0; i < 20; i++ {
		active, err := store.EnsureActiveHostNamespace(ctx, "cli-b1", "ws-b1")
		if err != nil {
			t.Fatal(err)
		}
		if active.Namespace != curNS {
			retiredNSList = append(retiredNSList, curNS)
			curNS = active.Namespace
		}
		cid := fmt.Sprintf("cmd-%02d", i)
		rec := HostCommandReceipt{
			Namespace:    curNS,
			CommandID:    cid,
			PrincipalID:  "cli-b1",
			WorkspaceID:  "ws-b1",
			Method:       "session.create",
			IntentDigest: fmt.Sprintf("sha256:%02d", i),
			Phase:        HostReceiptSettled,
			Outcome:      "succeeded",
			ResultJSON:   `{"sessionId":"s"}`,
		}
		if _, created, err := store.ReserveHostReceipt(ctx, rec); err != nil || !created {
			t.Fatalf("Reserve %s: created=%v err=%v", cid, created, err)
		}
		if err := store.CommitHostReceipt(ctx, rec); err != nil {
			t.Fatalf("Commit %s: %v", cid, err)
		}
		if i < 8 {
			retiredOldCmds = append(retiredOldCmds, struct{ ns, cid string }{curNS, cid})
		}
	}
	if len(retiredNSList) < 3 {
		t.Fatalf("expected runtime auto-rotation to retire >= 3 namespaces across 20 commits (cap=4), retired=%d", len(retiredNSList))
	}

	stats, err := store.HostReceiptStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Non-protected retired receipts MUST be strictly bounded by MaxRetiredReceipts (no unbounded tombstones!).
	nonProtectedRetired := stats.RetiredReceipts - stats.ProtectedReceipts
	if nonProtectedRetired > policy.MaxRetiredReceipts {
		t.Fatalf("retired non-protected receipts = %d > MaxRetiredReceipts %d (stats=%+v)", nonProtectedRetired, policy.MaxRetiredReceipts, stats)
	}
	if stats.TombstoneReceipts > 0 {
		t.Fatalf("expected true deletion GC rather than unbounded tombstones, got %d tombstones", stats.TombstoneReceipts)
	}
	if stats.ActiveNamespaces != 1 {
		t.Fatalf("active namespaces = %d, want 1", stats.ActiveNamespaces)
	}

	// Protected receipts (admitted & outcome_unknown) survived every GC pass!
	if got, err := store.GetHostReceipt(ctx, firstNS.Namespace, "keep-admitted", "cli-b1", "ws-b1"); err != nil || got.Phase != HostReceiptAdmitted {
		t.Fatalf("protected admitted receipt lost: %+v err=%v", got, err)
	}
	if got, err := store.GetHostReceipt(ctx, firstNS.Namespace, "keep-unknown", "cli-b1", "ws-b1"); err != nil || got.Disposition != HostDispositionOutcomeUnknown {
		t.Fatalf("protected outcome_unknown receipt lost: %+v err=%v", got, err)
	}

	// Pruned commands in retired/deleted namespaces MUST fail closed with ErrHostNamespaceUnknown (never re-execute or return NOT_FOUND).
	oldest := retiredOldCmds[0]
	if _, _, err := store.ReserveHostReceipt(ctx, HostCommandReceipt{
		Namespace:    oldest.ns,
		CommandID:    oldest.cid,
		PrincipalID:  "cli-b1",
		WorkspaceID:  "ws-b1",
		Method:       "session.create",
		IntentDigest: "sha256:00",
	}); !errors.Is(err, ErrHostNamespaceUnknown) {
		t.Fatalf("replaying pruned retired command (%s/%s): got %v, want ErrHostNamespaceUnknown", oldest.ns, oldest.cid, err)
	}
	if _, err := store.GetHostReceipt(ctx, oldest.ns, oldest.cid, "cli-b1", "ws-b1"); !errors.Is(err, ErrHostNamespaceUnknown) {
		t.Fatalf("GetHostReceipt for pruned retired command (%s/%s): got %v, want ErrHostNamespaceUnknown", oldest.ns, oldest.cid, err)
	}

	// Concurrent rotation + Reserve/Commit linearizes cleanly under -race.
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				if id%2 == 0 {
					_, _ = store.RotateHostNamespace(ctx, "cli-b1", "ws-b1")
				} else {
					ns, err := store.EnsureActiveHostNamespace(ctx, "cli-b1", "ws-b1")
					if err != nil {
						return
					}
					r := HostCommandReceipt{
						Namespace:    ns.Namespace,
						CommandID:    fmt.Sprintf("conc-%d-%d", id, j),
						PrincipalID:  "cli-b1",
						WorkspaceID:  "ws-b1",
						Method:       "session.create",
						IntentDigest: fmt.Sprintf("sha256:c-%d-%d", id, j),
						Phase:        HostReceiptSettled,
						Outcome:      "succeeded",
					}
					if _, created, err := store.ReserveHostReceipt(ctx, r); err == nil && created {
						_ = store.CommitHostReceipt(ctx, r)
					}
				}
			}
		}(g)
	}
	wg.Wait()

	// Reopen DB: retired/deleted namespaces remain permanently replay-fenced after restart!
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, _, err := reopened.ReserveHostReceipt(ctx, HostCommandReceipt{
		Namespace:    firstNS.Namespace,
		CommandID:    "brand-new-after-restart",
		PrincipalID:  "cli-b1",
		WorkspaceID:  "ws-b1",
		Method:       "session.create",
		IntentDigest: "sha256:after-restart",
	}); !errors.Is(err, ErrHostNamespaceUnknown) {
		t.Fatalf("retired namespace after restart: got %v, want ErrHostNamespaceUnknown", err)
	}

	// Rebuilt DB (fresh directory): old active namespace also fails closed with ErrHostNamespaceUnknown!
	rebuilt, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer rebuilt.Close()
	if _, _, err := rebuilt.ReserveHostReceipt(ctx, HostCommandReceipt{
		Namespace:    curNS,
		CommandID:    "old-cmd-on-rebuilt-db",
		PrincipalID:  "cli-b1",
		WorkspaceID:  "ws-b1",
		Method:       "session.create",
		IntentDigest: "sha256:rebuilt",
	}); !errors.Is(err, ErrHostNamespaceUnknown) {
		t.Fatalf("old namespace on rebuilt DB: got %v, want ErrHostNamespaceUnknown", err)
	}
}

// TestP2Final02WorkspaceReceiptAdmissionAtCapacityAndRecovery verifies atomic 1024->1025 admission
// bounds in workspace SQLite, cross-rotation unresolved ceiling enforcement, non-blocking replay/Get
// at full capacity, on-demand retired GC under MaxTotalReceipts without deleting unresolved truth,
// and explicit retired outcome_unknown acknowledgement.
func TestP2Final02WorkspaceReceiptAdmissionAtCapacityAndRecovery(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	ns, err := store.EnsureActiveHostNamespace(ctx, "cli-ws-cap", "ws-cap")
	if err != nil {
		t.Fatal(err)
	}
	cap := store.HostReceiptRetentionPolicy().MaxActiveReceiptsPerNamespace
	if cap != DefaultHostMaxActiveReceiptsPerNamespace {
		t.Fatalf("default cap=%d, want %d", cap, DefaultHostMaxActiveReceiptsPerNamespace)
	}
	for i := 0; i <= cap; i++ {
		cid := fmt.Sprintf("ws-pending-%d", i)
		_, created, err := store.ReserveHostReceipt(ctx, HostCommandReceipt{
			Namespace:    ns.Namespace,
			CommandID:    cid,
			PrincipalID:  ns.PrincipalID,
			WorkspaceID:  ns.WorkspaceID,
			Method:       "session.create",
			IntentDigest: "sha256:" + cid,
		})
		if i == cap {
			if !errors.Is(err, ErrHostReceiptCapacityExceeded) || created {
				t.Fatalf("workspace reservation %d: created=%v err=%v, want ErrHostReceiptCapacityExceeded", i+1, created, err)
			}
		} else if err != nil || !created {
			t.Fatalf("workspace reservation %d: created=%v err=%v", i, created, err)
		}
	}
	// Existing replay & Get work at 100% capacity.
	existing, created, err := store.ReserveHostReceipt(ctx, HostCommandReceipt{
		Namespace:    ns.Namespace,
		CommandID:    "ws-pending-0",
		PrincipalID:  ns.PrincipalID,
		WorkspaceID:  ns.WorkspaceID,
		Method:       "session.create",
		IntentDigest: "sha256:ws-pending-0",
	})
	if err != nil || created || existing == nil || existing.CommandID != "ws-pending-0" {
		t.Fatalf("existing workspace replay at cap: existing=%+v created=%v err=%v", existing, created, err)
	}
	if _, err := store.GetHostReceipt(ctx, ns.Namespace, "ws-pending-0", ns.PrincipalID, ns.WorkspaceID); err != nil {
		t.Fatalf("GetHostReceipt at cap: %v", err)
	}

	// Separate store: verify rotation cannot bypass MaxUnresolvedPerPrincipal + MaxTotalReceipts GC + recovery.
	store2, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store2.Close()
	store2.SetHostReceiptRetentionPolicy(HostReceiptRetentionPolicy{
		MaxActiveReceiptsPerNamespace: 3,
		MaxRetiredReceipts:            1,
		MaxRetiredNamespaces:          1,
		MaxUnresolvedPerPrincipal:     2,
		MaxUnresolvedTotal:            3,
		MaxTotalReceipts:              5,
	})
	nsA, err := store2.EnsureActiveHostNamespace(ctx, "cli-r", "ws-r")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		rec := HostCommandReceipt{
			Namespace:    nsA.Namespace,
			CommandID:    fmt.Sprintf("ws-unk-%d", i),
			PrincipalID:  "cli-r",
			WorkspaceID:  "ws-r",
			Method:       "session.create",
			IntentDigest: fmt.Sprintf("sha256:ws-unk-%d", i),
			Phase:        HostReceiptSettled,
			Outcome:      "outcome_unknown",
			Disposition:  HostDispositionOutcomeUnknown,
		}
		if _, created, err := store2.ReserveHostReceipt(ctx, rec); err != nil || !created {
			t.Fatalf("reserve %s: %v", rec.CommandID, err)
		}
		if err := store2.CommitHostReceipt(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}
	nsB, err := store2.RotateHostNamespace(ctx, "cli-r", "ws-r")
	if err != nil {
		t.Fatal(err)
	}
	if _, created, err := store2.ReserveHostReceipt(ctx, HostCommandReceipt{
		Namespace:    nsB.Namespace,
		CommandID:    "ws-bypass-attempt",
		PrincipalID:  "cli-r",
		WorkspaceID:  "ws-r",
		Method:       "session.create",
		IntentDigest: "sha256:ws-bypass",
	}); !errors.Is(err, ErrHostReceiptCapacityExceeded) || created {
		t.Fatalf("workspace rotation bypassed unresolved cap: created=%v err=%v", created, err)
	}
	// Maintenance MUST NOT delete unresolved rows.
	if _, err := store2.MaintainHostReceipts(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := store2.GetHostReceipt(ctx, nsA.Namespace, "ws-unk-0", "cli-r", "ws-r"); err != nil || got.Disposition != HostDispositionOutcomeUnknown {
		t.Fatalf("MaintainHostReceipts lost unresolved row: got=%+v err=%v", got, err)
	}
	// Explicit acknowledgement frees 1 slot without fabricating outcome.
	acked, err := store2.AcknowledgeRetiredHostReceiptOutcomeUnknown(ctx, nsA.Namespace, "ws-unk-0", "cli-r")
	if err != nil || !acked {
		t.Fatalf("AcknowledgeRetiredHostReceiptOutcomeUnknown: acked=%v err=%v", acked, err)
	}
	gotAck, err := store2.GetHostReceipt(ctx, nsA.Namespace, "ws-unk-0", "cli-r", "ws-r")
	if original, ok := AcknowledgedOutcome(gotAck); err != nil || !ok || original != "outcome_unknown" {
		t.Fatalf("acked workspace receipt = %+v err=%v", gotAck, err)
	}
	if _, created, err := store2.ReserveHostReceipt(ctx, HostCommandReceipt{
		Namespace:    nsB.Namespace,
		CommandID:    "ws-after-ack-ok",
		PrincipalID:  "cli-r",
		WorkspaceID:  "ws-r",
		Method:       "session.create",
		IntentDigest: "sha256:ws-after-ack-ok",
	}); err != nil || !created {
		t.Fatalf("reserve after ack: created=%v err=%v", created, err)
	}
}
