package agent

import (
	"context"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

func runCacheFallbackTest(t *testing.T, ctx context.Context, provider protocol.Provider, opts Options, price *config.Cost) (Result, error, *memoryStore) {
	t.Helper()
	store := newState("cache-fallback")
	model := testModel(testRef, provider)
	model.Price = price
	if opts.MaxSteps == 0 {
		opts.MaxSteps = 3
	}
	opts.Session = testRef
	opts.RunID = "cache-fallback-run"
	result, err := (&Loop{
		Models: map[config.ModelRef]Model{testRef: model},
		Store:  store,
		Tools:  fakeTools{},
	}).Run(ctx, store.state.ID, opts)
	return result, err, store
}

func TestStage2CacheFallbackRetriesSameCandidateWithFreshAdmission(t *testing.T) {
	var seen []protocol.ProviderRequest
	provider := &funcProvider{fn: func(_ context.Context, call int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		seen = append(seen, req)
		if call == 1 {
			return protocol.ProviderResponse{}, &protocol.ProviderError{
				Class: protocol.ClassBadRequest, Status: 400, Reason: protocol.ReasonCacheUnsupported,
			}
		}
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "done"}}, nil
	}}
	result, err, store := runCacheFallbackTest(t, context.Background(), provider, Options{
		Recovery: Recovery{BaseDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxRetries: 1},
		Budget:   config.Budget{MaxModelRequests: 2},
	}, &config.Cost{Input: 1, Output: 1})
	if err != nil || result.Status != StatusCompleted || len(seen) != 2 {
		t.Fatalf("result=%+v err=%v calls=%d", result, err, len(seen))
	}
	if seen[0].CacheAffinityOnly || !seen[1].CacheAffinityOnly || seen[1].DisablePromptCache ||
		seen[0].CacheAffinity == "" || seen[1].CacheAffinity != seen[0].CacheAffinity {
		t.Fatal("body-field rejection did not preserve session routing")
	}
	if store.admissions != 2 || len(store.requests) != 2 ||
		store.requests[0].RequestID == store.requests[1].RequestID ||
		store.requests[0].Attempt != 0 || store.requests[1].Attempt != 1 {
		t.Fatalf("request admissions=%+v", store.requests)
	}
}

func TestStage2CacheFallbackHonorsRetryAndRequestLimits(t *testing.T) {
	t.Run("retry-disabled", func(t *testing.T) {
		provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			return protocol.ProviderResponse{}, &protocol.ProviderError{
				Class: protocol.ClassBadRequest, Status: 400, Reason: protocol.ReasonCacheUnsupported,
			}
		}}
		_, err, store := runCacheFallbackTest(t, context.Background(), provider, Options{}, &config.Cost{Input: 1, Output: 1})
		if err == nil || provider.n != 2 || store.admissions != 2 {
			t.Fatalf("retry-disabled calls=%d admissions=%d err=%v, want the first rejection and one protocol adaptation", provider.n, store.admissions, err)
		}
	})
	t.Run("request-budget", func(t *testing.T) {
		provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			return protocol.ProviderResponse{}, &protocol.ProviderError{
				Class: protocol.ClassBadRequest, Status: 400, Reason: protocol.ReasonCacheUnsupported,
			}
		}}
		_, err, store := runCacheFallbackTest(t, context.Background(), provider, Options{
			Recovery: Recovery{BaseDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxRetries: 1},
			Budget:   config.Budget{MaxModelRequests: 1},
		}, &config.Cost{Input: 1, Output: 1})
		if err == nil || provider.n != 1 || store.admissions != 1 {
			t.Fatalf("request-budget calls=%d admissions=%d err=%v", provider.n, store.admissions, err)
		}
	})
}

func TestStage2CacheFallbackStopsAfterRetryAndForOrdinaryBadRequest(t *testing.T) {
	t.Run("later-bare-rejection", func(t *testing.T) {
		var seen []protocol.ProviderRequest
		provider := &funcProvider{fn: func(_ context.Context, call int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			seen = append(seen, req)
			return protocol.ProviderResponse{}, &protocol.ProviderError{
				Class: protocol.ClassBadRequest, Status: 400, Reason: protocol.ReasonCacheUnsupported,
			}
		}}
		_, err, store := runCacheFallbackTest(t, context.Background(), provider, Options{
			Recovery: Recovery{BaseDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxRetries: 3},
			Budget:   config.Budget{MaxModelRequests: 3},
		}, &config.Cost{Input: 1, Output: 1})
		if err == nil || len(seen) != 2 || store.admissions != 2 ||
			seen[0].CacheAffinityOnly || !seen[1].CacheAffinityOnly {
			t.Fatalf("requests=%+v admissions=%d err=%v", seen, store.admissions, err)
		}
	})
	t.Run("ordinary-bad-request", func(t *testing.T) {
		provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			return protocol.ProviderResponse{}, &protocol.ProviderError{Class: protocol.ClassBadRequest, Status: 400}
		}}
		_, err, store := runCacheFallbackTest(t, context.Background(), provider, Options{
			Recovery: Recovery{BaseDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxRetries: 3},
		}, &config.Cost{Input: 1, Output: 1})
		if err == nil || provider.n != 1 || store.admissions != 1 {
			t.Fatalf("ordinary 400 calls=%d admissions=%d err=%v", provider.n, store.admissions, err)
		}
	})
}

func TestStage2CacheFallbackStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var seen int
	provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		seen++
		cancel()
		return protocol.ProviderResponse{}, &protocol.ProviderError{
			Class: protocol.ClassBadRequest, Status: 400, Reason: protocol.ReasonCacheUnsupported,
		}
	}}
	_, err, store := runCacheFallbackTest(t, ctx, provider, Options{
		Recovery: Recovery{BaseDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxRetries: 1},
	}, &config.Cost{Input: 1, Output: 1})
	if err == nil || seen != 1 || store.admissions != 1 {
		t.Fatalf("cancelled calls=%d admissions=%d err=%v", seen, store.admissions, err)
	}
}

func TestStage2CachePolicyOptsOutUnderCostLimitWithoutBothTariffs(t *testing.T) {
	for _, tc := range []struct {
		name string
		cost *config.Cost
		want bool
	}{
		{name: "missing-read-rate", cost: &config.Cost{Input: 1, Output: 1}, want: true},
		{name: "explicit-free-rates", cost: &config.Cost{Input: 1, Output: 1, CacheRead: new(float64), CacheWrite: new(float64)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var disabled bool
			provider := &funcProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				disabled = req.DisablePromptCache
				return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "done"}}, nil
			}}
			result, err, _ := runCacheFallbackTest(t, context.Background(), provider, Options{
				Budget: config.Budget{CostLimitUSD: 1},
			}, tc.cost)
			if err != nil || result.Status != StatusCompleted || disabled != tc.want {
				t.Fatalf("disabled=%v result=%+v err=%v", disabled, result, err)
			}
		})
	}
}
