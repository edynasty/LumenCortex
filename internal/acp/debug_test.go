package acp

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestAutoDebugCommandControlsGatewayAcrossTurns(t *testing.T) {
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		last := req.Messages[len(req.Messages)-1]
		if last.Role == "tool" {
			if strings.Contains(last.Content, `"name":"debug_start"`) && strings.Contains(last.Content, "test-local") {
				return textAnswer("debugger activated")
			}
			return textAnswer("debugger denied")
		}
		available := false
		for _, spec := range req.Tools {
			if strings.HasPrefix(spec.Name, "debug_") {
				t.Errorf("auto debugger exposed %s", spec.Name)
			}
			if spec.Name == "use_extension" && strings.Contains(spec.Description, "debugger") {
				available = true
			}
		}
		if !available {
			return textAnswer("debugger hidden")
		}
		if last.Content == "activate" {
			return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{
				ID: "describe-debugger", Name: "use_extension", Arguments: json.RawMessage(`{"action":"describe","extension":"debugger"}`),
			}}}}
		}
		return textAnswer("debugger available")
	})
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	setConfig(t, fmt.Sprintf(`{"model":"local/m","providers":{"local":{"models":{"m":{}}}},"features":{"dap":"auto"},"trustedWorkspaces":[%q],"dap":{"discover":false,"adapters":[{"id":"test-local","command":%q,"launch":{"mode":"exec"}}]}}`, p.cwd, exe))
	id := p.newSession(`[]`)
	for _, tc := range [][2]string{
		{"/debug status", "Debug: ready (auto)"}, {"activate", "debugger activated"},
		{"/debug status", "Debug: on (auto)"}, {"/debug off", "Debug: off (auto)"},
		{"activate", "debugger hidden"}, {"/debug on", "Debug: on (auto)"}, {"check", "debugger available"},
	} {
		if got := commandTurn(p, id, tc[0]); !strings.Contains(got, tc[1]) {
			t.Fatalf("%s: want %q, got %s", tc[0], tc[1], got)
		}
		if tc[1] == "debugger activated" {
			for _, method := range []string{"session/load", "session/resume"} {
				p.rebind(method, id)
				if got := commandTurn(p, id, "/debug status"); !strings.Contains(got, "Debug: on (auto)") {
					t.Fatalf("%s retired the active describe grant: %s", method, got)
				}
			}
		}
	}
	draft := p.newSession(`[]`)
	if got := commandTurn(p, draft, "/debug off"); !strings.Contains(got, "Debug: off") {
		t.Fatal(got)
	}
	if got := commandTurn(p, draft, "activate"); !strings.Contains(got, "debugger hidden") {
		t.Fatalf("draft off did not block auto authorization: %s", got)
	}
	if got := commandTurn(p, id, "/debug off"); !strings.Contains(got, "Debug: off (auto)") {
		t.Fatal(got)
	}
	for _, method := range []string{"session/load", "session/resume"} {
		p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"method":%q,"params":{"sessionId":%q,"cwd":%q,"mcpServers":[]}}`, method, id, p.cwd))
		for {
			f := p.read(`"jsonrpc":"2.0"`)
			if f.Method == "session/update" {
				continue
			}
			if string(f.ID) != "3" || len(f.Error) != 0 {
				t.Fatalf("%s failed: %s", method, f.Error)
			}
			break
		}
		p.read("available_commands_update")
		if got := commandTurn(p, id, "/debug status"); !strings.Contains(got, "Debug: off (auto)") {
			t.Fatalf("%s lost the explicit veto: %s", method, got)
		}
		if got := commandTurn(p, id, "activate"); !strings.Contains(got, "debugger hidden") {
			t.Fatalf("%s exposed a vetoed debugger: %s", method, got)
		}
	}
	if got := commandTurn(p, id, "/debug on"); !strings.Contains(got, "Debug: on (auto)") {
		t.Fatalf("cannot lift the binding veto: %s", got)
	}
}

func TestAutoDebugRequiresDescribeAfterAlways(t *testing.T) {
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		for _, spec := range req.Tools {
			if spec.Name == "debug_start" {
				return textAnswer("direct debugger")
			}
		}
		return textAnswer("no direct tools")
	})
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	configure := func(mode string, attach bool) {
		setConfig(t, fmt.Sprintf(`{"model":"local/m","providers":{"local":{"models":{"m":{}}}},"features":{"dap":%q},"trustedWorkspaces":[%q],"dap":{"discover":false,"allowAttach":%t,"adapters":[{"id":"test-local","command":%q,"launch":{"mode":"exec"}}]}}`, mode, p.cwd, attach, exe))
	}
	configure("always", true)
	id := p.newSession(`[]`)
	if got := commandTurn(p, id, "begin"); !strings.Contains(got, "direct debugger") {
		t.Fatal(got)
	}
	configure("auto", false)
	if got := commandTurn(p, id, "/debug status"); !strings.Contains(got, "Debug: ready (auto)") {
		t.Fatalf("old always grant still active: %s", got)
	}
}
