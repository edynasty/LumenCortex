package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

// A reservation is the sole authority for the debit, including after source
// erasure. Scope keys and maxima never move when a late receipt crosses a UTC
// boundary. Native and legacy OMP use active_ms; only V2 OMP uses ext_wall_ms.
type dispatchAccount struct {
	max, spent, unknown          BudgetUnits
	verify, provisional, overrun int64
	known, clean                 bool
	state, reconciled            string
}

func readDispatchAccount(ctx context.Context, c *sql.Conn, j dispatch.Job) (dispatchAccount, error) {
	var a dispatchAccount
	q, s, u := &a.max, &a.spent, &a.unknown
	q.Attempts = 1
	err := c.QueryRowContext(ctx, `SELECT r.state,r.max_requests,r.max_tools,r.max_ms,r.max_verify_ms,r.max_ext_dispatches,r.max_ext_ms,
 r.attempts,r.requests,r.tools,r.active_ms,r.ext_dispatches,r.ext_wall_ms,
 r.unknown_attempts,r.unknown_requests,r.unknown_tools,r.unknown_ms,r.unknown_ext_dispatches,r.unknown_ext_ms,
 r.usage_known,r.effect_confirmed,r.provisional_ms,r.overrun_ms,coalesce(r.reconciled_from_result_id,'')
 FROM bot_dispatch_reservations r JOIN bot_dispatches d USING(dispatch_id)
 WHERE d.dispatch_id=?1 AND d.home=?2 AND d.order_id=?3 AND d.grant_id=?4 AND d.goal_id=?5 AND d.episode_id=?6 AND r.episode_id=d.episode_id
 AND (d.result_id IS NULL OR d.result_id=json_extract(d.evidence,'$.ResultID'))
 AND ((?7='' AND r.grant_id IS NULL) OR EXISTS(SELECT 1 FROM routine_grants x JOIN routines t USING(routine_id)
  WHERE x.grant_id=r.grant_id AND x.routine_id=?7 AND t.goal_id=d.goal_id))`,
		j.ID, j.Home, j.Order.ID, j.Order.GrantID, j.Order.GoalID, j.Order.EpisodeID, j.Order.RoutineID).Scan(&a.state, &q.Requests, &q.Tools, &q.ActiveMS, &a.verify, &q.ExtDispatches, &q.ExtWallMS,
		&s.Attempts, &s.Requests, &s.Tools, &s.ActiveMS, &s.ExtDispatches, &s.ExtWallMS,
		&u.Attempts, &u.Requests, &u.Tools, &u.ActiveMS, &u.ExtDispatches, &u.ExtWallMS,
		&a.known, &a.clean, &a.provisional, &a.overrun, &a.reconciled)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrBotConflict
	}
	if err != nil {
		return a, err
	}
	if j.Order.SpecVersion == 2 && j.Order.Harness == dispatch.OMP {
		if q.ExtDispatches != 1 || q.ExtWallMS <= 0 || q.ActiveMS != 0 || q.Requests != 0 || q.Tools != 0 {
			return a, ErrBotConflict
		}
	} else if q.ExtDispatches != 0 || q.ExtWallMS != 0 || q.ActiveMS <= 0 || q.Requests < 0 || q.Tools < 0 || j.Order.Harness == dispatch.Native && q.Requests == 0 {
		return a, ErrBotConflict
	}
	if min(s.Attempts, s.Requests, s.Tools, s.ActiveMS, u.Attempts, u.Requests, u.Tools, u.ActiveMS) < 0 {
		return a, ErrBotConflict
	}
	return a, nil
}

func (a dispatchAccount) restoreLimits(l *dispatch.Limits) {
	l.Requests, l.Tools, l.VerifyMS, l.WallMS = a.max.Requests, a.max.Tools, a.verify, max(a.max.ActiveMS, a.max.ExtWallMS)
}

// A missing or mis-scoped Q must not disappear as a zero-cost result. Stop
// business work but leave the identity and cancel outbox usable by cleanup.
func blockDispatchAccount(ctx context.Context, c *sql.Conn, j dispatch.Job, ms int64) error {
	_, err := c.ExecContext(ctx, `UPDATE goals SET state='blocked',reason='reservation_mismatch',due_ms=NULL,revision=revision+1,updated_ms=?
 WHERE goal_id=? AND active_attempt IS NULL AND desired='active' AND state NOT IN ('blocked','cancelled','completed','failed')`, ms, j.Order.GoalID)
	return err
}

