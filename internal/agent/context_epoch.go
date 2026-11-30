package agent

import (
	"context"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
	"slices"
)

type contextEpochReader interface {
	ContextBaseline(context.Context, string) (taskstate.State, error)
}
type runContextEpoch struct {
	baseline   taskstate.RenderedBlock
	latestText string
	deltaSeq   int64
	number     int64
}

func (l *Loop) openContextEpoch(ctx context.Context, id, goal string, r *run, opts Options) error {
	s, ok := l.Store.(contextEpochReader)
	if !ok {
		return nil
	}
	ts, err := s.ContextBaseline(ctx, id)
	if err != nil {
		return err
	}
	wf, err := ts.RestoreWorkflow()
	if err != nil {
		return err
	}
	r.epoch = &runContextEpoch{baseline: taskstate.RenderBlock(goal, ts, wf), deltaSeq: -1, number: opts.RecoveryOwner.Epoch}
	return nil
}

// Note-only changes continue through the existing proof from paired visible tool receipts.
// Otherwise persist the task-state delta before projection; rechecking the same input is a no-op.
func (l *Loop) epochInput(ctx context.Context, id string, r *run, current taskstate.RenderedBlock) (taskstate.RenderedBlock, error) {
	e := r.epoch
	if e == nil {
		return current, nil
	}
	if e.deltaSeq < 0 && (current.Text == e.baseline.Text || (current.ReceiptBase != "" && current.ReceiptBase == e.baseline.ReceiptBase && allAgentNotes(r.ts.Notes))) {
		return current, nil
	}
	if current.Text != e.latestText {
		m := session.ContextDelta(e.baseline.Text, current.Text, e.number)
		seq, _, err := l.Store.AppendMessage(ctx, id, m, nil)
		if err != nil {
			return current, err
		}
		r.appendRow(seq, m)
		e.deltaSeq, e.latestText = seq, current.Text
	}
	return taskstate.RenderedBlock{Text: e.baseline.Text, ItemRefs: combinedEpochRefs(e.baseline.ItemRefs, current.ItemRefs)}, nil
}
func allAgentNotes(notes []taskstate.Note) bool {
	for _, n := range notes {
		if !validAgentNote(n) {
			return false
		}
	}
	return true
}
func combinedEpochRefs(base, now []string) []string {
	if len(base) == 0 {
		return now
	}
	out := slices.Clone(base)
	for _, ref := range now {
		if !slices.Contains(out, ref) {
			out = append(out, ref)
		}
	}
	return out
}

// Use the current canonical state if pressure evicts the durable change. The baseline alone
// is not a faithful projection. Repair and failover then run the same candidate budget checks.
func epochFallback(c canonicalStepInput, current taskstate.RenderedBlock) canonicalStepInput {
	c.State = protocol.Message{Role: "user", Content: current.Text}
	c.StateRefs = current.ItemRefs
	c.ReceiptBase = current.ReceiptBase
	c.epochSeq = 0
	return c
}
