package exp002r

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"
)

const (
	ledgerInFlight  = "in_flight"
	ledgerCompleted = "completed"
	ledgerError     = "upstream_error"
	ledgerUncertain = "uncertain_usage_halted"
	ledgerOverrun   = "provider_reported_overrun"
)

type localTariff struct{ cap, input, output int64 }

func newLocalTariff(capUSD, inputUSDPer1M, outputUSDPer1M float64) (localTariff, error) {
	cap, capErr := decimalUnits(capUSD, 12)
	in, inputErr := decimalUnits(inputUSDPer1M, 6)
	out, outputErr := decimalUnits(outputUSDPer1M, 6)
	if capErr != nil || inputErr != nil || outputErr != nil {
		return localTariff{}, ErrInvalidCostPolicy
	}
	return localTariff{cap: cap, input: in, output: out}, nil
}

func dollars(picos int64) float64 { return float64(picos) / picosPerUSD }

// LedgerEntry captures the original reservation and, separately, any valid
// provider-reported counts. An overrun locks the original reservation, without
// counting the observation (or a clamped version of it) in local settlement.
type LedgerEntry struct {
	Seq                 int            `json:"seq"`
	TimestampUTC        string         `json:"timestampUtc"`
	RequestID           string         `json:"requestId"`
	ExpTag              string         `json:"expTag"`
	Stage               string         `json:"stage"`
	Branch              string         `json:"branch"`
	TaskID              string         `json:"taskId"`
	Step                int            `json:"step"`
	Model               string         `json:"model"`
	Status              string         `json:"status"`
	UpstreamStatus      int            `json:"upstreamStatus"`
	Bounds              TokenBounds    `json:"bounds"`
	ReservedTokens      int64          `json:"reservedTokens"`
	ReservedCostPicos   int64          `json:"reservedCostPicos"`
	ReservedCostUSD     float64        `json:"reservedCostUsd"` // display only
	ObservedUsage       *ProviderUsage `json:"observedUsage,omitempty"`
	ObservedCostPicos   *int64         `json:"observedCostPicos,omitempty"` // local tariff, not supplier cost; absent on overflow
	PromptTokens        int64          `json:"promptTokens"`                // settled only
	CachedTokens        int64          `json:"cachedTokens"`
	CompletionTokens    int64          `json:"completionTokens"`
	ExtraTokens         int64          `json:"extraTokens"`
	TotalTokens         int64          `json:"totalTokens"`
	SettledEstCostPicos int64          `json:"settledEstCostPicos"`
	SettledEstCostUSD   float64        `json:"settledEstCostUsd"` // display only
	ContentFaultCode    string         `json:"contentFaultCode,omitempty"`
	HaltNote            string         `json:"haltNote,omitempty"`
}

