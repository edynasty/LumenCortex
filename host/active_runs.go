package host

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

func handleActiveRuns(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.ActiveRunsRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	if req.Scope.SessionID != "" {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "activeRuns requires workspace scope")
	}
	rows, more := h.supervisor.HostActiveRuns(hostapi.MaxPageItems)
	out := hostapi.ActiveRunsView{Runs: make([]hostapi.ObservedRun, 0, len(rows)), Truncated: more}
	for _, r := range rows {
		if err := h.engine.HostSessionAccess(ctx, r.SessionID); err != nil {
			if errors.Is(err, session.ErrNotFound) || errors.Is(err, session.ErrFenced) {
				continue
			}
			return nil, err
		}
		out.Runs = append(out.Runs, hostapi.ObservedRun{SessionID: r.SessionID, RunID: r.RunID, SessionEpoch: strconv.FormatInt(r.Epoch, 10), CancelRequested: r.CancelRequested})
	}
	return out, nil
}
