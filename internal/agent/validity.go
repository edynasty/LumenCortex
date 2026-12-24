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
}

type viewItem struct {
	after int64
	msg   protocol.Message
	refs  []string
	fence int64
}

const (
	maxViewItems = 3
	viewTimeout  = 2 * time.Second
)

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

// At the next natural cut, rebuild from the owners rather than retaining even one old snapshot.
func (v runView) at(first int64) runView {
	if v.first != first {
		v.items, v.tokens = nil, 0
	}
	v.first = first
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
		end := len(w.Messages) - int(w.LastSeq-item.after)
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
	if w.Messages[len(w.Messages)-1].Origin == protocol.OriginCompletionBlocked {
		return w.LastSeq - 1
	}
	return w.LastSeq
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
	if l.ObserveValidity == nil || !(cut || terminal || changed || moved) {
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
	if o.Text == "" {
		if n == 0 {
			return nil
		}
		o.Text = "[runtime] Earlier validity snapshots retired. Recheck before relying on prior evidence."
	}
	if n > 0 && v.items[n-1].msg.Content == o.Text {
		return nil
	}
	msg := protocol.Message{Role: "user", Content: o.Text}
	v.tokens += window.Estimate(msg)
	after := viewAnchor(w)
	refs := append(o.Refs, fmt.Sprintf("v:after:%d:%x", after, sha256.Sum256([]byte(o.Text))))
	v.items = append(slices.Clip(v.items), viewItem{after: after, msg: msg, refs: refs, fence: o.Fence})
	return nil
}

// Only a new item at the tail is independent of the prefix used to solve the bare window.
func (p *candidateProjection) tryLatest(previous runView, r *run, opts Options, m Model) {
	if len(previous.items) < 2 {
		return
	}
	latest := previous.items[len(previous.items)-1]
	if latest.after != viewAnchor(p.Window) {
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
	if len(p.view.items) > maxViewItems || input > p.UsableInput || r.spend.admitRequest(opts.Budget, m, input) != nil {
		return false
	}
	_, bound, cause := runBudgetCap(effortPlanInput{ref: m.Ref, reserve: p.Budget.Output, input: input, budget: opts.Budget, spend: r.spend, price: m.Price})
	return cause == nil && bound == ""
}
