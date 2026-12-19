package host

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/runtime"
)

func p4MCPLiveError(err error) error {
	var code hostapi.Code = hostapi.CodeInternal
	switch {
	case errors.Is(err, mcp.ErrLiveNotFound):
		code = hostapi.CodeNotFound
	case errors.Is(err, mcp.ErrLiveStale):
		code = hostapi.CodeStaleEpoch
	case errors.Is(err, mcp.ErrUntrustedProject):
		code = hostapi.CodeWorkspaceUntrusted
	case errors.Is(err, mcp.ErrNotConnected), errors.Is(err, mcp.ErrServerDisabled):
		code = hostapi.CodePreconditionFailed
	case errors.Is(err, mcp.ErrLiveBusy):
		code = hostapi.CodeCapacityExceeded
	case errors.Is(err, mcp.ErrRegistryClosed):
		code = hostapi.CodeServerDraining
	case errors.Is(err, context.Canceled):
		code = hostapi.CodeCancelled
	case errors.Is(err, context.DeadlineExceeded):
		code = hostapi.CodeDeadlineExceeded
	}
	return hostapi.NewError(code, "")
}

func p4MCPLiveStatus(v mcp.LiveSnapshot) hostapi.MCPLiveStatusView {
	return hostapi.MCPLiveStatusView{
		ServerID: v.ID, Scope: v.Scope, Enabled: v.Enabled, Running: v.Running,
		BlockedByTrust: v.BlockedByTrust, Tools: len(v.Tools),
		InstanceGeneration: strconv.FormatUint(v.InstanceGeneration, 10),
		CatalogGeneration:  strconv.FormatUint(v.CatalogGeneration, 10),
	}
}

func p4MCPLiveTools(servers []mcp.LiveSnapshot) []hostapi.MCPLiveToolView {
	out := []hostapi.MCPLiveToolView{}
	for _, v := range servers {
		status := p4MCPLiveStatus(v)
		for _, tool := range v.Tools {
			out = append(out, hostapi.MCPLiveToolView{
				ServerID: v.ID, Scope: v.Scope, Name: tool.Name,
				ReadOnly: tool.ReadOnly, Available: tool.Available,
				InstanceGeneration: status.InstanceGeneration, CatalogGeneration: status.CatalogGeneration,
			})
		}
	}
	return out
}

func p4MCPLiveSnapshots(ctx context.Context, h *callEnv, id string) ([]mcp.LiveSnapshot, error) {
	svc, err := h.engine.HostMCPLive(ctx, h.p4.sessionID)
	if err != nil {
		return nil, h.p4Error(err)
	}
	snapshots, err := svc.Snapshots(ctx, id)
	if err != nil {
		return nil, p4MCPLiveError(err)
	}
	return snapshots, nil
}

func handleP4MCPLiveStatuses(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.MCPLiveStatusesRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	snapshots, err := p4MCPLiveSnapshots(ctx, h, "")
	if err != nil {
		return nil, err
	}
	view := hostapi.MCPLiveStatusesView{Servers: []hostapi.MCPLiveStatusView{}}
	for _, v := range snapshots {
		view.Servers = append(view.Servers, p4MCPLiveStatus(v))
	}
	return p4Bounded(h.p4.method.Name, view)
}

func handleP4MCPLiveTools(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.MCPLiveToolsRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	snapshots, err := p4MCPLiveSnapshots(ctx, h, req.ServerID)
	if err != nil {
		return nil, err
	}
	return p4Bounded(h.p4.method.Name, hostapi.MCPLiveToolsView{Tools: p4MCPLiveTools(snapshots)})
}

// Hold the grant across the registry transition, never a handshake, a
// tools/list response or the join of a detached client.
func p4MCPLiveEffect(ctx context.Context, h *callEnv, begin func(*runtime.MCPLiveService) (mcp.LiveFinish, error)) (mcp.LiveSnapshot, error) {
	svc, err := h.engine.HostMCPLive(ctx, h.p4.sessionID)
	if err != nil {
		return mcp.LiveSnapshot{}, h.p4Error(err)
	}
	finish, err := func() (mcp.LiveFinish, error) {
		release, err := h.p4EffectBarrier(ctx)
		if err != nil {
			return nil, err
		}
		defer release()
		return begin(svc)
	}()
	if err != nil {
		if _, ok := hostapi.AsError(err); ok {
			return mcp.LiveSnapshot{}, err
		}
		return mcp.LiveSnapshot{}, p4MCPLiveError(err)
	}
	h.markEffectInProgress()
	v, err := finish()
	if err != nil {
		return mcp.LiveSnapshot{}, p4MCPLiveError(err)
	}
	h.markEffectCommitted(h.p4.sessionID, "")
	if err := h.checkPostEffectHook(h.p4.method.Name); err != nil {
		return mcp.LiveSnapshot{}, err
	}
	return v, nil
}

func handleP4MCPLiveRefreshTools(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.MCPLiveRefreshToolsRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	v, err := p4MCPLiveEffect(ctx, h, func(svc *runtime.MCPLiveService) (mcp.LiveFinish, error) {
		return svc.BeginRefresh(ctx, req.ServerID, parseP4Pos(req.ExpectedInstanceGeneration))
	})
	if err != nil {
		return nil, err
	}
	return p4Bounded(h.p4.method.Name, hostapi.MCPLiveRefreshResult{
		Status: p4MCPLiveStatus(v), Tools: p4MCPLiveTools([]mcp.LiveSnapshot{v}),
	})
}

func handleP4MCPLiveStart(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.MCPLiveStartRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	v, err := p4MCPLiveEffect(ctx, h, func(svc *runtime.MCPLiveService) (mcp.LiveFinish, error) {
		return svc.BeginStart(ctx, req.ServerID)
	})
	if err != nil {
		return nil, err
	}
	return p4Bounded(h.p4.method.Name, p4MCPLiveStatus(v))
}

func handleP4MCPLiveStop(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.MCPLiveStopRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	v, err := p4MCPLiveEffect(ctx, h, func(svc *runtime.MCPLiveService) (mcp.LiveFinish, error) {
		return svc.BeginStop(ctx, req.ServerID, parseP4Pos(req.ExpectedInstanceGeneration))
	})
	if err != nil {
		return nil, err
	}
	return p4Bounded(h.p4.method.Name, hostapi.MCPLiveStopResult{
		ServerID: v.ID, InstanceGeneration: strconv.FormatUint(v.InstanceGeneration, 10), Stopped: true,
	})
}
