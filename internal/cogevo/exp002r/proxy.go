package exp002r

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

const (
	FixedModelID      = "deepseek-v4.1-flash"
	MaxBodyBytes      = 2 << 20 // 2 MiB
	LocalGatewayPort  = 18080
	ActualCostUnknown = "UNKNOWN_LOCAL_PROXY_NOT_PROVIDER_BILLING"
)

var (
	ErrBudgetStateUncertain = errors.New("proxy budget state uncertain or corrupted; fail-closed")
	ErrPaidNetworkDisabled  = errors.New("AllowPaidNetwork is false; live paid provider access is blocked")
	ErrInvalidCostPolicy    = errors.New("cannot establish credible worst-case cost upper bound")
)

// ErrUntrustedUpstream means no supported metering evidence exists for the target.
var ErrUntrustedUpstream = errors.New("no trusted per-request upstream meter; provider access is blocked")

// StageBudgetSpec is the single reconciled budget authority for EXP-002-R (Owner §6/§8).
// Explicitly separates:
//  1. Local Request Hard Cap (MaxRequests + stage shares Prefork/Branch/Recovery)
//  2. Local Token Hard Cap (MaxTokens + MaxTokensPerBranch, enforced via pre-request reservation)
//  3. Provider-Reported Usage (mock observations, not billed tokens or invoices)
//  4. Actual Supplier Invoice (UNKNOWN locally; only from authorized Sub2API/provider billing records)
//  5. Conservative Worst-Case Cost Reservation (MaxCostUSD + WorstCaseInput/OutputUSDPer1M)
type StageBudgetSpec struct {
	Stage                   string  `json:"stage"`
	ForkCount               int     `json:"forkCount"`
	ForklessAllowance       int     `json:"forklessAllowance"`
	PreforkMaxSteps         int     `json:"preforkMaxSteps"`
	BranchCount             int     `json:"branchCount"`
	MaxStepsPerBranch       int     `json:"maxStepsPerBranch"`
	RecoveryTaskAllowance   int     `json:"recoveryTaskAllowance"`
	MaxRecoveryRetries      int     `json:"maxRecoveryRetries"`
	PreforkMaxRequests      int     `json:"preforkMaxRequests"`
	BranchMaxRequests       int     `json:"branchMaxRequests"`
	RecoveryReserveRequests int     `json:"recoveryReserveRequests"`
	MaxRequests             int     `json:"maxRequests"`
	MaxRequestsPerTask      int     `json:"maxRequestsPerTask"`
	MaxTokens               int64   `json:"maxTokens"`
	MaxTokensPerBranch      int64   `json:"maxTokensPerBranch"`
	MaxCostUSD              float64 `json:"maxCostUsd"`
	WorstCaseInputUSDPer1M  float64 `json:"worstCaseInputUsdPer1m"`
	WorstCaseOutputUSDPer1M float64 `json:"worstCaseOutputUsdPer1m"`
	MaxConcurrency          int     `json:"maxConcurrency"`
	TrialTimeoutSeconds     int     `json:"trialTimeoutSeconds"`
	RequestTimeoutSeconds   int     `json:"requestTimeoutSeconds"`
	AllowPaidNetwork        bool    `json:"allowPaidNetwork"`
}

// DefaultStage1BudgetSpec returns the audited Stage 1 engineering pilot budget
// (1,300 requests, 12M tokens, $15.00 conservative USD reservation cap, AllowPaidNetwork=false).
func DefaultStage1BudgetSpec() StageBudgetSpec {
	return StageBudgetSpec{
		Stage:                   "paired_fork_pilot",
		ForkCount:               20,
		ForklessAllowance:       5,
		PreforkMaxSteps:         10,
		BranchCount:             3, // silent_control, inject_hint (primary contrast), placebo_hint (secondary mechanism sensitivity)
		MaxStepsPerBranch:       15,
		RecoveryTaskAllowance:   5,
		MaxRecoveryRetries:      2,
		PreforkMaxRequests:      250,
		BranchMaxRequests:       900,
		RecoveryReserveRequests: 150,
		MaxRequests:             1300,
		MaxRequestsPerTask:      85, // 10 prefork + 3*15 branch + 2*15 recovery
		MaxTokens:               12_000_000,
		MaxTokensPerBranch:      120_000,
		MaxCostUSD:              15.00, // conservative pre-request USD reservation hard cap (2x safety margin rates)
		WorstCaseInputUSDPer1M:  0.56,  // 2x reference list price ($0.28/1M) conservative upper bound
		WorstCaseOutputUSDPer1M: 0.84,  // 2x reference list price ($0.42/1M) conservative upper bound
		MaxConcurrency:          2,
		TrialTimeoutSeconds:     900,
		RequestTimeoutSeconds:   120,
		AllowPaidNetwork:        false,
	}
}

