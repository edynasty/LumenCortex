package host

import (
	"encoding/json"
	"github.com/edynasty/LumenCortex/hostapi"
)

// A command replays only its disposition and stable identifiers. Fresh detail
// requires the corresponding read method and current authorization.
func v17ReceiptReply(resp any) (json.RawMessage, error) {
	switch r := resp.(type) {
	case hostapi.GitActionView, hostapi.HubConfigureView, hostapi.SkillMutationView:
		return json.Marshal(r)
	case hostapi.SessionView:
		return json.Marshal(hostapi.SessionView{SessionID: r.SessionID, Harness: r.Harness})
	case hostapi.WP8WorktreeRuntime:
		return json.Marshal(hostapi.WP8WorktreeRuntime{Kind: r.Kind, Head: r.Head})
	case hostapi.WorktreesApplyView:
		return json.Marshal(hostapi.WorktreesApplyView{Applied: r.Applied, TargetHead: r.TargetHead, BlockedReason: r.BlockedReason, Incomplete: r.Incomplete})
	case hostapi.WorktreesRemoveView:
		if r.Result != nil {
			r.Result = &hostapi.WorktreesCleanupView{Action: r.Result.Action}
		}
		if r.Refusal != nil {
			r.Refusal = &hostapi.WorktreesRemoveRefusal{Reason: r.Refusal.Reason}
		}
		return json.Marshal(r)
	case hostapi.TaskStateEditView:
		return json.Marshal(hostapi.TaskStateEditView{SessionID: r.SessionID, Version: r.Version, PendingEdits: r.PendingEdits})
	case hostapi.HubMessagesSendView:
		r.Message.Body = ""
		return json.Marshal(r)
	case hostapi.HubCommandOutcomeView:
		r.Error, r.Note, r.Target = "", "", ""
		r.Agent = hostapi.WP8HubAgent{SessionID: r.Agent.SessionID, RunID: r.Agent.RunID, State: r.Agent.State, Revision: r.Agent.Revision}
		return json.Marshal(r)
	case hostapi.ExecutionTaskView:
		r.Runtime.Branch = ""
		r.Base = ""
		return json.Marshal(r)
	case hostapi.ExecutionRunShellView:
		r.Stdout, r.Stderr = nil, nil
		return json.Marshal(r)
	default:
		return nil, hostapi.NewError(hostapi.CodeInternal, "")
	}
}
