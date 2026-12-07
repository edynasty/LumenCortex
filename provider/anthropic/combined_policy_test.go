package anthropic

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

// An optional cache retry must rebuild the same legal reasoning request. A
// request which cannot fit its budget must never reach either transport arm.
func TestCombinedCacheAndReasoningAdmission(t *testing.T) {
	bodies := make(chan messagesRequest, 3)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var wire messagesRequest
		if err := json.NewDecoder(r.Body).Decode(&wire); err != nil {
			http.Error(w, "invalid body", 400)
			return
		}
		bodies <- wire
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":4,"output_tokens":1}}`)
	}))
	defer s.Close()
	for _, ttl := range []string{"5m", "1h"} {
		c, err := New(Config{Endpoint: s.URL, Model: "fixture", PromptCache: ttl, DisableStreaming: true})
		if err != nil {
			t.Fatal(err)
		}
		req := protocol.ProviderRequest{Messages: []protocol.Message{{Role: "system", Content: "fixed"}, {Role: "user", Content: "fixture"}},
			MaxTokens: 4096, ReasoningEffort: "high"}
		if _, err := c.Complete(context.Background(), req); err == nil || len(bodies) != 0 {
			t.Fatal("an infeasible marked request was accepted")
		}
		req.MaxTokens = 9216
		for _, disabled := range []bool{false, true} {
			req.DisablePromptCache = disabled
			if _, err := c.Complete(context.Background(), req); err != nil {
				t.Fatal(err)
			}
			body := <-bodies
			if body.MaxTokens != 9216 || body.Thinking == nil || body.Thinking.BudgetTokens != 8192 {
				t.Fatalf("cache=%s disabled=%t changed thinking budget", ttl, disabled)
			}
			var blocks []struct {
				Marker *cacheControl `json:"cache_control"`
			}
			_ = json.Unmarshal(body.System, &blocks) // unmarked single system text is a string
			marked := len(blocks) == 1 && blocks[0].Marker != nil
			if marked == disabled {
				t.Fatalf("cache=%s disabled=%t marked=%t", ttl, disabled, marked)
			}
		}
	}
}
