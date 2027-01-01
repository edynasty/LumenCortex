package hostclient

import (
	"slices"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestCandidateSDKMinimumAuthority(t *testing.T) {
	q := []string{hostapi.CapBotInspect, hostapi.CapBotBindingManage, hostapi.CapDispatchInspect}
	detail := slices.Concat(q, []string{hostapi.CapBotInteract, hostapi.CapBotMemoryRead, hostapi.CapGoalInspect})
	execute := slices.Concat(detail, []string{hostapi.CapDispatchExecute, hostapi.CapBotManage, hostapi.CapGoalManage, hostapi.CapGoalAuthorize, hostapi.CapWorkspace, hostapi.CapExecutionIntent})
	stop := slices.Concat(q, []string{hostapi.CapBotManage, hostapi.CapGoalAuthorize, hostapi.CapDispatchControl})
	resolve := slices.Concat(q, []string{hostapi.CapBotManage, hostapi.CapGoalAuthorize, hostapi.CapDispatchResolve})
	for method, grants := range map[string][]string{
		hostapi.MethodGoalCreateV2: {hostapi.CapGoalManage, hostapi.CapGoalAuthorize}, hostapi.MethodGoalGetV2: {hostapi.CapGoalInspect}, hostapi.MethodGoalBudgetGetV2: {hostapi.CapGoalInspect},
		hostapi.MethodDispatchWorkOrderV2: detail, hostapi.MethodDispatchEvidenceV2: detail, hostapi.MethodDispatchAuthorizeV2: execute, hostapi.MethodDispatchStartV2: execute, hostapi.MethodDispatchPrepareOrderV2: execute,
		hostapi.MethodDispatchRevokeV2: stop, hostapi.MethodDispatchEffectResolve: resolve,
	} {
		t.Run(method, func(t *testing.T) {
			client := func(caps []string) *Client {
				return p3cSDKClient(&p3cSDKTransport{}, "1.21", hostapi.TransportDaemon, caps...)
			}
			if err := client(grants).requireBot(method); err != nil {
				t.Fatal("minimum grants rejected", err)
			}
			for i, missing := range grants {
				c := client(slices.Concat(grants[:i], grants[i+1:]))
				if err := c.requireBot(method); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
					t.Fatalf("not advertised %s: %v", missing, err)
				}
				c.handshake.Capabilities = append(c.handshake.Capabilities, hostapi.CapabilityStatus{Name: missing, Supported: true, Available: true})
				if err := c.requireBot(method); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
					t.Fatalf("missing %s: %v", missing, err)
				}
			}
			if method == hostapi.MethodDispatchRevokeV2 && client(resolve).requireBot(method) == nil || method == hostapi.MethodDispatchEffectResolve && client(stop).requireBot(method) == nil {
				t.Fatal("control/resolve confused")
			}
		})
	}
}
