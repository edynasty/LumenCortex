package toolset

import (
	"context"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/protocol"
)

type stubCognitiveAccess struct{}

func (stubCognitiveAccess) CognitiveCall(context.Context, string, map[string]any) (protocol.ToolResult, error) {
	return protocol.ToolResult{OK: true}, nil
}

func TestCognitiveExperienceSchemaPinsNarrowedA2Policy(t *testing.T) {
	set, err := New(Options{
		Workspace: t.TempDir(),
		Policy:    PolicyWorkspace,
		Cognitive: stubCognitiveAccess{},
	})
	if err != nil {
		t.Fatal(err)
	}
	specs := make(map[string]protocol.ToolSpec)
	for _, spec := range set.Specs(nil) {
		specs[spec.Name] = spec
	}

	apply, ok := specs["apply_experience"]
	if !ok {
		t.Fatal("apply_experience spec missing")
	}
	props, _ := apply.Parameters["properties"].(map[string]any)
	actions, _ := props["actions"].(map[string]any)
	if got, _ := actions["minItems"].(int); got != 1 {
		t.Fatalf("apply_experience actions.minItems = %v, want 1", actions["minItems"])
	}
	if knowledge.MaxExperienceReplaySteps != 8 {
		t.Fatalf("MaxExperienceReplaySteps = %d, want hard max 8", knowledge.MaxExperienceReplaySteps)
	}
	if got, _ := actions["maxItems"].(int); got != knowledge.MaxExperienceReplaySteps {
		t.Fatalf("apply_experience actions.maxItems = %v, want %d (hard max 8)", actions["maxItems"], knowledge.MaxExperienceReplaySteps)
	}
	for _, fragment := range []string{"exact_replay", "observation_only", "1 to 8", "mode=background", "before any action runs"} {
		if !strings.Contains(apply.Description, fragment) {
			t.Errorf("apply_experience description missing %q: %s", fragment, apply.Description)
		}
	}

	for name, mustContain := range map[string][]string{
		"recall_experiences": {"executionEligibility", "exact_replay", "observation_only"},
		"adopt_experience":   {"executionEligibility", "observation-only", "apply_experience"},
		"propose_experience": {"16 observed steps", "exact_replay", "observation_only"},
	} {
		spec, exists := specs[name]
		if !exists {
			t.Fatalf("missing cognitive tool spec %q", name)
		}
		for _, want := range mustContain {
			if !strings.Contains(strings.ToLower(spec.Description), strings.ToLower(want)) {
				t.Errorf("%s description missing %q: %s", name, want, spec.Description)
			}
		}
	}
}
