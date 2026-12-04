package exp002r

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestRV01_RestoreForkSnapshotContract enforces all 8 required restore contract checks
// BEFORE any workspace creation, file write, or snapshot restore side effects occur.
func TestRV01_RestoreForkSnapshotContract(t *testing.T) {
	corpus := locateStage1CorpusRoot(t)
	_, specs, err := LoadStage1Corpus(corpus)
	if err != nil {
		t.Fatal(err)
	}
	spec := specs[0]
	ws := filepath.Join(t.TempDir(), "prefork_ws")
	if _, err := MaterializeTaskWorkspace(corpus, spec, ws); err != nil {
		t.Fatal(err)
	}
	modelCfg := ModelConfig{Model: FixedModelID, Temperature: 0, Thinking: ThinkingDisabled, MaxOutputTokens: 2048}
	toolsCfg := ToolConfig{EnabledTools: StandardToolNames(), ForbiddenPaths: []string{"../", "verifiers/", "reference_patches/"}}
	envWL := map[string]string{"LC_ALL": "C", "LANG": "C", "TZ": "UTC"}
	bb := BranchBudgetAllocation{MaxStepsPerBranch: 15, MaxTokensPerBranch: 120_000, TimeoutSeconds: 900}
	order := PermuteArms(20261203, spec.TaskID)

	validMsgs := []ObservableMessage{
		{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
		{Seq: 2, Role: "user", Content: "Fix the bug."},
		{Seq: 3, Role: "assistant", ToolCalls: []ToolCall{
			{ID: "call_1", Name: "read_file", Args: json.RawMessage(`{"path":"tests/test_public.py"}`)},
			{ID: "call_2", Name: "bash", Args: json.RawMessage(`{"command":"python3 -B -m unittest discover -s tests"}`)},
		}},
		{Seq: 4, Role: "tool", ToolName: "read_file", ToolCallID: "call_1", Content: "test content"},
		{Seq: 5, Role: "tool", ToolName: "bash", ToolCallID: "call_2", Content: "KeyError: 'account_id'"},
	}

	validSnap, err := CaptureForkSnapshot(
		spec.TaskID, ws, filepath.Join(t.TempDir(), "git_bak"),
		validMsgs, TaskRuntimeState{TaskID: spec.TaskID, PreforkSteps: 1, LastErrorClass: "keyerror", TrailingFailure: true},
		toolsCfg, modelCfg, DefaultSystemPrompt, spec.AccessiblePrecedents, bb, envWL, 20261203, order,
		"domain_failure_with_matched_precedent", &spec.AccessiblePrecedents[0],
	)
	if err != nil {
		t.Fatalf("CaptureForkSnapshot valid: %v", err)
	}

	// 1. Valid snapshot restores cleanly.
	t.Run("01_valid_snapshot_restores", func(t *testing.T) {
		dst := filepath.Join(t.TempDir(), "valid_arm_ws")
		if err := RestoreForkSnapshotToArm(validSnap, dst); err != nil {
			t.Fatalf("valid snapshot must restore cleanly, got: %v", err)
		}
	})

	cloneSnap := func(src ForkSnapshot) ForkSnapshot {
		cp := src
		cp.Files = make([]FrozenFile, len(src.Files))
		for i, f := range src.Files {
			f.Content = slices.Clone(f.Content)
			cp.Files[i] = f
		}
		cp.Directories = slices.Clone(src.Directories)
		cp.ObservableSession = make([]ObservableMessage, len(src.ObservableSession))
		for i, m := range src.ObservableSession {
			m.ToolCalls = slices.Clone(m.ToolCalls)
			cp.ObservableSession[i] = m
		}
		return cp
	}

	rejectCases := []struct {
		name   string
		mutate func(ForkSnapshot) ForkSnapshot
	}{
		{
			name: "02_all_zero_env_fingerprint",
			mutate: func(s ForkSnapshot) ForkSnapshot {
				s.EnvironmentFingerprint = strings.Repeat("0", 64)
				return s
			},
		},
		{
			name: "03_empty_env_fingerprint",
			mutate: func(s ForkSnapshot) ForkSnapshot {
				s.EnvironmentFingerprint = ""
				return s
			},
		},
		{
			name: "04_different_env_fingerprint",
			mutate: func(s ForkSnapshot) ForkSnapshot {
				s.EnvironmentFingerprint = "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
				return s
			},
		},
		{
			name: "05_incomplete_tool_call_turn",
			mutate: func(s ForkSnapshot) ForkSnapshot {
				s.ObservableSession = s.ObservableSession[:3] // assistant declared 2 calls, 0 results
				return s
			},
		},
		{
			name: "06_missing_tool_result",
			mutate: func(s ForkSnapshot) ForkSnapshot {
				s.ObservableSession = s.ObservableSession[:4] // assistant declared 2 calls, only 1 result
				return s
			},
		},
		{
			name: "07_duplicate_tool_call_id",
			mutate: func(s ForkSnapshot) ForkSnapshot {
				s.ObservableSession = append(s.ObservableSession,
					ObservableMessage{Seq: 6, Role: "assistant", ToolCalls: []ToolCall{
						{ID: "call_1", Name: "read_file", Args: json.RawMessage(`{"path":"tests/test_public.py"}`)},
					}},
					ObservableMessage{Seq: 7, Role: "tool", ToolName: "read_file", ToolCallID: "call_1", Content: "dup"},
				)
				return s
			},
		},
		{
			name: "08_tampered_snapshot_content",
			mutate: func(s ForkSnapshot) ForkSnapshot {
				s.Files[0].Content = append(s.Files[0].Content, []byte("\n# TAMPERED\n")...)
				return s
			},
		},
	}

	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			bad := tc.mutate(cloneSnap(validSnap))
			dst := filepath.Join(t.TempDir(), "must_not_be_created")
			err := RestoreForkSnapshotToArm(bad, dst)
			if err == nil {
				t.Fatalf("RV-01 %s: RestoreForkSnapshotToArm MUST reject invalid snapshot, got nil", tc.name)
			}
			// Must reject BEFORE creating workspace directory or writing any file!
			if _, statErr := os.Lstat(dst); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("RV-01 %s: rejected restore left filesystem side effect at %s (stat=%v)", tc.name, dst, statErr)
			}
		})
	}
}
