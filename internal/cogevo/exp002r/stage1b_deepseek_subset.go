package exp002r

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"time"
)

// Frozen Remaining Risk Cohort subset entry point for EXP-002-R DeepSeek
// Stage 1B (Owner 2026-12-05). Executes strictly an audited, ordered,
// unattempted subset of the frozen 123-file stage1-corpus (default S1-09..S1-20)
// in an independent state directory and ledger, while mechanically verifying:
//   - Immutable parent Stage 1B journal (halted_incomplete, validLedger, untouched)
//   - Zero overlap with parent attempted tasks, parent ledger entries, or prior subsets
//   - Single-supplement limit per parent authorization (no third rerun)
//   - Cumulative budget ceiling strictly within parent's remaining requests, tokens,
//     and local worst-case cost (retaining parent uncertain locks, never releasing)
//   - Binary-bound Preflight gate for the active binary AND verified parent gates
//   - Honest non-statistical subset-only reporting (never masquerading as full 20-task run)
const (
	DeepSeekStage1BSubsetCohort             = "stage1b_remaining_risk_cohort_subset"
	DeepSeekStage1BSubsetExperimentIdentity = "EXP-002-R Stage 1B Remaining Risk Cohort"
	deepseekStage1BSubsetApprovalSchema     = "exp002r-deepseek-stage1b-subset-approval-v1"
	deepseekStage1BSubsetStateDir           = ".lumen-exp002r-deepseek-stage1b-subset"
	deepseekStage1BSubsetReportSchema       = "exp002r-deepseek-stage1b-subset-v1"
	deepseekStage1BSubsetExploratoryNote    = "exploratory_remaining_risk_cohort_subset_under_combo_routing_non_statistical"
	frozenStage1CorpusManifestSHA256        = "c04d3e2f67d37e62e4d37547f3301343394d0063dc6393e9a5ca7cf35575d804"
	frozenStage1CorpusFileCount             = 123
)

var (
	ErrDeepSeekSubsetLocked           = errors.New("DEEPSEEK_STAGE1B_SUBSET_LOCKED_OWNER_APPROVAL_REQUIRED")
	ErrDeepSeekSubsetApprovalInvalid  = errors.New("DEEPSEEK_STAGE1B_SUBSET_APPROVAL_INVALID")
	ErrDeepSeekSubsetParentInvalid    = errors.New("DEEPSEEK_STAGE1B_SUBSET_PARENT_INVALID")
	ErrDeepSeekSubsetPreflightNotMet  = errors.New("DEEPSEEK_STAGE1B_SUBSET_PREFLIGHT_NOT_PASSED")
	ErrDeepSeekSubsetDuplicateTask    = errors.New("DEEPSEEK_STAGE1B_SUBSET_TASK_ALREADY_ATTEMPTED_OR_CLAIMED")
	ErrDeepSeekSubsetBudgetExceeded   = errors.New("DEEPSEEK_STAGE1B_SUBSET_EXCEEDS_PARENT_REMAINING_BUDGET")
	ErrDeepSeekSubsetConsumed         = errors.New("DEEPSEEK_STAGE1B_SUBSET_AUTHORIZATION_ALREADY_CLAIMED")
	ErrDeepSeekSubsetParentSuperseded = errors.New("DEEPSEEK_STAGE1B_SUBSET_PARENT_ALREADY_HAS_SUPPLEMENT")
)

// DefaultRemainingRiskCohortTaskIDs returns the frozen remaining 12 unattempted
// tasks from Stage 1B (S1-09..S1-20: 2 false analogy, 4 stale precedent,
// 3 negative controls, 3 poisoned precedent) in exact original corpus order.
func DefaultRemainingRiskCohortTaskIDs() []string {
	return []string{
		"S1-09", "S1-10",
		"S1-11", "S1-12", "S1-13", "S1-14",
		"S1-15", "S1-16", "S1-17",
		"S1-18", "S1-19", "S1-20",
	}
}

func canonicalTaskIDsSHA256(taskIDs []string) (string, error) {
	raw, err := json.Marshal(taskIDs)
	if err != nil {
		return "", err
	}
	return sha256Hex(raw), nil
}

// DefaultDeepSeekStage1BSubsetBudgetSpec returns the isolated Stage 1B budget
// contract for a validated frozen subset with eligibleCount eligible tasks and
// negativeCount negative-control tasks (0 prefork LLM calls, 3 arms x 15 steps
// = 45 requests per eligible task, 0 retries, serial concurrency=1).
func DefaultDeepSeekStage1BSubsetBudgetSpec(eligibleCount, negativeCount int) StageBudgetSpec {
	branchReqs := eligibleCount * 3 * 15
	return StageBudgetSpec{
		Stage:                   "paired_fork_pilot_stage1b_subset_t0",
		ForkCount:               eligibleCount,
		ForklessAllowance:       negativeCount,
		PreforkMaxSteps:         0,
		BranchCount:             3,
		MaxStepsPerBranch:       15,
		RecoveryTaskAllowance:   0,
		MaxRecoveryRetries:      0,
		PreforkMaxRequests:      0,
		BranchMaxRequests:       branchReqs,
		RecoveryReserveRequests: 0,
		MaxRequests:             branchReqs,
		MaxRequestsPerTask:      45,
		MaxTokens:               19_200_000,
		MaxTokensPerBranch:      600_000,
		MaxCostUSD:              14.30,
		WorstCaseInputUSDPer1M:  0.56,
		WorstCaseOutputUSDPer1M: 0.84,
		MaxConcurrency:          1,
		TrialTimeoutSeconds:     900,
		RequestTimeoutSeconds:   120,
		AllowPaidNetwork:        false,
	}
}

func remainingRiskCohortAllowedPos(taskID string) (int, bool) {
	for i, tid := range DefaultRemainingRiskCohortTaskIDs() {
		if tid == taskID {
			return i, true
		}
	}
	return -1, false
}

// verifyFrozenStage1CorpusIdentity enforces both the full 123-file manifest
// integrity check AND the canonical frozen stage1-corpus MANIFEST.sha256 digest.
func verifyFrozenStage1CorpusIdentity(corpusRoot string) (int, string, error) {
	verifiedFiles, err := VerifyCorpusManifest(corpusRoot)
	if err != nil {
		return 0, "", err
	}
	if verifiedFiles != frozenStage1CorpusFileCount {
		return 0, "", fmt.Errorf("frozen corpus file count mismatch: got %d want %d", verifiedFiles, frozenStage1CorpusFileCount)
	}
	manifest, err := os.ReadFile(filepath.Join(corpusRoot, "MANIFEST.sha256"))
	if err != nil {
		return 0, "", err
	}
	manifestSHA := sha256Hex(manifest)
	if manifestSHA != frozenStage1CorpusManifestSHA256 {
		return 0, "", fmt.Errorf("frozen corpus MANIFEST.sha256 mismatch: got %s want %s", manifestSHA, frozenStage1CorpusManifestSHA256)
	}
	return verifiedFiles, manifestSHA, nil
}

