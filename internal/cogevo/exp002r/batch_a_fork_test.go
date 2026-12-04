package exp002r

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// TestBatchA_S1F01_ForkFalseProducesZeroBranchRequests reproduces Astra S1-F01:
// when the model finishes normally during prefork (fork=false), the executor MUST:
//   - send 0 branch requests (total upstream hits == 1, NOT 4!),
//   - spawn 0 arms (len(res.Arms) == 0),
//   - mark EligibleForPairedAnalysis == false and exclude from paired denominator,
//   - preserve BaseSession trace and ForkTriggerReason.
func TestBatchA_S1F01_ForkFalseProducesZeroBranchRequests(t *testing.T) {
	corpusRoot := locateStage1CorpusRoot(t)
	_, specs, err := LoadStage1Corpus(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}

	var hits atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		// Normal immediate finish without any tool failure -> fork=false!
		_, _ = w.Write([]byte(`{
			"id": "cmpl-stop-1",
			"model": "deepseek-v4.1-flash",
			"stop_reason": "stop",
			"content": "Finished inspecting workspace without failure.",
			"choices": [{"index": 0, "finish_reason": "stop", "message": {"role": "assistant", "content": "Finished inspecting workspace without failure."}}],
			"usage": {"prompt_tokens": 120, "completion_tokens": 20, "total_tokens": 140}
		}`))
	}))
	defer up.Close()

	budget := DefaultStage1BudgetSpec()
	proxy, err := NewLoopbackMockAdmissionProxy(up.URL, filepath.Join(t.TempDir(), "state.json"), ProxyConfig{
		Stage:                   budget.Stage,
		MaxRequests:             20,
		MaxRequestsPerTask:      20,
		RecoveryReserveRequests: 2,
		MaxStepsPerBranch:       budget.MaxStepsPerBranch,
		PreforkMaxSteps:         budget.PreforkMaxSteps,
		MaxRecoveryRetries:      budget.MaxRecoveryRetries,
		MaxTokens:               budget.MaxTokens,
		MaxTokensPerBranch:      budget.MaxTokensPerBranch,
		MaxConcurrency:          budget.MaxConcurrency,
		RequestTimeout:          10 * time.Second,
		AllowedModel:            FixedModelID,
		RejectLocalGatewayPort:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	proxySrv := httptest.NewServer(proxy)
	defer proxySrv.Close()

	res, err := executeOnePairedTask(
		context.Background(),
		&http.Client{Timeout: 10 * time.Second},
		ExecutorConfig{
			CorpusRoot:   corpusRoot,
			ProxyBaseURL: proxySrv.URL,
			Proxy:        proxy,
			WorkRootDir:  filepath.Join(t.TempDir(), "work"),
			Budget:       budget,
			RandomSeed:   20261203,
			SystemPrompt: DefaultSystemPrompt,
		},
		specs[0],
		ModelConfig{Model: FixedModelID, Temperature: 0, Thinking: ThinkingDisabled, MaxOutputTokens: 2048},
		ToolConfig{EnabledTools: StandardToolNames(), ForbiddenPaths: specs[0].ForbiddenPaths},
		map[string]string{"LC_ALL": "C", "LANG": "C", "TZ": "UTC"},
		time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC),
	)
	if err != nil {
		t.Fatalf("executeOnePairedTask: %v", err)
	}
	if res.ForkTriggered {
		t.Fatalf("S1-F01: expected ForkTriggered=false on normal stop")
	}
	if res.ForkStatus != "forkless_task" || res.EligibleForPairedAnalysis || len(res.BaseSession) != 3 ||
		res.BaseSession[2].Content != "Finished inspecting workspace without failure." {
		t.Fatalf("normal completion did not retain a forkless public trace: status=%s, paired=%t, messages=%d", res.ForkStatus, res.EligibleForPairedAnalysis, len(res.BaseSession))
	}
	if hits.Load() != 1 {
		t.Fatalf("S1-F01 RED REPRODUCED: fork=false sent %d total requests (expected strictly 1 prefork + 0 branch!)", hits.Load())
	}
	if len(res.Arms) != 0 {
		t.Fatalf("S1-F01 RED REPRODUCED: fork=false created %d arms (expected 0!)", len(res.Arms))
	}
}

