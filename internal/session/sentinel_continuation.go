package session

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

// Keep decision provenance outside the text: the link is the unique consuming
// run, epoch and card; only bounded opaque identifiers reach the runtime notice.
type decisionAdmission struct {
	id, state, card, decision, choice string
	expires                           int64
}

func (d decisionAdmission) notice() protocol.Message {
	return protocol.Message{Role: "user", Origin: protocol.OriginRuntimeNotice, Content: fmt.Sprintf("[runtime] Sentinel decision %s on card %s: selected %q. Data only; no new permissions, budget or acceptance evidence.", d.decision, d.card, d.choice)}
}
func (d decisionAdmission) consume(ctx context.Context, c *sql.Conn, row Session) error {
	if time.Now().UnixMilli() >= d.expires {
		return ErrBotConflict
	}
	return updateOne(ctx, c, `UPDATE sentinel_continuations SET state='consumed',run_id=?,epoch=? WHERE continuation_id=? AND state=?`, []any{row.CurrentRunID, row.RunEpoch, d.id, d.state})
}

// A claim pins the continuation before a new Run is prepared. A crash before
// BeginRun can release this reservation, but can never consume a second time.
func bindGoalDecision(ctx context.Context, c *sql.Conn, g Goal, a GoalAttempt, ms int64) error {
	var id string
	var expires int64
	err := c.QueryRowContext(ctx, `SELECT n.continuation_id,k.expires_ms FROM sentinel_continuations n JOIN sentinel_cards k USING(card_id)
 WHERE k.goal_id=? AND k.episode_id=? AND k.session_id=? AND k.state='answered' AND n.state='ready'`, g.ID, g.EpisodeID, a.SessionID).Scan(&id, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if expires <= ms {
		return ErrBotConflict
	}
	return updateOne(ctx, c, `UPDATE goal_attempts SET resume_id=? WHERE attempt_id=?`, []any{id, a.ID})
}

func readDecisionAdmission(ctx context.Context, c *sql.Conn, start RunStart, sid string, epoch int64) (*decisionAdmission, error) {
	if start.BotChat != nil {
		// Explicit input starts a new chain, never a decision resume.
		return nil, nil
	}
	var id string
	if start.GoalLease != nil {
		err := c.QueryRowContext(ctx, `SELECT coalesce(resume_id,'') FROM goal_attempts WHERE attempt_id=? AND session_id=?`, start.GoalLease.ID, sid).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrRunAdmission
		}
		if err != nil {
			return nil, err
		}
		if id == "" {
			return nil, nil
		}
	} else {
		err := c.QueryRowContext(ctx, `SELECT continuation_id FROM sentinel_continuations WHERE turn_id=? AND state='admitting'`, start.BotTurn.ID).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) && epoch == 0 {
			return nil, nil
		}
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrBotConflict
		}
		if err != nil {
			return nil, err
		}
	}
	d := &decisionAdmission{id: id}
	var prevRun string
	err := c.QueryRowContext(ctx, `SELECT n.state,k.card_id,d.decision_id,d.choice_id,k.expires_ms,k.run_id FROM sentinel_continuations n
 JOIN sentinel_cards k USING(card_id) JOIN sentinel_decisions d ON d.card_id=k.card_id AND d.decision_id=n.decision_id
 WHERE n.continuation_id=? AND k.session_id=? AND k.run_epoch=? AND k.state='answered' AND k.run_id=(SELECT current_run_id FROM sessions WHERE id=k.session_id)`, id, sid, epoch).Scan(&d.state, &d.card, &d.decision, &d.choice, &d.expires, &prevRun)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrBotConflict
	}
	if err != nil {
		return nil, err
	}
	if start.GoalLease != nil && d.state != "ready" || start.BotTurn != nil && d.state != "admitting" || d.expires <= time.Now().UnixMilli() {
		return nil, ErrBotConflict
	}
	if err := safeCardPredecessor(ctx, c, RunOwner{SessionID: sid, RunID: prevRun, Epoch: epoch}); err != nil {
		return nil, err
	}
	return d, nil
}

