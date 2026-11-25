package anthropic_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/runtime"
)

// A legacy budget model with a 4096 output cap and only low and high advertised: an auto effort that the
// heuristic reads as high is lowered to low before the request, so the request carries max_tokens 4096 and a
// 1024 thinking budget. An explicit high is refused before any request, so the fake server is not reached.
func TestEngineAutoBudgetAdmission(t *testing.T) {
	const turn = "Fix the failing transaction test in internal/agent/send.go. Then:\n1. find the root cause in `retry.go`\n2. patch it\n3. run go test ./internal/agent\n\n```go\nfunc retry() {}\n```\n" +
		"panic: runtime error: index out of range\n\tat internal/agent/send.go:42\n"
	if got := agent.HeuristicEffort(turn, ""); got != config.EffortHigh {
		t.Fatalf("the heuristic reads the turn as %q, want high", got)
	}

	server := &fakeAnthropic{script: []string{
		sseResponse(
			`{"type":"message_start","message":{"usage":{"input_tokens":40}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"done"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`,
			`{"type":"message_stop"}`,
		),
	}}
	api := httptest.NewServer(server.handler(t))
	defer api.Close()

	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("FAKE_ANTHROPIC_KEY", "fake-key-value")
	if err := os.MkdirAll(filepath.Join(xdg, "lumencortex"), 0o755); err != nil {
		t.Fatal(err)
	}
	doc := fmt.Sprintf(`{
		"model": "fake/claude",
		"effort": {"default": "auto"},
		"providers": {"fake": {"package": "anthropic-messages",
			"settings": {"baseURL": %q, "apiKey": "{env:FAKE_ANTHROPIC_KEY}"},
			"models": {"claude": {"modelID": "claude-fake", "limit": {"context": 32000, "output": 4096},
				"reasoning": {"efforts": ["low", "high"]}}}}}
	}`, api.URL)
	if err := os.WriteFile(filepath.Join(xdg, "lumencortex", config.FileName), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	engine, err := runtime.Open(runtime.Options{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	handle, err := engine.NewSession(context.Background(), runtime.SessionOptions{Goal: turn})
	if err != nil {
		t.Fatal(err)
	}
	result, err := engine.RunAgent(context.Background(), handle.ID, runtime.AgentOptions{Interactive: true, MaxSteps: 2})
	if err != nil {
		t.Fatalf("auto run: %v", err)
	}
	if result.Status != "completed" {
		t.Fatalf("auto run status = %q", result.Status)
	}
	server.mu.Lock()
	bodies := append([]string(nil), server.bodies...)
	server.mu.Unlock()
	if len(bodies) != 1 {
		t.Fatalf("auto run sent %d requests, want 1", len(bodies))
	}
	var sent struct {
		MaxTokens int `json:"max_tokens"`
		Thinking  struct {
			Type         string `json:"type"`
			BudgetTokens int    `json:"budget_tokens"`
		} `json:"thinking"`
	}
	if err := json.Unmarshal([]byte(bodies[0]), &sent); err != nil {
		t.Fatal(err)
	}
	if sent.MaxTokens != 4096 || sent.Thinking.Type != "enabled" || sent.Thinking.BudgetTokens != 1024 {
		t.Fatalf("auto request max_tokens=%d thinking=%+v, want 4096 and an enabled budget of 1024", sent.MaxTokens, sent.Thinking)
	}

	explicit, err := engine.NewSession(context.Background(), runtime.SessionOptions{Goal: turn})
	if err != nil {
		t.Fatal(err)
	}
	result, err = engine.RunAgent(context.Background(), explicit.ID, runtime.AgentOptions{Interactive: true, MaxSteps: 2, Effort: config.EffortHigh})
	if err == nil && result.Status == "completed" {
		t.Fatal("an explicit high effort that the 4096 cap cannot hold was run")
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if n := len(server.bodies); n != 1 {
		t.Fatalf("the refused explicit run reached the server: %d requests", n)
	}
}
