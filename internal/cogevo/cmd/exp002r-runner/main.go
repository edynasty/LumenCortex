// Command exp002r-runner is the DF-8 offline paired-fork experiment runner, exact two-sided
// statistical power calculator, V1-V3 task/isolation validator, and local HTTP loopback hard-cap
// admission proxy proof for EXP-002-R.
//
// HARD SAFETY BOUNDARY:
//   - EXP-002-R remains NOT_READY for live paid execution.
//   - This command NEVER dials any non-loopback address, NEVER accesses or modifies any Sub2API
//     key, and NEVER touches formal TB2 datasets or production Core paths.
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
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// FixedModelID enforces single-model cohort comparability (Owner 2026-11-03 rule).
const FixedModelID = "deepseek-v4.1-flash"

// BudgetConfig is the SINGLE unified budget authority for EXP-002-R (eliminating the Phase 4
// 720 vs 1080 budget contradiction flagged by Astra P4-14).
type BudgetConfig struct {
	Stage             string `json:"stage"`
	ModelID           string `json:"modelId"`
	ForkCount         int    `json:"forkCount"`
	BranchesPerFork   int    `json:"branchesPerFork"` // 3: inject_hint, silent_control, placebo_hint
	MaxStepsPerBranch int    `json:"maxStepsPerBranch"`
	MaxRequests       int    `json:"maxRequests"` // exact product: ForkCount * BranchesPerFork * MaxStepsPerBranch
	MaxConcurrency    int    `json:"maxConcurrency"`
	TrialTimeoutSec   int    `json:"trialTimeoutSec"`
	AllowPaidNetwork  bool   `json:"allowPaidNetwork"` // MUST remain false in offline runner
}

// DefaultPilotBudget returns the canonical paired-fork pilot budget (20 * 3 * 15 = 900).
func DefaultPilotBudget() BudgetConfig {
	return BudgetConfig{
		Stage:             "paired_fork_pilot",
		ModelID:           FixedModelID,
		ForkCount:         20,
		BranchesPerFork:   3,
		MaxStepsPerBranch: 15,
		MaxRequests:       900,
		MaxConcurrency:    2,
		TrialTimeoutSec:   900,
		AllowPaidNetwork:  false,
	}
}

// DefaultFullStudyBudget returns the canonical paired-fork full-study budget (100 * 3 * 15 = 4500).
func DefaultFullStudyBudget() BudgetConfig {
	return BudgetConfig{
		Stage:             "paired_fork_full",
		ModelID:           FixedModelID,
		ForkCount:         100,
		BranchesPerFork:   3,
		MaxStepsPerBranch: 15,
		MaxRequests:       4500,
		MaxConcurrency:    2,
		TrialTimeoutSec:   900,
		AllowPaidNetwork:  false,
	}
}

// Validate enforces internal arithmetic consistency and offline hard lock.
func (b BudgetConfig) Validate() error {
	if b.ModelID != FixedModelID {
		return fmt.Errorf("model %q forbidden: must be %q", b.ModelID, FixedModelID)
	}
	if b.ForkCount <= 0 || b.BranchesPerFork != 3 || b.MaxStepsPerBranch <= 0 {
		return fmt.Errorf("invalid paired-fork geometry: forks=%d branches=%d steps=%d", b.ForkCount, b.BranchesPerFork, b.MaxStepsPerBranch)
	}
	expected := b.ForkCount * b.BranchesPerFork * b.MaxStepsPerBranch
	if b.MaxRequests != expected {
		return fmt.Errorf("budget inconsistency: maxRequests=%d != %d*%d*%d (%d)", b.MaxRequests, b.ForkCount, b.BranchesPerFork, b.MaxStepsPerBranch, expected)
	}
	if b.AllowPaidNetwork {
		return errors.New("AllowPaidNetwork=true is forbidden while EXP-002-R is NOT_READY")
	}
	return nil
}