// DefaultStage2BudgetSpec returns the Stage 2 formal study budget specification (deferred per Owner §11).
func DefaultStage2BudgetSpec() StageBudgetSpec {
	return StageBudgetSpec{
		Stage:                   "paired_fork_formal",
		ForkCount:               120,
		ForklessAllowance:       30,
		PreforkMaxSteps:         10,
		BranchCount:             3,
		MaxStepsPerBranch:       15,
		RecoveryTaskAllowance:   20,
		MaxRecoveryRetries:      2,
		PreforkMaxRequests:      1500,
		BranchMaxRequests:       5400,
		RecoveryReserveRequests: 600,
		MaxRequests:             7500,
		MaxRequestsPerTask:      85,
		MaxTokens:               72_000_000,
		MaxTokensPerBranch:      120_000,
		MaxCostUSD:              90.00,
		WorstCaseInputUSDPer1M:  0.56,
		WorstCaseOutputUSDPer1M: 0.84,
		MaxConcurrency:          2,
		TrialTimeoutSeconds:     900,
		RequestTimeoutSeconds:   120,
		AllowPaidNetwork:        false,
	}
}

// Validate enforces exact budget decomposition equality and hard safety bounds.
func (b StageBudgetSpec) Validate() error {
	if b.Stage == "" {
		return errors.New("stage is required")
	}
	if b.BranchCount < 2 || b.BranchCount > 3 {
		return fmt.Errorf("branchCount %d must be 2 or 3", b.BranchCount)
	}
	wantPrefork := (b.ForkCount + b.ForklessAllowance) * b.PreforkMaxSteps
	wantBranch := b.ForkCount * b.BranchCount * b.MaxStepsPerBranch
	wantRecovery := b.RecoveryTaskAllowance * b.MaxRecoveryRetries * b.MaxStepsPerBranch
	wantTotal := wantPrefork + wantBranch + wantRecovery
	if b.PreforkMaxRequests != wantPrefork || b.BranchMaxRequests != wantBranch ||
		b.RecoveryReserveRequests != wantRecovery || b.MaxRequests != wantTotal {
		return fmt.Errorf("budget decomposition mismatch: prefork=%d/%d branch=%d/%d recovery=%d/%d total=%d/%d",
			b.PreforkMaxRequests, wantPrefork, b.BranchMaxRequests, wantBranch,
			b.RecoveryReserveRequests, wantRecovery, b.MaxRequests, wantTotal)
	}
	if b.MaxConcurrency < 1 || b.MaxConcurrency > 2 {
		return fmt.Errorf("maxConcurrency %d must be in [1,2]", b.MaxConcurrency)
	}
	if b.MaxRecoveryRetries < 0 || b.MaxRecoveryRetries > 2 {
		return fmt.Errorf("maxRecoveryRetries %d must be in [0,2]", b.MaxRecoveryRetries)
	}
	if b.MaxTokens <= 0 || b.MaxTokensPerBranch <= 0 {
		return errors.New("maxTokens and maxTokensPerBranch must be positive")
	}
	if _, err := newLocalTariff(b.MaxCostUSD, b.WorstCaseInputUSDPer1M, b.WorstCaseOutputUSDPer1M); err != nil {
		return err
	}
	if b.TrialTimeoutSeconds <= 0 || b.TrialTimeoutSeconds > 900 {
		return fmt.Errorf("trialTimeoutSeconds %d out of (0,900]", b.TrialTimeoutSeconds)
	}
	if b.AllowPaidNetwork {
		return ErrPaidNetworkDisabled
	}
	return nil
}

