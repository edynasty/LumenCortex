package exp002r

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// OPUS-FINAL-LIFECYCLE-01/02/04 and SNAPSHOT-03: the six lifecycle causes stay distinct.
// Offline only: every upstream is a loopback httptest server wrapping MockProvider.

func lcProxy(t *testing.T, upstreamURL string, mut func(*ProxyConfig)) *AdmissionProxy {
	t.Helper()
	budget := DefaultStage1BudgetSpec()
	cfg := ProxyConfig{
		Stage: budget.Stage, MaxRequests: 1300, MaxRequestsPerTask: 85,
		PreforkMaxRequests: 250, BranchMaxRequests: 900, RecoveryReserveRequests: 150,
		MaxStepsPerBranch: 15, PreforkMaxSteps: 10, MaxRecoveryRetries: 2,
		MaxTokens: 12_000_000, MaxTokensPerBranch: 120_000,
		MaxCostUSD: 15.0, WorstCaseInputUSDPer1M: 0.56, WorstCaseOutputUSDPer1M: 0.84,
		MaxConcurrency: 2, RequestTimeout: 30 * time.Second,
		AllowedModel: FixedModelID, RejectLocalGatewayPort: true,
	}
	if mut != nil {
		mut(&cfg)
	}
	p, err := NewLoopbackResearchMockAdmissionProxy(upstreamURL, filepath.Join(t.TempDir(), "proxy.json"), cfg)
	if err != nil {
		t.Fatalf("proxy: %v", err)
	}
	return p
}

func lcCorpus(t *testing.T) (string, []Stage1TaskSpec, *MockProvider) {
	t.Helper()
	root := locateStage1CorpusRoot(t)
	_, specs, err := LoadStage1Corpus(root)
	if err != nil {
		t.Fatal(err)
	}
	mp, err := NewMockProvider(root)
	if err != nil {
		t.Fatal(err)
	}
	return root, specs, mp
}

func lcRunAll(t *testing.T, root string, proxy *AdmissionProxy, seed int64) PairedForkRunReport {
	t.Helper()
	srv := httptest.NewServer(proxy)
	t.Cleanup(srv.Close)
	rep, err := RunStage1PairedFork(context.Background(), ExecutorConfig{
		CorpusRoot: root, ProxyBaseURL: srv.URL, Proxy: proxy,
		WorkRootDir: filepath.Join(t.TempDir(), "tasks"), Budget: DefaultStage1BudgetSpec(),
		RandomSeed: seed, FixedTimestamp: "2026-12-03T00:00:00Z", ArmTimeoutOverride: 60 * time.Second,
	})
	if err != nil {
		t.Fatalf("RunStage1PairedFork harness error: %v", err)
	}
	return rep
}

func isBranchTag(tag string) bool { return tag != "" && !strings.Contains(tag, "/prefork/") }

// assertHaltedAfterFirstTask checks the LIFECYCLE-04 contract of a run stopped during task 1:
// explicit status and reason, every other planned task listed with that reason, the run
// reconciled, and a non-nil completion error.
func assertHaltedAfterFirstTask(t *testing.T, rep PairedForkRunReport, specs []Stage1TaskSpec, wantHalt string) {
	t.Helper()
	t.Logf("runStatus=%s runHalt=%s proxyHalted=%v proxyReason=%s attempted=%d notAttempted=%d armsNotRun=%v scope=%q",
		rep.RunStatus, rep.RunHaltReason, rep.ProxyHalted, rep.ProxyHaltReason, rep.TotalTasksAttempted, len(rep.TasksNotAttempted), rep.ArmsNotRun, rep.StatisticsScope)
	if rep.RunStatus != RunStatusHaltedIncomplete || rep.RunHaltReason != wantHalt {
		t.Fatalf("status=%s halt=%s, want %s/%s", rep.RunStatus, rep.RunHaltReason, RunStatusHaltedIncomplete, wantHalt)
	}
	if rep.CorpusTasks != len(specs) || rep.TotalTasksAttempted != 1 || len(rep.Tasks) != 1 || !rep.TasksReconciled {
		t.Fatalf("not reconciled: corpus=%d attempted=%d tasks=%d reconciled=%v", rep.CorpusTasks, rep.TotalTasksAttempted, len(rep.Tasks), rep.TasksReconciled)
	}
	var ids []string
	for _, na := range rep.TasksNotAttempted {
		if na.Reason != wantHalt {
			t.Fatalf("task %s not-attempted reason %q, want %q", na.TaskID, na.Reason, wantHalt)
		}
		ids = append(ids, na.TaskID)
	}
	var want []string
	for _, s := range specs[1:] {
		want = append(want, s.TaskID)
	}
	if !slices.Equal(ids, want) {
		t.Fatalf("tasksNotAttempted=%v want %v", ids, want)
	}
	if err := rep.CompletionErr(); !errors.Is(err, ErrRunIncomplete) {
		t.Fatalf("incomplete run must report a completion error, got %v", err)
	}
	if !strings.Contains(rep.StatisticsScope, "partial_run_stopped_by_"+wantHalt) {
		t.Fatalf("statistics scope not tied to the stop reason: %q", rep.StatisticsScope)
	}
}

