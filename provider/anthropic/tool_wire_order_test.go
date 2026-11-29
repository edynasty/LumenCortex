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
	"github.com/edynasty/LumenCortex/runtime"
)

// textTurn is a complete Messages answer with one text block and no tool call.
func textTurn(text string) string {
	return sseResponse(
		`{"type":"message_start","message":{"usage":{"input_tokens":10}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":%q}}`, text),
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`,
		`{"type":"message_stop"}`,
	)
}

// The tools a request offers are the step's list, whatever order the host gave its allowlist in: the
// same names, the same bytes, and the denied tool absent.
func TestToolWireOrderIsIndependentOfAllowlistOrder(t *testing.T) {
	server := &fakeAnthropic{script: []string{textTurn("first"), textTurn("second")}}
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
		"providers": {"fake": {"package": "anthropic-messages",
			"settings": {"baseURL": %q, "apiKey": "{env:FAKE_ANTHROPIC_KEY}"},
			"models": {"claude": {"modelID": "claude-fake", "limit": {"context": 32000, "output": 9216}}}}}
	}`, api.URL)
	if err := os.WriteFile(filepath.Join(xdg, "lumencortex", config.FileName), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	engine, err := runtime.Open(runtime.Options{Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	ctx := context.Background()
	for _, allow := range [][]string{
		{"read_file", "search_text", "find_files"},
		{"find_files", "search_text", "read_file"},
	} {
		handle, err := engine.NewSession(ctx, runtime.SessionOptions{Goal: "list the tools"})
		if err != nil {
			t.Fatal(err)
		}
		result, err := engine.RunAgent(ctx, handle.ID, runtime.AgentOptions{
			ToolAllowlist: allow, ToolDenylist: []string{"find_files"}, MaxSteps: 2,
		})
		if err != nil || result.Status != "completed" {
			t.Fatalf("run with allowlist %v: result=%+v err=%v", allow, result, err)
		}
	}

	server.mu.Lock()
	bodies := append([]string(nil), server.bodies...)
	server.mu.Unlock()
	if len(bodies) != 2 {
		t.Fatalf("requests=%d, want 2", len(bodies))
	}
	var tools [2][]byte
	for i, body := range bodies {
		var parts map[string]json.RawMessage
		if err := json.Unmarshal([]byte(body), &parts); err != nil {
			t.Fatal(err)
		}
		tools[i] = parts["tools"]
		var offered []struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(tools[i], &offered); err != nil {
			t.Fatalf("request %d tools: %v", i+1, err)
		}
		var names []string
		for _, tool := range offered {
			names = append(names, tool.Name)
		}
		if fmt.Sprint(names) != "[read_file search_text]" {
			t.Fatalf("request %d offers %v, want [read_file search_text] (the denied find_files absent)", i+1, names)
		}
	}
	if string(tools[0]) != string(tools[1]) {
		t.Fatalf("the tools array differs between allowlist orders:\n%s\n---\n%s", tools[0], tools[1])
	}
}