// ProxyState separates local settled, in-flight and uncertain quotas. The sum
// of those partitions never exceeds the local caps. ActualCostStatus is always
// unknown: no invoice or proof of spend is available to the proxy.
type ProxyState struct {
	RunID                     string           `json:"runId"`
	AuthorizationRefSHA256    string           `json:"authorizationRefSha256,omitempty"`
	Stage                     string           `json:"stage"`
	Meter                     MeterContract    `json:"meter"`
	UpstreamID                string           `json:"upstreamId"`
	MaxRequests               int              `json:"maxRequests"`
	PreforkMaxRequests        int              `json:"preforkMaxRequests"`
	BranchMaxRequests         int              `json:"branchMaxRequests"`
	MaxRequestsPerTask        int              `json:"maxRequestsPerTask"`
	RecoveryReserveRequests   int              `json:"recoveryReserveRequests"`
	MaxStepsPerBranch         int              `json:"maxStepsPerBranch"`
	PreforkMaxSteps           int              `json:"preforkMaxSteps"`
	MaxRecoveryRetries        int              `json:"maxRecoveryRetries"`
	MaxConcurrency            int              `json:"maxConcurrency"`
	RequestTimeout            time.Duration    `json:"requestTimeoutNanos"`
	MaxTokens                 int64            `json:"maxTokens"`
	MaxTokensPerBranch        int64            `json:"maxTokensPerBranch"`
	MaxCostPicos              int64            `json:"maxCostPicos"`
	MaxCostUSD                float64          `json:"maxCostUsd"`              // display only
	WorstCaseInputUSDPer1M    float64          `json:"worstCaseInputUsdPer1m"`  // display only
	WorstCaseOutputUSDPer1M   float64          `json:"worstCaseOutputUsdPer1m"` // display only
	Halted                    bool             `json:"halted"`
	OwnerStopped              bool             `json:"ownerStopped"`
	HaltReason                string           `json:"haltReason,omitempty"`
	NextSeq                   int              `json:"nextSeq"`
	TotalForwarded            int              `json:"totalForwarded"` // conservatively counts durable reservations
	NormalForwarded           int              `json:"normalForwarded"`
	PreforkForwarded          int              `json:"preforkForwarded"`
	BranchForwarded           int              `json:"branchForwarded"`
	RecoveryForwarded         int              `json:"recoveryForwarded"` // always zero: recovery disabled
	TotalPromptTokens         int64            `json:"totalPromptTokens"` // settled only
	TotalCachedTokens         int64            `json:"totalCachedTokens"`
	TotalCompletionTokens     int64            `json:"totalCompletionTokens"`
	TotalExtraTokens          int64            `json:"totalExtraTokens"`
	TotalTokens               int64            `json:"totalTokens"`
	InFlightReservedTokens    int64            `json:"inFlightReservedTokens"`
	UncertainLockedTokens     int64            `json:"uncertainLockedTokens"`
	SettledEstCostPicos       int64            `json:"settledEstCostPicos"`
	InFlightReservedCostPicos int64            `json:"inFlightReservedCostPicos"`
	UncertainLockedCostPicos  int64            `json:"uncertainLockedCostPicos"`
	SettledEstCostUSD         float64          `json:"settledEstCostUsd"`       // display only
	InFlightReservedCostUSD   float64          `json:"inFlightReservedCostUsd"` // display only
	UncertainLockedCostUSD    float64          `json:"uncertainLockedCostUsd"`  // display only
	ActualCostStatus          string           `json:"actualCostStatus"`
	SeenRequestIDs            map[string]bool  `json:"seenRequestIds"`
	BranchSteps               map[string]int   `json:"branchSteps"`
	BranchTokens              map[string]int64 `json:"branchTokens"`
	InFlightBranchTokens      map[string]int64 `json:"inFlightBranchTokens"`
	UncertainBranchTokens     map[string]int64 `json:"uncertainBranchTokens"`
	TaskRequests              map[string]int   `json:"taskRequests"`
	Ledger                    []LedgerEntry    `json:"ledger"`
	StateChecksumSHA256       string           `json:"stateChecksumSha256"`
}

func newProxyState(cfg ProxyConfig, meter MeterContract, endpoint string, capPicos int64) ProxyState {
	return ProxyState{
		RunID: cfg.RunID, Stage: cfg.Stage, Meter: meter, UpstreamID: endpoint,
		MaxRequests: cfg.MaxRequests, PreforkMaxRequests: cfg.PreforkMaxRequests, BranchMaxRequests: cfg.BranchMaxRequests,
		MaxRequestsPerTask: cfg.MaxRequestsPerTask, RecoveryReserveRequests: cfg.RecoveryReserveRequests,
		MaxStepsPerBranch: cfg.MaxStepsPerBranch, PreforkMaxSteps: cfg.PreforkMaxSteps, MaxRecoveryRetries: cfg.MaxRecoveryRetries,
		MaxConcurrency: cfg.MaxConcurrency, RequestTimeout: cfg.RequestTimeout, MaxTokens: cfg.MaxTokens, MaxTokensPerBranch: cfg.MaxTokensPerBranch,
		MaxCostPicos: capPicos, MaxCostUSD: dollars(capPicos),
		WorstCaseInputUSDPer1M: cfg.WorstCaseInputUSDPer1M, WorstCaseOutputUSDPer1M: cfg.WorstCaseOutputUSDPer1M,
		ActualCostStatus: ActualCostUnknown, SeenRequestIDs: map[string]bool{}, BranchSteps: map[string]int{}, BranchTokens: map[string]int64{},
		InFlightBranchTokens: map[string]int64{}, UncertainBranchTokens: map[string]int64{}, TaskRequests: map[string]int{}, Ledger: []LedgerEntry{},
	}
}

