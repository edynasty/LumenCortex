package session

import (
	"context"
	"database/sql"
	"strconv"
	"time"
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
	if units.unknown != 0 || units.unknownTools != 0 {
		return ErrGoalBudget
	}
	var kind, id, state string
	if request != nil {
		if units.requests+int64(request.VisionRemaining) >= a.RequestLimit {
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
	requests, tools, unknown, unknownTools int64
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
		count(*) FILTER (WHERE kind='tool' AND state='spent'),count(*) FILTER (WHERE kind='request' AND state IN ('reserved','unknown')),
		count(*) FILTER (WHERE kind='tool' AND state IN ('reserved','unknown'))
		FROM campaign_ledger WHERE attempt_id=?`, a.ID).Scan(&n.requests, &n.tools, &n.unknown, &n.unknownTools)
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
	b.UnknownTools += units.unknownTools
	if end < a.StartedMS {
		// No trustworthy end (including a clock rollback): freeze the
		// entire reservation, never charge daemon downtime as known work.
		b.UnknownMS += a.DeadlineMS - a.StartedMS
	} else {
		b.ActiveMS += min(end, a.DeadlineMS) - a.StartedMS
	}
	err = updateOne(ctx, c, `UPDATE campaign_budgets SET attempts=?,requests=?,tools=?,active_ms=?,unknown_requests=?,unknown_ms=?,unknown_tools=? WHERE goal_id=?`,
		[]any{b.Attempts, b.Requests, b.Tools, b.ActiveMS, b.UnknownRequests, b.UnknownMS, b.UnknownTools, g.ID})
	if err != nil {
		return CampaignBudget{}, err
	}
	// Only scoped grants have a reservation here. Its immutable key, not the
	// current (possibly revoked or redacted) grant or clock, owns the charge.
	_, err = c.ExecContext(ctx, `UPDATE routine_usage SET attempts=1,requests=?,tools=?,active_ms=?,unknown_requests=?,unknown_ms=?,unknown_tools=? WHERE attempt_id=? AND attempts=0`,
		units.requests, units.tools, b.ActiveMS-g.Budget.ActiveMS, units.unknown, b.UnknownMS-g.Budget.UnknownMS, units.unknownTools, a.ID)
	return b, err
}

// BackfillCampaignUncertainty runs before admitting work on an upgraded Home.
// A live attempt already reserves its full vector and is settled by its fenced
// owner. For closed attempts only, map unknown ledger keys by kind, keeping
// each scoped charge in its original grant and UTC window. Dispatch charges
// already in the campaign are separate from these control contributions.
func (s *Store) BackfillCampaignUncertainty(ctx context.Context) error {
	return s.writeTx(ctx, func(c *sql.Conn) error {
		ids, err := selectStrings(ctx, c, `SELECT DISTINCT a.goal_id FROM campaign_ledger l JOIN goal_attempts a USING(attempt_id)
		 WHERE a.state='settled' AND l.state IN ('unknown','reserved')`)
		if err != nil {
			return err
		}
		for _, id := range ids {
			// The ledger primary key identifies one distinct unit. Never assign
			// an unknown unit to another attempt based on aggregate usage.
			if _, err := c.ExecContext(ctx, `WITH charges AS (
			 SELECT a.attempt_id,count(*) FILTER(WHERE l.kind='request') req,count(*) FILTER(WHERE l.kind='tool') tool
			 FROM campaign_ledger l JOIN goal_attempts a USING(attempt_id)
			 WHERE a.goal_id=? AND a.state='settled' AND l.state IN ('unknown','reserved') GROUP BY a.attempt_id)
			 UPDATE routine_usage AS u SET unknown_requests=max(u.unknown_requests,x.req),unknown_tools=max(u.unknown_tools,x.tool)
			 FROM charges x WHERE u.attempt_id=x.attempt_id AND (u.unknown_requests<x.req OR u.unknown_tools<x.tool)`, id); err != nil {
				return err
			}
			if _, err := c.ExecContext(ctx, `WITH charges AS (
			 SELECT count(*) FILTER(WHERE l.kind='request') req,count(*) FILTER(WHERE l.kind='tool') tool
			 FROM campaign_ledger l JOIN goal_attempts a USING(attempt_id)
			 WHERE a.goal_id=?1 AND a.state='settled' AND l.state IN ('unknown','reserved')
			 UNION ALL SELECT r.unknown_requests,r.unknown_tools FROM bot_dispatch_reservations r JOIN bot_dispatches d USING(dispatch_id)
			 WHERE d.goal_id=?1 AND r.state='frozen'), totals AS (SELECT sum(req) req,sum(tool) tool FROM charges)
			 UPDATE campaign_budgets AS b SET unknown_requests=max(b.unknown_requests,x.req),unknown_tools=max(b.unknown_tools,x.tool)
			 FROM totals x WHERE b.goal_id=?1 AND (b.unknown_requests<x.req OR b.unknown_tools<x.tool)`, id); err != nil {
				return err
			}
			if err := reduceAfterFact(ctx, c, id, time.Now().UnixMilli()); err != nil {
				return err
			}
		}
		return nil
	})
}
