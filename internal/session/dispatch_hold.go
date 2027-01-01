package session

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

// DispatchHold is local to a physical Target. The Home and even its binding
// can have disappeared. Never return an objective, process arguments or path.
type DispatchHold struct {
	Cursor, Fence, UntilMS                                                                    int64
	WorkspaceID, Incarnation, Home, DispatchID, CheckoutID, SessionID, Harness, State, Digest string
	Executor, Effect                                                                          bool
}

const holdSelect = `SELECT d.rowid,d.home,d.dispatch_id,d.workspace_id,d.incarnation,d.session_id,d.checkout_id,d.harness,d.fence,d.until_ms,d.state,d.executor_unconfirmed,d.effect_unconfirmed,
 json_array(d.digest,d.grant_id,d.grant_revision,d.episode_id,d.owner,d.requests,d.tools,d.run_id,d.run_epoch,d.worker_started_ms,d.contract_rev,
  (SELECT max(rowid) FROM dispatch_effects x WHERE x.home=d.home AND x.dispatch_id=d.dispatch_id),
  (SELECT digest FROM dispatch_results r WHERE r.home=d.home AND r.dispatch_id=d.dispatch_id),
  (SELECT status FROM sessions WHERE id=d.session_id)) FROM dispatch_tickets d
 WHERE d.effect_unconfirmed=1 AND d.session_id IS NOT NULL AND d.workspace_id=?1 AND d.incarnation=?2`

