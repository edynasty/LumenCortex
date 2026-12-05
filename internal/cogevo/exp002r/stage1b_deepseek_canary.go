package exp002r

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"
)

// Independent small-scale full-chain synthetic canary entry point for DeepSeek
// Stage 1B (combo/deepseek-v4.1-flash). Uses an isolated 2-task synthetic
// corpus (S1B-CANARY-01 eligible + S1B-CANARY-NC negative control) outside
// stage1-corpus, its own single-use Owner approval directory, and tight canary
// budget ceilings. Canary runs NEVER enter formal Stage 1B analysis and NEVER
// support Cognitive efficacy claims.
const (
	DeepSeekStage1BCanaryCohort           = "deepseek_stage1b_synthetic_canary_only"
	deepseekStage1BCanaryEligibleTaskID   = "S1B-CANARY-01"
	deepseekStage1BCanaryNegativeTaskID   = "S1B-CANARY-NC"
	deepseekStage1BCanaryApprovalSchema   = "exp002r-deepseek-stage1b-canary-approval-v1"
	deepseekStage1BCanaryStateDir         = ".lumen-exp002r-deepseek-stage1b-canary"
	deepseekStage1BCanarySeed             = 20261205
	deepseekStage1BCanaryMaxTokensCeiling = 250_000
	deepseekStage1BCanaryMaxBranchCeiling = 80_000
	deepseekStage1BCanaryMaxCostCeiling   = 1.00
)

var (
	ErrDeepSeekCanaryLocked          = errors.New("DEEPSEEK_STAGE1B_CANARY_LOCKED_OWNER_APPROVAL_REQUIRED")
	ErrDeepSeekCanaryApprovalInvalid = errors.New("DEEPSEEK_STAGE1B_CANARY_APPROVAL_INVALID")
	ErrDeepSeekCanaryPreflightNotMet = errors.New("DEEPSEEK_STAGE1B_CANARY_PREFLIGHT_NOT_PASSED")
	ErrDeepSeekCanaryConsumed        = errors.New("DEEPSEEK_STAGE1B_CANARY_AUTHORIZATION_ALREADY_CLAIMED")
	ErrDeepSeekCanaryChainFailed     = errors.New("DEEPSEEK_STAGE1B_CANARY_FULL_CHAIN_CHECK_FAILED")
)

// DefaultDeepSeekStage1BCanaryBudgetSpec returns the isolated budget contract
// for the 2-task synthetic Stage 1B canary (0 prefork LLM calls because t0 is
// harness-reproduced, 1 eligible task x 3 arms x 6 steps = 18 requests max,
// 1 negative control task with 0 arm requests, 250k tokens max, $1.00 local
// worst-case reserve ceiling, serial concurrency=1).
func DefaultDeepSeekStage1BCanaryBudgetSpec() StageBudgetSpec {
	return StageBudgetSpec{
		Stage:                   "deepseek_stage1b_synthetic_canary",
		ForkCount:               1,
		ForklessAllowance:       1,
		PreforkMaxSteps:         0,
		BranchCount:             3,
		MaxStepsPerBranch:       6,
		RecoveryTaskAllowance:   0,
		MaxRecoveryRetries:      0,
		PreforkMaxRequests:      0,
		BranchMaxRequests:       18,
		RecoveryReserveRequests: 0,
		MaxRequests:             18,
		MaxRequestsPerTask:      18,
		MaxTokens:               deepseekStage1BCanaryMaxTokensCeiling,
		MaxTokensPerBranch:      deepseekStage1BCanaryMaxBranchCeiling,
		MaxCostUSD:              deepseekStage1BCanaryMaxCostCeiling,
		WorstCaseInputUSDPer1M:  0.56,
		WorstCaseOutputUSDPer1M: 0.84,
		MaxConcurrency:          1,
		TrialTimeoutSeconds:     300,
		RequestTimeoutSeconds:   120,
		AllowPaidNetwork:        false,
	}
}

