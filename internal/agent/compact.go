package agent

import (
	"context"

	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// Compaction describes a suffix of the durable transcript, not a replacement
// conversation. The two sizes are estimates in provider tokens, not usage.
type Compaction struct {
	Context, Before, After int
	FirstSeq               int64
}

// PlanCompaction uses the same group boundaries, retired state deltas and
// repair floor as a new run. The host owns the session lock and checks fences.
// It does not assemble tools or contact a provider to price a manual cut.
func PlanCompaction(ctx context.Context, store Store, id string, state taskstate.State, goal string, budget window.Budget, cal window.Calibration, systemAndTools int, held int64) (Compaction, error) {
	wf, err := state.RestoreWorkflow()
	if err != nil {
		return Compaction{}, err
	}
	r := &run{ts: state}
	if err = r.load(ctx, store, id, nil, budget.Context); err != nil {
		return Compaction{}, err
	}
	groups, err := window.Groups(r.transcript)
	if err != nil {
		return Compaction{}, err
	}
	out := Compaction{Context: budget.Context, FirstSeq: state.WindowStartSeq}
	if len(groups) == 0 {
		return out, nil
	}
	repair, err := r.deriveRepairContext(ctx, store, id)
	if err != nil {
		return Compaction{}, err
	}
	floor := unreadSeq(r.transcript)
	if repair.Active {
		floor = minPositiveSeq(floor, repair.MinRequiredSeq)
		// The transient repair floor may advance after a successful fix. A
		// restart must still be able to reconstruct the original causal chain.
		floor = minPositiveSeq(floor, repair.OriginalMinRequiredSeq)
	}
	if r.pendingImage > 0 {
		floor = minPositiveSeq(floor, r.pendingImage-1)
	}
	// Do not make a temporary in-memory trim permanent across an unread or
	// pinned boundary that a larger future candidate could still recover.
	if r.trimmed > 0 && (floor < groups[0][0].Seq || latestAtomicStepSeq(r.transcript) < 0) {
		floor = state.WindowStartSeq
	}
	fixed := systemAndTools + window.Estimate(protocol.Message{Role: "user", Content: taskstate.Render(goal, state, wf)})
	usable := cal.Limit(budget.Context - budget.Output - budget.Margin)
	target := max(0, usable*3/10-fixed)
	before, after := 0, 0
	for i := len(groups) - 1; i >= 0; i-- {
		g := groups[i]
		seq := g[0].Seq
		pinned := g[len(g)-1].Seq >= floor
		if seq < held && !pinned {
			break
		}
		cost := window.GroupTokens(g)
		before += cost
		// Work newest first. Once a group misses, never skip it to fit a smaller
		// older group. Always retain the complete unread suffix, even if oversized.
		if before <= target || pinned {
			after += cost
			out.FirstSeq = seq
		}
	}
	if floor < out.FirstSeq {
		out.FirstSeq = state.WindowStartSeq
		after = before
	}
	out.Before = cal.Project(fixed + before)
	out.After = cal.Project(fixed + after)
	return out, nil
}