// ProxyConfig configures the local request, token and synthetic cost limits.
type ProxyConfig struct {
	RunID                   string
	Stage                   string
	MaxRequests             int
	PreforkMaxRequests      int // optional stage share cap (0 = unrestricted beyond normal cap)
	BranchMaxRequests       int // optional stage share cap (0 = unrestricted beyond normal cap)
	MaxRequestsPerTask      int
	RecoveryReserveRequests int // remains unavailable to normal traffic; recovery is disabled
	MaxStepsPerBranch       int
	PreforkMaxSteps         int
	MaxRecoveryRetries      int // budget metadata only; recovery is disabled
	MaxTokens               int64
	MaxTokensPerBranch      int64
	ThinkingReserveTokens   int64   // distinct extra token cap per call, at the full output rate
	MaxCostUSD              float64 // local quota only; not a real provider spend limit
	WorstCaseInputUSDPer1M  float64
	WorstCaseOutputUSDPer1M float64
	MaxConcurrency          int
	RequestTimeout          time.Duration
	AllowedModel            string
	RejectLocalGatewayPort  bool // compatibility field; mock transports always reject the gateway port
	// Open declares whether this constructor creates a new experiment or
	// resumes an existing one (OPUS-FINAL-BUDGET-01). The zero value
	// OpenHermetic is for caller-owned hermetic fixtures only; see OpenMode.
	Open OpenMode
	// RegistryDir is the operator-held experiment registry (creation records
	// and authorization claims). It must be absolute and must not be a per-run
	// directory. Required by OpenCreate/OpenResume; forbidden with OpenHermetic.
	RegistryDir string
	// AuthorizationRef is the single-use reference that authorizes OpenCreate
	// to mint a fresh budget (mock stages pass a synthetic reference).
	AuthorizationRef string
	// SyncHook optionally overrides temporary state image Sync in tests.
	SyncHook func(f *os.File) error
}

type AdmissionProxy struct {
	mu                    sync.Mutex
	cfg                   ProxyConfig
	statePath             string
	state                 ProxyState
	meter                 MeterContract // immutable after construction
	storageFailed         bool          // once a transaction fails, never clear its restart guard
	checksum              string        // most recent durably published state, under mu
	upstream              func(*http.Request) (*http.Response, error)
	sem                   chan struct{}
	credential            string          // live Owner-approved path only: in-memory, never persisted
	expectedResponseModel string          // live DeepSeek path only: approved response.model literal
	deepseekEndpoint      *url.URL              // live/fixture DeepSeek path only: outbound endpoint for provider/openai.Client
	deepseekTransport     *http.Transport       // live/fixture DeepSeek path only: pinned TLS transport
	armEcho               *deepSeekArmEchoStore // live/fixture DeepSeek path only: in-memory, arm-isolated, non-serializable Core Echo
	inFlight              atomic.Int64
	maxInFlight           atomic.Int64
	stopped               atomic.Bool
	// localDenials maps request ID -> the proxy's own pre-dispatch refusal code
	// (OPUS-FINAL-LIFECYCLE-02). In-process harness state, never upstream bytes.
	localDenials sync.Map
}

// NewAdmissionProxy refuses unknown providers before touching the ledger or
// network, even if the supplied URL is loopback. There is no production meter.
func NewAdmissionProxy(upstreamRawURL, statePath string, cfg ProxyConfig) (*AdmissionProxy, error) {
	return nil, ErrUntrustedUpstream
}

// NewLoopbackMockAdmissionProxy is only for caller-owned hermetic fixtures that
// implement the fixture meter: at most canonical wire bytes + 32 prompt tokens,
// one completion capped by max_tokens, and at most ThinkingReserveTokens extra.
// The caller must own the listener and know its implementation. A URL or
// gateway response is not proof of trust and must never select this constructor.
func NewLoopbackMockAdmissionProxy(upstreamRawURL, statePath string, cfg ProxyConfig) (*AdmissionProxy, error) {
	return newLoopbackMockProxy(upstreamRawURL, statePath, cfg, fixtureMeter)
}

// NewLoopbackResearchMockAdmissionProxy is only for a caller-owned loopback
// listener serving MockProvider (or a hermetic test wrapper around it). It also
// covers the mock's synthetic 320 + 95*message-count prompt and 64 output count.
func NewLoopbackResearchMockAdmissionProxy(upstreamRawURL, statePath string, cfg ProxyConfig) (*AdmissionProxy, error) {
	return newLoopbackMockProxy(upstreamRawURL, statePath, cfg, researchMeter)
}

// NewInProcessMockAdmissionProxy binds the known MockProvider by type and
// invokes it once per admission without a socket or a user-controlled route.
func NewInProcessMockAdmissionProxy(mock *MockProvider, statePath string, cfg ProxyConfig) (*AdmissionProxy, error) {
	if mock == nil {
		return nil, ErrUntrustedUpstream
	}
	return newMockProxy(statePath, cfg, researchMeter, "in-process:MockProvider", func(req *http.Request) (*http.Response, error) {
		if err := req.Context().Err(); err != nil {
			return nil, err
		}
		w := httptest.NewRecorder()
		mock.ServeHTTP(w, req)
		if err := req.Context().Err(); err != nil {
			return nil, err
		}
		return w.Result(), nil
	})
}

