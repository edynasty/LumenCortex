package toolset

import "github.com/edynasty/LumenCortex/protocol"

const (
	ToolWorkspaceOrderDerive = "workspace_order_derive"
	ToolWorkspaceList        = "workspace_list"
	ToolWorkspaceDispatch    = "workspace_dispatch"
	ToolWorkspaceSteer       = "workspace_steer"
	ToolWorkspaceCancel      = "workspace_cancel"
)

// WorkspaceSpecs are private Home operations. Keep the order and content
// independent of the active binding, worker status and available orders.
func WorkspaceSpecs() []protocol.ToolSpec {
	revision := map[string]any{"type": "integer", "minimum": 1}
	slot := obj(map[string]any{"slotNo": map[string]any{"type": "integer", "minimum": 1, "maximum": 8}, "workOrderRef": str(), "expectedOrderRevision": revision}, "slotNo", "workOrderRef", "expectedOrderRevision")
	return []protocol.ToolSpec{
		{Name: ToolWorkspaceList, Permission: PermissionState, Description: "List this Goal's authorized workspace orders. Call alone. A binding is not execution permission. Use nextCursor for another page.", Parameters: obj(map[string]any{"cursor": str(), "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 50}, "includeBlocked": map[string]any{"type": "boolean"}})},
		{Name: ToolWorkspaceDispatch, Permission: PermissionState, Description: "Call alone. Stage one approved order (workOrderRef + expectedOrderRevision) OR slots of 1–8 authorized delegated orders with distinct slotNo and disjoint writes at one base. Never mix forms. Staging is not success.", Parameters: obj(map[string]any{"bindingId": str(), "slots": map[string]any{"type": "array", "minItems": 1, "maxItems": 8, "items": slot}, "workOrderRef": str(), "expectedOrderRevision": revision, "harness": map[string]any{"type": "string", "enum": []string{"lcx", "omp"}}}, "bindingId")},
		{Name: ToolWorkspaceSteer, Permission: PermissionState, Description: "Queue a previously submitted instruction for the exact native dispatch. Call alone. Queued does not mean observed.", Parameters: obj(map[string]any{"dispatchId": str(), "expectedControlRevision": revision, "instructionRef": str()}, "dispatchId", "expectedControlRevision", "instructionRef")},
		{Name: ToolWorkspaceCancel, Permission: PermissionState, Description: "Request cancellation of one dispatch by revision. Call alone. This does not undo effects or prove cleanup.", Parameters: obj(map[string]any{"dispatchId": str(), "expectedControlRevision": revision, "reason": map[string]any{"type": "string", "enum": []string{"no_longer_needed", "scope_changed", "owner_request"}}}, "dispatchId", "expectedControlRevision", "reason")},
	}
}

// Keep live identities, ceilings and order refs in bounded tool results,
// never in a tool definition shared by consecutive control requests.
func DeriveOrderSpec() protocol.ToolSpec {
	number := map[string]any{"type": "integer", "minimum": 0}
	limits := map[string]any{"externalFallback": map[string]any{"type": "boolean"}}
	for _, k := range []string{"maxRequests", "maxTools", "maxWallMs", "maxChangedFiles", "maxChangeBytes", "maxPatchBytes", "deadlineMs", "verifyMs"} {
		limits[k] = number
	}
	list := map[string]any{"type": "array", "items": str(), "maxItems": 32}
	return protocol.ToolSpec{Name: ToolWorkspaceOrderDerive, Permission: PermissionState, Description: "Derive a narrower order from the active envelope returned by workspace_list. Call alone. Use [] for read-only paths. Omit limits and guardChecks to inherit their approved values. An order is not a dispatch: pass the returned workOrderRef to workspace_dispatch.", Parameters: obj(map[string]any{"envelopeId": str(), "expectedRevision": map[string]any{"type": "integer", "minimum": 1}, "objective": str(), "harness": map[string]any{"type": "string", "enum": []string{"lcx", "omp"}}, "paths": list, "guardChecks": list, "seatId": str(), "seatRevision": map[string]any{"type": "integer", "minimum": 1}, "cognitionMode": map[string]any{"type": "string", "enum": []string{"disabled", "read_only", "read_propose"}}, "limits": obj(limits)}, "envelopeId", "expectedRevision", "objective", "harness", "paths")}
}

const ToolReportContractDrift = "report_contract_drift"

func ContractDriftSpec() protocol.ToolSpec {
	return protocol.ToolSpec{Name: ToolReportContractDrift, Permission: PermissionState, Description: "Stop this worker because its assigned contract no longer applies. Call alone. No progress or success is certified.", Parameters: obj(map[string]any{})}
}
