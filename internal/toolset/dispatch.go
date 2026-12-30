package toolset

import "github.com/edynasty/LumenCortex/protocol"

const (
	ToolWorkspaceList     = "workspace_list"
	ToolWorkspaceDispatch = "workspace_dispatch"
	ToolWorkspaceSteer    = "workspace_steer"
	ToolWorkspaceCancel   = "workspace_cancel"
)

// WorkspaceSpecs are private Home operations. Keep the order and content
// independent of the active binding, worker status and available orders.
func WorkspaceSpecs() []protocol.ToolSpec {
	revision := map[string]any{"type": "integer", "minimum": 1}
	return []protocol.ToolSpec{
		{Name: ToolWorkspaceList, Permission: PermissionState, Description: "List this Goal's authorized workspace orders. Call alone. A binding is not execution permission. Use nextCursor for another page.", Parameters: obj(map[string]any{"cursor": str(), "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 50}, "includeBlocked": map[string]any{"type": "boolean"}})},
		{Name: ToolWorkspaceDispatch, Permission: PermissionState, Description: "Stage one already approved work order. Call alone. This pauses the Goal for a result; staging is not success. Omit harness to use the approved value.", Parameters: obj(map[string]any{"bindingId": str(), "workOrderRef": str(), "expectedOrderRevision": revision, "harness": map[string]any{"type": "string", "enum": []string{"lcx", "omp"}}}, "bindingId", "workOrderRef", "expectedOrderRevision")},
		{Name: ToolWorkspaceSteer, Permission: PermissionState, Description: "Queue a previously submitted instruction for the exact native dispatch. Call alone. Queued does not mean observed.", Parameters: obj(map[string]any{"dispatchId": str(), "expectedControlRevision": revision, "instructionRef": str()}, "dispatchId", "expectedControlRevision", "instructionRef")},
		{Name: ToolWorkspaceCancel, Permission: PermissionState, Description: "Request cancellation of one dispatch by revision. Call alone. This does not undo effects or prove cleanup.", Parameters: obj(map[string]any{"dispatchId": str(), "expectedControlRevision": revision, "reason": map[string]any{"type": "string", "enum": []string{"no_longer_needed", "scope_changed", "owner_request"}}}, "dispatchId", "expectedControlRevision", "reason")},
	}
}
