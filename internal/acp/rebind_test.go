package acp

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

func (p *peer) rebind(method, id string) map[string]string {
	p.t.Helper()
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":12,"method":%q,"params":{"cwd":%q,"sessionId":%q,"mcpServers":[]}}`, method, p.cwd, id))
	for {
		f := p.read(`"jsonrpc":"2.0"`)
		if method == "session/load" && f.Method == "session/update" {
			continue
		}
		var reply struct {
			ConfigOptions []struct{ ID, CurrentValue string }
		}
		if string(f.ID) != "12" || json.Unmarshal(f.Result, &reply) != nil {
			p.t.Fatalf("%s: unexpected response %s %s %s", method, f.Params, f.Result, f.Error)
		}
		values := make(map[string]string)
		for _, option := range reply.ConfigOptions {
			values[option.ID] = option.CurrentValue
		}
		p.read("available_commands_update")
		return values
	}
}

func TestRebindRefreshesCatalogAndPreservesLiveRouteAndWindow(t *testing.T) {
	p := factoryPeer(t, func(model config.ResolvedModel) (protocol.Provider, error) {
		return testProvider(func(req protocol.ProviderRequest) protocol.ProviderResponse {
			ans := textAnswer(fmt.Sprintf("route=%s effort=%s tier=%s", model.Ref, req.ReasoningEffort, req.ServiceTier))
			ans.Usage = protocol.Usage{PromptTokens: 123, CompletionTokens: 3, TotalTokens: 126}
			return ans
		}), nil
	})
	configure := func(size int) {
		setConfig(t, fmt.Sprintf(`{"model":"local/a","title":{"enabled":false},"providers":{"local":{"models":{
			"a":{},"b":{"limit":{"context":%d},"reasoning":{"format":"reasoning-effort","efforts":["low","high"]}}
		}}}}`, size))
	}
	configure(64000)
	id := p.newSession(`[]`)
	commandTurn(p, id, "begin") // saved model is a; the later manual pick is b
	set := func(key, value string) {
		t.Helper()
		p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":7,"method":"session/set_config_option","params":{"sessionId":%q,"configId":%q,"value":%q}}`, id, key, value))
		if key == "mode" {
			p.read("current_mode_update")
		}
		p.read("config_option_update")
		if key == "model" {
			p.read(`"used":123`)
		}
		p.read(`"id":7`)
	}
	set("mode", "read-only")
	set("model", "local/b")
	set("thought_level", "high")
	commandTurn(p, id, "/fast on")
	want := map[string]string{"mode": "read-only", "model": "local/b", "thought_level": "high", "service_tier": "priority"}
	for i, method := range []string{"session/load", "session/resume"} {
		size := 96000 + 1000*i
		configure(size)
		if got := p.rebind(method, id); !maps.Equal(got, want) {
			t.Fatalf("%s: settings = %v, want %v", method, got, want)
		}
		if got := commandTurn(p, id, "continue"); !strings.Contains(got, "route=local/b effort=high tier=priority") {
			t.Fatalf("%s did not apply restored settings: %s", method, got)
		}
		if got := p.rebind(method, id); !maps.Equal(got, want) {
			t.Fatalf("%s: post-turn settings = %v", method, got)
		}
		p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":8,"method":"session/set_model","params":{"sessionId":%q,"modelId":"local/b"}}`, id))
		p.read("config_option_update")
		var gauge struct{ Update struct{ Size, Used int } }
		if json.Unmarshal(p.read("usage_update").Params, &gauge) != nil || gauge.Update.Size != size || gauge.Update.Used != 123 {
			t.Fatalf("%s: stale capacity or lost latest window: %+v", method, gauge)
		}
		p.read(`"id":8`)
	}
	setConfig(t, `{"model":"local/a","providers":{"local":{"models":{"a":{}}}}}`)
	if got := p.rebind("session/resume", id); got["model"] != "local/a" || got["thought_level"] != "auto" || got["mode"] != "read-only" {
		t.Fatalf("removed route/effort retained or mode elevated: %v", got)
	}
}

func TestRebindDraftKeepsReservationInMemory(t *testing.T) {
	p := testPeer(t, func(protocol.ProviderRequest) protocol.ProviderResponse { return textAnswer("first answer") })
	id := p.newSession(`[]`)
	commandTurn(p, id, "/fast on")
	for _, method := range []string{"session/load", "session/resume"} {
		if got := p.rebind(method, id); got["service_tier"] != "priority" {
			t.Fatalf("%s: lost explicit draft choice: %v", method, got)
		}
	}
	p.send(`{"jsonrpc":"2.0","id":2,"method":"session/list"}`)
	p.read(`"sessions":[]`)
	if got := commandTurn(p, id, "begin"); !strings.Contains(got, "first answer") {
		t.Fatal(got)
	}
	p.send(`{"jsonrpc":"2.0","id":2,"method":"session/list"}`)
	p.read(id)
}

func TestRebindAndLiveDebugFeatureTransitions(t *testing.T) {
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		if slices.ContainsFunc(req.Tools, func(tool protocol.ToolSpec) bool { return tool.Name == "debug_start" }) {
			return textAnswer("debugger exposed")
		}
		return textAnswer("debugger hidden")
	})
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	configure := func(mode string, trusted bool) {
		trust := "[]"
		if trusted {
			trust = fmt.Sprintf(`[%q]`, p.cwd)
		}
		setConfig(t, fmt.Sprintf(`{"model":"local/m","providers":{"local":{"models":{"m":{}}}},"features":{"dap":%q},"trustedWorkspaces":%s,"dap":{"discover":false,"adapters":[{"id":"test-local","command":%q}]}}`, mode, trust, exe))
	}
	configure("off", true)
	id := p.newSession(`[]`)
	check := func(text, want string) {
		t.Helper()
		if got := commandTurn(p, id, text); !strings.Contains(got, want) {
			t.Fatalf("%s: expected %s, got %s", text, want, got)
		}
	}
	check("open", "debugger hidden")
	configure("on-demand", true)
	check("/debug on", "test-local: available")
	for _, method := range []string{"session/load", "session/resume"} {
		p.rebind(method, id)
		check("/debug status", "Debug: on (on-demand)")
		check("run", "debugger exposed")
	}
	configure("off", true)
	check("run", "debugger hidden")
	configure("on-demand", true)
	check("run", "debugger hidden")
	check("/debug on", "Debug: on")
	configure("on-demand", false)
	p.rebind("session/load", id)
	configure("on-demand", true)
	check("run", "debugger hidden")
	configure("always", true)
	check("run", "debugger exposed")
}
