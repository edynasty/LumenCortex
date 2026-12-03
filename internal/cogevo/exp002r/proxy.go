package exp002r

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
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
)

// StageBudgetSpec is the single reconciled budget authority for EXP-002-R (Owner §8).
// Request budget, Token budget, and Provider USD billing are tracked strictly separately.
type StageBudgetSpec struct {
	Stage                   string `json:"stage"`
	ForkCount               int    `json:"forkCount"`
	ForklessAllowance       int    `json:"forklessAllowance"`
	PreforkMaxSteps         int    `json:"preforkMaxSteps"`
	BranchCount             int    `json:"branchCount"`
	MaxStepsPerBranch       int    `json:"maxStepsPerBranch"`
	RecoveryTaskAllowance   int    `json:"recoveryTaskAllowance"`
	MaxRecoveryRetries      int    `json:"maxRecoveryRetries"`
	PreforkMaxRequests      int    `json:"preforkMaxRequests"`
	BranchMaxRequests       int    `json:"branchMaxRequests"`
	RecoveryReserveRequests int    `json:"recoveryReserveRequests"`
	MaxRequests             int    `json:"maxRequests"`
	MaxRequestsPerTask      int    `json:"maxRequestsPerTask"`
	MaxTokens               int64  `json:"maxTokens"`
	MaxTokensPerBranch      int64  `json:"maxTokensPerBranch"`
	MaxConcurrency          int    `json:"maxConcurrency"`
	TrialTimeoutSeconds     int    `json:"trialTimeoutSeconds"`
	RequestTimeoutSeconds   int    `json:"requestTimeoutSeconds"`
	AllowPaidNetwork        bool   `json:"allowPaidNetwork"`
}

// DefaultStage1BudgetSpec returns the audited Stage 1 engineering pilot budget (1,300 requests, 12M tokens, AllowPaidNetwork=false).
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
		MaxConcurrency:          2,
		TrialTimeoutSeconds:     900,
		RequestTimeoutSeconds:   120,
		AllowPaidNetwork:        false,
	}
}

// DefaultStage2BudgetSpec returns the audited Stage 2 formal study budget (7,500 requests, 72M tokens, AllowPaidNetwork=false).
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
	if b.TrialTimeoutSeconds <= 0 || b.TrialTimeoutSeconds > 900 {
		return fmt.Errorf("trialTimeoutSeconds %d out of (0,900]", b.TrialTimeoutSeconds)
	}
	if b.AllowPaidNetwork {
		return ErrPaidNetworkDisabled
	}
	return nil
}

// ProxyConfig configures the fail-closed local AdmissionProxy with separate Request & Token budgets.
type ProxyConfig struct {
	Stage                   string
	MaxRequests             int
	MaxRequestsPerTask      int
	RecoveryReserveRequests int
	MaxStepsPerBranch       int
	PreforkMaxSteps         int
	MaxRecoveryRetries      int
	MaxTokens               int64
	MaxTokensPerBranch      int64
	MaxConcurrency          int
	RequestTimeout          time.Duration
	AllowedModel            string
	RejectLocalGatewayPort  bool
	// SyncHook optionally overrides file.Sync() in tests to deterministically inject EIO fsync failures.
	SyncHook func(f *os.File) error
}

// LedgerEntry records one durably persisted admission event.
// Lifecycle: written as status="in_flight" BEFORE forwarding to upstream, then finalized to
// "completed" or "upstream_error". Any "in_flight" entry found on restart triggers fail-closed!
type LedgerEntry struct {
	Seq              int    `json:"seq"`
	TimestampUTC     string `json:"timestampUtc"`
	RequestID        string `json:"requestId"`
	ExpTag           string `json:"expTag"`
	Stage            string `json:"stage"`
	Branch           string `json:"branch"`
	TaskID           string `json:"taskId"`
	Step             int    `json:"step"`
	RecoveryAttempt  int    `json:"recoveryAttempt,omitempty"`
	Model            string `json:"model"`
	Status           string `json:"status"` // "in_flight" | "completed" | "upstream_error"
	UpstreamStatus   int    `json:"upstreamStatus"`
	PromptTokens     int64  `json:"promptTokens"`
	CachedTokens     int64  `json:"cachedTokens"`
	CompletionTokens int64  `json:"completionTokens"`
	TotalTokens      int64  `json:"totalTokens"`
}

