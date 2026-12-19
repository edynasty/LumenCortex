package backend

import (
	"context"
	"strconv"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

// ContextGraphView is Desktop's existing graph shape, populated only from the Host projection.
// Host node IDs and source refs are opaque handles, not runtime IDs or filesystem paths.
type ContextGraphView struct {
	SessionID          string                `json:"sessionId"`
	StateVersion       int64                 `json:"stateVersion"`
	CapturedAt         time.Time             `json:"capturedAt"`
	Nodes              []ContextGraphNode    `json:"nodes"`
	Links              []hostapi.ContextLink `json:"links"`
	Attention          []ContextGraphAlert   `json:"attention"`
	Truncated          bool                  `json:"truncated"`
	PrunedThrough      uint64                `json:"prunedThrough"`
	RejectedCandidates int                   `json:"rejectedCandidates"`
	AlertCoverage      string                `json:"alertCoverage"`
}

type ContextGraphNode struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	SourceRef  string `json:"sourceRef"`
	Status     string `json:"status"`
	Validation string `json:"validation"`
	Freshness  string `json:"freshness"`
}

type ContextGraphAlert struct {
	NodeID     string `json:"nodeId"`
	Reason     string `json:"reason"`
	Summary    string `json:"summary"`
	SourceRef  string `json:"sourceRef"`
	Validation string `json:"validation"`
	Freshness  string `json:"freshness"`
}

func (r *Runtime) GetSessionContextWindow(ctx context.Context, id string) (hostapi.ContextWindowView, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, err := r.hostLocked()
	if err != nil {
		return hostapi.ContextWindowView{}, err
	}
	return h.client.SessionContextWindow(ctx, hostapi.ContextWindowRequest{Scope: h.client.Session(id)})
}

func (r *Runtime) GetVerification(ctx context.Context, id string) (hostapi.VerificationView, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, err := r.hostLocked()
	if err != nil {
		return hostapi.VerificationView{}, err
	}
	return h.client.VerificationGet(ctx, hostapi.VerificationGetRequest{Scope: h.client.Session(id)})
}

func (h *hostAdapter) contextGraph(ctx context.Context, id string) (ContextGraphView, error) {
	req := hostapi.ContextGraphRequest{
		Scope:             h.client.Session(id),
		IncludeExperience: cognitionEnabled() && h.supported(hostapi.CapSessionContextExperience) == nil,
	}
	view, err := h.client.SessionContextGraph(ctx, req)
	if req.IncludeExperience && (isHostCode(err, hostapi.CodeNotSupported) || isHostCode(err, hostapi.CodePermissionDenied)) {
		// The optional grant can be revoked after negotiation. Retry only the narrower Host query.
		req.IncludeExperience = false
		view, err = h.client.SessionContextGraph(ctx, req)
	}
	if err != nil {
		return ContextGraphView{}, err
	}
	return contextGraphFromHost(view), nil
}

func contextGraphFromHost(v hostapi.ContextGraphView) ContextGraphView {
	// The Host encodes these integer fields as canonical decimal strings; keep the existing Wails
	// numeric fields, which the inspector uses for snapshot display and the pruned indicator.
	version, _ := strconv.ParseInt(v.StateVersion, 10, 64)
	pruned, _ := strconv.ParseUint(v.PrunedThrough, 10, 64)
	out := ContextGraphView{
		SessionID: v.Scope.SessionID, StateVersion: version, CapturedAt: v.CapturedAt,
		Nodes: make([]ContextGraphNode, len(v.Nodes)), Links: v.Links,
		Attention: make([]ContextGraphAlert, len(v.Attention)), Truncated: v.Truncated,
		PrunedThrough: pruned, AlertCoverage: v.AlertCoverage,
	}
	for i, node := range v.Nodes {
		out.Nodes[i] = ContextGraphNode{
			ID: node.ID, Kind: node.Kind, SourceRef: node.Source.Ref,
			Status: node.Status, Validation: node.Validation, Freshness: node.Freshness,
		}
	}
	for i, alert := range v.Attention {
		out.Attention[i] = ContextGraphAlert{
			NodeID: alert.NodeID, Reason: alert.Reason, Validation: alert.Validation, Freshness: alert.Freshness,
		}
	}
	return out
}
