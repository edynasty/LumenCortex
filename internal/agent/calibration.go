package agent

import (
	"context"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/window"
)

type promptSampleStore interface {
	LatestPromptSample(context.Context, string, string) (window.Calibration, error)
}

type windowHoldStore interface {
	LatestWindowHold(context.Context, string) (session.WindowHold, error)
}

// Only the start is reusable. Reprice the complete physical suffix under the
// current calibration, state and unread floors, without any old Echo or views.
func (r *run) matchesWindow(h session.WindowHold, route string, limit, output int) bool {
	return route != "" && h.Route == route && len(h.Base) == len(prefixDigest{}) &&
		h.FirstSeq > r.ts.WindowStartSeq && h.Floor == r.ts.WindowStartSeq && h.ShakeBeforeSeq == r.ts.ShakeBeforeSeq &&
		h.WorkingTokens == r.ts.WorkingTokens && h.Revision == r.marks.Revision && h.Context == limit && h.Output == output
}

func (l *Loop) restoreWindow(ctx context.Context, id string, r *run, opts Options) error {
	reader, ok := l.Store.(windowHoldStore)
	if !ok || len(r.transcript) == 0 {
		return nil
	}
	h, err := reader.LatestWindowHold(ctx, id)
	if err != nil {
		return err
	}
	m, ok := l.Models[h.ModelRef]
	if ok && r.matchesWindow(h, m.RouteDigest, m.Context, OutputBudget(opts.MaxTokens, Candidate{Output: m.Output})) {
		base := windowBase{model: h.ModelRef, head: prefixDigest(h.Base)}
		r.windowStarts = map[windowBase]int64{base: h.FirstSeq}
	}
	return nil
}

// Seed each route at most once, only if actually attempted. The absence of
// an observation (including pre-meter databases) preserves the static budget.
func (r *run) loadCalibration(ctx context.Context, store Store, id string, m Model) error {
	if _, ok := r.calibration[m.Ref]; ok {
		return nil
	}
	var sample window.Calibration
	if reader, ok := store.(promptSampleStore); ok && m.RouteDigest != "" {
		var err error
		sample, err = reader.LatestPromptSample(ctx, id, m.RouteDigest)
		if err != nil {
			return err
		}
	}
	if r.calibration == nil {
		r.calibration = make(map[config.ModelRef]window.Calibration)
	}
	r.calibration[m.Ref] = sample
	return nil
}

// The model has just answered, so the next group can already use a better
// observation than was available when dispatching the originating request.
func (r *run) followupRoom(a attempt) int {
	b := a.ContextBudget
	if b == nil {
		return a.Window.Available
	}
	return r.calibration[a.Model.Ref].Limit(a.unscaledInput) - a.gateSlack - b.System - b.State - b.Tools
}

// Elastic repair can carry old history beyond A. Do not give that loan to
// the next batch of previews. Keep the existing 18 Ki-token single-call floor.
func (r *run) stepRoom(a attempt) int {
	room := min(a.Window.Available, r.followupRoom(a))
	if b := a.ContextBudget; a.aperture > 0 && b != nil {
		room = min(room, max(a.aperture-b.System-b.State-b.Tools, 18<<10))
	}
	return room
}
