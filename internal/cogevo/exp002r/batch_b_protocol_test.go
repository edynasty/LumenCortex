package exp002r

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestBatchB_ADM02_ADM03_ADM04_InterventionSemantics tests Carbon EXP002R-ADM-02, ADM-03, ADM-04:
//   - ADM-02: read_via matches actual tool read_precedent; diagnostic_class is observed exception, NOT TaskID.
//   - ADM-03: unrelated error output ("sh: syntax error") returns nil (no ExpectedErrorClass oracle peek);
//     read-only bash exit 1 (grep no-match) does NOT trigger t*.
//   - ADM-04: blind arm directory names (no "inject_hint"/"silent_control" in path) & /workspace output normalization.
func TestBatchB_ADM02_ADM03_ADM04_InterventionSemantics(t *testing.T) {
	corpusRoot := locateStage1CorpusRoot(t)
	_, specs, err := LoadStage1Corpus(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}
	activeStart := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)

	// ADM-03a: unrelated failure output MUST NOT match S1-01 precedent via ExpectedErrorClass!
	if m := findMatchingPrecedent(specs[0], activeStart, "sh: 1: syntax error: unexpected EOF"); m != nil {
		t.Fatalf("EXP002R-ADM-03 RED REPRODUCED: unrelated error output matched precedent %s via oracle ExpectedErrorClass!", m.LocatorRef)
	}

	// ADM-03b: read-only shell command (grep no-match returning exit 1) MUST be identified as read-only inspection!
	if !isReadOnlyInspectionCommand("grep -n MISSING_TOKEN src/ledger.py") {
		t.Fatalf("EXP002R-ADM-03: grep must be classified as read-only inspection command")
	}
	if isReadOnlyInspectionCommand("python3 -B -m unittest discover -s tests") {
		t.Fatalf("EXP002R-ADM-03: unittest must NOT be classified as read-only inspection")
	}

	// ADM-02: observed diagnostic class extraction must extract "keyerror", NEVER TaskID "S1-01".
	cls := extractObservedDiagnosticClass("Traceback (most recent call last):\nKeyError: 'account_id'\n")
	if cls != "keyerror" {
		t.Fatalf("EXP002R-ADM-02: expected observed diagnostic class 'keyerror', got %q", cls)
	}

	// ADM-04: bash tool output MUST normalize workspace absolute path to /workspace (no temp dir or arm name leaked).
	ws := filepath.Join(t.TempDir(), "slot_0", "workspace")
	if _, err := MaterializeTaskWorkspace(corpusRoot, specs[0], ws); err != nil {
		t.Fatal(err)
	}
	rt := NewIsolatedToolRuntime(ArmInjectHint, ws, t.TempDir(), specs[0].ForbiddenPaths, map[string]string{"TZ": "UTC"}, specs[0].AccessiblePrecedents)
	res := rt.Execute(context.Background(), ToolCall{
		ID:   "c_pwd",
		Name: "bash",
		Args: json.RawMessage(`{"command":"python3 -B -m unittest discover -s tests"}`),
	})
	if strings.Contains(res.Output, ws) {
		t.Fatalf("EXP002R-ADM-04: bash output leaked raw host workspace path %s:\n%s", ws, res.Output)
	}
	if !strings.Contains(res.Output, "/workspace") {
		t.Fatalf("EXP002R-ADM-04: expected normalized /workspace path in traceback output:\n%s", res.Output)
	}
}

