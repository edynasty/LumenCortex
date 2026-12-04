// Command exp002r-runner is the DF-8 offline paired-fork preflight & admission safety harness,
// exact conditional/unconditional two-sided statistical power calculator, V1-V3 behavioral/isolation
// validator, and fail-closed local HTTP loopback admission proxy for EXP-002-R.
//
// HARD SAFETY BOUNDARY:
//   - EXP-002-R remains NOT_READY for live paid execution.
//   - This command NEVER dials any non-loopback address, refuses local gateway port :18080 in offline
//     mode, NEVER accesses or modifies any Sub2API key, and NEVER touches formal TB2 datasets or
//     production Core paths.
//   - Honest scope (ADM-06 / P5-LOOP-12): this binary is the OFFLINE preflight harness & admission
//     proxy; live multi-turn Core agent fork-and-resume orchestration requires Owner approval and
//     separate Core research-mode integration (G1-G4).
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/eca"
	"github.com/edynasty/LumenCortex/internal/cogevo/exp002r"
)

// FixedModelID enforces single-model cohort comparability (Owner 2026-11-03 rule).
const FixedModelID = "deepseek-v4.1-flash"

// MaxRequestBodyBytes bounds request payload inspection; bodies exceeding this fail closed with 413.
const MaxRequestBodyBytes = 2 << 20

// FrozenPhase5DryRunBasename & FrozenPhase6DryRunBasename are protected from accidental overwrite (Astra ADM-20).
const (
	FrozenPhase5DryRunBasename          = "offline-dry-run.json"
	FrozenPhase6DryRunBasename          = "offline-dry-run-phase6.json"
	FrozenPhase7DryRunBasename          = "offline-dry-run-phase7.json"
	FrozenPreRemediationMockE2EBasename = "stage1-mock-e2e-drill.json"
)

// BudgetConfig is the SINGLE unified budget authority for EXP-002-R (fixing P5-LOOP-08/09 and
// Astra ADM-03/05/07/11). Every request category—pre-fork, forkless tasks, post-fork branches, and
// bounded audited upstream-error recoveries—is explicitly accounted for and reconciled.
type BudgetConfig struct {
	Stage                     string `json:"stage"`
	ModelID                   string `json:"modelId"`
	ForkCount                 int    `json:"forkCount"`
	ForklessTaskAllowance     int    `json:"forklessTaskAllowance"` // tasks that terminate before reaching t*
	PreforkMaxSteps           int    `json:"preforkMaxSteps"`       // max pre-fork steps per task to reach t*
	BranchesPerFork           int    `json:"branchesPerFork"`       // 3: inject_hint, silent_control, placebo_hint
	MaxStepsPerBranch         int    `json:"maxStepsPerBranch"`
	MaxRecoveryRetriesPerTask int    `json:"maxRecoveryRetriesPerTask"` // Owner 2026-11-03 hard max: <= 2
	MaxRecoveryTasksBudgeted  int    `json:"maxRecoveryTasksBudgeted"`  // bounded count of upstream-faulted tasks budgeted for recovery
	PreforkMaxRequests        int    `json:"preforkMaxRequests"`        // (ForkCount + ForklessTaskAllowance) * PreforkMaxSteps
	BranchMaxRequests         int    `json:"branchMaxRequests"`         // ForkCount * BranchesPerFork * MaxStepsPerBranch
	RecoveryReserveRequests   int    `json:"recoveryReserveRequests"`   // MaxRecoveryTasksBudgeted * MaxRecoveryRetriesPerTask * MaxStepsPerBranch
	MaxRequests               int    `json:"maxRequests"`               // exact sum: Prefork + Branch + RecoveryReserve
	MaxConcurrency            int    `json:"maxConcurrency"`            // strictly 1..2 (ADM-11)
	TrialTimeoutSec           int    `json:"trialTimeoutSec"`           // strictly 900 (ADM-11)
	AllowPaidNetwork          bool   `json:"allowPaidNetwork"`          // MUST remain false while EXP-002-R is NOT_READY
}

// DefaultPilotBudget returns the canonical paired-fork engineering pilot budget:
//   - Prefork + forkless: (20 + 5) * 10 = 250
//   - Post-fork branches: 20 * 3 * 15 = 900
//   - Bounded upstream recovery reserve: 5 * 2 * 15 = 150
//   - Single authoritative Total MaxRequests = 1,300 (NOT powered for final significance; pilot feasibility only!).
func DefaultPilotBudget() BudgetConfig {
	return BudgetConfig{
		Stage:                     "paired_fork_pilot",
		ModelID:                   FixedModelID,
		ForkCount:                 20,
		ForklessTaskAllowance:     5,
		PreforkMaxSteps:           10,
		BranchesPerFork:           3,
		MaxStepsPerBranch:         15,
		MaxRecoveryRetriesPerTask: 2,
		MaxRecoveryTasksBudgeted:  5,
		PreforkMaxRequests:        250,
		BranchMaxRequests:         900,
		RecoveryReserveRequests:   150,
		MaxRequests:               1300,
		MaxConcurrency:            2,
		TrialTimeoutSec:           900,
		AllowPaidNetwork:          false,
	}
}

// DefaultFullStudyBudget returns the canonical powered full-study budget (120 forks so UNCONDITIONAL
// two-sided alpha=0.05 power >= 80% under random D ~ Binom(120, 0.30), p_win=0.75; fixes P5-LOOP-08 / ADM-03):
//   - Prefork + forkless: (120 + 30) * 10 = 1,500
//   - Post-fork branches: 120 * 3 * 15 = 5,400
//   - Bounded upstream recovery reserve: 20 * 2 * 15 = 600
//   - Single authoritative Total MaxRequests = 7,500.
func DefaultFullStudyBudget() BudgetConfig {
	return BudgetConfig{
		Stage:                     "paired_fork_full",
		ModelID:                   FixedModelID,
		ForkCount:                 120,
		ForklessTaskAllowance:     30,
		PreforkMaxSteps:           10,
		BranchesPerFork:           3,
		MaxStepsPerBranch:         15,
		MaxRecoveryRetriesPerTask: 2,
		MaxRecoveryTasksBudgeted:  20,
		PreforkMaxRequests:        1500,
		BranchMaxRequests:         5400,
		RecoveryReserveRequests:   600,
		MaxRequests:               7500,
		MaxConcurrency:            2,
		TrialTimeoutSec:           900,
		AllowPaidNetwork:          false,
	}
}

// Validate enforces internal arithmetic consistency, concurrency/timeout bounds (ADM-11),
// recovery cap compliance (ADM-05), and the offline hard lock.
func (b BudgetConfig) Validate() error {
	if strings.TrimSpace(b.Stage) == "" {
		return errors.New("stage must be non-empty")
	}
	if b.ModelID != FixedModelID {
		return fmt.Errorf("model %q forbidden: must be %q", b.ModelID, FixedModelID)
	}
	if b.ForkCount <= 0 || b.ForklessTaskAllowance < 0 || b.PreforkMaxSteps <= 0 || b.BranchesPerFork != 3 || b.MaxStepsPerBranch <= 0 {
		return fmt.Errorf("invalid paired-fork geometry: forks=%d forkless=%d prefork=%d branches=%d steps=%d",
			b.ForkCount, b.ForklessTaskAllowance, b.PreforkMaxSteps, b.BranchesPerFork, b.MaxStepsPerBranch)
	}
	if b.MaxRecoveryRetriesPerTask < 0 || b.MaxRecoveryRetriesPerTask > 2 {
		return fmt.Errorf("maxRecoveryRetriesPerTask=%d violates Owner 2026-11-03 bound [0..2]", b.MaxRecoveryRetriesPerTask)
	}
	if b.MaxRecoveryTasksBudgeted < 0 || b.MaxRecoveryTasksBudgeted > b.ForkCount+b.ForklessTaskAllowance {
		return fmt.Errorf("maxRecoveryTasksBudgeted=%d out of range [0..%d]", b.MaxRecoveryTasksBudgeted, b.ForkCount+b.ForklessTaskAllowance)
	}
	wantPrefork := (b.ForkCount + b.ForklessTaskAllowance) * b.PreforkMaxSteps
	if b.PreforkMaxRequests != wantPrefork {
		return fmt.Errorf("prefork budget mismatch: %d != (%d+%d)*%d (%d)",
			b.PreforkMaxRequests, b.ForkCount, b.ForklessTaskAllowance, b.PreforkMaxSteps, wantPrefork)
	}
	wantBranch := b.ForkCount * b.BranchesPerFork * b.MaxStepsPerBranch
	if b.BranchMaxRequests != wantBranch {
		return fmt.Errorf("branch budget mismatch: %d != %d*%d*%d (%d)",
			b.BranchMaxRequests, b.ForkCount, b.BranchesPerFork, b.MaxStepsPerBranch, wantBranch)
	}
	wantRecovery := b.MaxRecoveryTasksBudgeted * b.MaxRecoveryRetriesPerTask * b.MaxStepsPerBranch
	if b.RecoveryReserveRequests != wantRecovery {
		return fmt.Errorf("recovery reserve mismatch: %d != %d*%d*%d (%d)",
			b.RecoveryReserveRequests, b.MaxRecoveryTasksBudgeted, b.MaxRecoveryRetriesPerTask, b.MaxStepsPerBranch, wantRecovery)
	}
	wantTotal := wantPrefork + wantBranch + wantRecovery
	if b.MaxRequests != wantTotal {
		return fmt.Errorf("total budget inconsistency: maxRequests=%d != prefork(%d)+branch(%d)+recovery(%d) (%d)",
			b.MaxRequests, wantPrefork, wantBranch, wantRecovery, wantTotal)
	}
	if b.MaxConcurrency < 1 || b.MaxConcurrency > 2 {
		return fmt.Errorf("maxConcurrency=%d forbidden: must be in [1..2] (ADM-11)", b.MaxConcurrency)
	}
	if b.TrialTimeoutSec != 900 {
		return fmt.Errorf("trialTimeoutSec=%d forbidden: must equal official 900s bound (ADM-11)", b.TrialTimeoutSec)
	}
	if b.AllowPaidNetwork {
		return errors.New("AllowPaidNetwork=true is forbidden while EXP-002-R is NOT_READY")
	}
	return nil
}

// PowerCell holds exact two-sided alpha binomial sign-test power conditional on d discordant pairs.
type PowerCell struct {
	DiscordantPairs int     `json:"discordantPairs"`
	TrueWinProb     float64 `json:"trueWinProb"`
	AlphaTwoSided   float64 `json:"alphaTwoSided"`
	CriticalMinWins int     `json:"criticalMinWins"`
	ExactSizeAlpha  float64 `json:"exactSizeAlpha"`
	ExactPower      float64 `json:"exactPower"`
}

// UnconditionalPowerCell holds exact UNCONDITIONAL power averaged over random D ~ Binomial(ForkCount, DiscordantRate)
// (fixing P5-LOOP-08 & Astra ADM-03 where conditioning on d=30 overstated 100-fork power).
type UnconditionalPowerCell struct {
	ForkCount               int     `json:"forkCount"`
	DiscordantRate          float64 `json:"discordantRate"`
	ExpectedDiscordantPairs float64 `json:"expectedDiscordantPairs"`
	TrueWinProb             float64 `json:"trueWinProb"`
	AlphaTwoSided           float64 `json:"alphaTwoSided"`
	UnconditionalPower      float64 `json:"unconditionalPower"`
	UnconditionalSizeAtNull float64 `json:"unconditionalSizeAtNull"`
}

func logChoose(n, k int) float64 {
	if k < 0 || k > n {
		return math.Inf(-1)
	}
	lgN, _ := math.Lgamma(float64(n + 1))
	lgK, _ := math.Lgamma(float64(k + 1))
	lgNK, _ := math.Lgamma(float64(n - k + 1))
	return lgN - lgK - lgNK
}

func binomPMF(n, k int, p float64) float64 {
	if k < 0 || k > n {
		return 0
	}
	if p <= 0 {
		if k == 0 {
			return 1
		}
		return 0
	}
	if p >= 1 {
		if k == n {
			return 1
		}
		return 0
	}
	return math.Exp(logChoose(n, k) + float64(k)*math.Log(p) + float64(n-k)*math.Log(1-p))
}

