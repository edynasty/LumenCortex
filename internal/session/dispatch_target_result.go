package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

// RecordDispatchResult commits evidence and the pending delivery atomically.
// Negative evidence is legal after revocation, even for a failed preparation
// with no Run. It cannot change a previously observed result or restore a lease.
func (s *Store) RecordDispatchResult(ctx context.Context, t dispatch.Ticket, e dispatch.Evidence) error {
	return s.writeTx(ctx, func(c *sql.Conn) error { return recordDispatchResult(ctx, c, t, e) })
}

func recordDispatchResult(ctx context.Context, c *sql.Conn, t dispatch.Ticket, e dispatch.Evidence) error {
	if !idRE.MatchString(e.ResultID) || e.DispatchID != t.ID || e.OrderDigest != t.Digest || e.Harness != t.Harness || e.Target != t.Target ||
		e.Digest != dispatch.EvidenceDigest(e) || e.Requests < 0 || e.Tools < 0 || e.WallMS < 0 || e.Reason != "" && !reasonRE.MatchString(e.Reason) || e.StopReason != "" && !idRE.MatchString(e.StopReason) ||
		e.FinalSHA256 != "" && !digestRE.MatchString(e.FinalSHA256) {
		return ErrInvalid
	}
	switch e.State {
	case "succeeded", "blocked", "failed", "cancelled":
	default:
		return ErrInvalidTransition
	}

	current, err := matchTargetTicket(ctx, c, t)
	if err != nil {
		return err
	}
	if current.State == "settled" {
		previous, err := readDispatchResult(ctx, c, t)
		if err != nil {
			return err
		}
		if previous.Digest != e.Digest {
			return ErrBotConflict
		}
		return nil
	}
	if t.Harness == dispatch.Native {
		requests, tools, known, err := targetUsage(ctx, c, t)
		if err != nil {
			return err
		}
		if requests != e.Requests || tools != e.Tools || e.UsageKnown && !known {
			return ErrBotConflict
		}
	}
	var version int
	var mode string
	if err := c.QueryRowContext(ctx, `SELECT spec_version,acceptance_mode FROM dispatch_tickets WHERE home=? AND dispatch_id=?`, t.Home, t.ID).Scan(&version, &mode); err != nil {
		return err
	}
	if e.State == "succeeded" {
		if version == 2 {
			if err := candidateSource(ctx, c, t.Target.SessionID); err != nil {
				return err
			}
		}
		if version == 2 && mode == "checks" {
			if err := confirmCandidate(ctx, c, current, e); err != nil {
				return err
			}
		} else if !liveTarget(current) || e.Certificate != nil || e.AcceptanceCertificate != nil || mode == "report_keys" && e.MatchedKeyBitmap == 0 {
			return ErrRunAdmission
		}
		if err := proveDispatchSuccess(ctx, c, current, e); err != nil {
			return err
		}
	} else if version == 2 && mode == "checks" {
		if _, err := c.ExecContext(ctx, `UPDATE dispatch_tickets SET
   verify_step=CASE WHEN json_extract(verify_step,'$.closed')=0 THEN json_set(verify_step,'$.closed','unknown') ELSE verify_step END,
   seal_state=CASE WHEN seal_state='verified' AND ?='outcome_unknown' THEN 'outcome_unknown' ELSE 'blocked' END WHERE home=? AND dispatch_id=?`, e.Reason, t.Home, t.ID); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if version == 2 && len(raw) >= 4096 {
		return ErrInvalid
	}
	if _, err = c.ExecContext(ctx, `INSERT INTO dispatch_results(home,dispatch_id,result_id,digest,evidence,created_ms) VALUES(?,?,?,?,?,?)`,
		t.Home, t.ID, e.ResultID, e.Digest, string(raw), time.Now().UnixMilli()); err != nil {
		return err
	}
	if err = updateOne(ctx, c, `UPDATE dispatch_tickets SET state='settled' WHERE home=? AND dispatch_id=? AND state=?`, []any{t.Home, t.ID, current.State}); err != nil {
		return err
	}
	return releaseDispatchHolds(ctx, c, t, e, false)
}

// Never derive success from the presence of a draft, output stream, lock
// release or an interrupted session. Use the exact terminal owner, without
// selecting any display reasoning, prompt or command body.
func proveDispatchSuccess(ctx context.Context, c *sql.Conn, t dispatch.Ticket, e dispatch.Evidence) error {
	if t.State != "running" || !e.CleanupConfirmed || e.Forced || !e.UsageKnown || !e.Verified || !e.SettingsConfirmed {
		return ErrRunAdmission
	}
	r := t.Target
	if err := requireOutcomeOwner(ctx, c, RunOwner{SessionID: r.SessionID, RunID: r.RunID, Epoch: r.Epoch}, "completed"); err != nil {
		return err
	}
	var final string
	var proven bool
	err := c.QueryRowContext(ctx, `SELECT coalesce(final,''),CASE harness WHEN 'lcx' THEN EXISTS(
	 SELECT 1 FROM session_run_outcomes WHERE session_id=?1 AND run_id=?2 AND run_epoch=?3 AND task_completed=1
	 AND json_extract(facts_json,'$.clean')=1 AND json_extract(facts_json,'$.status')='completed')
	 ELSE harness_remote_id IS NOT NULL AND (SELECT count(*) FROM dispatch_effects WHERE home=?4 AND dispatch_id=?5
	 AND effect IN ('acp_launch','acp_session','acp_prompt') AND stage='confirmed')=3 END
	 FROM sessions WHERE id=?1 AND harness=?6 AND EXISTS(SELECT 1 FROM dispatch_tickets WHERE home=?4 AND dispatch_id=?5 AND (final_digest=?7 OR (spec_version=2 AND acceptance_mode<>'final_sha256' AND final_digest='')))`, r.SessionID, r.RunID, r.Epoch, t.Home, t.ID, t.Harness, e.FinalSHA256).Scan(&final, &proven)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrRunAdmission
	}
	if err != nil {
		return err
	}
	if !proven || final == "" || dispatchTextDigest(final) != e.FinalSHA256 {
		return ErrRunAdmission
	}
	if t.Harness == dispatch.OMP && (e.StopReason != "end_turn" || e.ExitCode == nil || *e.ExitCode != 0 || e.Requests != 0 || e.Tools != 0) {
		return ErrRunAdmission
	}
	if t.Harness == dispatch.Native && e.Requests == 0 {
		return ErrRunAdmission
	}
	return nil
}

