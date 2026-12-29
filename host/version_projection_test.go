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

func TestHarnessProjectionPreservesFrozenSessionShapes(t *testing.T) {
	const row = `{"sessionId":"s","harness":"agy","goal":"review","resourceRevision":"revision"}`
	for method, fixture := range map[string]string{
		hostapi.MethodGetSession:               row,
		hostapi.MethodSessionCreateWithContext: row,
		hostapi.MethodGetSessionRow:            `{"session":` + row + `}`,
		hostapi.MethodListSessions:             `{"sessions":[` + row + `]}`,
		hostapi.MethodListSessionRows:          `{"sessions":[{"session":` + row + `}]}`,
	} {
		for minor := 0; minor <= hostapi.APIMinor; minor++ {
			out, err := ProjectResponse(minor, method, json.RawMessage(fixture))
			if err != nil || !strings.Contains(string(out), `"goal":"review"`) || strings.Contains(string(out), `"harness":"agy"`) != (minor >= 10) || strings.Contains(string(out), `"resourceRevision"`) != (minor >= 4) {
				t.Errorf("1.%d %s: %s %v", minor, method, out, err)
			}
		}
	}
}

func TestLegacySessionProjectionNeverRelabelsCustomExecutors(t *testing.T) {
	const custom = `{"sessionId":"hidden","harness":"my-agent"}`
	const known = `{"sessionId":"visible","harness":"omp"}`
	for _, minor := range []int{9, 10, 11, 12} {
		for method, raw := range map[string]string{
			hostapi.MethodGetSession:    custom,
			hostapi.MethodGetSessionRow: `{"session":` + custom + `}`,
			hostapi.MethodHarnessState:  `{"harness":"my-agent","status":"running"}`,
		} {
			out, err := ProjectResponse(minor, method, json.RawMessage(raw))
			if minor < 12 && (hostapi.CodeOf(err) != hostapi.CodeNotSupported || out != nil) || minor == 12 && (err != nil || string(out) != raw) {
				t.Fatalf("1.%d %s: %s, %v", minor, method, out, err)
			}
		}
		for method, rows := range map[string]string{
			hostapi.MethodListSessions:    custom + "," + known,
			hostapi.MethodListSessionRows: `{"session":` + custom + `},{"session":` + known + `}`,
		} {
			raw, err := ProjectResponse(minor, method, json.RawMessage(`{"sessions":[`+rows+`],"nextPageToken":"next"}`))
			if err != nil || strings.Contains(string(raw), "hidden") != (minor >= 12) || !strings.Contains(string(raw), "visible") || !strings.Contains(string(raw), `"nextPageToken":"next"`) {
				t.Fatalf("1.%d %s: %s, %v", minor, method, raw, err)
			}
		}
	}
}

func TestDisplayThoughtIsNegotiatedSeparatelyFromAnswer(t *testing.T) {
	const fixture = `{"messages":[{"seq":1,"kind":"assistant","contentState":"visible","text":"answer","displayThought":"public summary","rowBytes":45},{"seq":2,"kind":"tool_call","contentState":"visible","rowBytes":52,"displayThought":"second summary"}],"hasMore":true,"nextBefore":1}`
	for minor := 1; minor <= hostapi.APIMinor; minor++ {
		raw, err := ProjectResponse(minor, hostapi.MethodMessageViews, json.RawMessage(fixture))
		if err != nil {
			t.Fatal(err)
		}
		var p hostapi.MessageViewsPage
		if err := json.Unmarshal(raw, &p); err != nil || len(p.Messages) != 2 || !p.HasMore || p.NextBefore != 1 || p.Messages[0].Text != "answer" || p.Messages[1].Text != "" {
			t.Fatalf("1.%d: lost answer or cursor: %s", minor, raw)
		}
		if minor < 9 && strings.Contains(string(raw), "displayThought") || minor >= 9 && (p.Messages[0].DisplayThought != "public summary" || p.Messages[1].DisplayThought != "second summary") {
			t.Fatalf("1.%d: wrong display scope: %s", minor, raw)
		}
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
