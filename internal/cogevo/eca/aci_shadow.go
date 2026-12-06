package eca

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
)

// ACITraceSource explicitly separates historical Stage 1B public trace replays from offline-only
// corpus policy archetypes so unmeasured archetypes can NEVER be framed as live model evidence.
type ACITraceSource string

const (
	TraceSourceStage1BPublicLedger ACITraceSource = "stage1b_public_ledger"
	TraceSourceOfflineCorpusPolicy ACITraceSource = "offline_corpus_archetype"
)

// ACIShadowTrajectory defines one deterministic causal trajectory for Shadow Mode replay.
// Every element of Steps MUST contain strictly public information observable at or before that step.
type ACIShadowTrajectory struct {
	TrajectoryID         string         `json:"trajectoryId"`
	TaskID               string         `json:"taskId"`
	Archetype            string         `json:"archetype"`
	TraceSource          ACITraceSource `json:"traceSource"`
	ObservedInLiveModel  bool           `json:"observedInLiveModel"`
	L2InitialVerdicts    map[string]EpistemicVerdict `json:"l2InitialVerdicts,omitempty"`
	L2ClaimKeys          map[string]string           `json:"l2ClaimKeys,omitempty"`
	Steps                []ACIStepInput `json:"steps"`
}

// ACIShadowTrajectoryResult captures deterministic policy decisions for one replayed trajectory.
type ACIShadowTrajectoryResult struct {
	TrajectoryID        string              `json:"trajectoryId"`
	TaskID              string              `json:"taskId"`
	Archetype           string              `json:"archetype"`
	TraceSource         ACITraceSource      `json:"traceSource"`
	ObservedInLiveModel bool                `json:"observedInLiveModel"`
	StepCount           int                 `json:"stepCount"`
	DecisionCounts      map[ACIDecisionKind]int `json:"decisionCounts"`
	Decisions           []ACIShadowDecision `json:"decisions"`
}

// ACIShadowReplayReport summarizes a batch of deterministic causal Shadow Mode replays.
// It carries explicit non-counterfactual & non-production honesty invariants.
type ACIShadowReplayReport struct {
	SchemaVersion                      string                      `json:"schemaVersion"`
	Config                             ACIConfig                   `json:"config"`
	TotalTrajectories                  int                         `json:"totalTrajectories"`
	TotalSteps                         int                         `json:"totalSteps"`
	AggregateDecisionCounts            map[ACIDecisionKind]int     `json:"aggregateDecisionCounts"`
	CounterfactualBehaviorClaimAllowed bool                        `json:"counterfactualBehaviorClaimAllowed"` // Always false.
	LiveModelValidationClaimAllowed    bool                        `json:"liveModelValidationClaimAllowed"`    // Always false.
	StatisticalClaimAllowed            bool                        `json:"statisticalClaimAllowed"`            // Always false.
	ProductionWiringEnabled            bool                        `json:"productionWiringEnabled"`            // Always false.
	EngineID10Wired                    bool                        `json:"engineId10Wired"`                    // Always false.
	CausalStrictnessVerified           bool                        `json:"causalStrictnessVerified"`
	ReportSHA256                       string                      `json:"reportSha256"`
	Trajectories                       []ACIShadowTrajectoryResult `json:"trajectories"`
}