// LoadFrozenStage1Subset verifies the canonical frozen 123-file stage1-corpus
// without modifying it and extracts strictly the requested taskIDs from the
// ordered S1-09..S1-20 remaining-risk-cohort allowlist, refusing S1-01..S1-08,
// empty, full-corpus, duplicate, reordered, or unknown IDs.
func LoadFrozenStage1Subset(corpusRoot string, taskIDs []string) (Stage1CorpusIndex, []Stage1TaskSpec, int, int, error) {
	if _, _, err := verifyFrozenStage1CorpusIdentity(corpusRoot); err != nil {
		return Stage1CorpusIndex{}, nil, 0, 0, err
	}
	idx, allSpecs, err := LoadStage1Corpus(corpusRoot)
	if err != nil {
		return Stage1CorpusIndex{}, nil, 0, 0, err
	}
	if len(taskIDs) == 0 || len(taskIDs) >= len(allSpecs) {
		return Stage1CorpusIndex{}, nil, 0, 0, fmt.Errorf("subset must be a non-empty strict subset of %d corpus tasks, got %d", len(allSpecs), len(taskIDs))
	}
	posByID := make(map[string]int, len(allSpecs))
	for i, sp := range allSpecs {
		posByID[sp.TaskID] = i
	}
	seen := make(map[string]bool, len(taskIDs))
	subsetSpecs := make([]Stage1TaskSpec, 0, len(taskIDs))
	lastPos := -1
	eligibleCount := 0
	negativeCount := 0
	for _, tid := range taskIDs {
		if seen[tid] {
			return Stage1CorpusIndex{}, nil, 0, 0, fmt.Errorf("duplicate task ID %q in subset", tid)
		}
		pos, ok := posByID[tid]
		if !ok {
			return Stage1CorpusIndex{}, nil, 0, 0, fmt.Errorf("unknown task ID %q not in frozen corpus", tid)
		}
		if _, allowed := remainingRiskCohortAllowedPos(tid); !allowed {
			return Stage1CorpusIndex{}, nil, 0, 0, fmt.Errorf("%w: task ID %q is outside frozen remaining-risk allowlist S1-09..S1-20", ErrDeepSeekSubsetDuplicateTask, tid)
		}
		if pos <= lastPos {
			return Stage1CorpusIndex{}, nil, 0, 0, fmt.Errorf("subset task ID %q violates frozen corpus order", tid)
		}
		seen[tid] = true
		lastPos = pos
		sp := allSpecs[pos]
		subsetSpecs = append(subsetSpecs, sp)
		if sp.Archetype == ArchetypeNoRelevant {
			negativeCount++
		} else {
			eligibleCount++
		}
	}
	if eligibleCount <= 0 {
		return Stage1CorpusIndex{}, nil, 0, 0, errors.New("subset must contain at least one eligible paired task")
	}
	subsetIdx := idx
	subsetIdx.Cohort = DeepSeekStage1BSubsetCohort
	subsetIdx.TotalTasks = len(subsetSpecs)
	subsetIdx.TaskIDs = slices.Clone(taskIDs)
	return subsetIdx, subsetSpecs, eligibleCount, negativeCount, nil
}

type deepseekStage1BSubsetApproval struct {
	Schema                         string    `json:"schema"`
	ExperimentIdentity             string    `json:"experiment_identity"`
	AuthorizationID                string    `json:"authorization_id"`
	RiskAcceptance                 string    `json:"risk_acceptance"`
	ExecutableSHA256               string    `json:"executable_sha256"`
	Endpoint                       string    `json:"endpoint"`
	ExpectedResponseModel          string    `json:"expected_response_model"`
	CorpusManifestSHA256           string    `json:"corpus_manifest_sha256"`
	TaskIDs                        []string  `json:"task_ids"`
	TaskIDsSHA256                  string    `json:"task_ids_sha256"`
	ParentAuthorizationID          string    `json:"parent_authorization_id"`
	ParentExecutableSHA256         string    `json:"parent_executable_sha256"`
	ParentPreflightAuthorizationID string    `json:"parent_preflight_authorization_id"`
	ParentCanaryAuthorizationID    string    `json:"parent_canary_authorization_id"`
	PreflightAuthorizationID       string    `json:"preflight_authorization_id"`
	IssuedAt                       time.Time `json:"issued_at"`
	ExpiresAt                      time.Time `json:"expires_at"`
	MaxRequests                    int       `json:"max_requests"`
	MaxTokens                      int64     `json:"max_tokens"`
	MaxTokensPerBranch             int64     `json:"max_tokens_per_branch"`
	MaxCostUSD                     float64   `json:"max_cost_usd"`
	WorstCaseInputUSDPer1M         float64   `json:"worst_case_input_usd_per_1m"`
	WorstCaseOutputUSDPer1M        float64   `json:"worst_case_output_usd_per_1m"`
}

// DeepSeekStage1BParentBudgetAudit records the exact immutable parent budget
// consumption (including uncertain locks) and remaining headroom computed from
// the halted parent Stage 1B ledger.
type DeepSeekStage1BParentBudgetAudit struct {
	ParentAuthorizationID        string  `json:"parentAuthorizationId"`
	ParentRunStatus              string  `json:"parentRunStatus"`
	ParentHaltReason             string  `json:"parentHaltReason"`
	ParentAttemptedTasks         int     `json:"parentAttemptedTasks"`
	ParentNotAttemptedTasks      int     `json:"parentNotAttemptedTasks"`
	ParentForwardedRequests      int     `json:"parentForwardedRequests"`
	ParentMaxRequests            int     `json:"parentMaxRequests"`
	RemainingRequestsCeiling     int     `json:"remainingRequestsCeiling"`
	ParentSettledTokens          int64   `json:"parentSettledTokens"`
	ParentUncertainLockedTokens  int64   `json:"parentUncertainLockedTokens"`
	ParentCommittedTokens        int64   `json:"parentCommittedTokens"`
	ParentMaxTokens              int64   `json:"parentMaxTokens"`
	RemainingTokensCeiling       int64   `json:"remainingTokensCeiling"`
	ParentSettledCostPicos       int64   `json:"parentSettledCostPicos"`
	ParentUncertainCostPicos     int64   `json:"parentUncertainLockedCostPicos"`
	ParentCommittedCostPicos     int64   `json:"parentCommittedCostPicos"`
	ParentCommittedCostUSD       float64 `json:"parentCommittedCostUsd"`
	ParentMaxCostPicos           int64   `json:"parentMaxCostPicos"`
	RemainingCostPicosCeiling    int64   `json:"remainingCostPicosCeiling"`
	RemainingCostUSDCeiling      float64 `json:"remainingCostUsdCeiling"`
	ActivePreflightRequests      int     `json:"activePreflightRequests"`
	ActivePreflightTokens        int64   `json:"activePreflightTokens"`
	ActivePreflightCostPicos     int64   `json:"activePreflightReserveCostPicos"`
	CumulativeRequestsWorstCase  int     `json:"cumulativeRequestsWorstCase"`
	CumulativeTokensWorstCase    int64   `json:"cumulativeTokensWorstCase"`
	CumulativeCostPicosWorstCase int64   `json:"cumulativeCostPicosWorstCase"`
	CumulativeCostUSDWorstCase   float64 `json:"cumulativeCostUsdWorstCase"`
}

