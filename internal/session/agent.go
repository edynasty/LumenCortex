package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Patch updates the Session columns it names. It never touches metadata_json,
// which changes only through the single-key primitives in metadata.go.
type Patch struct {
	Status     *string
	Provider   *string
	Model      *string
	Final      *string
	ClearFinal bool
	Usage      *json.RawMessage
	Error      *json.RawMessage
	ClearError bool
	// Owner fences the write to one Run: it applies only while that Run is still the session's current run and
	// the session is running. A nil Owner keeps the lifecycle behaviour.
	Owner *RunOwner
	// Abandon closes outstanding probes only if this terminal write commits.
	Abandon *ContextChange
}

// ErrRunSuperseded means the Run that issued a write no longer owns its session.
var ErrRunSuperseded = errors.New("run no longer owns session")

// RunOwner names the Run and the run epoch a write is made for.
type RunOwner struct {
	SessionID string
	RunID     string
	Epoch     int64
}

func (s *Store) NextStep(ctx context.Context, sessionID string) (int64, error) {
	var step int64
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(step), 0) + 1 FROM agent_steps WHERE session_id = ?`, sessionID,
	).Scan(&step)
	return step, err
}

// Update changes only the columns the patch names, in one statement, so it
// cannot overwrite a column another writer changed in the meantime. A completed
// or failed status is a cognition source (migration 0014): its dirty mark is
// written in the same transaction, so neither commits without the other.
func (s *Store) Update(ctx context.Context, sessionID string, patch Patch) error {
	now := time.Now().UTC()
	sets := []string{"updated_at = ?"}
	args := []any{now.Format(time.RFC3339Nano)}
	if patch.Status != nil {
		sets = append(sets, "status = ?")
		args = append(args, *patch.Status)
	}
	if patch.Provider != nil {
		sets = append(sets, "provider = NULLIF(?, '')")
		args = append(args, *patch.Provider)
	}
	if patch.Model != nil {
		sets = append(sets, "model = NULLIF(?, '')")
		args = append(args, *patch.Model)
	}
	if patch.ClearFinal {
		sets = append(sets, "final = NULL")
	} else if patch.Final != nil {
		sets = append(sets, "final = ?")
		args = append(args, *patch.Final)
	}
	if patch.Usage != nil {
		var usage any
		if len(*patch.Usage) > 0 {
			usage = string(*patch.Usage)
		}
		sets = append(sets, "usage_json = ?")
		args = append(args, usage)
	}
	if patch.ClearError {
		sets = append(sets, "error_json = NULL")
	} else if patch.Error != nil {
		var errorJSON any
		if len(*patch.Error) > 0 {
			errorJSON = string(*patch.Error)
		}
		sets = append(sets, "error_json = ?")
		args = append(args, errorJSON)
	}
	args = append(args, sessionID)
	statement := "UPDATE sessions SET " + strings.Join(sets, ", ") + " WHERE id = ?"
	if owner := patch.Owner; owner != nil {
		if owner.SessionID != sessionID || owner.RunID == "" || owner.Epoch <= 0 {
			return ErrRunSuperseded
		}
		statement += " AND run_epoch = ? AND current_run_id = ? AND status = 'running'"
		args = append(args, owner.Epoch, owner.RunID)
	}
	update := func(db execer) error {
		err := updateOne(ctx, db, statement, args)
		if patch.Owner != nil && errors.Is(err, ErrNotFound) {
			return ErrRunSuperseded
		}
		return err
	}
	if c := patch.Abandon; c != nil && (patch.Owner == nil || patch.Status == nil || *patch.Status != "completed" || len(c.Marks) == 0 || c.Marks[0].Kind != "close") {
		return ErrInvalidTransition
	}
	if patch.Status != nil || patch.Final != nil || patch.ClearFinal {
		return s.writeTx(ctx, func(conn *sql.Conn) error {
			if patch.Abandon != nil {
				// Owner is still running. A failed status update or dirty mark
				// rolls the whole abandonment back for interrupted recovery.
				if err := commitRunMarks(ctx, conn, *patch.Owner, *patch.Abandon); err != nil {
					return err
				}
			}
			if err := update(conn); err != nil {
				return err
			}
			return enqueueSourceChange(ctx, conn, sessionID, now)
		})
	}
	return update(s.db)
}

// updateOne runs an UPDATE of one session and reports ErrNotFound when it changed no row.
func updateOne(ctx context.Context, db execer, statement string, args []any) error {
	result, err := db.ExecContext(ctx, statement, args...)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
