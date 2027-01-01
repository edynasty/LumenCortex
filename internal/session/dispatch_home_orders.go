package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

func insertDispatchOrder(ctx context.Context, c *sql.Conn, o *dispatch.Order, template string) error {
	o.Digest = dispatch.OrderDigest(*o)
	spec, err := json.Marshal(o.Spec)
	if err != nil {
		return err
	}
	_, err = c.ExecContext(ctx, `INSERT INTO bot_work_orders(order_id,revision,bot_id,authority_revision,issuer,goal_id,binding_id,scope_generation,workspace_id,incarnation,routine_id,template_id,episode_id,spec,spec_version,config_digest,digest,envelope_id,work_unit_id,contract_rev) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, o.ID, o.Revision, o.BotID, o.AuthorityRevision, o.Issuer, o.GoalID, o.BindingID, o.ScopeGeneration, o.WorkspaceID, o.Incarnation, nullString(o.RoutineID), nullString(template), nullString(o.EpisodeID), string(spec), o.Version(), o.ConfigDigest, o.Digest, nullString(o.EnvelopeID), o.WorkUnitID, o.ContractRev)
	return err
}

func prepareDispatch(ctx context.Context, c *sql.Conn, cmd dispatch.Command, ms int64) (dispatch.Receipt, error) {
	var empty dispatch.Receipt
	if cmd.Spec.EnvelopeID != "" || (cmd.Spec.SpecVersion == 2) != (cmd.ContractMinor == 21) || dispatch.ValidateSpec(cmd.Spec, ms) != nil || !digestRE.MatchString(cmd.ConfigDigest) {
		return empty, ErrInvalid
	}
	g, err := readGoal(ctx, c, cmd.Spec.GoalID)
	if err != nil {
		return empty, err
	}
	if cmd.Spec.Version() != g.AcceptanceVersion {
		return empty, ErrInvalid
	}
	if cmd.Spec.SpecVersion == 2 {
		cmd.Spec = dispatch.CanonicalSpec(cmd.Spec)
		if err := checkCandidateOrder(ctx, c, cmd.Spec, g); err != nil {
			return empty, err
		}
	} else if cmd.Spec.Delivery {
		return empty, ErrInvalid
	}
	if g.BotID != cmd.BotID || g.AuthorityRevision != cmd.AuthorityRevision || g.Mode != "watch" && g.BindingID != "" && g.BindingID != cmd.Spec.BindingID {
		return empty, ErrBotAuthority
	}
	if !g.Enabled || g.Desired != "active" || g.Reason == "reduce_pending" || g.State != "draft" && g.State != "ready" && g.State != "waiting_event" && g.State != "running" && g.State != "awaiting_card" {
		return empty, ErrInvalidTransition
	}
	if err := requireBotAuthority(ctx, c, g.BotID, g.AuthorityRevision, g.BindingID); err != nil {
		return empty, err
	}
	r, err := admittedRoutine(ctx, c, g, ms)
	if err != nil {
		return empty, err
	}
	o := dispatch.Order{ID: newGoalID("order_"), Spec: cmd.Spec, Revision: 1, State: "prepared", ConfigDigest: cmd.ConfigDigest, AuthorityRevision: g.AuthorityRevision, BotID: g.BotID, RoutineID: r.ID}
	err = c.QueryRowContext(ctx, `SELECT b.workspace_id,b.db_incarnation,b.scope_generation,a.client_id FROM bot_workspace_bindings b JOIN bot_authority a USING(bot_id)
 WHERE b.binding_id=? AND b.bot_id=? AND b.authority_revision=? AND b.state='active'`, o.BindingID, g.BotID, g.AuthorityRevision).Scan(&o.WorkspaceID, &o.Incarnation, &o.ScopeGeneration, &o.Issuer)
	if errors.Is(err, sql.ErrNoRows) {
		return empty, ErrBotAuthority
	}
	if err != nil {
		return empty, err
	}
	if err := insertDispatchOrder(ctx, c, &o, ""); err != nil {
		return empty, err
	}
	return dispatchReceipt(o), nil
}

// Preparing, granting and starting all bind to the same managed head. An
// already-prepared order cannot silently cross a later publication.
func checkCandidateOrder(ctx context.Context, c *sql.Conn, spec dispatch.Spec, g Goal) error {
	if g.Acceptance.Candidate == nil || spec.Delivery != g.Acceptance.Delivery || spec.FinalSHA256 != g.Acceptance.FinalSHA256 {
		return ErrBotConflict
	}
	want := *g.Acceptance.Candidate
	if spec.Delivery {
		if err := c.QueryRowContext(ctx, `SELECT coalesce((SELECT candidate_oid FROM bot_dispatch_merges WHERE goal_id=? AND state='applied' ORDER BY (result_seq IS NOT NULL) DESC,settled_ms DESC,result_seq DESC,rowid DESC LIMIT 1),?)`, g.ID, want.BaseOID).Scan(&want.BaseOID); err != nil {
			return err
		}
	}
	if !spec.Candidate.MatchesGoal(&want) {
		return ErrBotConflict
	}
	return nil
}

// The base is immutable at admission. A sibling may later advance the
// delivery head; only the publisher rebases and verifies the integrated tree.
func checkAdmittedCandidate(spec dispatch.Spec, g Goal) error {
	if g.Acceptance.Candidate == nil || spec.Candidate == nil || spec.Delivery != g.Acceptance.Delivery || spec.FinalSHA256 != g.Acceptance.FinalSHA256 {
		return ErrBotConflict
	}
	want := *g.Acceptance.Candidate
	if spec.Delivery {
		want.BaseOID = spec.Candidate.BaseOID
	}
	if !spec.Candidate.MatchesGoal(&want) {
		return ErrBotConflict
	}
	return nil
}

func checkDispatchOrder(ctx context.Context, c *sql.Conn, o dispatch.Order, g Goal, ms int64) (Routine, error) {
	if g.ID != o.GoalID || o.BotID != g.BotID || o.AuthorityRevision != g.AuthorityRevision || !g.Enabled || g.Desired != "active" || o.EpisodeID != "" && o.EpisodeID != g.EpisodeID || ms >= g.Limits.DeadlineMS || ms >= o.Limits.DeadlineMS || dispatch.OrderDigest(o) != o.Digest {
		return Routine{}, ErrBotAuthority
	}
	if err := requireBotAuthority(ctx, c, g.BotID, g.AuthorityRevision, g.BindingID); err != nil {
		return Routine{}, err
	}
	if err := checkEnvelopeForOrder(ctx, c, o, ms); err != nil {
		return Routine{}, err
	}
	if o.SpecVersion == 2 && g.Acceptance.Delivery {
		var err error
		if o.State == "consumed" {
			err = checkAdmittedCandidate(o.Spec, g)
		} else {
			err = checkCandidateOrder(ctx, c, o.Spec, g)
		}
		if err != nil {
			return Routine{}, err
		}
	}
	r, err := admittedRoutine(ctx, c, g, ms)
	if err != nil {
		return Routine{}, err
	}
	if r.ID != o.RoutineID {
		return Routine{}, ErrBotAuthority
	}
	var valid bool
	err = c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_work_orders o JOIN bot_workspace_bindings b USING(binding_id)
 JOIN bot_authority a ON a.bot_id=b.bot_id LEFT JOIN bot_execution_grants t ON t.order_id=coalesce(o.template_id,o.order_id)
 JOIN bot_work_orders origin ON origin.order_id=coalesce(o.template_id,o.order_id)
 WHERE o.order_id=?1 AND o.goal_id=?2 AND o.binding_id=?3 AND b.state='active' AND a.bot_id=o.bot_id AND b.authority_revision=o.authority_revision
 AND b.workspace_id=o.workspace_id AND b.db_incarnation=o.incarnation AND b.scope_generation=o.scope_generation AND a.client_id=o.issuer
 AND o.spec=origin.spec AND o.config_digest=origin.config_digest AND (t.grant_id IS NULL OR
 (t.grant_id=?4 AND t.revision=1 AND t.client_id=a.client_id AND t.generation=a.generation AND t.digest=origin.digest AND t.state='active' AND t.expires_ms>?5))
 AND NOT EXISTS(SELECT 1 FROM source_fences WHERE scope_kind IN ('session','privacy') AND (scope_ref=?6 OR scope_ref IN (SELECT session_id FROM goal_episodes WHERE episode_id=?7))))`, o.ID, g.ID, o.BindingID, o.GrantID, ms, g.ControlSessionID, g.EpisodeID).Scan(&valid)
	if err != nil {
		return Routine{}, err
	}
	if !valid {
		return Routine{}, ErrBotAuthority
	}
	return r, nil
}

