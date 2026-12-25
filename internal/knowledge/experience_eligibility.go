package knowledge

import "strings"

const (
	// MaxExperienceReplaySteps is the hard upper bound on exact-replayed actions in apply_experience.
	// Observation preserves up to MaxExperienceSteps (16) steps; traces with 9..16 steps are valid
	// observations (observation_only) and never exact-replayed.
	MaxExperienceReplaySteps = 8

	ExperienceEligibilityExactReplay     = "exact_replay"
	ExperienceEligibilityObservationOnly = "observation_only"
)

// experienceReplayBuiltins mirrors the non-exec builtin tools permitted inside an Experience
// application callback (internal/agent/callback.go:callbackAllowedBuiltins). Foreground bash
// (never mode="background") and read/write mcp__* tools (never exec) are evaluated separately
// by the unified helpers below.
var experienceReplayBuiltins = map[string]bool{
	"read_file": true, "list_dir": true, "find_files": true, "search_text": true,
	"read_skill": true, "notebook_list": true, "notebook_read": true,
	"read_thread": true, "recall": true,
	"lsp_definition": true, "lsp_diagnostics": true, "lsp_document_symbols": true,
	"lsp_hover": true, "lsp_references": true, "lsp_workspace_symbols": true,
	"write_file": true, "replace_in_file": true, "apply_patch": true,
	"edit_lines": true,
}

// ExperienceToolReplayEligible reports whether tool is in the static exact-replay tool family
// across extraction, recall/adoption, tool schema, and runtime admission.
// Note: bash additionally requires foreground execution without an early yield, and mcp__*
// additionally requires read or write permission (never exec) at runtime.
func ExperienceToolReplayEligible(tool string) bool {
	tool = strings.TrimSpace(tool)
	if tool == "" {
		return false
	}
	if experienceReplayBuiltins[tool] || tool == "bash" {
		return true
	}
	return strings.HasPrefix(tool, "mcp__")
}

// ExperienceSpecReplayEligible evaluates tool eligibility when the tool's registered permission
// (read, write, exec) is known. For mcp__* tools, only read and write are exact-replay eligible.
func ExperienceSpecReplayEligible(tool, permission string) bool {
	tool = strings.TrimSpace(tool)
	if strings.HasPrefix(tool, "mcp__") {
		return permission == "read" || permission == "write"
	}
	return ExperienceToolReplayEligible(tool)
}

// ExperienceActionReplayEligible evaluates a concrete tool invocation against the unified
// execution-eligibility policy before admission or partial execution.
func ExperienceActionReplayEligible(tool string, args map[string]any) (bool, string) {
	tool = strings.TrimSpace(tool)
	if !ExperienceToolReplayEligible(tool) {
		return false, "ineligible_action_tool"
	}
	if tool == "bash" && args != nil {
		// An explicit yield may return before the command's effects are known.
		if _, yield := args["yield_sec"]; yield || args["mode"] == "background" {
			return false, "background_shell_action"
		}
	}
	return true, ""
}

// ExecutionEligibility classifies whether an observed ExperienceTrace can be exact-replayed via
// apply_experience (exact_replay) or is observation-only strategy guidance (observation_only).
func (t ExperienceTrace) ExecutionEligibility() (mode, reason string) {
	if len(t.Steps) == 0 {
		return ExperienceEligibilityObservationOnly, "no_observed_steps"
	}
	if t.HasTruncatedSteps() {
		return ExperienceEligibilityObservationOnly, "steps_truncated"
	}
	if t.Incomplete {
		return ExperienceEligibilityObservationOnly, "trace_incomplete"
	}
	if len(t.Steps) > MaxExperienceReplaySteps {
		return ExperienceEligibilityObservationOnly, "exceeds_exact_replay_limit"
	}
	for _, step := range t.Steps {
		if step.Outcome != "completed" && step.Outcome != "failed" {
			return ExperienceEligibilityObservationOnly, "unsettled_step"
		}
		if !ExperienceToolReplayEligible(step.Tool) {
			return ExperienceEligibilityObservationOnly, "ineligible_action_tool"
		}
	}
	return ExperienceEligibilityExactReplay, ""
}

// ExecutionEligibility returns the unified trace-level execution eligibility for this experience.
func (x Experience) ExecutionEligibility() (mode, reason string) {
	return x.Origin.Trace.ExecutionEligibility()
}
