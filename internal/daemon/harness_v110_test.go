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
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

// A private stdio child of this test binary, never an installed agent. The
// permission is the synchronization point: the turn cannot finish before the
// SDK receives the pending callback and sends the matching decision. This
// peer has no load or resume support: only the original child can continue.
func TestHarnessWirePeer(t *testing.T) {
	if os.Args[len(os.Args)-1] != "harness-wire-peer" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	var prompt json.RawMessage
	selected := false
	turn := 0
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
			if turn != 0 && r.Method == "session/new" {
				os.Exit(7)
			}
			model := "a"
			if r.Method == "session/set_config_option" {
				if r.Params.ConfigID != "model" || r.Params.Value != "b" {
					os.Exit(3)
				}
				model, selected = "b", true
			}
			fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"remote","configOptions":[{"id":"model","type":"select","name":"Model","category":"model","currentValue":%q,"options":[{"value":"a","name":"A"},{"value":"b","name":"B"}]}]}}`+"\n", r.ID, model)
		case "session/prompt":
			turn++
			if turn == 2 && selected && len(r.Params.Prompt) == 1 && r.Params.Prompt[0].Text == "follow-up" {
				fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"remote","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"same child"}}}}`)
				fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}`+"\n", r.ID)
				continue
			}
			if turn != 1 || !selected || len(r.Params.Prompt) != 2 || r.Params.Prompt[0].Text != "review\n\nWorkspace context attachments:\n- @sample.txt" || !strings.Contains(r.Params.Prompt[1].Resource.Text, "File: sample.txt ---\nattached text\n--- End file: sample.txt") {
				os.Exit(4)
			}
			prompt = r.ID
			fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"remote","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"display only"}}}}`)
			fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"remote","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"answer"}}}}`)
			fmt.Println(`{"jsonrpc":"2.0","method":"session/request_permission","id":"ask","params":{"sessionId":"remote","toolCall":{"title":"Read sample"},"options":[{"kind":"allow_once","name":"Once","optionId":"once"},{"kind":"allow_always","name":"Always","optionId":"persist"},{"kind":"reject_always","name":"Never","optionId":"never"}]}}`)
		case "":
			if string(r.ID) != `"ask"` || r.Result.Outcome.OptionID != os.Args[len(os.Args)-2] {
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
	for _, name := range []string{"agy", "sample-agent"} {
		t.Run(name, func(t *testing.T) { harnessWireLifecycle(t, name) })
	}
}

