package exp002r

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

const projectionMarker = "SYNTHETIC_NONPUBLIC_MARKER"

func TestAstraResponseProjection(t *testing.T) {
	private := func() map[string]any {
		return map[string]any{"debug": []any{map[string]string{"reasoning": projectionMarker}}}
	}
	const fileText = "{\"reasoning\":\"literal user file text\",\"debug\":true}\nRan 1 test in 0.100s\n"
	write := wireTool("create", "write_file", map[string]string{"path": "observable.txt", "content": fileText})
	read := wireTool("read", "read_file", map[string]string{"path": "observable.txt"})
	pollutedCall := func(call OpenAIToolCall) map[string]any {
		return map[string]any{"id": call.ID, "type": call.Type, "debug": private(), "function": map[string]any{
			"name": call.Function.Name, "arguments": call.Function.Arguments, "debug": private(),
		}}
	}
	pollute := func(envelope map[string]any) map[string]any {
		envelope["id"] = projectionMarker // provider request identity is not persisted or returned
		envelope["debug"] = private()
		choice := envelope["choices"].([]any)[0].(map[string]any)
		choice["debug"] = private()
		message := choice["message"].(map[string]any)
		message["reasoning_content"] = projectionMarker
		message["reasoning"] = private()
		message["debug"] = private()
		envelope["usage"].(map[string]any)["prompt_tokens_details"] = map[string]any{"cached_tokens": 7}
		return envelope
	}
	t.Run("successful_turn_and_followup", func(t *testing.T) {
		res, requests, work, ledger := runTurnBoundaryTask(t, context.Background(), nil, func(w http.ResponseWriter, _ bool, n int) {
			if n == 1 {
				writeTurnJSON(w, pollute(responseEnvelope("tool_calls", map[string]any{"role": "assistant", "tool_calls": []any{pollutedCall(write), pollutedCall(read)}})))
				return
			}
			writeTurnJSON(w, pollute(responseEnvelope("stop", map[string]any{"role": "assistant", "content": "exact public answer"})))
		})
		if res.ForkStatus != "forkless_task" || len(requests) != 2 {
			t.Fatalf("public calls not accepted: %s (%s), requests=%d", res.ForkStatus, res.ForkTriggerReason, len(requests))
		}
		assertCompleteSentTurns(t, requests[1].messages, []string{"create", "read"}, []string{fmt.Sprintf("wrote %d bytes to observable.txt", len(fileText)), fileText})
		written, err := os.ReadFile(filepath.Join(work, res.TaskID, "prefork_workspace", "observable.txt"))
		if err != nil || string(written) != fileText {
			t.Fatalf("file corrupted: %v, got %q", err, written)
		}
		if res.BaseSession[len(res.BaseSession)-1].Content != "exact public answer" {
			t.Error("public content lost")
		}
		assertProjectionClean(t, res, requests, work, ledger)
	})
	t.Run("nested_pollution_in_usage_is_not_metered", func(t *testing.T) {
		res, requests, work, ledger := runTurnBoundaryTask(t, context.Background(), nil, func(w http.ResponseWriter, _ bool, _ int) {
			envelope := pollute(responseEnvelope("stop", map[string]any{"role": "assistant", "content": "unknown usage must reject"}))
			envelope["usage"].(map[string]any)["prompt_tokens_details"] = map[string]any{"cached_tokens": 7, "debug": private()}
			writeTurnJSON(w, envelope)
		})
		if res.ForkStatus != "prefork_infra_error" || res.ForkTriggerReason != "provider_server_error_http_502" || len(res.BaseSession) != 2 || len(requests) != 1 {
			t.Fatalf("invalid usage was not safely rejected: %s (%s), requests=%d", res.ForkStatus, res.ForkTriggerReason, len(requests))
		}
		assertProjectionClean(t, res, requests, work, ledger)
	})

	for _, tc := range []struct {
		name        string
		contentType string
		status      int
		body        func() string
		projection  string
	}{
		{"2xx_error_envelope", "application/json", 200, func() string {
			v := pollute(responseEnvelope("stop", map[string]any{"role": "assistant", "content": "must not accept"}))
			v["error"] = map[string]any{"message": projectionMarker, "type": projectionMarker, "code": private(), "debug": private()}
			return projectionJSON(v)
		}, "provider_error_envelope_http_200"},
		{"4xx_error_envelope", "application/json", 400, func() string { return projectionJSON(map[string]any{"error": private(), "message": projectionMarker}) }, "provider_client_error_http_400"},
		{"429_error_envelope", "application/json", 429, func() string { return projectionJSON(map[string]any{"error": private(), "message": projectionMarker}) }, "provider_rate_limited_http_429"},
		{"5xx_error_envelope", "application/json", 503, func() string { return projectionJSON(map[string]any{"error": private(), "message": projectionMarker}) }, "provider_server_error_http_503"},
		{"sse", "text/event-stream", 200, func() string { return "data: " + projectionJSON(private()) + "\n\n" }, "provider_streaming_unsupported_http_200"},
		{"mislabeled_sse", "application/json", 200, func() string { return "data: " + projectionJSON(private()) + "\n\n" }, "provider_streaming_unsupported_http_200"},
		{"malformed_response", "application/json", 200, func() string { return projectionJSON(private()) + projectionMarker }, "provider_protocol_error_http_200"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Direct loopback catches leaks in the executor adapter even if the
			// parent proxy also chooses to strip the same upstream error body.
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body())
			}))
			defer srv.Close()
			out, status, err := sendProviderRequest(context.Background(), srv.Client(), srv.URL, "projection", "fixture", ModelConfig{Model: FixedModelID}, []ObservableMessage{{Role: "user", Content: "Inspect."}}, nil)
			if err == nil || status != tc.status || err.Error() != tc.projection || out.Content != "" || len(out.ToolCalls) != 0 {
				t.Errorf("expected only safe %s at status %d, got status=%d err=%v response=%+v", tc.projection, tc.status, status, err, out)
			}
		})
	}

	t.Run("nested_429_in_arm_reports_and_sessions", func(t *testing.T) {
		const diagnostic = "SyntheticError: branch fixture"
		res, requests, work, ledger := runTurnBoundaryTask(t, context.Background(), func(spec Stage1TaskSpec, _ string) Stage1TaskSpec {
			spec.AccessiblePrecedents[0].ErrorClass = diagnostic
			return spec
		}, func(w http.ResponseWriter, prefork bool, _ int) {
			if prefork {
				call := wireTool("fail", "bash", map[string]string{"command": "printf '%s\\n' '" + diagnostic + "'; exit 1"})
				writeTurnJSON(w, pollute(responseEnvelope("tool_calls", map[string]any{"role": "assistant", "tool_calls": []any{pollutedCall(call)}})))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			// The finite fixture explicitly reports zero usage; an unmetered
			// error has unknown billing and correctly halts additional requests.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"usage": map[string]int{"prompt_tokens": 0, "completion_tokens": 0},
				"error": map[string]any{"message": projectionMarker, "type": private(), "debug": private()},
			})
		})
		if !res.ForkTriggered || len(requests) != 4 || len(res.Arms) != 3 {
			t.Fatalf("did not exercise all branch failure paths: %s (%s), requests=%d, arms=%d", res.ForkStatus, res.ForkTriggerReason, len(requests), len(res.Arms))
		}
		for _, arm := range res.Arms {
			if arm.OutcomeCategory != OutcomeProviderFailure || arm.FailureReason != "provider_rate_limited_http_429" || !arm.InfraIncomplete {
				t.Errorf("unexpected arm error projection/category: %+v", arm)
			}
		}
		assertProjectionClean(t, res, requests, work, ledger)
	})
}

