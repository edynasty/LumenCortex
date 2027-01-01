package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

// A batch identity covers sparse ordinal positions, not just the number of
// remaining staged rows. All members share one writer and one admission time.
type dispatchGroup struct {
	id                           string
	size, slot                   int
	goal                         Goal
	workspace, incarnation, base string
}

func validBatch(slots []dispatch.BatchSlot) bool {
	if len(slots) < 1 || len(slots) > 8 {
		return false
	}
	for i, v := range slots {
		if v.Number < 1 || v.Number > 8 || !idRE.MatchString(v.OrderID) || v.Revision < 1 {
			return false
		}
		for _, u := range slots[:i] {
			if u.OrderID == v.OrderID || u.Number == v.Number {
				return false
			}
		}
	}
	return true
}

func batchReceipt(id, state string, slots []dispatch.BatchSlot) dispatch.BatchResult {
	b := dispatch.BatchResult{ID: id, State: state, Members: make([]dispatch.BatchMember, len(slots))}
	for i, v := range slots {
		b.Members[i] = dispatch.BatchMember{Slot: v.Number, ID: fmt.Sprintf("%s_%d", id, v.Number)}
	}
	return b
}

func batchOperation(ctx context.Context, q rowQuerier, op, actor, intent string) (dispatch.BatchResult, error) {
	var out dispatch.BatchResult
	var raw string
	var same bool
	err := q.QueryRowContext(ctx, `SELECT receipt,actor=? AND intent_digest=? AND action='bot.dispatch.startBatch' AND contract_minor=24 FROM bot_dispatch_commands WHERE operation_id=?`, actor, intent, op).Scan(&raw, &same)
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
func (s *Store) BatchOperation(ctx context.Context, op, actor, intent string) (dispatch.BatchResult, error) {
	return batchOperation(ctx, s.db, op, actor, intent)
}

func (s *Store) StartDispatchBatch(ctx context.Context, cmd dispatch.Command) (dispatch.BatchResult, error) {
	var out dispatch.BatchResult
	if !idRE.MatchString(cmd.OperationID) || !idRE.MatchString(cmd.Actor) || !botIntentDigest.MatchString(cmd.IntentDigest) || cmd.AuthorityRevision < 1 || !idRE.MatchString(cmd.BindingID) || !validBatch(cmd.Slots) {
		return out, ErrInvalid
	}
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		var err error
		out, err = batchOperation(ctx, c, cmd.OperationID, cmd.Actor, cmd.IntentDigest)
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		out, err = startGroup(ctx, c, cmd, GoalAttempt{}, SentinelStage{ID: newGoalID("batch_")}, time.Now().UnixMilli())
		if err != nil {
			return err
		}
		raw, err := json.Marshal(out)
		if err != nil {
			return err
		}
		return updateOne(ctx, c, `INSERT INTO bot_dispatch_commands(operation_id,actor,action,intent_digest,receipt,contract_minor) VALUES(?,?,'bot.dispatch.startBatch',?,?,24)`, []any{cmd.OperationID, cmd.Actor, cmd.IntentDigest, string(raw)})
	})
	if err != nil {
		return dispatch.BatchResult{}, err
	}
	return out, nil
}

func startGroup(ctx context.Context, c *sql.Conn, cmd dispatch.Command, a GoalAttempt, stage SentinelStage, ms int64) (dispatch.BatchResult, error) {
	var empty dispatch.BatchResult
	if !validBatch(cmd.Slots) || !idRE.MatchString(stage.ID) {
		return empty, ErrInvalid
	}
	state := "queued"
	if a.ID != "" {
		state = "staged"
	}
	out := batchReceipt(stage.ID, state, cmd.Slots)
	group := dispatchGroup{id: stage.ID, size: len(cmd.Slots)}
	for i, v := range cmd.Slots {
		group.slot = v.Number
		cmd.OrderID, cmd.Revision, cmd.Digest, cmd.DispatchID = v.OrderID, v.Revision, v.Digest, out.Members[i].ID
		if _, err := startMember(ctx, c, cmd, &a, stage, ms, &group); err != nil {
			return empty, err
		}
	}
	if a.ID == "" {
		if err := waitForDispatch(ctx, c, group.goal, ms); err != nil {
			return empty, err
		}
	}
	return out, nil
}

// Compare path components, not glob syntax or unanchored string prefixes.
// NULL is the unknown pre-upgrade/retracted scope. [] is read-only.
func checkWriteScope(ctx context.Context, c *sql.Conn, paths []string, query string, args ...any) error {
	if len(paths) == 0 {
		return nil
	}
	rows, err := c.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw sql.NullString
		if err = rows.Scan(&raw); err != nil {
			return err
		}
		var other []string
		if !raw.Valid || json.Unmarshal([]byte(raw.String), &other) != nil || other == nil {
			return ErrFenced
		}
		for _, a := range paths {
			for _, b := range other {
				if a == "." || b == "." || b == "" || a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/") {
					return ErrFenced
				}
			}
		}
	}
	return rows.Err()
}

func homeDispatchScope(ctx context.Context, c *sql.Conn, o dispatch.Order, exclude string) error {
	return checkWriteScope(ctx, c, o.Paths, `SELECT CASE WHEN json_type(o.spec,'$.paths')='null' AND json_type(o.spec,'$.objective')='text' THEN '[]' ELSE json_extract(o.spec,'$.paths') END FROM bot_dispatches d JOIN bot_work_orders o USING(order_id)
 WHERE o.workspace_id=? AND d.dispatch_id<>? AND d.state NOT IN ('cancelled','blocked','failed','succeeded')`, o.WorkspaceID, exclude)
}
