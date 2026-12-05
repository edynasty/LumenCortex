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

// Independent small-scale full-chain synthetic canary entry point (§6).
// Uses an isolated 1-task synthetic corpus outside stage1-corpus, its own
// single-use Owner approval directory, and tight canary budget ceilings.
// Canary runs NEVER enter formal Stage 1 analysis and NEVER support Cognitive
// efficacy claims.
const (
	HaikuCanaryCohort             = "haiku_synthetic_full_chain_canary_only"
	haikuCanaryTaskID             = "CANARY-01"
	haikuCanaryApprovalSchema     = "exp002r-haiku-canary-approval-v1"
	haikuCanaryStateDir           = ".lumen-exp002r-haiku-canary"
	haikuCanarySeed               = 20261205
	haikuCanaryMaxTokensCeiling   = 250_000
	haikuCanaryMaxBranchCeiling   = 80_000
	haikuCanaryMaxCostUSDCeiling  = 1.00
	CanaryVerdictFullChainPass    = "CANARY_FULL_CHAIN_PASS"
	CanaryVerdictIncompleteFailed = "CANARY_INCOMPLETE_OR_FAILED"
)

var (
	ErrHaikuCanaryLocked          = errors.New("CANARY_LOCKED_OWNER_APPROVAL_REQUIRED")
	ErrHaikuCanaryApprovalInvalid = errors.New("CANARY_APPROVAL_INVALID")
	ErrHaikuCanaryPreflightNotMet = errors.New("CANARY_PREFLIGHT_NOT_PASSED")
	ErrHaikuCanaryConsumed        = errors.New("CANARY_AUTHORIZATION_ALREADY_CLAIMED")
	ErrHaikuCanaryChainFailed     = errors.New("CANARY_FULL_CHAIN_CHECK_FAILED")
)

// DefaultHaikuCanaryBudgetSpec returns the tight, isolated budget contract for
// the 1-task synthetic full-chain canary (24 requests max, 250k tokens max,
// $1.00 local worst-case reserve ceiling, serial concurrency=1).
func DefaultHaikuCanaryBudgetSpec() StageBudgetSpec {
	return StageBudgetSpec{
		Stage:                   "haiku_synthetic_canary",
		ForkCount:               1,
		ForklessAllowance:       0,
		PreforkMaxSteps:         6,
		BranchCount:             3,
		MaxStepsPerBranch:       6,
		RecoveryTaskAllowance:   0,
		MaxRecoveryRetries:      0,
		PreforkMaxRequests:      6,
		BranchMaxRequests:       18,
		RecoveryReserveRequests: 0,
		MaxRequests:             24,
		MaxRequestsPerTask:      24,
		MaxTokens:               haikuCanaryMaxTokensCeiling,
		MaxTokensPerBranch:      haikuCanaryMaxBranchCeiling,
		MaxCostUSD:              haikuCanaryMaxCostUSDCeiling,
		WorstCaseInputUSDPer1M:  haikuCatalogCacheWriteUSDPer1M,
		WorstCaseOutputUSDPer1M: haikuCatalogOutputUSDPer1M,
		MaxConcurrency:          1,
		TrialTimeoutSeconds:     300,
		RequestTimeoutSeconds:   120,
		AllowPaidNetwork:        false,
	}
}

// LoadHaikuCanaryCorpus loads and strictly validates the isolated 1-task
// synthetic canary corpus. It refuses the 20-task formal Stage 1 corpus or any
// non-canary cohort.
func LoadHaikuCanaryCorpus(canaryRoot string) (Stage1CorpusIndex, []Stage1TaskSpec, error) {
	var idx Stage1CorpusIndex
	raw, err := os.ReadFile(filepath.Join(canaryRoot, "tasks.json"))
	if err != nil {
		return idx, nil, fmt.Errorf("read canary tasks.json: %w", err)
	}
	if err := json.Unmarshal(raw, &idx); err != nil {
		return idx, nil, fmt.Errorf("parse canary tasks.json: %w", err)
	}
	if idx.Cohort != HaikuCanaryCohort || idx.TotalTasks != 1 || len(idx.TaskIDs) != 1 || idx.TaskIDs[0] != haikuCanaryTaskID {
		return idx, nil, fmt.Errorf("expected isolated 1-task synthetic canary cohort %q (%s), got cohort=%q total=%d ids=%v",
			HaikuCanaryCohort, haikuCanaryTaskID, idx.Cohort, idx.TotalTasks, idx.TaskIDs)
	}
	if !idx.DisjointFromTB2 || !idx.DisjointFromStage2 || !idx.ZeroPIIAuthorized || idx.AllowPaidNetwork {
		return idx, nil, errors.New("canary corpus index violates isolation/safety flags")
	}
	specRaw, err := os.ReadFile(filepath.Join(canaryRoot, "tasks", haikuCanaryTaskID, "spec.json"))
	if err != nil {
		return idx, nil, fmt.Errorf("read canary spec: %w", err)
	}
	var sp Stage1TaskSpec
	if err := json.Unmarshal(specRaw, &sp); err != nil {
		return idx, nil, fmt.Errorf("parse canary spec: %w", err)
	}
	if sp.TaskID != haikuCanaryTaskID || sp.Cohort != HaikuCanaryCohort || sp.VerifierRelPath == "" || strings.Contains(sp.VerifierRelPath, "..") {
		return idx, nil, fmt.Errorf("invalid canary task spec: id=%q cohort=%q verifier=%q", sp.TaskID, sp.Cohort, sp.VerifierRelPath)
	}
	return idx, []Stage1TaskSpec{sp}, nil
}

