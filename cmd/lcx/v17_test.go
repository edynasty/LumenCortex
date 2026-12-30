package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestV17ExplicitDaemonGrants(t *testing.T) {
	explicit := []string{
		hostapi.CapGitWrite, hostapi.CapGitPush, hostapi.CapWorktreesManage,
		hostapi.CapFilesLocalTarget, hostapi.CapAgentsPromptRead, hostapi.CapHubControl,
		hostapi.CapExecutionShell, hostapi.CapSessionsToolOutputsRead, hostapi.CapSkillsWrite,
		hostapi.CapTaskStateEdit, hostapi.CapTaskStateRead, hostapi.CapExecutionStart,
		hostapi.CapExternalHarness, hostapi.CapGitHistory,
		hostapi.CapBotInspect, hostapi.CapBotManage, hostapi.CapBotInteract,
		hostapi.CapBotMemoryRead, hostapi.CapBotMemoryWrite, hostapi.CapBotBindingManage,
		hostapi.CapGoalInspect, hostapi.CapGoalManage, hostapi.CapGoalAuthorize,
		hostapi.CapCardRead, hostapi.CapCardAnswer, hostapi.CapCardManage,
		hostapi.CapRoutineRead, hostapi.CapRoutineApprove, hostapi.CapRoutineManage, hostapi.CapRoutineRevoke,
		hostapi.CapNotificationRead, hostapi.CapNotificationRetry, hostapi.CapNotificationManage, hostapi.CapNotificationTest,
		hostapi.CapDispatchInspect, hostapi.CapDispatchExecute, hostapi.CapDispatchControl, hostapi.CapDispatchExternal, hostapi.CapDispatchResolve,
	}
	all := parseGrantsFlag("all")
	for _, cap := range explicit {
		if slices.Contains(all, cap) {
			t.Errorf("--grants all implicitly grants %s", cap)
		}
	}
	if got := parseGrantsFlag(strings.Join(explicit, ", ")); !slices.Equal(got, explicit) {
		t.Fatalf("explicit grant list %v", got)
	}
}