// ProxyState is the durably persisted state of AdmissionProxy.
type ProxyState struct {
	Stage                   string           `json:"stage"`
	MaxRequests             int              `json:"maxRequests"`
	MaxRequestsPerTask      int              `json:"maxRequestsPerTask"`
	RecoveryReserveRequests int              `json:"recoveryReserveRequests"`
	MaxStepsPerBranch       int              `json:"maxStepsPerBranch"`
	PreforkMaxSteps         int              `json:"preforkMaxSteps"`
	MaxRecoveryRetries      int              `json:"maxRecoveryRetries"`
	MaxTokens               int64            `json:"maxTokens"`
	MaxTokensPerBranch      int64            `json:"maxTokensPerBranch"`
	NextSeq                 int              `json:"nextSeq"`
	TotalForwarded          int              `json:"totalForwarded"`
	NormalForwarded         int              `json:"normalForwarded"`
	RecoveryForwarded       int              `json:"recoveryForwarded"`
	TotalPromptTokens       int64            `json:"totalPromptTokens"`
	TotalCachedTokens       int64            `json:"totalCachedTokens"`
	TotalCompletionTokens   int64            `json:"totalCompletionTokens"`
	TotalTokens             int64            `json:"totalTokens"`
	ActualCostStatus        string           `json:"actualCostStatus"`
	SeenRequestIDs          map[string]bool  `json:"seenRequestIds"`
	BranchSteps             map[string]int   `json:"branchSteps"`
	BranchTokens            map[string]int64 `json:"branchTokens"`
	TaskRequests            map[string]int   `json:"taskRequests"`
	TaskRecoveryRetries     map[string]int   `json:"taskRecoveryRetries"`
	RecoveryAttemptSteps    map[string]int   `json:"recoveryAttemptSteps"`
	Ledger                  []LedgerEntry    `json:"ledger"`
}

// AdmissionProxy enforces all 14 budget, model-lock, network-isolation, crash-recovery, and
// fail-closed persistence gates for EXP-002-R (Owner §8).
type AdmissionProxy struct {
	mu          sync.Mutex
	cfg         ProxyConfig
	upstreamURL *url.URL
	statePath   string
	state       ProxyState
	client      *http.Client
	sem         chan struct{}
	inFlight    atomic.Int64
	maxInFlight atomic.Int64
	stopped     atomic.Bool
	stopReason  string
}

