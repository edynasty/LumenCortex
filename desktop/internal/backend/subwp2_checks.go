package backend

import (
	"context"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

// CheckAcceptanceTarget is the snapshot the user saw, not a request to accept the latest check.
type CheckAcceptanceTarget struct {
	SpecDigest    string `json:"specDigest"`
	ApprovalEpoch int64  `json:"approvalEpoch"`
	Fingerprint   string `json:"fingerprint"`
	DecisionRef   string `json:"decisionRef,omitempty"`
}

type CheckSpecView struct {
	ID             string   `json:"id"`
	Kind           string   `json:"kind"`
	Source         string   `json:"source"`
	Required       bool     `json:"required"`
	Files          []string `json:"files,omitempty"`
	CommandSummary string   `json:"commandSummary,omitempty"`
}

type CheckInfo struct {
	Spec       CheckSpecView                 `json:"spec"`
	SpecDigest string                        `json:"specDigest"`
	Approved   bool                          `json:"approved"`
	Satisfied  bool                          `json:"satisfied"`
	Deciding   *CheckResult                  `json:"deciding,omitempty"`
	Newest     *CheckResult                  `json:"newest,omitempty"`
	Acceptance *hostapi.AcceptanceTargetView `json:"acceptance,omitempty"`
	Refused    string                        `json:"refused,omitempty"`
}

type ChecksInfo struct {
	SessionID          string                      `json:"sessionId"`
	Env                hostapi.WP8CheckEnvironment `json:"env"`
	SetDigest          string                      `json:"setDigest"`
	Approved           bool                        `json:"approved"`
	Epoch              int64                       `json:"epoch,omitempty"`
	ApprovalRevision   int64                       `json:"approvalRevision,omitempty"`
	Checks             []CheckInfo                 `json:"checks"`
	WarningCodes       []string                    `json:"warningCodes"`
	TrustActionAllowed bool                        `json:"trustActionAllowed"`
}

func (r *Runtime) SessionChecks(ctx context.Context, sessionID string) (ChecksInfo, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return ChecksInfo{}, err
	}
	v, err := h.client.WP8ChecksSessionDetail(ctx, hostapi.WP8ChecksSessionDetailRequest{Scope: h.client.Session(sessionID)})
	if err != nil {
		return ChecksInfo{}, err
	}
	out := ChecksInfo{SessionID: v.SessionID, Env: v.Env, SetDigest: v.SetDigest, Approved: v.Approved, Epoch: v.Epoch,
		ApprovalRevision: v.ApprovalRevision, WarningCodes: v.WarningCodes, TrustActionAllowed: v.TrustActionAllowed,
		Checks: make([]CheckInfo, 0, len(v.Checks))}
	for _, c := range v.Checks {
		out.Checks = append(out.Checks, CheckInfo{
			Spec:       CheckSpecView{ID: c.ID, Kind: c.Kind, Source: c.Source, Required: c.Required, Files: c.Files, CommandSummary: c.CommandSummary},
			SpecDigest: c.SpecDigest, Approved: c.Approved, Satisfied: c.Satisfied,
			Deciding: checkResultFromHost(c.Deciding), Newest: checkResultFromHost(c.Newest), Acceptance: c.Acceptance, Refused: c.Refused,
		})
	}
	return out, nil
}

func checkResultFromHost(v *hostapi.WP8CheckResult) *CheckResult {
	if v == nil {
		return nil
	}
	return &CheckResult{Seq: v.Seq, WorkUnitID: v.WorkUnitID, Check: v.CheckID, Kind: v.Kind, Status: v.Status,
		Provenance: v.Provenance, Fingerprint: v.Fingerprint, SpecDigest: v.SpecDigest, ApprovalEpoch: v.ApprovalEpoch,
		EpisodeID: v.EpisodeID, EpisodeStatus: v.EpisodeStatus, Artifacts: v.ArtifactHashes, At: v.At}
}

