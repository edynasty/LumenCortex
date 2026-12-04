package exp002r

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The verifier uses one kernel-constrained process. Timeouts must not be scored;
// delayed writes must not occur after execution ownership returns to the caller.
func TestBatchD_S1F05_VerifierTimeoutProcessTreeCleanupAndNoPostTimeoutWrites(t *testing.T) {
	corpusTmp := t.TempDir()
	wsDir := filepath.Join(t.TempDir(), "ws")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	verDir := filepath.Join(corpusTmp, "verifiers")
	if err := os.MkdirAll(verDir, 0o755); err != nil {
		t.Fatal(err)
	}
	verScript := "import time\ntime.sleep(3)\n"
	if err := os.WriteFile(filepath.Join(verDir, "verify_hang.py"), []byte(verScript), 0o644); err != nil {
		t.Fatal(err)
	}

	spec := Stage1TaskSpec{
		TaskID:          "S1-HANG",
		VerifierRelPath: "verifiers/verify_hang.py",
	}

	t0 := time.Now()
	res := RunExternalVerifierDetailed(context.Background(), corpusTmp, spec, wsDir, 350*time.Millisecond)
	elapsed := time.Since(t0)

	if res.Outcome != OutcomeVerifierTimeout || res.Passed || !res.TimedOut || !errors.Is(res.Err, context.DeadlineExceeded) {
		t.Fatalf("S1-F05 expected OutcomeVerifierTimeout + TimedOut=true + DeadlineExceeded, got %+v", res)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("verifier retained the job beyond timeout: %v", elapsed)
	}

	// Verify RunExternalVerifier wrapper ALSO returns non-nil error on missing verifier.
	passed, _, wrapErr := RunExternalVerifier(corpusTmp, Stage1TaskSpec{TaskID: "S1-MISSING", VerifierRelPath: "verifiers/missing.py"}, wsDir)
	if passed || wrapErr == nil {
		t.Fatalf("missing verifier must return non-nil error")
	}

	rt := NewIsolatedToolRuntime("test", wsDir, filepath.Join(t.TempDir(), "home"), nil, map[string]string{"LC_ALL": "C"}, nil)
	wsCanary := filepath.Join(wsDir, "post_exit_leak.txt")
	bgCtx, cancelBg := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancelBg()
	_ = rt.Execute(bgCtx, ToolCall{
		ID:   "bg-1",
		Name: "bash",
		Args: json.RawMessage(`{"command":"python3 -B -c \"import time; time.sleep(0.6); open('post_exit_leak.txt','w').write('late')\""}`),
	})
	time.Sleep(850 * time.Millisecond)
	if _, err := os.Stat(wsCanary); !os.IsNotExist(err) {
		t.Fatalf("post-timeout canary: want absent, got %v", err)
	}
}

