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

type viewKind uint8

const (
	viewKindValidity viewKind = iota
	viewKindLight
	viewKindHistory
	viewKindAdvice // provisional tail only; never carried to a later projection
	viewKinds
)

// ViewCap is the shared append ceiling; LightCap is a sublimit, not extra room.
// Both are in calibrated local estimator units, including the message wrapper.
func ViewCap(usable int) int  { return max(1536, usable/50) }
func LightCap(usable int) int { return min(2048, usable/100) }

// A view is request-only data, not transcript rows. Each observation was appended *after* the
// last complete group of an answered request. Keep its position while the window holds, so even a
// change of evidence can be expressed without rewriting the prefix a provider signed.
type runView struct {
	answered      bool
	first         int64
	tip           string
	watch         bool
	changed       bool // a new run of an existing thread, or a new decision
	moved         bool // first possible change since evidence was observed
	items         []viewItem
	tokens        int // shared, including retirement messages
	lightTokens   int
	historyTokens int
	sealed        [viewKinds]bool // wait for a natural cut, independently per owner
	frontier      [sha256.Size]byte
	shaken        []int64 // immutable window receipt IDs when Light was last projected
}

type viewItem struct {
	kind   viewKind
	after  int64
	msg    protocol.Message
	refs   []string
	anchor string // v:after: or v:light: identifies the splice, not its sources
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
	// A shell or nested action can change a cited blob without changing
	// the focused path. Recheck once, only if we actually carry a cue.
	if v.lightTokens > 0 && !v.sealed[viewKindLight] && v.items[v.latest(viewKindLight)].msg.Content != retiredLight {
		v.frontier = [sha256.Size]byte{}
	}
}

func (v runView) validityTokens() int { return v.tokens - v.lightTokens - v.historyTokens }

func (v runView) latest(kind viewKind) int {
	for i := len(v.items) - 1; i >= 0; i-- {
		if v.items[i].kind == kind {
			return i
		}
	}
	return -1
}

func (v *runView) append(kind viewKind, after int64, msg protocol.Message, cost int, refs []string, fence int64) {
	prefix := "v:after:"
	if kind == viewKindLight {
		prefix = "v:light:"
		v.lightTokens += cost
	} else if kind == viewKindHistory {
		v.historyTokens += cost
	}
	v.tokens += cost
	digest := sha256.Sum256([]byte(msg.Content))
	anchor := fmt.Sprintf("%s%d:%x", prefix, after, digest)
	if kind == viewKindLight && msg.Content == retiredLight {
		// Source-free retirement has its own tag. Leave room for a full
		// int64 sequence in the 96-byte envelope reference.
		anchor = fmt.Sprintf("v:light-retired:%d:%x", after, digest[:28])
	}
	v.items = append(slices.Clip(v.items), viewItem{kind: kind, after: after, msg: msg, refs: refs, anchor: anchor, fence: fence})
}

func (v runView) withoutLight() runView {
	if v.lightTokens+v.historyTokens == 0 {
		return v
	}
	total := v.validityTokens()
	var kept []viewItem
	if total != 0 {
		kept = make([]viewItem, 0, len(v.items)-1)
		for _, item := range v.items {
			if item.kind == viewKindValidity {
				kept = append(kept, item)
			}
		}
	}
	v.items, v.tokens, v.lightTokens, v.historyTokens = kept, total, 0, 0
	v.shaken = nil
	v.sealed[viewKindLight] = false
	return v
}

func (v *runView) revisedNote(id string) {
	if i := v.latest(viewKindValidity); i >= 0 && slices.Contains(v.items[i].refs, "v:note:"+id) {
		v.changed = true
	}
}

