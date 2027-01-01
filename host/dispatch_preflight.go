package host

import (
	"encoding/json"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/bot"
	"github.com/edynasty/LumenCortex/internal/dispatch"
)

// DispatchSpec projects the complete contract. No field is read from the
// active workspace, a previous request, or the caller's ambient configuration.
func DispatchSpec(p hostapi.WorkOrderSpec) dispatch.Spec {
	return dispatch.Spec{GoalID: p.GoalID, BindingID: p.BindingID, Harness: p.Harness, Objective: p.Objective, Paths: p.Paths, FinalSHA256: p.FinalSHA256, Model: p.Model, Mode: p.Mode, Activation: p.Activation, Limits: dispatch.Limits{Requests: p.Limits.Requests, Tools: p.Limits.Tools, WallMS: p.Limits.WallMS, DeadlineMS: p.Limits.DeadlineMS, Files: p.Limits.Files, Bytes: p.Limits.Bytes, PatchBytes: p.Limits.PatchBytes, ExternalFallback: p.Limits.ExternalFallback}}
}

func DecodeDispatchRequest(method string, params json.RawMessage) (any, error) {
	var req any
	switch method {
	case hostapi.MethodRosterAppoint:
		req = &hostapi.RosterSeatAppointRequest{}
	case hostapi.MethodRosterClone, hostapi.MethodRosterUpdate, hostapi.MethodRosterArchive:
		req = &hostapi.SeatCAS{}
	case hostapi.MethodRosterList:
		req = &hostapi.SeatQuery{Limit: 20}
	case hostapi.MethodBotWorkspaceList, hostapi.MethodDispatchList:
		req = &hostapi.DispatchPageRequest{Limit: 20}
	case hostapi.MethodDispatchGet, hostapi.MethodDispatchHistory, hostapi.MethodDispatchEvidence, hostapi.MethodDispatchEffects:
		req = &hostapi.DispatchGetRequest{}
	case hostapi.MethodDispatchWorkOrder:
		req = &hostapi.WorkOrderRequest{Limit: 20}
	case hostapi.MethodDispatchHarnesses, hostapi.MethodDispatchProbe:
		req = &hostapi.DispatchHarnessRequest{}
	case hostapi.MethodDelegationPrepare:
		req = &hostapi.PrepareEnvelopeRequest{}
	case hostapi.MethodDelegationAuthorize, hostapi.MethodDelegationRevoke:
		req = &hostapi.EnvelopeCAS{}
	case hostapi.MethodDelegationList:
		req = &hostapi.EnvelopeQuery{}
	case hostapi.MethodDispatchMerge:
		req = &hostapi.DispatchMergeRequest{}
	case hostapi.MethodDispatchMerges:
		req = &hostapi.MergeQuery{Limit: 20}
	case hostapi.MethodDispatchCancelMerge:
		req = &hostapi.MergeDecision{}
	case hostapi.MethodDispatchResolveMerge:
		req = &hostapi.MergeResolution{}
	case hostapi.MethodDispatchPrepareOrderV2:
		req = &hostapi.PrepareOrderRequestV2{}
	case hostapi.MethodDispatchWorkOrderV2:
		req = &hostapi.OrderQueryV2{}
	case hostapi.MethodDispatchEvidenceV2:
		req = &hostapi.DispatchQueryV2{}
	case hostapi.MethodDispatchAuthorizeV2, hostapi.MethodDispatchStartV2, hostapi.MethodDispatchRevokeV2:
		req = &hostapi.OrderCASV2{}
	case hostapi.MethodDispatchPrepareOrder:
		req = &hostapi.PrepareOrderRequest{}
	case hostapi.MethodDispatchAuthorize, hostapi.MethodDispatchRevoke:
		req = &hostapi.OrderDecisionRequest{}
	case hostapi.MethodDispatchStartBatch:
		req = &hostapi.DispatchStartBatchRequest{}
	case hostapi.MethodDispatchStart:
		req = &hostapi.DispatchStartRequest{}
	case hostapi.MethodDispatchInstruction:
		req = &hostapi.DispatchInstructionRequest{}
	case hostapi.MethodDispatchSteer:
		req = &hostapi.DispatchSteerRequest{}
	case hostapi.MethodDispatchCancel, hostapi.MethodDispatchEffectResolve:
		req = &hostapi.DispatchStopRequest{}
	case hostapi.MethodDispatchAnswerPermission:
		req = &hostapi.DispatchPermissionRequest{}
	default:
		return nil, hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	if err := decode(params, req); err != nil {
		return nil, err
	}
	if !validDispatch(method, params, req) {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "invalid dispatch request")
	}
	return req, nil
}