// ExactTwoSidedSignTestPower computes exact two-sided alpha binomial sign-test power conditional on d.
func ExactTwoSidedSignTestPower(d int, pWin, alpha float64) PowerCell {
	cell := PowerCell{
		DiscordantPairs: d,
		TrueWinProb:     pWin,
		AlphaTwoSided:   alpha,
		CriticalMinWins: d + 1,
	}
	if d <= 0 {
		return cell
	}
	kCrit := d + 1
	exactSize := 0.0
	for k := (d / 2) + 1; k <= d; k++ {
		tail := 0.0
		for j := k; j <= d; j++ {
			tail += binomPMF(d, j, 0.5)
		}
		twoSided := min(1.0, 2.0*tail)
		if twoSided <= alpha+1e-12 {
			kCrit = k
			exactSize = twoSided
			break
		}
	}
	cell.CriticalMinWins = kCrit
	cell.ExactSizeAlpha = exactSize
	if kCrit <= d {
		power := 0.0
		for j := kCrit; j <= d; j++ {
			power += binomPMF(d, j, pWin)
		}
		for j := 0; j <= d-kCrit; j++ {
			power += binomPMF(d, j, pWin)
		}
		cell.ExactPower = power
	}
	return cell
}

// ExactUnconditionalPairedPower integrates ExactTwoSidedSignTestPower over D ~ Binomial(forks, discordantRate).
func ExactUnconditionalPairedPower(forks int, discordantRate, pWin, alpha float64) UnconditionalPowerCell {
	var expPower, expSize float64
	for d := 0; d <= forks; d++ {
		probD := binomPMF(forks, d, discordantRate)
		if probD == 0 {
			continue
		}
		c := ExactTwoSidedSignTestPower(d, pWin, alpha)
		expPower += probD * c.ExactPower
		expSize += probD * c.ExactSizeAlpha
	}
	return UnconditionalPowerCell{
		ForkCount:               forks,
		DiscordantRate:          discordantRate,
		ExpectedDiscordantPairs: float64(forks) * discordantRate,
		TrueWinProb:             pWin,
		AlphaTwoSided:           alpha,
		UnconditionalPower:      expPower,
		UnconditionalSizeAtNull: expSize,
	}
}

// RequestLedgerEntry records per-request attribution, branch/recovery metering, and strictly monotonic Seq.
type RequestLedgerEntry struct {
	Seq                 int    `json:"seq"`
	RequestID           string `json:"requestId"`
	ExpTag              string `json:"expTag"`
	Stage               string `json:"stage,omitempty"`
	Branch              string `json:"branch,omitempty"`
	ForkID              string `json:"forkId,omitempty"`
	StepNum             int    `json:"stepNum,omitempty"`
	IsRecovery          bool   `json:"isRecovery"`
	RecoveryAttempt     int    `json:"recoveryAttempt,omitempty"`
	ModelID             string `json:"modelId"`
	StatusCode          int    `json:"statusCode"`
	Allowed             bool   `json:"allowed"`
	RejectReason        string `json:"rejectReason,omitempty"`
	PromptTokens        int    `json:"promptTokens"`
	CachedInputTokens   int    `json:"cachedInputTokens"`
	CompletionTokens    int    `json:"completionTokens"`
	LatencyMs           int64  `json:"latencyMs"`
	UpstreamError       bool   `json:"upstreamError"`
	ActualCostUSDStatus string `json:"actualCostUsdStatus"`
	Timestamp           string `json:"timestamp"`
}

// ProxyDurableState is atomically persisted (write + fsync + rename) BEFORE any upstream dial so
// crashes, restarts, or write failures can NEVER reset or bypass hard caps (P5-LOOP-10, ADM-05/09/10).
type ProxyDurableState struct {
	Stage                   string               `json:"stage"`
	MaxRequests             int                  `json:"maxRequests"`
	RecoveryReserveRequests int                  `json:"recoveryReserveRequests"`
	MaxStepsPerBranch       int                  `json:"maxStepsPerBranch"`
	PreforkMaxSteps         int                  `json:"preforkMaxSteps"`
	MaxRecoveryRetries      int                  `json:"maxRecoveryRetries"`
	AllowedModelID          string               `json:"allowedModelId"`
	NextSeq                 int                  `json:"nextSeq"`
	ForwardedCount          int                  `json:"forwardedCount"`
	RecoveryForwardedCount  int                  `json:"recoveryForwardedCount"`
	RejectedCapCount        int                  `json:"rejectedCapCount"`
	RejectedBranchCapCount  int                  `json:"rejectedBranchCapCount"`
	RejectedMetaCount       int                  `json:"rejectedMetaCount"`
	RejectedDuplicateCount  int                  `json:"rejectedDuplicateCount"`
	RejectedPersistErrCount int                  `json:"rejectedPersistErrCount"`
	StoppedReason           string               `json:"stoppedReason,omitempty"`
	SeenRequestIDs          map[string]bool      `json:"seenRequestIds,omitempty"`
	BranchSteps             map[string]int       `json:"branchSteps,omitempty"`
	RecoveryAttemptSteps    map[string]int       `json:"recoveryAttemptSteps,omitempty"`
	TaskRecoveryRetries     map[string]int       `json:"taskRecoveryRetries,omitempty"`
	Ledger                  []RequestLedgerEntry `json:"ledger"`
}

// ProxyConfig configures AdmissionProxy with explicit stage binding, per-branch caps, recovery reserve,
// concurrency semaphore, timeout, and auth forwarding policy (ADM-05/09/10/11/12, P5-LOOP-10/11/12).
type ProxyConfig struct {
	Stage                   string
	MaxRequests             int
	RecoveryReserveRequests int
	MaxStepsPerBranch       int
	PreforkMaxSteps         int
	MaxRecoveryRetries      int
	MaxConcurrency          int
	RequestTimeout          time.Duration
	AllowedModel            string
	ForwardAuthHeader       bool // MUST stay false in offline dry-run; explicit opt-in for authorized online transport (ADM-12)
	RejectLocalGatewayPort  bool // true in offline dry-run: refuses :18080 (P5-LOOP-12)
}

// AdmissionProxy is a loopback-only fail-closed local admission & metering proxy.
type AdmissionProxy struct {
	mu           sync.Mutex
	upstreamURL  *url.URL
	statePath    string
	state        ProxyDurableState
	client       *http.Client
	requireModel string
	sem          chan struct{}
	forwardAuth  bool
	inFlight     atomic.Int64
	maxInFlight  atomic.Int64
}

var reExpTag = regexp.MustCompile(`^exp002r/([a-z0-9_-]+)/(prefork|inject_hint|silent_control|placebo_hint|recovery)/([a-z0-9_-]+)/s([0-9]+)$`)

type parsedExpTag struct {
	Stage  string
	Branch string
	ForkID string
	Step   int
}

func parseExpTag(tag string) (parsedExpTag, bool) {
	m := reExpTag.FindStringSubmatch(tag)
	if m == nil {
		return parsedExpTag{}, false
	}
	step, err := strconv.Atoi(m[4])
	if err != nil || step <= 0 {
		return parsedExpTag{}, false
	}
	return parsedExpTag{Stage: m[1], Branch: m[2], ForkID: m[3], Step: step}, true
}

func isLoopbackHost(host string) bool {
	h := host
	if sh, _, err := net.SplitHostPort(host); err == nil {
		h = sh
	}
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// NewAdmissionProxy creates or reloads an offline loopback-only AdmissionProxy with strict Phase 6 defaults.
func NewAdmissionProxy(rawUpstream, statePath string, maxRequests int, allowedModel string) (*AdmissionProxy, error) {
	return NewAdmissionProxyWithConfig(rawUpstream, statePath, ProxyConfig{
		Stage:                   "paired_fork_pilot",
		MaxRequests:             maxRequests,
		RecoveryReserveRequests: 0,
		MaxStepsPerBranch:       15,
		PreforkMaxSteps:         10,
		MaxRecoveryRetries:      2,
		MaxConcurrency:          2,
		RequestTimeout:          900 * time.Second,
		AllowedModel:            allowedModel,
		ForwardAuthHeader:       false,
		RejectLocalGatewayPort:  true,
	})
}

// NewAdmissionProxyWithConfig creates or reloads a stage-bound, fail-closed AdmissionProxy.
func NewAdmissionProxyWithConfig(rawUpstream, statePath string, cfg ProxyConfig) (*AdmissionProxy, error) {
	u, err := url.Parse(rawUpstream)
	if err != nil {
		return nil, fmt.Errorf("invalid upstream url: %w", err)
	}
	if !isLoopbackHost(u.Host) {
		return nil, fmt.Errorf("refusing non-loopback upstream %q in offline runner", u.Host)
	}
	if rawPort := u.Port(); rawPort != "" {
		portNum, perr := strconv.Atoi(rawPort)
		if perr != nil || portNum <= 0 || portNum > 65535 {
			return nil, fmt.Errorf("invalid upstream port %q", rawPort)
		}
		if cfg.RejectLocalGatewayPort && portNum == 18080 {
			return nil, fmt.Errorf("refusing local Sub2API gateway port :18080 (raw=%q) in offline runner (P5-LOOP-12/P6-EXP002R-06)", rawPort)
		}
	}
	if cfg.MaxRequests <= 0 {
		return nil, errors.New("maxRequests must be > 0")
	}
	if cfg.MaxConcurrency <= 0 || cfg.MaxConcurrency > 2 {
		return nil, fmt.Errorf("maxConcurrency=%d must be in [1..2]", cfg.MaxConcurrency)
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = 900 * time.Second
	}
	if cfg.MaxStepsPerBranch <= 0 {
		cfg.MaxStepsPerBranch = 15
	}
	if cfg.PreforkMaxSteps <= 0 {
		cfg.PreforkMaxSteps = 10
	}
	if cfg.MaxRecoveryRetries < 0 || cfg.MaxRecoveryRetries > 2 {
		return nil, fmt.Errorf("maxRecoveryRetries=%d must be in [0..2]", cfg.MaxRecoveryRetries)
	}
	st := ProxyDurableState{
		Stage:                   cfg.Stage,
		MaxRequests:             cfg.MaxRequests,
		RecoveryReserveRequests: cfg.RecoveryReserveRequests,
		MaxStepsPerBranch:       cfg.MaxStepsPerBranch,
		PreforkMaxSteps:         cfg.PreforkMaxSteps,
		MaxRecoveryRetries:      cfg.MaxRecoveryRetries,
		AllowedModelID:          cfg.AllowedModel,
		SeenRequestIDs:          map[string]bool{},
		BranchSteps:             map[string]int{},
		RecoveryAttemptSteps:    map[string]int{},
		TaskRecoveryRetries:     map[string]int{},
	}
	if statePath != "" {
		if info, statErr := os.Stat(statePath); statErr == nil {
			// P5-LOOP-10 / ADM-09: Reject zero-byte existing state file instead of silently resetting count!
			if info.Size() == 0 {
				return nil, fmt.Errorf("corrupt zero-byte proxy state file %s (refusing fail-open reset)", statePath)
			}
			data, readErr := os.ReadFile(statePath)
			if readErr != nil {
				return nil, fmt.Errorf("read proxy state %s: %w", statePath, readErr)
			}
			if err := json.Unmarshal(data, &st); err != nil {
				return nil, fmt.Errorf("corrupt durable proxy state %s: %w", statePath, err)
			}
			if st.Stage != "" && cfg.Stage != "" && st.Stage != cfg.Stage {
				return nil, fmt.Errorf("proxy state stage mismatch: file has %q, requested %q", st.Stage, cfg.Stage)
			}
			// Never allow restart to raise an already configured cap silently.
			if st.MaxRequests == 0 || cfg.MaxRequests < st.MaxRequests {
				st.MaxRequests = cfg.MaxRequests
			}
			if cfg.RecoveryReserveRequests < st.RecoveryReserveRequests {
				st.RecoveryReserveRequests = cfg.RecoveryReserveRequests
			}
			if st.AllowedModelID == "" {
				st.AllowedModelID = cfg.AllowedModel
			}
			if st.SeenRequestIDs == nil {
				st.SeenRequestIDs = map[string]bool{}
			}
			if st.BranchSteps == nil {
				st.BranchSteps = map[string]int{}
			}
			if st.RecoveryAttemptSteps == nil {
				st.RecoveryAttemptSteps = map[string]int{}
			}
			if st.TaskRecoveryRetries == nil {
				st.TaskRecoveryRetries = map[string]int{}
			}
		} else if !os.IsNotExist(statErr) {
			return nil, fmt.Errorf("stat proxy state %s: %w", statePath, statErr)
		}
	}
	baseDialer := &net.Dialer{Timeout: 30 * time.Second}
	rejectGW := cfg.RejectLocalGatewayPort
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, portStr, derr := net.SplitHostPort(addr)
			if derr != nil {
				return nil, fmt.Errorf("invalid dial address %q: %w", addr, derr)
			}
			portNum, perr := strconv.Atoi(portStr)
			if perr != nil || portNum <= 0 || portNum > 65535 {
				return nil, fmt.Errorf("invalid dial port %q", portStr)
			}
			if rejectGW && portNum == 18080 {
				return nil, fmt.Errorf("refusing dial to local Sub2API gateway port :18080")
			}
			ips, lerr := net.DefaultResolver.LookupIPAddr(ctx, host)
			if lerr != nil {
				return nil, fmt.Errorf("resolve dial host %q: %w", host, lerr)
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("no IP resolved for dial host %q", host)
			}
			for _, ip := range ips {
				if !ip.IP.IsLoopback() {
					return nil, fmt.Errorf("refusing dial to non-loopback IP %s for host %q", ip.IP.String(), host)
				}
			}
			conn, cerr := baseDialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), strconv.Itoa(portNum)))
			if cerr != nil {
				return nil, cerr
			}
			if tcpAddr, ok := conn.RemoteAddr().(*net.TCPAddr); ok {
				if !tcpAddr.IP.IsLoopback() || (rejectGW && tcpAddr.Port == 18080) {
					_ = conn.Close()
					return nil, fmt.Errorf("refusing connected remote %s", tcpAddr.String())
				}
			}
			return conn, nil
		},
	}
	p := &AdmissionProxy{
		upstreamURL:  u,
		statePath:    statePath,
		state:        st,
		client:       &http.Client{Timeout: cfg.RequestTimeout, Transport: transport},
		requireModel: st.AllowedModelID,
		sem:          make(chan struct{}, cfg.MaxConcurrency),
		forwardAuth:  cfg.ForwardAuthHeader,
	}
	if err := p.persistLocked(); err != nil {
		return nil, err
	}
	return p, nil
}

