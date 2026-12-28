//go:build darwin || linux

package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

// A private stdio child of this test binary, never an installed agent. The
// permission is the synchronization point: the turn cannot finish before the
// SDK receives the pending callback and sends the matching one-shot decision.
func TestHarnessWirePeer(t *testing.T) {
	if os.Args[len(os.Args)-1] != "harness-wire-peer" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	var prompt json.RawMessage
	selected := false
	for scanner.Scan() {
		var r struct {
			ID     json.RawMessage
			Method string
			Params struct {
				ConfigID, Value string
				Prompt          []struct {
					Text     string
					Resource struct{ Text string }
				}
			}
			Result struct{ Outcome struct{ OptionID string } }
		}
		if json.Unmarshal(scanner.Bytes(), &r) != nil {
			os.Exit(2)
		}
		switch r.Method {
		case "initialize":
			fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentInfo":{"name":"wire","version":"fixture"},"agentCapabilities":{"promptCapabilities":{"embeddedContext":true}}}}`+"\n", r.ID)
		case "session/new", "session/set_config_option":
			model := "a"
			if r.Method == "session/set_config_option" {
				if r.Params.ConfigID != "model" || r.Params.Value != "b" {
					os.Exit(3)
				}
				model, selected = "b", true
			}
			fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"remote","configOptions":[{"id":"model","type":"select","name":"Model","category":"model","currentValue":%q,"options":[{"value":"a","name":"A"},{"value":"b","name":"B"}]}]}}`+"\n", r.ID, model)
		case "session/prompt":
			if !selected || len(r.Params.Prompt) != 2 || r.Params.Prompt[0].Text != "review\n\nWorkspace context attachments:\n- @sample.txt" || r.Params.Prompt[1].Resource.Text != "attached text" {
				os.Exit(4)
			}
			prompt = r.ID
			fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"remote","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"display only"}}}}`)
			fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"remote","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"answer"}}}}`)
			fmt.Println(`{"jsonrpc":"2.0","method":"session/request_permission","id":"ask","params":{"sessionId":"remote","toolCall":{"title":"Read sample"},"options":[{"kind":"allow_once","name":"Once","optionId":"once"}]}}`)
		case "":
			if string(r.ID) != `"ask"` || r.Result.Outcome.OptionID != "once" {
				os.Exit(5)
			}
			fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}`+"\n", prompt)
		default:
			os.Exit(6)
		}
	}
	os.Exit(0)
}

func TestExternalHarnessWireLifecycle(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	e, root := p4WP2TrustedDaemon(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	global := filepath.Join(dir, config.FileName)
	doc := fmt.Sprintf(`{"trustedWorkspaces":[%q],"harnesses":{"agy":{"path":%q,"args":["-test.run=^TestHarnessWirePeer$","--","harness-wire-peer"]}}}`, root, exe)
	if err := os.WriteFile(global, []byte(doc), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sample.txt"), []byte("attached text"), 0600); err != nil {
		t.Fatal(err)
	}
	id, tok := e.register(t, "wire", nil)
	c := p4WP2Dial(t, ctx, e, tok)
	if !c.Capability(hostapi.CapExternalHarness).Usable() {
		t.Fatal("missing negotiated external-harness grant")
	}
	ws, err := c.WorkspaceOpen(ctx, hostapi.WorkspaceOpenRequest{Path: root, KeepOpen: true})
	if err != nil {
		t.Fatal(err)
	}
	scope := hostapi.Scope{WorkspaceID: ws.Workspace.WorkspaceID}
	ns := c.Handshake().CommandNamespace
	cmd := hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "create"}
	settings := []hostapi.HarnessSetting{{ID: "model", Value: "b"}}
	probe, err := c.ProbeHarness(ctx, hostapi.ProbeHarnessRequest{Scope: scope, Harness: "agy", Settings: settings})
	if err != nil || probe.Status != "ready" || probe.Version != "fixture" || len(probe.ConfigOptions) != 1 || probe.ConfigOptions[0].CurrentValue != "b" {
		t.Fatalf("probe: %+v %v", probe, err)
	}
	req := hostapi.SessionCreateWithContextRequest{Scope: scope, AttachmentID: ws.AttachmentID, Goal: "review", ContextPaths: []string{"sample.txt"}, Harness: "agy"}
	created, rec, err := c.SessionCreateWithContext(ctx, cmd, req)
	if err != nil || rec == nil || created.Harness != "agy" || created.SessionID == "" {
		t.Fatalf("create: %+v %v", created, err)
	}
	replay, _, err := c.SessionCreateWithContext(ctx, cmd, req)
	if err != nil || replay.SessionID != created.SessionID || replay.Harness != "agy" {
		t.Fatalf("replay: %+v %v", replay, err)
	}
	rows, err := c.ListSessionRows(ctx, hostapi.ListSessionsRequest{Scope: scope})
	if err != nil || len(rows.Sessions) != 1 || rows.Sessions[0].Session.Harness != "agy" || rows.Sessions[0].Delegation != "" {
		t.Fatalf("session rows: %+v %v", rows, err)
	}
	scope.SessionID = created.SessionID
	state := hostapi.HarnessStateRequest{Scope: scope}
	read := func() hostapi.HarnessView {
		t.Helper()
		v, err := c.HarnessState(ctx, state)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := read(); v.Harness != "agy" || v.Status != "idle" {
		t.Fatalf("before admission: %+v", v)
	}
	start := hostapi.StartIntentRequest{Scope: scope, CommandNamespace: ns, CommandID: "start", Harness: "agy", Mode: hostapi.ModeInteractive, HarnessSettings: settings, RequiredCapabilities: []string{hostapi.CapExternalHarness}}
	receipt, err := c.StartIntent(ctx, start)
	if err != nil || receipt.RunID == "" || receipt.EffectiveIntent != nil {
		t.Fatalf("start: %+v %v", receipt, err)
	}
	wait := func(done func(hostapi.HarnessView) bool) hostapi.HarnessView {
		t.Helper()
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			v := read()
			if done(v) {
				return v
			}
			if v.Status != "running" {
				t.Fatalf("unexpected state: %+v", v)
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-tick.C:
			}
		}
	}
	live := wait(func(v hostapi.HarnessView) bool { return v.Permission != nil })
	if live.RunID != receipt.RunID || live.Thought != "display only" || live.Text != "answer" || len(live.Permission.Options) != 1 {
		t.Fatalf("pending: %+v", live)
	}
	answer := hostapi.AnswerHarnessPermissionRequest{Scope: scope, RunID: live.RunID, PermissionID: live.Permission.ID, OptionID: "other"}
	if _, err := c.AnswerHarnessPermission(ctx, answer); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("unknown choice: %v", err)
	}
	answer.OptionID = "once"
	if v, err := c.AnswerHarnessPermission(ctx, answer); err != nil || v.Permission != nil {
		t.Fatalf("decision: %+v %v", v, err)
	}
	if _, err := c.AnswerHarnessPermission(ctx, answer); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed && hostapi.CodeOf(err) != hostapi.CodeStaleEpoch {
		t.Fatalf("decision replay: %v", err)
	}
	final := wait(func(v hostapi.HarnessView) bool { return v.Status == "completed" })
	if final.Text != "" || final.Thought != "" || final.Permission != nil {
		t.Fatalf("terminal snapshot retained live body: %+v", final)
	}
	page, err := c.MessageViews(ctx, hostapi.MessageViewsRequest{Scope: scope})
	if err != nil || len(page.Messages) != 2 || page.Messages[1].Text != "answer" || page.Messages[1].DisplayThought != "display only" {
		t.Fatalf("history: %+v %v", page, err)
	}
	engine := e.d.workspaces.Engines()[scope.WorkspaceID]
	if _, err := engine.GetHostReceipt(ctx, ns, answer.PermissionID, id, scope.WorkspaceID); !errors.Is(err, session.ErrHostReceiptNotFound) {
		t.Fatalf("live decision wrote a durable receipt: %v", err)
	}
}

func TestExternalHarnessWireNegotiation(t *testing.T) {
	e, root := p4WP2TrustedDaemon(t)
	// Even an authorization regression must never reach an installed agent.
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	doc := fmt.Sprintf(`{"trustedWorkspaces":[%q],"harnesses":{"omp":{"path":%q}}}`, root, filepath.Join(e.base, "absent-agent"))
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(doc), 0600); err != nil {
		t.Fatal(err)
	}
	id, tok := e.register(t, "wire-boundary", nil)
	gate := e.d.Clients().Gate(id)
	for minor := 1; minor <= hostapi.APIMinor; minor++ {
		listed := slices.ContainsFunc(daemonHandshakeCapabilities(gate, minor), func(c hostapi.CapabilityStatus) bool { return c.Name == hostapi.CapExternalHarness })
		if listed != (minor >= 10) {
			t.Fatalf("1.%d listed=%t", minor, listed)
		}
	}
	c := p4WP2Dial(t, t.Context(), e, tok)
	ws, err := c.WorkspaceOpen(t.Context(), hostapi.WorkspaceOpenRequest{Path: root, KeepOpen: true})
	if err != nil {
		t.Fatal(err)
	}
	scope := hostapi.Scope{WorkspaceID: ws.Workspace.WorkspaceID}
	ns := c.Handshake().CommandNamespace
	meta := &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "raw"}
	create := hostapi.SessionCreateWithContextRequest{Scope: scope, AttachmentID: ws.AttachmentID, Goal: "review", Harness: "omp"}
	refuse := func(version, method string, req any, cmd *hostapi.IPCCommandMeta, want hostapi.Code) {
		t.Helper()
		_, he, _ := callDaemonRPCRawVersion(t, e.cli, tok, version, method, req, cmd)
		if he == nil || he.Code != want {
			t.Fatalf("%s %s: got %v, want %s", version, method, he, want)
		}
	}
	refuse("1.9", hostapi.MethodSessionCreateWithContext, create, meta, hostapi.CodeNotSupported)
	refuse("1.9", hostapi.MethodProbeHarness, hostapi.ProbeHarnessRequest{Scope: scope, Harness: "omp"}, nil, hostapi.CodeNotSupported)
	created, _, err := c.SessionCreateWithContext(t.Context(), *meta, create)
	if err != nil {
		t.Fatal(err)
	}
	scope.SessionID = created.SessionID
	raw, he, _ := callDaemonRPCRawVersion(t, e.cli, tok, "1.9", hostapi.MethodGetSessionRow, hostapi.GetSessionRequest{Scope: scope}, nil)
	if he != nil || bytes.Contains(raw, []byte(`"harness"`)) || !bytes.Contains(raw, []byte(created.SessionID)) {
		t.Fatalf("legacy row: %s %v", raw, he)
	}
	meta.CommandID = "start"
	start := hostapi.StartIntentRequest{Scope: scope, CommandNamespace: ns, CommandID: meta.CommandID, Harness: "omp", Mode: hostapi.ModeInteractive}
	refuse("1.9", hostapi.MethodStartIntent, start, meta, hostapi.CodeNotSupported)
	for _, field := range []string{`"harness":""`, `"harnessSettings":[]`, `"harnessPaths":[]`} {
		body := json.RawMessage(fmt.Sprintf(`{"scope":{"workspaceId":%q,"sessionId":%q},"commandNamespace":%q,"commandId":"start","mode":"interactive",%s}`, scope.WorkspaceID, scope.SessionID, ns, field))
		refuse("1.9", hostapi.MethodStartIntent, body, meta, hostapi.CodeNotSupported)
	}
	start.Policy = hostapi.PolicyReadOnly
	refuse("1.10", hostapi.MethodStartIntent, start, meta, hostapi.CodeNotSupported)
	start.Policy = ""
	start.Mode = hostapi.ModeNonInteractive
	refuse("1.10", hostapi.MethodStartIntent, start, meta, hostapi.CodeNotSupported)
	start.Mode = hostapi.ModeInteractive
	without := func(cap string) {
		t.Helper()
		grants := slices.DeleteFunc(allIPCGrants(), func(g string) bool { return g == cap })
		if _, err := e.d.Clients().SetGrants(id, grants); err != nil {
			t.Fatal(err)
		}
	}
	without(hostapi.CapMessageViews)
	refuse("1.10", hostapi.MethodHarnessState, hostapi.HarnessStateRequest{Scope: scope}, nil, hostapi.CodePermissionDenied)
	absent := scope
	absent.WorkspaceID = "unopened-workspace"
	refuse("1.10", hostapi.MethodHarnessState, hostapi.HarnessStateRequest{Scope: absent}, nil, hostapi.CodePermissionDenied)
	without(hostapi.CapExternalHarness)
	refuse("1.10", hostapi.MethodStartIntent, start, meta, hostapi.CodePermissionDenied)
	refuse("1.10", hostapi.MethodSessionCreateWithContext, create, meta, hostapi.CodePermissionDenied)
	refuse("1.10", hostapi.MethodProbeHarness, hostapi.ProbeHarnessRequest{Scope: scope, Harness: "omp"}, nil, hostapi.CodePermissionDenied)
}
