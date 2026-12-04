package exp002r

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"time"
)

// The Stage 1 live entry point. It is a separate, Owner-gated path: the generic
// StageBudgetSpec.AllowPaidNetwork switch and NewAdmissionProxy stay locked.
// A run needs (1) a single-use Owner approval in the private control directory
// that binds this executable, the endpoint, the frozen corpus manifest and the
// local budget, and (2) a PROTOCOL_PASS verdict from the Haiku preflight the
// approval names. The approval is claimed before the credential is read and is
// never reused, whatever the outcome.
const (
	haikuStage1ApprovalSchema = "exp002r-haiku-stage1-approval-v1"
	haikuStage1StateDir       = ".lumen-exp002r-haiku-stage1"
	haikuStage1Seed           = 20261203
	// Haiku 5.5 catalog rates (OMP models.yml). The local tariff applies the
	// input rate to every prompt token, cache writes included, so the approved
	// worst-case input rate must cover the cache-write rate.
	haikuCatalogCacheWriteUSDPer1M = 0.625
	haikuCatalogOutputUSDPer1M     = 2.5
)

var (
	ErrHaikuStage1Locked          = errors.New("STAGE1_LOCKED_OWNER_APPROVAL_REQUIRED")
	ErrHaikuStage1ApprovalInvalid = errors.New("STAGE1_APPROVAL_INVALID")
	ErrHaikuStage1PreflightNotMet = errors.New("STAGE1_PREFLIGHT_NOT_PASSED")
	ErrHaikuStage1Consumed        = errors.New("STAGE1_AUTHORIZATION_ALREADY_CLAIMED")
)

type haikuStage1Approval struct {
	Schema                   string    `json:"schema"`
	AuthorizationID          string    `json:"authorization_id"`
	RiskAcceptance           string    `json:"risk_acceptance"`
	ExecutableSHA256         string    `json:"executable_sha256"`
	Endpoint                 string    `json:"endpoint"`
	ExpectedResponseModel    string    `json:"expected_response_model"`
	CorpusManifestSHA256     string    `json:"corpus_manifest_sha256"`
	PreflightAuthorizationID string    `json:"preflight_authorization_id"`
	IssuedAt                 time.Time `json:"issued_at"`
	ExpiresAt                time.Time `json:"expires_at"`
	MaxTokens                int64     `json:"max_tokens"`
	MaxTokensPerBranch       int64     `json:"max_tokens_per_branch"`
	MaxCostUSD               float64   `json:"max_cost_usd"`
	WorstCaseInputUSDPer1M   float64   `json:"worst_case_input_usd_per_1m"`
	WorstCaseOutputUSDPer1M  float64   `json:"worst_case_output_usd_per_1m"`
}

type haikuStage1 struct {
	root          string // this run's private control directory
	preflightRoot string // the preflight control directory holding its verdicts
	now           func() time.Time
	key           func() string
	roots         *x509.CertPool // nil = system roots; tests inject a fixture CA
	record        func(string, []byte) error
}

