package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

// The grant authorizes the exact immutable order, or its Routine template.
// A template itself is never executable. A spent order keeps its identity
// even after its grant is revoked or its private content is erased.
const orderColumns = `o.order_id,o.revision,o.bot_id,o.authority_revision,o.issuer,o.workspace_id,o.incarnation,o.scope_generation,
 coalesce(o.episode_id,''),coalesce(o.routine_id,''),o.config_digest,o.digest,o.spec_version,o.spec,coalesce(o.envelope_id,''),o.work_unit_id,o.contract_rev,coalesce(a.grant_id,''),coalesce(a.revision,0),
 CASE WHEN a.state='revoked' OR a.expires_ms<=CAST(unixepoch('subsec')*1000 AS INTEGER) THEN 'revoked'
 WHEN a.grant_id IS NULL THEN 'prepared' WHEN o.routine_id IS NOT NULL AND o.template_id IS NULL AND o.envelope_id IS NULL THEN 'template'
 WHEN d.dispatch_id IS NOT NULL THEN 'consumed' ELSE 'authorized' END`
const orderFrom = ` FROM bot_work_orders o LEFT JOIN bot_execution_grants a ON a.order_id=coalesce(o.template_id,o.order_id)
 LEFT JOIN bot_dispatches d ON d.order_id=o.order_id `

type dispatchScanner interface{ Scan(...any) error }

