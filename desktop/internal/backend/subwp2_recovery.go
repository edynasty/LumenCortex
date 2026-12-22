package backend

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

// hostForSubWP2ReadsLocked holds confirmation/recovery reads to the Wails caller's owner.
// The caller holds r.mu (read) until the Host answer has been validated and returned.
func (r *Runtime) hostForSubWP2ReadsLocked(generation uint64) (*hostAdapter, error) {
	h, err := r.hostLocked()
	if err != nil {
		return nil, err
	}
	if r.generation != generation {
		return nil, ErrWorkspaceChanged
	}
	return h, nil
}

func readRecovery[T any](r *Runtime, generation uint64, read func(*hostAdapter) (T, error)) (T, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, err := r.hostForSubWP2ReadsLocked(generation)
	if err != nil {
		var zero T
		return zero, err
	}
	return read(h)
}

type RecoveryChildCapabilities struct {
	Transport string `json:"transport"`
	// CommandNamespace is the namespace this connection's handshake was issued. A recovery write's
	// command ref must carry it: the daemon refuses a namespace it did not issue (NEON-W3S1-03).
	CommandNamespace string                   `json:"commandNamespace,omitempty"`
	Inspect          hostapi.CapabilityStatus `json:"inspect"`
	Review           hostapi.CapabilityStatus `json:"review"`
	Reconcile        hostapi.CapabilityStatus `json:"reconcile"`
	Authorize        hostapi.CapabilityStatus `json:"authorize"`
	Recover          hostapi.CapabilityStatus `json:"recover"`
}

// RecoveryChildCapabilityStatus reports the negotiated capabilities, not authority to run a command.
func (r *Runtime) RecoveryChildCapabilityStatus(generation uint64) (RecoveryChildCapabilities, error) {
	return readRecovery(r, generation, func(h *hostAdapter) (RecoveryChildCapabilities, error) {
		handshake := h.client.Handshake()
		return RecoveryChildCapabilities{
			Transport:        handshake.Transport,
			CommandNamespace: handshake.CommandNamespace,
			Inspect:          h.client.Capability(hostapi.CapRecoveryChildInspect),
			Review:           h.client.Capability(hostapi.CapRecoveryChildReview),
			Reconcile:        h.client.Capability(hostapi.CapRecoveryChildReconcile),
			Authorize:        h.client.Capability(hostapi.CapRecoveryChildAuthorize),
			Recover:          h.client.Capability(hostapi.CapRecoveryChildRecover),
		}, nil
	})
}

func (r *Runtime) RecoveryChildPlan(ctx context.Context, generation uint64, parentID, cursor string) (hostapi.RecoveryChildPlanResult, error) {
	return readRecovery(r, generation, func(h *hostAdapter) (hostapi.RecoveryChildPlanResult, error) {
		return h.client.RecoveryChildPlan(ctx, hostapi.RecoveryChildPlanRequest{Scope: h.client.Session(parentID), Cursor: cursor})
	})
}

func (r *Runtime) RecoveryChildEffects(ctx context.Context, generation uint64, req hostapi.RecoveryChildEffectsRequest) (hostapi.RecoveryChildEffectsResult, error) {
	return readRecovery(r, generation, func(h *hostAdapter) (hostapi.RecoveryChildEffectsResult, error) {
		return h.client.RecoveryChildEffects(ctx, req)
	})
}

func (r *Runtime) RecoveryChildInspections(ctx context.Context, generation uint64, req hostapi.RecoveryChildInspectionsRequest) (hostapi.RecoveryChildInspectionsResult, error) {
	return readRecovery(r, generation, func(h *hostAdapter) (hostapi.RecoveryChildInspectionsResult, error) {
		return h.client.RecoveryChildInspections(ctx, req)
	})
}

func (r *Runtime) RecoveryChildInspection(ctx context.Context, generation uint64, req hostapi.RecoveryChildInspectionRequest) (hostapi.RecoveryChildInspectionResult, error) {
	return readRecovery(r, generation, func(h *hostAdapter) (hostapi.RecoveryChildInspectionResult, error) {
		return h.client.RecoveryChildInspection(ctx, req)
	})
}

func (r *Runtime) RecoveryChildReadObservation(ctx context.Context, generation uint64, req hostapi.RecoveryChildReadObservationRequest) (hostapi.RecoveryChildReadObservationResult, error) {
	return readRecovery(r, generation, func(h *hostAdapter) (hostapi.RecoveryChildReadObservationResult, error) {
		return h.client.RecoveryChildReadObservation(ctx, req)
	})
}

func (r *Runtime) RecoveryChildDecision(ctx context.Context, generation uint64, parentID, childID string, ref hostapi.RecoveryCommandRef) (hostapi.RecoveryChildDecisionResult, error) {
	return readRecovery(r, generation, func(h *hostAdapter) (hostapi.RecoveryChildDecisionResult, error) {
		return h.client.RecoveryChildDecision(ctx, hostapi.RecoveryChildDecisionRequest{Scope: h.client.Session(childID), ParentID: parentID, Command: ref})
	})
}
