package backend

import (
	"context"
	"github.com/edynasty/LumenCortex/hostapi"
)

// Scope, attachment and namespace are all derived from one generation pin.
type DispatchHoldQuery struct {
	After int64 `json:"after"`
	Limit int   `json:"limit"`
}
type DispatchHoldResolution struct {
	Home                  string `json:"home"`
	DispatchID            string `json:"dispatchId"`
	Incarnation           string `json:"incarnation"`
	CheckoutID            string `json:"checkoutId"`
	ExpectedFence         int64  `json:"expectedFence"`
	Digest                string `json:"digest"`
	ProcessTreeStopped    bool   `json:"processTreeStopped"`
	CheckoutClean         bool   `json:"checkoutClean"`
	ExternalSessionClosed bool   `json:"externalSessionClosed"`
}
type HubRespawnDriftedRequest struct {
	ParentSessionID     string `json:"parentSessionId"`
	TaskID              string `json:"taskId"`
	ChildSessionID      string `json:"childSessionId"`
	WorkUnitID          string `json:"workUnitId"`
	ExpectedContractRev int64  `json:"expectedContractRev"`
	ExpectedRevision    int64  `json:"expectedRevision"`
}

func (r *Runtime) DispatchHolds(ctx context.Context, generation uint64, q DispatchHoldQuery) (hostapi.DispatchHoldPage, error) {
	pin, err := r.pinWorkspace()
	if err != nil {
		return hostapi.DispatchHoldPage{}, err
	}
	if pin.generation != generation || pin.attachmentID == "" {
		return hostapi.DispatchHoldPage{}, ErrWorkspaceChanged
	}
	c := pin.host.client
	return c.WorktreesDispatchHolds(ctx, hostapi.DispatchHoldQuery{Scope: c.Workspace(), AttachmentID: pin.attachmentID, After: q.After, Limit: q.Limit})
}
func (r *Runtime) ResolveDispatchHold(ctx context.Context, generation uint64, ref hostapi.RecoveryCommandRef, q DispatchHoldResolution) (hostapi.DispatchHoldReceipt, error) {
	pin, meta, err := r.applyCommand(generation, ref)
	if err != nil {
		return hostapi.DispatchHoldReceipt{}, err
	}
	c := pin.host.client
	view, _, err := c.WorktreesResolveDispatchHold(ctx, meta, hostapi.DispatchHoldResolution{Scope: c.Workspace(), AttachmentID: pin.attachmentID,
		Home: q.Home, DispatchID: q.DispatchID, Incarnation: q.Incarnation, CheckoutID: q.CheckoutID, ExpectedFence: q.ExpectedFence, Digest: q.Digest, ProcessTreeStopped: q.ProcessTreeStopped, CheckoutClean: q.CheckoutClean, ExternalSessionClosed: q.ExternalSessionClosed})
	return view, err
}
func (r *Runtime) RespawnDriftedHubTask(ctx context.Context, generation uint64, ref hostapi.RecoveryCommandRef, q HubRespawnDriftedRequest) (HubCommandOutcome, error) {
	pin, meta, err := r.applyCommand(generation, ref)
	if err != nil {
		return HubCommandOutcome{}, err
	}
	c := pin.host.client
	view, _, err := c.HubRespawnDriftedTask(ctx, meta, hostapi.HubRespawnDriftedRequest{Scope: c.Session(q.ParentSessionID), AttachmentID: pin.attachmentID,
		TaskID: q.TaskID, ChildSessionID: q.ChildSessionID, WorkUnitID: q.WorkUnitID, ExpectedContractRev: q.ExpectedContractRev, ExpectedRevision: q.ExpectedRevision})
	if err != nil {
		return HubCommandOutcome{}, err
	}
	agent, err := hubViewAgent(view.Agent)
	if err != nil {
		return HubCommandOutcome{}, err
	}
	return HubCommandOutcome{Status: view.Status, Verb: view.Verb, CommandID: view.CommandID, Code: view.Code, Error: view.Error, Note: view.Note, Target: view.Target, Duplicate: view.Duplicate, Agent: agent, ExpectedRevision: view.ExpectedRevision, Revision: view.Revision}, nil
}
