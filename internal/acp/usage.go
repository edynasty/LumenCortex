package acp

import (
	"context"
	"encoding/json"
	"math"

	"github.com/edynasty/LumenCortex/internal/agent"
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
	baseline   protocol.Usage
	cost       sessionCost
	windowUsed int64 // latest request or compacted estimate; -1 after a cold resume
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
	m.windowUsed = -1
	if previous != nil && previous.meter.baseline.Requests == m.baseline.Requests {
		m.cost = previous.meter.cost
		m.windowUsed = previous.meter.windowUsed
	} else if observedUsage(protocol.Usage{}, m.baseline) {
		m.cost.incomplete = true
	}
}

// A request can be billed without a completion event. Use the loop's full
// spend at this point, including ambiguous dispatches, rather than adding
// event prices from a bounded stream. Never expose a partial sum as a total.
func (prior sessionCost) settled(spend agent.Spend, consistent bool) sessionCost {
	if !consistent || spend.ModelRequests == 0 || spend.UnknownCostRequests != 0 || spend.UncertainUsageRequests != 0 || spend.EstimatedCostUSD != 0 {
		return sessionCost{incomplete: true}
	}
	prior.usd += spend.KnownCostUSD
	prior.priced = true
	return prior
}

func (m *usageMeter) finish(result lcx.AgentResult, prior sessionCost) *promptUsage {
	var start protocol.Usage
	if len(result.InitialUsage) > 0 {
		_ = json.Unmarshal(result.InitialUsage, &start)
	}
	if u := turnUsage(start, result.Usage); u != nil {
		m.cost = prior.settled(result.Spend, start.Requests == m.baseline.Requests)
		m.baseline = result.Usage
		return u
	}
	return nil
}

func (s *server) updateWindow(ctx context.Context, b *binding) {
	size := b.selection.contextSize(b.selection.model)
	used := b.meter.windowUsed
	if b.draft == nil {
		if used < 0 {
			view, err := b.ws.engine.ObserveContextWindow(ctx, b.id)
			if err != nil {
				return
			}
			switch {
			case view.SampleRelation == "current_window" && view.Used.Tokens != nil:
				used = int64(*view.Used.Tokens)
			case view.SampleRelation == "prior_window":
				current, err := b.ws.engine.EstimateContextWindow(ctx, b.id, b.selection.model)
				if err != nil {
					return
				}
				used = int64(current)
			case view.SampleStatus == "no_answer":
				used = 0
			default:
				return // Never substitute cumulative usage or a pre-compaction window.
			}
		}
		if b.ws.engine.HostSessionAccess(ctx, b.id) != nil {
			return
		}
	}
	s.updateContext(ctx, b.id, b.usageUpdate(ctx, size, used))
}

func (b *binding) usageUpdate(ctx context.Context, size int, used int64) map[string]any {
	b.meter.windowUsed = used
	u := map[string]any{"sessionUpdate": "usage_update", "size": size, "used": used}
	// The loop's cumulative spend excludes auxiliary requests. Add their durable
	// snapshot only for this frame, never to the next turn's main baseline.
	if c := b.meter.cost; c.priced && !c.incomplete {
		aux, complete, err := b.ws.engine.AuxiliaryCost(ctx, b.id)
		if usd := c.usd + aux; err == nil && complete && usd >= 0 && !math.IsInf(usd, 1) {
			u["cost"] = map[string]any{"amount": usd, "currency": "USD"}
		}
	}
	return u
}
