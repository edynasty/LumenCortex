package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

const envelopeColumns = `e.envelope_id,e.revision,e.bot_id,e.authority_revision,e.goal_id,e.binding_id,e.scope_generation,e.workspace_id,e.incarnation,e.target_ref,e.spec,e.digest,e.actor,e.client_id,e.generation,e.expires_ms,e.state,e.reason`

// An unexpired row alone is never authority. Match the current principal,
// binding incarnation, policy and private source as one SQLite snapshot.
const currentEnvelopeFrom = ` FROM bot_delegation_envelopes e
 JOIN bot_authority a ON a.bot_id=e.bot_id AND a.revision=e.authority_revision AND a.client_id=e.client_id AND a.generation=e.generation AND a.revoked=0 AND (a.expires_at IS NULL OR unixepoch(a.expires_at,'subsec')*1000>?1)
 JOIN bot_workspace_bindings b ON b.bot_id=e.bot_id AND b.binding_id=e.binding_id AND b.state='active' AND b.scope_generation=e.scope_generation AND b.workspace_id=e.workspace_id AND b.db_incarnation=e.incarnation AND b.authority_revision=e.authority_revision
 JOIN goals g ON g.goal_id=e.goal_id AND g.authority_revision=e.authority_revision AND g.bot_id=e.bot_id
 JOIN campaign_budgets cb ON cb.goal_id=g.goal_id
 JOIN session_goal_policy p ON p.session_id=g.control_session_id AND p.enabled=1
 WHERE e.state='active' AND e.expires_ms>?1 AND cb.deadline_ms>?1
 AND NOT EXISTS(SELECT 1 FROM source_fences f WHERE f.scope_kind IN ('session','privacy') AND
 (f.scope_ref=g.control_session_id OR f.scope_ref IN (SELECT session_id FROM goal_episodes WHERE goal_id=g.goal_id)))`

const liveEnvelopeFrom = currentEnvelopeFrom + ` AND g.desired='active'`