// NewAdmissionProxy creates a fail-closed loopback-only AdmissionProxy.
func NewAdmissionProxy(upstreamRawURL, statePath string, cfg ProxyConfig) (*AdmissionProxy, error) {
	if cfg.AllowedModel == "" {
		cfg.AllowedModel = FixedModelID
	}
	if cfg.Stage == "" {
		cfg.Stage = "paired_fork_pilot"
	}
	if cfg.MaxRequests <= 0 {
		return nil, errors.New("maxRequests must be > 0")
	}
	if cfg.MaxTokens <= 0 {
		cfg.MaxTokens = 12_000_000
	}
	if cfg.MaxTokensPerBranch <= 0 {
		cfg.MaxTokensPerBranch = 120_000
	}
	if cfg.MaxConcurrency < 1 || cfg.MaxConcurrency > 2 {
		return nil, fmt.Errorf("maxConcurrency %d must be in [1,2]", cfg.MaxConcurrency)
	}
	if cfg.MaxStepsPerBranch <= 0 {
		cfg.MaxStepsPerBranch = 15
	}
	if cfg.PreforkMaxSteps <= 0 {
		cfg.PreforkMaxSteps = 10
	}
	if cfg.MaxRecoveryRetries < 0 || cfg.MaxRecoveryRetries > 2 {
		return nil, fmt.Errorf("maxRecoveryRetries %d must be in [0,2]", cfg.MaxRecoveryRetries)
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = 30 * time.Second
	}

	u, err := validateLoopbackTarget(upstreamRawURL, cfg.RejectLocalGatewayPort)
	if err != nil {
		return nil, err
	}

	p := &AdmissionProxy{
		cfg:         cfg,
		upstreamURL: u,
		statePath:   statePath,
		sem:         make(chan struct{}, cfg.MaxConcurrency),
	}

	dialer := &net.Dialer{Timeout: 5 * time.Second}
	p.client = &http.Client{
		Timeout: cfg.RequestTimeout,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				host, portStr, splitErr := net.SplitHostPort(addr)
				if splitErr != nil {
					return nil, fmt.Errorf("blocked dial target %q: %w", addr, splitErr)
				}
				portNum, portErr := parseStrictPort(portStr)
				if portErr != nil {
					return nil, fmt.Errorf("blocked invalid port %q: %w", portStr, portErr)
				}
				if cfg.RejectLocalGatewayPort && portNum == LocalGatewayPort {
					return nil, fmt.Errorf("blocked local gateway port :%d", LocalGatewayPort)
				}
				ips, resErr := net.DefaultResolver.LookupIPAddr(ctx, host)
				if resErr != nil {
					return nil, fmt.Errorf("blocked unresolvable host %q: %w", host, resErr)
				}
				for _, ip := range ips {
					if !ip.IP.IsLoopback() {
						return nil, fmt.Errorf("blocked non-loopback IP %s for host %s", ip.IP.String(), host)
					}
				}
				return dialer.DialContext(ctx, network, addr)
			},
		},
	}

	if err := p.loadOrInitState(); err != nil {
		return nil, err
	}
	return p, nil
}

func parseStrictPort(portStr string) (int, error) {
	p, err := strconv.Atoi(portStr)
	if err != nil || p < 1 || p > 65535 {
		return 0, fmt.Errorf("invalid port %q", portStr)
	}
	return p, nil
}

func validateLoopbackTarget(raw string, rejectGatewayPort bool) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid upstream URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("unsupported scheme %q", u.Scheme)
	}
	host := u.Hostname()
	if host != "localhost" {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return nil, fmt.Errorf("offline proxy only allows loopback hosts, got %q", host)
		}
	}
	if portStr := u.Port(); portStr != "" {
		portNum, err := parseStrictPort(portStr)
		if err != nil {
			return nil, err
		}
		if rejectGatewayPort && portNum == LocalGatewayPort {
			return nil, fmt.Errorf("blocked local gateway port :%d (%q)", LocalGatewayPort, portStr)
		}
	}
	return u, nil
}

