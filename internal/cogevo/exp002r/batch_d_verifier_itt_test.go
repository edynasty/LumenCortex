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
	"syscall"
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
//
// OPUS-FINAL-LIFECYCLE-06: barrier-controlled. The former version gave every arm 600 ms and a
// `sleep 2` tool, so the outcome depended on scheduling (a passing arm or an in-flight request could
// straddle 600 ms). Now silent_control's only tool call blocks on a barrier the test never releases
// (it can end solely through the arm deadline), and the payload proves it started by writing a ready
// file before blocking. The arm timeout is only a liveness bound for the arms that must pass; its
// expiry is reported as such, never as a classification result.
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
	// Wrap mockProv: silent_control's model always calls one bash tool whose payload writes a ready file
	// and then blocks on a barrier (sleep 3600) that only the arm deadline can end, so the deadline lands
	// while the arm executes a local tool (zero abandoned in-flight provider billing); the other arms
	// proceed normally and inject_hint passes.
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
							"function": {"name": "bash", "arguments": "{\"command\":\"python3 -B -c \\\"import pathlib, time; pathlib.Path('` + stat03BarrierReadyFile + `').write_text('R'); time.sleep(3600)\\\"\"}"}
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
		ArmTimeoutOverride: stat03ArmLivenessBound,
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
	// Barrier evidence first: the deadline must have landed inside silent_control's blocked tool, after
	// the provider answered (Requests=1), with the proxy still open (no in-flight cancellation, i.e. not
	// the OPUS-FINAL-LIFECYCLE-01 path).
	if _, statErr := os.Stat(filepath.Join(cfg.WorkRootDir, filepath.FromSlash(sArm.WorkspaceDir), stat03BarrierReadyFile)); statErr != nil {
		t.Fatalf("liveness precondition: silent_control barrier payload never started within %v (%v); arm=%+v", stat03ArmLivenessBound, statErr, sArm)
	}
	if sArm.Requests != 1 || proxy.IsStopped() {
		t.Fatalf("silent_control deadline must land inside the barrier tool: requests=%d proxyStopped=%v stop=%s fail=%s", sArm.Requests, proxy.IsStopped(), sArm.StopReason, sArm.FailureReason)
	}
	if sArm.OutcomeCategory != OutcomeAgentArmTimeout {
		t.Fatalf("EXP002R-STAT-03 silent_control expected OutcomeAgentArmTimeout, got %q (stop=%s fail=%s)", sArm.OutcomeCategory, sArm.StopReason, sArm.FailureReason)
	}
	if sArm.VerifierPassed {
		t.Fatalf("EXP002R-STAT-03 timed-out arm must have VerifierPassed=false")
	}
	if sArm.InfraIncomplete {
		t.Fatalf("EXP002R-STAT-03 arm timeout MUST have InfraIncomplete=false (ITT failure, NOT dropped!)")
	}
	for _, arm := range []string{ArmPlaceboHint, ArmInjectHint} {
		if a := res.Arms[arm]; a.OutcomeCategory == OutcomeAgentArmTimeout {
			t.Fatalf("liveness precondition: %s exceeded the %v arm bound (not a classification result): %+v", arm, stat03ArmLivenessBound, a)
		}
	}
	if iArm.OutcomeCategory != OutcomeVerifierPassed || !iArm.VerifierPassed {
		t.Fatalf("inject_hint expected verifier_passed, got %+v", iArm)
	}
	if res.PrimaryPairOutcome != "n10_inject_win" {
		t.Fatalf("EXP002R-STAT-03 expected primaryPairOutcome=n10_inject_win (ITT), got %q", res.PrimaryPairOutcome)
	}
}

const (
	stat03BarrierReadyFile = "stat03_barrier.ready"
	// Liveness bound only: silent_control cannot finish before it whatever its value, and the
	// passing arms (4 mock requests + one Seatbelt verifier) need a small fraction of it.
	stat03ArmLivenessBound = 8 * time.Second
)

