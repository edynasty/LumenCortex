package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

const (
	approvePublication   = "bot.dispatch.merge"
	cancelPublication    = "bot.dispatch.cancelMerge"
	resolvePublication   = "bot.dispatch.resolveMerge"
	automaticPublication = "auto_publish"
)

// The approved amount belongs to the immutable approval, not the running
// balance. The last observation digest survives the worker lease in verify_step.
const mergeSQL = `SELECT m.merge_id,m.operation_id,m.goal_id,m.episode_id,m.dispatch_id,m.binding_id,
 m.target_ref,m.source_commit,m.source_tree,m.expected_old_oid,m.candidate_oid,m.candidate_tree,
 m.state,m.reason,m.owner,coalesce(json_extract(m.verify_step,'$.evidenceDigest'),''),coalesce(json_extract(m.verify_step,'$.policy'),''),
 m.fence,m.lease_ms,m.created_ms,m.publish_deadline_ms,g.revision,coalesce(json_extract(a.receipt,'$.VerifyMS'),0),m.verify_remaining_ms,
 coalesce(m.envelope_id,''),coalesce(json_extract(a.receipt,'$.EnvelopeDigest'),''),coalesce(json_extract(a.receipt,'$.EnvelopeRevision'),0),
 m.certificate,m.acceptance_certificate FROM bot_dispatch_merges m JOIN goals g ON g.goal_id=m.goal_id
 LEFT JOIN bot_dispatch_commands a ON a.operation_id=m.operation_id`

func scanMerge(row dispatchScanner) (dispatch.Merge, error) {
	var m dispatch.Merge
	var guard, business sql.NullString
	err := row.Scan(&m.ID, &m.OperationID, &m.GoalID, &m.EpisodeID, &m.DispatchID, &m.BindingID,
		&m.TargetRef, &m.SourceCommit, &m.SourceTree, &m.ExpectedOldOID, &m.CandidateOID, &m.CandidateTree,
		&m.State, &m.Reason, &m.Owner, &m.EvidenceDigest, &m.VerificationPolicy, &m.Fence, &m.LeaseMS, &m.CreatedMS, &m.DeadlineMS,
		&m.Revision, &m.VerifyMS, &m.RemainingMS, &m.EnvelopeID, &m.EnvelopeDigest, &m.EnvelopeRevision, &guard, &business)
	if errors.Is(err, sql.ErrNoRows) {
		return m, ErrNotFound
	}
	if err == nil && guard.Valid {
		err = json.Unmarshal([]byte(guard.String), &m.Certificate)
	}
	if err == nil && business.Valid {
		err = json.Unmarshal([]byte(business.String), &m.AcceptanceCertificate)
	}
	return m, err
}

func readMerge(ctx context.Context, q rowQuerier, id string) (dispatch.Merge, error) {
	m, err := scanMerge(q.QueryRowContext(ctx, mergeSQL+` WHERE m.merge_id=?`, id))
	if err == nil {
		m.Job, err = readDispatch(ctx, q, m.DispatchID)
	}
	return m, err
}

func (s *Store) Merge(ctx context.Context, id string) (dispatch.Merge, error) {
	return readMerge(ctx, s.db, id)
}

// One waiting slot can be pending without an approval row, including after a
// superseded base. It sorts before durable IDs; "pending" skips just that row.
func pendingPublication(ctx context.Context, q rowQuerier, goalID string) (dispatch.Merge, error) {
	var m dispatch.Merge
	err := q.QueryRowContext(ctx, `SELECT g.goal_id,g.episode_id,d.dispatch_id,g.binding_id,g.revision,
 json_extract(d.evidence,'$.certificate.subjectOid'),json_extract(d.evidence,'$.certificate.treeOid'),
 coalesce((SELECT candidate_oid FROM bot_dispatch_merges WHERE goal_id=g.goal_id AND state='applied' ORDER BY (result_seq IS NOT NULL) DESC,settled_ms DESC,result_seq DESC,rowid DESC LIMIT 1),json_extract(g.acceptance,'$.candidate.baseOid'))
 FROM goals g JOIN bot_dispatches d ON d.goal_id=g.goal_id AND d.episode_id=g.episode_id
 JOIN bot_dispatch_waits w USING(dispatch_id) JOIN bot_execution_grants a USING(grant_id)
 WHERE g.goal_id=? AND g.state='paused' AND g.reason='waiting_publish' AND g.desired='active'
 AND d.state='succeeded' AND w.state='waiting' AND w.decision='' AND w.authority_epoch=g.authority_epoch AND a.state='active' AND json_extract(g.acceptance,'$.delivery')=1
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_merges WHERE dispatch_id=d.dispatch_id AND (settled_ms IS NULL OR state IN ('applied','no_change') OR (d.batch_id<>'' AND (envelope_id IS NOT NULL OR state='cancelled')))) ORDER BY d.created_ms,d.slot_no,d.rowid LIMIT 1`, goalID).Scan(
		&m.GoalID, &m.EpisodeID, &m.DispatchID, &m.BindingID, &m.Revision, &m.SourceCommit, &m.SourceTree, &m.ExpectedOldOID)
	if errors.Is(err, sql.ErrNoRows) {
		return m, ErrNotFound
	}
	m.TargetRef, m.State = "refs/lcx/delivery/"+goalID, "pending"
	return m, err
}

