package agent

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

// A call refused before dispatch (truncated arguments) is answered with a durable not-started origin, and its tool never runs.
// A tool that executes and reports a denial keeps no such origin: only the pre-dispatch refusal proves the call never ran.
func TestSR03InspectorNotStartedOriginIsDurableAtPreDispatchRefusal(t *testing.T) {
	store := newState("ns1")
	tools := &scriptTools{fn: func(_ context.Context, _ string, _ map[string]any) (protocol.ToolResult, error) {
		return protocol.ToolResult{OK: true, Content: `{"ran":true}`}, nil
	}}
	provider := &funcProvider{fn: func(_ context.Context, n int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 {
			return protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{
				{ID: "cut", Name: "bash", Arguments: json.RawMessage(`{"command":`)},
			}}}, nil
		}
		return protocol.ProviderResponse{Message: protocol.Message{Content: "done"}}, nil
	}}
	result, err := (&Loop{Models: testModels(provider), Store: store, Tools: tools}).Run(context.Background(), "ns1", Options{Session: testRef, MaxSteps: 3})
	if err != nil {
		t.Fatal(err)
	}
	assertExit(t, store, result, StatusCompleted, "")
	if tools.executed != 0 {
		t.Fatalf("a refused call ran %d times", tools.executed)
	}
	answer := store.messages[2]
	if answer.Role != "tool" || answer.ToolCallID != "cut" || answer.Origin != protocol.OriginToolNotStarted {
		t.Fatalf("the refused call's row = %+v, want a tool row with origin %s", answer, protocol.OriginToolNotStarted)
	}
}

// A call outside the offered tools is refused by policy before dispatch: not started. A tool that executes and reports itself
// denied is a result a tool produced: it keeps no not-started origin, and it did run.
func TestSR03InspectorNotStartedSplitsPolicyFromPostDispatchDenial(t *testing.T) {
	t.Run("policy denial before dispatch", func(t *testing.T) {
		store := newState("pd1")
		tools := &scriptTools{fn: func(_ context.Context, _ string, _ map[string]any) (protocol.ToolResult, error) {
			return protocol.ToolResult{OK: true, Content: `{"ran":true}`}, nil
		}}
		provider := &funcProvider{fn: func(_ context.Context, n int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			if n == 1 {
				return protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{
					{ID: "pol", Name: "not_offered", Arguments: json.RawMessage(`{}`)},
				}}}, nil
			}
			return protocol.ProviderResponse{Message: protocol.Message{Content: "done"}}, nil
		}}
		if _, err := (&Loop{Models: testModels(provider), Store: store, Tools: tools}).Run(context.Background(), "pd1", Options{Session: testRef, MaxSteps: 3}); err != nil {
			t.Fatal(err)
		}
		if tools.executed != 0 {
			t.Fatalf("a policy-refused call ran %d times", tools.executed)
		}
		if row := store.messages[2]; row.ToolCallID != "pol" || row.Origin != protocol.OriginToolNotStarted {
			t.Fatalf("policy refusal row = %+v, want origin %s", row, protocol.OriginToolNotStarted)
		}
	})
	t.Run("post-dispatch denial keeps no origin", func(t *testing.T) {
		store := newState("pd2")
		tools := &scriptTools{fn: func(_ context.Context, _ string, _ map[string]any) (protocol.ToolResult, error) {
			return protocol.ToolResult{OK: false, Denied: true, Permission: "shell", Content: `{"error":"tool refused itself"}`}, nil
		}}
		provider := &funcProvider{fn: func(_ context.Context, n int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			if n == 1 {
				return protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{
					{ID: "post", Name: "bash", Arguments: json.RawMessage(`{}`)},
				}}}, nil
			}
			return protocol.ProviderResponse{Message: protocol.Message{Content: "done"}}, nil
		}}
		if _, err := (&Loop{Models: testModels(provider), Store: store, Tools: tools}).Run(context.Background(), "pd2", Options{Session: testRef, MaxSteps: 3}); err != nil {
			t.Fatal(err)
		}
		if tools.executed != 1 {
			t.Fatalf("the tool ran %d times, want 1", tools.executed)
		}
		if row := store.messages[2]; row.ToolCallID != "post" || row.Origin != "" {
			t.Fatalf("post-dispatch denial row = %+v, want no origin", row)
		}
	})
}
