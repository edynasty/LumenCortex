package exp002r

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// TestBatchF_S1F07_CanonicalLogicalSnapshotReproducibility proves Owner §9 & Astra S1-F07:
//   - RawWorkspaceHash, RawSnapshotHash (PreForkFullSnapshotHash), and CanonicalLogicalSnapshotHash
//     are cleanly separated;
//   - Only the explicitly allowlisted unittest wall-clock elapsed line is normalized in
//     CanonicalLogicalSnapshotHash while RawSnapshotHash preserves raw bytes;
//   - Two independent paired-fork runs in distinct temp directories produce 100% IDENTICAL
//     CanonicalLogicalSnapshotHash, PreForkWorkspaceHash, ArmOrder, outcomes, and exact metering!
func TestBatchF_S1F07_CanonicalLogicalSnapshotReproducibility(t *testing.T) {
	corpusRoot := locateStage1CorpusRoot(t)
	_, specs, err := LoadStage1Corpus(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}

	// Part 1: Direct unit proof that unittest elapsed drift affects RawSnapshotHash ONLY,
	// while CanonicalLogicalSnapshotHash stays 100% invariant (and semantic changes alter BOTH!).
	wsA := filepath.Join(t.TempDir(), "ws_a")
	wsB := filepath.Join(t.TempDir(), "ws_b")
	if _, err := MaterializeTaskWorkspace(corpusRoot, specs[0], wsA); err != nil {
		t.Fatal(err)
	}
	if _, err := MaterializeTaskWorkspace(corpusRoot, specs[0], wsB); err != nil {
		t.Fatal(err)
	}
	modelCfg := ModelConfig{Model: FixedModelID, Temperature: 0, ThinkingEffort: "medium", MaxOutputTokens: 2048}
	toolsCfg := ToolConfig{EnabledTools: StandardToolNames(), ForbiddenPaths: []string{"../", "verifiers/"}}
	envWL := map[string]string{"LC_ALL": "C", "LANG": "C", "TZ": "UTC"}
	bb := BranchBudgetAllocation{MaxStepsPerBranch: 15, MaxTokensPerBranch: 120_000, TimeoutSeconds: 900}
	ts := TaskRuntimeState{TaskID: specs[0].TaskID, PreforkSteps: 1, LastErrorClass: "KeyError", TrailingFailure: true}
	order := PermuteArms(20261203, specs[0].TaskID)

	msgs1 := []ObservableMessage{
		{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
		{Seq: 2, Role: "tool", ToolName: "bash", ToolCallID: "c1", Content: "FAIL: test_x\nRan 3 tests in 0.001s\nFAILED (failures=1)"},
	}
	msgs2 := []ObservableMessage{
		{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
		{Seq: 2, Role: "tool", ToolName: "bash", ToolCallID: "c1", Content: "FAIL: test_x\nRan 3 tests in 0.017s\nFAILED (failures=1)"},
	}
	msgsDifferentError := []ObservableMessage{
		{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
		{Seq: 2, Role: "tool", ToolName: "bash", ToolCallID: "c1", Content: "FAIL: test_y\nRan 3 tests in 0.001s\nFAILED (failures=1)"},
	}

	s1, err := CaptureForkSnapshot(specs[0].TaskID, wsA, filepath.Join(t.TempDir(), "g1"), msgs1, ts, toolsCfg, modelCfg, DefaultSystemPrompt, specs[0].AccessiblePrecedents, bb, envWL, 20261203, order, "domain_failure", &specs[0].AccessiblePrecedents[0])
	if err != nil {
		t.Fatal(err)
	}
	s2, err := CaptureForkSnapshot(specs[0].TaskID, wsB, filepath.Join(t.TempDir(), "g2"), msgs2, ts, toolsCfg, modelCfg, DefaultSystemPrompt, specs[0].AccessiblePrecedents, bb, envWL, 20261203, order, "domain_failure", &specs[0].AccessiblePrecedents[0])
	if err != nil {
		t.Fatal(err)
	}
	s3, err := CaptureForkSnapshot(specs[0].TaskID, wsA, filepath.Join(t.TempDir(), "g3"), msgsDifferentError, ts, toolsCfg, modelCfg, DefaultSystemPrompt, specs[0].AccessiblePrecedents, bb, envWL, 20261203, order, "domain_failure", &specs[0].AccessiblePrecedents[0])
	if err != nil {
		t.Fatal(err)
	}

	if s1.PreForkWorkspaceHash != s2.PreForkWorkspaceHash {
		t.Fatalf("RawWorkspaceHash drifted across identical workspaces")
	}
	if s1.PreForkFullSnapshotHash == s2.PreForkFullSnapshotHash {
		t.Fatalf("RawSnapshotHash should preserve raw unittest elapsed timing difference")
	}
	if s1.CanonicalLogicalSnapshotHash != s2.CanonicalLogicalSnapshotHash {
		t.Fatalf("CanonicalLogicalSnapshotHash drifted on allowlisted unittest elapsed timing: %s vs %s", s1.CanonicalLogicalSnapshotHash, s2.CanonicalLogicalSnapshotHash)
	}
	if s1.CanonicalLogicalSnapshotHash == s3.CanonicalLogicalSnapshotHash {
		t.Fatalf("CanonicalLogicalSnapshotHash failed to change on semantic test failure difference!")
	}

	// Part 2: Two independent end-to-end paired-fork runs across 5 diverse archetype tasks
	// in completely separate temp directories MUST yield 0 CanonicalLogicalSnapshotHash drift
	// and 100% identical metering & outcomes!
	sampleIndices := []int{0, 8, 11, 14, 17} // one from each of the 5 archetypes!
	runOnce := func() ([]PairedTaskResult, ProxyState) {
		mockProv, merr := NewMockProvider(corpusRoot)
		if merr != nil {
			t.Fatal(merr)
		}
		mockSrv := httptest.NewServer(mockProv)
		defer mockSrv.Close()

		workTmp := t.TempDir()
		budget := DefaultStage1BudgetSpec()
		proxy, perr := NewAdmissionProxy(mockSrv.URL, filepath.Join(workTmp, "proxy.json"), ProxyConfig{
			Stage: budget.Stage, MaxRequests: budget.MaxRequests, PreforkMaxRequests: budget.PreforkMaxRequests,
			BranchMaxRequests: budget.BranchMaxRequests, MaxRequestsPerTask: budget.MaxRequestsPerTask,
			RecoveryReserveRequests: budget.RecoveryReserveRequests, MaxStepsPerBranch: budget.MaxStepsPerBranch,
			PreforkMaxSteps: budget.PreforkMaxSteps, MaxRecoveryRetries: budget.MaxRecoveryRetries,
			MaxTokens: budget.MaxTokens, MaxTokensPerBranch: budget.MaxTokensPerBranch,
			MaxCostUSD: budget.MaxCostUSD, WorstCaseInputUSDPer1M: budget.WorstCaseInputUSDPer1M,
			WorstCaseOutputUSDPer1M: budget.WorstCaseOutputUSDPer1M,
			MaxConcurrency:          budget.MaxConcurrency, RequestTimeout: 30 * time.Second,
			AllowedModel: FixedModelID, RejectLocalGatewayPort: true,
		})
		if perr != nil {
			t.Fatal(perr)
		}
		proxySrv := httptest.NewServer(proxy)
		defer proxySrv.Close()

		cfg := ExecutorConfig{
			CorpusRoot:   corpusRoot,
			ProxyBaseURL: proxySrv.URL,
			Proxy:        proxy,
			WorkRootDir:  filepath.Join(workTmp, "tasks"),
			Budget:       budget,
			RandomSeed:   20261203,
			SystemPrompt: DefaultSystemPrompt,
		}
		client := &http.Client{Timeout: 30 * time.Second}
		activeStart := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
		var out []PairedTaskResult
		for _, idx := range sampleIndices {
			r, rerr := executeOnePairedTask(context.Background(), client, cfg, specs[idx], modelCfg, toolsCfg, envWL, activeStart)
			if rerr != nil {
				t.Fatalf("task %s: %v", specs[idx].TaskID, rerr)
			}
			out = append(out, r)
		}
		return out, proxy.StateSnapshot()
	}

	run1, p1 := runOnce()
	run2, p2 := runOnce()

	if p1.TotalForwarded != p2.TotalForwarded || p1.TotalTokens != p2.TotalTokens ||
		p1.TotalPromptTokens != p2.TotalPromptTokens || p1.TotalCompletionTokens != p2.TotalCompletionTokens {
		t.Fatalf("metering drifted across independent runs: run1=(req=%d tok=%d) run2=(req=%d tok=%d)",
			p1.TotalForwarded, p1.TotalTokens, p2.TotalForwarded, p2.TotalTokens)
	}
	for i := range run1 {
		a, b := run1[i], run2[i]
		if a.ForkStatus != b.ForkStatus || a.EligibleForPairedAnalysis != b.EligibleForPairedAnalysis ||
			a.PreForkWorkspaceHash != b.PreForkWorkspaceHash ||
			a.CanonicalLogicalSnapshotHash != b.CanonicalLogicalSnapshotHash ||
			!slices.Equal(a.ArmOrder, b.ArmOrder) ||
			a.PrimaryPairOutcome != b.PrimaryPairOutcome || a.PlaceboPairOutcome != b.PlaceboPairOutcome {
			t.Fatalf("task %s drifted across independent runs:\nrun1=%+v\nrun2=%+v", a.TaskID, a, b)
		}
	}
	_ = os.DevNull
}
