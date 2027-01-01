package hostapi

// API 1.18. Work orders are approved independently of a workspace binding.
const (
	CapDispatchInspect             = "bot.dispatch.inspect.v1"
	CapDispatchExecute             = "bot.dispatch.execute.v1"
	CapDispatchControl             = "bot.dispatch.control.v1"
	CapDispatchExternal            = "bot.dispatch.external.v1"
	CapDispatchResolve             = "bot.dispatch.resolve.v1"
	MethodBotWorkspaceList         = "bot.workspace.list"
	MethodDispatchHarnesses        = "bot.dispatch.harnesses"
	MethodDispatchGet              = "bot.dispatch.get"
	MethodDispatchList             = "bot.dispatch.list"
	MethodDispatchWorkOrder        = "bot.dispatch.workOrder"
	MethodDispatchEvidence         = "bot.dispatch.evidence"
	MethodDispatchEffects          = "bot.dispatch.effects"
	MethodDispatchHistory          = "bot.dispatch.history"
	MethodDispatchPrepareOrder     = "bot.dispatch.prepareOrder"
	MethodDispatchAuthorize        = "bot.dispatch.authorize"
	MethodDispatchRevoke           = "bot.dispatch.revoke"
	MethodDispatchInstruction      = "bot.dispatch.instruction"
	MethodDispatchProbe            = "bot.dispatch.probe"
	MethodDispatchStart            = "bot.dispatch.start"
	MethodDispatchSteer            = "bot.dispatch.steer"
	MethodDispatchCancel           = "bot.dispatch.cancel"
	MethodDispatchEffectResolve    = "bot.dispatch.effect.resolve"
	MethodDispatchAnswerPermission = "bot.dispatch.answerPermission"
)

var v118Catalog = []Method{
	{MethodBotWorkspaceList, KindQuery, CapDispatchInspect, "DispatchPageRequest", "BoundWorkspaces", true, "1.18"},
	{MethodDispatchHarnesses, KindQuery, CapDispatchInspect, "DispatchHarnessRequest", "DispatchHarnessesView", true, "1.18"},
	{MethodDispatchGet, KindQuery, CapDispatchInspect, "DispatchGetRequest", "DispatchView", true, "1.18"},
	{MethodDispatchList, KindQuery, CapDispatchInspect, "DispatchPageRequest", "DispatchListView", true, "1.18"},
	{MethodDispatchWorkOrder, KindQuery, CapDispatchInspect, "WorkOrderRequest", "WorkOrderPage", true, "1.18"},
	{MethodDispatchEvidence, KindQuery, CapDispatchInspect, "DispatchGetRequest", "DispatchEvidenceView", true, "1.18"},
	{MethodDispatchEffects, KindQuery, CapDispatchInspect, "DispatchGetRequest", "DispatchEffectsView", true, "1.18"},
	{MethodDispatchHistory, KindQuery, CapDispatchInspect, "DispatchGetRequest", "DispatchHistoryView", true, "1.18"},
	{MethodDispatchPrepareOrder, KindCommand, CapDispatchExecute, "PrepareOrderRequest", "DispatchResult", false, "1.18"},
	{MethodDispatchAuthorize, KindCommand, CapDispatchExecute, "OrderDecisionRequest", "DispatchResult", false, "1.18"},
	{MethodDispatchRevoke, KindCommand, CapDispatchControl, "OrderDecisionRequest", "DispatchResult", false, "1.18"},
	{MethodDispatchInstruction, KindCommand, CapDispatchControl, "DispatchInstructionRequest", "DispatchResult", false, "1.18"},
	{MethodDispatchProbe, KindCommand, CapDispatchExternal, "DispatchHarnessRequest", "DispatchHarnessView", false, "1.18"},
	{MethodDispatchStart, KindCommand, CapDispatchExecute, "DispatchStartRequest", "DispatchResult", false, "1.18"},
	{MethodDispatchSteer, KindCommand, CapDispatchControl, "DispatchSteerRequest", "DispatchResult", false, "1.18"},
	{MethodDispatchCancel, KindCommand, CapDispatchControl, "DispatchStopRequest", "DispatchResult", false, "1.18"},
	{MethodDispatchEffectResolve, KindCommand, CapDispatchResolve, "DispatchStopRequest", "DispatchResult", false, "1.18"},
	{MethodDispatchAnswerPermission, KindCommand, CapDispatchExternal, "DispatchPermissionRequest", "DispatchResult", false, "1.18"},
}

func IsDispatchMethod(name string) bool {
	if IsRosterMethod(name) {
		return true
	}
	switch name {
	case MethodDispatchStartBatch, MethodDelegationPrepare, MethodDelegationAuthorize, MethodDelegationList, MethodDelegationRevoke, MethodDispatchMerge, MethodDispatchMerges, MethodDispatchCancelMerge, MethodDispatchResolveMerge:
		return true
	case MethodDispatchPrepareOrderV2, MethodDispatchWorkOrderV2, MethodDispatchAuthorizeV2, MethodDispatchStartV2, MethodDispatchRevokeV2, MethodDispatchEvidenceV2:
		return true
	}
	for _, m := range v118Catalog {
		if m.Name == name {
			return true
		}
	}
	return false
}
func IsDispatchCapability(name string) bool {
	switch name {
	case CapDispatchInspect, CapDispatchExecute, CapDispatchControl, CapDispatchExternal, CapDispatchResolve:
		return true
	}
	return false
}

func DispatchRequired(method string) []string {
	if !IsDispatchMethod(method) {
		return nil
	}
	caps := []string{CapBotInspect, CapBotBindingManage, CapDispatchInspect}
	switch method {
	case MethodRosterAppoint, MethodRosterClone, MethodRosterUpdate, MethodRosterArchive, MethodDispatchStartBatch, MethodDelegationPrepare, MethodDelegationAuthorize, MethodDispatchPrepareOrderV2, MethodDispatchAuthorizeV2, MethodDispatchStartV2, MethodDispatchMerge:
		return append(caps, CapBotInteract, CapBotMemoryRead, CapGoalInspect, CapBotManage, CapGoalManage, CapGoalAuthorize, CapWorkspace, CapExecutionIntent)
	case MethodDispatchPrepareOrder, MethodDispatchAuthorize, MethodDispatchStart:
		return append(caps, CapBotManage, CapBotInteract, CapBotMemoryRead, CapGoalManage, CapGoalAuthorize, CapWorkspace, CapExecutionIntent)
	case MethodDispatchProbe, MethodDispatchAnswerPermission:
		return append(caps, CapBotManage, CapDispatchExecute, CapExternalHarness, CapExecutionIntent, CapWorkspace, CapDaemonDetach)
	case MethodDelegationRevoke, MethodDispatchEffectResolve, MethodDispatchRevoke, MethodDispatchRevokeV2, MethodDispatchCancelMerge, MethodDispatchResolveMerge:
		return append(caps, CapBotManage, CapGoalAuthorize)
	case MethodRosterList, MethodDelegationList, MethodDispatchWorkOrder, MethodDispatchInstruction, MethodDispatchSteer, MethodDispatchWorkOrderV2, MethodDispatchEvidenceV2, MethodDispatchMerges:
		return append(caps, CapBotInteract, CapBotMemoryRead, CapGoalInspect)
	}
	return caps
}