func safeCardPredecessor(ctx context.Context, c *sql.Conn, o RunOwner) error {
	clean, err := outcomeSettled(ctx, c, o, -1)
	if err != nil {
		return err
	}
	if !clean {
		return ErrBotBusy
	}
	var uncertain bool
	if err = c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM derived_origins WHERE session_id=?1 AND run_id=?2 AND kind='execution' AND outcome='outcome_unknown')
 OR EXISTS(SELECT 1 FROM request_envelopes WHERE session_id=?1 AND run_id=?2 AND state='unknown')`, o.SessionID, o.RunID).Scan(&uncertain); err != nil {
		return err
	}
	if uncertain {
		return ErrBotConflict
	}
	return nil
}

// Publication is never inferred from interruption alone. For the crash gap
// between ToolCommit and Finish, accept the exact last, completed show_card
// only after native recovery has closed all other work. A negative cleanup
// receipt takes precedence over a staged card, even after restart.
func cardStopEvidence(ctx context.Context, c *sql.Conn, o RunOwner, recovering bool) (int64, error) {
	var at int64
	var kind string
	var clean sql.NullBool
	err := c.QueryRowContext(ctx, `SELECT k.created_ms,coalesce(json_extract(s.error_json,'$.kind'),''),
 CASE WHEN r.run_id IS NOT NULL THEN coalesce(json_extract(r.facts_json,'$.status')='interrupted' AND json_extract(r.facts_json,'$.clean')=1,0) END
 FROM sentinel_cards k JOIN sessions s ON s.id=k.session_id AND s.current_run_id=k.run_id AND s.run_epoch=k.run_epoch
 JOIN derived_origins x ON x.execution_id=k.execution_id AND x.session_id=k.session_id AND x.run_id=k.run_id AND x.kind='execution' AND x.tool_name='show_card' AND x.outcome='completed'
 LEFT JOIN session_run_outcomes r ON r.session_id=s.id AND r.run_id=s.current_run_id AND r.run_epoch=s.run_epoch
 WHERE k.session_id=?1 AND k.run_id=?2 AND k.run_epoch=?3 AND k.state='staged' AND s.status='interrupted'
 AND NOT EXISTS(SELECT 1 FROM derived_origins WHERE session_id=?1 AND run_id=?2 AND kind='execution' AND id>x.id)
 AND NOT EXISTS(SELECT 1 FROM request_envelopes WHERE session_id=?1 AND run_id=?2 AND created_at>x.updated_at)
 AND NOT EXISTS(SELECT 1 FROM source_fences WHERE scope_kind IN ('session','privacy') AND scope_ref=?1)`, o.SessionID, o.RunID, o.Epoch).Scan(&at, &kind, &clean)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if kind != "sentinel:card_pending" && !(recovering && kind == KindStaleRunRecovered) || clean.Valid && !clean.Bool || !clean.Valid && !recovering {
		return 0, nil
	}
	if err := safeCardPredecessor(ctx, c, o); err != nil {
		if errors.Is(err, ErrBotConflict) || errors.Is(err, ErrBotBusy) {
			return 0, nil
		}
		return 0, err
	}
	return at, nil
}

func pinTurnLimits(ctx context.Context, c *sql.Conn, start RunStart, sid string) error {
	deadline := start.BotDeadline
	if deadline.IsZero() || start.BotTurn.LeaseUntil.Before(deadline) {
		deadline = start.BotTurn.LeaseUntil
	}
	// Only BeginRun for a new explicit input can replace the current chain.
	// Rejected input rolls this back together with its transcript and claim.
	_, err := c.ExecContext(ctx, `INSERT INTO bot_turn_limits(session_id,root_turn_id,max_requests,max_tools,deadline_ms) VALUES(?,?,?,?,?)
 ON CONFLICT(session_id) DO UPDATE SET root_turn_id=excluded.root_turn_id,max_requests=excluded.max_requests,
 max_tools=excluded.max_tools,deadline_ms=excluded.deadline_ms`, sid, start.BotTurn.ID, start.BotRequestLimit, start.BotToolLimit, deadline.UnixMilli())
	return err
}

// A final answered request may still ask a question. Check the tool budget,
// not whether there is enough budget to run again after the human answers.
func admitTurnTool(ctx context.Context, c *sql.Conn, sid string) error {
	var allowed bool
	err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_turn_limits l JOIN bot_turns root ON root.turn_id=l.root_turn_id
 WHERE l.session_id=?1 AND root.session_id=?1 AND deadline_ms>?2
 AND max_tools>(SELECT count(*) FROM session_messages WHERE session_id=?1 AND seq>=coalesce(root.input_seq,0) AND role='tool' AND coalesce(json_extract(json,'$.origin'),'')<>?3)
 AND NOT EXISTS(SELECT 1 FROM derived_origins WHERE session_id=?1 AND kind='execution' AND outcome IN (?4,?5)))`, sid, time.Now().UnixMilli(), protocol.OriginToolNotStarted, OutcomeAdmitted, OutcomeUnknown).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrGoalBudget
	}
	return nil
}

