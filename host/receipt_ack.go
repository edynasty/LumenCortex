package host

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

// handleAcknowledgeReceipt serves execution.receipt.acknowledge for a workspace receipt domain
// (P2INC-OPUS-F03). It is daemon-only: Embedded refuses daemon-only capabilities before dispatch.
func handleAcknowledgeReceipt(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.AcknowledgeReceiptRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	if h.cc.TransportKind != hostapi.TransportDaemon {
		return nil, hostapi.NewError(hostapi.CodeNotSupported, "receipt acknowledgement requires the local daemon host")
	}
	return h.durableAcknowledgeReceipt(ctx, req)
}

// durableAcknowledgeReceipt records the authenticated principal's acknowledgement of one of its
// settled outcome-unknown receipts in this workspace's SQLite receipt store. It reserves nothing and
// consults no admission bound, so it stays reachable when the new-command budget is exhausted; the
// receipt row itself is the durable, bounded audit record.
func (h *callEnv) durableAcknowledgeReceipt(ctx context.Context, req hostapi.AcknowledgeReceiptRequest) (hostapi.AcknowledgeReceiptResult, error) {
	principalID := strings.TrimSpace(h.cc.ClientID)
	if principalID == "" {
		return hostapi.AcknowledgeReceiptResult{}, hostapi.NewError(hostapi.CodeNotAuthenticated, "missing authenticated client identity")
	}
	if err := ValidateAcknowledgeTarget(req, h.cc.CommandMeta); err != nil {
		return hostapi.AcknowledgeReceiptResult{}, err
	}
	// If the command is currently executing in this process, let it settle first.
	releaseFlight, err := h.flight.acquire(ctx, req.CommandNamespace+"\x00"+req.CommandID)
	if err != nil {
		return hostapi.AcknowledgeReceiptResult{}, err
	}
	releaseFlight()
	if pruned, err := h.verifyDaemonNamespace(ctx, h.cc, req.CommandNamespace); err != nil && !pruned {
		return hostapi.AcknowledgeReceiptResult{}, err
	}
	rec, gerr := h.engine.GetHostReceipt(ctx, req.CommandNamespace, req.CommandID, principalID, h.workspaceID)
	if gerr == nil && hostapi.IsP4Method(rec.Method) {
		// A 1.6 acknowledgement is authorized only under the original proof: negotiated minor,
		// the exact capability conjunction, the proof's own session even when the request
		// carries none, and the un-rotated checkout binding.
		m, known := hostapi.LookupMethod(rec.Method)
		if !known || !hostapi.MethodAvailableAt(m, h.cc.HostAPIMinor) {
			return hostapi.AcknowledgeReceiptResult{}, hostapi.NewError(hostapi.CodeNotSupported, "")
		}
		proof, bound := p4ProofBinding(rec)
		if !bound {
			return hostapi.AcknowledgeReceiptResult{}, hostapi.NewError(hostapi.CodeNotFound, "")
		}
		gen, _ := ctx.Value(callGrantKey{}).(uint64)
		required := append(slices.Clone(proof.Required), m.Capability)
		slices.Sort(required)
		required = slices.Compact(required)
		release, err := h.holdGrantGeneration(ctx, m.Capability, gen, required...)
		if err != nil {
			return hostapi.AcknowledgeReceiptResult{}, err
		}
		defer release()
		if proof.Scope.SessionID != "" {
			if err := h.engine.HostSessionAccess(ctx, proof.Scope.SessionID); err != nil {
				return hostapi.AcknowledgeReceiptResult{}, h.p3Error(err)
			}
		}
		if proof.createdSession != "" && h.engine.WP8SessionAccess(ctx, proof.createdSession) != nil {
			return hostapi.AcknowledgeReceiptResult{}, hostapi.NewError(hostapi.CodeNotFound, "")
		}
		if current, cerr := h.p4BoundCheckout(ctx, proof.Scope, proof.CheckoutDigest); cerr != nil || current != proof.CheckoutDigest {
			return hostapi.AcknowledgeReceiptResult{}, hostapi.NewError(hostapi.CodeOutcomeUnknown, "previous command execution requires reconciliation")
		}
		h.outboundReceiptCaps = append(h.outboundReceiptCaps, required...)
		h.outboundReceiptProof = &proof
	}
	if req.Scope.SessionID != "" {
		if gerr != nil {
			return hostapi.AcknowledgeReceiptResult{}, AcknowledgeReceiptError(gerr)
		}
		if rec.SessionID != "" && rec.SessionID != req.Scope.SessionID {
			return hostapi.AcknowledgeReceiptResult{}, hostapi.NewError(hostapi.CodeNotFound, "no command with this id was received for this session")
		}
	}
	res, err := h.engine.AcknowledgeHostReceiptOutcomeUnknown(ctx, req.CommandNamespace, req.CommandID, principalID, h.workspaceID)
	if err != nil {
		return hostapi.AcknowledgeReceiptResult{}, AcknowledgeReceiptError(err)
	}
	return hostapi.AcknowledgeReceiptResult{
		Receipt:             durableToPublicReceipt(res.Receipt),
		Acknowledged:        res.Acknowledged,
		AlreadyAcknowledged: res.AlreadyAcknowledged,
	}, nil
}

