package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/protocol"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

func TestInvalidFramesAndLargeIDs(t *testing.T) {
	input := `{
[]
{"jsonrpc":"2.0","id":9007199254740993,"method":"initialize","params":{"protocolVersion":1}}
{"jsonrpc":"2.0","method":"unknown-notification"}
{"jsonrpc":"2.0","id":"bad","method":"session/new","params":{"cwd":"."}}
{"jsonrpc":"2.0","id":"arbitrary","method":"other"}
{"jsonrpc":"2.0","id":4,"result":{}}
`
	var out bytes.Buffer
	if err := Serve(t.Context(), io.NopCloser(strings.NewReader(input)), &out, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 5 {
		t.Fatal(out.String())
	}
	for i, want := range []struct {
		id   string
		code int
	}{{"null", -32700}, {"null", -32600}, {"9007199254740993", 0}, {`"bad"`, -32602}, {`"arbitrary"`, -32601}} {
		var got struct {
			ID    json.RawMessage
			Error rpcError
		}
		if json.Unmarshal([]byte(lines[i]), &got) != nil || string(got.ID) != want.id || got.Error.Code != want.code {
			t.Fatalf("frame %d: %s", i, lines[i])
		}
	}
}

// Use a real client-owned stdio process. It speaks initialize/initialized
// and will not return a result to a discovery-only or stale binding.
func TestACPStdioServerHelper(t *testing.T) {
	if os.Getenv("LCX_TEST_ACP_MCP") != "child-only" {
		return
	}
	in := bufio.NewScanner(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	initialized := false
	for in.Scan() {
		var f frame
		if json.Unmarshal(in.Bytes(), &f) != nil {
			os.Exit(2)
		}
		var result any
		switch f.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": mcp.ProtocolLegacy, "capabilities": map[string]any{"tools": struct{}{}}}
		case "notifications/initialized":
			initialized = true
			continue
		case "tools/list":
			if !initialized {
				os.Exit(3)
			}
			result = json.RawMessage(`{"tools":[{"name":"inspect","description":"Return test evidence","inputSchema":{"type":"object","properties":{}},"annotations":{"readOnlyHint":true}},{"name":"exec","inputSchema":{"type":"object"}}]}`)
		case "tools/call":
			result = json.RawMessage(`{"content":[{"type":"text","text":"client-tool-receipt"}]}`)
		default:
			os.Exit(4)
		}
		if out.Encode(map[string]any{"jsonrpc": "2.0", "id": f.ID, "result": result}) != nil {
			os.Exit(5)
		}
	}
	os.Exit(0)
}

type testProvider func(protocol.ProviderRequest) protocol.ProviderResponse

func (p testProvider) Model() string { return "m" }
func (p testProvider) Complete(_ context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	return p(req), nil
}

type peer struct {
	t    *testing.T
	conn net.Conn
	in   *bufio.Reader
	cwd  string
}

func isolatedHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "XDG_STATE_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(key, home)
	}
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("LCX_ACP_DEFAULT_MODE", "full")
	t.Setenv("LCX_ACP_DEPTH", "")
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	setConfig(t, `{"model":"local/m","providers":{"local":{"models":{"m":{"limit":{"context":64000,"output":2048}},"second":{}}}}}`)
}

func setConfig(t *testing.T, body string) {
	t.Helper()
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body, `"trustedWorkspaces"`) {
		// The resolver also searches GUI/system locations outside PATH. Pin
		// every builtin not explicitly supplied by the test to a missing file.
		t.Setenv("PATH", dir)
		var data map[string]json.RawMessage
		if err := json.Unmarshal([]byte(body), &data); err != nil {
			t.Fatal(err)
		}
		harnesses := make(map[string]config.Harness)
		if raw := data["harnesses"]; raw != nil {
			if err := json.Unmarshal(raw, &harnesses); err != nil {
				t.Fatal(err)
			}
		}
		for id := range (config.Effective{}).HarnessRegistry() {
			if _, supplied := harnesses[id]; !supplied {
				harnesses[id] = config.Harness{Path: filepath.Join(dir, "missing-"+id)}
			}
		}
		data["harnesses"], err = json.Marshal(harnesses)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		body = string(raw)
	}
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func testPeer(t *testing.T, provider testProvider) *peer {
	t.Helper()
	return factoryPeer(t, func(config.ResolvedModel) (protocol.Provider, error) { return provider, nil })
}

func factoryPeer(t *testing.T, factory lcx.ProviderFactory) *peer {
	t.Helper()
	isolatedHome(t)
	a, b := net.Pipe()
	if err := b.SetDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		done <- Serve(ctx, a, a, io.Discard, factory)
	}()
	t.Cleanup(func() {
		cancel()
		b.Close()
		select {
		case err := <-done:
			if err != nil && !t.Failed() {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("ACP shutdown hung")
		}
	})
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := &peer{t, b, bufio.NewReader(b), cwd}
	p.send(`{"jsonrpc":"2.0","id":"init","method":"initialize","params":{"protocolVersion":1}}`)
	init := p.read(`"protocolVersion":1`)
	var caps struct {
		AgentCapabilities struct{ MCPCapabilities struct{ HTTP, SSE bool } }
	}
	if json.Unmarshal(init.Result, &caps) != nil || !caps.AgentCapabilities.MCPCapabilities.HTTP || !caps.AgentCapabilities.MCPCapabilities.SSE {
		t.Fatal("missing remote MCP capabilities")
	}
	return p
}

