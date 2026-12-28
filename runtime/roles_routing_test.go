package runtime

import (
	"context"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestProviderPriorityDoesNotFollowRoleFailover(t *testing.T) {
	useGlobalConfig(t, `{"roles":{"default":["responses/gpt","chat/flash","messages/opus"]},"providers":{
		"responses":{"package":"openai-responses","settings":{"baseURL":"http://localhost:9","serviceTier":"priority"},"models":{"gpt":{}}},
		"chat":{"package":"openai-compatible","settings":{"baseURL":"http://localhost:9","promptCache":"5m"},"models":{"flash":{"modelID":"combo/deepseek-v4.1-flash"}}},
		"messages":{"package":"anthropic-messages","settings":{"baseURL":"http://localhost:9"},"models":{"opus":{}}}}}`)
	e := openTestEngine(t)
	var calls int
	for i, id := range []string{"gpt", "combo/deepseek-v4.1-flash", "opus"} {
		bindRef(e, id, &exitProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			if calls != i || req.ServiceTier != []string{"priority", "", ""}[i] {
				t.Errorf("attempt %d reached %s with tier %q", calls, id, req.ServiceTier)
			}
			calls++
			if i < 2 {
				return protocol.ProviderResponse{}, classed(protocol.ClassAvailability)
			}
			return finalResponse("done"), nil
		}})
	}
	h := newTestSession(t, e, "try the next provider")
	if res := run(t, e, h.ID, AgentOptions{Interactive: true}); res.Final != "done" || calls != 3 {
		t.Fatalf("failover: %s, calls=%d", res.Status, calls)
	}
}

func TestRoleRouteManualIsolationAndTierMemory(t *testing.T) {
	useGlobalConfig(t, `{"roles":{"default":["test/a:low","test/b:high"]},"providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1","serviceTier":"priority"},"models":{"a":{},"b":{"reasoning":{"format":"reasoning-effort","efforts":["low","high"]}}}}}}`)
	e := openTestEngine(t)
	p := &answering{final: "ok"}
	bindRef(e, "a", failing(classed(protocol.ClassAvailability)))
	bindRef(e, "b", p)
	manual := newTestSession(t, e, "manual")
	result := run(t, e, manual.ID, AgentOptions{ManualModel: true, ModelRef: "test/a", Interactive: true, Budget: &config.Budget{MaxModelRequests: 1}})
	if result.Final == "ok" || p.calls.Load() != 0 {
		t.Fatalf("manual route leaked: %+v", result)
	}
	cfg, err := config.Load(e.workspace)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := resolveModelPlan(cfg, startRequest{model: "test/a", manual: true, defaultAgent: "agent"})
	if err != nil || len(plan.candidates) != 1 || len(plan.failover) != 0 {
		t.Fatalf("manual candidate selection: %+v err %v", plan, err)
	}
	role := newTestSession(t, e, "automatic")
	if result := run(t, e, role.ID, AgentOptions{Interactive: true}); result.Final != "ok" {
		t.Fatalf("role: %+v", result)
	}
	if req := p.last.Load().(protocol.ProviderRequest); req.ReasoningEffort != "high" || req.ServiceTier != "priority" {
		t.Fatalf("effort %q tier %q", req.ReasoningEffort, req.ServiceTier)
	}
	var sent []string
	bindRef(e, "b", &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		sent = append(sent, req.ServiceTier)
		if n == 1 {
			return protocol.ProviderResponse{}, &protocol.ProviderError{Status: 400, Class: protocol.ClassBadRequest, Reason: protocol.ReasonServiceTierUnsupported}
		}
		return protocol.ProviderResponse{Message: protocol.Message{Content: "ok"}, FinishReason: "stop"}, nil
	}})
	for _, input := range []string{"second", "third"} {
		res := run(t, e, role.ID, AgentOptions{ModelRef: "test/b", ManualModel: true, Input: input, Interactive: true})
		if res.Final != "ok" {
			t.Fatalf("tier retry: %+v", res)
		}
	}
	if len(sent) != 3 || sent[0] != "priority" || sent[1] != "" || sent[2] != "" {
		t.Fatalf("tier history: %q", sent)
	}
	for _, tier := range []string{"flex", "priority"} {
		res := run(t, e, role.ID, AgentOptions{ModelRef: "test/b", ManualModel: true, Input: "switch tier", Interactive: true, ServiceTier: tier})
		if res.Final != "ok" {
			t.Fatalf("switch tier: %+v", res)
		}
	}
	if len(sent) != 5 || sent[3] != "flex" || sent[4] != "" {
		t.Fatalf("a refusal must follow the tier across turns: %q", sent)
	}
}
