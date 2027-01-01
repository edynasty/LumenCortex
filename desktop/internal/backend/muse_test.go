package backend

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

type deliveryTransport struct {
	refusal error
	hostapi.Transport
	handshake hostapi.HandshakeResponse
	calls     []string
	body      json.RawMessage
	receipt   *hostapi.CommandReceipt
	result    json.RawMessage
}

func (tr *deliveryTransport) Call(_ context.Context, method string, body json.RawMessage) (json.RawMessage, error) {
	if method == hostapi.MethodHandshake {
		return json.Marshal(tr.handshake)
	}
	tr.calls = append(tr.calls, method)
	tr.body = body
	return tr.result, tr.refusal
}

func (tr *deliveryTransport) CallWithReceipt(ctx context.Context, method string, body json.RawMessage) (json.RawMessage, *hostapi.CommandReceipt, error) {
	result, err := tr.Call(ctx, method, body)
	return result, tr.receipt, err
}

func deliveryClient(t *testing.T, version string, denied ...string) (*hostclient.Client, *deliveryTransport) {
	t.Helper()
	tr := &deliveryTransport{handshake: hostapi.HandshakeResponse{
		HostAPI: version, Transport: hostapi.TransportDaemon, CommandNamespace: "current",
		Workspace: hostapi.WorkspaceView{WorkspaceID: "target"},
	}}
	for _, name := range hostapi.SupportedCapabilities() {
		tr.handshake.Capabilities = append(tr.handshake.Capabilities, hostapi.CapabilityStatus{
			Name: name, Supported: true, Available: true, Permitted: !slices.Contains(denied, name),
		})
	}
	client, err := hostclient.Dial(t.Context(), tr, hostClientName, HostClientVersion)
	if err != nil {
		t.Fatal(err)
	}
	return client, tr
}

func TestDeliveryMuseNegotiation(t *testing.T) {
	legacy, _ := deliveryClient(t, "1.21")
	current, tr := deliveryClient(t, hostapi.APIVersion)
	limited, _ := deliveryClient(t, "1.22", hostapi.CapDispatchExecute, hostapi.CapExecutionIntent, hostapi.CapBotMemoryRead)
	unauthorized, _ := deliveryClient(t, "1.22", hostapi.CapGoalAuthorize)
	for _, name := range []string{"GoalCreateDelivery", "DispatchMerge", "DispatchMerges", "DispatchCancelMerge", "DispatchResolveMerge"} {
		op, ok := museOperations[name]
		if !ok || op.durable != (name != "DispatchMerges") {
			t.Fatalf("%s: missing or wrong command identity policy", name)
		}
		if old, now := museMissing(legacy, op), museMissing(current, op); !slices.Equal(old, []string{"Host 1.22"}) || len(now) != 0 {
			t.Fatalf("%s: missing at 1.21=%v, %s=%v", name, old, hostapi.APIVersion, now)
		}
	}
	if !slices.Contains(museMissing(unauthorized, museOperations["GoalCreateDelivery"]), hostapi.CapGoalAuthorize) {
		t.Fatal("creation available without authorization")
	}
	for _, name := range []string{"DispatchCancelMerge", "DispatchResolveMerge"} {
		if missing := museMissing(limited, museOperations[name]); len(missing) != 0 {
			t.Fatalf("%s requires execution or private body grants: %v", name, missing)
		}
	}
	if !slices.Contains(museMissing(limited, museOperations["DispatchMerge"]), hostapi.CapDispatchExecute) {
		t.Fatal("merge available without execution")
	}
	for _, name := range []string{"WorktreesVerifyAndApply", "WorktreesResolveApply"} {
		if _, ok := museOperations[name]; ok {
			t.Fatalf("%s accessible without an attachment", name)
		}
	}
	// Rejecting an unqueued candidate requires an explicit zero fence. A missing
	// or null value must not become zero during typed decoding and re-encoding.
	for _, body := range []string{`{"expectedRevision":1}`, `{"expectedRevision":1,"expectedFence":null}`, `{"expectedRevision":1,"expectedFence":0,"scope":{}}`} {
		_, err := museOperations["DispatchCancelMerge"].invoke(t.Context(), current, MuseRequest{CommandID: "cancel", Body: json.RawMessage(body)})
		if !isHostCode(err, hostapi.CodeInvalidArgument) || len(tr.calls) != 0 {
			t.Fatalf("invalid decision reached Host: calls=%v err=%v", tr.calls, err)
		}
	}
	tr.result = json.RawMessage(`{"items":[{"dispatchId":"d","state":"pending"}],"nextCursor":"next"}`)
	data, err := museOperations["DispatchMerges"].invoke(t.Context(), current, MuseRequest{Body: json.RawMessage(`{"botId":"b","goalId":"g","cursor":"after","limit":1}`)})
	page, ok := data.(hostapi.MergePage)
	if err != nil || !ok || page.NextCursor != "next" || len(page.Items) != 1 || page.Items[0].DispatchID != "d" ||
		!slices.Equal(tr.calls, []string{"bot.dispatch.merges"}) || !strings.Contains(string(tr.body), `"cursor":"after"`) {
		t.Fatalf("pending page: calls=%v body=%s page=%+v err=%v", tr.calls, tr.body, data, err)
	}
}

