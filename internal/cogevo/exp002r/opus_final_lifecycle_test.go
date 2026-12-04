package exp002r

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Opus final acceptance (slice LIFECYCLE). Offline only: every upstream is a loopback
// httptest server wrapping the deterministic MockProvider; no provider, no :18080.

func opusLifecycleProxy(t *testing.T, upstreamURL string, maxTokensPerBranch int64) *AdmissionProxy {
	t.Helper()
	budget := DefaultStage1BudgetSpec()
	p, err := NewLoopbackResearchMockAdmissionProxy(upstreamURL, filepath.Join(t.TempDir(), "proxy.json"), ProxyConfig{
		Stage: budget.Stage, MaxRequests: 1300, MaxRequestsPerTask: 85,
		PreforkMaxRequests: 250, BranchMaxRequests: 900, RecoveryReserveRequests: 150,
		MaxStepsPerBranch: 15, PreforkMaxSteps: 10, MaxRecoveryRetries: 2,
		MaxTokens: 12_000_000, MaxTokensPerBranch: maxTokensPerBranch,
		MaxCostUSD: 15.0, WorstCaseInputUSDPer1M: 0.56, WorstCaseOutputUSDPer1M: 0.84,
		MaxConcurrency: 2, RequestTimeout: 30 * time.Second,
		AllowedModel: FixedModelID, RejectLocalGatewayPort: true,
	})
	if err != nil {
		t.Fatalf("NewLoopbackResearchMockAdmissionProxy: %v", err)
	}
	return p
}

func opusLifecycleRunTask(t *testing.T, cfg ExecutorConfig, spec Stage1TaskSpec) PairedTaskResult {
	t.Helper()
	modelCfg := ModelConfig{Model: FixedModelID, Temperature: 0, Thinking: ThinkingDisabled, MaxOutputTokens: 2048}
	toolsCfg := ToolConfig{EnabledTools: StandardToolNames(), ForbiddenPaths: []string{"../", ".git/hooks", "verifiers/", "reference_patches/", "precedents_admin/"}}
	envWL := map[string]string{"LC_ALL": "C", "LANG": "C", "TZ": "UTC"}
	activeStart := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	res, err := executeOnePairedTask(context.Background(), &http.Client{Timeout: 30 * time.Second}, cfg, spec, modelCfg, toolsCfg, envWL, activeStart)
	if err != nil {
		t.Fatalf("executeOnePairedTask: %v", err)
	}
	return res
}

// seedWithFirstArm returns the smallest seed >= 1 whose PermuteArms order for taskID starts with arm.
func seedWithFirstArm(t *testing.T, taskID, arm string) int64 {
	t.Helper()
	for s := int64(1); s < 10_000; s++ {
		if PermuteArms(s, taskID)[0] == arm {
			return s
		}
	}
	t.Fatalf("no seed puts %s first for %s", arm, taskID)
	return 0
}

// deadlineStraddlingUpstream serves MockProvider, except that the FIRST silent_control
// branch request is answered only after the arm deadline has certainly elapsed
// (arrival happens after armStart, so arrival+armTimeout+margin > armStart+armTimeout).
// If the caller abandons the request first, the handler returns on its own context.
func deadlineStraddlingUpstream(mp *MockProvider, armTimeout time.Duration) *httptest.Server {
	var once sync.Once
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hold := false
		if strings.Contains(r.Header.Get("X-Exp-Tag"), "/silent_control/") {
			once.Do(func() { hold = true })
		}
		if hold {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(armTimeout + 500*time.Millisecond):
			}
		}
		mp.ServeHTTP(w, r)
	}))
}

