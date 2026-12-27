package session

import (
	"context"
	"database/sql"
	"fmt"
)

// A probe's marks, result and settlement commit together. An interrupted probe
// stays outcome_unknown in the ledger but has no effect to inspect or review.
const recoveryEffectSourceSQL = `d.kind = 'execution' AND d.tool_name IS NOT 'probe'`
const unknownRecoveryEffectSQL = recoveryEffectSourceSQL + ` AND d.outcome = 'outcome_unknown'`

// ChildEffectQuery pins a page of one native child's unknown tool effects to the child's current Run.
type ChildEffectQuery struct {
	RunID    string `json:"runId"`
	RunEpoch int64  `json:"runEpoch"`
	After    int64  `json:"after,omitempty"`
	Limit    int    `json:"limit,omitempty"`
}

// UnknownChildEffect is one unknown tool effect: observable identifiers and a digest, never its arguments or state.
type UnknownChildEffect struct {
	ExecutionID string `json:"executionId"`
	RunID       string `json:"runId,omitempty"`
	Tool        string `json:"tool"`
	ArgsDigest  string `json:"argsDigest"`
	HasPreState bool   `json:"hasPreState"`
}

// ChildEffectPage is a bounded page. Next is the cursor of the last returned effect when more follow, otherwise zero.
type ChildEffectPage struct {
	Effects []UnknownChildEffect `json:"effects"`
	Next    int64                `json:"next,omitempty"`
}

const (
	defaultChildEffectLimit = 32
	maxChildEffectLimit     = 100
)

// ListNativeChildUnknownEffects reads one bounded page of a native child's unknown tool effects. It is a view: it changes
// nothing, reconciles nothing and authorizes no effect. A new job or fence after this read invalidates later pages.
func (s *Store) ListNativeChildUnknownEffects(ctx context.Context, parentID, id string, query ChildEffectQuery) (ChildEffectPage, error) {
	if err := checkID("run id", query.RunID); err != nil {
		return ChildEffectPage{}, err
	}
	if query.RunEpoch <= 0 || query.After < 0 || query.Limit < 0 || query.Limit > maxChildEffectLimit {
		return ChildEffectPage{}, fmt.Errorf("%w: invalid effect page query", ErrInvalid)
	}
	limit := query.Limit
	if limit == 0 {
		limit = defaultChildEffectLimit
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ChildEffectPage{}, err
	}
	defer tx.Rollback()
	state, err := nativeChildState(ctx, tx, parentID, id)
	if err != nil {
		return ChildEffectPage{}, err
	}
	if state.RunID != query.RunID || state.RunEpoch != query.RunEpoch {
		return ChildEffectPage{}, ErrRunSuperseded
	}
	if state.Status != "interrupted" {
		return ChildEffectPage{}, fmt.Errorf("%w: native child is not interrupted", ErrInvalidTransition)
	}
	unsettled, err := hasUnsettledChildJobs(ctx, tx, id)
	if err != nil {
		return ChildEffectPage{}, err
	}
	if unsettled {
		return ChildEffectPage{}, fmt.Errorf("%w: native child has unsettled jobs", ErrInvalidTransition)
	}
	var unreconciled bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM derived_origins WHERE session_id = ? AND kind = 'execution' AND outcome = 'admitted')
		OR EXISTS(SELECT 1 FROM request_envelopes WHERE session_id = ? AND state = 'admitted')`, id, id).Scan(&unreconciled); err != nil {
		return ChildEffectPage{}, err
	}
	if unreconciled {
		return ChildEffectPage{}, fmt.Errorf("%w: reconciliation required", ErrInvalidTransition)
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, execution_id, COALESCE(run_id, ''), tool_name, args_digest,
		(pre_ref IS NOT NULL AND pre_ref <> '' AND pre_unavailable = 0)
		FROM derived_origins d WHERE session_id = ? AND `+unknownRecoveryEffectSQL+` AND id > ?
		ORDER BY id LIMIT ?`, id, query.After, limit+1)
	if err != nil {
		return ChildEffectPage{}, err
	}
	defer rows.Close()
	page := ChildEffectPage{Effects: make([]UnknownChildEffect, 0, limit)}
	var last int64
	for rows.Next() {
		var cursor int64
		var e UnknownChildEffect
		if err := rows.Scan(&cursor, &e.ExecutionID, &e.RunID, &e.Tool, &e.ArgsDigest, &e.HasPreState); err != nil {
			return ChildEffectPage{}, err
		}
		if err := checkID("execution id", e.ExecutionID); err != nil {
			return ChildEffectPage{}, err
		}
		if err := checkID("tool name", e.Tool); err != nil {
			return ChildEffectPage{}, err
		}
		if e.RunID != "" {
			if err := checkID("run id", e.RunID); err != nil {
				return ChildEffectPage{}, err
			}
		}
		if e.ArgsDigest == "" {
			return ChildEffectPage{}, invalid("missing args digest")
		}
		if err := checkDigest("args digest", e.ArgsDigest); err != nil {
			return ChildEffectPage{}, err
		}
		if len(page.Effects) == limit {
			page.Next = last
			break
		}
		page.Effects = append(page.Effects, e)
		last = cursor
	}
	if err := rows.Err(); err != nil {
		return ChildEffectPage{}, err
	}
	if err := rows.Close(); err != nil {
		return ChildEffectPage{}, err
	}
	if err := tx.Commit(); err != nil {
		return ChildEffectPage{}, err
	}
	return page, nil
}
