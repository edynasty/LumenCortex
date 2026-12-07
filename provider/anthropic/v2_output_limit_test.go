package anthropic

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

// A request asking for more than a configured limit.output is refused as bad_request before anything is
// sent, while an unconfigured model keeps the default as the value it sends, not as a provider limit.
func TestV2ConfiguredOutputLimitRefusesBeforeTransport(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{}}`)
	}))
	defer server.Close()
	req := protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: "hi"}}, MaxTokens: 4096}
	model := func(output int, set bool) config.ResolvedModel {
		return config.ResolvedModel{Ref: "p/m", ProviderID: "p", ModelID: "m", BaseURL: server.URL, Output: output, OutputSet: set}
	}

	capped, err := FromModel(model(2048, true), Options{DisableStreaming: true})
	if err != nil {
		t.Fatal(err)
	}
	_, err = capped.Complete(context.Background(), req)
	if err == nil || !strings.Contains(err.Error(), "configured output limit 2048") {
		t.Fatalf("err = %v, want the configured output limit refusal", err)
	}
	if class := classify(context.Background(), err).Class; class != protocol.ClassBadRequest {
		t.Fatalf("class = %v, want bad_request", class)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("a refused request reached the transport %d times", n)
	}

	unset, err := FromModel(model(config.DefaultOutput, false), Options{DisableStreaming: true})
	if err != nil {
		t.Fatal(err)
	}
	req.MaxTokens = 8192
	if _, err := unset.Complete(context.Background(), req); err != nil {
		t.Fatalf("unconfigured default refused the request: %v", err)
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("unconfigured model sent %d requests, want 1", n)
	}
}