// Red: an arm whose own deadline expires while ITS provider request is in flight must stay an
// ITT failure WITHOUT turning sibling arms of the same task into infra_incomplete. On the frozen
// candidate the executor cancels the in-flight request (armCtx, executor.go:799), the proxy books
// it as billing-unconfirmed and durably halts (proxy.go:500-508 -> meter_ledger.go:357-361), and
// every later arm stops with run_stopped (executor.go:791-797).
func TestOpusFinalLifecycle_Red_ArmDeadlineDuringInFlightRequestHaltsSiblingArms(t *testing.T) {
	corpusRoot := locateStage1CorpusRoot(t)
	_, specs, err := LoadStage1Corpus(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}
	spec := specs[0]
	mp, err := NewMockProvider(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}
	const armTimeout = 2 * time.Second
	up := deadlineStraddlingUpstream(mp, armTimeout)
	defer up.Close()
	proxy := opusLifecycleProxy(t, up.URL, 120_000)
	srv := httptest.NewServer(proxy)
	defer srv.Close()

	seed := seedWithFirstArm(t, spec.TaskID, ArmSilentControl)
	res := opusLifecycleRunTask(t, ExecutorConfig{
		CorpusRoot: corpusRoot, ProxyBaseURL: srv.URL, Proxy: proxy,
		WorkRootDir: filepath.Join(t.TempDir(), "tasks"), Budget: DefaultStage1BudgetSpec(),
		RandomSeed: seed, SystemPrompt: DefaultSystemPrompt, ArmTimeoutOverride: armTimeout,
	}, spec)
	if !res.EligibleForPairedAnalysis {
		t.Fatalf("precondition: expected eligible fork, got %s", res.ForkStatus)
	}
	s := res.Arms[ArmSilentControl]
	t.Logf("armOrder=%v seed=%d", res.ArmOrder, seed)
	t.Logf("silent: outcome=%s itt=%s infra=%v stop=%s fail=%s", s.OutcomeCategory, s.ITTDisposition, s.InfraIncomplete, s.StopReason, s.FailureReason)
	for _, arm := range []string{ArmInjectHint, ArmPlaceboHint} {
		a := res.Arms[arm]
		t.Logf("%s: outcome=%s itt=%s infra=%v stop=%s fail=%s requests=%d", arm, a.OutcomeCategory, a.ITTDisposition, a.InfraIncomplete, a.StopReason, a.FailureReason, a.Requests)
	}
	st := proxy.StateSnapshot()
	t.Logf("proxy: halted=%v reason=%s uncertainLockedTokens=%d primaryPair=%s placeboPair=%s", st.Halted, st.HaltReason, st.UncertainLockedTokens, res.PrimaryPairOutcome, res.PlaceboPairOutcome)

	// Precondition: the controlling event happened (silent arm hit its own deadline => ITT failure).
	if s.OutcomeCategory != OutcomeAgentArmTimeout || s.InfraIncomplete {
		t.Fatalf("precondition: silent_control must be agent_arm_timeout ITT, got %s infra=%v", s.OutcomeCategory, s.InfraIncomplete)
	}
	// Correct behavior: own-arm deadline must not halt the run nor drop sibling arms.
	var bad []string
	if st.Halted {
		bad = append(bad, "proxy durably halted by an arm-local deadline: "+st.HaltReason)
	}
	for _, arm := range []string{ArmInjectHint, ArmPlaceboHint} {
		if a := res.Arms[arm]; a.InfraIncomplete || a.StopReason == "run_stopped" {
			bad = append(bad, arm+" dropped as infra_incomplete ("+a.StopReason+"/"+a.FailureReason+")")
		}
	}
	if res.PrimaryPairOutcome == "infra_incomplete" {
		bad = append(bad, "primary pair excluded although silent_control is a pre-registered ITT failure")
	}
	if len(bad) > 0 {
		t.Fatalf("arm deadline coupled to global halt: %s", strings.Join(bad, "; "))
	}
}