func (p *AdmissionProxy) loadOrInitState() error {
	// Fail closed if an orphaned temp file exists alongside missing/stale state (abnormal crash indicator).
	if _, tmpErr := os.Stat(p.statePath + ".tmp"); tmpErr == nil {
		return fmt.Errorf("%w: orphaned temp state file %s.tmp detected from abnormal exit", ErrBudgetStateUncertain, p.statePath)
	}

	raw, err := os.ReadFile(p.statePath)
	if errors.Is(err, os.ErrNotExist) {
		p.state = ProxyState{
			Stage:                   p.cfg.Stage,
			MaxRequests:             p.cfg.MaxRequests,
			MaxRequestsPerTask:      p.cfg.MaxRequestsPerTask,
			RecoveryReserveRequests: p.cfg.RecoveryReserveRequests,
			MaxStepsPerBranch:       p.cfg.MaxStepsPerBranch,
			PreforkMaxSteps:         p.cfg.PreforkMaxSteps,
			MaxRecoveryRetries:      p.cfg.MaxRecoveryRetries,
			MaxTokens:               p.cfg.MaxTokens,
			MaxTokensPerBranch:      p.cfg.MaxTokensPerBranch,
			ActualCostStatus:        ActualCostUnknown,
			SeenRequestIDs:          map[string]bool{},
			BranchSteps:             map[string]int{},
			BranchTokens:            map[string]int64{},
			TaskRequests:            map[string]int{},
			TaskRecoveryRetries:     map[string]int{},
			RecoveryAttemptSteps:    map[string]int{},
			Ledger:                  []LedgerEntry{},
		}
		return p.persistLocked()
	}
	if err != nil {
		return fmt.Errorf("%w: read state: %v", ErrBudgetStateUncertain, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return fmt.Errorf("%w: empty state file %s", ErrBudgetStateUncertain, p.statePath)
	}
	var st ProxyState
	if err := json.Unmarshal(raw, &st); err != nil {
		return fmt.Errorf("%w: corrupt state file %s: %v", ErrBudgetStateUncertain, p.statePath, err)
	}
	if st.Stage != p.cfg.Stage {
		return fmt.Errorf("%w: stage mismatch persisted=%q config=%q", ErrBudgetStateUncertain, st.Stage, p.cfg.Stage)
	}
	// Never allow restart to raise caps above persisted caps!
	if st.MaxRequests > 0 && p.cfg.MaxRequests > st.MaxRequests {
		return fmt.Errorf("%w: cannot raise maxRequests across restart (%d -> %d)", ErrBudgetStateUncertain, st.MaxRequests, p.cfg.MaxRequests)
	}
	if st.MaxTokens > 0 && p.cfg.MaxTokens > st.MaxTokens {
		return fmt.Errorf("%w: cannot raise maxTokens across restart (%d -> %d)", ErrBudgetStateUncertain, st.MaxTokens, p.cfg.MaxTokens)
	}
	// Abnormal crash detection: any unresolved in_flight entry means budget/upstream state is uncertain -> fail closed!
	for _, entry := range st.Ledger {
		if entry.Status == "in_flight" {
			return fmt.Errorf("%w: unresolved in_flight request seq=%d id=%s from abnormal proxy exit", ErrBudgetStateUncertain, entry.Seq, entry.RequestID)
		}
	}
	if st.SeenRequestIDs == nil {
		st.SeenRequestIDs = map[string]bool{}
	}
	if st.BranchSteps == nil {
		st.BranchSteps = map[string]int{}
	}
	if st.BranchTokens == nil {
		st.BranchTokens = map[string]int64{}
	}
	if st.TaskRequests == nil {
		st.TaskRequests = map[string]int{}
	}
	if st.TaskRecoveryRetries == nil {
		st.TaskRecoveryRetries = map[string]int{}
	}
	if st.RecoveryAttemptSteps == nil {
		st.RecoveryAttemptSteps = map[string]int{}
	}
	st.ActualCostStatus = ActualCostUnknown
	p.state = st
	return nil
}

func (p *AdmissionProxy) persistLocked() error {
	if err := os.MkdirAll(filepath.Dir(p.statePath), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(p.state, "", "  ")
	if err != nil {
		return err
	}
	tmp := p.statePath + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(raw, '\n')); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	var syncErr error
	if p.cfg.SyncHook != nil {
		syncErr = p.cfg.SyncHook(f)
	} else {
		syncErr = f.Sync()
	}
	if syncErr != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return syncErr
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, p.statePath)
}

// Stop triggers immediate fail-closed mid-run halt on all subsequent proxy requests (Owner §8 gate #14).
func (p *AdmissionProxy) Stop(reason string) {
	p.mu.Lock()
	if p.stopReason == "" {
		p.stopReason = reason
	}
	p.stopped.Store(true)
	p.mu.Unlock()
}

// IsStopped reports whether mid-run stop has been activated.
func (p *AdmissionProxy) IsStopped() bool {
	return p.stopped.Load()
}

// MaxObservedInFlight returns the peak concurrent upstream requests observed.
func (p *AdmissionProxy) MaxObservedInFlight() int64 {
	return p.maxInFlight.Load()
}