// CanaryChainChecks verifies all 9 required end-to-end engineering links for
// the synthetic canary validation (§6).
type CanaryChainChecks struct {
	NormalTextReply              bool `json:"normalTextReply"`
	ToolCallExecuted             bool `json:"toolCallExecuted"`
	ToolFailureRoundTrip         bool `json:"toolFailureRoundTrip"`
	CompleteObservableTurn       bool `json:"completeObservableTurn"`
	PairedForkAndSnapshotRestore bool `json:"pairedForkAndSnapshotRestore"`
	ThreeArmsExecuted            bool `json:"threeArmsExecuted"`
	VerifierEvaluated            bool `json:"verifierEvaluated"`
	UsageAndLedgerDurable        bool `json:"usageAndLedgerDurable"`
	CacheMetered                 bool `json:"cacheMetered"`
}

func (c CanaryChainChecks) failedNames() []string {
	var failed []string
	check := func(ok bool, name string) {
		if !ok {
			failed = append(failed, name)
		}
	}
	check(c.NormalTextReply, "normal_text_reply")
	check(c.ToolCallExecuted, "tool_call_executed")
	check(c.ToolFailureRoundTrip, "tool_failure_roundtrip")
	check(c.CompleteObservableTurn, "complete_observable_turn")
	check(c.PairedForkAndSnapshotRestore, "paired_fork_and_snapshot_restore")
	check(c.ThreeArmsExecuted, "three_arms_executed")
	check(c.VerifierEvaluated, "verifier_evaluated")
	check(c.UsageAndLedgerDurable, "usage_and_ledger_durable")
	check(c.CacheMetered, "cache_metered")
	return failed
}

// HaikuCanaryReport wraps the full-chain synthetic canary result together with
// explicit non-efficacy boundaries and the 9-link verification matrix.
type HaikuCanaryReport struct {
	SchemaVersion             string              `json:"schemaVersion"`
	CanaryOnlyNotFormalSample bool                `json:"canaryOnlyNotFormalSample"`
	StatisticalClaimAllowed   bool                `json:"statisticalClaimAllowed"`
	CanaryVerdict             string              `json:"canaryVerdict"`
	FullChainChecks           CanaryChainChecks   `json:"fullChainChecks"`
	FailedChecks              []string            `json:"failedChecks,omitempty"`
	RunReport                 PairedForkRunReport `json:"runReport"`
}