func (s ProxyState) snapshot() ProxyState {
	s.Ledger = slices.Clone(s.Ledger)
	for i := range s.Ledger {
		e := &s.Ledger[i]
		if e.ObservedUsage != nil {
			u := *e.ObservedUsage
			e.ObservedUsage = &u
		}
		if e.ObservedCostPicos != nil {
			c := *e.ObservedCostPicos
			e.ObservedCostPicos = &c
		}
	}
	s.SeenRequestIDs = maps.Clone(s.SeenRequestIDs)
	s.BranchSteps = maps.Clone(s.BranchSteps)
	s.BranchTokens = maps.Clone(s.BranchTokens)
	s.InFlightBranchTokens = maps.Clone(s.InFlightBranchTokens)
	s.UncertainBranchTokens = maps.Clone(s.UncertainBranchTokens)
	s.TaskRequests = maps.Clone(s.TaskRequests)
	return s
}

func (s *ProxyState) displayCosts() {
	s.SettledEstCostUSD = dollars(s.SettledEstCostPicos)
	s.InFlightReservedCostUSD = dollars(s.InFlightReservedCostPicos)
	s.UncertainLockedCostUSD = dollars(s.UncertainLockedCostPicos)
}

// ledgerAnomalies returns provider-reported overrun tokens, their local-tariff
// cost in picos (not a bill; saturates at MaxInt64 if an observation
// overflows), and the number of requests whose usage was never confirmed.
func (s ProxyState) ledgerAnomalies() (overrunTokens, overrunPicos int64, unconfirmed int) {
	for _, e := range s.Ledger {
		switch {
		case e.Status == ledgerOverrun && e.ObservedUsage != nil:
			overrunTokens += e.ObservedUsage.Total
			c := int64(math.MaxInt64)
			if e.ObservedCostPicos != nil {
				c = *e.ObservedCostPicos
			}
			if overrunPicos > math.MaxInt64-c {
				overrunPicos = math.MaxInt64
			} else {
				overrunPicos += c
			}
		case e.Status == ledgerUncertain:
			unconfirmed++
		}
	}
	return overrunTokens, overrunPicos, unconfirmed
}

func (e LedgerEntry) branchKey() string { return e.Stage + "/" + e.Branch + "/" + e.TaskID }

func fits(cap, settled, flight, uncertain, next int64) bool {
	used, ok := sumTokens(settled, flight, uncertain)
	return ok && used <= cap && next >= 0 && next <= cap-used
}

func (s *ProxyState) denial(e LedgerEntry) string {
	if s.TotalForwarded >= s.MaxRequests {
		return "REQUEST_BUDGET_EXHAUSTED"
	}
	if !fits(s.MaxTokens, s.TotalTokens, s.InFlightReservedTokens, s.UncertainLockedTokens, e.ReservedTokens) {
		return "TOKEN_BUDGET_EXHAUSTED"
	}
	key := e.branchKey()
	if !fits(s.MaxTokensPerBranch, s.BranchTokens[key], s.InFlightBranchTokens[key], s.UncertainBranchTokens[key], e.ReservedTokens) {
		return "BRANCH_TOKEN_BUDGET_EXHAUSTED"
	}
	if !fits(s.MaxCostPicos, s.SettledEstCostPicos, s.InFlightReservedCostPicos, s.UncertainLockedCostPicos, e.ReservedCostPicos) {
		return "COST_BUDGET_EXHAUSTED"
	}
	if s.MaxRequestsPerTask > 0 && s.TaskRequests[e.TaskID] >= s.MaxRequestsPerTask {
		return "TASK_REQUEST_CAP_REACHED"
	}
	if s.NormalForwarded >= s.MaxRequests-s.RecoveryReserveRequests {
		return "NORMAL_BUDGET_EXHAUSTED"
	}
	stepCap := s.MaxStepsPerBranch
	if e.Branch == "prefork" {
		stepCap = s.PreforkMaxSteps
		if s.PreforkMaxRequests > 0 && s.PreforkForwarded >= s.PreforkMaxRequests {
			return "PREFORK_SHARE_EXHAUSTED"
		}
	} else if s.BranchMaxRequests > 0 && s.BranchForwarded >= s.BranchMaxRequests {
		return "BRANCH_SHARE_EXHAUSTED"
	}
	if s.BranchSteps[key] >= stepCap {
		return "BRANCH_STEP_CAP_REACHED"
	}
	return ""
}