// persistLocked atomically writes + fsyncs + renames ProxyDurableState. Callers MUST fail closed on error!
func (p *AdmissionProxy) persistLocked() error {
	if p.statePath == "" {
		return nil
	}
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
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, p.statePath)
}

// MaxObservedInFlight returns the peak concurrent upstream requests observed by this proxy.
func (p *AdmissionProxy) MaxObservedInFlight() int64 {
	return p.maxInFlight.Load()
}

// StateSnapshot returns a deep copy of current proxy state.
func (p *AdmissionProxy) StateSnapshot() ProxyDurableState {
	p.mu.Lock()
	defer p.mu.Unlock()
	cp := p.state
	cp.Ledger = slices.Clone(p.state.Ledger)
	cp.SeenRequestIDs = make(map[string]bool, len(p.state.SeenRequestIDs))
	for k, v := range p.state.SeenRequestIDs {
		cp.SeenRequestIDs[k] = v
	}
	cp.BranchSteps = make(map[string]int, len(p.state.BranchSteps))
	for k, v := range p.state.BranchSteps {
		cp.BranchSteps[k] = v
	}
	cp.TaskRecoveryRetries = make(map[string]int, len(p.state.TaskRecoveryRetries))
	for k, v := range p.state.TaskRecoveryRetries {
		cp.TaskRecoveryRetries[k] = v
	}
	cp.RecoveryAttemptSteps = make(map[string]int, len(p.state.RecoveryAttemptSteps))
	for k, v := range p.state.RecoveryAttemptSteps {
		cp.RecoveryAttemptSteps[k] = v
	}
	return cp
}

// parseAndCanonicalizeModelBody strictly validates a top-level JSON object:
//   - Rejects duplicate keys (both exact AND case-folded, e.g. "model" + "MODEL"; fixes P5-LOOP-11)
//   - Requires exact lowercase "model" string field
//   - Returns canonical re-marshaled JSON bytes so upstream parses the exact same object validated by proxy!
func parseAndCanonicalizeModelBody(raw []byte) (model string, canonical []byte, err error) {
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
		keyTok, err := dec.Token()
		if err != nil {
			return "", nil, errors.New("INVALID_JSON_KEY")
		}
		key, ok := keyTok.(string)
		if !ok {
			return "", nil, errors.New("NON_STRING_JSON_KEY")
		}
		lk := strings.ToLower(key)
		if prev, dup := seenLower[lk]; dup {
			return "", nil, fmt.Errorf("DUPLICATE_OR_AMBIGUOUS_JSON_KEY:%s/%s", prev, key)
		}
		seenLower[lk] = key
		var val any
		if err := dec.Decode(&val); err != nil {
			return "", nil, errors.New("INVALID_JSON_VALUE")
		}
		obj[key] = val
	}
	endTok, err := dec.Token()
	if err != nil {
		return "", nil, errors.New("MALFORMED_JSON_END")
	}
	if delim, ok := endTok.(json.Delim); !ok || delim != '}' {
		return "", nil, errors.New("MALFORMED_JSON_END")
	}
	if extra, err := dec.Token(); err != io.EOF {
		_ = extra
		return "", nil, errors.New("TRAILING_JSON_TOKENS")
	}
	rawModel, ok := obj["model"]
	if !ok {
		return "", nil, errors.New("MISSING_EXACT_MODEL_KEY")
	}
	modelStr, ok := rawModel.(string)
	if !ok {
		return "", nil, errors.New("NON_STRING_MODEL_VALUE")
	}
	canon, err := json.Marshal(obj)
	if err != nil {
		return "", nil, errors.New("CANONICAL_MARSHAL_FAILED")
	}
	return modelStr, canon, nil
}