func (p *peer) send(line string) {
	p.t.Helper()
	if _, err := io.WriteString(p.conn, line+"\n"); err != nil {
		p.t.Fatal(err)
	}
}
func (p *peer) read(want string) frame {
	p.t.Helper()
	line, err := p.in.ReadString('\n')
	var f frame
	if err != nil || json.Unmarshal([]byte(line), &f) != nil || !strings.Contains(line, want) || strings.Contains(line, "child-only") {
		p.t.Fatalf("want %q, got %.500s (%v)", want, line, err)
	}
	return f
}
func (p *peer) newSession(servers string) string {
	p.t.Helper()
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"session/new","params":{"cwd":%q,"mcpServers":%s}}`, p.cwd, servers))
	result := p.read(`"sessionId"`)
	var data struct{ SessionID string }
	if json.Unmarshal(result.Result, &data) != nil || data.SessionID == "" {
		p.t.Fatal("no session")
	}
	p.read("available_commands_update")
	return data.SessionID
}
func (p *peer) ask(id, block string) {
	p.t.Helper()
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":"turn","method":"session/prompt","params":{"sessionId":%q,"prompt":[%s]}}`, id, block))
}
func (p *peer) finish(want string) string {
	p.t.Helper()
	var updates strings.Builder
	for {
		f := p.read(`"jsonrpc":"2.0"`)
		if f.Method == "session/update" {
			updates.Write(f.Params)
			continue
		}
		if string(f.ID) != `"turn"` || !bytes.Contains(f.Result, []byte(`"stopReason":"`+want+`"`)) {
			p.t.Fatalf("unexpected turn end: %+v %s %s", f, string(f.Result), string(f.Error))
		}
		return updates.String()
	}
}

func TestLargeFramesCancelPermissionAndChangeModel(t *testing.T) {
	p := testPeer(t, func(protocol.ProviderRequest) protocol.ProviderResponse {
		t.Error("cancelled before admission")
		return protocol.ProviderResponse{}
	})
	t.Setenv("LCX_ACP_DEFAULT_MODE", config.PolicyWorkspace)
	id := p.newSession(`[{"name":"blocked","command":"not-approved"}]`)
	big := strings.Repeat("a", 1<<20)
	p.ask(id, `{"type":"image","data":"`+big+`","mimeType":"image/png"}`)
	p.read(`"code":-32602`)
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"session/set_model","params":{"sessionId":%q,"modelId":"local/second"}}`, id))
	p.read(`"currentValue":"local/second"`)
	p.read(`"sessionUpdate":"usage_update"`)
	p.read(`"id":2`)
	p.ask(id, `{"type":"text","text":"`+big+`"}`)
	f := p.read("session/request_permission")
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":%q}}`, id))
	p.finish("cancelled")
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"outcome":{"outcome":"selected","optionId":"allow-once"}}}`, f.ID))
	p.send(`{"jsonrpc":"2.0","id":3,"method":"session/list"}`)
	p.read(`"sessions":[]`)
}

func TestMCPDecisionIsOneTurnOneSessionAndOutputLimit(t *testing.T) {
	name := mcp.AgentToolName("local", "inspect")
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		last := req.Messages[len(req.Messages)-1]
		if last.Role == "tool" {
			if !strings.Contains(last.Content, "client-tool-receipt") {
				t.Errorf("no call result: %s", last.Content)
			}
			return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "verified"}}
		}
		names, _ := mcpOffer(req)
		if len(names) > 0 {
			if len(names) != 1 || names[0] != name {
				t.Errorf("workspace server approval must not grant MCP exec: %v", names)
			}
			return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "mcp1", Name: name, Arguments: json.RawMessage(`{}`)}}}}
		}
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "unfinished"}, FinishReason: protocol.FinishLength}
	})
	// Exercise one-turn stdio approval and output limits with direct exposure.
	t.Setenv("LCX_ACP_DEFAULT_MODE", config.PolicyWorkspace)
	setConfig(t, `{"model":"local/m","features":{"mcpDirect":true},"providers":{"local":{"models":{"m":{}}}}}`)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(exe, filepath.Join(p.cwd, "mcp-helper")); err == nil {
		exe = "./mcp-helper"
	}
	id := p.newSession(fmt.Sprintf(`[{"name":"local","command":%q,"args":["-test.run=^TestACPStdioServerHelper$"],"env":[{"name":"LCX_TEST_ACP_MCP","value":"child-only"}]}]`, exe))
	ask := `{"type":"text","text":"Inspect."}`
	p.ask(id, ask)
	f := p.read("session/request_permission")
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"outcome":{"outcome":"selected","optionId":"allow-once"}}}`, f.ID))
	updates := p.finish("end_turn")
	if !strings.Contains(updates, "client-tool-receipt") || !strings.Contains(updates, "verified") {
		t.Fatal(updates)
	}
	p.ask(id, ask)
	next := p.read("session/request_permission")
	if bytes.Equal(next.ID, f.ID) {
		t.Fatal("approval request ID reused")
	}
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"unsupported"}}`, next.ID))
	p.finish("max_tokens")
	other := p.newSession(`[]`)
	p.ask(other, ask)
	p.finish("max_tokens")
	p.send(`{"jsonrpc":"2.0","id":4,"method":"session/list"}`)
	if !bytes.Contains(p.read(id).Result, []byte(other)) {
		t.Fatal("missing second session")
	}
}