func newLoopbackMockProxy(raw, statePath string, cfg ProxyConfig, version string) (*AdmissionProxy, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		u.RawPath != "" || (u.Path != "" && u.Path != "/" && u.Path != mockChatRoute) {
		return nil, errors.New("mock upstream requires a plain HTTP loopback endpoint")
	}
	ips, err := netip.ParseAddr(u.Hostname())
	port, portErr := strconv.Atoi(u.Port())
	if err != nil || !ips.IsLoopback() || ips.Zone() != "" || portErr != nil || port < 1 || port > 65535 || port == LocalGatewayPort {
		return nil, errors.New("mock upstream requires a numeric loopback address and a non-gateway port")
	}
	u.Host = net.JoinHostPort(ips.String(), strconv.Itoa(port))
	u.Path = mockChatRoute
	endpoint := u.String()
	dialer := &net.Dialer{}
	transport := &http.Transport{
		// One POST, one new connection, no proxy, no DNS, no retry or fallback.
		DisableKeepAlives:      true,
		DisableCompression:     true,
		MaxResponseHeaderBytes: 64 << 10,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if network != "tcp" || addr != u.Host {
				return nil, ErrUntrustedUpstream
			}
			return dialer.DialContext(ctx, network, addr)
		},
	}
	return newMockProxy(statePath, cfg, version, endpoint, func(req *http.Request) (*http.Response, error) {
		req.URL = u
		// RoundTrip never follows redirects. ServeHTTP does not attach GetBody
		// or forward idempotency headers; transport never reuses connections.
		return transport.RoundTrip(req)
	})
}

func newMockProxy(statePath string, cfg ProxyConfig, version, upstreamID string, upstream func(*http.Request) (*http.Response, error)) (*AdmissionProxy, error) {
	return openFixtureProxy(statePath, cfg, version, mockChatRoute, FixedModelID, upstreamID, upstream)
}

func openFixtureProxy(statePath string, cfg ProxyConfig, version, route, model, upstreamID string, upstream func(*http.Request) (*http.Response, error)) (*AdmissionProxy, error) {
	if cfg.AllowedModel == "" {
		cfg.AllowedModel = model
	}
	if cfg.AllowedModel != model {
		return nil, ErrUntrustedUpstream
	}
	if cfg.Stage == "" {
		cfg.Stage = DefaultStage1BudgetSpec().Stage
	}
	if cfg.Open != OpenHermetic && (cfg.RunID == "" || cfg.RegistryDir == "" || !filepath.IsAbs(cfg.RegistryDir) ||
		(cfg.Open == OpenCreate && cfg.AuthorizationRef == "")) {
		return nil, fmt.Errorf("%w: explicit create/resume requires an explicit RunID, an absolute RegistryDir and (create) an AuthorizationRef", ErrBudgetStateUncertain)
	}
	if cfg.RunID == "" {
		cfg.RunID = "exp002r-run-default"
	}
	if statePath == "" || cfg.MaxRequests <= 0 || cfg.RecoveryReserveRequests < 0 || cfg.RecoveryReserveRequests > cfg.MaxRequests ||
		cfg.PreforkMaxRequests < 0 || cfg.BranchMaxRequests < 0 || cfg.MaxRequestsPerTask < 0 ||
		cfg.MaxRecoveryRetries < 0 || cfg.MaxRecoveryRetries > 2 || cfg.ThinkingReserveTokens < 0 || cfg.ThinkingReserveTokens > 65_536 ||
		cfg.MaxConcurrency < 1 || cfg.MaxConcurrency > 2 || cfg.MaxTokens < 0 || cfg.MaxTokensPerBranch < 0 {
		return nil, errors.New("invalid mock proxy limits or missing ledger path")
	}
	if cfg.MaxTokens == 0 {
		cfg.MaxTokens = 12_000_000
	}
	if cfg.MaxTokensPerBranch == 0 {
		cfg.MaxTokensPerBranch = 120_000
	}
	if cfg.MaxCostUSD == 0 {
		cfg.MaxCostUSD = 15
		if cfg.WorstCaseInputUSDPer1M == 0 {
			cfg.WorstCaseInputUSDPer1M = 0.56
		}
		if cfg.WorstCaseOutputUSDPer1M == 0 {
			cfg.WorstCaseOutputUSDPer1M = 0.84
		}
	}
	tariff, err := newLocalTariff(cfg.MaxCostUSD, cfg.WorstCaseInputUSDPer1M, cfg.WorstCaseOutputUSDPer1M)
	if err != nil {
		return nil, err
	}
	if cfg.MaxStepsPerBranch <= 0 {
		cfg.MaxStepsPerBranch = 15
	}
	if cfg.PreforkMaxSteps <= 0 {
		cfg.PreforkMaxSteps = 10
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = 30 * time.Second
	}
	meter := MeterContract{Version: version, Model: cfg.AllowedModel, Route: route,
		InputPicosPerToken: tariff.input, OutputPicosPerToken: tariff.output, ExtraTokenMax: cfg.ThinkingReserveTokens}
	p := &AdmissionProxy{cfg: cfg, statePath: statePath, meter: meter, upstream: upstream, sem: make(chan struct{}, cfg.MaxConcurrency)}
	if err := p.openExperiment(newProxyState(cfg, meter, upstreamID, tariff.cap)); err != nil {
		return nil, err
	}
	return p, nil
}