// LoadDeepSeekStage1BCanaryCorpus loads and strictly validates the isolated
// 2-task synthetic Stage 1B canary corpus (1 applicable_precedent + 1
// no_relevant_precedent). It refuses stage1-corpus or any non-canary cohort.
func LoadDeepSeekStage1BCanaryCorpus(canaryRoot string) (Stage1CorpusIndex, []Stage1TaskSpec, error) {
	var idx Stage1CorpusIndex
	raw, err := os.ReadFile(filepath.Join(canaryRoot, "tasks.json"))
	if err != nil {
		return idx, nil, fmt.Errorf("read stage1b canary tasks.json: %w", err)
	}
	if err := json.Unmarshal(raw, &idx); err != nil {
		return idx, nil, fmt.Errorf("parse stage1b canary tasks.json: %w", err)
	}
	wantIDs := []string{deepseekStage1BCanaryEligibleTaskID, deepseekStage1BCanaryNegativeTaskID}
	if idx.Cohort != DeepSeekStage1BCanaryCohort || idx.TotalTasks != len(wantIDs) || len(idx.TaskIDs) != len(wantIDs) ||
		idx.TaskIDs[0] != wantIDs[0] || idx.TaskIDs[1] != wantIDs[1] {
		return idx, nil, fmt.Errorf("expected isolated 2-task Stage 1B canary cohort %q (%v), got cohort=%q total=%d ids=%v",
			DeepSeekStage1BCanaryCohort, wantIDs, idx.Cohort, idx.TotalTasks, idx.TaskIDs)
	}
	if !idx.DisjointFromTB2 || !idx.DisjointFromStage2 || !idx.ZeroPIIAuthorized || idx.AllowPaidNetwork {
		return idx, nil, errors.New("stage1b canary corpus index violates isolation/safety flags")
	}
	specs := make([]Stage1TaskSpec, 0, len(wantIDs))
	for _, taskID := range wantIDs {
		specRaw, err := os.ReadFile(filepath.Join(canaryRoot, "tasks", taskID, "spec.json"))
		if err != nil {
			return idx, nil, fmt.Errorf("read stage1b canary spec %s: %w", taskID, err)
		}
		var sp Stage1TaskSpec
		if err := json.Unmarshal(specRaw, &sp); err != nil {
			return idx, nil, fmt.Errorf("parse stage1b canary spec %s: %w", taskID, err)
		}
		if sp.TaskID != taskID || sp.Cohort != DeepSeekStage1BCanaryCohort || sp.VerifierRelPath == "" || strings.Contains(sp.VerifierRelPath, "..") {
			return idx, nil, fmt.Errorf("invalid stage1b canary task spec: id=%q cohort=%q verifier=%q", sp.TaskID, sp.Cohort, sp.VerifierRelPath)
		}
		specs = append(specs, sp)
	}
	if specs[0].Archetype != ArchetypeApplicable || specs[1].Archetype != ArchetypeNoRelevant {
		return idx, nil, fmt.Errorf("unexpected stage1b canary archetypes: %q, %q", specs[0].Archetype, specs[1].Archetype)
	}
	return idx, specs, nil
}

// Stage1BCanaryChainChecks verifies all 11 required Stage 1B end-to-end
// engineering and methodological links for the DeepSeek synthetic canary.
type Stage1BCanaryChainChecks struct {
	T0BaselineReproduced             bool `json:"t0BaselineReproduced"`
	PreforkPrecedentIsolated         bool `json:"preforkPrecedentIsolated"`
	AllRequestsUsedSSE               bool `json:"allRequestsUsedSse"`
	NormalTextReply                  bool `json:"normalTextReply"`
	ToolCallExecuted                 bool `json:"toolCallExecuted"`
	CompleteObservableTurn           bool `json:"completeObservableTurn"`
	PairedForkAndSnapshotRestore     bool `json:"pairedForkAndSnapshotRestore"`
	ThreeArmsExecutedWithRecall      bool `json:"threeArmsExecutedWithRecall"`
	NegativeControlUnmatchedZeroArms bool `json:"negativeControlUnmatchedZeroArms"`
	VerifierEvaluated                bool `json:"verifierEvaluated"`
	UsageAndLedgerDurable            bool `json:"usageAndLedgerDurable"`
	CacheMetered                     bool `json:"cacheMetered"`
}

