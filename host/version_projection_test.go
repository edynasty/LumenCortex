package host

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestLegacyReconciliationReceiptProjectionKeepsUncertainty(t *testing.T) {
	original := hostapi.NewError(hostapi.CodeOutcomeUnknown, "").WithDetails(hostapi.CommandReceipt{
		CommandNamespace: "ns", CommandID: "delete", Phase: hostapi.PhaseSettled,
		Durability: hostapi.ReceiptDurabilityDurable, DispositionRef: "cleanup_pending",
		Outcome: hostapi.OutcomeSucceeded, SessionEpoch: "7",
	})
	for _, tc := range []struct {
		minor       int
		wantEpoch   string
		wantOutcome hostapi.Outcome
		wantDurable string
	}{
		{0, "", hostapi.OutcomeUnknown, hostapi.ReceiptDurabilityProcess},
		{1, "7", hostapi.OutcomeUnknown, hostapi.ReceiptDurabilityProcess},
		{2, "7", hostapi.OutcomeUnknown, hostapi.ReceiptDurabilityProcess},
		{3, "7", hostapi.OutcomeSucceeded, hostapi.ReceiptDurabilityDurable},
	} {
		projected, ok := hostapi.AsError(ProjectError(tc.minor, original))
		if !ok || projected.Code != original.Code || projected.Retry != original.Retry {
			t.Fatalf("1.%d error = %+v", tc.minor, projected)
		}
		var receipt hostapi.CommandReceipt
		if err := json.Unmarshal(projected.Details, &receipt); err != nil {
			t.Fatal(err)
		}
		if receipt.CommandID != "delete" || receipt.DispositionRef != "cleanup_pending" ||
			receipt.Outcome != tc.wantOutcome || receipt.SessionEpoch != tc.wantEpoch || receipt.Durability != tc.wantDurable {
			t.Errorf("1.%d reconciliation receipt = %+v", tc.minor, receipt)
		}
	}
}

// daemon.drain carries the same nested WorkspaceView as workspace.list. Fresh results and
// durable replays are both projected from the stored canonical bytes, so this one function
// decides both wire forms; the canonical bytes themselves keep the 1.4 field.
func TestDaemonDrainResultProjectsWorkspaceRevisionPerMinor(t *testing.T) {
	canonical, err := json.Marshal(hostapi.DaemonDrainResult{
		State: "quiescing", Unconfirmed: true,
		Workspaces: []hostapi.ManagedWorkspaceView{{
			Workspace: hostapi.WorkspaceView{WorkspaceID: "ws_1", Path: "/w", DisplayName: "w", ResourceRevision: "rev-1"},
			State:     "ready", Attachments: 1, KeepOpen: true, DBIncarnation: "inc",
			Inventory: hostapi.HostResourceInventoryView{ActiveRunSessions: []string{"s1"}, ActiveJobs: 2},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	stored := string(canonical)
	for minor := 0; minor <= hostapi.APIMinor; minor++ {
		raw, err := ProjectResponse(minor, hostapi.MethodDaemonDrain, canonical)
		if err != nil {
			t.Fatalf("1.%d: %v", minor, err)
		}
		var got hostapi.DaemonDrainResult
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("1.%d: %v", minor, err)
		}
		wantRev := ""
		if minor >= 4 {
			wantRev = "rev-1"
		}
		w := got.Workspaces
		if got.State != "quiescing" || !got.Unconfirmed || len(w) != 1 || w[0].Workspace.ResourceRevision != wantRev ||
			w[0].Workspace.WorkspaceID != "ws_1" || !w[0].KeepOpen || w[0].DBIncarnation != "inc" ||
			w[0].Inventory.ActiveJobs != 2 || len(w[0].Inventory.ActiveRunSessions) != 1 {
			t.Errorf("1.%d drain projection = %s", minor, raw)
		}
	}
	if string(canonical) != stored {
		t.Fatalf("projection mutated the canonical result: %s", canonical)
	}
}

func TestRecoveryPlanWorktreeDigestProjection(t *testing.T) {
	canonical := mustJSON(t, hostapi.RecoveryChildPlanResult{Entries: []hostapi.RecoveryPlanEntry{
		{ChildID: "worktree", Reason: "candidate", WorktreeDigest: "sha256:" + strings.Repeat("a", 64)},
		{ChildID: "local", Reason: "not_interrupted"},
	}, Next: "next"})
	if strings.Count(string(canonical), "worktreeDigest") != 1 {
		t.Fatalf("a child without a digest must omit the field: %s", canonical)
	}
	for minor := 5; minor <= 8; minor++ {
		raw, err := ProjectResponse(minor, hostapi.MethodRecoveryChildPlan, canonical)
		if err != nil {
			t.Fatalf("1.%d: %v", minor, err)
		}
		var got hostapi.RecoveryChildPlanResult
		if err := json.Unmarshal(raw, &got); err != nil || len(got.Entries) != 2 || got.Entries[0].ChildID != "worktree" || got.Entries[0].Reason != "candidate" || got.Next != "next" {
			t.Fatalf("1.%d lost plan fields: %s %v", minor, raw, err)
		}
		if has := strings.Contains(string(raw), "worktreeDigest"); has != (minor >= 8) {
			t.Errorf("1.%d worktreeDigest present = %v: %s", minor, has, raw)
		}
	}
}