// Stop halts new admissions and reports any failure to durably record the stop.
// Once a state transaction starts, a failed write leaves its restart guard.
func (p *AdmissionProxy) Stop(reason string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.state.OwnerStopped = true
	p.stopLocked(reason)
	return p.persistLocked()
}

func (p *AdmissionProxy) armEchoScope(taskID, branch string) string {
	return p.cfg.Stage + "/" + taskID + "/" + branch
}

// ClearArmEcho zeroes and removes all in-memory Core Echo entries for one arm.
func (p *AdmissionProxy) ClearArmEcho(taskID, branch string) {
	if p == nil || p.armEcho == nil {
		return
	}
	p.armEcho.ClearArm(p.armEchoScope(taskID, branch))
}

// ClearAllEcho zeroes and removes all in-memory Core Echo entries across all arms.
func (p *AdmissionProxy) ClearAllEcho() {
	if p == nil || p.armEcho == nil {
		return
	}
	p.armEcho.ClearAll()
}

func (p *AdmissionProxy) activeEchoArmCount() int {
	if p == nil || p.armEcho == nil {
		return 0
	}
	return p.armEcho.ActiveArmCount()
}

func (p *AdmissionProxy) activeEchoEntryCount() int {
	if p == nil || p.armEcho == nil {
		return 0
	}
	return p.armEcho.ActiveEntryCount()
}

func (p *AdmissionProxy) closeAndClearAllEcho() {
	if p == nil || p.armEcho == nil {
		return
	}
	p.armEcho.CloseAndClear()
}

func (p *AdmissionProxy) stopLocked(reason string) {
	p.stopped.Store(true)
	p.state.Halted = true
	if p.state.HaltReason == "" {
		p.state.HaltReason = reason
	}
	p.closeAndClearAllEcho()
}

// IsStopped reports whether persistent halt or mid-run Owner stop is active.
func (p *AdmissionProxy) IsStopped() bool { return p.stopped.Load() }

// MaxObservedInFlight returns the peak concurrent upstream requests observed.
func (p *AdmissionProxy) MaxObservedInFlight() int64 { return p.maxInFlight.Load() }

// StateSnapshot returns a deep copy of the ledger and local accounting.
func (p *AdmissionProxy) StateSnapshot() ProxyState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state.snapshot()
}

type parsedTag struct {
	Stage  string
	Branch string
	TaskID string
	Step   int
}

func parseExpTag(tag string) (parsedTag, error) {
	parts := strings.Split(tag, "/")
	if len(parts) != 5 || parts[0] != "exp002r" {
		return parsedTag{}, errors.New("INVALID_EXP_TAG_FORMAT")
	}
	switch parts[2] {
	case "prefork", "silent_control", "inject_hint", "placebo_hint", "recovery":
	default:
		return parsedTag{}, errors.New("INVALID_EXP_TAG_BRANCH")
	}
	if parts[3] == "" || !strings.HasPrefix(parts[4], "s") {
		return parsedTag{}, errors.New("INVALID_EXP_TAG_STEP")
	}
	step, err := strconv.Atoi(strings.TrimPrefix(parts[4], "s"))
	if err != nil || step < 1 {
		return parsedTag{}, errors.New("INVALID_EXP_TAG_STEP_NUM")
	}
	return parsedTag{Stage: parts[1], Branch: parts[2], TaskID: parts[3], Step: step}, nil
}

func writeProxyError(w http.ResponseWriter, code int, reason string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": reason, "status": code})
}

// noteLocalDenial records that the proxy itself refused reqID before any
// upstream dial. Only the executor that owns this proxy object can read it.
func (p *AdmissionProxy) noteLocalDenial(reqID, reason string) {
	if reqID = strings.TrimSpace(reqID); reqID != "" {
		p.localDenials.Store(reqID, reason)
	}
}