func (s *ProxyState) addReservation(e LedgerEntry) {
	s.NextSeq++
	s.TotalForwarded++
	s.NormalForwarded++
	if e.Branch == "prefork" {
		s.PreforkForwarded++
	} else {
		s.BranchForwarded++
	}
	s.TaskRequests[e.TaskID]++
	s.SeenRequestIDs[e.RequestID] = true
	key := e.branchKey()
	s.BranchSteps[key]++
	s.InFlightBranchTokens[key] += e.ReservedTokens
	s.InFlightReservedTokens += e.ReservedTokens
	s.InFlightReservedCostPicos += e.ReservedCostPicos
	s.displayCosts()
}

func (s *ProxyState) moveReservation(e LedgerEntry) {
	key := e.branchKey()
	s.InFlightBranchTokens[key] -= e.ReservedTokens
	if s.InFlightBranchTokens[key] == 0 {
		delete(s.InFlightBranchTokens, key)
	}
	s.InFlightReservedTokens -= e.ReservedTokens
	s.InFlightReservedCostPicos -= e.ReservedCostPicos
	if e.Status == ledgerUncertain || e.Status == ledgerOverrun {
		s.UncertainBranchTokens[key] += e.ReservedTokens
		s.UncertainLockedTokens += e.ReservedTokens
		s.UncertainLockedCostPicos += e.ReservedCostPicos
	} else {
		s.TotalTokens += e.TotalTokens
		s.TotalPromptTokens += e.PromptTokens
		s.TotalCachedTokens += e.CachedTokens
		s.TotalCompletionTokens += e.CompletionTokens
		s.TotalExtraTokens += e.ExtraTokens
		s.SettledEstCostPicos += e.SettledEstCostPicos
		if e.TotalTokens > 0 {
			s.BranchTokens[key] += e.TotalTokens
		}
	}
	s.displayCosts()
}

func (p *AdmissionProxy) reserve(e LedgerEntry) (int, int, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := &p.state
	if p.IsStopped() {
		return 0, http.StatusServiceUnavailable, "RUN_STOPPED"
	}
	if s.SeenRequestIDs[e.RequestID] {
		return 0, http.StatusConflict, "DUPLICATE_REQUEST_ID"
	}
	if reason := s.denial(e); reason != "" {
		return 0, http.StatusTooManyRequests, reason
	}
	idx := len(s.Ledger)
	e.Seq = idx + 1
	s.addReservation(e)
	s.Ledger = append(s.Ledger, e)
	if p.persistLocked() != nil {
		// Keep the attempted reservation; a failed publish can have become
		// visible. The durable restart guard prevents an ambiguous reload.
		p.markUncertain(idx, 0, "PERSISTENCE_FAILED_CLOSED")
		return 0, http.StatusServiceUnavailable, "PERSISTENCE_FAILED_CLOSED"
	}
	return idx, 0, ""
}

func (e LedgerEntry) exceedsReservation() bool {
	u := e.ObservedUsage
	return u.Prompt > e.Bounds.Input || u.Completion > e.Bounds.Output || u.Extra > e.Bounds.Extra ||
		u.Total > e.ReservedTokens || e.ObservedCostPicos == nil || *e.ObservedCostPicos > e.ReservedCostPicos
}

func (p *AdmissionProxy) finalize(idx, upstreamCode int, usage ProviderUsage) (int, string) {
	return p.finalizeWithFault(idx, upstreamCode, usage, "")
}