func grantDispatch(ctx context.Context, c *sql.Conn, cmd dispatch.Command, ms int64) (dispatch.Receipt, error) {
	var empty dispatch.Receipt
	o, err := readDispatchOrder(ctx, c, cmd.OrderID)
	if err != nil {
		return empty, err
	}
	if o.EnvelopeID != "" && cmd.Action != "revoke" || (o.SpecVersion == 2) != (cmd.ContractMinor == 21) || o.SpecVersion == 2 && cmd.Digest != o.Digest {
		return empty, ErrBotConflict
	}
	if cmd.Revision != o.Revision || cmd.Digest != "" && cmd.Digest != o.Digest {
		return empty, ErrBotConflict
	}
	if cmd.BotID != o.BotID || cmd.AuthorityRevision != o.AuthorityRevision {
		return empty, ErrBotAuthority
	}
	if cmd.Action == "revoke" {
		if o.GrantID == "" || o.GrantRevision != 1 {
			return empty, ErrInvalidTransition
		}
		if err := updateOne(ctx, c, `UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE grant_id=? AND revision=1 AND state='active'`, []any{o.GrantID}); err != nil {
			return empty, err
		}
		o.State = "revoked"
		if o.SpecVersion == 2 {
			if err := reduceAfterFact(ctx, c, o.GoalID, ms); err != nil {
				return empty, err
			}
		}
		return dispatchReceipt(o), nil
	}
	if cmd.Digest != o.Digest || cmd.ConfigDigest != "" && cmd.ConfigDigest != o.ConfigDigest {
		return empty, ErrBotConflict
	}
	if o.State != "prepared" {
		return empty, ErrInvalidTransition
	}
	g, err := readGoal(ctx, c, o.GoalID)
	if err != nil {
		return empty, err
	}
	if g.Reason == "reduce_pending" || g.State != "draft" && g.State != "ready" && g.State != "waiting_event" && g.State != "running" && g.State != "awaiting_card" {
		return empty, ErrInvalidTransition
	}
	if _, err := checkDispatchOrder(ctx, c, o, g, ms); err != nil {
		return empty, err
	}
	authority, err := botAuthority(ctx, c, g.BotID)
	if err != nil {
		return empty, err
	}
	expiry := min(g.Limits.DeadlineMS, o.Limits.DeadlineMS)
	if !authority.ExpiresAt.IsZero() {
		expiry = min(expiry, authority.ExpiresAt.UnixMilli())
	}
	if expiry <= ms {
		return empty, ErrBotAuthority
	}
	if o.RoutineID != "" {
		var existing bool
		if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_execution_grants a JOIN bot_work_orders o USING(order_id) WHERE o.routine_id=? AND a.state='active' AND a.expires_ms>?)`, o.RoutineID, ms).Scan(&existing); err != nil {
			return empty, err
		}
		if existing {
			return empty, ErrBotConflict
		}
	}
	o.GrantID = newGoalID("grant_")
	o.GrantRevision = 1
	o.State = "authorized"
	if err := updateOne(ctx, c, `INSERT INTO bot_execution_grants(grant_id,order_id,digest,actor,client_id,generation,expires_ms) SELECT ?,?,?,?,client_id,generation,? FROM bot_authority WHERE bot_id=? AND revision=? AND revoked=0`, []any{o.GrantID, o.ID, o.Digest, cmd.Actor, expiry, g.BotID, g.AuthorityRevision}); err != nil {
		return empty, err
	}
	if o.RoutineID != "" {
		o.State = "template"
		if g.EpisodeID != "" {
			if err := materializeDispatchOrder(ctx, c, g.ID, g.EpisodeID); err != nil {
				return empty, err
			}
		}
	}
	return dispatchReceipt(o), nil
}

// An approved Routine alone never authorizes IO. Its separate Owner grant
// can mint one order per assigned episode, never per model attempt or CallID.
func materializeDispatchOrder(ctx context.Context, c *sql.Conn, goalID, episodeID string) error {
	var template string
	err := c.QueryRowContext(ctx, `SELECT o.order_id FROM bot_work_orders o JOIN bot_execution_grants a USING(order_id)
 JOIN routines r ON r.routine_id=o.routine_id WHERE o.goal_id=? AND o.envelope_id IS NULL AND r.state='enabled' AND a.state='active'
 AND a.expires_ms>CAST(unixepoch('subsec')*1000 AS INTEGER) AND NOT EXISTS(SELECT 1 FROM bot_work_orders d WHERE d.template_id=o.order_id AND d.episode_id=?)`, goalID, episodeID).Scan(&template)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	o, err := readDispatchOrder(ctx, c, template)
	if err != nil {
		return err
	}
	if o.State != "template" || dispatch.OrderDigest(o) != o.Digest {
		return ErrBotConflict
	}
	o.ID, o.EpisodeID = newGoalID("order_"), episodeID
	return insertDispatchOrder(ctx, c, &o, template)
}