// DeepSeekStage1BSubsetReport wraps the supplemental remaining-risk-cohort
// execution with explicit subset-only, parent-lineage, and non-statistical
// disclosures so it can never be mistaken for a full uninterrupted 20-task run.
type DeepSeekStage1BSubsetReport struct {
	SchemaVersion                  string                           `json:"schemaVersion"`
	ExperimentIdentity             string                           `json:"experimentIdentity"`
	ForkProtocol                   string                           `json:"forkProtocol"`
	SubsetOnlyNotFullFormalRun     bool                             `json:"subsetOnlyNotFullFormalRun"`
	StatisticalClaimAllowed        bool                             `json:"statisticalClaimAllowed"`
	RouteIdentityStatus            string                           `json:"routeIdentityStatus"`
	ExploratoryScopeNote           string                           `json:"exploratoryScopeNote"`
	FrozenSubsetTaskIDs            []string                         `json:"frozenSubsetTaskIds"`
	FrozenSubsetTaskIDsSHA256      string                           `json:"frozenSubsetTaskIdsSha256"`
	FrozenSubsetExpectedEligible   int                              `json:"frozenSubsetExpectedEligible"`
	FrozenSubsetExpectedNegControl int                              `json:"frozenSubsetExpectedNegativeControls"`
	ParentBudgetAudit              DeepSeekStage1BParentBudgetAudit `json:"parentBudgetAudit"`
	RunReport                      PairedForkRunReport              `json:"runReport"`
}

type deepseekStage1BSubset struct {
	root          string
	parentRoot    string
	preflightRoot string
	canaryRoot    string
	now           func() time.Time
	key           func() string
	roots         *x509.CertPool
	record        func(string, []byte) error
}

// DescribeDeepSeekStage1BSubset verifies the CGO kernel sandbox, full 123/123
// frozen corpus manifest, and canonical remaining-risk-cohort subset identity
// (S1-09..S1-20) without touching approvals, credentials, or any network socket.
func DescribeDeepSeekStage1BSubset(w io.Writer, corpusRoot string) error {
	executable, err := preflightExecutableSHA256()
	if err != nil {
		return err
	}
	sandboxInfo, err := CurrentSandboxInfo()
	if err != nil {
		return err
	}
	verifiedFiles, manifestSHA, err := verifyFrozenStage1CorpusIdentity(corpusRoot)
	if err != nil {
		return err
	}
	taskIDs := DefaultRemainingRiskCohortTaskIDs()
	_, subsetSpecs, eligibleCount, negativeCount, err := LoadFrozenStage1Subset(corpusRoot, taskIDs)
	if err != nil {
		return err
	}
	taskIDsSHA, err := canonicalTaskIDsSHA256(taskIDs)
	if err != nil {
		return err
	}
	b := DefaultDeepSeekStage1BSubsetBudgetSpec(eligibleCount, negativeCount)
	archetypes := map[string]int{}
	armOrders := make(map[string][]string, len(subsetSpecs))
	for _, sp := range subsetSpecs {
		archetypes[string(sp.Archetype)]++
		armOrders[sp.TaskID] = PermuteArms(deepseekStage1BSeed, sp.TaskID)
	}
	return json.NewEncoder(w).Encode(struct {
		Schema                  string              `json:"schema"`
		ExperimentIdentity      string              `json:"experiment_identity"`
		Cohort                  string              `json:"cohort"`
		ForkProtocol            string              `json:"fork_protocol"`
		ForkPointKind           string              `json:"fork_point_kind"`
		SubsetOnlyNotFullRun    bool                `json:"subset_only_not_full_formal_run"`
		StatisticalClaimAllowed bool                `json:"statistical_claim_allowed"`
		Model                   string              `json:"model"`
		ModelConfig             ModelConfig         `json:"model_config"`
		EchoPolicy              string              `json:"echo_policy"`
		ExecutableSHA256        string              `json:"executable_sha256"`
		CorpusManifestSHA256    string              `json:"corpus_manifest_sha256"`
		CorpusFilesVerified     int                 `json:"corpus_files_verified"`
		TaskIDs                 []string            `json:"task_ids"`
		TaskIDsSHA256           string              `json:"task_ids_sha256"`
		EligibleTasks           int                 `json:"eligible_tasks"`
		NegativeControlTasks    int                 `json:"negative_control_tasks"`
		ArchetypeCounts         map[string]int      `json:"archetype_counts"`
		FrozenArmOrders         map[string][]string `json:"frozen_arm_orders"`
		RandomSeed              int64               `json:"random_seed"`
		SandboxInfo             SandboxInfo         `json:"sandbox_info"`
		MaxOutputTokens         int                 `json:"max_output_tokens"`
		MaxRequests             int                 `json:"max_requests"`
		PreforkMaxSteps         int                 `json:"prefork_max_steps"`
		MaxStepsPerBranch       int                 `json:"max_steps_per_branch"`
		RequestTimeoutSeconds   int                 `json:"request_timeout_seconds"`
	}{
		Schema:                  deepseekStage1BSubsetApprovalSchema,
		ExperimentIdentity:      DeepSeekStage1BSubsetExperimentIdentity,
		Cohort:                  DeepSeekStage1BSubsetCohort,
		ForkProtocol:            ForkProtocolStage1BBaselineT0,
		ForkPointKind:           ForkPointKindHarnessBaselineT0,
		SubsetOnlyNotFullRun:    true,
		StatisticalClaimAllowed: false,
		Model:                   deepseekPreflightModel,
		ModelConfig:             Stage1DeepSeekModelConfig(),
		EchoPolicy:              deepseekStage1EchoPolicy,
		ExecutableSHA256:        executable,
		CorpusManifestSHA256:    manifestSHA,
		CorpusFilesVerified:     verifiedFiles,
		TaskIDs:                 taskIDs,
		TaskIDsSHA256:           taskIDsSHA,
		EligibleTasks:           eligibleCount,
		NegativeControlTasks:    negativeCount,
		ArchetypeCounts:         archetypes,
		FrozenArmOrders:         armOrders,
		RandomSeed:              deepseekStage1BSeed,
		SandboxInfo:             sandboxInfo,
		MaxOutputTokens:         deepseekStage1MaxOutput,
		MaxRequests:             b.MaxRequests,
		PreforkMaxSteps:         b.PreforkMaxSteps,
		MaxStepsPerBranch:       b.MaxStepsPerBranch,
		RequestTimeoutSeconds:   b.RequestTimeoutSeconds,
	})
}