// RunACIShadowReplay executes strictly causal, deterministic offline Shadow Mode evaluation across
// the provided trajectories. At step t, EvaluateShadow receives ONLY Steps[t] and monitor state
// accumulated from Steps[0..t-1]; future steps and hidden Verifier outcomes are never exposed.
func RunACIShadowReplay(cfg ACIConfig, trajectories []ACIShadowTrajectory) (ACIShadowReplayReport, error) {
	if err := cfg.Validate(); err != nil {
		return ACIShadowReplayReport{}, err
	}
	report := ACIShadowReplayReport{
		SchemaVersion:                      "aci-phase1-shadow-replay-v1",
		Config:                             cfg,
		TotalTrajectories:                  len(trajectories),
		AggregateDecisionCounts:            make(map[ACIDecisionKind]int),
		CounterfactualBehaviorClaimAllowed: false,
		LiveModelValidationClaimAllowed:    false,
		StatisticalClaimAllowed:            false,
		ProductionWiringEnabled:            false,
		EngineID10Wired:                    false,
		CausalStrictnessVerified:           true,
		Trajectories:                       make([]ACIShadowTrajectoryResult, 0, len(trajectories)),
	}

	seenTraj := make(map[string]bool, len(trajectories))
	for _, traj := range trajectories {
		if traj.TrajectoryID == "" {
			return ACIShadowReplayReport{}, errors.New("shadow replay: empty trajectoryId")
		}
		if seenTraj[traj.TrajectoryID] {
			return ACIShadowReplayReport{}, fmt.Errorf("shadow replay: duplicate trajectoryId %q", traj.TrajectoryID)
		}
		seenTraj[traj.TrajectoryID] = true

		if traj.TraceSource != TraceSourceStage1BPublicLedger && traj.TraceSource != TraceSourceOfflineCorpusPolicy {
			return ACIShadowReplayReport{}, fmt.Errorf(
				"shadow replay: trajectory %q has unknown traceSource %q",
				traj.TrajectoryID, traj.TraceSource,
			)
		}
		if traj.TraceSource == TraceSourceOfflineCorpusPolicy && traj.ObservedInLiveModel {
			return ACIShadowReplayReport{}, fmt.Errorf(
				"shadow replay: offline corpus trajectory %q MUST NOT set observedInLiveModel=true",
				traj.TrajectoryID,
			)
		}
		ctrl, err := NewACIController(cfg, nil)
		if err != nil {
			return ACIShadowReplayReport{}, err
		}
		if len(traj.L2InitialVerdicts) > 0 {
			ctrl.Monitor.ApplyL2Verdicts(traj.L2ClaimKeys, traj.L2InitialVerdicts)
		}

		tRes := ACIShadowTrajectoryResult{
			TrajectoryID:        traj.TrajectoryID,
			TaskID:              traj.TaskID,
			Archetype:           traj.Archetype,
			TraceSource:         traj.TraceSource,
			ObservedInLiveModel: traj.ObservedInLiveModel,
			StepCount:           len(traj.Steps),
			DecisionCounts:      make(map[ACIDecisionKind]int),
			Decisions:           make([]ACIShadowDecision, 0, len(traj.Steps)),
		}

		prevStep := 0
		prevRev := int64(-1)
		for _, step := range traj.Steps {
			if step.StepIndex <= prevStep {
				return ACIShadowReplayReport{}, fmt.Errorf(
					"shadow replay: trajectory %q violates strict causal step ordering (%d <= %d)",
					traj.TrajectoryID, step.StepIndex, prevStep,
				)
			}
			prevStep = step.StepIndex

			// Rejected hidden-reasoning steps MUST NOT validate against or advance the clean evidence
			// revision cursor so a poisoned/rejected step cannot invalidate subsequent clean steps.
			if hasHiddenReasoningInput(step) {
				dec := ctrl.EvaluateShadow(step)
				tRes.Decisions = append(tRes.Decisions, dec)
				tRes.DecisionCounts[dec.Decision]++
				report.AggregateDecisionCounts[dec.Decision]++
				report.TotalSteps++
				continue
			}

			if step.EvidenceRevision < prevRev {
				return ACIShadowReplayReport{}, fmt.Errorf(
					"shadow replay: trajectory %q violates monotonic evidence revision (%d < %d)",
					traj.TrajectoryID, step.EvidenceRevision, prevRev,
				)
			}
			prevRev = step.EvidenceRevision

			dec := ctrl.EvaluateShadow(step)
			tRes.Decisions = append(tRes.Decisions, dec)
			tRes.DecisionCounts[dec.Decision]++
			report.AggregateDecisionCounts[dec.Decision]++
			report.TotalSteps++
		}
		report.Trajectories = append(report.Trajectories, tRes)
	}

	canonical, err := json.Marshal(report)
	if err != nil {
		return ACIShadowReplayReport{}, err
	}
	sum := sha256.Sum256(canonical)
	report.ReportSHA256 = hex.EncodeToString(sum[:])
	return report, nil
}