func (r *Runtime) AcceptCheck(ctx context.Context, sessionID, checkID string, target CheckAcceptanceTarget) (CheckResult, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return CheckResult{}, err
	}
	v, err := h.client.AcceptCheckResult(ctx, hostapi.AcceptCheckResultRequest{
		Scope: h.client.Session(sessionID), CheckID: checkID, ExpectedSpecDigest: target.SpecDigest,
		ExpectedApprovalEpoch: target.ApprovalEpoch, ExpectedFingerprint: target.Fingerprint, DecisionRef: target.DecisionRef,
	})
	if err != nil {
		return CheckResult{}, err
	}
	return CheckResult{Seq: v.Seq, Check: v.CheckID, Status: v.Status, Provenance: v.Provenance, Fingerprint: v.Fingerprint,
		SpecDigest: v.SpecDigest, ApprovalEpoch: v.ApprovalEpoch, EpisodeID: v.EpisodeID, EpisodeStatus: v.EpisodeStatus, At: v.At}, nil
}

type SubagentNode struct {
	SessionID       string                   `json:"sessionId"`
	ParentSessionID string                   `json:"parentSessionId,omitempty"`
	Kind            string                   `json:"kind"`
	Mode            string                   `json:"mode,omitempty"`
	Agent           string                   `json:"agent,omitempty"`
	Goal            string                   `json:"goal"`
	Status          string                   `json:"status"`
	RunID           string                   `json:"runId,omitempty"`
	ModelRef        string                   `json:"modelRef,omitempty"`
	Active          bool                     `json:"active"`
	Withdrawn       bool                     `json:"withdrawn,omitempty"`
	Verification    string                   `json:"verification,omitempty"`
	Completion      string                   `json:"completion,omitempty"`
	CreatedAt       *time.Time               `json:"createdAt,omitempty"`
	UpdatedAt       *time.Time               `json:"updatedAt,omitempty"`
	Runtime         *hostapi.WP8ChildRuntime `json:"runtime,omitempty"`
	Delivery        *hostapi.WP8Delivery     `json:"delivery,omitempty"`
	Review          *hostapi.WP8ChildReview  `json:"review,omitempty"`
	Usage           *hostapi.WP8Usage        `json:"usage,omitempty"`
	Children        []SubagentNode           `json:"children,omitempty"`
}

type SubagentTreeView struct {
	Nodes      []SubagentNode `json:"nodes"`
	Incomplete bool           `json:"incomplete"`
}

func (r *Runtime) SubagentTree(ctx context.Context, parentSessionID string) (SubagentTreeView, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return SubagentTreeView{}, err
	}
	v, err := h.client.WP8SubagentsTreeDetail(ctx, hostapi.WP8SubagentsTreeDetailRequest{Scope: h.client.Session(parentSessionID)})
	if err != nil {
		return SubagentTreeView{}, err
	}
	return SubagentTreeView{Nodes: subagentNodesFromHost(v.Nodes), Incomplete: v.Incomplete}, nil
}

func subagentNodesFromHost(nodes []hostapi.WP8ChildNode) []SubagentNode {
	if len(nodes) == 0 {
		return []SubagentNode{}
	}
	out := make([]SubagentNode, 0, len(nodes))
	for _, n := range nodes {
		v := SubagentNode{SessionID: n.SessionID, ParentSessionID: n.ParentSessionID, Kind: n.Kind, Mode: n.Mode,
			Agent: n.AgentID, Goal: n.Goal, RunID: n.RunID, ModelRef: n.ModelRef, Withdrawn: n.Withdrawn,
			Verification: n.Verification, Completion: n.Completion, CreatedAt: n.CreatedAt, UpdatedAt: n.UpdatedAt,
			Runtime: n.Runtime, Delivery: n.Delivery, Review: n.Review, Usage: n.Usage}
		if len(n.Children) > 0 {
			v.Children = subagentNodesFromHost(n.Children)
		}
		if n.Status != nil {
			v.Status = string(*n.Status)
		}
		if n.Active != nil {
			v.Active = *n.Active
		}
		out = append(out, v)
	}
	return out
}