func (s *Store) Merges(ctx context.Context, goalID, cursor string, limit int) ([]dispatch.Merge, error) {
	if !idRE.MatchString(goalID) || cursor != "" && !idRE.MatchString(cursor) || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	var out []dispatch.Merge
	if cursor == "" {
		m, err := pendingPublication(ctx, s.db, goalID)
		if err == nil {
			out, limit = append(out, m), limit-1
			if limit == 0 {
				return out, nil
			}
		} else if !errors.Is(err, ErrNotFound) {
			return nil, err
		}
	} else if cursor == "pending" {
		cursor = ""
	}
	rows, err := s.db.QueryContext(ctx, mergeSQL+` WHERE m.goal_id=? AND m.merge_id>? ORDER BY m.merge_id LIMIT ?`, goalID, cursor, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		m, err := scanMerge(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func mergeOperation(ctx context.Context, q rowQuerier, op, actor, intent, action string) (dispatch.Merge, error) {
	var m dispatch.Merge
	if action != approvePublication && action != cancelPublication && action != resolvePublication {
		return m, ErrInvalid
	}
	var raw string
	var same bool
	err := q.QueryRowContext(ctx, `SELECT receipt,contract_minor=22 AND (?2='' OR actor=?2) AND intent_digest=?3 AND action=?4 FROM bot_dispatch_commands WHERE operation_id=?1`, op, actor, intent, action).Scan(&raw, &same)
	if errors.Is(err, sql.ErrNoRows) {
		return m, ErrNotFound
	}
	if err != nil {
		return m, err
	}
	if !same || json.Unmarshal([]byte(raw), &m) != nil || m.GoalID == "" || m.DispatchID == "" || m.State == "" {
		return dispatch.Merge{}, ErrBotConflict
	}
	return m, nil
}

func (s *Store) MergeOperation(ctx context.Context, op, actor, intent, action string) (dispatch.Merge, error) {
	return mergeOperation(ctx, s.db, op, actor, intent, action)
}

func recordMergeCommand(ctx context.Context, c *sql.Conn, cmd dispatch.MergeCommand, m dispatch.Merge) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return updateOne(ctx, c, `INSERT INTO bot_dispatch_commands(operation_id,actor,action,intent_digest,receipt,contract_minor) VALUES(?,?,?,?,?,22)`, []any{cmd.OperationID, cmd.Actor, cmd.Action, cmd.IntentDigest, string(raw)})
}

// Recover the original reply before consulting today's permissions or mutable
// publication state. New decisions are bound to the authenticated Home actor.
func (s *Store) MergeCommand(ctx context.Context, cmd dispatch.MergeCommand) (dispatch.Merge, error) {
	var out dispatch.Merge
	if !idRE.MatchString(cmd.OperationID) || !idRE.MatchString(cmd.Actor) || !botIntentDigest.MatchString(cmd.IntentDigest) || cmd.AuthorityRevision <= 0 {
		return out, ErrInvalid
	}
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		var err error
		out, err = mergeOperation(ctx, c, cmd.OperationID, cmd.Actor, cmd.IntentDigest, cmd.Action)
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		g, err := readGoal(ctx, c, cmd.GoalID)
		if err != nil {
			return err
		}
		a, err := botAuthority(ctx, c, cmd.BotID)
		if err != nil {
			return err
		}
		if a.BotID != g.BotID || a.ClientID != cmd.Actor || a.Revision != cmd.AuthorityRevision || a.Revoked || !a.ExpiresAt.IsZero() && !a.ExpiresAt.After(time.Now()) {
			return ErrBotAuthority
		}
		ms := time.Now().UnixMilli()
		if cmd.Action == approvePublication {
			out, err = queuePublication(ctx, c, g, a, cmd, ms)
			if err != nil {
				return err
			}
			return reduceAfterFact(ctx, c, g.ID, ms)
		}
		out, err = decidePublication(ctx, c, g, cmd, ms)
		if err != nil {
			return err
		}
		if err := reduceAfterFact(ctx, c, g.ID, ms); err != nil {
			return err
		}
		if err := c.QueryRowContext(ctx, `SELECT revision FROM goals WHERE goal_id=?`, g.ID).Scan(&out.Revision); err != nil {
			return err
		}
		return recordMergeCommand(ctx, c, cmd, out)
	})
	if err != nil {
		return dispatch.Merge{}, err
	}
	return out, nil
}