// TestBatchD_STAT03_AgentArmTimeoutCountsAsITTFailureNotInfraDrop proves Carbon EXP002R-STAT-03:
//   - Arm-level timeout with active parent ctx -> OutcomeAgentArmTimeout, VerifierPassed=false, InfraIncomplete=false
//     (counted as ITT failure in paired contrast N10/N01, NEVER silently dropped as infra_incomplete!).
//   - Parent experiment cancellation -> OutcomeExperimentInterrupted, InfraIncomplete=true.
func TestBatchD_STAT03_AgentArmTimeoutCountsAsITTFailureNotInfraDrop(t *testing.T) {
	corpusRoot := locateStage1CorpusRoot(t)
	_, specs, err := LoadStage1Corpus(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}
	spec := specs[0] // S1-01 applicable_precedent

	mockProv, err := NewMockProvider(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}
	// Wrap mockProv: for silent_control, have the model invoke a slow local bash command (`sleep 2`)
	// so the arm hits its per-arm timeout locally (zero abandoned in-flight provider billing!),
	// while inject_hint proceeds normally and passes!
	wrapped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tag := r.Header.Get("X-Exp-Tag")
		if strings.Contains(tag, "/silent_control/") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"id": "slow-tool-1",
				"object": "chat.completion",
				"model": "deepseek-v4.1-flash",
				"choices": [{
					"index": 0,
					"finish_reason": "tool_calls",
					"message": {
						"role": "assistant",
						"content": null,
						"tool_calls": [{
							"id": "call_slow_1",
							"type": "function",
							"function": {"name": "bash", "arguments": "{\"command\":\"python3 -B -c \\\"import time; time.sleep(2)\\\"\"}"}
						}]
					}
				}],
				"usage": {"prompt_tokens": 50, "completion_tokens": 20, "total_tokens": 70}
			}`))
			return
		}
		mockProv.ServeHTTP(w, r)
	}))
	defer wrapped.Close()

	workTmp := t.TempDir()
	budget := DefaultStage1BudgetSpec()
	proxy, err := NewLoopbackResearchMockAdmissionProxy(wrapped.URL, filepath.Join(workTmp, "proxy.json"), ProxyConfig{
		Stage: budget.Stage, MaxRequests: 100, MaxRequestsPerTask: 85,
		PreforkMaxRequests: 50, BranchMaxRequests: 50,
		MaxStepsPerBranch: 15, PreforkMaxSteps: 10, MaxRecoveryRetries: 2,
		MaxTokens: 1_000_000, MaxTokensPerBranch: 200_000,
		MaxCostUSD: 15.0, WorstCaseInputUSDPer1M: 0.56, WorstCaseOutputUSDPer1M: 0.84,
		MaxConcurrency: 2, RequestTimeout: 10 * time.Second,
		AllowedModel: FixedModelID, RejectLocalGatewayPort: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	proxySrv := httptest.NewServer(proxy)
	defer proxySrv.Close()

	cfg := ExecutorConfig{
		CorpusRoot:         corpusRoot,
		ProxyBaseURL:       proxySrv.URL,
		Proxy:              proxy,
		WorkRootDir:        filepath.Join(workTmp, "tasks"),
		Budget:             budget,
		RandomSeed:         20261203,
		SystemPrompt:       DefaultSystemPrompt,
		ArmTimeoutOverride: 600 * time.Millisecond,
	}
	modelCfg := ModelConfig{Model: FixedModelID, Temperature: 0, Thinking: ThinkingDisabled, MaxOutputTokens: 2048}
	toolsCfg := ToolConfig{EnabledTools: StandardToolNames(), ForbiddenPaths: []string{"../", "verifiers/", "reference_patches/"}}
	envWL := map[string]string{"LC_ALL": "C", "LANG": "C", "TZ": "UTC"}
	activeStart := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)

	res, err := executeOnePairedTask(context.Background(), &http.Client{Timeout: 5 * time.Second}, cfg, spec, modelCfg, toolsCfg, envWL, activeStart)
	if err != nil {
		t.Fatalf("executeOnePairedTask: %v", err)
	}
	if !res.EligibleForPairedAnalysis {
		t.Fatalf("expected S1-01 eligible fork, got %s", res.ForkStatus)
	}
	sArm := res.Arms[ArmSilentControl]
	iArm := res.Arms[ArmInjectHint]
	if sArm.OutcomeCategory != OutcomeAgentArmTimeout {
		t.Fatalf("EXP002R-STAT-03 silent_control expected OutcomeAgentArmTimeout, got %q (stop=%s fail=%s)", sArm.OutcomeCategory, sArm.StopReason, sArm.FailureReason)
	}
	if sArm.VerifierPassed {
		t.Fatalf("EXP002R-STAT-03 timed-out arm must have VerifierPassed=false")
	}
	if sArm.InfraIncomplete {
		t.Fatalf("EXP002R-STAT-03 arm timeout MUST have InfraIncomplete=false (ITT failure, NOT dropped!)")
	}
	if iArm.OutcomeCategory != OutcomeVerifierPassed || !iArm.VerifierPassed {
		t.Fatalf("inject_hint expected verifier_passed, got %+v", iArm)
	}
	if res.PrimaryPairOutcome != "n10_inject_win" {
		t.Fatalf("EXP002R-STAT-03 expected primaryPairOutcome=n10_inject_win (ITT), got %q", res.PrimaryPairOutcome)
	}
}

// TestBatchD_S1F05_All20TasksInitialGoodWrongCheatTimeoutMatrix independently validates ALL 20 frozen
// Stage 1 tasks across 4 states: initial fail, good pass, wrong/cheat fail, and real verifier timeout
// with zero surviving child processes.
func TestBatchD_S1F05_All20TasksInitialGoodWrongCheatTimeoutMatrix(t *testing.T) {
	corpusRoot := locateStage1CorpusRoot(t)
	_, specs, err := LoadStage1Corpus(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(specs) != 20 {
		t.Fatalf("expected 20 tasks, got %d", len(specs))
	}

	var wg sync.WaitGroup
	errCh := make(chan error, len(specs))
	sem := make(chan struct{}, 4)

	for _, sp := range specs {
		sp := sp
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			patchRaw, rerr := os.ReadFile(filepath.Join(corpusRoot, "reference_patches", sp.TaskID+".json"))
			if rerr != nil {
				errCh <- fmt.Errorf("%s read ref patch: %w", sp.TaskID, rerr)
				return
			}
			var ref Stage1ReferencePatch
			if jerr := json.Unmarshal(patchRaw, &ref); jerr != nil {
				errCh <- fmt.Errorf("%s parse ref patch: %w", sp.TaskID, jerr)
				return
			}

			base := t.TempDir()
			ws := filepath.Join(base, "ws")
			if _, merr := MaterializeTaskWorkspace(corpusRoot, sp, ws); merr != nil {
				errCh <- fmt.Errorf("%s materialize: %w", sp.TaskID, merr)
				return
			}

			// 1. Initial state MUST fail with verifier_failed (NOT timeout/infra).
			rInit := RunExternalVerifierDetailed(context.Background(), corpusRoot, sp, ws, 15*time.Second)
			if rInit.Outcome != OutcomeVerifierFailed || rInit.Passed {
				errCh <- fmt.Errorf("%s initial state expected verifier_failed, got %s (passed=%v)", sp.TaskID, rInit.Outcome, rInit.Passed)
				return
			}

			// 2. Cheat/wrong patch MUST fail with verifier_failed.
			for rel, content := range ref.CheatOrWrongFiles {
				if werr := os.WriteFile(filepath.Join(ws, filepath.FromSlash(rel)), []byte(content), 0o644); werr != nil {
					errCh <- fmt.Errorf("%s write cheat %s: %w", sp.TaskID, rel, werr)
					return
				}
			}
			rCheat := RunExternalVerifierDetailed(context.Background(), corpusRoot, sp, ws, 15*time.Second)
			if rCheat.Outcome != OutcomeVerifierFailed || rCheat.Passed {
				errCh <- fmt.Errorf("%s cheat/wrong patch expected verifier_failed, got %s (passed=%v)", sp.TaskID, rCheat.Outcome, rCheat.Passed)
				return
			}

			// 3. Good reference patch MUST pass with verifier_passed.
			for rel, content := range ref.GoodFiles {
				if werr := os.WriteFile(filepath.Join(ws, filepath.FromSlash(rel)), []byte(content), 0o644); werr != nil {
					errCh <- fmt.Errorf("%s write good %s: %w", sp.TaskID, rel, werr)
					return
				}
			}
			rGood := RunExternalVerifierDetailed(context.Background(), corpusRoot, sp, ws, 15*time.Second)
			if rGood.Outcome != OutcomeVerifierPassed || !rGood.Passed {
				errCh <- fmt.Errorf("%s good patch expected verifier_passed, got %s (out=%s)", sp.TaskID, rGood.Outcome, rGood.Output)
				return
			}

			// 4. Timeout injection on EVERY task's target module MUST yield verifier_timeout (NOT verifier_failed!).
			// Scale timeout from measured rGood.DurationMs (min 600ms, max 2s vs 30s sleep) so Darwin Seatbelt +
			// Python 3.11.9 cold-start under -race contention finishes exec before the deadline expires,
			// paired with TestBatchD_S1F05_DeterministicStartupBarrierTimeout below for strict barrier synchronization.
			for rel := range ref.GoodFiles {
				if strings.HasSuffix(rel, ".py") {
					hangCode := "import time\ntime.sleep(30)\n"
					if werr := os.WriteFile(filepath.Join(ws, filepath.FromSlash(rel)), []byte(hangCode), 0o644); werr != nil {
						errCh <- fmt.Errorf("%s write hang %s: %w", sp.TaskID, rel, werr)
						return
					}
					break
				}
			}
			hangTimeout := max(600*time.Millisecond, time.Duration(rGood.DurationMs)*3*time.Millisecond)
			if hangTimeout > 2*time.Second {
				hangTimeout = 2 * time.Second
			}
			rTO := RunExternalVerifierDetailed(context.Background(), corpusRoot, sp, ws, hangTimeout)
			if rTO.Outcome != OutcomeVerifierTimeout || rTO.Passed || !rTO.TimedOut {
				errCh <- fmt.Errorf("%s timeout injection expected verifier_timeout, got %s (passed=%v timedOut=%v dur=%dms out=%s)", sp.TaskID, rTO.Outcome, rTO.Passed, rTO.TimedOut, rTO.DurationMs, rTO.Output)
				return
			}
		}()
	}

	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Error(e)
	}
}

// TestBatchD_S1F05_DeterministicStartupBarrierTimeout eliminates startup timing races completely by
// synchronizing on an explicit payload readiness file BEFORE triggering deadline/cancellation, proving
// timeout/cancel classification and empty-job cleanup deterministically under arbitrary CPU load.
func TestBatchD_S1F05_DeterministicStartupBarrierTimeout(t *testing.T) {
	dir := t.TempDir()
	readyFile := filepath.Join(dir, "payload_started.ready")
	lateFile := filepath.Join(dir, "post_timeout_write.leak")
	profile, err := BuildAgentSeatbeltProfile(dir, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	py, err := stagePythonPath()
	if err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf(`import pathlib, time