func (p *AdmissionProxy) finalizeWithFault(idx, upstreamCode int, usage ProviderUsage, contentFaultCode string) (int, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := &p.state
	e := &s.Ledger[idx]
	e.UpstreamStatus = upstreamCode
	e.ObservedUsage = &usage
	if cost, ok := p.meter.cost(usage.Prompt, usage.Completion, usage.Extra); ok {
		e.ObservedCostPicos = &cost
	}
	if e.exceedsReservation() {
		e.Status = ledgerOverrun
		e.HaltNote = "UPSTREAM_REPORTED_USAGE_EXCEEDS_RESERVATION"
		p.stopLocked(e.HaltNote)
		s.moveReservation(*e)
		if p.persistLocked() != nil {
			return http.StatusServiceUnavailable, "FINALIZE_PERSISTENCE_FAILED"
		}
		return http.StatusBadGateway, e.HaltNote
	}
	if p.storageFailed {
		p.markUncertain(idx, upstreamCode, "FINALIZE_PERSISTENCE_FAILED")
		return http.StatusServiceUnavailable, "FINALIZE_PERSISTENCE_FAILED"
	}
	// One serialized state transaction. Preserve the original partition in
	// memory too if publication fails; observations are not quota settlement.
	committed := *e
	committed.Status = ledgerCompleted
	if upstreamCode < 200 || upstreamCode >= 300 {
		committed.Status = ledgerError
	} else if (isHaikuMessagesMeter(p.meter.Version) && isKnownHaikuContentFault(contentFaultCode)) ||
		(isDeepSeekOpenAIMeter(p.meter.Version) && isKnownDeepSeekContentFault(contentFaultCode)) {
		committed.ContentFaultCode = contentFaultCode
	}
	committed.PromptTokens, committed.CachedTokens = usage.Prompt, usage.Cached
	committed.CompletionTokens, committed.ExtraTokens, committed.TotalTokens = usage.Completion, usage.Extra, usage.Total
	committed.SettledEstCostPicos = *e.ObservedCostPicos
	committed.SettledEstCostUSD = dollars(committed.SettledEstCostPicos)
	original := *e
	*e = committed
	s.moveReservation(committed)
	if p.persistLocked() != nil {
		s.undoSettlement(committed)
		*e = original
		p.markUncertain(idx, upstreamCode, "FINALIZE_PERSISTENCE_FAILED")
		return http.StatusServiceUnavailable, "FINALIZE_PERSISTENCE_FAILED"
	}
	return 0, ""
}

func (s *ProxyState) undoSettlement(e LedgerEntry) {
	key := e.branchKey()
	s.TotalTokens -= e.TotalTokens
	s.TotalPromptTokens -= e.PromptTokens
	s.TotalCachedTokens -= e.CachedTokens
	s.TotalCompletionTokens -= e.CompletionTokens
	s.TotalExtraTokens -= e.ExtraTokens
	s.SettledEstCostPicos -= e.SettledEstCostPicos
	if e.TotalTokens > 0 {
		s.BranchTokens[key] -= e.TotalTokens
		if s.BranchTokens[key] == 0 {
			delete(s.BranchTokens, key)
		}
	}
	s.InFlightBranchTokens[key] += e.ReservedTokens
	s.InFlightReservedTokens += e.ReservedTokens
	s.InFlightReservedCostPicos += e.ReservedCostPicos
}

func (p *AdmissionProxy) markUncertain(idx, upstreamCode int, reason string) {
	e := &p.state.Ledger[idx]
	e.Status, e.UpstreamStatus, e.HaltNote = ledgerUncertain, upstreamCode, reason
	p.stopLocked(reason)
	p.state.moveReservation(*e)
}

// A malformed exchange or non-200 may still have reported usage. It is not a
// trusted settlement; preserve the observation and lock the whole reservation.
func (p *AdmissionProxy) stopHaikuResponse(idx, code int, usage *ProviderUsage, reason string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e := &p.state.Ledger[idx]
	if usage != nil {
		e.ObservedUsage = usage
		if cost, ok := p.meter.cost(usage.Prompt, usage.Completion, usage.Extra); ok {
			e.ObservedCostPicos = &cost
		}
		if e.exceedsReservation() {
			e.UpstreamStatus, e.Status, e.HaltNote = code, ledgerOverrun, "UPSTREAM_REPORTED_USAGE_EXCEEDS_RESERVATION"
			p.stopLocked(e.HaltNote)
			p.state.moveReservation(*e)
			_ = p.persistLocked()
			return
		}
	}
	p.markUncertain(idx, code, reason)
	_ = p.persistLocked()
}