// StateSnapshot returns a full deep copy of proxy state (including RecoveryAttemptSteps, BranchTokens, TaskRequests).
func (p *AdmissionProxy) StateSnapshot() ProxyState {
	p.mu.Lock()
	defer p.mu.Unlock()
	cp := p.state
	cp.Ledger = slices.Clone(p.state.Ledger)
	cp.SeenRequestIDs = maps.Clone(p.state.SeenRequestIDs)
	cp.BranchSteps = maps.Clone(p.state.BranchSteps)
	cp.BranchTokens = maps.Clone(p.state.BranchTokens)
	cp.TaskRequests = maps.Clone(p.state.TaskRequests)
	cp.TaskRecoveryRetries = maps.Clone(p.state.TaskRecoveryRetries)
	cp.RecoveryAttemptSteps = maps.Clone(p.state.RecoveryAttemptSteps)
	return cp
}

type parsedTag struct {
	Stage  string
	Branch string
	TaskID string
	Step   int
}

func parseExpTag(tag string) (parsedTag, error) {
	parts := strings.Split(strings.TrimSpace(tag), "/")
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

// parseStrictModelBody rejects duplicate/case-folded keys and returns canonical JSON bytes.
func parseStrictModelBody(raw []byte) (model string, canonical []byte, err error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return "", nil, errors.New("INVALID_JSON_BODY")
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return "", nil, errors.New("JSON_BODY_MUST_BE_OBJECT")
	}
	obj := make(map[string]any)
	seenLower := make(map[string]string)
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return "", nil, errors.New("INVALID_JSON_KEY")
		}
		key, ok := kt.(string)
		if !ok {
			return "", nil, errors.New("NON_STRING_JSON_KEY")
		}
		lk := strings.ToLower(key)
		if prev, dup := seenLower[lk]; dup {
			return "", nil, fmt.Errorf("DUPLICATE_OR_CASE_COLLIDING_KEY:%s:%s", prev, key)
		}
		seenLower[lk] = key
		var val any
		if err := dec.Decode(&val); err != nil {
			return "", nil, errors.New("INVALID_JSON_VALUE")
		}
		obj[key] = val
	}
	if _, err := dec.Token(); err != nil {
		return "", nil, errors.New("TRUNCATED_JSON_OBJECT")
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return "", nil, errors.New("TRAILING_JSON_DATA")
	}
	mv, ok := obj["model"]
	if !ok {
		return "", nil, errors.New("MISSING_MODEL_FIELD")
	}
	ms, ok := mv.(string)
	if !ok || strings.TrimSpace(ms) == "" {
		return "", nil, errors.New("INVALID_MODEL_FIELD")
	}
	canon, err := json.Marshal(obj)
	if err != nil {
		return "", nil, err
	}
	return ms, canon, nil
}

func writeProxyError(w http.ResponseWriter, code int, reason string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": reason, "status": code})
}