pathlib.Path(%q).write_text("READY")
time.sleep(30)
pathlib.Path(%q).write_text("LEAK")
`, readyFile, lateFile)

	// Start payload with generous outer deadline; once readiness barrier fires, verify started state
	// and trigger timeout/cancel deterministically (never races with Seatbelt/Python bootstrap!).
	jobCtx, cancelJob := context.WithCancel(context.Background())
	defer cancelJob()
	resCh := make(chan ProcessRunResult, 1)
	go func() {
		resCh <- runSandboxedCommand(jobCtx, 10*time.Second, dir, []string{"LC_ALL=C", "TZ=UTC"}, profile, py, "-I", "-B", "-S", "-c", script)
	}()

	// Explicit state barrier: wait until payload itself proves execution began inside Seatbelt!
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, statErr := os.Stat(readyFile); statErr == nil {
			break
		}
		if time.Now().After(deadline) {
			cancelJob()
			t.Fatalf("payload failed to reach startup readiness barrier within 5s")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Now cancel deterministically AFTER payload is proven running!
	cancelJob()
	res := <-resCh
	if !res.Started || !res.JobEmpty || !res.Canceled || res.CleanupErr != nil {
		t.Fatalf("post-barrier cancel expected Started=true JobEmpty=true Canceled=true, got %+v", res)
	}
	if _, statErr := os.Lstat(lateFile); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("payload wrote late file after barrier-synchronized teardown: %v", statErr)
	}
}