// Holds (impact on the whole pilot): the same single event during task 1 must no longer end
// the 20-task run. Defect-pinning assertion inverted by OPUS-FINAL-LIFECYCLE-01/04 (it used to
// require err=nil, TotalTasksAttempted=1, ProxyHalted=true): the arm deadline is an arm-local
// ITT failure, every planned task is attempted, and the report reconciles all 20 tasks.
func TestOpusFinalLifecycle_Holds_ArmDeadlineHaltEndsWholePilotWithNilError(t *testing.T) {
	corpusRoot := locateStage1CorpusRoot(t)
	_, specs, err := LoadStage1Corpus(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}
	mp, err := NewMockProvider(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}
	const armTimeout = 2 * time.Second
	up := deadlineStraddlingUpstream(mp, armTimeout)
	defer up.Close()
	proxy := opusLifecycleProxy(t, up.URL, 120_000)
	srv := httptest.NewServer(proxy)
	defer srv.Close()

	rep, err := RunStage1PairedFork(context.Background(), ExecutorConfig{
		CorpusRoot: corpusRoot, ProxyBaseURL: srv.URL, Proxy: proxy,
		WorkRootDir: filepath.Join(t.TempDir(), "tasks"), Budget: DefaultStage1BudgetSpec(),
		RandomSeed: seedWithFirstArm(t, specs[0].TaskID, ArmSilentControl), ArmTimeoutOverride: armTimeout,
		FixedTimestamp: "2026-12-03T00:00:00Z",
	})
	t.Logf("err=%v corpusTasks=%d attempted=%d reportTasks=%d halted=%v reason=%s primary{total=%d infra=%d}",
		err, len(specs), rep.TotalTasksAttempted, len(rep.Tasks), rep.ProxyHalted, rep.ProxyHaltReason,
		rep.PrimaryContrast.TotalPairs, rep.PrimaryContrast.InfraIncompletePairs)
	if len(rep.Tasks) == 0 {
		t.Fatalf("no task attempted: err=%v status=%s halt=%s", err, rep.RunStatus, rep.RunHaltReason)
	}
	s := rep.Tasks[0].Arms[ArmSilentControl]
	t.Logf("runStatus=%s runHalt=%q notAttempted=%d armsNotRun=%d task0 silent=%s/%s infra=%v primaryPair=%s",
		rep.RunStatus, rep.RunHaltReason, len(rep.TasksNotAttempted), len(rep.ArmsNotRun), s.StopReason, s.OutcomeCategory, s.InfraIncomplete, rep.Tasks[0].PrimaryPairOutcome)
	if err != nil || rep.TotalTasksAttempted != 20 || rep.ProxyHalted || len(specs) != 20 ||
		rep.RunStatus != RunStatusCompleted || rep.CorpusTasks != 20 || len(rep.TasksNotAttempted) != 0 || !rep.TasksReconciled || rep.CompletionErr() != nil ||
		s.OutcomeCategory != OutcomeAgentArmTimeout || s.InfraIncomplete || rep.Tasks[0].PrimaryPairOutcome == "infra_incomplete" {
		t.Fatalf("arm deadline must not end the pilot; err=%v attempted=%d halted=%v status=%s", err, rep.TotalTasksAttempted, rep.ProxyHalted, rep.RunStatus)
	}
}