// DescribeHaikuStage1 prints what an approval must bind, verifies that this
// binary was built with the real OS kernel sandbox (CGO_ENABLED=1 on macOS),
// verifies the corpus MANIFEST.sha256 (123/123), and emits a canonical
// synthetic native request JSON from this binary — without reading any
// approval, credential or network state.
func DescribeHaikuStage1(w io.Writer, corpusRoot string) error {
	executable, err := preflightExecutableSHA256()
	if err != nil {
		return err
	}
	sandboxInfo, err := CurrentSandboxInfo()
	if err != nil {
		return err
	}
	verifiedFiles, err := VerifyCorpusManifest(corpusRoot)
	if err != nil {
		return err
	}
	manifest, err := os.ReadFile(filepath.Join(corpusRoot, "MANIFEST.sha256"))
	if err != nil {
		return err
	}
	sampleReq, err := stage1HaikuSampleRequest()
	if err != nil {
		return err
	}
	b := DefaultStage1BudgetSpec()
	return json.NewEncoder(w).Encode(struct {
		Schema                string          `json:"schema"`
		Model                 string          `json:"model"`
		ModelConfig           ModelConfig     `json:"model_config"`
		ExecutableSHA256      string          `json:"executable_sha256"`
		CorpusManifestSHA256  string          `json:"corpus_manifest_sha256"`
		CorpusFilesVerified   int             `json:"corpus_files_verified"`
		SandboxInfo           SandboxInfo     `json:"sandbox_info"`
		SampleRequestSHA256   string          `json:"sample_request_sha256"`
		SampleRequestBytes    int             `json:"sample_request_bytes"`
		SampleRequestJSON     json.RawMessage `json:"sample_request_json"`
		MaxOutputTokens       int             `json:"max_output_tokens"`
		MaxRequests           int             `json:"max_requests"`
		UsableRequests        int             `json:"usable_requests"`
		PreforkMaxSteps       int             `json:"prefork_max_steps"`
		MaxStepsPerBranch     int             `json:"max_steps_per_branch"`
		RequestTimeoutSeconds int             `json:"request_timeout_seconds"`
	}{
		Schema:                haikuStage1ApprovalSchema,
		Model:                 haikuPreflightModel,
		ModelConfig:           Stage1HaikuModelConfig(),
		ExecutableSHA256:      executable,
		CorpusManifestSHA256:  sha256Hex(manifest),
		CorpusFilesVerified:   verifiedFiles,
		SandboxInfo:           sandboxInfo,
		SampleRequestSHA256:   sha256Hex(sampleReq),
		SampleRequestBytes:    len(sampleReq),
		SampleRequestJSON:     json.RawMessage(sampleReq),
		MaxOutputTokens:       haikuFixtureMaxOutput,
		MaxRequests:           b.MaxRequests,
		UsableRequests:        b.MaxRequests - b.RecoveryReserveRequests,
		PreforkMaxSteps:       b.PreforkMaxSteps,
		MaxStepsPerBranch:     b.MaxStepsPerBranch,
		RequestTimeoutSeconds: b.RequestTimeoutSeconds,
	})
}

// RunHaikuStage1 runs the frozen 20-task Stage 1 queue once against the
// approved endpoint. The credential comes only from SUB2API_API_KEY.
func RunHaikuStage1(ctx context.Context, corpusRoot string) (string, error) {
	account, err := user.Current()
	if err != nil || !filepath.IsAbs(account.HomeDir) {
		return "", errors.New("STAGE1_OS_HOME_UNAVAILABLE")
	}
	s := haikuStage1{
		root:          filepath.Join(account.HomeDir, haikuStage1StateDir),
		preflightRoot: filepath.Join(account.HomeDir, haikuStateDir),
		now:           time.Now,
		key:           func() string { return os.Getenv(haikuKeyEnv) },
		record:        writeExclusiveRecord,
	}
	return s.run(ctx, corpusRoot)
}

func (s haikuStage1) loadApproval() (haikuStage1Approval, []byte, error) {
	var a haikuStage1Approval
	info, err := os.Lstat(s.root)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		return a, nil, ErrHaikuStage1Locked
	}
	path := filepath.Join(s.root, "approval.json")
	info, err = os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || info.Size() > 4096 {
		return a, nil, ErrHaikuStage1Locked
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return a, nil, ErrHaikuStage1Locked
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&a) != nil {
		return a, nil, ErrHaikuStage1ApprovalInvalid
	}
	bin, binErr := preflightExecutableSHA256()
	now := s.now()
	if a.Schema != haikuStage1ApprovalSchema || a.RiskAcceptance != haikuRiskAcceptance ||
		!preflightAuthIDPattern.MatchString(a.AuthorizationID) || !preflightAuthIDPattern.MatchString(a.PreflightAuthorizationID) ||
		binErr != nil || a.ExecutableSHA256 != bin || a.ExpectedResponseModel != haikuPreflightModel ||
		!preflightSHAPattern.MatchString(a.CorpusManifestSHA256) ||
		a.IssuedAt.IsZero() || a.ExpiresAt.IsZero() || now.Before(a.IssuedAt) || !now.Before(a.ExpiresAt) || a.ExpiresAt.Sub(a.IssuedAt) > 24*time.Hour ||
		a.MaxTokens <= 0 || a.MaxTokensPerBranch <= 0 || a.MaxTokensPerBranch > a.MaxTokens ||
		a.WorstCaseInputUSDPer1M < haikuCatalogCacheWriteUSDPer1M || a.WorstCaseOutputUSDPer1M < haikuCatalogOutputUSDPer1M {
		return a, nil, ErrHaikuStage1ApprovalInvalid
	}
	if _, err := parseStage1LiveEndpoint(a.Endpoint); err != nil {
		return a, nil, ErrHaikuStage1ApprovalInvalid
	}
	return a, b, nil
}

