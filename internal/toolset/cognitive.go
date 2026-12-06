package toolset

import (
	"context"

	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/protocol"
)

// CognitiveAccess is bound to one session/run by Engine, never by model input.
// It can propose and inspect; host approvals remain outside this interface.
type CognitiveAccess interface {
	CognitiveCall(context.Context, string, map[string]any) (protocol.ToolResult, error)
}

func (s *Set) registerCognitiveTools() {
	if s.cognitive == nil {
		return
	}
	specs := []protocol.ToolSpec{
		{Name: "recall_experiences", Description: "Find condition-bound procedures and counterexamples relevant to the task. Relevance is not correctness; only adopt_experience checks present applicability. Matches report executionEligibility: exact_replay (1-8 eligible observed steps) or observation_only (9-16 observed steps or ineligible/truncated/incomplete traces; strategy guidance only, not replayable with apply_experience).", Permission: "read", Parameters: obj(map[string]any{"query": str()}, "query")},
		{Name: "adopt_experience", Description: "Check an experience's current preconditions and record adoption for this run. Returns a bounded strategy and executionEligibility; adoption is not execution or success. Observation-only experiences (9-16 steps or ineligible actions) provide strategy guidance only and cannot be replayed via apply_experience.", Permission: "read", Parameters: obj(map[string]any{"id": str(), "version": map[string]any{"type": "integer", "minimum": 1}}, "id", "version")},
		{Name: "apply_experience", Description: "Apply an exact_replay adopted procedure with 1 to 8 explicit ordinary tool actions matching the observed trace. Core enforces the unified execution-eligibility policy before admission or partial execution: observation_only traces (9-16 steps, truncated/incomplete, or ineligible tools), unknown/disallowed tools, background bash (mode=background), and exec-permission MCP tools are rejected before any action runs. Foreground bash remains explicitly authorized under the run's normal tool policy/hooks/budget. Core then checks the expected outcome before the run continues (outcomeCheck: held, not_held or not_observed). Never replays a previous application.", Permission: "read", MutatesWorkspace: true, Parameters: obj(map[string]any{"id": str(), "adoptionId": str(), "actions": map[string]any{"type": "array", "minItems": 1, "maxItems": knowledge.MaxExperienceReplaySteps, "items": obj(map[string]any{"tool": str(), "arguments": map[string]any{"type": "object"}}, "tool", "arguments")}}, "id", "adoptionId", "actions")},
		{Name: "propose_experience", Description: "Propose a conditional lesson from this run's observable actions (Core records up to 16 observed steps; 1-8 eligible steps support exact_replay while 9-16 steps or ineligible tools remain observation_only). It remains pending until the run ends; Core records its real source and validates using existing host-bound checks. No model-assigned evidence, success or authority.", Permission: "read", Parameters: obj(map[string]any{"proposal": map[string]any{"type": "object"}}, "proposal")},
		{Name: "assess_cognition", Description: "Assess exact cognitive records for this task: facts, assumptions, unknowns and conflicts. Request evidence, ask, defer or stop when prerequisites are not established. No action authorization is granted.", Permission: "read", Parameters: obj(map[string]any{"query": str(), "ids": map[string]any{"type": "array", "maxItems": 16, "items": str()}, "action": map[string]any{"type": "string", "enum": []string{"continue", "gather_evidence", "ask", "defer", "stop"}}}, "query", "action")},
	}
	for _, spec := range specs {
		name := spec.Name
		s.add(spec, func(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
			return s.cognitive.CognitiveCall(ctx, name, args)
		})
	}
}
