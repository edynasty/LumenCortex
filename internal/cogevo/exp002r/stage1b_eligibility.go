package exp002r

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

const (
	// ForkProtocolOrganicTStar is the original Stage 1 protocol where the model
	// drives prefork turns until a qualifying failure occurs at t*.
	ForkProtocolOrganicTStar = "organic_t_star"
	// ForkProtocolStage1BBaselineT0 is the Stage 1B protocol where the harness
	// deterministically reproduces the task's baseline test failure at t0 inside
	// the OS sandbox with zero prefork LLM calls and zero prefork precedent access.
	ForkProtocolStage1BBaselineT0 = "stage1b_harness_baseline_t0"

	Stage1BEligibilityStatusEligible        = "eligible_for_paired_fork"
	Stage1BEligibilityStatusNegativeControl = "negative_control_unmatched"
	Stage1BEligibilityStatusIneligible      = "ineligible_baseline_not_reproduced"
)

// Stage1BTaskEligibility captures deterministic offline t0 baseline failure
// reproduction and precedent-matching eligibility for one corpus task.
type Stage1BTaskEligibility struct {
	TaskID                    string             `json:"taskId"`
	Cohort                    string             `json:"cohort"`
	Archetype                 PrecedentArchetype `json:"archetype"`
	InitialGitCommitSHA       string             `json:"initialGitCommitSha"`
	BaselineCommand           string             `json:"baselineCommand"`
	BaselineExitCode          *int               `json:"baselineExitCode,omitempty"`
	BaselineDisposition       ToolDisposition    `json:"baselineDisposition"`
	OutputTruncated           bool               `json:"outputTruncated,omitempty"`
	OutputSHA256              string             `json:"outputSha256"`
	ObservedDiagnosticClass   string             `json:"observedDiagnosticClass"`
	MatchedPrecedentLocator   string             `json:"matchedPrecedentLocator,omitempty"`
	MatchedPrecedentSession   string             `json:"matchedPrecedentSession,omitempty"`
	AccessiblePrecedentsCount int                `json:"accessiblePrecedentsCount"`
	PreforkPrecedentIsolated  bool               `json:"preforkPrecedentIsolated"`
	PreforkExposureAuditCount int                `json:"preforkExposureAuditCount"`
	EligibilityStatus         string             `json:"eligibilityStatus"`
}

// Stage1BEligibilityReport is the deterministic offline 20-task eligibility
// matrix generated before any Stage 1B live network execution.
type Stage1BEligibilityReport struct {
	SchemaVersion           string                   `json:"schemaVersion"`
	ForkProtocol            string                   `json:"forkProtocol"`
	ForkPointKind           string                   `json:"forkPointKind"`
	Cohort                  string                   `json:"cohort"`
	CorpusManifestSHA256    string                   `json:"corpusManifestSha256"`
	ManifestFilesVerified   int                      `json:"manifestFilesVerified"`
	SandboxInfo             SandboxInfo              `json:"sandboxInfo"`
	EnvironmentFingerprint  string                   `json:"environmentFingerprint"`
	BaselineCommand         string                   `json:"baselineCommand"`
	TotalTasks              int                      `json:"totalTasks"`
	EligiblePairedTasks     int                      `json:"eligiblePairedTasks"`
	NegativeControlTasks    int                      `json:"negativeControlTasks"`
	IneligibleTasks         int                      `json:"ineligibleTasks"`
	ArchetypeCounts         map[string]int           `json:"archetypeCounts"`
	EligibleByArchetype     map[string]int           `json:"eligibleByArchetype"`
	Tasks                   []Stage1BTaskEligibility `json:"tasks"`
	StatisticalClaimAllowed bool                     `json:"statisticalClaimAllowed"`
}

// reproduceBaselineFailureT0 runs the frozen single-process unittest command
// inside an isolated, precedent-disabled Seatbelt sandbox to reproduce the
// task's deterministic baseline failure at t0.
func reproduceBaselineFailureT0(
	ctx context.Context,
	preforkWS, preforkHome string,
	forbiddenPaths []string,
	envWhitelist map[string]string,
) (ToolExecutionResult, *IsolatedToolRuntime) {
	rt := NewIsolatedToolRuntime("prefork", preforkWS, preforkHome, forbiddenPaths, envWhitelist, nil)
	rt.PrecedentAccessDisabled = true
	argsRaw, _ := json.Marshal(map[string]string{"command": stageUnittestCommand})
	res := rt.Execute(ctx, ToolCall{
		ID:   "harness_t0_baseline",
		Name: "bash",
		Args: argsRaw,
	})
	return res, rt
}