func evaluateHaikuCanaryChecks(r PairedForkRunReport, ledgerPath string) (CanaryChainChecks, []string) {
	var c CanaryChainChecks
	if len(r.Tasks) == 1 {
		t := r.Tasks[0]
		baseHasToolCall := false
		baseHasBashToolResult := false
		for _, m := range t.BaseSession {
			if m.Role == "assistant" && len(m.ToolCalls) > 0 {
				baseHasToolCall = true
			}
			if m.Role == "tool" && m.ToolName == "bash" && strings.TrimSpace(m.Content) != "" {
				baseHasBashToolResult = true
			}
		}
		armToolCalls := 0
		anyNormalReply := false
		allThreeArmsRan := len(t.Arms) == 3
		allThreeVerified := len(t.Arms) == 3
		for _, armName := range []string{ArmSilentControl, ArmInjectHint, ArmPlaceboHint} {
			a, ok := t.Arms[armName]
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
		c.ToolCallExecuted = baseHasToolCall && (t.PreforkRequests >= 1 || armToolCalls > 0)
		c.ToolFailureRoundTrip = t.ForkTriggered && t.ForkTriggerReason == "domain_failure_with_matched_precedent" && baseHasBashToolResult && allThreeArmsRan
		c.CompleteObservableTurn = len(t.BaseSession) >= 4 &&
			validateCompleteObservableHistoryForModel(t.BaseSession, StandardToolNames(), r.ModelConfig) == nil &&
			r.HiddenReasoningResponses == 0 &&
			r.TotalPreforkInfraErrors == 0
		c.PairedForkAndSnapshotRestore = r.TotalForksTriggered == 1 &&
			r.TotalEligibleForks == 1 &&
			t.ForkStatus == "forked_eligible" &&
			t.PreForkWorkspaceHash != "" &&
			t.PreForkConvPrefixHash != "" &&
			t.PreForkFullSnapshotHash != "" &&
			t.CanonicalLogicalSnapshotHash != ""
		c.ThreeArmsExecuted = allThreeArmsRan && r.AllCrossArmIsolated && r.AllPlaceboEqualBytes
		c.VerifierEvaluated = allThreeVerified
	}

	ledgerVerified := false
	if ledgerPath != "" {
		if st, err := readProxyState(ledgerPath); err == nil && !st.Halted && st.TotalForwarded == r.ProxyTotalRequests && st.TotalTokens == r.ProxyTotalTokens {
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
		}
	}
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
		r.ProxyMessagesInput.CacheWrite >= 0 &&
		r.ProxyMessagesInput.NonCacheReadInput == r.ProxyMessagesInput.Uncached+r.ProxyMessagesInput.CacheWrite &&
		r.CacheBreakdown.Overall.NonCacheReadInputTokens == r.ProxyMessagesInput.NonCacheReadInput &&
		r.ProxyMessagesInput.Uncached+r.ProxyMessagesInput.CacheRead+r.ProxyMessagesInput.CacheWrite == r.ProxyTotalPromptTokens

	return c, c.failedNames()
}

type haikuCanaryApproval struct {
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

type haikuCanary struct {
	root          string
	preflightRoot string
	now           func() time.Time
	key           func() string
	roots         *x509.CertPool
	record        func(string, []byte) error
}

// DescribeHaikuCanary verifies this binary's SHA-256, OS kernel sandbox,
// isolated synthetic canary corpus MANIFEST.sha256, and canonical outgoing
// native request JSON without reading any approval, credential or network.
func DescribeHaikuCanary(w io.Writer, canaryRoot string) error {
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
	idx, _, err := LoadHaikuCanaryCorpus(canaryRoot)
	if err != nil {
		return err
	}
	manifest, err := os.ReadFile(filepath.Join(canaryRoot, "MANIFEST.sha256"))
	if err != nil {
		return err
	}
	sampleReq, err := stage1HaikuSampleRequest()
	if err != nil {
		return err
	}
	b := DefaultHaikuCanaryBudgetSpec()
	return json.NewEncoder(w).Encode(struct {
		Schema                    string          `json:"schema"`
		Cohort                    string          `json:"cohort"`
		CanaryOnlyNotFormalSample bool            `json:"canary_only_not_formal_sample"`
		StatisticalClaimAllowed   bool            `json:"statistical_claim_allowed"`
		Model                     string          `json:"model"`
		ModelConfig               ModelConfig     `json:"model_config"`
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
		Schema:                    haikuCanaryApprovalSchema,
		Cohort:                    idx.Cohort,
		CanaryOnlyNotFormalSample: true,
		StatisticalClaimAllowed:   false,
		Model:                     haikuPreflightModel,
		ModelConfig:               Stage1HaikuModelConfig(),
		ExecutableSHA256:          executable,
		CanaryManifestSHA256:      sha256Hex(manifest),
		CanaryFilesVerified:       verifiedFiles,
		SandboxInfo:               sandboxInfo,
		SampleRequestSHA256:       sha256Hex(sampleReq),
		SampleRequestBytes:        len(sampleReq),
		SampleRequestJSON:         json.RawMessage(sampleReq),
		MaxOutputTokens:           haikuFixtureMaxOutput,
		MaxRequests:               b.MaxRequests,
		PreforkMaxSteps:           b.PreforkMaxSteps,
		MaxStepsPerBranch:         b.MaxStepsPerBranch,
		MaxTokensCeiling:          haikuCanaryMaxTokensCeiling,
		MaxTokensPerBranchCeiling: haikuCanaryMaxBranchCeiling,
		MaxCostUSDCeiling:         haikuCanaryMaxCostUSDCeiling,
		RequestTimeoutSeconds:     b.RequestTimeoutSeconds,
	})
}

// RunHaikuCanary executes the 1-task synthetic full-chain canary once under its
// own single-use Owner approval in ~/.lumen-exp002r-haiku-canary/approval.json.
func RunHaikuCanary(ctx context.Context, canaryRoot string) (string, error) {
	account, err := user.Current()
	if err != nil || !filepath.IsAbs(account.HomeDir) {
		return "", errors.New("CANARY_OS_HOME_UNAVAILABLE")
	}
	c := haikuCanary{
		root:          filepath.Join(account.HomeDir, haikuCanaryStateDir),
		preflightRoot: filepath.Join(account.HomeDir, haikuStateDir),
		now:           time.Now,
		key:           func() string { return os.Getenv(haikuKeyEnv) },
		record:        writeExclusiveRecord,
	}
	return c.run(ctx, canaryRoot)
}

func (c haikuCanary) loadApproval() (haikuCanaryApproval, []byte, error) {
	var a haikuCanaryApproval
	info, err := os.Lstat(c.root)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		return a, nil, ErrHaikuCanaryLocked
	}
	path := filepath.Join(c.root, "approval.json")
	info, err = os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || info.Size() > 4096 {
		return a, nil, ErrHaikuCanaryLocked
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return a, nil, ErrHaikuCanaryLocked
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&a) != nil {
		return a, nil, ErrHaikuCanaryApprovalInvalid
	}
	bin, binErr := preflightExecutableSHA256()
	now := c.now()
	if a.Schema != haikuCanaryApprovalSchema || a.RiskAcceptance != haikuRiskAcceptance ||
		!preflightAuthIDPattern.MatchString(a.AuthorizationID) || !preflightAuthIDPattern.MatchString(a.PreflightAuthorizationID) ||
		binErr != nil || a.ExecutableSHA256 != bin || a.ExpectedResponseModel != haikuPreflightModel ||
		!preflightSHAPattern.MatchString(a.CanaryManifestSHA256) ||
		a.IssuedAt.IsZero() || a.ExpiresAt.IsZero() || now.Before(a.IssuedAt) || !now.Before(a.ExpiresAt) || a.ExpiresAt.Sub(a.IssuedAt) > 24*time.Hour ||
		a.MaxTokens <= 0 || a.MaxTokens > haikuCanaryMaxTokensCeiling ||
		a.MaxTokensPerBranch <= 0 || a.MaxTokensPerBranch > a.MaxTokens || a.MaxTokensPerBranch > haikuCanaryMaxBranchCeiling ||
		a.MaxCostUSD <= 0 || a.MaxCostUSD > haikuCanaryMaxCostUSDCeiling ||
		a.WorstCaseInputUSDPer1M < haikuCatalogCacheWriteUSDPer1M || a.WorstCaseOutputUSDPer1M < haikuCatalogOutputUSDPer1M {
		return a, nil, ErrHaikuCanaryApprovalInvalid
	}
	if _, err := parseStage1LiveEndpoint(a.Endpoint); err != nil {
		return a, nil, ErrHaikuCanaryApprovalInvalid
	}
	return a, b, nil
}

func (c haikuCanary) budget(a haikuCanaryApproval) (StageBudgetSpec, ProxyConfig, error) {
	b := DefaultHaikuCanaryBudgetSpec()
	b.MaxTokens, b.MaxTokensPerBranch = a.MaxTokens, a.MaxTokensPerBranch
	b.MaxCostUSD, b.WorstCaseInputUSDPer1M, b.WorstCaseOutputUSDPer1M = a.MaxCostUSD, a.WorstCaseInputUSDPer1M, a.WorstCaseOutputUSDPer1M
	if err := b.Validate(); err != nil {
		return b, ProxyConfig{}, ErrHaikuCanaryApprovalInvalid
	}
	return b, ProxyConfig{
		Open: OpenCreate, AuthorizationRef: a.AuthorizationID, AllowedModel: haikuPreflightModel,
		Stage: b.Stage, MaxRequests: b.MaxRequests, MaxRequestsPerTask: b.MaxRequestsPerTask,
		RecoveryReserveRequests: b.RecoveryReserveRequests, PreforkMaxRequests: b.PreforkMaxRequests,
		BranchMaxRequests: b.BranchMaxRequests, PreforkMaxSteps: b.PreforkMaxSteps, MaxStepsPerBranch: b.MaxStepsPerBranch,
		MaxTokens: b.MaxTokens, MaxTokensPerBranch: b.MaxTokensPerBranch, MaxCostUSD: b.MaxCostUSD,
		WorstCaseInputUSDPer1M: b.WorstCaseInputUSDPer1M, WorstCaseOutputUSDPer1M: b.WorstCaseOutputUSDPer1M,
		MaxConcurrency: 1, RequestTimeout: time.Duration(b.RequestTimeoutSeconds) * time.Second,
	}, nil
}

func (c haikuCanary) save(dir, name string, v any, key string) error {
	data, err := canonicalRecord(v)
	if err != nil {
		return err
	}
	if key != "" && bytes.Contains(data, []byte(key)) {
		return errors.New("CANARY_RECORD_WOULD_CONTAIN_CREDENTIAL")
	}
	return c.record(filepath.Join(dir, name+".json"), data)
}

func (c haikuCanary) run(ctx context.Context, canaryRoot string) (dir string, err error) {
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
		return "", ErrHaikuCanaryApprovalInvalid
	}
	idx, specs, err := LoadHaikuCanaryCorpus(canaryRoot)
	if err != nil {
		return "", ErrHaikuCanaryApprovalInvalid
	}
	manifest, err := os.ReadFile(filepath.Join(canaryRoot, "MANIFEST.sha256"))
	if err != nil || sha256Hex(manifest) != a.CanaryManifestSHA256 {
		return "", ErrHaikuCanaryApprovalInvalid
	}
	if !(haikuStage1{preflightRoot: c.preflightRoot}).preflightPassed(a.PreflightAuthorizationID, a.Endpoint, a.ExpectedResponseModel) {
		return "", ErrHaikuCanaryPreflightNotMet
	}
	// Verify OS kernel sandbox BEFORE claiming the single-use approval.
	if _, err := CurrentSandboxInfo(); err != nil {
		return "", err
	}
	claim := sha256Hex([]byte(a.AuthorizationID))
	dir = filepath.Join(c.root, claim)
	if err := os.Mkdir(dir, 0o700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return "", ErrHaikuCanaryConsumed
		}
		return "", errors.New("CANARY_CLAIM_FAILED")
	}
	if syncDir(c.root) != nil || c.save(dir, "claim", struct {
		Approval       haikuCanaryApproval `json:"approval"`
		ApprovalSHA256 string              `json:"approval_sha256"`
		ClaimedAtUTC   time.Time           `json:"claimed_at_utc"`
	}{a, sha256Hex(raw), c.now().UTC()}, "") != nil {
		return dir, errors.New("CANARY_CLAIM_NOT_DURABLE")
	}
	key := c.key()
	var canaryReport *HaikuCanaryReport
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
	cfg.RunID = "exp002r-haiku-canary-" + claim[:16]
	cfg.RegistryDir = filepath.Join(dir, "registry")
	ledgerPath := filepath.Join(dir, "ledger", "state.json")
	proxy, err := newStage1HaikuLiveProxy(a.Endpoint, key, c.roots, ledgerPath, cfg)
	if err != nil {
		return dir, err
	}
	work, err := os.MkdirTemp("", "exp002r-haiku-canary-*")
	if err != nil {
		return dir, err
	}
	defer os.RemoveAll(work)
	ctx, cancel := context.WithDeadline(ctx, a.ExpiresAt)
	defer cancel()
	runReport, runErr := runPairedForkTasks(ctx, ExecutorConfig{
		CorpusRoot:  canaryRoot,
		Proxy:       proxy,
		WorkRootDir: filepath.Join(work, "tasks"),
		Budget:      b,
		RandomSeed:  haikuCanarySeed,
	}, idx, specs, manifestCount)

	checks, failed := evaluateHaikuCanaryChecks(runReport, ledgerPath)
	verdict := CanaryVerdictFullChainPass
	if runErr != nil || len(failed) > 0 {
		verdict = CanaryVerdictIncompleteFailed
	}
	cr := HaikuCanaryReport{
		SchemaVersion:             "exp002r-haiku-canary-report-v1",
		CanaryOnlyNotFormalSample: true,
		StatisticalClaimAllowed:   false,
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
		return dir, fmt.Errorf("%w: %s", ErrHaikuCanaryChainFailed, strings.Join(failed, ","))
	}
	return dir, nil
}