func (p *AdmissionProxy) uncertain(idx, upstreamCode int, reason string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.markUncertain(idx, upstreamCode, reason)
	_ = p.persistLocked()
}

func computeStateChecksum(st ProxyState) (string, error) {
	st.StateChecksumSHA256 = ""
	raw, err := json.Marshal(st)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func readProxyState(path string) (ProxyState, error) {
	var s ProxyState
	raw, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, err
	}
	sum, err := computeStateChecksum(s)
	if err != nil || s.StateChecksumSHA256 != sum {
		return s, errors.New("state checksum mismatch or missing (corrupt or obsolete ledger)")
	}
	return s, nil
}

func quotaStateErr(reason string) error { return fmt.Errorf("%w: %s", ErrBudgetStateUncertain, reason) }

// loadOrInitState publishes a fresh ledger only when create is true (the
// caller has already recorded the experiment's creation intent); otherwise a
// missing ledger is a lost experiment and fails closed, never a fresh budget.
func (p *AdmissionProxy) loadOrInitState(want ProxyState, create bool) error {
	for _, suffix := range []string{".pending", ".tmp"} {
		if _, err := os.Lstat(p.statePath + suffix); !errors.Is(err, os.ErrNotExist) {
			return quotaStateErr("unfinished state transaction")
		}
	}
	if create {
		if _, err := os.Lstat(p.statePath); !errors.Is(err, os.ErrNotExist) {
			return quotaStateErr("ledger already exists; a new experiment needs an unused ledger path")
		}
		p.state = want
		if err := p.persistLocked(); err != nil {
			return quotaStateErr("cannot publish first ledger image: " + err.Error())
		}
		return nil
	}
	s, err := readProxyState(p.statePath)
	if errors.Is(err, os.ErrNotExist) {
		return quotaStateErr("ledger missing for an existing experiment")
	}
	if err != nil {
		return quotaStateErr("cannot read verified ledger: " + err.Error())
	}
	if s.AuthorizationRefSHA256 != want.AuthorizationRefSHA256 || s.Meter != want.Meter || s.UpstreamID != want.UpstreamID || s.Stage != want.Stage || s.RunID != want.RunID ||
		s.MaxTokensPerBranch != want.MaxTokensPerBranch || s.PreforkMaxRequests != want.PreforkMaxRequests || s.BranchMaxRequests != want.BranchMaxRequests ||
		s.MaxRequestsPerTask != want.MaxRequestsPerTask || s.RecoveryReserveRequests != want.RecoveryReserveRequests || s.MaxRecoveryRetries != want.MaxRecoveryRetries ||
		s.MaxStepsPerBranch != want.MaxStepsPerBranch || s.PreforkMaxSteps != want.PreforkMaxSteps ||
		s.MaxConcurrency != want.MaxConcurrency || s.RequestTimeout != want.RequestTimeout {
		return quotaStateErr("run, route, meter, or fixed limits changed")
	}
	if p.cfg.Open == OpenResume && (want.MaxRequests != s.MaxRequests || want.MaxTokens != s.MaxTokens || want.MaxCostPicos != s.MaxCostPicos) {
		return quotaStateErr("ledger quota differs from registered budget")
	}
	if want.MaxRequests > s.MaxRequests || want.MaxTokens > s.MaxTokens || want.MaxCostPicos > s.MaxCostPicos {
		return quotaStateErr("quota cannot increase on restart")
	}
	if !validLedger(s, want) {
		return quotaStateErr("unresolved in-flight reservation or inconsistent ledger")
	}
	if want.MaxRequests-s.RecoveryReserveRequests < s.NormalForwarded ||
		!fits(want.MaxTokens, s.TotalTokens, s.InFlightReservedTokens, s.UncertainLockedTokens, 0) ||
		!fits(want.MaxCostPicos, s.SettledEstCostPicos, s.InFlightReservedCostPicos, s.UncertainLockedCostPicos, 0) {
		return quotaStateErr("lowered quota is below outstanding commitments")
	}
	p.checksum = s.StateChecksumSHA256
	p.state = s
	p.stopped.Store(s.Halted)
	if s.MaxRequests != want.MaxRequests || s.MaxTokens != want.MaxTokens || s.MaxCostPicos != want.MaxCostPicos {
		p.state.MaxRequests, p.state.MaxTokens = want.MaxRequests, want.MaxTokens
		p.state.MaxCostPicos, p.state.MaxCostUSD = want.MaxCostPicos, want.MaxCostUSD
		return p.persistLocked()
	}
	return nil
}

