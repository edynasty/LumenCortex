package acp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

const bridgeModel = "acp:fixture/vendor/route:2"

// Re-exec only this test, with a loopback latch. The parent withholds the
// initialize reply until it has observed the bind response and other frames;
// no timeout or scheduling assumption stands in for nonblocking discovery.
func TestACPCatalogFixture(t *testing.T) {
	address, child := strings.CutPrefix(os.Args[len(os.Args)-1], "bridge-gate=")
	if !child {
		return
	}
	os.Exit(serveCatalogFixture(address))
}

func serveCatalogFixture(address string) int {
	dec, enc := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	const remote = "fixture-session"
	model, mode, thought := "base", "full", "small"
	catalog := func() json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`[
			{"id":"route","name":"Model","category":"model","type":"select","currentValue":%q,"options":[{"value":"base","name":"Base"},{"value":"vendor/route:2","name":"Routed"}]},
			{"id":"policy","name":"Rules","category":"mode","type":"select","currentValue":%q,"options":[{"value":"full","name":"Allow"},{"value":"plan","name":"Plan"}]},
			{"id":"compute","name":"Depth","category":"thought_level","type":"select","currentValue":%q,"options":[{"value":"small","name":"Small"},{"value":"deep","name":"Deep"}]}
		]`, model, mode, thought))
	}
	update := func(body string) {
		fmt.Printf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":%s}}`+"\n", remote, body)
	}
	var promptID json.RawMessage
	var crash bool
	for {
		var f frame
		if dec.Decode(&f) != nil {
			return 0
		}
		var p struct {
			SessionID, ConfigID, Value string
			MCPServers                 []json.RawMessage
			Prompt                     []struct{ Type, Text string }
		}
		if f.Method != "" && json.Unmarshal(f.Params, &p) != nil {
			return 1
		}
		reply := map[string]any{"jsonrpc": "2.0", "id": f.ID}
		switch f.Method {
		case "initialize":
			gate, err := net.DialTimeout("tcp", address, 5*time.Second)
			if err != nil {
				return 2
			}
			var token [1]byte
			_, err = io.ReadFull(gate, token[:])
			gate.Close()
			if err != nil {
				return 3
			}
			reply["result"] = json.RawMessage(`{"protocolVersion":1,"agentInfo":{"name":"fixture","version":"1"},"agentCapabilities":{"loadSession":true}}`)
		case "session/new", "session/load":
			if len(p.MCPServers) != 0 || f.Method == "session/load" && p.SessionID != remote {
				return 4
			}
			reply["result"] = map[string]any{"sessionId": remote, "configOptions": catalog()}
		case "session/set_config_option":
			if p.SessionID != remote {
				return 5
			}
			switch {
			case p.ConfigID == "route" && p.Value == "vendor/route:2":
				model = p.Value
			case p.ConfigID == "compute" && p.Value == "deep":
				thought = p.Value
			case p.ConfigID == "policy" && p.Value == "plan":
				mode = p.Value
			default:
				return 6
			}
			reply["result"] = map[string]any{"configOptions": catalog()}
		case "session/prompt":
			if p.SessionID != remote || model != "vendor/route:2" || len(p.Prompt) != 1 || p.Prompt[0].Type != "text" {
				return 7
			}
			if p.Prompt[0].Text == "crash" {
				crash = true
				update(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"discard"}}`)
				// Wait for a reply to prove the partial chunk reached the client
				// before simulating unexpected EOF without a terminal response.
				fmt.Printf(`{"jsonrpc":"2.0","id":"permit","method":"session/request_permission","params":{"sessionId":%q,"toolCall":{"title":"Check"},"options":[{"kind":"allow_once","optionId":"peer-grant","name":"Allow"}]}}`+"\n", remote)
				continue
			}
			if mode != "plan" || thought != "deep" || p.Prompt[0].Text != "first" && p.Prompt[0].Text != "next" {
				return 9
			}
			promptID = f.ID
			update(`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"public thought"}}`)
			update(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"first chunk"}}`)
			update(`{"sessionUpdate":"tool_call","toolCallId":"editor","title":"Edit file","status":"in_progress"}`)
			update(`{"sessionUpdate":"tool_call_update","toolCallId":"editor","content":[{"type":"content","content":{"type":"text","text":"tool progress"}},{"type":"diff","path":"README","oldText":"a","newText":"b"}]}`)
			update(`{"sessionUpdate":"plan","entries":[{"content":"Review change","status":"in_progress"}]}`)
			fmt.Printf(`{"jsonrpc":"2.0","id":"permit","method":"session/request_permission","params":{"sessionId":%q,"toolCall":{"toolCallId":"editor"},"options":[{"kind":"allow_always","optionId":"peer-grant","name":"Allow for this agent"},{"kind":"reject_once","optionId":"peer-reject","name":"Deny"}]}}`+"\n", remote)
			continue
		case "":
			if crash {
				return 8
			}
			if string(f.ID) != `"permit"` {
				return 10
			}
			if bytes.Contains(f.Result, []byte(`"cancelled"`)) {
				continue
			}
			if !bytes.Contains(f.Result, []byte(`"optionId":"peer-grant"`)) {
				return 11
			}
			update(`{"sessionUpdate":"tool_call_update","toolCallId":"editor","status":"completed"}`)
			update(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":" approved"}}`)
			reply["id"], reply["result"] = promptID, map[string]string{"stopReason": "end_turn"}
		case "session/cancel":
			return 0
		default:
			return 12
		}
		if enc.Encode(reply) != nil {
			return 13
		}
	}
}

