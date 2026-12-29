package runtime

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/internal/window"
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

// The session total already includes the discarded reply. Only the answered
// projection belongs in agent_steps, and the summary has its own cost ledger.
func TestRequestUsageReconcilesLiveAndDurableAttempts(t *testing.T) {
	useGlobalConfig(t, `{"roles":{"default":"test/a","smol":"test/b"},"title":{"enabled":false},"compaction":{"keepRecentTokens":2000},"providers":{"test":{"settings":{"baseURL":"http://localhost:9"},"models":{"a":{"limit":{"context":64000,"output":2048}},"b":{}}}}}`)
	ctx := t.Context()
	e := openTestEngine(t)
	h := newTestSession(t, e, "reconcile all deliveries")
	live, stop := e.events.subscribeSession(256, h.ID)
	defer stop()
	summary := protocol.Usage{PromptTokens: 100, CompletionTokens: 6, TotalTokens: 106}
	discard := protocol.Usage{PromptTokens: 7, CompletionTokens: 2, TotalTokens: 9,
		InputUsage:  &protocol.InputUsage{Read: protocol.TokenBucket{Invalid: 1}, CompleteOutputs: 1},
		OutputUsage: &protocol.OutputUsage{Reasoning: protocol.TokenBucket{Invalid: 1}}}
	accepted := protocol.Usage{PromptTokens: 14, CompletionTokens: 5, TotalTokens: 19,
		InputUsage: &protocol.InputUsage{
			Ordinary: protocol.TokenBucket{Tokens: 4, Known: 1, Derived: 1}, Read: protocol.TokenBucket{Tokens: 10, Known: 1},
			WriteNotApplicable: 1, CompleteInputs: 1, CompleteOutputs: 1, ReportedTotals: 1,
			RawWireTotal: protocol.TokenBucket{Tokens: 19, Known: 1}, ReadCoveredInput: 14, ReadCoveredTokens: 10,
		}, OutputUsage: &protocol.OutputUsage{Reasoning: protocol.TokenBucket{Tokens: 3, Known: 1}}}
	bindRef(e, "b", &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		r := finalResponse(`{"goal":"G","decisions":"retain endpoint","changes":"api.go","pending":"review"}`)
		r.Usage = summary
		return r, nil
	}})
	compactHistory(t, e, h.ID, 28)
	if report, err := e.CompactContextWith(ctx, h.ID, "test/a", "summary", ""); err != nil || report.Method != "summary" {
		t.Fatalf("summary: %+v, %v", report, err)
	}
	// Keep older complete groups available for a genuine capacity reduction.
	compactHistory(t, e, h.ID, 6)
	bindRef(e, "a", &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		r := finalResponse("done")
		r.Echo = protocol.NewEcho("test", []byte("PRIVATE-ECHO"), 3)
		switch n {
		case 1:
			r.Message.Content, r.Usage.TotalTokens = "PRIVATE-REJECTED", 100000
			return r, classed(protocol.ClassCapacity)
		case 2:
			req.OnDelta(protocol.StreamDelta{Thought: "PRIVATE-DISCARDED"})
			r.Message.Content, r.Usage = " ", discard
		case 3:
			r.Usage = accepted
		case 4:
			// No usage report, not a known zero.
		case 5:
			return protocol.ProviderResponse{}, &protocol.ProviderError{Class: protocol.ClassBadRequest, PreSend: true}
		default:
			t.Errorf("unexpected provider attempt %d", n)
		}
		return r, nil
	}})
	var result AgentResult
	for _, input := range []string{"continue", "next"} {
		var err error
		result, err = e.RunAgent(ctx, h.ID, AgentOptions{Input: input, Interactive: true, MaxSteps: 3})
		if err != nil || result.Status != "completed" {
			t.Fatalf("run: %+v, %v", result, err)
		}
	}
	refused, err := e.RunAgent(ctx, h.ID, AgentOptions{Input: "refused", Interactive: true, MaxSteps: 3})
	if err == nil || refused.Spend.ModelRequests != 0 || !reflect.DeepEqual(refused.Usage, result.Usage) {
		t.Fatalf("pre-send refusal changed usage: %+v, %v", refused, err)
	}
	envs := envelopeRows(t, e, h.ID)
	// A capacity retry can legitimately compact again. Reconcile every
	// envelope, including the run-owned summary as well as the manual one.
	var main []int
	for i, env := range envs {
		if env.Purpose == session.PurposeMain {
			main = append(main, i)
		} else if env.Purpose != session.PurposeCompaction || env.State != "answered" {
			t.Fatalf("unexpected auxiliary admission: %+v", env)
		}
	}
	if len(main) != 5 || main[0] != 1 ||
		envs[main[0]].State != "unknown" || envs[main[0]].Reason.String != "capacity_rejected" ||
		envs[main[1]].State != "unknown" || envs[main[1]].Reason.String != "empty_response" ||
		envs[main[2]].State != "answered" || envs[main[3]].State != "answered" || envs[main[4]].State != "failed" {
		t.Fatalf("unexpected admissions: %+v", envs)
	}
	page, err := e.QueryRuntimeEvents(ctx, RuntimeEventQuery{SessionID: h.ID})
	if err != nil || page.HasMore {
		t.Fatalf("event history incomplete: %v", err)
	}
	var observed []Event
	for len(live) > 0 {
		observed = append(observed, <-live)
	}
	unavailable := protocol.Usage{}
	want := make([]*protocol.Usage, len(envs))
	for i := range want {
		want[i] = &summary
	}
	want[main[0]], want[main[1]], want[main[2]], want[main[3]], want[main[4]] = nil, &discard, &accepted, &unavailable, nil
	for _, events := range [][]Event{observed, page.Events} {
		var total protocol.Usage
		n := 0
		for _, ev := range events {
			if ev.Type != "llm.complete" && ev.Type != "window.capacity_retry" && ev.Type != "provider.failover" {
				continue
			}
			var data struct {
				SessionID, RunID, RequestID, Purpose, Discarded string
				Step, Attempt                                   *int
				PreSend                                         bool
				Usage                                           *protocol.Usage
			}
			decodeJSON(t, ev.Data, &data)
			if n >= len(envs) || strings.Contains(string(ev.Data), "PRIVATE-") {
				t.Fatalf("unexpected event: %s", ev.Data)
			}
			env := envs[n]
			if data.SessionID != h.ID || ev.SessionID != h.ID || data.RunID != env.RunID || ev.RunID != env.RunID ||
				data.RequestID != env.ID || ev.CorrelationID != env.ID || ev.CausationID != env.ID || data.Purpose != env.Purpose ||
				data.Step == nil || *data.Step != env.Step || data.Attempt == nil || *data.Attempt != env.Attempt ||
				(ev.Type == "window.capacity_retry") != (n == main[0]) || (data.Discarded == "empty_response") != (n == main[1]) ||
				(ev.Type == "provider.failover") != (n == main[4]) || data.PreSend != (env.State == "failed") ||
				!reflect.DeepEqual(data.Usage, want[n]) {
				t.Fatalf("event %d does not match envelope %+v: %s", n, env, ev.Data)
			}
			if data.Purpose == session.PurposeMain && !data.PreSend {
				total.Requests++
				if data.Usage != nil {
					total.AccumulateTokens(*data.Usage)
				}
			}
			n++
		}
		if n != len(envs) || total.Requests != 4 || total.TotalTokens != 28 || !reflect.DeepEqual(total, result.Usage) {
			t.Fatalf("receipts=%d, main=%+v, session=%+v", n, total, result.Usage)
		}
	}
	entries := steps(t, e, h.ID)
	verifyTrace(t, entries)
	if len(entries) != 2 {
		t.Fatalf("non-answers persisted as steps: %d", len(entries))
	}
	for i, entry := range entries {
		var step struct {
			protocol.Usage
			Projection struct{ RequestID string }
		}
		decodeJSON(t, entry.raw, &step)
		n := main[i+2]
		if step.Projection.RequestID != envs[n].ID || !reflect.DeepEqual(step.Usage, *want[n]) || strings.Contains(string(entry.raw), "PRIVATE-") {
			t.Fatalf("non-answer or misattributed step: %s", entry.raw)
		}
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
	var input int
	p := &exitProvider{fn: func(_ context.Context, _ int, request protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		input = window.Estimate(request.Messages)
		return protocol.ProviderResponse{Message: protocol.Message{Content: `{"passed":true,"findings":[]}`}, Usage: usage}, nil
	}}
	id := newParentSession(t, engine, completingProvider("unused"))
	ref := bindRef(engine, "cache", p)
	reviewer := providerReviewer{engine: engine, sessionID: id, model: ref}
	req := verify.ReviewRequest{SessionID: id, Goal: "check usage", Final: "done"}
	admission := reviewer.ReviewBudget(t.Context(), req)
	cfg, err := config.Load(engine.workspace)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := cfg.Resolve(ref)
	if err != nil {
		t.Fatal(err)
	}
	got, err := admission.Send(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if input == 0 || admission.InputTokens != input {
		t.Fatalf("review admission input=%d, estimate=%d", admission.InputTokens, input)
	}
	wantCost, wantExact := resolved.Cost.PriceUsage(usage, input, 0)
	if got.CostKnown != wantExact || got.CostUSD != wantCost || got.CostKnown ||
		got.CostUSD <= 0 || !got.CostUnpriced || got.Usage.TotalTokens != 12 {
		t.Fatalf("review estimate=%+v", got)
	}
}