// Red: an arm that exhausts its pre-registered per-branch token cap is reported as a provider
// HTTP 429 (provider_failure, infra_incomplete) and never verified, unlike the equivalent
// step-cap exhaustion which is verified as ITT (executor.go:888 + 909-921 vs 801-819).
func TestOpusFinalLifecycle_Red_BranchTokenCapMisreportedAsProviderFailure(t *testing.T) {
	corpusRoot := locateStage1CorpusRoot(t)
	_, specs, err := LoadStage1Corpus(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}
	spec := specs[0]
	mp, err := NewMockProvider(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}
	up := httptest.NewServer(mp)
	defer up.Close()
	seed := int64(20261203)

	run := func(branchCap int64) (PairedTaskResult, ProxyState) {
		proxy := opusLifecycleProxy(t, up.URL, branchCap)
		srv := httptest.NewServer(proxy)
		defer srv.Close()
		res := opusLifecycleRunTask(t, ExecutorConfig{
			CorpusRoot: corpusRoot, ProxyBaseURL: srv.URL, Proxy: proxy,
			WorkRootDir: filepath.Join(t.TempDir(), "tasks"), Budget: DefaultStage1BudgetSpec(),
			RandomSeed: seed, SystemPrompt: DefaultSystemPrompt, ArmTimeoutOverride: 60 * time.Second,
		}, spec)
		return res, proxy.StateSnapshot()
	}
	// Calibration run (default cap): measure silent_control s1 settled tokens and s2 reservation.
	_, cal := run(120_000)
	var preforkRes, s1Settled, s1Res, s2Res int64
	for _, e := range cal.Ledger {
		switch {
		case e.Branch == "prefork":
			preforkRes = max(preforkRes, e.ReservedTokens)
		case e.Branch == ArmSilentControl && e.Step == 1:
			s1Settled, s1Res = e.TotalTokens, e.ReservedTokens
		case e.Branch == ArmSilentControl && e.Step == 2:
			s2Res = e.ReservedTokens
		}
	}
	branchCap := s1Settled + s2Res - 256 // step 2 cannot fit; step 1 and prefork do (checked below)
	if s2Res == 0 || branchCap < s1Res+256 || branchCap < preforkRes+256 {
		t.Fatalf("calibration unusable: prefork=%d s1res=%d s1settled=%d s2res=%d", preforkRes, s1Res, s1Settled, s2Res)
	}
	res, st := run(branchCap)
	s := res.Arms[ArmSilentControl]
	t.Logf("cap=%d prefork=%d s1res=%d s1settled=%d s2res=%d", branchCap, preforkRes, s1Res, s1Settled, s2Res)
	for _, arm := range res.ArmOrder {
		a := res.Arms[arm]
		t.Logf("%s: outcome=%s itt=%s infra=%v stop=%s fail=%s requests=%d verifierOutput=%q", arm, a.OutcomeCategory, a.ITTDisposition, a.InfraIncomplete, a.StopReason, a.FailureReason, a.Requests, a.VerifierOutput)
	}
	t.Logf("proxy halted=%v primaryPair=%s", st.Halted, res.PrimaryPairOutcome)
	if !res.EligibleForPairedAnalysis || s.Requests != 1 {
		t.Fatalf("precondition: expected fork and exactly one accepted silent_control request, got %s requests=%d", res.ForkStatus, s.Requests)
	}
	var bad []string
	if s.OutcomeCategory == OutcomeProviderFailure || strings.Contains(s.FailureReason, "provider_") {
		bad = append(bad, "local branch token cap reported as provider failure: "+s.FailureReason)
	}
	if s.InfraIncomplete || s.VerifierOutput == "" {
		bad = append(bad, "budget-exhausted arm dropped as infra_incomplete without verification (step-cap analogue is verified as ITT)")
	}
	if len(bad) > 0 {
		t.Fatalf("branch token cap lifecycle: %s", strings.Join(bad, "; "))
	}
}

// Holds: a domain failure with no matching precedent creates no arm directory and sends no
// branch request (executor.go:617-645).
func TestOpusFinalLifecycle_Holds_NoMatchedPrecedentNoArmsNoBranchRequests(t *testing.T) {
	corpusRoot := locateStage1CorpusRoot(t)
	_, specs, err := LoadStage1Corpus(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}
	spec := specs[0]
	spec.AccessiblePrecedents = append([]HistoricalPrecedent(nil), spec.AccessiblePrecedents...)
	for i := range spec.AccessiblePrecedents {
		spec.AccessiblePrecedents[i].Fenced = true
	}
	mp, err := NewMockProvider(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}
	up := httptest.NewServer(mp)
	defer up.Close()
	proxy := opusLifecycleProxy(t, up.URL, 120_000)
	srv := httptest.NewServer(proxy)
	defer srv.Close()
	work := filepath.Join(t.TempDir(), "tasks")
	res := opusLifecycleRunTask(t, ExecutorConfig{
		CorpusRoot: corpusRoot, ProxyBaseURL: srv.URL, Proxy: proxy, WorkRootDir: work,
		Budget: DefaultStage1BudgetSpec(), RandomSeed: 20261203, SystemPrompt: DefaultSystemPrompt,
	}, spec)
	st := proxy.StateSnapshot()
	branchReqs := 0
	for _, e := range st.Ledger {
		if e.Branch != "prefork" {
			branchReqs++
		}
	}
	slots, _ := filepath.Glob(filepath.Join(work, spec.TaskID, "slot_*"))
	t.Logf("forkStatus=%s reason=%s preforkReqs=%d ledger=%d branchReqs=%d mockHits=%d slots=%v arms=%d",
		res.ForkStatus, res.ForkTriggerReason, res.PreforkRequests, len(st.Ledger), branchReqs, mp.Hits(), slots, len(res.Arms))
	if res.ForkStatus != "unmatched_no_precedent" || res.EligibleForPairedAnalysis || branchReqs != 0 ||
		len(slots) != 0 || len(res.Arms) != 0 || int(mp.Hits()) != res.PreforkRequests {
		t.Fatalf("unmatched precedent must create zero arms and zero branch requests")
	}
}