func (c Stage1BCanaryChainChecks) failedNames() []string {
	var failed []string
	check := func(ok bool, name string) {
		if !ok {
			failed = append(failed, name)
		}
	}
	check(c.T0BaselineReproduced, "t0_baseline_reproduced")
	check(c.PreforkPrecedentIsolated, "prefork_precedent_isolated")
	check(c.AllRequestsUsedSSE, "all_requests_used_sse")
	check(c.NormalTextReply, "normal_text_reply")
	check(c.ToolCallExecuted, "tool_call_executed")
	check(c.CompleteObservableTurn, "complete_observable_turn")
	check(c.PairedForkAndSnapshotRestore, "paired_fork_and_snapshot_restore")
	check(c.ThreeArmsExecutedWithRecall, "three_arms_executed_with_recall")
	check(c.NegativeControlUnmatchedZeroArms, "negative_control_unmatched_zero_arms")
	check(c.VerifierEvaluated, "verifier_evaluated")
	check(c.UsageAndLedgerDurable, "usage_and_ledger_durable")
	check(c.CacheMetered, "cache_metered")
	return failed
}

// DeepSeekStage1BCanaryReport wraps the full-chain Stage 1B canary result with
// explicit non-efficacy boundaries and the 11-link verification matrix.
type DeepSeekStage1BCanaryReport struct {
	SchemaVersion             string                   `json:"schemaVersion"`
	ForkProtocol              string                   `json:"forkProtocol"`
	CanaryOnlyNotFormalSample bool                     `json:"canaryOnlyNotFormalSample"`
	StatisticalClaimAllowed   bool                     `json:"statisticalClaimAllowed"`
	RouteIdentityStatus       string                   `json:"routeIdentityStatus,omitempty"`
	CanaryVerdict             string                   `json:"canaryVerdict"`
	FullChainChecks           Stage1BCanaryChainChecks `json:"fullChainChecks"`
	FailedChecks              []string                 `json:"failedChecks,omitempty"`
	RunReport                 PairedForkRunReport      `json:"runReport"`
}