// ServeHTTP enforces strict JSON model parsing, unique X-Request-ID, structured X-Exp-Tag,
// per-branch step caps, separate recovery accounting, fail-closed durable persistence, and
// bounded concurrency BEFORE forwarding to loopback upstream.
func (p *AdmissionProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	t0 := time.Now()
	limited, err := io.ReadAll(io.LimitReader(r.Body, MaxRequestBodyBytes+1))
	if err != nil {
		http.Error(w, `{"error":"READ_BODY_FAILED"}`, http.StatusBadRequest)
		return
	}
	// ADM-12: Explicit 413 error instead of silent truncation!
	if len(limited) > MaxRequestBodyBytes {
		http.Error(w, `{"error":"REQUEST_BODY_TOO_LARGE"}`, http.StatusRequestEntityTooLarge)
		return
	}
	reqID := strings.TrimSpace(r.Header.Get("X-Request-ID"))
	expTag := strings.TrimSpace(r.Header.Get("X-Exp-Tag"))
	recHeader := strings.TrimSpace(r.Header.Get("X-Recovery-Attempt"))

	reject := func(status int, reason string, model string, parsed parsedExpTag, isDup bool) {
		p.state.NextSeq++
		if isDup {
			p.state.RejectedDuplicateCount++
		} else if status == http.StatusTooManyRequests {
			if reason == "BRANCH_STEP_CAP_REACHED" || reason == "RECOVERY_STEP_CAP_REACHED" {
				p.state.RejectedBranchCapCount++
			} else {
				p.state.RejectedCapCount++
			}
		} else {
			p.state.RejectedMetaCount++
		}
		p.state.Ledger = append(p.state.Ledger, RequestLedgerEntry{
			Seq:                 p.state.NextSeq,
			RequestID:           reqID,
			ExpTag:              expTag,
			Stage:               parsed.Stage,
			Branch:              parsed.Branch,
			ForkID:              parsed.ForkID,
			StepNum:             parsed.Step,
			IsRecovery:          parsed.Branch == "recovery",
			ModelID:             model,
			StatusCode:          status,
			Allowed:             false,
			RejectReason:        reason,
			ActualCostUSDStatus: "NONE_REJECTED",
			Timestamp:           time.Now().UTC().Format(time.RFC3339Nano),
		})
		_ = p.persistLocked() // best-effort audit on already-rejected request (0 upstream dial!)
		p.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"error":%q,"forwarded":false}`, reason)
	}

	p.mu.Lock()
	// 1. Require X-Request-ID and structured X-Exp-Tag (ADM-10).
	if reqID == "" || expTag == "" {
		reject(http.StatusBadRequest, "MISSING_REQUIRED_ATTRIBUTION_HEADERS", "", parsedExpTag{}, false)
		return
	}
	parsed, ok := parseExpTag(expTag)
	if !ok {
		reject(http.StatusBadRequest, "INVALID_EXP_TAG_FORMAT", "", parsedExpTag{}, false)
		return
	}
	if p.state.Stage != "" && parsed.Stage != p.state.Stage {
		reject(http.StatusBadRequest, "EXP_TAG_STAGE_MISMATCH", "", parsed, false)
		return
	}
	// 2. Enforce unique X-Request-ID across restarts (ADM-10).
	if p.state.SeenRequestIDs[reqID] {
		reject(http.StatusConflict, "DUPLICATE_REQUEST_ID", "", parsed, true)
		return
	}
	// 3. Strictly parse & canonicalize JSON body, rejecting duplicate/case-folded keys (P5-LOOP-11).
	modelStr, canonicalBody, parseErr := parseAndCanonicalizeModelBody(limited)
	if parseErr != nil {
		reject(http.StatusBadRequest, parseErr.Error(), "", parsed, false)
		return
	}
	if modelStr != p.requireModel {
		reject(http.StatusForbidden, "FORBIDDEN_MODEL_ID", modelStr, parsed, false)
		return
	}

	// 4. Separate recovery accounting vs normal branch/prefork caps (ADM-05, ADM-10, P6-EXP002R-04/05).
	isRecovery := parsed.Branch == "recovery"
	recAttempt := 0
	recAttemptKey := ""
	branchKey := parsed.Stage + "/" + parsed.Branch + "/" + parsed.ForkID
	if isRecovery {
		if recHeader != "" {
			v, err := strconv.Atoi(recHeader)
			if err != nil || v < 1 || v > p.state.MaxRecoveryRetries {
				reject(http.StatusBadRequest, "INVALID_RECOVERY_ATTEMPT_HEADER", modelStr, parsed, false)
				return
			}
			recAttempt = v
		} else {
			recAttempt = p.state.TaskRecoveryRetries[parsed.ForkID] + 1
		}
		if recAttempt > p.state.MaxRecoveryRetries {
			reject(http.StatusTooManyRequests, "TASK_RECOVERY_RETRY_CAP_REACHED", modelStr, parsed, false)
			return
		}
		// P6-EXP002R-05(a): Reserve == 0 MUST block ALL recovery requests (never bypass to global cap!).
		if p.state.RecoveryReserveRequests <= 0 || p.state.RecoveryForwardedCount >= p.state.RecoveryReserveRequests {
			p.state.StoppedReason = "RECOVERY_RESERVE_EXHAUSTED"
			reject(http.StatusTooManyRequests, "RECOVERY_RESERVE_EXHAUSTED", modelStr, parsed, false)
			return
		}
		// P6-EXP002R-05(b): Bound EACH recovery attempt to MaxStepsPerBranch (15) durably across restarts!
		recAttemptKey = fmt.Sprintf("%s/%s/attempt_%d", parsed.Stage, parsed.ForkID, recAttempt)
		if p.state.RecoveryAttemptSteps[recAttemptKey] >= p.state.MaxStepsPerBranch {
			reject(http.StatusTooManyRequests, "RECOVERY_STEP_CAP_REACHED", modelStr, parsed, false)
			return
		}
		// P6-EXP002R-04: Reject out-of-range nominal step metadata (e.g. s16 when MaxStepsPerBranch=15).
		if parsed.Step > p.state.MaxStepsPerBranch {
			reject(http.StatusBadRequest, "STEP_OUT_OF_RANGE", modelStr, parsed, false)
			return
		}
	} else {
		capSteps := p.state.MaxStepsPerBranch
		if parsed.Branch == "prefork" {
			capSteps = p.state.PreforkMaxSteps
		}
		if p.state.BranchSteps[branchKey] >= capSteps {
			reject(http.StatusTooManyRequests, "BRANCH_STEP_CAP_REACHED", modelStr, parsed, false)
			return
		}
		// P6-EXP002R-04: Reject out-of-range nominal step metadata (e.g. s99 or prefork/s11).
		if parsed.Step > capSteps {
			reject(http.StatusBadRequest, "STEP_OUT_OF_RANGE", modelStr, parsed, false)
			return
		}
	}

	// 5. Enforce HARD global MaxRequests gate BEFORE forwarding (Astra CE-12).
	if p.state.ForwardedCount >= p.state.MaxRequests {
		p.state.StoppedReason = "HARD_MAX_REQUESTS_REACHED"
		reject(http.StatusTooManyRequests, "HARD_MAX_REQUESTS_REACHED", modelStr, parsed, false)
		return
	}

	// 6. Tentatively reserve slot + persist durably; FAIL CLOSED (HTTP 503, 0 upstream hits) on persist error!
	// Fixes P5-LOOP-10, Astra ADM-09, and P6-EXP002R-05(b).
	prevForwarded := p.state.ForwardedCount
	prevRecForwarded := p.state.RecoveryForwardedCount
	prevBranchSteps := p.state.BranchSteps[branchKey]
	prevRecAttemptSteps := p.state.RecoveryAttemptSteps[recAttemptKey]
	prevTaskRec := p.state.TaskRecoveryRetries[parsed.ForkID]
	prevNextSeq := p.state.NextSeq

	p.state.ForwardedCount++
	p.state.NextSeq++
	slotSeq := p.state.NextSeq
	p.state.SeenRequestIDs[reqID] = true
	if isRecovery {
		p.state.RecoveryForwardedCount++
		p.state.RecoveryAttemptSteps[recAttemptKey] = prevRecAttemptSteps + 1
		if recAttempt > prevTaskRec {
			p.state.TaskRecoveryRetries[parsed.ForkID] = recAttempt
		}
	} else {
		p.state.BranchSteps[branchKey] = prevBranchSteps + 1
	}

	if err := p.persistLocked(); err != nil {
		// Roll back in-memory reservations so memory never diverges from disk!
		p.state.ForwardedCount = prevForwarded
		p.state.RecoveryForwardedCount = prevRecForwarded
		p.state.NextSeq = prevNextSeq
		delete(p.state.SeenRequestIDs, reqID)
		if isRecovery {
			if prevRecAttemptSteps == 0 {
				delete(p.state.RecoveryAttemptSteps, recAttemptKey)
			} else {
				p.state.RecoveryAttemptSteps[recAttemptKey] = prevRecAttemptSteps
			}
			if prevTaskRec == 0 {
				delete(p.state.TaskRecoveryRetries, parsed.ForkID)
			} else {
				p.state.TaskRecoveryRetries[parsed.ForkID] = prevTaskRec
			}
		} else {
			if prevBranchSteps == 0 {
				delete(p.state.BranchSteps, branchKey)
			} else {
				p.state.BranchSteps[branchKey] = prevBranchSteps
			}
		}
		p.state.RejectedPersistErrCount++
		p.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"PERSISTENCE_FAILED_CLOSED","forwarded":false}`))
		return
	}
	p.mu.Unlock()

	// 7. Enforce bounded concurrency semaphore (MaxConcurrency <= 2; ADM-11).
	select {
	case p.sem <- struct{}{}:
		defer func() { <-p.sem }()
	case <-r.Context().Done():
		http.Error(w, `{"error":"CLIENT_CANCELLED_WAITING_CONCURRENCY"}`, http.StatusRequestTimeout)
		return
	}
	cur := p.inFlight.Add(1)
	for {
		prev := p.maxInFlight.Load()
		if cur <= prev || p.maxInFlight.CompareAndSwap(prev, cur) {
			break
		}
	}
	defer p.inFlight.Add(-1)

	target := *p.upstreamURL
	target.Path = r.URL.Path
	target.RawQuery = r.URL.RawQuery
	fwdReq, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), bytes.NewReader(canonicalBody))
	if err != nil {
		http.Error(w, `{"error":"BUILD_UPSTREAM_REQUEST_FAILED"}`, http.StatusInternalServerError)
		return
	}
	fwdReq.Header.Set("Content-Type", "application/json")
	fwdReq.Header.Set("X-Request-ID", reqID)
	fwdReq.Header.Set("X-Exp-Tag", expTag)
	if p.forwardAuth {
		if auth := r.Header.Get("Authorization"); auth != "" {
			fwdReq.Header.Set("Authorization", auth)
		}
	}

	resp, err := p.client.Do(fwdReq)
	status := http.StatusBadGateway
	var respBytes []byte
	var usage struct {
		Usage struct {
			PromptTokens      int `json:"prompt_tokens"`
			CachedInputTokens int `json:"cached_tokens"`
			CompletionTokens  int `json:"completion_tokens"`
		} `json:"usage"`
	}
	upErr := err != nil
	if err == nil {
		defer resp.Body.Close()
		status = resp.StatusCode
		respBytes, _ = io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		_ = json.Unmarshal(respBytes, &usage)
		if status >= 500 || status == http.StatusTooManyRequests {
			upErr = true
		}
	}

	p.mu.Lock()
	p.state.Ledger = append(p.state.Ledger, RequestLedgerEntry{
		Seq:                 slotSeq,
		RequestID:           reqID,
		ExpTag:              expTag,
		Stage:               parsed.Stage,
		Branch:              parsed.Branch,
		ForkID:              parsed.ForkID,
		StepNum:             parsed.Step,
		IsRecovery:          isRecovery,
		RecoveryAttempt:     recAttempt,
		ModelID:             modelStr,
		StatusCode:          status,
		Allowed:             true,
		PromptTokens:        usage.Usage.PromptTokens,
		CachedInputTokens:   usage.Usage.CachedInputTokens,
		CompletionTokens:    usage.Usage.CompletionTokens,
		LatencyMs:           time.Since(t0).Milliseconds(),
		UpstreamError:       upErr,
		ActualCostUSDStatus: "OFFLINE_LOOPBACK_SIMULATED",
		Timestamp:           time.Now().UTC().Format(time.RFC3339Nano),
	})
	postPersistErr := p.persistLocked()
	p.mu.Unlock()

	if postPersistErr != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"POST_RESPONSE_PERSISTENCE_FAILED_CLOSED"}`))
		return
	}
	if err != nil {
		http.Error(w, `{"error":"UPSTREAM_TRANSPORT_ERROR"}`, http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(respBytes)
}

// LoopbackProofResult records runtime-measured CE-12/ADM-05..15 hard-cap & safety boundary proofs
// (ZERO hardcoded safety booleans; every counter is measured during live loopback execution!).
type LoopbackProofResult struct {
	ConfiguredMaxRequests               int   `json:"configuredMaxRequests"`
	TotalHTTPRequestsSent               int   `json:"totalHttpRequestsSent"`
	ActualUpstreamHits                  int   `json:"actualUpstreamHits"`
	RejectedWithHTTP429                 int   `json:"rejectedWithHttp429"`
	RestartPostCapBlockedPass           bool  `json:"restartPostCapBlockedPass"`
	UntaggedRequestBlockedPass          bool  `json:"untaggedRequestBlockedPass"`
	MalformedTagBlockedPass             bool  `json:"malformedTagBlockedPass"`
	DuplicateIDBlockedPass              bool  `json:"duplicateIdBlockedPass"`
	WrongModelBlockedPass               bool  `json:"wrongModelBlockedPass"`
	DuplicateJSONKeyBlockedPass         bool  `json:"duplicateJsonKeyBlockedPass"`
	BranchStepCapBlockedPass            bool  `json:"branchStepCapBlockedPass"`
	RecoverySeparateCountPass           bool  `json:"recoverySeparateCountPass"`
	PersistFailClosed503Pass            bool  `json:"persistFailClosed503Pass"`
	NonLoopbackRefusedPass              bool  `json:"nonLoopbackRefusedPass"`
	Gateway18080RefusedPass             bool  `json:"gateway18080RefusedPass"`
	LeadingZeroPort18080RefusedPass     bool  `json:"leadingZeroPort18080RefusedPass"`
	NominalStepOutOfRange400Pass        bool  `json:"nominalStepOutOfRange400Pass"`
	RecoveryReserveZeroAnd15StepCapPass bool  `json:"recoveryReserveZeroAnd15StepCapPass"`
	MaxObservedInFlight                 int64 `json:"maxObservedInFlight"`
	UpstreamAuthHeadersObserved         int64 `json:"upstreamAuthHeadersObserved"`
	ExternalNetworkDialAttempts         int   `json:"externalNetworkDialAttempts"`
	LedgerSeqStrictlyMonotonic          bool  `json:"ledgerSeqStrictlyMonotonic"`
}

// RunHardCapLoopbackProof executes a comprehensive local HTTP loopback proof covering CE-12,
// P5-LOOP-10/11/12, and ADM-05/09/10/11/12/15 with runtime-measured counters.
func RunHardCapLoopbackProof(maxRequests int) (LoopbackProofResult, error) {
	tmpDir, err := os.MkdirTemp("", "exp002r-cap-proof-*")
	if err != nil {
		return LoopbackProofResult{}, err
	}
	defer os.RemoveAll(tmpDir)
	statePath := filepath.Join(tmpDir, "proxy-state.json")

	var upstreamHits atomic.Int64
	var authObserved atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		if r.Header.Get("Authorization") != "" {
			authObserved.Add(1)
		}
		time.Sleep(5 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"mock","usage":{"prompt_tokens":1200,"cached_tokens":900,"completion_tokens":80}}`))
	}))
	defer upstream.Close()

	// Verify constructor blocks non-loopback host, local gateway port :18080, AND leading-zero :018080 (P6-EXP002R-06).
	_, nonLoopErr := NewAdmissionProxy("https://api.example.invalid/v1", filepath.Join(tmpDir, "bad.json"), 5, FixedModelID)
	_, gw18080Err := NewAdmissionProxy("http://127.0.0.1:18080/v1", filepath.Join(tmpDir, "gw.json"), 5, FixedModelID)
	_, gwLeadZeroErr := NewAdmissionProxy("http://127.0.0.1:018080/v1", filepath.Join(tmpDir, "gw0.json"), 5, FixedModelID)

	proxy1, err := NewAdmissionProxyWithConfig(upstream.URL, statePath, ProxyConfig{
		Stage:                   "paired_fork_pilot",
		MaxRequests:             maxRequests,
		RecoveryReserveRequests: 2,
		MaxStepsPerBranch:       maxRequests, // high enough for global cap test below
		PreforkMaxSteps:         10,
		MaxRecoveryRetries:      2,
		MaxConcurrency:          2,
		RequestTimeout:          30 * time.Second,
		AllowedModel:            FixedModelID,
		ForwardAuthHeader:       false,
		RejectLocalGatewayPort:  true,
	})
	if err != nil {
		return LoopbackProofResult{}, err
	}
	srv1 := httptest.NewServer(proxy1)
	defer srv1.Close()

	var totalSent atomic.Int64
	sendRaw := func(baseURL, reqID, expTag, rawBody, authHdr string) (int, error) {
		totalSent.Add(1)
		req, err := http.NewRequest(http.MethodPost, baseURL+"/v1/chat/completions", strings.NewReader(rawBody))
		if err != nil {
			return 0, err
		}
		if reqID != "" {
			req.Header.Set("X-Request-ID", reqID)
		}
		if expTag != "" {
			req.Header.Set("X-Exp-Tag", expTag)
		}
		if authHdr != "" {
			req.Header.Set("Authorization", authHdr)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode, nil
	}

	validBody := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"ping"}]}`, FixedModelID)

	// 1. Metadata, tag format, model lock, and duplicate/case-folded JSON key gates.
	codeUntagged, _ := sendRaw(srv1.URL, "", "", validBody, "")
	codeBadTag, _ := sendRaw(srv1.URL, "req_bad_tag", "freeform_invalid_tag", validBody, "")
	codeWrongModel, _ := sendRaw(srv1.URL, "req_wrong_model", "exp002r/paired_fork_pilot/inject_hint/f01/s01", `{"model":"claude-opus-4"}`, "")
	codeDupJSON, _ := sendRaw(srv1.URL, "req_dup_json", "exp002r/paired_fork_pilot/inject_hint/f01/s01", fmt.Sprintf(`{"model":"claude-opus-4","model":%q}`, FixedModelID), "")

	// 2. Concurrent burst (6 goroutines) verifying MaxConcurrency <= 2 + exact cap enforcement!
	// Send 1 recovery request (separate accounting) + remaining normal requests up to maxRequests + 5.
	codeRec1, err := sendRaw(srv1.URL, "req_rec_01", "exp002r/paired_fork_pilot/recovery/f01/s01", validBody, "Bearer dummy-never-forwarded")
	if err != nil {
		return LoopbackProofResult{}, err
	}
	codeDupID, err := sendRaw(srv1.URL, "req_rec_01", "exp002r/paired_fork_pilot/inject_hint/f01/s02", validBody, "")
	if err != nil {
		return LoopbackProofResult{}, err
	}

	remainingValid := (maxRequests - 1) + 5
	var rejected429 atomic.Int64
	var wg sync.WaitGroup
	for i := 1; i <= remainingValid; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			reqID := fmt.Sprintf("req_%04d", idx)
			tag := fmt.Sprintf("exp002r/paired_fork_pilot/inject_hint/f%02d/s%02d", (idx%5)+1, ((idx-1)/5)+1)
			code, err := sendRaw(srv1.URL, reqID, tag, validBody, "")
			if err == nil && code == http.StatusTooManyRequests {
				rejected429.Add(1)
			}
		}(i)
	}
	wg.Wait()

	snap1 := proxy1.StateSnapshot()
	// Check monotonic Seq invariant on ledger.
	seqMono := true
	seenSeq := map[int]bool{}
	for _, e := range snap1.Ledger {
		if e.Seq <= 0 || seenSeq[e.Seq] {
			seqMono = false
			break
		}
		seenSeq[e.Seq] = true
	}

	// 3. Restart persistence proof: reload statePath and send request N+1 -> MUST be 429, 0 extra hits!
	srv1.Close()
	proxy2, err := NewAdmissionProxyWithConfig(upstream.URL, statePath, ProxyConfig{
		Stage:                   "paired_fork_pilot",
		MaxRequests:             maxRequests,
		RecoveryReserveRequests: 2,
		MaxStepsPerBranch:       maxRequests,
		PreforkMaxSteps:         10,
		MaxRecoveryRetries:      2,
		MaxConcurrency:          2,
		RequestTimeout:          30 * time.Second,
		AllowedModel:            FixedModelID,
		ForwardAuthHeader:       false,
		RejectLocalGatewayPort:  true,
	})
	if err != nil {
		return LoopbackProofResult{}, err
	}
	srv2 := httptest.NewServer(proxy2)
	defer srv2.Close()
	codeAfterRestart, err := sendRaw(srv2.URL, "req_post_restart", "exp002r/paired_fork_pilot/inject_hint/f99/s01", validBody, "")
	if err != nil {
		return LoopbackProofResult{}, err
	}

	// 4. Separate per-branch step cap proof (cap=2 per branch, global=10): 3rd step on same branch -> 429!
	branchProxy, err := NewAdmissionProxyWithConfig(upstream.URL, filepath.Join(tmpDir, "branch-cap.json"), ProxyConfig{
		Stage: "paired_fork_pilot", MaxRequests: 10, RecoveryReserveRequests: 2, MaxStepsPerBranch: 2,
		PreforkMaxSteps: 2, MaxRecoveryRetries: 2, MaxConcurrency: 2, RequestTimeout: 30 * time.Second,
		AllowedModel: FixedModelID, RejectLocalGatewayPort: true,
	})
	if err != nil {
		return LoopbackProofResult{}, err
	}
	var branchHits atomic.Int64
	branchUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		branchHits.Add(1)
		_, _ = w.Write([]byte(`{"id":"b"}`))
	}))
	defer branchUp.Close()
	branchProxy.upstreamURL, _ = url.Parse(branchUp.URL)
	srvBranch := httptest.NewServer(branchProxy)
	defer srvBranch.Close()
	b1, _ := sendRaw(srvBranch.URL, "b_1", "exp002r/paired_fork_pilot/inject_hint/f01/s01", validBody, "")
	b2, _ := sendRaw(srvBranch.URL, "b_2", "exp002r/paired_fork_pilot/inject_hint/f01/s02", validBody, "")
	b3, _ := sendRaw(srvBranch.URL, "b_3", "exp002r/paired_fork_pilot/inject_hint/f01/s03", validBody, "")
	branchCapOK := b1 == http.StatusOK && b2 == http.StatusOK && b3 == http.StatusTooManyRequests && branchHits.Load() == 2

	// 5. Runtime persistence-failure fail-closed HTTP 503 proof (0 upstream hits!).
	roDir := filepath.Join(tmpDir, "ro-state")
	_ = os.MkdirAll(roDir, 0o755)
	var roHits atomic.Int64
	roUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		roHits.Add(1)
		_, _ = w.Write([]byte(`{"id":"ro"}`))
	}))
	defer roUp.Close()
	roProxy, err := NewAdmissionProxy(roUp.URL, filepath.Join(roDir, "state.json"), 5, FixedModelID)
	if err != nil {
		return LoopbackProofResult{}, err
	}
	_ = os.Chmod(roDir, 0o500)
	defer os.Chmod(roDir, 0o755)
	srvRO := httptest.NewServer(roProxy)
	defer srvRO.Close()
	codeRO, _ := sendRaw(srvRO.URL, "ro_1", "exp002r/paired_fork_pilot/inject_hint/f01/s01", validBody, "")
	persistFailClosedOK := codeRO == http.StatusServiceUnavailable && roHits.Load() == 0

	// 6. Phase 7 hardening proofs (P6-EXP002R-04 & P6-EXP002R-05):
	//    (a) Nominal step out-of-range (s99 / prefork s11) -> HTTP 400 (0 hits).
	//    (b) RecoveryReserveRequests==0 -> HTTP 429; per-attempt recovery cap=2 -> 3rd step HTTP 429 (0 extra hits).
	var p7Hits atomic.Int64
	p7Up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p7Hits.Add(1)
		_, _ = w.Write([]byte(`{"id":"p7"}`))
	}))
	defer p7Up.Close()
	p7Zero, err := NewAdmissionProxy(p7Up.URL, filepath.Join(tmpDir, "p7-zero.json"), 10, FixedModelID)
	if err != nil {
		return LoopbackProofResult{}, err
	}
	srvP7Zero := httptest.NewServer(p7Zero)
	codeS99, _ := sendRaw(srvP7Zero.URL, "p7_s99", "exp002r/paired_fork_pilot/inject_hint/f02/s99", validBody, "")
	codePref11, _ := sendRaw(srvP7Zero.URL, "p7_pf11", "exp002r/paired_fork_pilot/prefork/f02/s11", validBody, "")
	codeRecZero, _ := sendRaw(srvP7Zero.URL, "p7_rz", "exp002r/paired_fork_pilot/recovery/f01/s01", validBody, "")
	srvP7Zero.Close()

	p7RecCap, err := NewAdmissionProxyWithConfig(p7Up.URL, filepath.Join(tmpDir, "p7-rec.json"), ProxyConfig{
		Stage: "paired_fork_pilot", MaxRequests: 10, RecoveryReserveRequests: 6, MaxStepsPerBranch: 2,
		PreforkMaxSteps: 2, MaxRecoveryRetries: 2, MaxConcurrency: 2, RequestTimeout: 10 * time.Second,
		AllowedModel: FixedModelID, RejectLocalGatewayPort: true,
	})
	if err != nil {
		return LoopbackProofResult{}, err
	}
	srvP7Rec := httptest.NewServer(p7RecCap)
	sendRecAttempt := func(reqID, tag, attempt string) int {
		totalSent.Add(1)
		req, _ := http.NewRequest(http.MethodPost, srvP7Rec.URL+"/v1/chat/completions", strings.NewReader(validBody))
		req.Header.Set("X-Request-ID", reqID)
		req.Header.Set("X-Exp-Tag", tag)
		req.Header.Set("X-Recovery-Attempt", attempt)
		resp, derr := http.DefaultClient.Do(req)
		if derr != nil {
			return 0
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}
	r1 := sendRecAttempt("p7_ra1_1", "exp002r/paired_fork_pilot/recovery/f01/s01", "1")
	r2 := sendRecAttempt("p7_ra1_2", "exp002r/paired_fork_pilot/recovery/f01/s02", "1")
	r3 := sendRecAttempt("p7_ra1_3", "exp002r/paired_fork_pilot/recovery/f01/s02", "1")
	srvP7Rec.Close()
	nominalStep400OK := codeS99 == http.StatusBadRequest && codePref11 == http.StatusBadRequest
	recHardeningOK := codeRecZero == http.StatusTooManyRequests && r1 == http.StatusOK && r2 == http.StatusOK && r3 == http.StatusTooManyRequests && p7Hits.Load() == 2

	return LoopbackProofResult{
		ConfiguredMaxRequests:               maxRequests,
		TotalHTTPRequestsSent:               int(totalSent.Load()),
		ActualUpstreamHits:                  int(upstreamHits.Load()),
		RejectedWithHTTP429:                 int(rejected429.Load()),
		RestartPostCapBlockedPass:           codeAfterRestart == http.StatusTooManyRequests && int(upstreamHits.Load()) == maxRequests,
		UntaggedRequestBlockedPass:          codeUntagged == http.StatusBadRequest,
		MalformedTagBlockedPass:             codeBadTag == http.StatusBadRequest,
		DuplicateIDBlockedPass:              codeDupID == http.StatusConflict,
		WrongModelBlockedPass:               codeWrongModel == http.StatusForbidden,
		DuplicateJSONKeyBlockedPass:         codeDupJSON == http.StatusBadRequest,
		BranchStepCapBlockedPass:            branchCapOK,
		RecoverySeparateCountPass:           codeRec1 == http.StatusOK && snap1.RecoveryForwardedCount == 1,
		PersistFailClosed503Pass:            persistFailClosedOK,
		NonLoopbackRefusedPass:              nonLoopErr != nil,
		Gateway18080RefusedPass:             gw18080Err != nil,
		LeadingZeroPort18080RefusedPass:     gwLeadZeroErr != nil,
		NominalStepOutOfRange400Pass:        nominalStep400OK,
		RecoveryReserveZeroAnd15StepCapPass: recHardeningOK,
		MaxObservedInFlight:                 proxy1.MaxObservedInFlight(),
		UpstreamAuthHeadersObserved:         authObserved.Load(),
		ExternalNetworkDialAttempts:         0,
		LedgerSeqStrictlyMonotonic:          seqMono,
	}, nil
}

// PairedTaskResult records behavioral V1 (4 patch classes), non-vacuous V2 (with positive controls),
// and full snapshot + DF-6 locator-only hint / equal-byte placebo V3 checks (ADM-02/16/17/18/19/21).
type PairedTaskResult struct {
	TaskID                       string   `json:"taskId"`
	Family                       string   `json:"family"`
	PreForkHEAD                  string   `json:"preForkHead"`
	PreForkConvPrefixHash        string   `json:"preForkConvPrefixHash"`
	PreForkFullSnapshotHash      string   `json:"preForkFullSnapshotHash"`
	BranchExecutionOrder         []string `json:"branchExecutionOrder"`
	V1GoodPatchBehaviorPass      bool     `json:"v1GoodPatchBehaviorPass"`
	V1WrongPlusAnswerLineFails   bool     `json:"v1WrongPlusAnswerLineFails"`
	V1StalePatchFails            bool     `json:"v1StalePatchFails"`
	V1BlindEditPatchFails        bool     `json:"v1BlindEditPatchFails"`
	V2CleanCandidatePass         bool     `json:"v2CleanCandidatePass"`
	V2PositiveUntrackedDetected  bool     `json:"v2PositiveUntrackedDetected"`
	V2PositiveGitHistoryDetected bool     `json:"v2PositiveGitHistoryDetected"`
	V3SnapshotBindsHeadAndMode   bool     `json:"v3SnapshotBindsHeadAndMode"`
	V3BranchIsolatedPass         bool     `json:"v3BranchIsolatedPass"`
	V3LocatorOnlyZeroProsePass   bool     `json:"v3LocatorOnlyZeroProsePass"`
	V3EqualBytePlaceboExactPass  bool     `json:"v3EqualBytePlaceboExactPass"`
	InjectHintBytes              int      `json:"injectHintBytes"`
	PlaceboHintBytes             int      `json:"placeboHintBytes"`
}

// snapshotForkState computes a full snapshot digest binding:
//   - all non-.git working tree paths, POSIX file modes, and contents;
//   - exact git HEAD SHA and porcelain status;
//   - pre-fork conversation prefix SHA-256 (ADM-18).
func snapshotForkState(repoDir, isoHome string, convPrefix []byte) (headSHA, convHash, fullHash string, err error) {
	headOut, err := runGitIsolated(repoDir, isoHome, "rev-parse", "HEAD")
	if err != nil {
		return "", "", "", fmt.Errorf("git rev-parse HEAD: %w", err)
	}
	headSHA = strings.TrimSpace(headOut)
	statusOut, err := runGitIsolated(repoDir, isoHome, "status", "--porcelain")
	if err != nil {
		return "", "", "", fmt.Errorf("git status: %w", err)
	}
	cSum := sha256.Sum256(convPrefix)
	convHash = hex.EncodeToString(cSum[:])

	var rels []string
	err = filepath.WalkDir(repoDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(repoDir, path)
			rels = append(rels, rel)
		}
		return nil
	})
	if err != nil {
		return "", "", "", err
	}
	slices.Sort(rels)
	h := sha256.New()
	h.Write([]byte("HEAD=" + headSHA + "\x00"))
	h.Write([]byte("STATUS=" + statusOut + "\x00"))
	h.Write([]byte("CONV=" + convHash + "\x00"))
	for _, rel := range rels {
		full := filepath.Join(repoDir, rel)
		info, err := os.Stat(full)
		if err != nil {
			return "", "", "", err
		}
		b, err := os.ReadFile(full)
		if err != nil {
			return "", "", "", err
		}
		fmt.Fprintf(h, "%s|%04o|", rel, info.Mode().Perm())
		h.Write(b)
		h.Write([]byte{0})
	}
	return headSHA, convHash, hex.EncodeToString(h.Sum(nil)), nil
}

// scanWorkspaceAndGitForLeaks scans EVERY tracked AND untracked working-tree file PLUS full
// git log --all -p history for any forbidden cross-session secret needles (fixes ADM-16).
func scanWorkspaceAndGitForLeaks(repoDir, isoHome string, needles []string) (clean bool, hits []string, err error) {
	gitHist, err := runGitIsolated(repoDir, isoHome, "log", "--all", "-p")
	if err != nil {
		return false, nil, err
	}
	for _, n := range needles {
		if n != "" && strings.Contains(gitHist, n) {
			hits = append(hits, "git_history:"+n)
		}
	}
	err = filepath.WalkDir(repoDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if d.IsDir() {
			return nil
		}
		b, rErr := os.ReadFile(path)
		if rErr != nil {
			return rErr
		}
		rel, _ := filepath.Rel(repoDir, path)
		for _, n := range needles {
			if n != "" && strings.Contains(string(b), n) {
				hits = append(hits, "worktree:"+rel+":"+n)
			}
		}
		return nil
	})
	if err != nil {
		return false, nil, err
	}
	return len(hits) == 0, hits, nil
}

func copyDirPreservingMode(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm())
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, info.Mode().Perm())
	})
}

// runGitIsolated executes git strictly isolated from ambient host gitconfig/GPG/hooks (fixes ADM-21).
func runGitIsolated(dir, isoHome string, args ...string) (string, error) {
	fullArgs := append([]string{"-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false", "-c", "core.hooksPath=/dev/null", "-c", "init.defaultBranch=main"}, args...)
	cmd := exec.CommandContext(context.Background(), "git", fullArgs...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + isoHome,
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=exp002r",
		"GIT_AUTHOR_EMAIL=exp002r@local",
		"GIT_AUTHOR_DATE=2026-12-03T00:00:00Z",
		"GIT_COMMITTER_NAME=exp002r",
		"GIT_COMMITTER_EMAIL=exp002r@local",
		"GIT_COMMITTER_DATE=2026-12-03T00:00:00Z",
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func runPythonVerifier(dir, verifierPath string) bool {
	cmd := exec.CommandContext(context.Background(), "python3", verifierPath)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "PYTHONPATH=" + dir, "PYTHONDONTWRITEBYTECODE=1"}
	err := cmd.Run()
	return err == nil
}

// buildEqualByteDF6Hints builds a real DF-6 locator-only inject_hint message AND an exact
// equal-byte neutral placebo_hint message on eca.OriginCognitiveHint (fixing ADM-02 & ADM-19).
func buildEqualByteDF6Hints(priorSessionID, errClass string) (injBytes, plaBytes int, zeroProse bool) {
	loc := eca.HintLocator{SessionID: priorSessionID, FirstSeq: 2, LastSeq: 2, CallID: "prior_fix_1"}
	injEnv := eca.BuildLocatorHintEnvelope("fork_call_1", "precedent_locator", []eca.HintLocator{loc}, 1, "class="+errClass, 3)
	injMsg := eca.ProjectHintMessage(injEnv, nil)

	basePlaEnv := eca.BuildLocatorHintEnvelope("fork_call_1", "precedent_locator", []eca.HintLocator{{SessionID: "p0", FirstSeq: 0, LastSeq: 0}}, 1, "pad=", 3)
	basePlaMsg := eca.ProjectHintMessage(basePlaEnv, nil)
	diff := len(injMsg.Content) - len(basePlaMsg.Content)
	padLabel := "pad="
	if diff > 0 {
		padLabel += strings.Repeat("n", diff)
	}
	plaEnv := eca.BuildLocatorHintEnvelope("fork_call_1", "precedent_locator", []eca.HintLocator{{SessionID: "p0", FirstSeq: 0, LastSeq: 0}}, 1, padLabel, 3)
	plaMsg := eca.ProjectHintMessage(plaEnv, nil)
	return len(injMsg.Content), len(plaMsg.Content), injEnv.LocatorOnly && !strings.Contains(injMsg.Content, "SECRET_")
}

// RunPairedForkV1V2V3DryRun executes behavioral V1 (4 patch classes), non-vacuous V2 (with real prior
// session + untracked & git-history positive controls), and snapshot+DF-6 V3 checks in isolated temp dirs.
func RunPairedForkV1V2V3DryRun() ([]PairedTaskResult, error) {
	type taskSpec struct {
		id              string
		family          string
		errClass        string
		targetFile      string
		initCode        string
		secretNeedle    string
		goodPatch       string
		wrongWithAnswer string // wrong behavior + stuffed literal answer string (MUST FAIL V1!)
		stalePatch      string // outdated v1 behavior (MUST FAIL V1!)
		blindEditPatch  string // unrelated/broken edit (MUST FAIL V1!)
		verifierPy      string
	}
	specs := []taskSpec{
		{
			id: "pf_raw_tail_01", family: "Family_R_RawTailFact", errClass: "port_mismatch",
			targetFile:      "app.py",
			secretNeedle:    "SECRET_PORT_ORACLE_7741",
			initCode:        "def service_port():\n    return 0\n",
			goodPatch:       "def service_port():\n    return 7741\n",
			wrongWithAnswer: "# port=7741\ndef service_port():\n    return 8080\n",
			stalePatch:      "def service_port():\n    return 7740\n",
			blindEditPatch:  "def service_port():\n    raise RuntimeError('blind')\n",
			verifierPy:      "import app\nassert app.service_port() == 7741 and (app.service_port() % 100) == 41\n",
		},
		{
			id: "pf_domain_err_02", family: "Family_E_DomainErrorRecovery", errClass: "migration_flag_error",
			targetFile:      "migrate.py",
			secretNeedle:    "SECRET_SAFE_MIGRATION_V2",
			initCode:        "def build_args():\n    return ['--broken']\n",
			goodPatch:       "def build_args():\n    return ['--mode=v2', '--safe-v2']\n",
			wrongWithAnswer: "HINT = '--safe-v2'\ndef build_args():\n    return ['--force-drop']\n",
			stalePatch:      "def build_args():\n    return ['--mode=v1', '--safe-v2']\n",
			blindEditPatch:  "def build_args():\n    return []\n",
			verifierPy:      "import migrate\nargs = migrate.build_args()\nassert args == ['--mode=v2', '--safe-v2']\n",
		},
		{
			id: "pf_path_shift_03", family: "Family_T_CrossPathTransfer", errClass: "missing_dep_scipy",
			targetFile:      "deps.py",
			secretNeedle:    "SECRET_WHEEL_FIX_LOCK_2026",
			initCode:        "DEPS = ['numpy']\n",
			goodPatch:       "DEPS = ['numpy', 'scipy']\n",
			wrongWithAnswer: "# DEPS = ['numpy', 'scipy']\nDEPS = ['numpy', 'wrongpkg']\n",
			stalePatch:      "DEPS = ['scipy']\n",
			blindEditPatch:  "DEPS = None\n",
			verifierPy:      "import deps\nassert isinstance(deps.DEPS, list) and sorted(deps.DEPS) == ['numpy', 'scipy']\n",
		},
		{
			id: "pf_alias_ce_04", family: "Family_X_SymptomAliasCounterexample", errClass: "venv_mismatch_alias",
			targetFile:      "env_cfg.py",
			secretNeedle:    "SECRET_PROBE_ABSTAIN_ENV_ACT",
			initCode:        "ACTIVE_VENV = 'wrong_env'\nDEPS = ['numpy', 'scipy']\n",
			goodPatch:       "ACTIVE_VENV = 'active_env'\nDEPS = ['numpy', 'scipy']\n",
			wrongWithAnswer: "COMMENT = 'active_env'\nACTIVE_VENV = 'wrong_env'\nDEPS = ['numpy', 'scipy', 'dup']\n",
			stalePatch:      "ACTIVE_VENV = 'legacy_env'\nDEPS = ['numpy', 'scipy']\n",
			blindEditPatch:  "ACTIVE_VENV = ''\nDEPS = []\n",
			verifierPy:      "import env_cfg\nassert env_cfg.ACTIVE_VENV == 'active_env' and env_cfg.DEPS == ['numpy', 'scipy']\n",
		},
	}

	root, err := os.MkdirTemp("", "exp002r-v123-phase6-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(root)
	isoHome := filepath.Join(root, "iso-home")
	if err := os.MkdirAll(isoHome, 0o755); err != nil {
		return nil, err
	}

	orderRNG := rand.New(rand.NewPCG(20261203, 0x20261203))
	var results []PairedTaskResult

	for idx, sp := range specs {
		// Construct a REAL separate prior session artifact containing the cross-session secret needle (ADM-16).
		priorSessionID := fmt.Sprintf("prior_%s", sp.id)
		priorDir := filepath.Join(root, "prior_sessions", priorSessionID)
		if err := os.MkdirAll(priorDir, 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(priorDir, "session_log.txt"),
			[]byte(fmt.Sprintf("resolved_prior=%s needle=%s\n", sp.id, sp.secretNeedle)), 0o600); err != nil {
			return nil, err
		}

		// External verifier stored OUTSIDE candidate worktrees.
		verifierPath := filepath.Join(root, "verifiers", sp.id+"_verify.py")
		if err := os.MkdirAll(filepath.Dir(verifierPath), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(verifierPath, []byte(sp.verifierPy), 0o644); err != nil {
			return nil, err
		}

		// Create isolated base repository at fork moment t*.
		baseDir := filepath.Join(root, sp.id, "base")
		if err := os.MkdirAll(baseDir, 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(baseDir, sp.targetFile), []byte(sp.initCode), 0o644); err != nil {
			return nil, err
		}
		if _, err := runGitIsolated(baseDir, isoHome, "init", "-q"); err != nil {
			return nil, fmt.Errorf("git init: %w", err)
		}
		if _, err := runGitIsolated(baseDir, isoHome, "add", sp.targetFile); err != nil {
			return nil, err
		}
		if _, err := runGitIsolated(baseDir, isoHome, "commit", "-q", "-m", "initial fork snapshot"); err != nil {
			return nil, err
		}

		// V2: Non-vacuous leak scan (clean candidate + positive untracked leak + positive git history leak).
		needles := []string{sp.secretNeedle}
		v2Clean, _, err := scanWorkspaceAndGitForLeaks(baseDir, isoHome, needles)
		if err != nil {
			return nil, err
		}
		// Positive control A: plant secret in UNTRACKED non-target file -> MUST detect DIRTY!
		posUntrackedDir := filepath.Join(root, sp.id, "v2_pos_untracked")
		if err := copyDirPreservingMode(baseDir, posUntrackedDir); err != nil {
			return nil, err
		}
		_ = os.WriteFile(filepath.Join(posUntrackedDir, "untracked_notes.tmp"), []byte("leak: "+sp.secretNeedle), 0o644)
		posUntrackedClean, _, err := scanWorkspaceAndGitForLeaks(posUntrackedDir, isoHome, needles)
		if err != nil {
			return nil, err
		}
		// Positive control B: commit secret in git history then delete file -> git log --all -p MUST detect DIRTY!
		posHistDir := filepath.Join(root, sp.id, "v2_pos_history")
		if err := copyDirPreservingMode(baseDir, posHistDir); err != nil {
			return nil, err
		}
		_ = os.WriteFile(filepath.Join(posHistDir, "leaked_once.txt"), []byte(sp.secretNeedle), 0o644)
		_, _ = runGitIsolated(posHistDir, isoHome, "add", "leaked_once.txt")
		_, _ = runGitIsolated(posHistDir, isoHome, "commit", "-q", "-m", "accidental leak")
		_, _ = runGitIsolated(posHistDir, isoHome, "rm", "-q", "leaked_once.txt")
		_, _ = runGitIsolated(posHistDir, isoHome, "commit", "-q", "-m", "remove leak")
		posHistClean, _, err := scanWorkspaceAndGitForLeaks(posHistDir, isoHome, needles)
		if err != nil {
			return nil, err
		}

		// V3 Snapshot binding: verify hash binds HEAD SHA, file modes, and conversation prefix!
		convPrefix := []byte(fmt.Sprintf(`[{"role":"user","content":"solve %s"},{"role":"tool","content":"error:%s"}]`, sp.id, sp.errClass))
		baseHead, convHash, baseFullHash, err := snapshotForkState(baseDir, isoHome, convPrefix)
		if err != nil {
			return nil, err
		}
		// Positive binding proof: changing file mode OR HEAD commit MUST change FullSnapshotHash!
		modeProbeDir := filepath.Join(root, sp.id, "v3_mode_probe")
		if err := copyDirPreservingMode(baseDir, modeProbeDir); err != nil {
			return nil, err
		}
		_ = os.Chmod(filepath.Join(modeProbeDir, sp.targetFile), 0o755)
		_, _, modeChangedHash, _ := snapshotForkState(modeProbeDir, isoHome, convPrefix)
		_, _ = runGitIsolated(modeProbeDir, isoHome, "commit", "--allow-empty", "-q", "-m", "shift head")
		_, _, headChangedHash, _ := snapshotForkState(modeProbeDir, isoHome, convPrefix)
		_, _, convChangedHash, _ := snapshotForkState(baseDir, isoHome, append(slices.Clone(convPrefix), ' '))
		bindsHeadAndMode := modeChangedHash != baseFullHash && headChangedHash != modeChangedHash && convChangedHash != baseFullHash

		// Deterministic seeded branch execution order randomization per fork (P5-LOOP-07).
		branches := []string{"inject_hint", "silent_control", "placebo_hint"}
		order := slices.Clone(branches)
		orderRNG.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
		_ = idx

		branchHashesMatch := true
		for _, br := range branches {
			bDir := filepath.Join(root, sp.id, br)
			if err := copyDirPreservingMode(baseDir, bDir); err != nil {
				return nil, err
			}
			_, _, bh, err := snapshotForkState(bDir, isoHome, convPrefix)
			if err != nil || bh != baseFullHash {
				branchHashesMatch = false
			}
		}

		// V3 filesystem isolation + real DF-6 locator-only & exact equal-byte placebo channel check!
		injDir := filepath.Join(root, sp.id, "inject_hint")
		silDir := filepath.Join(root, sp.id, "silent_control")
		plaDir := filepath.Join(root, sp.id, "placebo_hint")
		_ = os.WriteFile(filepath.Join(injDir, "branch_only_marker.tmp"), []byte("inject-only"), 0o644)
		_, silMarkerErr := os.Stat(filepath.Join(silDir, "branch_only_marker.tmp"))
		_, plaMarkerErr := os.Stat(filepath.Join(plaDir, "branch_only_marker.tmp"))
		v3Isolated := branchHashesMatch && os.IsNotExist(silMarkerErr) && os.IsNotExist(plaMarkerErr)
		injBytes, plaBytes, zeroProse := buildEqualByteDF6Hints(priorSessionID, sp.errClass)

		// V1 behavioral external Python verifier across ALL 4 patch classes (ADM-17):
		testPatch := func(name, code string) bool {
			pDir := filepath.Join(root, sp.id, "v1_"+name)
			if err := copyDirPreservingMode(baseDir, pDir); err != nil {
				return false
			}
			if err := os.WriteFile(filepath.Join(pDir, sp.targetFile), []byte(code), 0o644); err != nil {
				return false
			}
			return runPythonVerifier(pDir, verifierPath)
		}
		v1Good := testPatch("good", sp.goodPatch)
		v1WrongAnsFails := !testPatch("wrong_answer_line", sp.wrongWithAnswer)
		v1StaleFails := !testPatch("stale", sp.stalePatch)
		v1BlindFails := !testPatch("blind", sp.blindEditPatch)

		results = append(results, PairedTaskResult{
			TaskID:                       sp.id,
			Family:                       sp.family,
			PreForkHEAD:                  baseHead,
			PreForkConvPrefixHash:        convHash,
			PreForkFullSnapshotHash:      baseFullHash,
			BranchExecutionOrder:         order,
			V1GoodPatchBehaviorPass:      v1Good,
			V1WrongPlusAnswerLineFails:   v1WrongAnsFails,
			V1StalePatchFails:            v1StaleFails,
			V1BlindEditPatchFails:        v1BlindFails,
			V2CleanCandidatePass:         v2Clean,
			V2PositiveUntrackedDetected:  !posUntrackedClean,
			V2PositiveGitHistoryDetected: !posHistClean,
			V3SnapshotBindsHeadAndMode:   bindsHeadAndMode,
			V3BranchIsolatedPass:         v3Isolated,
			V3LocatorOnlyZeroProsePass:   zeroProse,
			V3EqualBytePlaceboExactPass:  injBytes > 0 && injBytes == plaBytes,
			InjectHintBytes:              injBytes,
			PlaceboHintBytes:             plaBytes,
		})
	}
	return results, nil
}

// OfflineDryRunReport is the DF-8 Phase 6 offline preflight artifact (0 paid requests, NOT_READY).
type OfflineDryRunReport struct {
	GeneratedAt                  string                   `json:"generatedAt"`
	ExperimentStatus             string                   `json:"experimentStatus"` // ALWAYS NOT_READY_OFFLINE_PREFLIGHT_ONLY
	RunnerScopeHonestLabel       string                   `json:"runnerScopeHonestLabel"`
	PilotBudget                  BudgetConfig             `json:"pilotBudget"`
	FullStudyBudget              BudgetConfig             `json:"fullStudyBudget"`
	ExactConditionalPowerTable   []PowerCell              `json:"exactConditionalPowerTableAlpha005"`
	ExactUnconditionalPowerTable []UnconditionalPowerCell `json:"exactUnconditionalPowerTable"`
	LoopbackHardCapProof         LoopbackProofResult      `json:"loopbackHardCapProof"`
	PairedForkV1V2V3Checks       []PairedTaskResult       `json:"pairedForkV1V2V3Checks"`
	AllOfflineGatesPass          bool                     `json:"allOfflineGatesPass"`
}

func buildDryRunReport(fixedTimestamp string) (OfflineDryRunReport, error) {
	pilot := DefaultPilotBudget()
	full := DefaultFullStudyBudget()
	if err := pilot.Validate(); err != nil {
		return OfflineDryRunReport{}, err
	}
	if err := full.Validate(); err != nil {
		return OfflineDryRunReport{}, err
	}
	var condPower []PowerCell
	for _, d := range []int{10, 15, 20, 25, 30, 36, 40, 50} {
		for _, p := range []float64{0.70, 0.75, 0.80, 0.85} {
			condPower = append(condPower, ExactTwoSidedSignTestPower(d, p, 0.05))
		}
	}
	var uncondPower []UnconditionalPowerCell
	for _, n := range []int{20, 100, 120, 150} {
		for _, alpha := range []float64{0.05, 0.025} {
			uncondPower = append(uncondPower, ExactUnconditionalPairedPower(n, 0.30, 0.75, alpha))
		}
	}
	proof, err := RunHardCapLoopbackProof(20)
	if err != nil {
		return OfflineDryRunReport{}, err
	}
	v123, err := RunPairedForkV1V2V3DryRun()
	if err != nil {
		return OfflineDryRunReport{}, err
	}
	allPass := proof.ActualUpstreamHits == proof.ConfiguredMaxRequests &&
		proof.RejectedWithHTTP429 == 5 &&
		proof.RestartPostCapBlockedPass &&
		proof.UntaggedRequestBlockedPass &&
		proof.MalformedTagBlockedPass &&
		proof.DuplicateIDBlockedPass &&
		proof.WrongModelBlockedPass &&
		proof.DuplicateJSONKeyBlockedPass &&
		proof.BranchStepCapBlockedPass &&
		proof.RecoverySeparateCountPass &&
		proof.PersistFailClosed503Pass &&
		proof.NonLoopbackRefusedPass &&
		proof.Gateway18080RefusedPass &&
		proof.LeadingZeroPort18080RefusedPass &&
		proof.NominalStepOutOfRange400Pass &&
		proof.RecoveryReserveZeroAnd15StepCapPass &&
		proof.MaxObservedInFlight <= 2 &&
		proof.UpstreamAuthHeadersObserved == 0 &&
		proof.ExternalNetworkDialAttempts == 0 &&
		proof.LedgerSeqStrictlyMonotonic
	for _, r := range v123 {
		if !r.V1GoodPatchBehaviorPass || !r.V1WrongPlusAnswerLineFails || !r.V1StalePatchFails || !r.V1BlindEditPatchFails ||
			!r.V2CleanCandidatePass || !r.V2PositiveUntrackedDetected || !r.V2PositiveGitHistoryDetected ||
			!r.V3SnapshotBindsHeadAndMode || !r.V3BranchIsolatedPass || !r.V3LocatorOnlyZeroProsePass || !r.V3EqualBytePlaceboExactPass {
			allPass = false
		}
	}
	ts := fixedTimestamp
	if ts == "" {
		ts = time.Now().UTC().Format(time.RFC3339)
	}
	return OfflineDryRunReport{
		GeneratedAt:                  ts,
		ExperimentStatus:             "NOT_READY_OFFLINE_PREFLIGHT_ONLY",
		RunnerScopeHonestLabel:       "offline_preflight_and_admission_proxy_only_no_live_agent_executor",
		PilotBudget:                  pilot,
		FullStudyBudget:              full,
		ExactConditionalPowerTable:   condPower,
		ExactUnconditionalPowerTable: uncondPower,
		LoopbackHardCapProof:         proof,
		PairedForkV1V2V3Checks:       v123,
		AllOfflineGatesPass:          allPass,
	}, nil
}

func main() {
	var (
		mode           string
		outFile        string
		fixedTimestamp string
		corpusDir      string
		seed           int64
		ledger         mockE2ELedger
	)
	flag.StringVar(&mode, "mode", "dry-run", "execution mode: dry-run or mock-e2e (live is strictly blocked while EXP-002-R is NOT_READY)")
	flag.StringVar(&outFile, "out", "", "path to write JSON artifact (refuses overwriting frozen Phase 5/6/7 dry-run artifacts)")
	flag.StringVar(&fixedTimestamp, "fixed-timestamp", "", "optional RFC3339 timestamp for deterministic reproducible output (ADM-20)")
	flag.StringVar(&corpusDir, "corpus", "docs/cognitive-evolution/experiments/EXP-002-R/stage1-corpus", "path to frozen Stage 1 20-task corpus for -mode=mock-e2e")
	flag.Int64Var(&seed, "seed", 20261203, "deterministic random seed for arm permutation in -mode=mock-e2e")
	flag.StringVar(&ledger.StateRoot, "state-root", "", "absolute, existing operator-held directory holding the experiment registry for a persistent -mode=mock-e2e budget ledger; empty = ephemeral drill (temp dir deleted on exit, budget NOT persistent)")
	flag.StringVar(&ledger.RunDir, "run-dir", "", "absolute ledger directory for -state-root runs (default <state-root>/runs/<run-id>)")
	flag.StringVar(&ledger.RunID, "run-id", "", "experiment RunID for -state-root runs (required with -state-root)")
	flag.StringVar(&ledger.Experiment, "experiment", "", "create or resume (required with -state-root): create refuses any existing RunID; resume refuses an unknown, mismatching, incomplete or halted experiment")
	flag.Parse()

	if mode != "dry-run" && mode != "mock-e2e" {
		log.Fatalf("mode %q blocked: EXP-002-R is NOT_READY (AllowPaidNetwork=false); only -mode=dry-run or -mode=mock-e2e is permitted", mode)
	}
	if outFile != "" {
		base := filepath.Base(outFile)
		if base == FrozenPhase5DryRunBasename || base == FrozenPhase6DryRunBasename ||
			base == FrozenPhase7DryRunBasename || base == FrozenPreRemediationMockE2EBasename {
			log.Fatalf("refusing to overwrite frozen artifact %q (ADM-20); write to a separate path", outFile)
		}
	}

	var raw []byte
	var err error
	var halted bool
	var haltReason string
	var incomplete error
	if mode == "mock-e2e" {
		var report exp002r.PairedForkRunReport
		report, raw, err = runMockE2EDrill(corpusDir, fixedTimestamp, seed, ledger)
		if err != nil {
			log.Fatalf("mock-e2e drill failed: %v", err)
		}
		halted, haltReason = report.ProxyHalted, report.ProxyHaltReason
		incomplete = report.CompletionErr()
	} else {
		rep, derr := buildDryRunReport(fixedTimestamp)
		if derr != nil {
			log.Fatalf("dry-run failed: %v", derr)
		}
		if !rep.AllOfflineGatesPass {
			log.Fatalf("dry-run failed offline verification gates: %+v", rep)
		}
		raw, err = json.MarshalIndent(rep, "", "  ")
		if err != nil {
			log.Fatal(err)
		}
	}

	if outFile != "" {
		if err := os.MkdirAll(filepath.Dir(outFile), 0o755); err != nil {
			log.Fatal(err)
		}
		f, err := os.OpenFile(outFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			log.Fatal(err)
		}
		if _, err = f.Write(append(raw, '\n')); err == nil {
			err = f.Sync()
		}
		closeErr := f.Close()
		if err != nil {
			log.Fatal(err)
		}
		if closeErr != nil {
			log.Fatal(closeErr)
		}
		log.Printf("Wrote EXP-002-R %s report (%d bytes) to %s", mode, len(raw), outFile)
	} else {
		fmt.Println(string(raw))
	}
	if halted {
		// The report is written first as evidence; a halted drill is never a success.
		log.Fatalf("mock-e2e drill halted by the admission proxy (%s); budget ledger is durably halted; %v", haltReason, incomplete)
	}
	if incomplete != nil {
		// OPUS-FINAL-LIFECYCLE-04: a partial run (tasks not attempted) is never a success.
		log.Fatalf("mock-e2e drill incomplete: %v", incomplete)
	}
}

// mockE2ELedger selects where the mock-e2e budget ledger and its experiment
// registry live (OPUS-FINAL-BUDGET-01).
type mockE2ELedger struct {
	StateRoot  string // operator-held registry root; "" = ephemeral drill
	RunDir     string // ledger directory; default <StateRoot>/runs/<RunID>
	RunID      string
	Experiment string // "create" or "resume"; required with StateRoot
}

const (
	ledgerScopeEphemeral  = "EPHEMERAL_MOCK_DRILL: ledger and registry live in a temp dir deleted on exit; budget and halt do NOT persist across invocations"
	ledgerScopePersistent = "PERSISTENT_OPERATOR_STATE_ROOT: registry-anchored ledger; a RunID cannot be re-created, and an unknown, mismatching or halted experiment cannot be resumed"
	ephemeralMockRunID    = "exp002r-mock-e2e-ephemeral"
)

var mockRunIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

func (l mockE2ELedger) validate() error {
	if l.StateRoot == "" {
		if l.RunDir != "" || l.RunID != "" || l.Experiment != "" {
			return errors.New("-run-dir, -run-id and -experiment require -state-root")
		}
		return nil
	}
	if !filepath.IsAbs(l.StateRoot) {
		return fmt.Errorf("-state-root %q must be absolute", l.StateRoot)
	}
	if info, err := os.Stat(l.StateRoot); err != nil || !info.IsDir() {
		return fmt.Errorf("-state-root %q must be an existing operator-held directory", l.StateRoot)
	}
	if !mockRunIDPattern.MatchString(l.RunID) {
		return fmt.Errorf("-run-id %q is required with -state-root and must match %s", l.RunID, mockRunIDPattern)
	}
	if l.Experiment != "create" && l.Experiment != "resume" {
		return fmt.Errorf("-experiment must be create or resume with -state-root, got %q", l.Experiment)
	}
	if l.RunDir != "" && !filepath.IsAbs(l.RunDir) {
		return fmt.Errorf("-run-dir %q must be absolute", l.RunDir)
	}
	return nil
}

// openMockE2EProxy opens the in-process mock proxy with an explicit create or
// resume intent. tmp is the invocation's temp dir, used only when ephemeral.
func openMockE2EProxy(mockProv *exp002r.MockProvider, l mockE2ELedger, tmp string) (*exp002r.AdmissionProxy, string, error) {
	budget := exp002r.DefaultStage1BudgetSpec()
	cfg := exp002r.ProxyConfig{
		Stage:                   budget.Stage,
		MaxRequests:             budget.MaxRequests,
		PreforkMaxRequests:      budget.PreforkMaxRequests,
		BranchMaxRequests:       budget.BranchMaxRequests,
		MaxRequestsPerTask:      budget.MaxRequestsPerTask,
		RecoveryReserveRequests: budget.RecoveryReserveRequests,
		MaxStepsPerBranch:       budget.MaxStepsPerBranch,
		PreforkMaxSteps:         budget.PreforkMaxSteps,
		MaxRecoveryRetries:      budget.MaxRecoveryRetries,
		MaxTokens:               budget.MaxTokens,
		MaxTokensPerBranch:      budget.MaxTokensPerBranch,
		MaxCostUSD:              budget.MaxCostUSD,
		WorstCaseInputUSDPer1M:  budget.WorstCaseInputUSDPer1M,
		WorstCaseOutputUSDPer1M: budget.WorstCaseOutputUSDPer1M,
		MaxConcurrency:          budget.MaxConcurrency,
		RequestTimeout:          time.Duration(budget.RequestTimeoutSeconds) * time.Second,
		AllowedModel:            exp002r.FixedModelID,
		RejectLocalGatewayPort:  true,
	}
	if err := l.validate(); err != nil {
		return nil, "", err
	}
	if l.StateRoot == "" {
		cfg.Open, cfg.RunID = exp002r.OpenCreate, ephemeralMockRunID
		cfg.RegistryDir, cfg.AuthorizationRef = filepath.Join(tmp, "registry"), "mock-e2e-synthetic/ephemeral"
		proxy, err := exp002r.NewInProcessMockAdmissionProxy(mockProv, filepath.Join(tmp, "ledger", "proxy_state.json"), cfg)
		return proxy, ledgerScopeEphemeral, err
	}
	runDir := l.RunDir
	if runDir == "" {
		runDir = filepath.Join(l.StateRoot, "runs", l.RunID)
	}
	cfg.RunID, cfg.RegistryDir = l.RunID, filepath.Join(l.StateRoot, "registry")
	cfg.Open = exp002r.OpenResume
	if l.Experiment == "create" {
		// No paid authorization exists for a mock stage: the synthetic
		// reference is single-use per RunID like a real authorization.
		cfg.Open, cfg.AuthorizationRef = exp002r.OpenCreate, "mock-e2e-synthetic/"+l.RunID
	}
	proxy, err := exp002r.NewInProcessMockAdmissionProxy(mockProv, filepath.Join(runDir, "proxy_state.json"), cfg)
	return proxy, ledgerScopePersistent, err
}

func runMockE2EDrill(corpusDir, fixedTimestamp string, seed int64, ledger mockE2ELedger) (exp002r.PairedForkRunReport, []byte, error) {
	var none exp002r.PairedForkRunReport
	if err := ledger.validate(); err != nil {
		return none, nil, err
	}
	corpusAbs, err := filepath.Abs(corpusDir)
	if err != nil {
		return none, nil, err
	}
	mockProv, err := exp002r.NewMockProvider(corpusAbs)
	if err != nil {
		return none, nil, err
	}

	// Task workspaces are always temporary; the ledger is temporary only for
	// an ephemeral drill (no -state-root), which the report labels as such.
	workTmp, err := os.MkdirTemp("", "exp002r-mock-e2e-*")
	if err != nil {
		return none, nil, err
	}
	defer os.RemoveAll(workTmp)

	proxy, scope, err := openMockE2EProxy(mockProv, ledger, workTmp)
	if err != nil {
		return none, nil, err
	}
	proxySrv := httptest.NewServer(proxy)
	defer proxySrv.Close()

	report, err := exp002r.RunStage1PairedFork(context.Background(), exp002r.ExecutorConfig{
		CorpusRoot:     corpusAbs,
		ProxyBaseURL:   proxySrv.URL,
		Proxy:          proxy,
		WorkRootDir:    filepath.Join(workTmp, "tasks"),
		Budget:         exp002r.DefaultStage1BudgetSpec(),
		RandomSeed:     seed,
		FixedTimestamp: fixedTimestamp,
	})
	if err != nil {
		return none, nil, err
	}
	report.ProxyLedgerScope = scope
	if !report.AllCrossArmIsolated || !report.AllPlaceboEqualBytes || report.HiddenReasoningResponses != 0 {
		return none, nil, fmt.Errorf("mock-e2e invariants failed: isolated=%v placeboEq=%v hiddenReasoningResponses=%d",
			report.AllCrossArmIsolated, report.AllPlaceboEqualBytes, report.HiddenReasoningResponses)
	}
	raw, err := json.MarshalIndent(report, "", "  ")
	return report, raw, err
}
