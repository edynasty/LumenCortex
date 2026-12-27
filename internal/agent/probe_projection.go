package agent

import (
	"context"
	"errors"
	"fmt"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
)

// Stored bytes are immutable. Source withdrawal is the sole exception and
// replaces the entire certificate, including the model's goal and finding.
func activeFolds(state session.ContextState, floor int64, withheld []int64) []window.Fold {
	var out []window.Fold
	for _, m := range state.Folds {
		if m.Through < floor {
			continue
		}
		f := window.Fold{From: m.From, Through: m.Through, Revision: m.Revision, Anchor: m.Anchor}
		if m.Kind == "withdrawn" || intersectsWithheld(withheld, m.From, m.Through) {
			f.Revision, f.Anchor = 0, window.WithheldContent
		}
		out = append(out, f)
	}
	return out
}

// Apply only after commit. The body-free repair machine stays on the raw
// stream. Reclaim a previously trimmed prefix using the same streaming loader
// as Resume; preserve still-visible live deltas, pixels and echo charges.
func (l *Loop) refreshMarks(ctx context.Context, id string, opts Options, r *run) error {
	state, err := l.Store.(contextMarkStore).ContextMarks(ctx, id)
	if err != nil {
		return err
	}
	prior := r.marks.Revision
	r.marks = state
	var added []window.Fold
	for _, f := range activeFolds(state, r.ts.WindowStartSeq, opts.Withheld) {
		if f.Revision > prior {
			added = append(added, f)
		}
	}
	if len(added) == 0 {
		return nil
	}
	if r.trimmed > 0 {
		// This is a reload of the same live epoch, not a new Start. Its
		// latest delta can be older than every body still in memory.
		cold := &run{ts: r.ts, epoch: r.epoch}
		if err := cold.load(ctx, l.Store, id, opts.Withheld, l.maxContext()); err != nil {
			return err
		}
		j := 0
		for i, e := range cold.transcript {
			for j < len(r.transcript) && r.transcript[j].Seq < e.Seq {
				j++
			}
			if e.Through == 0 && j < len(r.transcript) && r.transcript[j].Seq == e.Seq {
				cold.transcript[i] = r.transcript[j]
			}
		}
		r.transcript, r.trimmed, r.mutations = cold.transcript, cold.trimmed, cold.mutations
	} else {
		rows, err := window.ApplyFolds(r.transcript, added)
		if err != nil {
			return err
		}
		r.transcript = rows
	}
	for _, f := range added {
		for seq := f.From; seq <= f.Through; seq++ {
			delete(r.turn, seq)
			delete(r.mutations, seq)
		}
		if e := r.epoch; e != nil && len(e.own) != 0 && f.Through >= e.deltaSeq {
			e.refresh = true
		}
	}
	// The old hold may start inside the reclaimed interval. A fresh solve
	// can include A again, but cannot cross a durable compaction boundary.
	r.windowStarts = nil
	r.view.changed = true
	r.view.frontier = [32]byte{} // also re-arm a newly certified interval behind FirstSeq
	return nil
}

// activateConfirmed is a send-boundary operation, never a side effect of
// estimate, budget previews, retries of the prefix solver, or VerifyStep.
// Price raw visibility without voluntary maintenance first. A capacity drop
// also represents pressure, even when Hold already halved the selected tail.
func (l *Loop) activateConfirmed(ctx context.Context, id, goal string, r *run, opts Options, cand Candidate, m Model, canonical *canonicalStepInput, repair repairContext, progress int64, groups *int) error {
	if len(r.marks.Pending) == 0 || opts.Compaction.Enabled != nil && !*opts.Compaction.Enabled {
		return nil
	}
	theta := opts.Compaction.Threshold(cand.Ref)
	if theta <= 0 {
		return nil
	}
	unread := unreadSeq(r.transcript)
	change := session.ContextChange{Expected: r.marks.Revision, Cause: fmt.Sprintf("pressure:%d", r.marks.Revision)}
	for _, mark := range r.marks.Pending {
		if mark.From < r.ts.WindowStartSeq || mark.Through >= unread ||
			repair.Active && mark.Through >= repair.MinRequiredSeq || intersectsWithheld(opts.Withheld, mark.From, mark.Through) {
			continue
		}
		mark.Kind, mark.Revision, mark.AnchorDigest = "fold", 0, ""
		change.Marks = append(change.Marks, mark)
	}
	if len(change.Marks) == 0 {
		return nil
	}
	trial := opts
	disabled := false
	trial.Compaction.Enabled = &disabled
	rows := r.transcript
	if due, _ := TurnBoundary(r.turnRows(), cand.Ref); due {
		rows, progress = r.cloneForTurnPreview()
	}
	p, _, err := projectCandidate(r, cand, m, trial, *canonical, rows, repair, minPositiveSeq(progress, repair.MinRequiredSeq))
	if err != nil && !errors.Is(err, window.ErrOverflow) {
		return err
	}
	if err == nil {
		start := r.heldStart(cand.Ref, p.Tools, p.System)
		forced := p.Window.Dropped > 0 && (start < 0 || p.Window.FirstSeq > start)
		if !forced && p.Window.Tokens+p.view.validityTokens() < maintenanceWatermark(p.UsableInput, theta) {
			return nil
		}
	}
	if err := l.Store.(contextMarkStore).AppendContextMarks(ctx, opts.RecoveryOwner, change); err != nil {
		return err
	}
	if err := l.refreshMarks(ctx, id, opts, r); err != nil {
		return err
	}
	if e := r.epoch; e != nil && e.refresh {
		current := taskstate.RenderBlock(goal, r.ts, r.wf)
		block, err := l.epochInput(ctx, id, goal, r, current)
		if err != nil {
			return err
		}
		canonical.State.Content, canonical.StateRefs = block.Text, block.ItemRefs
		canonical.epochSeq, canonical.current, canonical.receiptNotes = e.deltaSeq+1, current, false
	}
	g, err := r.groups(l.maxContext())
	*groups = len(g)
	return err
}