func harnessWireLifecycle(t *testing.T, name string) {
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
	choice := "persist"
	if name == "agy" {
		choice = "once"
	}
	doc := fmt.Sprintf(`{"trustedWorkspaces":[%q],"harnesses":{%q:{"label":"Wire Agent","loginCommand":"wire login","path":%q,"args":["-test.run=^TestHarnessWirePeer$","--",%q,"harness-wire-peer"]}}}`, root, name, exe, choice)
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
	entries, err := c.ListHarnesses(ctx, scope)
	if err != nil || !slices.Contains(entries, hostapi.HarnessDescriptor{ID: name, Label: "Wire Agent", LoginCommand: "wire login"}) || !slices.ContainsFunc(entries, func(d hostapi.HarnessDescriptor) bool { return d.ID == "opencode" }) {
		t.Fatalf("registered harnesses: %+v %v", entries, err)
	}
	wire, he, _ := callDaemonRPCRawVersion(t, e.cli, tok, "1.12", hostapi.MethodListHarnesses, hostapi.ListHarnessesRequest{Scope: scope}, nil)
	if he != nil || bytes.Contains(wire, []byte(exe)) || bytes.Contains(wire, []byte("harness-wire-peer")) {
		t.Fatalf("registry exposed private launch details or failed: %v", he)
	}
	settings := []hostapi.HarnessSetting{{ID: "model", Value: "b"}}
	probe, err := c.ProbeHarness(ctx, hostapi.ProbeHarnessRequest{Scope: scope, Harness: name, Settings: settings})
	if err != nil || probe.Status != "ready" || probe.Version != "fixture" || len(probe.ConfigOptions) != 1 || probe.ConfigOptions[0].CurrentValue != "b" {
		t.Fatalf("probe: %+v %v", probe, err)
	}
	req := hostapi.SessionCreateWithContextRequest{Scope: scope, AttachmentID: ws.AttachmentID, Goal: "review", ContextPaths: []string{"sample.txt"}, Harness: name}
	created, rec, err := c.SessionCreateWithContext(ctx, cmd, req)
	if err != nil || rec == nil || created.Harness != name || created.SessionID == "" {
		t.Fatalf("create: %+v %v", created, err)
	}
	replay, _, err := c.SessionCreateWithContext(ctx, cmd, req)
	if err != nil || replay.SessionID != created.SessionID || replay.Harness != name {
		t.Fatalf("replay: %+v %v", replay, err)
	}
	rows, err := c.ListSessionRows(ctx, hostapi.ListSessionsRequest{Scope: scope})
	if err != nil || len(rows.Sessions) != 1 || rows.Sessions[0].Session.Harness != name || rows.Sessions[0].Delegation != "" {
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
	if v := read(); v.Harness != name || v.Status != "idle" {
		t.Fatalf("before admission: %+v", v)
	}
	start := hostapi.StartIntentRequest{Scope: scope, CommandNamespace: ns, CommandID: "start", Harness: name, Mode: hostapi.ModeInteractive, HarnessSettings: settings, RequiredCapabilities: []string{hostapi.CapExternalHarness}}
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
				if v.Status != "completed" {
					return v
				}
				// The terminal snapshot precedes release of the run lock. Wait
				// for that release before exercising continuation or deletion.
				raw, he, _ := callDaemonRPCRawVersion(t, e.cli, tok, "1.12", hostapi.MethodActiveRuns, hostapi.ActiveRunsRequest{Scope: req.Scope}, nil)
				var envelope hostapi.IPCResponse
				var active hostapi.ActiveRunsView
				if he != nil || json.Unmarshal(raw, &envelope) != nil || json.Unmarshal(envelope.Result, &active) != nil {
					t.Fatalf("active runs: %s %v", raw, he)
				}
				if len(active.Runs) == 0 {
					return v
				}
			} else if v.Status != "running" {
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
	if live.RunID != receipt.RunID || live.Thought != "display only" || live.Text != "answer" || len(live.Permission.Options) != 3 || !slices.Equal(live.Settings, settings) {
		t.Fatalf("pending: %+v", live)
	}
	answer := hostapi.AnswerHarnessPermissionRequest{Scope: scope, RunID: live.RunID, PermissionID: live.Permission.ID, OptionID: "other"}
	if _, err := c.AnswerHarnessPermission(ctx, answer); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("unknown choice: %v", err)
	}
	answer.OptionID = "persist"
	for _, version := range []string{"1.10", "1.11"} {
		raw, he, _ := callDaemonRPCRawVersion(t, e.cli, tok, version, hostapi.MethodHarnessState, state, nil)
		want := hostapi.CodePreconditionFailed
		if name == "agy" {
			if he != nil || !bytes.Contains(raw, []byte(`"allow_once"`)) || bytes.Contains(raw, []byte("_always")) || bytes.Contains(raw, []byte(`"settings"`)) {
				t.Fatalf("%s state projection: %s %v", version, raw, he)
			}
		} else {
			want = hostapi.CodeNotSupported
			if he == nil || he.Code != want {
				t.Fatalf("%s revealed incompatible session: %v", version, he)
			}
			for method, params := range map[string]any{hostapi.MethodListSessionRows: hostapi.ListSessionsRequest{Scope: req.Scope}, hostapi.MethodActiveRuns: hostapi.ActiveRunsRequest{Scope: req.Scope}} {
				raw, he, _ = callDaemonRPCRawVersion(t, e.cli, tok, version, method, params, nil)
				if he != nil || bytes.Contains(raw, []byte(created.SessionID)) {
					t.Fatalf("%s %s leaked session: %s %v", version, method, raw, he)
				}
			}
			stop := hostapi.StopRunRequest{Scope: scope, RunID: receipt.RunID, SessionEpoch: receipt.SessionEpoch}
			_, he, _ = callDaemonRPCRawVersion(t, e.cli, tok, version, hostapi.MethodStopRun, stop, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "legacy-stop-" + version})
			if he == nil || he.Code != want {
				t.Fatalf("%s stop incompatible session: %v", version, he)
			}
		}
		forged := answer
		if name != "agy" {
			forged.OptionID = ""
		}
		_, he, _ = callDaemonRPCRawVersion(t, e.cli, tok, version, hostapi.MethodAnswerHarnessPermission, forged, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: live.Permission.ID})
		if he == nil || he.Code != want {
			t.Fatalf("%s forged option: %v", version, he)
		}
	}
	answer.OptionID = choice
	if v, err := c.AnswerHarnessPermission(ctx, answer); err != nil || v.Permission != nil {
		t.Fatalf("decision: %+v %v", v, err)
	}
	if _, err := c.AnswerHarnessPermission(ctx, answer); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed && hostapi.CodeOf(err) != hostapi.CodeStaleEpoch {
		t.Fatalf("decision replay: %v", err)
	}
	final := wait(func(v hostapi.HarnessView) bool { return v.Status == "completed" })
	if final.Text != "" || final.Thought != "" || final.Permission != nil || !slices.Equal(final.Settings, settings) || len(final.ConfigOptions) != 1 || final.ConfigOptions[0].CurrentValue != "b" {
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
	deleteReq := hostapi.DeleteSessionRequest{Scope: scope}
	deleteCmd := &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "delete"}
	if name != "agy" {
		// The run has released the session, but its child is still resident.
		// Refusal must precede both receipt reservation and peer retirement.
		_, he, _ := callDaemonRPCRawVersion(t, e.cli, tok, "1.11", hostapi.MethodDeleteSession, deleteReq, deleteCmd)
		if he == nil || he.Code != hostapi.CodeNotSupported {
			t.Fatalf("1.11 deleted an invisible session: %v", he)
		}
		if _, err := engine.GetHostReceipt(ctx, ns, deleteCmd.CommandID, id, scope.WorkspaceID); !errors.Is(err, session.ErrHostReceiptNotFound) {
			t.Fatalf("legacy refusal reserved the delete: %v", err)
		}
	}
	// Reconnect without probing or re-sending selections. A new peer cannot
	// load this session and cannot produce the second answer.
	c = p4WP2Dial(t, ctx, e, tok)
	start.CommandID, start.Input, start.HarnessSettings = "follow-up", "follow-up", nil
	second, err := c.StartIntent(ctx, start)
	if err != nil || second.RunID == "" || second.RunID == receipt.RunID {
		t.Fatalf("continue: %+v %v", second, err)
	}
	continued := wait(func(v hostapi.HarnessView) bool { return v.Status == "completed" })
	if !slices.Equal(continued.Settings, settings) {
		t.Fatalf("settings lost on continuation: %+v", continued)
	}
	page, err = c.MessageViews(ctx, hostapi.MessageViewsRequest{Scope: scope})
	if err != nil || len(page.Messages) != 4 || page.Messages[2].Text != "follow-up" || page.Messages[3].Text != "same child" || page.Messages[3].DisplayThought != "" {
		t.Fatalf("second turn: %+v %v", page, err)
	}
	version := "1.12"
	if name == "agy" {
		version = "1.11"
	}
	deleted, he, _ := callDaemonRPCRawVersion(t, e.cli, tok, version, hostapi.MethodDeleteSession, deleteReq, deleteCmd)
	var envelope hostapi.IPCResponse
	var result hostapi.DeleteSessionResult
	if he != nil || json.Unmarshal(deleted, &envelope) != nil || envelope.Receipt == nil || envelope.Receipt.Outcome != hostapi.OutcomeSucceeded || json.Unmarshal(envelope.Result, &result) != nil || result.SessionID != scope.SessionID {
		t.Fatalf("%s delete: %s %v", version, deleted, he)
	}
	replayed, he, _ := callDaemonRPCRawVersion(t, e.cli, tok, "1.11", hostapi.MethodDeleteSession, deleteReq, deleteCmd)
	if he != nil || !bytes.Equal(replayed, deleted) {
		t.Fatalf("1.11 delete receipt replay: %s %v", replayed, he)
	}
}