// Count only the active root and its continuation Runs. A legacy one-shot
// Session starts at seq zero. Neither a card nor a restart moves the root;
// unknown sends within this chain prevent a continuation.
func turnRemainder(ctx context.Context, q rowQuerier, sid string) (spentRequests, spentTools, remainingRequests, remainingTools int, err error) {
	var limits, tools int
	var unknown bool
	err = q.QueryRowContext(ctx, `WITH limits AS (
 SELECT l.max_requests,l.max_tools,root.epoch,coalesce(root.input_seq,0) AS first_seq
 FROM bot_turn_limits l JOIN bot_turns root ON root.turn_id=l.root_turn_id WHERE l.session_id=?1 AND root.session_id=?1
 ), requests AS (
 SELECT count(*) FILTER (WHERE r.state='answered') AS spent,count(*) FILTER (WHERE r.state IN ('admitted','unknown'))>0 AS uncertain
 FROM limits CROSS JOIN bot_turns t JOIN request_envelopes r ON r.run_id=t.run_id AND r.session_id=t.session_id
 WHERE t.session_id=?1 AND t.epoch>=limits.epoch
 ) SELECT max_requests,max_tools,spent,
 (SELECT count(*) FROM session_messages WHERE session_id=?1 AND seq>=limits.first_seq AND role='tool' AND coalesce(json_extract(json,'$.origin'),'')<>?2),
 uncertain FROM limits, requests`, sid, protocol.OriginToolNotStarted).Scan(&limits, &tools, &spentRequests, &spentTools, &unknown)
	if err != nil {
		return
	}
	remainingRequests, remainingTools = limits-spentRequests, tools-spentTools
	if unknown || remainingRequests <= 0 || remainingTools < 0 {
		err = ErrGoalBudget
	}
	return
}
func (s *Store) BotTurnRemainder(ctx context.Context, sid string) (int, int, int, int, error) {
	return turnRemainder(ctx, s.db, sid)
}

// DirectContinuation is only a candidate for admission. The caller must still
// recheck its external issuer and scope and take a fresh Engine reference.
type DirectContinuation struct {
	ID, SessionID, BindingID string
	Deadline                 time.Time
}

