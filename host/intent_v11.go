// Package host serves the Stable Host Contract. This file holds the Host API 1.1 tool-policy handlers
// (HP-P1C C3): the one Core-owned record of the tools the user disabled, read and written under
// separate capabilities and a revision CAS.
package host

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

// V11ToolPolicyHandlers are the Host API 1.1 tool-policy handlers, for the Embedded dispatch table.
// They are additive: the v1.0 handlers map and its method names are unchanged.
func V11ToolPolicyHandlers() map[string]handler {
	return map[string]handler{
		hostapi.MethodToolPolicyGet:    handleToolPolicyGet,
		hostapi.MethodToolPolicyUpdate: handleToolPolicyUpdate,
	}
}

// handleToolPolicyGet reads the workspace's effective tool policy. The read never mutates Core state:
// an imported Desktop file that Core has not recorded yet is reported deny-only (source "legacy"), so
// reading it cannot widen authority, and the import happens on the next authorized write.
func handleToolPolicyGet(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.ToolPolicyRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	policy, err := h.engine.ToolPolicy(ctx)
	if err != nil {
		return nil, toolPolicyError(err)
	}
	return toolPolicyView(policy), nil
}

// handleToolPolicyUpdate replaces the disabled tool ids under a compare-and-swap on the revision.
// Preparation (reading the current policy and validating the imported Desktop file) runs before the
// grant guard; only the bounded commit, the revision CAS and the atomic write, is covered by it, so a
// revoked capability cannot commit a policy change.
func handleToolPolicyUpdate(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.UpdateToolPolicyRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	guard, err := h.mutationGuard(ctx, hostapi.CapToolPolicyWrite, req.Scope, false)
	if err != nil {
		return nil, err
	}
	commit, err := h.engine.PrepareToolPolicy(ctx, req.ExpectedRevision, req.DisabledToolIDs)
	if err != nil {
		return nil, toolPolicyError(err)
	}
	var view hostapi.ToolPolicyView
	if err := guard(ctx, func() error {
		h.markEffectInProgress()
		policy, err := h.engine.CommitToolPolicy(ctx, commit)
		if err != nil {
			return err
		}
		view = toolPolicyView(policy)
		return nil
	}); err != nil {
		return nil, toolPolicyError(err)
	}
	h.markEffectCommitted("", "")
	if err := h.checkPostEffectHook(hostapi.MethodToolPolicyUpdate); err != nil {
		return nil, err
	}
	return view, nil
}

func toolPolicyView(p runtime.ToolPolicy) hostapi.ToolPolicyView {
	return hostapi.ToolPolicyView{
		Revision: p.Revision, DisabledToolIDs: p.DisabledToolIDs, Source: p.Source,
		LegacyPath: p.LegacyPath, LegacyDigest: p.LegacyDigest, LegacyChanged: p.LegacyChanged,
	}
}

// toolPolicyError maps Core's tool-policy outcomes to the stable codes a client decides on. Anything
// else keeps its own mapping (permission, draining, internal) below.
func toolPolicyError(err error) error {
	if e, ok := hostapi.AsError(err); ok {
		return e
	}
	switch {
	case errors.Is(err, runtime.ErrToolPolicyConflict), errors.Is(err, runtime.ErrToolPolicySourceChanged):
		return hostapi.NewError(hostapi.CodePreconditionFailed, "")
	case errors.Is(err, runtime.ErrToolPolicyInvalid):
		return hostapi.NewError(hostapi.CodeInvalidArgument, "")
	case errors.Is(err, runtime.ErrToolPolicyUnavailable):
		return hostapi.NewError(hostapi.CodeUnavailable, "")
	}
	return err
}