// preflightPassed accepts only a PROTOCOL_PASS terminal record written by the
// preflight run of the named authorization, and only if that preflight was
// approved for the same endpoint and response model as this Stage 1 run.
func (s haikuStage1) preflightPassed(id, endpoint, model string) bool {
	dir := filepath.Join(s.preflightRoot, sha256Hex([]byte(id)))
	b, err := os.ReadFile(filepath.Join(dir, "terminal.json"))
	if err != nil {
		return false
	}
	var t struct {
		Verdict string `json:"verdict"`
	}
	if json.Unmarshal(b, &t) != nil || t.Verdict != "PROTOCOL_PASS" {
		return false
	}
	b, err = os.ReadFile(filepath.Join(dir, "claim.json"))
	if err != nil {
		return false
	}
	var c struct {
		Approval haikuApproval `json:"approval"`
	}
	return json.Unmarshal(b, &c) == nil && c.Approval.AuthorizationID == id &&
		c.Approval.Endpoint == endpoint && c.Approval.ExpectedResponseModel == model
}

func (s haikuStage1) budget(a haikuStage1Approval) (StageBudgetSpec, ProxyConfig, error) {
	b := DefaultStage1BudgetSpec()
	b.MaxTokens, b.MaxTokensPerBranch = a.MaxTokens, a.MaxTokensPerBranch
	b.MaxCostUSD, b.WorstCaseInputUSDPer1M, b.WorstCaseOutputUSDPer1M = a.MaxCostUSD, a.WorstCaseInputUSDPer1M, a.WorstCaseOutputUSDPer1M
	if err := b.Validate(); err != nil {
		return b, ProxyConfig{}, ErrHaikuStage1ApprovalInvalid
	}
	return b, ProxyConfig{Open: OpenCreate, AuthorizationRef: a.AuthorizationID, AllowedModel: haikuPreflightModel,
		Stage: b.Stage, MaxRequests: b.MaxRequests, MaxRequestsPerTask: b.MaxRequestsPerTask, RecoveryReserveRequests: b.RecoveryReserveRequests,
		PreforkMaxRequests: b.PreforkMaxRequests, BranchMaxRequests: b.BranchMaxRequests, PreforkMaxSteps: b.PreforkMaxSteps, MaxStepsPerBranch: b.MaxStepsPerBranch,
		MaxTokens: b.MaxTokens, MaxTokensPerBranch: b.MaxTokensPerBranch, MaxCostUSD: b.MaxCostUSD,
		WorstCaseInputUSDPer1M: b.WorstCaseInputUSDPer1M, WorstCaseOutputUSDPer1M: b.WorstCaseOutputUSDPer1M,
		MaxConcurrency: 1, RequestTimeout: time.Duration(b.RequestTimeoutSeconds) * time.Second}, nil
}

func (s haikuStage1) save(dir, name string, v any, key string) error {
	data, err := canonicalRecord(v)
	if err != nil {
		return err
	}
	if key != "" && bytes.Contains(data, []byte(key)) {
		return errors.New("STAGE1_RECORD_WOULD_CONTAIN_CREDENTIAL")
	}
	return s.record(filepath.Join(dir, name+".json"), data)
}