// Synthetic disconnects have no authoritative lower bound, even if Home saw
// a Run or measured elapsed time. For real Target evidence, only time is
// clamped. A count overrun remains visible and quarantined until investigated.
func (a dispatchAccount) withEvidence(e dispatch.Evidence, disconnected bool) (dispatchAccount, error) {
	if min(e.Requests, e.Tools, e.WallMS, e.VerifyMSUsed) < 0 {
		return a, ErrInvalid
	}
	q := a.max
	a.known = e.UsageKnown
	a.clean = e.CleanupConfirmed || a.state == "frozen" && a.clean
	s := BudgetUnits{}
	if disconnected {
		if e.UsageKnown || e.CleanupConfirmed || e.Requests != 0 || e.Tools != 0 || e.VerifyMSUsed != 0 || e.State != "blocked" {
			return a, ErrInvalid
		}
		a.provisional = e.WallMS
	} else {
		s.Requests, s.Tools = e.Requests, e.Tools
		if e.Target.RunID != "" || e.Requests != 0 || e.Tools != 0 || e.WallMS != 0 && !e.UsageKnown {
			s.Attempts = 1
		}
		if q.ExtDispatches != 0 {
			s.ExtDispatches = s.Attempts
			s.ExtWallMS = min(q.ExtWallMS, e.WallMS)
		} else {
			s.ActiveMS = min(q.ActiveMS, e.WallMS)
		}
		a.overrun = e.WallMS - s.ActiveMS - s.ExtWallMS
	}
	a.spent = s
	a.unknown = BudgetUnits{}
	if !a.known {
		a.unknown = q.sub(s)
		a.unknown.Requests = max(0, a.unknown.Requests)
		a.unknown.Tools = max(0, a.unknown.Tools)
	}
	a.classify()
	if e.VerifyMSUsed > a.verify {
		return a, ErrInvalid
	}
	return a, nil
}

func (a *dispatchAccount) classify() {
	switch {
	case !a.known || !a.clean || a.overflow():
		a.state = "frozen"
	case a.spent == (BudgetUnits{}):
		a.state = "released"
	default:
		a.state = "settled"
	}
}

func (a dispatchAccount) overflow() bool {
	return a.spent.Requests > a.max.Requests || a.spent.Tools > a.max.Tools
}

func (a dispatchAccount) reason() string {
	switch {
	case a.overflow():
		return "usage_overflow"
	case !a.known:
		return "budget_unknown"
	case !a.clean:
		return "effect_unconfirmed"
	case a.state == "released":
		return "dispatch_cancelled"
	default:
		return "dispatch_reconciled"
	}
}

// Apply (S'-S,U'-U) for this dispatch, not the entire Goal. Negative deltas
// are essential: e.g. a partly-known charge of 2+3 becomes 4+0 via (+2,-3).
func settleDispatchBudget(ctx context.Context, c *sql.Conn, j dispatch.Job, old, next dispatchAccount) error {
	s, u := next.spent, next.unknown
	if err := updateOne(ctx, c, `UPDATE bot_dispatch_reservations SET state=?,usage_known=?,effect_confirmed=?,provisional_ms=?,overrun_ms=?,reconciled_from_result_id=?,
 attempts=?,requests=?,tools=?,active_ms=?,ext_dispatches=?,ext_wall_ms=?,
 unknown_attempts=?,unknown_requests=?,unknown_tools=?,unknown_ms=?,unknown_ext_dispatches=?,unknown_ext_ms=?
 WHERE dispatch_id=? AND episode_id=? AND state=?`, []any{next.state, next.known, next.clean, next.provisional, next.overrun, nullString(next.reconciled),
		s.Attempts, s.Requests, s.Tools, s.ActiveMS, s.ExtDispatches, s.ExtWallMS,
		u.Attempts, u.Requests, u.Tools, u.ActiveMS, u.ExtDispatches, u.ExtWallMS, j.ID, j.Order.EpisodeID, old.state}); err != nil {
		return err
	}
	if s == old.spent && u == old.unknown {
		return nil
	}
	s, u = s.sub(old.spent), u.sub(old.unknown)
	// STRICT rejects a numeric overflow promoted to REAL. Reject underflow
	// too, including on legacy columns that have no CHECK constraint.
	return updateOne(ctx, c, `UPDATE campaign_budgets SET attempts=attempts+?1,requests=requests+?2,tools=tools+?3,active_ms=active_ms+?4,
 ext_dispatches=ext_dispatches+?5,ext_wall_ms=ext_wall_ms+?6,unknown_attempts=unknown_attempts+?7,unknown_requests=unknown_requests+?8,
 unknown_tools=unknown_tools+?9,unknown_ms=unknown_ms+?10,unknown_ext_dispatches=unknown_ext_dispatches+?11,unknown_ext_ms=unknown_ext_ms+?12
 WHERE goal_id=?13 AND attempts+?1>=0 AND requests+?2>=0 AND tools+?3>=0 AND active_ms+?4>=0 AND unknown_requests+?8>=0 AND unknown_ms+?10>=0`, []any{
		s.Attempts, s.Requests, s.Tools, s.ActiveMS, s.ExtDispatches, s.ExtWallMS,
		u.Attempts, u.Requests, u.Tools, u.ActiveMS, u.ExtDispatches, u.ExtWallMS, j.Order.GoalID})
}

