package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"unicode"

	"github.com/edynasty/LumenCortex/pluginapi"
)

var (
	ErrPluginSnapshotExpired = errors.New("plugin data snapshot expired")
	ErrPluginActionUnknown   = errors.New("plugin action outcome unknown")
	ErrPluginParams          = errors.New("invalid plugin parameters")
	errPluginInvocation      = errors.New("plugin invocation failed")
)

type pluginContribution struct {
	pluginapi.DeclarativeContribution
	reason string
}

// PluginContribution is a detached catalog row. A declaration is not
// permission to invoke an action, even when the contribution is available.
type PluginContribution struct {
	PluginID           string
	InstanceGeneration uint64
	pluginapi.DeclarativeContribution
	Available bool
	Reason    string
}

type PluginActionRef struct {
	PluginID           string
	InstanceGeneration uint64
	ContributionID     string
	ActionID           string
}

// PluginDataSnapshot retains only the revision, size and the registry's
// invalidation epoch. No plugin rows, arguments or cursors are cached.
type PluginDataSnapshot struct {
	Revision uint64
	Total    int
	Epoch    uint64
}

func (r *PluginRegistry) registerContributions(p *pluginEntry) error {
	c, ok := p.plugin.(pluginapi.DeclarativeContributor)
	if !ok {
		return ErrPluginCapability
	}
	var descriptors []pluginContribution
	err, _, _ := r.runBounded(context.Background(), p, "contributions", func(ctx context.Context) error {
		src, err := c.DeclarativeContributions(ctx)
		if err != nil || len(src) > 64 {
			return ErrPluginCapability
		}
		seen := make(map[string]bool, len(src))
		for _, d := range src {
			if !pluginIDPattern.MatchString(d.ID) || seen[d.ID] {
				return ErrPluginCapability
			}
			seen[d.ID] = true
			descriptors = append(descriptors, validateContribution(d))
		}
		return nil
	})
	if err != nil {
		return ErrPluginCapability
	}
	slices.SortFunc(descriptors, func(a, b pluginContribution) int { return strings.Compare(a.ID, b.ID) })
	p.contributions = descriptors
	return nil
}

func validateContribution(d pluginapi.DeclarativeContribution) pluginContribution {
	c := pluginContribution{DeclarativeContribution: d}
	c.Actions = nil
	switch d.Renderer {
	case "table", "key_value", "status_list":
	default:
		c.Renderer, c.reason = "", "unsupported_renderer"
		return c
	}
	if d.ContributionAPIVersion != pluginapi.ContributionAPIVersion ||
		d.RequiredContributionVersion < 1 || d.RequiredContributionVersion > pluginapi.ContributionAPIVersion {
		c.reason = "unsupported_contribution_version"
	}
	c.Actions = validatedPluginActions(d.Actions)
	if len(c.Actions) == 0 {
		c.reason = "invalid_actions"
	}
	return c
}

func validatedPluginActions(actions []pluginapi.DeclarativeAction) []pluginapi.DeclarativeAction {
	if len(actions) > 64 {
		return nil
	}
	out := slices.Clone(actions)
	slices.SortFunc(out, func(a, b pluginapi.DeclarativeAction) int { return strings.Compare(a.ID, b.ID) })
	for i, a := range out {
		if !pluginIDPattern.MatchString(a.ID) || (i > 0 && out[i-1].ID == a.ID) {
			return nil
		}
		switch a.Kind {
		case pluginapi.DeclarativeDataKind:
			if len(a.Parameters) != 0 {
				return nil
			}
		case pluginapi.DeclarativeActionKind:
			if len(a.Parameters) > 64 {
				return nil
			}
		default:
			return nil
		}
		params := slices.Clone(a.Parameters)
		slices.Sort(params)
		for j, name := range params {
			if !pluginIDPattern.MatchString(name) || (j > 0 && params[j-1] == name) {
				return nil
			}
		}
		out[i].Parameters = params
	}
	return out
}