func TestExternalHarnessCatalogWire(t *testing.T) {
	e, root := p4WP2TrustedDaemon(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	// Pin every built-in too: neither discovery nor a regression in admission
	// can reach an installed agent or a real model.
	missing := filepath.Join(e.base, "not-installed")
	doc := fmt.Sprintf(`{"trustedWorkspaces":[%q],"harnesses":{"omp":{"path":%q},"agy":{"path":%q},"opencode":{"path":%q},"fixture":{"label":"Fixture Agent","path":%q,"args":["-test.run=^TestHarnessWirePeer$","--","once","harness-wire-peer"]}}}`, root, missing, missing, missing, exe)
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(doc), 0600); err != nil {
		t.Fatal(err)
	}
	id, tok := e.register(t, "catalog", nil)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	c := p4WP2Dial(t, ctx, e, tok)
	ws, err := c.WorkspaceOpen(ctx, hostapi.WorkspaceOpenRequest{Path: root, KeepOpen: true})
	if err != nil {
		t.Fatal(err)
	}
	scope := hostapi.Scope{WorkspaceID: ws.Workspace.WorkspaceID}
	read := func(refresh string) hostapi.HarnessCatalogEntry {
		t.Helper()
		entries, err := c.HarnessCatalog(ctx, hostapi.HarnessCatalogRequest{Scope: scope, Refresh: refresh})
		if err != nil {
			t.Fatal(err)
		}
		index := slices.IndexFunc(entries, func(entry hostapi.HarnessCatalogEntry) bool { return entry.Harness == "fixture" })
		if index < 0 || entries[index].Label != "Fixture Agent" || !slices.ContainsFunc(entries, func(entry hostapi.HarnessCatalogEntry) bool {
			return entry.Harness == "omp" && entry.Status == "missing" && len(entry.ConfigOptions) == 0
		}) {
			t.Fatalf("catalog %q: %+v", refresh, entries)
		}
		return entries[index]
	}
	if entry := read(""); entry.Status != "registered" || entry.UpdatedAt != "" || len(entry.ConfigOptions) != 0 {
		t.Fatalf("cache miss launched fixture: %+v", entry)
	}
	for _, refresh := range []string{"stale", "", "all"} {
		entry := read(refresh)
		if _, err := time.Parse(time.RFC3339, entry.UpdatedAt); err != nil || entry.Status != "ready" || entry.Version != "fixture" || len(entry.ConfigOptions) != 1 || entry.ConfigOptions[0].Category != "model" || len(entry.ConfigOptions[0].Options) != 2 || entry.ConfigOptions[0].Options[1].Value != "b" {
			t.Fatalf("catalog %q: %+v, %v", refresh, entry, err)
		}
	}
	if rows, err := c.ListSessionRows(ctx, hostapi.ListSessionsRequest{Scope: scope}); err != nil || len(rows.Sessions) != 0 {
		t.Fatalf("catalog created a session: %+v, %v", rows, err)
	}
	// Check raw admission independently of the SDK's negotiated grant snapshot.
	if _, err := e.d.Clients().SetGrants(id, []string{hostapi.CapExternalHarness, hostapi.CapWorkspace, hostapi.CapDaemonDetach}); err != nil {
		t.Fatal(err)
	}
	req := hostapi.HarnessCatalogRequest{Scope: scope}
	wire, he, _ := callDaemonRPCRawVersion(t, e.cli, tok, "1.19", hostapi.MethodHarnessCatalog, req, nil)
	if he != nil || !bytes.Contains(wire, []byte(`"status":"ready"`)) || bytes.Contains(wire, []byte(exe)) || bytes.Contains(wire, []byte("harness-wire-peer")) || bytes.Contains(wire, []byte(`"receipt"`)) {
		t.Fatalf("cache-only grant: %s, %v", wire, he)
	}
	for _, mode := range []string{"stale", "all"} {
		req.Refresh = mode
		for _, wsID := range []string{scope.WorkspaceID, "not-open"} {
			req.Scope.WorkspaceID = wsID
			_, he, _ := callDaemonRPCRawVersion(t, e.cli, tok, "1.19", hostapi.MethodHarnessCatalog, req, nil)
			if he == nil || he.Code != hostapi.CodePermissionDenied {
				t.Fatalf("%s discovery without execution intent on %q: %v", mode, wsID, he)
			}
		}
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
	refuse("1.18", hostapi.MethodHarnessCatalog, hostapi.HarnessCatalogRequest{Scope: scope}, nil, hostapi.CodeNotSupported)
	refuse("1.19", hostapi.MethodHarnessCatalog, hostapi.HarnessCatalogRequest{Scope: scope, Refresh: "force"}, nil, hostapi.CodeInvalidArgument)
	refuse("1.19", hostapi.MethodHarnessCatalog, hostapi.HarnessCatalogRequest{Scope: scope}, meta, hostapi.CodeInvalidArgument)
	for _, version := range []string{"1.10", "1.11"} {
		refuse(version, hostapi.MethodListHarnesses, hostapi.ListHarnessesRequest{Scope: scope}, nil, hostapi.CodeNotSupported)
		newer := create
		newer.Harness = "opencode"
		refuse(version, hostapi.MethodSessionCreateWithContext, newer, meta, hostapi.CodeNotSupported)
		refuse(version, hostapi.MethodProbeHarness, hostapi.ProbeHarnessRequest{Scope: scope, Harness: "opencode"}, nil, hostapi.CodeNotSupported)
	}
	unknown := create
	unknown.Harness = "unregistered-agent"
	if _, _, err := c.SessionCreateWithContext(t.Context(), *meta, unknown); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("unknown executor created a session: %v", err)
	}
	if _, err := c.ProbeHarness(t.Context(), hostapi.ProbeHarnessRequest{Scope: scope, Harness: unknown.Harness}); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("unknown executor probed: %v", err)
	}
	if rows, err := c.ListSessionRows(t.Context(), hostapi.ListSessionsRequest{Scope: scope}); err != nil || len(rows.Sessions) != 0 {
		t.Fatalf("unknown executor wrote a session: %+v %v", rows, err)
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
	unknownStart := start
	unknownStart.Harness = unknown.Harness
	if _, err := c.StartIntent(t.Context(), unknownStart); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("unknown start: %v", err)
	}
	engine := e.d.workspaces.Engines()[scope.WorkspaceID]
	if _, err := engine.GetHostReceipt(t.Context(), ns, meta.CommandID, id, scope.WorkspaceID); !errors.Is(err, session.ErrHostReceiptNotFound) {
		t.Fatalf("unknown start reserved a receipt: %v", err)
	}
	refuse("1.11", hostapi.MethodStartIntent, unknownStart, meta, hostapi.CodeNotSupported)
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
	refuse("1.12", hostapi.MethodListHarnesses, hostapi.ListHarnessesRequest{Scope: hostapi.Scope{WorkspaceID: absent.WorkspaceID}}, nil, hostapi.CodePermissionDenied)
	unknownStart.Scope = absent
	refuse("1.12", hostapi.MethodStartIntent, unknownStart, meta, hostapi.CodePermissionDenied)
	refuse("1.10", hostapi.MethodStartIntent, start, meta, hostapi.CodePermissionDenied)
	refuse("1.10", hostapi.MethodSessionCreateWithContext, create, meta, hostapi.CodePermissionDenied)
	refuse("1.10", hostapi.MethodProbeHarness, hostapi.ProbeHarnessRequest{Scope: scope, Harness: "omp"}, nil, hostapi.CodePermissionDenied)
}

