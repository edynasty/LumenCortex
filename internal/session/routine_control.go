package session

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"slices"
	"time"
)

// authorizeRoutine checks the current issuer and binding, not just their
// existence at approval. A narrowed scope or a replacement DB never inherits
// the previous permission. Bound event reads also require the daemon guard.
func authorizeRoutine(ctx context.Context, c *sql.Conn, r Routine, ms int64) error {
	if ms >= r.Spec.Limits.DeadlineMS || (r.State != "proposed" && !r.grantValid) {
		return ErrBotAuthority
	}
	if err := requireBotAuthority(ctx, c, r.BotID, r.AuthorityRevision, r.BindingID); err != nil {
		return err
	}
	var valid bool
	err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sessions WHERE id=?1)
	 AND NOT EXISTS(SELECT 1 FROM source_fences WHERE scope_ref=?1 AND scope_kind IN ('session','privacy'))
	 AND CASE WHEN ?2='' THEN EXISTS(SELECT 1 FROM metadata WHERE key='db_incarnation' AND value=?3)
	 ELSE EXISTS(SELECT 1 FROM bot_workspace_bindings WHERE binding_id=?2 AND db_incarnation=?3 AND scope_generation=?4 AND state='active') END`, r.SessionID, r.BindingID, r.incarnation, r.scopeGeneration).Scan(&valid)
	if err != nil {
		return err
	}
	if !valid {
		return ErrBotAuthority
	}
	if r.Spec.Trigger.Kind == "runtime_event" && r.BindingID == "" {
		return checkWatchSource(ctx, c, Goal{GoalSpec: r.goalSpec()})
	}
	return nil
}

func (r Routine) matches(g Goal) bool {
	p := r.goalSpec()
	a, b := p.Acceptance, g.Acceptance
	return r.GoalID == g.ID && p.BotID == g.BotID && p.BindingID == g.BindingID && p.AuthorityRevision == g.AuthorityRevision &&
		p.Mode == g.Mode && p.Source == g.Source && p.Incarnation == g.Incarnation && p.EventType == g.EventType &&
		p.Limits == g.Limits && p.Objective == g.Objective && a.FinalSHA256 == b.FinalSHA256 && a.Verification == b.Verification &&
		a.Delivery == b.Delivery && slices.Equal(a.RequiredKeys, b.RequiredKeys)
}

// An ordinary Goal has no row. Never treat a disabled or missing grant on a
// bound Goal as an ordinary Goal, including when admitting a continuation.
func admittedRoutine(ctx context.Context, c *sql.Conn, g Goal, ms int64) (Routine, error) {
	// A Watch executes in a separate Session. The control Session is still
	// the source of every objective, including when there is no Routine.
	if g.Mode == "watch" {
		if _, fenced, err := sessionFence(ctx, c, g.ControlSessionID); err != nil {
			return Routine{}, err
		} else if fenced {
			return Routine{}, ErrFenced
		}
	}
	r, err := readRoutine(ctx, c, `WHERE r.goal_id=?`, g.ID)
	if errors.Is(err, ErrNotFound) && !isRoutineTimer(g) {
		return Routine{}, nil
	}
	if err != nil {
		return Routine{}, err
	}
	if r.State != "enabled" || !r.matches(g) || g.Desired != "active" || !g.Enabled {
		return Routine{}, ErrBotAuthority
	}
	if err := authorizeRoutine(ctx, c, r, ms); err != nil {
		return Routine{}, err
	}
	return r, nil
}

// ControlRoutine serializes the approval CAS, Goal allocation and native
// receipt. Revocation is always available, even if scope has already shrunk.
func (s *Store) ControlRoutine(ctx context.Context, id string, revision int64, digest, action, actor, operation, intent, incarnation string, cursor uint64) (Routine, error) {
	if !idRE.MatchString(id) || !idRE.MatchString(actor) || !idRE.MatchString(operation) || !botIntentDigest.MatchString(intent) || !digestRE.MatchString(digest) || revision < 1 || cursor > math.MaxInt64 {
		return Routine{}, ErrInvalid
	}
	var out Routine
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		r, err := readRoutine(ctx, c, `WHERE r.routine_id=?`, id)
		if err != nil {
			return err
		}
		var same bool
		var previous Routine
		err = c.QueryRowContext(ctx, `SELECT routine_id=? AND action=? AND actor=? AND intent_digest=? AND expected_revision=? AND digest=?,state,revision,coalesce(goal_id,''),grant_revision FROM routine_commands WHERE operation_id=?`, id, action, actor, intent, revision, digest, operation).Scan(&same, &previous.State, &previous.Revision, &previous.GoalID, &previous.GrantRevision)
		if err == nil {
			if !same {
				return ErrBotConflict
			}
			r.State, r.Revision, r.GoalID, r.GrantRevision = previous.State, previous.Revision, previous.GoalID, previous.GrantRevision
			r.Reason = ""
			if action == "revoke" {
				r.Reason = "routine_revoked"
			}
			if r.GrantRevision == 0 {
				r.GrantID = ""
			}
			out = r
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if r.Revision != revision || r.Digest != digest {
			return ErrBotConflict
		}
		ms := time.Now().UnixMilli()
		var state, reason string
		switch action {
		case "approve", "reject":
			if r.State != "proposed" {
				return ErrInvalidTransition
			}
			if action == "reject" {
				state = "rejected"
				break
			}
			if err := authorizeRoutine(ctx, c, r, ms); err != nil {
				return err
			}
			if err := updateOne(ctx, c, `INSERT INTO routine_grants(grant_id,routine_id,digest,actor,approved_ms,client_id,generation)
			 SELECT ?,?,?,?,?,client_id,generation FROM bot_authority WHERE bot_id=? AND revision=? AND revoked=0`, []any{newGoalID("grant_"), id, digest, actor, ms, r.BotID, r.AuthorityRevision}); err != nil {
				return err
			}
			state = "approved_disabled"
		case "enable":
			if r.State != "approved_disabled" && r.State != "disabled" && r.State != "paused" {
				return ErrInvalidTransition
			}
			if err := authorizeRoutine(ctx, c, r, ms); err != nil {
				return err
			}
			if err := s.activateRoutine(ctx, c, &r, ms, incarnation, int64(cursor)); err != nil {
				return err
			}
			state = "enabled"
		case "pause", "disable":
			if r.State != "enabled" && !(action == "disable" && r.State == "paused") {
				return ErrInvalidTransition
			}
			state = "paused"
			if action == "disable" {
				state = "disabled"
			}
			if err := suspendRoutine(ctx, c, r, ms, action == "disable"); err != nil {
				return err
			}
		case "revoke":
			if r.GrantID == "" || r.State == "revoked" || r.State == "expired" {
				return ErrInvalidTransition
			}
			state, reason = "revoked", "routine_revoked"
		default:
			return ErrInvalid
		}
		if err := updateOne(ctx, c, `UPDATE routines SET state=?,reason=?,goal_id=?,next_ms=?,revision=revision+1 WHERE routine_id=? AND revision=?`, []any{state, reason, nullString(r.GoalID), sql.NullInt64{Int64: r.nextMS, Valid: r.nextMS > 0}, id, revision}); err != nil {
			return err
		}
		out, err = readRoutine(ctx, c, `WHERE r.routine_id=?`, id)
		if err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `INSERT INTO routine_commands(operation_id,routine_id,action,actor,intent_digest,expected_revision,digest,state,revision,goal_id,grant_revision) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, operation, id, action, actor, intent, revision, digest, out.State, out.Revision, nullString(out.GoalID), out.GrantRevision)
		return err
	})
	if err != nil {
		return Routine{}, err
	}
	return out, nil
}

