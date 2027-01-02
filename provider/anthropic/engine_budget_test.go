package anthropic_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
	if err == nil || !strings.Contains(err.Error(), "needs 9216 output tokens but this request reserves 4096") {
		t.Fatalf("refusal cause = %v, want the effort budget refusal", err)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if n := len(server.bodies); n != 1 {
		t.Fatalf("the refused explicit run reached the server: %d requests", n)
	}
}

// CARBON-F01: An adaptive model whose configured limit.output is below the caller's explicit MaxTokens must
// be refused before request admission and spend recording; otherwise the unsent local badRequestError is
// recorded as a billed model request with estimated tokens/cost and an unknown request envelope.
func TestEngineAdaptiveConfiguredOutputLimitRefusesWithoutMetering(t *testing.T) {
	server := &fakeAnthropic{}
	api := httptest.NewServer(server.handler(t))
	defer api.Close()

	xdg := t.TempDir()
	stateHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("FAKE_ANTHROPIC_KEY", "fake-key-value")
	if err := os.MkdirAll(filepath.Join(xdg, "lumencortex"), 0o755); err != nil {
		t.Fatal(err)
	}
	doc := fmt.Sprintf(`{
		"model": "fake/adaptive",
		"providers": {"fake": {"package": "anthropic-messages",
			"settings": {"baseURL": %q, "apiKey": "{env:FAKE_ANTHROPIC_KEY}"},
			"models": {
				"adaptive": {"modelID": "claude-adaptive", "limit": {"context": 32000, "output": 4096},
					"cost": {"input": 3, "output": 15},
					"reasoning": {"format": "adaptive", "efforts": ["low", "medium", "high", "max"]}},
				"adaptive_unset": {"modelID": "claude-adaptive", "limit": {"context": 32000},
					"cost": {"input": 3, "output": 15},
					"reasoning": {"format": "adaptive", "efforts": ["low", "medium", "high", "max"]}}
			}}}
	}`, api.URL)
	if err := os.WriteFile(filepath.Join(xdg, "lumencortex", config.FileName), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	engine, err := runtime.Open(runtime.Options{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	handle, err := engine.NewSession(context.Background(), runtime.SessionOptions{Goal: "check adaptive cap"})
	if err != nil {
		t.Fatal(err)
	}
	result, runErr := engine.RunAgent(context.Background(), handle.ID, runtime.AgentOptions{
		Interactive: true, MaxSteps: 2, MaxTokens: 8192, Effort: config.EffortHigh,
	})
	if runErr == nil && result.Status == "completed" {
		t.Fatalf("adaptive run exceeding configured limit.output succeeded: %+v", result)
	}
	if runErr == nil || !strings.Contains(runErr.Error(), "is above the configured output limit 4096") {
		t.Fatalf("refusal cause = %v, want the configured output limit refusal", runErr)
	}
	if result.Usage.Requests != 0 {
		t.Fatalf("local pre-HTTP refusal recorded Usage.Requests = %d, want 0", result.Usage.Requests)
	}
	if result.Spend.ModelRequests != 0 || result.Spend.KnownTokens != 0 || result.Spend.EstimatedTokens != 0 ||
		result.Spend.KnownCostUSD != 0 || result.Spend.EstimatedCostUSD != 0 || result.Spend.UnknownCostRequests != 0 {
		t.Fatalf("local pre-HTTP refusal polluted Spend: %+v", result.Spend)
	}
	server.mu.Lock()
	hits := len(server.bodies)
	server.mu.Unlock()
	if hits != 0 {
		t.Fatalf("refused adaptive run reached HTTP transport %d times", hits)
	}
	var envelopes int
	_ = filepath.WalkDir(stateHome, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() || filepath.Ext(path) != ".db" {
			return nil
		}
		db, err := sql.Open("sqlite3", "file:"+path+"?mode=ro")
		if err != nil {
			return nil
		}
		defer db.Close()
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM request_envelopes WHERE session_id = ?`, handle.ID).Scan(&n); err == nil {
			envelopes += n
		}
		return nil
	})
	if envelopes != 0 {
		t.Fatalf("local pre-HTTP refusal persisted %d request_envelopes, want 0", envelopes)
	}

	// Control: a model with no configured limit.output keeps DefaultOutput as default only, not a cap.
	server.mu.Lock()
	server.script = []string{
		sseResponse(
			`{"type":"message_start","message":{"usage":{"input_tokens":10}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`,
			`{"type":"message_stop"}`,
		),
	}
	server.mu.Unlock()
	unsetHandle, err := engine.NewSession(context.Background(), runtime.SessionOptions{Goal: "adaptive unset cap"})
	if err != nil {
		t.Fatal(err)
	}
	unsetResult, unsetErr := engine.RunAgent(context.Background(), unsetHandle.ID, runtime.AgentOptions{
		ModelRef: "fake/adaptive_unset", Interactive: true, MaxSteps: 2, MaxTokens: 8192, Effort: config.EffortHigh,
	})
	if unsetErr != nil || unsetResult.Status != "completed" {
		t.Fatalf("adaptive unconfigured limit failed: result=%+v err=%v", unsetResult, unsetErr)
	}
}

// An explicit effort the legacy budget list does not represent is refused before any request, and a configured
// default above the list is fitted to the highest listed level that fits. A supported explicit level the configured
// output cannot hold keeps the original budget error.
func TestEngineLegacyEffortLockAndDefault(t *testing.T) {
	cases := []struct {
		name       string
		def        string
		gateway    bool
		output     int
		efforts    string
		effort     config.Effort
		wantBudget int    // 0: the run is refused before any request
		wantErr    string // the refusal's text when wantBudget is 0
	}{
		{name: "explicit max is not represented", output: 20000, efforts: `["low", "medium", "high"]`, effort: config.EffortMax, wantErr: "cannot faithfully represent"},
		{name: "explicit minimal is not represented", output: 20000, efforts: `["low", "medium", "high"]`, effort: config.EffortMinimal, wantErr: "cannot faithfully represent"},
		{name: "explicit medium is not represented", output: 20000, efforts: `["low", "high"]`, effort: config.EffortMedium, wantErr: "cannot faithfully represent"},
		{name: "configured default above the list", def: `"effort": {"default": "max"},`, output: 20000, efforts: `["low", "medium", "high"]`, wantBudget: 8192},
		{name: "supported explicit high the output cannot hold", output: 4096, efforts: `["low", "high"]`, effort: config.EffortHigh, wantErr: "needs 9216 output tokens but this request reserves 4096"},
		{name: "reduced gateway retains legacy high", gateway: true, efforts: `["none", "high"]`, effort: config.EffortHigh, wantBudget: 8192},
		{name: "explicit gateway limit wins", gateway: true, output: 8000, efforts: `["none", "high"]`, effort: config.EffortHigh, wantErr: "needs 9216 output tokens but this request reserves 8000"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			server := &fakeAnthropic{}
			if c.wantBudget > 0 {
				server.script = []string{sseResponse(
					`{"type":"message_start","message":{"usage":{"input_tokens":40}}}`,
					`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
					`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"done"}}`,
					`{"type":"content_block_stop","index":0}`,
					`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`,
					`{"type":"message_stop"}`,
				)}
			}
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
				"model": "fake/claude", %s
				"providers": {"fake": {"package": "anthropic-messages",
					"settings": {"baseURL": %q, "apiKey": "{env:FAKE_ANTHROPIC_KEY}"},
					"models": {"claude": {"modelID": "claude-fake", "limit": {"context": 32000, "output": %d},
						"reasoning": {"efforts": %s}}}}}
			}`, c.def, api.URL, c.output, c.efforts)
			if c.gateway {
				doc = strings.Replace(doc, `"claude-fake"`, `"claude-haiku-5"`, 1)
				doc = strings.Replace(doc, `"context": 32000`, `"context": 64000`, 1)
				if c.output == 0 {
					doc = strings.Replace(doc, `, "output": 0`, "", 1)
					c.output = 9216 // inferred, not set in the gateway catalog
				}
			}
			if err := os.WriteFile(filepath.Join(xdg, "lumencortex", config.FileName), []byte(doc), 0o644); err != nil {
				t.Fatal(err)
			}
			engine, err := runtime.Open(runtime.Options{Workspace: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			defer engine.Close()
			handle, err := engine.NewSession(context.Background(), runtime.SessionOptions{Goal: "say done"})
			if err != nil {
				t.Fatal(err)
			}
			result, runErr := engine.RunAgent(context.Background(), handle.ID, runtime.AgentOptions{Interactive: true, MaxSteps: 2, Effort: c.effort})
			server.mu.Lock()
			bodies := append([]string(nil), server.bodies...)
			server.mu.Unlock()

			if c.wantBudget == 0 {
				if runErr == nil && result.Status == "completed" {
					t.Fatal("a fitted effort the configured output cannot hold was run")
				}
				if runErr == nil || !strings.Contains(runErr.Error(), c.wantErr) {
					t.Fatalf("refusal cause = %v, want %q", runErr, c.wantErr)
				}
				if len(bodies) != 0 || result.Usage.Requests != 0 || result.Spend.ModelRequests != 0 {
					t.Fatalf("the refused run sent %d request(s) and accounted usage.requests=%d spend=%+v, want none",
						len(bodies), result.Usage.Requests, result.Spend)
				}
				return
			}
			if runErr != nil || result.Status != "completed" || len(bodies) != 1 {
				t.Fatalf("the run ended %q after %d request(s): %v", result.Status, len(bodies), runErr)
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
			if sent.MaxTokens != c.output || sent.Thinking.Type != "enabled" || sent.Thinking.BudgetTokens != c.wantBudget {
				t.Fatalf("request max_tokens=%d thinking=%+v, want %d and an enabled budget of %d", sent.MaxTokens, sent.Thinking, c.output, c.wantBudget)
			}
		})
	}
}

// effort.auto.max bounds the level auto resolves, and a model whose reasoning.efforts lists nothing at or
// below it has no auto level: the request carries no reasoning parameter (docs/reference/go-provider.md, rule
// effort.auto_unavailable). On a legacy budget model that is a request without thinking, sent with the
// output the model is configured for; it never ends the run before its first request.
func TestEngineLegacyAutoWithoutAListedLevelSendsNoReasoning(t *testing.T) {
	cases := []struct {
		name    string
		ceiling string
		efforts string
	}{
		{name: "a low ceiling under a list that starts at medium", ceiling: "low", efforts: `["medium", "high"]`},
		{name: "the default ceiling under a list that starts at xhigh", ceiling: "high", efforts: `["xhigh", "max"]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			server := &fakeAnthropic{script: []string{sseResponse(
				`{"type":"message_start","message":{"usage":{"input_tokens":40}}}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"done"}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`,
				`{"type":"message_stop"}`,
			)}}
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
				"effort": {"default": "auto", "auto": {"max": %q}},
				"providers": {"fake": {"package": "anthropic-messages",
					"settings": {"baseURL": %q, "apiKey": "{env:FAKE_ANTHROPIC_KEY}"},
					"models": {"claude": {"modelID": "claude-fake", "limit": {"context": 32000, "output": 4096},
						"reasoning": {"efforts": %s}}}}}
			}`, c.ceiling, api.URL, c.efforts)
			if err := os.WriteFile(filepath.Join(xdg, "lumencortex", config.FileName), []byte(doc), 0o644); err != nil {
				t.Fatal(err)
			}
			engine, err := runtime.Open(runtime.Options{Workspace: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			defer engine.Close()
			handle, err := engine.NewSession(context.Background(), runtime.SessionOptions{Goal: "say done"})
			if err != nil {
				t.Fatal(err)
			}
			result, runErr := engine.RunAgent(context.Background(), handle.ID, runtime.AgentOptions{Interactive: true, MaxSteps: 2})
			server.mu.Lock()
			bodies := append([]string(nil), server.bodies...)
			server.mu.Unlock()
			if runErr != nil || result.Status != "completed" || len(bodies) != 1 {
				t.Fatalf("the run ended %q after %d request(s): %v", result.Status, len(bodies), runErr)
			}
			var sent map[string]json.RawMessage
			if err := json.Unmarshal([]byte(bodies[0]), &sent); err != nil {
				t.Fatal(err)
			}
			if thinking, ok := sent["thinking"]; ok {
				t.Fatalf("the request carries thinking %s, want no reasoning parameter", thinking)
			}
			if got := string(sent["max_tokens"]); got != "4096" {
				t.Fatalf("request max_tokens = %s, want the configured 4096", got)
			}
		})
	}
}