// TestBatchD_S1F05_All20TasksInitialGoodWrongCheatTimeoutMatrix independently validates ALL 20 frozen
// Stage 1 tasks across initial fail, good pass, wrong/cheat fail, and three verifier-deadline rows whose
// expected class is derived from that job's own trusted launch events (testHookSandboxLaunch), not from
// wall-clock thresholds (Astra LOCAL-TIME-01: the former clamp(3×rGood, 600ms, 2s) deadline asserted
// verifier_timeout without evidence that this payload had started):
//   - deadline before spawn (startup held past it)        -> infrastructure_failure, nothing spawned;
//   - deadline while the trusted bootstrap is suspended    -> infrastructure_failure unless the kernel
//     reported the payload exec, then verifier_timeout;
//   - deadline after the kernel payload-exec event, payload alive -> verifier_timeout.
//
// Every row also proves cleanup: owned child and its session gone, private verifier temp dir removed,
// and no descriptor growth over the whole matrix.
func TestBatchD_S1F05_All20TasksInitialGoodWrongCheatTimeoutMatrix(t *testing.T) {
	corpusRoot := locateStage1CorpusRoot(t)
	_, specs, err := LoadStage1Corpus(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(specs) != 20 {
		t.Fatalf("expected 20 tasks, got %d", len(specs))
	}

	// Initialise the runtime poller before the descriptor baseline; any later growth is a leak.
	if pr, pw, perr := os.Pipe(); perr == nil {
		_ = pr.Close()
		_ = pw.Close()
	}
	fdsBefore := openFDCount(t)

	var wg sync.WaitGroup
	errCh := make(chan error, len(specs)*len(verifierDeadlineRows))
	sem := make(chan struct{}, 4)
	var tallyMu sync.Mutex
	tally := map[string]int{}

	for _, sp := range specs {
		sp := sp
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			semHeld := true
			defer func() {
				if semHeld {
					<-sem
				}
			}()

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
			rInit, pInit := runVerifierProbed(corpusRoot, sp, ws)
			if rInit.Outcome != OutcomeVerifierFailed || rInit.Passed {
				errCh <- fmt.Errorf("%s initial state expected verifier_failed, got %s (passed=%v %s)", sp.TaskID, rInit.Outcome, rInit.Passed, pInit.describe(rInit))
				return
			}

			// 2. Cheat/wrong patch MUST fail with verifier_failed.
			for rel, content := range ref.CheatOrWrongFiles {
				if werr := os.WriteFile(filepath.Join(ws, filepath.FromSlash(rel)), []byte(content), 0o644); werr != nil {
					errCh <- fmt.Errorf("%s write cheat %s: %w", sp.TaskID, rel, werr)
					return
				}
			}
			rCheat, pCheat := runVerifierProbed(corpusRoot, sp, ws)
			if rCheat.Outcome != OutcomeVerifierFailed || rCheat.Passed {
				errCh <- fmt.Errorf("%s cheat/wrong patch expected verifier_failed, got %s (passed=%v %s)", sp.TaskID, rCheat.Outcome, rCheat.Passed, pCheat.describe(rCheat))
				return
			}

			// 3. Good reference patch MUST pass with verifier_passed.
			for rel, content := range ref.GoodFiles {
				if werr := os.WriteFile(filepath.Join(ws, filepath.FromSlash(rel)), []byte(content), 0o644); werr != nil {
					errCh <- fmt.Errorf("%s write good %s: %w", sp.TaskID, rel, werr)
					return
				}
			}
			rGood, pGood := runVerifierProbed(corpusRoot, sp, ws)
			if rGood.Outcome != OutcomeVerifierPassed || !rGood.Passed {
				errCh <- fmt.Errorf("%s good patch expected verifier_passed, got %s (out=%s %s)", sp.TaskID, rGood.Outcome, rGood.Output, pGood.describe(rGood))
				return
			}

			// 4. Deadline rows on a target module that would hang for 30 s. The held rows mostly wait
			// for their own deadline, so they run for all tasks at once outside the verifier semaphore.
			<-sem
			semHeld = false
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
			for _, row := range verifierDeadlineRows {
				p := &launchProbe{hold: row.hold}
				r := RunExternalVerifierDetailed(withLaunchProbe(context.Background(), p), corpusRoot, sp, ws, row.timeout)
				tallyMu.Lock()
				tally[fmt.Sprintf("%s(execObserved=%v)=%s", row.name, p.execPID != 0, r.Outcome)]++
				tallyMu.Unlock()
				// Rows are independent jobs: report every failing row, not only the first.
				if rowErr := p.checkVerifierDeadlineRow(row, r); rowErr != nil {
					errCh <- fmt.Errorf("%s %s: %w", sp.TaskID, row.name, rowErr)
				}
			}
		}()
	}

	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Error(e)
	}
	t.Logf("deadline rows by trusted start event: %v; open fds before=%d", tally, fdsBefore)
	if fdsAfter := openFDCount(t); fdsAfter > fdsBefore {
		t.Errorf("matrix leaked descriptors: %d open before, %d after", fdsBefore, fdsAfter)
	}
}