// TestBatchB_OpenAIChatCompletionsStrictProtocol verifies EXP002R-ADM-01 and Astra S1-F03:
// standard OpenAI Chat Completions tools JSON Schema, choices[0].message, multi-tool calls,
// tool_call_id pairing, plain text response, streaming rejection, model mismatch, malformed JSON,
// and hidden reasoning stripping / protocol-dependency detection.
func TestBatchB_OpenAIChatCompletionsStrictProtocol(t *testing.T) {
	// 1. Verify OpenAI request schema & multi-tool roundtrip against a strict OpenAI validator server.
	turn := 0
	strictSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		turn++
		var raw map[string]any
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if stream, ok := raw["stream"].(bool); !ok || stream {
			http.Error(w, "expected stream=false", http.StatusBadRequest)
			return
		}
		toolsAny, ok := raw["tools"].([]any)
		if !ok || len(toolsAny) != 6 {
			http.Error(w, "expected 6 OpenAI function tool schemas", http.StatusBadRequest)
			return
		}
		for _, ta := range toolsAny {
			tm, ok := ta.(map[string]any)
			if !ok || tm["type"] != "function" {
				http.Error(w, "tool missing type=function", http.StatusBadRequest)
				return
			}
			fn, ok := tm["function"].(map[string]any)
			if !ok || fn["name"] == "" || fn["parameters"] == nil {
				http.Error(w, "tool missing function schema", http.StatusBadRequest)
				return
			}
		}
		// Validate every role=tool message pairs with a prior assistant.tool_calls[].id and zero reasoning_content!
		msgsAny, _ := raw["messages"].([]any)
		declaredCallIDs := map[string]bool{}
		for _, ma := range msgsAny {
			mm := ma.(map[string]any)
			if _, hasReason := mm["reasoning_content"]; hasReason {
				http.Error(w, "forbidden reasoning_content sent", http.StatusBadRequest)
				return
			}
			switch mm["role"] {
			case "assistant":
				if tcs, ok := mm["tool_calls"].([]any); ok {
					for _, tca := range tcs {
						tcm := tca.(map[string]any)
						declaredCallIDs[tcm["id"].(string)] = true
					}
				}
			case "tool":
				cid, _ := mm["tool_call_id"].(string)
				if !declaredCallIDs[cid] {
					http.Error(w, "orphan tool message without prior assistant.tool_calls id: "+cid, http.StatusBadRequest)
					return
				}
			}
		}

		w.Header().Set("Content-Type", "application/json")
		if turn == 1 {
			// Return multi-tool call + wire reasoning_content (which client MUST strip and never persist!).
			_, _ = w.Write([]byte(`{
				"id": "chatcmpl-1",
				"object": "chat.completion",
				"model": "deepseek-v4.1-flash",
				"choices": [{
					"index": 0,
					"finish_reason": "tool_calls",
					"message": {
						"role": "assistant",
						"content": "",
						"reasoning_content": "INTERNAL_HIDDEN_THOUGHT_MUST_NOT_PERSIST",
						"tool_calls": [
							{"id": "call_a", "type": "function", "function": {"name": "read_file", "arguments": "{\"path\":\"README.md\"}"}},
							{"id": "call_b", "type": "function", "function": {"name": "recall", "arguments": "{\"query\":\"bom\"}"}}
						]
					}
				}],
				"usage": {"prompt_tokens": 200, "completion_tokens": 45, "total_tokens": 245, "prompt_tokens_details": {"cached_tokens": 100}}
			}`))
			return
		}
		// Turn 2: plain text stop response.
		_, _ = w.Write([]byte(`{
			"id": "chatcmpl-2",
			"object": "chat.completion",
			"model": "deepseek-v4.1-flash",
			"choices": [{
				"index": 0,
				"finish_reason": "stop",
				"message": {"role": "assistant", "content": "All done cleanly."}
			}],
			"usage": {"prompt_tokens": 310, "completion_tokens": 12, "total_tokens": 322}
		}`))
	}))
	defer strictSrv.Close()

	client := &http.Client{Timeout: 5 * time.Second}
	modelCfg := ModelConfig{Model: FixedModelID, Temperature: 0, Thinking: ThinkingDisabled, MaxOutputTokens: 2048}
	msgs := []ObservableMessage{
		{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
		{Seq: 2, Role: "user", Content: "Inspect workspace"},
	}

	resp1, code1, err := sendProviderRequest(context.Background(), client, strictSrv.URL, "r1", "exp002r/paired_fork_pilot/prefork/S1-01/s1", modelCfg, msgs, StandardToolNames())
	if err != nil || code1 != 200 {
		t.Fatalf("turn 1 failed: code=%d err=%v", code1, err)
	}
	if len(resp1.ToolCalls) != 2 || resp1.ToolCalls[0].ID != "call_a" || resp1.ToolCalls[1].ID != "call_b" {
		t.Fatalf("expected 2 parsed OpenAI tool calls, got %+v", resp1.ToolCalls)
	}
	if !resp1.HiddenReasoningStripped {
		t.Fatalf("expected HiddenReasoningStripped=true when wire carried reasoning_content")
	}
	// Append assistant + 2 tool results and verify turn 2 passes strict OpenAI validation!
	msgs = append(msgs,
		ObservableMessage{Seq: 3, Role: "assistant", Content: resp1.Content, ToolCalls: resp1.ToolCalls},
		ObservableMessage{Seq: 4, Role: "tool", ToolName: "read_file", ToolCallID: "call_a", Content: "# README"},
		ObservableMessage{Seq: 5, Role: "tool", ToolName: "recall", ToolCallID: "call_b", Content: `{"hits":[]}`},
	)
	resp2, code2, err := sendProviderRequest(context.Background(), client, strictSrv.URL, "r2", "exp002r/paired_fork_pilot/prefork/S1-01/s2", modelCfg, msgs, StandardToolNames())
	if err != nil || code2 != 200 || resp2.Content != "All done cleanly." || resp2.StopReason != "stop" {
		t.Fatalf("turn 2 failed: code=%d err=%v resp=%+v", code2, err, resp2)
	}

	// 2. Verify fail-closed protocol edge cases: missing choices, model mismatch, SSE stream, reasoning-only response, malformed tool args.
	edgeCases := []struct {
		name        string
		contentType string
		body        string
		wantErr     error
	}{
		{"missing_choices", "application/json", `{"id":"x","model":"deepseek-v4.1-flash"}`, ErrProtocolViolation},
		{"model_mismatch", "application/json", `{"id":"x","model":"gpt-4o","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"hi"}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`, ErrModelMismatch},
		{"sse_stream_rejected", "text/event-stream", "data: {\"choices\":[]}\n\n", ErrStreamingNotSupported},
		{"malformed_tool_args", "application/json", `{"id":"x","model":"deepseek-v4.1-flash","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"read_file","arguments":"{bad json"}}]}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`, ErrProtocolViolation},
		{"reasoning_only_no_observable_output", "application/json", `{"id":"x","model":"deepseek-v4.1-flash","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"","reasoning_content":"only hidden thought"}}],"usage":{"prompt_tokens":1,"completion_tokens":5,"total_tokens":6}}`, ErrHiddenReasoningProtocolDependency},
	}
	for _, tc := range edgeCases {
		t.Run(tc.name, func(t *testing.T) {
			es := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer es.Close()
			_, _, err := sendProviderRequest(context.Background(), client, es.URL, "edge-"+tc.name, "exp002r/paired_fork_pilot/prefork/S1-01/s1", modelCfg, msgs[:2], StandardToolNames())
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("edge %s: expected %v, got %v", tc.name, tc.wantErr, err)
			}
		})
	}
}
