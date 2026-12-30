package runtime

import (
	"context"
	"errors"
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
	e = openEngineAt(t, root)
	next := &executionRetryProvider{}
	opts.ModelRef = bindRef(e, "b63", next)
	opts.Retry.MaxRetries = 6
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
