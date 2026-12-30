//go:build darwin || linux

package daemon

import (
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestGoalIPCContractAndContinuity(t *testing.T) {
	p := &goalProvider{replies: []string{"not complete", `{"result":"private result"}`}}
	f, b, spec := goalHome(t, p)
	create := hostapi.GoalCreateRequest{BotID: b.id, Mode: spec.Mode, Objective: spec.Objective, Acceptance: hostapi.GoalAcceptance(spec.Acceptance), Limits: hostapi.CampaignLimits(spec.Limits)}
	for _, cap := range daemonHandshakeCapabilities(f.d.clients.Gate("owner"), 15) {
		if hostapi.IsGoalCapability(cap.Name) {
			t.Fatalf("1.15 advertised %s", cap.Name)
		}
	}
	if _, he, _ := callDaemonRPCRawVersion(t, f.cli, f.token, "1.15", hostapi.MethodGoalCreate, create, f.meta("old")); he == nil || he.Code != hostapi.CodeNotSupported {
		t.Fatalf("old client admitted: %v", he)
	}
	draft := botRPC[hostapi.GoalResult](t, f, hostapi.MethodGoalCreate, create, "draft")
	if draft.State != "draft" || draft.GoalID == "" || len(p.calls()) != 0 {
		t.Fatal(draft)
	}
	changed := create
	changed.Objective = "other"
	if _, he, _ := callDaemonRPC[hostapi.GoalResult](t, f.cli, f.token, hostapi.MethodGoalCreate, changed, f.meta("draft")); he == nil || he.Code != hostapi.CodeIdempotencyConflict {
		t.Fatalf("different intent: %v", he)
	}
	get := hostapi.GoalGetRequest{BotID: b.id, GoalID: draft.GoalID}
	control := hostapi.GoalControlRequest{BotID: b.id, GoalID: draft.GoalID, Revision: draft.Revision}
	for i, enabled := range []bool{false, true} {
		r := botRPC[hostapi.GoalResult](t, f, hostapi.MethodSessionContinuousSet, hostapi.GoalPolicyRequest{BotID: b.id, GoalID: draft.GoalID, Revision: control.Revision, Enabled: enabled}, []string{"off", "on"}[i])
		policy := botRPC[hostapi.GoalPolicyView](t, f, hostapi.MethodSessionContinuousGet, get, "")
		if policy.Enabled != enabled || policy.SessionID == "" || r.State != "draft" || len(p.calls()) != 0 {
			t.Fatal(policy, r)
		}
		control.Revision = r.Revision
	}
	authorized := botRPC[hostapi.GoalResult](t, f, hostapi.MethodGoalAuthorize, control, "allow")
	g := waitGoal(t, b, draft.GoalID, "completed")
	waitBotSettlement(t, b)
	if again := botRPC[hostapi.GoalResult](t, f, hostapi.MethodGoalAuthorize, control, "allow"); again != authorized {
		t.Fatalf("retry changed receipt: %+v", again)
	}
	if got := botRPC[hostapi.GoalResult](t, f, hostapi.MethodGoalCreate, create, "draft"); got != draft {
		t.Fatalf("retry created another draft: %+v", got)
	}
	v := botRPC[hostapi.GoalView](t, f, hostapi.MethodGoalGet, get, "")
	if v.Final != p.replies[1] || v.Revision != g.Revision || v.Objective != spec.Objective || v.Budget.Requests != 2 || len(p.calls()) != 2 {
		t.Fatalf("accepted output: %+v", v)
	}
	for _, method := range []string{hostapi.MethodGoalAttempts, hostapi.MethodGoalEvidence, hostapi.MethodGoalDecisions} {
		h := botRPC[hostapi.GoalHistoryView](t, f, method, hostapi.GoalHistoryRequest{BotID: b.id, GoalID: g.ID, After: 1, Limit: 10}, "")
		if len(h.Attempts) != 1 || h.Attempts[0].Decision != "completed" || h.Attempts[0].Fence != 2 || h.Attempts[0].Evidence != 1 {
			t.Fatalf("%s: %+v", method, h)
		}
	}
	for _, id := range []string{"draft", "allow"} {
		rec, err := f.d.globalReceipts.Get(t.Context(), f.ns, id, "owner")
		if err != nil || !strings.HasPrefix(rec.IntentDigest, "hmac-sha256:") || strings.Contains(rec.ResultJSON, create.Objective) || strings.Contains(rec.ResultJSON, "private result") || strings.Contains(rec.ResultJSON, v.ControlSessionID) {
			t.Fatalf("unsafe receipt %s: %v", id, err)
		}
	}
	if _, err := f.d.clients.SetGrants("owner", slices.DeleteFunc(allIPCGrants(), hostapi.IsGoalCapability)); err != nil {
		t.Fatal(err)
	}
	if _, he, _ := callDaemonRPC[hostapi.GoalView](t, f.cli, f.token, hostapi.MethodGoalGet, get, nil); he == nil || he.Code != hostapi.CodePermissionDenied {
		t.Fatalf("query after revocation: %v", he)
	}
	if _, he, _ := callDaemonRPC[hostapi.CommandReceipt](t, f.cli, f.token, hostapi.MethodCommandReceipt, hostapi.ReceiptRequest{CommandNamespace: f.ns, CommandID: "allow"}, nil); he == nil || he.Code != hostapi.CodePermissionDenied {
		t.Fatalf("receipt after revocation: %v", he)
	}
}

func TestGoalIPCWatchControl(t *testing.T) {
	p := &goalProvider{replies: []string{"unexpected"}}
	f, b, spec := goalHome(t, p)
	src, err := b.engine.BotStore().CreateGoal(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	r := botRPC[hostapi.GoalResult](t, f, hostapi.MethodGoalCreate, hostapi.GoalCreateRequest{BotID: b.id, Mode: "watch", Source: src.ControlSessionID, EventType: "run.stopped", Objective: spec.Objective, Acceptance: hostapi.GoalAcceptance(spec.Acceptance), Limits: hostapi.CampaignLimits(spec.Limits)}, "watch")
	for _, step := range []struct{ method, state string }{{hostapi.MethodGoalAuthorize, "waiting_event"}, {hostapi.MethodGoalPause, "paused"}, {hostapi.MethodGoalResume, "waiting_event"}, {hostapi.MethodGoalCancel, "cancelled"}} {
		old := hostapi.GoalControlRequest{BotID: b.id, GoalID: r.GoalID, Revision: r.Revision}
		r = botRPC[hostapi.GoalResult](t, f, step.method, old, step.method)
		if r.State != step.state || r.Revision <= old.Revision {
			t.Fatal(step, r)
		}
		if _, he, _ := callDaemonRPC[hostapi.GoalResult](t, f.cli, f.token, step.method, old, f.meta("stale-"+step.method)); he == nil || he.Code != hostapi.CodePreconditionFailed {
			t.Fatal(step, he)
		}
		if step.state == "paused" {
			limits := hostapi.CampaignLimits(spec.Limits)
			limits.Attempts++
			r = botRPC[hostapi.GoalResult](t, f, hostapi.MethodGoalBudgetUpdate, hostapi.GoalBudgetUpdateRequest{BotID: b.id, GoalID: r.GoalID, Revision: r.Revision, Limits: limits}, "raise")
			if r.State != "paused" {
				t.Fatal(r)
			}
		}
	}
	budget := botRPC[hostapi.GoalBudgetView](t, f, hostapi.MethodGoalBudgetGet, hostapi.GoalGetRequest{BotID: b.id, GoalID: r.GoalID}, "")
	if budget.Limits.Attempts != spec.Limits.Attempts+1 || budget.Requests != 0 || len(p.calls()) != 0 {
		t.Fatal(budget)
	}
}
