package session

import (
	"context"
	"fmt"

	"github.com/edynasty/LumenCortex/config"
)

// ChildSpend is the completed loop's body-free per-Run accounting. A process
// death may leave no row: request exposure remains visible in its envelopes.
// Unpriced counts requests with missing catalog tariff (fences CostLimitUSD only);
// UncertainUsage counts sent/ambiguous failures or incomplete/errant usage
// (fences both TokenBudget and CostLimitUSD).
type ChildSpend struct {
	Requests, Tools int
	Tokens          int64
	Cost            float64
	Unpriced        int
	UncertainUsage  int
}

func (s *Store) RecordChildSpend(ctx context.Context, o RunOwner, v ChildSpend) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO child_run_spend(session_id,run_id,requests,tools,tokens,cost,unpriced,uncertain_usage) SELECT id,current_run_id,?,?,?,?,?,? FROM sessions WHERE id=? AND current_run_id=? AND run_epoch=? AND contract_version<>0`, v.Requests, v.Tools, v.Tokens, v.Cost, v.Unpriced, v.UncertainUsage, o.SessionID, o.RunID, o.Epoch)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		var native bool
		if err := s.db.QueryRowContext(ctx, `SELECT contract_version<>0 FROM sessions WHERE id=?`, o.SessionID).Scan(&native); err != nil {
			return err
		}
		if native {
			return ErrRunSuperseded
		}
	}
	return nil
}
func remainingChildBudget(ctx context.Context, q rowQuerier, id string, b config.Budget) (config.Budget, error) {
	if b == (config.Budget{}) {
		return b, nil
	}
	var v ChildSpend
	var incomplete bool
	// Group per Run: a receipt on one Run cannot cover a missing receipt on a
	// different Run. Only 'failed' proves non-transmission. A local refusal
	// must not turn zero spend into an unaccounted request on resume.
	// Any envelope settled to 'unknown' also forces usage uncertainty, covering
	// pre-0033 child_run_spend rows upgraded with uncertain_usage = 0.
	err := q.QueryRowContext(ctx, `WITH env AS (
	 SELECT run_id, count(*) n, sum(state='unknown') unk FROM request_envelopes
	 WHERE session_id=? AND state<>'failed' GROUP BY run_id
	),
 ids AS (SELECT run_id FROM env UNION SELECT run_id FROM child_run_spend WHERE session_id=?)
 SELECT COALESCE(sum(max(COALESCE(e.n,0),COALESCE(s.requests,0))),0),COALESCE(sum(s.tools),0),COALESCE(sum(s.tokens),0),COALESCE(sum(s.cost),0),COALESCE(sum(s.unpriced),0),COALESCE(sum(max(COALESCE(e.unk,0),COALESCE(s.uncertain_usage,0))),0),COALESCE(max(COALESCE(e.n,0)>COALESCE(s.requests,0)),0)
 FROM ids LEFT JOIN env e ON e.run_id IS ids.run_id LEFT JOIN child_run_spend s ON s.session_id=? AND s.run_id=ids.run_id`, id, id, id).Scan(&v.Requests, &v.Tools, &v.Tokens, &v.Cost, &v.Unpriced, &v.UncertainUsage, &incomplete)
	if err != nil {
		return config.Budget{}, err
	}
	if b.MaxToolCalls > 0 {
		var possible int
		err = q.QueryRowContext(ctx, `SELECT COALESCE(sum(json_array_length(json,'$.tool_calls')),0) FROM session_messages WHERE session_id=? AND role='assistant'`, id).Scan(&possible)
		if err != nil {
			return config.Budget{}, err
		}
		v.Tools = max(v.Tools, possible)
	}
	if b.MaxModelRequests > 0 && v.Requests >= b.MaxModelRequests || b.MaxToolCalls > 0 && v.Tools >= b.MaxToolCalls || b.TokenBudget > 0 && (incomplete || v.UncertainUsage > 0 || v.Tokens >= b.TokenBudget) || b.CostLimitUSD > 0 && (incomplete || v.UncertainUsage > 0 || v.Unpriced > 0 || v.Cost >= b.CostLimitUSD) {
		return config.Budget{}, fmt.Errorf("%w: child resource budget exhausted or unaccounted", ErrRecoveryLimit)
	}
	if b.MaxModelRequests > 0 {
		b.MaxModelRequests -= v.Requests
	}
	if b.MaxToolCalls > 0 {
		b.MaxToolCalls -= v.Tools
	}
	if b.TokenBudget > 0 {
		b.TokenBudget -= v.Tokens
	}
	if b.CostLimitUSD > 0 {
		b.CostLimitUSD -= v.Cost
	}
	return b, nil
}