// Cause 1 (normal arm timeout, nothing in flight): a tool outlives the arm deadline. The arm
// is an ITT failure; the proxy stays open and sibling arms are evaluated normally.
func TestLifecycleITT_ArmTimeoutDuringToolIsArmLocal(t *testing.T) {
	root, specs, mp := lcCorpus(t)
	spec := specs[0]
	var once sync.Once
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		slow := false
		if strings.Contains(r.Header.Get("X-Exp-Tag"), "/silent_control/") {
			once.Do(func() { slow = true })
		}
		if slow {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"slow","object":"chat.completion","model":"deepseek-v4.1-flash","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_slow_1","type":"function","function":{"name":"bash","arguments":"{\"command\":\"python3 -B -c \\\"import time; time.sleep(60)\\\"\"}"}}]}}],"usage":{"prompt_tokens":50,"completion_tokens":20,"total_tokens":70}}`))
			return
		}
		mp.ServeHTTP(w, r)
	}))
	defer up.Close()
	proxy := lcProxy(t, up.URL, nil)
	srv := httptest.NewServer(proxy)
	defer srv.Close()
	res := opusLifecycleRunTask(t, ExecutorConfig{
		CorpusRoot: root, ProxyBaseURL: srv.URL, Proxy: proxy, WorkRootDir: filepath.Join(t.TempDir(), "tasks"),
		Budget: DefaultStage1BudgetSpec(), RandomSeed: seedWithFirstArm(t, spec.TaskID, ArmSilentControl),
		SystemPrompt: DefaultSystemPrompt, ArmTimeoutOverride: 8 * time.Second,
	}, spec)
	s := res.Arms[ArmSilentControl]
	t.Logf("silent: stop=%s outcome=%s infra=%v requests=%d timeMs=%d; halted=%v runHalt=%q primary=%s",
		s.StopReason, s.OutcomeCategory, s.InfraIncomplete, s.Requests, s.EffectiveTimeMs, proxy.IsStopped(), res.RunHaltObserved, res.PrimaryPairOutcome)
	if s.StopReason != "agent_arm_timeout" || s.OutcomeCategory != OutcomeAgentArmTimeout || s.InfraIncomplete || s.Requests != 1 {
		t.Fatalf("silent arm must be an ITT arm timeout, got %+v", s)
	}
	if proxy.IsStopped() || res.RunHaltObserved != "" || res.PrimaryPairOutcome == "infra_incomplete" {
		t.Fatalf("arm-local timeout leaked into the run: halted=%v runHalt=%q primary=%s", proxy.IsStopped(), res.RunHaltObserved, res.PrimaryPairOutcome)
	}
	for _, arm := range []string{ArmInjectHint, ArmPlaceboHint} {
		if a := res.Arms[arm]; a.InfraIncomplete || a.VerifierOutput == "" {
			t.Fatalf("%s not evaluated: %+v", arm, a)
		}
	}
}

// Cause 1 with the deadline landing while the arm's own request is in flight: the request is
// not canceled, its usage settles in the ledger, and the arm is an ITT timeout with no tool
// run after the deadline. The overrun is bounded by one request.
func TestLifecycleITT_InFlightArmDeadlineSettlesUsage(t *testing.T) {
	root, specs, mp := lcCorpus(t)
	spec := specs[0]
	const armTimeout = 2 * time.Second
	up := deadlineStraddlingUpstream(mp, armTimeout)
	defer up.Close()
	proxy := lcProxy(t, up.URL, nil)
	srv := httptest.NewServer(proxy)
	defer srv.Close()
	res := opusLifecycleRunTask(t, ExecutorConfig{
		CorpusRoot: root, ProxyBaseURL: srv.URL, Proxy: proxy, WorkRootDir: filepath.Join(t.TempDir(), "tasks"),
		Budget: DefaultStage1BudgetSpec(), RandomSeed: seedWithFirstArm(t, spec.TaskID, ArmSilentControl),
		SystemPrompt: DefaultSystemPrompt, ArmTimeoutOverride: armTimeout,
	}, spec)
	s := res.Arms[ArmSilentControl]
	st := proxy.StateSnapshot()
	var entry *LedgerEntry
	for i := range st.Ledger {
		if st.Ledger[i].RequestID == spec.TaskID+"-silent_control-s1" {
			entry = &st.Ledger[i]
		}
	}
	t.Logf("silent: stop=%s requests=%d tokens=%d toolCalls=%d timeMs=%d; ledger=%+v", s.StopReason, s.Requests, s.TotalTokens, s.ToolCalls, s.EffectiveTimeMs, entry)
	if entry == nil || entry.Status != ledgerCompleted || entry.TotalTokens == 0 || st.Halted || st.UncertainLockedTokens != 0 {
		t.Fatalf("late in-flight response must settle normally, halted=%v locked=%d entry=%+v", st.Halted, st.UncertainLockedTokens, entry)
	}
	if s.StopReason != "agent_arm_timeout" || s.InfraIncomplete || s.Requests != 1 || s.TotalTokens != entry.TotalTokens || s.ToolCalls != 0 {
		t.Fatalf("arm must be ITT timeout with settled usage and no post-deadline tools: %+v", s)
	}
	if bound := armTimeout + 30*time.Second; time.Duration(s.EffectiveTimeMs)*time.Millisecond >= bound {
		t.Fatalf("overrun %dms exceeds armTimeout+requestTimeout", s.EffectiveTimeMs)
	}
}

// Cause 3: the executor abandons an in-flight request (client request timeout). Billing is
// unknown, so the run fails closed even before the proxy books the entry; later arms send nothing.
func TestLifecycleITT_CanceledInFlightRequestFailsClosed(t *testing.T) {
	root, specs, mp := lcCorpus(t)
	spec := specs[0]
	var once sync.Once
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hold := false
		if isBranchTag(r.Header.Get("X-Exp-Tag")) {
			once.Do(func() { hold = true })
		}
		if hold {
			// Drain the body so the server notices the abandoned connection, then hold
			// the response until the caller gives up.
			_, _ = io.Copy(io.Discard, r.Body)
			select {
			case <-r.Context().Done():
				return
			case <-time.After(60 * time.Second):
			}
			t.Error("abandoned request was never canceled")
			return
		}
		mp.ServeHTTP(w, r)
	}))
	defer up.Close()
	proxy := lcProxy(t, up.URL, nil)
	srv := httptest.NewServer(proxy)
	defer srv.Close()
	res, err := executeOnePairedTask(context.Background(), &http.Client{Timeout: 3 * time.Second}, ExecutorConfig{
		CorpusRoot: root, ProxyBaseURL: srv.URL, Proxy: proxy, WorkRootDir: filepath.Join(t.TempDir(), "tasks"),
		Budget: DefaultStage1BudgetSpec(), RandomSeed: 20261203, SystemPrompt: DefaultSystemPrompt, ArmTimeoutOverride: 60 * time.Second,
	}, spec, Stage1ModelConfig(), ToolConfig{EnabledTools: StandardToolNames()}, map[string]string{"TZ": "UTC"}, time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	first := res.Arms[res.ArmOrder[0]]
	t.Logf("first(%s): stop=%s outcome=%s fail=%s; runHalt=%s", res.ArmOrder[0], first.StopReason, first.OutcomeCategory, first.FailureReason, res.RunHaltObserved)
	if first.StopReason != StopProviderRequestCanceled || first.OutcomeCategory != OutcomeProviderFailure || !first.InfraIncomplete {
		t.Fatalf("abandoned request must be provider_request_canceled infra, got %+v", first)
	}
	if res.RunHaltObserved != RunHaltProviderBillingUnconfirmed {
		t.Fatalf("billing-unknown cancel must halt the run, got %q", res.RunHaltObserved)
	}
	for _, arm := range res.ArmOrder[1:] {
		if a := res.Arms[arm]; a.StopReason != "run_stopped" || a.Requests != 0 || a.FailureReason != RunHaltProviderBillingUnconfirmed {
			t.Fatalf("%s must not spend after a billing-unknown cancel: %+v", arm, a)
		}
	}
	deadline := time.Now().Add(10 * time.Second)
	for !proxy.IsStopped() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if st := proxy.StateSnapshot(); !st.Halted || st.HaltReason != "UPSTREAM_TRANSPORT_ERROR_BILLING_UNCONFIRMED" {
		t.Fatalf("proxy must book the abandoned request as unconfirmed and halt: halted=%v reason=%s", st.Halted, st.HaltReason)
	}
}

// Cause 4: the upstream connection breaks after dispatch (billing unconfirmed). The whole run
// halts fail-closed; the halted task keeps its results and the 19 other tasks are listed.
func TestLifecycleITT_UnconfirmedBillingHaltsRunAndListsUnattemptedTasks(t *testing.T) {
	root, specs, mp := lcCorpus(t)
	var once sync.Once
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		broken := false
		if isBranchTag(r.Header.Get("X-Exp-Tag")) {
			once.Do(func() { broken = true })
		}
		if broken {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		mp.ServeHTTP(w, r)
	}))
	defer up.Close()
	rep := lcRunAll(t, root, lcProxy(t, up.URL, nil), 20261203)
	assertHaltedAfterFirstTask(t, rep, specs, RunHaltProviderBillingUnconfirmed)
	task := rep.Tasks[0]
	first := task.Arms[task.ArmOrder[0]]
	if first.StopReason != StopProviderBillingUnconfirmed || !rep.ProxyHalted || rep.ProxyUnconfirmedRequests != 1 {
		t.Fatalf("first arm stop=%s proxyHalted=%v unconfirmed=%d", first.StopReason, rep.ProxyHalted, rep.ProxyUnconfirmedRequests)
	}
	if len(rep.ArmsNotRun) != 2 || rep.ArmsNotRun[0].Reason != RunHaltProviderBillingUnconfirmed {
		t.Fatalf("the two arms after the halt must be listed as not run: %+v", rep.ArmsNotRun)
	}
	if rep.PrimaryContrast.TotalPairs != 1 || rep.PrimaryContrast.InfraIncompletePairs != 1 {
		t.Fatalf("statistics must cover only the attempted pair, as infra: %+v", rep.PrimaryContrast)
	}
}

// A genuine upstream 429 (usage reported, not the proxy's own refusal) stays an arm-local
// provider_failure: no run halt, sibling arms evaluated.
func TestLifecycleITT_RealUpstream429IsProviderFailure(t *testing.T) {
	root, specs, mp := lcCorpus(t)
	spec := specs[0]
	var once sync.Once
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limited := false
		if strings.Contains(r.Header.Get("X-Exp-Tag"), "/inject_hint/") {
			once.Do(func() { limited = true })
		}
		if limited {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"rate limited"},"usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}}`))
			return
		}
		mp.ServeHTTP(w, r)
	}))
	defer up.Close()
	proxy := lcProxy(t, up.URL, nil)
	srv := httptest.NewServer(proxy)
	defer srv.Close()
	res := opusLifecycleRunTask(t, ExecutorConfig{
		CorpusRoot: root, ProxyBaseURL: srv.URL, Proxy: proxy, WorkRootDir: filepath.Join(t.TempDir(), "tasks"),
		Budget: DefaultStage1BudgetSpec(), RandomSeed: 20261203, SystemPrompt: DefaultSystemPrompt, ArmTimeoutOverride: 60 * time.Second,
	}, spec)
	i := res.Arms[ArmInjectHint]
	t.Logf("inject: stop=%s outcome=%s fail=%s infra=%v; halted=%v runHalt=%q", i.StopReason, i.OutcomeCategory, i.FailureReason, i.InfraIncomplete, proxy.IsStopped(), res.RunHaltObserved)
	if i.StopReason != "provider_failure" || i.OutcomeCategory != OutcomeProviderFailure || !i.InfraIncomplete || i.FailureReason != "provider_rate_limited_http_429" {
		t.Fatalf("upstream 429 must stay provider_failure: %+v", i)
	}
	if proxy.IsStopped() || res.RunHaltObserved != "" {
		t.Fatalf("settled upstream 429 must not halt the run: halted=%v runHalt=%q", proxy.IsStopped(), res.RunHaltObserved)
	}
	if _, local := proxy.LocalDenialReason(spec.TaskID + "-inject_hint-s1"); local {
		t.Fatal("upstream 429 recorded as a proxy local denial")
	}
	for _, arm := range []string{ArmSilentControl, ArmPlaceboHint} {
		if a := res.Arms[arm]; a.InfraIncomplete || a.VerifierOutput == "" {
			t.Fatalf("%s not evaluated: %+v", arm, a)
		}
	}
}