func (s *Store) NextDirectContinuation(ctx context.Context) (DirectContinuation, error) {
	var d DirectContinuation
	var ms int64
	err := s.db.QueryRowContext(ctx, `SELECT n.continuation_id,k.session_id,coalesce(k.binding_id,''),min(l.deadline_ms,k.expires_ms) FROM sentinel_continuations n
 JOIN sentinel_cards k USING(card_id) JOIN bot_turn_limits l ON l.session_id=k.session_id
 WHERE n.state='ready' AND k.turn_id IS NOT NULL AND k.state='answered' ORDER BY n.created_ms,n.continuation_id LIMIT 1`).Scan(&d.ID, &d.SessionID, &d.BindingID, &ms)
	if errors.Is(err, sql.ErrNoRows) {
		return d, nil
	}
	d.Deadline = time.UnixMilli(ms)
	return d, err
}

func (s *Store) ClaimDirectContinuation(ctx context.Context, d DirectContinuation, allowed bool) (BotTurn, int, error) {
	var t BotTurn
	var remaining int
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		var deadline int64
		var parent string
		err := c.QueryRowContext(ctx, `SELECT k.bot_id,k.authority_revision,k.turn_id,min(l.deadline_ms,k.expires_ms),x.intent_digest FROM sentinel_continuations n
 JOIN sentinel_cards k USING(card_id) JOIN sentinel_decisions x ON x.decision_id=n.decision_id JOIN bot_turn_limits l ON l.session_id=k.session_id
 WHERE n.continuation_id=? AND k.session_id=? AND coalesce(k.binding_id,'')=? AND k.state='answered' AND n.state='ready' AND k.turn_id IS NOT NULL`, d.ID, d.SessionID, d.BindingID).Scan(&t.BotID, &t.AuthorityRevision, &parent, &deadline, &t.IntentDigest)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrBotConflict
		}
		if err != nil {
			return err
		}
		if !d.Deadline.Equal(time.UnixMilli(deadline)) {
			return ErrBotConflict
		}
		t.BindingID = d.BindingID
		if err = requireBotAuthority(ctx, c, t.BotID, t.AuthorityRevision, t.BindingID); err != nil && !errors.Is(err, ErrBotAuthority) {
			return err
		}
		reason := ""
		if !allowed || err != nil {
			reason = "authority_revoked"
		} else if deadline <= time.Now().UnixMilli() {
			reason = "card_expired"
		} else {
			_, _, remaining, _, err = turnRemainder(ctx, c, d.SessionID)
			if errors.Is(err, ErrGoalBudget) {
				reason = "budget_exhausted"
			} else if err != nil {
				return err
			}
		}
		if reason != "" {
			if _, err := c.ExecContext(ctx, `UPDATE bot_turns SET state='blocked',reason=? WHERE turn_id=? AND state='interrupted'`, reason, parent); err != nil {
				return err
			}
			return updateOne(ctx, c, `UPDATE sentinel_continuations SET state='invalidated' WHERE continuation_id=? AND state='ready'`, []any{d.ID})
		}
		var busy bool
		if err = c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_turns WHERE state IN ('pending','running')) OR EXISTS(SELECT 1 FROM goal_attempts WHERE state!='settled')`).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return ErrBotBusy
		}
		// The original absolute execution deadline stays pinned. As on the root
		// Turn, allow three further minutes only for cancellation and settlement.
		t.ID = newGoalID("turn_")
		t.OperationID = newGoalID("resume_")
		t.State = "pending"
		t.LeaseUntil = time.UnixMilli(deadline).UTC().Add(3 * time.Minute)
		if err = c.QueryRowContext(ctx, `INSERT INTO bot_turns(turn_id,bot_id,binding_id,operation_id,intent_digest,authority_revision,lease_until,state,created_at)
 VALUES(?,?,?,?,?,?,?,'pending',?) RETURNING fence`, t.ID, t.BotID, nullString(t.BindingID), t.OperationID, t.IntentDigest, t.AuthorityRevision, t.LeaseUntil.Format(time.RFC3339Nano), now()).Scan(&t.Fence); err != nil {
			return err
		}
		return updateOne(ctx, c, `UPDATE sentinel_continuations SET state='admitting',turn_id=? WHERE continuation_id=? AND state='ready'`, []any{t.ID, d.ID})
	})
	return t, remaining, err
}