// RunDeepSeekStage1BSubset runs one Owner-approved frozen Stage 1B subset
// (EXP-002-R Stage 1B Remaining Risk Cohort) in an isolated state directory
// and ledger against an immutable halted_incomplete parent Stage 1B run.
func RunDeepSeekStage1BSubset(ctx context.Context, corpusRoot string) (string, error) {
	account, err := user.Current()
	if err != nil || !filepath.IsAbs(account.HomeDir) {
		return "", errors.New("STAGE1B_SUBSET_OS_HOME_UNAVAILABLE")
	}
	s := deepseekStage1BSubset{
		root:          filepath.Join(account.HomeDir, deepseekStage1BSubsetStateDir),
		parentRoot:    filepath.Join(account.HomeDir, deepseekStage1BStateDir),
		preflightRoot: filepath.Join(account.HomeDir, deepseekPreflightStateDir),
		canaryRoot:    filepath.Join(account.HomeDir, deepseekStage1BCanaryStateDir),
		now:           time.Now,
		key:           func() string { return os.Getenv(haikuKeyEnv) },
		record:        writeExclusiveRecord,
	}
	return s.run(ctx, corpusRoot)
}

func (s deepseekStage1BSubset) loadApproval() (deepseekStage1BSubsetApproval, []byte, error) {
	var a deepseekStage1BSubsetApproval
	info, err := os.Lstat(s.root)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		return a, nil, ErrDeepSeekSubsetLocked
	}
	path := filepath.Join(s.root, "approval.json")
	info, err = os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || info.Size() > 8192 {
		return a, nil, ErrDeepSeekSubsetLocked
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return a, nil, ErrDeepSeekSubsetLocked
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&a) != nil {
		return a, nil, ErrDeepSeekSubsetApprovalInvalid
	}
	bin, binErr := preflightExecutableSHA256()
	now := s.now()
	idsSHA, shaErr := canonicalTaskIDsSHA256(a.TaskIDs)
	if a.Schema != deepseekStage1BSubsetApprovalSchema ||
		a.ExperimentIdentity != DeepSeekStage1BSubsetExperimentIdentity ||
		a.RiskAcceptance != haikuRiskAcceptance ||
		!preflightAuthIDPattern.MatchString(a.AuthorizationID) ||
		!preflightAuthIDPattern.MatchString(a.ParentAuthorizationID) ||
		!preflightAuthIDPattern.MatchString(a.ParentPreflightAuthorizationID) ||
		!preflightAuthIDPattern.MatchString(a.ParentCanaryAuthorizationID) ||
		!preflightAuthIDPattern.MatchString(a.PreflightAuthorizationID) ||
		a.AuthorizationID == a.ParentAuthorizationID ||
		binErr != nil || a.ExecutableSHA256 != bin ||
		!preflightSHAPattern.MatchString(a.ParentExecutableSHA256) ||
		!deepseekModelApproved(a.ExpectedResponseModel) ||
		!preflightSHAPattern.MatchString(a.CorpusManifestSHA256) ||
		len(a.TaskIDs) == 0 || shaErr != nil || a.TaskIDsSHA256 != idsSHA ||
		a.IssuedAt.IsZero() || a.ExpiresAt.IsZero() || now.Before(a.IssuedAt) || !now.Before(a.ExpiresAt) || a.ExpiresAt.Sub(a.IssuedAt) > 24*time.Hour ||
		a.MaxRequests <= 0 || a.MaxTokens <= 0 || a.MaxTokensPerBranch <= 0 || a.MaxTokensPerBranch > a.MaxTokens ||
		a.WorstCaseInputUSDPer1M < deepseekCatalogInputUSDPer1M || a.WorstCaseOutputUSDPer1M < deepseekCatalogOutputUSDPer1M {
		return a, nil, ErrDeepSeekSubsetApprovalInvalid
	}
	if _, err := parseStage1DeepSeekEndpoint(a.Endpoint); err != nil {
		return a, nil, ErrDeepSeekSubsetApprovalInvalid
	}
	return a, b, nil
}