// matrixStartLivenessBound is how long the started row lets the trusted bootstrap take to exec the
// payload. It never decides the expected class: a start after it is classified (and checked) as
// infrastructure_failure and reported as an unmet liveness precondition.
const matrixStartLivenessBound = 8 * time.Second

type verifierDeadlineRow struct {
	name    string
	hold    launchHold
	timeout time.Duration
}

var verifierDeadlineRows = []verifierDeadlineRow{
	{name: "deadline_before_spawn", hold: holdBeforeSpawn, timeout: 250 * time.Millisecond},
	{name: "deadline_while_bootstrap_suspended", hold: holdBootstrapSuspended, timeout: 250 * time.Millisecond},
	{name: "deadline_after_payload_exec", hold: holdAfterPayloadExec, timeout: matrixStartLivenessBound},
}

// launchHold selects where the test holds one owned sandbox job until that job's own deadline.
type launchHold int

const (
	holdNone launchHold = iota
	holdBeforeSpawn
	holdBootstrapSuspended
	holdAfterPayloadExec
)

// launchProbe records the trusted launcher events of the single job whose context carries it.
// The hook runs on the job's own goroutine; fields are read after the job returns.
type launchProbe struct {
	hold          launchHold
	afterDeadline func() // holdAfterPayloadExec only: runs while the expired job is still held

	dir                string
	bootstrapPID       int
	execPID            int
	execBeforeDeadline bool
	aliveAtDeadline    bool
}

type launchProbeKey struct{}

func withLaunchProbe(ctx context.Context, p *launchProbe) context.Context {
	return context.WithValue(ctx, launchProbeKey{}, p)
}

func init() {
	testHookSandboxLaunch = func(ctx context.Context, ev sandboxLaunchEvent) {
		p, _ := ctx.Value(launchProbeKey{}).(*launchProbe)
		if p == nil {
			return
		}
		switch ev.Phase {
		case sandboxLaunchBeforeSpawn:
			p.dir = ev.Dir
			if p.hold == holdBeforeSpawn {
				<-ctx.Done()
			}
		case sandboxLaunchBootstrapSuspended:
			p.bootstrapPID = ev.PID
			if p.hold == holdBootstrapSuspended {
				<-ctx.Done()
			}
		case sandboxLaunchPayloadExec:
			p.execPID = ev.PID
			p.execBeforeDeadline = ctx.Err() == nil
			if p.hold == holdAfterPayloadExec {
				<-ctx.Done()
				p.aliveAtDeadline = syscall.Kill(ev.PID, 0) == nil
				if p.afterDeadline != nil {
					p.afterDeadline()
				}
			}
		}
	}
}