func (p *AdmissionProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if p.stopped.Load() {
		writeProxyError(w, http.StatusServiceUnavailable, "RUN_STOPPED")
		return
	}
	if r.Method != http.MethodPost {
		writeProxyError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED")
		return
	}
	reqID := strings.TrimSpace(r.Header.Get("X-Request-ID"))
	if reqID == "" {
		writeProxyError(w, http.StatusBadRequest, "MISSING_REQUEST_ID")
		return
	}
	expTag := strings.TrimSpace(r.Header.Get("X-Exp-Tag"))
	pt, err := parseExpTag(expTag)
	if err != nil {
		writeProxyError(w, http.StatusBadRequest, err.Error())
		return
	}
	if pt.Stage != p.cfg.Stage {
		writeProxyError(w, http.StatusBadRequest, "STAGE_MISMATCH")
		return
	}

	// Enforce nominal step range BEFORE budget reservation.
	if pt.Branch == "prefork" && pt.Step > p.cfg.PreforkMaxSteps {
		writeProxyError(w, http.StatusBadRequest, "STEP_OUT_OF_RANGE")
		return
	}
	if pt.Branch != "prefork" && pt.Step > p.cfg.MaxStepsPerBranch {
		writeProxyError(w, http.StatusBadRequest, "STEP_OUT_OF_RANGE")
		return
	}

	recoveryAttempt := 0
	if pt.Branch == "recovery" {
		attStr := strings.TrimSpace(r.Header.Get("X-Recovery-Attempt"))
		att, attErr := strconv.Atoi(attStr)
		if attErr != nil || att < 1 || att > p.cfg.MaxRecoveryRetries {
			writeProxyError(w, http.StatusBadRequest, "INVALID_RECOVERY_ATTEMPT")
			return
		}
		recoveryAttempt = att
	}

	limited := io.LimitReader(r.Body, MaxBodyBytes+1)
	rawBody, err := io.ReadAll(limited)
	if err != nil {
		writeProxyError(w, http.StatusBadRequest, "BODY_READ_FAILED")
		return
	}
	if len(rawBody) > MaxBodyBytes {
		writeProxyError(w, http.StatusRequestEntityTooLarge, "REQUEST_BODY_TOO_LARGE")
		return
	}
	model, canonicalBody, err := parseStrictModelBody(rawBody)
	if err != nil {
		writeProxyError(w, http.StatusBadRequest, err.Error())
		return
	}
	if model != p.cfg.AllowedModel {
		writeProxyError(w, http.StatusForbidden, "MODEL_LOCK_VIOLATION")
		return
	}

	// Acquire bounded concurrency slot (respecting request context cancellation / stop).
	select {
	case p.sem <- struct{}{}:
		defer func() { <-p.sem }()
	case <-r.Context().Done():
		writeProxyError(w, http.StatusServiceUnavailable, "REQUEST_CANCELED")
		return
	}

	// Re-check stop after acquiring slot.
	if p.stopped.Load() {
		writeProxyError(w, http.StatusServiceUnavailable, "RUN_STOPPED")
		return
	}

	// Reserve request + token + step gates atomically and persist "in_flight" BEFORE dialing upstream!
	branchKey := fmt.Sprintf("%s/%s/%s", pt.Stage, pt.Branch, pt.TaskID)
	recAttKey := fmt.Sprintf("%s/%s/attempt:%d", pt.Stage, pt.TaskID, recoveryAttempt)

	p.mu.Lock()
	if p.stopped.Load() {
		p.mu.Unlock()
		writeProxyError(w, http.StatusServiceUnavailable, "RUN_STOPPED")
		return
	}
	if p.state.SeenRequestIDs[reqID] {
		p.mu.Unlock()
		writeProxyError(w, http.StatusConflict, "DUPLICATE_REQUEST_ID")
		return
	}
	if p.state.TotalForwarded >= p.state.MaxRequests {
		p.mu.Unlock()
		writeProxyError(w, http.StatusTooManyRequests, "REQUEST_BUDGET_EXHAUSTED")
		return
	}
	if p.state.TotalTokens >= p.state.MaxTokens {
		p.mu.Unlock()
		writeProxyError(w, http.StatusTooManyRequests, "TOKEN_BUDGET_EXHAUSTED")
		return
	}
	if p.state.MaxTokensPerBranch > 0 && p.state.BranchTokens[branchKey] >= p.state.MaxTokensPerBranch {
		p.mu.Unlock()
		writeProxyError(w, http.StatusTooManyRequests, "BRANCH_TOKEN_BUDGET_EXHAUSTED")
		return
	}
	if p.state.MaxRequestsPerTask > 0 && p.state.TaskRequests[pt.TaskID] >= p.state.MaxRequestsPerTask {
		p.mu.Unlock()
		writeProxyError(w, http.StatusTooManyRequests, "TASK_REQUEST_CAP_REACHED")
		return
	}

	prevRetries := p.state.TaskRecoveryRetries[pt.TaskID]
	if pt.Branch == "recovery" {
		if p.state.RecoveryReserveRequests <= 0 || p.state.RecoveryForwarded >= p.state.RecoveryReserveRequests {
			p.mu.Unlock()
			writeProxyError(w, http.StatusTooManyRequests, "RECOVERY_RESERVE_EXHAUSTED")
			return
		}
		if p.state.RecoveryAttemptSteps[recAttKey] >= p.state.MaxStepsPerBranch {
			p.mu.Unlock()
			writeProxyError(w, http.StatusTooManyRequests, "RECOVERY_STEP_CAP_REACHED")
			return
		}
	} else {
		normalCap := p.state.MaxRequests - p.state.RecoveryReserveRequests
		if p.state.NormalForwarded >= normalCap {
			p.mu.Unlock()
			writeProxyError(w, http.StatusTooManyRequests, "NORMAL_BUDGET_EXHAUSTED")
			return
		}
		stepCap := p.state.MaxStepsPerBranch
		if pt.Branch == "prefork" {
			stepCap = p.state.PreforkMaxSteps
		}
		if p.state.BranchSteps[branchKey] >= stepCap {
			p.mu.Unlock()
			writeProxyError(w, http.StatusTooManyRequests, "BRANCH_STEP_CAP_REACHED")
			return
		}
	}

	// Mutate state optimistically under lock, persist durably, and rollback 100% if persist/fsync fails!
	p.state.NextSeq++
	seq := p.state.NextSeq
	p.state.TotalForwarded++
	p.state.TaskRequests[pt.TaskID]++
	p.state.SeenRequestIDs[reqID] = true
	if pt.Branch == "recovery" {
		p.state.RecoveryForwarded++
		p.state.RecoveryAttemptSteps[recAttKey]++
		if recoveryAttempt > p.state.TaskRecoveryRetries[pt.TaskID] {
			p.state.TaskRecoveryRetries[pt.TaskID] = recoveryAttempt
		}
	} else {
		p.state.NormalForwarded++
		p.state.BranchSteps[branchKey]++
	}
	entryIdx := len(p.state.Ledger)
	p.state.Ledger = append(p.state.Ledger, LedgerEntry{
		Seq:             seq,
		TimestampUTC:    time.Now().UTC().Format(time.RFC3339Nano),
		RequestID:       reqID,
		ExpTag:          expTag,
		Stage:           pt.Stage,
		Branch:          pt.Branch,
		TaskID:          pt.TaskID,
		Step:            pt.Step,
		RecoveryAttempt: recoveryAttempt,
		Model:           model,
		Status:          "in_flight",
	})

	if err := p.persistLocked(); err != nil {
		// Full rollback on fsync/write failure!
		p.state.NextSeq--
		p.state.TotalForwarded--
		p.state.TaskRequests[pt.TaskID]--
		delete(p.state.SeenRequestIDs, reqID)
		if pt.Branch == "recovery" {
			p.state.RecoveryForwarded--
			p.state.RecoveryAttemptSteps[recAttKey]--
			if p.state.RecoveryAttemptSteps[recAttKey] == 0 {
				delete(p.state.RecoveryAttemptSteps, recAttKey)
			}
			if prevRetries == 0 {
				delete(p.state.TaskRecoveryRetries, pt.TaskID)
			} else {
				p.state.TaskRecoveryRetries[pt.TaskID] = prevRetries
			}
		} else {
			p.state.NormalForwarded--
			p.state.BranchSteps[branchKey]--
			if p.state.BranchSteps[branchKey] == 0 {
				delete(p.state.BranchSteps, branchKey)
			}
		}
		p.state.Ledger = p.state.Ledger[:entryIdx]
		p.mu.Unlock()
		writeProxyError(w, http.StatusServiceUnavailable, "PERSISTENCE_FAILED_CLOSED")
		return
	}
	p.mu.Unlock()

	// Track peak concurrent in-flight upstream requests.
	cur := p.inFlight.Add(1)
	for {
		old := p.maxInFlight.Load()
		if cur <= old || p.maxInFlight.CompareAndSwap(old, cur) {
			break
		}
	}
	defer p.inFlight.Add(-1)

	// Forward canonical JSON to loopback upstream (stripping any Authorization header in offline mode).
	targetURL := *p.upstreamURL
	targetURL.Path = r.URL.Path
	targetURL.RawQuery = r.URL.RawQuery
	upReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, targetURL.String(), bytes.NewReader(canonicalBody))
	if err != nil {
		p.finalizeLedger(entryIdx, 0, "upstream_error", 0, 0, 0, branchKey)
		writeProxyError(w, http.StatusBadGateway, "UPSTREAM_BUILD_FAILED")
		return
	}
	upReq.Header.Set("Content-Type", "application/json")
	upReq.Header.Set("X-Request-ID", reqID)
	upReq.Header.Set("X-Exp-Tag", expTag)

	resp, err := p.client.Do(upReq)
	if err != nil {
		p.finalizeLedger(entryIdx, 0, "upstream_error", 0, 0, 0, branchKey)
		if errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err) {
			writeProxyError(w, http.StatusGatewayTimeout, "UPSTREAM_TIMEOUT")
			return
		}
		writeProxyError(w, http.StatusBadGateway, "UPSTREAM_ERROR")
		return
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, MaxBodyBytes))
	if err != nil {
		p.finalizeLedger(entryIdx, resp.StatusCode, "upstream_error", 0, 0, 0, branchKey)
		writeProxyError(w, http.StatusBadGateway, "UPSTREAM_READ_ERROR")
		return
	}

	promptTok, cachedTok, compTok := extractTokenUsage(respBody)
	status := "completed"
	if resp.StatusCode >= 400 {
		status = "upstream_error"
	}
	p.finalizeLedger(entryIdx, resp.StatusCode, status, promptTok, cachedTok, compTok, branchKey)

	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(respBody)
}

