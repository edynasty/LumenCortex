package exp002r

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type capturedTurnRequest struct {
	tag      string
	messages []OpenAIMessage
	body     string
}

func runTurnBoundaryTask(t *testing.T, ctx context.Context, configure func(Stage1TaskSpec, string) Stage1TaskSpec, answer func(http.ResponseWriter, bool, int)) (PairedTaskResult, []capturedTurnRequest, string, string) {
	t.Helper()
	corpus := locateStage1CorpusRoot(t)
	_, specs, err := LoadStage1Corpus(corpus)
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	spec := specs[0]
	spec.BranchMaxSteps = 1
	if configure != nil {
		spec = configure(spec, work)
	}
	var mu sync.Mutex
	var requests []capturedTurnRequest
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		var q OpenAIChatRequest
		if err := json.Unmarshal(body, &q); err != nil {
			t.Error(err)
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" || q.Model != FixedModelID || q.Stream || len(q.Tools) != 6 {
			t.Error("invalid request envelope")
		}
		tag := r.Header.Get("X-Exp-Tag")
		mu.Lock()
		requests = append(requests, capturedTurnRequest{tag, q.Messages, string(body)})
		n := len(requests)
		mu.Unlock()
		answer(w, strings.Contains(tag, "/prefork/"), n)
	}))
	defer up.Close()
	b := DefaultStage1BudgetSpec()
	state := filepath.Join(t.TempDir(), "state.json")
	proxy, err := NewLoopbackMockAdmissionProxy(up.URL, state, ProxyConfig{
		Stage: b.Stage, AllowedModel: FixedModelID, MaxRequests: b.MaxRequests,
		MaxRequestsPerTask: b.MaxRequestsPerTask, RecoveryReserveRequests: b.RecoveryReserveRequests,
		PreforkMaxSteps: b.PreforkMaxSteps, MaxStepsPerBranch: b.MaxStepsPerBranch,
		MaxTokens: b.MaxTokens, MaxTokensPerBranch: b.MaxTokensPerBranch,
		MaxConcurrency: 2, RequestTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(proxy)
	defer srv.Close()
	res, err := executeOnePairedTask(ctx, &http.Client{Timeout: 6 * time.Second}, ExecutorConfig{CorpusRoot: corpus, WorkRootDir: work, ProxyBaseURL: srv.URL, Proxy: proxy, Budget: b, SystemPrompt: "PUBLIC PROMPT"}, spec, ModelConfig{Model: FixedModelID, Thinking: ThinkingDisabled, MaxOutputTokens: 2048}, ToolConfig{EnabledTools: StandardToolNames()}, map[string]string{"TZ": "UTC"}, time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	return res, slices.Clone(requests), work, state
}

func wireTool(id, name string, args map[string]string) OpenAIToolCall {
	raw, _ := json.Marshal(args)
	return OpenAIToolCall{ID: id, Type: "function", Function: OpenAIFunctionCall{Name: name, Arguments: string(raw)}}
}

func responseEnvelope(reason string, msg map[string]any) map[string]any {
	return map[string]any{"model": FixedModelID, "object": "chat.completion", "choices": []any{map[string]any{"index": 0, "finish_reason": reason, "message": msg}}, "usage": map[string]any{"prompt_tokens": 20, "completion_tokens": 8, "total_tokens": 28}}
}

func writeTurnJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func TestAstraPublicToolTurns(t *testing.T) {
	const firstText = "first real output\nRan 1 test in 0.100s\n"
	const secondText = "second real output\n"
	const match = "SyntheticError: unique diagnostic signature"
	const unmatched = "UnrelatedError: independent failure"
	write := wireTool("first", "write_file", map[string]string{"path": "public.txt", "content": firstText})
	read := wireTool("second", "read_file", map[string]string{"path": "public.txt"})
	writeSecond := wireTool("second", "write_file", map[string]string{"path": "second.txt", "content": secondText})
	fail := func(id, msg string) OpenAIToolCall {
		return wireTool(id, "bash", map[string]string{"command": fmt.Sprintf("printf '%%s\\n' '%s'; exit 1", msg)})
	}
	for _, tc := range []struct {
		name        string
		calls       []OpenAIToolCall
		wantOutputs []string
		status      string
		requests    int
	}{
		{"normal_two", []OpenAIToolCall{write, read}, []string{"wrote 39 bytes to public.txt", firstText}, "forkless_task", 2},
		{"first_triggers", []OpenAIToolCall{fail("first", match), writeSecond}, []string{match + "\n", "wrote 19 bytes to second.txt"}, "forked_eligible", 4},
		{"second_triggers", []OpenAIToolCall{write, fail("second", match)}, []string{"wrote 39 bytes to public.txt", match + "\n"}, "forked_eligible", 4},
		{"first_failure", []OpenAIToolCall{fail("first", unmatched), writeSecond}, []string{unmatched + "\n", "wrote 19 bytes to second.txt"}, "unmatched_no_precedent", 1},
		{"second_failure", []OpenAIToolCall{write, fail("second", unmatched)}, []string{"wrote 39 bytes to public.txt", unmatched + "\n"}, "unmatched_no_precedent", 1},
		{"partial_cancellation", []OpenAIToolCall{fail("first", match), wireTool("second", "bash", map[string]string{"command": "printf 'in-flight actual output\\n'; printf ready > turn-ready; exec /bin/sleep 12"}), wireTool("third", "write_file", map[string]string{"path": "must-not-run", "content": "not executed"})}, []string{match + "\n", "in-flight actual output\n"}, "prefork_infra_error", 1},
		{"duplicate_id", []OpenAIToolCall{write, wireTool("first", "write_file", map[string]string{"path": "second.txt", "content": secondText})}, nil, "prefork_infra_error", 1},
		{"successive_rounds", []OpenAIToolCall{write, read}, []string{"wrote 39 bytes to public.txt", firstText, "wrote 19 bytes to second.txt", secondText}, "forkless_task", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			res, requests, work, _ := runTurnBoundaryTask(t, ctx, func(spec Stage1TaskSpec, work string) Stage1TaskSpec {
				spec.AccessiblePrecedents = slices.Clone(spec.AccessiblePrecedents[:1])
				spec.AccessiblePrecedents[0].ErrorClass = match
				if tc.name == "partial_cancellation" {
					go func() {
						ticker := time.NewTicker(5 * time.Millisecond)
						defer ticker.Stop()
						for {
							select {
							case <-ctx.Done():
								return
							case <-ticker.C:
								if _, err := os.Stat(filepath.Join(work, spec.TaskID, "prefork_workspace", "turn-ready")); err == nil {
									cancel()
									return
								}
							}
						}
					}()
				}
				return spec
			}, func(w http.ResponseWriter, prefork bool, n int) {
				switch {
				case n == 1:
					writeTurnJSON(w, responseEnvelope("tool_calls", map[string]any{"role": "assistant", "tool_calls": tc.calls}))
				case n == 2 && tc.name == "successive_rounds" && prefork:
					writeTurnJSON(w, responseEnvelope("tool_calls", map[string]any{"role": "assistant", "tool_calls": []OpenAIToolCall{wireTool("third", "write_file", map[string]string{"path": "second.txt", "content": secondText}), wireTool("fourth", "read_file", map[string]string{"path": "second.txt"})}}))
				default:
					writeTurnJSON(w, responseEnvelope("stop", map[string]any{"role": "assistant", "content": "public finish"}))
				}
			})
			wantFork := tc.status == "forked_eligible"
			if res.ForkStatus != tc.status || res.ForkTriggered != wantFork || res.EligibleForPairedAnalysis != wantFork || len(requests) != tc.requests || (wantFork && len(res.Arms) != 3) || (!wantFork && len(res.Arms) != 0) {
				t.Errorf("status=%s reason=%s fork=%t paired=%t arms=%d requests=%d", res.ForkStatus, res.ForkTriggerReason, res.ForkTriggered, res.EligibleForPairedAnalysis, len(res.Arms), len(requests))
			}
			if !wantFork && res.PreForkFullSnapshotHash != "" {
				t.Error("ineligible task captured a fork snapshot")
			}
			var wantIDs []string
			for _, call := range tc.calls {
				wantIDs = append(wantIDs, call.ID)
			}
			if tc.name == "successive_rounds" {
				wantIDs = append(wantIDs, "third", "fourth")
			}
			if tc.name == "duplicate_id" {
				wantIDs = nil
			}
			var calls, results, outputs []string
			for _, m := range res.BaseSession {
				for _, c := range m.ToolCalls {
					calls = append(calls, c.ID)
				}
				if m.Role == "tool" {
					results = append(results, m.ToolCallID)
					outputs = append(outputs, m.Content)
				}
			}
			wantResultIDs := wantIDs[:len(tc.wantOutputs)]
			if !wantFork && (!slices.Equal(calls, wantIDs) || !slices.Equal(results, wantResultIDs) || !slices.Equal(outputs, tc.wantOutputs)) {
				t.Errorf("base trace calls=%v results=%v outputs=%q; want %v %v %q", calls, results, outputs, wantIDs, wantResultIDs, tc.wantOutputs)
			}
			for i, q := range requests {
				if strings.Contains(q.tag, "/prefork/") == (wantFork && i > 0) {
					t.Errorf("unexpected outbound tag %q", q.tag)
				}
				if i == 0 {
					continue
				}
				wantIDs, wantOutputs := wantResultIDs, tc.wantOutputs
				if tc.name == "successive_rounds" && i == 1 {
					wantIDs, wantOutputs = wantIDs[:2], wantOutputs[:2]
				}
				assertCompleteSentTurns(t, q.messages, wantIDs, wantOutputs)
			}
			if tc.name == "duplicate_id" || tc.name == "partial_cancellation" {
				name := "public.txt"
				if tc.name == "partial_cancellation" {
					name = "must-not-run"
				}
				if _, err := os.Stat(filepath.Join(work, res.TaskID, "prefork_workspace", name)); !os.IsNotExist(err) {
					t.Errorf("rejected/unstarted call changed %s (stat: %v)", name, err)
				}
			}
		})
	}
}

// Verify each consecutive tool message on the upstream wire corresponds to its current assistant batch.
func assertCompleteSentTurns(t *testing.T, messages []OpenAIMessage, ids, outputs []string) {
	t.Helper()
	var actualIDs, actualOutputs []string
	for i := 0; i < len(messages); i++ {
		m := messages[i]
		if m.Role == "tool" {
			t.Fatalf("orphan upstream tool result %q", m.ToolCallID)
		}
		for _, c := range m.ToolCalls {
			i++
			if i >= len(messages) {
				t.Fatalf("missing upstream tool result for %q", c.ID)
			}
			result := messages[i]
			if result.Role != "tool" || result.ToolCallID != c.ID || result.Name != c.Function.Name {
				t.Fatalf("upstream call %q does not match result role=%s id=%s name=%s", c.ID, result.Role, result.ToolCallID, result.Name)
			}
			actualIDs = append(actualIDs, result.ToolCallID)
			actualOutputs = append(actualOutputs, result.Content)
		}
	}
	if !slices.Equal(actualIDs, ids) || !slices.Equal(actualOutputs, outputs) {
		t.Errorf("outbound ids=%v outputs=%q; want %v %q", actualIDs, actualOutputs, ids, outputs)
	}
}