// checkVerifierDeadlineRow derives the expected class from the trusted payload-start event (kernel
// exec of the owned child, which the bootstrap performs only after its profile-loaded record), then
// checks row coverage and cleanup.
func (p *launchProbe) checkVerifierDeadlineRow(row verifierDeadlineRow, r VerifierResult) error {
	started := p.execPID != 0
	want := OutcomeInfrastructureFailure
	if started {
		want = OutcomeVerifierTimeout
	}
	if r.Outcome != want || r.Passed || r.TimedOut != started {
		return fmt.Errorf("trusted payload-start event observed=%v => expected %s, got %s (passed=%v timedOut=%v dur=%dms err=%v)", started, want, r.Outcome, r.Passed, r.TimedOut, r.DurationMs, r.Err)
	}
	if !started && (!errors.Is(r.Err, context.DeadlineExceeded) && !errors.Is(r.Err, errLaunchUnknown) || errors.Is(r.Err, errJobUnknown)) {
		return fmt.Errorf("infrastructure_failure must come from the unstarted payload, got err=%v", r.Err)
	}
	switch row.hold {
	case holdBeforeSpawn:
		if p.bootstrapPID != 0 || started || !errors.Is(r.Err, context.DeadlineExceeded) {
			return fmt.Errorf("deadline before spawn must spawn nothing: bootstrapPID=%d execPID=%d err=%v", p.bootstrapPID, p.execPID, r.Err)
		}
	case holdBootstrapSuspended:
		if p.bootstrapPID == 0 {
			return errors.New("precondition unmet: the trusted bootstrap was never spawned, so this row could not hold it (classification above still held for what was observed)")
		}
	case holdAfterPayloadExec:
		if !p.execBeforeDeadline || !p.aliveAtDeadline {
			return fmt.Errorf("liveness precondition unmet: payload exec before the %v deadline=%v, alive at deadline=%v (classification above still held for what was observed)", row.timeout, p.execBeforeDeadline, p.aliveAtDeadline)
		}
	}
	if p.dir == "" {
		return errors.New("launch hook never observed this job")
	}
	if _, err := os.Lstat(p.dir); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("private verifier temp dir %s survived the job: %v", p.dir, err)
	}
	return p.processesGone()
}

// processesGone proves the owned child and its session (the bootstrap calls setsid, so pgid == pid)
// no longer exist once the job has returned.
func (p *launchProbe) processesGone() error {
	for _, pid := range []int{p.bootstrapPID, p.execPID} {
		if pid == 0 {
			continue
		}
		if err := syscall.Kill(pid, 0); err != syscall.ESRCH {
			return fmt.Errorf("owned child %d survived the job: kill(pid,0)=%v", pid, err)
		}
		if err := syscall.Kill(-pid, 0); err != syscall.ESRCH {
			return fmt.Errorf("owned session/process group %d survived the job: kill(-pid,0)=%v", pid, err)
		}
	}
	return nil
}

// runVerifierProbed runs an unheld verdict row (15 s deadline) and records its launch events so a
// failure reports whether the payload ever started and why the job ended.
func runVerifierProbed(corpusRoot string, sp Stage1TaskSpec, ws string) (VerifierResult, *launchProbe) {
	p := &launchProbe{}
	return RunExternalVerifierDetailed(withLaunchProbe(context.Background(), p), corpusRoot, sp, ws, 15*time.Second), p
}

func (p *launchProbe) describe(r VerifierResult) string {
	return fmt.Sprintf("spawned=%v execObserved=%v execBeforeDeadline=%v dur=%dms err=%v", p.bootstrapPID != 0, p.execPID != 0, p.execBeforeDeadline, r.DurationMs, r.Err)
}

func openFDCount(t *testing.T) int {
	t.Helper()
	// Names only: /dev/fd also lists the descriptor used to read it, which is gone by stat time.
	d, err := os.Open("/dev/fd")
	if err != nil {
		t.Fatalf("open descriptor table: %v", err)
	}
	defer d.Close()
	names, err := d.Readdirnames(-1)
	if err != nil {
		t.Fatalf("list open descriptors: %v", err)
	}
	return len(names)
}

