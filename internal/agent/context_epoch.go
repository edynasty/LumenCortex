package agent

import (
	"context"
	"slices"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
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
	refresh    bool  // a fold replaced in-epoch receipts, not the state they witnessed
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
	r.epoch = &runContextEpoch{number: opts.RecoveryOwner.Epoch}
	r.epoch.reset(taskstate.RenderBlock(goal, ts, wf), ts.Notes)
	return nil
}

func (e *runContextEpoch) reset(block taskstate.RenderedBlock, notes []taskstate.Note) {
	*e = runContextEpoch{number: e.number, baseline: block, latestText: block.Text, shown: noteIDs(notes), deltaSeq: -1}
}

// A cut past the required receipt/update forced projectEpoch to send the current
// state. Hold that head, not the obsolete one, for subsequent writes. Only an
// accepted answer can do this; candidate previews and rejected retries cannot.
func (r *run) advanceEpoch(answered window.Result, current taskstate.RenderedBlock) {
	e := r.epoch
	if e == nil || e.deltaSeq < 0 || answered.FirstSeq <= e.deltaSeq {
		return
	}
	// An expanded window must not apply old edits to their replacement. The
	// store keeps the original rows; only the live projection changes.
	r.transcript = retireDeltas(r.transcript)
	e.reset(current, r.ts.Notes)
}

// epochInput keeps the Task State message of a window byte-identical while it holds what changed
// since: the results of the run's own note_write calls, and an update row appended for anything else.
// Rechecking the same input is a no-op.
func (l *Loop) epochInput(ctx context.Context, id, goal string, r *run, current taskstate.RenderedBlock) (taskstate.RenderedBlock, error) {
	e := r.epoch
	if e == nil {
		return current, nil
	}
	if own, ok := e.ownNotes(goal, r, current); !ok || e.refresh {
		m := session.ContextDelta(e.baseline.Text, current.Text, e.number)
		seq, _, err := l.Store.AppendMessage(ctx, id, m, nil)
		if err != nil {
			return current, err
		}
		r.appendRow(seq, m)
		e.deltaSeq, e.latestText, e.shown, e.own = seq, current.Text, noteIDs(r.ts.Notes), nil
		e.refresh = false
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

// wrote records a note the run just wrote. Its result stays in the transcript, so a note gone before the
// next request (a host edit removed or displaced it) still needs an update row.
func (e *runContextEpoch) wrote(id string) {
	if e != nil && !slices.Contains(e.shown, id) && !slices.Contains(e.own, id) {
		e.own = append(e.own, id)
	}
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

// retireDeltas returns transcript with its Task State updates retired: they amend another block than the
// one they would now follow, and contradict it.
func retireDeltas(transcript []window.Entry) []window.Entry {
	out := transcript
	for i, row := range transcript {
		if !session.IsContextDelta(row.Msg) {
			continue
		}
		if &out[0] == &transcript[0] {
			out = slices.Clone(transcript)
		}
		out[i].SetContent(session.RetiredContextDelta)
	}
	return out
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

// keepsEpoch reports whether w holds every row the state needs beside it.
func (c canonicalStepInput) keepsEpoch(w window.Result) bool {
	return c.epochSeq == 0 || w.FirstSeq <= c.epochSeq-1 && c.epochSeq-1 <= w.LastSeq
}

// epochFallback is the input of a request that cannot hold the state together with the rows it needs: the
// current block, as the baseline alone is not a faithful projection. Its transcript must be retired
// (retireDeltas).
func epochFallback(c canonicalStepInput) canonicalStepInput {
	c.State = protocol.Message{Role: "user", Content: c.current.Text}
	c.StateRefs = c.current.ItemRefs
	c.epochSeq, c.receiptNotes = 0, false
	return c
}
