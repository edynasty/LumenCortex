package agent

import (
	"context"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
)

// Only the final candidate can execute a proposed handoff. An unsuccessful
// attempt already has the next eligible projection (shake or trim) in its place.
type maintenance struct {
	shakeBefore int64
	source      []window.Entry
	dropGroups  int
	before      int
}

// maintainWindow is pure, including on echo, epoch, steering and turn previews.
// A new start goes through Hold so window.dropped can replay the decision.
func (r *run) maintainWindow(in window.Input, budget window.Budget, built window.Result, groups [][]window.Entry, repair repairContext, ref config.ModelRef, opts Options) (window.Result, maintenance, error) {
	policy := opts.Compaction
	if in.Hold == nil || len(groups) < 2 || policy.Enabled != nil && !*policy.Enabled {
		return built, maintenance{}, nil
	}
	threshold := policy.Threshold(ref)
	if threshold <= 0 {
		return built, maintenance{}, nil
	}
	// Budget already includes route calibration, output, retry and gate reserves.
	usable := budget.Context - budget.Output - budget.Margin
	watermark := (usable*threshold + 99) / 100
	fixed := usable - built.Available
	// A prior held start intentionally excludes older history. Check the cost
	// before a physical cut, but never let that excluded history trigger work.
	pressured := func(w window.Result) bool {
		return w.Tokens >= watermark || w.Dropped > 0 && (in.Hold.Start < 0 || w.FirstSeq > in.Hold.Start)
	}
	if !pressured(built) || fixed >= watermark {
		return built, maintenance{}, nil
	}
	floor := r.maintenanceFloor(in.Transcript, repair, in.Hold.Floor)
	keep := policy.KeepRecentTokens
	if r != nil {
		keep = r.calibration[ref].Limit(keep)
	}
	if keep <= 0 || keep >= watermark-fixed {
		// A default 64k retention target cannot pin a small model's entire
		// window. Use the ordinary half-window hold, below the soft ceiling.
		keep = min(built.Available/2, (watermark-fixed)/2)
	}
	plan := planSuffix(groups, in.Hold.Start, floor, keep)
	if plan.from == plan.cut || plan.start > floor || plan.kept > built.Available || fixed+plan.before < watermark {
		return built, maintenance{}, nil
	}
	var action maintenance
methods:
	for _, method := range policy.MethodOrder {
		switch method {
		case "shake":
			shaken, changed := window.Shake(in.Transcript, plan.start)
			if !changed {
				continue
			}
			// Never replace the handoff source with receipt metadata, even
			// when a custom strategy order places shake after summary.
			trial := in
			trial.Transcript = shaken
			projected, err := window.Build(trial, budget)
			if err != nil {
				return window.Result{}, maintenance{}, err
			}
			if !pressured(projected) {
				action.shakeBefore = plan.start
				return projected, action, nil
			}
		case "remote":
			// No supported protocol has a lossless remote endpoint.
			continue
		case "summary":
			if canSummarize(opts) && plan.kept < built.Available && (r == nil || r.trimmed == 0) && in.Transcript[plan.cut-1].Seq+1 == plan.start {
				action.source = in.Transcript[:plan.cut]
				action.dropGroups = plan.dropGroups
				action.before = fixed + plan.before
			}
		case "trim":
			break methods
		}
	}
	in.Hold = &window.Hold{Start: plan.start, Floor: floor}
	trimmed, err := window.Build(in, budget)
	return trimmed, action, err
}

// commitHandoff runs after input stabilization and the before-compact hook.
// Price the exact proposed replacement first; an expensive handoff cannot
// evict another group or invalidate a successful candidate projection.
func (l *Loop) commitHandoff(ctx context.Context, id string, r *run, cand Candidate, m Model, opts Options, canonical canonicalStepInput, repair repairContext, required, progress int64, proj *candidateProjection, prefix *Decision) error {
	action := proj.maintenance
	h, err := summarizePrefix(ctx, l.Store, id, opts, r.ts, action.source, "")
	if err != nil || h == nil {
		return err
	}
	cut := len(action.source)
	preview := *r
	preview.ts.Handoff, preview.ts.WindowStartSeq = h, r.transcript[cut].Seq
	preview.transcript, preview.trimmed = r.transcript[cut:], 0
	preview.windowStarts = nil
	preview.view.changed = true
	opts.Compaction = config.Compaction{}
	fresh, dec, err := projectCandidateForSend(&preview, cand, m, opts, canonical, preview.transcript, repair, required, progress, false)
	if err != nil || !fresh.handoff || fresh.Window.FirstSeq != preview.ts.WindowStartSeq || fresh.Window.Tokens >= action.before ||
		(!m.acceptsImages() && hasImages(fresh.Window.Messages)) {
		return nil
	}
	change := TaskStateChange{Reason: taskstate.ReasonContextCompact, Next: preview.ts}
	if err := l.putTaskState(ctx, id, r, &change); err != nil {
		return err
	}
	r.ts.Handoff, r.ts.WindowStartSeq = h, preview.ts.WindowStartSeq
	r.discardRows(cut)
	r.trimmed, r.windowStarts, r.view.changed = 0, nil, true
	*proj, *prefix = fresh, dec
	return nil
}