func queuePublication(ctx context.Context, c *sql.Conn, g Goal, a BotAuthority, cmd dispatch.MergeCommand, ms int64) (dispatch.Merge, error) {
	var empty dispatch.Merge
	if cmd.VerifyMS < 1 || cmd.VerifyMS > 86400000 || cmd.ExpiryMS <= ms || !dispatch.ValidOID(cmd.ExpectedOldOID) || len(cmd.ExpectedOldOID) != len(cmd.SourceCommit) {
		return empty, ErrInvalid
	}
	m, err := pendingPublication(ctx, c, g.ID)
	if err != nil {
		return empty, err
	}
	if m.Revision != cmd.ExpectedRevision || m.DispatchID != cmd.DispatchID || m.TargetRef != cmd.TargetRef || m.SourceCommit != cmd.SourceCommit || cmd.MergeID != "" || cmd.ExpectedFence != 0 {
		return empty, ErrBotConflict
	}
	m.ID, m.OperationID, m.State = newGoalID("merge_"), cmd.OperationID, "queued"
	// The daemon re-reads the managed ref under its physical lease. A fresh
	// approval may name a newer head than the order's frozen baseline.
	m.ExpectedOldOID, m.VerifyMS, m.RemainingMS = cmd.ExpectedOldOID, cmd.VerifyMS, cmd.VerifyMS
	m.CreatedMS, m.DeadlineMS = ms, min(g.Limits.DeadlineMS, cmd.ExpiryMS)
	if !a.ExpiresAt.IsZero() {
		m.DeadlineMS = min(m.DeadlineMS, a.ExpiresAt.UnixMilli())
	}
	j, err := readDispatch(ctx, c, m.DispatchID)
	if err != nil {
		return empty, err
	}
	if err := publicationAuthority(ctx, c, m, j, g, ms); err != nil {
		return empty, err
	}
	if err := recordMergeCommand(ctx, c, cmd, m); err != nil {
		return empty, err
	}
	return m, insertPublication(ctx, c, m)
}

func insertPublication(ctx context.Context, c *sql.Conn, m dispatch.Merge) error {
	var manual any
	if m.EnvelopeID == "" {
		manual = m.OperationID
	}
	return updateOne(ctx, c, `INSERT INTO bot_dispatch_merges(merge_id,operation_id,manual_approval_id,envelope_id,goal_id,episode_id,dispatch_id,binding_id,target_ref,source_commit,source_tree,expected_old_oid,state,created_ms,publish_deadline_ms,verify_remaining_ms,ordinal)
 SELECT ?,?,?,?,?,?,?,?,?,?,?,?,'queued',?,?,?,slot_no FROM bot_dispatches WHERE dispatch_id=?`, []any{m.ID, m.OperationID, manual, nullString(m.EnvelopeID), m.GoalID, m.EpisodeID, m.DispatchID, m.BindingID, m.TargetRef, m.SourceCommit, m.SourceTree, m.ExpectedOldOID, m.CreatedMS, m.DeadlineMS, m.VerifyMS, m.DispatchID})
}