// Activation creates exactly one Goal for the lifetime of a grant. Resume
// never resets its event cursor, active Episode, scheduled slot or budget.
func (s *Store) activateRoutine(ctx context.Context, c *sql.Conn, r *Routine, ms int64, incarnation string, cursor int64) error {
	var g Goal
	var err error
	t := r.Spec.Trigger
	var at int64
	if t.At != "" {
		instant, err := time.Parse(time.RFC3339Nano, t.At)
		if err != nil {
			return ErrInvalid
		}
		at = instant.UnixMilli()
	}
	if r.GoalID == "" {
		if r.State != "approved_disabled" {
			return ErrInvalidTransition
		}
		g, err = insertGoal(ctx, c, r.goalSpec(), ms)
		if err != nil {
			return err
		}
		r.GoalID = g.ID
		if t.IntervalSeconds > 0 {
			r.nextMS = at
			if at == 0 {
				r.nextMS = ms + t.IntervalSeconds*1000
			}
			if r.nextMS >= g.Limits.DeadlineMS {
				return ErrInvalidTransition
			}
		}
		switch t.Kind {
		case "once":
			g.EpisodeID, err = newEpisode(ctx, c, g, "initial")
		case "interval":
			err = updateOne(ctx, c, `UPDATE goal_triggers SET initialized=1 WHERE goal_id=? AND initialized=0`, []any{g.ID})
		case "runtime_event":
			err = s.initWatch(ctx, c, g, incarnation, cursor)
		default:
			return ErrInvalid
		}
		if err != nil {
			return err
		}
	} else {
		g, err = readGoal(ctx, c, r.GoalID)
		if err != nil {
			return err
		}
		if !r.matches(g) || g.State != "paused" || g.Desired != "paused" || g.ActiveAttempt != "" || g.Reason == "card_invalidated" || g.Budget.Exhausted(ms) != "" {
			return ErrInvalidTransition
		}
 		if err:=waitAvailable(ctx,c,g.ID);err!=nil{return err}
		if !g.Enabled {
			if r.State != "disabled" {
				return ErrInvalidTransition
			}
			if err := updateOne(ctx, c, `UPDATE session_goal_policy SET enabled=1,revision=revision+1 WHERE session_id=?`, []any{g.ControlSessionID}); err != nil {
				return err
			}
		}
	}
	state := "waiting_event"
	var due any
	if g.EpisodeID != "" {
		state = "ready"
		due = ms
		if t.Kind == "once" {
			due = max(at, ms)
		}
	}
	return updateOne(ctx, c, `UPDATE goals SET state=?,desired='active',reason='',episode_id=?,due_ms=?,updated_ms=?,revision=revision+1 WHERE goal_id=? AND revision=?`, []any{state, nullString(g.EpisodeID), due, ms, g.ID, g.Revision})
}

func suspendRoutine(ctx context.Context, c *sql.Conn, r Routine, ms int64, disable bool) error {
	g, err := readGoal(ctx, c, r.GoalID)
	if err != nil {
		return err
	}
	state, reason := "paused", "paused"
	if g.ActiveAttempt != "" {
		state, reason = g.State, ""
	} else {
		pending, err := hasPendingDecision(ctx, c, g.ID)
		if err != nil {
			return err
		}
		if g.State == "awaiting_card" || pending || g.Reason == "card_invalidated" {
			reason = "card_invalidated"
		}
	}
	// Withdraw the owner before changing the policy. Otherwise a pending
	// card's policy trigger would see an apparently still-waiting owner.
	if err := updateOne(ctx, c, `UPDATE goals SET state=?,desired='paused',reason=?,due_ms=NULL,updated_ms=?,revision=revision+1 WHERE goal_id=?`, []any{state, reason, ms, g.ID}); err != nil {
		return err
	}
	if disable {
		return updateOne(ctx, c, `UPDATE session_goal_policy SET enabled=0,revision=revision+1 WHERE session_id=?`, []any{g.ControlSessionID})
	}
	return nil
}
