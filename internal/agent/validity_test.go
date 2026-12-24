package agent

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/internal/validity"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// Send the same long trace with and without observations. A view must not buy room by evicting
// more rows. The previous answer's provider-bound signature must follow its assistant row, not
// the inserted user message, even after a second observation.
func TestValidityHeldWindowControl(t *testing.T) {
	type trace struct {
		requests []protocol.ProviderRequest
		envs     []session.RequestEnvelope
		reads    int
	}
	play := func(long, enabled bool) trace {
		t.Helper()
		store := envStore("cut")
		if long {
			for i := range 100 {
				store.messages = append(store.messages, protocol.Message{Role: "user", Content: fmt.Sprint(i, strings.Repeat("abc ", 100))})
			}
			// Mark the old history read. An all-unread floor would deliberately take the full
			// window instead of exercising the half-budget hold in this control.
			store.messages = append(store.messages, protocol.Message{Role: "assistant", Content: "prior answer"}, protocol.Message{Role: "user", Content: "continue"})
		}
		provider := &scriptedProvider{}
		for i := range 5 {
			id := fmt.Sprint("act", i)
			provider.responses = append(provider.responses, protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{call(id, "apply_patch", `{}`)}}, FinishReason: "tool_calls", Echo: protocol.NewEcho("k", []byte(id), 10).BoundToPrefix()})
		}
		provider.responses = append(provider.responses, answerOf("done"))
		models := testModels(provider)
		m := models[testRef]
		m.Context, m.Output = 14000, 1000
		models[testRef] = m
		loop := Loop{Store: store, Models: models, Tools: fakeTools{}}
		reads := 0
		if enabled {
			loop.ObserveValidity = func(context.Context, string, int64) (validity.Observation, error) {
				reads++
				return validity.Observation{Text: fmt.Sprint("snapshot-", reads), Watch: true}, nil
			}
		}
		if _, err := loop.Run(t.Context(), "cut", Options{Session: testRef, MaxSteps: 7, Interactive: true}); err != nil {
			t.Fatal(err)
		}
		for _, row := range store.messages {
			if strings.HasPrefix(row.Content, "snapshot-") {
				t.Fatal("snapshot persisted as history")
			}
		}
		return trace{provider.seen, store.envelopes(), reads}
	}
	if plain := play(false, true); plain.reads != 0 {
		t.Fatalf("ordinary edits polled the reader %d times", plain.reads)
	}
	base, live := play(true, false), play(true, true)
	if live.reads != 2 || len(live.requests) != 6 || len(base.requests) != 6 || *live.envs[0].FirstSeq == 0 {
		t.Fatalf("held reads=%d requests=%d/%d", live.reads, len(live.requests), len(base.requests))
	}
	var extra int
	for i, req := range live.requests {
		e, b := live.envs[i], base.envs[i]
		if *e.FirstSeq != *b.FirstSeq || *e.LastSeq != *b.LastSeq || *e.FirstSeq != *live.envs[0].FirstSeq {
			t.Fatalf("step %d: physical window moved", i)
		}
		var physical []protocol.Message
		for k, m := range req.Messages {
			if strings.HasPrefix(m.Content, "snapshot-") {
				extra += window.Estimate(m)
				if len(req.Echo) > 0 && !req.Echo[k].IsZero() {
					t.Fatalf("echo on a view at %d", k)
				}
				continue
			}
			physical = append(physical, m)
			if len(m.ToolCalls) != 0 && (len(req.Echo) != len(req.Messages) || !req.Echo[k].PrefixBound()) {
				t.Fatalf("step %d: lost signed echo at %d", i, k)
			}
		}
		if !reflect.DeepEqual(physical, base.requests[i].Messages) || len(req.Messages)-len(physical) != min(i+1, 2) {
			t.Fatalf("step %d: control diverged or snapshot missing", i)
		}
		if i > 0 {
			prev := live.requests[i-1].Messages
			if !reflect.DeepEqual(req.Messages[:len(prev)], prev) {
				t.Fatalf("step %d rewrote a sent prefix", i)
			}
		}
	}
	t.Logf("%d held requests, %d reader calls, %d extra estimated input tokens across requests, 0 additional evictions", len(live.requests), live.reads, extra)
}

