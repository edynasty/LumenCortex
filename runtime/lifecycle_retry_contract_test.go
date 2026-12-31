package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestRecoveryAllowanceCannotBeRefilledByReopenOrModelSwitch(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	e := openEngineAt(t, root)
	h, err := e.NewSession(ctx, SessionOptions{Goal: "exercise recovery"})
	if err != nil {
		t.Fatal(err)
	}
	first := &executionRetryProvider{fail: true}
	opts := AgentOptions{
		ModelRef: bindRef(e, "b62", first),
		Retry:    &config.Retry{MaxRetries: 1, BaseDelayMs: 1, MaxDelayMs: 1},
	}
	result, err := e.RunAgent(ctx, h.ID, opts)
	if err == nil || result.Status != "interrupted" || first.requests != 2 || len(envelopeRows(t, e, h.ID)) != 2 {
		t.Fatalf("setup: requests=%d result=%s err=%v", first.requests, result.Status, err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	useGlobalConfig(t, strings.Replace(boundCatalog("test/b62"), "/v1", "/new-channel/v1", 1))
	e = openEngineAt(t, root)
	next := &executionRetryProvider{}
	bindRef(e, "b62", next)
	opts.Retry.MaxRetries = 6
	result, err = e.RunAgent(ctx, h.ID, opts)
	row, readErr := e.store.Get(ctx, h.ID)
	if err == nil || result.Status != "interrupted" || next.requests != 0 || len(envelopeRows(t, e, h.ID)) != 2 ||
		readErr != nil || row.Retry == nil || row.Retry.Used != 1 || row.Retry.Limit != 1 || !row.Retry.Pending {
		t.Fatalf("a new route for the same alias renewed recovery: calls=%d status=%s err=%v read=%v", next.requests, result.Status, err, readErr)
	}
	opts.ModelRef = bindRef(e, "b63", next)
	result, err = e.RunAgent(ctx, h.ID, opts)
	if err == nil || result.Status != "interrupted" || next.requests != 0 || len(envelopeRows(t, e, h.ID)) != 2 {
		t.Fatalf("same-contract Resume issued a free request: calls=%d envelopes=%d status=%s err=%v",
			next.requests, len(envelopeRows(t, e, h.ID)), result.Status, err)
	}
}

func TestLongRetryAfterSurvivesEngineReopen(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	e := openEngineAt(t, root)
	h, err := e.NewSession(ctx, SessionOptions{Goal: "respect the upstream wait"})
	if err != nil {
		t.Fatal(err)
	}
	first := failing(&protocol.ProviderError{Class: protocol.ClassAvailability, Status: 429, Reason: protocol.ReasonRateLimited, RetryAfter: 10 * time.Minute})
	ref := bindRef(e, "b62", first)
	opts := AgentOptions{ModelRef: ref, Retry: &config.Retry{MaxRetries: 1, BaseDelayMs: 1, MaxDelayMs: 1}}
	result, err := e.RunAgent(ctx, h.ID, opts)
	var stop *agent.RecoveryError
	if !errors.As(err, &stop) || stop.Stop != agent.RecoveryStopLongWait || first.n != 1 || result.Status != "interrupted" {
		t.Fatalf("setup: calls=%d status=%s err=%v", first.n, result.Status, err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	// A different upstream for this alias cannot erase a provider cooldown.
	useGlobalConfig(t, strings.Replace(boundCatalog("test/b62"), "/v1", "/new-channel/v1", 1))
	e = openEngineAt(t, root)
	healthy := &executionRetryProvider{}
	bindRef(e, "b62", healthy)
	result, err = e.RunAgent(ctx, h.ID, opts)
	if !errors.As(err, &stop) || stop.Stop != agent.RecoveryStopLongWait || healthy.requests != 0 || result.Status != "interrupted" || len(envelopeRows(t, e, h.ID)) != 1 {
		t.Fatalf("reopen bypassed 429: calls=%d status=%s err=%v", healthy.requests, result.Status, err)
	}
	opts.ModelRef = bindRef(e, "b63", healthy)
	result, err = e.RunAgent(ctx, h.ID, opts)
	row, readErr := e.store.Get(ctx, h.ID)
	if err != nil || readErr != nil || result.Status != "completed" || healthy.requests != 1 || len(envelopeRows(t, e, h.ID)) != 2 ||
		row.Retry == nil || row.Retry.Used != 1 || row.Retry.Pending || time.Until(row.Retry.NotBefore[ref]) < 5*time.Minute {
		t.Fatalf("remaining recovery: calls=%d status=%s contract=%+v err=%v read=%v", healthy.requests, result.Status, row.Retry, err, readErr)
	}
	opts.Input = "a new turn after completion"
	result, err = e.RunAgent(ctx, h.ID, opts)
	row, readErr = e.store.Get(ctx, h.ID)
	if err != nil || readErr != nil || result.Status != "completed" || healthy.requests != 2 || row.Retry == nil || row.Retry.Used != 0 || time.Until(row.Retry.NotBefore[ref]) < 5*time.Minute {
		t.Fatalf("new turn lost its fresh allowance or erased the peer cooldown: %+v %v %v", row.Retry, err, readErr)
	}
}

func TestRetryContractBindsOptionsToWireRoute(t *testing.T) {
	for _, reason := range []protocol.Reason{protocol.ReasonServiceTierUnsupported, protocol.ReasonCacheUnsupported, protocol.ReasonRetentionUnsupported} {
		t.Run(string(reason), func(t *testing.T) {
			configure := func(channel, wire string) {
				useGlobalConfig(t, fmt.Sprintf(`{"model":"test/a","providers":{"test":{"package":"openai-responses","settings":{
					"baseURL":"https://gateway.invalid/%s/v1/?key=secret-marker","serviceTier":"priority","promptCache":"24h"},
					"models":{"a":{"modelID":%q},"alias":{"modelID":%q}}}}}`, channel, wire, wire))
			}
			configure("original", "upstream")
			ctx, root := t.Context(), t.TempDir()
			e := openEngineAt(t, root)
			h := newTestSession(t, e, "keep only explicit route evidence")
			var affinity string
			check := func(req protocol.ProviderRequest, refused bool) {
				t.Helper()
				if affinity == "" {
					affinity = req.CacheAffinity
				}
				wantTier := "priority"
				if refused && reason == protocol.ReasonServiceTierUnsupported {
					wantTier = ""
				}
				if affinity == "" || req.CacheAffinity != affinity || req.DisablePromptCache || req.ServiceTier != wantTier ||
					req.CacheAffinityOnly != (refused && reason == protocol.ReasonCacheUnsupported) || req.OmitCacheRetention != (refused && reason == protocol.ReasonRetentionUnsupported) {
					t.Errorf("wrong route adaptation: refused=%t tier=%q cacheOnly=%t omitRetention=%t", refused, req.ServiceTier, req.CacheAffinityOnly, req.OmitCacheRetention)
				}
			}
			first := &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				check(req, n != 1)
				if n == 1 {
					return protocol.ProviderResponse{}, &protocol.ProviderError{Status: 400, Class: protocol.ClassBadRequest, Reason: reason}
				}
				return finalResponse("ok"), nil
			}}
			bindRef(e, "upstream", first)
			if got := run(t, e, h.ID, AgentOptions{Interactive: true}); got.Final != "ok" || first.n != 2 {
				t.Fatalf("initial adaptation failed: status=%s calls=%d", got.Status, first.n)
			}
			row, err := e.store.Get(ctx, h.ID)
			if err != nil || row.Retry == nil || len(row.Retry.Refusals) != 1 || row.Retry.Used != 0 || row.Retry.Pending {
				t.Fatalf("option settlement touched allowance or lost evidence: %v", err)
			}
			raw, err := json.Marshal(row.Retry)
			if err != nil || strings.Contains(string(raw), "gateway.invalid") || strings.Contains(string(raw), "secret-marker") || strings.Contains(string(raw), affinity) {
				t.Fatal("retry evidence contains raw upstream or routing information")
			}
			if err := e.Close(); err != nil {
				t.Fatal(err)
			}
			e = openEngineAt(t, root)
			for _, turn := range []struct {
				channel, wire string
				ref           config.ModelRef
				refused       bool
			}{
				{"new", "upstream", "test/a", false},
				{"original", "different", "test/a", false},
				{"original", "upstream", "test/alias", true},
			} {
				configure(turn.channel, turn.wire)
				p := &exitProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					check(req, turn.refused)
					return finalResponse("ok"), nil
				}}
				bindRef(e, turn.wire, p)
				if got := run(t, e, h.ID, AgentOptions{Input: "continue", ModelRef: turn.ref, ManualModel: true, Interactive: true}); got.Final != "ok" || p.n != 1 {
					t.Fatalf("route change: status=%s calls=%d", got.Status, p.n)
				}
			}
		})
	}
}