// Cause 6: an active Owner stop mid-task halts the run with owner_stop; nothing is dropped silently.
func TestLifecycleITT_OwnerStopHaltsRunExplicitly(t *testing.T) {
	root, specs, mp := lcCorpus(t)
	var proxy atomic.Pointer[AdmissionProxy]
	var once sync.Once
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isBranchTag(r.Header.Get("X-Exp-Tag")) {
			once.Do(func() {
				if err := proxy.Load().Stop("owner_manual_halt"); err != nil {
					t.Errorf("Stop: %v", err)
				}
			})
		}
		mp.ServeHTTP(w, r)
	}))
	defer up.Close()
	p := lcProxy(t, up.URL, nil)
	proxy.Store(p)
	rep := lcRunAll(t, root, p, 20261203)
	assertHaltedAfterFirstTask(t, rep, specs, RunHaltOwnerStop)
	if !rep.ProxyHalted || rep.ProxyUnconfirmedRequests != 0 || len(rep.ArmsNotRun) != 2 {
		t.Fatalf("owner stop: halted=%v unconfirmed=%d armsNotRun=%+v", rep.ProxyHalted, rep.ProxyUnconfirmedRequests, rep.ArmsNotRun)
	}
}

// Cause 5: the ledger cannot be persisted (budget state untrusted) -> run halt budget_state_untrusted.
func TestLifecycleITT_BudgetStateUntrustedHaltsRun(t *testing.T) {
	root, specs, mp := lcCorpus(t)
	var failSync atomic.Bool
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isBranchTag(r.Header.Get("X-Exp-Tag")) {
			failSync.Store(true)
		}
		mp.ServeHTTP(w, r)
	}))
	defer up.Close()
	p := lcProxy(t, up.URL, func(c *ProxyConfig) {
		c.SyncHook = func(f *os.File) error {
			if failSync.Load() {
				return errors.New("injected fsync failure")
			}
			return f.Sync()
		}
	})
	rep := lcRunAll(t, root, p, 20261203)
	assertHaltedAfterFirstTask(t, rep, specs, RunHaltBudgetStateUntrusted)
	if !rep.ProxyHalted {
		t.Fatal("persistence failure must halt the proxy")
	}
}

