package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider"
)

func TestCacheAdaptationIsAdmittedAndRememberedPerRoute(t *testing.T) {
	for _, tc := range []struct {
		name, pkg, policy, body string
		retentionOnly           bool
	}{
		{"chat retention", config.PackageOpenAICompatible, "24h", `{"error":{"message":"Unsupported parameter: 'prompt_cache_retention'."}}`, true},
		{"chat key", config.PackageOpenAICompatible, "5m", `{"error":{"message":"Unrecognized request argument supplied: prompt_cache_key"}}`, false},
		{"native key", config.PackageOpenAIResponses, "", `{"error":{"code":"unknown_parameter","param":"prompt_cache_key"}}`, false},
		{"native retention", config.PackageOpenAIResponses, "24h", `{"detail":[{"loc":["body","prompt_cache_retention"],"type":"extra_forbidden"}]}`, true},
		{"messages", config.PackageAnthropicMessages, "1h", `{"type":"error","error":{"type":"invalid_request_error","message":"cache_control is not supported"}}`, false},
		{"messages retention", config.PackageAnthropicMessages, "1h", `{"type":"error","error":{"type":"invalid_request_error","message":"cache_control.ttl: Input should be '5m'"}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var count atomic.Int32
			keys := make(chan string, 3)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := count.Add(1)
				if n > 3 {
					t.Error("repeated unsupported parameter")
					http.Error(w, "bad", 400)
					return
				}
				raw, _ := io.ReadAll(r.Body)
				var body map[string]any
				if err := json.Unmarshal(raw, &body); err != nil {
					t.Error(err)
				}
				sticky := r.Header.Get("X-Session-ID")
				keys <- sticky
				if tc.pkg == config.PackageOpenAICompatible && r.Header.Get("session_id") != sticky {
					t.Error("Chat affinity headers diverged on cache adaptation")
				}
				if tc.pkg == config.PackageAnthropicMessages {
					if bytes.Contains(raw, []byte(`"cache_control"`)) != (n == 1 || tc.retentionOnly) ||
						bytes.Contains(raw, []byte(`"ttl":"1h"`)) != (n == 1) || r.Header.Get("X-Claude-Code-Session-Id") != sticky {
						t.Error("wrong Messages retention, breakpoint or routing after rejection")
					}
				} else {
					if got := body["prompt_cache_key"]; n == 1 || tc.retentionOnly {
						if got != "pc_"+sticky {
							t.Errorf("request %d lost the standard key", n)
						}
					} else if got != nil {
						t.Error("unsupported key repeated")
					}
					if (body["prompt_cache_retention"] != nil) != (tc.policy == "24h" && n == 1) {
						t.Error("unexpected extended retention")
					}
				}
				w.Header().Set("Content-Type", "application/json")
				if n == 1 {
					w.WriteHeader(400)
					fmt.Fprint(w, tc.body)
					return
				}
				switch tc.pkg {
				case config.PackageOpenAIResponses:
					if n == 2 {
						fmt.Fprint(w, `{"status":"completed","output":[{"type":"function_call","name":"read_file","call_id":"file","arguments":"{\"path\":\"f\"}"}]}`)
					} else {
						fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}]}`)
					}
				case config.PackageOpenAICompatible:
					if n == 2 {
						fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"file","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"f\"}"}}]},"finish_reason":"tool_calls"}]}`)
					} else {
						fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"done"},"finish_reason":"stop"}]}`)
					}
				case config.PackageAnthropicMessages:
					if n == 2 {
						fmt.Fprint(w, `{"content":[{"type":"tool_use","id":"file","name":"read_file","input":{"path":"f"}}],"stop_reason":"tool_use"}`)
					} else {
						fmt.Fprint(w, `{"content":[{"type":"text","text":"done"}],"stop_reason":"end_turn"}`)
					}
				}
			}))
			defer server.Close()
			client, err := provider.FromModel(config.ResolvedModel{ModelID: "m", BaseURL: server.URL, Package: tc.pkg, PromptCache: tc.policy, Output: 1000}, provider.Options{DisableStreaming: true})
			if err != nil {
				t.Fatal(err)
			}
			store := &viewShapeStore{memoryStore: newState("secret-session")}
			m := testModel(testRef, client)
			m.CacheTTL, m.ProviderPkg = tc.policy, tc.pkg
			l := Loop{Models: map[config.ModelRef]Model{testRef: m}, Store: store, Tools: &tierTools{}}
			result, err := l.Run(t.Context(), store.state.ID, Options{Session: testRef, RunID: "run", Interactive: true, MaxSteps: 2, Budget: config.Budget{MaxModelRequests: 3}})
			if err != nil || result.Final != "done" || count.Load() != 3 || len(store.requests) != 3 || store.requests[0].RequestID == store.requests[1].RequestID || store.requests[1].Attempt != 1 || store.requests[2].Attempt != 0 {
				t.Fatalf("fallback admissions=%d sends=%d status=%s err=%v", len(store.requests), count.Load(), result.Status, err)
			}
			first := <-keys
			for range 2 {
				next := <-keys
				if first == "" || next != first {
					t.Error("incorrect affinity after refusal")
				}
			}
			if len(store.shapes) != 3 || store.shapes[0] == nil || store.shapes[0].CacheTTL != tc.policy {
				t.Fatal("missing first prefix observation")
			}
			for _, shape := range store.shapes[1:] {
				if shape == nil || shape.DisableCache == tc.retentionOnly || tc.retentionOnly && shape.CacheTTL != "5m" {
					t.Error("ledger lost adapted cache policy")
				}
			}
		})
	}
}