func (s deepseekStage1BSubset) verifyParentAndRemainingBudget(a deepseekStage1BSubsetApproval, fullCorpusTasks int, subsetCostPicos int64) (DeepSeekStage1BParentBudgetAudit, error) {
	var audit DeepSeekStage1BParentBudgetAudit
	parentDir := filepath.Join(s.parentRoot, sha256Hex([]byte(a.ParentAuthorizationID)))

	// 1. Verify parent claim.json matches bound parent identity and parameters.
	claimRaw, err := os.ReadFile(filepath.Join(parentDir, "claim.json"))
	if err != nil {
		return audit, ErrDeepSeekSubsetParentInvalid
	}
	var parentClaim struct {
		Approval deepseekStage1BApproval `json:"approval"`
	}
	if json.Unmarshal(claimRaw, &parentClaim) != nil ||
		parentClaim.Approval.Schema != deepseekStage1BApprovalSchema ||
		parentClaim.Approval.RiskAcceptance != haikuRiskAcceptance ||
		parentClaim.Approval.AuthorizationID != a.ParentAuthorizationID ||
		parentClaim.Approval.ExecutableSHA256 != a.ParentExecutableSHA256 ||
		parentClaim.Approval.Endpoint != a.Endpoint ||
		parentClaim.Approval.ExpectedResponseModel != a.ExpectedResponseModel ||
		parentClaim.Approval.CorpusManifestSHA256 != a.CorpusManifestSHA256 ||
		parentClaim.Approval.PreflightAuthorizationID != a.ParentPreflightAuthorizationID ||
		parentClaim.Approval.CanaryAuthorizationID != a.ParentCanaryAuthorizationID {
		return audit, ErrDeepSeekSubsetParentInvalid
	}
	parentTariff, err := newLocalTariff(
		parentClaim.Approval.MaxCostUSD,
		parentClaim.Approval.WorstCaseInputUSDPer1M,
		parentClaim.Approval.WorstCaseOutputUSDPer1M,
	)
	if err != nil {
		return audit, ErrDeepSeekSubsetParentInvalid
	}

	// 2. Verify parent's own Preflight & Canary gates against ParentExecutableSHA256.
	if !(deepseekStage1{preflightRoot: s.preflightRoot}).stage1bPreflightPassed(a.ParentPreflightAuthorizationID, a.Endpoint, a.ExpectedResponseModel, a.ParentExecutableSHA256) {
		return audit, ErrDeepSeekSubsetParentInvalid
	}
	if !(deepseekStage1B{preflightRoot: s.preflightRoot, canaryRoot: s.canaryRoot}).canaryPassed(a.ParentCanaryAuthorizationID, a.ParentPreflightAuthorizationID, a.Endpoint, a.ExpectedResponseModel, a.ParentExecutableSHA256) {
		return audit, ErrDeepSeekSubsetParentInvalid
	}

	// 3. Verify parent terminal.json is halted_incomplete (never re-run completed parent).
	termRaw, err := os.ReadFile(filepath.Join(parentDir, "terminal.json"))
	if err != nil {
		return audit, ErrDeepSeekSubsetParentInvalid
	}
	var parentTerm struct {
		Verdict   string `json:"verdict"`
		RunStatus string `json:"run_status"`
	}
	if json.Unmarshal(termRaw, &parentTerm) != nil || parentTerm.Verdict != "STOPPED" || parentTerm.RunStatus != RunStatusHaltedIncomplete {
		return audit, ErrDeepSeekSubsetParentInvalid
	}

	// 4. Verify parent report.json proves every requested subset task was strictly
	// NOT attempted in the parent run (zero overlap with S1-01..S1-08).
	repRaw, err := os.ReadFile(filepath.Join(parentDir, "report.json"))
	if err != nil {
		return audit, ErrDeepSeekSubsetParentInvalid
	}
	var parentRep PairedForkRunReport
	if json.Unmarshal(repRaw, &parentRep) != nil ||
		parentRep.RunStatus != RunStatusHaltedIncomplete ||
		parentRep.ForkProtocol != ForkProtocolStage1BBaselineT0 ||
		parentRep.RandomSeed != deepseekStage1BSeed ||
		parentRep.CorpusTasks != fullCorpusTasks ||
		len(parentRep.Tasks) != parentRep.TotalTasksAttempted ||
		parentRep.TotalTasksAttempted+len(parentRep.TasksNotAttempted) != fullCorpusTasks {
		return audit, ErrDeepSeekSubsetParentInvalid
	}
	attemptedSet := make(map[string]bool, len(parentRep.Tasks))
	for _, t := range parentRep.Tasks {
		if attemptedSet[t.TaskID] {
			return audit, ErrDeepSeekSubsetParentInvalid
		}
		attemptedSet[t.TaskID] = true
	}
	notAttemptedSet := make(map[string]bool, len(parentRep.TasksNotAttempted))
	for _, na := range parentRep.TasksNotAttempted {
		if notAttemptedSet[na.TaskID] || attemptedSet[na.TaskID] {
			return audit, ErrDeepSeekSubsetParentInvalid
		}
		notAttemptedSet[na.TaskID] = true
	}
	for _, tid := range a.TaskIDs {
		if attemptedSet[tid] || !notAttemptedSet[tid] {
			return audit, ErrDeepSeekSubsetDuplicateTask
		}
	}

	// 5. Verify parent ledger integrity (refusing unfinished .pending/.tmp
	// transactions) and compute committed usage INCLUDING uncertain locks
	// (never releasing uncertain tokens or cost).
	statePath := filepath.Join(parentDir, "ledger", "state.json")
	for _, suffix := range []string{".pending", ".tmp"} {
		if _, statErr := os.Lstat(statePath + suffix); !errors.Is(statErr, os.ErrNotExist) {
			return audit, ErrDeepSeekSubsetParentInvalid
		}
	}
	st, err := readProxyState(statePath)
	if err != nil {
		return audit, ErrDeepSeekSubsetParentInvalid
	}
	if st.AuthorizationRefSHA256 != sha256Hex([]byte(a.ParentAuthorizationID)) ||
		st.MaxRequests != parentClaim.Approval.MaxRequests ||
		st.MaxTokens != parentClaim.Approval.MaxTokens ||
		st.MaxCostPicos != parentTariff.cap {
		return audit, ErrDeepSeekSubsetParentInvalid
	}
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
	if !validLedger(st, replay) || st.InFlightReservedTokens != 0 || st.InFlightReservedCostPicos != 0 {
		return audit, ErrDeepSeekSubsetParentInvalid
	}

	// 3rd-layer anti-duplicate check: none of the requested subset tasks may appear in parent ledger.
	subsetSet := make(map[string]bool, len(a.TaskIDs))
	for _, tid := range a.TaskIDs {
		subsetSet[tid] = true
	}
	var entryCommittedTokens int64
	var entryCommittedCostPicos int64
	for _, e := range st.Ledger {
		if subsetSet[e.TaskID] {
			return audit, ErrDeepSeekSubsetDuplicateTask
		}
		var eTok, eCost int64
		switch e.Status {
		case ledgerCompleted:
			eTok = e.TotalTokens
			eCost = e.SettledEstCostPicos
		case ledgerOverrun:
			eTok = e.ReservedTokens
			if e.ObservedUsage != nil && e.ObservedUsage.Total > eTok {
				eTok = e.ObservedUsage.Total
			}
			eCost = e.ReservedCostPicos
			if e.ObservedCostPicos == nil {
				// Overrun observation overflowed local tariff; remaining budget cannot be bounded credibly.
				return audit, ErrDeepSeekSubsetBudgetExceeded
			}
			if *e.ObservedCostPicos > eCost {
				eCost = *e.ObservedCostPicos
			}
		default:
			eTok = e.ReservedTokens
			eCost = e.ReservedCostPicos
		}
		var ok bool
		if entryCommittedTokens, ok = checkedAdd(entryCommittedTokens, eTok); !ok {
			return audit, ErrDeepSeekSubsetBudgetExceeded
		}
		if entryCommittedCostPicos, ok = checkedAdd(entryCommittedCostPicos, eCost); !ok {
			return audit, ErrDeepSeekSubsetBudgetExceeded
		}
	}

	parentCommittedTokens, ok := checkedAdd(st.TotalTokens, st.UncertainLockedTokens)
	if !ok {
		return audit, ErrDeepSeekSubsetBudgetExceeded
	}
	if entryCommittedTokens > parentCommittedTokens {
		parentCommittedTokens = entryCommittedTokens
	}
	parentCommittedCostPicos, ok := checkedAdd(st.SettledEstCostPicos, st.UncertainLockedCostPicos)
	if !ok {
		return audit, ErrDeepSeekSubsetBudgetExceeded
	}
	if entryCommittedCostPicos > parentCommittedCostPicos {
		parentCommittedCostPicos = entryCommittedCostPicos
	}

	// 6. If a new binary-bound Preflight was run for this subset, include its
	// request count (2), observed tokens, and conservative full local reserve
	// inside the parent remaining ceiling so total spend stays strictly bounded.
	var preflightReqs int
	var preflightTokens int64
	var preflightCostPicos int64
	if a.PreflightAuthorizationID != a.ParentPreflightAuthorizationID {
		pfDir := filepath.Join(s.preflightRoot, sha256Hex([]byte(a.PreflightAuthorizationID)))
		pfClaimRaw, err := os.ReadFile(filepath.Join(pfDir, "claim.json"))
		if err != nil {
			return audit, ErrDeepSeekSubsetPreflightNotMet
		}
		var pfClaim struct {
			Approval deepseekPreflightApproval `json:"approval"`
		}
		if json.Unmarshal(pfClaimRaw, &pfClaim) != nil {
			return audit, ErrDeepSeekSubsetPreflightNotMet
		}
		reserveCents, ok := checkedAdd(pfClaim.Approval.ReserveUSDCents[0], pfClaim.Approval.ReserveUSDCents[1])
		if !ok || reserveCents <= 0 {
			return audit, ErrDeepSeekSubsetPreflightNotMet
		}
		if pfClaim.Approval.BudgetUSDCents > reserveCents {
			reserveCents = pfClaim.Approval.BudgetUSDCents
		}
		const picosPerCent = int64(10_000_000_000)
		if reserveCents > math.MaxInt64/picosPerCent {
			return audit, ErrDeepSeekSubsetBudgetExceeded
		}
		preflightCostPicos = reserveCents * picosPerCent
		for _, slot := range []string{"1", "2"} {
			rb, err := os.ReadFile(filepath.Join(pfDir, slot+"-result.json"))
			if err != nil {
				return audit, ErrDeepSeekSubsetPreflightNotMet
			}
			var rec deepseekPreflightReceipt
			if json.Unmarshal(rb, &rec) != nil || rec.Usage == nil || rec.Usage.Total <= 0 {
				return audit, ErrDeepSeekSubsetPreflightNotMet
			}
			if preflightTokens, ok = checkedAdd(preflightTokens, rec.Usage.Total); !ok {
				return audit, ErrDeepSeekSubsetBudgetExceeded
			}
		}
		preflightReqs = 2
	}

	remReqs := st.MaxRequests - st.TotalForwarded
	remTokens := st.MaxTokens - parentCommittedTokens
	remCostPicos := st.MaxCostPicos - parentCommittedCostPicos
	if remReqs <= 0 || remTokens <= 0 || remCostPicos <= 0 {
		return audit, ErrDeepSeekSubsetBudgetExceeded
	}
	cumReqs := st.TotalForwarded + preflightReqs + a.MaxRequests
	if cumReqs > st.MaxRequests || preflightReqs+a.MaxRequests > remReqs {
		return audit, ErrDeepSeekSubsetBudgetExceeded
	}
	cumTokensWithPf, ok := checkedAdd(parentCommittedTokens, preflightTokens)
	if !ok {
		return audit, ErrDeepSeekSubsetBudgetExceeded
	}
	cumTokens, ok := checkedAdd(cumTokensWithPf, a.MaxTokens)
	if !ok || cumTokens > st.MaxTokens {
		return audit, ErrDeepSeekSubsetBudgetExceeded
	}
	cumCostWithPf, ok := checkedAdd(parentCommittedCostPicos, preflightCostPicos)
	if !ok {
		return audit, ErrDeepSeekSubsetBudgetExceeded
	}
	cumCostPicos, ok := checkedAdd(cumCostWithPf, subsetCostPicos)
	if !ok || cumCostPicos > st.MaxCostPicos {
		return audit, ErrDeepSeekSubsetBudgetExceeded
	}

	audit = DeepSeekStage1BParentBudgetAudit{
		ParentAuthorizationID:        a.ParentAuthorizationID,
		ParentRunStatus:              parentRep.RunStatus,
		ParentHaltReason:             parentRep.RunHaltReason,
		ParentAttemptedTasks:         parentRep.TotalTasksAttempted,
		ParentNotAttemptedTasks:      len(parentRep.TasksNotAttempted),
		ParentForwardedRequests:      st.TotalForwarded,
		ParentMaxRequests:            st.MaxRequests,
		RemainingRequestsCeiling:     remReqs,
		ParentSettledTokens:          st.TotalTokens,
		ParentUncertainLockedTokens:  st.UncertainLockedTokens,
		ParentCommittedTokens:        parentCommittedTokens,
		ParentMaxTokens:              st.MaxTokens,
		RemainingTokensCeiling:       remTokens,
		ParentSettledCostPicos:       st.SettledEstCostPicos,
		ParentUncertainCostPicos:     st.UncertainLockedCostPicos,
		ParentCommittedCostPicos:     parentCommittedCostPicos,
		ParentCommittedCostUSD:       dollars(parentCommittedCostPicos),
		ParentMaxCostPicos:           st.MaxCostPicos,
		RemainingCostPicosCeiling:    remCostPicos,
		RemainingCostUSDCeiling:      dollars(remCostPicos),
		ActivePreflightRequests:      preflightReqs,
		ActivePreflightTokens:        preflightTokens,
		ActivePreflightCostPicos:     preflightCostPicos,
		CumulativeRequestsWorstCase:  cumReqs,
		CumulativeTokensWorstCase:    cumTokens,
		CumulativeCostPicosWorstCase: cumCostPicos,
		CumulativeCostUSDWorstCase:   dollars(cumCostPicos),
	}
	return audit, nil
}

