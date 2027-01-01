package host

import (
	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/dispatch"
)

func CandidateSpec(p hostapi.Candidate) *dispatch.Candidate {
	checks := func(src []hostapi.PinnedCheck) []dispatch.PinnedCheck {
		var out []dispatch.PinnedCheck
		for _, v := range src {
			x := dispatch.PinnedCheck{ID: v.ID, SpecDigest: v.SpecDigest, ApprovalEpoch: v.ApprovalEpoch}
			for _, d := range v.ReadOnlyDeps {
				x.ReadOnlyDeps = append(x.ReadOnlyDeps, config.ReadOnlyDep(d))
			}
			out = append(out, x)
		}
		return out
	}
	c := &dispatch.Candidate{Mode: p.Mode, BaseOID: p.BaseOID, TargetBranch: p.TargetBranch, RequiredKeys: p.RequiredKeys, ReadDeps: p.ReadDeps, Tools: p.Tools, ProtectedPaths: p.ProtectedPaths, AllowProtectedEditPaths: p.AllowProtectedEditPaths, AllowPrePassingAcceptance: p.AllowPrePassingAcceptance, GuardChecks: checks(p.GuardChecks), AcceptanceChecks: checks(p.AcceptanceChecks), AllowedChecks: checks(p.AllowedChecks)}
	for _, pin := range p.PinnedContracts {
		c.PinnedContracts = append(c.PinnedContracts, dispatch.PathPin(pin))
	}
	for _, d := range p.IgnoredDecisions {
		c.IgnoredDecisions = append(c.IgnoredDecisions, dispatch.IgnoreDecision(d))
	}
	return c
}
func DispatchSpecV2(p hostapi.WorkOrderSpecV2) dispatch.Spec {
	l := p.Limits
	return dispatch.Spec{GoalID: p.GoalID, BindingID: p.BindingID, Harness: p.Harness, Objective: p.Objective, Paths: p.Paths, FinalSHA256: p.FinalSHA256, Activation: p.Activation, SpecVersion: p.SpecVersion, Candidate: CandidateSpec(p.Candidate), Limits: dispatch.Limits{VerifyMS: l.VerifyMS, Requests: l.Requests, Tools: l.Tools, WallMS: l.WallMS, DeadlineMS: l.DeadlineMS, Files: l.Files, Bytes: l.Bytes, PatchBytes: l.PatchBytes}}
}
func candidateView(p dispatch.Candidate) hostapi.Candidate {
	checks := func(src []dispatch.PinnedCheck) []hostapi.PinnedCheck {
		var out []hostapi.PinnedCheck
		for _, v := range src {
			x := hostapi.PinnedCheck{ID: v.ID, SpecDigest: v.SpecDigest, ApprovalEpoch: v.ApprovalEpoch}
			for _, d := range v.ReadOnlyDeps {
				x.ReadOnlyDeps = append(x.ReadOnlyDeps, hostapi.ReadOnlyDep(d))
			}
			out = append(out, x)
		}
		return out
	}
	c := hostapi.Candidate{Mode: p.Mode, BaseOID: p.BaseOID, TargetBranch: p.TargetBranch, RequiredKeys: p.RequiredKeys, ReadDeps: p.ReadDeps, Tools: p.Tools, ProtectedPaths: p.ProtectedPaths, AllowProtectedEditPaths: p.AllowProtectedEditPaths, AllowPrePassingAcceptance: p.AllowPrePassingAcceptance, GuardChecks: checks(p.GuardChecks), AcceptanceChecks: checks(p.AcceptanceChecks), AllowedChecks: checks(p.AllowedChecks)}
	for _, pin := range p.PinnedContracts {
		c.PinnedContracts = append(c.PinnedContracts, hostapi.PathPin(pin))
	}
	for _, d := range p.IgnoredDecisions {
		c.IgnoredDecisions = append(c.IgnoredDecisions, hostapi.IgnoreDecision(d))
	}
	return c
}
func WorkOrderViewV2(p dispatch.Spec) hostapi.WorkOrderSpecV2 {
	l := p.Limits
	return hostapi.WorkOrderSpecV2{GoalID: p.GoalID, BindingID: p.BindingID, Harness: p.Harness, Objective: p.Objective, Paths: p.Paths, FinalSHA256: p.FinalSHA256, Activation: p.Activation, SpecVersion: p.SpecVersion, Candidate: candidateView(*p.Candidate), Limits: hostapi.DispatchLimitsV2{VerifyMS: l.VerifyMS, Requests: l.Requests, Tools: l.Tools, WallMS: l.WallMS, DeadlineMS: l.DeadlineMS, Files: l.Files, Bytes: l.Bytes, PatchBytes: l.PatchBytes}}
}