func evaluateDeepSeekStage1BCanaryChecks(r PairedForkRunReport, ledgerPath string) (Stage1BCanaryChainChecks, []string) {
	var c Stage1BCanaryChainChecks
	if len(r.Tasks) == 2 && r.ForkProtocol == ForkProtocolStage1BBaselineT0 {
		tElig := r.Tasks[0]
		tNeg := r.Tasks[1]

		c.T0BaselineReproduced = tElig.TaskID == deepseekStage1BCanaryEligibleTaskID &&
			tNeg.TaskID == deepseekStage1BCanaryNegativeTaskID &&
			tElig.ForkPointKind == ForkPointKindHarnessBaselineT0 &&
			tNeg.ForkPointKind == ForkPointKindHarnessBaselineT0 &&
			tElig.PreforkRequests == 0 && tNeg.PreforkRequests == 0 &&
			tElig.BaselineReproduction != nil && tElig.BaselineReproduction.Disposition == ToolDispositionDomainFailure && tElig.BaselineReproduction.ExitCode != 0 &&
			tNeg.BaselineReproduction != nil && tNeg.BaselineReproduction.Disposition == ToolDispositionDomainFailure && tNeg.BaselineReproduction.ExitCode != 0

		c.PreforkPrecedentIsolated = tElig.PreforkPrecedentIsolated && tElig.PreforkExposureAuditCount == 0 &&
			tElig.BaselineReproduction != nil && tElig.BaselineReproduction.PreforkIsolated &&
			tNeg.PreforkPrecedentIsolated && tNeg.PreforkExposureAuditCount == 0 &&
			tNeg.BaselineReproduction != nil && tNeg.BaselineReproduction.PreforkIsolated

		armToolCalls := 0
		anyNormalReply := false
		allThreeArmsRan := len(tElig.Arms) == 3
		allThreeVerified := len(tElig.Arms) == 3
		for _, armName := range []string{ArmSilentControl, ArmInjectHint, ArmPlaceboHint} {
			a, ok := tElig.Arms[armName]
			if !ok || a.Requests < 1 {
				allThreeArmsRan = false
				allThreeVerified = false
				continue
			}
			armToolCalls += a.ToolCalls
			if a.StopReason == "completed" {
				anyNormalReply = true
			}
			if a.OutcomeCategory != OutcomeVerifierPassed && a.OutcomeCategory != OutcomeVerifierFailed {
				allThreeVerified = false
			}
		}

		c.NormalTextReply = anyNormalReply
		c.ToolCallExecuted = armToolCalls > 0
		c.CompleteObservableTurn = len(tElig.BaseSession) >= 2 &&
			validateCompleteObservableHistoryForModel(tElig.BaseSession, StandardToolNames(), r.ModelConfig) == nil &&
			r.HiddenReasoningResponses == 0 &&
			r.TotalPreforkInfraErrors == 0
		c.PairedForkAndSnapshotRestore = r.TotalForksTriggered == 1 &&
			r.TotalEligibleForks == 1 &&
			tElig.ForkStatus == "forked_eligible" &&
			tElig.ForkTriggerReason == "t0_baseline_failure_with_matched_precedent" &&
			tElig.PreForkWorkspaceHash != "" &&
			tElig.PreForkConvPrefixHash != "" &&
			tElig.PreForkFullSnapshotHash != "" &&
			tElig.CanonicalLogicalSnapshotHash != ""
		c.ThreeArmsExecutedWithRecall = allThreeArmsRan && r.AllCrossArmIsolated && r.AllPlaceboEqualBytes
		c.NegativeControlUnmatchedZeroArms = tNeg.ForkStatus == "unmatched_no_precedent" &&
			!tNeg.ForkTriggered &&
			len(tNeg.Arms) == 0 &&
			tNeg.PreforkRequests == 0 &&
			r.TotalUnmatchedNoPrecedentTasks == 1
		c.VerifierEvaluated = allThreeVerified
	}

	ledgerVerified := false
	ledgerAllSSE := false
	if ledgerPath != "" {
		if st, err := readProxyState(ledgerPath); err == nil && !st.Halted &&
			st.PreforkForwarded == 0 &&
			st.TotalForwarded == r.ProxyTotalRequests &&
			st.TotalTokens == r.ProxyTotalTokens {
			replay := newProxyState(ProxyConfig{
				RunID: st.RunID, Stage: st.Stage, MaxRequests: st.MaxRequests,
				PreforkMaxRequests: st.PreforkMaxRequests, BranchMaxRequests: st.BranchMaxRequests,
				MaxRequestsPerTask: st.MaxRequestsPerTask, RecoveryReserveRequests: st.RecoveryReserveRequests,
				MaxStepsPerBranch: st.MaxStepsPerBranch, PreforkMaxSteps: st.PreforkMaxSteps,
				MaxRecoveryRetries: st.MaxRecoveryRetries, MaxConcurrency: st.MaxConcurrency,
				RequestTimeout: st.RequestTimeout, MaxTokens: st.MaxTokens, MaxTokensPerBranch: st.MaxTokensPerBranch,
				WorstCaseInputUSDPer1M: st.WorstCaseInputUSDPer1M, WorstCaseOutputUSDPer1M: st.WorstCaseOutputUSDPer1M,
			}, st.Meter, st.UpstreamID, st.MaxCostPicos)
			replay.AuthorizationRefSHA256 = st.AuthorizationRefSHA256
			ledgerVerified = validLedger(st, replay)
			sseCount := 0
			for _, e := range st.Ledger {
				if e.Status == ledgerCompleted && e.ObservedUsage != nil && e.ObservedUsage.UsedSSE {
					sseCount++
				}
			}
			ledgerAllSSE = r.ProxyTotalRequests > 0 && sseCount == r.ProxyTotalRequests
		}
	}
	c.AllRequestsUsedSSE = ledgerAllSSE && r.ProxyTotalRequests > 0 && r.DeepSeekSSERequests == r.ProxyTotalRequests
	c.UsageAndLedgerDurable = ledgerVerified &&
		r.CompletionErr() == nil &&
		r.ProxyTotalRequests > 0 &&
		r.ProxyTotalTokens > 0 &&
		r.ProxyUnconfirmedRequests == 0 &&
		r.ProxyUncertainLockedTokens == 0 &&
		!r.ProxyHalted

	c.CacheMetered = r.ProxyMessagesInput != nil &&
		r.CacheBreakdown != nil &&
		r.CacheBreakdown.Overall.Requests == r.ProxyTotalRequests &&
		r.CacheBreakdown.Overall.TotalInputTokens == r.ProxyTotalPromptTokens &&
		r.CacheBreakdown.Overall.OutputTokens == r.ProxyTotalCompletionTok &&
		r.ProxyMessagesInput.Uncached >= 0 &&
		r.ProxyMessagesInput.CacheRead >= 0 &&
		r.ProxyMessagesInput.CacheWrite == 0 &&
		r.ProxyMessagesInput.NonCacheReadInput == r.ProxyMessagesInput.Uncached &&
		r.CacheBreakdown.Overall.NonCacheReadInputTokens == r.ProxyMessagesInput.NonCacheReadInput &&
		r.ProxyMessagesInput.Uncached+r.ProxyMessagesInput.CacheRead == r.ProxyTotalPromptTokens &&
		r.ActualCostStatus == "UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING"

	return c, c.failedNames()
}

