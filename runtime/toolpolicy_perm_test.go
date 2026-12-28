package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

// toolWireProvider records each provider request before answering from a script, so a test can assert
// exactly what Core put on the wire (the tool catalog and the output cap).
type toolWireProvider struct {
	mu        sync.Mutex
	requests  []protocol.ProviderRequest
	responses []protocol.ProviderResponse
}

func (p *toolWireProvider) Model() string { return "scripted" }

func (p *toolWireProvider) Complete(_ context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.requests = append(p.requests, req)
	if len(p.responses) == 0 {
		return protocol.ProviderResponse{Message: protocol.Message{Content: "done"}, FinishReason: "stop"}, nil
	}
	resp := p.responses[0]
	p.responses = p.responses[1:]
	return resp, nil
}

func (p *toolWireProvider) first() protocol.ProviderRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.requests) == 0 {
		return protocol.ProviderRequest{}
	}
	return p.requests[0]
}

// last returns the newest request, so a test sees the catalog after the first step.
func (p *toolWireProvider) last() protocol.ProviderRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.requests) == 0 {
		return protocol.ProviderRequest{}
	}
	return p.requests[len(p.requests)-1]
}

func offeredToolNames(req protocol.ProviderRequest) []string {
	names := make([]string, 0, len(req.Tools))
	for _, spec := range req.Tools {
		names = append(names, spec.Name)
	}
	return names
}

func toolPolicyOffers(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}

// toolResultContent returns the content of the tool result the run recorded for callID.
func toolResultContent(t *testing.T, engine *Engine, sessionID, callID string) string {
	t.Helper()
	rows, err := engine.store.RecentMessages(context.Background(), sessionID, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Role != "tool" {
			continue
		}
		var msg protocol.Message
		if err := json.Unmarshal(row.JSON, &msg); err != nil {
			continue
		}
		if msg.ToolCallID == callID {
			return msg.Content
		}
	}
	return ""
}

// PERM-01: a tool the workspace policy disables is absent from the real provider wire and a direct
// attempt at it does not run. The assertion is the wire request and the file system, not the
// AgentOptions value.
func TestToolPolicyDisablesWriteToolOnTheWire(t *testing.T) {
	t.Run("workspace", func(t *testing.T) {
		checkWriteToolDenied(t, false)
	})
	t.Run("global", func(t *testing.T) {
		checkWriteToolDenied(t, true)
	})
}

func checkWriteToolDenied(t *testing.T, global bool) {
	t.Helper()
	workspace := t.TempDir()
	engine := openPolicyEngine(t, workspace)
	ctx := context.Background()
	if global {
		useGlobalConfig(t, strings.Replace(boundCatalog("test/b0"), "{", `{"disabledTools":["write_file"],`, 1))
	} else if _, err := engine.UpdateToolPolicy(ctx, 0, []string{"write_file"}); err != nil {
		t.Fatal(err)
	}
	handle, err := engine.NewSession(ctx, SessionOptions{Goal: "edit the workspace"})
	if err != nil {
		t.Fatal(err)
	}
	provider := &toolWireProvider{responses: []protocol.ProviderResponse{
		{
			Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "w1", Name: "write_file",
				Arguments: json.RawMessage(`{"path":"written.txt","content":"should not be written"}`)}}},
			FinishReason: "tool_calls",
		},
		{Message: protocol.Message{Content: "finished"}, FinishReason: "stop"},
	}}
	result, err := engine.runAgentWith(ctx, handle.ID, provider, AgentOptions{Policy: "workspace", MaxSteps: 3})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "completed" {
		t.Fatalf("run = %#v", result)
	}
	if tools := offeredToolNames(provider.first()); toolPolicyOffers(tools, "write_file") {
		t.Fatalf("the disabled tool is still offered on the wire: %v", tools)
	}
	if content := toolResultContent(t, engine, handle.ID, "w1"); !strings.Contains(content, "not allowed") {
		t.Fatalf("the direct attempt was not refused: %q", content)
	}
	if _, err := os.Stat(filepath.Join(workspace, "written.txt")); !os.IsNotExist(err) {
		t.Fatalf("a disabled tool wrote the workspace: %v", err)
	}
	// The read-only tool stays offered: the policy removes one tool, not the catalog.
	if tools := offeredToolNames(provider.first()); !toolPolicyOffers(tools, "read_file") {
		t.Fatalf("the policy narrowed more than the named tool: %v", tools)
	}
}

// PERM-02: a read-only run offeres no writing tool at all, and a direct attempt writes nothing, with
// no tool policy involved: the host ceiling behaves like the policy deny.
func TestReadOnlyRunOffersNoWriteTool(t *testing.T) {
	workspace := t.TempDir()
	engine := openPolicyEngine(t, workspace)
	ctx := context.Background()
	handle, err := engine.NewSession(ctx, SessionOptions{Goal: "inspect only"})
	if err != nil {
		t.Fatal(err)
	}
	provider := &toolWireProvider{responses: []protocol.ProviderResponse{
		{
			Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "w2", Name: "write_file",
				Arguments: json.RawMessage(`{"path":"read-only.txt","content":"nope"}`)}}},
			FinishReason: "tool_calls",
		},
		{Message: protocol.Message{Content: "finished"}, FinishReason: "stop"},
	}}
	if _, err := engine.runAgentWith(ctx, handle.ID, provider, AgentOptions{Policy: "read-only", MaxSteps: 3}); err != nil {
		t.Fatal(err)
	}
	tools := offeredToolNames(provider.first())
	for _, name := range []string{"write_file", "replace_in_file", "bash"} {
		if toolPolicyOffers(tools, name) {
			t.Fatalf("a read-only run offered %s: %v", name, tools)
		}
	}
	if content := toolResultContent(t, engine, handle.ID, "w2"); !strings.Contains(content, "not allowed") {
		t.Fatalf("a read-only run ran a write attempt: %q", content)
	}
	if _, err := os.Stat(filepath.Join(workspace, "read-only.txt")); !os.IsNotExist(err) {
		t.Fatalf("a read-only run wrote the workspace: %v", err)
	}
}
