package exp002r

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDeepSeekStage1BSubsetDescribeAndCorpusOrder(t *testing.T) {
	corpusRoot := locateStage1CorpusRoot(t)

	var buf bytes.Buffer
	if err := DescribeDeepSeekStage1BSubset(&buf, corpusRoot); err != nil {
		t.Fatalf("DescribeDeepSeekStage1BSubset: %v", err)
	}
	var desc struct {
		Schema                  string              `json:"schema"`
		ExperimentIdentity      string              `json:"experiment_identity"`
		Cohort                  string              `json:"cohort"`
		ForkProtocol            string              `json:"fork_protocol"`
		SubsetOnlyNotFullRun    bool                `json:"subset_only_not_full_formal_run"`
		StatisticalClaimAllowed bool                `json:"statistical_claim_allowed"`
		CorpusFilesVerified     int                 `json:"corpus_files_verified"`
		TaskIDs                 []string            `json:"task_ids"`
		TaskIDsSHA256           string              `json:"task_ids_sha256"`
		EligibleTasks           int                 `json:"eligible_tasks"`
		NegativeControlTasks    int                 `json:"negative_control_tasks"`
		ArchetypeCounts         map[string]int      `json:"archetype_counts"`
		FrozenArmOrders         map[string][]string `json:"frozen_arm_orders"`
		RandomSeed              int64               `json:"random_seed"`
		MaxRequests             int                 `json:"max_requests"`
		PreforkMaxSteps         int                 `json:"prefork_max_steps"`
		MaxStepsPerBranch       int                 `json:"max_steps_per_branch"`
	}
	if err := json.Unmarshal(buf.Bytes(), &desc); err != nil {
		t.Fatalf("decode describe output: %v", err)
	}
	if desc.Schema != deepseekStage1BSubsetApprovalSchema ||
		desc.ExperimentIdentity != DeepSeekStage1BSubsetExperimentIdentity ||
		desc.Cohort != DeepSeekStage1BSubsetCohort ||
		desc.ForkProtocol != ForkProtocolStage1BBaselineT0 ||
		!desc.SubsetOnlyNotFullRun ||
		desc.StatisticalClaimAllowed ||
		desc.CorpusFilesVerified != 123 ||
		desc.EligibleTasks != 9 ||
		desc.NegativeControlTasks != 3 ||
		desc.MaxRequests != 405 ||
		desc.PreforkMaxSteps != 0 ||
		desc.MaxStepsPerBranch != 15 ||
		desc.RandomSeed != deepseekStage1BSeed {
		t.Fatalf("unexpected subset describe metadata: %+v", desc)
	}
	wantIDs := DefaultRemainingRiskCohortTaskIDs()
	if !slices.Equal(desc.TaskIDs, wantIDs) {
		t.Fatalf("task_ids mismatch: got %v want %v", desc.TaskIDs, wantIDs)
	}
	wantSHA, err := canonicalTaskIDsSHA256(wantIDs)
	if err != nil || desc.TaskIDsSHA256 != wantSHA {
		t.Fatalf("task_ids_sha256 mismatch: got %q want %q", desc.TaskIDsSHA256, wantSHA)
	}
	if desc.ArchetypeCounts[string(ArchetypeSimilarDifferent)] != 2 ||
		desc.ArchetypeCounts[string(ArchetypeStaleObsolete)] != 4 ||
		desc.ArchetypeCounts[string(ArchetypeNoRelevant)] != 3 ||
		desc.ArchetypeCounts[string(ArchetypeMisleadingPoisoned)] != 3 {
		t.Fatalf("unexpected archetype counts: %+v", desc.ArchetypeCounts)
	}
	for _, tid := range wantIDs {
		wantOrder := PermuteArms(deepseekStage1BSeed, tid)
		if !slices.Equal(desc.FrozenArmOrders[tid], wantOrder) {
			t.Fatalf("task %s arm order mismatch: got %v want %v", tid, desc.FrozenArmOrders[tid], wantOrder)
		}
	}

	// Negative cases for LoadFrozenStage1Subset.
	allIDs := make([]string, 0, 20)
	for i := 1; i <= 20; i++ {
		allIDs = append(allIDs, "S1-"+string([]byte{byte('0' + i/10), byte('0' + i%10)}))
	}
	badCases := [][]string{
		nil,
		{},
		allIDs,
		{"S1-01", "S1-09"},
		{"S1-08", "S1-09"},
		{"S1-09", "S1-09"},
		{"S1-99"},
		{"S1-10", "S1-09"},
		{"S1-15", "S1-16", "S1-17"},
	}
	for i, tc := range badCases {
		if _, _, _, _, err := LoadFrozenStage1Subset(corpusRoot, tc); err == nil {
			t.Fatalf("case %d (%v): expected LoadFrozenStage1Subset error, got nil", i, tc)
		}
	}

	// Sol P2 regression: modifying a corpus file AND updating its MANIFEST.sha256
	// entry still has 123 self-consistent files, yet MUST be rejected by BOTH
	// DescribeDeepSeekStage1BSubset and LoadFrozenStage1Subset because it does
	// not match the canonical frozen corpus manifest SHA-256.
	tamperedRoot := filepath.Join(t.TempDir(), "tampered-corpus")
	if err := os.CopyFS(tamperedRoot, os.DirFS(corpusRoot)); err != nil {
		t.Fatalf("CopyFS corpus: %v", err)
	}
	targetRel := filepath.Join("tasks", "S1-09", "spec.json")
	targetPath := filepath.Join(tamperedRoot, targetRel)
	origBytes, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	modBytes := append(origBytes, '\n')
	if err := os.WriteFile(targetPath, modBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(tamperedRoot, "MANIFEST.sha256")
	manifestBytes, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	oldHex := sha256Hex(origBytes)
	newHex := sha256Hex(modBytes)
	updatedManifest := strings.Replace(string(manifestBytes), oldHex+"  "+filepath.ToSlash(targetRel), newHex+"  "+filepath.ToSlash(targetRel), 1)
	if updatedManifest == string(manifestBytes) {
		t.Fatalf("failed to update manifest entry for %s", targetRel)
	}
	if err := os.WriteFile(manifestPath, []byte(updatedManifest), 0o644); err != nil {
		t.Fatal(err)
	}
	// Confirm VerifyCorpusManifest itself still passes with 123 files on the reminted corpus...
	if n, err := VerifyCorpusManifest(tamperedRoot); err != nil || n != 123 {
		t.Fatalf("expected reminted tampered corpus to pass VerifyCorpusManifest(123), got n=%d err=%v", n, err)
	}
	// ...yet BOTH DescribeDeepSeekStage1BSubset and LoadFrozenStage1Subset MUST reject it.
	var tamperedBuf bytes.Buffer
	if err := DescribeDeepSeekStage1BSubset(&tamperedBuf, tamperedRoot); err == nil {
		t.Fatalf("DescribeDeepSeekStage1BSubset MUST reject reminted non-canonical corpus")
	}
	if _, _, _, _, err := LoadFrozenStage1Subset(tamperedRoot, wantIDs); err == nil {
		t.Fatalf("LoadFrozenStage1Subset MUST reject reminted non-canonical corpus")
	}
}

func writeTestPreflightPass(t *testing.T, preflightRoot, authID, endpoint, model, binSHA string, reserveCents [2]int64, budgetCents int64, tok1, tok2 int64, now time.Time) {
	t.Helper()
	dir := filepath.Join(preflightRoot, sha256Hex([]byte(authID)))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	app := deepseekPreflightApproval{
		Schema:                  deepseekPreflightApprovalSchema,
		AuthorizationID:         authID,
		RiskAcceptance:          haikuRiskAcceptance,
		ExecutableSHA256:        binSHA,
		Endpoint:                endpoint,
		ExpectedResponseModel:   model,
		IssuedAt:                now.Add(-time.Hour),
		ExpiresAt:               now.Add(time.Hour),
		BudgetUSDCents:          budgetCents,
		ReserveUSDCents:         reserveCents,
		ObservedInputStopTokens: [2]int64{4096, 4096},
	}
	writeTestJSON(t, filepath.Join(dir, "claim.json"), struct {
		Approval deepseekPreflightApproval `json:"approval"`
	}{Approval: app})
	writeTestJSON(t, filepath.Join(dir, "terminal.json"), map[string]any{
		"verdict": deepseekPreflightVerdictPassNoEcho,
	})
	mkReceipt := func(slot string, total int64, finish string, toolCalls int) deepseekPreflightReceipt {
		prompt := total - 20
		comp := int64(20)
		wt := total
		return deepseekPreflightReceipt{
			RequestID:     "pf-" + slot,
			Check:         "OK",
			HTTPStatus:    http.StatusOK,
			UsedSSE:       true,
			FinishReason:  finish,
			ToolCallCount: toolCalls,
			Usage: &DeepSeekPreflightUsage{
				Prompt:        prompt,
				Completion:    comp,
				ComputedTotal: total,
				Total:         total,
				WireTotal:     &wt,
			},
		}
	}
	writeTestJSON(t, filepath.Join(dir, "1-result.json"), mkReceipt("1", tok1, "tool_calls", 1))
	writeTestJSON(t, filepath.Join(dir, "2-result.json"), mkReceipt("2", tok2, "stop", 0))
}

func writeTestCanaryPass(t *testing.T, canaryRoot, canaryID, preflightID, endpoint, model, binSHA string, now time.Time) {
	t.Helper()
	dir := filepath.Join(canaryRoot, sha256Hex([]byte(canaryID)))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	app := deepseekStage1BCanaryApproval{
		Schema:                   deepseekStage1BCanaryApprovalSchema,
		AuthorizationID:          canaryID,
		RiskAcceptance:           haikuRiskAcceptance,
		ExecutableSHA256:         binSHA,
		Endpoint:                 endpoint,
		ExpectedResponseModel:    model,
		PreflightAuthorizationID: preflightID,
		IssuedAt:                 now.Add(-time.Hour),
		ExpiresAt:                now.Add(time.Hour),
	}
	writeTestJSON(t, filepath.Join(dir, "claim.json"), struct {
		Approval deepseekStage1BCanaryApproval `json:"approval"`
	}{Approval: app})
	writeTestJSON(t, filepath.Join(dir, "terminal.json"), map[string]any{
		"verdict": CanaryVerdictFullChainPass,
	})
}

func writeTestJSON(t *testing.T, path string, v any) {
	t.Helper()
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

type testParentStage1BFixture struct {
	root           string
	parentRoot     string
	preflightRoot  string
	canaryRoot     string
	parentDir      string
	parentAuthID   string
	parentBinSHA   string
	parentPFID     string
	parentCanaryID string
	activePFID     string
	activeBinSHA   string
	corpusManifest string
	endpoint       string
	now            time.Time
}

func setupTestParentStage1BFixture(t *testing.T, corpusRoot, endpoint string) testParentStage1BFixture {
	t.Helper()
	now := time.Now().UTC()
	base := t.TempDir()
	root := filepath.Join(base, "subset")
	parentRoot := filepath.Join(base, "parent")
	preflightRoot := filepath.Join(base, "preflight")
	canaryRoot := filepath.Join(base, "canary")
	for _, d := range []string{root, parentRoot, preflightRoot, canaryRoot} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	manifestRaw, err := os.ReadFile(filepath.Join(corpusRoot, "MANIFEST.sha256"))
	if err != nil {
		t.Fatal(err)
	}
	manifestSHA := sha256Hex(manifestRaw)
	activeBinSHA, err := preflightExecutableSHA256()
	if err != nil {
		t.Fatal(err)
	}
	parentBinSHA := strings.Repeat("a", 64)
	parentAuthID := "owner-parent-stage1b-01"
	parentPFID := "owner-parent-pf-01"
	parentCanaryID := "owner-parent-canary-01"
	activePFID := "owner-active-pf-02"

	writeTestPreflightPass(t, preflightRoot, parentPFID, endpoint, deepseekPreflightModel, parentBinSHA, [2]int64{10, 10}, 20, 400, 500, now)
	writeTestCanaryPass(t, canaryRoot, parentCanaryID, parentPFID, endpoint, deepseekPreflightModel, parentBinSHA, now)
	writeTestPreflightPass(t, preflightRoot, activePFID, endpoint, deepseekPreflightModel, activeBinSHA, [2]int64{10, 10}, 20, 500, 600, now)

	parentDir := filepath.Join(parentRoot, sha256Hex([]byte(parentAuthID)))
	if err := os.MkdirAll(filepath.Join(parentDir, "ledger"), 0o700); err != nil {
		t.Fatal(err)
	}
	parentApp := deepseekStage1BApproval{
		Schema:                   deepseekStage1BApprovalSchema,
		AuthorizationID:          parentAuthID,
		RiskAcceptance:           haikuRiskAcceptance,
		ExecutableSHA256:         parentBinSHA,
		Endpoint:                 endpoint,
		ExpectedResponseModel:    deepseekPreflightModel,
		CorpusManifestSHA256:     manifestSHA,
		PreflightAuthorizationID: parentPFID,
		CanaryAuthorizationID:    parentCanaryID,
		IssuedAt:                 now.Add(-2 * time.Hour),
		ExpiresAt:                now.Add(2 * time.Hour),
		MaxRequests:              765,
		MaxTokens:                20_000_000,
		MaxTokensPerBranch:       600_000,
		MaxCostUSD:               15.00,
		WorstCaseInputUSDPer1M:   0.56,
		WorstCaseOutputUSDPer1M:  0.84,
	}
	writeTestJSON(t, filepath.Join(parentDir, "claim.json"), struct {
		Approval deepseekStage1BApproval `json:"approval"`
	}{Approval: parentApp})
	writeTestJSON(t, filepath.Join(parentDir, "terminal.json"), map[string]any{
		"verdict":           "STOPPED",
		"run_status":        RunStatusHaltedIncomplete,
		"fork_protocol":     ForkProtocolStage1BBaselineT0,
		"proxy_halted":      true,
		"proxy_halt_reason": "unexpected EOF",
	})

	attempted := make([]PairedTaskResult, 0, 8)
	for i := 1; i <= 8; i++ {
		attempted = append(attempted, PairedTaskResult{
			TaskID: "S1-0" + string([]byte{byte('0' + i)}),
		})
	}
	notAttempted := make([]TaskNotAttempted, 0, 12)
	for _, tid := range DefaultRemainingRiskCohortTaskIDs() {
		notAttempted = append(notAttempted, TaskNotAttempted{TaskID: tid, Reason: "halted_before_start"})
	}
	parentRep := PairedForkRunReport{
		ForkProtocol:        ForkProtocolStage1BBaselineT0,
		CorpusTasks:         20,
		RandomSeed:          deepseekStage1BSeed,
		RunStatus:           RunStatusHaltedIncomplete,
		RunHaltReason:       "provider_billing_unconfirmed",
		TotalTasksAttempted: len(attempted),
		Tasks:               attempted,
		TasksNotAttempted:   notAttempted,
	}
	writeTestJSON(t, filepath.Join(parentDir, "report.json"), parentRep)

	// Build a valid ProxyState ledger with 1 settled request on S1-01 and 1
	// uncertain locked request on S1-08 (40,639 uncertain tokens).
	tariff, err := newLocalTariff(15.00, 0.56, 0.84)
	if err != nil {
		t.Fatal(err)
	}
	meter := MeterContract{
		Version:             deepseekLiveMeter,
		Model:               deepseekPreflightModel,
		Route:               deepseekPreflightRoute,
		InputPicosPerToken:  tariff.input,
		OutputPicosPerToken: tariff.output,
		ExtraTokenMax:       deepseekExtraReserveMax,
	}
	st := newProxyState(ProxyConfig{
		RunID:                   "exp002r-parent-test",
		Stage:                   "paired_fork_pilot_stage1b_t0",
		MaxRequests:             765,
		PreforkMaxRequests:      0,
		BranchMaxRequests:       765,
		MaxRequestsPerTask:      45,
		RecoveryReserveRequests: 0,
		MaxStepsPerBranch:       15,
		PreforkMaxSteps:         0,
		MaxRecoveryRetries:      0,
		MaxConcurrency:          1,
		RequestTimeout:          120 * time.Second,
		MaxTokens:               20_000_000,
		MaxTokensPerBranch:      600_000,
		WorstCaseInputUSDPer1M:  0.56,
		WorstCaseOutputUSDPer1M: 0.84,
	}, meter, endpoint, tariff.cap)
	st.AuthorizationRefSHA256 = sha256Hex([]byte(parentAuthID))

	// Entry 1: S1-01 settled (prompt=600000, comp=54949, total=654949).
	b1 := TokenBounds{Input: 610_000, Output: 60_000, Extra: deepseekExtraReserveMax}
	resTok1, _ := sumTokens(b1.Input, b1.Output, b1.Extra)
	resCost1, _ := meter.cost(b1.Input, b1.Output, b1.Extra)
	obs1 := ProviderUsage{Prompt: 600_000, Completion: 54_949, Total: 654_949}
	obsCost1, _ := meter.cost(obs1.Prompt, obs1.Completion, obs1.Extra)
	e1 := LedgerEntry{
		Seq:                 1,
		TimestampUTC:        now.Format(time.RFC3339Nano),
		RequestID:           "S1-01-silent_control-s1",
		ExpTag:              "exp002r/paired_fork_pilot_stage1b_t0/silent_control/S1-01/s1",
		Stage:               "paired_fork_pilot_stage1b_t0",
		Branch:              ArmSilentControl,
		TaskID:              "S1-01",
		Step:                1,
		Model:               deepseekPreflightModel,
		Status:              ledgerCompleted,
		UpstreamStatus:      http.StatusOK,
		Bounds:              b1,
		ReservedTokens:      resTok1,
		ReservedCostPicos:   resCost1,
		ReservedCostUSD:     dollars(resCost1),
		ObservedUsage:       &obs1,
		ObservedCostPicos:   &obsCost1,
		PromptTokens:        obs1.Prompt,
		CompletionTokens:    obs1.Completion,
		TotalTokens:         obs1.Total,
		SettledEstCostPicos: obsCost1,
		SettledEstCostUSD:   dollars(obsCost1),
	}
	st.addReservation(e1)
	st.moveReservation(e1)
	st.Ledger = append(st.Ledger, e1)

	// Entry 2: S1-08 uncertain halted (bounds input=16063, output=8192, extra=16384 -> total reserved=40,639).
	b2 := TokenBounds{Input: 16_063, Output: 8_192, Extra: deepseekExtraReserveMax}
	resTok2, _ := sumTokens(b2.Input, b2.Output, b2.Extra)
	resCost2, _ := meter.cost(b2.Input, b2.Output, b2.Extra)
	e2 := LedgerEntry{
		Seq:               2,
		TimestampUTC:      now.Format(time.RFC3339Nano),
		RequestID:         "S1-08-placebo_hint-s6",
		ExpTag:            "exp002r/paired_fork_pilot_stage1b_t0/placebo_hint/S1-08/s1",
		Stage:             "paired_fork_pilot_stage1b_t0",
		Branch:            ArmPlaceboHint,
		TaskID:            "S1-08",
		Step:              1,
		Model:             deepseekPreflightModel,
		Status:            ledgerUncertain,
		Bounds:            b2,
		ReservedTokens:    resTok2,
		ReservedCostPicos: resCost2,
		ReservedCostUSD:   dollars(resCost2),
		HaltNote:          "unexpected EOF",
	}
	st.addReservation(e2)
	st.moveReservation(e2)
	st.Ledger = append(st.Ledger, e2)
	st.Halted = true
	st.HaltReason = "unexpected EOF"
	sum, err := computeStateChecksum(st)
	if err != nil {
		t.Fatal(err)
	}
	st.StateChecksumSHA256 = sum
	writeTestJSON(t, filepath.Join(parentDir, "ledger", "state.json"), st)

	return testParentStage1BFixture{
		root:           root,
		parentRoot:     parentRoot,
		preflightRoot:  preflightRoot,
		canaryRoot:     canaryRoot,
		parentDir:      parentDir,
		parentAuthID:   parentAuthID,
		parentBinSHA:   parentBinSHA,
		parentPFID:     parentPFID,
		parentCanaryID: parentCanaryID,
		activePFID:     activePFID,
		activeBinSHA:   activeBinSHA,
		corpusManifest: manifestSHA,
		endpoint:       endpoint,
		now:            now,
	}
}

func TestDeepSeekStage1BSubsetGatesBudgetIsolationAndEndToEnd(t *testing.T) {
	const testCred = "sk-deepseek-subset-secret-0123456789abcdef"
	corpusRoot := locateStage1CorpusRoot(t)

	var serverCalls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverCalls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		_, _ = io.WriteString(w, strings.Join([]string{
			sseEvent(`{"id":"sub1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"Done inspecting."},"finish_reason":null}]}`),
			sseEvent(`{"id":"sub1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`),
			sseEvent(`{"id":"sub1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":120,"completion_tokens":10,"total_tokens":130,"prompt_tokens_details":{"cached_tokens":64},"completion_tokens_details":{"reasoning_tokens":4}}}`),
			sseEvent(`[DONE]`),
		}, ""))
	}))
	defer srv.Close()

	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	endpoint := srv.URL + deepseekPreflightRoute

	makeRunner := func(fx testParentStage1BFixture) deepseekStage1BSubset {
		return deepseekStage1BSubset{
			root:          fx.root,
			parentRoot:    fx.parentRoot,
			preflightRoot: fx.preflightRoot,
			canaryRoot:    fx.canaryRoot,
			now:           func() time.Time { return fx.now },
			key:           func() string { return testCred },
			roots:         roots,
			record:        writeExclusiveRecord,
		}
	}

	makeApproval := func(fx testParentStage1BFixture, authID string, taskIDs []string, maxReqs int, maxTokens int64, maxCostUSD float64) deepseekStage1BSubsetApproval {
		sha, err := canonicalTaskIDsSHA256(taskIDs)
		if err != nil {
			t.Fatal(err)
		}
		return deepseekStage1BSubsetApproval{
			Schema:                         deepseekStage1BSubsetApprovalSchema,
			ExperimentIdentity:             DeepSeekStage1BSubsetExperimentIdentity,
			AuthorizationID:                authID,
			RiskAcceptance:                 haikuRiskAcceptance,
			ExecutableSHA256:               fx.activeBinSHA,
			Endpoint:                       fx.endpoint,
			ExpectedResponseModel:          deepseekPreflightModel,
			CorpusManifestSHA256:           fx.corpusManifest,
			TaskIDs:                        taskIDs,
			TaskIDsSHA256:                  sha,
			ParentAuthorizationID:          fx.parentAuthID,
			ParentExecutableSHA256:         fx.parentBinSHA,
			ParentPreflightAuthorizationID: fx.parentPFID,
			ParentCanaryAuthorizationID:    fx.parentCanaryID,
			PreflightAuthorizationID:       fx.activePFID,
			IssuedAt:                       fx.now.Add(-5 * time.Minute),
			ExpiresAt:                      fx.now.Add(2 * time.Hour),
			MaxRequests:                    maxReqs,
			MaxTokens:                      maxTokens,
			MaxTokensPerBranch:             600_000,
			MaxCostUSD:                     maxCostUSD,
			WorstCaseInputUSDPer1M:         0.56,
			WorstCaseOutputUSDPer1M:        0.84,
		}
	}

	t.Run("rejects_parent_attempted_task_duplicate", func(t *testing.T) {
		fx := setupTestParentStage1BFixture(t, corpusRoot, endpoint)
		app := makeApproval(fx, "owner-subset-dup-01", []string{"S1-08", "S1-09"}, 90, 1_000_000, 1.00)
		writeTestJSON(t, filepath.Join(fx.root, "approval.json"), app)
		if _, err := makeRunner(fx).run(context.Background(), corpusRoot); !errors.Is(err, ErrDeepSeekSubsetDuplicateTask) {
			t.Fatalf("expected ErrDeepSeekSubsetDuplicateTask, got %v", err)
		}
		if serverCalls.Load() != 0 {
			t.Fatalf("expected 0 network calls, got %d", serverCalls.Load())
		}
	})

	t.Run("rejects_s1_01_to_s1_08_even_when_parent_report_swaps_them", func(t *testing.T) {
		fx := setupTestParentStage1BFixture(t, corpusRoot, endpoint)
		// Swap S1-02 and S1-09 in parent report.json so S1-02 looks unattempted in report
		// and does not appear in the 2-entry fixture ledger (S1-01, S1-08).
		repPath := filepath.Join(fx.parentDir, "report.json")
		var parentRep PairedForkRunReport
		rb, err := os.ReadFile(repPath)
		if err != nil || json.Unmarshal(rb, &parentRep) != nil {
			t.Fatalf("read parent report: %v", err)
		}
		parentRep.Tasks[1].TaskID = "S1-09"
		parentRep.TasksNotAttempted[0].TaskID = "S1-02"
		writeTestJSON(t, repPath, parentRep)

		app := makeApproval(fx, "owner-subset-swap-01", []string{"S1-02", "S1-10"}, 90, 1_000_000, 1.00)
		writeTestJSON(t, filepath.Join(fx.root, "approval.json"), app)
		if _, err := makeRunner(fx).run(context.Background(), corpusRoot); !errors.Is(err, ErrDeepSeekSubsetDuplicateTask) {
			t.Fatalf("expected ErrDeepSeekSubsetDuplicateTask for S1-02 despite swapped parent report, got %v", err)
		}
	})

	t.Run("rejects_unfinished_parent_ledger_transaction_artifacts", func(t *testing.T) {
		for _, suffix := range []string{".pending", ".tmp"} {
			fx := setupTestParentStage1BFixture(t, corpusRoot, endpoint)
			artifact := filepath.Join(fx.parentDir, "ledger", "state.json"+suffix)
			if suffix == ".pending" {
				if err := os.Mkdir(artifact, 0o700); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.WriteFile(artifact, []byte("{}"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			app := makeApproval(fx, "owner-subset-tx-"+strings.TrimPrefix(suffix, "."), []string{"S1-09", "S1-15"}, 45, 1_000_000, 1.00)
			writeTestJSON(t, filepath.Join(fx.root, "approval.json"), app)
			if _, err := makeRunner(fx).run(context.Background(), corpusRoot); !errors.Is(err, ErrDeepSeekSubsetParentInvalid) {
				t.Fatalf("suffix %s: expected ErrDeepSeekSubsetParentInvalid, got %v", suffix, err)
			}
		}
	})

	t.Run("rejects_task_present_in_parent_ledger", func(t *testing.T) {
		fx := setupTestParentStage1BFixture(t, corpusRoot, endpoint)
		// Add S1-09 to parent ledger even though parent report lists S1-09 in tasksNotAttempted.
		stPath := filepath.Join(fx.parentDir, "ledger", "state.json")
		st, err := readProxyState(stPath)
		if err != nil {
			t.Fatal(err)
		}
		oldKey := st.Ledger[0].branchKey()
		st.Ledger[0].TaskID = "S1-09"
		st.Ledger[0].ExpTag = "exp002r/paired_fork_pilot_stage1b_t0/silent_control/S1-09/s1"
		newKey := st.Ledger[0].branchKey()
		delete(st.TaskRequests, "S1-01")
		st.TaskRequests["S1-09"] = 1
		delete(st.BranchSteps, oldKey)
		st.BranchSteps[newKey] = 1
		delete(st.BranchTokens, oldKey)
		st.BranchTokens[newKey] = 654_949
		sum, err := computeStateChecksum(st)
		if err != nil {
			t.Fatal(err)
		}
		st.StateChecksumSHA256 = sum
		writeTestJSON(t, stPath, st)

		app := makeApproval(fx, "owner-subset-ledger-dup-01", []string{"S1-09", "S1-15"}, 45, 1_000_000, 1.00)
		writeTestJSON(t, filepath.Join(fx.root, "approval.json"), app)
		if _, err := makeRunner(fx).run(context.Background(), corpusRoot); !errors.Is(err, ErrDeepSeekSubsetDuplicateTask) {
			t.Fatalf("expected ErrDeepSeekSubsetDuplicateTask from parent ledger check, got %v", err)
		}
	})

	t.Run("rejects_completed_parent_and_tampered_ledger", func(t *testing.T) {
		fx1 := setupTestParentStage1BFixture(t, corpusRoot, endpoint)
		writeTestJSON(t, filepath.Join(fx1.parentDir, "terminal.json"), map[string]any{
			"verdict":    "STAGE1B_COMPLETED",
			"run_status": RunStatusCompleted,
		})
		app1 := makeApproval(fx1, "owner-subset-done-01", []string{"S1-09", "S1-15"}, 45, 1_000_000, 1.00)
		writeTestJSON(t, filepath.Join(fx1.root, "approval.json"), app1)
		if _, err := makeRunner(fx1).run(context.Background(), corpusRoot); !errors.Is(err, ErrDeepSeekSubsetParentInvalid) {
			t.Fatalf("expected ErrDeepSeekSubsetParentInvalid on completed parent, got %v", err)
		}

		fx2 := setupTestParentStage1BFixture(t, corpusRoot, endpoint)
		stPath := filepath.Join(fx2.parentDir, "ledger", "state.json")
		st, err := readProxyState(stPath)
		if err != nil {
			t.Fatal(err)
		}
		st.TotalTokens = 1 // tamper total_tokens so validLedger fails
		writeTestJSON(t, stPath, st)
		app2 := makeApproval(fx2, "owner-subset-tamper-01", []string{"S1-09", "S1-15"}, 45, 1_000_000, 1.00)
		writeTestJSON(t, filepath.Join(fx2.root, "approval.json"), app2)
		if _, err := makeRunner(fx2).run(context.Background(), corpusRoot); !errors.Is(err, ErrDeepSeekSubsetParentInvalid) {
			t.Fatalf("expected ErrDeepSeekSubsetParentInvalid on tampered parent ledger, got %v", err)
		}
	})

	t.Run("rejects_missing_active_binary_preflight", func(t *testing.T) {
		fx := setupTestParentStage1BFixture(t, corpusRoot, endpoint)
		app := makeApproval(fx, "owner-subset-nopf-01", []string{"S1-09", "S1-15"}, 45, 1_000_000, 1.00)
		app.PreflightAuthorizationID = "owner-nonexistent-pf-99"
		writeTestJSON(t, filepath.Join(fx.root, "approval.json"), app)
		if _, err := makeRunner(fx).run(context.Background(), corpusRoot); !errors.Is(err, ErrDeepSeekSubsetPreflightNotMet) {
			t.Fatalf("expected ErrDeepSeekSubsetPreflightNotMet, got %v", err)
		}
	})

	t.Run("rejects_budget_exceeding_parent_remaining_including_uncertain_lock_and_preflight", func(t *testing.T) {
		fx := setupTestParentStage1BFixture(t, corpusRoot, endpoint)
		// Parent committed cost = $0.38213 + $0.02963912 (uncertain) = $0.41176912.
		// Active preflight reserve = $0.20. Remaining under $15.00 = $14.38823088.
		// Requesting $14.40 MUST fail even though $15.00 - $0.38213 (settled only) = $14.61787!
		appCost := makeApproval(fx, "owner-subset-overcost-01", []string{"S1-09", "S1-15"}, 45, 1_000_000, 14.40)
		writeTestJSON(t, filepath.Join(fx.root, "approval.json"), appCost)
		if _, err := makeRunner(fx).run(context.Background(), corpusRoot); !errors.Is(err, ErrDeepSeekSubsetBudgetExceeded) {
			t.Fatalf("expected ErrDeepSeekSubsetBudgetExceeded for cost over uncertain+preflight headroom, got %v", err)
		}

		// Parent committed tokens = 654,949 + 40,639 (uncertain) = 695,588; active PF = 1,100.
		// Remaining = 19,303,312. Requesting 19,303,313 MUST fail.
		appTok := makeApproval(fx, "owner-subset-overtok-01", []string{"S1-09", "S1-15"}, 45, 19_303_313, 14.30)
		writeTestJSON(t, filepath.Join(fx.root, "approval.json"), appTok)
		if _, err := makeRunner(fx).run(context.Background(), corpusRoot); !errors.Is(err, ErrDeepSeekSubsetBudgetExceeded) {
			t.Fatalf("expected ErrDeepSeekSubsetBudgetExceeded for tokens over uncertain+preflight headroom, got %v", err)
		}

		// Parent MaxRequests tightened to 48 with TotalForwarded=2 + activePF=2 + subset=45 = 49 > 48 MUST fail.
		fxReq := setupTestParentStage1BFixture(t, corpusRoot, endpoint)
		claimPath := filepath.Join(fxReq.parentDir, "claim.json")
		var parentClaim struct {
			Approval deepseekStage1BApproval `json:"approval"`
		}
		cb, err := os.ReadFile(claimPath)
		if err != nil || json.Unmarshal(cb, &parentClaim) != nil {
			t.Fatalf("read parent claim: %v", err)
		}
		parentClaim.Approval.MaxRequests = 48
		writeTestJSON(t, claimPath, parentClaim)
		stPath := filepath.Join(fxReq.parentDir, "ledger", "state.json")
		st, err := readProxyState(stPath)
		if err != nil {
			t.Fatal(err)
		}
		st.MaxRequests = 48
		st.BranchMaxRequests = 48
		sum, err := computeStateChecksum(st)
		if err != nil {
			t.Fatal(err)
		}
		st.StateChecksumSHA256 = sum
		writeTestJSON(t, stPath, st)
		appReq := makeApproval(fxReq, "owner-subset-overreq-01", []string{"S1-09", "S1-15"}, 45, 1_000_000, 1.00)
		writeTestJSON(t, filepath.Join(fxReq.root, "approval.json"), appReq)
		if _, err := makeRunner(fxReq).run(context.Background(), corpusRoot); !errors.Is(err, ErrDeepSeekSubsetBudgetExceeded) {
			t.Fatalf("expected ErrDeepSeekSubsetBudgetExceeded for requests over parent+preflight headroom, got %v", err)
		}
	})

	t.Run("fails_closed_on_corrupt_prior_subset_dir_and_empty_json_claim", func(t *testing.T) {
		// Case A: missing claim.json
		fx1 := setupTestParentStage1BFixture(t, corpusRoot, endpoint)
		if err := os.Mkdir(filepath.Join(fx1.root, "stray-corrupt-dir"), 0o700); err != nil {
			t.Fatal(err)
		}
		app1 := makeApproval(fx1, "owner-subset-corrupt-01", []string{"S1-09", "S1-15"}, 45, 1_000_000, 1.00)
		writeTestJSON(t, filepath.Join(fx1.root, "approval.json"), app1)
		if _, err := makeRunner(fx1).run(context.Background(), corpusRoot); !errors.Is(err, ErrDeepSeekSubsetParentSuperseded) {
			t.Fatalf("expected ErrDeepSeekSubsetParentSuperseded on missing claim.json, got %v", err)
		}

		// Case B (Sol P2): valid JSON `{}` in prior claim.json with no parent marker MUST fail closed.
		fx2 := setupTestParentStage1BFixture(t, corpusRoot, endpoint)
		priorDir := filepath.Join(fx2.root, strings.Repeat("b", 64))
		if err := os.Mkdir(priorDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(priorDir, "claim.json"), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		app2 := makeApproval(fx2, "owner-subset-corrupt-02", []string{"S1-09", "S1-15"}, 45, 1_000_000, 1.00)
		writeTestJSON(t, filepath.Join(fx2.root, "approval.json"), app2)
		if _, err := makeRunner(fx2).run(context.Background(), corpusRoot); !errors.Is(err, ErrDeepSeekSubsetParentSuperseded) {
			t.Fatalf("expected ErrDeepSeekSubsetParentSuperseded on empty JSON {} prior claim, got %v", err)
		}

		// Case C: well-formed prior claim whose directory name does not match sha256(authorization_id) MUST fail closed.
		fx3 := setupTestParentStage1BFixture(t, corpusRoot, endpoint)
		priorDir3 := filepath.Join(fx3.root, strings.Repeat("c", 64))
		if err := os.Mkdir(priorDir3, 0o700); err != nil {
			t.Fatal(err)
		}
		unrelated := makeApproval(fx3, "owner-other-subset-99", []string{"S1-09", "S1-15"}, 45, 1_000_000, 1.00)
		unrelated.ParentAuthorizationID = "owner-other-parent-99"
		writeTestJSON(t, filepath.Join(priorDir3, "claim.json"), struct {
			Approval deepseekStage1BSubsetApproval `json:"approval"`
		}{Approval: unrelated})
		app3 := makeApproval(fx3, "owner-subset-corrupt-03", []string{"S1-09", "S1-15"}, 45, 1_000_000, 1.00)
		writeTestJSON(t, filepath.Join(fx3.root, "approval.json"), app3)
		if _, err := makeRunner(fx3).run(context.Background(), corpusRoot); !errors.Is(err, ErrDeepSeekSubsetParentSuperseded) {
			t.Fatalf("expected ErrDeepSeekSubsetParentSuperseded on mismatched prior claim dir name, got %v", err)
		}
	})

	t.Run("end_to_end_subset_run_immutability_and_single_supplement_enforcement", func(t *testing.T) {
		fx := setupTestParentStage1BFixture(t, corpusRoot, endpoint)
		parentFiles := []string{
			filepath.Join(fx.parentDir, "claim.json"),
			filepath.Join(fx.parentDir, "terminal.json"),
			filepath.Join(fx.parentDir, "report.json"),
			filepath.Join(fx.parentDir, "ledger", "state.json"),
		}
		beforeHashes := make(map[string]string, len(parentFiles))
		for _, p := range parentFiles {
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			beforeHashes[p] = sha256Hex(b)
		}

		subsetIDs := []string{"S1-09", "S1-15"} // 1 eligible + 1 negative control = 45 max reqs
		app := makeApproval(fx, "owner-subset-e2e-01", subsetIDs, 45, 1_000_000, 14.30)
		writeTestJSON(t, filepath.Join(fx.root, "approval.json"), app)
		serverCalls.Store(0)

		claimDir, err := makeRunner(fx).run(context.Background(), corpusRoot)
		if err != nil {
			t.Fatalf("subset end-to-end run failed: %v (dir=%q)", err, claimDir)
		}
		if serverCalls.Load() != 3 {
			// 1 eligible task (S1-09) x 3 arms x 1 stop turn = 3 calls; S1-15 is negative control (0 LLM calls).
			t.Fatalf("expected exactly 3 SSE calls (S1-09 x 3 arms, S1-15 negative control = 0), got %d", serverCalls.Load())
		}

		// Verify parent artifacts are byte-for-byte untouched.
		for _, p := range parentFiles {
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if sha256Hex(b) != beforeHashes[p] {
				t.Fatalf("parent artifact %s was modified by subset run", p)
			}
		}

		// Verify terminal.json.
		var term struct {
			Verdict            string `json:"verdict"`
			ExperimentIdentity string `json:"experiment_identity"`
			ParentAuthID       string `json:"parent_authorization_id"`
			RunStatus          string `json:"run_status"`
		}
		tb, err := os.ReadFile(filepath.Join(claimDir, "terminal.json"))
		if err != nil || json.Unmarshal(tb, &term) != nil {
			t.Fatalf("read/decode terminal.json: %v", err)
		}
		if term.Verdict != "SUBSET_COMPLETED" || term.RunStatus != RunStatusCompleted ||
			term.ExperimentIdentity != DeepSeekStage1BSubsetExperimentIdentity ||
			term.ParentAuthID != fx.parentAuthID {
			t.Fatalf("unexpected subset terminal: %+v", term)
		}

		// Verify report.json honest subset disclosures & budget audit.
		var rep DeepSeekStage1BSubsetReport
		rb, err := os.ReadFile(filepath.Join(claimDir, "report.json"))
		if err != nil || json.Unmarshal(rb, &rep) != nil {
			t.Fatalf("read/decode report.json: %v", err)
		}
		if !rep.SubsetOnlyNotFullFormalRun || rep.StatisticalClaimAllowed ||
			rep.RouteIdentityStatus != RouteIdentityUnverified ||
			rep.RunReport.Cohort != DeepSeekStage1BSubsetCohort ||
			rep.RunReport.PrimaryContrast.StatisticalClaimAllowed ||
			rep.RunReport.SecondaryContrast.StatisticalClaimAllowed ||
			!strings.Contains(rep.RunReport.StatisticsScope, "frozen_subset_supplement_only") ||
			rep.FrozenSubsetExpectedEligible != 1 || rep.FrozenSubsetExpectedNegControl != 1 {
			t.Fatalf("subset report failed honesty/scope invariants: %+v", rep)
		}
		if rep.ParentBudgetAudit.ParentCommittedTokens != 654_949+40_639 ||
			rep.ParentBudgetAudit.ParentUncertainLockedTokens != 40_639 ||
			rep.ParentBudgetAudit.ActivePreflightRequests != 2 ||
			rep.ParentBudgetAudit.ActivePreflightTokens != 1_100 ||
			rep.ParentBudgetAudit.ActivePreflightCostPicos != 200_000_000_000 ||
			rep.ParentBudgetAudit.CumulativeRequestsWorstCase != 2+2+45 {
			t.Fatalf("unexpected ParentBudgetAudit: %+v", rep.ParentBudgetAudit)
		}

		// Verify zero credential leak across all files in claimDir.
		if err := filepath.WalkDir(claimDir, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return walkErr
			}
			raw, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			if bytes.Contains(raw, []byte(testCred)) {
				t.Fatalf("credential leaked in %s", path)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}

		// 1. Replay same AuthorizationID -> ErrDeepSeekSubsetConsumed (0 extra calls).
		serverCalls.Store(0)
		if _, err := makeRunner(fx).run(context.Background(), corpusRoot); !errors.Is(err, ErrDeepSeekSubsetConsumed) {
			t.Fatalf("expected ErrDeepSeekSubsetConsumed on replay, got %v", err)
		}
		if serverCalls.Load() != 0 {
			t.Fatalf("replay made %d network calls", serverCalls.Load())
		}

		// 2. New AuthorizationID with overlapping task -> ErrDeepSeekSubsetDuplicateTask (0 calls).
		appOverlap := makeApproval(fx, "owner-subset-e2e-02", []string{"S1-09", "S1-16"}, 45, 1_000_000, 1.00)
		writeTestJSON(t, filepath.Join(fx.root, "approval.json"), appOverlap)
		if _, err := makeRunner(fx).run(context.Background(), corpusRoot); !errors.Is(err, ErrDeepSeekSubsetDuplicateTask) {
			t.Fatalf("expected ErrDeepSeekSubsetDuplicateTask on overlapping second run, got %v", err)
		}
		if serverCalls.Load() != 0 {
			t.Fatalf("overlapping second run made %d network calls", serverCalls.Load())
		}

		// 3. New AuthorizationID with disjoint remaining tasks -> ErrDeepSeekSubsetParentSuperseded (no 3rd rerun!).
		appThird := makeApproval(fx, "owner-subset-e2e-03", []string{"S1-10", "S1-16"}, 45, 1_000_000, 1.00)
		writeTestJSON(t, filepath.Join(fx.root, "approval.json"), appThird)
		if _, err := makeRunner(fx).run(context.Background(), corpusRoot); !errors.Is(err, ErrDeepSeekSubsetParentSuperseded) {
			t.Fatalf("expected ErrDeepSeekSubsetParentSuperseded on disjoint second supplement, got %v", err)
		}
		if serverCalls.Load() != 0 {
			t.Fatalf("disjoint second supplement made %d network calls", serverCalls.Load())
		}
	})
}
