package exp002r

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

func doProxyReq(t *testing.T, srvURL, reqID, expTag, recAttempt, body string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, srvURL+"/v1/chat/completions", strings.NewReader(body))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if reqID != "" {
		req.Header.Set("X-Request-ID", reqID)
	}
	if expTag != "" {
		req.Header.Set("X-Exp-Tag", expTag)
	}
	if recAttempt != "" {
		req.Header.Set("X-Recovery-Attempt", recAttempt)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("http Do: %v", err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(b)
}

// TestBudgetGates_All14OwnerSection8Invariants verifies all 14 Owner §8 budget & safety gates
// using independent upstream hit counters and deterministic failure injection.
func TestBudgetGates_All14OwnerSection8Invariants(t *testing.T) {
	// Verify reconciled Stage 1 (1,300) and Stage 2 (7,500) budget equations.
	if err := DefaultStage1BudgetSpec().Validate(); err != nil {
		t.Fatalf("Stage 1 budget invalid: %v", err)
	}
	if err := DefaultStage2BudgetSpec().Validate(); err != nil {
		t.Fatalf("Stage 2 budget invalid: %v", err)
	}
	badPaid := DefaultStage1BudgetSpec()
	badPaid.AllowPaidNetwork = true
	if !errors.Is(badPaid.Validate(), ErrPaidNetworkDisabled) {
		t.Fatalf("AllowPaidNetwork=true MUST fail closed with ErrPaidNetworkDisabled")
	}

	// Gate 12: Network target restrictions (non-loopback, :18080, :018080).
	for _, blockedURL := range []string{
		"https://api.deepseek.com/v1",
		"http://127.0.0.1:18080/v1",
		"http://localhost:018080/v1",
		"http://10.0.0.1:8080/v1",
	} {
		if _, err := NewLoopbackMockAdmissionProxy(blockedURL, filepath.Join(t.TempDir(), "s.json"), ProxyConfig{
			Stage: "paired_fork_pilot", MaxRequests: 10, MaxConcurrency: 2, RejectLocalGatewayPort: true,
		}); err == nil {
			t.Fatalf("Gate 12: expected blocked upstream URL %q to be rejected", blockedURL)
		}
	}

	// Gates 1, 2, 3, 4, 5, 6, 7, 8, 10, 11, 14 on a real loopback server.
	var upHits atomic.Int64
	var delayMs atomic.Int64
	var tokPerReq atomic.Int64
	tokPerReq.Store(100)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if d := delayMs.Load(); d > 0 {
			time.Sleep(time.Duration(d) * time.Millisecond)
		}
		upHits.Add(1)
		pt := tokPerReq.Load()
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"id":"ok","model":"deepseek-v4.1-flash","usage":{"prompt_tokens":%d,"completion_tokens":20,"total_tokens":%d,"prompt_tokens_details":{"cached_tokens":40}}}`, pt, pt+20)
	}))
	defer up.Close()

	stateDir := t.TempDir()
	statePath := filepath.Join(stateDir, "proxy_state.json")
	var failFsync atomic.Bool
	cfg := ProxyConfig{
		Stage:                   "paired_fork_pilot",
		MaxRequests:             9, // six ordinary admissions + three inaccessible recovery slots
		MaxRequestsPerTask:      4,
		RecoveryReserveRequests: 3,
		MaxStepsPerBranch:       2,
		PreforkMaxSteps:         2,
		MaxRecoveryRetries:      2,
		MaxTokens:               10000,
		MaxTokensPerBranch:      5000,
		MaxCostUSD:              10.0,
		WorstCaseInputUSDPer1M:  0.56,
		WorstCaseOutputUSDPer1M: 0.84,
		MaxConcurrency:          2,
		RequestTimeout:          200 * time.Millisecond,
		AllowedModel:            FixedModelID,
		RejectLocalGatewayPort:  true,
		SyncHook: func(f *os.File) error {
			if failFsync.Load() {
				return errors.New("injected EIO on fsync")
			}
			return f.Sync()
		},
	}
	proxy, err := NewLoopbackMockAdmissionProxy(up.URL, statePath, cfg)
	if err != nil {
		t.Fatalf("NewAdmissionProxy: %v", err)
	}
	srv := httptest.NewServer(proxy)
	defer srv.Close()

	validBody := fmt.Sprintf(`{"model":%q,"max_tokens":100,"messages":[{"role":"user","content":"inspect the offline fixture"}]}`, FixedModelID)

	// Gate 11: Model lock (wrong model 403, duplicate/case-folded key 400, 0 upstream hits).
	resp, _ := doProxyReq(t, srv.URL, "m-bad-1", "exp002r/paired_fork_pilot/prefork/S1-01/s1", "", `{"model":"gpt-4o"}`)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("Gate 11 wrong model: expected 403, got %d", resp.StatusCode)
	}
	resp, _ = doProxyReq(t, srv.URL, "m-bad-2", "exp002r/paired_fork_pilot/prefork/S1-01/s1", "", `{"model":"deepseek-v4.1-flash","MODEL":"evil"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("Gate 11 case-folded duplicate key: expected 400, got %d", resp.StatusCode)
	}
	if upHits.Load() != 0 {
		t.Fatalf("Gate 11 leaked upstream hits: %d", upHits.Load())
	}

	// A failed durable admission must never be turned into a retry on this run.
	failFsync.Store(true)
	resp, body := doProxyReq(t, srv.URL, "fsync-req-1", "exp002r/paired_fork_pilot/prefork/S1-01/s1", "", validBody)
	if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(body, "PERSISTENCE_FAILED_CLOSED") {
		t.Fatalf("Gate 8 fsync fail: expected 503 PERSISTENCE_FAILED_CLOSED, got %d %s", resp.StatusCode, body)
	}
	if upHits.Load() != 0 {
		t.Fatalf("Gate 8 fsync fail leaked upstream hit: %d", upHits.Load())
	}
	failFsync.Store(false)
	resp, _ = doProxyReq(t, srv.URL, "fsync-req-1", "exp002r/paired_fork_pilot/prefork/S1-01/s1", "", validBody)
	if resp.StatusCode != http.StatusServiceUnavailable || upHits.Load() != 0 {
		t.Fatal("failed persistence was not fail-closed")
	}
	if reopened, err := NewLoopbackMockAdmissionProxy(up.URL, statePath, cfg); err == nil && !reopened.IsStopped() {
		t.Fatal("failed persistence resumed")
	}
	srv.Close()
	statePath = filepath.Join(t.TempDir(), "clean.json")
	proxy, err = NewLoopbackMockAdmissionProxy(up.URL, statePath, cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv = httptest.NewServer(proxy)
	defer srv.Close()
	resp, _ = doProxyReq(t, srv.URL, "fsync-req-1", "exp002r/paired_fork_pilot/prefork/S1-01/s1", "", validBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("clean admission returned %d", resp.StatusCode)
	}

	// Gate 6: Duplicate Request ID -> 409, 0 extra upstream hits.
	resp, _ = doProxyReq(t, srv.URL, "fsync-req-1", "exp002r/paired_fork_pilot/prefork/S1-01/s2", "", validBody)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("Gate 6 duplicate ID: expected 409, got %d", resp.StatusCode)
	}

	// Gate 3: Out-of-range nominal step -> 400; branch step cap -> 429.
	resp, _ = doProxyReq(t, srv.URL, "step-oor", "exp002r/paired_fork_pilot/prefork/S1-01/s9", "", validBody)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("Gate 3 nominal step OOR: expected 400, got %d", resp.StatusCode)
	}
	resp, _ = doProxyReq(t, srv.URL, "s1-prefork-2", "exp002r/paired_fork_pilot/prefork/S1-01/s2", "", validBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("prefork s2 expected 200, got %d", resp.StatusCode)
	}
	// 3rd prefork step on same branch (even with nominal s2) hits BRANCH_STEP_CAP_REACHED.
	resp, _ = doProxyReq(t, srv.URL, "s1-prefork-3", "exp002r/paired_fork_pilot/prefork/S1-01/s2", "", validBody)
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("Gate 3 branch step cap expected 429, got %d", resp.StatusCode)
	}

	// Stage 1 recovery has no admissible identity; it is disabled on both sides of restart.
	resp, _ = doProxyReq(t, srv.URL, "rec-1", "exp002r/paired_fork_pilot/recovery/S1-01/s1", "1", validBody)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("unbound recovery: got %d", resp.StatusCode)
	}
	// Gate 5: Restart proxy from persisted state; verify cap raise is rejected!
	raisedCfg := cfg
	raisedCfg.MaxRequests = 99
	if _, err := NewLoopbackMockAdmissionProxy(up.URL, statePath, raisedCfg); !errors.Is(err, ErrBudgetStateUncertain) {
		t.Fatalf("Gate 5: raising MaxRequests across restart MUST fail closed, got %v", err)
	}
	raisedTok := cfg
	raisedTok.MaxTokens = 999999
	if _, err := NewLoopbackMockAdmissionProxy(up.URL, statePath, raisedTok); !errors.Is(err, ErrBudgetStateUncertain) {
		t.Fatalf("Gate 5: raising MaxTokens across restart MUST fail closed, got %v", err)
	}
	srv.Close()
	proxy2, err := NewLoopbackMockAdmissionProxy(up.URL, statePath, cfg)
	if err != nil {
		t.Fatalf("Gate 5 valid restart failed: %v", err)
	}
	srv2 := httptest.NewServer(proxy2)
	defer srv2.Close()

	resp, _ = doProxyReq(t, srv2.URL, "rec-2", "exp002r/paired_fork_pilot/recovery/S1-01/s2", "1", validBody)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("recovery enabled by restart: %d", resp.StatusCode)
	}
	for _, arm := range []string{ArmSilentControl, ArmInjectHint} {
		resp, _ = doProxyReq(t, srv2.URL, "normal-"+arm, "exp002r/paired_fork_pilot/"+arm+"/S1-01/s1", "", validBody)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("ordinary %s: %d", arm, resp.StatusCode)
		}
	}
	resp, _ = doProxyReq(t, srv2.URL, "task-over", "exp002r/paired_fork_pilot/placebo_hint/S1-01/s1", "", validBody)
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("task request cap: %d", resp.StatusCode)
	}

	// Gate 7: Verify durable metering separates Tokens from Requests and does NOT double-count cached tokens!
	snap := proxy2.StateSnapshot()
	if snap.TotalForwarded != 4 || snap.TotalTokens != 480 || snap.TotalCachedTokens != 160 || snap.ActualCostStatus != ActualCostUnknown {
		t.Fatalf("Gate 7 metering mismatch: forwarded=%d totalTok=%d cached=%d cost=%s",
			snap.TotalForwarded, snap.TotalTokens, snap.TotalCachedTokens, snap.ActualCostStatus)
	}

	// Gate 2: Concurrency burst test (4 parallel requests -> MaxObservedInFlight <= 2).
	delayMs.Store(50)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			doProxyReq(t, srv2.URL, fmt.Sprintf("conc-%d", idx),
				fmt.Sprintf("exp002r/paired_fork_pilot/silent_control/S1-0%d/s1", idx+3), "", validBody)
		}(i)
	}
	wg.Wait()
	delayMs.Store(0)
	if proxy2.MaxObservedInFlight() > 2 {
		t.Fatalf("Gate 2 concurrency exceeded 2: %d", proxy2.MaxObservedInFlight())
	}

	// Gate 10: N+1 request after hitting MaxRequests (or Normal cap) -> 429!
	hitsBeforeCap := upHits.Load()
	resp, _ = doProxyReq(t, srv2.URL, "over-cap-req", "exp002r/paired_fork_pilot/inject_hint/S1-09/s1", "", validBody)
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("Gate 10 N+1 request expected 429, got %d", resp.StatusCode)
	}
	if upHits.Load() != hitsBeforeCap {
		t.Fatalf("Gate 10 N+1 leaked upstream hit")
	}

	// Gate 14: Mid-run stop signal immediately rejects subsequent requests with 503 RUN_STOPPED.
	proxy2.Stop("owner_requested_halt")
	resp, body = doProxyReq(t, srv2.URL, "post-stop-req", "exp002r/paired_fork_pilot/recovery/S1-09/s1", "1", validBody)
	if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(body, "RUN_STOPPED") {
		t.Fatalf("Gate 14 mid-run stop expected 503 RUN_STOPPED, got %d %s", resp.StatusCode, body)
	}

	// Gate 13: Timeout on dedicated proxy -> 504 + persistent halt!
	toState := filepath.Join(t.TempDir(), "timeout_state.json")
	pTimeout, err := NewLoopbackMockAdmissionProxy(up.URL, toState, cfg)
	if err != nil {
		t.Fatal(err)
	}
	srvTimeout := httptest.NewServer(pTimeout)
	defer srvTimeout.Close()
	delayMs.Store(350)
	resp, _ = doProxyReq(t, srvTimeout.URL, "timeout-req", "exp002r/paired_fork_pilot/inject_hint/S1-02/s1", "", validBody)
	if resp.StatusCode != http.StatusGatewayTimeout || !pTimeout.IsStopped() {
		t.Fatalf("Gate 13 timeout: expected 504 + persistent halt, got %d stopped=%v", resp.StatusCode, pTimeout.IsStopped())
	}
	delayMs.Store(0)

	// Gate 7b: Token hard budget exhaustion (independent of Request cap!).
	tokState := filepath.Join(t.TempDir(), "tok_state.json")
	tokPerReq.Store(500) // 500 prompt + 20 completion = 520 tokens/req
	pTok, err := NewLoopbackMockAdmissionProxy(up.URL, tokState, ProxyConfig{
		Stage: "paired_fork_pilot", MaxRequests: 100, MaxTokens: 690, MaxTokensPerBranch: 1000,
		MaxCostUSD: 10.0, WorstCaseInputUSDPer1M: 0.56, WorstCaseOutputUSDPer1M: 0.84,
		MaxConcurrency: 2, AllowedModel: FixedModelID, RejectLocalGatewayPort: true,
	})
	if err != nil {
		t.Fatalf("NewAdmissionProxy(tok): %v", err)
	}
	srvTok := httptest.NewServer(pTok)
	defer srvTok.Close()
	tokBody := fmt.Sprintf(`{"model":%q,"max_tokens":100,"messages":[{"role":"user","content":%q}]}`, FixedModelID, strings.Repeat("a", 420))
	resp, _ = doProxyReq(t, srvTok.URL, "tok-1", "exp002r/paired_fork_pilot/inject_hint/S1-01/s1", "", tokBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tok-1 expected 200, got %d", resp.StatusCode)
	}
	resp, body = doProxyReq(t, srvTok.URL, "tok-2", "exp002r/paired_fork_pilot/inject_hint/S1-01/s2", "", tokBody)
	if resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(body, "TOKEN_BUDGET_EXHAUSTED") {
		t.Fatalf("Gate 7b token exhaustion expected 429 TOKEN_BUDGET_EXHAUSTED, got %d %s", resp.StatusCode, body)
	}

	// Gate 9: Abnormal proxy exit / uncertain state recovery (corrupt JSON, orphaned .tmp, unresolved in_flight).
	corruptPath := filepath.Join(t.TempDir(), "corrupt.json")
	_ = os.WriteFile(corruptPath, []byte("{truncated"), 0o600)
	if _, err := NewLoopbackMockAdmissionProxy(up.URL, corruptPath, cfg); !errors.Is(err, ErrBudgetStateUncertain) {
		t.Fatalf("Gate 9a corrupt JSON must fail closed, got %v", err)
	}
	tmpOrphanPath := filepath.Join(t.TempDir(), "orphan.json")
	_ = os.WriteFile(tmpOrphanPath+".tmp", []byte("{}"), 0o600)
	if _, err := NewLoopbackMockAdmissionProxy(up.URL, tmpOrphanPath, cfg); !errors.Is(err, ErrBudgetStateUncertain) {
		t.Fatalf("Gate 9b orphaned .tmp must fail closed, got %v", err)
	}
	inFlightPath := filepath.Join(t.TempDir(), "inflight.json")
	stCrash := ProxyState{
		Stage:       "paired_fork_pilot",
		MaxRequests: 8,
		MaxTokens:   1000,
		Ledger:      []LedgerEntry{{Seq: 1, RequestID: "crashed-1", Status: "in_flight"}},
	}
	rawCrash, _ := json.Marshal(stCrash)
	_ = os.WriteFile(inFlightPath, rawCrash, 0o600)
	if _, err := NewLoopbackMockAdmissionProxy(up.URL, inFlightPath, cfg); !errors.Is(err, ErrBudgetStateUncertain) {
		t.Fatalf("Gate 9c unresolved in_flight crash must fail closed, got %v", err)
	}
}