// A gateway may reject only the TTL first, then reject the marker itself.
// Every downgrade has to consume a real admission, never an adapter retry.
func TestCacheDowngradesInOrderWithinBudget(t *testing.T) {
	for _, limit := range []int{2, 3} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			var sends atomic.Int32
			var affinity atomic.Value
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := sends.Add(1)
				key := r.Header.Get("X-Session-ID")
				if n == 1 {
					affinity.Store(key)
				}
				body, _ := io.ReadAll(r.Body)
				if key == "" || key != affinity.Load() || bytes.Contains(body, []byte(`"cache_control"`)) != (n <= 2) ||
					bytes.Contains(body, []byte(`"ttl":"1h"`)) != (n == 1) {
					t.Errorf("unexpected routing or markers on attempt %d", n)
				}
				w.Header().Set("Content-Type", "application/json")
				if n <= 2 {
					field := "cache_control"
					if n == 1 {
						field += ".ttl"
					}
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprintf(w, `{"error":{"type":"invalid_request_error","message":"Unknown field","param":%q}}`, field)
					return
				}
				fmt.Fprint(w, `{"content":[{"type":"text","text":"done"}],"stop_reason":"end_turn"}`)
			}))
			defer srv.Close()
			client, err := provider.FromModel(config.ResolvedModel{ModelID: "m", BaseURL: srv.URL, Package: config.PackageAnthropicMessages, PromptCache: "1h", Output: 1000}, provider.Options{DisableStreaming: true})
			if err != nil {
				t.Fatal(err)
			}
			store := newState("downgrade")
			m := testModel(testRef, client)
			m.CacheTTL, m.ProviderPkg = "1h", config.PackageAnthropicMessages
			l := Loop{Models: map[config.ModelRef]Model{testRef: m}, Store: store, Tools: &tierTools{}}
			result, err := l.Run(t.Context(), store.state.ID, Options{Session: testRef, MaxSteps: 1, Budget: config.Budget{MaxModelRequests: limit}})
			if int(sends.Load()) != limit || len(store.requests) != limit || (err == nil) != (limit == 3) || (result.Final == "done") != (limit == 3) {
				t.Fatalf("sends=%d admissions=%d status=%s err=%v", sends.Load(), len(store.requests), result.Status, err)
			}
		})
	}
}

