package hostclient

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestDeliverySDKMinimumAuthority(t *testing.T) {
	ctx := t.Context()
	ref := hostapi.IPCCommandMeta{CommandNamespace: "ns", CommandID: "cmd"}
	q := []string{hostapi.CapBotInspect, hostapi.CapBotBindingManage, hostapi.CapDispatchInspect}
	detail := slices.Concat(q, []string{hostapi.CapBotInteract, hostapi.CapBotMemoryRead, hostapi.CapGoalInspect})
	exec := slices.Concat(detail, []string{hostapi.CapDispatchExecute, hostapi.CapBotManage, hostapi.CapGoalManage, hostapi.CapGoalAuthorize, hostapi.CapWorkspace, hostapi.CapExecutionIntent})
	control := slices.Concat(q, []string{hostapi.CapBotManage, hostapi.CapGoalAuthorize, hostapi.CapDispatchControl})
	resolve := slices.Concat(q, []string{hostapi.CapBotManage, hostapi.CapGoalAuthorize, hostapi.CapDispatchResolve})
	attached := []string{hostapi.CapWorkspace, hostapi.CapDaemonDetach, hostapi.CapReceiptsDurable, hostapi.CapExecutionRead, hostapi.CapExecutionIntent, hostapi.CapWorktreesManage, hostapi.CapGitWrite}
	for _, tc := range []struct {
		method string
		grants []string
		call   func(*Client) error
	}{
		{"goal.createDelivery", []string{hostapi.CapGoalManage, hostapi.CapGoalAuthorize}, func(c *Client) error {
			_, _, err := c.GoalCreateDelivery(ctx, ref, hostapi.GoalCreateRequestV2{Acceptance: hostapi.Candidate{Mode: "checks"}})
			return err
		}},
		{"bot.dispatch.merge", exec, func(c *Client) error {
			_, _, err := c.DispatchMerge(ctx, ref, hostapi.DispatchMergeRequest{})
			return err
		}},
		{"bot.dispatch.merges", detail, func(c *Client) error {
			_, err := c.DispatchMerges(ctx, hostapi.MergeQuery{BotID: "bot", GoalID: "g"})
			return err
		}},
		{"bot.dispatch.cancelMerge", control, func(c *Client) error {
			_, _, err := c.DispatchCancelMerge(ctx, ref, hostapi.MergeDecision{})
			return err
		}},
		{"bot.dispatch.resolveMerge", resolve, func(c *Client) error {
			_, _, err := c.DispatchResolveMerge(ctx, ref, hostapi.MergeResolution{})
			return err
		}},
		{"worktrees.verifyAndApply", attached, func(c *Client) error {
			_, _, err := c.WorktreesVerifyAndApply(ctx, ref, hostapi.WorktreesVerifyApplyRequest{Scope: hostapi.Scope{WorkspaceID: "w"}, AttachmentID: "a", DeliveryOID: strings.Repeat("d", 40)})
			return err
		}},
		{"worktrees.pendingApply", attached, func(c *Client) error {
			_, err := c.WorktreesPendingApply(ctx, hostapi.WorktreesPendingApplyRequest{Scope: hostapi.Scope{WorkspaceID: "w"}, AttachmentID: "a"})
			return err
		}},
		{"worktrees.resolveApply", attached, func(c *Client) error {
			_, _, err := c.WorktreesResolveApply(ctx, ref, hostapi.ApplyResolution{Scope: hostapi.Scope{WorkspaceID: "w"}, AttachmentID: "a", Namespace: "old", CommandID: "original"})
			return err
		}},
	} {
		t.Run(tc.method, func(t *testing.T) {
			tr := &p3cSDKTransport{result: json.RawMessage(`{}`), receipt: &hostapi.CommandReceipt{CommandNamespace: ref.CommandNamespace, CommandID: ref.CommandID, Durability: hostapi.ReceiptDurabilityDurable, Phase: hostapi.PhaseSettled, Outcome: hostapi.OutcomeSucceeded}}
			if tc.method == "worktrees.pendingApply" {
				tr.result = json.RawMessage(`{"namespace":"retired","commandId":"original","state":"partial","proofDigest":"sha256:` + strings.Repeat("a", 64) + `","deliveryOid":"` + strings.Repeat("d", 40) + `"}`)
			}
			if tc.method == "worktrees.verifyAndApply" {
				tr.result = json.RawMessage(`{"state":"applied","proofDigest":"sha256:` + strings.Repeat("a", 64) + `","deliveryOid":"` + strings.Repeat("d", 40) + `"}`)
			}
			c := p3cSDKClient(tr, "1.21", hostapi.TransportDaemon, tc.grants...)
			if err := tc.call(c); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
				t.Fatalf("1.21: %v", err)
			}
			c.handshake.HostAPI = "1.22"
			for i, grant := range tc.grants {
				c.handshake.Capabilities[i].Permitted = false
				if err := tc.call(c); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
					t.Fatalf("without %s: %v", grant, err)
				}
				c.handshake.Capabilities[i].Permitted = true
			}
			if err := tc.call(c); err != nil || !slices.Equal(tr.calls, []string{tc.method}) {
				t.Fatalf("minimum grants: calls=%v err=%v", tr.calls, err)
			}
			if tc.method == "worktrees.resolveApply" {
				var target hostapi.ApplyResolution
				if json.Unmarshal(tr.raw, &target) != nil || target.Namespace != "old" || target.CommandID != "original" || tr.commandMeta.CommandID != ref.CommandID {
					t.Fatalf("resolution mixed original and fresh identities: %s %+v", tr.raw, tr.commandMeta)
				}
			}
		})
	}
}