func readDispatchResult(ctx context.Context, q rowQuerier, t dispatch.Ticket) (dispatch.Evidence, error) {
	var raw []byte
	var id, digest string
	var e dispatch.Evidence
	err := q.QueryRowContext(ctx, `SELECT result_id,digest,evidence FROM dispatch_results WHERE home=? AND dispatch_id=?`, t.Home, t.ID).Scan(&id, &digest, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return e, ErrNotFound
	}
	if err != nil {
		return e, err
	}
	if err := json.Unmarshal(raw, &e); err != nil {
		return dispatch.Evidence{}, err
	}
	if id != e.ResultID || digest != e.Digest || dispatch.EvidenceDigest(e) != digest || e.DispatchID != t.ID || e.Target != t.Target || e.OrderDigest != t.Digest || e.Harness != t.Harness {
		return dispatch.Evidence{}, ErrBotConflict
	}
	return e, nil
}

// DispatchResult is inspection, not a claim. The same result remains readable
// after ACK, including after a coordinator change or a lost ACK response.
func (s *Store) DispatchResult(ctx context.Context, j dispatch.Job) (dispatch.Evidence, error) {
	t, err := targetForJob(ctx, s.db, j)
	if err != nil {
		return dispatch.Evidence{}, err
	}
	if t.State != "settled" {
		return dispatch.Evidence{}, ErrNotFound
	}
	return readDispatchResult(ctx, s.db, t)
}

func (s *Store) AckDispatchResult(ctx context.Context, j dispatch.Job, e dispatch.Evidence) error {
	return s.writeTx(ctx, func(c *sql.Conn) error {
		t, err := targetForJob(ctx, c, j)
		if err != nil {
			return err
		}
		stored, err := readDispatchResult(ctx, c, t)
		if err != nil {
			return err
		}
		if e.Digest != stored.Digest || e.Digest != dispatch.EvidenceDigest(e) {
			return ErrBotConflict
		}
		_, err = c.ExecContext(ctx, `UPDATE dispatch_results SET ack_ms=? WHERE home=? AND dispatch_id=? AND ack_ms IS NULL`, time.Now().UnixMilli(), j.Home, j.ID)
		return err
	})
}
