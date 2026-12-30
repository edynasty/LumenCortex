//go:build darwin || linux

package daemon

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

// The subprocess is the test binary speaking ACP on stdio. No installed
// agent, model, provider credential, network endpoint or repository is used.
func TestDispatchWirePeer(t *testing.T) {
	if os.Args[len(os.Args)-1] != "dispatch-peer" {
		return
	}
	scan := bufio.NewScanner(os.Stdin)
	var prompt json.RawMessage
	for scan.Scan() {
		var r struct {
			ID     json.RawMessage
			Method string
			Params struct{ Prompt []struct{ Text string } }
			Result struct{ Outcome struct{ OptionID string } }
		}
		if json.Unmarshal(scan.Bytes(), &r) != nil {
			os.Exit(9)
		}
		switch r.Method {
		case "initialize":
			fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentInfo":{"name":"wire","version":"fixture"},"agentCapabilities":{}}}`+"\n", r.ID)
		case "session/new":
			fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"remote","configOptions":[{"id":"model","category":"model","name":"Model","type":"select","currentValue":"offline","options":[{"value":"offline","name":"Offline"}]},{"id":"mode","category":"mode","name":"Mode","type":"select","currentValue":"plan","options":[{"value":"plan","name":"Plan"}]}]}}`+"\n", r.ID)
		case "session/prompt":
			if prompt != nil || len(r.Params.Prompt) != 1 || r.Params.Prompt[0].Text != "review" {
				os.Exit(5)
			}
			prompt = r.ID
			fmt.Println(`{"jsonrpc":"2.0","id":"permission","method":"session/request_permission","params":{"sessionId":"remote","toolCall":{"title":"Inspect report"},"options":[{"kind":"allow_once","optionId":"yes","name":"Allow"},{"kind":"reject_once","optionId":"no","name":"Reject"},{"kind":"allow_always","optionId":"forever","name":"Always"}]}}`)
		case "":
			if r.Result.Outcome.OptionID != "yes" || prompt == nil {
				os.Exit(6)
			}
			fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"remote","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"accepted"}}}}`)
			fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}`+"\n", prompt)
		default:
			os.Exit(7)
		}
	}
	os.Exit(0)
}

func TestDispatchOMPIPCLivePermission(t *testing.T) {
	ctx := t.Context()
	d, base, cli := newTestDaemonWithConfig(t, nil)
	_, token, err := d.clients.Register(RegisterOptions{ClientID: "operator", PrincipalName: "operator", Grants: allIPCGrants(), WorkspaceScopes: []string{"*"}, IntentAuthority: &host.IntentAuthority{Policy: hostapi.PolicyWorkspace, Delegation: "none"}})
	if err != nil {
		t.Fatal(err)
	}
	f := &botFixture{d: d, base: base, cli: cli, token: token}
	f.ns = botRPC[hostapi.HandshakeResponse](t, f, hostapi.MethodHandshake, hostapi.HandshakeRequest{ClientName: "control", HostAPI: hostapi.APIVersion}, "").CommandNamespace
	botRPC[hostapi.BotView](t, f, hostapi.MethodBotCreate, hostapi.BotCreateRequest{BotID: "muse", DisplayName: "Muse"}, "create")
	b := f.enable(t)
	path := dispatchRepo(t, base)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	doc := fmt.Sprintf(`{"trustedWorkspaces":[%q],"harnesses":{"omp":{"path":%q,"args":["-test.run=^TestDispatchWirePeer$","--","dispatch-peer"]}}}`, root, exe)
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(doc), 0600); err != nil {
		t.Fatal(err)
	}
	client, err := d.clients.Authenticate(token)
	if err != nil {
		t.Fatal(err)
	}
	v, err := d.workspaces.Open(ctx, client, path, false)
	if err != nil {
		t.Fatal(err)
	}
	binding := botRPC[hostapi.BotBindingView](t, f, hostapi.MethodBotBindingPut, hostapi.BotBindingPutRequest{BotID: b.id, WorkspaceID: v.Workspace.WorkspaceID}, "put")
	req := hostapi.DispatchHarnessRequest{BotID: b.id, BindingID: binding.BindingID}
	catalog := botRPC[hostapi.DispatchHarnessesView](t, f, hostapi.MethodDispatchHarnesses, req, "")
	if len(catalog.Harnesses) != 2 || catalog.Harnesses[1].Harness != "omp" || !catalog.Harnesses[1].Registered || catalog.Harnesses[1].Confirmed || catalog.Harnesses[1].Probed || catalog.Harnesses[1].Admissible || catalog.Harnesses[1].Steer {
		t.Fatal("inventory overclaimed ACP", catalog)
	}
	probe := botRPC[hostapi.DispatchHarnessView](t, f, hostapi.MethodDispatchProbe, req, "probe")
	if !probe.Probed || !probe.Confirmed || probe.Model != "offline" || probe.Mode != "plan" || probe.Admissible {
		t.Fatalf("probe: %+v", probe)
	}
	deadline := time.Now().Add(time.Hour).UnixMilli()
	g, err := b.engine.BotStore().CreateGoal(ctx, session.GoalSpec{BotID: b.id, AuthorityRevision: b.authority.Revision, Mode: "continuous", Objective: "review", Acceptance: session.GoalAcceptance{RequiredKeys: []string{"result"}}, Limits: session.CampaignLimits{Attempts: 4, Requests: 10, ActiveMS: 600000, DeadlineMS: deadline}})
	if err != nil {
		t.Fatal(err)
	}
	contract := hostapi.WorkOrderSpec{GoalID: g.ID, BindingID: binding.BindingID, Harness: "omp", Model: probe.Model, Mode: probe.Mode, Activation: "ready_only", Objective: "review", Paths: []string{}, FinalSHA256: config.Digest([]byte("accepted")), Limits: hostapi.DispatchLimits{WallMS: 30000, DeadlineMS: deadline, ExternalFallback: true}}
	o := botRPC[hostapi.DispatchResult](t, f, hostapi.MethodDispatchPrepareOrder, hostapi.PrepareOrderRequest{BotID: b.id, Spec: contract}, "prepare")
	fixture := dispatchFixture{botFixture: f, bot: b, order: o}
	fixture.authorize(t)
	start := botRPC[hostapi.DispatchResult](t, f, hostapi.MethodDispatchStart, hostapi.DispatchStartRequest{BotID: b.id, BindingID: binding.BindingID, WorkOrderRef: o.OrderID, ExpectedOrderRevision: o.Revision, Harness: "omp"}, "start")
	get := hostapi.DispatchGetRequest{BotID: b.id, DispatchID: start.DispatchID}
	var perm *hostapi.DispatchPermission
	stop := time.NewTimer(8 * time.Second)
	defer stop.Stop()
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	for perm == nil {
		select {
		case <-stop.C:
			t.Fatal("no live callback")
		case <-poll.C:
			row := botRPC[hostapi.DispatchView](t, f, hostapi.MethodDispatchGet, get, "")
			if row.ResultID != "" {
				t.Fatalf("no permission: %+v", row)
			}
			perm = row.Permission
		}
	}
	if !slices.Equal(perm.Options, []string{"allow_once", "reject_once"}) || perm.Title != "Inspect report" {
		t.Fatal("permanent option or unsafe title", perm)
	}
	answer := hostapi.DispatchPermissionRequest{BotID: b.id, DispatchID: get.DispatchID, SessionID: perm.Target.SessionID, RunID: perm.Target.RunID, Epoch: perm.Target.Epoch, Fence: perm.Fence + 1, PermissionID: perm.PermissionID, Decision: "allow_once"}
	refuse := func() {
		t.Helper()
		if _, he, _ := callDaemonRPC[hostapi.DispatchResult](t, f.cli, f.token, hostapi.MethodDispatchAnswerPermission, answer, f.meta(perm.PermissionID)); he == nil {
			t.Fatal("stale permission succeeded")
		}
	}
	refuse()
	answer.Fence--
	botRPC[hostapi.DispatchResult](t, f, hostapi.MethodDispatchAnswerPermission, answer, perm.PermissionID)
	refuse()
	j := fixture.wait(t, start.DispatchID)
	ev := botRPC[hostapi.DispatchEvidenceView](t, f, hostapi.MethodDispatchEvidence, get, "")
	if j.State != "succeeded" || ev.Harness != "omp" || ev.StopReason != "end_turn" || ev.ExitCode == nil || *ev.ExitCode != 0 || !ev.CleanupConfirmed || ev.Requests != nil || ev.Tools != nil || ev.Accounting != "unknown" {
		t.Fatal(j.State, ev)
	}
}
