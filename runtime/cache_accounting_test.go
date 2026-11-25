package runtime

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestStage2SessionUsagePreservesInputCoverage(t *testing.T) {
	want := protocol.Usage{
		Requests: 3, PromptTokens: 10, CompletionTokens: 2, TotalTokens: 12,
		InputUsage: &protocol.InputUsage{
			Ordinary:           protocol.TokenBucket{Tokens: 2, Known: 1},
			Read:               protocol.TokenBucket{Tokens: 8, Known: 1},
			WriteNotApplicable: 1, CompleteInputs: 1, CompleteOutputs: 1,
			ReadCoveredInput: 10, ReadCoveredTokens: 8,
		},
	}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	got := sessionUsage(session.Session{Usage: raw})
	if got == nil || got.Requests != want.Requests || got.InputUsage == nil ||
		got.InputUsage.ReadCoveredInput != 10 || got.InputUsage.Read.Tokens != 8 {
		t.Fatalf("hub usage=%+v", got)
	}
}

func TestStage2ProviderReviewerReturnsCacheCostEstimate(t *testing.T) {
	useGlobalConfig(t, `{"providers":{"test":{"package":"openai-compatible","models":{"cache":{"cost":{"input":1,"output":3}}}}}}`)
	engine := openTestEngine(t)
	usage := protocol.Usage{
		PromptTokens: 10, CompletionTokens: 2, TotalTokens: 12,
		InputUsage: &protocol.InputUsage{
			Ordinary:           protocol.TokenBucket{Tokens: 2, Known: 1},
			Read:               protocol.TokenBucket{Tokens: 8, Known: 1},
			WriteNotApplicable: 1, CompleteOutputs: 1,
		},
	}
	p := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		return protocol.ProviderResponse{Message: protocol.Message{Content: `{"passed":true,"findings":[]}`}, Usage: usage}, nil
	}}
	id := newParentSession(t, engine, completingProvider("unused"))
	ref := bindRef(engine, "cache", p)
	reviewer := providerReviewer{engine: engine, sessionID: id, model: ref}
	req := verify.ReviewRequest{SessionID: id, Goal: "check usage", Final: "done"}
	input := reviewInputEstimate(req)
	if admission := reviewer.ReviewBudget(context.Background(), req); admission.InputTokens != input {
		t.Fatalf("review admission input=%d, estimate=%d", admission.InputTokens, input)
	}
	cfg, err := config.Load(engine.workspace)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := cfg.Resolve(ref)
	if err != nil {
		t.Fatal(err)
	}
	wantCost, wantExact := resolved.Cost.PriceUsage(usage, input, 0)
	got, err := reviewer.Review(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got.CostKnown != wantExact || got.CostUSD != wantCost || got.CostKnown ||
		got.CostUSD <= 0 || !got.CostUnpriced || got.Usage.TotalTokens != 12 {
		t.Fatalf("review estimate=%+v", got)
	}
}
