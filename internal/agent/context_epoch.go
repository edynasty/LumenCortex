package agent

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

type contextEpochStore interface {
	LoadContextEpoch(context.Context, string) (session.ContextEpoch, error)
	AppendAnchoredAnswer(context.Context, string, string, protocol.Message, string, *protocol.Usage, int64) (int64, error)
}

type runContextEpoch struct {
	baseline    taskstate.RenderedBlock
	fromSeq     int64  // inclusive; earlier updates refer to a different physical head
	priorRoute  string // compare at candidate selection, not with the configured primary
	deltaTokens int    // cumulative cost of live updates in local estimator units
	// The last update supersedes earlier updates, but the wire retains all their bytes.
	// Only a visible, paired receipt after that update can express an additional note.
	latestText string
	shown      []string
	own        []string
	refresh    bool  // a fold replaced in-epoch receipts, not the state they witnessed
	deltaSeq   int64 // the first row the head needs beside it, -1 when it needs none
	number     int64
}

func (l *Loop) openContextEpoch(ctx context.Context, id, goal string, r *run, opts Options) error {
	s, ok := l.Store.(contextEpochStore)
	if !ok {
		return nil
	}
	pin, err := s.LoadContextEpoch(ctx, id)
	if err != nil {
		return err
	}
	ts := pin.State
	wf, err := ts.RestoreWorkflow()
	if err != nil {
		return err
	}
	r.epoch = &runContextEpoch{number: opts.RecoveryOwner.Epoch}
	r.epoch.reset(taskstate.RenderBlock(goal, ts, wf), ts.Notes, pin.FromSeq)
	r.epoch.priorRoute = pin.Route
	return nil
}

func (e *runContextEpoch) reset(block taskstate.RenderedBlock, notes []taskstate.Note, from int64) {
	*e = runContextEpoch{number: e.number, baseline: block, fromSeq: from, latestText: block.Text, shown: noteIDs(notes), deltaSeq: -1}
}

// Reconstruct from the authorized, physically retained suffix, never the raw rows
// behind a fold, a shake or a source fence. Do this once on Start, not on a
// speculative reload while activating a new fold in the same Run.
func (r *run) restoreEpoch(goal string) {
	e := r.epoch
	if e == nil || e.priorRoute == "" {
		return
	}
	var update protocol.Message
	start := len(r.transcript)
	for i, row := range r.transcript {
		if row.Seq < e.fromSeq {
			continue
		}
		start = min(start, i)
		if session.IsContextDelta(row.Msg) {
			update, e.deltaSeq, start = row.Msg, row.Seq, i+1
			e.deltaTokens += row.MessageTokens()
		}
	}
	if r.lastUpdate > e.deltaSeq+1 {
		// An unavailable receipt or update may be reclaimed by a later fold.
		// Restate even a return to the original block before that can happen.
		e.refresh = true
		return
	}
	// Walk backwards: a later write supersedes an earlier receipt for the
	// same id. Only the assistant of the actual atomic group can witness it.
	for end := len(r.transcript); end > start; {
		i := end - 1
		for i > start && r.transcript[i].Msg.Role == "tool" {
			i--
		}
		group := r.transcript[i:end]
		end = i
		if group[0].Msg.Role != "assistant" || len(group) == 1 {
			continue
		}
		for _, row := range slices.Backward(group[1:]) {
			m := row.Msg
			if m.Name != toolNoteWrite || m.Origin != "" || !slices.ContainsFunc(group[0].Msg.ToolCalls, func(c protocol.ToolCall) bool {
				return c.ID == m.ToolCallID && ExecutionName(c) == toolNoteWrite
			}) {
				continue
			}
			// A time report or hook feedback may follow the first JSON object.
			var result struct{ Note taskstate.Note }
			if json.NewDecoder(strings.NewReader(m.Content)).Decode(&result) != nil || result.Note.ID == "" || slices.Contains(e.own, result.Note.ID) {
				continue
			}
			n := result.Note
			if !slices.ContainsFunc(r.ts.Notes, func(live taskstate.Note) bool {
				return live.ID == n.ID && live.By == taskstate.ByAgent && n.By == live.By && live.Text == n.Text &&
					live.At.Equal(n.At) && slices.Equal(live.Cites, n.Cites) && live.From == n.From && slices.Equal(live.Review, n.Review)
			}) {
				e.refresh = true // removed, rewritten or displaced even if the block reverted
				return
			}
			e.own = append(e.own, n.ID)
			e.deltaSeq = minPositiveSeq(e.deltaSeq, group[0].Seq)
		}
	}
	// Extended receipt refs use Task State order, not reverse transcript order.
	if len(e.own) > 1 {
		ids := make([]string, 0, len(e.own))
		for _, n := range r.ts.Notes {
			if slices.Contains(e.own, n.ID) {
				ids = append(ids, n.ID)
			}
		}
		e.own = ids
	}
	if update.Content == "" {
		// An ordinary host edit can be undone at BeforeModelCall. Leave the
		// original expression intact so the final input can cancel the proposal.
		return
	}
	rest := e.withoutReceipts(r.ts)
	expressed := taskstate.Render(goal, rest, r.wf)
	if !session.MatchesContextDelta(update, e.baseline.Text, expressed) {
		e.refresh = true
		return
	}
	e.latestText, e.shown = expressed, noteIDs(rest.Notes)
}

