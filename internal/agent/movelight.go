package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/validity"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// LightReader borrows the final candidate's locators. It never receives the
// transcript, tool results, provider state, note text or model-authored goals.
type LightReader func(context.Context, string, LightInput) (validity.Observation, error)

type LightInput struct {
	RunID                                           string
	FirstSeq, LastSeq, ShakeBeforeSeq, StateVersion int64
	FoldRevisions                                   []int64
	Withheld, Shaken                                []int64 // sorted physical rows, not estimates of coverage
	Paths, Symbols, Tools, Targets, StateRefs       []string
	Limit                                           int // local estimator units for the entire user-role splice
}

const (
	maxFocusKeys = 32
	retiredLight = "[Light] Earlier pointers retired. Recheck sources before use."
)

var lightRetirementTokens = window.Estimate(contextView(retiredLight))

// Keep one successful path/symbol-bearing atomic group. Use actual dispatched
// arguments, including host substitutions, not the proposed edit or tool body.
type lightFocus struct {
	seq, write            int64
	paths, symbols, tools []string
}

func addFocus(keys []string, key string) []string {
	if key == "" || len(key) > session.MaxEdgeRefBytes || len(keys) >= maxFocusKeys || slices.Contains(keys, key) {
		return keys
	}
	return append(keys, key)
}

func (r *run) focusTool(seq int64, name string, args map[string]any) {
	paths := fileTargets(name, args)
	if path, ok := args["path"].(string); ok && len(paths) == 0 && path != "" {
		paths = []string{path}
	}
	symbol, _ := args["symbol"].(string)
	if len(paths) == 0 && symbol == "" {
		return
	}
	if r.focus == nil || r.focus.seq != seq {
		r.focus = &lightFocus{seq: seq}
	}
	f := r.focus
	for _, path := range paths {
		f.paths = addFocus(f.paths, strings.TrimPrefix(path, "./"))
	}
	f.symbols = addFocus(f.symbols, symbol)
	f.tools = addFocus(f.tools, name)
	switch name {
	case "write_file", "replace_in_file", "edit_lines", "apply_patch":
		f.write = seq + 1 // repeated writes to one target may change its blob
	}
}

type lightFocusReader interface {
	LightFocus(context.Context, string, int64, int64) ([]session.LightTarget, error)
}

// Only restore the latest visible group at cold start. Raw calls describe
// proposals; shortened or structured error receipts cannot prove success.
func (r *run) resumeFocus(ctx context.Context, store Store, id string, w window.Result, withheld []int64) error {
	reader, ok := store.(lightFocusReader)
	if !ok {
		return nil
	}
	for i := len(w.Messages) - 1; i >= max(0, len(w.Messages)-maxFocusKeys); i-- {
		m := w.Messages[i]
		if w.Seqs[i] < 0 || m.Origin == protocol.OriginSteer || m.Origin == protocol.OriginTaskResult || m.Origin == protocol.OriginContextView {
			break
		}
		if m.Role != "assistant" || m.Origin != "" || len(m.ToolCalls) == 0 {
			continue
		}
		last := i + len(m.ToolCalls)
		if last >= len(w.Messages) || w.Seqs[last] != w.Seqs[i]+int64(len(m.ToolCalls)) {
			break
		}
		if j, _ := slices.BinarySearch(withheld, w.Seqs[i]); j < len(withheld) && withheld[j] <= w.Seqs[last] {
			break
		}
		targets, err := reader.LightFocus(ctx, id, w.Seqs[i], w.Seqs[last])
		if err != nil {
			return err
		}
		for _, target := range targets {
			r.focusTool(w.Seqs[i], target.Tool, map[string]any{"path": target.Path, "symbol": target.Symbol})
		}
		break
	}
	return nil
}