// A cut rebuilds observations from their owners. Even without a cut, a fold
// retires splices attached to the replaced rows, including the last result.
// A candidate must not edit the answered view in place.
func (v runView) forWindow(w window.Result) runView {
	if v.first != w.FirstSeq {
		v.first, v.items, v.tokens, v.lightTokens, v.historyTokens = w.FirstSeq, nil, 0, 0, 0
		v.sealed, v.frontier, v.shaken = [viewKinds]bool{}, [sha256.Size]byte{}, nil
		return v
	}
	if n := len(v.shaken); v.lightTokens != 0 && n > 0 && (len(w.Shaken) < n || !slices.Equal(w.Shaken[:n], v.shaken)) {
		// A repair may restore receipts without moving FirstSeq. Their
		// old cues must leave before computing the signed Echo chain.
		v = v.withoutLight()
		v.frontier = [sha256.Size]byte{}
	}
	items := v.items
	latest := [viewKinds]int{v.latest(viewKindValidity), v.latest(viewKindLight), v.latest(viewKindHistory)}
	kept := 0
	for i, item := range items {
		from, through := w.PhysicalRange(w.IndexAfter(item.after) - 1)
		if from != through || through != item.after && item.after != w.FirstSeq-1 {
			if kept == i {
				v.items = make([]viewItem, 0, len(items)-1)
				v.items = append(v.items, items[:i]...)
			}
			cost := window.Estimate(item.msg)
			v.tokens -= cost
			if item.kind == viewKindLight {
				v.lightTokens -= cost
			} else if item.kind == viewKindHistory {
				v.historyTokens -= cost
				continue
			}
			if i == latest[item.kind] {
				// Do not silently promote an older snapshot to current evidence.
				v.sealed[item.kind] = false
				if item.kind == viewKindLight {
					v.frontier = [sha256.Size]byte{}
				} else {
					v.changed, v.watch = true, false
				}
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
	if l.ObserveValidity == nil || v.sealed[viewKindValidity] || !(cut || terminal || changed || moved) {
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
	latest := v.latest(viewKindValidity)
	if latest >= 0 && v.items[latest].msg.Content == o.Text {
		return nil
	}
	msg := contextView(o.Text)
	cost := window.Estimate(msg)
	// The soft limit controls appends, never evicts a splice from a held
	// prefix. Leave space to retire stale evidence exactly once. Physical
	// capacity, spend and admission fences still take precedence.
	// A carried Light item cannot force a validity retirement: send will
	// first shed the lower-priority owner and re-price any bound Echo.
	used := v.validityTokens()
	if o.Text != "" && (used+cost+retirementTokens > ViewCap(p.UsableInput) ||
		latest >= 0 && w.Tokens+used+cost > p.UsableInput) {
		v.sealed[viewKindValidity], v.watch = true, false
		msg.Content = ""
	}
	if msg.Content == "" {
		if latest < 0 || v.items[latest].msg.Content == retiredView {
			return nil
		}
		// A source-free retirement may have no cursor. Inherit only its
		// own owner's read; a nonzero observation still constrains admission.
		if o.Fence == 0 {
			o.Fence = v.items[latest].fence
		}
		msg.Content, cost, o.Refs = retiredView, retirementTokens, nil
	}
	v.append(viewKindValidity, viewAnchor(w), msg, cost, o.Refs, o.Fence)
	return nil
}

// Only a new item at the tail is independent of the prefix used to solve the bare window.
func (p *candidateProjection) tryLatest(previous runView, r *run, opts Options, m Model) {
	if len(previous.items) < 2 {
		return
	}
	// An earlier signed prefix was cleared. Only a correction at the
	// physical tail can be reattached; never prefer Light over validity.
	after := viewAnchor(p.Window)
	for kind := viewKindValidity; kind <= viewKindLight; kind++ {
		i := previous.latest(kind)
		if i < 0 {
			continue
		}
		latest := previous.items[i]
		if latest.after != after || latest.msg.Content == retiredView || latest.msg.Content == retiredLight {
			continue
		}
		before := p.view
		cost := window.Estimate(latest.msg)
		p.view.items = append(slices.Clip(p.view.items), latest)
		p.view.tokens += cost
		if kind == viewKindLight {
			p.view.lightTokens += cost
			p.view.frontier = previous.frontier
			p.view.shaken = previous.shaken
		} else {
			p.view.watch = previous.watch
		}
		if !p.fitsView(r, opts, m) {
			p.view = before
			return
		}
	}
}

// Observations use only residual room. Do not displace a tool pair, relax a gate, downgrade effort,
// take a receipt slot or turn an affordable request into a budget exit.
func (p candidateProjection) fitsView(r *run, opts Options, m Model) bool {
	if p.view.tokens == 0 {
		return true
	}
	// Before MoveLight the validity quota governed appends only. When off,
	// a smaller U must not by itself invalidate an already signed prefix.
	if (r.lightEnabled || p.view.lightTokens+p.view.historyTokens != 0) && (p.view.tokens > ViewCap(p.UsableInput) || p.view.lightTokens > LightCap(p.UsableInput)) {
		return false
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