// A run-level budget cap refusal is a budget stop: the executor does not keep running arms or
// tasks around it to complete ITT, even though the proxy itself is not halted.
func TestLifecycleITT_RunBudgetCapStopsRun(t *testing.T) {
	root, specs, mp := lcCorpus(t)
	up := httptest.NewServer(mp)
	defer up.Close()
	p := lcProxy(t, up.URL, func(c *ProxyConfig) {
		c.MaxRequests, c.RecoveryReserveRequests, c.PreforkMaxRequests, c.BranchMaxRequests = 6, 0, 0, 0
	})
	rep := lcRunAll(t, root, p, 20261203)
	assertHaltedAfterFirstTask(t, rep, specs, RunHaltBudgetCapReached)
	if rep.ProxyHalted || rep.ProxyTotalRequests != 6 {
		t.Fatalf("cap stop must be pre-dial with no halt: halted=%v requests=%d", rep.ProxyHalted, rep.ProxyTotalRequests)
	}
	var capped bool
	for _, a := range rep.Tasks[0].Arms {
		if a.StopReason == StopRunBudgetCapReached {
			capped = a.InfraIncomplete && a.FailureReason == "proxy_local_denial:REQUEST_BUDGET_EXHAUSTED"
		}
	}
	if !capped {
		t.Fatalf("no arm records the local cap refusal: %+v", rep.Tasks[0].Arms)
	}
}

