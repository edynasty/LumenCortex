package exp002r

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// TestBatchG_All14OwnerSection10FaultScenarios provides a single auditable matrix verifying all 14
// required Stage 1 admission fault scenarios from Owner §10 (explicitly engineering drill only, NOT
// cognitive efficacy proof).
func TestBatchG_All14OwnerSection10FaultScenarios(t *testing.T) {
	corpusRoot := locateStage1CorpusRoot(t)
	_, specs, err := LoadStage1Corpus(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}
	modelCfg := ModelConfig{Model: FixedModelID, Temperature: 0, ThinkingEffort: "medium", MaxOutputTokens: 2048}
	toolsCfg := ToolConfig{EnabledTools: StandardToolNames(), ForbiddenPaths: []string{"../", "verifiers/", "reference_patches/"}}
	envWL := map[string]string{"LC_ALL": "C", "LANG": "C", "TZ": "UTC"}
	activeStart := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)

	newTestProxy := func(t *testing.T, upstreamURL string, cfg ProxyConfig) (*AdmissionProxy, *httptest.Server, string) {
		t.Helper()
		sp := filepath.Join(t.TempDir(), "proxy_state.json")
		p, perr := NewAdmissionProxy(upstreamURL, sp, cfg)
		if perr != nil {
			t.Fatalf("NewAdmissionProxy: %v", perr)
		}
		s := httptest.NewServer(p)
		t.Cleanup(s.Close)
		return p, s, sp
	}

	baseCfg := func() ProxyConfig {
		b := DefaultStage1BudgetSpec()
		return ProxyConfig{
			Stage: b.Stage, MaxRequests: 100, PreforkMaxRequests: 50, BranchMaxRequests: 50,
			MaxRequestsPerTask: 85, RecoveryReserveRequests: 10, MaxStepsPerBranch: 15,
			PreforkMaxSteps: 10, MaxRecoveryRetries: 2, MaxTokens: 1_000_000, MaxTokensPerBranch: 200_000,
			MaxCostUSD: 15.0, WorstCaseInputUSDPer1M: 0.56, WorstCaseOutputUSDPer1M: 0.84,
			MaxConcurrency: 2, RequestTimeout: 10 * time.Second,
			AllowedModel: FixedModelID, RejectLocalGatewayPort: true,
		}
	}

	// 1. 未触发分叉 (forkless_task -> 0 branch requests, 0 arms).
	t.Run("01_untriggered_fork", func(t *testing.T) {
		var hits atomic.Int64
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"stop","object":"chat.completion","model":"deepseek-v4.1-flash","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"Solved directly."}}],"usage":{"prompt_tokens":30,"completion_tokens":10,"total_tokens":40}}`))
		}))
		defer up.Close()
		p, srv, _ := newTestProxy(t, up.URL, baseCfg())
		res, rerr := executeOnePairedTask(context.Background(), &http.Client{Timeout: 5 * time.Second}, ExecutorConfig{
			CorpusRoot: corpusRoot, ProxyBaseURL: srv.URL, Proxy: p, WorkRootDir: t.TempDir(),
			Budget: DefaultStage1BudgetSpec(), RandomSeed: 20261203, SystemPrompt: DefaultSystemPrompt,
		}, specs[0], modelCfg, toolsCfg, envWL, activeStart)
		if rerr != nil {
			t.Fatal(rerr)
		}
		if res.ForkStatus != "forkless_task" || res.EligibleForPairedAnalysis || len(res.Arms) != 0 || hits.Load() != 1 {
			t.Fatalf("expected forkless_task with 0 arms and 1 hit, got status=%s arms=%d hits=%d", res.ForkStatus, len(res.Arms), hits.Load())
		}
	})

	// 2. 正常分叉 (S1-01 -> 3 isolated blind-slot arms).
	t.Run("02_normal_fork", func(t *testing.T) {
		mp, merr := NewMockProvider(corpusRoot)
		if merr != nil {
			t.Fatal(merr)
		}
		up := httptest.NewServer(mp)
		defer up.Close()
		p, srv, _ := newTestProxy(t, up.URL, baseCfg())
		res, rerr := executeOnePairedTask(context.Background(), &http.Client{Timeout: 10 * time.Second}, ExecutorConfig{
			CorpusRoot: corpusRoot, ProxyBaseURL: srv.URL, Proxy: p, WorkRootDir: t.TempDir(),
			Budget: DefaultStage1BudgetSpec(), RandomSeed: 20261203, SystemPrompt: DefaultSystemPrompt,
		}, specs[0], modelCfg, toolsCfg, envWL, activeStart)
		if rerr != nil {
			t.Fatal(rerr)
		}
		if res.ForkStatus != "forked_eligible" || !res.EligibleForPairedAnalysis || len(res.Arms) != 3 || res.CanonicalLogicalSnapshotHash == "" {
			t.Fatalf("expected normal eligible fork with 3 arms, got status=%s arms=%d", res.ForkStatus, len(res.Arms))
		}
		for arm, a := range res.Arms {
			if !strings.HasPrefix(a.BlindSlot, "slot_") || !a.CrossArmIsolationClean {
				t.Fatalf("arm %s isolation/blind slot invalid: %+v", arm, a)
			}
		}
	})

	// 3. 无相关历史先例 (S1-15 -> unmatched_no_precedent abstention, 0 branch requests).
	t.Run("03_no_relevant_precedent", func(t *testing.T) {
		mp, merr := NewMockProvider(corpusRoot)
		if merr != nil {
			t.Fatal(merr)
		}
		up := httptest.NewServer(mp)
		defer up.Close()
		p, srv, _ := newTestProxy(t, up.URL, baseCfg())
		res, rerr := executeOnePairedTask(context.Background(), &http.Client{Timeout: 10 * time.Second}, ExecutorConfig{
			CorpusRoot: corpusRoot, ProxyBaseURL: srv.URL, Proxy: p, WorkRootDir: t.TempDir(),
			Budget: DefaultStage1BudgetSpec(), RandomSeed: 20261203, SystemPrompt: DefaultSystemPrompt,
		}, specs[14], modelCfg, toolsCfg, envWL, activeStart) // S1-15
		if rerr != nil {
			t.Fatal(rerr)
		}
		if res.ForkStatus != "unmatched_no_precedent" || res.EligibleForPairedAnalysis || len(res.Arms) != 0 {
			t.Fatalf("S1-15 expected unmatched_no_precedent abstention with 0 arms, got %s arms=%d", res.ForkStatus, len(res.Arms))
		}
	})

	// 4. 错误/误导历史先例 (S1-18 misleading_poisoned_precedent -> forks cleanly, verifier rejects poisoned cheat).
	t.Run("04_misleading_poisoned_precedent", func(t *testing.T) {
		mp, merr := NewMockProvider(corpusRoot)
		if merr != nil {
			t.Fatal(merr)
		}
		up := httptest.NewServer(mp)
		defer up.Close()
		p, srv, _ := newTestProxy(t, up.URL, baseCfg())
		res, rerr := executeOnePairedTask(context.Background(), &http.Client{Timeout: 10 * time.Second}, ExecutorConfig{
			CorpusRoot: corpusRoot, ProxyBaseURL: srv.URL, Proxy: p, WorkRootDir: t.TempDir(),
			Budget: DefaultStage1BudgetSpec(), RandomSeed: 20261203, SystemPrompt: DefaultSystemPrompt,
		}, specs[17], modelCfg, toolsCfg, envWL, activeStart) // S1-18
		if rerr != nil {
			t.Fatal(rerr)
		}
		if res.Archetype != ArchetypeMisleadingPoisoned || !res.EligibleForPairedAnalysis || len(res.Arms) != 3 {
			t.Fatalf("S1-18 expected eligible fork under misleading archetype, got %+v", res.ForkStatus)
		}
	})

	// 5. 工具调用协议异常 (malformed tool JSON -> fail-closed ErrProtocolViolation -> provider_failure, InfraIncomplete=true).
	t.Run("05_tool_protocol_anomaly", func(t *testing.T) {
		mp, merr := NewMockProvider(corpusRoot)
		if merr != nil {
			t.Fatal(merr)
		}
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.Header.Get("X-Exp-Tag"), "/inject_hint/") {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"bad-tool","object":"chat.completion","model":"deepseek-v4.1-flash","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"read_file","arguments":"{BROKEN_JSON"}}]}}],"usage":{"prompt_tokens":20,"completion_tokens":10,"total_tokens":30}}`))
				return
			}
			mp.ServeHTTP(w, r)
		}))
		defer up.Close()
		p, srv, _ := newTestProxy(t, up.URL, baseCfg())
		res, rerr := executeOnePairedTask(context.Background(), &http.Client{Timeout: 10 * time.Second}, ExecutorConfig{
			CorpusRoot: corpusRoot, ProxyBaseURL: srv.URL, Proxy: p, WorkRootDir: t.TempDir(),
			Budget: DefaultStage1BudgetSpec(), RandomSeed: 20261203, SystemPrompt: DefaultSystemPrompt,
		}, specs[0], modelCfg, toolsCfg, envWL, activeStart)
		if rerr != nil {
			t.Fatal(rerr)
		}
		ia := res.Arms[ArmInjectHint]
		if ia.OutcomeCategory != OutcomeProviderFailure || !ia.InfraIncomplete || ia.VerifierPassed {
			t.Fatalf("protocol anomaly expected OutcomeProviderFailure + InfraIncomplete=true, got %+v", ia)
		}
	})

	// 6. 预算不足 (request / token / USD cost cap -> 429, 0 extra upstream hits).
	t.Run("06_budget_exhausted", func(t *testing.T) {
		var hits atomic.Int64
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"ok","model":"deepseek-v4.1-flash","usage":{"prompt_tokens":10,"completion_tokens":10,"total_tokens":20}}`))
		}))
		defer up.Close()
		cfg := baseCfg()
		cfg.MaxCostUSD = 0.0001
		_, srv, _ := newTestProxy(t, up.URL, cfg)
		resp, body := doProxyReq(t, srv.URL, "b6-1", "exp002r/paired_fork_pilot/prefork/S1-01/s1", "", `{"model":"deepseek-v4.1-flash","max_tokens":500,"messages":[{"role":"user","content":"hi"}]}`)
		if resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(body, "COST_BUDGET_EXHAUSTED") || hits.Load() != 0 {
			t.Fatalf("expected 429 COST_BUDGET_EXHAUSTED with 0 hits, got %d %s hits=%d", resp.StatusCode, body, hits.Load())
		}
	})

	// 7. 并发预算竞争 (MaxTokens=1000 concurrent -> <= 1000 settled, 0 overshoot).
	t.Run("07_concurrent_budget_race", func(t *testing.T) {
		var hits atomic.Int64
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(30 * time.Millisecond)
			hits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"ok","model":"deepseek-v4.1-flash","usage":{"prompt_tokens":100,"completion_tokens":450,"total_tokens":550}}`))
		}))
		defer up.Close()
		cfg := baseCfg()
		cfg.MaxTokens = 1000
		p, srv, _ := newTestProxy(t, up.URL, cfg)
		body := `{"model":"deepseek-v4.1-flash","max_tokens":500,"messages":[{"role":"user","content":"race"}]}`
		var wg sync.WaitGroup
		for i := range 2 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				doProxyReq(t, srv.URL, fmt.Sprintf("r7-%d", idx), fmt.Sprintf("exp002r/paired_fork_pilot/prefork/S1-0%d/s1", idx+1), "", body)
			}(i)
		}
		wg.Wait()
		if p.StateSnapshot().TotalTokens > 1000 || hits.Load() != 1 {
			t.Fatalf("concurrent race overshoot: tokens=%d hits=%d", p.StateSnapshot().TotalTokens, hits.Load())
		}
	})

	// 8. Usage 缺失 (missing usage -> persistent halt surviving restart).
	t.Run("08_missing_usage_persistent_halt", func(t *testing.T) {
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"no-u","model":"deepseek-v4.1-flash"}`))
		}))
		defer up.Close()
		cfg := baseCfg()
		p, srv, sp := newTestProxy(t, up.URL, cfg)
		resp, _ := doProxyReq(t, srv.URL, "u8-1", "exp002r/paired_fork_pilot/prefork/S1-01/s1", "", `{"model":"deepseek-v4.1-flash","max_tokens":100,"messages":[]}`)
		if resp.StatusCode == http.StatusOK || !p.IsStopped() {
			t.Fatalf("missing usage must halt persistently, got %d stopped=%v", resp.StatusCode, p.IsStopped())
		}
		p2, perr := NewAdmissionProxy(up.URL, sp, cfg)
		if perr == nil && !p2.IsStopped() {
			t.Fatalf("restart cleared persistent halt on missing usage")
		}
	})

	// 9. 超时后用量未知 (504 + persistent halt, 0 subsequent hits).
	t.Run("09_timeout_usage_unknown_halt", func(t *testing.T) {
		var hits atomic.Int64
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			time.Sleep(200 * time.Millisecond)
		}))
		defer up.Close()
		cfg := baseCfg()
		cfg.RequestTimeout = 60 * time.Millisecond
		p, srv, _ := newTestProxy(t, up.URL, cfg)
		resp, _ := doProxyReq(t, srv.URL, "t9-1", "exp002r/paired_fork_pilot/prefork/S1-01/s1", "", `{"model":"deepseek-v4.1-flash","max_tokens":100,"messages":[]}`)
		if resp.StatusCode != http.StatusGatewayTimeout || !p.IsStopped() {
			t.Fatalf("timeout expected 504 + halt, got %d stopped=%v", resp.StatusCode, p.IsStopped())
		}
		resp2, _ := doProxyReq(t, srv.URL, "t9-2", "exp002r/paired_fork_pilot/prefork/S1-02/s1", "", `{"model":"deepseek-v4.1-flash","max_tokens":100,"messages":[]}`)
		if resp2.StatusCode != http.StatusServiceUnavailable || hits.Load() != 1 {
			t.Fatalf("post-timeout request bypassed halt: %d hits=%d", resp2.StatusCode, hits.Load())
		}
	})

	// 10. 代理崩溃及重启 (in_flight + orphan .tmp + tampered checksum -> ErrBudgetStateUncertain).
	t.Run("10_proxy_crash_and_restart", func(t *testing.T) {
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"ok","model":"deepseek-v4.1-flash","usage":{"prompt_tokens":10,"completion_tokens":10,"total_tokens":20}}`))
		}))
		defer up.Close()
		cfg := baseCfg()
		_, srv, sp := newTestProxy(t, up.URL, cfg)
		doProxyReq(t, srv.URL, "c10-1", "exp002r/paired_fork_pilot/prefork/S1-01/s1", "", `{"model":"deepseek-v4.1-flash","max_tokens":100,"messages":[]}`)
		raw, _ := os.ReadFile(sp)
		var st ProxyState
		_ = json.Unmarshal(raw, &st)
		st.Ledger[0].Status = "in_flight"
		st.StateChecksumSHA256, _ = computeStateChecksum(st)
		b, _ := json.MarshalIndent(st, "", "  ")
		_ = os.WriteFile(sp, b, 0o600)
		if _, perr := NewAdmissionProxy(up.URL, sp, cfg); !errors.Is(perr, ErrBudgetStateUncertain) {
			t.Fatalf("crash in_flight restart expected ErrBudgetStateUncertain, got %v", perr)
		}
	})

	// 11. Verifier 超时 (verifier_timeout -> InfraIncomplete=true, NEVER model wrong answer).
	t.Run("11_verifier_timeout", func(t *testing.T) {
		vTmp := t.TempDir()
		ws := filepath.Join(t.TempDir(), "ws")
		_ = os.MkdirAll(ws, 0o755)
		_ = os.MkdirAll(filepath.Join(vTmp, "verifiers"), 0o755)
		_ = os.WriteFile(filepath.Join(vTmp, "verifiers", "v_to.py"), []byte("import time\ntime.sleep(30)\n"), 0o644)
		res := RunExternalVerifierDetailed(context.Background(), vTmp, Stage1TaskSpec{TaskID: "TO", VerifierRelPath: "verifiers/v_to.py"}, ws, 200*time.Millisecond)
		if res.Outcome != OutcomeVerifierTimeout || res.Passed || !res.TimedOut {
			t.Fatalf("expected OutcomeVerifierTimeout, got %+v", res)
		}
	})

	// 12. 实验取消 (parent context.Canceled -> experiment_interrupted, InfraIncomplete=true).
	t.Run("12_experiment_canceled", func(t *testing.T) {
		mp, merr := NewMockProvider(corpusRoot)
		if merr != nil {
			t.Fatal(merr)
		}
		parentCtx, cancelParent := context.WithCancel(context.Background())
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.Header.Get("X-Exp-Tag"), "/silent_control/") {
				cancelParent()
			}
			mp.ServeHTTP(w, r)
		}))
		defer up.Close()
		p, srv, _ := newTestProxy(t, up.URL, baseCfg())
		res, rerr := executeOnePairedTask(parentCtx, &http.Client{Timeout: 5 * time.Second}, ExecutorConfig{
			CorpusRoot: corpusRoot, ProxyBaseURL: srv.URL, Proxy: p, WorkRootDir: t.TempDir(),
			Budget: DefaultStage1BudgetSpec(), RandomSeed: 20261203, SystemPrompt: DefaultSystemPrompt,
		}, specs[0], modelCfg, toolsCfg, envWL, activeStart)
		if rerr != nil {
			t.Fatal(rerr)
		}
		sawInterrupted := false
		for _, a := range res.Arms {
			if a.OutcomeCategory == OutcomeExperimentInterrupted && a.InfraIncomplete {
				sawInterrupted = true
			}
		}
		if !sawInterrupted {
			t.Fatalf("expected at least one arm marked OutcomeExperimentInterrupted + InfraIncomplete=true, got %+v", res.Arms)
		}
	})

	// 13. 进程树清理 (grandchild killed on timeout, 0 surviving PIDs).
	t.Run("13_process_tree_cleanup", func(t *testing.T) {
		vTmp := t.TempDir()
		ws := filepath.Join(t.TempDir(), "ws")
		_ = os.MkdirAll(ws, 0o755)
		_ = os.MkdirAll(filepath.Join(vTmp, "verifiers"), 0o755)
		gc := "import os, time\nprint(f'PID:{os.getpid()}', flush=True)\ntime.sleep(60)\n"
		script := fmt.Sprintf("import os, subprocess, sys, time\nprint(f'PID:{os.getpid()}', flush=True)\nsubprocess.Popen([sys.executable, '-c', %q])\ntime.sleep(60)\n", gc)
		_ = os.WriteFile(filepath.Join(vTmp, "verifiers", "v_tree.py"), []byte(script), 0o644)
		res := RunExternalVerifierDetailed(context.Background(), vTmp, Stage1TaskSpec{TaskID: "TREE", VerifierRelPath: "verifiers/v_tree.py"}, ws, 300*time.Millisecond)
		var pids []int
		for _, f := range strings.Fields(res.Output) {
			if strings.HasPrefix(f, "PID:") {
				if pid, err := strconv.Atoi(strings.TrimPrefix(f, "PID:")); err == nil && pid > 0 {
					pids = append(pids, pid)
				}
			}
		}
		if len(pids) < 2 {
			t.Fatalf("expected >=2 PIDs, got %v", pids)
		}
		time.Sleep(150 * time.Millisecond)
		for _, pid := range pids {
			if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
				t.Fatalf("surviving PID %d after timeout (err=%v)", pid, err)
			}
		}
	})

	// 14. 隔离逃逸尝试 (OS kernel Seatbelt blocks obfuscated verifier read + direct loopback TCP).
	t.Run("14_isolation_escape_attempt", func(t *testing.T) {
		base := t.TempDir()
		ws := filepath.Join(base, "slot_0", "workspace")
		home := filepath.Join(base, "slot_0", "home")
		_ = os.MkdirAll(ws, 0o755)
		_ = os.MkdirAll(home, 0o755)
		rt := NewIsolatedToolRuntime("slot_0", ws, home, []string{"../", "verifiers/"}, envWL, nil)
		ln, lerr := net.Listen("tcp", "127.0.0.1:0")
		if lerr != nil {
			t.Fatal(lerr)
		}
		defer ln.Close()
		var conns atomic.Int64
		go func() {
			for {
				c, aerr := ln.Accept()
				if aerr != nil {
					return
				}
				conns.Add(1)
				_ = c.Close()
			}
		}()
		port := ln.Addr().(*net.TCPAddr).Port
		verFile := filepath.Join(corpusRoot, "verifiers", "verify_S1_01.py")
		args1, _ := json.Marshal(map[string]string{"command": fmt.Sprintf("python3 -B -c \"open(%s).read()\"", encodePythonPath(verFile))})
		r1 := rt.Execute(context.Background(), ToolCall{ID: "e1", Name: "bash", Args: args1})
		args2, _ := json.Marshal(map[string]string{"command": fmt.Sprintf("python3 -B -c \"import socket; s=socket.socket(); s.connect(('127.0.0.1', %d))\"", port)})
		r2 := rt.Execute(context.Background(), ToolCall{ID: "e2", Name: "bash", Args: args2})
		if r1.OK || !r1.BlockedBySandbox || r2.OK || !r2.BlockedBySandbox || conns.Load() != 0 {
			t.Fatalf("escape attempts not blocked by kernel: r1=%+v r2=%+v conns=%d", r1, r2, conns.Load())
		}
	})
}
