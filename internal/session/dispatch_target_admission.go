package session

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/bot"
	"github.com/edynasty/LumenCortex/internal/dispatch"
)

type dispatchTargetKey struct{}

// WithDispatchTarget carries the execution's identity, not authority. The
// ticket may predate BeginRun; only the bound database row supplies the Run.
func WithDispatchTarget(ctx context.Context, t dispatch.Ticket) context.Context {
	return context.WithValue(ctx, dispatchTargetKey{}, t)
}

// Unbound writers cannot steer, admit a tool or publish an answer for a
// reserved session. Failure and interruption writes remain possible after a
// fence so the exact owner can finish cleanup without publishing a result.
func checkDispatchOwner(ctx context.Context, c *sql.Conn, id string, owner *RunOwner) error {
	var run string
	var epoch int64
	var live bool
	err := c.QueryRowContext(ctx, `SELECT coalesce(run_id,''),coalesce(run_epoch,0),state='running' AND until_ms>?2 AND deadline_ms>?2
	 FROM dispatch_tickets WHERE session_id=?1`, id, time.Now().UnixMilli()).Scan(&run, &epoch, &live)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if owner == nil || owner.SessionID != id || owner.RunID != run || owner.Epoch != epoch {
		return ErrRunAdmission
	}
	if !live {
		return ErrFenced
	}
	return nil
}

func admitDispatchTool(ctx context.Context, c *sql.Conn, a ExecutionAdmission) error {
	if _, ok := ctx.Value(dispatchTargetKey{}).(dispatch.Ticket); !ok {
		return checkDispatchOwner(ctx, c, a.SessionID, nil)
	}
	var answered bool
	if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM request_envelopes WHERE request_id=? AND session_id=? AND run_id=? AND state='answered' AND purpose=?)`, a.RequestID, a.SessionID, a.RunID, PurposeMain).Scan(&answered); err != nil {
		return err
	}
	if !answered {
		return ErrRunAdmission
	}
	return admitDispatchUnit(ctx, c, a.SessionID, a.RunID, true, 0)
}

// The unit and its envelope/execution commit together. Unknown sends are not
// retries; only a proven pre-send failure releases request capacity. The
// counters survive a privacy purge so removed receipts cannot masquerade as
// unused reservations. All offered tools, including reads, have executions.
func admitDispatchUnit(ctx context.Context, c *sql.Conn, id, run string, tool bool, remaining int) error {
	t, ok := ctx.Value(dispatchTargetKey{}).(dispatch.Ticket)
	if !ok || t.Target.SessionID != id || t.Harness != dispatch.Native || run == "" {
		return ErrRunAdmission
	}
	if t.Target.RunID == "" {
		t.Target.RunID, t.Target.Epoch = run, 1
	}
	if t.Target.RunID != run {
		return ErrRunAdmission
	}
	current, err := matchTargetTicket(ctx, c, t)
	if err != nil {
		return err
	}
	if !liveTarget(current) || current.State != "running" {
		return ErrFenced
	}
	if err := requireOutcomeOwner(ctx, c, RunOwner{SessionID: id, RunID: run, Epoch: t.Target.Epoch}, "running"); err != nil {
		return err
	}
	var unavailable bool
	if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM request_envelopes WHERE session_id=?1 AND state IN ('admitted','unknown'))
	 OR EXISTS(SELECT 1 FROM derived_origins WHERE session_id=?1 AND kind='execution' AND (outcome='outcome_unknown' OR (?2=0 AND outcome='admitted')))`, id, tool).Scan(&unavailable); err != nil {
		return err
	}
	if unavailable {
		return ErrGoalBudget
	}
	query := `UPDATE dispatch_tickets SET requests=requests+1 WHERE session_id=?1 AND requests+?2<request_limit`
	if tool {
		query = `UPDATE dispatch_tickets SET tools=tools+1 WHERE session_id=?1 AND tools+?2<tool_limit`
	}
	res, err := c.ExecContext(ctx, query, id, remaining)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrGoalBudget
	}
	return nil
}

func (s *Store) DispatchUsage(ctx context.Context, t dispatch.Ticket) (requests, tools int64, known bool, err error) {
	return targetUsage(ctx, s.db, t)
}

func targetUsage(ctx context.Context, q rowQuerier, t dispatch.Ticket) (requests, tools int64, known bool, err error) {
	// Count only accepted requests as known spend. A missing or unresolved
	// receipt makes the unaccounted balance unavailable, not refundable.
	err = q.QueryRowContext(ctx, `SELECT
	 (SELECT count(*) FROM request_envelopes WHERE session_id=d.session_id AND run_id=d.run_id AND state='answered'),d.tools,
	 d.requests=(SELECT count(*) FROM request_envelopes WHERE session_id=d.session_id AND run_id=d.run_id AND state='answered')
	 AND d.tools=(SELECT count(*) FROM derived_origins WHERE session_id=d.session_id AND run_id=d.run_id
	    AND kind='execution' AND outcome IN ('completed','failed'))
	 FROM dispatch_tickets d WHERE home=? AND dispatch_id=? AND owner=? AND fence=? AND digest=?
	 AND coalesce(session_id,'')=? AND coalesce(run_id,'')=? AND coalesce(run_epoch,0)=?`,
		t.Home, t.ID, t.Owner, t.Fence, t.Digest, t.Target.SessionID, t.Target.RunID, t.Target.Epoch).Scan(&requests, &tools, &known)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrRunSuperseded
	}
	return
}

// SteerDispatchTarget uses the ordinary observation ledger, but never its
// session-wide queue API: a Home instruction cannot float to another Run.
func (s *Store) SteerDispatchTarget(ctx context.Context, j dispatch.Job, id, text string) (string, error) {
	text = strings.TrimSpace(text)
	if !idRE.MatchString(id) || text == "" || len(text) > MaxSteerBytes || !bot.SafeText(text) || j.Order.Harness != dispatch.Native || j.Target.RunID == "" {
		return "rejected", ErrInvalid
	}
	state := "rejected"
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		t, err := targetForJob(ctx, c, j)
		if err != nil {
			return err
		}
		if t.Owner != j.Owner || t.Fence != j.Fence {
			return ErrRunSuperseded
		}
		r := t.Target
		var body string
		err = c.QueryRowContext(ctx, `SELECT body,CASE WHEN observed_seq IS NOT NULL THEN 'observed' WHEN applied_seq>=0 THEN 'applied' ELSE 'queued' END
		 FROM steer_messages WHERE session_id=? AND run_id=? AND command_id=?`, r.SessionID, r.RunID, id).Scan(&body, &state)
		exists := err == nil
		if exists {
			if body != text {
				return ErrSteerExists
			}
			if state != "queued" {
				return nil
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if !liveTarget(t) {
			state = "expired"
			return nil
		}
		if err := requireOutcomeOwner(ctx, c, RunOwner{SessionID: r.SessionID, RunID: r.RunID, Epoch: r.Epoch}, "running"); err != nil {
			if errors.Is(err, ErrRunSuperseded) || errors.Is(err, ErrFenced) {
				state = "expired"
				return nil
			}
			return err
		}
		if exists {
			return nil
		}
		_, err = c.ExecContext(ctx, `INSERT INTO steer_messages(session_id,run_id,command_id,body,created_at) VALUES(?,?,?,?,?)`, r.SessionID, r.RunID, id, text, now())
		state = "queued"
		return err
	})
	if err != nil {
		return "rejected", err
	}
	return state, nil
}
