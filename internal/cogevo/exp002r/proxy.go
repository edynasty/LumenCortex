package exp002r

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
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
	ErrInvalidCostPolicy    = errors.New("cannot establish credible worst-case cost upper bound")
)

// StageBudgetSpec is the single reconciled budget authority for EXP-002-R (Owner §6/§8).
// Explicitly separates:
//  1. Local Request Hard Cap (MaxRequests + stage shares Prefork/Branch/Recovery)
//  2. Local Token Hard Cap (MaxTokens + MaxTokensPerBranch, enforced via pre-request reservation)
//  3. Provider Billed Tokens (verified usage only)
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
	if b.MaxCostUSD <= 0 || b.WorstCaseInputUSDPer1M <= 0 || b.WorstCaseOutputUSDPer1M <= 0 {
		return ErrInvalidCostPolicy
	}
	if b.TrialTimeoutSeconds <= 0 || b.TrialTimeoutSeconds > 900 {
		return fmt.Errorf("trialTimeoutSeconds %d out of (0,900]", b.TrialTimeoutSeconds)
	}
	if b.AllowPaidNetwork {
		return ErrPaidNetworkDisabled
	}
	return nil
}

// ProxyConfig configures the fail-closed local AdmissionProxy with conservative pre-request
// Request, Token, and Cost reservations.
type ProxyConfig struct {
	RunID                   string
	Stage                   string
	MaxRequests             int
	PreforkMaxRequests      int // optional stage share cap (0 = unrestricted beyond normal cap)
	BranchMaxRequests       int // optional stage share cap (0 = unrestricted beyond normal cap)
	MaxRequestsPerTask      int
	RecoveryReserveRequests int
	MaxStepsPerBranch       int
	PreforkMaxSteps         int
	MaxRecoveryRetries      int
	MaxTokens               int64
	MaxTokensPerBranch      int64
	ThinkingReserveTokens   int64   // extra conservative per-request output/thinking token reserve
	MaxCostUSD              float64 // conservative worst-case USD reservation hard cap (>0 required if cost rates set)
	WorstCaseInputUSDPer1M  float64
	WorstCaseOutputUSDPer1M float64
	MaxConcurrency          int
	RequestTimeout          time.Duration
	AllowedModel            string
	RejectLocalGatewayPort  bool
	// SyncHook optionally overrides file.Sync() in tests to deterministically inject EIO fsync failures.
	SyncHook func(f *os.File) error
}

// LedgerEntry records one durably persisted admission event.
// Lifecycle: written as status="in_flight" with ReservedTokens/ReservedCostUSD BEFORE dialing upstream,
// then finalized to "completed" (settled usage + unused reserve released) or "uncertain_usage_halted"
// (worst-case reserve retained, proxy durably halted!).
type LedgerEntry struct {
	Seq               int     `json:"seq"`
	TimestampUTC      string  `json:"timestampUtc"`
	RequestID         string  `json:"requestId"`
	ExpTag            string  `json:"expTag"`
	Stage             string  `json:"stage"`
	Branch            string  `json:"branch"`
	TaskID            string  `json:"taskId"`
	Step              int     `json:"step"`
	RecoveryAttempt   int     `json:"recoveryAttempt,omitempty"`
	Model             string  `json:"model"`
	Status            string  `json:"status"` // "in_flight" | "completed" | "upstream_error" | "uncertain_usage_halted"
	UpstreamStatus    int     `json:"upstreamStatus"`
	ReservedTokens    int64   `json:"reservedTokens"`
	ReservedCostUSD   float64 `json:"reservedCostUsd"`
	PromptTokens      int64   `json:"promptTokens"`
	CachedTokens      int64   `json:"cachedTokens"`
	CompletionTokens  int64   `json:"completionTokens"`
	TotalTokens       int64   `json:"totalTokens"`
	SettledEstCostUSD float64 `json:"settledEstCostUsd"`
	HaltNote          string  `json:"haltNote,omitempty"`
}

