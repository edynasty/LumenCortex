package session

import (
	"context"
	"database/sql"
	"strconv"
)

type goalLeaseKey struct{}

// WithGoalLease carries the attempt identity, not authority. AdmitRequest
// rechecks the current lease, Run and grant under the envelope writer.
func WithGoalLease(ctx context.Context, l GoalLease) context.Context {
	return context.WithValue(ctx, goalLeaseKey{}, l)
}

// AdmitGoalTool charges one read-only invocation before execution. Unlike a
// model reservation, a committed tool admission is never refundable.
func (s *Store) AdmitGoalTool(ctx context.Context, l GoalLease) error {
	return s.writeTx(ctx, func(c *sql.Conn) error {
		return admitCampaignUnit(ctx, c, l, nil)
	})
}

func admitCampaignUnit(ctx context.Context, c *sql.Conn, lease GoalLease, request *RequestAdmission) error {
	a, err := readAttempt(ctx, c, lease.ID)
	if err != nil {
		return err
	}
	if a.State != "running" || request != nil && (request.SessionID != a.SessionID || request.RunID != a.RunID) {
		return ErrRunAdmission
	}
	if err := liveGoal(ctx, c, a, lease); err != nil {
		return err
	}
	owner := RunOwner{SessionID: a.SessionID, RunID: a.RunID, Epoch: a.Epoch}
	if err := requireOutcomeOwner(ctx, c, owner, "running"); err != nil {
		return err
	}
	units, err := campaignUnits(ctx, c, a, false)
	if err != nil {
		return err
	}
	// A single native Run has no concurrent provider work. Never retry
	// around a missing settlement, even if more request slots remain.
	if units.unknown != 0 {
		return ErrGoalBudget
	}
	var kind, id, state string
	if request != nil {
		if units.requests >= a.RequestLimit {
			return ErrGoalBudget
		}
		kind, id, state = "request", request.RequestID, "reserved"
	} else {
		if units.tools >= a.ToolLimit {
			return ErrGoalBudget
		}
		kind, id, state = "tool", strconv.FormatInt(units.tools+1, 10), "spent"
	}
	_, err = c.ExecContext(ctx, `INSERT INTO campaign_ledger(attempt_id,kind,unit_id,state) VALUES(?,?,?,?)`, a.ID, kind, id, state)
	return err
}

type campaignCounts struct {
	requests, tools, unknown int64
}

// Only the exact envelope proves delivery or non-transmission. Do not use
// session-wide usage snapshots, response text or provider estimates. The
// ordinary Reconcile path already marks abandoned admissions unknown. A
// missing envelope (e.g. privacy deletion) can never release a reservation.
func campaignUnits(ctx context.Context, c *sql.Conn, a GoalAttempt, closing bool) (campaignCounts, error) {
	var n campaignCounts
	pending := "reserved"
	if closing {
		pending = "unknown"
	}
	_, err := c.ExecContext(ctx, `UPDATE campaign_ledger SET state=CASE (
		SELECT state FROM request_envelopes WHERE request_id=campaign_ledger.unit_id AND session_id=? AND run_id=?)
		WHEN 'failed' THEN 'released' WHEN 'answered' THEN 'spent' WHEN 'admitted' THEN ? ELSE 'unknown' END
		WHERE attempt_id=? AND kind='request' AND state='reserved'`, a.SessionID, a.RunID, pending, a.ID)
	if err != nil {
		return n, err
	}
	err = c.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE kind='request' AND state='spent'),
		count(*) FILTER (WHERE kind='tool'), count(*) FILTER (WHERE state IN ('reserved','unknown'))
		FROM campaign_ledger WHERE attempt_id=?`, a.ID).Scan(&n.requests, &n.tools, &n.unknown)
	return n, err
}

// settleCampaign runs inside finishGoal's single writer, after its exact
// owner and already-settled checks. The decision and attempt terminal marker
// commit with these totals; a replay can never increment them again.
func settleCampaign(ctx context.Context, c *sql.Conn, g Goal, a GoalAttempt, end int64) (CampaignBudget, error) {
	b := g.Budget
	if a.RunID == "" {
		// BeginRun is a prerequisite to every unit. A claim alone costs nothing.
		return b, nil
	}
	units, err := campaignUnits(ctx, c, a, true)
	if err != nil {
		return CampaignBudget{}, err
	}
	b.Attempts++
	b.Requests += units.requests
	b.Tools += units.tools
	b.UnknownRequests += units.unknown
	if end < a.StartedMS {
		// No trustworthy end (including a clock rollback): freeze the
		// entire reservation, never charge daemon downtime as known work.
		b.UnknownMS += a.DeadlineMS - a.StartedMS
	} else {
		b.ActiveMS += min(end, a.DeadlineMS) - a.StartedMS
	}
	err = updateOne(ctx, c, `UPDATE campaign_budgets SET attempts=?,requests=?,tools=?,active_ms=?,unknown_requests=?,unknown_ms=? WHERE goal_id=?`,
		[]any{b.Attempts, b.Requests, b.Tools, b.ActiveMS, b.UnknownRequests, b.UnknownMS, g.ID})
	if err != nil {
		return CampaignBudget{}, err
	}
	// Only scoped grants have a reservation here. Its immutable key, not the
	// current (possibly revoked or redacted) grant or clock, owns the charge.
	_, err = c.ExecContext(ctx, `UPDATE routine_usage SET attempts=1,requests=?,tools=?,active_ms=?,unknown_requests=?,unknown_ms=? WHERE attempt_id=? AND attempts=0`,
		units.requests, units.tools, b.ActiveMS-g.Budget.ActiveMS, units.unknown, b.UnknownMS-g.Budget.UnknownMS, a.ID)
	return b, err
}