type catalogClient struct {
	*peer
	gate *net.TCPListener
}

func newCatalogClient(t *testing.T) *catalogClient {
	t.Helper()
	gate, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { gate.Close() })
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		if req.Messages[len(req.Messages)-1].Content != "native" {
			t.Error("external turn fell back to a native model")
		}
		return textAnswer("native answer")
	})
	c := &catalogClient{p, gate}
	t.Setenv("LCX_ACP_THOUGHT_STREAM", "1")
	c.configure(true, true)
	return c
}

func (c *catalogClient) configure(trust, expose bool) {
	c.t.Helper()
	exe, err := os.Executable()
	if err != nil {
		c.t.Fatal(err)
	}
	trusted := "[]"
	if trust {
		trusted = fmt.Sprintf(`[%q]`, c.cwd)
	}
	switchConfig := ""
	if !expose {
		switchConfig = `"acp":{"exposeHarnesses":false},`
	}
	setConfig(c.t, fmt.Sprintf(`{%s"trustedWorkspaces":%s,"title":{"enabled":false},"model":"local/m",
		"providers":{"local":{"models":{"m":{"modalities":{"input":["text","image"]}}}}},
		"harnesses":{"fixture":{"label":"Fixture","path":%q,"args":["-test.run=^TestACPCatalogFixture$",%q]}}}`,
		switchConfig, trusted, exe, "bridge-gate="+c.gate.Addr().String()))
}

func (c *catalogClient) accept() *net.TCPConn {
	c.t.Helper()
	if err := c.gate.SetDeadline(time.Now().Add(8 * time.Second)); err != nil {
		c.t.Fatal(err)
	}
	conn, err := c.gate.AcceptTCP()
	if err != nil {
		c.t.Fatal(err)
	}
	return conn
}

func (c *catalogClient) release() {
	c.t.Helper()
	conn := c.accept()
	defer conn.Close()
	if _, err := conn.Write([]byte{1}); err != nil {
		c.t.Fatal(err)
	}
}

func (c *catalogClient) selectValue(id, key, value string) string {
	c.t.Helper()
	c.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":"pick","method":"session/set_config_option","params":{"sessionId":%q,"configId":%q,"value":%q}}`, id, key, value))
	var updates strings.Builder
	for {
		f := c.read(`"jsonrpc":"2.0"`)
		if f.Method == "session/update" {
			updates.Write(f.Params)
			continue
		}
		if string(f.ID) != `"pick"` || !bytes.Contains(f.Result, []byte(`"currentValue":"`+value+`"`)) || !strings.Contains(updates.String(), "config_option_update") {
			c.t.Fatalf("picker %s=%s: %s %s %s", key, value, f.Result, f.Error, updates.String())
		}
		return updates.String()
	}
}

func (c *catalogClient) selectHarness(id string) {
	c.t.Helper()
	c.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":10,"method":"session/set_model","params":{"sessionId":%q,"modelId":%q}}`, id, bridgeModel))
	if updates := c.read("config_option_update"); bytes.Contains(updates.Params, []byte("service_tier")) || !bytes.Contains(updates.Params, []byte(`"currentValue":"`+bridgeModel+`"`)) {
		c.t.Fatalf("wrong model or native policy in external picker: %s", updates.Params)
	}
	c.read(`"availableCommands":[]`)
	c.read(`"id":10`)
	c.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":11,"method":"session/set_mode","params":{"sessionId":%q,"modeId":"plan"}}`, id))
	c.read(`"currentModeId":"plan"`)
	c.read(`"currentValue":"plan"`)
	c.read(`"id":11`)
	c.selectValue(id, "thought_level", "deep")
}

