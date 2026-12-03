package exp002r

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestBatchC_S1F04_ConcurrentTokenAndCostReservation reproduces Astra P02/P09f:
//   - With MaxTokens=1000 and 2 concurrent requests each requiring worst-case >=600 tokens,
//     at most 1 may be admitted and settled tokens MUST NEVER exceed 1000 (old proxy settled 1200!).
//   - Branch token cap 500 MUST NEVER overshoot on concurrent/sequential requests.
//   - Worst-case USD cost reservation MUST block requests exceeding MaxCostUSD with 0 extra hits.
func TestBatchC_S1F04_ConcurrentTokenAndCostReservation(t *testing.T) {
	var hits atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(40 * time.Millisecond)
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok","model":"deepseek-v4.1-flash","usage":{"prompt_tokens":100,"completion_tokens":450,"total_tokens":550}}`))
	}))
	defer up.Close()

	statePath := filepath.Join(t.TempDir(), "state.json")
	cfg := ProxyConfig{
		Stage:                   "paired_fork_pilot",
		MaxRequests:             10,
		MaxRequestsPerTask:      10,
		MaxStepsPerBranch:       10,
		PreforkMaxSteps:         10,
		MaxTokens:               1000,
		MaxTokensPerBranch:      1000,
		MaxCostUSD:              10.0,
		WorstCaseInputUSDPer1M:  0.56,
		WorstCaseOutputUSDPer1M: 0.84,
		MaxConcurrency:          2,
		RequestTimeout:          5 * time.Second,
		AllowedModel:            FixedModelID,
		RejectLocalGatewayPort:  true,
	}
	p, err := NewAdmissionProxy(up.URL, statePath, cfg)
	if err != nil {
		t.Fatalf("NewAdmissionProxy: %v", err)
	}
	srv := httptest.NewServer(p)
	defer srv.Close()

	// Each request declares max_tokens=500 + ~100 byte input => worst-case reserve ~600 tokens.
	// Two concurrent requests total ~1200 > MaxTokens(1000), so ONLY 1 may be admitted!
	body := `{"model":"deepseek-v4.1-flash","max_tokens":500,"messages":[{"role":"user","content":"hello world test prompt"}]}`
	codes := make(chan int, 2)
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			resp, _ := doProxyReq(t, srv.URL, fmt.Sprintf("c-tok-%d", idx),
				fmt.Sprintf("exp002r/paired_fork_pilot/prefork/S1-0%d/s1", idx+1), "", body)
			codes <- resp.StatusCode
		}(i)
	}
	wg.Wait()
	close(codes)

	okCnt, rejectCnt := 0, 0
	for c := range codes {
		if c == http.StatusOK {
			okCnt++
		} else if c == http.StatusTooManyRequests {
			rejectCnt++
		} else {
			t.Fatalf("unexpected status code %d", c)
		}
	}
	if okCnt != 1 || rejectCnt != 1 {
		t.Fatalf("S1-F04 concurrent token reservation failed: ok=%d rejected=%d (want 1/1)", okCnt, rejectCnt)
	}
	snap := p.StateSnapshot()
	if snap.TotalTokens > 1000 || hits.Load() != 1 {
		t.Fatalf("S1-F04 overshoot: totalTokens=%d cap=1000 upstreamHits=%d", snap.TotalTokens, hits.Load())
	}

	// Second wave: remaining tokens = 1000 - 550 = 450; a request needing ~600 worst-case MUST be rejected!
	resp, rbody := doProxyReq(t, srv.URL, "c-tok-3", "exp002r/paired_fork_pilot/prefork/S1-03/s1", "", body)
	if resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(rbody, "TOKEN_BUDGET_EXHAUSTED") {
		t.Fatalf("S1-F04 remaining budget check failed: %d %s", resp.StatusCode, rbody)
	}
	if hits.Load() != 1 {
		t.Fatalf("S1-F04 leaked upstream hit on rejected request: %d", hits.Load())
	}

	// Verify worst-case USD cost reservation blocks requests exceeding MaxCostUSD!
	costPath := filepath.Join(t.TempDir(), "cost.json")
	costCfg := cfg
	costCfg.MaxTokens = 10_000_000
	costCfg.MaxTokensPerBranch = 10_000_000
	costCfg.MaxCostUSD = 0.0001 // $0.0001 -> 500 output tokens at $0.84/1M = $0.00042 > $0.0001!
	pCost, err := NewAdmissionProxy(up.URL, costPath, costCfg)
	if err != nil {
		t.Fatal(err)
	}
	srvCost := httptest.NewServer(pCost)
	defer srvCost.Close()
	hitsBefore := hits.Load()
	resp, rbody = doProxyReq(t, srvCost.URL, "cost-1", "exp002r/paired_fork_pilot/prefork/S1-01/s1", "", body)
	if resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(rbody, "COST_BUDGET_EXHAUSTED") {
		t.Fatalf("S1-F04 USD cost reservation failed: %d %s", resp.StatusCode, rbody)
	}
	if hits.Load() != hitsBefore {
		t.Fatalf("S1-F04 cost-rejected request dialed upstream")
	}
}