func scanEnvelope(row dispatchScanner) (dispatch.Envelope, error) {
	var e dispatch.Envelope
	var goal, binding, target, body string
	var expiry int64
	err := row.Scan(&e.ID, &e.Revision, &e.BotID, &e.AuthorityRevision, &goal, &binding, &e.ScopeGeneration, &e.WorkspaceID, &e.Incarnation, &target, &body, &e.Digest, &e.Actor, &e.ClientID, &e.Generation, &expiry, &e.State, &e.Reason)
	if errors.Is(err, sql.ErrNoRows) {
		return e, ErrNotFound
	}
	if err != nil {
		return e, err
	}
	if body == "{}" {
		return dispatch.Envelope{}, ErrFenced
	}
	if err = json.Unmarshal([]byte(body), &e.EnvelopeSpec); err != nil {
		return dispatch.Envelope{}, err
	}
	if e.GoalID != goal || e.BindingID != binding || e.TargetRef != target || e.ExpiresMS != expiry || e.Digest != e.ApprovalDigest() {
		return dispatch.Envelope{}, ErrBotConflict
	}
	return e, nil
}
func readEnvelope(ctx context.Context, q rowQuerier, id string) (dispatch.Envelope, error) {
	return scanEnvelope(q.QueryRowContext(ctx, `SELECT `+envelopeColumns+` FROM bot_delegation_envelopes e WHERE e.envelope_id=?`, id))
}
func (s *Store) Envelope(ctx context.Context, id string) (dispatch.Envelope, error) {
	return readEnvelope(ctx, s.db, id)
}
func activeEnvelope(ctx context.Context, q rowQuerier, goalID string, ms int64) (dispatch.Envelope, error) {
	return scanEnvelope(q.QueryRowContext(ctx, `SELECT `+envelopeColumns+liveEnvelopeFrom+` AND e.goal_id=?2`, ms, goalID))
}
func (s *Store) ActiveEnvelope(ctx context.Context, goalID string) (dispatch.Envelope, error) {
	return activeEnvelope(ctx, s.db, goalID, time.Now().UnixMilli())
}
func (s *Store) EnvelopePage(ctx context.Context, botID, goalID, cursor string, limit int) ([]dispatch.Envelope, error) {
	if limit < 1 || limit > 51 {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+envelopeColumns+` FROM bot_delegation_envelopes e WHERE e.bot_id=?1 AND (?2='' OR e.goal_id=?2) AND e.envelope_id>?3 AND e.spec<>'{}' ORDER BY e.envelope_id LIMIT ?4`, botID, goalID, cursor, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var page []dispatch.Envelope
	now := time.Now().UnixMilli()
	for rows.Next() {
		e, err := scanEnvelope(rows)
		if err != nil {
			return nil, err
		}
		if (e.State == "active" || e.State == "draft") && e.ExpiresMS <= now {
			e.State = "expired"
		}
		page = append(page, e)
	}
	return page, rows.Err()
}

func envelopeOperation(ctx context.Context, q rowQuerier, op, actor, intent, action string) (dispatch.EnvelopeReceipt, error) {
	var r dispatch.EnvelopeReceipt
	var body string
	var match bool
	err := q.QueryRowContext(ctx, `SELECT receipt,actor=? AND intent_digest=? AND action=? AND contract_minor=23 FROM bot_dispatch_commands WHERE operation_id=?`, actor, intent, "bot.delegation."+action, op).Scan(&body, &match)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	if !match || json.Unmarshal([]byte(body), &r) != nil || r.ID == "" {
		return r, ErrBotConflict
	}
	return r, nil
}
func (s *Store) EnvelopeOperation(ctx context.Context, op, actor, intent, action string) (dispatch.EnvelopeReceipt, error) {
	return envelopeOperation(ctx, s.db, op, actor, intent, action)
}

func envelopeOwner(ctx context.Context, c *sql.Conn, e *dispatch.Envelope, ms int64) error {
	g, err := readGoal(ctx, c, e.GoalID)
	if err != nil {
		return err
	}
	if g.Desired != "active" {
		return ErrBotAuthority
	}
	return checkEnvelopeOwner(ctx, c, g, e, ms)
}

func checkEnvelopeOwner(ctx context.Context, c *sql.Conn, g Goal, e *dispatch.Envelope, ms int64) error {
	if g.AuthorityRevision != e.AuthorityRevision || g.BotID != e.BotID || g.AcceptanceVersion != 2 || !g.Enabled || g.Reason == "session_fenced" || g.State == "completed" || g.State == "failed" || g.State == "blocked" || g.BindingID != "" && g.BindingID != e.BindingID || e.ExpiresMS > g.Limits.DeadlineMS || !e.EnvelopeSpec.Valid(ms) {
		return ErrBotAuthority
	}
	if _, err := admittedRoutine(ctx, c, g, ms); err != nil {
		return err
	}
	if err := requireBotAuthority(ctx, c, g.BotID, g.AuthorityRevision, e.BindingID); err != nil {
		return err
	}
	if err := checkCandidateOrder(ctx, c, dispatch.Spec{Candidate: e.Candidate, Delivery: e.Delivery, FinalSHA256: e.FinalSHA256}, g); err != nil {
		return err
	}
	var workspace, incarnation, client, generation string
	var scope int64
	err := c.QueryRowContext(ctx, `SELECT b.workspace_id,b.db_incarnation,b.scope_generation,a.client_id,a.generation FROM bot_workspace_bindings b JOIN bot_authority a USING(bot_id)
 WHERE b.binding_id=? AND b.bot_id=? AND b.authority_revision=? AND b.state='active' AND a.revoked=0
 AND NOT EXISTS(SELECT 1 FROM source_fences WHERE scope_kind IN ('session','privacy') AND (scope_ref=? OR scope_ref IN (SELECT session_id FROM goal_episodes WHERE goal_id=?)))`, e.BindingID, e.BotID, e.AuthorityRevision, g.ControlSessionID, g.ID).Scan(&workspace, &incarnation, &scope, &client, &generation)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrBotAuthority
	}
	if err != nil {
		return err
	}
	if client != e.Actor || e.WorkspaceID != "" && (e.WorkspaceID != workspace || e.Incarnation != incarnation || e.ScopeGeneration != scope) || e.ClientID != "" && (e.ClientID != client || e.Generation != generation) {
		return ErrBotAuthority
	}
	e.WorkspaceID, e.Incarnation, e.ScopeGeneration, e.ClientID, e.Generation = workspace, incarnation, scope, client, generation
	return nil
}

