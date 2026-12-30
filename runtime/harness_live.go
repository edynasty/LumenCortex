package runtime

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

const (
	harnessAnswerBytes   = 1 << 20
	harnessLiveBytes     = 128 << 10
	harnessActivityLimit = 24
	harnessActivityBytes = 4096
)

var errHarnessOutputLimit = errors.New("external agent exceeded the answer size limit")

// Owned by the tracked run. Readers get a bounded snapshot, never an update
// queue; no slow reader can block the child or lose a permission request.
type harnessTurn struct {
	dir, remoteID, checkout       string
	worktree                      bool
	peer                          *harnessPeer // accessed only by the turn owner
	saved, settings               []HarnessSetting
	prompt                        []map[string]any
	streamThought, persistThought bool
	onDelta                       func(protocol.StreamDelta)
	onActivity                    func(HarnessActivity)
	approve                       func(context.Context, HarnessPermission) string

	mu            sync.Mutex
	view          HarnessView
	text, thought strings.Builder
	decision      chan string
}

func (e *Engine) harnessTurn(id string) *harnessTurn {
	e.runsMu.Lock()
	defer e.runsMu.Unlock()
	if run := e.runs[id]; run != nil {
		return run.harness
	}
	return nil
}

func (e *Engine) HarnessState(ctx context.Context, id string) (HarnessView, error) {
	if err := e.HostSessionAccess(ctx, id); err != nil {
		return HarnessView{}, err
	}
	if _, _, trusted, err := config.ReadCheckSettings(e.workspace); err != nil || !trusted {
		e.InvalidateHarnesses()
		return HarnessView{}, ErrUntrustedWorkspace
	}
	if t := e.harnessTurn(id); t != nil {
		t.mu.Lock()
		defer t.mu.Unlock()
		return t.snapshotLocked(), nil
	}
	row, err := e.store.Get(ctx, id)
	if err != nil {
		return HarnessView{}, err
	}
	name := row.Executor.Harness
	if !externalHarness(name) {
		return HarnessView{}, ErrHostIntentUnsupported
	}
	status := row.Status
	if status == "created" {
		status = "idle"
	}
	info := e.cachedHarness(id, row.RunEpoch)
	return HarnessView{Harness: name, RunID: row.CurrentRunID, Status: status, Version: info.Version,
		ConfigOptions: cloneHarnessOptions(info.ConfigOptions), Settings: storedHarnessSettings(row.Executor.Settings)}, nil
}

func cloneHarnessOptions(options []HarnessOption) []HarnessOption {
	out := slices.Clone(options)
	for i := range out {
		out[i].Options = slices.Clone(out[i].Options)
	}
	return out
}

func (t *harnessTurn) snapshotLocked() HarnessView {
	v := t.view
	v.Text = harnessTail(diag.MaskSecrets(t.text.String()), harnessLiveBytes)
	if t.streamThought {
		v.Thought = harnessPrefix(diag.MaskSecrets(t.thought.String()), session.MaxDisplayThoughtBytes)
	}
	v.Activities = slices.Clone(v.Activities)
	v.ConfigOptions = cloneHarnessOptions(v.ConfigOptions)
	v.Settings = slices.Clone(v.Settings)
	if v.Permission != nil {
		p := *v.Permission
		p.Options = slices.Clone(p.Options)
		v.Permission = &p
	}
	return v
}

func (t *harnessTurn) end(status string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.view.Status = status
	t.view.Permission, t.decision = nil, nil
	t.text.Reset()
	t.thought.Reset()
}

func (t *harnessTurn) delta(d protocol.StreamDelta) {
	if t.onDelta != nil {
		d.RequestID = t.view.RunID
		t.onDelta(d)
	}
}

func (t *harnessTurn) appendText(s string) bool {
	t.mu.Lock()
	if len(s) > harnessAnswerBytes-t.text.Len() {
		t.mu.Unlock()
		return false
	}
	t.text.WriteString(s)
	t.mu.Unlock()
	t.delta(protocol.StreamDelta{Text: s})
	return true
}