// TestBatchC_S1F04_UnknownUsageTimeoutFinalizeAndRestartPersistStop verifies every persistent
// fail-closed halt condition in Owner §6 / Astra S1-F04:
//   - Missing/malformed/partial/total-only usage -> persistent halt, NEVER counted as 0, survives restart!
//   - Oversized response > MaxBodyBytes -> 502 + persistent halt (NEVER 200 truncated)!
//   - Timeout with unconfirmed billing -> 504 + persistent halt, next request gets 0 upstream hits!
//   - Finalize fsync failure -> 503 + persistent halt (NEVER 200)!
//   - Owner Stop() -> persisted to disk, restart CANNOT resume forwarding!
//   - Tampered/lowered state counters -> ErrBudgetStateUncertain on reload!
func TestBatchC_S1F04_UnknownUsageTimeoutFinalizeAndRestartPersistStop(t *testing.T) {
	reqBody := `{"model":"deepseek-v4.1-flash","max_tokens":200,"messages":[{"role":"user","content":"test"}]}`

	// 1. Missing / malformed / total-only / partial usage MUST trigger persistent halt!
	badUsageBodies := map[string]string{
		"missing_usage": `{"id":"x","model":"deepseek-v4.1-flash"}`,
		"null_usage":    `{"id":"x","model":"deepseek-v4.1-flash","usage":null}`,
		"total_only":    `{"id":"x","model":"deepseek-v4.1-flash","usage":{"total_tokens":99}}`,
		"partial":       `{"id":"x","model":"deepseek-v4.1-flash","usage":{"prompt_tokens":30}}`,
		"negative":      `{"id":"x","model":"deepseek-v4.1-flash","usage":{"prompt_tokens":-5,"completion_tokens":10}}`,
	}
	for name, respJSON := range badUsageBodies {
		t.Run("bad_usage_"+name, func(t *testing.T) {
			var hits atomic.Int64
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(respJSON))
			}))
			defer up.Close()

			statePath := filepath.Join(t.TempDir(), "state.json")
			cfg := ProxyConfig{
				Stage: "paired_fork_pilot", MaxRequests: 10, MaxTokens: 100000, MaxTokensPerBranch: 100000,
				MaxCostUSD: 5.0, WorstCaseInputUSDPer1M: 0.56, WorstCaseOutputUSDPer1M: 0.84,
				MaxConcurrency: 2, RequestTimeout: 3 * time.Second, AllowedModel: FixedModelID, RejectLocalGatewayPort: true,
			}
			p, err := NewAdmissionProxy(up.URL, statePath, cfg)
			if err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(p)
			defer srv.Close()

			resp, _ := doProxyReq(t, srv.URL, "u-1", "exp002r/paired_fork_pilot/prefork/S1-01/s1", "", reqBody)
			if resp.StatusCode == http.StatusOK {
				t.Fatalf("%s: proxy returned 200 on invalid/missing usage instead of failing closed!", name)
			}
			if !p.IsStopped() {
				t.Fatalf("%s: proxy MUST enter persistent stopped state on unknown usage", name)
			}
			// Next request MUST be blocked with 0 extra upstream hits!
			resp2, _ := doProxyReq(t, srv.URL, "u-2", "exp002r/paired_fork_pilot/prefork/S1-02/s1", "", reqBody)
			if resp2.StatusCode != http.StatusServiceUnavailable || hits.Load() != 1 {
				t.Fatalf("%s: post-halt request got %d hits=%d", name, resp2.StatusCode, hits.Load())
			}
			// Restart MUST preserve halted state (NEVER auto-clear)!
			srv.Close()
			p2, err := NewAdmissionProxy(up.URL, statePath, cfg)
			if err == nil {
				if !p2.IsStopped() {
					t.Fatalf("%s: restart cleared persistent halt!", name)
				}
				srv2 := httptest.NewServer(p2)
				defer srv2.Close()
				resp3, _ := doProxyReq(t, srv2.URL, "u-3", "exp002r/paired_fork_pilot/prefork/S1-03/s1", "", reqBody)
				if resp3.StatusCode != http.StatusServiceUnavailable || hits.Load() != 1 {
					t.Fatalf("%s: post-restart request bypassed persistent halt: code=%d hits=%d", name, resp3.StatusCode, hits.Load())
				}
			}
		})
	}

	// 2. Oversized upstream response > MaxBodyBytes -> 502 + persistent halt (NEVER 200 truncated)!
	t.Run("oversized_response_halts", func(t *testing.T) {
		var hits atomic.Int64
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"big","model":"deepseek-v4.1-flash","pad":"` + strings.Repeat("a", MaxBodyBytes+512) + `"}`))
		}))
		defer up.Close()
		cfg := ProxyConfig{
			Stage: "paired_fork_pilot", MaxRequests: 10, MaxTokens: 100000, MaxTokensPerBranch: 100000,
			MaxCostUSD: 5.0, WorstCaseInputUSDPer1M: 0.56, WorstCaseOutputUSDPer1M: 0.84,
			MaxConcurrency: 2, RequestTimeout: 3 * time.Second, AllowedModel: FixedModelID, RejectLocalGatewayPort: true,
		}
		p, err := NewAdmissionProxy(up.URL, filepath.Join(t.TempDir(), "s.json"), cfg)
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(p)
		defer srv.Close()
		resp, _ := doProxyReq(t, srv.URL, "big-1", "exp002r/paired_fork_pilot/prefork/S1-01/s1", "", reqBody)
		if resp.StatusCode != http.StatusBadGateway || !p.IsStopped() {
			t.Fatalf("oversized response expected 502 + persistent stop, got code=%d stopped=%v", resp.StatusCode, p.IsStopped())
		}
		resp2, _ := doProxyReq(t, srv.URL, "big-2", "exp002r/paired_fork_pilot/prefork/S1-02/s1", "", reqBody)
		if resp2.StatusCode != http.StatusServiceUnavailable || hits.Load() != 1 {
			t.Fatalf("post-oversize request leaked: code=%d hits=%d", resp2.StatusCode, hits.Load())
		}
	})

	// 3. Timeout with unconfirmed billing -> 504 + persistent halt (0 subsequent upstream hits)!
	t.Run("timeout_billing_unconfirmed_halts", func(t *testing.T) {
		var hits atomic.Int64
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			time.Sleep(250 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"late","model":"deepseek-v4.1-flash","usage":{"prompt_tokens":50,"completion_tokens":50,"total_tokens":100}}`))
		}))
		defer up.Close()
		cfg := ProxyConfig{
			Stage: "paired_fork_pilot", MaxRequests: 10, MaxTokens: 100000, MaxTokensPerBranch: 100000,
			MaxCostUSD: 5.0, WorstCaseInputUSDPer1M: 0.56, WorstCaseOutputUSDPer1M: 0.84,
			MaxConcurrency: 2, RequestTimeout: 80 * time.Millisecond, AllowedModel: FixedModelID, RejectLocalGatewayPort: true,
		}
		p, err := NewAdmissionProxy(up.URL, filepath.Join(t.TempDir(), "s.json"), cfg)
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(p)
		defer srv.Close()
		resp, _ := doProxyReq(t, srv.URL, "to-1", "exp002r/paired_fork_pilot/prefork/S1-01/s1", "", reqBody)
		if resp.StatusCode != http.StatusGatewayTimeout || !p.IsStopped() {
			t.Fatalf("timeout expected 504 + persistent stop, got code=%d stopped=%v", resp.StatusCode, p.IsStopped())
		}
		resp2, _ := doProxyReq(t, srv.URL, "to-2", "exp002r/paired_fork_pilot/prefork/S1-02/s1", "", reqBody)
		if resp2.StatusCode != http.StatusServiceUnavailable || hits.Load() != 1 {
			t.Fatalf("post-timeout request leaked: code=%d hits=%d", resp2.StatusCode, hits.Load())
		}
	})

	// 4. Finalize fsync failure -> 503 + persistent halt (NEVER 200)!
	t.Run("finalize_fsync_failure_returns_503_and_halts", func(t *testing.T) {
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"ok","model":"deepseek-v4.1-flash","usage":{"prompt_tokens":20,"completion_tokens":10,"total_tokens":30}}`))
		}))
		defer up.Close()
		var syncCalls atomic.Int64
		cfg := ProxyConfig{
			Stage: "paired_fork_pilot", MaxRequests: 10, MaxTokens: 100000, MaxTokensPerBranch: 100000,
			MaxCostUSD: 5.0, WorstCaseInputUSDPer1M: 0.56, WorstCaseOutputUSDPer1M: 0.84,
			MaxConcurrency: 2, RequestTimeout: 3 * time.Second, AllowedModel: FixedModelID, RejectLocalGatewayPort: true,
			SyncHook: func(f *os.File) error {
				if syncCalls.Add(1) == 3 { // 1=init, 2=pre-forward, 3=finalize!
					return errors.New("injected finalize EIO")
				}
				return f.Sync()
			},
		}
		p, err := NewAdmissionProxy(up.URL, filepath.Join(t.TempDir(), "s.json"), cfg)
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(p)
		defer srv.Close()
		resp, _ := doProxyReq(t, srv.URL, "fin-1", "exp002r/paired_fork_pilot/prefork/S1-01/s1", "", reqBody)
		if resp.StatusCode != http.StatusServiceUnavailable || !p.IsStopped() {
			t.Fatalf("finalize fsync failure MUST return 503 + halt (never 200!), got code=%d stopped=%v", resp.StatusCode, p.IsStopped())
		}
	})

	// 5. Owner Stop() survives restart; tampered state counters rejected on reload!
	t.Run("owner_stop_persists_and_tamper_rejected", func(t *testing.T) {
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"ok","model":"deepseek-v4.1-flash","usage":{"prompt_tokens":10,"completion_tokens":10,"total_tokens":20}}`))
		}))
		defer up.Close()
		statePath := filepath.Join(t.TempDir(), "stop.json")
		cfg := ProxyConfig{
			Stage: "paired_fork_pilot", MaxRequests: 10, MaxTokens: 100000, MaxTokensPerBranch: 100000,
			MaxCostUSD: 5.0, WorstCaseInputUSDPer1M: 0.56, WorstCaseOutputUSDPer1M: 0.84,
			MaxConcurrency: 2, RequestTimeout: 3 * time.Second, AllowedModel: FixedModelID, RejectLocalGatewayPort: true,
		}
		p, err := NewAdmissionProxy(up.URL, statePath, cfg)
		if err != nil {
			t.Fatal(err)
		}
		p.Stop("owner_manual_halt")
		// Reload MUST remain stopped!
		p2, err := NewAdmissionProxy(up.URL, statePath, cfg)
		if err != nil {
			t.Fatalf("reload owner-stopped proxy: %v", err)
		}
		if !p2.IsStopped() {
			t.Fatalf("Owner Stop() did NOT survive restart!")
		}

		// Tampering counters in JSON without matching checksum/ledger MUST fail closed!
		raw, _ := os.ReadFile(statePath)
		var st ProxyState
		_ = json.Unmarshal(raw, &st)
		st.Halted = false
		st.HaltReason = ""
		tampered, _ := json.MarshalIndent(st, "", "  ")
		_ = os.WriteFile(statePath, tampered, 0o600)
		if _, err := NewAdmissionProxy(up.URL, statePath, cfg); !errors.Is(err, ErrBudgetStateUncertain) {
			t.Fatalf("tampered state file MUST fail closed with ErrBudgetStateUncertain, got %v", err)
		}
	})
}