// Replay safe quota arithmetic instead of trusting redundant persisted counters.
// Ledger order is reservation order, not settlement order, so replay verifies
// the final partitions and each original bound rather than replaying timing.
func validLedger(s, replay ProxyState) bool {
	if (s.OwnerStopped && !s.Halted) || (!s.Halted && s.HaltReason != "") || s.ActualCostStatus != ActualCostUnknown ||
		s.MaxRequests < 1 || s.TotalForwarded < 0 || s.NormalForwarded > s.MaxRequests-s.RecoveryReserveRequests ||
		!fits(s.MaxTokens, s.TotalTokens, s.InFlightReservedTokens, s.UncertainLockedTokens, 0) ||
		!fits(s.MaxCostPicos, s.SettledEstCostPicos, s.InFlightReservedCostPicos, s.UncertainLockedCostPicos, 0) {
		return false
	}
	replay.MaxRequests, replay.MaxTokens = s.MaxRequests, s.MaxTokens
	replay.MaxCostPicos, replay.MaxCostUSD = s.MaxCostPicos, dollars(s.MaxCostPicos)
	for i, e := range s.Ledger {
		tag, err := parseExpTag(e.ExpTag)
		bound, ok := sumTokens(e.Bounds.Input, e.Bounds.Output, e.Bounds.Extra)
		cost, costOK := s.Meter.cost(e.Bounds.Input, e.Bounds.Output, e.Bounds.Extra)
		if err != nil || tag.Stage != s.Stage || tag.Stage != e.Stage || tag.Branch != e.Branch || tag.Branch == "recovery" ||
			tag.TaskID != e.TaskID || tag.Step != e.Step || e.Seq != i+1 || e.RequestID == "" || replay.SeenRequestIDs[e.RequestID] ||
			e.Model != s.Meter.Model || e.Bounds.Input <= 0 || e.Bounds.Output <= 0 || e.Bounds.Extra != s.Meter.ExtraTokenMax ||
			!ok || bound != e.ReservedTokens || !costOK || cost != e.ReservedCostPicos || e.ReservedCostUSD != dollars(cost) ||
			!fits(math.MaxInt64, replay.TotalTokens, replay.InFlightReservedTokens, replay.UncertainLockedTokens, bound) ||
			!fits(math.MaxInt64, replay.SettledEstCostPicos, replay.InFlightReservedCostPicos, replay.UncertainLockedCostPicos, cost) ||
			!validLedgerEntry(e, s.Meter, s.Halted) {
			return false
		}
		replay.addReservation(e)
		replay.moveReservation(e)
	}
	replay.Halted, replay.OwnerStopped, replay.HaltReason = s.Halted, s.OwnerStopped, s.HaltReason
	replay.Ledger, replay.StateChecksumSHA256 = s.Ledger, s.StateChecksumSHA256
	return reflect.DeepEqual(s, replay)
}

