package knowledge

import (
	"encoding/json"
	"strings"
	"testing"
)

func experienceTestValidStep(id, tool string) ExperienceStep {
	return ExperienceStep{
		ExecutionID:     id,
		RequestID:       "req-1",
		Tool:            tool,
		ArgsDigest:      Digest("step-args", id, tool),
		Outcome:         "completed",
		Coverage:        "full",
		LineageComplete: true,
	}
}

func experienceTestExperienceWithStep() Experience {
	x := experienceTestExperience()
	x.Origin.Trace.Steps = []ExperienceStep{experienceTestValidStep("exec-1", "write_file")}
	return x
}

func TestExperienceTraceSplitTruncationAndLegacyConservativeRead(t *testing.T) {
	if MaxExperienceSteps != 16 {
		t.Fatalf("MaxExperienceSteps = %d, want 16", MaxExperienceSteps)
	}
	if MaxExperienceReplaySteps != 8 {
		t.Fatalf("MaxExperienceReplaySteps = %d, want 8", MaxExperienceReplaySteps)
	}

	t.Run("legacy_truncated_true_is_read_conservatively", func(t *testing.T) {
		x := experienceTestExperienceWithStep()
		x.Origin.Trace.Truncated = true
		x.Origin.Trace.StepsTruncated = false
		x.Origin.Trace.ChecksTruncated = false

		if !x.Origin.Trace.HasTruncatedSteps() {
			t.Fatal("legacy Truncated=true must be conservatively treated as HasTruncatedSteps()=true")
		}
		if err := x.Validate(); err == nil {
			t.Fatal("legacy Truncated=true validated experience must be rejected")
		}
		if mode, reason := x.ExecutionEligibility(); mode != ExperienceEligibilityObservationOnly || reason != "steps_truncated" {
			t.Fatalf("ExecutionEligibility() = (%q, %q), want (%q, %q)", mode, reason, ExperienceEligibilityObservationOnly, "steps_truncated")
		}
	})

	t.Run("steps_truncated_true_blocks_promotion_and_replay", func(t *testing.T) {
		x := experienceTestExperienceWithStep()
		x.Origin.Trace.Truncated = false
		x.Origin.Trace.StepsTruncated = true
		x.Origin.Trace.ChecksTruncated = false

		if !x.Origin.Trace.HasTruncatedSteps() {
			t.Fatal("StepsTruncated=true must report HasTruncatedSteps()=true")
		}
		if err := x.Validate(); err == nil {
			t.Fatal("StepsTruncated=true validated experience must be rejected")
		}
		if mode, reason := x.ExecutionEligibility(); mode != ExperienceEligibilityObservationOnly || reason != "steps_truncated" {
			t.Fatalf("ExecutionEligibility() = (%q, %q), want (%q, %q)", mode, reason, ExperienceEligibilityObservationOnly, "steps_truncated")
		}
	})

	t.Run("checks_truncated_only_allows_validation_and_exact_replay", func(t *testing.T) {
		x := experienceTestExperienceWithStep()
		x.Origin.Trace.Truncated = false
		x.Origin.Trace.StepsTruncated = false
		x.Origin.Trace.ChecksTruncated = true

		if x.Origin.Trace.HasTruncatedSteps() {
			t.Fatal("ChecksTruncated-only trace must not report HasTruncatedSteps()=true")
		}
		if err := x.Validate(); err != nil {
			t.Fatalf("ChecksTruncated-only validated experience rejected: %v", err)
		}
		if mode, reason := x.ExecutionEligibility(); mode != ExperienceEligibilityExactReplay || reason != "" {
			t.Fatalf("ExecutionEligibility() = (%q, %q), want (%q, %q)", mode, reason, ExperienceEligibilityExactReplay, "")
		}
	})

	t.Run("nine_to_sixteen_steps_valid_as_observation_only", func(t *testing.T) {
		for _, count := range []int{8, 9, 16} {
			x := experienceTestExperienceWithStep()
			base := x.Origin.Trace.Steps[0]
			x.Origin.Trace.Steps = make([]ExperienceStep, count)
			for i := range x.Origin.Trace.Steps {
				step := base
				step.ExecutionID = "exec-" + string(rune('a'+i))
				step.Tool = "read_file"
				x.Origin.Trace.Steps[i] = step
			}
			if err := x.Validate(); err != nil {
				t.Fatalf("count=%d: valid experience rejected: %v", count, err)
			}
			mode, reason := x.ExecutionEligibility()
			if count <= MaxExperienceReplaySteps {
				if mode != ExperienceEligibilityExactReplay || reason != "" {
					t.Fatalf("count=%d: got (%q,%q), want exact_replay", count, mode, reason)
				}
			} else {
				if mode != ExperienceEligibilityObservationOnly || reason != "exceeds_exact_replay_limit" {
					t.Fatalf("count=%d: got (%q,%q), want observation_only/exceeds_exact_replay_limit", count, mode, reason)
				}
			}
		}
	})

	t.Run("legacy_and_v32_json_decode_strict", func(t *testing.T) {
		n := experienceTestNode()
		raw, err := json.Marshal(n)
		if err != nil {
			t.Fatal(err)
		}
		// Legacy format-31 JSON omits stepsTruncated/checksTruncated.
		if strings.Contains(string(raw), "stepsTruncated") || strings.Contains(string(raw), "checksTruncated") {
			t.Fatalf("default false split flags should be omitted for clean JSON: %s", raw)
		}
		decoded, err := DecodeNode(string(raw))
		if err != nil {
			t.Fatalf("DecodeNode legacy JSON: %v", err)
		}
		if decoded.Experience.Origin.Trace.HasTruncatedSteps() {
			t.Fatal("decoded false trace reported HasTruncatedSteps()=true")
		}

		n.Experience.Origin.Trace.ChecksTruncated = true
		raw32, err := json.Marshal(n)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw32), `"checksTruncated":true`) {
			t.Fatalf("expected checksTruncated in v32 JSON: %s", raw32)
		}
		decoded32, err := DecodeNode(string(raw32))
		if err != nil {
			t.Fatalf("DecodeNode v32 JSON: %v", err)
		}
		if !decoded32.Experience.Origin.Trace.ChecksTruncated || decoded32.Experience.Origin.Trace.HasTruncatedSteps() {
			t.Fatalf("decoded v32 trace flags unexpected: %+v", decoded32.Experience.Origin.Trace)
		}
	})
}