type deepseekStage1BCanaryApproval struct {
	Schema                   string    `json:"schema"`
	AuthorizationID          string    `json:"authorization_id"`
	RiskAcceptance           string    `json:"risk_acceptance"`
	ExecutableSHA256         string    `json:"executable_sha256"`
	Endpoint                 string    `json:"endpoint"`
	ExpectedResponseModel    string    `json:"expected_response_model"`
	CanaryManifestSHA256     string    `json:"canary_manifest_sha256"`
	PreflightAuthorizationID string    `json:"preflight_authorization_id"`
	IssuedAt                 time.Time `json:"issued_at"`
	ExpiresAt                time.Time `json:"expires_at"`
	MaxTokens                int64     `json:"max_tokens"`
	MaxTokensPerBranch       int64     `json:"max_tokens_per_branch"`
	MaxCostUSD               float64   `json:"max_cost_usd"`
	WorstCaseInputUSDPer1M   float64   `json:"worst_case_input_usd_per_1m"`
	WorstCaseOutputUSDPer1M  float64   `json:"worst_case_output_usd_per_1m"`
}

type deepseekStage1BCanary struct {
	root          string
	preflightRoot string
	now           func() time.Time
	key           func() string
	roots         *x509.CertPool
	record        func(string, []byte) error
}

// DescribeDeepSeekStage1BCanary verifies binary SHA-256, OS Seatbelt sandbox,
// isolated 2-task Stage 1B canary MANIFEST.sha256, and canonical outgoing Core
// provider/openai SSE request JSON without touching any approval, credential,
// or network socket.
func DescribeDeepSeekStage1BCanary(w io.Writer, canaryRoot string) error {
	executable, err := preflightExecutableSHA256()
	if err != nil {
		return err
	}
	sandboxInfo, err := CurrentSandboxInfo()
	if err != nil {
		return err
	}
	verifiedFiles, err := VerifyCorpusManifest(canaryRoot)
	if err != nil {
		return err
	}
	idx, _, err := LoadDeepSeekStage1BCanaryCorpus(canaryRoot)
	if err != nil {
		return err
	}
	manifest, err := os.ReadFile(filepath.Join(canaryRoot, "MANIFEST.sha256"))
	if err != nil {
		return err
	}
	sampleReq, err := stage1DeepSeekSampleRequest()
	if err != nil {
		return err
	}
	b := DefaultDeepSeekStage1BCanaryBudgetSpec()
	return json.NewEncoder(w).Encode(struct {
		Schema                    string          `json:"schema"`
		ForkProtocol              string          `json:"fork_protocol"`
		ForkPointKind             string          `json:"fork_point_kind"`
		Cohort                    string          `json:"cohort"`
		CanaryOnlyNotFormalSample bool            `json:"canary_only_not_formal_sample"`
		StatisticalClaimAllowed   bool            `json:"statistical_claim_allowed"`
		Model                     string          `json:"model"`
		ModelConfig               ModelConfig     `json:"model_config"`
		EchoPolicy                string          `json:"echo_policy"`
		ExecutableSHA256          string          `json:"executable_sha256"`
		CanaryManifestSHA256      string          `json:"canary_manifest_sha256"`
		CanaryFilesVerified       int             `json:"canary_files_verified"`
		SandboxInfo               SandboxInfo     `json:"sandbox_info"`
		SampleRequestSHA256       string          `json:"sample_request_sha256"`
		SampleRequestBytes        int             `json:"sample_request_bytes"`
		SampleRequestJSON         json.RawMessage `json:"sample_request_json"`
		MaxOutputTokens           int             `json:"max_output_tokens"`
		MaxRequests               int             `json:"max_requests"`
		PreforkMaxSteps           int             `json:"prefork_max_steps"`
		MaxStepsPerBranch         int             `json:"max_steps_per_branch"`
		MaxTokensCeiling          int64           `json:"max_tokens_ceiling"`
		MaxTokensPerBranchCeiling int64           `json:"max_tokens_per_branch_ceiling"`
		MaxCostUSDCeiling         float64         `json:"max_cost_usd_ceiling"`
		RequestTimeoutSeconds     int             `json:"request_timeout_seconds"`
	}{
		Schema:                    deepseekStage1BCanaryApprovalSchema,
		ForkProtocol:              ForkProtocolStage1BBaselineT0,
		ForkPointKind:             ForkPointKindHarnessBaselineT0,
		Cohort:                    idx.Cohort,
		CanaryOnlyNotFormalSample: true,
		StatisticalClaimAllowed:   false,
		Model:                     deepseekPreflightModel,
		ModelConfig:               Stage1DeepSeekModelConfig(),
		EchoPolicy:                deepseekStage1EchoPolicy,
		ExecutableSHA256:          executable,
		CanaryManifestSHA256:      sha256Hex(manifest),
		CanaryFilesVerified:       verifiedFiles,
		SandboxInfo:               sandboxInfo,
		SampleRequestSHA256:       sha256Hex(sampleReq),
		SampleRequestBytes:        len(sampleReq),
		SampleRequestJSON:         json.RawMessage(sampleReq),
		MaxOutputTokens:           deepseekStage1MaxOutput,
		MaxRequests:               b.MaxRequests,
		PreforkMaxSteps:           b.PreforkMaxSteps,
		MaxStepsPerBranch:         b.MaxStepsPerBranch,
		MaxTokensCeiling:          deepseekStage1BCanaryMaxTokensCeiling,
		MaxTokensPerBranchCeiling: deepseekStage1BCanaryMaxBranchCeiling,
		MaxCostUSDCeiling:         deepseekStage1BCanaryMaxCostCeiling,
		RequestTimeoutSeconds:     b.RequestTimeoutSeconds,
	})
}

