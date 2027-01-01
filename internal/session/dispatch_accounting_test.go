package session

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

func ledgerReceipt(j dispatch.Job) dispatch.Evidence {
	return dispatch.Evidence{ResultID: "result_worker", DispatchID: j.ID, OrderDigest: j.Order.Digest, Harness: j.Order.Harness,
		State: "failed", UsageKnown: true, CleanupConfirmed: true, Requests: 1, WallMS: 25,
		Target: dispatch.RunRef{WorkspaceID: j.Order.WorkspaceID, Incarnation: j.Order.Incarnation, SessionID: "work", RunID: "worker", CheckoutID: "checkout", Epoch: 1}}
}

func TestDispatchAccountingBounds(t *testing.T) {
	for _, tc := range []struct {
		name           string
		requests, wall int64
		want           string
	}{
		{"time overrun is not a count error", 1, 50123, `r.state='settled' AND r.active_ms=50000 AND r.overrun_ms=123 AND b.active_ms=50000 AND b.requests=1`},
		{"count overflow remains visible", 4, 42, `r.state='frozen' AND r.requests=4 AND b.requests=4 AND d.state='blocked' AND d.reason='usage_overflow'`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, j := claimedLedgerJob(t)
			e := ledgerReceipt(j)
			e.Requests, e.WallMS = tc.requests, tc.wall
			e.Digest = dispatch.EvidenceDigest(e)
			for range 2 {
				if err := s.FinishDispatch(t.Context(), j.Lease, e, false); err != nil {
					t.Fatal(err)
				}
			}
			if count(t, s, `SELECT count(*) FROM bot_dispatch_reservations r JOIN bot_dispatches d USING(dispatch_id) JOIN campaign_budgets b USING(goal_id) WHERE `+tc.want) != 1 {
				t.Fatal("incorrect debit or missing quarantine")
			}
		})
	}
}

func TestDispatchAccountingRejectsInvalid(t *testing.T) {
	s, j := claimedLedgerJob(t)
	ctx := t.Context()
	if err := s.DispatchStarted(ctx, j.Lease, ledgerReceipt(j).Target); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*dispatch.Evidence){
		func(e *dispatch.Evidence) { e.Requests = -1 }, func(e *dispatch.Evidence) { e.Tools = -1 }, func(e *dispatch.Evidence) { e.WallMS = -1 },
		func(e *dispatch.Evidence) { e.Target.Epoch++ }, func(e *dispatch.Evidence) { e.OrderDigest = sha("d") }, func(e *dispatch.Evidence) { e.Target.Incarnation = "other" },
	} {
		e := ledgerReceipt(j)
		change(&e)
		e.Digest = dispatch.EvidenceDigest(e)
		if err := s.FinishDispatch(ctx, j.Lease, e, false); err == nil {
			t.Fatal("invalid evidence committed", e)
		}
	}
	if count(t, s, `SELECT count(*) FROM bot_dispatch_reservations WHERE state='held' AND attempts=0 AND requests=0`) != 1 {
		t.Fatal("rejected fact released reservation")
	}
}

func TestDispatchAccountingHistory(t *testing.T) {
	s, j := claimedLedgerJob(t)
	ctx := t.Context()
	e := ledgerReceipt(j)
	e.UsageKnown, e.CleanupConfirmed = false, false
	e.Digest = dispatch.EvidenceDigest(e)
	if err := s.FinishDispatch(ctx, j.Lease, e, false); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.AckDispatch(ctx, j.ID, e.ResultID); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Dir(s.Path())
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err := reopened.ClaimDispatch(ctx, "restarted"); !errors.Is(err, ErrNotFound) {
		t.Fatal("frozen became executable", err)
	}
	if count(t, reopened, `SELECT count(*) FROM campaign_budgets WHERE attempts=1 AND requests=1 AND active_ms=25 AND unknown_tools=1 AND unknown_requests=2 AND unknown_ms=49975`) != 1 {
		t.Fatal("frozen debit lost across ACK and restart")
	}
}