func (c *catalogClient) approval(id string) frame {
	c.t.Helper()
	var updates strings.Builder
	for {
		f := c.read(`"jsonrpc":"2.0"`)
		if f.Method == "session/update" {
			updates.Write(f.Params)
			continue
		}
		if f.Method != "session/request_permission" || !bytes.Contains(f.Params, []byte(id)) || !bytes.Contains(f.Params, []byte(`"toolCallId":"editor"`)) || !bytes.Contains(f.Params, []byte(`"optionId":"peer-grant"`)) || bytes.Contains(f.Params, []byte(`"allow-once"`)) {
			c.t.Fatalf("wrong approval owner or options: %s %s", f.Params, f.Error)
		}
		for _, want := range []string{"public thought", "first chunk", `"sessionUpdate":"tool_call"`, "tool progress", "README", `"sessionUpdate":"plan"`, "Review change"} {
			if !strings.Contains(updates.String(), want) {
				c.t.Fatalf("missing live %q before approval: %s", want, updates.String())
			}
		}
		return f
	}
}

func (c *catalogClient) approve(f frame, option string) {
	c.t.Helper()
	c.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"outcome":{"outcome":"selected","optionId":%q}}}`, f.ID, option))
}

func (c *catalogClient) rejectNativeSwitch(id string) {
	c.t.Helper()
	c.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"method":"session/set_model","params":{"sessionId":%q,"modelId":"local/m"}}`, id))
	f := c.read(`"jsonrpc":"2.0"`)
	if f.Method == "session/update" && bytes.Contains(f.Params, []byte("config_option_update")) && !bytes.Contains(f.Params, []byte("local/m")) {
		f = c.read(`"code":-32602`)
	}
	if !bytes.Contains(f.Error, []byte(`"code":-32602`)) {
		c.t.Fatalf("accepted a cross-executor switch: %s %s", f.Params, f.Result)
	}
}

func TestACPHarnessCatalogLiveRouteLockAndPermissions(t *testing.T) {
	c := newCatalogClient(t)
	const clientMCP = `[{"name":"blocked","command":"must-never-launch"}]`
	id := c.newSession(clientMCP)
	// Other bindings can load, list and close while the only probe is held.
	other := c.newSession(`[]`)
	c.rebind("session/resume", other)
	closed := c.newSession(`[]`)
	c.send(`{"jsonrpc":"2.0","id":2,"method":"session/list"}`)
	c.read(`"sessions":[]`)
	c.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"method":"session/close","params":{"sessionId":%q}}`, closed))
	c.read(`"id":3`)
	// Keep the main binding busy before its first commit. A batch completion
	// must update the replacement binding and defer, not lose, this one.
	c.setMode(id, "workspace")
	c.ask(id, `{"type":"text","text":"native"}`)
	c.read("session/request_permission")
	c.release()
	push := string(c.read("config_option_update").Params)
	for _, want := range []string{other, "local/m", bridgeModel, "[Fixture] Routed", `"supportsImageInput":false`} {
		if !strings.Contains(push, want) || strings.Contains(push, closed) || strings.Contains(push, "bridge-gate=") {
			t.Fatalf("wrong catalog push: %s", push)
		}
	}
	c.send(fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":%q}}`, id))
	if got := c.finish("cancelled"); !strings.Contains(got, id) || !strings.Contains(got, bridgeModel) || strings.Contains(got, closed) {
		t.Fatalf("lost or misrouted catalog update during prompt: %s", got)
	}
	c.selectHarness(id)
	for _, block := range []string{`{"type":"image","mimeType":"image/png","data":"` + pngData + `"}`, `{"type":"text","text":"/debug on"}`, `{"type":"text","text":"/space 8k"}`, `{"type":"text","text":"/review"}`} {
		c.ask(id, block)
		c.read(`"code":-32602`)
	}
	c.send(`{"jsonrpc":"2.0","id":2,"method":"session/list"}`)
	c.read(`"sessions":[]`)
	c.ask(id, `{"type":"text","text":"first"}`)
	locked := string(c.read("config_option_update").Params)
	if !strings.Contains(locked, bridgeModel) || strings.Contains(locked, "local/m") || strings.Contains(locked, "service_tier") {
		t.Fatalf("draft did not pin before launching the turn: %s", locked)
	}
	c.release()
	f := c.approval(id)
	c.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":4,"method":"session/set_model","params":{"sessionId":%q,"modelId":"local/m"}}`, id))
	c.read(`"code":-32010`)
	c.approve(f, "peer-grant")
	if got := c.finish("end_turn"); !strings.Contains(got, `"status":"completed"`) || !strings.Contains(got, " approved") || strings.Contains(got, "first chunk") || strings.Contains(got, "usage_update") {
		t.Fatalf("wrong terminal output or duplicated live prefix: %s", got)
	}
	c.rejectNativeSwitch(id)
	for _, method := range []string{"session/load", "session/resume"} {
		if method == "session/resume" {
			c.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"method":"session/close","params":{"sessionId":%q}}`, id))
			c.read(`"id":3`)
		}
		if got := c.rebind(method, id); got["model"] != bridgeModel || got["mode"] != "plan" || got["thought_level"] != "deep" || len(got) != 3 {
			t.Fatalf("%s lost durable settings: %v", method, got)
		}
		c.rejectNativeSwitch(id)
	}
	c.ask(id, `{"type":"text","text":"next"}`)
	next := c.approval(id) // the previous allow_always belongs only to the peer
	c.send(fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":%q}}`, id))
	if got := c.finish("cancelled"); !strings.Contains(got, `"status":"failed"`) || !strings.Contains(got, `"lumencortex/streamReset":true`) {
		t.Fatalf("unfinished external stream after cancellation: %s", got)
	}
	c.approve(next, "peer-grant")
	c.rejectNativeSwitch(id)

	// A cache hit must populate both legacy and standard pickers on bind. It
	// must not inherit the previous session's access mode or executor pin.
	c.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":5,"method":"session/new","params":{"cwd":%q,"mcpServers":[]}}`, c.cwd))
	cached := c.read(bridgeModel)
	var draft struct{ SessionID string }
	if json.Unmarshal(cached.Result, &draft) != nil || draft.SessionID == "" || bytes.Count(cached.Result, []byte(bridgeModel)) != 2 {
		t.Fatalf("cache miss or picker disagreement: %s", cached.Result)
	}
	c.read("available_commands_update")
	if got := c.selectValue(draft.SessionID, "model", bridgeModel); strings.Contains(got, `"currentValue":"plan"`) {
		t.Fatalf("another binding's mode used as a grant: %s", got)
	}
	c.selectValue(draft.SessionID, "model", "local/m")
	if got := commandTurn(c.peer, draft.SessionID, "native"); !strings.Contains(got, "native answer") || !strings.Contains(got, "config_option_update") || strings.Contains(got, bridgeModel) {
		t.Fatalf("native draft did not lock: %s", got)
	}
	c.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":6,"method":"session/set_model","params":{"sessionId":%q,"modelId":%q}}`, draft.SessionID, bridgeModel))
	c.read(`"code":-32602`)
}