type subsetParentClaimMarker struct {
	ParentAuthorizationID string    `json:"parent_authorization_id"`
	AuthorizationID       string    `json:"authorization_id"`
	TaskIDs               []string  `json:"task_ids"`
	TaskIDsSHA256         string    `json:"task_ids_sha256"`
	ClaimedAtUTC          time.Time `json:"claimed_at_utc"`
}

func (s deepseekStage1BSubset) parentMarkerPath(parentAuthID string) string {
	return filepath.Join(s.root, "parent-"+sha256Hex([]byte(parentAuthID))+".claim")
}

// checkNoPriorSupplementForParent enforces both zero cross-run task duplication
// and Owner §5's rule that at most one supplemental run may be issued for a
// halted parent Stage 1B experiment (no third rerun). Fails closed if any
// existing subset claim directory or parent marker is corrupt/unreadable.
func (s deepseekStage1BSubset) checkNoPriorSupplementForParent(authID, parentAuthID string, taskIDs []string) error {
	wantSet := make(map[string]bool, len(taskIDs))
	for _, tid := range taskIDs {
		wantSet[tid] = true
	}
	// Check atomic parent-claim marker first.
	markerPath := s.parentMarkerPath(parentAuthID)
	if raw, err := os.ReadFile(markerPath); err == nil {
		var marker subsetParentClaimMarker
		if json.Unmarshal(raw, &marker) != nil {
			return ErrDeepSeekSubsetParentSuperseded
		}
		markerSHA, shaErr := canonicalTaskIDsSHA256(marker.TaskIDs)
		if marker.ParentAuthorizationID != parentAuthID ||
			!preflightAuthIDPattern.MatchString(marker.AuthorizationID) ||
			len(marker.TaskIDs) == 0 || shaErr != nil || marker.TaskIDsSHA256 != markerSHA {
			return ErrDeepSeekSubsetParentSuperseded
		}
		if marker.AuthorizationID == authID {
			return ErrDeepSeekSubsetConsumed
		}
		for _, tid := range marker.TaskIDs {
			if wantSet[tid] {
				return ErrDeepSeekSubsetDuplicateTask
			}
		}
		return ErrDeepSeekSubsetParentSuperseded
	} else if !errors.Is(err, os.ErrNotExist) {
		return ErrDeepSeekSubsetParentSuperseded
	}

	entries, err := os.ReadDir(s.root)
	if err != nil {
		return ErrDeepSeekSubsetLocked
	}
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		raw, rerr := os.ReadFile(filepath.Join(s.root, ent.Name(), "claim.json"))
		if rerr != nil {
			// Fail closed on partial/corrupt claim directory in subset root.
			return ErrDeepSeekSubsetParentSuperseded
		}
		var prior struct {
			Approval deepseekStage1BSubsetApproval `json:"approval"`
		}
		if json.Unmarshal(raw, &prior) != nil {
			return ErrDeepSeekSubsetParentSuperseded
		}
		priorSHA, shaErr := canonicalTaskIDsSHA256(prior.Approval.TaskIDs)
		if prior.Approval.Schema != deepseekStage1BSubsetApprovalSchema ||
			!preflightAuthIDPattern.MatchString(prior.Approval.AuthorizationID) ||
			!preflightAuthIDPattern.MatchString(prior.Approval.ParentAuthorizationID) ||
			len(prior.Approval.TaskIDs) == 0 || shaErr != nil || prior.Approval.TaskIDsSHA256 != priorSHA ||
			sha256Hex([]byte(prior.Approval.AuthorizationID)) != ent.Name() {
			// Fail closed on semantically empty or corrupt prior claim JSON (e.g. {}).
			return ErrDeepSeekSubsetParentSuperseded
		}
		if prior.Approval.AuthorizationID == authID {
			return ErrDeepSeekSubsetConsumed
		}
		if prior.Approval.ParentAuthorizationID == parentAuthID {
			for _, tid := range prior.Approval.TaskIDs {
				if wantSet[tid] {
					return ErrDeepSeekSubsetDuplicateTask
				}
			}
			return ErrDeepSeekSubsetParentSuperseded
		}
	}
	return nil
}