// Only the accepted projection can promote a head. Its shorter retired updates
// may have let the window expand back *over* the row that forced the fallback.
func (r *run) advanceEpoch(answered attempt, seq int64) {
	if r.epoch == nil {
		return
	}
	r.epoch.priorRoute = ""
	if answered.reanchor {
		r.transcript = retireDeltas(r.transcript)
		r.epoch.reset(answered.currentState, r.ts.Notes, seq)
	}
}

// bindEpoch describes both possible heads. An update is priced like a physical
// row but owns no sequence or expression state until its admission commits.
// An inbox edit replaces (or cancels) the proposal, never an admitted row.
func (c *canonicalStepInput) bindEpoch(r *run, goal string, current taskstate.RenderedBlock) {
	c.State = protocol.Message{Role: "user", Content: current.Text}
	c.StateRefs, c.current = current.ItemRefs, current
	c.pending, c.epochSeq, c.receiptNotes = nil, 0, false
	e := r.epoch
	if e == nil {
		return
	}
	if e.refresh || !e.expresses(goal, r, current) {
		c.pending = &window.Entry{Msg: session.ContextDelta(e.baseline.Text, current.Text, e.number)}
		c.pending.CacheText()
		c.epochSeq = nextTranscriptSeq(r.transcript) + 1
	} else if e.deltaSeq >= 0 {
		c.epochSeq, c.receiptNotes = e.deltaSeq+1, len(e.own) != 0
	} else {
		return
	}
	c.State.Content = e.baseline.Text
	c.StateRefs = combinedEpochRefs(e.baseline.ItemRefs, current.ItemRefs)
}

// Even an unanswered attempt can have exposed its physical suffix. Publish it
// once on admission, not on answer; only advanceEpoch may promote the head.
func (c *canonicalStepInput) admittedDelta(r *run, seq int64) {
	e := r.epoch
	e.deltaSeq, e.latestText, e.shown = seq, c.current.Text, noteIDs(r.ts.Notes)
	e.own, e.refresh = nil, false
	e.deltaTokens += c.pending.MessageTokens()
	c.epochSeq, c.pending = seq+1, nil
}

// wrote records a note the run just wrote. Its result stays in the transcript, so a note gone before the
// next request (a host edit removed or displaced it) still needs an update row.
func (e *runContextEpoch) wrote(id string, rows []window.Entry) {
	if e == nil || slices.Contains(e.shown, id) || slices.Contains(e.own, id) {
		return
	}
	e.own = append(e.own, id)
	if e.deltaSeq < 0 {
		// Capture the issuing group at write time, before unrelated steps.
		for _, row := range slices.Backward(rows) {
			if row.Msg.Role == "assistant" {
				e.deltaSeq = row.Seq
				return
			}
			if row.Msg.Role != "tool" {
				break
			}
		}
		e.refresh = true
	}
}

func (e *runContextEpoch) withoutReceipts(ts taskstate.State) taskstate.State {
	if len(e.own) > 0 {
		ts.Notes = slices.DeleteFunc(slices.Clone(ts.Notes), func(n taskstate.Note) bool {
			return n.By == taskstate.ByAgent && slices.Contains(e.own, n.ID)
		})
	}
	return ts
}

func (e *runContextEpoch) expresses(goal string, r *run, current taskstate.RenderedBlock) bool {
	if len(e.own) == 0 {
		return current.Text == e.latestText
	}
	rest := e.withoutReceipts(r.ts)
	return len(rest.Notes)+len(e.own) == len(r.ts.Notes) && taskstate.Render(goal, rest, r.wf) == e.latestText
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

// Compare the inherited route against the actual candidate, including cache
// refusals and unpriced caching under a hard spending ceiling. Within a Run the
// ordinary retry/failover path retains its frozen head until pressure or a cut.
func (r *run) preferNewHead(m Model, opts Options, usable int, pending *window.Entry) bool {
	e := r.epoch
	cost := e.deltaTokens
	if pending != nil {
		cost += pending.MessageTokens()
	}
	if cost >= max(2048, usable/8) {
		return true
	}
	if e.priorRoute == "" {
		return false
	}
	route := m.WireRouteDigest()
	return route != e.priorRoute || m.disablePromptCache(opts) ||
		r.refusals[session.OptionRefusal{Route: route, Reason: protocol.ReasonCacheUnsupported}]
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
	c.pending, c.epochSeq, c.receiptNotes = nil, 0, false
	return c
}