func (e *Engine) HostPluginsDeclarativeCatalog() []PluginContribution {
	r := e.plugins
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := []PluginContribution{}
	for _, id := range r.sortedIDsLocked() {
		p := r.plugins[id]
		if !r.runningLocked(p) {
			continue
		}
		for _, c := range p.contributions {
			d := c.DeclarativeContribution
			d.Actions = slices.Clone(d.Actions)
			for i := range d.Actions {
				d.Actions[i].Parameters = nil
			}
			reason := c.reason
			if r.stateErr != nil {
				reason = "plugin_state_unavailable"
			}
			out = append(out, PluginContribution{
				PluginID: id, InstanceGeneration: p.instanceGeneration, DeclarativeContribution: d,
				Available: reason == "", Reason: reason,
			})
		}
	}
	return out
}

// Resolve the complete registered target before disclosing a stale epoch.
// Nothing in the request can select a Go method, renderer or script.
func (r *PluginRegistry) actionLocked(ref PluginActionRef, kind string) (*pluginEntry, pluginapi.DeclarativeAction, error) {
	p := r.plugins[ref.PluginID]
	if p != nil {
		for _, c := range p.contributions {
			if c.ID != ref.ContributionID {
				continue
			}
			if c.reason != "" || r.stateErr != nil {
				return nil, pluginapi.DeclarativeAction{}, ErrPluginCapability
			}
			for _, a := range c.Actions {
				if a.ID != ref.ActionID {
					continue
				}
				if a.Kind != kind {
					return nil, pluginapi.DeclarativeAction{}, ErrPluginCapability
				}
				if !r.runningLocked(p) || p.instanceGeneration != ref.InstanceGeneration {
					return nil, pluginapi.DeclarativeAction{}, ErrPluginStale
				}
				return p, a, nil
			}
		}
	}
	return nil, pluginapi.DeclarativeAction{}, ErrPluginNotFound
}

func (p *pluginEntry) snapshotLocked(ref PluginActionRef) PluginDataSnapshot {
	s := p.snapshots[ref]
	s.Epoch = p.dataEpoch
	return s
}

// HostCheckPluginAction is the side-effect-free pin used at admission and
// delivery. Dispatch checks the same target again while acquiring its lease.
func (e *Engine) HostCheckPluginAction(ref PluginActionRef) error {
	r := e.plugins
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, _, err := r.actionLocked(ref, pluginapi.DeclarativeActionKind)
	return err
}

// HostPluginDataSnapshot is a read-only pin for cursor verification and the
// final delivery check. Neither path calls a plugin.
func (e *Engine) HostPluginDataSnapshot(ref PluginActionRef) (PluginDataSnapshot, error) {
	r := e.plugins
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, _, err := r.actionLocked(ref, pluginapi.DeclarativeDataKind)
	if err != nil {
		return PluginDataSnapshot{}, err
	}
	return p.snapshotLocked(ref), nil
}