func TestDeliveryApplyRetainsEvidenceWithoutReportingSuccess(t *testing.T) {
	ref := hostapi.IPCCommandMeta{CommandNamespace: "ns", CommandID: "apply"}
	digest := "sha256:" + strings.Repeat("c", 64)
	tr := &p3cSDKTransport{receipt: &hostapi.CommandReceipt{CommandNamespace: "ns", CommandID: "apply", Durability: hostapi.ReceiptDurabilityDurable, Phase: hostapi.PhaseSettled, Outcome: hostapi.OutcomeUnknown, DispositionRef: "outcome_unknown"}}
	c := p3cSDKClient(tr, "1.22", hostapi.TransportDaemon, hostapi.SupportedCapabilities()...)
	req := hostapi.WorktreesVerifyApplyRequest{Scope: hostapi.Scope{WorkspaceID: "ws"}, AttachmentID: "a", DeliveryOID: strings.Repeat("d", 40)}
	for _, state := range []string{"partial", "outcome_unknown"} {
		tr.result = json.RawMessage(`{"state":"` + state + `","proofDigest":"` + digest + `","deliveryOid":"` + req.DeliveryOID + `"}`)
		view, receipt, err := c.WorktreesVerifyAndApply(t.Context(), ref, req)
		if hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown || receipt != tr.receipt || view.ProofDigest != digest || view.State != state {
			t.Fatalf("lost proof or reported success: %+v %+v %v", view, receipt, err)
		}
	}
	bad := req
	bad.Scope.SessionID = "session"
	if _, _, err := c.WorktreesVerifyAndApply(t.Context(), ref, bad); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("session-scope checkout write: %v", err)
	}
	tr.receipt.CommandID = "another"
	if view, _, err := c.WorktreesVerifyAndApply(t.Context(), ref, req); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown || view.ProofDigest != "" || len(tr.calls) != 3 {
		t.Fatalf("retried or accepted unrelated proof: %+v %v", view, err)
	}
}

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

