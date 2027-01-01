package session

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

// stageWorkspace runs under CommitToolResult's owner, execution and CallID
// checks. No Target connection or Start outbox exists at this point.
func stageWorkspace(ctx context.Context, c *sql.Conn, g Goal, a GoalAttempt, stage SentinelStage, cmd dispatch.Command) error {
	if g.ID == "" || g.ActiveAttempt != a.ID || g.EpisodeID != a.EpisodeID || !idRE.MatchString(stage.ExecutionID) {
		return ErrRunAdmission
	}
	cmd.BotID, cmd.AuthorityRevision = g.BotID, g.AuthorityRevision
	ms := time.Now().UnixMilli()
	switch cmd.Action {
	case "list":
		return nil // read-only result, already charged and fenced to this attempt
	case "derive":
		return stageDerivedOrder(ctx, c, g, a, stage, cmd, ms)
	case "start":
		cmd.DispatchID = stage.ID
		_, err := startDispatch(ctx, c, cmd, a, stage, ms)
		return err
	case "steer", "cancel":
		_, err := controlDispatch(ctx, c, cmd, a, ms)
		return err
	default:
		return ErrInvalid
	}
}

func startDispatch(ctx context.Context, c *sql.Conn, cmd dispatch.Command, a GoalAttempt, stage SentinelStage, ms int64) (dispatch.Receipt, error) {
	var empty dispatch.Receipt
	o, err := readDispatchOrder(ctx, c, cmd.OrderID)
	if err != nil {
		return empty, err
	}
	if o.SpecVersion == 2 {
		derived := o.EnvelopeID != ""
		if cmd.Digest == "" || cmd.Digest != o.Digest || derived && cmd.BindingID != o.BindingID || derived != (a.ID != "") ||
			derived && cmd.ContractMinor != 23 || !derived && (cmd.ContractMinor != 21 || o.Harness == dispatch.OMP) {
			return empty, ErrBotConflict
		}
	} else if cmd.ContractMinor != 0 {
		return empty, ErrBotConflict
	}
	if o.BotID != cmd.BotID || o.AuthorityRevision != cmd.AuthorityRevision || a.ID != "" && a.GoalID != o.GoalID {
		return empty, ErrBotAuthority
	}
	if o.Revision != cmd.Revision || cmd.BindingID != "" && o.BindingID != cmd.BindingID || cmd.Harness != "" && o.Harness != cmd.Harness || cmd.ConfigDigest != "" && cmd.ConfigDigest != o.ConfigDigest || cmd.Digest != "" && cmd.Digest != o.Digest {
		return empty, ErrBotConflict
	}
	g, err := readGoal(ctx, c, o.GoalID)
	if err != nil {
		return empty, err
	}
	if o.State == "template" {
		template := o.ID
		err = scanOrder(c.QueryRowContext(ctx, `SELECT `+orderColumns+orderFrom+`WHERE o.template_id=? AND o.episode_id=?`, template, g.EpisodeID), &o)
		if err != nil {
			return empty, err
		}
	}
	if o.State == "consumed" {
		j, err := scanDispatch(c.QueryRowContext(ctx, dispatchSQL+`WHERE o.order_id=?`, o.ID))
		if err != nil {
			return empty, err
		}
		if a.ID != "" && j.ID != stage.ID {
			return empty, ErrBotConflict
		}
		return jobReceipt(j), nil
	}
	if o.State != "authorized" || o.GrantID == "" {
		return empty, ErrBotAuthority
	}
	r, err := checkDispatchOrder(ctx, c, o, g, ms)
	if err != nil {
		return empty, err
	}
	staged := a.ID != ""
	var callRef string
	if staged {
		if g.ActiveAttempt != a.ID || g.State != "running" || a.EpisodeID != g.EpisodeID || cmd.BindingID != o.BindingID {
			return empty, ErrRunAdmission
		}
		if err := c.QueryRowContext(ctx, `SELECT derived_from FROM derived_origins WHERE kind='execution' AND execution_id=? AND session_id=? AND run_id=? AND tool_name='workspace_dispatch' AND outcome='admitted'`, stage.ExecutionID, a.SessionID, a.RunID).Scan(&callRef); err != nil {
			return empty, err
		}
	} else {
		if g.ActiveAttempt != "" || g.Reason == "reduce_pending" || g.State != "ready" && !(g.State == "draft" && g.Mode == "continuous") || g.DueMS > ms {
			return empty, ErrInvalidTransition
		}
		if pending, err := hasPendingDecision(ctx, c, g.ID); err != nil {
			return empty, err
		} else if pending {
			return empty, ErrInvalidTransition
		}
		if g.State == "draft" && g.EpisodeID == "" {
			g.EpisodeID, err = newEpisode(ctx, c, g, "initial")
			if err != nil {
				return empty, err
			}
		}
	}
	if g.EpisodeID == "" {
		return empty, ErrInvalidTransition
	}
	if o.EpisodeID == "" {
		// Bind the manual order once, before creating its sole execution. The
		// episode is an occurrence identity, not a change to the reviewed Spec.
		if err := updateOne(ctx, c, `UPDATE bot_work_orders SET episode_id=? WHERE order_id=? AND episode_id IS NULL`, []any{g.EpisodeID, o.ID}); err != nil {
			return empty, err
		}
	}
	var busy bool
	if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_dispatches WHERE goal_id=? AND state NOT IN ('cancelled','blocked','failed','succeeded'))`, g.ID).Scan(&busy); err != nil {
		return empty, err
	}
	if busy {
		return empty, ErrBotBusy
	}
	id := cmd.DispatchID
	if id == "" {
		id = newGoalID("dispatch_")
	}
	if !idRE.MatchString(id) {
		return empty, ErrInvalid
	}
	var expiry int64
	if err := c.QueryRowContext(ctx, `SELECT expires_ms FROM bot_execution_grants WHERE grant_id=?`, o.GrantID).Scan(&expiry); err != nil {
		return empty, err
	}
	state, reservation := "queued", "held"
	if staged {
		state, reservation = "staged", "conditional"
		// Surrender unused request/tool slots before the conditional transfer.
		// This same writer fences subsequent admissions on the original lease.
		// Transfer only the wall headroom the new job needs; a late stop
		// outside the narrowed deadline cannot promote the conditional job.
		n, err := campaignUnits(ctx, c, a, false)
		if err != nil {
			return empty, err
		}
		if n.unknown != 0 || n.unknownTools != 0 {
			return empty, ErrGoalBudget
		}
		b, err := AvailableBudget(ctx, c, g, r, ms)
		if err != nil {
			return empty, err
		}
		deadline := a.DeadlineMS - max(0, dispatchUnits(o).ActiveMS-b.Available.ActiveMS)
		if deadline <= ms || deadline <= a.StartedMS {
			return empty, ErrGoalBudget
		}
		if err := updateOne(ctx, c, `UPDATE goal_attempts SET request_limit=?,tool_limit=?,deadline_ms=? WHERE attempt_id=? AND state='running' AND fence=? AND owner=? AND deadline_ms=?`, []any{n.requests, n.tools, deadline, a.ID, a.Fence, a.Owner, a.DeadlineMS}); err != nil {
			return empty, err
		}
	}
	if err := updateOne(ctx, c, `INSERT INTO bot_dispatches(dispatch_id,home,order_id,goal_id,episode_id,attempt_id,execution_id,call_ref,grant_id,state,created_ms,deadline_ms)
 SELECT ?,value,?,?,?,?,?,?,?,?,?,? FROM metadata WHERE key=?`, []any{id, o.ID, g.ID, g.EpisodeID, nullString(a.ID), nullString(stage.ExecutionID), nullString(callRef), o.GrantID, state, ms, expiry, DBIncarnationKey}); err != nil {
		return empty, err
	}
	window, err := dispatchCapacity(ctx, c, g, r, o, ms)
	if err != nil {
		return empty, err
	}
	u := dispatchUnits(o)
	if _, err = c.ExecContext(ctx, `INSERT INTO bot_dispatch_reservations(dispatch_id,state,grant_id,episode_id,window_ms,max_requests,max_tools,max_ms,max_verify_ms,max_ext_dispatches,max_ext_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, id, reservation, nullString(r.GrantID), g.EpisodeID, window, u.Requests, u.Tools, u.ActiveMS, o.Limits.VerifyMS, u.ExtDispatches, u.ExtWallMS); err != nil {
		return empty, err
	}
	if !staged {
		if err := publishDispatch(ctx, c, id, g); err != nil {
			return empty, err
		}
		if err := updateOne(ctx, c, `UPDATE goals SET state='paused',reason='waiting_dispatch',due_ms=NULL,episode_id=?,revision=revision+1,updated_ms=? WHERE goal_id=? AND revision=?`, []any{g.EpisodeID, ms, g.ID, g.Revision}); err != nil {
			return empty, err
		}
	}
	receipt := dispatchReceipt(o)
	receipt.DispatchID = id
	receipt.State = state
	receipt.ControlRevision = 1
	return receipt, nil
}

