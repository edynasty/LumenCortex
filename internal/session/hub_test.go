package session

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func openHubTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func createHubTestSession(t *testing.T, store *Store, id string) {
	t.Helper()
	if err := store.Create(context.Background(), Session{ID: id, Goal: "hub test"}); err != nil {
		t.Fatal(err)
	}
}

// TestMoveTaskLeasesDoesNotResurrectExpiredLease is a red-first regression test proving that
// MoveTaskLeases must never transfer or resurrect an expired work_unit_leases row.
func TestMoveTaskLeasesDoesNotResurrectExpiredLease(t *testing.T) {
	store := openHubTestStore(t)
	ctx := context.Background()
	createHubTestSession(t, store, "root")
	createHubTestSession(t, store, "source")
	createHubTestSession(t, store, "target")

	lease, err := store.ClaimTaskLease(ctx, TaskLease{
		RootID:  "root",
		UnitID:  "u1",
		Holder:  "source",
		LeaseID: "lease-1",
	}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	expiredAt := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
	if _, err := store.db.ExecContext(ctx,
		`UPDATE work_unit_leases SET expires_at = ? WHERE root_id = ? AND unit_id = ? AND lease_id = ?`,
		expiredAt, lease.RootID, lease.UnitID, lease.LeaseID,
	); err != nil {
		t.Fatal(err)
	}

	moved, err := store.MoveTaskLeases(ctx, "source", "target", time.Minute)
	if err != nil {
		t.Fatalf("MoveTaskLeases: %v", err)
	}
	if moved != 0 {
		t.Fatalf("MoveTaskLeases resurrected %d expired lease(s), want 0", moved)
	}
	leases, err := store.TaskLeases(ctx, "root")
	if err != nil {
		t.Fatal(err)
	}
	if len(leases) != 1 || leases[0].Holder != "source" || !leases[0].Expired {
		t.Fatalf("expired row mutated by MoveTaskLeases: %+v", leases)
	}
}

// TestTransferTaskLeasesExactCASAndBatchAtomicity pins exact lease ID / version (UpdatedAt) /
// expiry / holder CAS enforcement, zero silent preemption, fenced-target refusal, and multi-lease
// transaction atomicity.
func TestTransferTaskLeasesExactCASAndBatchAtomicity(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	createHubTestSession(t, store, "root")
	createHubTestSession(t, store, "source")
	createHubTestSession(t, store, "target")
	createHubTestSession(t, store, "other")
	createHubTestSession(t, store, "fenced")

	u1, err := store.ClaimTaskLease(ctx, TaskLease{RootID: "root", UnitID: "u1", Holder: "source", LeaseID: "l-u1"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	u2, err := store.ClaimTaskLease(ctx, TaskLease{RootID: "root", UnitID: "u2", Holder: "source", LeaseID: "l-u2"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	u3, err := store.ClaimTaskLease(ctx, TaskLease{RootID: "root", UnitID: "u3", Holder: "other", LeaseID: "l-u3"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	refOf := func(l TaskLease) TaskLeaseRef {
		return TaskLeaseRef{
			RootID:    l.RootID,
			UnitID:    l.UnitID,
			Holder:    l.Holder,
			LeaseID:   l.LeaseID,
			ExpiresAt: l.ExpiresAt,
			UpdatedAt: l.UpdatedAt,
		}
	}

	// Wrong lease ID fails closed.
	badID := refOf(u1)
	badID.LeaseID = "wrong-id"
	if _, err := store.TransferTaskLeases(ctx, TaskLeaseTransfer{From: "source", To: "target", TTL: time.Minute, Leases: []TaskLeaseRef{badID}}); !errors.Is(err, ErrLeaseNotHeld) {
		t.Fatalf("wrong lease ID: %v, want ErrLeaseNotHeld", err)
	}

	// Stale UpdatedAt version fails closed.
	badVer := refOf(u1)
	badVer.UpdatedAt = u1.UpdatedAt.Add(-time.Second)
	if _, err := store.TransferTaskLeases(ctx, TaskLeaseTransfer{From: "source", To: "target", TTL: time.Minute, Leases: []TaskLeaseRef{badVer}}); !errors.Is(err, ErrLeaseNotHeld) {
		t.Fatalf("stale version: %v, want ErrLeaseNotHeld", err)
	}

	// Stale ExpiresAt fails closed.
	badExp := refOf(u1)
	badExp.ExpiresAt = u1.ExpiresAt.Add(time.Second)
	if _, err := store.TransferTaskLeases(ctx, TaskLeaseTransfer{From: "source", To: "target", TTL: time.Minute, Leases: []TaskLeaseRef{badExp}}); !errors.Is(err, ErrLeaseNotHeld) {
		t.Fatalf("stale expiry: %v, want ErrLeaseNotHeld", err)
	}

	// Unauthorized holder (u3 is held by "other") fails closed — zero silent preemption.
	preempt := refOf(u3)
	preempt.Holder = "source"
	if _, err := store.TransferTaskLeases(ctx, TaskLeaseTransfer{From: "source", To: "target", TTL: time.Minute, Leases: []TaskLeaseRef{preempt}}); !errors.Is(err, ErrLeaseNotHeld) {
		t.Fatalf("silent preemption attempt: %v, want ErrLeaseNotHeld", err)
	}
	// Explicit holder mismatch in ref also fails closed.
	if _, err := store.TransferTaskLeases(ctx, TaskLeaseTransfer{From: "source", To: "target", TTL: time.Minute, Leases: []TaskLeaseRef{refOf(u3)}}); !errors.Is(err, ErrLeaseNotHeld) {
		t.Fatalf("ref holder mismatch: %v, want ErrLeaseNotHeld", err)
	}

	// Batch atomicity: u1 matches, u3 is held by "other" -> NEITHER moves.
	if _, err := store.TransferTaskLeases(ctx, TaskLeaseTransfer{From: "source", To: "target", TTL: time.Minute, Leases: []TaskLeaseRef{refOf(u1), preempt}}); !errors.Is(err, ErrLeaseNotHeld) {
		t.Fatalf("partial batch: %v, want ErrLeaseNotHeld", err)
	}
	heldBySource, err := store.LiveTaskLeasesHeldBy(ctx, "source")
	if err != nil || len(heldBySource) != 2 {
		t.Fatalf("batch rollback broke source holdings: %+v, err=%v", heldBySource, err)
	}

	// Fenced target fails closed with ErrFenced and moves nothing.
	if _, err := store.RevokeSession(ctx, "fenced", "test_fence"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.TransferTaskLeases(ctx, TaskLeaseTransfer{From: "source", To: "fenced", TTL: time.Minute, Leases: []TaskLeaseRef{refOf(u1)}}); !errors.Is(err, ErrFenced) {
		t.Fatalf("fenced target: %v, want ErrFenced", err)
	}

	// Exact transfer of ONLY u1 moves u1 with a fresh LeaseID and advanced UpdatedAt, leaving u2 on source.
	var receipt []TransferredTaskLease
	moved, err := store.TransferTaskLeases(ctx, TaskLeaseTransfer{
		From:        "source",
		To:          "target",
		TTL:         5 * time.Minute,
		Leases:      []TaskLeaseRef{refOf(u1)},
		Transferred: &receipt,
	})
	if err != nil {
		t.Fatalf("exact transfer u1: %v", err)
	}
	if len(moved) != 1 || len(receipt) != 1 {
		t.Fatalf("moved=%d receipt=%d, want 1", len(moved), len(receipt))
	}
	if moved[0].After.Holder != "target" || moved[0].After.LeaseID == u1.LeaseID || !moved[0].After.UpdatedAt.After(u1.UpdatedAt) {
		t.Fatalf("unexpected transferred lease identity: before=%+v after=%+v", moved[0].Before, moved[0].After)
	}
	// Old lease ID from source can no longer renew the transferred lease.
	if _, err := store.RenewTaskLease(ctx, "root", "u1", "source", u1.LeaseID, time.Minute); !errors.Is(err, ErrLeaseNotHeld) {
		t.Fatalf("former source renewed with old lease ID: %v", err)
	}
	// Replaying the same stale transfer fails closed.
	if _, err := store.TransferTaskLeases(ctx, TaskLeaseTransfer{From: "source", To: "other", TTL: time.Minute, Leases: []TaskLeaseRef{refOf(u1)}}); !errors.Is(err, ErrLeaseNotHeld) {
		t.Fatalf("replayed stale transfer: %v, want ErrLeaseNotHeld", err)
	}

	// Durability across close/reopen.
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	all, err := reopened.LiveTaskLeasesOnRoot(ctx, "root")
	if err != nil {
		t.Fatal(err)
	}
	byUnit := map[string]TaskLease{}
	for _, l := range all {
		byUnit[l.UnitID] = l
	}
	if byUnit["u1"].Holder != "target" || byUnit["u1"].LeaseID != moved[0].After.LeaseID {
		t.Fatalf("reopened u1 = %+v, want holder=target leaseID=%s", byUnit["u1"], moved[0].After.LeaseID)
	}
	if byUnit["u2"].Holder != "source" || byUnit["u2"].LeaseID != u2.LeaseID {
		t.Fatalf("reopened u2 = %+v, want untouched source lease %s", byUnit["u2"], u2.LeaseID)
	}
	if byUnit["u3"].Holder != "other" || byUnit["u3"].LeaseID != u3.LeaseID {
		t.Fatalf("reopened u3 = %+v, want untouched other lease %s", byUnit["u3"], u3.LeaseID)
	}
}

// TestRollbackTaskLeasesNeverStealsPreExistingOrRenewedTargetLeases proves that exact-CAS rollback
// restores ONLY the exact transferred row and never touches pre-existing target leases or rows
// whose holder/version changed after transfer.
func TestRollbackTaskLeasesNeverStealsPreExistingOrRenewedTargetLeases(t *testing.T) {
	store := openHubTestStore(t)
	ctx := context.Background()
	createHubTestSession(t, store, "root")
	createHubTestSession(t, store, "source")
	createHubTestSession(t, store, "target")

	u1, err := store.ClaimTaskLease(ctx, TaskLease{RootID: "root", UnitID: "u1", Holder: "source", LeaseID: "src-u1"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	u2, err := store.ClaimTaskLease(ctx, TaskLease{RootID: "root", UnitID: "u2", Holder: "target", LeaseID: "tgt-u2"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	moved, err := store.TransferTaskLeases(ctx, TaskLeaseTransfer{
		From: "source",
		To:   "target",
		TTL:  5 * time.Minute,
		Leases: []TaskLeaseRef{{
			RootID:    u1.RootID,
			UnitID:    u1.UnitID,
			Holder:    u1.Holder,
			LeaseID:   u1.LeaseID,
			ExpiresAt: u1.ExpiresAt,
			UpdatedAt: u1.UpdatedAt,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Rollback restores u1 to source with original LeaseID/ExpiresAt/UpdatedAt, and leaves u2 untouched on target.
	restored, err := store.RollbackTaskLeases(ctx, moved)
	if err != nil || restored != 1 {
		t.Fatalf("RollbackTaskLeases: restored=%d err=%v, want 1", restored, err)
	}
	all, err := store.LiveTaskLeasesOnRoot(ctx, "root")
	if err != nil {
		t.Fatal(err)
	}
	byUnit := map[string]TaskLease{}
	for _, l := range all {
		byUnit[l.UnitID] = l
	}
	if byUnit["u1"].Holder != "source" || byUnit["u1"].LeaseID != u1.LeaseID || !byUnit["u1"].ExpiresAt.Equal(u1.ExpiresAt) || !byUnit["u1"].UpdatedAt.Equal(u1.UpdatedAt) {
		t.Fatalf("u1 after rollback = %+v, want original %+v", byUnit["u1"], u1)
	}
	if byUnit["u2"].Holder != "target" || byUnit["u2"].LeaseID != u2.LeaseID || !byUnit["u2"].UpdatedAt.Equal(u2.UpdatedAt) {
		t.Fatalf("target pre-existing u2 was modified by rollback: %+v, want %+v", byUnit["u2"], u2)
	}

	// Transfer u1 again, let target renew it (advancing UpdatedAt/ExpiresAt), then attempt rollback:
	// rollback must NOT steal the renewed lease!
	moved2, err := store.TransferTaskLeases(ctx, TaskLeaseTransfer{
		From: "source",
		To:   "target",
		TTL:  5 * time.Minute,
		Leases: []TaskLeaseRef{{
			RootID:    u1.RootID,
			UnitID:    u1.UnitID,
			Holder:    u1.Holder,
			LeaseID:   u1.LeaseID,
			ExpiresAt: u1.ExpiresAt,
			UpdatedAt: u1.UpdatedAt,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	renewed, err := store.RenewTaskLease(ctx, "root", "u1", "target", moved2[0].After.LeaseID, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	restored2, err := store.RollbackTaskLeases(ctx, moved2)
	if err != nil || restored2 != 0 {
		t.Fatalf("rollback of renewed lease: restored=%d err=%v, want 0", restored2, err)
	}
	after, err := store.LiveTaskLeasesHeldBy(ctx, "target")
	if err != nil || len(after) != 2 {
		t.Fatalf("target leases after skipped rollback: %+v, err=%v", after, err)
	}
	foundRenewed := false
	for _, l := range after {
		if l.UnitID == "u1" && l.LeaseID == renewed.LeaseID && l.Holder == "target" {
			foundRenewed = true
		}
	}
	if !foundRenewed {
		t.Fatalf("renewed lease u1 lost: %+v", after)
	}
}

// TestTransferTaskLeasesConcurrentOnlyOneWins verifies under -race that concurrent exact-CAS
// transfers of the same lease admit at most one winner and fail all others closed.
func TestTransferTaskLeasesConcurrentOnlyOneWins(t *testing.T) {
	store := openHubTestStore(t)
	ctx := context.Background()
	createHubTestSession(t, store, "root")
	createHubTestSession(t, store, "source")
	const contenders = 8
	targets := make([]string, contenders)
	for i := range contenders {
		targets[i] = "target-" + string(rune('a'+i))
		createHubTestSession(t, store, targets[i])
	}
	u1, err := store.ClaimTaskLease(ctx, TaskLease{RootID: "root", UnitID: "u1", Holder: "source", LeaseID: "race-u1"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	ref := TaskLeaseRef{
		RootID:    u1.RootID,
		UnitID:    u1.UnitID,
		Holder:    u1.Holder,
		LeaseID:   u1.LeaseID,
		ExpiresAt: u1.ExpiresAt,
		UpdatedAt: u1.UpdatedAt,
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, contenders)
	for i := range contenders {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			_, errs[idx] = store.TransferTaskLeases(ctx, TaskLeaseTransfer{
				From:   "source",
				To:     targets[idx],
				TTL:    time.Minute,
				Leases: []TaskLeaseRef{ref},
			})
		}(i)
	}
	close(start)
	wg.Wait()

	winners := 0
	var winner string
	for i, err := range errs {
		if err == nil {
			winners++
			winner = targets[i]
		} else if !errors.Is(err, ErrLeaseNotHeld) {
			t.Fatalf("contender %d unexpected err: %v", i, err)
		}
	}
	if winners != 1 {
		t.Fatalf("winners=%d, want exactly 1 (errs=%v)", winners, errs)
	}
	live, err := store.LiveTaskLeasesOnRoot(ctx, "root")
	if err != nil || len(live) != 1 || live[0].Holder != winner {
		t.Fatalf("live leases after race = %+v (err=%v), want 1 held by %s", live, err, winner)
	}
}

func TestBeginRunAtomicTaskLeaseTransferAndRollback(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"root", "source", "target"} {
		if err := store.Create(ctx, Session{ID: id, Goal: id, Status: "completed"}); err != nil {
			t.Fatal(err)
		}
	}
	ns, err := store.EnsureActiveHostNamespace(ctx, "p1", "ws1")
	if err != nil {
		t.Fatal(err)
	}
	liveLease, err := store.ClaimTaskLease(ctx, TaskLease{RootID: "root", UnitID: "u1", Holder: "source", LeaseID: "l-live"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	expiredLease, err := store.ClaimTaskLease(ctx, TaskLease{RootID: "root", UnitID: "u-exp", Holder: "source", LeaseID: "l-exp"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
	if _, err := store.db.ExecContext(ctx, `UPDATE work_unit_leases SET expires_at=? WHERE root_id='root' AND unit_id='u-exp'`, past); err != nil {
		t.Fatal(err)
	}
	expiredLease.ExpiresAt = parseTime(past)

	// 1) Exact tuple mismatch (stale LeaseID / expired lease) must roll back the entire BeginRun tx:
	// target stays non-running, run_epoch stays 0, zero messages inserted, leases untouched.
	for name, badRef := range map[string]TaskLeaseRef{
		"wrong_lease_id": {
			RootID: "root", UnitID: "u1", Holder: "source", LeaseID: "l-wrong",
			ExpiresAt: liveLease.ExpiresAt, UpdatedAt: liveLease.UpdatedAt,
		},
		"wrong_version": {
			RootID: "root", UnitID: "u1", Holder: "source", LeaseID: liveLease.LeaseID,
			ExpiresAt: liveLease.ExpiresAt, UpdatedAt: liveLease.UpdatedAt.Add(-time.Second),
		},
		"expired_lease": {
			RootID: "root", UnitID: "u-exp", Holder: "source", LeaseID: expiredLease.LeaseID,
			ExpiresAt: expiredLease.ExpiresAt, UpdatedAt: expiredLease.UpdatedAt,
		},
	} {
		t.Run(name, func(t *testing.T) {
			var moved []TransferredTaskLease
			_, _, err := store.BeginRun(ctx, "target", RunStart{
				RunID: "run-bad-" + name,
				TaskLeaseTransfer: &TaskLeaseTransfer{
					From:        "source",
					To:          "target",
					TTL:         2 * time.Minute,
					Leases:      []TaskLeaseRef{badRef},
					Transferred: &moved,
				},
			})
			if !errors.Is(err, ErrLeaseNotHeld) {
				t.Fatalf("BeginRun(%s) err = %v, want ErrLeaseNotHeld", name, err)
			}
			if len(moved) != 0 {
				t.Fatalf("failed BeginRun populated Transferred: %+v", moved)
			}
			row, err := store.Get(ctx, "target")
			if err != nil {
				t.Fatal(err)
			}
			if row.Status == "running" || row.RunEpoch != 0 {
				t.Fatalf("failed BeginRun mutated target session: status=%q epoch=%d", row.Status, row.RunEpoch)
			}
		})
	}

	// 2) CommitGuard refusal must roll back BOTH target admission, HostReceipt, AND lease transfer.
	var guardMoved []TransferredTaskLease
	guardErr := errors.New("commit guard denied")
	_, _, err = store.BeginRun(ctx, "target", RunStart{
		RunID: "run-guard-denied",
		HostReceipt: &HostCommandReceipt{
			Namespace: ns.Namespace, CommandID: "cmd-guard-denied", PrincipalID: "p1",
			WorkspaceID: "ws1", Method: "start", IntentDigest: "sha256:aaa",
		},
		TaskLeaseTransfer: &TaskLeaseTransfer{
			From: "source", To: "target", TTL: 2 * time.Minute,
			Leases: []TaskLeaseRef{{
				RootID: "root", UnitID: "u1", Holder: "source", LeaseID: liveLease.LeaseID,
				ExpiresAt: liveLease.ExpiresAt, UpdatedAt: liveLease.UpdatedAt,
			}},
			Transferred: &guardMoved,
		},
		CommitGuard: func(context.Context, func() error) error { return guardErr },
	})
	if !errors.Is(err, guardErr) {
		t.Fatalf("CommitGuard BeginRun err = %v, want %v", err, guardErr)
	}
	if len(guardMoved) != 0 {
		t.Fatalf("CommitGuard-refused BeginRun populated Transferred: %+v", guardMoved)
	}
	row, err := store.Get(ctx, "target")
	if err != nil || row.Status == "running" || row.RunEpoch != 0 {
		t.Fatalf("CommitGuard-refused BeginRun mutated target: row=%+v err=%v", row, err)
	}
	if _, err := store.GetHostReceipt(ctx, ns.Namespace, "cmd-guard-denied", "p1", "ws1"); !errors.Is(err, ErrHostReceiptNotFound) {
		t.Fatalf("CommitGuard-refused BeginRun persisted HostReceipt: err=%v, want ErrHostReceiptNotFound", err)
	}
	liveAfterGuard, err := store.LiveTaskLeasesOnRoot(ctx, "root")
	if err != nil || len(liveAfterGuard) != 1 || liveAfterGuard[0].Holder != "source" ||
		liveAfterGuard[0].LeaseID != liveLease.LeaseID || !liveAfterGuard[0].UpdatedAt.Equal(liveLease.UpdatedAt) {
		t.Fatalf("CommitGuard refusal mutated lease: %+v (err=%v)", liveAfterGuard, err)
	}

	// 3) Happy path with HostReceipt + CommitGuard + TaskLeaseTransfer commits atomically in one tx.
	var committedMoved []TransferredTaskLease
	guardCalled := false
	committedRow, _, err := store.BeginRun(ctx, "target", RunStart{
		RunID: "run-ok",
		HostReceipt: &HostCommandReceipt{
			Namespace: ns.Namespace, CommandID: "cmd-ok", PrincipalID: "p1",
			WorkspaceID: "ws1", Method: "start", IntentDigest: "sha256:bbb",
		},
		TaskLeaseTransfer: &TaskLeaseTransfer{
			From: "source", To: "target", TTL: 2 * time.Minute,
			Leases: []TaskLeaseRef{{
				RootID: "root", UnitID: "u1", Holder: "source", LeaseID: liveLease.LeaseID,
				ExpiresAt: liveLease.ExpiresAt, UpdatedAt: liveLease.UpdatedAt,
			}},
			Transferred: &committedMoved,
		},
		CommitGuard: func(_ context.Context, commit func() error) error {
			guardCalled = true
			return commit()
		},
	})
	if err != nil {
		t.Fatalf("atomic BeginRun failed: %v", err)
	}
	if !guardCalled || committedRow.Status != "running" || committedRow.RunEpoch != 1 {
		t.Fatalf("unexpected committed BeginRun state: guardCalled=%v row=%+v", guardCalled, committedRow)
	}
	if len(committedMoved) != 1 || committedMoved[0].After.Holder != "target" ||
		committedMoved[0].After.LeaseID == liveLease.LeaseID ||
		!committedMoved[0].After.UpdatedAt.After(liveLease.UpdatedAt) {
		t.Fatalf("unexpected committedMoved receipt: %+v", committedMoved)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen and verify all three writes (session, receipt, lease transfer) are durable together.
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	reopenedRow, err := reopened.Get(ctx, "target")
	if err != nil || reopenedRow.Status != "running" || reopenedRow.RunEpoch != 1 {
		t.Fatalf("reopened target = %+v (err=%v)", reopenedRow, err)
	}
	rec, err := reopened.GetHostReceipt(ctx, ns.Namespace, "cmd-ok", "p1", "ws1")
	if err != nil || rec.RunID != "run-ok" || rec.RunEpoch != 1 {
		t.Fatalf("reopened HostReceipt = %+v err=%v", rec, err)
	}
	reopenedLive, err := reopened.LiveTaskLeasesOnRoot(ctx, "root")
	if err != nil || len(reopenedLive) != 1 || reopenedLive[0].Holder != "target" ||
		reopenedLive[0].LeaseID != committedMoved[0].After.LeaseID {
		t.Fatalf("reopened live leases = %+v (err=%v)", reopenedLive, err)
	}
}
