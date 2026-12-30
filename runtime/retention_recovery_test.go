package runtime

import (
	"context"
	"fmt"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestExtendedRetentionRefusalSurvivesReopenWithoutDisablingAffinity(t *testing.T) {
	for _, tc := range []struct{ pkg, ttl string }{{"openai-responses", "24h"}, {"anthropic-messages", "1h"}} {
		t.Run(tc.pkg, func(t *testing.T) { retentionReopen(t, tc.pkg, tc.ttl) })
	}
}

func retentionReopen(t *testing.T, pkg, ttl string) {
	t.Helper()
	useGlobalConfig(t, fmt.Sprintf(`{"model":"test/b62","providers":{"test":{"package":%q,"settings":{"baseURL":"http://127.0.0.1:9/v1","promptCache":%q},"models":{"b62":{"modelID":"b62"}}}}}`, pkg, ttl))
	ctx, root := t.Context(), t.TempDir()
	e := openEngineAt(t, root)
	h, err := e.NewSession(ctx, SessionOptions{Goal: "retain session affinity"})
	if err != nil {
		t.Fatal(err)
	}
	var key string
	first := &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 && !req.OmitCacheRetention && !req.DisablePromptCache && req.CacheAffinity != "" {
			key = req.CacheAffinity
			return protocol.ProviderResponse{}, &protocol.ProviderError{Class: protocol.ClassBadRequest, Status: 400, Reason: protocol.ReasonRetentionUnsupported}
		}
		if n != 2 || !req.OmitCacheRetention || req.DisablePromptCache || req.CacheAffinityOnly || req.CacheAffinity != key {
			t.Fatal("incorrect first downgrade")
		}
		return toolCallResponse("once", "list_dir", `{"path":"."}`), nil
	}}
	opts := AgentOptions{ModelRef: bindRef(e, "b62", first), MaxSteps: 1}
	result, err := e.RunAgent(ctx, h.ID, opts)
	if result.Status != "interrupted" || first.n != 2 {
		t.Fatalf("setup: %v %v", result.Status, err)
	}
	if err = e.Close(); err != nil {
		t.Fatal(err)
	}
	e = openEngineAt(t, root)
	second := &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if req.DisablePromptCache || req.CacheAffinityOnly || req.CacheAffinity != key || !req.OmitCacheRetention {
			t.Error("resume lost retention-only downgrade")
		}
		return finalResponse("done"), nil
	}}
	bindRef(e, "b62", second)
	result, err = e.RunAgent(ctx, h.ID, opts)
	if err != nil || result.Status != "completed" || second.n != 1 {
		t.Fatalf("resume: %v %v", result.Status, err)
	}
}