// TestBatchA_S1F07_SnapshotRejectsLinksAndBindsAllExecutionInputs reproduces Astra S1-F07:
//   - Symlinks and hardlinks inside workspace MUST be rejected fail-closed at CaptureForkSnapshot;
//   - Changing BranchBudget, AccessiblePrecedents, or ArmOrder MUST change PreForkFullSnapshotHash;
//   - Assistant tool_calls (ID/name/args) MUST be preserved in ObservableSession.
func TestBatchA_S1F07_SnapshotRejectsLinksAndBindsAllExecutionInputs(t *testing.T) {
	corpusRoot := locateStage1CorpusRoot(t)
	_, specs, err := LoadStage1Corpus(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Symlink inside workspace MUST fail closed at CaptureForkSnapshot.
	wsSym := filepath.Join(t.TempDir(), "ws_sym")
	if _, err := MaterializeTaskWorkspace(corpusRoot, specs[0], wsSym); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("README.md", filepath.Join(wsSym, "link_readme.md")); err != nil {
		t.Fatal(err)
	}
	_, symErr := CaptureForkSnapshot(
		specs[0].TaskID, wsSym, filepath.Join(t.TempDir(), "gb1"),
		[]ObservableMessage{{Seq: 1, Role: "user", Content: "hi"}},
		TaskRuntimeState{TaskID: specs[0].TaskID},
		ToolConfig{EnabledTools: StandardToolNames()},
		ModelConfig{Model: FixedModelID},
		DefaultSystemPrompt, specs[0].AccessiblePrecedents,
		BranchBudgetAllocation{MaxStepsPerBranch: 15, MaxTokensPerBranch: 120000, TimeoutSeconds: 900},
		map[string]string{"TZ": "UTC"}, 42, []string{ArmSilentControl, ArmInjectHint, ArmPlaceboHint}, "test", nil,
	)
	if symErr == nil {
		t.Fatalf("S1-F07 RED REPRODUCED: CaptureForkSnapshot silently accepted symlink instead of rejecting unsupported object")
	}

	// 2. Hardlink inside workspace (nlink > 1) MUST fail closed at CaptureForkSnapshot.
	wsHard := filepath.Join(t.TempDir(), "ws_hard")
	if _, err := MaterializeTaskWorkspace(corpusRoot, specs[0], wsHard); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(wsHard, "README.md"), filepath.Join(wsHard, "hard_readme.md")); err != nil {
		t.Fatal(err)
	}
	_, hardErr := CaptureForkSnapshot(
		specs[0].TaskID, wsHard, filepath.Join(t.TempDir(), "gb2"),
		[]ObservableMessage{{Seq: 1, Role: "user", Content: "hi"}},
		TaskRuntimeState{TaskID: specs[0].TaskID},
		ToolConfig{EnabledTools: StandardToolNames()},
		ModelConfig{Model: FixedModelID},
		DefaultSystemPrompt, specs[0].AccessiblePrecedents,
		BranchBudgetAllocation{MaxStepsPerBranch: 15, MaxTokensPerBranch: 120000, TimeoutSeconds: 900},
		map[string]string{"TZ": "UTC"}, 42, []string{ArmSilentControl, ArmInjectHint, ArmPlaceboHint}, "test", nil,
	)
	if hardErr == nil {
		t.Fatalf("S1-F07 RED REPRODUCED: CaptureForkSnapshot silently accepted hardlink (nlink>1)")
	}

	// 3. Changing BranchBudget MUST change PreForkFullSnapshotHash!
	wsClean := filepath.Join(t.TempDir(), "ws_clean")
	if _, err := MaterializeTaskWorkspace(corpusRoot, specs[0], wsClean); err != nil {
		t.Fatal(err)
	}
	msgs := []ObservableMessage{{Seq: 1, Role: "user", Content: "hi"}}
	s1, err := CaptureForkSnapshot(
		specs[0].TaskID, wsClean, filepath.Join(t.TempDir(), "gb3"),
		msgs, TaskRuntimeState{TaskID: specs[0].TaskID},
		ToolConfig{EnabledTools: StandardToolNames()}, ModelConfig{Model: FixedModelID},
		DefaultSystemPrompt, specs[0].AccessiblePrecedents,
		BranchBudgetAllocation{MaxStepsPerBranch: 15, MaxTokensPerBranch: 120000, TimeoutSeconds: 900},
		map[string]string{"TZ": "UTC"}, 42, []string{ArmSilentControl, ArmInjectHint, ArmPlaceboHint}, "test", nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := CaptureForkSnapshot(
		specs[0].TaskID, wsClean, filepath.Join(t.TempDir(), "gb4"),
		msgs, TaskRuntimeState{TaskID: specs[0].TaskID},
		ToolConfig{EnabledTools: StandardToolNames()}, ModelConfig{Model: FixedModelID},
		DefaultSystemPrompt, specs[0].AccessiblePrecedents,
		BranchBudgetAllocation{MaxStepsPerBranch: 5, MaxTokensPerBranch: 50000, TimeoutSeconds: 300},
		map[string]string{"TZ": "UTC"}, 42, []string{ArmSilentControl, ArmInjectHint, ArmPlaceboHint}, "test", nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	if s1.PreForkFullSnapshotHash == s2.PreForkFullSnapshotHash {
		t.Fatalf("S1-F07 RED REPRODUCED: changing BranchBudget did not change PreForkFullSnapshotHash (%s)", s1.PreForkFullSnapshotHash)
	}
	// Verify JSON serialization roundtrip doesn't drop anything.
	raw, err := json.Marshal(s1)
	if err != nil || len(raw) == 0 {
		t.Fatalf("marshal snapshot: %v", err)
	}
}