func scanOrder(row dispatchScanner, o *dispatch.Order, extra ...any) error {
	var body string
	var version int
	var envelope, unit string
	var revision int64
	cols := []any{&o.ID, &o.Revision, &o.BotID, &o.AuthorityRevision, &o.Issuer, &o.WorkspaceID, &o.Incarnation, &o.ScopeGeneration, &o.EpisodeID, &o.RoutineID, &o.ConfigDigest, &o.Digest, &version, &body, &envelope, &unit, &revision, &o.GrantID, &o.GrantRevision, &o.State}
	err := row.Scan(append(cols, extra...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(body), &o.Spec); err != nil {
		return err
	}
	if version == 2 && o.Objective == "" {
		o.SpecVersion = 2
		o.EnvelopeID, o.WorkUnitID, o.ContractRev = envelope, unit, revision
	} else if o.EnvelopeID != envelope || o.WorkUnitID != unit || o.ContractRev != revision {
		return ErrBotConflict
	}
	if version != o.Version() || version == 1 && o.SpecVersion != 0 {
		return ErrInvalid
	}
	return nil
}

func readDispatchOrder(ctx context.Context, q rowQuerier, id string) (dispatch.Order, error) {
	var o dispatch.Order
	err := scanOrder(q.QueryRowContext(ctx, `SELECT `+orderColumns+orderFrom+`WHERE o.order_id=?`, id), &o)
	return o, err
}
func (s *Store) DispatchOrder(ctx context.Context, id string) (dispatch.Order, error) {
	return readDispatchOrder(ctx, s.db, id)
}

// CachedBaselineAcceptance reuses only a known, digest-bound observation
// within the same Goal and binding incarnation. The prepared order itself is
// the cache: there is no independent lifetime or copy surviving privacy erasure.
func (s *Store) CachedBaselineAcceptance(ctx context.Context, cmd dispatch.Command, b BotBinding) (*dispatch.BaselineAcceptance, error) {
	key := cmd.Spec.Candidate.BaselineKey()
	if key == nil {
		return nil, nil
	}
	var o dispatch.Order
	err := scanOrder(s.db.QueryRowContext(ctx, `SELECT `+orderColumns+orderFrom+`
 WHERE o.goal_id=? AND o.spec_version=2 AND o.binding_id=? AND o.bot_id=? AND o.authority_revision=? AND o.issuer=?
 AND o.workspace_id=? AND o.incarnation=? AND o.scope_generation=? AND o.config_digest=?
 AND json_extract(o.spec,'$.baselineAcceptance.baseOid')=? AND json_extract(o.spec,'$.baselineAcceptance.checkSetDigest')=?
 AND json_extract(o.spec,'$.baselineAcceptance.approvalEpoch')=? AND json_extract(o.spec,'$.baselineAcceptance.status') IN ('green','not_green')
 ORDER BY o.rowid DESC LIMIT 1`, cmd.Spec.GoalID, b.ID, cmd.BotID, cmd.AuthorityRevision, cmd.Actor,
		b.WorkspaceID, b.DBIncarnation, b.ScopeGeneration, cmd.ConfigDigest, key.BaseOID, key.CheckSetDigest, key.ApprovalEpoch), &o)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if o.State == "revoked" || o.Digest != dispatch.OrderDigest(o) {
		return nil, nil
	}
	return o.BaselineReview(), nil
}

func (s *Store) DispatchOrders(ctx context.Context, goalID string) ([]dispatch.Order, error) {
	// Global inspection includes templates and history. A Goal sees only its
	// current occurrence, not the grants of previous or future occurrences.
	rows, err := s.db.QueryContext(ctx, `SELECT `+orderColumns+orderFrom+`JOIN goals g ON g.goal_id=o.goal_id
 WHERE ?1='' OR (o.goal_id=?1 AND (o.routine_id IS NULL OR o.template_id IS NOT NULL OR o.envelope_id IS NOT NULL)
 AND (o.episode_id IS NULL OR o.episode_id=g.episode_id)) ORDER BY o.order_id`, goalID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []dispatch.Order
	for rows.Next() {
		var o dispatch.Order
		if err := scanOrder(rows, &o); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

const dispatchSQL = `SELECT ` + orderColumns + `,d.home,d.dispatch_id,d.owner,d.fence,d.lease_ms,d.state,d.reason,coalesce(d.attempt_id,''),d.control_revision,d.started_ms,d.deadline_ms,d.target,d.evidence,
 coalesce((SELECT i.instruction_id FROM bot_dispatch_instructions i WHERE i.dispatch_id=d.dispatch_id ORDER BY rowid DESC LIMIT 1),'')` + orderFrom

func scanDispatch(row dispatchScanner) (dispatch.Job, error) {
	var j dispatch.Job
	var target, evidence sql.NullString
	err := scanOrder(row, &j.Order, &j.Home, &j.ID, &j.Owner, &j.Fence, &j.UntilMS, &j.State, &j.Reason, &j.AttemptID, &j.ControlRevision, &j.StartedMS, &j.DeadlineMS, &target, &evidence, &j.InstructionID)
	if err != nil {
		return dispatch.Job{}, err
	}
	// Execution identity always names the original grant version, even while
	// the current grant is revoked and the only remaining right is cleanup.
	j.Order.GrantRevision = 1
	if target.Valid {
		if err := json.Unmarshal([]byte(target.String), &j.Target); err != nil {
			return dispatch.Job{}, err
		}
	}
	if evidence.Valid {
		if err := json.Unmarshal([]byte(evidence.String), &j.Evidence); err != nil {
			return dispatch.Job{}, err
		}
	}
	return j, nil
}
func readDispatch(ctx context.Context, q rowQuerier, id string) (dispatch.Job, error) {
	return scanDispatch(q.QueryRowContext(ctx, dispatchSQL+`WHERE d.dispatch_id=?`, id))
}
func (s *Store) Dispatch(ctx context.Context, id string) (dispatch.Job, error) {
	return readDispatch(ctx, s.db, id)
}
func (s *Store) DispatchList(ctx context.Context, cursor string, limit int) ([]dispatch.Job, error) {
	if limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, dispatchSQL+`WHERE d.dispatch_id>? ORDER BY d.dispatch_id LIMIT ?`, cursor, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []dispatch.Job
	for rows.Next() {
		j, err := scanDispatch(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}
func (s *Store) DispatchHistory(ctx context.Context, id string) ([]dispatch.Event, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT state,reason,at_ms,revision FROM bot_dispatch_events WHERE dispatch_id=? ORDER BY seq`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []dispatch.Event
	for rows.Next() {
		var e dispatch.Event
		if err := rows.Scan(&e.State, &e.Reason, &e.AtMS, &e.Revision); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, ErrNotFound
	}
	return out, nil
}

func dispatchReceipt(o dispatch.Order) dispatch.Receipt {
	r := dispatch.Receipt{OrderID: o.ID, Revision: o.Revision, Digest: o.Digest, Harness: o.Harness, State: o.State,
		NoBusinessAcceptanceCriterion: o.NoBusinessAcceptanceCriterion()}
	if b := o.BaselineReview(); b != nil {
		r.BaselineStatus = b.Status
	}
	return r
}
func jobReceipt(j dispatch.Job) dispatch.Receipt {
	r := dispatchReceipt(j.Order)
	r.DispatchID, r.ControlRevision, r.State = j.ID, j.ControlRevision, j.State
	return r
}

func dispatchOperation(ctx context.Context, q rowQuerier, op, intent, actor, action string, minor int) (dispatch.Receipt, error) {
	var out dispatch.Receipt
	var raw string
	var same bool
	err := q.QueryRowContext(ctx, `SELECT receipt,contract_minor=?5 AND intent_digest=?1 AND (?2='' OR actor=?2) AND (?3='' OR action=?3) FROM bot_dispatch_commands WHERE operation_id=?4`, intent, actor, action, op, minor).Scan(&raw, &same)
	if errors.Is(err, sql.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if !same {
		return out, ErrBotConflict
	}
	err = json.Unmarshal([]byte(raw), &out)
	return out, err
}
func (s *Store) DispatchByOperation(ctx context.Context, op, digest string) (dispatch.Receipt, error) {
	return dispatchOperation(ctx, s.db, op, digest, "", "", 0)
}

// DispatchCommand is the Home's durable business commit; a lost outer daemon
// receipt can be rebuilt without re-running validation, admission or IO.
func (s *Store) DispatchCommand(ctx context.Context, cmd dispatch.Command) (dispatch.Receipt, error) {
	var out dispatch.Receipt
	if cmd.ContractMinor != 0 && cmd.ContractMinor != 21 {
		return out, ErrInvalid
	}
	if !idRE.MatchString(cmd.OperationID) || !idRE.MatchString(cmd.Actor) || !botIntentDigest.MatchString(cmd.IntentDigest) || cmd.AuthorityRevision <= 0 {
		return out, ErrInvalid
	}
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		var err error
		out, err = dispatchOperation(ctx, c, cmd.OperationID, cmd.IntentDigest, cmd.Actor, cmd.Action, cmd.ContractMinor)
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		ms := time.Now().UnixMilli()
		if err := requireBotAuthority(ctx, c, cmd.BotID, cmd.AuthorityRevision, ""); err != nil {
			return err
		}
		switch cmd.Action {
		case "prepareOrder":
			out, err = prepareDispatch(ctx, c, cmd, ms)
		case "authorize", "revoke":
			out, err = grantDispatch(ctx, c, cmd, ms)
		case "start":
			out, err = startDispatch(ctx, c, cmd, GoalAttempt{}, SentinelStage{}, ms)
		case "instruction", "steer", "cancel", "resolve":
			out, err = controlDispatch(ctx, c, cmd, GoalAttempt{}, ms)
		default:
			return ErrInvalid
		}
		if err != nil {
			return err
		}
		raw, err := json.Marshal(out)
		if err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `INSERT INTO bot_dispatch_commands(operation_id,actor,action,intent_digest,receipt,contract_minor) VALUES(?,?,?,?,?,?)`, cmd.OperationID, cmd.Actor, cmd.Action, cmd.IntentDigest, string(raw), cmd.ContractMinor)
		return err
	})
	if err != nil {
		return dispatch.Receipt{}, err
	}
	return out, nil
}
