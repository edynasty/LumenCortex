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
	baseline taskstate.RenderedBlock
	// latestText is the state the head and the last update row express; shown are the ids of its notes
	// and own those of the notes the run wrote since.
	latestText string
	shown      []string
	own        []string
	deltaSeq   int64 // the first row the head needs beside it, -1 when it needs none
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
	block := taskstate.RenderBlock(goal, ts, wf)
	r.epoch = &runContextEpoch{baseline: block, latestText: block.Text, shown: noteIDs(ts.Notes), deltaSeq: -1, number: opts.RecoveryOwner.Epoch}
	return nil
}

// epochInput keeps the Task State message of a run byte-identical while its window holds what changed
// since: the results of the run's own note_write calls, and an update row appended for anything else.
// Rechecking the same input is a no-op.
func (l *Loop) epochInput(ctx context.Context, id, goal string, r *run, current taskstate.RenderedBlock) (taskstate.RenderedBlock, error) {
	e := r.epoch
	if e == nil {
		return current, nil
	}
	if own, ok := e.ownNotes(goal, r, current); !ok {
		m := session.ContextDelta(e.baseline.Text, current.Text, e.number)
		seq, _, err := l.Store.AppendMessage(ctx, id, m, nil)
		if err != nil {
			return current, err
		}
		r.appendRow(seq, m)
		e.deltaSeq, e.latestText, e.shown, e.own = seq, current.Text, noteIDs(r.ts.Notes), nil
	} else if e.own = own; len(own) > 0 && e.deltaSeq < 0 {
		// The step that just ended wrote the first one.
		for i := len(r.transcript) - 1; i >= 0 && e.deltaSeq < 0; i-- {
			if r.transcript[i].Msg.Role == "assistant" {
				e.deltaSeq = r.transcript[i].Seq
			}
		}
	}
	if e.deltaSeq < 0 {
		return current, nil
	}
	return taskstate.RenderedBlock{Text: e.baseline.Text, ItemRefs: combinedEpochRefs(e.baseline.ItemRefs, current.ItemRefs)}, nil
}

// ownNotes returns the notes the run wrote since the state was last expressed: its transcript shows them
// as results of note_write. ok is false when anything else changed, a removed or rewritten note included.
func (e *runContextEpoch) ownNotes(goal string, r *run, current taskstate.RenderedBlock) (own []string, ok bool) {
	if len(e.own) == 0 && current.Text == e.latestText {
		return nil, true
	}
	rest := r.ts
	rest.Notes = nil
	for _, n := range r.ts.Notes {
		if n.By == taskstate.ByAgent && !slices.Contains(e.shown, n.ID) {
			own = append(own, n.ID)
		} else {
			rest.Notes = append(rest.Notes, n)
		}
	}
	for _, id := range e.own {
		if !slices.Contains(own, id) {
			return nil, false
		}
	}
	return own, taskstate.RenderBlock(goal, rest, r.wf).Text == e.latestText
}

func noteIDs(notes []taskstate.Note) []string {
	ids := make([]string, len(notes))
	for i, n := range notes {
		ids[i] = n.ID
	}
	return ids
}

// retireDeltas hides the Task State updates of earlier runs from this one: they amend an older block
// and would follow, and contradict, the current one.
func (r *run) retireDeltas() {
	for i := range r.transcript {
		if m := &r.transcript[i].Msg; session.IsContextDelta(*m) {
			m.Content = session.RetiredContextDelta
		}
	}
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
	c.epochSeq, c.receiptNotes = 0, false
	return c
}