func commitEnvelope(ctx context.Context, c *sql.Conn, cmd dispatch.EnvelopeCommand, ms int64) (dispatch.Envelope, error) {
	if cmd.Action == "prepare" {
		e := dispatch.Envelope{EnvelopeSpec: cmd.Spec.Canonical(), BotID: cmd.BotID, AuthorityRevision: cmd.AuthorityRevision, Actor: cmd.Actor, ID: newGoalID("env_"), State: "draft", Revision: 1, WorkspaceID: cmd.WorkspaceID, Incarnation: cmd.Incarnation, ScopeGeneration: cmd.ScopeGeneration}
		if err := envelopeOwner(ctx, c, &e, ms); err != nil {
			return e, err
		}
		e.Digest = e.ApprovalDigest()
		body, err := json.Marshal(e.EnvelopeSpec)
		if err != nil {
			return e, err
		}
		err = updateOne(ctx, c, `INSERT INTO bot_delegation_envelopes(envelope_id,bot_id,authority_revision,goal_id,binding_id,scope_generation,workspace_id,incarnation,target_ref,spec,digest,actor,client_id,generation,expires_ms,state,created_ms)
 SELECT ?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,'draft',? FROM goals WHERE goal_id=? AND revision=?`, []any{e.ID, e.BotID, e.AuthorityRevision, e.GoalID, e.BindingID, e.ScopeGeneration, e.WorkspaceID, e.Incarnation, e.TargetRef, string(body), e.Digest, e.Actor, e.ClientID, e.Generation, e.ExpiresMS, ms, e.GoalID, cmd.GoalRevision})
		return e, err
	}
	e, err := readEnvelope(ctx, c, cmd.ID)
	if err != nil {
		return e, err
	}
	if e.Digest != cmd.Digest || e.Revision != cmd.Revision || e.BotID != cmd.BotID || e.ClientID != cmd.Actor || e.AuthorityRevision != cmd.AuthorityRevision {
		return e, ErrBotConflict
	}
	switch cmd.Action {
	case "authorize":
		if e.State != "draft" {
			return e, ErrInvalidTransition
		}
		if err = envelopeOwner(ctx, c, &e, ms); err != nil {
			return e, err
		}
		// Invalidate the old decision first, inside the activation transaction.
		// A failed CAS rolls back both revocation and its cancellation outbox.
		if _, err = c.ExecContext(ctx, `UPDATE bot_delegation_envelopes SET state=CASE WHEN expires_ms<=? THEN 'expired' ELSE 'revoked' END,reason='rotated',revision=revision+1 WHERE goal_id=? AND state='active'`, ms, e.GoalID); err != nil {
			return e, err
		}
		e.State = "active"
	case "revoke":
		if e.State != "draft" && e.State != "active" {
			return e, ErrInvalidTransition
		}
		e.State, e.Reason = "revoked", "owner_request"
	default:
		return e, ErrInvalid
	}
	if err = updateOne(ctx, c, `UPDATE bot_delegation_envelopes SET state=?,reason=?,revision=revision+1 WHERE envelope_id=? AND revision=? AND digest=?`, []any{e.State, e.Reason, e.ID, cmd.Revision, cmd.Digest}); err != nil {
		return e, err
	}
	e.Revision++
	return e, reduceAfterFact(ctx, c, e.GoalID, ms)
}

func (s *Store) EnvelopeCommand(ctx context.Context, cmd dispatch.EnvelopeCommand) (dispatch.EnvelopeReceipt, error) {
	var r dispatch.EnvelopeReceipt
	if !idRE.MatchString(cmd.OperationID) || !idRE.MatchString(cmd.Actor) || !botIntentDigest.MatchString(cmd.IntentDigest) || cmd.AuthorityRevision < 1 {
		return r, ErrInvalid
	}
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		var err error
		r, err = envelopeOperation(ctx, c, cmd.OperationID, cmd.Actor, cmd.IntentDigest, cmd.Action)
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		if err = requireBotAuthority(ctx, c, cmd.BotID, cmd.AuthorityRevision, ""); err != nil {
			return err
		}
		e, err := commitEnvelope(ctx, c, cmd, time.Now().UnixMilli())
		if err != nil {
			return err
		}
		r = dispatch.EnvelopeReceipt{ID: e.ID, GoalID: e.GoalID, Digest: e.Digest, State: e.State, Revision: e.Revision, ExpiresMS: e.ExpiresMS}
		body, err := json.Marshal(r)
		if err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `INSERT INTO bot_dispatch_commands(operation_id,actor,action,intent_digest,receipt,contract_minor)VALUES(?,?,?,?,?,23)`, cmd.OperationID, cmd.Actor, "bot.delegation."+cmd.Action, cmd.IntentDigest, string(body))
		return err
	})
	if err != nil {
		return dispatch.EnvelopeReceipt{}, err
	}
	return r, nil
}
