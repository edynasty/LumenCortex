package agent

import (
	"context"
	"sort"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
)

// Only the final candidate can execute a proposed handoff. An unsuccessful
// attempt already has the next eligible projection (shake or trim) in its place.
type maintenance struct {
	shakeBefore int64
	localShake  int64 // exclusive, never copied into Task State
	overflow    *overflowProjection
	source      []window.Entry
	dropGroups  int
	maxAfter    int // inclusive final cost, including any handoff and optional view
}

func maintenanceWatermark(usable, percent int) int {
	return (usable*percent + 99) / 100
}

// A measured overestimate may postpone voluntary maintenance, never expand
// a retry, a repair, a working aperture or the post-cut target.
func (r *run) maintenanceTrigger(ref config.ModelRef, repair repairContext, forced bool, watermark, usable int) int {
	if r == nil || forced || repair.Active || r.ts.WorkingTokens != 0 {
		return watermark
	}
	if _, retry := r.transcriptCap[ref]; retry {
		return watermark
	}
	return r.calibration[ref].SoftTrigger(watermark, usable)
}

func keepRecentTokens(policy config.Compaction, cal window.Calibration, working, watermark, fixed, available int) int {
	n, explicit := policy.ConfiguredKeep()
	keep := cal.Limit(n)
	// Auto keeps the resolved default (64000) or the legacy half-window
	// fallback when a caller supplies a raw, unresolved zero policy.
	if !explicit && working > 0 {
		keep = min(cal.Limit(200000), max(cal.Limit(64000), (watermark-fixed)/4))
	}
	if keep <= 0 || keep >= watermark-fixed {
		return min(available/2, (watermark-fixed)/2)
	}
	return keep
}

func minCutSavings(usable, fixed int) int {
	return min(16384, (max(0, usable-fixed)+9)/10)
}

// maintainWindow is pure, including on echo, epoch, steering and turn previews.
// A new start goes through Hold so window.dropped can replay the decision.
func (r *run) maintainWindow(in window.Input, budget window.Budget, built window.Result, groups [][]window.Entry, repair repairContext, ref config.ModelRef, opts Options) (window.Result, maintenance, error) {
	policy := opts.Compaction
	if in.Hold == nil || len(groups) < 2 || policy.Enabled != nil && !*policy.Enabled || r != nil && r.maxPhysical > budget.Context {
		return built, maintenance{}, nil
	}
	threshold := policy.Threshold(ref)
	if threshold <= 0 {
		return built, maintenance{}, nil
	}
	// Budget already includes route calibration, output, retry and gate reserves.
	usable := budget.Context - budget.Output - budget.Margin
	watermark := maintenanceWatermark(usable, threshold)
	fixed := usable - built.Available
	// A prior held start intentionally excludes older history. Check the cost
	// before a physical cut, but never let that excluded history trigger work.
	advanced := func(w window.Result) bool {
		return w.Dropped > 0 && (in.Hold.Start < 0 || w.FirstSeq > in.Hold.Start)
	}
	forcedCut := advanced(built)
	if !forcedCut && built.Tokens < r.maintenanceTrigger(ref, repair, forcedCut, watermark, usable) || fixed >= watermark {
		return built, maintenance{}, nil
	}
	floor := r.maintenanceFloor(in.Transcript, repair, in.Hold.Floor)
	var working int
	var cal window.Calibration
	if r != nil {
		working, cal = r.ts.WorkingTokens, r.calibration[ref]
	}
	keep := keepRecentTokens(policy, cal, working, watermark, fixed, built.Available)
	plan := planSuffix(groups, in.Hold.Start, floor, keep)
	if plan.from == plan.cut || plan.start > floor || plan.kept > built.Available || fixed+plan.before < watermark {
		return built, maintenance{}, nil
	}
	// Charge only the history visible before this cut. An existing hold is
	// not an overflow and cannot subsidize another prefix reset.
	maxAfter := fixed + plan.before - 1
	minimum := minCutSavings(usable, fixed)
	if !forcedCut {
		maxAfter = min(watermark-1, fixed+plan.before-minimum)
		if fixed+plan.kept > maxAfter {
			return built, maintenance{}, nil
		}
	}
	action := maintenance{maxAfter: maxAfter}
	methods := policy.MethodOrder
	if working > 0 && working < budget.Context {
		// Soft pressure only changes the answered Hold. A durable shake or
		// summary would prevent widening this session again.
		methods = nil
	}
methods:
	for _, method := range methods {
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
			if !advanced(projected) && projected.Tokens < watermark && (forcedCut || projected.Tokens <= maxAfter) {
				action.shakeBefore = plan.start
				return projected, action, nil
			}
		case "remote":
			// No supported protocol has a lossless remote endpoint.
			continue
		case "summary":
			if !canSummarize(opts) || plan.kept >= built.Available || r != nil && r.trimmed != 0 || in.Transcript[plan.cut-1].Last()+1 != plan.start {
				continue
			}
			if !forcedCut {
				if plan.before-plan.kept < max(minimum, 4096) {
					continue
				}
				// Even an empty handoff has a mandatory label. Price the
				// actual returned text again before advancing the durable floor.
				stub := taskstate.State{WindowStartSeq: plan.start, Handoff: &taskstate.Handoff{
					FirstSeq: in.Transcript[0].Seq, LastSeq: plan.start - 1,
				}}
				if fixed+plan.kept+window.EstimateBytes([]byte(handoffText(stub, opts))) > maxAfter {
					continue
				}
			}
			action.source = in.Transcript[:plan.cut]
			action.dropGroups = plan.dropGroups
		case "trim":
			break methods
		}
	}
	in.Hold = &window.Hold{Start: plan.start, Floor: floor}
	trimmed, err := window.BuildGrouped(in, budget, groups, fixed)
	return trimmed, action, err
}

// commitHandoff runs after input stabilization and the before-compact hook.
// Price the exact proposed replacement first; an expensive handoff cannot
// evict another group or invalidate a successful candidate projection.
func (l *Loop) commitHandoff(ctx context.Context, id string, r *run, cand Candidate, m Model, opts Options, canonical *canonicalStepInput, repair repairContext, required, progress int64, proj *candidateProjection, prefix *Decision) error {
	action := proj.maintenance
	h, err := summarizePrefix(ctx, l.Store, id, opts, r.ts, retireDeltas(action.source), "")
	if err != nil || h == nil {
		return err
	}
	cut := sort.Search(len(r.transcript), func(i int) bool { return r.transcript[i].Seq > h.LastSeq })
	if cut == len(r.transcript) || r.transcript[cut].Seq != h.LastSeq+1 {
		return nil
	}
	preview := *r
	preview.ts.Handoff, preview.ts.WindowStartSeq = h, r.transcript[cut].Seq
	preview.transcript, preview.trimmed = r.transcript[cut:], 0
	preview.windowStarts = nil
	preview.prior = answeredHistory{}
	preview.view.changed = true
	opts.Compaction = config.Compaction{}
	trial := *canonical
	trial.currentOnly = r.epoch != nil
	fresh, dec, err := projectCandidateForSend(&preview, cand, m, opts, trial, preview.transcript, repair, required, progress, false)
	if err != nil || !fresh.handoff || fresh.Window.FirstSeq != preview.ts.WindowStartSeq || fresh.Window.Tokens > action.maxAfter ||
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
	r.prior, r.locators = answeredHistory{}, historyLocators{}
	fresh.maintenance.maxAfter = action.maxAfter
	*canonical = trial
	*proj, *prefix = fresh, dec
	return nil
}