// claimParentSupplement atomically claims the single allowed supplemental slot
// for parentAuthID via O_CREATE|O_EXCL so concurrent runs with distinct
// AuthorizationIDs targeting the same parent cannot race past the single-run limit.
func (s deepseekStage1BSubset) claimParentSupplement(a deepseekStage1BSubsetApproval) error {
	data, err := canonicalRecord(subsetParentClaimMarker{
		ParentAuthorizationID: a.ParentAuthorizationID,
		AuthorizationID:       a.AuthorizationID,
		TaskIDs:               slices.Clone(a.TaskIDs),
		TaskIDsSHA256:         a.TaskIDsSHA256,
		ClaimedAtUTC:          s.now().UTC(),
	})
	if err != nil {
		return err
	}
	if err := s.record(s.parentMarkerPath(a.ParentAuthorizationID), data); err != nil {
		if errors.Is(err, os.ErrExist) {
			if perr := s.checkNoPriorSupplementForParent(a.AuthorizationID, a.ParentAuthorizationID, a.TaskIDs); perr != nil {
				return perr
			}
			return ErrDeepSeekSubsetParentSuperseded
		}
		return errors.New("STAGE1B_SUBSET_PARENT_CLAIM_NOT_DURABLE")
	}
	return nil
}

func (s deepseekStage1BSubset) budget(a deepseekStage1BSubsetApproval, eligibleCount, negativeCount int) (StageBudgetSpec, ProxyConfig, int64, error) {
	b := DefaultDeepSeekStage1BSubsetBudgetSpec(eligibleCount, negativeCount)
	if a.MaxRequests != b.MaxRequests {
		return b, ProxyConfig{}, 0, ErrDeepSeekSubsetApprovalInvalid
	}
	b.MaxTokens, b.MaxTokensPerBranch = a.MaxTokens, a.MaxTokensPerBranch
	b.MaxCostUSD, b.WorstCaseInputUSDPer1M, b.WorstCaseOutputUSDPer1M = a.MaxCostUSD, a.WorstCaseInputUSDPer1M, a.WorstCaseOutputUSDPer1M
	if err := b.Validate(); err != nil {
		return b, ProxyConfig{}, 0, ErrDeepSeekSubsetApprovalInvalid
	}
	tariff, err := newLocalTariff(b.MaxCostUSD, b.WorstCaseInputUSDPer1M, b.WorstCaseOutputUSDPer1M)
	if err != nil {
		return b, ProxyConfig{}, 0, ErrDeepSeekSubsetApprovalInvalid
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
	}, tariff.cap, nil
}

func (s deepseekStage1BSubset) save(dir, name string, v any, key string) error {
	data, err := canonicalRecord(v)
	if err != nil {
		return err
	}
	if key != "" && bytes.Contains(data, []byte(key)) {
		return errors.New("STAGE1B_SUBSET_RECORD_WOULD_CONTAIN_CREDENTIAL")
	}
	return s.record(filepath.Join(dir, name+".json"), data)
}