// The key deliberately excludes LastSeq, TaskState.Version, budget and time:
// idle answers, gate retries and housekeeping do not constitute a focus shift.
func (r *run) lightInput(p *candidateProjection, opts Options) (LightInput, [sha256.Size]byte) {
	w := p.Window
	in := LightInput{FirstSeq: w.FirstSeq, LastSeq: w.LastSeq, StateVersion: r.ts.Version, RunID: opts.RunID,
		ShakeBeforeSeq: max(r.ts.ShakeBeforeSeq, p.maintenance.shakeBefore), FoldRevisions: w.FoldRevisions,
		Shaken: w.Shaken, Withheld: opts.Withheld, StateRefs: p.StateRefs}
	// MoveLight checks the durable tip before admission. Only wire placement
	// and the envelope include the staged state update and turn boundary.
	if len(p.tail) != 0 {
		in.LastSeq = p.tail[0].Seq - 1
	}
	var write int64
	if f := r.focus; f != nil && f.seq >= w.FirstSeq {
		if start, end := w.PhysicalRange(w.IndexAfter(f.seq) - 1); start == f.seq && start == end {
			in.Paths, in.Symbols, in.Tools, write = slices.Clip(f.paths), f.symbols, f.tools, f.write
		}
	}
	if units := r.ts.WorkUnits; units != nil && units.ActiveID != "" {
		in.Targets = addFocus(in.Targets, "unit:"+units.ActiveID)
		for _, check := range units.Items[units.ActiveID].Checks {
			in.Targets = addFocus(in.Targets, "check:"+check)
		}
	}
	for _, n := range slices.Backward(r.ts.Notes) {
		if !slices.Contains(p.StateRefs, taskstate.NoteItemRef(n.ID)) &&
			!(p.ReceiptNotes && r.epoch != nil && slices.Contains(r.epoch.own, n.ID)) {
			continue
		}
		in.Targets = addFocus(in.Targets, "note:"+n.ID)
		for _, cite := range n.Sources() {
			in.Paths = addFocus(in.Paths, cite.Path)
		}
	}
	for _, c := range slices.Backward(r.ts.Claims) {
		if c.Invalidated() || c.Status == verify.ClaimRejected {
			continue
		}
		in.Targets = addFocus(in.Targets, "claim:"+c.ID)
		for _, ref := range c.Evidence {
			key, _, _ := strings.Cut(ref, "@")
			if strings.HasPrefix(key, "check:") {
				in.Targets = addFocus(in.Targets, key)
			}
		}
	}
	keys, _ := json.Marshal(struct {
		First, Shake, Write            int64
		Folds, Shaken, Withheld        []int64
		Paths, Symbols, Tools, Targets []string
	}{in.FirstSeq, in.ShakeBeforeSeq, write, w.FoldRevisions, in.Shaken, in.Withheld, in.Paths, in.Symbols, in.Tools, in.Targets})
	return in, sha256.Sum256(keys)
}

// observeLight runs after validity and only at the actual dispatch boundary.
// Empty and unchanged reads consume the frontier too, not one poll per step.
func (l *Loop) observeLight(ctx context.Context, id string, r *run, opts Options, p *candidateProjection) error {
	v, w := &p.view, p.Window
	if l.MoveLight == nil || v.sealed[viewKindLight] || (w.FirstSeq <= 0 && r.ts.WindowStartSeq <= 0 && len(w.FoldRevisions) == 0 && len(w.Shaken) == 0) {
		return nil
	}
	if opts.Resumed && !r.view.answered && r.focus == nil {
		readCtx, cancel := context.WithTimeout(ctx, viewTimeout)
		err := r.resumeFocus(readCtx, l.Store, id, w, opts.Withheld)
		cancel()
		if err != nil {
			return session.ErrValidityChanged
		}
	}
	in, key := r.lightInput(p, opts)
	if key == v.frontier {
		return nil
	}
	v.frontier = key
	v.shaken = w.Shaken
	room := min(LightCap(p.UsableInput)-v.lightTokens, ViewCap(p.UsableInput)-v.tokens)
	in.Limit = min(room-lightRetirementTokens, p.UsableInput-w.Tokens-v.tokens)
	if limit := p.maintenance.maxAfter; limit > 0 {
		in.Limit = min(in.Limit, limit-w.Tokens-v.tokens)
	}
	var o validity.Observation
	if in.Limit > 0 {
		readCtx, cancel := context.WithTimeout(ctx, viewTimeout)
		defer cancel()
		var err error
		o, err = l.MoveLight(readCtx, id, in)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return session.ErrValidityChanged
		}
	}
	latest := v.latest(viewKindLight)
	if latest >= 0 && v.items[latest].msg.Content == o.Text {
		return nil
	}
	msg := contextView(o.Text)
	cost := window.Estimate(msg)
	if room <= lightRetirementTokens || o.Text != "" && cost > in.Limit {
		v.sealed[viewKindLight] = true
		msg.Content = ""
	}
	if msg.Content == "" {
		if latest < 0 || v.items[latest].msg.Content == retiredLight {
			return nil
		}
		if room < lightRetirementTokens {
			return session.ErrValidityChanged
		}
		// Retirement introduces no sources. A negative read may legitimately
		// have no cursor; keep the cursor of the splice it retires.
		o.Fence = v.items[latest].fence
		msg.Content, cost, o.Refs = retiredLight, lightRetirementTokens, nil
	}
	v.append(viewKindLight, viewAnchor(w), msg, cost, o.Refs, o.Fence)
	return nil
}
