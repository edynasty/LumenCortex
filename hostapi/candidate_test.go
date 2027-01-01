package hostapi

import (
	"slices"
	"testing"
)

func TestCandidateNegotiationAndCapabilities(t *testing.T) {
	for _, name := range []string{"goal.createV2", "goal.getV2", "goal.budget.getV2", "bot.dispatch.prepareOrderV2", "bot.dispatch.workOrderV2", "bot.dispatch.authorizeV2", "bot.dispatch.startV2", "bot.dispatch.revokeV2", "bot.dispatch.evidenceV2"} {
		m, ok := LookupMethod(name)
		if !ok || MethodAvailableAt(m, 20) || !MethodAvailableAt(m, 21) {
			t.Errorf("%s unavailable at 1.21 or leaked at 1.20", name)
			continue
		}
		if !IsDispatchMethod(name) {
			if !IsGoalMethod(name) {
				t.Error(name)
			}
			continue
		}
		need := append(DispatchRequired(name), m.Capability)
		for _, c := range []string{CapBotInspect, CapBotBindingManage, CapDispatchInspect} {
			if !slices.Contains(need, c) {
				t.Error(name, c)
			}
		}
		if name == "bot.dispatch.revokeV2" {
			if !slices.Contains(need, CapDispatchControl) || slices.Contains(need, CapDispatchExecute) || slices.Contains(need, CapExecutionIntent) {
				t.Fatal("emergency control requires execution rights", need)
			}
			continue
		}
		for _, c := range []string{CapBotInteract, CapBotMemoryRead, CapGoalInspect} {
			if !slices.Contains(need, c) {
				t.Error(name, c)
			}
		}
		if m.Kind == KindCommand {
			for _, c := range []string{CapExecutionIntent, CapWorkspace, CapDispatchExecute, CapBotManage, CapGoalManage, CapGoalAuthorize} {
				if !slices.Contains(need, c) {
					t.Error(name, c)
				}
			}
		}
	}
}