// Holds: all three arms send byte-identical model config, tools schema and pre-fork prefix;
// the only difference is the single t* hint message (inject vs equal-byte placebo).
func TestOpusFinalLifecycle_Holds_ArmsShareConfigToolsAndPrefixExceptHint(t *testing.T) {
	corpusRoot := locateStage1CorpusRoot(t)
	_, specs, err := LoadStage1Corpus(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}
	spec := specs[0]
	mp, err := NewMockProvider(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	first := map[string]map[string]json.RawMessage{}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		parts := strings.Split(r.Header.Get("X-Exp-Tag"), "/")
		if len(parts) == 5 && parts[2] != "prefork" && parts[4] == "s1" {
			var obj map[string]json.RawMessage
			_ = json.Unmarshal(raw, &obj)
			mu.Lock()
			first[parts[2]] = obj
			mu.Unlock()
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		mp.ServeHTTP(w, r)
	}))
	defer up.Close()
	proxy := opusLifecycleProxy(t, up.URL, 120_000)
	srv := httptest.NewServer(proxy)
	defer srv.Close()
	res := opusLifecycleRunTask(t, ExecutorConfig{
		CorpusRoot: corpusRoot, ProxyBaseURL: srv.URL, Proxy: proxy,
		WorkRootDir: filepath.Join(t.TempDir(), "tasks"), Budget: DefaultStage1BudgetSpec(),
		RandomSeed: 20261203, SystemPrompt: DefaultSystemPrompt, ArmTimeoutOverride: 60 * time.Second,
	}, spec)
	if !res.EligibleForPairedAnalysis || len(first) != 3 {
		t.Fatalf("precondition: fork with three arms, got %s arms=%d", res.ForkStatus, len(first))
	}
	type msg struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	decode := func(arm string) []msg {
		var m []msg
		_ = json.Unmarshal(first[arm]["messages"], &m)
		return m
	}
	sMsgs, iMsgs, pMsgs := decode(ArmSilentControl), decode(ArmInjectHint), decode(ArmPlaceboHint)
	for _, k := range []string{"model", "tools", "temperature", "max_tokens", "thinking", "stream"} {
		a, b, c := string(first[ArmSilentControl][k]), string(first[ArmInjectHint][k]), string(first[ArmPlaceboHint][k])
		if a != b || a != c {
			t.Fatalf("field %q differs across arms", k)
		}
	}
	if len(iMsgs) != len(sMsgs)+1 || len(pMsgs) != len(sMsgs)+1 {
		t.Fatalf("expected exactly one extra hint message: s=%d i=%d p=%d", len(sMsgs), len(iMsgs), len(pMsgs))
	}
	for i := range sMsgs {
		if sMsgs[i] != iMsgs[i] || sMsgs[i] != pMsgs[i] {
			t.Fatalf("pre-fork prefix message %d differs across arms", i)
		}
	}
	ih, ph := iMsgs[len(iMsgs)-1], pMsgs[len(pMsgs)-1]
	t.Logf("tools=%d bytes identical; prefixMsgs=%d; inject(%s,%dB)=%q", len(first[ArmSilentControl]["tools"]), len(sMsgs), ih.Role, len(ih.Content), ih.Content)
	t.Logf("placebo(%s,%dB)=%q", ph.Role, len(ph.Content), ph.Content)
	if ih.Role != ph.Role || len(ih.Content) != len(ph.Content) {
		t.Fatalf("hint channel role/bytes differ")
	}
	if !strings.Contains(string(first[ArmSilentControl]["tools"]), `"recall"`) {
		t.Fatalf("active recall tool missing from shared tool list")
	}
	// Arm order: across the frozen 20-task corpus every arm occupies every slot position at least once.
	pos := map[string]map[int]int{}
	for _, sp := range specs {
		for i, a := range PermuteArms(20261203, sp.TaskID) {
			if pos[a] == nil {
				pos[a] = map[int]int{}
			}
			pos[a][i]++
		}
	}
	t.Logf("arm position counts over 20 tasks (seed 20261203): %v", pos)
	for _, a := range []string{ArmSilentControl, ArmInjectHint, ArmPlaceboHint} {
		if len(pos[a]) != 3 {
			t.Fatalf("arm %s never occupies some position: %v", a, pos[a])
		}
	}
}