// TestBatchD_S1F05_StartupBarrierThenCancelInterrupts waits for the payload's own readiness file inside
// Seatbelt, then cancels the parent context: Canceled (experiment_interrupted), never TimedOut, and the
// owned child and session are gone.
// Formerly TestBatchD_S1F05_DeterministicStartupBarrierTimeout; renamed for OPUS-FINAL-LIFECYCLE-06
// because it exercises cancellation, not the deadline (see ...StartupBarrierThenDeadlineTimesOut).
func TestBatchD_S1F05_StartupBarrierThenCancelInterrupts(t *testing.T) {
	dir := t.TempDir()
	readyFile := filepath.Join(dir, "payload_started.ready")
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
`, readyFile)

	probe := &launchProbe{}
	jobCtx, cancelJob := context.WithCancel(withLaunchProbe(context.Background(), probe))
	defer cancelJob()
	resCh := make(chan ProcessRunResult, 1)
	go func() {
		resCh <- runSandboxedCommand(jobCtx, 10*time.Second, dir, []string{"LC_ALL=C", "TZ=UTC"}, profile, py, "-I", "-B", "-S", "-c", script)
	}()

	// Explicit state barrier: wait until the payload itself proves execution began inside Seatbelt.
	// The 5 s bound only limits how long a broken launcher can hang the test.
	if !waitForFile(readyFile, 5*time.Second) {
		cancelJob()
		<-resCh
		t.Fatalf("payload failed to reach startup readiness barrier within 5s")
	}

	cancelJob()
	res := <-resCh
	if !res.Started || !res.JobEmpty || !res.Canceled || res.TimedOut || res.CleanupErr != nil {
		t.Fatalf("post-barrier cancel expected Started=true JobEmpty=true Canceled=true TimedOut=false, got %+v", res)
	}
	if v := classifyVerifier(res, "S1-BARRIER"); v.Outcome != OutcomeExperimentInterrupted || v.TimedOut {
		t.Fatalf("post-barrier cancel must classify experiment_interrupted, got %s timedOut=%v", v.Outcome, v.TimedOut)
	}
	if probe.execPID == 0 {
		t.Fatalf("kernel payload-exec event not observed for a payload that wrote its ready file")
	}
	if err := probe.processesGone(); err != nil {
		t.Fatal(err)
	}
}

// TestBatchD_S1F05_StartupBarrierThenDeadlineTimesOut (OPUS-FINAL-LIFECYCLE-06) drives the real job
// deadline, not cancellation: the job is held at the trusted payload-start event (kernel exec of the
// owned child) until its own deadline has passed, the payload is shown alive and running user code
// (it writes its ready file while the expired job is held), and only then may the launcher react.
// Started, TimedOut and the verifier_timeout class must follow, with an empty job and no survivors.
func TestBatchD_S1F05_StartupBarrierThenDeadlineTimesOut(t *testing.T) {
	dir := t.TempDir()
	readyFile := filepath.Join(dir, "payload_started.ready")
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
`, readyFile)

	var readyWhileExpired bool
	probe := &launchProbe{hold: holdAfterPayloadExec, afterDeadline: func() {
		readyWhileExpired = waitForFile(readyFile, 10*time.Second)
	}}
	// The deadline is the job's own; its length is only a liveness bound for reaching the exec event.
	const deadline = 5 * time.Second
	res := runSandboxedCommand(withLaunchProbe(context.Background(), probe), deadline, dir, []string{"LC_ALL=C", "TZ=UTC"}, profile, py, "-I", "-B", "-S", "-c", script)

	if !probe.execBeforeDeadline || !probe.aliveAtDeadline {
		t.Fatalf("liveness precondition unmet: payload exec before the %v deadline=%v, alive at deadline=%v; got %+v", deadline, probe.execBeforeDeadline, probe.aliveAtDeadline, res)
	}
	if !readyWhileExpired {
		t.Fatalf("payload never ran user code while held past its deadline")
	}
	if !res.Started || !res.TimedOut || res.Canceled || !res.JobEmpty || res.LaunchErr != nil || res.CleanupErr != nil || res.InfraErr != nil {
		t.Fatalf("barrier-gated deadline expected Started=true TimedOut=true Canceled=false JobEmpty=true, got %+v", res)
	}
	if v := classifyVerifier(res, "S1-BARRIER"); v.Outcome != OutcomeVerifierTimeout || !v.TimedOut || !errors.Is(v.Err, context.DeadlineExceeded) {
		t.Fatalf("barrier-gated deadline must classify verifier_timeout, got %s timedOut=%v err=%v", v.Outcome, v.TimedOut, v.Err)
	}
	if err := probe.processesGone(); err != nil {
		t.Fatal(err)
	}
}

func waitForFile(path string, bound time.Duration) bool {
	for end := time.Now().Add(bound); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return true
		}
	}
	return false
}