func (s haikuStage1) run(ctx context.Context, corpusRoot string) (dir string, err error) {
	a, raw, err := s.loadApproval()
	if err != nil {
		return "", err
	}
	b, cfg, err := s.budget(a)
	if err != nil {
		return "", err
	}
	manifest, err := os.ReadFile(filepath.Join(corpusRoot, "MANIFEST.sha256"))
	if err != nil || sha256Hex(manifest) != a.CorpusManifestSHA256 {
		return "", ErrHaikuStage1ApprovalInvalid
	}
	if !s.preflightPassed(a.PreflightAuthorizationID, a.Endpoint, a.ExpectedResponseModel) {
		return "", ErrHaikuStage1PreflightNotMet
	}
	// Verify the OS kernel sandbox is compiled in and available BEFORE claiming
	// the single-use Owner authorization, so a misbuilt binary (e.g. CGO_ENABLED=0)
	// can never consume an approval.
	if _, err := CurrentSandboxInfo(); err != nil {
		return "", err
	}
	claim := sha256Hex([]byte(a.AuthorizationID))
	dir = filepath.Join(s.root, claim)
	if err := os.Mkdir(dir, 0o700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return "", ErrHaikuStage1Consumed
		}
		return "", errors.New("STAGE1_CLAIM_FAILED")
	}
	if syncDir(s.root) != nil || s.save(dir, "claim", struct {
		Approval       haikuStage1Approval `json:"approval"`
		ApprovalSHA256 string              `json:"approval_sha256"`
		ClaimedAtUTC   time.Time           `json:"claimed_at_utc"`
	}{a, sha256Hex(raw), s.now().UTC()}, "") != nil {
		return dir, errors.New("STAGE1_CLAIM_NOT_DURABLE")
	}
	key := s.key()
	var report *PairedForkRunReport
	defer func() {
		t := struct {
			Verdict   string `json:"verdict"`
			Reason    string `json:"reason,omitempty"`
			RunStatus string `json:"run_status,omitempty"`
			Halted    bool   `json:"proxy_halted,omitempty"`
			HaltNote  string `json:"proxy_halt_reason,omitempty"`
		}{Verdict: "COMPLETED"}
		if err != nil {
			t.Verdict, t.Reason = "STOPPED", err.Error()
		}
		if report != nil {
			t.RunStatus, t.Halted, t.HaltNote = report.RunStatus, report.ProxyHalted, report.ProxyHaltReason
		}
		if s.save(dir, "terminal", t, key) != nil {
			err = errors.New("STAGE1_TERMINAL_NOT_DURABLE_INSPECT_LEDGER")
		}
	}()
	if len(key) < 16 || !haikuCredential.MatchString(key) {
		return dir, ErrPreflightCredentialUnavailable
	}
	cfg.RunID = "exp002r-haiku-stage1-" + claim[:16]
	cfg.RegistryDir = filepath.Join(dir, "registry")
	proxy, err := newStage1HaikuLiveProxy(a.Endpoint, key, s.roots, filepath.Join(dir, "ledger", "state.json"), cfg)
	if err != nil {
		return dir, err
	}
	work, err := os.MkdirTemp("", "exp002r-haiku-stage1-*")
	if err != nil {
		return dir, err
	}
	defer os.RemoveAll(work)
	ctx, cancel := context.WithDeadline(ctx, a.ExpiresAt)
	defer cancel()
	r, runErr := RunStage1PairedFork(ctx, ExecutorConfig{CorpusRoot: corpusRoot, Proxy: proxy,
		WorkRootDir: filepath.Join(work, "tasks"), Budget: b, RandomSeed: haikuStage1Seed})
	report = &r
	if saveErr := s.save(dir, "report", r, key); saveErr != nil {
		return dir, errors.Join(runErr, saveErr)
	}
	if runErr != nil {
		return dir, runErr
	}
	if err := r.CompletionErr(); err != nil {
		return dir, err
	}
	if !r.AllCrossArmIsolated || !r.AllPlaceboEqualBytes || r.HiddenReasoningResponses != 0 {
		return dir, errors.New("STAGE1_RUN_INVARIANT_FAILED")
	}
	return dir, nil
}
