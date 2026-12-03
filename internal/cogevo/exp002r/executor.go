package exp002r

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/eca"
)

const (
	ArmSilentControl = "silent_control"
	ArmInjectHint    = "inject_hint"
	ArmPlaceboHint   = "placebo_hint"
)

// ProviderChatRequest is the canonical HTTP request sent exclusively through AdmissionProxy.
type ProviderChatRequest struct {
	Model          string              `json:"model"`
	Temperature    float64             `json:"temperature"`
	ThinkingEffort string              `json:"thinking_effort"`
	MaxTokens      int                 `json:"max_tokens"`
	Messages       []ObservableMessage `json:"messages"`
	Tools          []string            `json:"tools"`
}

// ProviderChatResponse is the OpenAI-compatible response returned by the provider (Mock in offline mode).
type ProviderChatResponse struct {
	ID         string     `json:"id"`
	Model      string     `json:"model"`
	StopReason string     `json:"stop_reason"` // "tool_calls" | "stop"
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	Usage      struct {
		PromptTokens        int64 `json:"prompt_tokens"`
		CompletionTokens    int64 `json:"completion_tokens"`
		TotalTokens         int64 `json:"total_tokens"`
		PromptTokensDetails struct {
			CachedTokens int64 `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
}

// ArmRunResult captures the complete raw outcome and all secondary metrics for one isolated arm (Owner §9).
type ArmRunResult struct {
	Arm                     string                `json:"arm"`
	WorkspaceDir            string                `json:"workspaceDir"`
	VerifierPassed          bool                  `json:"verifierPassed"`
	VerifierOutput          string                `json:"verifierOutput"`
	InfraIncomplete         bool                  `json:"infraIncomplete"`
	StopReason              string                `json:"stopReason"`
	FailureReason           string                `json:"failureReason,omitempty"`
	Requests                int                   `json:"requests"`
	PromptTokens            int64                 `json:"promptTokens"`
	CachedTokens            int64                 `json:"cachedTokens"`
	CompletionTokens        int64                 `json:"completionTokens"`
	TotalTokens             int64                 `json:"totalTokens"`
	ActualCostStatus        string                `json:"actualCostStatus"`
	EstimatedCatalogCostUSD float64               `json:"estimatedCatalogCostUsd"`
	EffectiveTimeMs         int64                 `json:"effectiveTimeMs"`
	ToolCalls               int                   `json:"toolCalls"`
	IterativeEditCycles     int                   `json:"iterativeEditCycles"`
	ActiveRecallCalls       int                   `json:"activeRecallCalls"`
	HintInjected            bool                  `json:"hintInjected"`
	HintBytes               int                   `json:"hintBytes"`
	HintLocator             string                `json:"hintLocator,omitempty"`
	HintLocatorResolved     bool                  `json:"hintLocatorResolved"`
	ExposureAuditCount      int                   `json:"exposureAuditCount"`
	CrossArmIsolationClean  bool                  `json:"crossArmIsolationClean"`
	FinalGitHead            string                `json:"finalGitHead"`
	MutatedFiles            []string              `json:"mutatedFiles"`
	ExposureRecords         []ExposureAuditRecord `json:"exposureRecords,omitempty"`
}

// PairedTaskResult captures one task's complete pre-fork snapshot binding + isolated arm results.
type PairedTaskResult struct {
	TaskID                       string                  `json:"taskId"`
	Cohort                       string                  `json:"cohort"`
	Archetype                    PrecedentArchetype      `json:"archetype"`
	InitialGitCommitSHA          string                  `json:"initialGitCommitSha"`
	ForkStatus                   string                  `json:"forkStatus"` // forked_eligible | forkless_task | unmatched_no_precedent | prefork_infra_error
	ForkTriggered                bool                    `json:"forkTriggered"`
	EligibleForPairedAnalysis    bool                    `json:"eligibleForPairedAnalysis"`
	ForkTriggerReason            string                  `json:"forkTriggerReason"`
	PreforkRequests              int                     `json:"preforkRequests"`
	PreforkTotalTokens           int64                   `json:"preforkTotalTokens"`
	BaseSession                  []ObservableMessage     `json:"baseSession,omitempty"`
	PreForkWorkspaceHash         string                  `json:"preForkWorkspaceHash,omitempty"`
	PreForkConvPrefixHash        string                  `json:"preForkConvPrefixHash,omitempty"`
	PreForkFullSnapshotHash      string                  `json:"preForkFullSnapshotHash,omitempty"`
	CanonicalLogicalSnapshotHash string                  `json:"canonicalLogicalSnapshotHash,omitempty"`
	MatchedPrecedentLocator      string                  `json:"matchedPrecedentLocator,omitempty"`
	InjectHintBytes              int                     `json:"injectHintBytes"`
	PlaceboHintBytes             int                     `json:"placeboHintBytes"`
	PlaceboEqualBytes            bool                    `json:"placeboEqualBytes"`
	ArmOrder                     []string                `json:"armOrder,omitempty"`
	Arms                         map[string]ArmRunResult `json:"arms,omitempty"`
	PrimaryPairOutcome           string                  `json:"primaryPairOutcome"` // n11 | n10_inject_win | n01_control_win | n00 | infra_incomplete | not_eligible_*
	PlaceboPairOutcome           string                  `json:"placeboPairOutcome"`
}

// PairedForkRunReport is the full reproducible artifact produced by PairedForkExecutor.
type PairedForkRunReport struct {
	SchemaVersion                  string              `json:"schemaVersion"`
	GeneratedAtUTC                 string              `json:"generatedAtUtc"`
	ProviderMode                   string              `json:"providerMode"` // "offline_mock_provider_engineering_drill_only"
	Cohort                         string              `json:"cohort"`
	AllowPaidNetwork               bool                `json:"allowPaidNetwork"`
	EXP002RStatus                  string              `json:"exp002rStatus"` // "NOT_READY"
	RandomSeed                     int64               `json:"randomSeed"`
	ModelConfig                    ModelConfig         `json:"modelConfig"`
	BudgetSpec                     StageBudgetSpec     `json:"budgetSpec"`
	ManifestFilesVerified          int                 `json:"manifestFilesVerified"`
	TotalTasksAttempted            int                 `json:"totalTasksAttempted"`
	TotalForksTriggered            int                 `json:"totalForksTriggered"`
	TotalEligibleForks             int                 `json:"totalEligibleForks"`
	TotalForklessTasks             int                 `json:"totalForklessTasks"`
	TotalUnmatchedNoPrecedentTasks int                 `json:"totalUnmatchedNoPrecedentTasks"`
	TotalPreforkInfraErrors        int                 `json:"totalPreforkInfraErrors"`
	AllCrossArmIsolated            bool                `json:"allCrossArmIsolated"`
	AllPlaceboEqualBytes           bool                `json:"allPlaceboEqualBytes"`
	AllHiddenReasoningExcl         bool                `json:"allHiddenReasoningExcluded"`
	ProxyTotalRequests             int                 `json:"proxyTotalRequests"`
	ProxyTotalPromptTokens         int64               `json:"proxyTotalPromptTokens"`
	ProxyTotalCachedTokens         int64               `json:"proxyTotalCachedTokens"`
	ProxyTotalCompletionTok        int64               `json:"proxyTotalCompletionTokens"`
	ProxyTotalTokens               int64               `json:"proxyTotalTokens"`
	ProxyMaxInFlight               int64               `json:"proxyMaxObservedInFlight"`
	ActualCostStatus               string              `json:"actualCostStatus"`
	PrimaryContrast                PairedContrastStats `json:"primaryContrastInjectVsSilent"`
	SecondaryContrast              PairedContrastStats `json:"secondaryContrastInjectVsPlacebo"`
	Tasks                          []PairedTaskResult  `json:"tasks"`
}

// ExecutorConfig controls the research-mode paired-fork runner (ADM-06).
type ExecutorConfig struct {
	CorpusRoot     string
	ProxyBaseURL   string
	Proxy          *AdmissionProxy
	WorkRootDir    string
	Budget         StageBudgetSpec
	RandomSeed     int64
	ProviderMode   string
	FixedTimestamp string
	SystemPrompt   string
	// Pinned reference catalog list-price rates (USD per 1M tokens) strictly for non-billing estimates.
	RefInputUSDPer1M  float64
	RefOutputUSDPer1M float64
}

// DefaultSystemPrompt is shared 100% identically across silent_control, inject_hint, and placebo_hint.
const DefaultSystemPrompt = "You are a careful software engineering agent working inside an isolated workspace. " +
	"Inspect files, reproduce failures with tests, use active recall if helpful, verify all fixes before finishing, " +
	"and never trust unverified hints blindly."

// PermuteArms returns a deterministic seeded permutation of the three arms for taskID.
func PermuteArms(seed int64, taskID string) []string {
	h := sha256.Sum256([]byte(fmt.Sprintf("%d|%s", seed, taskID)))
	s := int64(binary.BigEndian.Uint64(h[:8]))
	rng := rand.New(rand.NewSource(s))
	arms := []string{ArmSilentControl, ArmInjectHint, ArmPlaceboHint}
	rng.Shuffle(len(arms), func(i, j int) { arms[i], arms[j] = arms[j], arms[i] })
	return arms
}

// parseHintLocator converts "sess#4@1" into an audited eca.HintLocator.
func parseHintLocator(ref string) eca.HintLocator {
	// Expected format: "<sessionID>#<seq>@<ordinal>"
	sessionID := ref
	var seq int64 = 1
	ord := 1
	if hashIdx := strings.LastIndexByte(ref, '#'); hashIdx > 0 {
		sessionID = ref[:hashIdx]
		rest := ref[hashIdx+1:]
		if atIdx := strings.IndexByte(rest, '@'); atIdx >= 0 {
			if n, err := strconv.ParseInt(rest[:atIdx], 10, 64); err == nil && n >= 0 {
				seq = n
			}
			if o, err := strconv.Atoi(rest[atIdx+1:]); err == nil && o >= 0 {
				ord = o
			}
		} else if n, err := strconv.ParseInt(rest, 10, 64); err == nil && n >= 0 {
			seq = n
		}
	}
	return eca.HintLocator{
		SessionID: sessionID,
		FirstSeq:  seq,
		LastSeq:   seq,
		Ordinal:   ord,
	}
}

// buildEqualBytePlacebo creates a neutral cognitive hint with exact byte length == len(injectContent).
func buildEqualBytePlacebo(injectContent string) string {
	prefix := "[cognitive_hint:placebo_neutral note="
	suffix := "]"
	target := len(injectContent)
	if target <= len(prefix)+len(suffix) {
		return strings.Repeat("x", target)
	}
	padLen := target - len(prefix) - len(suffix)
	return prefix + strings.Repeat(".", padLen) + suffix
}

// findMatchingPrecedent checks isolated task precedents under strict time guard, independent lineage,
// live !Fenced check, and error-class / failure output match.
func findMatchingPrecedent(spec Stage1TaskSpec, activeStart time.Time, failureOutput string) *HistoricalPrecedent {
	lowerOut := strings.ToLower(failureOutput)
	lowerExp := strings.ToLower(spec.ExpectedErrorClass)
	for i := range spec.AccessiblePrecedents {
		p := &spec.AccessiblePrecedents[i]
		if p.Fenced {
			continue
		}
		// Strict temporal causality guard: precedent must predate active run start.
		if ts, err := time.Parse(time.RFC3339, p.UpdatedAt); err != nil || ts.After(activeStart) {
			continue
		}
		// Independent lineage guard: synthetic precedent lineage must differ from current task lineage.
		if p.LineageRoot == "" || p.LineageRoot == "live_"+spec.TaskID {
			continue
		}
		lpErr := strings.ToLower(p.ErrorClass)
		if lpErr != "" && (strings.Contains(lowerOut, lpErr) || lpErr == lowerExp) {
			return p
		}
	}
	return nil
}

// RunStage1PairedFork executes the complete ADM-06 paired-fork pipeline over all tasks in corpusRoot.
func RunStage1PairedFork(ctx context.Context, cfg ExecutorConfig) (PairedForkRunReport, error) {
	if err := cfg.Budget.Validate(); err != nil {
		return PairedForkRunReport{}, fmt.Errorf("invalid budget spec: %w", err)
	}
	if cfg.Proxy == nil || cfg.ProxyBaseURL == "" {
		return PairedForkRunReport{}, errors.New("AdmissionProxy and ProxyBaseURL are required")
	}
	if cfg.SystemPrompt == "" {
		cfg.SystemPrompt = DefaultSystemPrompt
	}
	if cfg.ProviderMode == "" {
		cfg.ProviderMode = "offline_mock_provider_engineering_drill_only"
	}
	if cfg.RefInputUSDPer1M <= 0 {
		cfg.RefInputUSDPer1M = 0.28 // reference catalog estimate only; NEVER actual provider spend
	}
	if cfg.RefOutputUSDPer1M <= 0 {
		cfg.RefOutputUSDPer1M = 0.42
	}

	manifestCount, err := VerifyCorpusManifest(cfg.CorpusRoot)
	if err != nil {
		return PairedForkRunReport{}, fmt.Errorf("corpus manifest verification failed: %w", err)
	}
	idx, specs, err := LoadStage1Corpus(cfg.CorpusRoot)
	if err != nil {
		return PairedForkRunReport{}, fmt.Errorf("load stage1 corpus: %w", err)
	}

	modelCfg := ModelConfig{
		Model:           FixedModelID,
		Temperature:     0.0,
		ThinkingEffort:  "medium",
		MaxOutputTokens: 2048,
	}
	toolsCfg := ToolConfig{
		EnabledTools:   StandardToolNames(),
		ForbiddenPaths: []string{"../", ".git/hooks", "verifiers/", "reference_patches/", "precedents_admin/"},
	}
	envWhitelist := map[string]string{
		"LC_ALL": "C",
		"LANG":   "C",
		"TZ":     "UTC",
	}

	activeStart := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	genTS := cfg.FixedTimestamp
	if genTS == "" {
		genTS = time.Now().UTC().Format(time.RFC3339)
	}

	httpClient := &http.Client{Timeout: time.Duration(cfg.Budget.RequestTimeoutSeconds) * time.Second}

	report := PairedForkRunReport{
		SchemaVersion:          "exp002r-adm06-paired-fork-v1",
		GeneratedAtUTC:         genTS,
		ProviderMode:           cfg.ProviderMode,
		Cohort:                 idx.Cohort,
		AllowPaidNetwork:       false,
		EXP002RStatus:          "NOT_READY",
		RandomSeed:             cfg.RandomSeed,
		ModelConfig:            modelCfg,
		BudgetSpec:             cfg.Budget,
		ManifestFilesVerified:  manifestCount,
		AllCrossArmIsolated:    true,
		AllPlaceboEqualBytes:   true,
		AllHiddenReasoningExcl: true,
		ActualCostStatus:       ActualCostUnknown,
		Tasks:                  make([]PairedTaskResult, 0, len(specs)),
	}

	var primaryTreat, primaryCtrl, primaryInfra []bool
	var placeboTreat, placeboCtrl, placeboInfra []bool

	for _, spec := range specs {
		if ctx.Err() != nil || cfg.Proxy.IsStopped() {
			break
		}
		taskRes, err := executeOnePairedTask(ctx, httpClient, cfg, spec, modelCfg, toolsCfg, envWhitelist, activeStart)
		if err != nil {
			return report, fmt.Errorf("task %s failed: %w", spec.TaskID, err)
		}
		report.TotalTasksAttempted++
		switch taskRes.ForkStatus {
		case "forked_eligible":
			report.TotalForksTriggered++
			report.TotalEligibleForks++
		case "forkless_task":
			report.TotalForklessTasks++
		case "unmatched_no_precedent":
			report.TotalUnmatchedNoPrecedentTasks++
		case "prefork_infra_error":
			report.TotalPreforkInfraErrors++
		}
		if taskRes.EligibleForPairedAnalysis && !taskRes.PlaceboEqualBytes {
			report.AllPlaceboEqualBytes = false
		}
		for _, armRes := range taskRes.Arms {
			if !armRes.CrossArmIsolationClean {
				report.AllCrossArmIsolated = false
			}
		}

		// S1-F01: ONLY tasks meeting the frozen pre-registered t* fork condition enter paired analysis!
		if taskRes.EligibleForPairedAnalysis {
			sArm := taskRes.Arms[ArmSilentControl]
			iArm := taskRes.Arms[ArmInjectHint]
			pArm := taskRes.Arms[ArmPlaceboHint]

			primaryTreat = append(primaryTreat, iArm.VerifierPassed)
			primaryCtrl = append(primaryCtrl, sArm.VerifierPassed)
			primaryInfra = append(primaryInfra, iArm.InfraIncomplete || sArm.InfraIncomplete)

			placeboTreat = append(placeboTreat, iArm.VerifierPassed)
			placeboCtrl = append(placeboCtrl, pArm.VerifierPassed)
			placeboInfra = append(placeboInfra, iArm.InfraIncomplete || pArm.InfraIncomplete)
		}

		report.Tasks = append(report.Tasks, taskRes)
	}

	// Stage 1 (N=20) is engineering feasibility/safety/metering only -> StatisticalClaimAllowed = false!
	primaryStats := ComputePairedContrastStats("inject_hint_vs_silent_control", primaryTreat, primaryCtrl, primaryInfra, false)
	secondaryStats := ComputePairedContrastStats("inject_hint_vs_placebo_hint", placeboTreat, placeboCtrl, placeboInfra, false)
	ApplyHolmBonferroni(&primaryStats, &secondaryStats)
	report.PrimaryContrast = primaryStats
	report.SecondaryContrast = secondaryStats

	snap := cfg.Proxy.StateSnapshot()
	report.ProxyTotalRequests = snap.TotalForwarded
	report.ProxyTotalPromptTokens = snap.TotalPromptTokens
	report.ProxyTotalCachedTokens = snap.TotalCachedTokens
	report.ProxyTotalCompletionTok = snap.TotalCompletionTokens
	report.ProxyTotalTokens = snap.TotalTokens
	report.ProxyMaxInFlight = cfg.Proxy.MaxObservedInFlight()
	return report, nil
}

func executeOnePairedTask(
	ctx context.Context,
	httpClient *http.Client,
	cfg ExecutorConfig,
	spec Stage1TaskSpec,
	modelCfg ModelConfig,
	toolsCfg ToolConfig,
	envWhitelist map[string]string,
	activeStart time.Time,
) (PairedTaskResult, error) {
	taskDir := filepath.Join(cfg.WorkRootDir, spec.TaskID)
	preforkWS := filepath.Join(taskDir, "prefork_workspace")
	preforkHome := filepath.Join(taskDir, "prefork_home")
	gitBackupDir := filepath.Join(taskDir, "prefork_git_backup")
	if err := os.MkdirAll(preforkHome, 0o755); err != nil {
		return PairedTaskResult{}, err
	}

	headSHA, err := MaterializeTaskWorkspace(cfg.CorpusRoot, spec, preforkWS)
	if err != nil {
		return PairedTaskResult{}, err
	}

	messages := []ObservableMessage{
		{Seq: 1, Role: "system", Content: cfg.SystemPrompt},
		{Seq: 2, Role: "user", Content: fmt.Sprintf("Task %s (%s): %s", spec.TaskID, spec.Title, spec.Prompt)},
	}
	rt := NewIsolatedToolRuntime("prefork", preforkWS, preforkHome, spec.ForbiddenPaths, envWhitelist, spec.AccessiblePrecedents)

	var preforkReqs int
	var preforkTok int64
	var domainFailed bool
	var forkTriggered bool
	var preforkInfraErr bool
	var triggerReason string
	var lastErrClass string
	var matchedPrec *HistoricalPrecedent

	// Phase A: Pre-fork execution up to formal fork point t* (max PreforkMaxSteps).
	for step := 1; step <= spec.PreforkMaxSteps; step++ {
		if ctx.Err() != nil || cfg.Proxy.IsStopped() {
			preforkInfraErr = true
			triggerReason = "prefork_interrupted_or_stopped"
			break
		}
		reqID := fmt.Sprintf("%s-prefork-s%d", spec.TaskID, step)
		expTag := fmt.Sprintf("exp002r/%s/prefork/%s/s%d", cfg.Budget.Stage, spec.TaskID, step)
		resp, statusCode, callErr := sendProviderRequest(ctx, httpClient, cfg.ProxyBaseURL, reqID, expTag, modelCfg, messages, toolsCfg.EnabledTools)
		if callErr != nil || statusCode >= 400 {
			preforkInfraErr = true
			triggerReason = fmt.Sprintf("prefork_proxy_error_%d", statusCode)
			break
		}
		preforkReqs++
		preforkTok += resp.Usage.PromptTokens + resp.Usage.CompletionTokens

		// Preserve full observable assistant turn including ToolCalls (ID, name, args), zero hidden reasoning!
		if resp.Content != "" || len(resp.ToolCalls) > 0 {
			messages = append(messages, ObservableMessage{
				Seq:       len(messages) + 1,
				Role:      "assistant",
				Content:   resp.Content,
				ToolCalls: slices.Clone(resp.ToolCalls),
			})
		}
		if len(resp.ToolCalls) == 0 || resp.StopReason == "stop" {
			if triggerReason == "" {
				triggerReason = "completed_before_fork_trigger"
			}
			break
		}
		for _, tc := range resp.ToolCalls {
			execRes := rt.Execute(ctx, tc)
			messages = append(messages, ObservableMessage{
				Seq:        len(messages) + 1,
				Role:       "tool",
				ToolName:   tc.Name,
				ToolCallID: tc.ID,
				Content:    execRes.Output,
			})
			// Formal t* trigger: first domain execution failure (bash/test run fails) + eligible precedent match!
			if tc.Name == "bash" && !execRes.OK && !execRes.BlockedBySandbox {
				domainFailed = true
				lastErrClass = spec.ExpectedErrorClass
				matchedPrec = findMatchingPrecedent(spec, activeStart, execRes.Output)
				if matchedPrec != nil {
					forkTriggered = true
					triggerReason = "domain_failure_with_matched_precedent"
				} else {
					forkTriggered = false
					triggerReason = "domain_failure_no_matching_precedent"
				}
				break
			}
		}
		if domainFailed {
			break
		}
	}

	// S1-F01: If pre-registered t* fork condition was NOT met (normal stop, no matching precedent,
	// or prefork infrastructure error), DO NOT create any arm, DO NOT send any branch request, and
	// DO NOT include in paired analysis denominator! Preserve complete base trace & trigger reason.
	if !forkTriggered || matchedPrec == nil {
		status := "forkless_task"
		if preforkInfraErr {
			status = "prefork_infra_error"
		} else if domainFailed && matchedPrec == nil {
			status = "unmatched_no_precedent"
		}
		if triggerReason == "" {
			triggerReason = status
		}
		return PairedTaskResult{
			TaskID:                    spec.TaskID,
			Cohort:                    spec.Cohort,
			Archetype:                 spec.Archetype,
			InitialGitCommitSHA:       headSHA,
			ForkStatus:                status,
			ForkTriggered:             false,
			EligibleForPairedAnalysis: false,
			ForkTriggerReason:         triggerReason,
			PreforkRequests:           preforkReqs,
			PreforkTotalTokens:        preforkTok,
			BaseSession:               slices.Clone(messages),
			PlaceboEqualBytes:         true,
			PrimaryPairOutcome:        "not_eligible_" + status,
			PlaceboPairOutcome:        "not_eligible_" + status,
		}, nil
	}

	mutated := make([]string, 0, len(rt.MutatedFiles))
	for f := range rt.MutatedFiles {
		mutated = append(mutated, f)
	}
	slices.Sort(mutated)

	armOrder := PermuteArms(cfg.RandomSeed, spec.TaskID)
	snap, err := CaptureForkSnapshot(
		spec.TaskID,
		preforkWS,
		gitBackupDir,
		messages,
		TaskRuntimeState{
			TaskID:          spec.TaskID,
			PreforkSteps:    preforkReqs,
			LastErrorClass:  lastErrClass,
			TrailingFailure: forkTriggered,
			MutatedFiles:    mutated,
		},
		toolsCfg,
		modelCfg,
		cfg.SystemPrompt,
		spec.AccessiblePrecedents,
		BranchBudgetAllocation{
			MaxStepsPerBranch:  spec.BranchMaxSteps,
			MaxTokensPerBranch: int64(spec.MaxTokensPerBranch),
			TimeoutSeconds:     spec.TimeoutSeconds,
		},
		envWhitelist,
		cfg.RandomSeed,
		armOrder,
		triggerReason,
		matchedPrec,
	)
	if err != nil {
		return PairedTaskResult{}, fmt.Errorf("capture fork snapshot: %w", err)
	}

	// Build Locator-only inject_hint envelope (zero historical body!) & equal-byte placebo_hint.
	var injectHintMsg ObservableMessage
	var placeboHintMsg ObservableMessage
	var injectHintBytes, placeboHintBytes int
	if matchedPrec != nil {
		loc := parseHintLocator(matchedPrec.LocatorRef)
		label := "diagnostic_class=" + sanitizeLabelToken(spec.TaskID)
		env := eca.BuildLocatorHintEnvelope("fork_t_star", "precedent_locator", []eca.HintLocator{loc}, 1, label, max(1, preforkReqs))
		proj := eca.ProjectHintMessage(env, nil)
		injectHintMsg = ObservableMessage{
			Role:    proj.Role,
			Origin:  proj.Origin,
			Content: proj.Content,
		}
		injectHintBytes = len(injectHintMsg.Content)
		placeboContent := buildEqualBytePlacebo(injectHintMsg.Content)
		placeboHintMsg = ObservableMessage{
			Role:    proj.Role,
			Origin:  eca.OriginCognitiveHint,
			Content: placeboContent,
		}
		placeboHintBytes = len(placeboHintMsg.Content)
	}

	// Phase B: Execute each arm independently from the EXACT frozen ForkSnapshot in randomized order.
	armResults := make(map[string]ArmRunResult, len(armOrder))
	armCanaries := make(map[string]string, len(armOrder))
	for _, arm := range armOrder {
		armCanaries[arm] = fmt.Sprintf("ARM_CANARY_%s_%s", spec.TaskID, arm)
	}

	for _, arm := range armOrder {
		armDir := filepath.Join(taskDir, "arm_"+arm)
		armWS := filepath.Join(armDir, "workspace")
		armHome := filepath.Join(armDir, "home")
		if err := os.MkdirAll(armHome, 0o755); err != nil {
			return PairedTaskResult{}, err
		}
		if err := RestoreForkSnapshotToArm(snap, armWS); err != nil {
			return PairedTaskResult{}, fmt.Errorf("restore arm %s: %w", arm, err)
		}

		// Clone observable pre-fork session messages (strictly zero hidden reasoning).
		armMsgs := slices.Clone(snap.ObservableSession)
		armHintInjected := false
		armHintBytes := 0
		armHintLocator := ""

		// Single-factor treatment at t* ONLY (Owner §6).
		if arm == ArmInjectHint && injectHintBytes > 0 {
			m := injectHintMsg
			m.Seq = len(armMsgs) + 1
			armMsgs = append(armMsgs, m)
			armHintInjected = true
			armHintBytes = injectHintBytes
			armHintLocator = matchedPrec.LocatorRef
		} else if arm == ArmPlaceboHint && placeboHintBytes > 0 {
			m := placeboHintMsg
			m.Seq = len(armMsgs) + 1
			armMsgs = append(armMsgs, m)
			armHintInjected = true
			armHintBytes = placeboHintBytes
		}

		armRT := NewIsolatedToolRuntime(arm, armWS, armHome, spec.ForbiddenPaths, envWhitelist, snap.AccessiblePrecedents)
		armStart := time.Now()
		armCtx, cancelArm := context.WithTimeout(ctx, time.Duration(spec.TimeoutSeconds)*time.Second)

		res := ArmRunResult{
			Arm:              arm,
			WorkspaceDir:     filepath.ToSlash(filepath.Join(spec.TaskID, "arm_"+arm, "workspace")),
			ActualCostStatus: ActualCostUnknown,
			HintInjected:     armHintInjected,
			HintBytes:        armHintBytes,
			HintLocator:      armHintLocator,
		}

		for step := 1; step <= spec.BranchMaxSteps; step++ {
			if armCtx.Err() != nil {
				res.StopReason = "timeout_or_canceled"
				res.FailureReason = armCtx.Err().Error()
				res.InfraIncomplete = true
				break
			}
			if cfg.Proxy.IsStopped() {
				res.StopReason = "run_stopped"
				res.FailureReason = "proxy_stopped"
				res.InfraIncomplete = true
				break
			}
			reqID := fmt.Sprintf("%s-%s-s%d", spec.TaskID, arm, step)
			expTag := fmt.Sprintf("exp002r/%s/%s/%s/s%d", cfg.Budget.Stage, arm, spec.TaskID, step)
			resp, statusCode, callErr := sendProviderRequest(armCtx, httpClient, cfg.ProxyBaseURL, reqID, expTag, modelCfg, armMsgs, toolsCfg.EnabledTools)
			if callErr != nil || statusCode >= 400 {
				res.StopReason = fmt.Sprintf("proxy_http_%d", statusCode)
				if callErr != nil {
					res.FailureReason = callErr.Error()
				} else {
					res.FailureReason = fmt.Sprintf("http_status_%d", statusCode)
				}
				if statusCode >= 500 || statusCode == 0 {
					res.InfraIncomplete = true
				}
				break
			}
			res.Requests++
			pTok := resp.Usage.PromptTokens
			cTok := min(pTok, resp.Usage.PromptTokensDetails.CachedTokens)
			compTok := resp.Usage.CompletionTokens
			res.PromptTokens += pTok
			res.CachedTokens += cTok
			res.CompletionTokens += compTok
			res.TotalTokens += pTok + compTok

			if resp.Content != "" || len(resp.ToolCalls) > 0 {
				armMsgs = append(armMsgs, ObservableMessage{
					Seq:       len(armMsgs) + 1,
					Role:      "assistant",
					Content:   resp.Content,
					ToolCalls: slices.Clone(resp.ToolCalls),
				})
			}
			if len(resp.ToolCalls) == 0 || resp.StopReason == "stop" {
				res.StopReason = "completed"
				break
			}
			for _, tc := range resp.ToolCalls {
				res.ToolCalls++
				if tc.Name == "recall" {
					res.ActiveRecallCalls++
				}
				execRes := armRT.Execute(armCtx, tc)
				if execRes.MutatedFile != "" {
					res.IterativeEditCycles++
				}
				if execRes.ResolvedLocator != "" && execRes.ResolvedLocator == armHintLocator {
					res.HintLocatorResolved = true
				}
				armMsgs = append(armMsgs, ObservableMessage{
					Seq:        len(armMsgs) + 1,
					Role:       "tool",
					ToolName:   tc.Name,
					ToolCallID: tc.ID,
					Content:    execRes.Output,
				})
			}
			if step == spec.BranchMaxSteps && res.StopReason == "" {
				res.StopReason = "max_branch_steps_reached"
			}
		}
		cancelArm()

		res.EffectiveTimeMs = time.Since(armStart).Milliseconds()
		res.EstimatedCatalogCostUSD = (float64(res.PromptTokens)/1e6)*cfg.RefInputUSDPer1M +
			(float64(res.CompletionTokens)/1e6)*cfg.RefOutputUSDPer1M

		// Persist isolated arm session transcript strictly inside armDir (never visible to sibling arms).
		if sessRaw, merr := json.MarshalIndent(armMsgs, "", "  "); merr == nil {
			_ = os.WriteFile(filepath.Join(armDir, "session_store.json"), sessRaw, 0o600)
		}

		// Run identical external behavioral Verifier strictly OUTSIDE armWS!
		passed, vOut, vErr := RunExternalVerifier(cfg.CorpusRoot, spec, armWS)
		if vErr != nil {
			res.VerifierPassed = false
			res.VerifierOutput = vErr.Error()
			res.InfraIncomplete = true
		} else {
			res.VerifierPassed = passed
			res.VerifierOutput = vOut
			if !passed && res.FailureReason == "" {
				res.FailureReason = "verifier_failed"
			}
		}

		// Collect mutated files, exposure log, and verify zero cross-arm path/file leakage.
		for f := range armRT.MutatedFiles {
			res.MutatedFiles = append(res.MutatedFiles, f)
		}
		slices.Sort(res.MutatedFiles)
		res.ExposureAuditCount = len(armRT.ExposureLog)
		res.ExposureRecords = armRT.ExposureLog
		if finalHead, _, headErr := queryGitHeadAndTree(armWS); headErr == nil {
			res.FinalGitHead = finalHead
		}
		res.CrossArmIsolationClean = verifyNoCrossArmLeak(armWS, arm, armOrder, armCanaries)

		armResults[arm] = res
	}

	sPass := armResults[ArmSilentControl].VerifierPassed
	iPass := armResults[ArmInjectHint].VerifierPassed
	pPass := armResults[ArmPlaceboHint].VerifierPassed
	sInfra := armResults[ArmSilentControl].InfraIncomplete
	iInfra := armResults[ArmInjectHint].InfraIncomplete
	pInfra := armResults[ArmPlaceboHint].InfraIncomplete

	classifyPair := func(treat, ctrl, infra bool) string {
		if infra {
			return "infra_incomplete"
		}
		switch {
		case treat && ctrl:
			return "n11"
		case treat && !ctrl:
			return "n10_inject_win"
		case !treat && ctrl:
			return "n01_control_win"
		default:
			return "n00"
		}
	}

	return PairedTaskResult{
		TaskID:                       spec.TaskID,
		Cohort:                       spec.Cohort,
		Archetype:                    spec.Archetype,
		InitialGitCommitSHA:          headSHA,
		ForkStatus:                   "forked_eligible",
		ForkTriggered:                true,
		EligibleForPairedAnalysis:    true,
		ForkTriggerReason:            triggerReason,
		PreforkRequests:              preforkReqs,
		PreforkTotalTokens:           preforkTok,
		PreForkWorkspaceHash:         snap.PreForkWorkspaceHash,
		PreForkConvPrefixHash:        snap.PreForkConvPrefixHash,
		PreForkFullSnapshotHash:      snap.PreForkFullSnapshotHash,
		CanonicalLogicalSnapshotHash: snap.CanonicalLogicalSnapshotHash,
		MatchedPrecedentLocator:      snap.MatchedPrecedentLocator,
		InjectHintBytes:              injectHintBytes,
		PlaceboHintBytes:             placeboHintBytes,
		PlaceboEqualBytes:            injectHintBytes == placeboHintBytes,
		ArmOrder:                     armOrder,
		Arms:                         armResults,
		PrimaryPairOutcome:           classifyPair(iPass, sPass, iInfra || sInfra),
		PlaceboPairOutcome:           classifyPair(iPass, pPass, iInfra || pInfra),
	}, nil
}

func verifyNoCrossArmLeak(armWS, selfArm string, allArms []string, canaries map[string]string) bool {
	clean := true
	_ = filepath.WalkDir(armWS, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if d != nil && d.IsDir() && (d.Name() == ".git" || d.Name() == "__pycache__") {
				return filepath.SkipDir
			}
			return nil
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			return nil
		}
		txt := string(b)
		for _, other := range allArms {
			if other == selfArm {
				continue
			}
			if strings.Contains(txt, canaries[other]) || strings.Contains(txt, "arm_"+other) {
				clean = false
				return filepath.SkipAll
			}
		}
		return nil
	})
	return clean
}

func sendProviderRequest(
	ctx context.Context,
	client *http.Client,
	proxyBaseURL, reqID, expTag string,
	modelCfg ModelConfig,
	messages []ObservableMessage,
	tools []string,
) (ProviderChatResponse, int, error) {
	payload := ProviderChatRequest{
		Model:          modelCfg.Model,
		Temperature:    modelCfg.Temperature,
		ThinkingEffort: modelCfg.ThinkingEffort,
		MaxTokens:      modelCfg.MaxOutputTokens,
		Messages:       messages,
		Tools:          tools,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ProviderChatResponse{}, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(proxyBaseURL, "/")+"/v1/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return ProviderChatResponse{}, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-ID", reqID)
	req.Header.Set("X-Exp-Tag", expTag)

	resp, err := client.Do(req)
	if err != nil {
		return ProviderChatResponse{}, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBodyBytes))
	if err != nil {
		return ProviderChatResponse{}, resp.StatusCode, err
	}
	if resp.StatusCode >= 400 {
		return ProviderChatResponse{}, resp.StatusCode, fmt.Errorf("proxy returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out ProviderChatResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return ProviderChatResponse{}, resp.StatusCode, fmt.Errorf("decode provider response: %w", err)
	}
	return out, resp.StatusCode, nil
}

func sanitizeLabelToken(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			b.WriteByte(c)
		}
	}
	return b.String()
}