func TestResponsesToMessagesFailoverIsolatesPrivateState(t *testing.T) {
	const secret = "PRIVATE_RESPONSE_ECHO"
	const backup config.ModelRef = "fallback/vision"
	var sends atomic.Int32
	var firstKey atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		key := r.Header.Get("X-Session-ID")
		w.Header().Set("Content-Type", "text/event-stream")
		switch sends.Add(1) {
		case 1:
			firstKey.Store(key)
			if key == "" || r.URL.Path != "/v1/responses" || !bytes.Contains(raw, []byte(`"input_image"`)) {
				t.Error("primary did not receive the image with affinity")
			}
			fmt.Fprint(w, `data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"reasoning","id":"rs_a","encrypted_content":"`+secret+`","summary":[]},{"type":"function_call","call_id":"file","name":"read_file","arguments":"{\"path\":\"f\"}"}],"usage":{"input_tokens":1300,"output_tokens":42}}}`+"\n\n")
		case 2:
			if r.URL.Path != "/v1/responses" || !bytes.Contains(raw, []byte(secret)) || !bytes.Contains(raw, []byte(`"function_call_output"`)) {
				t.Error("missing same-model Echo or result")
			}
			w.WriteHeader(503)
			fmt.Fprint(w, `{"error":{"message":"`+secret+`"}}`)
		case 3:
			if r.URL.Path != "/v1/messages" || key != firstKey.Load() || bytes.Contains(raw, []byte(secret)) || !bytes.Contains(raw, []byte(`"tool_use_id":"file"`)) || !bytes.Contains(raw, []byte(`"type":"image"`)) {
				t.Error("fallback lost image/visible pair or received private reasoning")
			}
			for _, item := range []string{`{"type":"message_start","message":{"usage":{"input_tokens":777}}}`, `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`, `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"finished"}}`, `{"type":"content_block_stop","index":0}`, `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":6}}`, `{"type":"message_stop"}`} {
				fmt.Fprintf(w, "data: %s\n\n", item)
			}
		default:
			t.Error("unbounded retry")
			w.WriteHeader(400)
		}
	}))
	defer srv.Close()
	store := newState("switch")
	store.messages = []protocol.Message{imageInput()}
	l := Loop{Store: store, Models: map[config.ModelRef]Model{}, Tools: &tierTools{}, Emit: func(ev Event) {
		raw, _ := json.Marshal(ev)
		if bytes.Contains(raw, []byte(secret)) {
			t.Errorf("private state in %s", ev.Type)
		}
	}}
	for ref, pkg := range map[config.ModelRef]string{testRef: config.PackageOpenAIResponses, backup: config.PackageAnthropicMessages} {
		c, err := provider.FromModel(config.ResolvedModel{ModelID: "shared-alias", BaseURL: srv.URL, Package: pkg, Output: 4096}, provider.Options{})
		if err != nil {
			t.Fatal(err)
		}
		m := imageModel(ref, c)
		m.ProviderPkg = pkg
		l.Models[ref] = m
	}
	result, err := l.Run(t.Context(), store.state.ID, Options{Session: testRef, Failover: []config.ModelRef{backup}, RunID: "run", MaxSteps: 2, Interactive: true})
	if err != nil || result.Final != "finished" || sends.Load() != 3 || result.Usage.PromptTokens != 2077 {
		t.Fatalf("cross-wire failover: %v status=%s sends=%d prompt=%d", err, result.Status, sends.Load(), result.Usage.PromptTokens)
	}
	for _, obj := range []any{store.messages, store.steps, store.requests, store.ts, store.cause} {
		raw, err := json.Marshal(obj)
		if err != nil || bytes.Contains(raw, []byte(secret)) {
			t.Fatal("private state reached a durable sink")
		}
	}
	replayAll(t, store)
}

func TestCacheAffinityIsSessionScopedAndNeverSerialized(t *testing.T) {
	affinity := func(id, runID, policy string, hardLimit bool) string {
		t.Helper()
		var key string
		p := &funcProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			key = req.CacheAffinity
			wire, err := json.Marshal(req)
			if err != nil || key != "" && bytes.Contains(wire, []byte(key)) {
				t.Fatal("affinity escaped into serialized request")
			}
			return answerOf("ok"), nil
		}}
		m := testModel(testRef, p)
		m.CacheTTL = policy
		m.Price = &config.Cost{Input: 1, Output: 1, CacheRead: new(float64)}
		store := newState(id)
		l := Loop{Models: map[config.ModelRef]Model{testRef: m}, Store: store, Tools: &tierTools{}}
		opts := Options{Session: testRef, RunID: runID, Interactive: true}
		if hardLimit {
			opts.Budget.CostLimitUSD = 1
		}
		if _, err := l.Run(t.Context(), id, opts); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(store.steps)
		if key != "" && bytes.Contains(raw, []byte(key)) {
			t.Fatal("affinity persisted in step")
		}
		return key
	}
	const session = "private-会话"
	key := affinity(session, "run-one", "", false)
	if !regexp.MustCompile(`^[a-zA-Z0-9_-]{16,60}$`).MatchString(key) || strings.Contains(key, "private") || key != affinity(session, "run-two", "24h", false) || key == affinity("other", "run-one", "", false) {
		t.Fatal("session affinity is missing, unstable, identifying or global")
	}
	if affinity(session, "off", "off", false) != "" || affinity(session, "guard", "24h", true) != "" {
		t.Fatal("automatic headers active when disabled")
	}
}