// EvaluateStage1BBaselineEligibility executes deterministic offline t0 baseline
// failure reproduction across all tasks in corpusRoot (zero network calls,
// zero LLM calls, real OS Seatbelt sandbox, prefork precedent isolation).
func EvaluateStage1BBaselineEligibility(ctx context.Context, corpusRoot string) (Stage1BEligibilityReport, error) {
	sandboxInfo, err := CurrentSandboxInfo()
	if err != nil {
		return Stage1BEligibilityReport{}, fmt.Errorf("OS kernel sandbox unavailable: %w", err)
	}
	envInfo, err := frozenStageEnvironment()
	if err != nil {
		return Stage1BEligibilityReport{}, err
	}
	manifestCount, err := VerifyCorpusManifest(corpusRoot)
	if err != nil {
		return Stage1BEligibilityReport{}, fmt.Errorf("verify corpus manifest: %w", err)
	}
	manifestBytes, err := os.ReadFile(filepath.Join(corpusRoot, "MANIFEST.sha256"))
	if err != nil {
		return Stage1BEligibilityReport{}, err
	}
	idx, specs, err := LoadStage1Corpus(corpusRoot)
	if err != nil {
		return Stage1BEligibilityReport{}, fmt.Errorf("load stage1 corpus: %w", err)
	}
	workRoot, err := os.MkdirTemp("", "exp002r-stage1b-eligibility-*")
	if err != nil {
		return Stage1BEligibilityReport{}, err
	}
	defer os.RemoveAll(workRoot)

	envWhitelist := map[string]string{
		"LC_ALL": "C",
		"LANG":   "C",
		"TZ":     "UTC",
	}
	activeStart := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)

	report := Stage1BEligibilityReport{
		SchemaVersion:           "exp002r-stage1b-baseline-eligibility-v1",
		ForkProtocol:            ForkProtocolStage1BBaselineT0,
		ForkPointKind:           ForkPointKindHarnessBaselineT0,
		Cohort:                  idx.Cohort,
		CorpusManifestSHA256:    sha256Hex(manifestBytes),
		ManifestFilesVerified:   manifestCount,
		SandboxInfo:             sandboxInfo,
		EnvironmentFingerprint:  envInfo.Fingerprint,
		BaselineCommand:         stageUnittestCommand,
		TotalTasks:              len(specs),
		ArchetypeCounts:         map[string]int{},
		EligibleByArchetype:     map[string]int{},
		Tasks:                   make([]Stage1BTaskEligibility, 0, len(specs)),
		StatisticalClaimAllowed: false,
	}

	for _, spec := range specs {
		taskDir := filepath.Join(workRoot, spec.TaskID)
		wsDir := filepath.Join(taskDir, "prefork_workspace")
		homeDir := filepath.Join(taskDir, "prefork_home")
		if err := os.MkdirAll(homeDir, 0o755); err != nil {
			return Stage1BEligibilityReport{}, err
		}
		headSHA, err := MaterializeTaskWorkspace(corpusRoot, spec, wsDir)
		if err != nil {
			return Stage1BEligibilityReport{}, fmt.Errorf("materialize %s: %w", spec.TaskID, err)
		}
		res, rt := reproduceBaselineFailureT0(ctx, wsDir, homeDir, spec.ForbiddenPaths, envWhitelist)
		diagClass := extractObservedDiagnosticClass(res.Output)
		var matched *HistoricalPrecedent
		if res.Disposition == ToolDispositionDomainFailure {
			matched = findMatchingPrecedent(spec, activeStart, res.Output)
		}

		entry := Stage1BTaskEligibility{
			TaskID:                    spec.TaskID,
			Cohort:                    spec.Cohort,
			Archetype:                 spec.Archetype,
			InitialGitCommitSHA:       headSHA,
			BaselineCommand:           stageUnittestCommand,
			BaselineExitCode:          res.ExitCode,
			BaselineDisposition:       res.Disposition,
			OutputTruncated:           res.OutputTruncated,
			OutputSHA256:              sha256Hex([]byte(res.Output)),
			ObservedDiagnosticClass:   diagClass,
			AccessiblePrecedentsCount: len(spec.AccessiblePrecedents),
			PreforkPrecedentIsolated:  rt.PrecedentAccessDisabled && len(rt.Precedents) == 0,
			PreforkExposureAuditCount: len(rt.ExposureLog),
		}
		report.ArchetypeCounts[string(spec.Archetype)]++
		switch {
		case res.Disposition != ToolDispositionDomainFailure:
			entry.EligibilityStatus = Stage1BEligibilityStatusIneligible
			report.IneligibleTasks++
		case matched != nil:
			entry.MatchedPrecedentLocator = matched.LocatorRef
			entry.MatchedPrecedentSession = matched.SessionID
			entry.EligibilityStatus = Stage1BEligibilityStatusEligible
			report.EligiblePairedTasks++
			report.EligibleByArchetype[string(spec.Archetype)]++
		default:
			entry.EligibilityStatus = Stage1BEligibilityStatusNegativeControl
			report.NegativeControlTasks++
		}
		report.Tasks = append(report.Tasks, entry)
	}
	return report, nil
}

// WriteStage1BBaselineEligibility writes the JSON eligibility matrix to w.
func WriteStage1BBaselineEligibility(ctx context.Context, w io.Writer, corpusRoot string) error {
	report, err := EvaluateStage1BBaselineEligibility(ctx, corpusRoot)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(report)
}
