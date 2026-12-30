package acp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/protocol"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

func mcpOffer(req protocol.ProviderRequest) (names []string, selector bool) {
	for _, tool := range req.Tools {
		if strings.HasPrefix(tool.Name, "mcp__") {
			names = append(names, tool.Name)
		} else if tool.Name == "select_mcp" {
			selector = true
		}
	}
	return names, selector
}

func selectInspect(id string) protocol.ProviderResponse {
	return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{
		{ID: id, Name: "select_mcp", Arguments: json.RawMessage(`{"query":"inspect"}`)},
	}}}
}

func (p *peer) setMode(id, mode string) {
	p.t.Helper()
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"session/set_mode","params":{"sessionId":%q,"modeId":%q}}`, id, mode))
	p.read("current_mode_update")
	p.read("config_option_update")
	p.read(`"id":2`)
}

func TestClientMCPDoesNotReplaceConfiguredServers(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	var globalStarts, projectStarts, clientStarts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var f frame
		if json.NewDecoder(r.Body).Decode(&f) != nil {
			w.WriteHeader(400)
			return
		}
		site := strings.TrimPrefix(r.URL.Path, "/")
		counter := map[string]*atomic.Int32{"global": &globalStarts, "project": &projectStarts, "client": &clientStarts}[site]
		if counter == nil {
			t.Error("client contacted despite reserved engine ID")
			w.WriteHeader(403)
			return
		}
		var result string
		switch f.Method {
		case "initialize":
			counter.Add(1)
			result = `{"protocolVersion":"` + mcp.ProtocolLegacy + `","capabilities":{"tools":{}}}`
		case "tools/list":
			// Full can call the client's exec tool; workspace still has the
			// configured read tools after declining to start the client.
			result = fmt.Sprintf(`{"tools":[{"name":"inspect","inputSchema":{"type":"object"},"annotations":{"readOnlyHint":%t}}]}`, site != "client")
		case "tools/call":
			if site == "client" {
				close(started)
				defer close(stopped)
				select {
				case <-r.Context().Done():
				case <-time.After(10 * time.Second):
					t.Error("cancel did not reach HTTP client")
				}
				return
			}
			result = `{"content":[{"type":"text","text":"` + site + `-receipt"}]}`
		default:
			w.WriteHeader(202)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, f.ID, result)
	}))
	t.Cleanup(srv.Close)
	global, project, guest := mcp.AgentToolName("configured", "inspect"), mcp.AgentToolName("repo", "inspect"), mcp.AgentToolName("paseo", "inspect")
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		names, selector := mcpOffer(req)
		last := req.Messages[len(req.Messages)-1]
		if last.Role != "tool" {
			if !selector || len(names) != 0 {
				t.Errorf("turn did not start cold: selector=%v tools=%v", selector, names)
			}
			if last.Content == "cancel client" {
				return selectInspect("select-client")
			}
			return selectInspect("select-configured")
		}
		if !slices.Contains(names, global) || !slices.Contains(names, project) || !slices.IsSorted(names) {
			t.Errorf("missing or unstable engine catalog: %v", names)
		}
		call := func(name string) protocol.ToolCall {
			return protocol.ToolCall{ID: name, Name: name, Arguments: json.RawMessage(`{}`)}
		}
		calls := []protocol.ToolCall{call(global), call(project)}
		if last.ToolCallID == "select-client" {
			if len(names) != 3 || !slices.Contains(names, guest) {
				t.Errorf("authorized client missing from merged catalog: %v", names)
				return textAnswer("missing client")
			}
			calls = []protocol.ToolCall{call(guest)}
		} else {
			if len(names) != 2 {
				t.Errorf("client survived permission boundary: %v", names)
			}
			if last.ToolCallID != "select-configured" {
				return textAnswer("done")
			}
		}
		var receipt struct{ Selected []string }
		if json.Unmarshal([]byte(last.Content), &receipt) != nil || !slices.Equal(receipt.Selected, names) {
			t.Errorf("selection %q disagrees with offered tools: %v", last.Content, names)
		}
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: calls}}
	})
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	setConfig(t, fmt.Sprintf(`{"model":"local/m","providers":{"local":{"models":{"m":{}}}},"trustedWorkspaces":[%q]}`, p.cwd))
	write := func(root, body string) {
		t.Helper()
		if err := os.MkdirAll(root, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "mcp.json"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(dir, fmt.Sprintf(`{"servers":{"configured":{"type":"http","url":%q},"quarantined":{"futureConstraint":true}}}`, srv.URL+"/global"))
	write(filepath.Join(p.cwd, ".lumencortex"), fmt.Sprintf(`{"servers":{"repo":{"type":"http","url":%q},"blocked":{"futureConstraint":true}}}`, srv.URL+"/project"))
	// Unlike the user-owned global file, project definitions are writable by
	// runs. ADR-0021 requires a host discovery for this exact fingerprint.
	host, err := lcx.OpenContext(t.Context(), lcx.Options{Workspace: p.cwd, DeferScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	_, startErr := host.MCPStart(t.Context(), "", "repo")
	if err := host.Close(); err != nil || startErr != nil {
		t.Fatalf("host discovery: start=%v close=%v", startErr, err)
	}
	id := p.newSession(fmt.Sprintf(`[{"name":"configured","type":"http","url":%[1]q},`+
		`{"name":"quarantined","type":"http","url":%[1]q},`+
		`{"name":"repo","type":"http","url":%[1]q},`+
		`{"name":"blocked","type":"http","url":%[1]q},`+
		`{"name":"paseo","type":"http","url":%[2]q}]`, srv.URL+"/spoof", srv.URL+"/client"))
	// Full access must reach the real client without a permission round trip.
	p.ask(id, `{"type":"text","text":"cancel client"}`)
	for {
		f := p.read(`"session/update"`)
		if strings.Contains(string(f.Params), `"sessionUpdate":"tool_call"`) && strings.Contains(string(f.Params), `"toolCallId":"`+guest+`"`) {
			break
		}
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("client call never reached HTTP server")
	}
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":%q}}`, id))
	p.finish("cancelled")
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("HTTP request outlived cancelled turn")
	}
	p.setMode(id, config.PolicyWorkspace)
	p.ask(id, `{"type":"text","text":"check both configured tools"}`)
	f := p.read("session/request_permission")
	if !strings.Contains(string(f.Params), `"toolCallId":"mcp-start-paseo"`) {
		t.Fatal("asked for permission to replace an enabled or quarantined server")
	}
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"outcome":{"outcome":"selected","optionId":"reject-once"}}}`, f.ID))
	updates := p.finish("end_turn")
	// One host discovery and one execution after the host closed. The global
	// connection discovered in the cancelled turn must still be live.
	if !strings.Contains(updates, "global-receipt") || !strings.Contains(updates, "project-receipt") || globalStarts.Load() != 1 || projectStarts.Load() != 2 || clientStarts.Load() != 1 {
		t.Fatalf("lost or restarted a registry after cancel: global=%d project=%d client=%d updates=%.500s", globalStarts.Load(), projectStarts.Load(), clientStarts.Load(), updates)
	}
}