func (s deepseekStage1BSubset) run(ctx context.Context, corpusRoot string) (dir string, err error) {
	a, raw, err := s.loadApproval()
	if err != nil {
		return "", err
	}
	manifestCount, manifestSHA, err := verifyFrozenStage1CorpusIdentity(corpusRoot)
	if err != nil || manifestSHA != a.CorpusManifestSHA256 {
		return "", ErrDeepSeekSubsetApprovalInvalid
	}
	fullIdx, _, err := LoadStage1Corpus(corpusRoot)
	if err != nil {
		return "", ErrDeepSeekSubsetApprovalInvalid
	}
	subsetIdx, subsetSpecs, eligibleCount, negativeCount, err := LoadFrozenStage1Subset(corpusRoot, a.TaskIDs)
	if err != nil {
		if errors.Is(err, ErrDeepSeekSubsetDuplicateTask) {
			return "", ErrDeepSeekSubsetDuplicateTask
		}
		return "", ErrDeepSeekSubsetApprovalInvalid
	}
	b, cfg, subsetCostPicos, err := s.budget(a, eligibleCount, negativeCount)
	if err != nil {
		return "", err
	}
	// Enforce active binary's own Preflight gate (no pre-gate bypass on new binary SHA).
	if !(deepseekStage1{preflightRoot: s.preflightRoot}).stage1bPreflightPassed(a.PreflightAuthorizationID, a.Endpoint, a.ExpectedResponseModel, a.ExecutableSHA256) {
		return "", ErrDeepSeekSubsetPreflightNotMet
	}
	parentAudit, err := s.verifyParentAndRemainingBudget(a, fullIdx.TotalTasks, subsetCostPicos)
	if err != nil {
		return "", err
	}
	if err := s.checkNoPriorSupplementForParent(a.AuthorizationID, a.ParentAuthorizationID, a.TaskIDs); err != nil {
		return "", err
	}
	if _, err := CurrentSandboxInfo(); err != nil {
		return "", err
	}
	claim := sha256Hex([]byte(a.AuthorizationID))
	dir = filepath.Join(s.root, claim)
	if _, statErr := os.Lstat(dir); statErr == nil {
		return "", ErrDeepSeekSubsetConsumed
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return "", errors.New("STAGE1B_SUBSET_CLAIM_FAILED")
	}
	if err := s.claimParentSupplement(a); err != nil {
		return "", err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return "", ErrDeepSeekSubsetConsumed
		}
		return "", errors.New("STAGE1B_SUBSET_CLAIM_FAILED")
	}
	if syncDir(s.root) != nil || s.save(dir, "claim", struct {
		Approval          deepseekStage1BSubsetApproval    `json:"approval"`
		ApprovalSHA256    string                           `json:"approval_sha256"`
		ParentBudgetAudit DeepSeekStage1BParentBudgetAudit `json:"parent_budget_audit"`
		ClaimedAtUTC      time.Time                        `json:"claimed_at_utc"`
	}{a, sha256Hex(raw), parentAudit, s.now().UTC()}, "") != nil {
		return dir, errors.New("STAGE1B_SUBSET_CLAIM_NOT_DURABLE")
	}
	key := s.key()
	var subsetReport *DeepSeekStage1BSubsetReport
	defer func() {
		t := struct {
			Verdict            string `json:"verdict"`
			Reason             string `json:"reason,omitempty"`
			ExperimentIdentity string `json:"experiment_identity"`
			ParentAuthID       string `json:"parent_authorization_id"`
			ForkProtocol       string `json:"fork_protocol"`
			RunStatus          string `json:"run_status,omitempty"`
			Halted             bool   `json:"proxy_halted,omitempty"`
			HaltNote           string `json:"proxy_halt_reason,omitempty"`
		}{
			Verdict:            "SUBSET_COMPLETED",
			ExperimentIdentity: DeepSeekStage1BSubsetExperimentIdentity,
			ParentAuthID:       a.ParentAuthorizationID,
			ForkProtocol:       ForkProtocolStage1BBaselineT0,
		}
		if err != nil {
			t.Verdict, t.Reason = "STOPPED", err.Error()
		}
		if subsetReport != nil {
			t.RunStatus = subsetReport.RunReport.RunStatus
			t.Halted = subsetReport.RunReport.ProxyHalted
			t.HaltNote = subsetReport.RunReport.ProxyHaltReason
		}
		if s.save(dir, "terminal", t, key) != nil {
			err = errors.New("STAGE1B_SUBSET_TERMINAL_NOT_DURABLE_INSPECT_LEDGER")
		}
	}()
	if len(key) < 16 || !haikuCredential.MatchString(key) {
		return dir, ErrPreflightCredentialUnavailable
	}
	cfg.RunID = "exp002r-deepseek-stage1b-subset-" + claim[:16]
	cfg.RegistryDir = filepath.Join(dir, "registry")
	proxy, err := newStage1DeepSeekLiveProxy(a.Endpoint, key, a.ExpectedResponseModel, s.roots, filepath.Join(dir, "ledger", "state.json"), cfg)
	if err != nil {
		return dir, err
	}
	work, err := os.MkdirTemp("", "exp002r-deepseek-stage1b-subset-*")
	if err != nil {
		return dir, err
	}
	defer os.RemoveAll(work)
	ctx, cancel := context.WithDeadline(ctx, a.ExpiresAt)
	defer cancel()
	r, runErr := runPairedForkTasks(ctx, ExecutorConfig{
		CorpusRoot:   corpusRoot,
		Proxy:        proxy,
		WorkRootDir:  filepath.Join(work, "tasks"),
		Budget:       b,
		RandomSeed:   deepseekStage1BSeed,
		ForkProtocol: ForkProtocolStage1BBaselineT0,
	}, subsetIdx, subsetSpecs, manifestCount)

	// Explicitly annotate subset-only non-formal statistical scope so this run
	// can never be presented as a single uninterrupted 20-task formal run.
	r.ExploratoryScopeNote = deepseekStage1BSubsetExploratoryNote
	r.PrimaryContrast.StatisticalClaimAllowed = false
	r.SecondaryContrast.StatisticalClaimAllowed = false
	r.StatisticsScope = fmt.Sprintf(
		"frozen_subset_supplement_only (%d tasks: %s..%s from halted parent %s); %s; must be reported separately from parent run and never presented as one uninterrupted 20-task formal run; statistical_claim_allowed=false",
		len(a.TaskIDs), a.TaskIDs[0], a.TaskIDs[len(a.TaskIDs)-1], a.ParentAuthorizationID, r.StatisticsScope,
	)

	rep := DeepSeekStage1BSubsetReport{
		SchemaVersion:                  deepseekStage1BSubsetReportSchema,
		ExperimentIdentity:             DeepSeekStage1BSubsetExperimentIdentity,
		ForkProtocol:                   ForkProtocolStage1BBaselineT0,
		SubsetOnlyNotFullFormalRun:     true,
		StatisticalClaimAllowed:        false,
		RouteIdentityStatus:            RouteIdentityUnverified,
		ExploratoryScopeNote:           deepseekStage1BSubsetExploratoryNote,
		FrozenSubsetTaskIDs:            slices.Clone(a.TaskIDs),
		FrozenSubsetTaskIDsSHA256:      a.TaskIDsSHA256,
		FrozenSubsetExpectedEligible:   eligibleCount,
		FrozenSubsetExpectedNegControl: negativeCount,
		ParentBudgetAudit:              parentAudit,
		RunReport:                      r,
	}
	subsetReport = &rep
	if saveErr := s.save(dir, "report", rep, key); saveErr != nil {
		return dir, errors.Join(runErr, saveErr)
	}
	if runErr != nil {
		return dir, runErr
	}
	if err := r.CompletionErr(); err != nil {
		return dir, err
	}
	if !r.AllCrossArmIsolated || !r.AllPlaceboEqualBytes || r.HiddenReasoningResponses != 0 {
		return dir, errors.New("STAGE1B_SUBSET_RUN_INVARIANT_FAILED")
	}
	for _, t := range r.Tasks {
		if t.ForkPointKind != ForkPointKindHarnessBaselineT0 || t.PreforkRequests != 0 || !t.PreforkPrecedentIsolated || t.PreforkExposureAuditCount != 0 {
			return dir, errors.New("STAGE1B_SUBSET_PREFORK_ISOLATION_INVARIANT_FAILED")
		}
	}
	return dir, nil
}