func (p *AdmissionProxy) finalizeLedger(idx, statusCode int, status string, promptTok, cachedTok, compTok int64, branchKey string) {
	// Never double-count cached tokens: TotalTokens = PromptTokens + CompletionTokens (cached <= prompt).
	if cachedTok > promptTok {
		cachedTok = promptTok
	}
	totalTok := promptTok + compTok

	p.mu.Lock()
	defer p.mu.Unlock()
	if idx >= 0 && idx < len(p.state.Ledger) {
		p.state.Ledger[idx].Status = status
		p.state.Ledger[idx].UpstreamStatus = statusCode
		p.state.Ledger[idx].PromptTokens = promptTok
		p.state.Ledger[idx].CachedTokens = cachedTok
		p.state.Ledger[idx].CompletionTokens = compTok
		p.state.Ledger[idx].TotalTokens = totalTok
	}
	p.state.TotalPromptTokens += promptTok
	p.state.TotalCachedTokens += cachedTok
	p.state.TotalCompletionTokens += compTok
	p.state.TotalTokens += totalTok
	p.state.BranchTokens[branchKey] += totalTok
	_ = p.persistLocked()
}

func extractTokenUsage(raw []byte) (promptTok, cachedTok, compTok int64) {
	var envelope struct {
		Usage struct {
			PromptTokens        int64 `json:"prompt_tokens"`
			CompletionTokens    int64 `json:"completion_tokens"`
			CachedTokens        int64 `json:"cached_tokens"`
			PromptTokensDetails struct {
				CachedTokens int64 `json:"cached_tokens"`
			} `json:"prompt_tokens_details"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return 0, 0, 0
	}
	promptTok = max(0, envelope.Usage.PromptTokens)
	compTok = max(0, envelope.Usage.CompletionTokens)
	cachedTok = max(0, max(envelope.Usage.CachedTokens, envelope.Usage.PromptTokensDetails.CachedTokens))
	return promptTok, cachedTok, compTok
}
