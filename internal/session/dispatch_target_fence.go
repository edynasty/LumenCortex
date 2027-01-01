package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

// The Target owns its physical quarantine. Historical receipts, including ACKed
// receipts, are checked locally: neither a missing Home nor a new Home lease
// proves that an old process has stopped. Malformed evidence stays quarantined.
func (s *Store) recoverDispatchHolds(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT home,dispatch_id FROM dispatch_tickets
 WHERE state='settled' AND effect_unconfirmed=1 AND incarnation=? AND effect_resolution IS NULL`, s.DBIncarnation())
	if err != nil {
		return err
	}
	defer rows.Close()
	var keys []dispatch.Lease
	for rows.Next() {
		var key dispatch.Lease
		if err := rows.Scan(&key.Home, &key.ID); err != nil {
			return err
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, key := range keys {
		err = s.writeTx(ctx, func(c *sql.Conn) error {
			t, err := readTargetTicket(ctx, c, key)
			if err != nil {
				return err
			}
			if t.State != "settled" || t.Target.Incarnation != s.DBIncarnation() {
				return nil
			}
			e, err := readDispatchResult(ctx, c, t.Ticket)
			var malformed *json.UnmarshalTypeError
			var syntax *json.SyntaxError
			if errors.Is(err, ErrNotFound) || errors.Is(err, ErrBotConflict) || errors.As(err, &malformed) || errors.As(err, &syntax) {
				return nil
			}
			if err != nil {
				return err
			}
			if !e.CleanupConfirmed {
				return nil
			}
			return releaseDispatchHolds(ctx, c, t.Ticket, e, true)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// A terminal ticket is a no-restart fence, not a process exit receipt. Check
// the terminal execution and all issued effects under that same writer. A
// native executor can be joined even if its isolated checkout is still dirty.
func releaseDispatchHolds(ctx context.Context, c *sql.Conn, t dispatch.Ticket, e dispatch.Evidence, historical bool) error {
	r := t.Target
	if r.SessionID == "" {
		return nil
	}
	stopped, clean, err := dispatchExitProof(ctx, c, t, e)
	if err != nil {
		return err
	}
	if !stopped || historical && !clean {
		return nil
	}
	return updateOne(ctx, c, `UPDATE dispatch_tickets SET executor_unconfirmed=0,effect_unconfirmed=?
 WHERE home=? AND dispatch_id=? AND owner=? AND fence=? AND digest=? AND state='settled'
 AND session_id=? AND checkout_id=? AND coalesce(run_id,'')=? AND coalesce(run_epoch,0)=?
 AND effect_resolution IS NULL`, []any{!clean, t.Home, t.ID, t.Owner, t.Fence, t.Digest, r.SessionID, r.CheckoutID, r.RunID, r.Epoch})
}

func dispatchExitProof(ctx context.Context, q rowQuerier, t dispatch.Ticket, e dispatch.Evidence) (stopped, clean bool, err error) {
	r := t.Target
	var terminal, unresolved, localConfirmed bool
	err = q.QueryRowContext(ctx, `SELECT
 CASE WHEN d.run_id IS NULL THEN d.requests=0 AND d.tools=0 AND d.worker_started_ms=0
   AND NOT EXISTS(SELECT 1 FROM sessions WHERE id=d.session_id AND (current_run_id<>'' OR run_epoch<>0 OR status<>'created'))
   AND NOT EXISTS(SELECT 1 FROM session_run_outcomes WHERE session_id=d.session_id)
   AND NOT EXISTS(SELECT 1 FROM request_envelopes WHERE session_id=d.session_id)
   AND NOT EXISTS(SELECT 1 FROM derived_origins WHERE session_id=d.session_id AND kind='execution')
   AND NOT EXISTS(SELECT 1 FROM dispatch_effects WHERE home=d.home AND dispatch_id=d.dispatch_id AND effect NOT IN ('session','checkout') AND stage NOT IN ('planned','prepared'))
 ELSE EXISTS(SELECT 1 FROM sessions s JOIN session_run_outcomes o ON o.session_id=s.id AND o.run_epoch=s.run_epoch AND o.run_id=s.current_run_id
   WHERE s.id=d.session_id AND s.harness=d.harness AND s.current_run_id=d.run_id AND s.run_epoch=d.run_epoch
   AND s.status IN ('completed','failed','interrupted') AND json_extract(o.facts_json,'$.status')=s.status) END
 AND NOT EXISTS(SELECT 1 FROM jobs WHERE session_id=d.session_id AND state IN ('queued','running','outcome_unknown'))
 AND NOT EXISTS(SELECT 1 FROM derived_origins WHERE session_id=d.session_id AND kind='execution' AND outcome IN ('admitted','outcome_unknown')),
 EXISTS(SELECT 1 FROM dispatch_effects x WHERE x.home=d.home AND x.dispatch_id=d.dispatch_id AND x.stage IN ('issuing','issued','observed')
   AND NOT EXISTS(SELECT 1 FROM dispatch_effects f WHERE f.home=x.home AND f.dispatch_id=x.dispatch_id AND f.effect=x.effect AND f.stage='confirmed')),
 (SELECT count(*) FROM dispatch_effects f WHERE f.home=d.home AND f.dispatch_id=d.dispatch_id AND f.stage='confirmed' AND f.effect IN ('session','checkout'))=2
 FROM dispatch_tickets d WHERE d.home=? AND d.dispatch_id=? AND d.fence=? AND d.owner=? AND d.digest=? AND d.session_id=? AND d.checkout_id=?
 AND coalesce(d.run_id,'')=? AND coalesce(d.run_epoch,0)=?`, t.Home, t.ID, t.Fence, t.Owner, t.Digest, r.SessionID, r.CheckoutID, r.RunID, r.Epoch).Scan(&terminal, &unresolved, &localConfirmed)
	if err != nil {
		return false, false, err
	}
	if !terminal || r.RunID != "" && !localConfirmed {
		return false, false, nil
	}
	if r.RunID == "" && (!e.UsageKnown || e.Requests != 0 || e.Tools != 0 || e.State == "succeeded" || unresolved) {
		return false, false, nil
	}
	if t.Harness == dispatch.OMP && (!e.CleanupConfirmed || unresolved) {
		return false, false, nil
	}
	return true, e.CleanupConfirmed && !unresolved, nil
}
