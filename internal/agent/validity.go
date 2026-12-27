package agent

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// A view is request-only data, not transcript rows. Each observation was appended *after* the
// last complete group of an answered request. Keep its position while the window holds, so even a
// change of evidence can be expressed without rewriting the prefix a provider signed.
type runView struct {
	answered bool
	first    int64
	tip      string
	watch    bool
	changed  bool // a new run of an existing thread, or a new decision
	moved    bool // first possible change since evidence was observed
	items    []viewItem
	tokens   int
	sealed   bool // retired at the soft limit; wait for a natural cut
}

type viewItem struct {
	after  int64
	msg    protocol.Message
	refs   []string
	anchor string // v:after:<seq>:<digest> identifies this splice, not its sources
	fence  int64
}

const (
	viewTimeout = 2 * time.Second
	retiredView = "[runtime] Earlier validity snapshots retired. Recheck before relying on prior evidence."
)

func contextView(text string) protocol.Message {
	return protocol.Message{Role: "user", Origin: protocol.OriginContextView, Content: text}
}

var retirementTokens = window.Estimate(contextView(retiredView))

func (v *runView) mutation() {
	if v.watch {
		v.moved, v.watch = true, false
	}
}

func (v *runView) revisedNote(id string) {
	if n := len(v.items); n != 0 && slices.Contains(v.items[n-1].refs, "v:note:"+id) {
		v.changed = true
	}
}

// A cut rebuilds observations from their owners. Even without a cut, a fold
// retires splices attached to the replaced rows, including the last result.
// A candidate must not edit the answered view in place.
func (v runView) forWindow(w window.Result) runView {
	if v.first != w.FirstSeq {
		v.first, v.items, v.tokens, v.sealed = w.FirstSeq, nil, 0, false
		return v
	}
	items := v.items
	kept := 0
	for i, item := range items {
		from, through := w.PhysicalRange(w.IndexAfter(item.after) - 1)
		if from != through || through != item.after && item.after != w.FirstSeq-1 {
			if kept == i {
				v.items = make([]viewItem, 0, len(items)-1)
				v.items = append(v.items, items[:i]...)
			}
			v.tokens -= window.Estimate(item.msg)
			if i == len(items)-1 {
				// Do not silently promote an older snapshot to current evidence.
				v.changed, v.sealed, v.watch = true, false, false
			}
			continue
		}
		if kept != i {
			v.items = append(v.items, item)
		}
		kept++
	}
	return v
}

// wire expands only at the adapter boundary and when checking a prefix-bound echo. The physical
// window remains the sole input to notice admission, repair, capacity retry and seq exposure.
func (v runView) wire(w window.Result, echo []protocol.Echo) ([]protocol.Message, []protocol.Echo) {
	if len(v.items) == 0 {
		return w.Messages, echo
	}
	messages := make([]protocol.Message, 0, len(w.Messages)+len(v.items))
	var echoes []protocol.Echo
	if echo != nil {
		echoes = make([]protocol.Echo, 0, cap(messages))
	}
	from := 0
	for _, item := range v.items {
		end := w.IndexAfter(item.after)
		messages = append(messages, w.Messages[from:end]...)
		messages = append(messages, item.msg)
		if echo != nil {
			echoes = append(echoes, echo[from:end]...)
			echoes = append(echoes, protocol.Echo{})
		}
		from = end
	}
	if echo != nil {
		echoes = append(echoes, echo[from:]...)
	}
	return append(messages, w.Messages[from:]...), echoes
}

// A gate correction is the next instruction, not ordinary history. Leave it last. The row
// immediately before it closes a complete group, so this cannot split a call from its results.
func viewAnchor(w window.Result) int64 {
	i := len(w.Messages) - 1
	if i >= 0 && w.Messages[i].Origin == protocol.OriginCompletionBlocked {
		i--
	}
	_, through := w.PhysicalRange(i)
	if through < 0 {
		return w.FirstSeq - 1 // the correction is the only transcript group
	}
	return through
}