func TestExperienceExecutionEligibilityToolAndActionMatrix(t *testing.T) {
	eligibleBuiltins := []string{
		"read_file", "list_dir", "find_files", "search_text",
		"read_skill", "notebook_list", "notebook_read",
		"read_thread", "recall",
		"lsp_definition", "lsp_diagnostics", "lsp_document_symbols",
		"lsp_hover", "lsp_references", "lsp_workspace_symbols",
		"write_file", "replace_in_file", "apply_patch", "edit_lines",
	}
	for _, tool := range eligibleBuiltins {
		if !ExperienceToolReplayEligible(tool) {
			t.Errorf("builtin %q should be replay-eligible", tool)
		}
		if ok, reason := ExperienceActionReplayEligible(tool, map[string]any{}); !ok || reason != "" {
			t.Errorf("action %q = (%v, %q), want eligible", tool, ok, reason)
		}
	}

	// Foreground bash is eligible; background bash is ineligible.
	for _, args := range []map[string]any{
		{"command": "echo hi"},
		{"command": "echo hi", "mode": "foreground"},
	} {
		if ok, reason := ExperienceActionReplayEligible("bash", args); !ok || reason != "" {
			t.Errorf("foreground bash %v = (%v, %q), want eligible", args, ok, reason)
		}
	}
	for _, args := range []map[string]any{
		{"command": "echo hi", "mode": "background"},
		{"command": "echo hi", "mode": "foreground", "yield_sec": 1},
	} {
		if ok, reason := ExperienceActionReplayEligible("bash", args); ok || reason != "background_shell_action" {
			t.Errorf("potentially asynchronous bash %v = (%v, %q), want (false, background_shell_action)", args, ok, reason)
		}
	}

	// MCP permissions: read and write eligible; exec and blank ineligible.
	if !ExperienceSpecReplayEligible("mcp__docs__read", "read") {
		t.Error("mcp read should be eligible")
	}
	if !ExperienceSpecReplayEligible("mcp__docs__write", "write") {
		t.Error("mcp write should be eligible")
	}
	if ExperienceSpecReplayEligible("mcp__shell__run", "exec") {
		t.Error("mcp exec must be ineligible")
	}
	if ExperienceSpecReplayEligible("mcp__shell__blank", "") {
		t.Error("mcp blank permission must be ineligible")
	}

	ineligible := []string{
		"", "   ", "edit_go", "lsp_rename", "notebook_update",
		"eval", "eval_create", "eval_control", "job_wait", "wakeup_schedule", "debug_eval",
		"start_task", "spawn_subagent", "resume_subagent", "wait_subagent", "list_subagents",
		"apply_experience", "adopt_experience", "recall_experiences", "propose_experience", "assess_cognition", "read_knowledge",
		"note_write", "unknown_tool",
	}
	for _, tool := range ineligible {
		if ExperienceToolReplayEligible(tool) {
			t.Errorf("tool %q must be ineligible", tool)
		}
		if ok, reason := ExperienceActionReplayEligible(tool, map[string]any{}); ok || reason != "ineligible_action_tool" {
			t.Errorf("action %q = (%v, %q), want (false, ineligible_action_tool)", tool, ok, reason)
		}
	}

	// Trace containing an ineligible tool is classified as observation_only.
	x := experienceTestExperienceWithStep()
	x.Origin.Trace.Steps[0].Tool = "edit_go"
	if mode, reason := x.ExecutionEligibility(); mode != ExperienceEligibilityObservationOnly || reason != "ineligible_action_tool" {
		t.Fatalf("trace with edit_go = (%q, %q), want (observation_only, ineligible_action_tool)", mode, reason)
	}
}
