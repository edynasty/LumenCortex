package openai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

// A reasoning effort the endpoint format cannot carry faithfully is refused before any HTTP request. A supported one
// is sent in the field its format names, and each case counts the requests the upstream receives.
func TestEffortEncodingControlsActualHTTP(t *testing.T) {
	for _, tc := range []struct {
		name, format, effort string
		wantSent             bool
		wantField            string
	}{
		{"deepseek declines xhigh", "deepseek", "xhigh", false, ""},
		{"deepseek accepts high", "deepseek", "high", true, "reasoning_effort"},
		{"reasoning-object accepts max", "reasoning-object", "max", true, "reasoning"},
		{"reasoning-effort declines none", "reasoning-effort", "none", false, ""},
		{"reasoning-effort accepts high", "reasoning-effort", "high", true, "reasoning_effort"},
		{"legacy numeric declines high", "legacy-numeric", "high", false, ""},
		{"no effort omits", "reasoning-object", "", true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits int32
			var body map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				atomic.AddInt32(&hits, 1)
				_ = json.NewDecoder(r.Body).Decode(&body)
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
			}))
			defer server.Close()
			client, err := New(Config{
				BaseURL: server.URL, APIKey: "k", Model: "m", DisableStreaming: true,
				ReasoningFormat: tc.format,
			})
			if err != nil {
				t.Fatal(err)
			}
			_, err = client.Complete(context.Background(), protocol.ProviderRequest{
				ReasoningEffort: tc.effort, Messages: []protocol.Message{{Role: "user", Content: "hi"}},
			})
			if !tc.wantSent {
				var pe *protocol.ProviderError
				if !errors.As(err, &pe) || pe.Class != protocol.ClassBadRequest {
					t.Fatalf("declined effort %q: err=%v, want bad_request", tc.effort, err)
				}
				if got := atomic.LoadInt32(&hits); got != 0 {
					t.Fatalf("declined effort %q reached the upstream %d time(s)", tc.effort, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("supported effort %q: %v", tc.effort, err)
			}
			if got := atomic.LoadInt32(&hits); got != 1 {
				t.Fatalf("supported effort %q: %d upstream requests, want 1", tc.effort, got)
			}
			if tc.wantField == "" {
				if body["reasoning"] != nil || body["reasoning_effort"] != nil {
					t.Fatalf("omitted effort sent reasoning fields: %v", body)
				}
				return
			}
			if tc.wantField == "reasoning" {
				reasoning, _ := body["reasoning"].(map[string]any)
				if reasoning == nil || reasoning["effort"] != tc.effort {
					t.Fatalf("reasoning-object sent %v, want effort %q", body["reasoning"], tc.effort)
				}
				return
			}
			if body["reasoning_effort"] != tc.effort {
				t.Fatalf("sent reasoning_effort=%v, want %q", body["reasoning_effort"], tc.effort)
			}
		})
	}
}
