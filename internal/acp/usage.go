package acp

import (
	"encoding/json"
	"math"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

type promptResponse struct {
	StopReason string       `json:"stopReason"`
	Usage      *promptUsage `json:"usage,omitempty"`
}

type promptUsage struct {
	TotalTokens       int64  `json:"totalTokens"`
	InputTokens       int64  `json:"inputTokens"`
	OutputTokens      int64  `json:"outputTokens"`
	CachedReadTokens  *int64 `json:"cachedReadTokens,omitempty"`
	CachedWriteTokens *int64 `json:"cachedWriteTokens,omitempty"`
	ThoughtTokens     *int64 `json:"thoughtTokens,omitempty"`
}

func observedUsage(before, after protocol.Usage) bool {
	return after.Requests > before.Requests || after.PromptTokens > before.PromptTokens ||
		after.CompletionTokens > before.CompletionTokens || after.TotalTokens > before.TotalTokens
}

// The agent persists cumulative session counters, but PromptResponse describes
// just this turn. Known is cumulative too: don't repeat an old zero on a later
// request whose provider did not report that bucket.
func turnUsage(before, after protocol.Usage) *promptUsage {
	if !observedUsage(before, after) {
		return nil
	}
	// Paseo consumes the inclusive input count; cache observations are a
	// breakdown, not additional prompt tokens or a deduction from that count.
	input := max(0, after.PromptTokens-before.PromptTokens)
	output := max(0, after.CompletionTokens-before.CompletionTokens)
	total := input + min(output, math.MaxInt64-input)
	u := &promptUsage{InputTokens: input, OutputTokens: output, TotalTokens: max(total, after.TotalTokens-before.TotalTokens)}
	if b := after.InputUsage; b != nil {
		var read, write protocol.TokenBucket
		if prev := before.InputUsage; prev != nil {
			read, write = prev.Read, prev.Write
		}
		u.CachedReadTokens = bucketDelta(read, b.Read)
		u.CachedWriteTokens = bucketDelta(write, b.Write)
	}
	if b := after.OutputUsage; b != nil {
		var thought protocol.TokenBucket
		if prev := before.OutputUsage; prev != nil {
			thought = prev.Reasoning
		}
		u.ThoughtTokens = bucketDelta(thought, b.Reasoning)
	}
	return u
}

func bucketDelta(before, after protocol.TokenBucket) *int64 {
	if after.Known <= before.Known {
		return nil
	}
	n := max(0, after.Tokens-before.Tokens)
	return &n
}

type usageMeter struct {
	baseline protocol.Usage
	cost     sessionCost
}

// Paseo replaces totalCostUsd on every update. Never present a partial sum as
// the total or reconstruct a historical price from the currently selected model.
type sessionCost struct {
	usd        float64
	priced     bool
	incomplete bool
}

func (m *usageMeter) resume(raw json.RawMessage, previous *binding) {
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &m.baseline) // same counters the agent restores at Start
	}
	if previous != nil && previous.meter.baseline.Requests == m.baseline.Requests {
		m.cost = previous.meter.cost
	} else if observedUsage(protocol.Usage{}, m.baseline) {
		m.cost.incomplete = true
	}
}

func (c *sessionCost) record(cfg *config.Config, ref config.ModelRef, usage protocol.Usage) {
	if c.incomplete {
		return
	}
	model, err := cfg.Resolve(ref)
	if err != nil || model.Cost == nil {
		c.incomplete = true
		return
	}
	// PriceUsage applies cache tariffs to the disjoint buckets. Its provisional
	// estimates (including fallback window sizes) aren't known catalog costs.
	amount, exact := model.Cost.PriceUsage(usage, 0, 0)
	c.usd += amount
	c.priced, c.incomplete = exact, !exact
}

func (m *usageMeter) finish(result lcx.AgentResult, prior sessionCost) *promptUsage {
	u := turnUsage(m.baseline, result.Usage)
	if u == nil {
		return nil
	}
	m.baseline = result.Usage
	// The bounded event stream can lose completions. Replace this run's live
	// subtotal with its authoritative spend, never add the same requests twice.
	s := result.Spend
	prior.usd += s.KnownCostUSD
	prior.priced = s.ModelRequests > 0
	prior.incomplete = m.cost.incomplete || !prior.priced || s.UnknownCostRequests > 0 || s.EstimatedCostUSD != 0
	m.cost = prior
	return u
}

func (b *binding) usageUpdate(size int, used int64) map[string]any {
	u := map[string]any{"sessionUpdate": "usage_update", "size": size, "used": used}
	if c := b.meter.cost; c.priced && !c.incomplete && c.usd >= 0 && !math.IsInf(c.usd, 1) {
		u["cost"] = map[string]any{"amount": c.usd, "currency": "USD"}
	}
	return u
}