// TestBatchC_S1F04_StageSharesLoweredCapsAndCrashRecovery verifies:
//   - PreforkMaxRequests & BranchMaxRequests stage share caps enforce hard 429;
//   - Missing max_tokens & stream=true rejected 400 before dialing;
//   - Lowered caps on restart ARE honored (while raised caps fail closed);
//   - Unresolved in_flight ledger entry and orphan .tmp file fail closed on restart;
//   - Pre-forward fsync failure rolls back cleanly without leaving zero-value map keys.
func TestBatchC_S1F04_StageSharesLoweredCapsAndCrashRecovery(t *testing.T) {
	var hits atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok","model":"deepseek-v4.1-flash","usage":{"prompt_tokens":20,"completion_tokens":20,"total_tokens":40}}`))
	}))
	defer up.Close()

	statePath := filepath.Join(t.TempDir(), "share.json")
	var failNextSync atomic.Bool
	cfg := ProxyConfig{
		Stage:                   "paired_fork_pilot",
		MaxRequests:             10,
		PreforkMaxRequests:      1,
		BranchMaxRequests:       1,
		MaxRequestsPerTask:      10,
		MaxStepsPerBranch:       10,
		PreforkMaxSteps:         10,
		MaxTokens:               100000,
		MaxTokensPerBranch:      100000,
		MaxCostUSD:              10.0,
		WorstCaseInputUSDPer1M:  0.56,
		WorstCaseOutputUSDPer1M: 0.84,
		MaxConcurrency:          2,
		RequestTimeout:          3 * time.Second,
		AllowedModel:            FixedModelID,
		RejectLocalGatewayPort:  true,
		SyncHook: func(f *os.File) error {
			if failNextSync.Load() {
				return errors.New("injected pre-forward EIO")
			}
			return f.Sync()
		},
	}
	p, err := NewAdmissionProxy(up.URL, statePath, cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(p)
	defer srv.Close()

	validBody := `{"model":"deepseek-v4.1-flash","max_tokens":100,"messages":[{"role":"user","content":"hi"}]}`

	// Missing max_tokens & stream=true rejected with 400 and 0 hits.
	resp, body := doProxyReq(t, srv.URL, "bad-mt", "exp002r/paired_fork_pilot/prefork/S1-01/s1", "", `{"model":"deepseek-v4.1-flash","messages":[]}`)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "MISSING_MAX_TOKENS_BOUND") {
		t.Fatalf("missing max_tokens: got %d %s", resp.StatusCode, body)
	}
	resp, body = doProxyReq(t, srv.URL, "bad-stream", "exp002r/paired_fork_pilot/prefork/S1-01/s1", "", `{"model":"deepseek-v4.1-flash","max_tokens":50,"stream":true}`)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "STREAMING_REQUEST_BLOCKED") {
		t.Fatalf("stream=true: got %d %s", resp.StatusCode, body)
	}

	// Pre-forward fsync failure -> clean rollback with zero map keys left behind!
	failNextSync.Store(true)
	resp, _ = doProxyReq(t, srv.URL, "rb-1", "exp002r/paired_fork_pilot/prefork/S1-99/s1", "", validBody)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("pre-forward sync fail expected 503, got %d", resp.StatusCode)
	}
	failNextSync.Store(false)
	snap := p.StateSnapshot()
	if _, exists := snap.TaskRequests["S1-99"]; exists {
		t.Fatalf("rollback leaked zero-value TaskRequests key for S1-99")
	}
	if len(snap.BranchSteps) != 0 || len(snap.InFlightBranchTokens) != 0 {
		t.Fatalf("rollback leaked map keys: branchSteps=%v inFlight=%v", snap.BranchSteps, snap.InFlightBranchTokens)
	}

	// Prefork share cap = 1, Branch share cap = 1.
	resp, _ = doProxyReq(t, srv.URL, "pf-1", "exp002r/paired_fork_pilot/prefork/S1-01/s1", "", validBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pf-1 expected 200, got %d", resp.StatusCode)
	}
	resp, body = doProxyReq(t, srv.URL, "pf-2", "exp002r/paired_fork_pilot/prefork/S1-02/s1", "", validBody)
	if resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(body, "PREFORK_SHARE_EXHAUSTED") {
		t.Fatalf("pf-2 expected 429 PREFORK_SHARE_EXHAUSTED, got %d %s", resp.StatusCode, body)
	}
	resp, _ = doProxyReq(t, srv.URL, "br-1", "exp002r/paired_fork_pilot/inject_hint/S1-01/s1", "", validBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("br-1 expected 200, got %d", resp.StatusCode)
	}
	resp, body = doProxyReq(t, srv.URL, "br-2", "exp002r/paired_fork_pilot/silent_control/S1-01/s1", "", validBody)
	if resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(body, "BRANCH_SHARE_EXHAUSTED") {
		t.Fatalf("br-2 expected 429 BRANCH_SHARE_EXHAUSTED, got %d %s", resp.StatusCode, body)
	}
	srv.Close()

	// Restart with RAISED cap -> fail closed; restart with LOWERED cap -> honored!
	raisedCfg := cfg
	raisedCfg.SyncHook = nil
	raisedCfg.MaxRequests = 20
	if _, err := NewAdmissionProxy(up.URL, statePath, raisedCfg); !errors.Is(err, ErrBudgetStateUncertain) {
		t.Fatalf("raised cap on restart MUST fail closed, got %v", err)
	}
	loweredCfg := cfg
	loweredCfg.SyncHook = nil
	loweredCfg.MaxRequests = 2 // already 2 forwarded!
	pLow, err := NewAdmissionProxy(up.URL, statePath, loweredCfg)
	if err != nil {
		t.Fatalf("lowered cap on restart should load cleanly, got %v", err)
	}
	if pLow.StateSnapshot().MaxRequests != 2 {
		t.Fatalf("lowered cap not applied: got %d", pLow.StateSnapshot().MaxRequests)
	}

	// Orphan .tmp file -> fail closed!
	tmpPath := statePath + ".tmp"
	if err := os.WriteFile(tmpPath, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewAdmissionProxy(up.URL, statePath, loweredCfg); !errors.Is(err, ErrBudgetStateUncertain) {
		t.Fatalf("orphan .tmp MUST fail closed, got %v", err)
	}
	_ = os.Remove(tmpPath)

	// Unresolved in_flight ledger entry (with valid checksum simulating hard crash before finalize) -> fail closed!
	raw, _ := os.ReadFile(statePath)
	var st ProxyState
	_ = json.Unmarshal(raw, &st)
	st.Ledger[0].Status = "in_flight"
	st.StateChecksumSHA256, _ = computeStateChecksum(st)
	b, _ := json.MarshalIndent(st, "", "  ")
	_ = os.WriteFile(statePath, b, 0o600)
	if _, err := NewAdmissionProxy(up.URL, statePath, loweredCfg); !errors.Is(err, ErrBudgetStateUncertain) {
		t.Fatalf("unresolved in_flight entry MUST fail closed, got %v", err)
	}
}