// HostPluginData resumes only a position already authenticated by the host.
// The plugin must acknowledge the exact offset, revision and snapshot size.
func (e *Engine) HostPluginData(ctx context.Context, ref PluginActionRef, pin PluginDataSnapshot, offset, limit int) ([]map[string]string, PluginDataSnapshot, error) {
	if limit < 1 || limit > 200 || offset < 0 || (offset > 0 && (pin.Revision == 0 || offset >= pin.Total)) {
		return nil, PluginDataSnapshot{}, ErrPluginParams
	}
	r := e.plugins
	r.mu.Lock()
	p, _, err := r.actionLocked(ref, pluginapi.DeclarativeDataKind)
	if err == nil && pin != p.snapshotLocked(ref) {
		err = ErrPluginSnapshotExpired
	}
	if err != nil {
		r.mu.Unlock()
		return nil, PluginDataSnapshot{}, err
	}
	lease, err := r.leaseLocked(p)
	r.mu.Unlock()
	if err != nil {
		return nil, PluginDataSnapshot{}, err
	}
	req := pluginapi.DeclarativeDataRequest{
		ContributionID: ref.ContributionID, ActionID: ref.ActionID, Offset: offset, Limit: limit,
	}
	if offset > 0 {
		req.Snapshot = pin.Revision
	}
	var rows []map[string]string
	var next PluginDataSnapshot
	err = lease.call(ctx, "declarative_data", true, func(callCtx context.Context) error {
		page, err := p.plugin.(pluginapi.DeclarativeContributor).DeclarativeData(callCtx, req)
		if err != nil {
			return errPluginInvocation
		}
		if page.Snapshot == 0 || page.Snapshot < pin.Revision ||
			(offset != 0 && page.Snapshot != pin.Revision) || (page.Snapshot == pin.Revision && page.Total != pin.Total) {
			return ErrPluginSnapshotExpired
		}
		if page.Offset != offset || page.Total < offset || len(page.Rows) != min(limit, page.Total-offset) {
			return errPluginInvocation
		}
		next = PluginDataSnapshot{Revision: page.Snapshot, Total: page.Total, Epoch: pin.Epoch}
		rows, err = pluginRows(callCtx, page.Rows)
		return err
	})
	if err != nil {
		return nil, PluginDataSnapshot{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, PluginDataSnapshot{}, err
	}
	if !r.runningLocked(p) || p.instanceGeneration != ref.InstanceGeneration {
		return nil, PluginDataSnapshot{}, ErrPluginStale
	}
	if now := p.snapshotLocked(ref); now != pin && now != next {
		return nil, PluginDataSnapshot{}, ErrPluginSnapshotExpired
	}
	if p.snapshots == nil {
		p.snapshots = make(map[PluginActionRef]PluginDataSnapshot)
	}
	p.snapshots[ref] = next
	return rows, next, nil
}

func pluginRows(ctx context.Context, rows []map[string]string) ([]map[string]string, error) {
	out := make([]map[string]string, 0, len(rows))
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(row) == 0 || len(row) > 32 {
			return nil, errPluginInvocation
		}
		for k, v := range row {
			if !pluginIDPattern.MatchString(k) || !publicPluginField(k) || !plainPluginText(v) {
				return nil, errPluginInvocation
			}
		}
		// Even the largest permitted page fits within the unary budget.
		if b, err := json.Marshal(row); err != nil || len(b) > 2048 {
			return nil, errPluginInvocation
		}
		out = append(out, maps.Clone(row))
	}
	return out, nil
}

func publicPluginField(name string) bool {
	flat := strings.NewReplacer("-", "", "_", "", ".", "").Replace(name)
	for _, reserved := range []string{"apikey", "secret", "password", "credential", "token", "authorization", "reasoning", "thinking", "scratchpad", "prompt", "script", "html", "url"} {
		if strings.Contains(flat, reserved) {
			return false
		}
	}
	return true
}

// Only inert display text: no path, active locator, markup, control sequence
// or executable payload. The renderer and the field names are never text.
func plainPluginText(s string) bool {
	if len(s) > 8192 || !ValidWP8PluginText(s) {
		return false
	}
	for _, ch := range s {
		if !unicode.IsLetter(ch) && !unicode.IsNumber(ch) && !unicode.IsMark(ch) && !strings.ContainsRune(" .,_-+!?%#@", ch) {
			return false
		}
	}
	return true
}

// HostPluginAction dispatches one registered mutation. The dispatch race is
// decided once: either cancellation prevents entry, or any error after entry
// is uncertain and must not be recorded as a deterministic refusal.
func (e *Engine) HostPluginAction(ctx context.Context, ref PluginActionRef, params map[string]string) error {
	r := e.plugins
	r.mu.Lock()
	p, action, err := r.actionLocked(ref, pluginapi.DeclarativeActionKind)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	lease, err := r.leaseLocked(p)
	r.mu.Unlock()
	if err != nil {
		return err
	}
	var dispatched atomic.Bool
	err = lease.call(ctx, "declarative_action", true, func(callCtx context.Context) error {
		for key, value := range params {
			if !slices.Contains(action.Parameters, key) || !plainPluginText(value) {
				return ErrPluginParams
			}
		}
		req := pluginapi.DeclarativeActionRequest{
			ContributionID: ref.ContributionID, ActionID: ref.ActionID, Params: maps.Clone(params),
		}
		if callCtx.Err() != nil || !dispatched.CompareAndSwap(false, true) {
			return context.Canceled
		}
		if err := p.plugin.(pluginapi.DeclarativeContributor).DeclarativeAction(callCtx, req); err != nil {
			return errPluginInvocation
		}
		return nil
	})
	if dispatched.Swap(true) {
		r.mu.Lock()
		if p.instanceGeneration == ref.InstanceGeneration {
			p.dataEpoch++
			p.snapshots = nil
		}
		r.mu.Unlock()
		if err != nil {
			return ErrPluginActionUnknown
		}
	}
	return err
}
