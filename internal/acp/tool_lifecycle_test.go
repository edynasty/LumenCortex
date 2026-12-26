package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestToolProjectionKindsAndSourceLines(t *testing.T) {
	cwd := t.TempDir()
	for _, tc := range []struct{ name, kind string }{
		{"lsp_definition", "search"}, {"lsp_hover", "read"}, {"lsp_rename", "edit"},
		{"debug_start", "execute"}, {"debug_continue", "execute"}, {"debug_variables", "read"},
		{"spawn_subagent", "execute"}, {"wait_subagent", "read"}, {mcp.AgentToolName("local", "inspect"), "execute"},
	} {
		call := toolCall(cwd, "call", tc.name, map[string]any{"path": "a.go", "line": float64(17)})
		if call["kind"] != tc.kind || call["title"] != tc.name {
			t.Errorf("unexpected tool projection: %v", call)
		}
		if strings.HasPrefix(tc.name, "lsp_") {
			loc := call["locations"].([]map[string]any)[0]
			if loc["path"] != filepath.Join(cwd, "a.go") || loc["line"] != uint32(17) {
				t.Errorf("bad source location: %v", loc)
			}
		}
	}
}

func TestApprovalDoesNotDisclosePrivateArguments(t *testing.T) {
	for _, command := range []string{"echo Bearer PRIVATE-credential", "curl -H 'X-API-Key: PRIVATE' https://example.test", "export AWS_SECRET_ACCESS_KEY=PRIVATE"} {
		t.Run("masked", func(t *testing.T) {
			p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
				last := req.Messages[len(req.Messages)-1]
				if last.Role == "tool" {
					if !strings.Contains(last.Content, `"error"`) {
						t.Error("masked command was authorized")
					}
					return textAnswer("declined")
				}
				args, _ := json.Marshal(map[string]string{"command": command})
				return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "sensitive", Name: "bash", Arguments: args}}}}
			})
			t.Setenv("LCX_ACP_DEFAULT_MODE", config.PolicyWorkspace)
			id := p.newSession(`[]`)
			if u := commandTurn(p, id, "check"); strings.Contains(u, "PRIVATE") || !strings.Contains(u, "declined") || !strings.Contains(u, `"status":"failed"`) {
				t.Fatal("private or unpaired command approval")
			}
		})
	}
}

type childCancelProvider struct {
	started chan struct{}
	stopped chan struct{}
}

func (*childCancelProvider) Model() string { return "m" }
func (p *childCancelProvider) Complete(ctx context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	if slices.ContainsFunc(req.Tools, func(t protocol.ToolSpec) bool { return t.Name == "spawn_subagent" }) {
		if !slices.ContainsFunc(req.Messages, func(m protocol.Message) bool { return m.Role == "tool" }) {
			return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "worker", Name: "spawn_subagent", Arguments: json.RawMessage(`{"goal":"Inspect one file"}`)}}}}, nil
		}
	} else {
		close(p.started)
		defer close(p.stopped)
	}
	<-ctx.Done()
	return protocol.ProviderResponse{}, ctx.Err()
}

func TestSessionCloseJoinsActiveSubagentBeforeUnbinding(t *testing.T) {
	provider := &childCancelProvider{started: make(chan struct{}), stopped: make(chan struct{})}
	p := factoryPeer(t, func(config.ResolvedModel) (protocol.Provider, error) { return provider, nil })
	id := p.newSession(`[]`)
	p.ask(id, `{"type":"text","text":"inspect with a child"}`)
	for {
		f := p.read(`"session/update"`)
		var u struct {
			Update struct{ SessionUpdate, Status, ToolCallID, Kind string }
		}
		if json.Unmarshal(f.Params, &u) != nil {
			t.Fatal("invalid update")
		}
		if u.Update.ToolCallID != "worker" {
			continue
		}
		if u.Update.SessionUpdate == "tool_call" && u.Update.Kind != "execute" {
			t.Fatal("wrong spawn kind")
		}
		if u.Update.SessionUpdate == "tool_call_update" {
			if u.Update.Status == "failed" {
				t.Fatal("child spawn failed")
			}
			if u.Update.Status == "completed" {
				break
			}
		}
	}
	select {
	case <-provider.started:
	case <-time.After(5 * time.Second):
		t.Fatal("child never started")
	}
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"session/close","params":{"sessionId":%q}}`, id))
	p.finish("cancelled")
	p.read(`"id":2`)
	select {
	case <-provider.stopped:
	default:
		t.Fatal("close returned with an active child")
	}
	p.ask(id, `{"type":"text","text":"not bound"}`)
	p.read(`"code":-32002`)
}
