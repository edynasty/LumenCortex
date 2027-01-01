package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/edynasty/LumenCortex/internal/bot"
	"github.com/edynasty/LumenCortex/internal/dispatch"
)

// Controls address exactly one Dispatch and (for steering) its admitted
// Run. Lease heartbeat and progress never advance the control revision.
func controlDispatch(ctx context.Context, c *sql.Conn, cmd dispatch.Command, a GoalAttempt, ms int64) (dispatch.Receipt, error) {
	var empty dispatch.Receipt
	j, err := readDispatch(ctx, c, cmd.DispatchID)
	if err != nil {
		return empty, err
	}
	if cmd.BotID != j.Order.BotID || cmd.AuthorityRevision != j.Order.AuthorityRevision || a.ID != "" && (a.GoalID != j.Order.GoalID || a.EpisodeID != j.Order.EpisodeID) {
		return empty, ErrBotAuthority
	}
	if cmd.Revision != j.ControlRevision && !(cmd.Action == "instruction" && cmd.Revision == 0) {
		return empty, ErrBotConflict
	}
	r := jobReceipt(j)
	switch cmd.Action {
	case "cancel":
		if cmd.Reason != "" && checkReason(cmd.Reason) != nil {
			return empty, ErrInvalid
		}
		switch j.State {
		case "staged":
			if err := updateOne(ctx, c, `UPDATE bot_dispatch_reservations SET state='released' WHERE dispatch_id=? AND state='conditional'`, []any{j.ID}); err != nil {
				return empty, err
			}
			r.State = "cancelled"
		case "queued", "admitting", "running", "reconciling":
			r.State = "cancelling"
		default:
			return empty, ErrInvalidTransition
		}
		err = updateOne(ctx, c, `UPDATE bot_dispatches SET state=?,reason=?,control_revision=control_revision+1 WHERE dispatch_id=? AND control_revision=?`, []any{r.State, cmd.Reason, j.ID, cmd.Revision})
	case "resolve":
		// Resolution is an acknowledgement, never evidence, a resumption right,
		// or permission to write off an unconfirmed reservation.
		if cmd.Reason != "abandon" || j.State != "blocked" {
			return empty, ErrInvalidTransition
		}
		// dispatch_transition clears the terminal outbox on revision changes.
		// Preserve an outstanding transport ACK independently of abandonment.
		var ack string
		var retry int64
		err = c.QueryRowContext(ctx, `SELECT ref,retry_ms FROM bot_dispatch_outbox WHERE dispatch_id=? AND kind='ack'`, j.ID).Scan(&ack, &retry)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return empty, err
		}
		err = updateOne(ctx, c, `UPDATE bot_dispatches SET resolution='abandon',reason='owner_abandoned',control_revision=control_revision+1 WHERE dispatch_id=? AND control_revision=? AND resolution=''`, []any{j.ID, cmd.Revision})
		if err == nil && ack != "" {
			_, err = c.ExecContext(ctx, `INSERT INTO bot_dispatch_outbox(dispatch_id,kind,ref,retry_ms) VALUES(?,'ack',?,?)`, j.ID, ack, retry)
		}
	case "instruction", "steer":
		if j.Order.Harness != dispatch.Native || j.State != "running" || j.Target.RunID == "" || j.UntilMS <= ms {
			return empty, ErrInvalidTransition
		}
		if err := dispatchAuthorized(ctx, c, j, ms); err != nil {
			return empty, err
		}
		if cmd.Action == "instruction" {
			if strings.TrimSpace(cmd.Instruction) == "" || len(cmd.Instruction) > 4096 || !bot.SafeText(cmd.Instruction) {
				return empty, ErrInvalid
			}
			r.InstructionID = newGoalID("instruction_")
			r.State = "submitted"
			err = updateOne(ctx, c, `INSERT INTO bot_dispatch_instructions(instruction_id,dispatch_id,target,actor,body,state) SELECT ?,dispatch_id,target,?,?,'submitted' FROM bot_dispatches WHERE dispatch_id=?`, []any{r.InstructionID, cmd.Actor, cmd.Instruction, j.ID})
			return r, err
		}
		if err := updateOne(ctx, c, `UPDATE bot_dispatch_instructions SET state='queued' WHERE instruction_id=? AND dispatch_id=? AND state='submitted' AND target=(SELECT target FROM bot_dispatches WHERE dispatch_id=?)`, []any{cmd.InstructionID, j.ID, j.ID}); err != nil {
			return empty, err
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO bot_dispatch_outbox(dispatch_id,kind,ref) VALUES(?,'steer',?)`, j.ID, cmd.InstructionID); err != nil {
			return empty, err
		}
		r.InstructionID = cmd.InstructionID
		r.State = "queued"
		err = updateOne(ctx, c, `UPDATE bot_dispatches SET control_revision=control_revision+1 WHERE dispatch_id=? AND control_revision=?`, []any{j.ID, cmd.Revision})
	default:
		return empty, ErrInvalid
	}
	if err == nil && (cmd.Action == "cancel" || cmd.Action == "resolve") && j.Order.SpecVersion == 2 {
		err = reduceAfterFact(ctx, c, j.Order.GoalID, ms)
	}
	r.ControlRevision++
	return r, err
}

func (s *Store) DispatchStarted(ctx context.Context, l dispatch.Lease, r dispatch.RunRef) error {
	return s.writeTx(ctx, func(c *sql.Conn) error {
		j, err := dispatchBusiness(ctx, c, l)
		if err != nil {
			return err
		}
		if r.WorkspaceID != j.Order.WorkspaceID || r.Incarnation != j.Order.Incarnation || r.RunID == "" || r.SessionID == "" || r.Epoch <= 0 || r.CheckoutID == "" {
			return ErrBotConflict
		}
		if j.State == "running" && j.Target == r {
			return nil
		}
		if j.State != "admitting" {
			return ErrBotConflict
		}
		raw, err := json.Marshal(r)
		if err != nil {
			return err
		}
		return updateOne(ctx, c, `UPDATE bot_dispatches SET target=?,state='running' WHERE dispatch_id=? AND state='admitting' AND target IS NULL`, []any{string(raw), j.ID})
	})
}

func (s *Store) DispatchInstruction(ctx context.Context, l dispatch.Lease) (id, text string, err error) {
	err = s.writeTx(ctx, func(c *sql.Conn) error {
		j, err := dispatchBusiness(ctx, c, l)
		if err != nil {
			return err
		}
		err = c.QueryRowContext(ctx, `SELECT i.instruction_id,i.body FROM bot_dispatch_outbox x JOIN bot_dispatch_instructions i ON i.instruction_id=x.ref AND i.dispatch_id=x.dispatch_id
 WHERE x.kind='steer' AND x.dispatch_id=? AND i.state='queued' ORDER BY x.seq LIMIT 1`, j.ID).Scan(&id, &text)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return id, text, err
}

func (s *Store) DispatchSteered(ctx context.Context, l dispatch.Lease, id, state string) error {
	switch state {
	case "queued", "applied", "observed", "expired", "rejected":
	default:
		return ErrInvalid
	}
	return s.writeTx(ctx, func(c *sql.Conn) error {
		j, err := dispatchBusiness(ctx, c, l)
		if err != nil {
			return err
		}
		if err := updateOne(ctx, c, `UPDATE bot_dispatch_instructions SET state=? WHERE instruction_id=? AND dispatch_id=? AND (state='queued' OR (state='applied' AND ?='observed'))`, []any{state, id, j.ID, state}); err != nil {
			return err
		}
		if state == "queued" {
			return nil
		}
		if _, err := c.ExecContext(ctx, `DELETE FROM bot_dispatch_outbox WHERE dispatch_id=? AND kind='steer' AND ref=?`, j.ID, id); err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `INSERT INTO bot_dispatch_events(dispatch_id,state,reason,revision) VALUES(?,?,?,?)`, j.ID, j.State, "steer_"+state, j.ControlRevision)
		return err
	})
}
