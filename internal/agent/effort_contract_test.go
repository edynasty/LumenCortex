package agent

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

type encodedFixture struct {
	*funcProvider
	keys map[string]string
}

func (f encodedFixture) EffortEncoding(level string) string { return f.keys[level] }

func TestExplicitEffortUsesOnlyFaithfulCandidates(t *testing.T) {
	const a, b, c config.ModelRef = "p/first", "p/other-encoding", "p/equivalent"
	for _, scenario := range []string{"no declaration", "no encoder", "no faithful encoding", "availability failover"} {
		t.Run(scenario, func(t *testing.T) {
			s := newState("locked")
			var calls []config.ModelRef
			model := func(ref config.ModelRef, key string) Model {
				p := &funcProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					calls = append(calls, ref)
					if req.ReasoningEffort != "high" {
						t.Errorf("sent effort %q, want high", req.ReasoningEffort)
					}
					if ref == a {
						return protocol.ProviderResponse{}, &protocol.ProviderError{Class: protocol.ClassAvailability, Err: errors.New("offline fixture")}
					}
					return answer("done"), nil
				}}
				m := testModel(ref, encodedFixture{p, map[string]string{"high": key}})
				m.Efforts = []config.Effort{config.EffortHigh}
				if ref == a {
					switch scenario {
					case "no declaration":
						m.Efforts = nil
					case "no encoder":
						m.Client = p
					}
				}
				return m
			}
			key := "named:high"
			if scenario == "no faithful encoding" {
				key = ""
			}
			models := map[config.ModelRef]Model{a: model(a, key), b: model(b, "budget:8192"), c: model(c, "named:high")}
			r, err := (&Loop{Models: models, Store: s, Tools: okTools()}).Run(context.Background(), "locked",
				Options{Session: a, Failover: []config.ModelRef{b, c}, Effort: config.EffortHigh, MaxSteps: 2})
			if scenario != "availability failover" {
				if err == nil || s.cause["kind"] != KindProviderBadRequest || len(calls) != 0 || len(s.requests) != 0 || r.Usage.Requests != 0 || r.Spend.ModelRequests != 0 {
					t.Fatalf("unsupported lock: calls=%v envelopes=%d result=%+v cause=%v err=%v", calls, len(s.requests), r, s.cause, err)
				}
				return
			}
			if err != nil || r.Final != "done" || len(calls) != 2 || calls[0] != a || calls[1] != c || len(s.requests) != 2 {
				t.Fatalf("locked failover: calls=%v envelopes=%d result=%+v err=%v", calls, len(s.requests), r, err)
			}
			if len(s.steps) != 1 {
				t.Fatalf("got %d step receipts, want one", len(s.steps))
			}
			for _, env := range s.requests {
				if e := env.Effort; e == nil || e.Requested != "high" || e.Effective != "high" || e.Encoding != "named:high" || e.Source != "override" {
					t.Fatalf("admission evidence for %s: %+v", env.RequestID, e)
				}
			}
			for _, step := range s.steps {
				raw, err := json.Marshal(step)
				if err != nil {
					t.Fatal(err)
				}
				if err := VerifyStep(raw); err != nil {
					t.Fatalf("failover receipt: %v", err)
				}
			}
		})
	}
}

func TestHistoricalEffortReplayDoesNotAuthorizeLivePromotion(t *testing.T) {
	levels := []config.Effort{"low", "max"}
	old := newDecision(DecisionEffort, RuleEffortDefault, effortInputs{Default: "high", Efforts: levels, Ceiling: "high"}, effortOutput{Requested: "high", Sent: "max"})
	if err := ReplayDecision(old); err != nil {
		t.Fatalf("historical upward fit: %v", err)
	}
	sent, live := EffortDecision("high", "", 0, levels, "high")
	if sent != "low" || ReplayDecision(live) != nil {
		t.Fatalf("new run exceeded its requested level or did not replay: %s (%s)", sent, live.Output)
	}
	live.Output = old.Output
	if ReplayDecision(live) == nil {
		t.Fatal("a new decision accepted the historical promotion")
	}
}