func TestExternalHarnessWireUntrustedNoEffects(t *testing.T) {
	e, root := p4WP2TrustedDaemon(t)
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	absent := filepath.Join(e.base, "missing-agent")
	doc := fmt.Sprintf(`{"harnesses":{"omp":{"path":%q,"label":"Private label","loginCommand":"custom login"},"private-agent":{"path":%q,"args":["acp"],"label":"Private label"}}}`, absent, absent)
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(doc), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	id, tok := e.register(t, "untrusted-wire", nil)
	c := p4WP2Dial(t, ctx, e, tok)
	ws, err := c.WorkspaceOpen(ctx, hostapi.WorkspaceOpenRequest{Path: root, KeepOpen: true})
	if err != nil || ws.Workspace.Trusted {
		t.Fatalf("untrusted workspace: %+v %v", ws, err)
	}
	scope := hostapi.Scope{WorkspaceID: ws.Workspace.WorkspaceID}
	entries, err := c.ListHarnesses(ctx, scope)
	if err != nil || len(entries) != 3 || slices.ContainsFunc(entries, func(d hostapi.HarnessDescriptor) bool {
		return d.ID == "private-agent" || d.Label == "Private label" || d.LoginCommand == "custom login"
	}) {
		t.Fatalf("private registry disclosed: %+v %v", entries, err)
	}
	for _, mode := range []string{"", "stale", "all"} {
		if catalog, err := c.HarnessCatalog(ctx, hostapi.HarnessCatalogRequest{Scope: scope, Refresh: mode}); err != nil || catalog == nil || len(catalog) != 0 {
			t.Fatalf("untrusted catalog %q: %+v, %v", mode, catalog, err)
		}
	}
	probe, err := c.ProbeHarness(ctx, hostapi.ProbeHarnessRequest{Scope: scope, Harness: "omp"})
	if err != nil || probe.Status != "untrusted" {
		t.Fatalf("untrusted probe touched executable: %+v %v", probe, err)
	}
	meta := hostapi.IPCCommandMeta{CommandNamespace: c.Handshake().CommandNamespace, CommandID: "denied"}
	// The first refusal happens before namespace sync. Seed a known active
	// namespace so a lookup proves the absence of this exact command receipt.
	engine := e.d.workspaces.Engines()[scope.WorkspaceID]
	if err := engine.SyncHostNamespace(ctx, meta.CommandNamespace, id, scope.WorkspaceID, session.HostNamespaceActive); err != nil {
		t.Fatal(err)
	}
	create := hostapi.SessionCreateWithContextRequest{Scope: scope, AttachmentID: ws.AttachmentID, Goal: "blocked", Harness: "omp"}
	if _, _, err := c.SessionCreateWithContext(ctx, meta, create); hostapi.CodeOf(err) != hostapi.CodeWorkspaceUntrusted {
		t.Fatalf("untrusted create: %v", err)
	}
	if rows, err := c.ListSessionRows(ctx, hostapi.ListSessionsRequest{Scope: scope}); err != nil || len(rows.Sessions) != 0 {
		t.Fatalf("untrusted session written: %+v %v", rows, err)
	}
	if _, err := engine.GetHostReceipt(ctx, meta.CommandNamespace, meta.CommandID, id, scope.WorkspaceID); !errors.Is(err, session.ErrHostReceiptNotFound) {
		t.Fatalf("untrusted create reserved a receipt: %v", err)
	}
}
