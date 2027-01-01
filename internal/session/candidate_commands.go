package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

// This is the immutable response, not a view of today's Goal. It survives
// subsequent edits, cancellation and privacy deletion without retaining text.
type CandidateGoalReceipt struct {
	BotID, GoalID, State string
	Revision             int64
}

func goalCommandIdentity(delivery bool) (string, int) {
	if delivery {
		return "goal.createDelivery", 22
	}
	return "goal.createV2", 21
}

func readGoalCreation(ctx context.Context, q rowQuerier, op, actor, intent string, delivery bool) (CandidateGoalReceipt, error) {
	var raw string
	var same bool
	var r CandidateGoalReceipt
	action, minor := goalCommandIdentity(delivery)
	err := q.QueryRowContext(ctx, `SELECT receipt,actor=?2 AND intent_digest=?3 AND action=?4 AND contract_minor=?5 FROM bot_dispatch_commands WHERE operation_id=?1`, op, actor, intent, action, minor).Scan(&raw, &same)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	if !same || json.Unmarshal([]byte(raw), &r) != nil || r.GoalID == "" || r.Revision <= 0 {
		return CandidateGoalReceipt{}, ErrBotConflict
	}
	return r, nil
}
func (s *Store) GoalCreation(ctx context.Context, op, actor, intent string) (CandidateGoalReceipt, error) {
	return readGoalCreation(ctx, s.db, op, actor, intent, false)
}
func (s *Store) DeliveryGoalCreation(ctx context.Context, op, actor, intent string) (CandidateGoalReceipt, error) {
	return readGoalCreation(ctx, s.db, op, actor, intent, true)
}
func (s *Store) CreateCandidateGoal(ctx context.Context, p GoalSpec, op, actor, intent string) (CandidateGoalReceipt, error) {
	var out CandidateGoalReceipt
	if !idRE.MatchString(op) || !idRE.MatchString(actor) || !botIntentDigest.MatchString(intent) {
		return out, ErrInvalid
	}
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		var err error
		out, err = readGoalCreation(ctx, c, op, actor, intent, p.Acceptance.Delivery)
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		ms := time.Now().UnixMilli()
		if p.Acceptance.Candidate == nil || !p.valid(ms) {
			return ErrInvalid
		}
		g, err := insertGoal(ctx, c, p, ms)
		if err != nil {
			return err
		}
		out = CandidateGoalReceipt{g.BotID, g.ID, g.State, g.Revision}
		raw, err := json.Marshal(out)
		if err != nil {
			return err
		}
		action, minor := goalCommandIdentity(p.Acceptance.Delivery)
		_, err = c.ExecContext(ctx, `INSERT INTO bot_dispatch_commands(operation_id,actor,action,intent_digest,receipt,contract_minor) VALUES(?,?,?,?,?,?)`, op, actor, action, intent, string(raw), minor)
		return err
	})
	return out, err
}
func (s *Store) CandidateOperation(ctx context.Context, op, actor, intent, action string) (dispatch.Receipt, error) {
	if actor == "" || action == "" {
		return dispatch.Receipt{}, ErrInvalid
	}
	return dispatchOperation(ctx, s.db, op, intent, actor, action, 21)
}
