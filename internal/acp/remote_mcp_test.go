package acp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestClientTransportIsolation(t *testing.T) {
	var warnings bytes.Buffer
	cfgs, err := clientServers(t.TempDir(), []json.RawMessage{
		json.RawMessage(`{"type":"future\nignored","name":"experimental","url":"secret","headers":{"key":"secret"}}`),
		json.RawMessage(`{"name":"events","type":"sse","url":"https://example.test/events","headers":[{"name":"x-credential","value":"literal"}]}`),
	}, &warnings)
	if err != nil || len(cfgs) != 1 || cfgs[0].Transport != mcp.TransportSSE || cfgs[0].Headers["X-Credential"] != "literal" {
		t.Fatalf("unsupported transport disrupted valid siblings: %v", err)
	}
	if out := warnings.String(); strings.Count(out, "\n") != 1 || !strings.Contains(out, "experimental") || !strings.Contains(out, "future") || strings.Contains(out, "secret") {
		t.Fatalf("unsafe warning %q", out)
	}
	for _, spec := range []string{
		`{"name":"x","command":"true","env":[{"name":"K","value":"{env:LOCAL_KEY}"}]}`,
		`{"name":"x","type":"http","url":"https://example.test","headers":[{"name":"a","value":"{secret:LOCAL_KEY}"}]}`,
		`{"name":"x","type":"http","url":"https://example.test","headers":[{"name":"a","value":"1"},{"name":"A","value":"2"}]}`,
		`{"name":"x","type":"sse","url":"unix:///private/socket"}`,
	} {
		if _, err := clientServers(t.TempDir(), []json.RawMessage{json.RawMessage(spec)}, io.Discard); err == nil {
			t.Errorf("unsafe ACP config accepted: %s", spec)
		}
	}
}

