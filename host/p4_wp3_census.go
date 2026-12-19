package host

import (
	"context"
	"encoding/json"

	"github.com/edynasty/LumenCortex/hostapi"
)

// This is the admitted session's supervised child registry, not evidence of daemon drain.
func handleP4ProcessesCensus(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	rows, err := h.engine.Processes(ctx, h.p4.sessionID)
	if err != nil {
		return nil, p4EvalError(err)
	}
	view := hostapi.ProcessesCensusView{Processes: make([]hostapi.ProcessView, 0, len(rows))}
	for _, row := range rows {
		if row.TreePIDs == nil {
			row.TreePIDs = []int{}
		}
		view.Processes = append(view.Processes, hostapi.ProcessView{
			Owner: hostapi.ProcessOwner{
				SessionID: row.Owner.SessionID, RunID: row.Owner.RunID,
				Component: row.Owner.Component, ObjectID: row.Owner.ObjectID,
			},
			PID: row.PID, TreePIDs: row.TreePIDs, State: row.State, StartedAt: row.StartedAt,
			CPUMS: row.CPUMS, RSSBytes: row.RSSBytes, MemoryPeakBytes: row.MemoryPeakBytes,
			MemoryEnforcement: row.MemoryEnforcement, CPUEnforcement: row.CPUEnforcement,
			DiskEnforcement: row.DiskEnforcement, MemoryLimitBytes: row.MemoryLimitBytes,
			MemoryRuntimeCapBytes: row.MemoryRuntimeCapBytes, MemoryPollMS: row.MemoryPollMS,
		})
	}
	return p4Bounded(hostapi.MethodProcessesCensus, view)
}