func TestRetryContractKeepsCacheOptOutAcrossReopen(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	e := openEngineAt(t, root)
	h, err := e.NewSession(ctx, SessionOptions{Goal: "independently bound protocol negotiation"})
	if err != nil {
		t.Fatal(err)
	}
	var key string
	first := &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 && !req.DisablePromptCache && !req.CacheAffinityOnly {
			key = req.CacheAffinity
			return protocol.ProviderResponse{}, &protocol.ProviderError{Class: protocol.ClassBadRequest, Status: 400, Reason: protocol.ReasonCacheUnsupported}
		}
		if n == 2 && req.CacheAffinityOnly && req.CacheAffinity == key && key != "" {
			return toolCallResponse("once", "list_dir", `{"path":"."}`), nil
		}
		t.Fatalf("unexpected request %d routing only=%v", n, req.CacheAffinityOnly)
		return protocol.ProviderResponse{}, nil
	}}
	opts := AgentOptions{ModelRef: bindRef(e, "b62", first), MaxSteps: 1}
	result, err := e.RunAgent(ctx, h.ID, opts)
	if result.Status != "interrupted" || first.n != 2 {
		t.Fatalf("setup calls=%d status=%s err=%v", first.n, result.Status, err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	e = openEngineAt(t, root)
	second := &exitProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if !req.CacheAffinityOnly || req.DisablePromptCache || req.CacheAffinity != key {
			t.Error("reopened run lost session affinity or negotiated the unsupported field again")
		}
		return finalResponse("done"), nil
	}}
	bindRef(e, "b62", second)
	result, err = e.RunAgent(ctx, h.ID, opts)
	if err != nil || result.Status != "completed" || second.n != 1 || len(envelopeRows(t, e, h.ID)) != 3 {
		t.Fatalf("resume: calls=%d status=%s err=%v", second.n, result.Status, err)
	}
}