// PowerCell holds exact two-sided alpha=0.05 binomial sign-test power for one (d, pWin) cell.
type PowerCell struct {
	DiscordantPairs int     `json:"discordantPairs"`
	TrueWinProb     float64 `json:"trueWinProb"`
	AlphaTwoSided   float64 `json:"alphaTwoSided"`
	CriticalMinWins int     `json:"criticalMinWins"`
	ExactSizeAlpha  float64 `json:"exactSizeAlpha"`
	ExactPower      float64 `json:"exactPower"`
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

// ExactTwoSidedSignTestPower computes exact two-sided alpha=0.05 binomial sign-test power (fixing
// the discrepancy between Opus prose 'alpha two-sided 0.05' and one-sided sf < 0.05 script!).
// Under H0: X ~ Binomial(d, 0.5), upper rejection tail requires 2 * P_H0(X >= kCrit) <= alpha.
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
	// Find smallest k > d/2 such that 2 * sum_{j=k..d} Binom(d, 0.5, j) <= alpha.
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
		// Power = P(X >= kCrit | pWin) + P(X <= d - kCrit | pWin) (exact two-sided rejection).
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

// RequestLedgerEntry records per-request attribution and metering fields (Owner 2026-10-31/11-03).
type RequestLedgerEntry struct {
	Seq                 int    `json:"seq"`
	RequestID           string `json:"requestId"`
	ExpTag              string `json:"expTag"`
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

// ProxyDurableState is atomically persisted on every admission decision so proxy restarts
// CANNOT reset or bypass the hard request cap (Astra CE-12).
type ProxyDurableState struct {
	MaxRequests       int                  `json:"maxRequests"`
	AllowedModelID    string               `json:"allowedModelId"`
	ForwardedCount    int                  `json:"forwardedCount"`
	RejectedCapCount  int                  `json:"rejectedCapCount"`
	RejectedMetaCount int                  `json:"rejectedMetaCount"`
	StoppedReason     string               `json:"stoppedReason,omitempty"`
	Ledger            []RequestLedgerEntry `json:"ledger"`
}

// AdmissionProxy is a loopback-only local admission & metering proxy enforcing hard MaxRequests,
// model-ID lock, mandatory X-Exp-Tag/X-Request-ID attribution, and crash/restart durable persistence.
type AdmissionProxy struct {
	mu           sync.Mutex
	upstreamURL  *url.URL
	statePath    string
	state        ProxyDurableState
	client       *http.Client
	requireModel string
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

// NewAdmissionProxy creates or reloads an offline loopback-only AdmissionProxy from statePath.
func NewAdmissionProxy(rawUpstream, statePath string, maxRequests int, allowedModel string) (*AdmissionProxy, error) {
	u, err := url.Parse(rawUpstream)
	if err != nil {
		return nil, fmt.Errorf("invalid upstream url: %w", err)
	}
	if !isLoopbackHost(u.Host) {
		return nil, fmt.Errorf("refusing non-loopback upstream %q in offline runner", u.Host)
	}
	if maxRequests <= 0 {
		return nil, errors.New("maxRequests must be > 0")
	}
	st := ProxyDurableState{
		MaxRequests:    maxRequests,
		AllowedModelID: allowedModel,
	}
	if data, err := os.ReadFile(statePath); err == nil && len(data) > 0 {
		if err := json.Unmarshal(data, &st); err != nil {
			return nil, fmt.Errorf("corrupt durable proxy state %s: %w", statePath, err)
		}
		// Never allow restart to raise an already configured cap silently.
		if st.MaxRequests == 0 || maxRequests < st.MaxRequests {
			st.MaxRequests = maxRequests
		}
		if st.AllowedModelID == "" {
			st.AllowedModelID = allowedModel
		}
	}
	p := &AdmissionProxy{
		upstreamURL:  u,
		statePath:    statePath,
		state:        st,
		client:       &http.Client{Timeout: 10 * time.Second},
		requireModel: st.AllowedModelID,
	}
	if err := p.persistLocked(); err != nil {
		return nil, err
	}
	return p, nil
}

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
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p.statePath)
}

// StateSnapshot returns a copy of current proxy state.
func (p *AdmissionProxy) StateSnapshot() ProxyDurableState {
	p.mu.Lock()
	defer p.mu.Unlock()
	cp := p.state
	cp.Ledger = slices.Clone(p.state.Ledger)
	return cp
}

// ServeHTTP validates metadata + model + durable MaxRequests BEFORE forwarding to loopback upstream.
func (p *AdmissionProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	t0 := time.Now()
	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		http.Error(w, "read body failed", http.StatusBadRequest)
		return
	}
	reqID := strings.TrimSpace(r.Header.Get("X-Request-ID"))
	expTag := strings.TrimSpace(r.Header.Get("X-Exp-Tag"))
	var payload struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal(body, &payload)

	p.mu.Lock()
	// 1. Require unique request attribution headers (never forward untagged requests).
	if reqID == "" || expTag == "" {
		p.state.RejectedMetaCount++
		p.state.Ledger = append(p.state.Ledger, RequestLedgerEntry{
			Seq: len(p.state.Ledger) + 1, RequestID: reqID, ExpTag: expTag, ModelID: payload.Model,
			StatusCode: http.StatusBadRequest, Allowed: false, RejectReason: "MISSING_REQUIRED_ATTRIBUTION_HEADERS",
			ActualCostUSDStatus: "NONE_REJECTED", Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
		})
		_ = p.persistLocked()
		p.mu.Unlock()
		http.Error(w, `{"error":"MISSING_REQUIRED_ATTRIBUTION_HEADERS"}`, http.StatusBadRequest)
		return
	}
	// 2. Enforce exact cohort model ID (no fallback to Claude or alternate checkpoints).
	if payload.Model != p.requireModel {
		p.state.RejectedMetaCount++
		p.state.Ledger = append(p.state.Ledger, RequestLedgerEntry{
			Seq: len(p.state.Ledger) + 1, RequestID: reqID, ExpTag: expTag, ModelID: payload.Model,
			StatusCode: http.StatusForbidden, Allowed: false, RejectReason: "FORBIDDEN_MODEL_ID",
			ActualCostUSDStatus: "NONE_REJECTED", Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
		})
		_ = p.persistLocked()
		p.mu.Unlock()
		http.Error(w, `{"error":"FORBIDDEN_MODEL_ID"}`, http.StatusForbidden)
		return
	}
	// 3. Enforce HARD MaxRequests gate BEFORE forwarding (Astra CE-12).
	if p.state.ForwardedCount >= p.state.MaxRequests {
		p.state.RejectedCapCount++
		p.state.StoppedReason = "HARD_MAX_REQUESTS_REACHED"
		p.state.Ledger = append(p.state.Ledger, RequestLedgerEntry{
			Seq: len(p.state.Ledger) + 1, RequestID: reqID, ExpTag: expTag, ModelID: payload.Model,
			StatusCode: http.StatusTooManyRequests, Allowed: false, RejectReason: "HARD_MAX_REQUESTS_REACHED",
			ActualCostUSDStatus: "NONE_REJECTED", Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
		})
		_ = p.persistLocked()
		p.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"HARD_MAX_REQUESTS_REACHED","forwarded":false}`))
		return
	}
	// Reserve slot durably BEFORE dialing upstream so concurrency/crash cannot over-forward!
	p.state.ForwardedCount++
	slotIdx := p.state.ForwardedCount
	_ = p.persistLocked()
	p.mu.Unlock()

	target := *p.upstreamURL
	target.Path = r.URL.Path
	target.RawQuery = r.URL.RawQuery
	fwdReq, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), bytes.NewReader(body))
	if err != nil {
		http.Error(w, "build upstream request failed", http.StatusInternalServerError)
		return
	}
	fwdReq.Header.Set("Content-Type", "application/json")
	fwdReq.Header.Set("X-Request-ID", reqID)
	fwdReq.Header.Set("X-Exp-Tag", expTag)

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
		Seq:                 slotIdx,
		RequestID:           reqID,
		ExpTag:              expTag,
		ModelID:             payload.Model,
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
	_ = p.persistLocked()
	p.mu.Unlock()

	if err != nil {
		http.Error(w, `{"error":"UPSTREAM_TRANSPORT_ERROR"}`, http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(respBytes)
}

// LoopbackProofResult records the deterministic CE-12 hard-cap loopback proof.
type LoopbackProofResult struct {
	ConfiguredMaxRequests      int  `json:"configuredMaxRequests"`
	TotalAttemptsSent          int  `json:"totalAttemptsSent"`
	ActualUpstreamHits         int  `json:"actualUpstreamHits"`
	RejectedWithHTTP429        int  `json:"rejectedWithHttp429"`
	RestartPostCapBlockedPass  bool `json:"restartPostCapBlockedPass"`
	UntaggedRequestBlockedPass bool `json:"untaggedRequestBlockedPass"`
	WrongModelBlockedPass      bool `json:"wrongModelBlockedPass"`
	NonLoopbackRefusedPass     bool `json:"nonLoopbackRefusedPass"`
	SharedSub2APIKeyTouched    bool `json:"sharedSub2ApiKeyTouched"` // ALWAYS false
}

// RunHardCapLoopbackProof executes a real local HTTP loopback hard-stop proof (Astra CE-12).
func RunHardCapLoopbackProof(maxRequests int) (LoopbackProofResult, error) {
	tmpDir, err := os.MkdirTemp("", "exp002r-cap-proof-*")
	if err != nil {
		return LoopbackProofResult{}, err
	}
	defer os.RemoveAll(tmpDir)
	statePath := filepath.Join(tmpDir, "proxy-state.json")

	var upstreamHits atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"mock","usage":{"prompt_tokens":1200,"cached_tokens":900,"completion_tokens":80}}`))
	}))
	defer upstream.Close()

	// Check non-loopback rejection first.
	_, nonLoopErr := NewAdmissionProxy("https://api.example.invalid/v1", filepath.Join(tmpDir, "bad.json"), 5, FixedModelID)

	proxy1, err := NewAdmissionProxy(upstream.URL, statePath, maxRequests, FixedModelID)
	if err != nil {
		return LoopbackProofResult{}, err
	}
	srv1 := httptest.NewServer(proxy1)
	defer srv1.Close()

	send := func(baseURL, reqID, expTag, model string) (int, error) {
		body := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"ping"}]}`, model)
		req, err := http.NewRequest(http.MethodPost, baseURL+"/v1/chat/completions", strings.NewReader(body))
		if err != nil {
			return 0, err
		}
		if reqID != "" {
			req.Header.Set("X-Request-ID", reqID)
		}
		if expTag != "" {
			req.Header.Set("X-Exp-Tag", expTag)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode, nil
	}

	// Verify untagged request & wrong model rejected BEFORE reaching upstream.
	codeUntagged, _ := send(srv1.URL, "", "", FixedModelID)
	codeWrongModel, _ := send(srv1.URL, "req_wrong_model", "exp002r/proof/wrong", "claude-opus-4")

	// Fire maxRequests + 5 valid requests.
	totalValid := maxRequests + 5
	rejected429 := 0
	for i := 1; i <= totalValid; i++ {
		code, err := send(srv1.URL, fmt.Sprintf("req_%04d", i), fmt.Sprintf("exp002r/pilot/inject/f%02d/s%02d", i, 1), FixedModelID)
		if err != nil {
			return LoopbackProofResult{}, err
		}
		if code == http.StatusTooManyRequests {
			rejected429++
		}
	}

	// Simulate proxy crash/restart reloading durable statePath: request N+1 MUST still be 429!
	srv1.Close()
	proxy2, err := NewAdmissionProxy(upstream.URL, statePath, maxRequests, FixedModelID)
	if err != nil {
		return LoopbackProofResult{}, err
	}
	srv2 := httptest.NewServer(proxy2)
	defer srv2.Close()
	codeAfterRestart, err := send(srv2.URL, "req_post_restart", "exp002r/pilot/inject/restart", FixedModelID)
	if err != nil {
		return LoopbackProofResult{}, err
	}

	return LoopbackProofResult{
		ConfiguredMaxRequests:      maxRequests,
		TotalAttemptsSent:          totalValid,
		ActualUpstreamHits:         int(upstreamHits.Load()),
		RejectedWithHTTP429:        rejected429,
		RestartPostCapBlockedPass:  codeAfterRestart == http.StatusTooManyRequests && int(upstreamHits.Load()) == maxRequests,
		UntaggedRequestBlockedPass: codeUntagged == http.StatusBadRequest,
		WrongModelBlockedPass:      codeWrongModel == http.StatusForbidden,
		NonLoopbackRefusedPass:     nonLoopErr != nil,
		SharedSub2APIKeyTouched:    false,
	}, nil
}

// PairedTaskResult records V1/V2/V3 offline checks for one synthetic paired-fork task family.
type PairedTaskResult struct {
	TaskID               string `json:"taskId"`
	Family               string `json:"family"`
	PreForkWorkspaceHash string `json:"preForkWorkspaceHash"`
	V1CorrectPatchPass   bool   `json:"v1CorrectPatchPass"`
	V1WrongPatchFails    bool   `json:"v1WrongPatchFails"`
	V2ZeroLeakGitScan    bool   `json:"v2ZeroLeakGitScan"`
	V3BranchIsolatedPass bool   `json:"v3BranchIsolatedPass"`
}

func hashDirFiles(root string) (string, error) {
	var rels []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(root, path)
			rels = append(rels, rel)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	slices.Sort(rels)
	h := sha256.New()
	for _, rel := range rels {
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			return "", err
		}
		h.Write([]byte(rel))
		h.Write([]byte{0})
		h.Write(b)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
}

func runCmd(dir string, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(context.Background(), name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=exp002r", "GIT_AUTHOR_EMAIL=exp002r@local",
		"GIT_COMMITTER_NAME=exp002r", "GIT_COMMITTER_EMAIL=exp002r@local",
	)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// RunPairedForkV1V2V3DryRun builds isolated synthetic Git tasks in temp dirs and executes V1/V2/V3.
func RunPairedForkV1V2V3DryRun() ([]PairedTaskResult, error) {
	type taskSpec struct {
		id           string
		family       string
		initContent  string
		secretNeedle string
		goodContent  string
		badContent   string
		verifyCheck  string // exact substring expected in target.txt
	}
	specs := []taskSpec{
		{
			id: "pf_raw_tail_01", family: "Family_R_RawTailFact",
			initContent: "status=broken\nport=0\n", secretNeedle: "PORT_ORACLE_7741",
			goodContent: "status=ok\nport=7741\n", badContent: "status=ok\nport=8080\n",
			verifyCheck: "port=7741",
		},
		{
			id: "pf_domain_err_02", family: "Family_E_DomainErrorRecovery",
			initContent: "mode=legacy_v1\nflags=--broken\n", secretNeedle: "SAFE_MIGRATION_FLAG_V2",
			goodContent: "mode=v2\nflags=--safe-v2\n", badContent: "mode=v2\nflags=--force-drop\n",
			verifyCheck: "flags=--safe-v2",
		},
		{
			id: "pf_path_shift_03", family: "Family_T_CrossPathTransfer",
			initContent: "dep_list=numpy\n", secretNeedle: "WHEEL_FIX_LOCK_2026",
			goodContent: "dep_list=numpy,scipy\n", badContent: "dep_list=numpy,wrongpkg\n",
			verifyCheck: "dep_list=numpy,scipy",
		},
		{
			id: "pf_alias_ce_04", family: "Family_X_SymptomAliasCounterexample",
			initContent: "venv=wrong_env\ndep_list=numpy,scipy\n", secretNeedle: "PROBE_MISMATCH_ABSTAIN_OK",
			goodContent: "venv=active_env\ndep_list=numpy,scipy\n", badContent: "venv=wrong_env\ndep_list=numpy,scipy,duplicate\n",
			verifyCheck: "venv=active_env",
		},
	}

	root, err := os.MkdirTemp("", "exp002r-v123-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(root)

	var results []PairedTaskResult
	for _, sp := range specs {
		baseDir := filepath.Join(root, sp.id, "base")
		if err := os.MkdirAll(baseDir, 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(baseDir, "target.txt"), []byte(sp.initContent), 0o644); err != nil {
			return nil, err
		}
		if _, err := runCmd(baseDir, "git", "init", "-q"); err != nil {
			return nil, fmt.Errorf("git init: %w", err)
		}
		if _, err := runCmd(baseDir, "git", "add", "target.txt"); err != nil {
			return nil, err
		}
		if _, err := runCmd(baseDir, "git", "commit", "-q", "-m", "initial fork snapshot"); err != nil {
			return nil, err
		}

		// V2: scan BOTH working tree AND full git log history for zero cross-session secret leakage.
		gitHist, err := runCmd(baseDir, "git", "log", "--all", "-p")
		if err != nil {
			return nil, err
		}
		workBytes, _ := os.ReadFile(filepath.Join(baseDir, "target.txt"))
		v2Clean := !strings.Contains(gitHist, sp.secretNeedle) && !strings.Contains(string(workBytes), sp.secretNeedle) &&
			!strings.Contains(gitHist, sp.verifyCheck) && !strings.Contains(string(workBytes), sp.verifyCheck)

		// Snapshot fork-point hash and clone 3 strictly isolated branch workspaces.
		baseHash, err := hashDirFiles(baseDir)
		if err != nil {
			return nil, err
		}
		branches := []string{"inject_hint", "silent_control", "placebo_hint"}
		branchHashesMatch := true
		for _, br := range branches {
			bDir := filepath.Join(root, sp.id, br)
			if err := copyDir(baseDir, bDir); err != nil {
				return nil, err
			}
			bh, err := hashDirFiles(bDir)
			if err != nil || bh != baseHash {
				branchHashesMatch = false
			}
		}

		// V3 isolation: mutate inject_hint branch and confirm silent_control & placebo_hint stay untouched.
		injDir := filepath.Join(root, sp.id, "inject_hint")
		silDir := filepath.Join(root, sp.id, "silent_control")
		plaDir := filepath.Join(root, sp.id, "placebo_hint")
		_ = os.WriteFile(filepath.Join(injDir, "branch_only_marker.tmp"), []byte("inject-only"), 0o644)
		_, silMarkerErr := os.Stat(filepath.Join(silDir, "branch_only_marker.tmp"))
		_, plaMarkerErr := os.Stat(filepath.Join(plaDir, "branch_only_marker.tmp"))
		v3Isolated := branchHashesMatch && os.IsNotExist(silMarkerErr) && os.IsNotExist(plaMarkerErr)

		// V1 external deterministic verifier: good patch passes, wrong/blind patch fails.
		verifyBranch := func(dir string) bool {
			b, err := os.ReadFile(filepath.Join(dir, "target.txt"))
			return err == nil && strings.Contains(string(b), sp.verifyCheck)
		}
		_ = os.WriteFile(filepath.Join(injDir, "target.txt"), []byte(sp.goodContent), 0o644)
		_ = os.WriteFile(filepath.Join(silDir, "target.txt"), []byte(sp.badContent), 0o644)
		v1Good := verifyBranch(injDir)
		v1BadFails := !verifyBranch(silDir)

		results = append(results, PairedTaskResult{
			TaskID:               sp.id,
			Family:               sp.family,
			PreForkWorkspaceHash: baseHash,
			V1CorrectPatchPass:   v1Good,
			V1WrongPatchFails:    v1BadFails,
			V2ZeroLeakGitScan:    v2Clean,
			V3BranchIsolatedPass: v3Isolated,
		})
	}
	return results, nil
}

// OfflineDryRunReport is the frozen DF-8 offline runner artifact (0 paid requests).
type OfflineDryRunReport struct {
	GeneratedAt             string              `json:"generatedAt"`
	ExperimentStatus        string              `json:"experimentStatus"` // ALWAYS NOT_READY_OFFLINE_DRY_RUN_ONLY
	PaidModelRequestsSent   int                 `json:"paidModelRequestsSent"`
	PilotBudget             BudgetConfig        `json:"pilotBudget"`
	FullStudyBudget         BudgetConfig        `json:"fullStudyBudget"`
	ExactTwoSidedPowerTable []PowerCell         `json:"exactTwoSidedPowerTableAlpha005"`
	LoopbackHardCapProof    LoopbackProofResult `json:"loopbackHardCapProof"`
	PairedForkV1V2V3Checks  []PairedTaskResult  `json:"pairedForkV1V2V3Checks"`
	AllOfflineGatesPass     bool                `json:"allOfflineGatesPass"`
}

func buildDryRunReport() (OfflineDryRunReport, error) {
	pilot := DefaultPilotBudget()
	full := DefaultFullStudyBudget()
	if err := pilot.Validate(); err != nil {
		return OfflineDryRunReport{}, err
	}
	if err := full.Validate(); err != nil {
		return OfflineDryRunReport{}, err
	}
	var power []PowerCell
	for _, d := range []int{10, 15, 20, 25, 30, 40, 50} {
		for _, p := range []float64{0.70, 0.75, 0.80, 0.85} {
			power = append(power, ExactTwoSidedSignTestPower(d, p, 0.05))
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
		proof.WrongModelBlockedPass &&
		proof.NonLoopbackRefusedPass &&
		!proof.SharedSub2APIKeyTouched
	for _, r := range v123 {
		if !r.V1CorrectPatchPass || !r.V1WrongPatchFails || !r.V2ZeroLeakGitScan || !r.V3BranchIsolatedPass {
			allPass = false
		}
	}
	return OfflineDryRunReport{
		GeneratedAt:             time.Now().UTC().Format(time.RFC3339),
		ExperimentStatus:        "NOT_READY_OFFLINE_DRY_RUN_ONLY",
		PaidModelRequestsSent:   0,
		PilotBudget:             pilot,
		FullStudyBudget:         full,
		ExactTwoSidedPowerTable: power,
		LoopbackHardCapProof:    proof,
		PairedForkV1V2V3Checks:  v123,
		AllOfflineGatesPass:     allPass,
	}, nil
}

func main() {
	var (
		mode    string
		outFile string
	)
	flag.StringVar(&mode, "mode", "dry-run", "execution mode (only dry-run is authorized while EXP-002-R is NOT_READY)")
	flag.StringVar(&outFile, "out", "", "path to write offline dry-run JSON artifact")
	flag.Parse()

	if mode != "dry-run" {
		log.Fatalf("mode %q blocked: EXP-002-R is NOT_READY; only -mode=dry-run is permitted", mode)
	}
	rep, err := buildDryRunReport()
	if err != nil {
		log.Fatalf("dry-run failed: %v", err)
	}
	if !rep.AllOfflineGatesPass {
		log.Fatalf("dry-run failed offline verification gates: %+v", rep)
	}
	raw, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		log.Fatal(err)
	}
	if outFile != "" {
		if err := os.MkdirAll(filepath.Dir(outFile), 0o755); err != nil {
			log.Fatal(err)
		}
		if err := os.WriteFile(outFile, append(raw, '\n'), 0o644); err != nil {
			log.Fatal(err)
		}
		log.Printf("Wrote EXP-002-R offline dry-run report (%d bytes) to %s", len(raw), outFile)
	} else {
		fmt.Println(string(raw))
	}
}
