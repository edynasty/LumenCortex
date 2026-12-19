package host

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

func handleP4PluginsRuntimeStatus(_ context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.PluginsRuntimeStatusRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	observed, plugins := h.engine.HostPluginsRuntimeStatus()
	view := hostapi.PluginsRuntimeStatusView{
		ObservedGeneration: strconv.FormatUint(observed, 10),
		Plugins:            make([]hostapi.PluginRuntimeView, 0, len(plugins)),
	}
	for _, p := range plugins {
		view.Plugins = append(view.Plugins, hostapi.PluginRuntimeView{
			PluginID: p.PluginID, Enabled: p.Enabled, State: string(p.State),
			InstanceGeneration: strconv.FormatUint(p.InstanceGeneration, 10),
			LeasedHandles:      p.LeasedHandles, Failures: p.Failures, Pending: p.Pending,
		})
	}
	return p4Bounded(h.p4.method.Name, view)
}

func handleP4PluginsDeclarativeCatalog(_ context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.PluginsDeclarativeCatalogRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	catalog := h.engine.HostPluginsDeclarativeCatalog()
	view := hostapi.PluginsDeclarativeCatalogView{Contributions: make([]hostapi.PluginContributionView, 0, len(catalog))}
	for _, c := range catalog {
		row := hostapi.PluginContributionView{
			PluginID: c.PluginID, PluginInstanceGeneration: strconv.FormatUint(c.InstanceGeneration, 10),
			ContributionID: c.ID, ContributionAPIVersion: c.ContributionAPIVersion,
			RequiredContributionVersion: c.RequiredContributionVersion, Renderer: c.Renderer,
			Available: c.Available, Reason: c.Reason, Actions: []hostapi.PluginActionView{},
		}
		if c.Available {
			for _, a := range c.Actions {
				row.Actions = append(row.Actions, hostapi.PluginActionView{ID: a.ID, Kind: a.Kind})
			}
		}
		view.Contributions = append(view.Contributions, row)
	}
	h.p4.revalidate = func(context.Context) error {
		current := h.engine.HostPluginsDeclarativeCatalog()
		if len(current) != len(catalog) {
			return hostapi.NewError(hostapi.CodeStaleEpoch, "")
		}
		for i, c := range current {
			if c.InstanceGeneration != catalog[i].InstanceGeneration || c.Available != catalog[i].Available {
				return hostapi.NewError(hostapi.CodeStaleEpoch, "")
			}
		}
		return nil
	}
	return p4Bounded(h.p4.method.Name, view)
}

func p4PluginError(err error, continuation bool) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled):
		return hostapi.NewError(hostapi.CodeCancelled, "")
	case errors.Is(err, context.DeadlineExceeded):
		return hostapi.NewError(hostapi.CodeDeadlineExceeded, "")
	case errors.Is(err, runtime.ErrPluginSnapshotExpired), continuation && errors.Is(err, runtime.ErrPluginStale):
		return hostapi.NewError(hostapi.CodeCursorExpired, "")
	case errors.Is(err, runtime.ErrPluginStale):
		return hostapi.NewError(hostapi.CodeStaleEpoch, "")
	case errors.Is(err, runtime.ErrPluginNotFound):
		return hostapi.NewError(hostapi.CodeNotFound, "")
	case errors.Is(err, runtime.ErrPluginCapability):
		return hostapi.NewError(hostapi.CodeNotSupported, "")
	case errors.Is(err, runtime.ErrPluginParams):
		return hostapi.NewError(hostapi.CodeInvalidArgument, "")
	case errors.Is(err, runtime.ErrPluginBusy):
		return hostapi.NewError(hostapi.CodeCapacityExceeded, "")
	case errors.Is(err, runtime.ErrPluginActionUnknown):
		return hostapi.NewError(hostapi.CodeOutcomeUnknown, "")
	default:
		return hostapi.NewError(hostapi.CodeInternal, "")
	}
}

func p4PluginSnapshot(generation string, s runtime.PluginDataSnapshot) string {
	return generation + ":" + strconv.FormatUint(s.Epoch, 10) + ":" +
		strconv.FormatUint(s.Revision, 10) + ":" + strconv.Itoa(s.Total)
}

func handleP4PluginsDeclarativeData(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.PluginsDeclarativeDataRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	limit := req.Limit
	if limit == 0 {
		limit = 100
	}
	ref := runtime.PluginActionRef{
		PluginID: req.PluginID, InstanceGeneration: parseP4Pos(req.PluginInstanceGeneration),
		ContributionID: req.ContributionID, ActionID: req.ActionID,
	}
	scope := p4PageScope(h, req.PluginID, req.ContributionID, req.ActionID)
	pin, pinErr := h.engine.HostPluginDataSnapshot(ref)
	// Even a missing or withdrawn target must not turn a foreign cursor into
	// a resource probe. Only a verified index ever reaches the contributor.
	index, err := p4PageIndex(h, req.Cursor, scope, p4PluginSnapshot(req.PluginInstanceGeneration, pin))
	if err != nil {
		return nil, err
	}
	continuation := req.Cursor != ""
	if continuation && (index <= 0 || index >= pin.Total || pin.Revision == 0) {
		return nil, hostapi.NewError(hostapi.CodeCursorExpired, "")
	}
	if pinErr != nil {
		return nil, p4PluginError(pinErr, continuation)
	}
	rows, snapshot, err := h.engine.HostPluginData(ctx, ref, pin, index, limit)
	if err != nil {
		return nil, p4PluginError(err, continuation)
	}
	h.p4.revalidate = func(context.Context) error {
		current, err := h.engine.HostPluginDataSnapshot(ref)
		if err != nil {
			return p4PluginError(err, continuation)
		}
		if current != snapshot {
			return hostapi.NewError(hostapi.CodeCursorExpired, "")
		}
		return nil
	}
	next := index + len(rows)
	view := hostapi.PluginsDeclarativeDataView{
		PluginInstanceGeneration: req.PluginInstanceGeneration, Rows: rows, Complete: next == snapshot.Total,
	}
	if !view.Complete {
		view.NextCursor = p4PageCursor(h, scope, p4PluginSnapshot(req.PluginInstanceGeneration, snapshot), next)
	}
	return p4Bounded(h.p4.method.Name, view)
}

func handleP4PluginsDeclarativeAction(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.PluginsDeclarativeActionRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	ref := runtime.PluginActionRef{
		PluginID: req.PluginID, InstanceGeneration: parseP4Pos(req.PluginInstanceGeneration),
		ContributionID: req.ContributionID, ActionID: req.ActionID,
	}
	h.p4.revalidate = func(context.Context) error {
		return p4PluginError(h.engine.HostCheckPluginAction(ref), false)
	}
	release, err := h.p4EffectBarrier(ctx)
	if err != nil {
		return nil, err
	}
	err = h.engine.HostPluginAction(ctx, ref, req.Params)
	release()
	if err != nil {
		if errors.Is(err, runtime.ErrPluginActionUnknown) {
			h.markEffectInProgress()
		}
		return nil, p4PluginError(err, false)
	}
	h.markEffectCommitted(h.p4.sessionID, "")
	if err := h.checkPostEffectHook(h.p4.method.Name); err != nil {
		return nil, err
	}
	return p4Bounded(h.p4.method.Name, hostapi.PluginsDeclarativeActionResult{
		PluginInstanceGeneration: req.PluginInstanceGeneration, Applied: true,
	})
}