func publishDispatch(ctx context.Context, c *sql.Conn, id string, g Goal) error {
	if _, err := c.ExecContext(ctx, `INSERT INTO bot_dispatch_waits(dispatch_id,generation,policy_revision,direct_draft,state) VALUES(?,?,?,?,'waiting')`, id, g.Revision+1, g.PolicyRevision, g.State == "draft"); err != nil {
		return err
	}
	_, err := c.ExecContext(ctx, `INSERT INTO bot_dispatch_outbox(dispatch_id,kind) VALUES(?,'start')`, id)
	return err
}

// A positive clean interruption receipt and the exact last completed tool
// pair are required. A stale-run interruption alone is never permission to
// send a command after reopening the Home.
func settleStagedDispatch(ctx context.Context, c *sql.Conn, g Goal, a GoalAttempt, eligible bool, ms int64) (string, error) {
	j, err := scanDispatch(c.QueryRowContext(ctx, dispatchSQL+`WHERE d.attempt_id=? AND d.state='staged'`, a.ID))
	if errors.Is(err, ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var clean bool
	if eligible {
		err = c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_dispatches d JOIN derived_origins x ON x.execution_id=d.execution_id AND x.derived_from=d.call_ref
 JOIN sessions s ON s.id=x.session_id AND s.current_run_id=x.run_id JOIN session_run_outcomes r ON r.session_id=s.id AND r.run_id=s.current_run_id AND r.run_epoch=s.run_epoch
 WHERE d.dispatch_id=?1 AND x.kind='execution' AND x.outcome='completed' AND x.tool_name='workspace_dispatch' AND s.id=?2 AND s.current_run_id=?3 AND s.run_epoch=?4
 AND s.status='interrupted' AND json_extract(s.error_json,'$.kind')='sentinel:dispatch_pending' AND json_extract(r.facts_json,'$.status')='interrupted' AND json_extract(r.facts_json,'$.clean')=1
 AND NOT EXISTS(SELECT 1 FROM derived_origins WHERE session_id=?2 AND run_id=?3 AND kind='execution' AND id>x.id)
 AND NOT EXISTS(SELECT 1 FROM request_envelopes WHERE session_id=?2 AND run_id=?3 AND (created_at>x.updated_at OR state IN ('admitted','unknown'))))`, j.ID, a.SessionID, a.RunID, a.Epoch).Scan(&clean)
		if err != nil {
			return "", err
		}
	}
	reason := "dispatch_handoff_unconfirmed"
	if clean {
		r, err := checkDispatchOrder(ctx, c, j.Order, g, ms)
		if err == nil {
			_, err = dispatchCapacity(ctx, c, g, r, j.Order, ms, j.ID)
		}
		switch {
		case errors.Is(err, ErrGoalBudget):
			reason = "dispatch_budget"
		case errors.Is(err, ErrBotAuthority), errors.Is(err, ErrFenced), errors.Is(err, ErrBotConflict), errors.Is(err, ErrInvalidTransition):
			reason = "dispatch_revoked"
		case err != nil:
			return "", err
		default:
			if err := updateOne(ctx, c, `UPDATE bot_dispatch_reservations SET state='held' WHERE dispatch_id=? AND state='conditional'`, []any{j.ID}); err != nil {
				return "", err
			}
			if err := updateOne(ctx, c, `UPDATE bot_dispatches SET state='queued' WHERE dispatch_id=? AND state='staged'`, []any{j.ID}); err != nil {
				return "", err
			}
			return "waiting_dispatch", publishDispatch(ctx, c, j.ID, g)
		}
	}
	if err := updateOne(ctx, c, `UPDATE bot_dispatch_reservations SET state='released' WHERE dispatch_id=? AND state='conditional'`, []any{j.ID}); err != nil {
		return "", err
	}
	return reason, updateOne(ctx, c, `UPDATE bot_dispatches SET state='blocked',reason=?,control_revision=control_revision+1 WHERE dispatch_id=? AND state='staged'`, []any{reason, j.ID})
}