// The terminal row has no live owner. Its otherwise unused lease is a durable
// retry time, independent of the ACK outbox and the Goal's model scheduler.
const frozenDispatchFrom = ` FROM bot_dispatches d JOIN bot_dispatch_reservations r USING(dispatch_id)
 WHERE r.state='frozen' AND d.owner='' AND d.result_id IS NOT NULL AND d.state IN ('blocked','cancelled','failed','succeeded')`

func (s *Store) NextFrozenDispatch(ctx context.Context) (dispatch.Job, error) {
	var j dispatch.Job
	var readErr error
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		ms := time.Now().UnixMilli()
		var id string
		err := c.QueryRowContext(ctx, `UPDATE bot_dispatches SET lease_ms=? WHERE dispatch_id=(SELECT d.dispatch_id `+frozenDispatchFrom+`
 AND d.lease_ms<=? ORDER BY d.lease_ms,d.rowid LIMIT 1) RETURNING dispatch_id`, ms+dispatchLeaseMS, ms).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		// Commit the retry time even for a malformed historical job, so it
		// cannot starve another Goal with valid, reconcilable evidence.
		j, readErr = readDispatch(ctx, c, id)
		if readErr != nil {
			return nil
		}
		if j.Home != s.DBIncarnation() {
			readErr = ErrBotConflict
			return nil
		}
		a, err := readDispatchAccount(ctx, c, j)
		if err != nil {
			readErr = err
			return nil
		}
		a.restoreLimits(&j.Order.Limits)
		return nil
	})
	if err != nil {
		return dispatch.Job{}, err
	}
	if readErr != nil {
		return dispatch.Job{}, readErr
	}
	return j, nil
}

// ReconcileFrozenDispatch consumes a Target-validated immutable receipt. It
// cannot replace Home's original evidence, confer success, or restart a Run.
func (s *Store) ReconcileFrozenDispatch(ctx context.Context, j dispatch.Job, e dispatch.Evidence) error {
	return s.reconcileDispatch(ctx, j, &e)
}

// ConfirmFrozenDispatchCleanup records a separate, identity-checked Target
// release. A Home-side abandon acknowledgement must never call this path.
func (s *Store) ConfirmFrozenDispatchCleanup(ctx context.Context, j dispatch.Job) error {
	return s.reconcileDispatch(ctx, j, nil)
}

