package backend

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

// ConfirmSessionMembership proves membership for the requested IDs in the open owner. The
// frontend receives entries only after validating the whole response against the dispatched batch.
func (r *Runtime) ConfirmSessionMembership(ctx context.Context, generation uint64, sessionIDs []string) ([]hostapi.SessionMembershipEntry, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, err := r.hostForSubWP2ReadsLocked(generation)
	if err != nil {
		return nil, err
	}
	req := hostapi.SessionMembershipConfirmRequest{Scope: h.client.Workspace(), SessionIDs: sessionIDs}
	if err := req.Validate(); err != nil {
		return nil, err
	}
	got, err := h.client.ConfirmSessionMembership(ctx, req)
	if err != nil {
		return nil, err
	}
	return validatedMembership(req, got)
}

func validatedMembership(req hostapi.SessionMembershipConfirmRequest, got hostapi.SessionMembershipConfirmResponse) ([]hostapi.SessionMembershipEntry, error) {
	invalid := func() ([]hostapi.SessionMembershipEntry, error) {
		return nil, hostapi.NewError(hostapi.CodeInternal, "invalid session membership confirmation response")
	}
	if got.WorkspaceID != req.Scope.WorkspaceID || len(got.Entries) != len(req.SessionIDs) {
		return invalid()
	}
	for i, entry := range got.Entries {
		if entry.SessionID != req.SessionIDs[i] || (entry.Status == hostapi.MembershipPresent) != (entry.ResourceRevision != "") {
			return invalid()
		}
		switch entry.Status {
		case hostapi.MembershipPresent, hostapi.MembershipAbsent, hostapi.MembershipFenced, hostapi.MembershipUnknown:
		default:
			return invalid()
		}
	}
	return got.Entries, nil
}