func TestACPHarnessFailureAndRevocationAreClosed(t *testing.T) {
	for _, scenario := range []string{"crash", "disabled", "untrusted", "invalid-grant", "disable-approval"} {
		t.Run(scenario, func(t *testing.T) {
			c := newCatalogClient(t)
			id := c.newSession(`[]`)
			c.release()
			c.read("config_option_update")
			c.selectHarness(id)
			switch scenario {
			case "disabled", "untrusted":
				c.configure(scenario != "untrusted", scenario != "disabled")
				c.ask(id, `{"type":"text","text":"first"}`)
				if u := c.read("config_option_update"); bytes.Contains(u.Params, []byte("acp:fixture")) {
					t.Fatalf("still advertised revoked model: %s", u.Params)
				}
				c.read(`"code":-32004`)
				c.send(`{"jsonrpc":"2.0","id":7,"method":"session/list"}`)
				c.read(`"sessions":[]`)
				return
			case "crash":
				c.ask(id, `{"type":"text","text":"crash"}`)
				c.read("config_option_update")
				c.release()
				c.read("discard")
				c.approve(c.read("session/request_permission"), "peer-grant")
				c.read("lumencortex/streamReset")
				c.read(`"code":-32603`)
			default:
				c.ask(id, `{"type":"text","text":"first"}`)
				c.read("config_option_update")
				c.release()
				f := c.approval(id)
				if scenario == "disable-approval" {
					c.configure(true, false)
					c.approve(f, "peer-grant")
				} else {
					c.approve(f, "allow-once")
				}
				if got := c.finish("cancelled"); strings.Contains(got, " approved") {
					t.Fatal("unoffered or revoked permission was granted")
				}
			}
			c.rejectNativeSwitch(id)
		})
	}
}

func TestACPHarnessDisconnectReapsHeldCatalogProbe(t *testing.T) {
	var held *net.TCPConn
	// Registered before factoryPeer's cleanup, so the server has joined first.
	t.Cleanup(func() {
		if held != nil {
			defer held.Close()
			_ = held.SetReadDeadline(time.Now().Add(time.Second))
			var buf [1]byte
			if _, err := held.Read(buf[:]); err != io.EOF {
				t.Errorf("probe outlived connection: %v", err)
			}
		}
	})
	c := newCatalogClient(t)
	c.newSession(`[]`)
	held = c.accept()
}
