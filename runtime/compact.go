package runtime

import (
	"context"
	"errors"
	"slices"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/commandeffect"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
)

type Compaction = agent.Compaction

// CompactContext advances the durable lower bound on future prompts and
// records the aperture used for the cut. It never consumes inbox edits.
func (e *Engine) CompactContext(ctx context.Context, id string, ref config.ModelRef) (Compaction, error) {
	return e.CompactContextWith(ctx, id, ref, "", "")
}

// CompactContextWith applies one manual strategy under the session lock. The
// unqualified command stays deterministic; summary is an explicit model call.
func (e *Engine) CompactContextWith(ctx context.Context, id string, ref config.ModelRef, method, focus string) (Compaction, error) {
	if !slices.Contains([]string{"", "shake", "remote", "summary", "trim"}, method) || len(focus) > 4096 {
		return Compaction{}, errors.New("invalid compaction method or focus")
	}
	return e.contextPlan(ctx, id, ref, true, method, focus)
}

// EstimateContextWindow prices the current durable suffix without advancing
// it, starting tools or contacting a provider. Pre-cut samples are stale.
func (e *Engine) EstimateContextWindow(ctx context.Context, id string, ref config.ModelRef) (int, error) {
	report, err := e.contextPlan(ctx, id, ref, false, "", "")
	return report.Before, err
}

// Reuse the last answered prefix without starting MCP servers. The target
// profile takes precedence over the sampled mode; feedback remains independent.
func maintenanceInputs(model config.ResolvedModel, view ContextWindowObservation) (agent.MaintenancePrefix, window.Budget) {
	p := agent.MaintenancePrefix{ProviderPkg: model.Package, Mode: agent.ProjectionMode(view.ProjectionMode)}
	if view.SampleStatus == "available" {
		toolTokens := *view.Segments[2].Tokens
		p.Tokens = *view.Segments[0].Tokens + toolTokens
		// presentStepTools returns a non-nil slice. Even [] has a price in F,
		// but only a nonempty catalog incurs the Messages protocol surcharge.
		if toolTokens > window.EstimateBytes([]byte("[]")) {
			p.ToolPresence = 1
		}
	}
	if model.Profile != nil {
		switch model.Profile.ToolDescriptions {
		case config.ProfileCompact:
			p.Mode = agent.ModeCompact
		case config.ProfileDetailed:
			p.Mode = agent.ModeFull
		}
	}
	return p, window.Budget{Context: model.Context, Output: model.Output, Margin: agent.GuardTokens(model.Context, model.Package, p.ToolPresence)}
}

func (e *Engine) contextPlan(ctx context.Context, id string, ref config.ModelRef, commit bool, method, focus string) (Compaction, error) {
	lock, err := e.acquireRun(ctx, id)
	if err != nil {
		return Compaction{}, err
	}
	defer lock.Release()
	if err = e.HostSessionAccess(ctx, id); err != nil {
		return Compaction{}, err
	}
	row, err := e.store.Get(ctx, id)
	if err != nil {
		return Compaction{}, err
	}
	if row.Executor.Harness != "lcx" {
		return Compaction{}, ErrHostIntentUnsupported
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
	state, err := e.loadTaskState(ctx, id)
	if err != nil {
		return Compaction{}, err
	}
	sample, err := e.store.ReadContextWindowSample(ctx, id)
	if err != nil {
		return Compaction{}, err
	}
	route := modelRouteDigest(model)
	cal, err := e.store.LatestPromptSample(ctx, id, route)
	if err != nil {
		return Compaction{}, err
	}
	start := state.WindowStartSeq
	view := projectContextWindow(sample, false)
	sampled, budget := maintenanceInputs(model, view)
	if view.SampleStatus == "available" && sample.FirstSeq.Valid {
		start = max(start, sample.FirstSeq.Int64)
	}
	projection, err := e.store.Projection(ctx, id)
	if err != nil {
		return Compaction{}, err
	}
	if projection.Isolated != "" || projection.Open {
		return Compaction{}, session.ErrFenced
	}
	eff := cfg.Effective()
	opts := agent.Options{Withheld: projection.Withheld, Compaction: eff.Compaction.ForPromptCache(model.Package, model.PromptCache)}
	opts.Session = model.Ref
	sampled.RouteDigest = route
	if model.Profile != nil {
		opts.Presentation.Feedback = model.Profile.Feedback
	}
	// Preview only the aperture. Keep the inbox intact for the next step,
	// and compare against this preview so a no-op never resets the epoch.
	edits, err := e.inboxEdits(ctx, id)
	if err != nil {
		return Compaction{}, err
	}
	if working, ok := taskstate.PendingWorkingTokens(edits); ok && (commit || working != state.WorkingTokens) {
		// The sample can predate the queued aperture, even on a second
		// compact before the next run consumes the edit. Reprice from the
		// durable floor rather than making the last soft hold permanent.
		start, state.WorkingTokens = state.WindowStartSeq, working
	}
	if !commit {
		method = "estimate"
	}
	if commit && method == "summary" && len(projection.Withheld) == 0 {
		opts.Budget = runBudget(model.Profile, eff.Execution.Budget, nil)
		opts.Summarize = e.summarizer(cfg, eff, id, "", opts.Budget)
	}
	before := state
	report, err := agent.PlanMaintenance(ctx, agentStore{store: e.store}, id, &state, row.Goal, budget, cal, sampled, start, opts, method, focus)
	if err != nil {
		return Compaction{}, err
	}
	if commit && !taskstate.SameContent(before, state) {
		if err := ctx.Err(); err != nil {
			return Compaction{}, err
		}
		if _, err = e.putTaskState(ctx, id, taskstate.ReasonContextCompact, state, 0, nil); err != nil {
			return Compaction{}, err
		}
		commandeffect.Mark(ctx)
		e.events.publish("context.compacted", id, map[string]any{"windowStartSeq": report.FirstSeq})
	}
	return report, e.HostSessionAccess(ctx, id)
}
