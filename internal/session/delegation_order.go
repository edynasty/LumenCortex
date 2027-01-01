package session

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

func verifyDerivedOrderAgainstEnvelope(o dispatch.Order, e dispatch.Envelope, ms int64) error {
	// Execution expiry and its one-shot grant are checked separately. An
	// unexpired publication authorization can outlive the execution deadline.
	if o.SpecVersion != 2 || e.State != "active" || ms >= e.ExpiresMS || e.ID != o.EnvelopeID || e.Digest != e.ApprovalDigest() || e.ClientID != o.Issuer || e.BotID != o.BotID || e.AuthorityRevision != o.AuthorityRevision || e.GoalID != o.GoalID || e.BindingID != o.BindingID || e.ScopeGeneration != o.ScopeGeneration || e.WorkspaceID != o.WorkspaceID || e.Incarnation != o.Incarnation || e.Fingerprint(o.Harness) != o.ConfigDigest || o.WorkUnitID == "" || o.ContractRev < 1 || !e.Covers(o.Spec) {
		return ErrBotAuthority
	}
	return nil
}

func checkEnvelopeForOrder(ctx context.Context, c *sql.Conn, o dispatch.Order, ms int64) error {
	if o.EnvelopeID == "" {
		return nil
	}
	e, err := activeEnvelope(ctx, c, o.GoalID, ms)
	if errors.Is(err, ErrNotFound) {
		return ErrBotAuthority
	}
	if err != nil {
		return err
	}
	if o.Digest != dispatch.OrderDigest(o) {
		return ErrBotConflict
	}
	if err = checkSeatOrder(ctx, c, o); err != nil {
		return err
	}
	return verifyDerivedOrderAgainstEnvelope(o, e, ms)
}

func deriveGrantedOrder(ctx context.Context, c *sql.Conn, g Goal, e dispatch.Envelope, d dispatch.Derivation, id string, ms int64) (dispatch.Order, error) {
	var o dispatch.Order
	if g.ID != e.GoalID || g.AcceptanceVersion != 2 || g.EpisodeID == "" || g.Desired != "active" || !g.Enabled || ms >= g.Limits.DeadlineMS || g.AuthorityRevision != e.AuthorityRevision || g.BotID != e.BotID {
		return o, ErrBotAuthority
	}
	if err := requireBotAuthority(ctx, c, g.BotID, g.AuthorityRevision, e.BindingID); err != nil {
		return o, err
	}
	r, err := admittedRoutine(ctx, c, g, ms)
	if err != nil {
		return o, err
	}
	base := e.Candidate.BaseOID
	if e.Delivery {
		if err = c.QueryRowContext(ctx, `SELECT coalesce((SELECT candidate_oid FROM bot_dispatch_merges WHERE goal_id=? AND state='applied' ORDER BY (result_seq IS NOT NULL) DESC,settled_ms DESC,result_seq DESC,rowid DESC LIMIT 1),?)`, g.ID, base).Scan(&base); err != nil {
			return o, err
		}
	}
	// Each work unit is assigned by Core. A reported drift is never
	// permission to mint a replacement by submitting a fresh tool call.
	var drift bool
	if err = c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_dispatches WHERE goal_id=? AND episode_id=? AND reason='contract_drift' AND state='blocked')`, g.ID, g.EpisodeID).Scan(&drift); err != nil {
		return o, err
	}
	if drift {
		return o, ErrInvalidTransition
	}
	if d.SeatID != "" {
		seat, err := readSeat(ctx, c, d.SeatID)
		if err != nil {
			return o, err
		}
		d.ProfileID = seat.ProfileID
		if d.ProfileID == "default" {
			d.ProfileID = ""
		}
	}
	o, err = e.Derive(d, id, newGoalID("work_"), base, ms)
	if err != nil {
		return o, ErrInvalid
	}
	o.EpisodeID, o.RoutineID = g.EpisodeID, r.ID
	if err = checkCandidateOrder(ctx, c, o.Spec, g); err != nil {
		return o, err
	}
	if err = insertDispatchOrder(ctx, c, &o, ""); err != nil {
		return o, err
	}
	if err = checkEnvelopeForOrder(ctx, c, o, ms); err != nil {
		return o, err
	}
	o.GrantID, o.GrantRevision, o.State = newGoalID("grant_"), 1, "authorized"
	err = updateOne(ctx, c, `INSERT INTO bot_execution_grants(grant_id,order_id,digest,actor,client_id,generation,expires_ms) SELECT ?,?,?,actor,client_id,generation,? FROM bot_delegation_envelopes WHERE envelope_id=? AND revision=? AND state='active' AND expires_ms>?`, []any{o.GrantID, o.ID, o.Digest, min(g.Limits.DeadlineMS, o.Limits.DeadlineMS, e.ExpiresMS), e.ID, e.Revision, ms})
	return o, err
}

func stageDerivedOrder(ctx context.Context, c *sql.Conn, g Goal, a GoalAttempt, stage SentinelStage, cmd dispatch.Command, ms int64) error {
	if stage.Tool != "workspace_order_derive" || a.GoalID != g.ID || a.ID == "" || a.ID != g.ActiveAttempt || g.State != "running" || g.EpisodeID != a.EpisodeID {
		return ErrRunAdmission
	}
	e, err := activeEnvelope(ctx, c, g.ID, ms)
	if err != nil {
		return err
	}
	_, err = deriveGrantedOrder(ctx, c, g, e, cmd.Derivation, stage.ID, ms)
	return err
}

// Expiry is enforced even without the sweeper. The sweep is for work whose
// owner is already waiting and cannot discover expiration in a new attempt.
func (s *Store) ExpireDelegation(ctx context.Context, at time.Time) error {
	return s.writeTx(ctx, func(c *sql.Conn) error {
		ms := at.UnixMilli()
		var id, goal string
		err := c.QueryRowContext(ctx, `SELECT envelope_id,goal_id FROM bot_delegation_envelopes WHERE state='active' AND expires_ms<=? ORDER BY expires_ms LIMIT 1`, ms).Scan(&id, &goal)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err = updateOne(ctx, c, `UPDATE bot_delegation_envelopes SET state='expired',revision=revision+1,reason='expired' WHERE envelope_id=? AND state='active'`, []any{id}); err != nil {
			return err
		}
		return reduceAfterFact(ctx, c, goal, ms)
	})
}
func (s *Store) NextDelegationDue(ctx context.Context) (time.Time, error) {
	var ms sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT min(expires_ms) FROM bot_delegation_envelopes WHERE state='active'`).Scan(&ms)
	if !ms.Valid {
		return time.Time{}, err
	}
	return time.UnixMilli(ms.Int64), err
}