func (s *Store) reconcileDispatch(ctx context.Context, want dispatch.Job, e *dispatch.Evidence) error {
	return s.writeTx(ctx, func(c *sql.Conn) error {
		j, err := readDispatch(ctx, c, want.ID)
		if err != nil {
			return err
		}
		o, w := j.Order, want.Order
		if j.Home != s.DBIncarnation() || j.Home != want.Home || o.ID != w.ID || o.Digest != w.Digest || o.Harness != w.Harness || o.GrantID != w.GrantID || o.GrantRevision != w.GrantRevision || o.GoalID != w.GoalID || o.EpisodeID != w.EpisodeID || o.WorkspaceID != w.WorkspaceID || o.Incarnation != w.Incarnation || j.Target != want.Target || j.Evidence == nil {
			return ErrBotConflict
		}
		if want.Evidence != nil && (j.Evidence.ResultID != want.Evidence.ResultID || j.Evidence.Digest != want.Evidence.Digest) {
			return ErrBotConflict
		}
		if _, err := validateDispatchEvidence(j, *j.Evidence); err != nil {
			return err
		}
		old, err := readDispatchAccount(ctx, c, j)
		if err != nil {
			return err
		}
		next := old
		action, intent := "confirm_dispatch_cleanup", o.Digest
		if e != nil {
			if _, err := validateDispatchEvidence(j, *e); err != nil {
				return err
			}
			if e.Target.WorkspaceID != o.WorkspaceID || e.Target.Incarnation != o.Incarnation {
				return ErrBotConflict
			}
			if e.Target.RunID == "" && (e.State == "succeeded" || e.Requests != 0 || e.Tools != 0) {
				return ErrBotConflict
			}
			if prev := j.Evidence.Target; prev.SessionID != "" && (prev.SessionID != e.Target.SessionID || prev.CheckoutID != e.Target.CheckoutID) {
				return ErrBotConflict
			}
			// A proved lower bound cannot become a zero-start cancellation.
			// Legacy elapsed time, on the other hand, could be provisional.
			if e.Requests < old.spent.Requests || e.Tools < old.spent.Tools {
				return ErrBotConflict
			}
			if old.reconciled != "" && old.reconciled != e.ResultID {
				return ErrBotConflict
			}
			action, intent = "reconcile_dispatch", e.Digest
		}
		op := action + ":" + dispatchTextDigest(j.Home+"\x00"+j.ID)
		var same bool
		err = c.QueryRowContext(ctx, `SELECT actor='system' AND action=? AND intent_digest=? AND contract_minor=23 FROM bot_dispatch_commands WHERE operation_id=?`, action, intent, op).Scan(&same)
		if err == nil {
			if !same {
				return ErrBotConflict
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if e == nil && old.clean {
			return nil
		}
		// Independent cleanup can have closed a known-but-unclean receipt
		// while another worker was still reading that same Target fact.
		if e != nil && old.clean && old.known && !e.CleanupConfirmed && j.Evidence.Digest == e.Digest && old.state != "frozen" {
			return nil
		}
		if old.state != "frozen" || old.reconciled != "" && e != nil {
			return ErrBotConflict
		}
		if e == nil {
			next.clean = true
			next.classify()
		} else {
			if (old.known || j.Evidence.UsageKnown || j.Evidence.ResultID == e.ResultID) && j.Evidence.Digest != e.Digest {
				return ErrBotConflict
			}
			next, err = old.withEvidence(*e, false)
			if err != nil {
				return err
			}
			// Before 0053 Home charged an elapsed estimate on disconnect.
			// Keep it for diagnostics after reversing the historical debit.
			if prior := j.Evidence; next.provisional == 0 && prior.ResultID != e.ResultID && !prior.UsageKnown && !prior.CleanupConfirmed && prior.Requests == 0 && prior.Tools == 0 && prior.State == "blocked" && prior.ResultID == "result_"+j.ID {
				next.provisional = prior.WallMS
			}
			next.reconciled = e.ResultID
		}
		if err := settleDispatchBudget(ctx, c, j, old, next); err != nil {
			return err
		}
		ms := time.Now().UnixMilli()
		if _, err := c.ExecContext(ctx, `UPDATE bot_dispatches SET reason=?,lease_ms=CASE WHEN ?='frozen' THEN lease_ms ELSE 0 END WHERE dispatch_id=? AND state='blocked' AND resolution=''`, next.reason(), next.state, j.ID); err != nil {
			return err
		}
		if e != nil && e.ResultID != j.Evidence.ResultID {
			if _, err := c.ExecContext(ctx, `DELETE FROM bot_dispatch_outbox WHERE dispatch_id=? AND kind='ack'`, j.ID); err != nil {
				return err
			}
			if _, err := c.ExecContext(ctx, `INSERT INTO bot_dispatch_outbox(dispatch_id,kind,ref,retry_ms) VALUES(?,'ack',?,?)`, j.ID, e.ResultID, ms); err != nil {
				return err
			}
		}
		receipt, err := json.Marshal(struct {
			DispatchID, ResultID, State string
			SpentDelta, UnknownDelta    BudgetUnits
			CleanupConfirmed            bool
		}{j.ID, next.reconciled, next.state, next.spent.sub(old.spent), next.unknown.sub(old.unknown), next.clean})
		if err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO bot_dispatch_commands(operation_id,actor,action,intent_digest,receipt,contract_minor) VALUES(?,'system',?,?,?,23)`, op, action, intent, string(receipt)); err != nil {
			return err
		}
		return reduceAfterFact(ctx, c, o.GoalID, ms)
	})
}
