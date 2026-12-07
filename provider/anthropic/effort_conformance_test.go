package anthropic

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

// A reasoning effort the wire cannot carry faithfully is refused before any HTTP request. A supported one is sent in
// the encoding its format defines, and each case counts the requests the upstream actually receives.
func TestEffortEncodingControlsActualHTTP(t *testing.T) {
	for _, tc := range []struct {
		name, format, effort string
		wantSent             bool
		wantKey              string
	}{
		{"budget declines xhigh", "", "xhigh", false, ""},
		{"budget declines max", "", "max", false, ""},
		{"budget accepts high", "", "high", true, "budget"},
		{"budget explicitly disables thinking", "", "none", true, "off"},
		{"adaptive accepts max", "adaptive", "max", true, "output_config"},
		{"adaptive declines none", "adaptive", "none", false, ""},
		{"no effort omits", "adaptive", "", true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits int32
			var body map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				atomic.AddInt32(&hits, 1)
				_ = json.NewDecoder(r.Body).Decode(&body)
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
			}))
			defer server.Close()
			client, err := New(Config{
				BaseURL: server.URL, APIKey: "k", Model: "m", DisableStreaming: true,
				ReasoningFormat: tc.format, MaxTokensDefault: 32000,
			})
			if err != nil {
				t.Fatal(err)
			}
			_, err = client.Complete(context.Background(), protocol.ProviderRequest{
				MaxTokens: 32000, ReasoningEffort: tc.effort,
				Messages: []protocol.Message{{Role: "user", Content: "hi"}},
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
			if tc.wantKey == "budget" {
				thinking, _ := body["thinking"].(map[string]any)
				if thinking == nil || thinking["budget_tokens"] != float64(8192) {
					t.Fatalf("budget encoding sent thinking=%v", body["thinking"])
				}
			}
			if tc.wantKey == "off" {
				thinking, _ := body["thinking"].(map[string]any)
				if thinking["type"] != "disabled" || thinking["budget_tokens"] != nil {
					t.Fatalf("explicit off encoded as %v", thinking)
				}
			}
			if tc.wantKey == "output_config" {
				cfg, _ := body["output_config"].(map[string]any)
				if cfg == nil || cfg["effort"] != tc.effort {
					t.Fatalf("adaptive encoding sent output_config=%v", body["output_config"])
				}
			}
			if tc.wantKey == "" && (body["output_config"] != nil || body["thinking"] != nil) {
				t.Fatalf("omitted effort sent reasoning fields: %v", body)
			}
		})
	}
}