// RunDeepSeekStage1BCanary executes the 2-task synthetic Stage 1B canary once
// under its own single-use Owner approval in ~/.lumen-exp002r-deepseek-stage1b-canary/approval.json.
func RunDeepSeekStage1BCanary(ctx context.Context, canaryRoot string) (string, error) {
	account, err := user.Current()
	if err != nil || !filepath.IsAbs(account.HomeDir) {
		return "", errors.New("CANARY_OS_HOME_UNAVAILABLE")
	}
	c := deepseekStage1BCanary{
		root:          filepath.Join(account.HomeDir, deepseekStage1BCanaryStateDir),
		preflightRoot: filepath.Join(account.HomeDir, deepseekPreflightStateDir),
		now:           time.Now,
		key:           func() string { return os.Getenv(haikuKeyEnv) },
		record:        writeExclusiveRecord,
	}
	return c.run(ctx, canaryRoot)
}

func (c deepseekStage1BCanary) loadApproval() (deepseekStage1BCanaryApproval, []byte, error) {
	var a deepseekStage1BCanaryApproval
	info, err := os.Lstat(c.root)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		return a, nil, ErrDeepSeekCanaryLocked
	}
	path := filepath.Join(c.root, "approval.json")
	info, err = os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || info.Size() > 4096 {
		return a, nil, ErrDeepSeekCanaryLocked
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return a, nil, ErrDeepSeekCanaryLocked
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&a) != nil {
		return a, nil, ErrDeepSeekCanaryApprovalInvalid
	}
	bin, binErr := preflightExecutableSHA256()
	now := c.now()
	if a.Schema != deepseekStage1BCanaryApprovalSchema || a.RiskAcceptance != haikuRiskAcceptance ||
		!preflightAuthIDPattern.MatchString(a.AuthorizationID) || !preflightAuthIDPattern.MatchString(a.PreflightAuthorizationID) ||
		binErr != nil || a.ExecutableSHA256 != bin || !deepseekModelApproved(a.ExpectedResponseModel) ||
		!preflightSHAPattern.MatchString(a.CanaryManifestSHA256) ||
		a.IssuedAt.IsZero() || a.ExpiresAt.IsZero() || now.Before(a.IssuedAt) || !now.Before(a.ExpiresAt) || a.ExpiresAt.Sub(a.IssuedAt) > 24*time.Hour ||
		a.MaxTokens <= 0 || a.MaxTokens > deepseekStage1BCanaryMaxTokensCeiling ||
		a.MaxTokensPerBranch <= 0 || a.MaxTokensPerBranch > a.MaxTokens || a.MaxTokensPerBranch > deepseekStage1BCanaryMaxBranchCeiling ||
		a.MaxCostUSD <= 0 || a.MaxCostUSD > deepseekStage1BCanaryMaxCostCeiling ||
		a.WorstCaseInputUSDPer1M < deepseekCatalogInputUSDPer1M || a.WorstCaseOutputUSDPer1M < deepseekCatalogOutputUSDPer1M {
		return a, nil, ErrDeepSeekCanaryApprovalInvalid
	}
	if _, err := parseStage1DeepSeekEndpoint(a.Endpoint); err != nil {
		return a, nil, ErrDeepSeekCanaryApprovalInvalid
	}
	return a, b, nil
}