// SNAPSHOT-03: every arm is restored before any arm runs; a restore failure spends no branch
// request and removes the slots already created.
func TestLifecycleITT_RestoreAllArmsBeforeRunning(t *testing.T) {
	root, specs, mp := lcCorpus(t)
	spec := specs[0]
	up := httptest.NewServer(mp)
	defer up.Close()
	proxy := lcProxy(t, up.URL, nil)
	srv := httptest.NewServer(proxy)
	defer srv.Close()
	work := filepath.Join(t.TempDir(), "tasks")
	if err := os.MkdirAll(filepath.Join(work, spec.TaskID), 0o755); err != nil {
		t.Fatal(err)
	}
	// The last slot cannot be created: its path is an existing regular file.
	if err := os.WriteFile(filepath.Join(work, spec.TaskID, "slot_2"), []byte("blocker"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := executeOnePairedTask(context.Background(), &http.Client{Timeout: 30 * time.Second}, ExecutorConfig{
		CorpusRoot: root, ProxyBaseURL: srv.URL, Proxy: proxy, WorkRootDir: work,
		Budget: DefaultStage1BudgetSpec(), RandomSeed: 20261203, SystemPrompt: DefaultSystemPrompt,
	}, spec, Stage1ModelConfig(), ToolConfig{EnabledTools: StandardToolNames()}, map[string]string{"TZ": "UTC"}, time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC))
	if err == nil {
		t.Fatal("expected restore failure")
	}
	for _, e := range proxy.StateSnapshot().Ledger {
		if e.Branch != "prefork" {
			t.Fatalf("branch request %s sent before all arms were restored", e.RequestID)
		}
	}
	for _, slot := range []string{"slot_0", "slot_1"} {
		if _, serr := os.Stat(filepath.Join(work, spec.TaskID, slot)); !os.IsNotExist(serr) {
			t.Fatalf("%s left behind after restore failure (stat: %v)", slot, serr)
		}
	}
}

// LIFECYCLE-04: only a completed, reconciled, unhalted run has no completion error.
func TestLifecycleITT_CompletionErrRejectsPartialRuns(t *testing.T) {
	done := PairedForkRunReport{RunStatus: RunStatusCompleted, CorpusTasks: 20, TotalTasksAttempted: 20, TasksReconciled: true}
	if err := done.CompletionErr(); err != nil {
		t.Fatalf("completed run: %v", err)
	}
	for name, r := range map[string]PairedForkRunReport{
		"budget_cap_not_halted": {RunStatus: RunStatusHaltedIncomplete, RunHaltReason: RunHaltBudgetCapReached, CorpusTasks: 20, TotalTasksAttempted: 1, TasksReconciled: true},
		"halted_last_task":      {RunStatus: RunStatusCompleted, CorpusTasks: 20, TotalTasksAttempted: 20, TasksReconciled: true, ProxyHalted: true},
		"unreconciled":          {RunStatus: RunStatusCompleted, CorpusTasks: 20, TotalTasksAttempted: 19},
	} {
		if err := r.CompletionErr(); !errors.Is(err, ErrRunIncomplete) {
			t.Errorf("%s: expected ErrRunIncomplete, got %v", name, err)
		}
	}
}