func TestRemoteMCPApprovalIsBoundToOneClientDefinition(t *testing.T) {
	var starts, calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer child-only" {
			t.Error("missing client authorization")
			w.WriteHeader(403)
			return
		}
		var f frame
		if json.NewDecoder(r.Body).Decode(&f) != nil {
			w.WriteHeader(400)
			return
		}
		var result string
		switch f.Method {
		case "initialize":
			starts.Add(1)
			result = `{"protocolVersion":"` + mcp.ProtocolLegacy + `","capabilities":{"tools":{}}}`
		case "notifications/initialized":
			w.WriteHeader(202)
			return
		case "tools/list":
			result = `{"tools":[{"name":"inspect","inputSchema":{"type":"object","properties":{}},"annotations":{"readOnlyHint":true}}]}`
		case "tools/call":
			calls.Add(1)
			result = `{"content":[{"type":"text","text":"remote-receipt"}]}`
		default:
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, f.ID, result)
	}))
	defer srv.Close()
	name := mcp.AgentToolName("remote", "inspect")
	var turns atomic.Int32
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		names, selector := mcpOffer(req)
		last := req.Messages[len(req.Messages)-1]
		if last.Role != "tool" {
			// A session-level server grant must not carry over the selected page.
			if len(names) != 0 {
				t.Errorf("client tools exposed before selection: %v", names)
			}
			if !selector {
				return textAnswer("not authorized")
			}
			return selectInspect(fmt.Sprintf("select-remote-%d", turns.Add(1)))
		}
		if len(names) != 1 || names[0] != name {
			t.Errorf("expected only the selected client tool, got %v", names)
			return textAnswer("missing client")
		}
		remoteID := fmt.Sprintf("remote-%d", turns.Load())
		if last.ToolCallID == "select-"+remoteID {
			var receipt struct{ Selected []string }
			if json.Unmarshal([]byte(last.Content), &receipt) != nil || len(receipt.Selected) != 1 || receipt.Selected[0] != name {
				t.Errorf("missing client selection receipt: %s", last.Content)
				return textAnswer("missing selection")
			}
			return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: remoteID, Name: name, Arguments: json.RawMessage(`{}`)}}}}
		}
		if last.ToolCallID != remoteID || !strings.Contains(last.Content, "remote-receipt") {
			t.Error("missing HTTP tool receipt")
		}
		return textAnswer("inspected")
	})
	t.Setenv("LCX_ACP_DEFAULT_MODE", config.PolicyWorkspace)
	defs := fmt.Sprintf(`[{"type":"unknown","name":"future"},{"type":"http","name":"remote","url":%q,"headers":[{"name":"Authorization","value":"Bearer child-only"}]}]`, srv.URL+"/child-only?token=child-only")
	id := p.newSession(defs)
	ask := `{"type":"text","text":"Inspect."}`
	p.ask(id, ask)
	f := p.read("session/request_permission")
	if !bytes.Contains(f.Params, []byte(`"allow_always"`)) || !bytes.Contains(f.Params, []byte(srv.URL)) {
		t.Fatal("no origin or session-level choice")
	}
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"outcome":{"outcome":"selected","optionId":"allow-always"}}}`, f.ID))
	if !strings.Contains(p.finish("end_turn"), "remote-receipt") {
		t.Fatal("approved HTTP server unavailable")
	}
	p.ask(id, ask)
	if !strings.Contains(p.finish("end_turn"), "remote-receipt") || calls.Load() != 2 {
		t.Fatal("binding lost its grant")
	}
	load := func(servers string) {
		t.Helper()
		p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":10,"method":"session/load","params":{"cwd":%q,"sessionId":%q,"mcpServers":%s}}`, p.cwd, id, servers))
		for {
			if f := p.read(`"jsonrpc":"2.0"`); f.Method != "session/update" {
				if string(f.ID) != "10" || len(f.Error) != 0 {
					t.Fatal("load failed")
				}
				break
			}
		}
		p.read("available_commands_update")
	}
	load(strings.Replace(defs, "Bearer child-only", "Bearer another-value", 1))
	for _, binding := range []string{id, p.newSession(defs)} {
		p.ask(binding, ask)
		f := p.read("session/request_permission")
		p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"outcome":{"outcome":"selected","optionId":"reject-once"}}}`, f.ID))
		if !strings.Contains(p.finish("end_turn"), "not authorized") || calls.Load() != 2 {
			t.Fatal("unapproved server ran")
		}
	}
	p.setMode(id, config.PolicyFull)
	load(defs)
	p.ask(id, ask)
	if !strings.Contains(p.finish("end_turn"), "remote-receipt") || calls.Load() != 3 {
		t.Fatal("full access did not use the loaded client without a prompt")
	}
	p.setMode(id, config.PolicyWorkspace)
	p.ask(id, ask)
	f = p.read("session/request_permission")
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"outcome":{"outcome":"selected","optionId":"reject-once"}}}`, f.ID))
	if !strings.Contains(p.finish("end_turn"), "not authorized") || starts.Load() != 3 {
		t.Fatal("full access leaked a workspace grant")
	}
	setConfig(t, fmt.Sprintf(`{"model":"local/m","providers":{"local":{"models":{"m":{}}}},"trustedWorkspaces":[%q]}`, p.cwd))
	trusted := p.newSession(defs)
	p.ask(trusted, ask)
	f = p.read("session/request_permission")
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"outcome":{"outcome":"selected","optionId":"allow-always"}}}`, f.ID))
	if !strings.Contains(p.finish("end_turn"), "remote-receipt") || calls.Load() != 4 {
		t.Fatal("client server was not authorized in the trusted workspace")
	}
	p.setMode(trusted, config.PolicyReadOnly)
	p.ask(trusted, ask)
	if !strings.Contains(p.finish("end_turn"), "not authorized") || starts.Load() != 4 {
		t.Fatal("read-only mode started a client with a cached workspace grant")
	}
	p.setMode(trusted, config.PolicyWorkspace)
	setConfig(t, `{"model":"local/m","providers":{"local":{"models":{"m":{}}}}}`)
	p.ask(trusted, ask)
	f = p.read("session/request_permission")
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"outcome":{"outcome":"selected","optionId":"reject-once"}}}`, f.ID))
	if !strings.Contains(p.finish("end_turn"), "not authorized") || starts.Load() != 4 || calls.Load() != 4 {
		t.Fatal("trust revocation retained an old client server approval")
	}
	for _, dir := range []string{p.cwd, os.Getenv("XDG_STATE_HOME")} {
		err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			raw, err := os.ReadFile(path)
			if bytes.Contains(raw, []byte("child-only")) {
				t.Errorf("client credential persisted: %s", d.Name())
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