func validDispatch(method string, raw json.RawMessage, req any) bool {
	id := hostapi.ValidGoalID
	page := func(cursor string, limit int) bool { return (cursor == "" || id(cursor)) && limit > 0 && limit <= 50 }
	switch p := req.(type) {
	case *hostapi.RosterSeatAppointRequest:
		return id(p.BotID) && p.Spec.Paths != nil && dispatch.SeatSpec(p.Spec).Valid()
	case *hostapi.SeatCAS:
		if !id(p.BotID) || !id(p.BindingID) || !id(p.SeatID) || p.ExpectedRevision < 1 {
			return false
		}
		if method == hostapi.MethodRosterUpdate {
			return p.Spec != nil && p.Spec.Paths != nil && p.Spec.BindingID == p.BindingID && (p.State == "active" || p.State == "paused") && dispatch.SeatSpec(*p.Spec).Valid()
		}
		return p.Spec == nil && p.State == ""
	case *hostapi.SeatQuery:
		return id(p.BotID) && id(p.BindingID) && page(p.Cursor, p.Limit)
	case *hostapi.PrepareEnvelopeRequest:
		s := p.Spec
		return id(p.BotID) && id(s.GoalID) && id(s.BindingID) && p.ExpectedRevision > 0 && s.TargetRef == "refs/lcx/delivery/"+s.GoalID && s.NetworkPolicy == "disabled" && s.MaxCognitionMode != "" && dispatch.CognitionRank(s.MaxCognitionMode) >= 0 && s.ExpiresMS > 0 && s.MaxPerOrderLimits.DeadlineMS > 0 && len(s.AllowedHarnesses) > 0 && len(s.AllowedHarnesses) <= 2 && len(s.AllowedPaths) <= 32 && len(s.Model) <= 256 && len(s.Mode) <= 256 && bot.SafeText(s.Mode) && bot.SafeText(s.Model) && !strings.ContainsAny(s.Model+s.Mode, "\n")
	case *hostapi.EnvelopeCAS:
		return id(p.BotID) && id(p.EnvelopeID) && hostapi.ValidP4Digest(p.ExpectedDigest) && p.ExpectedRevision > 0
	case *hostapi.EnvelopeQuery:
		return id(p.BotID) && id(p.GoalID) && page(p.Cursor, p.Limit)
	case *hostapi.DispatchPageRequest:
		return id(p.BotID) && page(p.Cursor, p.Limit) && (method == hostapi.MethodBotWorkspaceList || omitsSentinelFields(raw, "includeBlocked"))
	case *hostapi.DispatchGetRequest:
		return id(p.BotID) && id(p.DispatchID)
	case *hostapi.WorkOrderRequest:
		return id(p.BotID) && page(p.Cursor, p.Limit) && (p.GoalID == "" || id(p.GoalID)) && (p.OrderID == "" || id(p.OrderID) && p.GoalID == "" && p.Cursor == "")
	case *hostapi.DispatchHarnessRequest:
		return id(p.BotID) && id(p.BindingID) && len(p.Model) <= 256 && len(p.Mode) <= 256 && bot.SafeText(p.Model) && bot.SafeText(p.Mode) && !strings.ContainsAny(p.Model+p.Mode, "\n") && (method == hostapi.MethodDispatchProbe || omitsSentinelFields(raw, "model", "mode"))
	case *hostapi.DispatchMergeRequest:
		return id(p.BotID) && id(p.GoalID) && id(p.DispatchID) && p.ExpectedRevision > 0 &&
			p.TargetRef == "refs/lcx/delivery/"+p.GoalID && dispatch.ValidOID(p.SourceCommit) &&
			len(p.ExpectedOldOID) == len(p.SourceCommit) && dispatch.ValidOID(p.ExpectedOldOID) &&
			p.VerifyMS > 0 && p.VerifyMS <= 86_400_000 && p.ExpiryMS > 0
	case *hostapi.MergeQuery:
		return id(p.BotID) && id(p.GoalID) && page(p.Cursor, p.Limit)
	case *hostapi.MergeDecision:
		return id(p.BotID) && id(p.GoalID) && id(p.DispatchID) && dispatch.ValidOID(p.SourceCommit) &&
			p.ExpectedRevision > 0 && p.ExpectedFence >= 0 && (id(p.MergeID) || p.MergeID == "" && p.ExpectedFence == 0)
	case *hostapi.MergeResolution:
		return id(p.BotID) && id(p.GoalID) && id(p.MergeID) && p.ExpectedFence > 0 &&
			dispatch.ValidOID(p.ActualOID) && hostapi.ValidP4Digest(p.EvidenceDigest)
	case *hostapi.OrderQueryV2:
		return id(p.BotID) && id(p.OrderID)
	case *hostapi.DispatchQueryV2:
		return id(p.BotID) && id(p.DispatchID)
	case *hostapi.OrderCASV2:
		return id(p.BotID) && id(p.OrderID) && p.ExpectedRevision > 0 && hostapi.ValidP4Digest(p.ExpectedDigest)
	case *hostapi.PrepareOrderRequestV2:
		spec := dispatch.CanonicalSpec(DispatchSpecV2(p.Spec))
		return id(p.BotID) && spec.SpecVersion == 2 && spec.Limits.DeadlineMS > 0 && dispatch.ValidateSpec(spec, spec.Limits.DeadlineMS-1) == nil
	case *hostapi.PrepareOrderRequest:
		spec := DispatchSpec(p.Spec)
		// Only the ledger checks the *current* deadline. A valid replay must
		// still retrieve its original receipt after that instant has passed.
		return id(p.BotID) && spec.Limits.DeadlineMS > 0 && dispatch.ValidateSpec(spec, spec.Limits.DeadlineMS-1) == nil
	case *hostapi.OrderDecisionRequest:
		return id(p.BotID) && id(p.OrderID) && p.ExpectedOrderRevision > 0 && hostapi.ValidP4Digest(p.ExpectedDigest)
	case *hostapi.DispatchStartBatchRequest:
		if !id(p.BotID) || !id(p.BindingID) || len(p.Slots) < 1 || len(p.Slots) > 8 {
			return false
		}
		for i, s := range p.Slots {
			if !id(s.OrderID) || s.SlotNo < 1 || s.SlotNo > 8 || s.ExpectedRevision <= 0 || !hostapi.ValidP4Digest(s.ExpectedDigest) {
				return false
			}
			for _, prior := range p.Slots[:i] {
				if s.SlotNo == prior.SlotNo || s.OrderID == prior.OrderID {
					return false
				}
			}
		}
		return true
	case *hostapi.DispatchStartRequest:
		return id(p.BotID) && id(p.BindingID) && id(p.WorkOrderRef) && p.ExpectedOrderRevision > 0 && (p.Harness == "" || p.Harness == dispatch.Native || p.Harness == dispatch.OMP)
	case *hostapi.DispatchInstructionRequest:
		return id(p.BotID) && id(p.DispatchID) && p.ExpectedControlRevision > 0 && strings.TrimSpace(p.Instruction) != "" && len(p.Instruction) <= 4096 && bot.SafeText(p.Instruction)
	case *hostapi.DispatchSteerRequest:
		return id(p.BotID) && id(p.DispatchID) && p.ExpectedControlRevision > 0 && id(p.InstructionRef)
	case *hostapi.DispatchStopRequest:
		if !id(p.BotID) || !id(p.DispatchID) || p.ExpectedControlRevision <= 0 {
			return false
		}
		if method == hostapi.MethodDispatchEffectResolve {
			return p.Reason == "abandon"
		}
		return p.Reason == "no_longer_needed" || p.Reason == "scope_changed" || p.Reason == "owner_request"
	case *hostapi.DispatchPermissionRequest:
		return id(p.BotID) && id(p.DispatchID) && id(p.PermissionID) && id(p.SessionID) && id(p.RunID) && p.Epoch > 0 && p.Fence > 0 && (p.Decision == "allow_once" || p.Decision == "reject_once")
	}
	return false
}