func TestValidityRevisesHeldFindings(t *testing.T) {
	for _, tc := range []struct {
		name string
		call protocol.ToolCall
	}{
		{"replace", call("act", "note_write", `{"id":"n1","text":"corrected"}`)},
		{"remove", call("act", "note_remove", `{"id":"n1"}`)},
		{"cell", call("act", "eval_go", `{}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := envStore("revision")
			if _, err := store.ts.WriteNote("", "original", nil, time.Now()); err != nil {
				t.Fatal(err)
			}
			provider := &scriptedProvider{responses: []protocol.ProviderResponse{toolStep(tc.call), answer("done")}}
			tools := &catalogToolsFake{entries: []toolset.CatalogTool{{Spec: protocol.ToolSpec{Name: "eval_go"}}}, execFn: func(context.Context, string, map[string]any) (protocol.ToolResult, error) {
				return protocol.ToolResult{OK: true, MutatesWorkspace: true, Content: "cell ran"}, nil
			}}
			reads := 0
			loop := Loop{Store: store, Models: testModels(provider), Tools: tools, ObserveValidity: func(context.Context, string, int64) (validity.Observation, error) {
				reads++
				if reads == 1 {
					return validity.Observation{Text: "stale note:n1", Refs: []string{"v:note:n1"}, Watch: tc.name == "cell"}, nil
				}
				return validity.Observation{}, nil
			}}
			if _, err := loop.Run(t.Context(), "revision", Options{Session: testRef, Resumed: true, MaxSteps: 2, Interactive: true}); err != nil {
				t.Fatal(err)
			}
			last := provider.seen[1].Messages
			if reads != 2 || !strings.Contains(last[len(last)-1].Content, "snapshots retired") {
				t.Fatalf("%d reads; last message: %+v", reads, last[len(last)-1])
			}
		})
	}
}

func TestValidityOldVerificationDoesNotPollOnBlockedProposals(t *testing.T) {
	store := envStore("blocked")
	store.seed(t, nil, []byte(`{"workUnits":[{"id":"open","goal":"still needed"}]}`))
	store.ts.Verification = &taskstate.VerificationRecord{}
	p := &scriptedProvider{responses: []protocol.ProviderResponse{answer("done"), answer("done"), answer("done")}}
	reads := 0
	loop := Loop{Store: store, Models: testModels(p), Tools: fakeTools{}, ObserveValidity: func(context.Context, string, int64) (validity.Observation, error) {
		reads++
		return validity.Observation{Text: "previous verification"}, nil
	}}
	_, _ = loop.Run(t.Context(), "blocked", Options{Session: testRef, MaxSteps: 3, Resumed: true})
	if len(blockedRows(store)) != 3 || reads != 1 {
		t.Fatalf("%d blocked proposals, %d reads", len(blockedRows(store)), reads)
	}
}

func TestValidityRefreshLeavesLiveCorrectionLast(t *testing.T) {
	store := envStore("gate-view")
	p := &scriptedProvider{responses: []protocol.ProviderResponse{answer("done"), answer("corrected")}}
	verifier := &scriptedVerifier{results: [][]verify.Verdict{
		{{Level: verify.LevelSemantic, Source: verify.SourceIndependent, Check: "units", Status: verify.StatusFailed, Detail: "use metres"}},
		{{Level: verify.LevelSemantic, Source: verify.SourceIndependent, Check: "units", Status: verify.StatusPassed}},
	}}
	loop := Loop{Store: store, Models: testModels(p), Tools: fakeTools{}, Verifier: verifier, ObserveValidity: func(context.Context, string, int64) (validity.Observation, error) {
		return validity.Observation{Text: fmt.Sprint("verdict-", verifier.calls)}, nil
	}}
	if _, err := loop.Run(t.Context(), "gate-view", Options{Session: testRef, Resumed: true, MaxSteps: 2, Verification: VerificationOptions{RequireSemantic: true, MaxRepairs: 2}}); err != nil {
		t.Fatal(err)
	}
	ms := p.seen[1].Messages
	last := ms[len(ms)-1]
	if last.Origin != protocol.OriginCompletionBlocked || !strings.Contains(last.Content, "metres") || ms[len(ms)-2].Content != "verdict-1" || !reflect.DeepEqual(ms[:len(p.seen[0].Messages)], p.seen[0].Messages) {
		t.Fatalf("lost gate instruction, evidence update or prefix: %+v", ms[len(ms)-2:])
	}
}

func TestValidityCapacityRetry(t *testing.T) {
	store := envStore("capacity-view")
	for range 80 {
		store.messages = append(store.messages, protocol.Message{Role: "user", Content: strings.Repeat("abc", 300)})
	}
	calls := 0
	p := &funcProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		calls++
		seen := slices.ContainsFunc(req.Messages, func(m protocol.Message) bool { return m.Content == "observation" })
		if seen != (n == 1) {
			t.Errorf("attempt %d observation=%v", n, seen)
		}
		if n == 1 {
			return protocol.ProviderResponse{}, &protocol.ProviderError{Class: protocol.ClassCapacity, Err: errors.New("capacity")}
		}
		return answerOf("done"), nil
	}}
	models := testModels(p)
	m := models[testRef]
	m.Context, m.Output = 14000, 1000
	models[testRef] = m
	loop := Loop{Models: models, Store: store, Tools: fakeTools{}, ObserveValidity: func(context.Context, string, int64) (validity.Observation, error) {
		return validity.Observation{Text: "observation"}, nil
	}}
	if _, err := loop.Run(t.Context(), "capacity-view", Options{Session: testRef, MaxSteps: 1}); err != nil {
		t.Fatal(err)
	}
	envs := store.envelopes()
	if calls != 2 || len(envs) != 2 || *envs[1].FirstSeq <= *envs[0].FirstSeq || *envs[1].LastSeq != *envs[0].LastSeq {
		t.Fatalf("nonshrinking capacity retry: %+v", envs)
	}
}

type viewRaceStore struct {
	*memoryStore
	rejected int
}

func (s *viewRaceStore) AdmitRequest(ctx context.Context, a session.RequestAdmission) (session.RequestEnvelope, error) {
	if a.ValidityFence != nil {
		s.rejected++
		return session.RequestEnvelope{}, session.ErrValidityChanged
	}
	return s.memoryStore.AdmitRequest(ctx, a)
}

func TestValidityOptionalBeforeAdmission(t *testing.T) {
	for _, mode := range []string{"race", "drift", "budget", "fenced"} {
		t.Run(mode, func(t *testing.T) {
			store := &viewRaceStore{memoryStore: envStore("optional")}
			p := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("done")}}
			calls, boundaries := 0, 0
			loop := Loop{Models: testModels(p), Tools: fakeTools{}, Store: store, DebugBoundary: func(_ context.Context, b DebugBoundary) error {
				if b.Event == "BeforeModelCall" {
					boundaries++
				}
				return nil
			},
				ObserveValidity: func(context.Context, string, int64) (validity.Observation, error) {
					calls++
					o := validity.Observation{Text: "sensitive", Refs: []string{"v:session:child@1"}}
					switch mode {
					case "fenced":
						return o, session.ErrFenced
					case "drift":
						return o, errors.New("sensitive")
					case "budget":
						o.Text = strings.Repeat("sensitive ", 120)
					}
					return o, nil
				}}
			opts := Options{Session: testRef, MaxSteps: 1, Resumed: true, Interactive: true}
			if mode == "budget" {
				opts.Budget.TokenBudget = 4000
				opts.MaxTokens = 3900
				opts.SystemPrompt = "brief"
			}
			_, err := loop.Run(t.Context(), "optional", opts)
			if mode == "fenced" {
				if err == nil || len(p.seen) != 0 {
					t.Fatalf("fenced run sent %d requests: %v", len(p.seen), err)
				}
				return
			}
			if err != nil || len(p.seen) != 1 || calls != 1 || boundaries != 1 || (store.rejected != 0) != (mode == "race") {
				t.Fatalf("err=%v calls=%d hooks=%d rejected=%d requests=%d", err, calls, boundaries, store.rejected, len(p.seen))
			}
			if slices.ContainsFunc(p.seen[0].Messages, func(m protocol.Message) bool { return strings.Contains(m.Content, "sensitive") }) || len(store.envelopes()) != 1 {
				t.Fatal("failed view reached the provider or left an extra envelope")
			}
		})
	}
}
