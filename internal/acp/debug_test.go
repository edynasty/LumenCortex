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
	}
	draft := p.newSession(`[]`)
	if got := commandTurn(p, draft, "/debug off"); !strings.Contains(got, "Debug: off") {
		t.Fatal(got)
	}
	if got := commandTurn(p, draft, "activate"); !strings.Contains(got, "debugger hidden") {
		t.Fatalf("draft off did not block auto authorization: %s", got)
	}
}