func disconnectLedger(t *testing.T, s *Store, j dispatch.Job) dispatch.Evidence {
	t.Helper()
	e := dispatch.Evidence{DispatchID: j.ID, ResultID: "result_" + j.ID, OrderDigest: j.Order.Digest, Harness: j.Order.Harness, State: "blocked", Reason: "effect_unknown", WallMS: 212}
	e.Digest = dispatch.EvidenceDigest(e)
	if err := s.FinishDisconnectedDispatch(t.Context(), j.Lease, e); err != nil {
		t.Fatal(err)
	}
	if err := s.AckDispatch(t.Context(), j.ID, e.ResultID); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestDispatchAccountingLateNegative(t *testing.T) {
	for _, state := range []string{"cancelled", "blocked"} {
		t.Run(state, func(t *testing.T) {
			s, j := claimedLedgerJob(t)
			ctx := t.Context()
			original := disconnectLedger(t, s, j)
			if count(t, s, `SELECT count(*) FROM goals WHERE desired='active' AND state='paused' AND reason='waiting_reconcile' AND due_ms IS NULL AND reconcile_event_revision IS NOT NULL`) != 1 {
				t.Fatal("unresolved result did not park and alert")
			}
			if count(t, s, `SELECT count(*) FROM bot_dispatch_reservations WHERE state='frozen' AND provisional_ms=212 AND attempts=0 AND unknown_attempts=1 AND active_ms=0 AND unknown_ms=50000`) != 1 {
				t.Fatal("provisional wall was charged as usage")
			}
			if _, err := s.NextFrozenDispatch(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := s.NextFrozenDispatch(ctx); !errors.Is(err, ErrNotFound) {
				t.Fatal("hot retry", err)
			}
			path := filepath.Dir(s.Path())
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			s, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if _, err = s.NextFrozenDispatch(ctx); !errors.Is(err, ErrNotFound) {
				t.Fatal("restart lost backoff", err)
			}
			if _, err = s.db.Exec(`UPDATE bot_dispatches SET lease_ms=0`); err != nil {
				t.Fatal(err)
			}
			frozen, err := s.NextFrozenDispatch(ctx)
			if err != nil || frozen.ID != j.ID || frozen.Owner != "" || frozen.State != "blocked" {
				t.Fatal("bad reconciliation claim", frozen, err)
			}
			e := ledgerReceipt(j)
			e.State, e.ResultID, e.WallMS, e.Requests = state, "authoritative", 0, 0
			e.Target.RunID, e.Target.Epoch = "", 0
			e.Digest = dispatch.EvidenceDigest(e)
			for _, change := range []func(*dispatch.Job, *dispatch.Evidence){
				func(j *dispatch.Job, e *dispatch.Evidence) { j.Home = "other" }, func(j *dispatch.Job, e *dispatch.Evidence) { j.Order.ID = "other" },
				func(j *dispatch.Job, e *dispatch.Evidence) { j.Order.GrantID = "other" }, func(j *dispatch.Job, e *dispatch.Evidence) { j.Order.EpisodeID = "other" },
				func(j *dispatch.Job, e *dispatch.Evidence) { j.Order.GrantRevision++ }, func(j *dispatch.Job, e *dispatch.Evidence) { j.Order.Harness = "omp" },
				func(j *dispatch.Job, e *dispatch.Evidence) {
					e.Target.WorkspaceID = "other"
					e.Digest = dispatch.EvidenceDigest(*e)
				},
				func(j *dispatch.Job, e *dispatch.Evidence) {
					e.OrderDigest = sha("d")
					e.Digest = dispatch.EvidenceDigest(*e)
				},
				func(j *dispatch.Job, e *dispatch.Evidence) { e.Digest = e.OrderDigest },
			} {
				bad, proof := frozen, e
				change(&bad, &proof)
				if err := s.ReconcileFrozenDispatch(ctx, bad, proof); err == nil {
					t.Fatal("mismatched proof released debit")
				}
			}
			if count(t, s, `SELECT count(*) FROM campaign_budgets WHERE unknown_attempts=1 AND unknown_requests=3 AND unknown_tools=1 AND unknown_ms=50000`) != 1 {
				t.Fatal("invalid proof changed balance")
			}
			for range 2 {
				if err = s.ReconcileFrozenDispatch(ctx, frozen, e); err != nil {
					t.Fatal(err)
				}
			}
			if count(t, s, `SELECT count(*) FROM bot_dispatch_reservations r JOIN campaign_budgets b WHERE r.state='released' AND r.reconciled_from_result_id='authoritative' AND r.provisional_ms=212 AND b.attempts=0 AND b.requests=0 AND b.tools=0 AND b.active_ms=0 AND b.unknown_attempts=0 AND b.unknown_requests=0 AND b.unknown_tools=0 AND b.unknown_ms=0`) != 1 {
				t.Fatal("zero-start did not release exactly once")
			}
			if count(t, s, `SELECT count(*) FROM goals WHERE reason<>'waiting_reconcile' AND reconcile_event_revision IS NULL`) != 1 {
				t.Fatal("authoritative receipt failed to clear the last obligation")
			}
			j, err = s.Dispatch(ctx, j.ID)
			if err != nil || j.Evidence == nil || j.Evidence.Digest != original.Digest || j.State == "succeeded" {
				t.Fatal("synthetic receipt was replaced", j, err)
			}
			late, err := s.NextDispatchAck(ctx)
			if err != nil || late.ID != j.ID || late.Evidence != nil {
				t.Fatal("late ACK must reload authoritative proof", err)
			}
			if err = s.AckDispatch(ctx, j.ID, "other"); err == nil {
				t.Fatal("foreign ACK accepted")
			}
			for range 2 {
				if err = s.AckDispatch(ctx, j.ID, e.ResultID); err != nil {
					t.Fatal(err)
				}
			}
			e.ResultID = "second"
			e.Digest = dispatch.EvidenceDigest(e)
			if err = s.ReconcileFrozenDispatch(ctx, frozen, e); err == nil {
				t.Fatal("changed proof accepted")
			}
			if n := count(t, s, `SELECT count(*) FROM bot_dispatch_commands WHERE action='reconcile_dispatch'`); n != 1 {
				t.Fatal("operation receipt count", n)
			}
		})
	}
}

func TestDispatchAccountingHistoricalDelta(t *testing.T) {
	s, j := claimedLedgerJob(t)
	ctx := t.Context()
	disconnectLedger(t, s, j)
	// Reproduce a pre-0053 partially settled reservation and unrelated spend.
	if _, err := s.db.Exec(`UPDATE bot_dispatch_reservations SET max_requests=5, attempts=1,unknown_attempts=0,requests=2,unknown_requests=3,active_ms=10,unknown_ms=49990,provisional_ms=0;
UPDATE campaign_budgets SET attempts=3,unknown_attempts=0,requests=7,unknown_requests=4,active_ms=610,unknown_ms=49990`); err != nil {
		t.Fatal(err)
	}
	e := ledgerReceipt(j)
	e.Requests = 4
	e.Digest = dispatch.EvidenceDigest(e)
	for range 2 {
		if err := s.ReconcileFrozenDispatch(ctx, j, e); err != nil {
			t.Fatal(err)
		}
	}
	if count(t, s, `SELECT count(*) FROM campaign_budgets WHERE attempts=3 AND requests=9 AND unknown_requests=1 AND unknown_tools=0 AND active_ms=625 AND unknown_ms=0`) != 1 {
		t.Fatal("reconciled absolute instead of per-reservation delta")
	}
}

func TestDispatchAccountingCleanupOnly(t *testing.T) {
	for _, known := range []bool{true, false} {
		s, j := claimedLedgerJob(t)
		ctx := t.Context()
		e := ledgerReceipt(j)
		e.UsageKnown, e.CleanupConfirmed = known, false
		e.Digest = dispatch.EvidenceDigest(e)
		if err := s.FinishDispatch(ctx, j.Lease, e, false); err != nil {
			t.Fatal(err)
		}
		j, err := s.Dispatch(ctx, j.ID)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err = s.ConfirmFrozenDispatchCleanup(ctx, j); err != nil {
				t.Fatal(err)
			}
		}
		if count(t, s, `SELECT count(*) FROM bot_dispatch_reservations WHERE effect_confirmed=1 AND usage_known=? AND (state='settled')=? AND requests=1 AND active_ms=25 AND unknown_requests=?`, known, known, map[bool]int{false: 2, true: 0}[known]) != 1 {
			t.Fatal("cleanup alone changed usage", known)
		}
	}
}

func TestDispatchAccountingIncompleteProof(t *testing.T) {
	for _, cleanupFirst := range []bool{false, true} {
		s, j := claimedLedgerJob(t)
		ctx := t.Context()
		disconnectLedger(t, s, j)
		e := ledgerReceipt(j)
		e.CleanupConfirmed = false
		e.Digest = dispatch.EvidenceDigest(e)
		if cleanupFirst {
			if err := s.ConfirmFrozenDispatchCleanup(ctx, j); err != nil {
				t.Fatal(err)
			}
			if count(t, s, `SELECT count(*) FROM bot_dispatch_reservations WHERE state='frozen' AND usage_known=0 AND effect_confirmed=1 AND unknown_requests=3 AND unknown_attempts=1`) != 1 {
				t.Fatal("cleanup forgave an unknown charge")
			}
		}
		if err := s.ReconcileFrozenDispatch(ctx, j, e); err != nil {
			t.Fatal(err)
		}
		if !cleanupFirst && count(t, s, `SELECT count(*) FROM bot_dispatch_reservations WHERE state='frozen' AND usage_known=1 AND effect_confirmed=0 AND unknown_requests=0 AND unknown_ms=0`) != 1 {
			t.Fatal("known debt must not stand in for cleanup")
		}
		for range 2 {
			if err := s.ConfirmFrozenDispatchCleanup(ctx, j); err != nil {
				t.Fatal(err)
			}
			if err := s.ReconcileFrozenDispatch(ctx, j, e); err != nil {
				t.Fatal(err)
			}
		}
		if count(t, s, `SELECT count(*) FROM bot_dispatch_reservations r JOIN campaign_budgets b WHERE r.state='settled' AND r.effect_confirmed=1 AND b.requests=1 AND b.attempts=1 AND b.active_ms=25 AND b.unknown_attempts=0 AND b.unknown_requests=0 AND b.unknown_ms=0`) != 1 {
			t.Fatal("confirmation and usage did not commute")
		}
	}
}

func TestDispatchAccountingMissingReservation(t *testing.T) {
	s, j := claimedLedgerJob(t)
	ctx := t.Context()
	if _, err := s.db.Exec(`DELETE FROM bot_dispatch_reservations WHERE dispatch_id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	e := ledgerReceipt(j)
	e.Digest = dispatch.EvidenceDigest(e)
	if err := s.FinishDispatch(ctx, j.Lease, e, false); !errors.Is(err, ErrBotConflict) {
		t.Fatal("missing reservation was free", err)
	}
	if count(t, s, `SELECT count(*) FROM bot_dispatches d JOIN goals g USING(goal_id) WHERE d.state='cancelling' AND d.owner='' AND d.result_id IS NULL AND g.state='blocked' AND g.reason='reservation_mismatch'`) != 1 {
		t.Fatal("missing reservation not quarantined")
	}
	if _, err := s.ClaimDispatch(ctx, "cleanup"); !errors.Is(err, ErrNotFound) {
		t.Fatal("unbounded cleanup retries", err)
	}
	if _, err := s.db.Exec(`UPDATE bot_dispatches SET lease_ms=0 WHERE dispatch_id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	cancel, err := s.ClaimDispatch(ctx, "cleanup")
	if err != nil || cancel.State != "cancelling" || cancel.Fence <= j.Fence || s.CheckDispatch(ctx, cancel.Lease) == nil {
		t.Fatal("invalid cleanup authority", cancel, err)
	}
}

func TestDispatchAccountingAtomicRecovery(t *testing.T) {
	s, j := claimedLedgerJob(t)
	ctx := t.Context()
	disconnectLedger(t, s, j)
	if _, err := s.db.Exec(`CREATE TRIGGER fail_ledger_receipt BEFORE INSERT ON bot_dispatch_commands WHEN NEW.action='reconcile_dispatch' BEGIN SELECT RAISE(ABORT,'receipt failure'); END`); err != nil {
		t.Fatal(err)
	}
	e := ledgerReceipt(j)
	e.Digest = dispatch.EvidenceDigest(e)
	if err := s.ReconcileFrozenDispatch(ctx, j, e); err == nil {
		t.Fatal("committed without dedupe receipt")
	}
	if count(t, s, `SELECT count(*) FROM bot_dispatch_reservations r JOIN campaign_budgets b WHERE r.state='frozen' AND r.reconciled_from_result_id IS NULL AND b.unknown_requests=3 AND b.requests=0`) != 1 || count(t, s, `SELECT count(*) FROM bot_dispatch_outbox WHERE kind='ack'`) != 0 {
		t.Fatal("partial commit on receipt failure")
	}
	if _, err := s.db.Exec(`DROP TRIGGER fail_ledger_receipt`); err != nil {
		t.Fatal(err)
	}
	if err := s.ReconcileFrozenDispatch(ctx, j, e); err != nil {
		t.Fatal(err)
	}
	if _, err := s.NextFrozenDispatch(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatal("recovered receipt remains queued", err)
	}
}

func TestDispatchAccountingHomeAbandon(t *testing.T) {
	s, j := claimedLedgerJob(t)
	ctx := t.Context()
	e := ledgerReceipt(j)
	e.UsageKnown, e.CleanupConfirmed = false, false
	e.Digest = dispatch.EvidenceDigest(e)
	if err := s.FinishDispatch(ctx, j.Lease, e, false); err != nil {
		t.Fatal(err)
	}
	j, err := s.Dispatch(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	cmd := dispatch.Command{Action: "resolve", OperationID: "abandon", Actor: j.Order.Issuer, IntentDigest: "hmac-" + sha("d"), BotID: j.Order.BotID, AuthorityRevision: j.Order.AuthorityRevision, DispatchID: j.ID, Revision: j.ControlRevision, Reason: "abandon"}
	if _, err = s.DispatchCommand(ctx, cmd); err != nil {
		t.Fatal(err)
	}
	if count(t, s, `SELECT count(*) FROM bot_dispatch_reservations WHERE state='frozen' AND usage_known=0 AND effect_confirmed=0 AND unknown_requests=2 AND unknown_ms=49975`) != 1 {
		t.Fatal("Home abandon forgave debt or proved cleanup")
	}
	if ack, err := s.NextDispatchAck(ctx); err != nil || ack.Evidence == nil || ack.Evidence.Digest != e.Digest {
		t.Fatal("abandon consumed transport ACK", err)
	}
	if _, err := s.NextFrozenDispatch(ctx); err != nil {
		t.Fatal("abandon stopped reconciliation", err)
	}
}

func TestDispatchAccountingLateAfterPrivacyFence(t *testing.T) {
	s, j := claimedLedgerJob(t)
	ctx := t.Context()
	disconnectLedger(t, s, j)
	g, err := s.Goal(ctx, j.Order.GoalID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO source_fences(scope_kind,scope_ref,epoch,reason,state,created_at,updated_at)VALUES('privacy',?,1,'removed','active','t','t')`, g.ControlSessionID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE bot_work_orders SET spec=json_remove(spec,'$.limits')`); err != nil {
		t.Fatal(err)
	}
	job, err := s.NextFrozenDispatch(ctx)
	if err != nil || job.Order.Objective != "" || job.Order.Limits.WallMS != 50000 || job.Order.Limits.Tools != 1 {
		t.Fatal("cleanup lost reservation after fence", err)
	}
	e := ledgerReceipt(job)
	e.Digest = dispatch.EvidenceDigest(e)
	if err = s.ReconcileFrozenDispatch(ctx, job, e); err != nil {
		t.Fatal(err)
	}
	if count(t, s, `SELECT count(*) FROM goals JOIN campaign_budgets USING(goal_id) WHERE state='blocked' AND reason='session_fenced' AND objective='' AND requests=1 AND unknown_requests=0`) != 1 {
		t.Fatal("settlement restored authority or lost spend")
	}
}

func TestDispatchAccountingFairBackoff(t *testing.T) {
	ctx := t.Context()
	s, first := claimedLedgerJob(t)
	disconnectLedger(t, s, first)
	g, err := s.Goal(ctx, first.Order.GoalID)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.CreateGoal(ctx, g.GoalSpec)
	if err != nil {
		t.Fatal(err)
	}
	o := first.Order
	o.GoalID = second.ID
	cmd := dispatch.Command{ContractMinor: 21, BotID: o.BotID, AuthorityRevision: o.AuthorityRevision, Actor: o.Issuer, ConfigDigest: o.ConfigDigest, Spec: o.Spec, IntentDigest: "hmac-" + sha("b")}
	for _, action := range []string{"prepareOrder", "authorize", "start"} {
		cmd.Action, cmd.OperationID = action, "second_"+action
		r, err := s.DispatchCommand(ctx, cmd)
		if err != nil {
			t.Fatal(action, err)
		}
		cmd.OrderID, cmd.Revision, cmd.Digest, cmd.BindingID = r.OrderID, r.Revision, r.Digest, o.BindingID
	}
	j, err := s.ClaimDispatch(ctx, "second")
	if err != nil {
		t.Fatal(err)
	}
	disconnectLedger(t, s, j)
	for _, id := range []string{first.ID, j.ID} {
		next, err := s.NextFrozenDispatch(ctx)
		if err != nil || next.ID != id {
			t.Fatal("earlier debt starved a second Goal", next.ID, id, err)
		}
	}
	due, err := s.NextDispatchDue(ctx)
	if err != nil || due.IsZero() || due.UnixMilli() <= j.StartedMS {
		t.Fatal("backoff was not scheduled", due, err)
	}
}

func TestDispatchAccountingExternal(t *testing.T) {
	s, j := claimedLedgerJob(t)
	ctx := t.Context()
	// Use a V2 external reservation; no native counter or clock is authorized.
	if _, err := s.db.Exec(`UPDATE bot_work_orders SET spec=json_set(spec,'$.harness','omp');
UPDATE bot_dispatch_reservations SET max_requests=0,max_tools=0,max_ms=0,max_ext_dispatches=1,max_ext_ms=50000;
UPDATE campaign_budgets SET max_ext_dispatches=2,max_ext_wall_ms=100000`); err != nil {
		t.Fatal(err)
	}
	j, err := s.Dispatch(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	disconnectLedger(t, s, j)
	if count(t, s, `SELECT count(*) FROM campaign_budgets WHERE unknown_attempts=1 AND unknown_ext_dispatches=1 AND unknown_ext_ms=50000 AND unknown_requests=0 AND unknown_tools=0 AND unknown_ms=0`) != 1 {
		t.Fatal("external freeze leaked to native dimensions")
	}
	e := ledgerReceipt(j)
	e.Requests, e.WallMS = 0, 50009
	e.Digest = dispatch.EvidenceDigest(e)
	for range 2 {
		if err = s.ReconcileFrozenDispatch(ctx, j, e); err != nil {
			t.Fatal(err)
		}
	}
	if count(t, s, `SELECT count(*) FROM campaign_budgets b JOIN bot_dispatch_reservations r WHERE b.attempts=1 AND b.ext_dispatches=1 AND b.ext_wall_ms=50000 AND r.overrun_ms=9 AND b.unknown_ext_ms=0 AND b.unknown_ext_dispatches=0 AND b.active_ms=0 AND b.requests=0 AND b.tools=0`) != 1 {
		t.Fatal("external charge not isolated or double counted")
	}
}