func TestDelegationSDKMinimumAuthority(t *testing.T) {
	ctx := t.Context()
	ref := hostapi.IPCCommandMeta{CommandNamespace: "ns", CommandID: "cmd"}
	q := []string{hostapi.CapBotInspect, hostapi.CapBotBindingManage, hostapi.CapDispatchInspect}
	detail := slices.Concat(q, []string{hostapi.CapBotInteract, hostapi.CapBotMemoryRead, hostapi.CapGoalInspect})
	exec := slices.Concat(detail, []string{hostapi.CapDispatchExecute, hostapi.CapBotManage, hostapi.CapGoalManage, hostapi.CapGoalAuthorize, hostapi.CapWorkspace, hostapi.CapExecutionIntent})
	control := slices.Concat(q, []string{hostapi.CapBotManage, hostapi.CapGoalAuthorize, hostapi.CapDispatchControl})
	holds := []string{hostapi.CapWorkspace, hostapi.CapDaemonDetach, hostapi.CapWorktreesManage, hostapi.CapExecutionRead}
	parent := []string{hostapi.CapWorkspace, hostapi.CapDaemonDetach, hostapi.CapReceiptsDurable, hostapi.CapExecutionRead, hostapi.CapExecutionIntent, hostapi.CapHubControl, hostapi.CapWP8HubView, hostapi.CapSessionsRead, hostapi.CapSessionsWrite, hostapi.CapExecutionStart}
	for _, tc := range []struct {
		method string
		grants []string
		call   func(*Client) error
	}{
		{"goal.budget.updateV2", []string{hostapi.CapGoalManage, hostapi.CapGoalAuthorize}, func(c *Client) error {
			_, _, err := c.GoalBudgetUpdateV2(ctx, ref, hostapi.GoalBudgetUpdateRequestV2{BotID: "muse"})
			return err
		}},
		{"bot.delegation.prepare", exec, func(c *Client) error {
			_, _, err := c.DelegationPrepare(ctx, ref, hostapi.PrepareEnvelopeRequest{BotID: "muse"})
			return err
		}},
		{"bot.delegation.authorize", exec, func(c *Client) error {
			_, _, err := c.DelegationAuthorize(ctx, ref, hostapi.EnvelopeCAS{BotID: "muse"})
			return err
		}},
		{"bot.delegation.revoke", control, func(c *Client) error {
			_, _, err := c.DelegationRevoke(ctx, ref, hostapi.EnvelopeCAS{BotID: "muse"})
			return err
		}},
		{"bot.delegation.list", detail, func(c *Client) error {
			_, err := c.DelegationList(ctx, hostapi.EnvelopeQuery{BotID: "muse"})
			return err
		}},
		{"worktrees.dispatchHolds", holds, func(c *Client) error {
			_, err := c.WorktreesDispatchHolds(ctx, hostapi.DispatchHoldQuery{Scope: hostapi.Scope{WorkspaceID: "w"}, AttachmentID: "a"})
			return err
		}},
		{"worktrees.resolveDispatchHold", slices.Concat(holds, []string{hostapi.CapReceiptsDurable, hostapi.CapDispatchResolve}), func(c *Client) error {
			_, _, err := c.WorktreesResolveDispatchHold(ctx, ref, hostapi.DispatchHoldResolution{Scope: hostapi.Scope{WorkspaceID: "w"}, AttachmentID: "a"})
			return err
		}},
		{"hub.respawnDriftedTask", parent, func(c *Client) error {
			_, _, err := c.HubRespawnDriftedTask(ctx, ref, hostapi.HubRespawnDriftedRequest{Scope: hostapi.Scope{WorkspaceID: "w", SessionID: "parent"}, AttachmentID: "a"})
			return err
		}},
	} {
		t.Run(tc.method, func(t *testing.T) {
			tr := &p3cSDKTransport{result: json.RawMessage(`{}`), receipt: &hostapi.CommandReceipt{CommandNamespace: ref.CommandNamespace, CommandID: ref.CommandID, Durability: hostapi.ReceiptDurabilityDurable, Phase: hostapi.PhaseSettled, Outcome: hostapi.OutcomeSucceeded}}
			c := p3cSDKClient(tr, "1.22", hostapi.TransportDaemon, tc.grants...)
			if err := tc.call(c); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
				t.Fatalf("1.22: %v", err)
			}
			c.handshake.HostAPI = "1.23"
			for i, grant := range tc.grants {
				c.handshake.Capabilities[i].Permitted = false
				if err := tc.call(c); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
					t.Fatalf("without %s: %v", grant, err)
				}
				c.handshake.Capabilities[i].Permitted = true
			}
			if err := tc.call(c); err != nil || !slices.Equal(tr.calls, []string{tc.method}) {
				t.Fatalf("minimum grants: calls=%v err=%v", tr.calls, err)
			}
		})
	}
}
