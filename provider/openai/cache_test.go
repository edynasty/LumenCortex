package openai

import (
	"fmt"
	"github.com/edynasty/LumenCortex/protocol"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOnlyRejectedSentCacheParametersTriggerAnAdaptation(t *testing.T) {
	for _, tc := range []struct {
		policy, body string
		status       int
		reason       protocol.Reason
	}{
		{"5m", `{"error":{"message":"Unknown parameter: 'prompt_cache_retention'."}}`, 400, ""},
		{"24h", `{"error":{"message":"Invalid model. input contained 'unknown parameter prompt_cache_key'"}}`, 400, ""},
		{"24h", `{"error":{"message":"Unknown parameter: 'prompt_cache_key_id'"}}`, 400, ""},
		{"24h", `{"error":{"message":"Unknown parameter: 'prompt_cache_key-extra'"}}`, 400, ""},
		{"24h", `{"error":{"message":"Unknown parameter: prompt_cache_retention.days"}}`, 400, ""},
		{"24h", `{"error":{"message":"prompt_cache_key is not supported"}}`, 401, ""},
		{"24h", `{"error":{"message":"The parameter 'prompt_cache_retention' is not supported with this model."}}`, 400, protocol.ReasonRetentionUnsupported},
		{"24h", `{"error":{"param":"prompt_cache_retention","message":"'24h' is not supported for this model."}}`, 400, protocol.ReasonRetentionUnsupported},
		{"24h", `{"error":{"param":"prompt_cache_retention","message":"'1h' is not supported for this model."}}`, 400, ""},
		{"24h", `{"error":{"message":"Unknown parameter: 'prompt_cache_key'."}}`, 400, protocol.ReasonCacheUnsupported},
		{"", `{"error":{"message":"Unknown parameter: 'prompt_cache_key'."}}`, 400, ""},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); fmt.Fprint(w, tc.body) }))
		c, err := New(Config{BaseURL: server.URL, Model: "m", PromptCache: tc.policy})
		if err != nil {
			t.Fatal(err)
		}
		req := request()
		req.CacheAffinity = "stable"
		_, err = c.Complete(t.Context(), req)
		server.Close()
		if got := providerError(t, err); got.Reason != tc.reason || got.Status != tc.status {
			t.Fatalf("%q: got %s %d", tc.body, got.Reason, got.Status)
		}
	}
}

func TestDirectNativeCacheKeyStaysBounded(t *testing.T) {
	c := Client{responses: true}
	for _, key := range []string{"contains spaces", strings.Repeat("a", 62), "用户"} {
		req := protocol.ProviderRequest{CacheAffinity: key}
		got := c.cacheFields(req).PromptCacheKey
		if len(got) > 64 || len(got) < 16 || strings.Contains(got, key) || got != c.cacheFields(req).PromptCacheKey {
			t.Fatal("unbounded or noncanonical cache key")
		}
	}
}

func TestSessionHeaderAndReasoningNotInGatewayDiagnostics(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		fmt.Fprint(w, "custom-private-header")
	}))
	defer srv.Close()
	for _, native := range []bool{false, true} {
		for _, name := range []string{"session_ID", "x-Claude-Code-Session-Id"} {
			c, err := New(Config{BaseURL: srv.URL, Model: "m", Responses: native, Headers: map[string]string{name: "custom-private-header"}})
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.Complete(t.Context(), request())
			if err == nil || strings.Contains(err.Error(), "custom-private-header") {
				t.Fatal("reflected custom session identifier")
			}
		}
	}
}
