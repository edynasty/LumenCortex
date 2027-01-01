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

// A ticket's original execution owner is immutable. Newer Home leases may
// inspect, stop and acknowledge the original execution, never take it over.
const targetTicketSQL = `SELECT home,dispatch_id,owner,fence,until_ms,order_id,digest,harness,state,
 workspace_id,incarnation,coalesce(session_id,''),coalesce(checkout_id,''),coalesce(run_id,''),coalesce(run_epoch,0),
 deadline_ms,request_limit,tool_limit,grant_id,grant_revision,episode_id,contract_rev,executor_unconfirmed,effect_unconfirmed,cognition_mode FROM dispatch_tickets WHERE home=? AND dispatch_id=?`

type targetTicket struct {
	dispatch.Ticket
	grantID, cognition                     string
	grantRevision                          int64
	episodeID                              string
	contractRev                            int64
	executorUnconfirmed, effectUnconfirmed bool
}

func readTargetTicket(ctx context.Context, q rowQuerier, l dispatch.Lease) (targetTicket, error) {
	var t targetTicket
	r := &t.Target
	err := q.QueryRowContext(ctx, targetTicketSQL, l.Home, l.ID).Scan(&t.Home, &t.ID, &t.Owner, &t.Fence, &t.UntilMS, &t.OrderID, &t.Digest, &t.Harness, &t.State,
		&r.WorkspaceID, &r.Incarnation, &r.SessionID, &r.CheckoutID, &r.RunID, &r.Epoch, &t.DeadlineMS, &t.RequestLimit, &t.ToolLimit, &t.grantID, &t.grantRevision, &t.episodeID, &t.contractRev, &t.executorUnconfirmed, &t.effectUnconfirmed, &t.cognition)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return t, err
}

func targetForJob(ctx context.Context, q rowQuerier, j dispatch.Job) (dispatch.Ticket, error) {
	t, err := readTargetTicket(ctx, q, j.Lease)
	if err != nil {
		return dispatch.Ticket{}, err
	}
	o := j.Order
	if t.OrderID != o.ID || t.Digest != o.Digest || t.Harness != o.Harness || t.Target.WorkspaceID != o.WorkspaceID || t.Target.Incarnation != o.Incarnation ||
		t.grantID != o.GrantID || t.grantRevision != o.GrantRevision || t.episodeID != o.EpisodeID || t.contractRev != o.ContractRev || t.cognition != o.Cognition() || (j.Target.RunID != "" && j.Target != t.Target) {
		return dispatch.Ticket{}, ErrBotConflict
	}
	return t.Ticket, nil
}

func (s *Store) DispatchTicket(ctx context.Context, j dispatch.Job) (dispatch.Ticket, error) {
	return targetForJob(ctx, s.db, j)
}

func (s *Store) checkTargetJob(j dispatch.Job) error {
	o := j.Order
	// Cleanup must survive Home privacy erasure of the original objective.
	// Rehash the entire instruction only at the business admission boundary.
	if !idRE.MatchString(j.Home) || !idRE.MatchString(j.ID) || !idRE.MatchString(j.Owner) || j.Fence <= 0 || !idRE.MatchString(o.ID) || o.WorkspaceID == "" || o.Incarnation != s.DBIncarnation() || !digestRE.MatchString(o.Digest) {
		return ErrRunAdmission
	}
	return nil
}

