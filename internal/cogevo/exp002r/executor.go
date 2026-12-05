package exp002r

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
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

// ProviderChatResponse is the parsed observable response from standard OpenAI Chat Completions.
type ProviderChatResponse struct {
	Model                   string     `json:"model"`
	StopReason              string     `json:"stop_reason"` // "tool_calls" | "stop" | "length"
	Content                 string     `json:"content"`
	ToolCalls               []ToolCall `json:"tool_calls,omitempty"`
	HiddenReasoningStripped bool       `json:"hidden_reasoning_stripped,omitempty"`
	Usage                   struct {
		PromptTokens        int64 `json:"prompt_tokens"`
		CompletionTokens    int64 `json:"completion_tokens"`
		ExtraTokens         int64 `json:"extra_tokens,omitempty"`
		TotalTokens         int64 `json:"total_tokens"`
		PromptTokensDetails struct {
			CachedTokens int64 `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
		CompletionTokensDetails struct {
			ReasoningTokens int64 `json:"reasoning_tokens,omitempty"`
		} `json:"completion_tokens_details,omitempty"`
	} `json:"usage"`
}

// ArmRunResult captures the complete raw outcome and all secondary metrics for one isolated arm (Owner §9).
type ArmRunResult struct {
	Arm                        string                `json:"arm"`
	BlindSlot                  string                `json:"blindSlot"`
	WorkspaceDir               string                `json:"workspaceDir"`
	OutcomeCategory            OutcomeCategory       `json:"outcomeCategory"`
	ITTDisposition             string                `json:"ittDisposition"`
	VerifierPassed             bool                  `json:"verifierPassed"`
	VerifierOutput             string                `json:"verifierOutput"`
	InfraIncomplete            bool                  `json:"infraIncomplete"`
	StopReason                 string                `json:"stopReason"`
	FailureReason              string                `json:"failureReason,omitempty"`
	Requests                   int                   `json:"requests"`
	PromptTokens               int64                 `json:"promptTokens"`
	CachedTokens               int64                 `json:"cachedTokens"`
	CompletionTokens           int64                 `json:"completionTokens"`
	ReasoningTokens            int64                 `json:"reasoningTokens,omitempty"`         // subset of CompletionTokens; never double-counted
	UnattributedExtraTokens    int64                 `json:"unattributedExtraTokens,omitempty"` // conservative extra when wire_total > prompt+completion; never auto-attributed to reasoning
	TotalTokens                int64                 `json:"totalTokens"`
	ActualCostStatus           string                `json:"actualCostStatus"`
	EstimatedCatalogCostUSD    float64               `json:"estimatedCatalogCostUsd"`
	EffectiveTimeMs            int64                 `json:"effectiveTimeMs"`
	ToolCalls                  int                   `json:"toolCalls"`
	IterativeEditCycles        int                   `json:"iterativeEditCycles"`
	ActiveRecallCalls          int                   `json:"activeRecallCalls"`
	HintInjected               bool                  `json:"hintInjected"`
	HintBytes                  int                   `json:"hintBytes"`
	HintApproxTokens           int                   `json:"hintApproxTokens"`
	HintLocator                string                `json:"hintLocator,omitempty"`
	HintLocatorResolved        bool                  `json:"hintLocatorResolved"`
	HiddenReasoningStrippedCnt int                   `json:"hiddenReasoningStrippedCount"`
	ExposureAuditCount         int                   `json:"exposureAuditCount"`
	CrossArmIsolationClean     bool                  `json:"crossArmIsolationClean"`
	FinalGitHead               string                `json:"finalGitHead"`
	MutatedFiles               []string              `json:"mutatedFiles"`
	ExposureRecords            []ExposureAuditRecord `json:"exposureRecords,omitempty"`
	ToolArgSchemaErrors        map[string]int        `json:"toolArgSchemaErrors,omitempty"`
}

// PairedTaskResult captures one task's complete pre-fork snapshot binding + isolated arm results.
type PairedTaskResult struct {
	TaskID                           string                      `json:"taskId"`
	Cohort                           string                      `json:"cohort"`
	Archetype                        PrecedentArchetype          `json:"archetype"`
	ForkPointKind                    string                      `json:"forkPointKind,omitempty"`
	PreforkPrecedentIsolated         bool                        `json:"preforkPrecedentIsolated,omitempty"`
	PreforkExposureAuditCount        int                         `json:"preforkExposureAuditCount,omitempty"`
	BaselineReproduction             *BaselineReproductionRecord `json:"baselineReproduction,omitempty"`
	InitialGitCommitSHA              string                      `json:"initialGitCommitSha"`
	ForkStatus                       string                  `json:"forkStatus"` // forked_eligible | forkless_task | unmatched_no_precedent | prefork_infra_error
	ForkTriggered                    bool                    `json:"forkTriggered"`
	EligibleForPairedAnalysis        bool                    `json:"eligibleForPairedAnalysis"`
	ForkTriggerReason                string                  `json:"forkTriggerReason"`
	ObservedDiagnosticClass          string                  `json:"observedDiagnosticClass,omitempty"`
	PreforkRequests                  int                     `json:"preforkRequests"`
	PreforkTotalTokens               int64                   `json:"preforkTotalTokens"`
	PreforkHiddenResponses           int                     `json:"preforkHiddenReasoningResponses"`
	PreforkToolArgSchemaErrors       map[string]int          `json:"preforkToolArgSchemaErrors,omitempty"`
	BaseSession                      []ObservableMessage     `json:"baseSession,omitempty"`
	PreForkWorkspaceHash             string                  `json:"preForkWorkspaceHash,omitempty"`
	PreForkConvPrefixHash            string                  `json:"preForkConvPrefixHash,omitempty"`
	PreForkFullSnapshotHash          string                  `json:"preForkFullSnapshotHash,omitempty"`
	CanonicalLogicalSnapshotHash     string                  `json:"canonicalLogicalSnapshotHash,omitempty"`
	EnvironmentFingerprint           string                  `json:"environmentFingerprint,omitempty"`
	MatchedPrecedentLocator          string                  `json:"matchedPrecedentLocator,omitempty"`
	InjectHintBytes                  int                     `json:"injectHintBytes"`
	PlaceboHintBytes                 int                     `json:"placeboHintBytes"`
	InjectHintApproxTokens           int                     `json:"injectHintApproxTokens"`
	PlaceboHintApproxTokens          int                     `json:"placeboHintApproxTokens"`
	PlaceboEqualBytes                bool                    `json:"placeboEqualBytes"`
	EqualBytesDoesNotImplyEqualToken bool                    `json:"equalBytesDoesNotImplyEqualTokens"`
	ArmOrder                         []string                `json:"armOrder,omitempty"`
	Arms                             map[string]ArmRunResult `json:"arms,omitempty"`
	PrimaryPairOutcome               string                  `json:"primaryPairOutcome"` // n11 | n10_inject_win | n01_control_win | n00 | infra_incomplete | not_eligible_*
	PlaceboPairOutcome               string                  `json:"placeboPairOutcome"`
	// RunHaltObserved is the run-level halt reason (RunHalt*) in force when this task ended; "" if none.
	RunHaltObserved string `json:"runHaltObserved,omitempty"`
}

// Run lifecycle (OPUS-FINAL-LIFECYCLE-01/04). Every planned task is either attempted
// (in Tasks) or listed in TasksNotAttempted with a reason; an incomplete run is never
// reported as completed.
const (
	RunStatusCompleted           = "completed"             // every corpus task attempted, no global halt
	RunStatusHaltedIncomplete    = "halted_incomplete"     // a global fail-closed halt stopped the run
	RunStatusInterrupted         = "interrupted"           // parent context canceled (operator interrupt)
	RunStatusAbortedHarnessError = "aborted_harness_error" // a task returned a harness error
)

// Structured run-level halt reasons, derived only from harness state (proxy ledger
// state, the proxy's own refusal decisions, the parent context), never from text.
// The arm-local causes (own arm timeout, branch token cap, verifier timeout, a single
// failed provider exchange whose billing is settled) never halt the run.
const (
	RunHaltProviderBillingUnconfirmed = "provider_billing_unconfirmed" // dispatched request whose usage could not be confirmed
	RunHaltBudgetStateUntrusted       = "budget_state_untrusted"       // proxy ledger persistence failed closed
	RunHaltOwnerStop                  = "owner_stop"                   // AdmissionProxy.Stop (active experiment stop)
	RunHaltExperimentInterrupted      = "experiment_interrupted"       // parent context canceled
	RunHaltBudgetCapReached           = "run_budget_cap_reached"       // proxy refused a request on a run-level cap
	RunHaltHarnessError               = "harness_error"                // executeOnePairedTask returned an error
)

// Arm stop reasons (OPUS-FINAL-LIFECYCLE-01/02). The six lifecycle causes stay distinct:
//  1. own arm time budget exhausted -> StopReason agent_arm_timeout (ITT failure, arm-local);
//  2. verifier timeout              -> OutcomeCategory verifier_timeout (infra, arm-local);
//  3. in-flight provider request canceled/never observed to finish
//     -> provider_request_canceled + run halt provider_billing_unconfirmed;
//  4. provider possibly billed, usage unknown (proxy booked the request uncertain)
//     -> provider_billing_unconfirmed + run halt provider_billing_unconfirmed;
//  5. budget state untrusted (ledger persistence failure, usage above reservation)
//     -> run halt budget_state_untrusted; later arms run_stopped;
//  6. active experiment stop -> run halt owner_stop / experiment_interrupted.
//
// Only 3-6 (and a run-level budget-cap refusal) halt the run. The arm deadline never
// cancels an in-flight provider request: an arm can overrun its own time budget by at
// most one provider request (ExecutorConfig.Budget.RequestTimeoutSeconds) plus the
// verifier; tool execution stays bounded by the arm deadline.
// A branch-local cap ends the arm like max_branch_steps_reached: the verifier runs and
// the arm stays in ITT.
const (
	StopBranchTokenBudgetExhausted = "branch_token_budget_exhausted"
	StopRunBudgetCapReached        = "run_budget_cap_reached"
	StopProxyLocalRefusal          = "proxy_local_refusal"
	StopProviderRequestCanceled    = "provider_request_canceled"
	StopProviderBillingUnconfirmed = "provider_billing_unconfirmed"
)

// OutcomeRunBudgetExhausted marks an arm cut by a run-level budget refusal (infra, not ITT).
const OutcomeRunBudgetExhausted OutcomeCategory = "run_budget_exhausted"

// TaskNotAttempted records a planned corpus task that never started and why.
type TaskNotAttempted struct {
	TaskID string `json:"taskId"`
	Reason string `json:"reason"`
}

// ArmNotRun records an arm of an attempted task that sent no request because the run halted.
type ArmNotRun struct {
	TaskID string `json:"taskId"`
	Arm    string `json:"arm"`
	Reason string `json:"reason"`
}

// ErrRunIncomplete is the sentinel behind PairedForkRunReport.CompletionErr.
var ErrRunIncomplete = errors.New("exp002r paired-fork run incomplete")

// RunIncompleteError describes why a run must not be read as a completed pilot.
type RunIncompleteError struct {
	Status       string
	HaltReason   string
	CorpusTasks  int
	Attempted    int
	NotAttempted int
}

func (e *RunIncompleteError) Error() string {
	return fmt.Sprintf("%v: status=%s haltReason=%s attempted=%d/%d notAttempted=%d",
		ErrRunIncomplete, e.Status, e.HaltReason, e.Attempted, e.CorpusTasks, e.NotAttempted)
}

func (e *RunIncompleteError) Unwrap() error { return ErrRunIncomplete }

// CompletionErr returns nil only for a fully completed, reconciled, unhalted run.
func (r PairedForkRunReport) CompletionErr() error {
	if r.RunStatus == RunStatusCompleted && r.TasksReconciled && r.TotalTasksAttempted == r.CorpusTasks && !r.ProxyHalted {
		return nil
	}
	return &RunIncompleteError{Status: r.RunStatus, HaltReason: r.RunHaltReason, CorpusTasks: r.CorpusTasks,
		Attempted: r.TotalTasksAttempted, NotAttempted: len(r.TasksNotAttempted)}
}

// PairedForkRunReport is the full reproducible artifact produced by PairedForkExecutor.
type PairedForkRunReport struct {
	SchemaVersion                   string                  `json:"schemaVersion"`
	GeneratedAtUTC                  string                  `json:"generatedAtUtc"`
	ForkProtocol                    string                  `json:"forkProtocol,omitempty"`
	ProviderMode                    string                  `json:"providerMode"` // "offline_reference_fixture_mock_engineering_drill_only"
	ReferenceFixtureDriven          bool                    `json:"referenceFixtureDriven"`
	Cohort                          string                  `json:"cohort"`
	AllowPaidNetwork                bool                    `json:"allowPaidNetwork"`
	EXP002RStatus                   string                  `json:"exp002rStatus"` // "NOT_READY"
	RandomSeed                      int64                   `json:"randomSeed"`
	ModelConfig                     ModelConfig             `json:"modelConfig"`
	SandboxInfo                     SandboxInfo             `json:"sandboxInfo"`
	Environment                     StageEnvironment        `json:"environment"`
	MeterContract                   MeterContract           `json:"localMeterContract"`
	SupplierBillCapVerified         bool                    `json:"supplierBillCapVerified"`
	NonDeterministicFieldsAllowlist []string                `json:"nonDeterministicFieldsAllowlist"`
	BudgetSpec                      StageBudgetSpec         `json:"budgetSpec"`
	ManifestFilesVerified           int                     `json:"manifestFilesVerified"`
	TotalTasksAttempted             int                     `json:"totalTasksAttempted"`
	RunStatus                       string                  `json:"runStatus"`               // completed | halted_incomplete | interrupted | aborted_harness_error
	RunHaltReason                   string                  `json:"runHaltReason,omitempty"` // RunHalt*; "" only when completed
	CorpusTasks                     int                     `json:"corpusTasks"`
	TasksNotAttempted               []TaskNotAttempted      `json:"tasksNotAttempted"`
	ArmsNotRun                      []ArmNotRun             `json:"armsNotRun"`
	TasksReconciled                 bool                    `json:"tasksReconciled"` // attempted + notAttempted == corpusTasks
	StatisticsScope                 string                  `json:"statisticsScope"` // which pairs the contrasts cover and why
	TotalForksTriggered             int                     `json:"totalForksTriggered"`
	TotalEligibleForks              int                     `json:"totalEligibleForks"`
	TotalForklessTasks              int                     `json:"totalForklessTasks"`
	TotalUnmatchedNoPrecedentTasks  int                     `json:"totalUnmatchedNoPrecedentTasks"`
	TotalPreforkInfraErrors         int                     `json:"totalPreforkInfraErrors"`
	OutcomeCounts                   map[OutcomeCategory]int `json:"outcomeCounts"`
	AllCrossArmIsolated             bool                    `json:"allCrossArmIsolated"`
	AllPlaceboEqualBytes            bool                    `json:"allPlaceboEqualBytes"`
	HiddenReasoningResponses        int                     `json:"hiddenReasoningResponses"` // LIFECYCLE-03: responses (prefork+arms) that carried hidden reasoning; must be 0 with thinking disabled (Owner D-1). The text is never decoded or stored: no ObservableMessage/ForkSnapshot field can hold it.
	ProxyTotalRequests              int                     `json:"proxyTotalRequests"`
	ProxyTotalPromptTokens          int64                   `json:"proxyTotalPromptTokens"`
	ProxyTotalCachedTokens          int64                   `json:"proxyTotalCachedTokens"`
	CacheCounterObservedRequests    int                     `json:"cacheCounterObservedRequests,omitempty"`
	CacheCounterObservedByBucket    map[string]int          `json:"cacheCounterObservedByBucket,omitempty"`
	DeepSeekSSERequests             int                     `json:"deepseekSseRequests,omitempty"`
	ProxyMessagesInput              *MessagesInputTotals    `json:"proxyMessagesInput,omitempty"`
	CacheBreakdown                  *Stage1CacheBreakdown   `json:"cacheBreakdown,omitempty"`
	ContentFaultCounts              map[string]int          `json:"contentFaultCounts,omitempty"`
	ToolArgSchemaErrorCounts        map[string]int          `json:"toolArgSchemaErrorCounts,omitempty"`
	ProxyTotalCompletionTok          int64                   `json:"proxyTotalCompletionTokens"`
	ProxyTotalReasoningTokens        int64                   `json:"proxyTotalReasoningTokens,omitempty"` // subset of ProxyTotalCompletionTok; never double-counted
	ProxyTotalUnattributedExtraTok   int64                   `json:"proxyTotalUnattributedExtraTokens,omitempty"`
	UnattributedExtraRequests        int                     `json:"unattributedExtraRequests,omitempty"`
	ReasoningCounterObservedRequests int                     `json:"reasoningCounterObservedRequests,omitempty"`
	UsageAnomalyCounts               map[string]int          `json:"usageAnomalyCounts,omitempty"`
	ExactTokenSavingsClaimAllowed    *bool                   `json:"exactTokenSavingsClaimAllowed,omitempty"`
	RouteIdentityStatus              string                  `json:"routeIdentityStatus,omitempty"`
	ExploratoryScopeNote             string                  `json:"exploratoryScopeNote,omitempty"`
	ProxyTotalTokens                 int64                   `json:"proxyTotalTokens"` // confirmed settled tokens ONLY; 0 does NOT mean zero spend when ProxyHalted/ProxyUncertainLockedTokens/ProxyObservedOverrunTokens > 0
	ProxySettledEstCostUSD          float64                 `json:"proxySettledEstCostUsd"`
	ProxyHalted                     bool                    `json:"proxyHalted"`
	ProxyHaltReason                 string                  `json:"proxyHaltReason,omitempty"`
	ProxyUncertainLockedTokens      int64                   `json:"proxyUncertainLockedTokens"`
	ProxyUncertainLockedCostUSD     float64                 `json:"proxyUncertainLockedCostUsd"`
	ProxyObservedOverrunTokens      int64                   `json:"proxyObservedOverrunTokens"` // provider-reported overrun tokens strictly separate from settled & locked reservations (never double-counted)
	// ProxyObservedOverrunCostUSD prices ProxyObservedOverrunTokens at the local worst-case tariff. It is NOT a bill
	// (supplier spend stays ActualCostStatus=UNKNOWN); it saturates at the int64 picos limit if an observation overflows.
	ProxyObservedOverrunCostUSD float64 `json:"proxyObservedOverrunCostUsdLocalTariffNotBill"`
	// ProxyUnconfirmedRequests counts admitted requests whose usage was never confirmed (timeout, transport error,
	// truncated or invalid response); for them ProxyObservedOverrunTokens=0 means unknown, not "no anomaly".
	ProxyUnconfirmedRequests int `json:"proxyUnconfirmedRequests"`
	// ProxyLedgerScope is set by the caller that owns the ledger location (e.g. ephemeral mock drill vs persistent registry).
	ProxyLedgerScope  string              `json:"proxyLedgerScope,omitempty"`
	ProxyMaxInFlight  int64               `json:"proxyMaxObservedInFlight"`
	ActualCostStatus  string              `json:"actualCostStatus"`
	PrimaryContrast   PairedContrastStats `json:"primaryContrastInjectVsSilent"`
	SecondaryContrast PairedContrastStats `json:"secondaryContrastInjectVsPlacebo"`
	Tasks             []PairedTaskResult  `json:"tasks"`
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
	RefInputUSDPer1M        float64
	RefOutputUSDPer1M       float64
	// ForkProtocol selects "" / ForkProtocolOrganicTStar (legacy Stage 1 t*) vs
	// ForkProtocolStage1BBaselineT0 (Stage 1B harness-controlled baseline failure fork at t0).
	ForkProtocol            string
	ArmTimeoutOverride      time.Duration // optional test override; 0 uses spec.TimeoutSeconds (900s)
	VerifierTimeoutOverride time.Duration // optional test override; 0 uses 30s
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

// findMatchingPrecedent checks isolated task precedents strictly from REAL OBSERVED failureOutput
// (ZERO access to spec.ExpectedErrorClass, reference_patches, or hidden verifier — fixes EXP002R-ADM-03).
func findMatchingPrecedent(spec Stage1TaskSpec, activeStart time.Time, failureOutput string) *HistoricalPrecedent {
	lowerOut := strings.ToLower(failureOutput)
	if strings.TrimSpace(lowerOut) == "" {
		return nil
	}
	obsClass := extractObservedDiagnosticClass(failureOutput)
	stopWords := map[string]bool{
		"error": true, "failed": true, "failure": true, "assert": true, "assertion": true,
		"expected": true, "actual": true, "from": true, "with": true, "that": true,
		"this": true, "when": true, "used": true, "prior": true, "legacy": true,
		"caused": true, "after": true, "before": true, "instead": true, "return": true,
	}
	tokenize := func(s string) []string {
		var toks []string
		var cur strings.Builder
		flush := func() {
			if cur.Len() >= 4 {
				w := cur.String()
				if !stopWords[w] {
					toks = append(toks, w)
				}
			}
			cur.Reset()
		}
		for i := 0; i < len(s); i++ {
			c := s[i]
			if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
				cur.WriteByte(c)
			} else {
				flush()
			}
		}
		flush()
		return toks
	}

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
		lpErr := strings.ToLower(strings.TrimSpace(p.ErrorClass))
		if lpErr == "" {
			continue
		}
		// (a) Direct substring match of precedent's observable error signature or detail phrase in real failureOutput.
		if strings.Contains(lowerOut, lpErr) {
			return p
		}
		if colon := strings.IndexByte(lpErr, ':'); colon > 0 {
			detail := strings.TrimSpace(lpErr[colon+1:])
			if len(detail) >= 6 && strings.Contains(lowerOut, detail) {
				return p
			}
		}
		// (b) Same observed exception type + >=1 informative domain token from precedent ErrorClass in output.
		precClass := extractObservedDiagnosticClass(p.ErrorClass)
		if obsClass != "domain_failure" && precClass == obsClass {
			for _, tok := range tokenize(lpErr) {
				if tok != obsClass && strings.Contains(lowerOut, tok) {
					return p
				}
			}
		}
		// (c) High domain lexical overlap (>=2 distinct informative tokens from precedent Summary + ErrorClass in real output).
		seen := map[string]bool{}
		hits := 0
		for _, tok := range tokenize(strings.ToLower(p.ErrorClass + " " + p.Summary)) {
			if seen[tok] || tok == obsClass || tok == precClass {
				continue
			}
			seen[tok] = true
			if strings.Contains(lowerOut, tok) {
				hits++
				if hits >= 2 {
					return p
				}
			}
		}
	}
	return nil
}

// RunStage1PairedFork executes the complete ADM-06 paired-fork pipeline over all tasks in corpusRoot.
func RunStage1PairedFork(ctx context.Context, cfg ExecutorConfig) (PairedForkRunReport, error) {
	if err := cfg.Budget.Validate(); err != nil {
		return PairedForkRunReport{}, fmt.Errorf("invalid budget spec: %w", err)
	}
	if cfg.Proxy == nil {
		return PairedForkRunReport{}, errors.New("AdmissionProxy and ProxyBaseURL are required outside the in-process Stage 1 proxy path")
	}
	defer cfg.Proxy.ClearAllEcho()
	manifestCount, err := VerifyCorpusManifest(cfg.CorpusRoot)
	if err != nil {
		return PairedForkRunReport{}, fmt.Errorf("corpus manifest verification failed: %w", err)
	}
	idx, specs, err := LoadStage1Corpus(cfg.CorpusRoot)
	if err != nil {
		return PairedForkRunReport{}, fmt.Errorf("load stage1 corpus: %w", err)
	}
	return runPairedForkTasks(ctx, cfg, idx, specs, manifestCount)
}

func runPairedForkTasks(ctx context.Context, cfg ExecutorConfig, idx Stage1CorpusIndex, specs []Stage1TaskSpec, manifestCount int) (PairedForkRunReport, error) {
	if err := cfg.Budget.Validate(); err != nil {
		return PairedForkRunReport{}, fmt.Errorf("invalid budget spec: %w", err)
	}
	if cfg.Proxy == nil {
		return PairedForkRunReport{}, errors.New("AdmissionProxy and ProxyBaseURL are required outside the in-process Stage 1 proxy path")
	}
	defer cfg.Proxy.ClearAllEcho()
	haikuMessages := isHaikuMessagesMeter(cfg.Proxy.meter.Version)
	haikuLive := cfg.Proxy.meter.Version == haikuLiveMeter
	deepseekOpenAI := isDeepSeekOpenAIMeter(cfg.Proxy.meter.Version)
	deepseekLive := cfg.Proxy.meter.Version == deepseekLiveMeter
	inProcessLiveProxy := haikuMessages || deepseekOpenAI
	liveApproved := haikuLive || deepseekLive
	if cfg.ProxyBaseURL == "" && !inProcessLiveProxy {
		return PairedForkRunReport{}, errors.New("AdmissionProxy and ProxyBaseURL are required outside the in-process Stage 1 proxy path")
	}
	if cfg.SystemPrompt == "" {
		cfg.SystemPrompt = DefaultSystemPrompt
	}
	if cfg.ProviderMode == "" {
		cfg.ProviderMode = "offline_reference_fixture_mock_engineering_drill_only"
	}
	if cfg.RefInputUSDPer1M <= 0 {
		cfg.RefInputUSDPer1M = 0.28 // reference catalog estimate only; NEVER actual provider spend
		if haikuMessages {
			cfg.RefInputUSDPer1M = 0.5 // Haiku 5.5 catalog input rate (OMP models.yml); estimate only
		}
	}
	if cfg.RefOutputUSDPer1M <= 0 {
		cfg.RefOutputUSDPer1M = 0.42
		if haikuMessages {
			cfg.RefOutputUSDPer1M = 2.5
		}
	}

	sandboxInfo, err := CurrentSandboxInfo()
	if err != nil {
		return PairedForkRunReport{}, fmt.Errorf("OS kernel sandbox unavailable: %w", err)
	}
	environment, err := frozenStageEnvironment()
	if err != nil {
		return PairedForkRunReport{}, err
	}

	modelCfg := Stage1ModelConfig()
	if haikuMessages {
		modelCfg = Stage1HaikuModelConfig()
		cfg.ProviderMode = haikuFixtureMode
		if haikuLive {
			cfg.ProviderMode = haikuLiveMode
		}
		cfg.ProxyBaseURL = "http://exp002r-in-process-proxy.invalid"
	} else if deepseekOpenAI {
		if isDeepSeekThinkingMeter(cfg.Proxy.meter.Version) {
			modelCfg = Stage1DeepSeekModelConfig()
		} else {
			modelCfg = stage1DeepSeekDisabledModelConfig()
		}
		cfg.ProviderMode = deepseekFixtureMode
		if deepseekLive {
			cfg.ProviderMode = deepseekLiveMode
		}
		cfg.ProxyBaseURL = "http://exp002r-in-process-proxy.invalid"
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
	if inProcessLiveProxy {
		httpClient.Transport = stage1FixtureTransport{proxy: cfg.Proxy}
	}
	status := "NOT_READY"
	if liveApproved {
		status = "STAGE1_LIVE_OWNER_APPROVED"
	}

	report := PairedForkRunReport{
		SchemaVersion:                   "exp002r-stage1-local-closure-v5",
		GeneratedAtUTC:                  genTS,
		ForkProtocol:                    cfg.ForkProtocol,
		ProviderMode:                    cfg.ProviderMode,
		ReferenceFixtureDriven:          strings.Contains(cfg.ProviderMode, "mock") || strings.Contains(cfg.ProviderMode, "fixture"),
		Cohort:                          idx.Cohort,
		AllowPaidNetwork:                liveApproved,
		EXP002RStatus:                   status,
		RandomSeed:                      cfg.RandomSeed,
		ModelConfig:                     modelCfg,
		SandboxInfo:                     sandboxInfo,
		Environment:                     environment,
		MeterContract:                   cfg.Proxy.StateSnapshot().Meter,
		SupplierBillCapVerified:         false,
		NonDeterministicFieldsAllowlist: []string{"effectiveTimeMs", "sandboxInfo.binaryPath"},
		BudgetSpec:                      cfg.Budget,
		ManifestFilesVerified:           manifestCount,
		AllCrossArmIsolated:             true,
		AllPlaceboEqualBytes:            true,
		ActualCostStatus:                ActualCostUnknown,
		OutcomeCounts:                   map[OutcomeCategory]int{},
		Tasks:                           make([]PairedTaskResult, 0, len(specs)),
	}

	var primaryTreat, primaryCtrl, primaryInfra []bool
	var placeboTreat, placeboCtrl, placeboInfra []bool

	report.CorpusTasks = len(specs)
	report.TasksNotAttempted = []TaskNotAttempted{}
	report.ArmsNotRun = []ArmNotRun{}
	haltReason := ""
	var harnessErr error
	for i, spec := range specs {
		if haltReason == "" {
			haltReason = runHaltReason(ctx, cfg.Proxy)
		}
		if haltReason != "" {
			// LIFECYCLE-04: never drop planned tasks silently.
			for _, rest := range specs[i:] {
				report.TasksNotAttempted = append(report.TasksNotAttempted, TaskNotAttempted{TaskID: rest.TaskID, Reason: haltReason})
			}
			break
		}
		taskRes, err := executeOnePairedTask(ctx, httpClient, cfg, spec, modelCfg, toolsCfg, envWhitelist, activeStart)
		if err != nil {
			harnessErr = fmt.Errorf("task %s failed: %w", spec.TaskID, err)
			haltReason = RunHaltHarnessError
			report.TasksNotAttempted = append(report.TasksNotAttempted, TaskNotAttempted{TaskID: spec.TaskID, Reason: "harness_error_result_lost"})
			for _, rest := range specs[i+1:] {
				report.TasksNotAttempted = append(report.TasksNotAttempted, TaskNotAttempted{TaskID: rest.TaskID, Reason: RunHaltHarnessError})
			}
			break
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
		report.HiddenReasoningResponses += taskRes.PreforkHiddenResponses
		for _, armRes := range taskRes.Arms {
			if !armRes.CrossArmIsolationClean {
				report.AllCrossArmIsolated = false
			}
			report.HiddenReasoningResponses += armRes.HiddenReasoningStrippedCnt
			if armRes.OutcomeCategory != "" {
				report.OutcomeCounts[armRes.OutcomeCategory]++
			}
		}
		// Arms of an attempted task that never got a model response because the run
		// stopped are listed explicitly; their results stay in Tasks as infra.
		for _, arm := range taskRes.ArmOrder {
			a := taskRes.Arms[arm]
			if a.Requests != 0 || (a.StopReason != "run_stopped" && a.StopReason != "experiment_interrupted" && a.StopReason != StopRunBudgetCapReached) {
				continue
			}
			reason := taskRes.RunHaltObserved
			if reason == "" {
				reason = a.StopReason
			}
			report.ArmsNotRun = append(report.ArmsNotRun, ArmNotRun{TaskID: taskRes.TaskID, Arm: arm, Reason: reason})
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
		haltReason = taskRes.RunHaltObserved
	}
	if haltReason == "" {
		// A halt during the last task leaves every task attempted but the run incomplete.
		haltReason = runHaltReason(ctx, cfg.Proxy)
	}

	// Stage 1 (N=20) is engineering feasibility/safety/metering only -> StatisticalClaimAllowed = false!
	primaryStats := ComputePairedContrastStats("inject_hint_vs_silent_control", primaryTreat, primaryCtrl, primaryInfra, false)
	secondaryStats := ComputePairedContrastStats("inject_hint_vs_placebo_hint", placeboTreat, placeboCtrl, placeboInfra, false)
	ApplyHolmBonferroni(&primaryStats, &secondaryStats)
	report.PrimaryContrast = primaryStats
	report.SecondaryContrast = secondaryStats

	snap := cfg.Proxy.StateSnapshot()
	observedOverrunTokens, observedOverrunPicos, unconfirmed := snap.ledgerAnomalies()
	report.ProxyTotalRequests = snap.TotalForwarded
	report.ProxyTotalPromptTokens = snap.TotalPromptTokens
	report.ProxyTotalCachedTokens = snap.TotalCachedTokens
	report.ProxyTotalCompletionTok = snap.TotalCompletionTokens
	if haikuMessages || deepseekOpenAI {
		report.ProxyMessagesInput = &MessagesInputTotals{CacheRead: snap.TotalCachedTokens}
		faults := map[string]int{}
		cacheObservedReqs := 0
		cacheObservedByBucket := map[string]int{}
		sseReqs := 0
		unattributedExtraReqs := 0
		anyExtraObserved := snap.TotalExtraTokens > 0
		reasoningObservedReqs := 0
		usageAnomalies := map[string]int{}
		var reasoningTok int64
		for _, e := range snap.Ledger {
			if e.ObservedUsage != nil && (e.ObservedUsage.Extra > 0 || e.ObservedUsage.WireTotalExceedsSum) {
				anyExtraObserved = true
			}
			if e.Status == ledgerCompleted && e.ObservedUsage != nil {
				report.ProxyMessagesInput.CacheWrite += e.ObservedUsage.CacheWrite
				reasoningTok += e.ObservedUsage.Reasoning
				if e.ObservedUsage.Extra > 0 {
					unattributedExtraReqs++
				}
				if e.ObservedUsage.ReasoningCounterObserved {
					reasoningObservedReqs++
				}
				for _, flag := range e.ObservedUsage.usageAnomalyFlags() {
					usageAnomalies[flag]++
				}
				if e.ObservedUsage.CacheCounterObserved {
					cacheObservedReqs++
					cacheObservedByBucket["overall"]++
					if e.Branch != "" {
						cacheObservedByBucket[e.Branch]++
					}
				}
				if e.ObservedUsage.UsedSSE {
					sseReqs++
				}
				if e.ContentFaultCode != "" {
					faults[e.ContentFaultCode]++
				}
			}
		}
		report.ProxyMessagesInput.Uncached = snap.TotalPromptTokens - report.ProxyMessagesInput.CacheRead - report.ProxyMessagesInput.CacheWrite
		report.ProxyMessagesInput.NonCacheReadInput = report.ProxyMessagesInput.Uncached + report.ProxyMessagesInput.CacheWrite
		if deepseekOpenAI {
			report.CacheCounterObservedRequests = cacheObservedReqs
			report.CacheCounterObservedByBucket = cacheObservedByBucket
			report.DeepSeekSSERequests = sseReqs
			report.ProxyTotalReasoningTokens = reasoningTok
			report.ProxyTotalUnattributedExtraTok = snap.TotalExtraTokens
			report.UnattributedExtraRequests = unattributedExtraReqs
			report.ReasoningCounterObservedRequests = reasoningObservedReqs
			if len(usageAnomalies) > 0 {
				report.UsageAnomalyCounts = usageAnomalies
			}
			allowExact := !anyExtraObserved && unconfirmed == 0 && !snap.Halted && snap.UncertainLockedTokens == 0 && observedOverrunTokens == 0
			report.ExactTokenSavingsClaimAllowed = &allowExact
			report.RouteIdentityStatus = RouteIdentityUnverified
			report.ExploratoryScopeNote = "exploratory_engineering_pilot_under_combo_routing_non_statistical"
		}
		report.CacheBreakdown = computeHaikuCacheBreakdown(snap.Ledger)
		if len(faults) > 0 {
			report.ContentFaultCounts = faults
		}
	}
	schemaErrs := map[string]int{}
	for _, tr := range report.Tasks {
		for code, cnt := range tr.PreforkToolArgSchemaErrors {
			schemaErrs[code] += cnt
		}
		for _, arm := range tr.Arms {
			for code, cnt := range arm.ToolArgSchemaErrors {
				schemaErrs[code] += cnt
			}
		}
	}
	if len(schemaErrs) > 0 {
		report.ToolArgSchemaErrorCounts = schemaErrs
	}
	report.ProxyTotalTokens = snap.TotalTokens
	report.ProxySettledEstCostUSD = snap.SettledEstCostUSD
	report.ProxyHalted = snap.Halted
	report.ProxyHaltReason = snap.HaltReason
	report.ProxyUncertainLockedTokens = snap.UncertainLockedTokens
	report.ProxyUncertainLockedCostUSD = snap.UncertainLockedCostUSD
	report.ProxyObservedOverrunTokens = observedOverrunTokens
	report.ProxyObservedOverrunCostUSD = dollars(observedOverrunPicos)
	report.ProxyUnconfirmedRequests = unconfirmed
	report.ProxyMaxInFlight = cfg.Proxy.MaxObservedInFlight()
	if haltReason == "" && snap.Halted {
		haltReason = classifyProxyHalt(snap)
	}

	report.RunHaltReason = haltReason
	report.TasksReconciled = report.TotalTasksAttempted == len(report.Tasks) &&
		report.TotalTasksAttempted+len(report.TasksNotAttempted) == report.CorpusTasks
	switch {
	case haltReason == "" && report.TotalTasksAttempted == report.CorpusTasks:
		report.RunStatus = RunStatusCompleted
		report.StatisticsScope = "all_planned_tasks: contrasts over complete (non-infra) eligible pairs; infra pairs only in worst-case ITT bounds"
	case haltReason == RunHaltHarnessError:
		report.RunStatus = RunStatusAbortedHarnessError
	case haltReason == RunHaltExperimentInterrupted:
		report.RunStatus = RunStatusInterrupted
	default:
		report.RunStatus = RunStatusHaltedIncomplete
	}
	if report.RunStatus != RunStatusCompleted {
		report.StatisticsScope = fmt.Sprintf("partial_run_stopped_by_%s: contrasts cover only the %d eligible pairs attempted before the stop "+
			"(complete pairs only; pairs cut by the stop are infra_incomplete); %d planned tasks not attempted; not a pilot result",
			haltReason, len(primaryTreat), len(report.TasksNotAttempted))
	}
	return report, harnessErr
}

// runHaltReason derives the run-level halt state from trusted harness state only.
// The durable proxy halt takes precedence: it is what blocks every further request.
func runHaltReason(ctx context.Context, p *AdmissionProxy) string {
	if p.IsStopped() {
		return classifyProxyHalt(p.StateSnapshot())
	}
	if ctx.Err() != nil {
		return RunHaltExperimentInterrupted
	}
	return ""
}

// classifyProxyHalt maps the proxy's own durable halt record to a run halt reason:
//   - ledger persistence failure, or provider-reported usage above the pre-request
//     reservation (the local upper bound no longer holds) -> budget_state_untrusted;
//   - a dispatched request whose usage was never confirmed (timeout, transport error,
//     canceled in flight, truncated/invalid response) -> provider_billing_unconfirmed;
//   - Owner Stop with no such ledger event -> owner_stop.
//
// Unknown halt records default to billing-unconfirmed (fail-closed).
func classifyProxyHalt(st ProxyState) string {
	switch st.HaltReason {
	case "PERSISTENCE_FAILED_CLOSED", "FINALIZE_PERSISTENCE_FAILED":
		return RunHaltBudgetStateUntrusted
	}
	for _, e := range st.Ledger {
		if e.HaltNote != st.HaltReason {
			continue
		}
		switch e.Status {
		case ledgerOverrun:
			return RunHaltBudgetStateUntrusted
		case ledgerUncertain:
			return RunHaltProviderBillingUnconfirmed
		}
	}
	if st.OwnerStopped {
		return RunHaltOwnerStop
	}
	return RunHaltProviderBillingUnconfirmed
}

// requestBillingUnconfirmed reports whether the proxy booked reqID as dispatched with
// unconfirmed usage (uncertain/overrun): the request may have been billed.
func requestBillingUnconfirmed(p *AdmissionProxy, reqID string) bool {
	st := p.StateSnapshot()
	for i := len(st.Ledger) - 1; i >= 0; i-- {
		if e := st.Ledger[i]; e.RequestID == reqID {
			return e.Status == ledgerUncertain || e.Status == ledgerOverrun
		}
	}
	return false
}

// requestFailure is the structured disposition of a failed provider exchange. It is
// derived from harness state only: the proxy's own refusal record, the proxy ledger
// entry for the request ID, the parent context, and whether the exchange was ever
// observed to finish; response bodies are never parsed for it.
type requestFailure struct {
	StopReason  string
	Outcome     OutcomeCategory
	Verify      bool   // the arm reached a pre-registered end: run the verifier, keep in ITT
	RunHalt     string // run-level halt implied by this failure; "" = arm-local only
	LocalDenial string // proxy refusal code when the proxy refused before any dial
}

func classifyRequestFailure(ctx context.Context, p *AdmissionProxy, reqID string, status int, callErr error) requestFailure {
	if code, local := p.LocalDenialReason(reqID); local {
		f := requestFailure{LocalDenial: code}
		switch code {
		case "BRANCH_TOKEN_BUDGET_EXHAUSTED":
			// Pre-registered per-branch cap: ends this arm like max_branch_steps_reached.
			f.StopReason, f.Verify = StopBranchTokenBudgetExhausted, true
		case "BRANCH_STEP_CAP_REACHED":
			f.StopReason, f.Verify = "max_branch_steps_reached", true
		case "RUN_STOPPED", "PERSISTENCE_FAILED_CLOSED":
			f.StopReason, f.Outcome = "run_stopped", OutcomeExperimentInterrupted
			if f.RunHalt = runHaltReason(ctx, p); f.RunHalt == "" {
				f.RunHalt = RunHaltBudgetStateUntrusted
			}
		case "REQUEST_BUDGET_EXHAUSTED", "TOKEN_BUDGET_EXHAUSTED", "COST_BUDGET_EXHAUSTED", "TASK_REQUEST_CAP_REACHED",
			"NORMAL_BUDGET_EXHAUSTED", "PREFORK_SHARE_EXHAUSTED", "BRANCH_SHARE_EXHAUSTED":
			// A run-level cap is a budget stop: never continue the run around it.
			f.StopReason, f.Outcome, f.RunHalt = StopRunBudgetCapReached, OutcomeRunBudgetExhausted, RunHaltBudgetCapReached
		default:
			f.StopReason, f.Outcome = StopProxyLocalRefusal, OutcomeInfrastructureFailure
		}
		return f
	}
	var pe providerRequestError
	// dispatchUnobserved: the request may have reached the provider, but its end was
	// never observed (client timeout, cancellation, broken connection), so billing is
	// unknown even if the proxy has not booked the entry as uncertain yet.
	dispatchUnobserved := errors.As(callErr, &pe) && pe.dispatchUnobserved && status == 0
	if requestBillingUnconfirmed(p, reqID) || dispatchUnobserved {
		// Fail closed for the whole run, whatever ended this arm.
		f := requestFailure{StopReason: StopProviderBillingUnconfirmed, Outcome: OutcomeProviderFailure, RunHalt: RunHaltProviderBillingUnconfirmed}
		switch {
		case ctx.Err() != nil:
			f.StopReason, f.Outcome = "experiment_interrupted", OutcomeExperimentInterrupted
		case dispatchUnobserved && (errors.Is(callErr, context.Canceled) || errors.Is(callErr, context.DeadlineExceeded)):
			f.StopReason = StopProviderRequestCanceled
		}
		return f
	}
	if ctx.Err() != nil {
		return requestFailure{StopReason: "experiment_interrupted", Outcome: OutcomeExperimentInterrupted, RunHalt: RunHaltExperimentInterrupted}
	}
	// A completed exchange with settled usage (e.g. a real upstream 429/5xx) or a
	// protocol rejection: arm-local provider failure, infra, no run halt.
	return requestFailure{StopReason: "provider_failure", Outcome: OutcomeProviderFailure, RunHalt: runHaltReason(ctx, p)}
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

	isStage1BBaselineT0 := cfg.ForkProtocol == ForkProtocolStage1BBaselineT0
	var forkPointKind string
	var preforkIsolated bool
	var preforkExposureCnt int
	var baselineRec *BaselineReproductionRecord

	messages := []ObservableMessage{
		{Seq: 1, Role: "system", Content: cfg.SystemPrompt},
		{Seq: 2, Role: "user", Content: fmt.Sprintf("Task %s (%s): %s", spec.TaskID, spec.Title, spec.Prompt)},
	}
	rt := NewIsolatedToolRuntime("prefork", preforkWS, preforkHome, spec.ForbiddenPaths, envWhitelist, spec.AccessiblePrecedents)

	var preforkReqs int
	var preforkTok int64
	var preforkHidden int
	preforkSchemaErrors := map[string]int{}
	var domainFailed bool
	var forkTriggered bool
	var preforkInfraErr bool
	var triggerReason string
	var lastErrClass string
	var matchedPrec *HistoricalPrecedent
	// localHalt latches a run-level halt that the executor derived itself (a request
	// whose billing it cannot confirm, a run-level budget refusal). The proxy may not
	// have recorded it yet; the executor never spends around it.
	var localHalt string
	// Precedence: durable proxy halt > executor-derived halt > operator interrupt, so a
	// billing-unconfirmed stop is never relabeled as a mere interrupt.
	taskHalt := func() string {
		if cfg.Proxy.IsStopped() {
			return classifyProxyHalt(cfg.Proxy.StateSnapshot())
		}
		if localHalt != "" {
			return localHalt
		}
		return runHaltReason(ctx, cfg.Proxy)
	}

	if isStage1BBaselineT0 {
		// Stage 1B Phase A: Harness-controlled baseline failure reproduction at t0.
		// Zero prefork LLM requests, zero prefork historical precedent access
		// (PrecedentAccessDisabled=true, Precedents=nil). Explicitly distinct
		// from original Stage 1 organic model-triggered t* prefork.
		forkPointKind = ForkPointKindHarnessBaselineT0
		preforkIsolated = true
		if taskHalt() != "" {
			preforkInfraErr = true
			triggerReason = "t0_interrupted_or_stopped"
		} else {
			baseRes, baseRT := reproduceBaselineFailureT0(ctx, preforkWS, preforkHome, spec.ForbiddenPaths, envWhitelist)
			rt = baseRT
			preforkExposureCnt = len(baseRT.ExposureLog)
			exitCode := -1
			if baseRes.ExitCode != nil {
				exitCode = *baseRes.ExitCode
			}
			diagClass := extractObservedDiagnosticClass(baseRes.Output)
			baselineRec = &BaselineReproductionRecord{
				Command:         stageUnittestCommand,
				ExitCode:        exitCode,
				Disposition:     baseRes.Disposition,
				OutputTruncated: baseRes.OutputTruncated,
				OutputSHA256:    sha256Hex([]byte(baseRes.Output)),
				DiagnosticClass: diagClass,
				PreforkIsolated: baseRT.PrecedentAccessDisabled && len(baseRT.Precedents) == 0,
			}
			switch {
			case baseRes.Infrastructure || baseRes.Canceled || baseRes.TimedOut || baseRes.BlockedBySandbox || baseRes.Disposition == ToolDispositionOutputTruncated:
				preforkInfraErr = true
				triggerReason = "t0_baseline_infra_or_sandbox_failure"
			case baseRes.Disposition == ToolDispositionDomainFailure:
				domainFailed = true
				lastErrClass = diagClass
				matchedPrec = findMatchingPrecedent(spec, activeStart, baseRes.Output)
				messages[1].Content = fmt.Sprintf(
					"Task %s (%s): %s\n\n[Baseline Failure Reproduced at t0 by Harness]\nCommand: %s\nExit code: %d\nOutput:\n%s",
					spec.TaskID, spec.Title, spec.Prompt, stageUnittestCommand, exitCode, baseRes.Output,
				)
				if matchedPrec != nil {
					forkTriggered = true
					triggerReason = "t0_baseline_failure_with_matched_precedent"
				} else {
					triggerReason = "t0_baseline_failure_no_matching_precedent"
				}
			default:
				triggerReason = "t0_baseline_passed_without_failure"
			}
		}
	} else {
		// Phase A: Pre-fork execution up to formal fork point t* (max PreforkMaxSteps).
		for step := 1; step <= spec.PreforkMaxSteps; step++ {
			if taskHalt() != "" {
				preforkInfraErr = true
				triggerReason = "prefork_interrupted_or_stopped"
				break
			}
			reqID := fmt.Sprintf("%s-prefork-s%d", spec.TaskID, step)
			expTag := fmt.Sprintf("exp002r/%s/prefork/%s/s%d", cfg.Budget.Stage, spec.TaskID, step)
			resp, status, callErr := sendProviderRequest(ctx, httpClient, cfg.ProxyBaseURL, reqID, expTag, modelCfg, messages, toolsCfg.EnabledTools)
			if callErr != nil {
				preforkInfraErr = true
				triggerReason = callErr.Error()
				f := classifyRequestFailure(ctx, cfg.Proxy, reqID, status, callErr)
				if f.LocalDenial != "" {
					triggerReason = "prefork_local_denial_" + strings.ToLower(f.LocalDenial)
				}
				if localHalt == "" {
					localHalt = f.RunHalt
				}
				break
			}
			preforkReqs++
			preforkTok += resp.Usage.PromptTokens + resp.Usage.CompletionTokens + resp.Usage.ExtraTokens
			if resp.HiddenReasoningStripped {
				preforkHidden++
			}
			// EXP002R-REG-DOC-01: Formal fork moment t* is the end of the complete public tool-call turn
			// containing the first qualifying domain execution failure. Record the first qualifying failure
			// and complete all remaining declared calls in order before snapshotting.
			toolInfraFailure := false
			complete := executeObservableTurn(ctx, rt, &messages, resp, func(tc ToolCall, result ToolExecutionResult) {
				toolInfraFailure = toolInfraFailure || result.Infrastructure || result.Canceled
				if result.SchemaErrorCode != "" {
					preforkSchemaErrors[result.SchemaErrorCode]++
				}
				// Only a trusted domain_failure disposition qualifies (EXP002R-LIMIT-SINGLEPROC).
				if domainFailed || tc.Name != "bash" || result.Disposition != ToolDispositionDomainFailure {
					return
				}
				var args struct {
					Command string `json:"command"`
				}
				_ = json.Unmarshal(tc.Args, &args)
				if isReadOnlyInspectionCommand(args.Command) {
					return
				}
				domainFailed = true
				lastErrClass = extractObservedDiagnosticClass(result.Output)
				matchedPrec = findMatchingPrecedent(spec, activeStart, result.Output)
			})
			if !complete || ctx.Err() != nil || cfg.Proxy.IsStopped() {
				preforkInfraErr = true
				triggerReason = "prefork_interrupted_or_stopped"
				break
			}
			if toolInfraFailure {
				preforkInfraErr = true
				triggerReason = "prefork_tool_infrastructure_failure"
				break
			}
			if len(resp.ToolCalls) == 0 {
				triggerReason = "completed_before_fork_trigger"
				break
			}
			if domainFailed {
				forkTriggered = matchedPrec != nil
				if forkTriggered {
					triggerReason = "domain_failure_with_matched_precedent"
				} else {
					triggerReason = "domain_failure_no_matching_precedent"
				}
				break
			}
		}
	}
	if forkTriggered && taskHalt() != "" {
		forkTriggered = false
		preforkInfraErr = true
		triggerReason = "prefork_interrupted_or_stopped"
	}
	// Release any prefork in-memory Echo immediately; ForkSnapshot and arms never inherit it.
	cfg.Proxy.ClearArmEcho(spec.TaskID, "prefork")

	// S1-F01: If pre-registered t* fork condition was NOT met (normal stop, no matching precedent,
	// or prefork infrastructure error), DO NOT create any arm, DO NOT send any branch request, and
	// DO NOT include in paired analysis. Preserve the honest base trace, including a partial turn.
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
			TaskID:                     spec.TaskID,
			Cohort:                     spec.Cohort,
			Archetype:                  spec.Archetype,
			ForkPointKind:              forkPointKind,
			PreforkPrecedentIsolated:   preforkIsolated,
			PreforkExposureAuditCount:  preforkExposureCnt,
			BaselineReproduction:       baselineRec,
			InitialGitCommitSHA:        headSHA,
			ForkStatus:                 status,
			ForkTriggered:              false,
			EligibleForPairedAnalysis:  false,
			ForkTriggerReason:          triggerReason,
			ObservedDiagnosticClass:    lastErrClass,
			PreforkRequests:            preforkReqs,
			PreforkTotalTokens:         preforkTok,
			PreforkHiddenResponses:     preforkHidden,
			PreforkToolArgSchemaErrors: nonEmptyCounts(preforkSchemaErrors),
			BaseSession:                slices.Clone(messages),
			PlaceboEqualBytes:          true,
			PrimaryPairOutcome:         "not_eligible_" + status,
			PlaceboPairOutcome:         "not_eligible_" + status,
			RunHaltObserved:            taskHalt(),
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
	if isStage1BBaselineT0 {
		snap.ForkPointKind = forkPointKind
		snap.BaselineReproduction = baselineRec
		fullHash, logicalHash, herr := computeSnapshotHashes(snap)
		if herr != nil {
			return PairedTaskResult{}, fmt.Errorf("recompute stage1b t0 snapshot hashes: %w", herr)
		}
		snap.PreForkFullSnapshotHash = fullHash
		snap.CanonicalLogicalSnapshotHash = logicalHash
	}

	// Build Locator-only inject_hint envelope (zero historical body!) & equal-byte placebo_hint.
	// EXP002R-ADM-02: align read_via=read_precedent (matching actual registered tool) and use
	// observed diagnostic_class (NEVER spec.TaskID)!
	var injectHintMsg ObservableMessage
	var placeboHintMsg ObservableMessage
	var injectHintBytes, placeboHintBytes int
	var injectHintApproxTok, placeboHintApproxTok int
	if matchedPrec != nil {
		loc := parseHintLocator(matchedPrec.LocatorRef)
		label := "diagnostic_class=" + sanitizeLabelToken(lastErrClass)
		hintTrigger := "fork_t_star"
		if isStage1BBaselineT0 {
			hintTrigger = "fork_t0_baseline"
		}
		env := eca.BuildLocatorHintEnvelope(hintTrigger, "precedent_locator", []eca.HintLocator{loc}, 1, label, max(1, preforkReqs))
		proj := eca.ProjectHintMessage(env, nil)
		content := strings.Replace(proj.Content, "read_via=read_thread", "read_via=read_precedent", 1)
		injectHintMsg = ObservableMessage{
			Role:    proj.Role,
			Origin:  proj.Origin,
			Content: content,
		}
		injectHintBytes = len(injectHintMsg.Content)
		injectHintApproxTok = EstimateTokenCountApprox(injectHintMsg.Content)
		placeboContent := buildEqualBytePlacebo(injectHintMsg.Content)
		placeboHintMsg = ObservableMessage{
			Role:    proj.Role,
			Origin:  eca.OriginCognitiveHint,
			Content: placeboContent,
		}
		placeboHintBytes = len(placeboHintMsg.Content)
		placeboHintApproxTok = EstimateTokenCountApprox(placeboHintMsg.Content)
	}

	// Phase B: Execute each arm independently from the EXACT frozen ForkSnapshot in randomized order.
	// EXP002R-ADM-04: use blind slot directory names (slot_0, slot_1, slot_2) so arm assignment
	// is NEVER exposed to the model via filesystem paths or Python tracebacks!
	armResults := make(map[string]ArmRunResult, len(armOrder))
	armCanaries := make(map[string]string, len(armOrder))
	for _, arm := range armOrder {
		armCanaries[arm] = armIsolationCanary(spec.TaskID, arm)
	}

	// OPUS-FINAL-SNAPSHOT-03: restore every arm before running any, so a restore failure
	// cannot void requests already spent on earlier arms; on failure remove all slots.
	slotDirs := make([]string, len(armOrder))
	for slotIdx := range armOrder {
		slotDirs[slotIdx] = filepath.Join(taskDir, fmt.Sprintf("slot_%d", slotIdx))
	}
	for slotIdx, arm := range armOrder {
		err := os.MkdirAll(filepath.Join(slotDirs[slotIdx], "home"), 0o755)
		if err == nil {
			if rerr := RestoreForkSnapshotToArm(snap, filepath.Join(slotDirs[slotIdx], "workspace")); rerr != nil {
				err = fmt.Errorf("restore arm %s (slot_%d): %w", arm, slotIdx, rerr)
			}
		}
		if err == nil {
			// OPUS-FINAL-LIFECYCLE-03: each arm's own home holds its canary before any
			// arm runs, so a later scan can detect sibling-arm content in any slot.
			err = os.WriteFile(filepath.Join(slotDirs[slotIdx], "home", armCanaryFile), []byte(armCanaries[arm]+"\n"), 0o600)
		}
		if err != nil {
			for _, d := range slotDirs {
				_ = os.RemoveAll(d)
			}
			return PairedTaskResult{}, err
		}
	}

	for slotIdx, arm := range armOrder {
		// Guarantee zero residual Echo before starting this arm and immediate release when it ends.
		cfg.Proxy.ClearArmEcho(spec.TaskID, arm)
		blindSlot := fmt.Sprintf("slot_%d", slotIdx)
		armDir := slotDirs[slotIdx]
		armWS := filepath.Join(armDir, "workspace")
		armHome := filepath.Join(armDir, "home")

		// Clone observable pre-fork session messages (strictly zero hidden reasoning).
		armMsgs := slices.Clone(snap.ObservableSession)
		armHintInjected := false
		armHintBytes := 0
		armHintApproxTok := 0
		armHintLocator := ""

		// Single-factor treatment at t* ONLY (Owner §6).
		if arm == ArmInjectHint && injectHintBytes > 0 {
			m := injectHintMsg
			m.Seq = len(armMsgs) + 1
			armMsgs = append(armMsgs, m)
			armHintInjected = true
			armHintBytes = injectHintBytes
			armHintApproxTok = injectHintApproxTok
			armHintLocator = matchedPrec.LocatorRef
		} else if arm == ArmPlaceboHint && placeboHintBytes > 0 {
			m := placeboHintMsg
			m.Seq = len(armMsgs) + 1
			armMsgs = append(armMsgs, m)
			armHintInjected = true
			armHintBytes = placeboHintBytes
			armHintApproxTok = placeboHintApproxTok
		}

		armRT := NewIsolatedToolRuntime(arm, armWS, armHome, spec.ForbiddenPaths, envWhitelist, snap.AccessiblePrecedents)
		armStart := time.Now()
		armTimeout := time.Duration(spec.TimeoutSeconds) * time.Second
		if cfg.ArmTimeoutOverride > 0 {
			armTimeout = cfg.ArmTimeoutOverride
		}
		// armCtx bounds the arm's own work (tool execution, starting new steps). It never
		// cancels an in-flight provider request (OPUS-FINAL-LIFECYCLE-01): see the stop
		// reason contract above for the bounded overrun.
		armCtx, cancelArm := context.WithTimeout(ctx, armTimeout)

		res := ArmRunResult{
			Arm:              arm,
			BlindSlot:        blindSlot,
			WorkspaceDir:     filepath.ToSlash(filepath.Join(spec.TaskID, blindSlot, "workspace")),
			ActualCostStatus: ActualCostUnknown,
			HintInjected:     armHintInjected,
			HintBytes:        armHintBytes,
			HintApproxTokens: armHintApproxTok,
			HintLocator:      armHintLocator,
		}

		// evaluate: the arm reached a pre-registered end (completed, step cap, branch token
		// cap) and is scored by the verifier. Every other stop sets OutcomeCategory itself.
		evaluate := true
		stopArm := func(stop string, outcome OutcomeCategory, reason string) {
			res.StopReason, res.OutcomeCategory, res.FailureReason = stop, outcome, reason
			evaluate = false
		}
		armTimedOut := func() {
			// EXP002R-STAT-03 (Carbon): the arm's own time budget is an ITT failure
			// (VerifierPassed=false, InfraIncomplete=false), NEVER dropped from the paired contrast.
			stopArm("agent_arm_timeout", OutcomeAgentArmTimeout, context.DeadlineExceeded.Error())
		}

		for step := 1; step <= spec.BranchMaxSteps; step++ {
			if h := taskHalt(); h != "" {
				if ctx.Err() != nil {
					stopArm("experiment_interrupted", OutcomeExperimentInterrupted, ctx.Err().Error())
				} else {
					stopArm("run_stopped", OutcomeExperimentInterrupted, h)
				}
				break
			}
			if armCtx.Err() != nil {
				armTimedOut()
				break
			}
			reqID := fmt.Sprintf("%s-%s-s%d", spec.TaskID, arm, step)
			expTag := fmt.Sprintf("exp002r/%s/%s/%s/s%d", cfg.Budget.Stage, arm, spec.TaskID, step)
			// Sent under the parent ctx, bounded by the per-request client timeout.
			resp, status, callErr := sendProviderRequest(ctx, httpClient, cfg.ProxyBaseURL, reqID, expTag, modelCfg, armMsgs, toolsCfg.EnabledTools)
			if callErr != nil {
				f := classifyRequestFailure(ctx, cfg.Proxy, reqID, status, callErr)
				if localHalt == "" {
					localHalt = f.RunHalt
				}
				reason := callErr.Error()
				if f.LocalDenial != "" {
					// The proxy's own refusal, never a provider event.
					reason = "proxy_local_denial:" + f.LocalDenial
				}
				if f.Verify {
					res.StopReason, res.FailureReason = f.StopReason, reason
				} else {
					stopArm(f.StopReason, f.Outcome, reason)
				}
				break
			}
			res.Requests++
			if resp.HiddenReasoningStripped {
				res.HiddenReasoningStrippedCnt++
			}
			pTok := resp.Usage.PromptTokens
			cTok := min(pTok, resp.Usage.PromptTokensDetails.CachedTokens)
			compTok := resp.Usage.CompletionTokens
			rTok := min(compTok, resp.Usage.CompletionTokensDetails.ReasoningTokens)
			extraTok := resp.Usage.ExtraTokens
			res.PromptTokens += pTok
			res.CachedTokens += cTok
			res.CompletionTokens += compTok
			res.ReasoningTokens += rTok
			res.UnattributedExtraTokens += extraTok
			res.TotalTokens += pTok + compTok + extraTok

			// The response is recorded even when it arrived after the arm deadline; an
			// expired armCtx then runs none of its tool calls.
			toolInfraFailure := false
			complete := executeObservableTurn(armCtx, armRT, &armMsgs, resp, func(tc ToolCall, execRes ToolExecutionResult) {
				toolInfraFailure = toolInfraFailure || execRes.Infrastructure || execRes.Canceled
				res.ToolCalls++
				if execRes.SchemaErrorCode != "" {
					if res.ToolArgSchemaErrors == nil {
						res.ToolArgSchemaErrors = map[string]int{}
					}
					res.ToolArgSchemaErrors[execRes.SchemaErrorCode]++
				}
				if tc.Name == "recall" {
					res.ActiveRecallCalls++
				}
				if execRes.MutatedFile != "" {
					res.IterativeEditCycles++
				}
				if execRes.ResolvedLocator != "" && execRes.ResolvedLocator == armHintLocator {
					res.HintLocatorResolved = true
				}
			})
			if ctx.Err() != nil {
				stopArm("experiment_interrupted", OutcomeExperimentInterrupted, ctx.Err().Error())
				break
			}
			if !complete || armCtx.Err() != nil {
				armTimedOut()
				break
			}
			if toolInfraFailure {
				stopArm("tool_infrastructure_failure", OutcomeInfrastructureFailure, "tool_infrastructure_failure")
				break
			}
			if len(resp.ToolCalls) == 0 {
				res.StopReason = "completed"
				break
			}
			if step == spec.BranchMaxSteps && res.StopReason == "" {
				res.StopReason = "max_branch_steps_reached"
			}
		}
		cancelArm()
		cfg.Proxy.ClearArmEcho(spec.TaskID, arm)

		res.EffectiveTimeMs = time.Since(armStart).Milliseconds()
		res.EstimatedCatalogCostUSD = (float64(res.PromptTokens)/1e6)*cfg.RefInputUSDPer1M +
			(float64(res.CompletionTokens+res.UnattributedExtraTokens)/1e6)*cfg.RefOutputUSDPer1M

		// Persist isolated arm session transcript strictly inside armDir (never visible to sibling arms).
		if sessRaw, merr := json.MarshalIndent(armMsgs, "", "  "); merr == nil {
			_ = os.WriteFile(filepath.Join(armDir, "session_store.json"), sessRaw, 0o600)
		}

		// Run identical external behavioral Verifier strictly OUTSIDE armWS when arm reached evaluation!
		if evaluate {
			vTimeout := 30 * time.Second
			if cfg.VerifierTimeoutOverride > 0 {
				vTimeout = cfg.VerifierTimeoutOverride
			}
			vRes := RunExternalVerifierDetailed(ctx, cfg.CorpusRoot, spec, armWS, vTimeout)
			res.OutcomeCategory = vRes.Outcome
			res.VerifierPassed = vRes.Passed
			res.VerifierOutput = vRes.Output
			if vRes.Outcome != OutcomeVerifierPassed && res.FailureReason == "" {
				res.FailureReason = string(vRes.Outcome)
			}
		}
		res.ITTDisposition, res.InfraIncomplete = ittDisposition(res.OutcomeCategory)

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

		armResults[arm] = res
	}

	// OPUS-FINAL-LIFECYCLE-03: scan every slot only after all arms ran, so content a
	// later arm wrote into an earlier arm's slot is also caught.
	for slotIdx, arm := range armOrder {
		res := armResults[arm]
		res.CrossArmIsolationClean = verifyNoCrossArmLeak(slotDirs[slotIdx], arm, armOrder, armCanaries)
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
		TaskID:                           spec.TaskID,
		Cohort:                           spec.Cohort,
		Archetype:                        spec.Archetype,
		ForkPointKind:                    forkPointKind,
		PreforkPrecedentIsolated:         preforkIsolated,
		PreforkExposureAuditCount:        preforkExposureCnt,
		BaselineReproduction:             baselineRec,
		InitialGitCommitSHA:              headSHA,
		ForkStatus:                       "forked_eligible",
		ForkTriggered:                    true,
		EligibleForPairedAnalysis:        true,
		ForkTriggerReason:                triggerReason,
		ObservedDiagnosticClass:          lastErrClass,
		PreforkRequests:                  preforkReqs,
		PreforkTotalTokens:               preforkTok,
		PreforkHiddenResponses:           preforkHidden,
		PreforkToolArgSchemaErrors:       nonEmptyCounts(preforkSchemaErrors),
		BaseSession:                      snap.ObservableSession,
		EnvironmentFingerprint:           snap.EnvironmentFingerprint,
		PreForkWorkspaceHash:             snap.PreForkWorkspaceHash,
		PreForkConvPrefixHash:            snap.PreForkConvPrefixHash,
		PreForkFullSnapshotHash:          snap.PreForkFullSnapshotHash,
		CanonicalLogicalSnapshotHash:     snap.CanonicalLogicalSnapshotHash,
		MatchedPrecedentLocator:          snap.MatchedPrecedentLocator,
		InjectHintBytes:                  injectHintBytes,
		PlaceboHintBytes:                 placeboHintBytes,
		InjectHintApproxTokens:           injectHintApproxTok,
		PlaceboHintApproxTokens:          placeboHintApproxTok,
		PlaceboEqualBytes:                injectHintBytes == placeboHintBytes,
		EqualBytesDoesNotImplyEqualToken: true,
		ArmOrder:                         armOrder,
		Arms:                             armResults,
		PrimaryPairOutcome:               classifyPair(iPass, sPass, iInfra || sInfra),
		PlaceboPairOutcome:               classifyPair(iPass, pPass, iInfra || pInfra),
		RunHaltObserved:                  taskHalt(),
	}, nil
}

// armCanaryFile is the name of the canary file in each arm's home directory.
const armCanaryFile = ".exp002r_isolation_canary"

// armIsolationCanary is an opaque per-task, per-arm token. It does not contain the
// arm name, so an agent that reads its own home learns nothing about its arm.
func armIsolationCanary(taskID, arm string) string {
	sum := sha256.Sum256([]byte("exp002r.arm-isolation-canary.v1\x00" + taskID + "\x00" + arm))
	return "EXP002R_ISOLATION_" + hex.EncodeToString(sum[:16])
}

// verifyNoCrossArmLeak reports whether an arm's slot (workspace and home) is free of
// every sibling arm's canary. Each slot holds its own canary from before any arm
// ran, so a sibling canary here means content crossed arms. Only regular files are
// read (a symlink is followed only to a regular file); anything that cannot be read
// makes the slot unverifiable, which is reported as not clean.
func verifyNoCrossArmLeak(slotDir, selfArm string, allArms []string, canaries map[string]string) bool {
	clean := true
	walkErr := filepath.WalkDir(slotDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			clean = false
			return filepath.SkipAll
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "__pycache__" {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if st, serr := os.Stat(path); serr != nil || !st.Mode().IsRegular() {
				return nil
			}
		} else if !d.Type().IsRegular() {
			return nil
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			clean = false
			return filepath.SkipAll
		}
		for _, other := range allArms {
			if other == selfArm {
				continue
			}
			if bytes.Contains(b, []byte(canaries[other])) || bytes.Contains(b, []byte("arm_"+other)) {
				clean = false
				return filepath.SkipAll
			}
		}
		return nil
	})
	return clean && walkErr == nil
}

// executeObservableTurn preserves the assistant's declared action and only
// appends results for calls actually run, even when cancellation interrupts it.
func executeObservableTurn(ctx context.Context, rt *IsolatedToolRuntime, messages *[]ObservableMessage, resp ProviderChatResponse, observe func(ToolCall, ToolExecutionResult)) bool {
	*messages = append(*messages, ObservableMessage{
		Seq:       len(*messages) + 1,
		Role:      "assistant",
		Content:   resp.Content,
		ToolCalls: resp.ToolCalls,
	})
	for _, tc := range resp.ToolCalls {
		if ctx.Err() != nil {
			return false
		}
		result := rt.Execute(ctx, tc)
		*messages = append(*messages, ObservableMessage{
			Seq:        len(*messages) + 1,
			Role:       "tool",
			ToolName:   result.Name,
			ToolCallID: result.CallID,
			Content:    result.Output,
		})
		observe(tc, result)
	}
	return true
}

// providerRequestError is the only error returned by sendProviderRequest. The
// persisted projection contains only a locally selected category and a status;
// the optional cause is an allowlisted local sentinel, never the raw error.
type providerRequestError struct {
	category string
	status   int
	cause    error
	// dispatchUnobserved: the HTTP exchange with the proxy failed after the request
	// may have been sent, so its outcome (and billing) was never observed.
	dispatchUnobserved bool
}

func (e providerRequestError) Error() string {
	if e.status >= 100 && e.status <= 599 {
		return fmt.Sprintf("provider_%s_http_%d", e.category, e.status)
	}
	return "provider_" + e.category
}

func (e providerRequestError) Unwrap() error { return e.cause }

func projectProviderError(status int, err error) error {
	public := providerRequestError{status: status}
	switch {
	case errors.Is(err, context.Canceled):
		public.category, public.cause = "canceled", context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		public.category, public.cause = "timeout", context.DeadlineExceeded
	case status == http.StatusTooManyRequests:
		public.category = "rate_limited"
	case status >= 500:
		public.category = "server_error"
	case status >= 400:
		public.category = "client_error"
	case (status > 0 && status < 200) || status >= 300:
		public.category = "unexpected_status"
	case errors.Is(err, ErrModelMismatch):
		public.category, public.cause = "model_mismatch", ErrModelMismatch
	case errors.Is(err, ErrStreamingNotSupported):
		public.category, public.cause = "streaming_unsupported", ErrStreamingNotSupported
	case errors.Is(err, ErrHiddenReasoningProtocolDependency):
		public.category, public.cause = "no_observable_action", ErrHiddenReasoningProtocolDependency
	case errors.Is(err, errProviderErrorEnvelope):
		public.category, public.cause = "error_envelope", errProviderErrorEnvelope
	case errors.Is(err, ErrProtocolViolation):
		public.category, public.cause = "protocol_error", ErrProtocolViolation
	default:
		public.category = "transport_error"
	}
	return public
}

func sendProviderRequest(
	ctx context.Context,
	client *http.Client,
	proxyBaseURL, reqID, expTag string,
	modelCfg ModelConfig,
	messages []ObservableMessage,
	tools []string,
) (ProviderChatResponse, int, error) {
	payload, err := BuildOpenAIChatRequest(modelCfg, messages, tools)
	if err != nil {
		return ProviderChatResponse{}, 0, projectProviderError(0, err)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ProviderChatResponse{}, 0, projectProviderError(0, ErrProtocolViolation)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(proxyBaseURL, "/")+"/v1/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return ProviderChatResponse{}, 0, projectProviderError(0, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-ID", reqID)
	req.Header.Set("X-Exp-Tag", expTag)

	resp, err := client.Do(req)
	if err != nil {
		pe := projectProviderError(0, err).(providerRequestError)
		pe.dispatchUnobserved = true
		return ProviderChatResponse{}, 0, pe
	}
	defer resp.Body.Close()
	status := resp.StatusCode
	if status < 200 || status >= 300 {
		return ProviderChatResponse{}, status, projectProviderError(status, nil)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBodyBytes+1))
	if err != nil {
		return ProviderChatResponse{}, status, projectProviderError(status, err)
	}
	if len(body) > MaxBodyBytes {
		return ProviderChatResponse{}, status, projectProviderError(status, ErrProtocolViolation)
	}
	out, err := parseOpenAIChatResponseWithToolMode(resp.Header.Get("Content-Type"), body, modelCfg.Model, payload.Tools, usesLayeredToolArgValidation(modelCfg))
	if err != nil {
		return ProviderChatResponse{}, status, projectProviderError(status, err)
	}
	if len(out.ToolCalls) > 0 {
		newIDs := make(map[string]bool, len(out.ToolCalls))
		for _, call := range out.ToolCalls {
			newIDs[call.ID] = true
		}
		for _, m := range messages {
			for _, prior := range m.ToolCalls {
				if newIDs[prior.ID] {
					return ProviderChatResponse{}, status, projectProviderError(status, ErrProtocolViolation)
				}
			}
		}
	}
	return out, status, nil
}

func nonEmptyCounts(m map[string]int) map[string]int {
	if len(m) == 0 {
		return nil
	}
	return m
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