// A repeated dropped count is not a cut. Never poll git on ordinary model steps or candidate
// previews. A fresh verdict, terminal frontier or cut arms at most one additional edit observation.
func (l *Loop) observeView(ctx context.Context, id string, r *run, p *candidateProjection) error {
	v := &p.view
	w := p.Window
	cut := w.FirstSeq > r.ts.WindowStartSeq && (!v.answered || r.view.first != w.FirstSeq)
	terminal := v.tip != r.notices.TerminalID
	v.tip, v.answered = r.notices.TerminalID, true
	changed, moved := v.changed, v.moved
	v.changed, v.moved = false, false
	if l.ObserveValidity == nil || v.sealed || !(cut || terminal || changed || moved) {
		return nil
	}
	readCtx, cancel := context.WithTimeout(ctx, viewTimeout)
	defer cancel()
	o, err := l.ObserveValidity(readCtx, id, r.ts.Version)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, session.ErrFenced) {
		return err
	}
	if err != nil {
		// An optional observation may drift, time out or exceed its input bound. Do not present
		// the previous cut as a substitute, nor pass through diagnostic text.
		return session.ErrValidityChanged
	}
	v.watch = o.Watch && (cut || terminal || changed)
	n := len(v.items)
	if n > 0 && v.items[n-1].msg.Content == o.Text {
		return nil
	}
	msg := contextView(o.Text)
	cost := window.Estimate(msg)
	// The soft limit controls appends, never evicts a splice from a held
	// prefix. Leave space to retire stale evidence exactly once. Physical
	// capacity, spend and admission fences still take precedence.
	if o.Text != "" && (v.tokens+cost+retirementTokens > max(1536, p.UsableInput/50) ||
		n > 0 && w.Tokens+v.tokens+cost > p.UsableInput) {
		v.sealed, v.watch = true, false
		msg.Content = ""
	}
	if msg.Content == "" {
		if n == 0 || v.items[n-1].msg.Content == retiredView {
			return nil
		}
		msg.Content, cost, o.Refs = retiredView, retirementTokens, nil
	}
	v.tokens += cost
	after := viewAnchor(w)
	anchor := fmt.Sprintf("v:after:%d:%x", after, sha256.Sum256([]byte(msg.Content)))
	v.items = append(slices.Clip(v.items), viewItem{after: after, msg: msg, refs: o.Refs, anchor: anchor, fence: o.Fence})
	return nil
}

// Only a new item at the tail is independent of the prefix used to solve the bare window.
func (p *candidateProjection) tryLatest(previous runView, r *run, opts Options, m Model) {
	if len(previous.items) < 2 {
		return
	}
	latest := previous.items[len(previous.items)-1]
	if latest.after != viewAnchor(p.Window) || latest.msg.Content == retiredView {
		return
	}
	bare := p.view
	p.view.items = []viewItem{latest}
	p.view.tokens = window.Estimate(latest.msg)
	p.view.watch = previous.watch
	if !p.fitsView(r, opts, m) {
		p.view = bare
	}
}

// Observations use only residual room. Do not displace a tool pair, relax a gate, downgrade effort,
// take a receipt slot or turn an affordable request into a budget exit.
func (p candidateProjection) fitsView(r *run, opts Options, m Model) bool {
	if p.view.tokens == 0 {
		return true
	}
	input := p.Window.Tokens + p.view.tokens
	// A cut can itself trigger a fresh observation. It can spend only the
	// headroom left after the cut's watermark and net savings requirements.
	if limit := p.maintenance.maxAfter; limit > 0 && input > limit {
		return false
	}
	if input > p.UsableInput || r.spend.admitRequest(opts.Budget, m, input) != nil {
		return false
	}
	_, bound, cause := runBudgetCap(effortPlanInput{ref: m.Ref, reserve: p.Budget.Output, input: input, budget: opts.Budget, spend: r.spend, price: m.Price})
	return cause == nil && bound == ""
}