// ProxyState is the durably persisted state of AdmissionProxy with SHA-256 integrity binding.
type ProxyState struct {
	RunID                   string           `json:"runId"`
	Stage                   string           `json:"stage"`
	MaxRequests             int              `json:"maxRequests"`
	PreforkMaxRequests      int              `json:"preforkMaxRequests"`
	BranchMaxRequests       int              `json:"branchMaxRequests"`
	MaxRequestsPerTask      int              `json:"maxRequestsPerTask"`
	RecoveryReserveRequests int              `json:"recoveryReserveRequests"`
	MaxStepsPerBranch       int              `json:"maxStepsPerBranch"`
	PreforkMaxSteps         int              `json:"preforkMaxSteps"`
	MaxRecoveryRetries      int              `json:"maxRecoveryRetries"`
	MaxTokens               int64            `json:"maxTokens"`
	MaxTokensPerBranch      int64            `json:"maxTokensPerBranch"`
	MaxCostUSD              float64          `json:"maxCostUsd"`
	WorstCaseInputUSDPer1M  float64          `json:"worstCaseInputUsdPer1m"`
	WorstCaseOutputUSDPer1M float64          `json:"worstCaseOutputUsdPer1m"`
	Halted                  bool             `json:"halted"`
	OwnerStopped            bool             `json:"ownerStopped"`
	HaltReason              string           `json:"haltReason,omitempty"`
	NextSeq                 int              `json:"nextSeq"`
	TotalForwarded          int              `json:"totalForwarded"`
	NormalForwarded         int              `json:"normalForwarded"`
	PreforkForwarded        int              `json:"preforkForwarded"`
	BranchForwarded         int              `json:"branchForwarded"`
	RecoveryForwarded       int              `json:"recoveryForwarded"`
	TotalPromptTokens       int64            `json:"totalPromptTokens"`
	TotalCachedTokens       int64            `json:"totalCachedTokens"`
	TotalCompletionTokens   int64            `json:"totalCompletionTokens"`
	TotalTokens             int64            `json:"totalTokens"`
	InFlightReservedTokens  int64            `json:"inFlightReservedTokens"`
	UncertainLockedTokens   int64            `json:"uncertainLockedTokens"`
	SettledEstCostUSD       float64          `json:"settledEstCostUsd"`
	InFlightReservedCostUSD float64          `json:"inFlightReservedCostUsd"`
	UncertainLockedCostUSD  float64          `json:"uncertainLockedCostUsd"`
	ActualCostStatus        string           `json:"actualCostStatus"`
	SeenRequestIDs          map[string]bool  `json:"seenRequestIds"`
	BranchSteps             map[string]int   `json:"branchSteps"`
	BranchTokens            map[string]int64 `json:"branchTokens"`
	InFlightBranchTokens    map[string]int64 `json:"inFlightBranchTokens"`
	TaskRequests            map[string]int   `json:"taskRequests"`
	TaskRecoveryRetries     map[string]int   `json:"taskRecoveryRetries"`
	RecoveryAttemptSteps    map[string]int   `json:"recoveryAttemptSteps"`
	Ledger                  []LedgerEntry    `json:"ledger"`
	StateChecksumSHA256     string           `json:"stateChecksumSha256"`
}

// AdmissionProxy enforces all budget, token/cost reservation, model-lock, network-isolation,
// crash-recovery, and persistent fail-closed stop gates for EXP-002-R (Owner §6 & §8 / S1-F04).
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
}