func (c deepseekStage1BCanary) budget(a deepseekStage1BCanaryApproval) (StageBudgetSpec, ProxyConfig, error) {
	b := DefaultDeepSeekStage1BCanaryBudgetSpec()
	b.MaxTokens, b.MaxTokensPerBranch = a.MaxTokens, a.MaxTokensPerBranch
	b.MaxCostUSD, b.WorstCaseInputUSDPer1M, b.WorstCaseOutputUSDPer1M = a.MaxCostUSD, a.WorstCaseInputUSDPer1M, a.WorstCaseOutputUSDPer1M
	if err := b.Validate(); err != nil {
		return b, ProxyConfig{}, ErrDeepSeekCanaryApprovalInvalid
	}
	return b, ProxyConfig{
		Open:                    OpenCreate,
		AuthorizationRef:        a.AuthorizationID,
		AllowedModel:            deepseekPreflightModel,
		Stage:                   b.Stage,
		MaxRequests:             b.MaxRequests,
		MaxRequestsPerTask:      b.MaxRequestsPerTask,
		RecoveryReserveRequests: b.RecoveryReserveRequests,
		PreforkMaxRequests:      b.PreforkMaxRequests,
		BranchMaxRequests:       b.BranchMaxRequests,
		PreforkMaxSteps:         b.PreforkMaxSteps,
		MaxStepsPerBranch:       b.MaxStepsPerBranch,
		MaxTokens:               b.MaxTokens,
		MaxTokensPerBranch:      b.MaxTokensPerBranch,
		MaxCostUSD:              b.MaxCostUSD,
		WorstCaseInputUSDPer1M:  b.WorstCaseInputUSDPer1M,
		WorstCaseOutputUSDPer1M: b.WorstCaseOutputUSDPer1M,
		ThinkingReserveTokens:   deepseekExtraReserveMax,
		MaxConcurrency:          1,
		RequestTimeout:          time.Duration(b.RequestTimeoutSeconds) * time.Second,
	}, nil
}

func (c deepseekStage1BCanary) save(dir, name string, v any, key string) error {
	data, err := canonicalRecord(v)
	if err != nil {
		return err
	}
	if key != "" && bytes.Contains(data, []byte(key)) {
		return errors.New("CANARY_RECORD_WOULD_CONTAIN_CREDENTIAL")
	}
	return c.record(filepath.Join(dir, name+".json"), data)
}