func projectionJSON(value any) string {
	body, _ := json.Marshal(value)
	return string(body)
}

func assertProjectionClean(t *testing.T, res PairedTaskResult, requests []capturedTurnRequest, work, ledger string) {
	t.Helper()
	assertClean := func(where, content string) {
		if strings.Contains(content, projectionMarker) {
			t.Errorf("private marker in %s", where)
		}
	}
	assertClean("report", projectionJSON(res))
	for _, r := range requests {
		assertClean("actual upstream request", r.body)
	}
	persistedLedger, err := os.ReadFile(ledger)
	if err != nil {
		t.Fatal(err)
	}
	assertClean("ledger", string(persistedLedger))
	paths, err := filepath.Glob(filepath.Join(work, res.TaskID, "slot_*", "session_store.json"))
	if err != nil || len(paths) != len(res.Arms) {
		t.Fatalf("session stores absent: count=%d want=%d err=%v", len(paths), len(res.Arms), err)
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		assertClean("arm session", string(data))
	}
}

func TestAstraStrictObservableResponses(t *testing.T) {
	const visible = "exact public answer"
	read := wireTool("inspect", "read_file", map[string]string{"path": "README.md"})
	for _, tc := range []struct {
		name       string
		mutate     func(map[string]any, map[string]any, map[string]any)
		wantPublic bool
	}{
		{"hidden_with_public_content", func(_, _, m map[string]any) { m["reasoning_content"] = projectionMarker }, true},
		{"reasoning_alias_with_public_content", func(_, _, m map[string]any) { m["reasoning"] = []any{map[string]string{"text": projectionMarker}} }, true},
		{"missing_model", func(e, _, _ map[string]any) { delete(e, "model") }, false},
		{"wrong_model", func(e, _, _ map[string]any) { e["model"] = projectionMarker }, false},
		{"missing_index", func(_, c, _ map[string]any) { delete(c, "index") }, false},
		{"untyped_index", func(_, c, _ map[string]any) { c["index"] = projectionMarker }, false},
		{"wrong_index", func(_, c, _ map[string]any) { c["index"] = 1 }, false},
		{"multiple_choices", func(e, c, _ map[string]any) { e["choices"] = []any{c, c} }, false},
		{"wrong_role", func(_, _, m map[string]any) { m["role"] = projectionMarker }, false},
		{"missing_role", func(_, _, m map[string]any) { delete(m, "role") }, false},
		{"typed_content_required", func(_, _, m map[string]any) { m["content"] = []any{map[string]string{"thinking": projectionMarker}} }, false},
		{"reasoning_content_only", func(_, _, m map[string]any) { m["content"] = ""; m["reasoning_content"] = projectionMarker }, false},
		{"reasoning_alias_only", func(_, _, m map[string]any) {
			delete(m, "content")
			m["reasoning"] = map[string]string{"trace": projectionMarker}
		}, false},
		{"thinking_alias_only", func(_, _, m map[string]any) { m["content"] = nil; m["thinking"] = []string{projectionMarker} }, false},
		{"empty_public_action", func(_, _, m map[string]any) { m["content"] = " \n\t " }, false},
		{"stop_with_tool_calls", func(_, _, m map[string]any) { m["tool_calls"] = []OpenAIToolCall{read} }, false},
		{"tool_finish_without_calls", func(_, c, _ map[string]any) { c["finish_reason"] = "tool_calls" }, false},
		{"unsupported_finish", func(_, c, _ map[string]any) { c["finish_reason"] = projectionMarker }, false},
		{"legacy_finish", func(_, c, m map[string]any) {
			c["finish_reason"] = "function_call"
			m["function_call"] = map[string]string{"name": projectionMarker}
		}, false},
		{"legacy_call_with_stop", func(_, _, m map[string]any) { m["function_call"] = map[string]string{"name": projectionMarker} }, false},
		{"length_with_visible_text", func(_, c, _ map[string]any) { c["finish_reason"] = "length" }, true},
		{"non_function_call", func(_, c, m map[string]any) {
			call := read
			call.Type = projectionMarker
			c["finish_reason"] = "tool_calls"
			m["tool_calls"] = []OpenAIToolCall{call}
		}, false},
		{"non_object_arguments", toolArgumentMutation(read, `[]`), false},
		{"null_arguments", toolArgumentMutation(read, `null`), false},
		{"missing_argument", toolArgumentMutation(read, `{}`), false},
		{"duplicate_argument", toolArgumentMutation(read, `{"path":"README.md","path":"`+projectionMarker+`"}`), false},
		{"nested_unexpected_argument", toolArgumentMutation(read, `{"path":"README.md","debug":{"reasoning":["`+projectionMarker+`"]}}`), false},
		{"nested_wrong_argument_type", toolArgumentMutation(read, `{"path":{"reasoning":["`+projectionMarker+`"]}}`), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, requests, work, ledger := runTurnBoundaryTask(t, context.Background(), nil, func(w http.ResponseWriter, _ bool, n int) {
				if n != 1 {
					writeTurnJSON(w, responseEnvelope("stop", map[string]any{"role": "assistant", "content": "unexpected followup"}))
					return
				}
				msg := map[string]any{"role": "assistant", "content": visible}
				envelope := responseEnvelope("stop", msg)
				choice := envelope["choices"].([]any)[0].(map[string]any)
				tc.mutate(envelope, choice, msg)
				writeTurnJSON(w, envelope)
			})
			if res.ForkTriggered || len(requests) != 1 {
				t.Errorf("invalid response continued or forked: %s, requests=%d", res.ForkStatus, len(requests))
			}
			if tc.wantPublic {
				if res.ForkStatus != "forkless_task" || len(res.BaseSession) != 3 || res.BaseSession[2].Content != visible {
					t.Errorf("public completion not preserved: %s, messages=%d", res.ForkStatus, len(res.BaseSession))
				}
			} else if res.ForkStatus != "prefork_infra_error" || len(res.BaseSession) != 2 || !strings.HasPrefix(res.ForkTriggerReason, "provider_") {
				t.Errorf("invalid response not safely rejected: status=%s reason=%q messages=%d", res.ForkStatus, res.ForkTriggerReason, len(res.BaseSession))
			}
			assertProjectionClean(t, res, requests, work, ledger)
		})
	}
}