// NewAdmissionProxy creates a fail-closed loopback-only AdmissionProxy.
func NewAdmissionProxy(upstreamRawURL, statePath string, cfg ProxyConfig) (*AdmissionProxy, error) {
	if cfg.AllowedModel == "" {
		cfg.AllowedModel = FixedModelID
	}
	if cfg.Stage == "" {
		cfg.Stage = "paired_fork_pilot"
	}
	if cfg.RunID == "" {
		cfg.RunID = "exp002r-run-default"
	}
	if cfg.MaxRequests <= 0 {
		return nil, errors.New("maxRequests must be > 0")
	}
	if cfg.RecoveryReserveRequests < 0 || cfg.RecoveryReserveRequests > cfg.MaxRequests {
		return nil, errors.New("invalid recoveryReserveRequests")
	}
	if cfg.MaxTokens <= 0 {
		cfg.MaxTokens = 12_000_000
	}
	if cfg.MaxTokensPerBranch <= 0 {
		cfg.MaxTokensPerBranch = 120_000
	}
	if cfg.MaxCostUSD == 0 {
		cfg.MaxCostUSD = 15.0
		if cfg.WorstCaseInputUSDPer1M == 0 {
			cfg.WorstCaseInputUSDPer1M = 0.56
		}
		if cfg.WorstCaseOutputUSDPer1M == 0 {
			cfg.WorstCaseOutputUSDPer1M = 0.84
		}
	}
	if cfg.MaxCostUSD < 0 || cfg.WorstCaseInputUSDPer1M <= 0 || cfg.WorstCaseOutputUSDPer1M <= 0 {
		return nil, ErrInvalidCostPolicy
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

func computeStateChecksum(st ProxyState) (string, error) {
	cp := st
	cp.StateChecksumSHA256 = ""
	raw, err := json.Marshal(cp)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func (p *AdmissionProxy) loadOrInitState() error {
	if _, tmpErr := os.Stat(p.statePath + ".tmp"); tmpErr == nil {
		return fmt.Errorf("%w: orphaned temp state file %s.tmp detected from abnormal exit", ErrBudgetStateUncertain, p.statePath)
	}

	raw, err := os.ReadFile(p.statePath)
	if errors.Is(err, os.ErrNotExist) {
		p.state = ProxyState{
			RunID:                   p.cfg.RunID,
			Stage:                   p.cfg.Stage,
			MaxRequests:             p.cfg.MaxRequests,
			PreforkMaxRequests:      p.cfg.PreforkMaxRequests,
			BranchMaxRequests:       p.cfg.BranchMaxRequests,
			MaxRequestsPerTask:      p.cfg.MaxRequestsPerTask,
			RecoveryReserveRequests: p.cfg.RecoveryReserveRequests,
			MaxStepsPerBranch:       p.cfg.MaxStepsPerBranch,
			PreforkMaxSteps:         p.cfg.PreforkMaxSteps,
			MaxRecoveryRetries:      p.cfg.MaxRecoveryRetries,
			MaxTokens:               p.cfg.MaxTokens,
			MaxTokensPerBranch:      p.cfg.MaxTokensPerBranch,
			MaxCostUSD:              p.cfg.MaxCostUSD,
			WorstCaseInputUSDPer1M:  p.cfg.WorstCaseInputUSDPer1M,
			WorstCaseOutputUSDPer1M: p.cfg.WorstCaseOutputUSDPer1M,
			ActualCostStatus:        ActualCostUnknown,
			SeenRequestIDs:          map[string]bool{},
			BranchSteps:             map[string]int{},
			BranchTokens:            map[string]int64{},
			InFlightBranchTokens:    map[string]int64{},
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
	// Verify SHA-256 state integrity checksum (catches counter tampering / truncation).
	wantSum, sumErr := computeStateChecksum(st)
	if sumErr != nil || st.StateChecksumSHA256 == "" || st.StateChecksumSHA256 != wantSum {
		return fmt.Errorf("%w: state checksum mismatch or missing (tampered/corrupt ledger)", ErrBudgetStateUncertain)
	}
	if st.Stage != p.cfg.Stage {
		return fmt.Errorf("%w: stage mismatch persisted=%q config=%q", ErrBudgetStateUncertain, st.Stage, p.cfg.Stage)
	}
	if st.RunID != "" && p.cfg.RunID != "" && st.RunID != p.cfg.RunID {
		return fmt.Errorf("%w: runId mismatch persisted=%q config=%q", ErrBudgetStateUncertain, st.RunID, p.cfg.RunID)
	}
	// Never allow restart to raise caps above persisted caps; DO honor lowered caps!
	if st.MaxRequests > 0 && p.cfg.MaxRequests > st.MaxRequests {
		return fmt.Errorf("%w: cannot raise maxRequests across restart (%d -> %d)", ErrBudgetStateUncertain, st.MaxRequests, p.cfg.MaxRequests)
	}
	if st.MaxTokens > 0 && p.cfg.MaxTokens > st.MaxTokens {
		return fmt.Errorf("%w: cannot raise maxTokens across restart (%d -> %d)", ErrBudgetStateUncertain, st.MaxTokens, p.cfg.MaxTokens)
	}
	if st.MaxCostUSD > 0 && p.cfg.MaxCostUSD > st.MaxCostUSD+1e-9 {
		return fmt.Errorf("%w: cannot raise maxCostUsd across restart (%.4f -> %.4f)", ErrBudgetStateUncertain, st.MaxCostUSD, p.cfg.MaxCostUSD)
	}
	// Verify internal ledger-vs-counter consistency and detect unresolved in_flight crashes!
	if st.TotalForwarded != len(st.Ledger) || st.NormalForwarded+st.RecoveryForwarded != st.TotalForwarded {
		return fmt.Errorf("%w: ledger length (%d) != totalForwarded (%d)", ErrBudgetStateUncertain, len(st.Ledger), st.TotalForwarded)
	}
	var sumTok int64
	for _, entry := range st.Ledger {
		if entry.Status == "in_flight" {
			return fmt.Errorf("%w: unresolved in_flight request seq=%d id=%s from abnormal proxy exit", ErrBudgetStateUncertain, entry.Seq, entry.RequestID)
		}
		sumTok += entry.TotalTokens
	}
	if sumTok != st.TotalTokens {
		return fmt.Errorf("%w: ledger token sum (%d) != totalTokens (%d)", ErrBudgetStateUncertain, sumTok, st.TotalTokens)
	}

	// Apply lowered config caps if requested (never raises!).
	if p.cfg.MaxRequests < st.MaxRequests {
		st.MaxRequests = p.cfg.MaxRequests
	}
	if p.cfg.MaxTokens < st.MaxTokens {
		st.MaxTokens = p.cfg.MaxTokens
	}
	if p.cfg.MaxCostUSD < st.MaxCostUSD {
		st.MaxCostUSD = p.cfg.MaxCostUSD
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
	if st.InFlightBranchTokens == nil {
		st.InFlightBranchTokens = map[string]int64{}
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
	// NEVER auto-clear Halted or OwnerStopped on restart!
	if st.Halted || st.OwnerStopped {
		p.stopped.Store(true)
	}
	return nil
}

func (p *AdmissionProxy) persistLocked() error {
	if err := os.MkdirAll(filepath.Dir(p.statePath), 0o755); err != nil {
		return err
	}
	sum, err := computeStateChecksum(p.state)
	if err != nil {
		return err
	}
	p.state.StateChecksumSHA256 = sum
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
	if err := os.Rename(tmp, p.statePath); err != nil {
		_ = os.Remove(tmp) // Clean up orphan .tmp on rename failure (fixes Astra P07c!)
		return err
	}
	return nil
}

// Stop triggers immediate AND durably persisted mid-run halt (survives restart — fixes Astra Gate 14).
func (p *AdmissionProxy) Stop(reason string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.state.OwnerStopped = true
	p.state.Halted = true
	if p.state.HaltReason == "" {
		p.state.HaltReason = reason
	}
	p.stopped.Store(true)
	_ = p.persistLocked()
}

// IsStopped reports whether persistent halt or mid-run Owner stop is active.
func (p *AdmissionProxy) IsStopped() bool {
	return p.stopped.Load()
}

// MaxObservedInFlight returns the peak concurrent upstream requests observed.
func (p *AdmissionProxy) MaxObservedInFlight() int64 {
	return p.maxInFlight.Load()
}

// StateSnapshot returns a full deep copy of proxy state.
func (p *AdmissionProxy) StateSnapshot() ProxyState {
	p.mu.Lock()
	defer p.mu.Unlock()
	cp := p.state
	cp.Ledger = slices.Clone(p.state.Ledger)
	cp.SeenRequestIDs = maps.Clone(p.state.SeenRequestIDs)
	cp.BranchSteps = maps.Clone(p.state.BranchSteps)
	cp.BranchTokens = maps.Clone(p.state.BranchTokens)
	cp.InFlightBranchTokens = maps.Clone(p.state.InFlightBranchTokens)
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

// parseStrictModelBody validates top-level JSON keys, model lock, and mandatory explicit max_tokens
// upper bound (Owner §6: reject any request for which a credible token/cost upper bound cannot be built).
func parseStrictModelBody(raw []byte, allowedModel string) (model string, maxOutTokens int64, canonical []byte, err error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return "", 0, nil, errors.New("INVALID_JSON_BODY")
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return "", 0, nil, errors.New("JSON_BODY_MUST_BE_OBJECT")
	}
	obj := make(map[string]any)
	seenLower := make(map[string]string)
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return "", 0, nil, errors.New("INVALID_JSON_KEY")
		}
		key, ok := kt.(string)
		if !ok {
			return "", 0, nil, errors.New("NON_STRING_JSON_KEY")
		}
		lk := strings.ToLower(key)
		if prev, dup := seenLower[lk]; dup {
			return "", 0, nil, fmt.Errorf("DUPLICATE_OR_CASE_COLLIDING_KEY:%s:%s", prev, key)
		}
		seenLower[lk] = key
		var val any
		if err := dec.Decode(&val); err != nil {
			return "", 0, nil, errors.New("INVALID_JSON_VALUE")
		}
		obj[key] = val
	}
	if _, err := dec.Token(); err != nil {
		return "", 0, nil, errors.New("TRUNCATED_JSON_OBJECT")
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return "", 0, nil, errors.New("TRAILING_JSON_DATA")
	}
	mv, ok := obj["model"]
	if !ok {
		return "", 0, nil, errors.New("MISSING_MODEL_FIELD")
	}
	ms, ok := mv.(string)
	if !ok || strings.TrimSpace(ms) == "" {
		return "", 0, nil, errors.New("INVALID_MODEL_FIELD")
	}
	if allowedModel != "" && ms != allowedModel {
		return "", 0, nil, errors.New("MODEL_LOCK_VIOLATION")
	}
	// Reject stream=true explicitly (Stage 1 non-streaming JSON only; streaming billing cannot be safely bounded).
	if sv, hasStream := obj["stream"]; hasStream {
		if sb, ok := sv.(bool); !ok || sb {
			return "", 0, nil, errors.New("STREAMING_REQUEST_BLOCKED")
		}
	}
	// Require explicit positive integer max_tokens (or max_completion_tokens) to compute conservative upper bound!
	var mtRaw any
	if v, ok := obj["max_tokens"]; ok {
		mtRaw = v
	} else if v, ok := obj["max_completion_tokens"]; ok {
		mtRaw = v
	} else {
		return "", 0, nil, errors.New("MISSING_MAX_TOKENS_BOUND")
	}
	num, ok := mtRaw.(json.Number)
	if !ok {
		return "", 0, nil, errors.New("INVALID_MAX_TOKENS_BOUND")
	}
	mt, err := num.Int64()
	if err != nil || mt <= 0 || mt > 65536 {
		return "", 0, nil, errors.New("OUT_OF_RANGE_MAX_TOKENS_BOUND")
	}
	canon, err := json.Marshal(obj)
	if err != nil {
		return "", 0, nil, err
	}
	return ms, mt, canon, nil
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
	model, maxOutTokens, canonicalBody, err := parseStrictModelBody(rawBody, p.cfg.AllowedModel)
	if err != nil {
		if err.Error() == "MODEL_LOCK_VIOLATION" {
			writeProxyError(w, http.StatusForbidden, "MODEL_LOCK_VIOLATION")
			return
		}
		writeProxyError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Conservative provable worst-case per-request token & USD cost upper bound BEFORE dialing!
	// For any byte-level BPE tokenizer, 1 token consumes >= 1 UTF-8 byte, so len(canonicalBody)
	// is a strict upper bound on prompt tokens (+32 framing overhead).
	inputUpperBound := int64(len(canonicalBody)) + 32
	outputUpperBound := maxOutTokens + max(0, p.cfg.ThinkingReserveTokens)
	reqReserveTokens := inputUpperBound + outputUpperBound
	reqReserveCostUSD := (float64(inputUpperBound)/1e6)*p.cfg.WorstCaseInputUSDPer1M +
		(float64(outputUpperBound)/1e6)*p.cfg.WorstCaseOutputUSDPer1M

	// Acquire bounded concurrency slot.
	select {
	case p.sem <- struct{}{}:
		defer func() { <-p.sem }()
	case <-r.Context().Done():
		writeProxyError(w, http.StatusServiceUnavailable, "REQUEST_CANCELED")
		return
	}

	if p.stopped.Load() {
		writeProxyError(w, http.StatusServiceUnavailable, "RUN_STOPPED")
		return
	}

	branchKey := fmt.Sprintf("%s/%s/%s", pt.Stage, pt.Branch, pt.TaskID)
	recAttKey := fmt.Sprintf("%s/%s/attempt:%d", pt.Stage, pt.TaskID, recoveryAttempt)

	p.mu.Lock()
	if p.stopped.Load() || p.state.Halted || p.state.OwnerStopped {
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
	// Atomic pre-request Token hard cap check INCLUDING all concurrent in-flight + uncertain locked tokens!
	committedTokens := p.state.TotalTokens + p.state.InFlightReservedTokens + p.state.UncertainLockedTokens
	if committedTokens+reqReserveTokens > p.state.MaxTokens {
		p.mu.Unlock()
		writeProxyError(w, http.StatusTooManyRequests, "TOKEN_BUDGET_EXHAUSTED")
		return
	}
	if p.state.MaxTokensPerBranch > 0 {
		branchCommitted := p.state.BranchTokens[branchKey] + p.state.InFlightBranchTokens[branchKey]
		if branchCommitted+reqReserveTokens > p.state.MaxTokensPerBranch {
			p.mu.Unlock()
			writeProxyError(w, http.StatusTooManyRequests, "BRANCH_TOKEN_BUDGET_EXHAUSTED")
			return
		}
	}
	// Atomic pre-request worst-case USD Cost hard cap check!
	committedCostUSD := p.state.SettledEstCostUSD + p.state.InFlightReservedCostUSD + p.state.UncertainLockedCostUSD
	if p.state.MaxCostUSD > 0 && committedCostUSD+reqReserveCostUSD > p.state.MaxCostUSD+1e-12 {
		p.mu.Unlock()
		writeProxyError(w, http.StatusTooManyRequests, "COST_BUDGET_EXHAUSTED")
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
		if pt.Branch == "prefork" && p.state.PreforkMaxRequests > 0 && p.state.PreforkForwarded >= p.state.PreforkMaxRequests {
			p.mu.Unlock()
			writeProxyError(w, http.StatusTooManyRequests, "PREFORK_SHARE_EXHAUSTED")
			return
		}
		if pt.Branch != "prefork" && p.state.BranchMaxRequests > 0 && p.state.BranchForwarded >= p.state.BranchMaxRequests {
			p.mu.Unlock()
			writeProxyError(w, http.StatusTooManyRequests, "BRANCH_SHARE_EXHAUSTED")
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

	// Atomically reserve request + token + cost slots and persist "in_flight" BEFORE dialing upstream!
	p.state.NextSeq++
	seq := p.state.NextSeq
	p.state.TotalForwarded++
	p.state.TaskRequests[pt.TaskID]++
	p.state.SeenRequestIDs[reqID] = true
	p.state.InFlightReservedTokens += reqReserveTokens
	p.state.InFlightReservedCostUSD += reqReserveCostUSD
	p.state.InFlightBranchTokens[branchKey] += reqReserveTokens
	if pt.Branch == "recovery" {
		p.state.RecoveryForwarded++
		p.state.RecoveryAttemptSteps[recAttKey]++
		if recoveryAttempt > p.state.TaskRecoveryRetries[pt.TaskID] {
			p.state.TaskRecoveryRetries[pt.TaskID] = recoveryAttempt
		}
	} else {
		p.state.NormalForwarded++
		if pt.Branch == "prefork" {
			p.state.PreforkForwarded++
		} else {
			p.state.BranchForwarded++
		}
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
		ReservedTokens:  reqReserveTokens,
		ReservedCostUSD: reqReserveCostUSD,
	})

	if err := p.persistLocked(); err != nil {
		// 100% clean rollback (including zero-value map key cleanup — fixes Astra P07a!).
		p.state.NextSeq--
		p.state.TotalForwarded--
		p.state.TaskRequests[pt.TaskID]--
		if p.state.TaskRequests[pt.TaskID] == 0 {
			delete(p.state.TaskRequests, pt.TaskID)
		}
		delete(p.state.SeenRequestIDs, reqID)
		p.state.InFlightReservedTokens -= reqReserveTokens
		p.state.InFlightReservedCostUSD = maxFloat0(p.state.InFlightReservedCostUSD - reqReserveCostUSD)
		p.state.InFlightBranchTokens[branchKey] -= reqReserveTokens
		if p.state.InFlightBranchTokens[branchKey] == 0 {
			delete(p.state.InFlightBranchTokens, branchKey)
		}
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
			if pt.Branch == "prefork" {
				p.state.PreforkForwarded--
			} else {
				p.state.BranchForwarded--
			}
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

	targetURL := *p.upstreamURL
	targetURL.Path = r.URL.Path
	targetURL.RawQuery = r.URL.RawQuery
	upReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, targetURL.String(), bytes.NewReader(canonicalBody))
	if err != nil {
		p.haltUncertainLedger(entryIdx, 0, "UPSTREAM_BUILD_FAILED", reqReserveTokens, reqReserveCostUSD, branchKey)
		writeProxyError(w, http.StatusBadGateway, "UPSTREAM_BUILD_FAILED")
		return
	}
	upReq.Header.Set("Content-Type", "application/json")
	upReq.Header.Set("X-Request-ID", reqID)
	upReq.Header.Set("X-Exp-Tag", expTag)

	resp, err := p.client.Do(upReq)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err) {
			// Timeout where upstream may have billed -> persistent fail-closed halt!
			p.haltUncertainLedger(entryIdx, 0, "TIMEOUT_BILLING_UNCONFIRMED", reqReserveTokens, reqReserveCostUSD, branchKey)
			writeProxyError(w, http.StatusGatewayTimeout, "UPSTREAM_TIMEOUT")
			return
		}
		p.haltUncertainLedger(entryIdx, 0, "UPSTREAM_TRANSPORT_ERROR_BILLING_UNCONFIRMED", reqReserveTokens, reqReserveCostUSD, branchKey)
		writeProxyError(w, http.StatusBadGateway, "UPSTREAM_ERROR")
		return
	}
	defer resp.Body.Close()

	// Detect unexpected streaming responses immediately (billing cannot be settled reliably).
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		p.haltUncertainLedger(entryIdx, resp.StatusCode, "STREAMING_USAGE_UNSUPPORTED", reqReserveTokens, reqReserveCostUSD, branchKey)
		writeProxyError(w, http.StatusBadGateway, "STREAMING_USAGE_UNSUPPORTED")
		return
	}

	// Read MaxBodyBytes+1 so oversized responses are NEVER silently truncated and returned as 200 (fixes Astra P05!).
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, MaxBodyBytes+1))
	if err != nil {
		p.haltUncertainLedger(entryIdx, resp.StatusCode, "UPSTREAM_READ_INTERRUPTED_USAGE_UNKNOWN", reqReserveTokens, reqReserveCostUSD, branchKey)
		writeProxyError(w, http.StatusBadGateway, "UPSTREAM_READ_ERROR")
		return
	}
	if len(respBody) > MaxBodyBytes {
		p.haltUncertainLedger(entryIdx, resp.StatusCode, "UPSTREAM_RESPONSE_OVERSIZED_USAGE_UNKNOWN", reqReserveTokens, reqReserveCostUSD, branchKey)
		writeProxyError(w, http.StatusBadGateway, "UPSTREAM_RESPONSE_OVERSIZED")
		return
	}

	// For non-2xx upstream errors: if valid usage is absent, halt conservatively on 5xx (potential billing),
	// or settle 0 on deterministic client-side 4xx if clearly unbilled; to be maximally safe, halt on 5xx!
	if resp.StatusCode >= 500 {
		p.haltUncertainLedger(entryIdx, resp.StatusCode, fmt.Sprintf("UPSTREAM_5XX_%d_BILLING_UNCONFIRMED", resp.StatusCode), reqReserveTokens, reqReserveCostUSD, branchKey)
		writeProxyError(w, resp.StatusCode, "UPSTREAM_5XX_HALTED")
		return
	}
	if resp.StatusCode >= 400 {
		// Upstream 4xx error: persist status="upstream_error", release unused reserve; fail-closed if persist fails!
		if err := p.settleLedger(entryIdx, resp.StatusCode, "upstream_error", 0, 0, 0, reqReserveTokens, reqReserveCostUSD, branchKey); err != nil {
			writeProxyError(w, http.StatusServiceUnavailable, "FINALIZE_PERSISTENCE_FAILED")
			return
		}
		if ct := resp.Header.Get("Content-Type"); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(respBody)
		return
	}

	// 2xx response: strictly verify usage and response model (NEVER treat missing/invalid usage as 0!).
	promptTok, cachedTok, compTok, respModel, uErr := parseStrictUsageAndModel(respBody)
	if uErr != nil {
		p.haltUncertainLedger(entryIdx, resp.StatusCode, "USAGE_MISSING_OR_INVALID:"+uErr.Error(), reqReserveTokens, reqReserveCostUSD, branchKey)
		writeProxyError(w, http.StatusBadGateway, "USAGE_MISSING_OR_INVALID")
		return
	}
	if respModel != "" && respModel != p.cfg.AllowedModel {
		p.haltUncertainLedger(entryIdx, resp.StatusCode, "UPSTREAM_MODEL_MISMATCH:"+respModel, reqReserveTokens, reqReserveCostUSD, branchKey)
		writeProxyError(w, http.StatusBadGateway, "UPSTREAM_MODEL_MISMATCH")
		return
	}

	// Settle verified usage & persist durably; if finalize persist/fsync fails -> 503 + persistent halt (NEVER 200!).
	if err := p.settleLedger(entryIdx, resp.StatusCode, "completed", promptTok, cachedTok, compTok, reqReserveTokens, reqReserveCostUSD, branchKey); err != nil {
		writeProxyError(w, http.StatusServiceUnavailable, "FINALIZE_PERSISTENCE_FAILED")
		return
	}

	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(respBody)
}

func maxFloat0(v float64) float64 {
	if v < 0 || math.IsNaN(v) {
		return 0
	}
	return v
}

// settleLedger releases the in-flight reservation and commits verified settled usage & cost durably.
// If finalize persist/fsync fails, enters immediate fail-closed halt and returns an error so the caller NEVER sends HTTP 200!
func (p *AdmissionProxy) settleLedger(idx, statusCode int, status string, promptTok, cachedTok, compTok, reservedTok int64, reservedCost float64, branchKey string) error {
	if cachedTok > promptTok {
		cachedTok = promptTok
	}
	totalTok := promptTok + compTok
	settledCost := (float64(promptTok)/1e6)*p.cfg.WorstCaseInputUSDPer1M +
		(float64(compTok)/1e6)*p.cfg.WorstCaseOutputUSDPer1M

	p.mu.Lock()
	defer p.mu.Unlock()
	p.state.InFlightReservedTokens -= reservedTok
	if p.state.InFlightReservedTokens < 0 {
		p.state.InFlightReservedTokens = 0
	}
	p.state.InFlightReservedCostUSD = maxFloat0(p.state.InFlightReservedCostUSD - reservedCost)
	p.state.InFlightBranchTokens[branchKey] -= reservedTok
	if p.state.InFlightBranchTokens[branchKey] <= 0 {
		delete(p.state.InFlightBranchTokens, branchKey)
	}

	if idx >= 0 && idx < len(p.state.Ledger) {
		p.state.Ledger[idx].Status = status
		p.state.Ledger[idx].UpstreamStatus = statusCode
		p.state.Ledger[idx].PromptTokens = promptTok
		p.state.Ledger[idx].CachedTokens = cachedTok
		p.state.Ledger[idx].CompletionTokens = compTok
		p.state.Ledger[idx].TotalTokens = totalTok
		p.state.Ledger[idx].SettledEstCostUSD = settledCost
	}
	p.state.TotalPromptTokens += promptTok
	p.state.TotalCachedTokens += cachedTok
	p.state.TotalCompletionTokens += compTok
	p.state.TotalTokens += totalTok
	p.state.SettledEstCostUSD += settledCost
	if totalTok > 0 {
		p.state.BranchTokens[branchKey] += totalTok
	}
	// If upstream ever billed more than our conservative pre-request reserve and pushed settled totals
	// above configured hard caps (e.g., undisclosed server-side thinking tokens), halt persistently!
	if (p.state.MaxTokens > 0 && p.state.TotalTokens > p.state.MaxTokens) ||
		(p.state.MaxCostUSD > 0 && p.state.SettledEstCostUSD > p.state.MaxCostUSD+1e-9) {
		p.state.Halted = true
		if p.state.HaltReason == "" {
			p.state.HaltReason = "UPSTREAM_BILLED_EXCEEDED_CONSERVATIVE_RESERVE"
		}
		p.stopped.Store(true)
	}
	if err := p.persistLocked(); err != nil {
		// Finalize fsync/persist failed -> fail closed immediately (NEVER return 200)!
		p.state.Halted = true
		p.state.HaltReason = "FINALIZE_PERSISTENCE_FAILED"
		p.stopped.Store(true)
		return err
	}
	return nil
}

// haltUncertainLedger transitions the proxy into a durably persisted HALTED state while locking
// the worst-case reserved tokens & cost (NEVER crediting unknown usage as 0!).
func (p *AdmissionProxy) haltUncertainLedger(idx, statusCode int, reason string, reservedTok int64, reservedCost float64, branchKey string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.state.InFlightReservedTokens -= reservedTok
	if p.state.InFlightReservedTokens < 0 {
		p.state.InFlightReservedTokens = 0
	}
	p.state.InFlightReservedCostUSD = maxFloat0(p.state.InFlightReservedCostUSD - reservedCost)
	p.state.InFlightBranchTokens[branchKey] -= reservedTok
	if p.state.InFlightBranchTokens[branchKey] <= 0 {
		delete(p.state.InFlightBranchTokens, branchKey)
	}
	// Lock conservative worst-case reserve permanently until audited reconciliation!
	p.state.UncertainLockedTokens += reservedTok
	p.state.UncertainLockedCostUSD += reservedCost
	p.state.Halted = true
	if p.state.HaltReason == "" {
		p.state.HaltReason = reason
	}
	p.stopped.Store(true)
	if idx >= 0 && idx < len(p.state.Ledger) {
		p.state.Ledger[idx].Status = "uncertain_usage_halted"
		p.state.Ledger[idx].UpstreamStatus = statusCode
		p.state.Ledger[idx].HaltNote = reason
	}
	_ = p.persistLocked()
}

// parseStrictUsageAndModel requires an explicit, valid, non-negative prompt_tokens and completion_tokens
// pair in the JSON response (rejects missing, null, partial, negative, wrong-type, or total_only usage!).
func parseStrictUsageAndModel(raw []byte) (promptTok, cachedTok, compTok int64, model string, err error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var top map[string]any
	if err := dec.Decode(&top); err != nil {
		return 0, 0, 0, "", errors.New("invalid_response_json")
	}
	if mv, ok := top["model"].(string); ok {
		model = mv
	}
	uRaw, hasUsage := top["usage"]
	if !hasUsage || uRaw == nil {
		return 0, 0, 0, model, errors.New("missing_or_null_usage")
	}
	uMap, ok := uRaw.(map[string]any)
	if !ok {
		return 0, 0, 0, model, errors.New("usage_not_object")
	}
	parseNonNegInt := func(m map[string]any, key string) (int64, bool) {
		v, ok := m[key]
		if !ok || v == nil {
			return 0, false
		}
		num, ok := v.(json.Number)
		if !ok {
			return 0, false
		}
		n, err := num.Int64()
		if err != nil || n < 0 {
			return 0, false
		}
		return n, true
	}
	pt, okP := parseNonNegInt(uMap, "prompt_tokens")
	ct, okC := parseNonNegInt(uMap, "completion_tokens")
	if !okP || !okC {
		return 0, 0, 0, model, errors.New("incomplete_or_invalid_prompt_or_completion_tokens")
	}
	var cached int64
	if cTop, ok := parseNonNegInt(uMap, "cached_tokens"); ok && cTop > cached {
		cached = cTop
	}
	if det, ok := uMap["prompt_tokens_details"].(map[string]any); ok {
		if cDet, ok := parseNonNegInt(det, "cached_tokens"); ok && cDet > cached {
			cached = cDet
		}
	}
	if cached > pt {
		cached = pt
	}
	return pt, cached, ct, model, nil
}