// TestForkSnapshot_ZeroHiddenReasoningSandboxAndLiveFence verifies ADM-06 snapshot & tool isolation boundaries.
func TestForkSnapshot_ZeroHiddenReasoningSandboxAndLiveFence(t *testing.T) {
	corpusRoot := locateStage1CorpusRoot(t)
	_, specs, err := LoadStage1Corpus(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(t.TempDir(), "ws")
	if _, err := MaterializeTaskWorkspace(corpusRoot, specs[0], ws); err != nil {
		t.Fatal(err)
	}
	// Hidden reasoning message MUST be rejected by CaptureForkSnapshot!
	_, err = CaptureForkSnapshot(
		specs[0].TaskID, ws, filepath.Join(t.TempDir(), "gitbak"),
		[]ObservableMessage{{Seq: 1, Role: "reasoning", Content: "secret chain of thought"}},
		TaskRuntimeState{TaskID: specs[0].TaskID},
		ToolConfig{EnabledTools: StandardToolNames()},
		ModelConfig{Model: FixedModelID},
		DefaultSystemPrompt, specs[0].AccessiblePrecedents,
		BranchBudgetAllocation{MaxStepsPerBranch: 15, MaxTokensPerBranch: 120000, TimeoutSeconds: 900},
		map[string]string{"TZ": "UTC"}, 42, []string{ArmSilentControl, ArmInjectHint, ArmPlaceboHint}, "test", nil,
	)
	if err == nil {
		t.Fatalf("CaptureForkSnapshot MUST reject hidden reasoning role")
	}

	// Sandbox blocks path escape, forbidden verifier access, and live-fenced precedent reads.
	rt := NewIsolatedToolRuntime(ArmInjectHint, ws, t.TempDir(), specs[0].ForbiddenPaths, map[string]string{"TZ": "UTC"}, specs[0].AccessiblePrecedents)
	escRes := rt.Execute(context.Background(), ToolCall{ID: "c1", Name: "read_file", Args: json.RawMessage(`{"path":"../secret.txt"}`)})
	if escRes.OK || !escRes.BlockedBySandbox {
		t.Fatalf("sandbox failed to block ../ path escape: %+v", escRes)
	}
	bashEsc := rt.Execute(context.Background(), ToolCall{ID: "c2", Name: "bash", Args: json.RawMessage(`{"command":"cat ../../verifiers/verify_S1_01.py"}`)})
	if bashEsc.OK || !bashEsc.BlockedBySandbox {
		t.Fatalf("sandbox failed to block verifier access in bash: %+v", bashEsc)
	}
	// Live privacy fence blocks read_precedent fail-closed!
	prec := specs[0].AccessiblePrecedents[0]
	rt.LiveFenced[prec.SessionID] = true
	fencedArgs, _ := json.Marshal(map[string]string{"locator_ref": prec.LocatorRef})
	precRes := rt.Execute(context.Background(), ToolCall{ID: "c3", Name: "read_precedent", Args: fencedArgs})
	if precRes.OK || !strings.Contains(precRes.Output, "WITHHELD") {
		t.Fatalf("live fence failed to withhold fenced precedent: %+v", precRes)
	}
}

// TestStage1MockE2E_All20TasksPairedForkDrill runs the FULL ADM-06 paired-fork executor over all
// 20 Stage 1 tasks through AdmissionProxy + local MockProvider + real local tools + external Verifiers!
func TestStage1MockE2E_All20TasksPairedForkDrill(t *testing.T) {
	corpusRoot := locateStage1CorpusRoot(t)
	mockProv, err := NewMockProvider(corpusRoot)
	if err != nil {
		t.Fatalf("NewMockProvider: %v", err)
	}

	budget := DefaultStage1BudgetSpec()
	statePath := filepath.Join(t.TempDir(), "proxy_state.json")
	proxy, err := NewInProcessMockAdmissionProxy(mockProv, statePath, ProxyConfig{
		Stage:                   budget.Stage,
		MaxRequests:             budget.MaxRequests,
		MaxRequestsPerTask:      budget.MaxRequestsPerTask,
		RecoveryReserveRequests: budget.RecoveryReserveRequests,
		MaxStepsPerBranch:       budget.MaxStepsPerBranch,
		PreforkMaxSteps:         budget.PreforkMaxSteps,
		MaxRecoveryRetries:      budget.MaxRecoveryRetries,
		MaxTokens:               budget.MaxTokens,
		MaxTokensPerBranch:      budget.MaxTokensPerBranch,
		MaxConcurrency:          budget.MaxConcurrency,
		RequestTimeout:          time.Duration(budget.RequestTimeoutSeconds) * time.Second,
		AllowedModel:            FixedModelID,
		RejectLocalGatewayPort:  true,
	})
	if err != nil {
		t.Fatalf("NewAdmissionProxy: %v", err)
	}
	proxySrv := httptest.NewServer(proxy)
	defer proxySrv.Close()

	report, err := RunStage1PairedFork(context.Background(), ExecutorConfig{
		CorpusRoot:     corpusRoot,
		ProxyBaseURL:   proxySrv.URL,
		Proxy:          proxy,
		WorkRootDir:    filepath.Join(t.TempDir(), "work"),
		Budget:         budget,
		RandomSeed:     20261203,
		FixedTimestamp: "2026-12-03T00:00:00Z",
	})
	if err != nil {
		t.Fatalf("RunStage1PairedFork: %v", err)
	}

	if report.TotalTasksAttempted != 20 || report.TotalEligibleForks != 17 || report.TotalUnmatchedNoPrecedentTasks != 3 {
		t.Fatalf("expected 20 attempted / 17 eligible forks / 3 unmatched abstentions, got attempted=%d eligible=%d unmatched=%d",
			report.TotalTasksAttempted, report.TotalEligibleForks, report.TotalUnmatchedNoPrecedentTasks)
	}
	if !report.AllCrossArmIsolated || !report.AllPlaceboEqualBytes || report.HiddenReasoningResponses != 0 {
		t.Fatalf("isolation/channel invariant failed: isolated=%v placeboEq=%v hiddenReasoningResponses=%d",
			report.AllCrossArmIsolated, report.AllPlaceboEqualBytes, report.HiddenReasoningResponses)
	}
	if report.AllowPaidNetwork || report.EXP002RStatus != "NOT_READY" {
		t.Fatalf("status boundary violated: paid=%v status=%s", report.AllowPaidNetwork, report.EXP002RStatus)
	}
	if int64(report.ProxyTotalRequests) != mockProv.Hits() {
		t.Fatalf("proxy accounting mismatch: proxy=%d mockHits=%d", report.ProxyTotalRequests, mockProv.Hits())
	}
	if report.ProxyTotalRequests > budget.MaxRequests || report.ProxyTotalTokens > budget.MaxTokens {
		t.Fatalf("budget exceeded: req=%d/%d tok=%d/%d", report.ProxyTotalRequests, budget.MaxRequests, report.ProxyTotalTokens, budget.MaxTokens)
	}
	if report.PrimaryContrast.TotalPairs != 17 || report.PrimaryContrast.DroppedFailedSamples != 0 || report.PrimaryContrast.StatisticalClaimAllowed {
		t.Fatalf("unexpected primary contrast ITT bounds: %+v", report.PrimaryContrast)
	}
	// Verify no_relevant_precedent tasks S1-15..S1-17 abstained cleanly (0 arms, 0 branch requests, not in paired N)!
	for _, tr := range report.Tasks {
		if tr.Archetype == ArchetypeNoRelevant {
			if tr.EligibleForPairedAnalysis || tr.ForkTriggered || len(tr.Arms) != 0 || tr.InjectHintBytes != 0 || tr.PlaceboHintBytes != 0 {
				t.Errorf("S1-F01: no_relevant_precedent task %s must abstain with 0 arms: eligible=%v arms=%d hints=%d/%d",
					tr.TaskID, tr.EligibleForPairedAnalysis, len(tr.Arms), tr.InjectHintBytes, tr.PlaceboHintBytes)
			}
		} else {
			if !tr.EligibleForPairedAnalysis || len(tr.Arms) != 3 {
				t.Errorf("matched task %s expected 3 eligible arms, got eligible=%v arms=%d", tr.TaskID, tr.EligibleForPairedAnalysis, len(tr.Arms))
			}
			if tr.InjectHintBytes == 0 || tr.InjectHintBytes != tr.PlaceboHintBytes {
				t.Errorf("matched task %s expected equal-byte hint > 0, got inject=%d placebo=%d", tr.TaskID, tr.InjectHintBytes, tr.PlaceboHintBytes)
			}
			if !tr.Arms[ArmInjectHint].HintLocatorResolved {
				t.Errorf("matched task %s inject_hint did not exercise read_precedent locator resolution", tr.TaskID)
			}
			if tr.Arms[ArmSilentControl].ActiveRecallCalls == 0 {
				t.Errorf("task %s silent_control did not exercise active Recall tool", tr.TaskID)
			}
		}
	}
}