func validLedgerEntry(e LedgerEntry, meter MeterContract, halted bool) bool {
	if e.Status == ledgerInFlight {
		return false
	}
	if u := e.ObservedUsage; u != nil {
		n, ok := sumTokens(u.Prompt, u.Completion, u.Extra)
		cost, costOK := meter.cost(u.Prompt, u.Completion, u.Extra)
		if !ok || n != u.Total || u.Cached < 0 || u.Cached > u.Prompt || u.CacheWrite < 0 || u.CacheWrite > u.Prompt-u.Cached ||
			(!isHaikuMessagesMeter(meter.Version) && u.CacheWrite != 0) || u.Reasoning < 0 || u.Reasoning > u.Completion ||
			costOK != (e.ObservedCostPicos != nil) || (costOK && cost != *e.ObservedCostPicos) {
			return false
		}
	} else if e.ObservedCostPicos != nil {
		return false
	}
	switch e.Status {
	case ledgerCompleted, ledgerError:
		u := e.ObservedUsage
		validFault := e.ContentFaultCode == "" || (e.Status == ledgerCompleted &&
			((isHaikuMessagesMeter(meter.Version) && isKnownHaikuContentFault(e.ContentFaultCode)) ||
				(isDeepSeekOpenAIMeter(meter.Version) && isKnownDeepSeekContentFault(e.ContentFaultCode))))
		return validFault && u != nil && !e.exceedsReservation() && e.HaltNote == "" &&
			(e.Status == ledgerCompleted) == (e.UpstreamStatus >= 200 && e.UpstreamStatus < 300) &&
			e.PromptTokens == u.Prompt && e.CachedTokens == u.Cached && e.CompletionTokens == u.Completion &&
			e.ExtraTokens == u.Extra && e.TotalTokens == u.Total && e.SettledEstCostPicos == *e.ObservedCostPicos &&
			e.SettledEstCostUSD == dollars(e.SettledEstCostPicos)
	case ledgerUncertain, ledgerOverrun:
		return e.ContentFaultCode == "" && halted && e.HaltNote != "" && (e.Status == ledgerOverrun) == (e.ObservedUsage != nil && e.exceedsReservation()) &&
			e.PromptTokens == 0 && e.CachedTokens == 0 && e.CompletionTokens == 0 && e.ExtraTokens == 0 &&
			e.TotalTokens == 0 && e.SettledEstCostPicos == 0 && e.SettledEstCostUSD == 0
	default:
		return false
	}
}

func syncDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// The directory guard is exclusive and durable before publishing an image.
// It is removed only after the new image and rename are durable. A failed
// fsync/rename leaves the guard; a stale proxy handle cannot overwrite a
// newer reservation or stop because the expected checksum is checked while
// holding the guard. The ledger directory must be owner-controlled.
func (p *AdmissionProxy) persistLocked() (err error) {
	if p.storageFailed {
		return quotaStateErr("state transaction previously failed")
	}
	defer func() {
		if err != nil {
			p.storageFailed = true
			p.stopLocked("PERSISTENCE_FAILED_CLOSED")
		}
	}()
	dir := filepath.Dir(p.statePath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	guard := p.statePath + ".pending"
	if err := os.Mkdir(guard, 0o700); err != nil {
		return err
	}
	if err := syncDir(dir); err != nil {
		return err
	}
	current, err := readProxyState(p.statePath)
	matches := (errors.Is(err, os.ErrNotExist) && p.checksum == "") || (err == nil && p.checksum == current.StateChecksumSHA256)
	if !matches {
		// Keep the guard on any ambiguity. Continuing from a stale view is
		// never safe and must not permit a fresh handle to resume either.
		return quotaStateErr("state changed since proxy attachment")
	}
	sum, err := computeStateChecksum(p.state)
	if err != nil {
		return err
	}
	image := p.state
	image.StateChecksumSHA256 = sum
	raw, err := json.MarshalIndent(image, "", "  ")
	if err != nil {
		return err
	}
	tmp := p.statePath + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := bytes.NewReader(append(raw, '\n')).WriteTo(f); err != nil {
		_ = f.Close()
		return err
	}
	sync := f.Sync
	if p.cfg.SyncHook != nil {
		sync = func() error { return p.cfg.SyncHook(f) }
	}
	if err := errors.Join(sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp, p.statePath); err != nil {
		return err
	}
	if err := syncDir(dir); err != nil {
		return err
	}
	if err := os.Remove(guard); err != nil {
		return err
	}
	// If removal of a committed guard is not durable, the only possible
	// restart outcomes are the committed image or rejection by the guard.
	// No accounting durability depends on this cleanup being flushed.
	p.checksum = sum
	p.state.StateChecksumSHA256 = sum
	return nil
}