func (c deepseekStage1BCanary) run(ctx context.Context, canaryRoot string) (dir string, err error) {
	a, raw, err := c.loadApproval()
	if err != nil {
		return "", err
	}
	b, cfg, err := c.budget(a)
	if err != nil {
		return "", err
	}
	manifestCount, err := VerifyCorpusManifest(canaryRoot)
	if err != nil {
		return "", ErrDeepSeekCanaryApprovalInvalid
	}
	idx, specs, err := LoadDeepSeekStage1BCanaryCorpus(canaryRoot)
	if err != nil {
		return "", ErrDeepSeekCanaryApprovalInvalid
	}
	manifest, err := os.ReadFile(filepath.Join(canaryRoot, "MANIFEST.sha256"))
	if err != nil || sha256Hex(manifest) != a.CanaryManifestSHA256 {
		return "", ErrDeepSeekCanaryApprovalInvalid
	}
	if !(deepseekStage1{preflightRoot: c.preflightRoot}).stage1bPreflightPassed(a.PreflightAuthorizationID, a.Endpoint, a.ExpectedResponseModel, a.ExecutableSHA256) {
		return "", ErrDeepSeekCanaryPreflightNotMet
	}
	if _, err := CurrentSandboxInfo(); err != nil {
		return "", err
	}
	claim := sha256Hex([]byte(a.AuthorizationID))
	dir = filepath.Join(c.root, claim)
	if err := os.Mkdir(dir, 0o700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return "", ErrDeepSeekCanaryConsumed
		}
		return "", errors.New("CANARY_CLAIM_FAILED")
	}
	if syncDir(c.root) != nil || c.save(dir, "claim", struct {
		Approval       deepseekStage1BCanaryApproval `json:"approval"`
		ApprovalSHA256 string                        `json:"approval_sha256"`
		ClaimedAtUTC   time.Time                     `json:"claimed_at_utc"`
	}{a, sha256Hex(raw), c.now().UTC()}, "") != nil {
		return dir, errors.New("CANARY_CLAIM_NOT_DURABLE")
	}
	key := c.key()
	var canaryReport *DeepSeekStage1BCanaryReport
	defer func() {
		t := struct {
			Verdict      string   `json:"verdict"`
			Reason       string   `json:"reason,omitempty"`
			RunStatus    string   `json:"run_status,omitempty"`
			FailedChecks []string `json:"failed_checks,omitempty"`
			Halted       bool     `json:"proxy_halted,omitempty"`
			HaltNote     string   `json:"proxy_halt_reason,omitempty"`
		}{Verdict: CanaryVerdictFullChainPass}
		if err != nil {
			t.Verdict, t.Reason = CanaryVerdictIncompleteFailed, err.Error()
		}
		if canaryReport != nil {
			t.RunStatus = canaryReport.RunReport.RunStatus
			t.FailedChecks = canaryReport.FailedChecks
			t.Halted = canaryReport.RunReport.ProxyHalted
			t.HaltNote = canaryReport.RunReport.ProxyHaltReason
		}
		if c.save(dir, "terminal", t, key) != nil {
			err = errors.New("CANARY_TERMINAL_NOT_DURABLE_INSPECT_LEDGER")
		}
	}()
	if len(key) < 16 || !haikuCredential.MatchString(key) {
		return dir, ErrPreflightCredentialUnavailable
	}
	cfg.RunID = "exp002r-deepseek-stage1b-canary-" + claim[:16]
	cfg.RegistryDir = filepath.Join(dir, "registry")
	ledgerPath := filepath.Join(dir, "ledger", "state.json")
	proxy, err := newStage1DeepSeekLiveProxy(a.Endpoint, key, a.ExpectedResponseModel, c.roots, ledgerPath, cfg)
	if err != nil {
		return dir, err
	}
	work, err := os.MkdirTemp("", "exp002r-deepseek-stage1b-canary-*")
	if err != nil {
		return dir, err
	}
	defer os.RemoveAll(work)
	ctx, cancel := context.WithDeadline(ctx, a.ExpiresAt)
	defer cancel()
	runReport, runErr := runPairedForkTasks(ctx, ExecutorConfig{
		CorpusRoot:   canaryRoot,
		Proxy:        proxy,
		WorkRootDir:  filepath.Join(work, "tasks"),
		Budget:       b,
		RandomSeed:   deepseekStage1BCanarySeed,
		ForkProtocol: ForkProtocolStage1BBaselineT0,
	}, idx, specs, manifestCount)

	checks, failed := evaluateDeepSeekStage1BCanaryChecks(runReport, ledgerPath)
	verdict := CanaryVerdictFullChainPass
	if runErr != nil || len(failed) > 0 {
		verdict = CanaryVerdictIncompleteFailed
	}
	cr := DeepSeekStage1BCanaryReport{
		SchemaVersion:             "exp002r-deepseek-stage1b-canary-report-v1",
		ForkProtocol:              ForkProtocolStage1BBaselineT0,
		CanaryOnlyNotFormalSample: true,
		StatisticalClaimAllowed:   false,
		RouteIdentityStatus:       RouteIdentityUnverified,
		CanaryVerdict:             verdict,
		FullChainChecks:           checks,
		FailedChecks:              failed,
		RunReport:                 runReport,
	}
	canaryReport = &cr
	if saveErr := c.save(dir, "report", cr, key); saveErr != nil {
		return dir, errors.Join(runErr, saveErr)
	}
	if runErr != nil {
		return dir, runErr
	}
	if len(failed) > 0 {
		return dir, fmt.Errorf("%w: %s", ErrDeepSeekCanaryChainFailed, strings.Join(failed, ","))
	}
	return dir, nil
}