func insertTargetTicket(ctx context.Context, c *sql.Conn, j dispatch.Job, sessionID, checkoutID, state string) error {
	o := j.Order
	var created int64
	var base string
	if o.SpecVersion == 2 {
		created = time.Now().UnixMilli()
		if o.Candidate != nil {
			base = o.Candidate.BaseOID
		}
	}
	var scope any
	if state == "preparing" {
		raw, err := json.Marshal(append([]string{}, o.Paths...))
		if err != nil {
			return err
		}
		scope = string(raw)
	}
	_, err := c.ExecContext(ctx, `INSERT INTO dispatch_tickets(home,dispatch_id,owner,fence,until_ms,order_id,digest,harness,state,
	 workspace_id,incarnation,session_id,checkout_id,deadline_ms,request_limit,tool_limit,grant_id,grant_revision,episode_id,objective_digest,final_digest, spec_version,acceptance_mode,base_oid,created_ms,verify_remaining_ms,contract_rev,write_paths,cognition_mode)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, j.Home, j.ID, j.Owner, j.Fence, j.UntilMS, o.ID, o.Digest, o.Harness, state,
		o.WorkspaceID, o.Incarnation, nullString(sessionID), nullString(checkoutID), j.DeadlineMS, o.Limits.Requests, o.Limits.Tools, o.GrantID, o.GrantRevision, o.EpisodeID, dispatchTextDigest(o.Objective), o.FinalSHA256, o.Version(), o.AcceptanceMode(), base, created, o.Limits.VerifyMS, o.ContractRev, scope, o.Cognition())
	return err
}

func dispatchTextDigest(text string) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(text)))
}

// PrepareDispatchTarget registers both identities before either side effect.
// Only the caller receiving fresh=true may proceed. A duplicate delivery gets
// the original identities, even if it proposed different unused IDs.
func (s *Store) PrepareDispatchTarget(ctx context.Context, j dispatch.Job, sessionID, checkoutID string) (dispatch.Ticket, bool, error) {
	var t dispatch.Ticket
	var fresh bool
	if err := s.checkTargetJob(j); err != nil {
		return t, false, err
	}
	if j.Order.Digest != dispatch.OrderDigest(j.Order) || j.Order.GrantID == "" || j.Order.GrantRevision <= 0 {
		return t, false, ErrRunAdmission
	}
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		var err error
		t, err = targetForJob(ctx, c, j)
		if !errors.Is(err, ErrNotFound) {
			if err == nil && t.State == "cancelled" {
				return ErrFenced
			}
			return err
		}
		ms := time.Now().UnixMilli()
		if !idRE.MatchString(sessionID) || checkoutID == "" || j.State != "admitting" || j.Target.RunID != "" || j.StartedMS <= 0 || j.StartedMS > ms ||
			j.UntilMS <= ms || j.DeadlineMS <= ms || j.DeadlineMS > j.Order.Limits.DeadlineMS || j.Order.Version() == 1 && j.DeadlineMS-j.StartedMS > j.Order.Limits.WallMS ||
			dispatch.ValidateSpec(j.Order.Spec, ms) != nil {
			return ErrRunAdmission
		}
		if err := sessionExists(ctx, c, sessionID); !errors.Is(err, ErrNotFound) {
			if err == nil {
				return ErrExists
			}
			return err
		}
		// A checkout with outstanding cleanup is not a new empty workspace. A
		// new incarnation must never launder a stale execution or effect.
		var held bool
		if err = c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM dispatch_tickets WHERE (incarnation<>? OR checkout_id=?) AND (executor_unconfirmed OR effect_unconfirmed OR state IN ('preparing','running')))`, s.DBIncarnation(), checkoutID).Scan(&held); err != nil {
			return err
		}
		if held {
			return ErrFenced
		}
		if err := checkWriteScope(ctx, c, j.Order.Paths, `SELECT write_paths FROM dispatch_tickets WHERE workspace_id=? AND state IN ('preparing','running')`, j.Order.WorkspaceID); err != nil {
			return err
		}
		if err := insertTargetTicket(ctx, c, j, sessionID, checkoutID, "preparing"); err != nil {
			return err
		}
		t, err = targetForJob(ctx, c, j)
		fresh = true
		return err
	})
	return t, fresh && err == nil, err
}

// CancelDispatchTarget also handles cancel-before-admit. No live authority
// is required for cleanup, but a stale coordinator cannot cancel a newer one.
func (s *Store) CancelDispatchTarget(ctx context.Context, j dispatch.Job) (dispatch.Ticket, error) {
	var t dispatch.Ticket
	if err := s.checkTargetJob(j); err != nil {
		return t, err
	}
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		var err error
		t, err = targetForJob(ctx, c, j)
		if errors.Is(err, ErrNotFound) {
			if j.Target.RunID != "" {
				return ErrBotConflict
			}
			if err := insertTargetTicket(ctx, c, j, "", "", "cancelled"); err != nil {
				return err
			}
			t, err = targetForJob(ctx, c, j)
			return err
		}
		if err != nil {
			return err
		}
		if j.Fence < t.Fence || j.Fence == t.Fence && j.Owner != t.Owner {
			return ErrRunSuperseded
		}
		if t.State == "settled" || t.State == "cancelled" {
			return nil
		}
		t.State = "cancelled"
		return updateOne(ctx, c, `UPDATE dispatch_tickets SET state='cancelled' WHERE home=? AND dispatch_id=? AND state IN ('preparing','running')`, []any{j.Home, j.ID})
	})
	return t, err
}

