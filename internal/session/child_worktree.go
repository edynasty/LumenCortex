package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/edynasty/LumenCortex/config"
)

// ChildWorktreeDrift is a refusal, not a grant. The Host may submit the returned
// digest for this exact subject; a second observation must agree at BeginRun.
type ChildWorktreeDrift struct {
	CurrentDigest  string `json:"currentDigest"`
	MissingWitness bool   `json:"missingWitness,omitempty"`
}

func (*ChildWorktreeDrift) Error() string {
	return "child worktree drifted or has no witness; explicit Host confirmation required"
}

var ErrWorktreeUnverifiable = errors.New("child worktree state cannot be verified")

// currentWorktreeWitness selects the last Core-owned checkout sample of session row s, or an empty one when the row
// has none or its sample belongs to an earlier run or epoch.
const currentWorktreeWitness = `COALESCE(CASE WHEN json_extract(s.metadata_json,'$.subagent.worktreeWitness.runId')=s.current_run_id AND json_extract(s.metadata_json,'$.subagent.worktreeWitness.epoch')=s.run_epoch THEN json_extract(s.metadata_json,'$.subagent.worktreeWitness.digest') END,'')`

// checkChildWorktree compares the last Core-owned sample of the previous epoch.
// A Host token binds those identities as well as the freshly measured bytes;
// even matching checkouts or two epochs of one child cannot share a grant.
func checkChildWorktree(ctx context.Context, q rowQuerier, c ChildRecoveryCommand, measured string) error {
	if !digestRE.MatchString(measured) {
		return ErrWorktreeUnverifiable
	}
	var previous string
	err := q.QueryRowContext(ctx, `SELECT `+currentWorktreeWitness+` FROM sessions s WHERE s.id=? AND s.current_run_id=? AND s.run_epoch=? AND json_extract(s.metadata_json,'$.subagent.parentSessionId')=?`, c.ChildID, c.RunID, c.Epoch, c.ParentID).Scan(&previous)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrRunSuperseded
	}
	if err != nil {
		return err
	}
	if previous == measured && c.ConfirmWorktreeDigest == "" {
		return nil
	}
	bound, err := json.Marshal(struct {
		Parent, Child, Run string
		Epoch              int64
		Digest             string
	}{c.ParentID, c.ChildID, c.RunID, c.Epoch, measured})
	if err != nil {
		return err
	}
	want := config.Digest(bound)
	if c.ConfirmWorktreeDigest == want {
		return nil
	}
	return &ChildWorktreeDrift{CurrentDigest: want, MissingWitness: !digestRE.MatchString(previous)}
}

// CheckChildWorktree is the early, read-only counterpart of the transactional
// check. An unconfirmed checkout is refused before preparation runs any checks.
func (s *Store) CheckChildWorktree(ctx context.Context, c ChildRecoveryCommand, measured string) error {
	return checkChildWorktree(ctx, s.db, c, measured)
}

// RecordInterruptedWorktree updates only the still-owned interrupted epoch. A
// crash before this point leaves its Start sample, never a reopen-time baseline.
func (s *Store) RecordInterruptedWorktree(ctx context.Context, o RunOwner, digest string) error {
	if !digestRE.MatchString(digest) {
		return ErrWorktreeUnverifiable
	}
	res, err := s.db.ExecContext(ctx, `UPDATE sessions SET metadata_json=json_set(metadata_json,'$.subagent.worktreeWitness',json_object('runId',current_run_id,'epoch',run_epoch,'digest',?)) WHERE id=? AND current_run_id=? AND run_epoch=? AND status='interrupted' AND json_extract(contract_json,'$.kind')='execution'`, digest, o.SessionID, o.RunID, o.Epoch)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return ErrRunSuperseded
	}
	return err
}
