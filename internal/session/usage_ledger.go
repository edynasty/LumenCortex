package session

import (
	"context"
	"encoding/json"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/runlock"
	"github.com/edynasty/LumenCortex/protocol"
)

// UsageLedger reads one SQLite snapshot. UNION visits each session once even
// with a malformed cycle. Do not cross a withdrawn branch or expose any bodies.
// Main steps are per-answer receipts; the cumulative snapshot also covers
// reviews, metered discards and an answer whose step has not been saved yet.
// Auxiliary receipts are separate from that snapshot. Failed means never sent.
func (s *Store) UsageLedger(ctx context.Context, id string) (self, descendants protocol.UsageTotals, err error) {
	rows, err := s.db.QueryContext(ctx, `WITH RECURSIVE tree(id) AS (
		SELECT id FROM sessions WHERE id=?1
		UNION
		SELECT r.child_session_id FROM tree t JOIN session_relations r ON r.parent_session_id=t.id
		WHERE r.kind IN ('subagent','execution') AND NOT EXISTS (
			SELECT 1 FROM source_fences WHERE scope_kind IN ('session','privacy') AND scope_ref=r.child_session_id
			  AND (scope_kind='session' OR state<>'cleaned'))
	), steps AS (
		SELECT a.session_id, count(*) n,
			sum(coalesce(json_extract(a.json,'$.promptTokens'),0)) inp,
			sum(coalesce(json_extract(a.json,'$.inputUsage.cacheRead.tokens'),0)) cached,
			sum(coalesce(json_extract(a.json,'$.completionTokens'),0)) outp,
			sum(max(coalesce(json_extract(a.json,'$.totalTokens'),0),
				coalesce(json_extract(a.json,'$.promptTokens'),0)+coalesce(json_extract(a.json,'$.completionTokens'),0))) tokens,
			total(json_extract(a.json,'$.pricedUsd')) usd,
			sum(CASE WHEN json_type(a.json,'$.pricedUsd') IN ('integer','real') THEN
				coalesce(json_extract(a.json,'$.promptTokens'),0)+coalesce(json_extract(a.json,'$.completionTokens'),0) ELSE 0 END) priced
		FROM tree t CROSS JOIN agent_steps a ON a.session_id=t.id GROUP BY a.session_id
	), requests AS (
		SELECT r.session_id, count(*) FILTER (WHERE purpose IN ('main','review')) n,
			count(*) FILTER (WHERE purpose NOT IN ('main','review')) aux,
			sum(json_extract(decision_json,'$.promptTokens')) inp,
			sum(json_extract(decision_json,'$.cachedTokens')) cached,
			sum(json_extract(decision_json,'$.completionTokens')) outp,
			total(json_extract(decision_json,'$.costUsd')) usd,
			sum(CASE WHEN json_type(decision_json,'$.costUsd') IS NULL THEN json_extract(decision_json,'$.totalTokens') END) unpriced
		FROM tree t CROSS JOIN request_envelopes r ON r.session_id=t.id WHERE r.state<>'failed' GROUP BY r.session_id
	)
	SELECT s.id=?1, s.usage_json, max(coalesce(a.n,0),coalesce(r.n,0)),
		coalesce(a.inp,0),coalesce(a.cached,0),coalesce(a.outp,0),coalesce(a.tokens,0),coalesce(a.priced,0),
		coalesce(r.aux,0),coalesce(r.inp,0),coalesce(r.cached,0),coalesce(r.outp,0),coalesce(r.unpriced,0),
		coalesce(a.usd,0)+coalesce(r.usd,0)
	FROM tree t JOIN sessions s ON s.id=t.id LEFT JOIN steps a ON a.session_id=t.id LEFT JOIN requests r ON r.session_id=t.id
	WHERE NOT EXISTS (SELECT 1 FROM source_fences WHERE scope_kind IN ('session','privacy') AND scope_ref=?1
		AND (scope_kind='session' OR state<>'cleaned'))`, id)
	if err != nil {
		return self, descendants, err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var root bool
		var raw []byte
		var main, aux protocol.UsageTotals
		var tokens, priced int64
		if err := rows.Scan(&root, &raw, &main.Requests, &main.InputTokens, &main.CachedTokens, &main.OutputTokens, &tokens, &priced,
			&aux.Requests, &aux.InputTokens, &aux.CachedTokens, &aux.OutputTokens, &aux.UnpricedTokens, &main.PricedUSD); err != nil {
			return self, descendants, err
		}
		var u protocol.Usage
		if len(raw) != 0 {
			if err := json.Unmarshal(raw, &u); err != nil {
				return self, descendants, err
			}
		}
		dst := &descendants
		if root {
			found = true
			dst = &self
		}
		dst.Requests += max(main.Requests, u.Requests) + aux.Requests
		dst.InputTokens += max(main.InputTokens, u.PromptTokens) + aux.InputTokens
		dst.OutputTokens += max(main.OutputTokens, u.CompletionTokens) + aux.OutputTokens
		if u.InputUsage != nil {
			main.CachedTokens = max(main.CachedTokens, u.InputUsage.Read.Tokens)
		}
		dst.CachedTokens += main.CachedTokens + aux.CachedTokens
		dst.PricedUSD += main.PricedUSD
		dst.UnpricedTokens += max(tokens, u.TotalTokens, u.PromptTokens+u.CompletionTokens) - priced + aux.UnpricedTokens
	}
	if err := rows.Err(); err != nil {
		return self, descendants, err
	}
	if !found {
		return self, descendants, ErrNotFound
	}
	return self, descendants, nil
}

// ActiveChildSlots observes the same process-independent locks as admission,
// including reservations before a child row exists and slots above a lowered limit.
func (s *Store) ActiveChildSlots(ctx context.Context, parent string) (int, error) {
	used := 0
	for i := range config.MaxMaxChildrenPerParent {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		held, err := runlock.ExclusiveHeld(s.childSlotDir(i), parent)
		if err != nil {
			return 0, err
		}
		if held {
			used++
		}
	}
	return used, nil
}