// LocalDenialReason reports the proxy's own pre-dispatch refusal code for
// reqID (e.g. BRANCH_TOKEN_BUDGET_EXHAUSTED, RUN_STOPPED). ok=false means the
// proxy did not refuse reqID locally: any failure then came from the upstream
// exchange. This is a structured harness-side decision, never parsed from a
// response body, and upstream headers are never relayed to the executor.
func (p *AdmissionProxy) LocalDenialReason(reqID string) (string, bool) {
	v, ok := p.localDenials.Load(reqID)
	if !ok {
		return "", false
	}
	return v.(string), true
}

func (p *AdmissionProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if p.IsStopped() {
		p.noteLocalDenial(r.Header.Get("X-Request-ID"), "RUN_STOPPED")
		writeProxyError(w, http.StatusServiceUnavailable, "RUN_STOPPED")
		return
	}
	if r.Method != http.MethodPost {
		writeProxyError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED")
		return
	}
	if r.URL.EscapedPath() != mockChatRoute || r.URL.RawQuery != "" || r.URL.ForceQuery {
		writeProxyError(w, http.StatusNotFound, "ROUTE_NOT_ALLOWED")
		return
	}
	reqID := strings.TrimSpace(r.Header.Get("X-Request-ID"))
	if reqID == "" || len(r.Header.Values("X-Request-ID")) != 1 {
		writeProxyError(w, http.StatusBadRequest, "INVALID_REQUEST_ID")
		return
	}
	expTag := strings.TrimSpace(r.Header.Get("X-Exp-Tag"))
	pt, err := parseExpTag(expTag)
	if err != nil {
		writeProxyError(w, http.StatusBadRequest, err.Error())
		return
	}
	if pt.Stage != p.cfg.Stage || len(r.Header.Values("X-Exp-Tag")) != 1 {
		writeProxyError(w, http.StatusBadRequest, "STAGE_MISMATCH")
		return
	}
	if pt.Branch == "recovery" || len(r.Header.Values("X-Recovery-Attempt")) != 0 {
		writeProxyError(w, http.StatusForbidden, "RECOVERY_DISABLED")
		return
	}
	stepLimit := p.cfg.MaxStepsPerBranch
	if pt.Branch == "prefork" {
		stepLimit = p.cfg.PreforkMaxSteps
	}
	if pt.Step > stepLimit {
		writeProxyError(w, http.StatusBadRequest, "STEP_OUT_OF_RANGE")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, MaxBodyBytes+1))
	if err != nil {
		writeProxyError(w, http.StatusBadRequest, "BODY_READ_FAILED")
		return
	}
	if len(raw) > MaxBodyBytes {
		writeProxyError(w, http.StatusRequestEntityTooLarge, "REQUEST_BODY_TOO_LARGE")
		return
	}
	meter := p.meter
	var canonical []byte
	var bound TokenBounds
	var deepSeekReqEcho []protocol.Echo
	defer func() {
		clearEchoSlice(deepSeekReqEcho)
	}()
	armScope := pt.Stage + "/" + pt.TaskID + "/" + pt.Branch
	if isHaikuMessagesMeter(meter.Version) {
		canonical, bound, err = buildStage1HaikuRequest(raw, meter)
	} else if isDeepSeekOpenAIMeter(meter.Version) {
		if p.armEcho != nil {
			var parsed OpenAIChatRequest
			if json.Unmarshal(raw, &parsed) == nil {
				deepSeekReqEcho = p.armEcho.BuildRequestEcho(armScope, parsed.Messages)
			}
		}
		canonical, bound, err = buildStage1DeepSeekRequestWithEcho(raw, meter, deepSeekReqEcho)
	} else {
		canonical, bound, err = meter.request(raw)
	}
	if err != nil {
		code := http.StatusBadRequest
		if err.Error() == "MODEL_LOCK_VIOLATION" {
			code = http.StatusForbidden
		}
		writeProxyError(w, code, err.Error())
		return
	}
	tokens, tokenOK := sumTokens(bound.Input, bound.Output, bound.Extra)
	cost, costOK := meter.cost(bound.Input, bound.Output, bound.Extra)
	if !tokenOK || !costOK {
		writeProxyError(w, http.StatusServiceUnavailable, "UNPROVEN_REQUEST_MAXIMUM")
		return
	}
	select {
	case p.sem <- struct{}{}:
		defer func() { <-p.sem }()
	case <-r.Context().Done():
		writeProxyError(w, http.StatusServiceUnavailable, "REQUEST_CANCELED")
		return
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	entry := LedgerEntry{TimestampUTC: now, RequestID: reqID, ExpTag: expTag, Stage: pt.Stage, Branch: pt.Branch, TaskID: pt.TaskID, Step: pt.Step,
		Model: meter.Model, Status: ledgerInFlight, Bounds: bound, ReservedTokens: tokens, ReservedCostPicos: cost, ReservedCostUSD: dollars(cost)}
	idx, code, reason := p.reserve(entry)
	if code != 0 {
		p.noteLocalDenial(reqID, reason)
		writeProxyError(w, code, reason)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), p.cfg.RequestTimeout)
	defer cancel()
	upReq := (&http.Request{Method: http.MethodPost, URL: &url.URL{Path: meter.Route},
		Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(canonical)), ContentLength: int64(len(canonical))}).WithContext(ctx)
	upReq.Header.Set("Content-Type", "application/json")
	upReq.Header.Set("X-Request-ID", reqID)
	upReq.Header.Set("X-Exp-Tag", expTag)
	if p.IsStopped() {
		p.uncertain(idx, 0, "STOPPED_BEFORE_UPSTREAM")
		p.noteLocalDenial(reqID, "RUN_STOPPED")
		writeProxyError(w, http.StatusServiceUnavailable, "RUN_STOPPED")
		return
	}
	cur := p.inFlight.Add(1)
	for old := p.maxInFlight.Load(); cur > old && !p.maxInFlight.CompareAndSwap(old, cur); old = p.maxInFlight.Load() {
	}
	defer p.inFlight.Add(-1)
	if isDeepSeekOpenAIMeter(meter.Version) && p.deepseekEndpoint != nil && p.deepseekTransport != nil {
		p.serveDeepSeekViaCoreProvider(ctx, w, idx, canonical, reqID, expTag, armScope, deepSeekReqEcho, meter)
		return
	}
	resp, err := p.upstream(upReq)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err) {
			p.uncertain(idx, 0, "TIMEOUT_BILLING_UNCONFIRMED")
			writeProxyError(w, http.StatusGatewayTimeout, "UPSTREAM_TIMEOUT")
			return
		}
		p.uncertain(idx, 0, "UPSTREAM_TRANSPORT_ERROR_BILLING_UNCONFIRMED")
		writeProxyError(w, http.StatusBadGateway, "UPSTREAM_ERROR")
		return
	}
	defer resp.Body.Close()
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") || resp.StatusCode == http.StatusSwitchingProtocols {
		p.uncertain(idx, resp.StatusCode, "STREAMING_USAGE_UNSUPPORTED")
		writeProxyError(w, http.StatusBadGateway, "STREAMING_USAGE_UNSUPPORTED")
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBodyBytes+1))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err) {
			p.uncertain(idx, resp.StatusCode, "TIMEOUT_BILLING_UNCONFIRMED")
			writeProxyError(w, http.StatusGatewayTimeout, "UPSTREAM_TIMEOUT")
			return
		}
		p.uncertain(idx, resp.StatusCode, "UPSTREAM_INCOMPLETE_RESPONSE")
		writeProxyError(w, http.StatusBadGateway, "UPSTREAM_INCOMPLETE_RESPONSE")
		return
	}
	if len(body) > MaxBodyBytes {
		p.uncertain(idx, resp.StatusCode, "UPSTREAM_RESPONSE_OVERSIZED")
		writeProxyError(w, http.StatusBadGateway, "UPSTREAM_RESPONSE_OVERSIZED")
		return
	}
	if isHaikuMessagesMeter(meter.Version) {
		var usage *ProviderUsage
		body, usage, err = projectStage1HaikuResponse(resp.StatusCode, resp.Header.Get("Content-Type"), body, meter.Model, p.credential)
		if errors.Is(err, errHaikuContent) && usage != nil {
			// Billing is confirmed (HTTP 200, right model, valid usage): settle
			// it together with the content-free fixed-enum fault code, then fail
			// only this arm. Overrun and persistence rules still apply inside
			// finalizeWithFault.
			if code, reason := p.finalizeWithFault(idx, resp.StatusCode, *usage, extractHaikuContentFault(err)); code != 0 {
				writeProxyError(w, code, reason)
				return
			}
			writeProxyError(w, http.StatusBadGateway, err.Error())
			return
		}
		if err != nil {
			p.stopHaikuResponse(idx, resp.StatusCode, usage, err.Error())
			writeProxyError(w, http.StatusBadGateway, err.Error())
			return
		}
		if code, reason := p.finalize(idx, resp.StatusCode, *usage); code != 0 {
			writeProxyError(w, code, reason)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
		return
	}
	if isDeepSeekOpenAIMeter(meter.Version) {
		var usage *ProviderUsage
		expectedModel := p.expectedResponseModel
		if expectedModel == "" {
			expectedModel = meter.Model
		}
		body, usage, err = projectStage1DeepSeekResponse(resp.StatusCode, resp.Header.Get("Content-Type"), body, expectedModel, meter.Model, p.credential)
		if errors.Is(err, errDeepSeekContent) && usage != nil {
			if code, reason := p.finalizeWithFault(idx, resp.StatusCode, *usage, extractDeepSeekContentFault(err)); code != 0 {
				writeProxyError(w, code, reason)
				return
			}
			writeProxyError(w, http.StatusBadGateway, err.Error())
			return
		}
		if err != nil {
			p.stopHaikuResponse(idx, resp.StatusCode, usage, err.Error())
			writeProxyError(w, http.StatusBadGateway, err.Error())
			return
		}
		if code, reason := p.finalize(idx, resp.StatusCode, *usage); code != 0 {
			writeProxyError(w, code, reason)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
		return
	}
	success := resp.StatusCode >= 200 && resp.StatusCode < 300
	usage, err := meter.usage(body, success)
	if err != nil {
		p.uncertain(idx, resp.StatusCode, err.Error())
		writeProxyError(w, http.StatusBadGateway, err.Error())
		return
	}
	if code, reason := p.finalize(idx, resp.StatusCode, usage); code != 0 {
		writeProxyError(w, code, reason)
		return
	}
	if !success {
		code := resp.StatusCode
		if code < 400 || code > 599 {
			code = http.StatusBadGateway
		}
		writeProxyError(w, code, "UPSTREAM_ERROR")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(body)
}

func (p *AdmissionProxy) serveDeepSeekViaCoreProvider(ctx context.Context, w http.ResponseWriter, idx int, canonical []byte, reqID, expTag, armScope string, reqEcho []protocol.Echo, meter MeterContract) {
	var in OpenAIChatRequest
	if err := json.Unmarshal(canonical, &in); err != nil {
		p.uncertain(idx, 0, "INVALID_DEEPSEEK_CANONICAL_REQUEST")
		writeProxyError(w, http.StatusBadGateway, "INVALID_DEEPSEEK_CANONICAL_REQUEST")
		return
	}
	expectedModel := p.expectedResponseModel
	if expectedModel == "" {
		expectedModel = meter.Model
	}
	res, err := executeDeepSeekViaCoreProvider(
		ctx,
		p.deepseekEndpoint,
		p.deepseekTransport,
		p.credential,
		expectedModel,
		meter.Model,
		reqID,
		expTag,
		in,
		reqEcho,
		StandardToolNames(),
		0, // proxy finalize enforces Bounds.Output with ledgerOverrun semantics
		p.cfg.RequestTimeout,
	)
	defer clearProtocolEcho(&res.Echo)
	if errors.Is(err, errDeepSeekContent) && res.Usage != nil {
		if p.armEcho != nil {
			p.armEcho.ClearArm(armScope)
		}
		if code, reason := p.finalizeWithFault(idx, res.HTTPStatus, *res.Usage, extractDeepSeekContentFault(err)); code != 0 {
			writeProxyError(w, code, reason)
			return
		}
		writeProxyError(w, http.StatusBadGateway, err.Error())
		return
	}
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err) {
			p.uncertain(idx, res.HTTPStatus, "TIMEOUT_BILLING_UNCONFIRMED")
			writeProxyError(w, http.StatusGatewayTimeout, "UPSTREAM_TIMEOUT")
			return
		}
		if res.HTTPStatus == 0 {
			p.uncertain(idx, 0, "UPSTREAM_TRANSPORT_ERROR_BILLING_UNCONFIRMED")
			writeProxyError(w, http.StatusBadGateway, "UPSTREAM_ERROR")
			return
		}
		p.stopHaikuResponse(idx, res.HTTPStatus, res.Usage, err.Error())
		writeProxyError(w, http.StatusBadGateway, err.Error())
		return
	}
	if code, reason := p.finalize(idx, res.HTTPStatus, *res.Usage); code != 0 {
		writeProxyError(w, code, reason)
		return
	}
	if p.armEcho != nil {
		p.mu.Lock()
		if !p.stopped.Load() && !p.state.Halted {
			if len(res.Message.ToolCalls) > 0 && !res.Echo.IsZero() {
				p.armEcho.Store(armScope, len(in.Messages), res.Message, res.Echo)
			} else if len(res.Message.ToolCalls) == 0 {
				p.armEcho.ClearArm(armScope)
			}
		}
		p.mu.Unlock()
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(res.ProjectedBody)
}