func toolArgumentMutation(call OpenAIToolCall, args string) func(map[string]any, map[string]any, map[string]any) {
	call.Function.Arguments = args
	return func(_, c, m map[string]any) {
		c["finish_reason"] = "tool_calls"
		m["tool_calls"] = []OpenAIToolCall{call}
	}
}

func TestAstraOutgoingFullHistoryValidation(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		var wire struct {
			Messages []map[string]any `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&wire); err != nil {
			t.Error(err)
		}
		if len(wire.Messages) == 3 && wire.Messages[2]["content"] != "" {
			t.Error("empty tool result must be explicitly present on the wire")
		}
		writeTurnJSON(w, responseEnvelope("stop", map[string]any{"role": "assistant", "content": "finished"}))
	}))
	defer srv.Close()
	user := ObservableMessage{Role: "user", Content: "public"}
	call := ToolCall{ID: "one", Name: "read_file", Args: json.RawMessage(`{"path":"README.md"}`)}
	assistant := ObservableMessage{Role: "assistant", ToolCalls: []ToolCall{call}}
	result := ObservableMessage{Role: "tool", ToolCallID: "one", ToolName: "read_file", Content: ""}
	for _, tc := range []struct {
		name    string
		history []ObservableMessage
		tools   []string
	}{
		{"incomplete", []ObservableMessage{user, assistant}, nil},
		{"orphan", []ObservableMessage{user, result}, nil},
		{"duplicate_result", []ObservableMessage{user, assistant, result, result}, nil},
		{"nonconsecutive_result", []ObservableMessage{user, assistant, user, result}, nil},
		{"duplicate_call_id_across_batches", []ObservableMessage{user, assistant, result, assistant, result}, nil},
		{"disabled_tool", []ObservableMessage{user, assistant, result}, []string{"recall"}},
		{"bad_result_name", []ObservableMessage{user, assistant, {Role: "tool", ToolCallID: "one", ToolName: projectionMarker}}, nil},
		{"unsafe_role", []ObservableMessage{user, {Role: projectionMarker}}, nil},
		{"unsafe_origin", []ObservableMessage{user, {Role: "user", Origin: projectionMarker}}, nil},
		{"hidden_nested_arg", []ObservableMessage{user, {Role: "assistant", ToolCalls: []ToolCall{{ID: "one", Name: "read_file", Args: json.RawMessage(`{"path":"README.md","debug":{"hidden":"` + projectionMarker + `"}}`)}}}, result}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previous := hits.Load()
			_, status, err := sendProviderRequest(context.Background(), srv.Client(), srv.URL, "history", "fixture", ModelConfig{Model: FixedModelID}, tc.history, tc.tools)
			if err == nil || status != 0 || hits.Load() != previous || strings.Contains(err.Error(), projectionMarker) {
				t.Errorf("unsafe validation result: status=%d, err=%v, forwarded=%d", status, err, hits.Load()-previous)
			}
		})
	}
	previous := hits.Load()
	_, status, err := sendProviderRequest(context.Background(), srv.Client(), srv.URL, "valid-history", "fixture", ModelConfig{Model: FixedModelID}, []ObservableMessage{user, assistant, result}, nil)
	if err != nil || status != 200 || hits.Load() != previous+1 {
		t.Fatalf("valid history was denied: status=%d err=%v", status, err)
	}
}