// ValidateAcknowledgeTarget checks the target identity of an acknowledgement and, when IPC command
// metadata is present, that it names the same receipt (the acknowledgement's command identity is the
// target receipt identity).
func ValidateAcknowledgeTarget(req hostapi.AcknowledgeReceiptRequest, meta *hostapi.IPCCommandMeta) error {
	ns, cid := strings.TrimSpace(req.CommandNamespace), strings.TrimSpace(req.CommandID)
	if ns == "" || len(ns) > maxCommandID || ns != req.CommandNamespace || cid == "" || len(cid) > maxCommandID || cid != req.CommandID {
		return hostapi.NewError(hostapi.CodeInvalidArgument, "commandNamespace and commandId must be 1-128 byte identifiers")
	}
	if meta != nil && (meta.CommandNamespace != "" || meta.CommandID != "") &&
		(meta.CommandNamespace != req.CommandNamespace || meta.CommandID != req.CommandID) {
		return hostapi.NewError(hostapi.CodeInvalidArgument, "command metadata must name the acknowledged receipt")
	}
	return nil
}

// AcknowledgeReceiptError maps a durable acknowledgement failure to the public error. A receipt that
// is missing, in another workspace, or pruned from a retired namespace (only clean rows are ever
// pruned, so nothing is left to reconcile) is NOT_FOUND; a receipt of another principal is
// PERMISSION_DENIED; a receipt with nothing to acknowledge or with a pending cleanup obligation is
// PRECONDITION_FAILED with details.reason.
func AcknowledgeReceiptError(err error) *hostapi.Error {
	switch {
	case errors.Is(err, session.ErrHostReceiptForbidden):
		return hostapi.NewError(hostapi.CodePermissionDenied, "command receipt belongs to another client")
	case errors.Is(err, session.ErrHostNamespaceUnknown), errors.Is(err, session.ErrHostReceiptNotFound):
		return hostapi.NewError(hostapi.CodeNotFound, "no acknowledgeable command with this id in this namespace")
	case errors.Is(err, session.ErrHostReceiptCleanupPending):
		return hostapi.NewError(hostapi.CodePreconditionFailed, "the command has a pending cleanup obligation; Core releases it only after verifying the cleanup").
			WithDetails(map[string]string{"reason": "cleanup_pending"})
	case errors.Is(err, session.ErrHostReceiptNotAcknowledgeable):
		return hostapi.NewError(hostapi.CodePreconditionFailed, "the command is not a settled outcome-unknown receipt (still in flight, rejected, or settled with a known outcome)").
			WithDetails(map[string]string{"reason": "not_outcome_unknown"})
	default:
		if he, ok := hostapi.AsError(err); ok {
			return he
		}
		return hostapi.NewError(hostapi.CodeInternal, "durable receipt store error")
	}
}