func scanHold(r dispatchScanner) (DispatchHold, error) {
	var h DispatchHold
	var facts string
	err := r.Scan(&h.Cursor, &h.Home, &h.DispatchID, &h.WorkspaceID, &h.Incarnation, &h.SessionID, &h.CheckoutID, &h.Harness, &h.Fence, &h.UntilMS, &h.State, &h.Executor, &h.Effect, &facts)
	if errors.Is(err, sql.ErrNoRows) {
		return h, ErrNotFound
	}
	if err != nil {
		return h, err
	}
	proof, _ := json.Marshal(h)
	h.Digest = dispatchTextDigest(string(proof) + "\x00" + facts)
	return h, nil
}
func (s *Store) DispatchHolds(ctx context.Context, workspace string, after int64, limit int) ([]DispatchHold, error) {
	if after < 0 || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, holdSelect+` AND d.rowid>?3 ORDER BY d.rowid LIMIT ?4`, workspace, s.DBIncarnation(), after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DispatchHold
	for rows.Next() {
		h, err := scanHold(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
func (s *Store) DispatchHold(ctx context.Context, h DispatchHold) (DispatchHold, error) {
	return scanHold(s.db.QueryRowContext(ctx, holdSelect+` AND d.home=?3 AND d.dispatch_id=?4`, h.WorkspaceID, s.DBIncarnation(), h.Home, h.DispatchID))
}

func cancelDispatchEvidence(t dispatch.Ticket) dispatch.Evidence {
	e := dispatch.Evidence{ResultID: fmt.Sprintf("cancel_%x", sha256.Sum256([]byte(t.Home+"\x00"+t.ID))), DispatchID: t.ID, OrderDigest: t.Digest, Harness: t.Harness, Target: t.Target, State: "cancelled", Reason: "cancelled", CleanupConfirmed: true, UsageKnown: true}
	e.Digest = dispatch.EvidenceDigest(e)
	return e
}
func (s *Store) RecordDispatchCancellation(ctx context.Context, t dispatch.Ticket) error {
	if t.Target.SessionID != "" || t.State != "cancelled" {
		return ErrInvalid
	}
	return s.RecordDispatchResult(ctx, t, cancelDispatchEvidence(t))
}

// ResolveDispatchHold runs with the run and checkout locks held. Proving
// cleanup alone must never manufacture a usage receipt for an interrupted run.
func (s *Store) ResolveDispatchHold(ctx context.Context, want DispatchHold, rec HostCommandReceipt) error {
	if rec.Method != "worktrees.resolveDispatchHold" || rec.Phase != HostReceiptSettled || rec.Outcome != "succeeded" || rec.WorkspaceID != want.WorkspaceID || rec.IntentDigest == "" || rec.ResultJSON == "" {
		return ErrInvalid
	}
	return s.writeTx(ctx, func(c *sql.Conn) error {
		h, err := scanHold(c.QueryRowContext(ctx, holdSelect+` AND d.home=?3 AND d.dispatch_id=?4`, want.WorkspaceID, s.DBIncarnation(), want.Home, want.DispatchID))
		if err != nil {
			return err
		}
		if h != want || time.Now().UnixMilli() < h.UntilMS {
			return ErrFenced
		}
		cur, ok, err := getHostReceiptRow(ctx, c, rec.Namespace, rec.CommandID)
		if err != nil {
			return err
		}
		if !ok || cur.Method != rec.Method || cur.Phase != HostReceiptReserved || cur.IntentDigest != rec.IntentDigest || cur.PrincipalID != rec.PrincipalID {
			return ErrHostReceiptConflict
		}
		row, err := readTargetTicket(ctx, c, dispatch.Lease{Home: h.Home, ID: h.DispatchID})
		if err != nil {
			return err
		}
		t := row.Ticket
		var busy bool
		err = c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sessions WHERE id=?1 AND (status='running' OR current_run_id<>?2 OR run_epoch<>?3)) OR EXISTS(SELECT 1 FROM jobs WHERE session_id=?1 AND state IN ('queued','running','outcome_unknown')) OR EXISTS(SELECT 1 FROM derived_origins WHERE session_id=?1 AND kind='execution' AND outcome='admitted')`, t.Target.SessionID, t.Target.RunID, t.Target.Epoch).Scan(&busy)
		if err != nil {
			return err
		}
		if busy {
			return ErrFenced
		}
		_, err = readDispatchResult(ctx, c, t)
		if errors.Is(err, ErrNotFound) {
			if t.State == "settled" {
				return ErrBotConflict
			}
			if t.Target.RunID == "" {
				e := cancelDispatchEvidence(t)
				_, clean, err := dispatchExitProof(ctx, c, t, e)
				if err != nil {
					return err
				}
				if clean {
					if err = recordDispatchResult(ctx, c, t, e); err != nil {
						return err
					}
				}
			}
		} else if err != nil {
			return err
		} else if t.State != "settled" {
			return ErrBotConflict
		}
		audit, err := json.Marshal(map[string]any{"namespace": rec.Namespace, "commandId": rec.CommandID, "actor": rec.PrincipalID, "intentDigest": rec.IntentDigest, "proofDigest": h.Digest, "fence": t.Fence})
		if err != nil {
			return err
		}
		if err = updateOne(ctx, c, `UPDATE dispatch_tickets SET fence=fence+1,state=CASE WHEN state='settled' THEN 'settled' ELSE 'cancelled' END,executor_unconfirmed=0,effect_unconfirmed=0,effect_resolution=? WHERE home=? AND dispatch_id=? AND fence=? AND owner=? AND checkout_id=? AND digest=? AND effect_resolution IS NULL`, []any{string(audit), t.Home, t.ID, t.Fence, t.Owner, h.CheckoutID, t.Digest}); err != nil {
			return err
		}
		return RecordHostReceiptIn(ctx, c, rec)
	})
}

func (s *Store) FrozenDispatchClean(ctx context.Context, j dispatch.Job) (bool, error) {
	t, err := targetForJob(ctx, s.db, j)
	if err != nil {
		return false, err
	}
	var clean bool
	err = s.db.QueryRowContext(ctx, `SELECT NOT executor_unconfirmed AND NOT effect_unconfirmed AND state IN ('settled','cancelled') AND
 (state='settled' OR (json_extract(effect_resolution,'$.fence')+1=fence AND json_extract(effect_resolution,'$.actor')<>'')) FROM dispatch_tickets WHERE home=? AND dispatch_id=? AND fence=? AND digest=?`, t.Home, t.ID, t.Fence, t.Digest).Scan(&clean)
	return clean, err
}
