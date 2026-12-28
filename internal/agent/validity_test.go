package agent

import (
	"context"
	"encoding/json"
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

// Each attempt installs a distinct stream callback. Everything else, including
// the in-memory Echo and tool definitions, must survive an empty retry intact.
func sameRetryInput(a, b protocol.ProviderRequest) bool {
	if a.OnDelta == nil || b.OnDelta == nil {
		return false
	}
	a.OnDelta, b.OnDelta = nil, nil
	return reflect.DeepEqual(a, b)
}

func TestEmptyRetryPreservesViewAndResetsOnlyAtNextStep(t *testing.T) {
	store, tools, events := envStore("empty-view"), &countingTools{}, &eventLog{}
	p := &scriptedProvider{responses: []protocol.ProviderResponse{
		answerOf(" \n\t"), shellCall("once"), answerOf(""), answerOf("done"),
	}}
	reads := 0
	loop := Loop{Store: store, Models: testModels(p), Tools: tools, Emit: events.emit,
		ObserveValidity: func(context.Context, string, int64) (validity.Observation, error) {
			reads++
			return validity.Observation{Text: fmt.Sprint("observation ", reads), Watch: true}, nil
		}}
	res, err := loop.Run(t.Context(), "empty-view", Options{Session: testRef, Resumed: true, MaxSteps: 2})
	if err != nil || res.Final != "done" || len(p.seen) != 4 || tools.calls.Load() != 1 || reads != 2 {
		t.Fatalf("steps: err=%v final=%q sends=%d tools=%d reads=%d", err, res.Final, len(p.seen), tools.calls.Load(), reads)
	}
	for _, i := range []int{0, 2} {
		if !sameRetryInput(p.seen[i], p.seen[i+1]) {
			t.Fatalf("changed prefix on retry of step %d", i/2+1)
		}
	}
	if got := events.of("llm.complete"); len(got) != 4 || got[0]["discarded"] != KindEmptyResponse || got[2]["discarded"] != KindEmptyResponse ||
		got[1]["discarded"] != nil || got[3]["discarded"] != nil || len(events.of("provider.retry")) != 0 {
		t.Fatalf("empty reply accounting events: %+v", got)
	}
}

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
				if m.Origin != protocol.OriginContextView || protocol.EndsEcho(m) {
					t.Fatal("view interrupted a tool turn")
				}
				extra += window.Estimate(m)
				if len(req.Echo) > 0 && !req.Echo[k].IsZero() {
					t.Fatalf("echo on a view at %d", k)
				}
				continue
			}
			physical = append(physical, m)
			if len(m.ToolCalls) != 0 && (len(req.Echo) != len(req.Messages) || !req.Echo[k].PrefixBound() || string(req.Echo[k].Data()) != m.ToolCalls[0].ID) {
				t.Fatalf("step %d: lost or displaced signed echo at %d", i, k)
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

func TestValiditySplicesAcrossPhysicalFolds(t *testing.T) {
	rows := []window.Entry{
		{Seq: 10, Msg: protocol.Message{Role: "assistant", Content: "before"}},
		window.Fold{From: 11, Through: 15, Revision: 8, Anchor: "fold"}.Entry(),
		{Seq: 16, Msg: protocol.Message{Role: "assistant", Content: "after", ToolCalls: []protocol.ToolCall{call("c", "read", `{}`)}}},
		{Seq: 17, Msg: protocol.Message{Role: "tool", ToolCallID: "c", Content: "receipt"}},
		{Seq: 18, Msg: protocol.Message{Role: "user", Origin: protocol.OriginCompletionBlocked, Content: "gate"}},
	}
	build := func(rows []window.Entry) window.Result {
		t.Helper()
		w, err := window.Build(window.Input{State: protocol.Message{Role: "user", Content: "state"}, Transcript: rows}, window.Budget{Context: 8192})
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	w := build(rows)
	if viewAnchor(w) != 17 || viewAnchor(build(rows[:2])) != 15 || viewAnchor(build(rows[4:])) != 17 {
		t.Fatal("view lost a physical tail or crossed the completion correction")
	}
	v := runView{first: 10}
	for _, seq := range []int64{10, 11, 13, 15, 17} {
		m := contextView(fmt.Sprint("view-", seq))
		v.items = append(v.items, viewItem{after: seq, msg: m})
		v.tokens += window.Estimate(m)
	}
	kept := v.forWindow(w)
	if len(kept.items) != 2 || kept.tokens != window.Estimate(v.items[0].msg)+window.Estimate(v.items[4].msg) || v.items[1].after != 11 {
		t.Fatalf("wrong token debit or mutated answered view: %+v, %+v", kept, v)
	}
	echo := make([]protocol.Echo, len(w.Messages))
	echo[1] = protocol.NewEcho("k", []byte("before private"), 3)
	echo[3] = protocol.NewEcho("k", []byte("after private"), 5).BoundToPrefix()
	msgs, sent := kept.wire(w, echo)
	want := []string{"state", "before", "view-10", "fold", "after", "receipt", "view-17", "gate"}
	if len(msgs) != len(want) || len(sent) != len(want) {
		t.Fatalf("messages=%d echoes=%d", len(msgs), len(sent))
	}
	for i, text := range want {
		if msgs[i].Content != text || sent[i].IsZero() != (i != 1 && i != 4) || sent[i].PrefixBound() != (i == 4) {
			t.Fatalf("misplaced message or private echo at %d: %q", i, msgs[i].Content)
		}
	}
	if also, empty := kept.wire(w, nil); !reflect.DeepEqual(also, msgs) || empty != nil {
		t.Fatal("prefix checking and provider send disagree")
	}
	if moved := v.forWindow(build(rows[1:])); len(moved.items) != 0 || moved.tokens != 0 {
		t.Fatal("a real cut retained stale evidence")
	}
}

type viewShapeStore struct {
	*memoryStore
	shapes    []*session.PrefixShape
	revisions [][]int64
}

func (s *viewShapeStore) AdmitRequest(ctx context.Context, a session.RequestAdmission) (session.RequestEnvelope, error) {
	s.shapes = append(s.shapes, a.Prefix)
	s.revisions = append(s.revisions, a.FoldRevisions)
	return s.memoryStore.AdmitRequest(ctx, a)
}

func TestValidityHeldAppendAndTelemetry(t *testing.T) {
	store := &viewShapeStore{memoryStore: envStore("held-view")}
	p := &scriptedProvider{}
	verifier := &scriptedVerifier{}
	for i := range 5 {
		step := answerOf(fmt.Sprint("proposal ", i))
		step.Echo = protocol.NewEcho("k", []byte("private-echo"), 10).BoundToPrefix()
		p.responses = append(p.responses, step)
		v := verify.Verdict{Level: verify.LevelSemantic, Source: verify.SourceIndependent, Check: "units", Status: verify.StatusFailed, Detail: "use metres"}
		if i == 4 {
			v.Status = verify.StatusPassed
		}
		verifier.results = append(verifier.results, []verify.Verdict{v})
	}
	n := 0
	loop := Loop{Store: store, Models: testModels(p), Tools: fakeTools{}, Verifier: verifier, ObserveValidity: func(context.Context, string, int64) (validity.Observation, error) {
		n++
		return validity.Observation{Text: fmt.Sprint("finding-", n)}, nil
	}}
	if _, err := loop.Run(t.Context(), "held-view", Options{Session: testRef, MaxSteps: 5, Resumed: true, Verification: VerificationOptions{RequireSemantic: true, MaxRepairs: 4}}); err != nil {
		t.Fatal(err)
	}
	if n != 5 || len(p.seen) != n || len(store.shapes) != n {
		t.Fatalf("observed=%d requests=%d admissions=%d", n, len(p.seen), len(store.shapes))
	}
	var previous []byte
	for i, req := range p.seen {
		if i > 0 {
			before := p.seen[i-1].Messages
			if len(req.Messages) <= len(before) || !reflect.DeepEqual(req.Messages[:len(before)], before) {
				t.Fatalf("step %d rewrote the previous request", i+1)
			}
		}
		count := 0
		for j, m := range req.Messages {
			if strings.HasPrefix(m.Content, "finding-") {
				count++
			}
			if m.Role == "assistant" && (len(req.Echo) != len(req.Messages) || !req.Echo[j].PrefixBound()) {
				t.Fatalf("lost prefix-bound echo at request %d row %d", i, j)
			}
		}
		if count != i+1 {
			t.Fatalf("request %d retained %d observations", i+1, count)
		}
		raw, _ := json.Marshal(store.shapes[i])
		var shape struct{ View []byte }
		if err := json.Unmarshal(raw, &shape); err != nil || len(shape.View) != 6*count || !slices.Equal(shape.View[:len(previous)], previous) || strings.Contains(string(raw), "finding-") || strings.Contains(string(raw), "private-echo") {
			t.Errorf("request %d missing ordered observation digests or exposed text", i+1)
		}
		previous = shape.View
	}
}

func TestValidityHeldQuotaRetiresInPlace(t *testing.T) {
	for _, usable := range []int{32000, 240000} {
		r := &run{spend: &Spend{}}
		reads := 0
		l := Loop{ObserveValidity: func(context.Context, string, int64) (validity.Observation, error) {
			reads++
			return validity.Observation{Text: fmt.Sprint("finding-", reads, strings.Repeat("a", 1150))}, nil
		}}
		p := candidateProjection{UsableInput: usable, Window: window.Result{FirstSeq: 1}}
		for i := range 20 {
			p.Window.LastSeq = int64(i + 1)
			p.Window.Messages = append(p.Window.Messages, protocol.Message{Role: "user", Content: "hi"})
			p.Window.Seqs = append(p.Window.Seqs, p.Window.LastSeq)
			p.view = r.view.forWindow(p.Window)
			p.view.changed = true
			if err := l.observeView(t.Context(), "s", r, &p); err != nil {
				t.Fatal(err)
			}
			if !p.fitsView(r, Options{}, Model{}) {
				t.Fatalf("%d: quota forced full reset at %d", usable, i+1)
			}
			r.view = p.view
		}
		if len(p.view.items) < 2 || !strings.HasPrefix(p.view.items[0].msg.Content, "finding-1") || !strings.Contains(p.view.items[len(p.view.items)-1].msg.Content, "snapshots retired") || p.view.tokens > max(1536, usable/50) || reads >= 20 || usable > 100000 && len(p.view.items) < 10 {
			t.Fatalf("%d: %d observations, %d tokens, %d reads", usable, len(p.view.items), p.view.tokens, reads)
		}
		var basis session.NoticeBasis
		for _, item := range p.view.items {
			if item.msg.Origin != protocol.OriginContextView || protocol.EndsEcho(item.msg) {
				t.Fatal("observation or retirement ended the turn")
			}
			runtimeNoticeRefs(nil, window.Result{Messages: []protocol.Message{item.msg}}, &basis)
		}
		if len(basis.Visible) != 0 {
			t.Fatal("request-only view acknowledged as a notice")
		}
		p.Window.FirstSeq, p.Window.LastSeq = 9, 21
		p.Window.Messages = append(p.Window.Messages[8:], protocol.Message{Role: "user", Content: "next"})
		p.Window.Seqs = append(p.Window.Seqs[8:], 21)
		p.view = r.view.forWindow(p.Window)
		if err := l.observeView(t.Context(), "s", r, &p); err != nil || len(p.view.items) != 1 || p.view.items[0].after != 21 || !strings.HasPrefix(p.view.items[0].msg.Content, "finding-") {
			t.Fatalf("natural cut did not rebuild: %v", err)
		}
	}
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

func TestValidityUnchangedShellStillRetiresProof(t *testing.T) {
	store := envStore("shell-view")
	p := &scriptedProvider{responses: []protocol.ProviderResponse{shellCall("view"), answerOf("done")}}
	reads := 0
	loop := Loop{Store: store, Models: testModels(p), Tools: fakeTools{}, ObserveValidity: func(context.Context, string, int64) (validity.Observation, error) {
		reads++
		if reads == 1 {
			return validity.Observation{Text: "check current", Watch: true}, nil
		}
		return validity.Observation{Text: "effects_unknown"}, nil
	}}
	if _, err := loop.Run(t.Context(), "shell-view", Options{Session: testRef, Resumed: true, MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	last := p.seen[1].Messages
	if reads != 2 || last[len(last)-1].Content != "effects_unknown" {
		t.Fatalf("unchanged tree hid unknown effects: %d reads, last=%+v", reads, last[len(last)-1])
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

func TestEmptyRetryKeepsLatestViewUnderBudgetPressure(t *testing.T) {
	store := newState("latest")
	empty := answerOf("")
	empty.Usage = completeFlatUsage(12, 4)
	p := &scriptedProvider{responses: []protocol.ProviderResponse{empty, answerOf("done")}}
	m := testModel(testRef, p)
	cand := Candidate{Ref: testRef, Context: m.Context, Output: m.Output, ToolCalling: true}
	h := holdSim{t: t, run: &run{spend: &Spend{}}}
	h.row(store.messages[0])
	old := protocol.Message{Role: "user", Content: strings.Repeat("abc", 300)}
	h.view = runView{answered: true, changed: true, items: []viewItem{{after: 0, msg: old}}, tokens: window.Estimate(old)}
	canonical := canonicalStepInput{SystemPrompt: "solve", State: protocol.Message{Role: "user", Content: "goal"}}
	base := h.must(projectCandidate(h.run, cand, m, Options{}, canonical, h.transcript, noRepair, -1))
	opts := Options{Session: testRef}
	// Enough room for the new observation on both sends, never for the old one.
	opts.Budget.TokenBudget = int64(base.Window.Tokens + base.Budget.Output + 100)
	loop := Loop{Store: store, Models: testModels(p), Health: NewHealth(nil),
		ObserveValidity: func(context.Context, string, int64) (validity.Observation, error) {
			return validity.Observation{Text: "latest", Refs: []string{"v:note:fresh"}}, nil
		}}
	var decisions []Decision
	_, cause := loop.send(t.Context(), "latest", "goal", 2, opts, 0, []Candidate{cand}, h.run, canonical, 1, &protocol.Usage{}, &decisions)
	if cause != nil || len(p.seen) != 2 {
		t.Fatalf("cause=%v sends=%d", cause, len(p.seen))
	}
	first := p.seen[0].Messages
	if len(first) != len(base.Window.Messages)+1 || first[len(first)-1].Content != "latest" || !sameRetryInput(p.seen[0], p.seen[1]) ||
		!slices.Contains(store.requests[1].Refs, "v:note:fresh") {
		t.Fatalf("sent observations or references drifted: %v -> %v", store.requests[0].Refs, store.requests[1].Refs)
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