func (s *Store) RenewDispatchTarget(ctx context.Context, l dispatch.Lease) error {
	return s.writeTx(ctx, func(c *sql.Conn) error {
		ms := time.Now().UnixMilli()
		res, err := c.ExecContext(ctx, `UPDATE dispatch_tickets SET until_ms=?1 WHERE home=?2 AND dispatch_id=?3 AND owner=?4 AND fence=?5
		 AND state IN ('preparing','running') AND until_ms>?6 AND deadline_ms>?6 AND until_ms<=?1`, l.UntilMS, l.Home, l.ID, l.Owner, l.Fence, ms)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return ErrRunSuperseded
		}
		return nil
	})
}

// Match all immutable claims. Lease extensions do not change the original
// execution capability; use only the current database deadline, never a copy.
func matchTargetTicket(ctx context.Context, q rowQuerier, want dispatch.Ticket) (dispatch.Ticket, error) {
	r, err := readTargetTicket(ctx, q, want.Lease)
	if err != nil {
		return dispatch.Ticket{}, err
	}
	want.State, want.UntilMS = r.State, r.UntilMS
	if want != r.Ticket {
		return dispatch.Ticket{}, ErrRunSuperseded
	}
	return r.Ticket, nil
}

func liveTarget(t dispatch.Ticket) bool {
	ms := time.Now().UnixMilli()
	return (t.State == "preparing" || t.State == "running") && ms < t.UntilMS && ms < t.DeadlineMS
}

// DispatchEffect records a one-way boundary, not a retryable operation.
// Local operations may prove completion on return from issuing. A process or
// protocol write may additionally report issued and observed before confirmation.
func (s *Store) DispatchEffect(ctx context.Context, t dispatch.Ticket, effect, stage string) error {
	switch effect {
	case "session", "checkout":
		if t.Target.RunID != "" {
			return ErrRunAdmission
		}
	case "acp_launch", "acp_session", "acp_prompt":
		if t.Harness != dispatch.OMP || t.Target.RunID == "" {
			return ErrRunAdmission
		}
	default:
		return ErrInvalid
	}
	return s.writeTx(ctx, func(c *sql.Conn) error {
		current, err := matchTargetTicket(ctx, c, t)
		if err != nil {
			return err
		}
		if !liveTarget(current) {
			return ErrFenced
		}
		if t.Target.RunID != "" {
			owner := RunOwner{SessionID: t.Target.SessionID, RunID: t.Target.RunID, Epoch: t.Target.Epoch}
			if err := requireOutcomeOwner(ctx, c, owner, "running"); err != nil {
				return err
			}
		}
		var prev string
		err = c.QueryRowContext(ctx, `SELECT stage FROM dispatch_effects WHERE home=? AND dispatch_id=? AND effect=? ORDER BY rowid DESC LIMIT 1`, t.Home, t.ID, effect).Scan(&prev)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		switch {
		case stage == "planned" && prev == "", stage == "prepared" && (prev == "" || prev == "planned"),
			stage == "issuing" && (prev == "planned" || prev == "prepared"), stage == "issued" && prev == "issuing",
			stage == "observed" && prev == "issued", stage == "confirmed" && (prev == "observed" || t.Target.RunID == "" && prev == "issuing"):
		default:
			return ErrInvalidTransition
		}
		_, err = c.ExecContext(ctx, `INSERT INTO dispatch_effects(home,dispatch_id,effect,stage,at_ms) VALUES(?,?,?,?,?)`, t.Home, t.ID, effect, stage, time.Now().UnixMilli())
		return err
	})
}

func bindDispatchTarget(ctx context.Context, c *sql.Conn, t dispatch.Ticket, row Session, input string) error {
	current, err := matchTargetTicket(ctx, c, t)
	if err != nil {
		return err
	}
	if !liveTarget(current) || current.State != "preparing" || t.Target.SessionID != row.ID || t.Harness != row.Executor.Harness || row.RunEpoch != 1 || row.CurrentRunID == "" {
		return ErrRunAdmission
	}
	err = updateOne(ctx, c, `UPDATE dispatch_tickets SET state='running',run_id=?3,run_epoch=?4,worker_started_ms=CASE WHEN spec_version=2 THEN ?6 ELSE 0 END WHERE home=?1 AND dispatch_id=?2 AND state='preparing' AND objective_digest=?5
	 AND (SELECT count(*) FROM dispatch_effects WHERE home=?1 AND dispatch_id=?2 AND effect IN ('session','checkout') AND stage='confirmed')=2`, []any{t.Home, t.ID, row.CurrentRunID, row.RunEpoch, dispatchTextDigest(input), time.Now().UnixMilli()})
	if errors.Is(err, ErrNotFound) {
		return ErrRunAdmission
	}
	return err
}