func TestMuseGlobalAccessAndReceipts(t *testing.T) {
	f := newDaemonFixture(t)
	ctx := t.Context()
	a, err := f.r.MuseAccess(ctx)
	if err != nil || a.ClientID == "" || len(a.Missing["BotList"]) == 0 || len(a.Missing["DispatchStart"]) == 0 {
		t.Fatalf("implicit authority: %+v %v", a, err)
	}
	call := func(gen, op, id, body string) MuseResponse {
		t.Helper()
		r, err := f.r.MuseCall(ctx, MuseRequest{Generation: gen, Operation: op, CommandID: id, Body: json.RawMessage(body)})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := call(a.Generation, "BotList", "", "{}"); r.Code != "PERMISSION_DENIED" || r.Data != nil {
		t.Fatal("private list before grant", r.Code)
	}
	grant := func(caps ...string) {
		t.Helper()
		args := append([]string{"daemon", "client", "grants"}, f.flags...)
		args = append(args, "--grants", strings.Join(append(desktopDaemonGrants(), caps...), ","), a.ClientID)
		if err := exec.CommandContext(ctx, os.Getenv(DaemonBinaryEnv), args...).Run(); err != nil {
			t.Fatal(err)
		}
	}
	grant(hostapi.CapBotInspect, hostapi.CapBotManage)
	b, err := f.r.MuseAccess(ctx)
	if err != nil || a.Generation == b.Generation || len(b.Missing["BotList"]) != 0 || len(b.Missing["DispatchStart"]) == 0 {
		t.Fatal("stale capabilities", err)
	}
	if r := call(a.Generation, "BotCreate", "stale", `{"botId":"other","displayName":"Other"}`); r.Code != "CONNECTION_CHANGED" {
		t.Fatal("stale generation", r.Code)
	}
	const create = `{"botId":"global","displayName":"Global"}`
	for range 2 {
		r := call(b.Generation, "BotCreate", "create", create)
		var bot hostapi.BotView
		if r.Code != "" || json.Unmarshal(r.Data, &bot) != nil || bot.BotID != "global" || bot.Enabled {
			t.Fatalf("durable creation: %s %s", r.Code, r.Data)
		}
	}
	id, _ := json.Marshal(museIdentity{Namespace: b.Namespace, ID: "create"})
	var settled museSettlement
	if r := call(b.Generation, "Receipt", "", string(id)); r.Code != "" || json.Unmarshal(r.Data, &settled) != nil || settled.Outcome != "succeeded" {
		t.Fatalf("unconfirmed receipt %s: %+v", r.Code, settled)
	}
	if r := call(b.Generation, "BotCreate", "create", `{"botId":"other","displayName":"Other"}`); r.Code != string(hostapi.CodeIdempotencyConflict) {
		t.Fatal("identity changed intent", r.Code)
	}
	if r := call(b.Generation, "DaemonShutdown", "", "{}"); r.Code != "INVALID_ARGUMENT" {
		t.Fatal("arbitrary method accepted", r.Code)
	}
	if r := call(b.Generation, "BotList", "", `{"workspaceId":"x"}`); r.Code != string(hostapi.CodeInvalidArgument) {
		t.Fatal("attachment injected", r.Code)
	}
	if len(b.Missing["BotChatSend"]) == 0 || len(b.Missing["BotSoulGet"]) == 0 || len(b.Missing["NotificationChannelTest"]) == 0 {
		t.Fatal("implicit private capabilities")
	}
	grant(hostapi.CapBotInspect, hostapi.CapBotManage, hostapi.CapBotMemoryRead, hostapi.CapBotMemoryWrite, hostapi.CapBotInteract, hostapi.CapNotificationRead)
	current, err := f.r.MuseAccess(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"BotSkillList", "BotSoulGet", "BotChatHistory", "NotificationList"} {
		if len(current.Missing[op]) != 0 {
			t.Fatalf("missing %s", op)
		}
	}
	for _, body := range []string{`{"botId":"global","name":"item","content":"abc"}`, `{"botId":"global","name":"item","content":null,"expectedDigest":""}`} {
		if r := call(current.Generation, "BotSkillPut", "invalid", body); r.Code != "INVALID_ARGUMENT" {
			t.Fatal("implicit CAS", r.Code)
		}
	}
	if r := call(current.Generation, "BotSkillPut", "new-skill", `{"botId":"global","name":"item","content":"Summarize files","expectedDigest":""}`); r.Code != "" {
		t.Fatal("create skill", r.Code)
	}
	var skill hostapi.BotSkillView
	if r := call(current.Generation, "BotSkillGet", "", `{"botId":"global","name":"item"}`); r.Code != "" || json.Unmarshal(r.Data, &skill) != nil || skill.Content != "Summarize files" || skill.Digest == "" {
		t.Fatal("read private skill", r.Code)
	}
	grant()
	if r := call(b.Generation, "BotList", "", "{}"); r.Code != "CONNECTION_CHANGED" || r.Data != nil {
		t.Fatal("revoked client received private state", r.Code)
	}
}

func TestDelegationMuseNegotiation(t *testing.T) {
	old, _ := deliveryClient(t, "1.22")
	current, _ := deliveryClient(t, "1.23")
	restricted, _ := deliveryClient(t, "1.23", hostapi.CapDispatchExecute, hostapi.CapExecutionIntent, hostapi.CapBotMemoryRead)
	for _, name := range []string{"DelegationPrepare", "DelegationAuthorize", "DelegationList", "DelegationRevoke", "GoalBudgetUpdateV2"} {
		op, ok := museOperations[name]
		if !ok || op.durable != (name != "DelegationList") || len(museMissing(current, op)) != 0 || !slices.Equal(museMissing(old, op), []string{"Host 1.23"}) {
			t.Fatal(name)
		}
	}
	if len(museMissing(restricted, museOperations["DelegationRevoke"])) != 0 || len(museMissing(restricted, museOperations["DelegationAuthorize"])) == 0 {
		t.Fatal("control and execution conflated")
	}
	for _, name := range []string{"DispatchHolds", "ResolveDispatchHold", "RespawnDriftedHubTask"} {
		if _, ok := museOperations[name]; ok {
			t.Fatalf("%s leaked to global operations", name)
		}
	}
}

func TestDispatchBatchBridge(t *testing.T) {
	prior, _ := deliveryClient(t, "1.23")
	now, _ := deliveryClient(t, "1.24")
	limited, _ := deliveryClient(t, "1.24", hostapi.CapExecutionIntent)
	op, ok := museOperations["DispatchStartBatch"]
	if !ok || !op.durable || len(museMissing(now, op)) != 0 || !slices.Equal(museMissing(prior, op), []string{"Host 1.24"}) || !slices.Contains(museMissing(limited, op), hostapi.CapExecutionIntent) {
		t.Fatal("batch receipt, version or execution gate missing")
	}
}

func TestRosterBridge(t *testing.T) {
	old, _ := deliveryClient(t, "1.24")
	current, _ := deliveryClient(t, "1.25")
	for _, n := range []string{"RosterAppoint", "RosterClone", "RosterUpdate", "RosterArchive", "RosterList"} {
		op, ok := museOperations[n]
		if !ok || op.durable == (n == "RosterList") || len(museMissing(current, op)) != 0 || !slices.Equal(museMissing(old, op), []string{"Host 1.25"}) {
			t.Fatal(n)
		}
	}
}

func TestMuseCandidateReadBackAndCAS(t *testing.T) {
	c, tr := deliveryClient(t, "1.21")
	tr.result = json.RawMessage(`{"botId":"b","orderId":"o","revision":7,"digest":"proof","spec":{"specVersion":2,"candidate":{"targetBranch":"refs/heads/main"}}}`)
	got, err := museOperations["DispatchWorkOrderV2"].invoke(t.Context(), c, MuseRequest{Body: json.RawMessage(`{"botId":"b","orderId":"o"}`)})
	order, ok := got.(hostapi.WorkOrderV2)
	if err != nil || !ok || order.Revision != 7 || order.Spec.Candidate.TargetBranch != "refs/heads/main" || !slices.Equal(tr.calls, []string{hostapi.MethodDispatchWorkOrderV2}) {
		t.Fatalf("order proof missing: %v %v %v", got, err, tr.calls)
	}
	for _, name := range []string{"DispatchAuthorizeV2", "DispatchRevokeV2", "DispatchStartV2"} {
		for _, body := range []string{`{"expectedRevision":7}`, `{"expectedRevision":null,"expectedDigest":"proof"}`, `{"expectedRevision":7,"expectedDigest":"proof","scope":{}}`} {
			_, err = museOperations[name].invoke(t.Context(), c, MuseRequest{CommandID: "command", Body: json.RawMessage(body)})
			if !isHostCode(err, hostapi.CodeInvalidArgument) || len(tr.calls) != 1 {
				t.Fatalf("%s sent incomplete authority: %v %v", name, tr.calls, err)
			}
		}
	}
}

func TestDeliveryAttachedAccess(t *testing.T) {
	c, _ := deliveryClient(t, "1.21")
	if v := deliveryAccess(c); v.Apply || v.Holds || v.Respawn || v.Pending {
		t.Fatalf("old client got delivery writes: %+v", v)
	}
	c, _ = deliveryClient(t, "1.22")
	if v := deliveryAccess(c); !v.Pending || !v.Apply || !v.ResolveApply || v.Holds || v.Respawn || v.CommandNamespace != "current" || v.WorkspaceID != "target" {
		t.Fatal(v)
	}
	c, _ = deliveryClient(t, "1.25", hostapi.CapGitWrite, hostapi.CapExecutionIntent)
	if v := deliveryAccess(c); v.Apply || v.Pending || v.Respawn || !v.Holds || !v.ResolveHold {
		t.Fatalf("hold unlock needs no git or intent grants: %+v", v)
	}
	c, _ = deliveryClient(t, "1.25", hostapi.CapDispatchResolve)
	if v := deliveryAccess(c); !v.Holds || v.ResolveHold || !v.Respawn || !v.Hub {
		t.Fatal(v)
	}
	c, _ = deliveryClient(t, "1.21", hostapi.CapDispatchExecute, hostapi.CapExecutionIntent)
	if len(museMissing(c, museOperations["DispatchRevokeV2"])) != 0 || len(museMissing(c, museOperations["DispatchAuthorizeV2"])) == 0 {
		t.Fatal("emergency revoke coupled to execution")
	}
}
