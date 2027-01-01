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

func TestDeliveryLeastPrivilege(t *testing.T) {
	q := []string{CapBotInspect, CapBotBindingManage, CapDispatchInspect}
	detail := slices.Concat(q, []string{CapBotInteract, CapBotMemoryRead, CapGoalInspect})
	attached := []string{CapWorkspace, CapDaemonDetach, CapReceiptsDurable, CapExecutionRead, CapExecutionIntent, CapWorktreesManage, CapGitWrite}
	for name, expected := range map[string][]string{
		"bot.dispatch.merge":        slices.Concat(detail, []string{CapDispatchExecute, CapBotManage, CapGoalManage, CapGoalAuthorize, CapWorkspace, CapExecutionIntent}),
		"bot.dispatch.merges":       detail,
		"bot.dispatch.cancelMerge":  slices.Concat(q, []string{CapBotManage, CapGoalAuthorize, CapDispatchControl}),
		"bot.dispatch.resolveMerge": slices.Concat(q, []string{CapBotManage, CapGoalAuthorize, CapDispatchResolve}),
		"worktrees.verifyAndApply":  attached,
		"worktrees.resolveApply":    attached,
		"worktrees.pendingApply":    attached,
	} {
		m, ok := LookupMethod(name)
		if !ok {
			t.Errorf("missing %s", name)
			continue
		}
		var got []string
		if IsDispatchMethod(name) {
			got = append(DispatchRequired(name), m.Capability)
		} else {
			got = V17RequiredCapabilities(name, false, "")
		}
		slices.Sort(got)
		want := slices.Sorted(slices.Values(expected))
		if !slices.Equal(slices.Compact(got), want) {
			t.Errorf("%s grants %v, want %v", name, got, want)
		}
	}
}

func TestDeliveryNegotiation(t *testing.T) {
	for _, name := range []string{"goal.createDelivery", "bot.dispatch.merge", "bot.dispatch.merges", "bot.dispatch.cancelMerge", "bot.dispatch.resolveMerge", "worktrees.verifyAndApply", "worktrees.resolveApply", "worktrees.pendingApply"} {
		m, ok := LookupMethod(name)
		if !ok || MethodAvailableAt(m, 21) || !MethodAvailableAt(m, 22) {
			t.Errorf("%s not exclusively available from 1.22", name)
			continue
		}
		if name == "bot.dispatch.cancelMerge" || name == "bot.dispatch.resolveMerge" {
			need := append(DispatchRequired(name), m.Capability)
			for _, cap := range []string{CapExecutionIntent, CapDispatchExecute, CapBotMemoryRead, CapDispatchExternal} {
				if slices.Contains(need, cap) {
					t.Error(name, cap)
				}
			}
		}
	}
}

func TestDelegationContract(t *testing.T) {
	q := []string{CapBotInspect, CapBotBindingManage, CapDispatchInspect}
	detail := slices.Concat(q, []string{CapBotInteract, CapBotMemoryRead, CapGoalInspect})
	exec := slices.Concat(detail, []string{CapDispatchExecute, CapBotManage, CapGoalManage, CapGoalAuthorize, CapWorkspace, CapExecutionIntent})
	hold := []string{CapWorkspace, CapDaemonDetach, CapExecutionRead, CapWorktreesManage}
	for method, want := range map[string][]string{
		"goal.budget.updateV2": {CapGoalManage, CapGoalAuthorize}, "bot.delegation.prepare": exec, "bot.delegation.authorize": exec, "bot.delegation.list": detail,
		"bot.delegation.revoke":   slices.Concat(q, []string{CapBotManage, CapGoalAuthorize, CapDispatchControl}),
		"worktrees.dispatchHolds": hold, "worktrees.resolveDispatchHold": slices.Concat(hold, []string{CapReceiptsDurable, CapDispatchResolve}),
		"hub.respawnDriftedTask": {CapWorkspace, CapDaemonDetach, CapExecutionRead, CapReceiptsDurable, CapExecutionIntent, CapHubControl, CapWP8HubView, CapSessionsRead, CapSessionsWrite, CapExecutionStart},
	} {
		m, ok := LookupMethod(method)
		if !ok || MethodAvailableAt(m, 22) || !MethodAvailableAt(m, 23) {
			t.Errorf("%s missing at 1.23 or available at 1.22", method)
			continue
		}
		got := V17RequiredCapabilities(method, method == "hub.respawnDriftedTask", "")
		if IsDispatchMethod(method) {
			got = append(DispatchRequired(method), m.Capability)
		} else if IsGoalMethod(method) {
			if m.Capability != CapGoalManage || method != "goal.budget.updateV2" {
				t.Fatal(method)
			}
			continue
		}
		slices.Sort(got)
		if !slices.Equal(slices.Compact(got), slices.Sorted(slices.Values(want))) {
			t.Errorf("%s permissions %v, want %v", method, got, want)
		}
	}
}

func TestDispatchBatchContract(t *testing.T) {
	const name = "bot.dispatch.startBatch"
	m, ok := LookupMethod(name)
	if !ok || !IsDispatchMethod(name) || MethodAvailableAt(m, 23) || !MethodAvailableAt(m, 24) {
		t.Fatal("missing minor 24 batch boundary")
	}
	got := append(DispatchRequired(name), m.Capability)
	slices.Sort(got)
	want := []string{CapBotInspect, CapBotBindingManage, CapDispatchInspect, CapBotInteract, CapBotMemoryRead, CapGoalInspect, CapDispatchExecute, CapBotManage, CapGoalManage, CapGoalAuthorize, CapWorkspace, CapExecutionIntent}
	slices.Sort(want)
	if !slices.Equal(slices.Compact(got), want) {
		t.Fatal("batch capability drift", got)
	}
}