// The approved amount and identity are frozen independently of the mutable
// lease and verification balance. The receipt never includes the order body.
func queueAutomaticPublication(ctx context.Context, c *sql.Conn, g Goal, j dispatch.Job, m dispatch.Merge, ms int64) error {
	m.ID, m.OperationID, m.State = newGoalID("merge_"), newGoalID("publish_"), "queued"
	m.GoalID, m.EpisodeID, m.DispatchID, m.BindingID = g.ID, g.EpisodeID, j.ID, g.BindingID
	m.TargetRef, m.Revision, m.CreatedMS = "refs/lcx/delivery/"+g.ID, g.Revision, ms
	m.SourceCommit, m.SourceTree = j.Evidence.Certificate.SubjectOID, j.Evidence.Certificate.TreeOID
	m.RemainingMS = m.VerifyMS
	if err := publicationAuthority(ctx, c, m, j, g, ms); err != nil {
		return err
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	body := string(raw)
	if err = updateOne(ctx, c, `INSERT INTO bot_dispatch_commands(operation_id,actor,action,intent_digest,receipt,contract_minor) VALUES(?,?,?,?,?,23)`, []any{m.OperationID, j.Order.Issuer, automaticPublication, "sha256:" + sha256SumHex(body), body}); err != nil {
		return err
	}
	return insertPublication(ctx, c, m)
}

func decidePublication(ctx context.Context, c *sql.Conn, g Goal, cmd dispatch.MergeCommand, ms int64) (dispatch.Merge, error) {
	var empty dispatch.Merge
	if cmd.Action == cancelPublication && cmd.MergeID == "" {
		m, err := pendingPublication(ctx, c, g.ID)
		if err != nil {
			return empty, err
		}
		if cmd.ExpectedFence != 0 || cmd.ExpectedRevision != g.Revision || cmd.DispatchID != m.DispatchID || cmd.SourceCommit != m.SourceCommit {
			return empty, ErrBotConflict
		}
		m.State, m.Reason = "cancelled", "owner_rejected"
		return m, updateOne(ctx, c, `UPDATE bot_dispatch_waits SET decision='owner_rejected' WHERE dispatch_id=? AND state='waiting'`, []any{m.DispatchID})
	}
	m, err := scanMerge(c.QueryRowContext(ctx, mergeSQL+` WHERE m.merge_id=? AND m.goal_id=?`, cmd.MergeID, g.ID))
	if err != nil {
		return empty, err
	}
	if m.Fence != cmd.ExpectedFence {
		return empty, ErrBotConflict
	}
	if cmd.Action == cancelPublication {
		if g.Revision != cmd.ExpectedRevision || cmd.DispatchID != m.DispatchID || cmd.SourceCommit != m.SourceCommit {
			return empty, ErrBotConflict
		}
		if m.State != "queued" && m.State != "verifying" && m.State != "staged" {
			return empty, ErrInvalidTransition
		}
		m.State, m.Reason = "cancelled", "owner_rejected"
	} else {
		if m.State != "outcome_unknown" || !dispatch.ValidOID(cmd.ActualOID) || len(cmd.ActualOID) != len(m.ExpectedOldOID) || cmd.EvidenceDigest != m.EvidenceDigest || !digestRE.MatchString(cmd.EvidenceDigest) || cmd.ResolutionReason != "" && checkReason(cmd.ResolutionReason) != nil {
			return empty, ErrInvalidTransition
		}
		switch cmd.Resolution {
		case "applied":
			if m.CandidateOID == "" || cmd.ActualOID == m.ExpectedOldOID || m.Certificate == nil {
				return empty, ErrBotConflict
			}
		case "cancelled":
			if cmd.ActualOID != m.ExpectedOldOID {
				return empty, ErrBotConflict
			}
		case "superseded_base":
			if cmd.ActualOID == m.ExpectedOldOID || cmd.ActualOID == m.CandidateOID {
				return empty, ErrBotConflict
			}
		default:
			return empty, ErrInvalid
		}
		m.State, m.Reason, m.EvidenceDigest = cmd.Resolution, cmd.ResolutionReason, cmd.EvidenceDigest
	}
	err = updateOne(ctx, c, `UPDATE bot_dispatch_merges SET state=?,reason=?,fence=fence+1,owner='',lease_ms=0,settled_ms=?,
 verify_step=json_set(coalesce(verify_step,'{}'),'$.evidenceDigest',?,'$.observedOid',?) WHERE merge_id=? AND fence=? AND settled_ms IS NULL`, []any{m.State, m.Reason, ms, m.EvidenceDigest, cmd.ActualOID, m.ID, m.Fence})
	m.Fence++
	m.LeaseMS, m.Owner = 0, ""
	return m, err
}

// WithdrawPublicationSource consumes only the exact pending candidate whose
// Target has confirmed erasure. A transient failure is not a withdrawal.
func (s *Store) WithdrawPublicationSource(ctx context.Context, cmd dispatch.MergeCommand) error {
	return s.writeTx(ctx, func(c *sql.Conn) error {
		m, err := pendingPublication(ctx, c, cmd.GoalID)
		if err != nil {
			return err
		}
		if m.Revision != cmd.ExpectedRevision || m.DispatchID != cmd.DispatchID || m.SourceCommit != cmd.SourceCommit {
			return ErrBotConflict
		}
		if err = updateOne(ctx, c, `UPDATE bot_dispatch_waits SET decision='source_fenced' WHERE dispatch_id=? AND state='waiting'`, []any{m.DispatchID}); err != nil {
			return err
		}
		return reduceAfterFact(ctx, c, cmd.GoalID, time.Now().UnixMilli())
	})
}
