package runtime

import (
	"context"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/commandeffect"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
)

type Compaction = agent.Compaction

// CompactContext advances only the durable lower bound on future prompts.
// No messages, validity evidence, inbox edits or model usage are rewritten.
func (e *Engine) CompactContext(ctx context.Context, id string, ref config.ModelRef) (Compaction, error) {
	return e.contextPlan(ctx, id, ref, true)
}

// EstimateContextWindow prices the current durable suffix without advancing
// it, starting tools or contacting a provider. Pre-cut samples are stale.
func (e *Engine) EstimateContextWindow(ctx context.Context, id string, ref config.ModelRef) (int, error) {
	report, err := e.contextPlan(ctx, id, ref, false)
	return report.Before, err
}

func (e *Engine) contextPlan(ctx context.Context, id string, ref config.ModelRef, commit bool) (Compaction, error) {
	lock, err := e.acquireRun(ctx, id)
	if err != nil {
		return Compaction{}, err
	}
	defer lock.Release()
	if err = e.HostSessionAccess(ctx, id); err != nil {
		return Compaction{}, err
	}
	cfg, err := config.Load(e.workspace)
	if err != nil {
		return Compaction{}, err
	}
	model, err := cfg.Resolve(ref)
	if err != nil {
		return Compaction{}, err
	}
	// Leave reconciliation of interrupted calls to normal run recovery.
	// An unpaired group fails closed rather than modifying the transcript.
	row, err := e.store.Get(ctx, id)
	if err != nil {
		return Compaction{}, err
	}
	state, err := e.loadTaskState(ctx, id)
	if err != nil {
		return Compaction{}, err
	}
	sample, err := e.store.ReadContextWindowSample(ctx, id)
	if err != nil {
		return Compaction{}, err
	}
	cal, err := e.store.LatestPromptSample(ctx, id, modelRouteDigest(model))
	if err != nil {
		return Compaction{}, err
	}
	// A real projection is the best available price for the system and tool
	// prefix. Rebuilding an effective prompt here could start MCP servers.
	var prefix, toolTokens int
	start := state.WindowStartSeq
	view := projectContextWindow(sample, false)
	if view.SampleStatus == "available" {
		toolTokens = *view.Segments[2].Tokens
		prefix = *view.Segments[0].Tokens + toolTokens
		if sample.FirstSeq.Valid {
			start = max(start, sample.FirstSeq.Int64)
		}
	}
	budget := window.Budget{Context: model.Context, Output: model.Output, Margin: agent.GuardTokens(model.Context, model.Package, toolTokens)}
	report, err := agent.PlanCompaction(ctx, agentStore{store: e.store}, id, state, row.Goal, budget, cal, prefix, start)
	if err != nil {
		return Compaction{}, err
	}
	if commit && report.FirstSeq > state.WindowStartSeq {
		state.WindowStartSeq = report.FirstSeq
		if _, err = e.putTaskState(ctx, id, taskstate.ReasonContextCompact, state, 0, nil); err != nil {
			return Compaction{}, err
		}
		commandeffect.Mark(ctx)
		e.events.publish("context.compacted", id, map[string]any{"windowStartSeq": report.FirstSeq})
	}
	return report, e.HostSessionAccess(ctx, id)
}