func (t *harnessTurn) appendThought(s string) {
	if !t.streamThought && !t.persistThought {
		return
	}
	t.mu.Lock()
	s = harnessPrefix(s, session.MaxDisplayThoughtBytes-t.thought.Len())
	t.thought.WriteString(s)
	t.mu.Unlock()
	if t.streamThought && s != "" {
		t.delta(protocol.StreamDelta{Thought: s})
	}
}

func harnessPrefix(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}

func harnessTail(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	start := len(text) - limit
	for start < len(text) && !utf8.RuneStart(text[start]) {
		start++
	}
	return "…" + text[start:]
}

func (t *harnessTurn) activity(update HarnessActivity) {
	update.Text = harnessTail(diag.MaskSecrets(update.Text), harnessActivityBytes)
	update.Title = harnessTail(diag.MaskSecrets(update.Title), 512)
	if t.onActivity != nil {
		// Forward the bounded patch, not the accumulated output. Never hold
		// the live-view lock while a slow client is draining its transport.
		t.onActivity(update)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	items := t.view.Activities
	// Tool updates are patches; the first frame may be the only one with a
	// title, while output may arrive over multiple subsequent updates.
	for i := len(items) - 1; i >= 0; i-- {
		old := &items[i]
		if old.ID != update.ID || old.ID == "" || !(old.Kind == update.Kind || old.Kind == "tool_call" && update.Kind == "tool_call_update") {
			continue
		}
		if update.Kind == "diff" && old.Title != update.Title {
			continue // one edit call may update multiple files
		}
		if update.Title != "" {
			old.Title = update.Title
		}
		if update.Status != "" {
			old.Status = update.Status
		}
		if update.Text != "" {
			if update.Kind == "tool_call_update" {
				old.Text = harnessTail(old.Text+update.Text, harnessActivityBytes)
			} else {
				old.Text = update.Text
			}
		}
		return
	}
	if len(items) == harnessActivityLimit {
		items = slices.Delete(items, 0, 1)
	}
	t.view.Activities = append(items, update)
}

func harnessChoice(p HarnessPermission, option string) bool {
	return option == "" || slices.ContainsFunc(p.Options, func(o HarnessPermissionOption) bool {
		return o.OptionID == option && (o.Kind == "allow_once" || o.Kind == "reject_once" || o.Kind == "allow_always" || o.Kind == "reject_always")
	})
}

func (t *harnessTurn) permission(ctx context.Context, p HarnessPermission) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if t.approve != nil {
		answer := t.approve(ctx, p)
		if ctx.Err() == nil && harnessChoice(p, answer) {
			return answer
		}
		return ""
	}
	decision := make(chan string, 1)
	t.mu.Lock()
	t.view.Permission, t.decision = &p, decision
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		t.view.Permission, t.decision = nil, nil
		t.mu.Unlock()
	}()
	select {
	case <-ctx.Done():
		return ""
	case answer := <-decision:
		return answer
	}
}

// AnswerHarnessPermission consumes a single pending option. The display
// label, option kind, session id or a previous answer alone grants nothing.
func (e *Engine) AnswerHarnessPermission(ctx context.Context, id, runID, permissionID, optionID string) (HarnessView, error) {
	if err := e.HostSessionAccess(ctx, id); err != nil {
		return HarnessView{}, err
	}
	if _, err := e.trustedHarnessConfig(); err != nil {
		e.InvalidateHarnesses()
		return HarnessView{}, err
	}
	t := e.harnessTurn(id)
	if t == nil || t.view.RunID != runID {
		return HarnessView{}, session.ErrRunSuperseded
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	p := t.view.Permission
	if t.view.Status != agent.StatusRunning || p == nil || p.ID != permissionID || !harnessChoice(*p, optionID) {
		return HarnessView{}, ErrApprovalStale
	}
	if err := ctx.Err(); err != nil {
		return HarnessView{}, err
	}
	t.decision <- optionID
	t.view.Permission, t.decision = nil, nil
	return t.snapshotLocked(), nil
}
