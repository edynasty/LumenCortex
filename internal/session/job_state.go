package session

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Do not log raw corrupt values: the row ID is sufficient for repair. Validate
// in the same statement/transaction as a decision; never scan a different run
// to determine whether this one may finish.
const invalidJobStateSQL = `state NOT IN ('queued','running','completed','failed','timed_out','cancelled','outcome_unknown')`

type invalidJobState struct{ id string }

func (e invalidJobState) Error() string {
	return fmt.Sprintf("storage: job %q has an invalid state", e.id)
}

func checkSessionJobStates(ctx context.Context, q rowQuerier, sessionID string) error {
	var id string
	err := q.QueryRowContext(ctx, `SELECT job_id FROM jobs WHERE session_id = ? AND `+invalidJobStateSQL+` LIMIT 1`, sessionID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return invalidJobState{id}
}
