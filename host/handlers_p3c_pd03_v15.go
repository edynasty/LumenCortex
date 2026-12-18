package host

import (
	"context"
	"encoding/json"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

func handleConfirmSessionMembership(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.SessionMembershipConfirmRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := req.Validate(); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	generation, _ := ctx.Value(callGrantKey{}).(uint64)
	release, err := h.holdGrantGeneration(ctx, hostapi.CapSessionsConfirmMembership, generation, hostapi.CapSessionsRead)
	if err != nil {
		return nil, err
	}
	// Read the snapshot without holding the gate over SQLite work. The facade rechecks the
	// captured generation and the same server-declared capability conjunction on publication.
	release()
	proof, err := h.engine.ConfirmSessionMembership(ctx, req.SessionIDs, func(info runtime.SessionInfo) string {
		return sessionView(info).ResourceRevision
	})
	if err != nil {
		return nil, err
	}
	entries := make([]hostapi.SessionMembershipEntry, len(proof))
	for i, item := range proof {
		entries[i] = hostapi.SessionMembershipEntry{
			SessionID:        item.SessionID,
			Status:           hostapi.SessionMembershipStatus(item.Status),
			ResourceRevision: item.Revision,
		}
	}
	return hostapi.SessionMembershipConfirmResponse{WorkspaceID: req.Scope.WorkspaceID, Entries: entries}, nil
}
