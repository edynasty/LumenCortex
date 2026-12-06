package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
)

type cognitiveMemoryStore struct {
	*memoryStore
	fenceEpoch int64
	hintsByID  map[string]int64
}

func newCognitiveMemoryStore(sessionID string) *cognitiveMemoryStore {
	ms := &memoryStore{
		state: SessionState{ID: sessionID, Goal: "step boundary test", Status: "running"},
		steps: map[int64]any{},
	}
	ms.seedGoal()
	return &cognitiveMemoryStore{
		memoryStore: ms,
		hintsByID:   map[string]int64{},
	}
}

func (s *cognitiveMemoryStore) FenceEpoch(context.Context) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fenceEpoch, nil
}

func (s *cognitiveMemoryStore) AppendCognitiveHint(_ context.Context, w session.CognitiveHintWrite) (int64, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w.ExpectedFenceEpoch != s.fenceEpoch {
		return -1, false, session.ErrFenced
	}
	if prev, ok := s.hintsByID[w.HintID]; ok {
		return prev, true, nil
	}
	seq := int64(len(s.messages))
	s.messages = append(s.messages, w.Message)
	s.hintsByID[w.HintID] = seq
	return seq, false, nil
}

func TestStepBoundaryObserverContractAndOrdering(t *testing.T) {
	ctx := context.Background()
	store := newCognitiveMemoryStore("sess_obs_01")
	store.seed(t, nil, nil)
	store.fenceEpoch = 7

	var (
		mu       sync.Mutex
		timeline []string
		observed []StepBoundaryEvent
	)
	prov := &scriptedProvider{
		responses: []protocol.ProviderResponse{
			// Turn 1: two parallel tool calls — StepObserver must fire strictly ONCE after BOTH commit.
			{Message: protocol.Message{
				Role: "assistant",
				ToolCalls: []protocol.ToolCall{
					{ID: "tc_1", Name: "bash", Arguments: json.RawMessage(`{"command":"test-pass"}`)},
					{ID: "tc_2", Name: "bash", Arguments: json.RawMessage(`{"command":"test-pass"}`)},
				},
			}},
			// Turn 2: terminal completion — no next provider request, so StepObserver must NOT fire again.
			{Message: protocol.Message{Role: "assistant", Content: "Done cleanly."}},
		},
	}

	wrappedProv := &orderedStepTestProvider{
		inner: prov,
		onReq: func(idx int, _ protocol.ProviderRequest) {
			mu.Lock()
			timeline = append(timeline, "provider_request_"+string(rune('0'+idx)))
			mu.Unlock()
		},
	}

	loop := &Loop{
		Models: testModels(wrappedProv),
		Tools:  fakeTools{},
		Store:  store,
		StepObserver: func(_ context.Context, ev StepBoundaryEvent) error {
			mu.Lock()
			defer mu.Unlock()
			timeline = append(timeline, "step_observer")
			observed = append(observed, ev)
			return nil
		},
	}

	res, err := loop.Run(ctx, "sess_obs_01", Options{
		Session:  testRef,
		RunID:    "run_obs_01",
		MaxSteps: 4,
	})
	if err != nil {
		t.Fatalf("Loop.Run: %v", err)
	}
	if res.Final != "Done cleanly." {
		t.Fatalf("unexpected final output: %q", res.Final)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(observed) != 1 {
		t.Fatalf("expected StepObserver to fire strictly once after parallel tool step, got %d: %+v", len(observed), observed)
	}
	ev := observed[0]
	if ev.SessionID != "sess_obs_01" || ev.RunID != "run_obs_01" || ev.RequestID == "" ||
		ev.CommittedStepIndex != 1 || ev.CommittedSeq <= 0 || ev.TaskStateVersion <= 0 ||
		ev.FenceEpoch != 7 || !ev.HasToolCalls || ev.CompletionBlocked {
		t.Fatalf("StepBoundaryEvent missing authoritative fields: %+v", ev)
	}
	// Exact ordering: provider_request_1 -> step_observer -> provider_request_2.
	wantTimeline := "provider_request_1,step_observer,provider_request_2"
	if got := strings.Join(timeline, ","); got != wantTimeline {
		t.Fatalf("ordering mismatch: got %q, want %q", got, wantTimeline)
	}
}

func TestStepBoundarySkipsExhaustedBudget(t *testing.T) {
	for _, tc := range []struct {
		name   string
		steps  int
		budget config.Budget
	}{
		{"tool_calls", 4, config.Budget{MaxToolCalls: 1}},
		{"model_requests", 4, config.Budget{MaxModelRequests: 1}},
		{"steps", 1, config.Budget{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newCognitiveMemoryStore("budget_session")
			prov := &scriptedProvider{responses: []protocol.ProviderResponse{{Message: protocol.Message{
				Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "t1", Name: "bash", Arguments: json.RawMessage(`{"command":"test-pass"}`)}},
			}}}}
			observed := 0
			loop := &Loop{Models: testModels(prov), Tools: fakeTools{}, Store: store,
				StepObserver: func(context.Context, StepBoundaryEvent) error { observed++; return nil },
				ExperimentalHintHook: &ExperimentalCognitiveHintHook{ExperimentalACIEnabled: true,
					ProposeHint: func(_ context.Context, ev StepBoundaryEvent) (*ExperimentalCognitiveHintProposal, error) {
						return &ExperimentalCognitiveHintProposal{HintID: "budget_hint", Content: "Inspect precedent.", ExpectedFenceEpoch: ev.FenceEpoch}, nil
					},
				},
			}
			_, err := loop.Run(context.Background(), "budget_session", Options{Session: testRef, RunID: "budget_run", MaxSteps: tc.steps, Budget: tc.budget})
			if err == nil || len(prov.seen) != 1 || observed != 0 || len(store.hintsByID) != 0 {
				t.Fatalf("exhausted budget: err=%v requests=%d observer=%d persisted hints=%d", err, len(prov.seen), observed, len(store.hintsByID))
			}
		})
	}
}

type orderedStepTestProvider struct {
	inner *scriptedProvider
	count int
	onReq func(idx int, req protocol.ProviderRequest)
}

func (p *orderedStepTestProvider) Model() string { return p.inner.Model() }
func (p *orderedStepTestProvider) Complete(ctx context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.count++
	if p.onReq != nil {
		p.onReq(p.count, req)
	}
	return p.inner.Complete(ctx, req)
}

func TestExperimentalHintGuardrailsAndDeliveryProof(t *testing.T) {
	ctx := context.Background()

	// 1. ProductionACIEnabled MUST fail closed before any provider call.
	t.Run("ProductionACIForbidden", func(t *testing.T) {
		store := newCognitiveMemoryStore("sess_prod_block")
		prov := &scriptedProvider{
			responses: []protocol.ProviderResponse{{Message: protocol.Message{Role: "assistant", Content: "unreachable"}}},
		}
		loop := &Loop{
			Models: testModels(prov),
			Tools:  fakeTools{},
			Store:  store,
			ExperimentalHintHook: &ExperimentalCognitiveHintHook{
				ExperimentalACIEnabled: true,
				ProductionACIEnabled:   true,
			},
		}
		_, err := loop.Run(ctx, "sess_prod_block", Options{Session: testRef, RunID: "run_prod_block", MaxSteps: 2})
		if !errors.Is(err, ErrExperimentalACIProductionForbidden) {
			t.Fatalf("expected ErrExperimentalACIProductionForbidden, got %v", err)
		}
		if len(prov.seen) != 0 {
			t.Fatalf("provider must not be called when ProductionACIEnabled=true, saw %d calls", len(prov.seen))
		}
	})

	// 2. Level 4 (ExecuteRepair=true) MUST fail closed with 0 committed hints.
	t.Run("Level4ExecuteRepairForbidden", func(t *testing.T) {
		store := newCognitiveMemoryStore("sess_l4")
		prov := &scriptedProvider{
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "t1", Name: "bash", Arguments: json.RawMessage(`{"command":"test-pass"}`)}}}},
				{Message: protocol.Message{Role: "assistant", Content: "unreachable"}},
			},
		}
		loop := &Loop{
			Models: testModels(prov),
			Tools:  fakeTools{},
			Store:  store,
			ExperimentalHintHook: &ExperimentalCognitiveHintHook{
				ExperimentalACIEnabled: true,
				ProposeHint: func(_ context.Context, ev StepBoundaryEvent) (*ExperimentalCognitiveHintProposal, error) {
					return &ExperimentalCognitiveHintProposal{
						HintID:             "hint_l4",
						Content:            "Attempt level 4 direct repair.",
						ExpectedFenceEpoch: ev.FenceEpoch,
						ExecuteRepair:      true,
					}, nil
				},
			},
		}
		_, err := loop.Run(ctx, "sess_l4", Options{Session: testRef, RunID: "run_l4", MaxSteps: 3})
		if !errors.Is(err, ErrExperimentalACILevel4Forbidden) {
			t.Fatalf("expected ErrExperimentalACILevel4Forbidden, got %v", err)
		}
		if len(store.hintsByID) != 0 {
			t.Fatalf("Level 4 rejection must commit 0 hints, found %d", len(store.hintsByID))
		}
	})

	// 3. Secret / hidden-reasoning / control-char hints MUST fail closed with 0 committed hints.
	for _, tc := range []struct {
		name    string
		content string
	}{
		{name: "SecretToken", content: "Use token " + "sk" + "-" + strings.Repeat("x", 24)},
		{name: "HiddenReasoning", content: "Inspect <thinking>private chain</thinking>"},
		{name: "MultilineControl", content: "line one\nline two"},
		{name: "OverSizeBound", content: strings.Repeat("a", 400)},
	} {
		t.Run("Reject_"+tc.name, func(t *testing.T) {
			sid := "sess_bad_" + tc.name
			store := newCognitiveMemoryStore(sid)
			prov := &scriptedProvider{
				responses: []protocol.ProviderResponse{
					{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "t1", Name: "bash", Arguments: json.RawMessage(`{"command":"test-pass"}`)}}}},
					{Message: protocol.Message{Role: "assistant", Content: "unreachable"}},
				},
			}
			loop := &Loop{
				Models: testModels(prov),
				Tools:  fakeTools{},
				Store:  store,
				ExperimentalHintHook: &ExperimentalCognitiveHintHook{
					ExperimentalACIEnabled: true,
					MaxHintBytes:           320,
					ProposeHint: func(_ context.Context, ev StepBoundaryEvent) (*ExperimentalCognitiveHintProposal, error) {
						return &ExperimentalCognitiveHintProposal{
							HintID:             "hint_bad_" + tc.name,
							Content:            tc.content,
							ExpectedFenceEpoch: ev.FenceEpoch,
						}, nil
					},
				},
			}
			_, err := loop.Run(ctx, sid, Options{Session: testRef, RunID: "run_bad", MaxSteps: 3})
			if err == nil {
				t.Fatalf("%s: expected validation rejection error", tc.name)
			}
			if len(store.hintsByID) != 0 {
				t.Fatalf("%s: expected 0 committed hints, found %d", tc.name, len(store.hintsByID))
			}
		})
	}

	// 4. Valid Locator-Only hint commits at Step 1 and is proven delivered in Request #2.
	t.Run("ValidHintDeliveredInNextRequest", func(t *testing.T) {
		store := newCognitiveMemoryStore("sess_deliver_01")
		prov := &scriptedProvider{
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "t1", Name: "bash", Arguments: json.RawMessage(`{"command":"test-pass"}`)}}}},
				{Message: protocol.Message{Role: "assistant", Content: "Applied hint and finished."}},
			},
		}
		var delivered []ExperimentalRequestDeliveryEvent
		hintText := "Locator-only precedent hint: session prec_01 step 2."
		loop := &Loop{
			Models: testModels(prov),
			Tools:  fakeTools{},
			Store:  store,
			ExperimentalHintHook: &ExperimentalCognitiveHintHook{
				ExperimentalACIEnabled: true,
				MaxHintBytes:           320,
				ProposeHint: func(_ context.Context, ev StepBoundaryEvent) (*ExperimentalCognitiveHintProposal, error) {
					if ev.CommittedStepIndex != 1 {
						return nil, nil
					}
					return &ExperimentalCognitiveHintProposal{
						HintID:             "hint_valid_01",
						Content:            hintText,
						ExpectedFenceEpoch: ev.FenceEpoch,
					}, nil
				},
				OnRequestDelivered: func(ev ExperimentalRequestDeliveryEvent) {
					delivered = append(delivered, ev)
				},
			},
		}
		res, err := loop.Run(ctx, "sess_deliver_01", Options{Session: testRef, RunID: "run_deliver_01", MaxSteps: 4})
		if err != nil {
			t.Fatalf("Loop.Run: %v", err)
		}
		if res.Final != "Applied hint and finished." {
			t.Fatalf("unexpected final: %q", res.Final)
		}
		if len(prov.seen) != 2 {
			t.Fatalf("expected 2 provider requests, saw %d", len(prov.seen))
		}
		// Request #1 must have 0 cognitive hints; Request #2 must carry the exact OriginCognitiveHint message.
		for _, m := range prov.seen[0].Messages {
			if m.Origin == protocol.OriginCognitiveHint {
				t.Fatalf("request #1 unexpectedly received cognitive_hint: %+v", m)
			}
		}
		foundInReq2 := 0
		for _, m := range prov.seen[1].Messages {
			if m.Role == "user" && m.Origin == protocol.OriginCognitiveHint && m.Content == hintText {
				foundInReq2++
			}
		}
		if foundInReq2 != 1 {
			t.Fatalf("request #2 expected strictly 1 OriginCognitiveHint message, found %d", foundInReq2)
		}
		if len(delivered) != 2 {
			t.Fatalf("expected 2 OnRequestDelivered callbacks, got %d", len(delivered))
		}
		if delivered[0].DeliveredHintSeq != -1 || delivered[0].HintCountInRequest != 0 {
			t.Fatalf("request #1 delivery callback should report no hint: %+v", delivered[0])
		}
		if delivered[1].RequestIndex != 2 || delivered[1].DeliveredHintID != "hint_valid_01" ||
			delivered[1].DeliveredHintSeq < 0 || delivered[1].DeliveredHintSHA256 == "" ||
			delivered[1].HintCountInRequest != 1 {
			t.Fatalf("request #2 delivery callback mismatch: %+v", delivered[1])
		}
	})
}

func TestChecksGateEnteredEmittedAtRealGateBoundary(t *testing.T) {
	ctx := context.Background()
	store := newCognitiveMemoryStore("sess_gate_01")
	checks := &fakeChecks{
		all:      []string{"unit_tests"},
		required: []string{"unit_tests"},
		queue:    map[string][]string{"unit_tests": {"passed"}},
	}
	prov := &scriptedProvider{
		responses: []protocol.ProviderResponse{
			{Message: protocol.Message{Role: "assistant", Content: "Ready for completion gate."}},
		},
	}
	var (
		mu       sync.Mutex
		gateEvts []map[string]any
	)
	loop := &Loop{
		Models: testModels(prov),
		Tools:  fakeTools{},
		Store:  store,
		Checks: checks,
		Emit: func(e Event) {
			if e.Type == "checks.gate_entered" {
				mu.Lock()
				cp := make(map[string]any, len(e.Data))
				for k, v := range e.Data {
					cp[k] = v
				}
				gateEvts = append(gateEvts, cp)
				mu.Unlock()
			}
		},
	}
	if _, err := loop.Run(ctx, "sess_gate_01", Options{Session: testRef, RunID: "run_gate_01", MaxSteps: 3}); err != nil {
		t.Fatalf("Loop.Run: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(gateEvts) != 1 {
		t.Fatalf("expected 1 checks.gate_entered event, got %d", len(gateEvts))
	}
	ev := gateEvts[0]
	if ev["runId"] != "run_gate_01" || ev["phase"] != "completion_gate" || ev["attempt"] != 1 ||
		ev["requestId"] == "" || ev["gateAttemptId"] == "" || ev["id"] == "" {
		t.Fatalf("checks.gate_entered missing required correlation fields: %+v", ev)
	}
	// Body-free guarantee: must never include command/content/reasoning/secret keys.
	for _, forbidden := range []string{"command", "content", "output", "reasoning", "stdout", "stderr"} {
		if _, exists := ev[forbidden]; exists {
			t.Fatalf("checks.gate_entered leaked forbidden field %q: %+v", forbidden, ev)
		}
	}
}

type coreACI03TestHook struct {
	id     string
	events []verify.Event
	run    func(context.Context, verify.Request) (verify.Result, error)
}

func (h *coreACI03TestHook) ID() string              { return h.id }
func (h *coreACI03TestHook) Version() int            { return 1 }
func (h *coreACI03TestHook) Events() []verify.Event  { return h.events }
func (h *coreACI03TestHook) Priority() int           { return 10 }
func (h *coreACI03TestHook) Timeout() time.Duration  { return 5 * time.Second }
func (h *coreACI03TestHook) FailPolicy() verify.FailPolicy {
	return verify.FailOpen
}
func (h *coreACI03TestHook) MutableArgs() bool { return false }
func (h *coreACI03TestHook) Safety() bool      { return false }
func (h *coreACI03TestHook) Run(ctx context.Context, req verify.Request) (verify.Result, error) {
	if h.run != nil {
		return h.run(ctx, req)
	}
	return verify.Result{Decision: verify.DecisionContinue}, nil
}

type coreACI03OrderVerifier struct {
	inner verify.Verifier
	onRun func()
}

func (v *coreACI03OrderVerifier) Verify(ctx context.Context, req verify.VerifyRequest) ([]verify.Verdict, error) {
	if v.onRun != nil {
		v.onRun()
	}
	return v.inner.Verify(ctx, req)
}

func TestCOREACI03_GateEnteredEmissionAcrossVerifierClaimsAndCompletionHooks(t *testing.T) {
	ctx := context.Background()

	t.Run("NoGateAndNonCompletionHooksOnly_EmitsZeroGateEntered", func(t *testing.T) {
		store := newCognitiveMemoryStore("sess_no_gate_01")
		reg, err := verify.NewRegistry(verify.Version)
		if err != nil {
			t.Fatalf("NewRegistry: %v", err)
		}
		if err := reg.Register(&coreACI03TestHook{
			id:     "obs-before-model",
			events: []verify.Event{verify.EventBeforeModelCall},
		}); err != nil {
			t.Fatalf("Register: %v", err)
		}
		prov := &scriptedProvider{
			responses: []protocol.ProviderResponse{{Message: protocol.Message{Role: "assistant", Content: "Done cleanly."}}},
		}
		gateCount := 0
		loop := &Loop{
			Models: testModels(prov),
			Tools:  fakeTools{},
			Store:  store,
			Hooks:  reg,
			Emit: func(e Event) {
				if e.Type == "checks.gate_entered" {
					gateCount++
				}
			},
		}
		if _, err := loop.Run(ctx, "sess_no_gate_01", Options{Session: testRef, RunID: "run_no_gate_01", MaxSteps: 3}); err != nil {
			t.Fatalf("Loop.Run: %v", err)
		}
		if gateCount != 0 {
			t.Fatalf("expected 0 checks.gate_entered when no gate or completion hook applies, got %d", gateCount)
		}
	})

	t.Run("VerifierWithoutRequiredChecks_EmitsSingleGateEnteredBeforeVerify", func(t *testing.T) {
		store := newCognitiveMemoryStore("sess_verifier_only_01")
		checks := &fakeChecks{all: []string{"opt_sem"}, required: nil}
		prov := &scriptedProvider{
			responses: []protocol.ProviderResponse{{Message: protocol.Message{Role: "assistant", Content: "Done via verifier."}}},
		}
		var order []string
		verifier := &scriptedVerifier{
			results: [][]verify.Verdict{{{Level: verify.LevelSemantic, Source: verify.SourceApprovedSpec, Check: "opt_sem", Status: verify.StatusPassed}}},
		}
		loop := &Loop{
			Models:   testModels(prov),
			Tools:    fakeTools{},
			Store:    store,
			Checks:   checks,
			Verifier: &coreACI03OrderVerifier{
				inner: verifier,
				onRun: func() { order = append(order, "verifier") },
			},
			Emit: func(e Event) {
				if e.Type == "checks.gate_entered" {
					order = append(order, "gate_entered")
				}
			},
		}
		if _, err := loop.Run(ctx, "sess_verifier_only_01", Options{
			Session:      testRef,
			RunID:        "run_verifier_only_01",
			MaxSteps:     3,
			Verification: VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
		}); err != nil {
			t.Fatalf("Loop.Run: %v", err)
		}
		if len(order) != 2 || order[0] != "gate_entered" || order[1] != "verifier" {
			t.Fatalf("expected [gate_entered verifier], got %v", order)
		}
	})

	t.Run("RequiredCheckPlusVerificationGate_DeduplicatesSingleGateEnteredPerAttempt", func(t *testing.T) {
		store := newCognitiveMemoryStore("sess_dedup_gate_01")
		checks := &fakeChecks{
			all:      []string{"req_exec"},
			required: []string{"req_exec"},
			queue:    map[string][]string{"req_exec": {"passed"}},
		}
		prov := &scriptedProvider{
			responses: []protocol.ProviderResponse{{Message: protocol.Message{Role: "assistant", Content: "Done with both required check and verifier."}}},
		}
		verifier := &scriptedVerifier{
			results: [][]verify.Verdict{{{Level: verify.LevelSemantic, Source: verify.SourceApprovedSpec, Check: "opt_sem", Status: verify.StatusPassed}}},
		}
		gateCount := 0
		loop := &Loop{
			Models:   testModels(prov),
			Tools:    fakeTools{},
			Store:    store,
			Checks:   checks,
			Verifier: verifier,
			Emit: func(e Event) {
				if e.Type == "checks.gate_entered" {
					gateCount++
				}
			},
		}
		if _, err := loop.Run(ctx, "sess_dedup_gate_01", Options{
			Session:      testRef,
			RunID:        "run_dedup_gate_01",
			MaxSteps:     3,
			Verification: VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
		}); err != nil {
			t.Fatalf("Loop.Run: %v", err)
		}
		if gateCount != 1 {
			t.Fatalf("expected deduplicated 1 checks.gate_entered for single proposal, got %d", gateCount)
		}
	})

	t.Run("CompletionHooksRegisteredWithoutChecks_EmitsSingleGateEnteredBeforeStopHook", func(t *testing.T) {
		store := newCognitiveMemoryStore("sess_comp_hook_01")
		reg, err := verify.NewRegistry(verify.Version)
		if err != nil {
			t.Fatalf("NewRegistry: %v", err)
		}
		var order []string
		if err := reg.Register(&coreACI03TestHook{
			id:     "stop-check",
			events: []verify.Event{verify.EventStop},
			run: func(_ context.Context, _ verify.Request) (verify.Result, error) {
				order = append(order, "stop_hook")
				return verify.Result{Decision: verify.DecisionContinue}, nil
			},
		}); err != nil {
			t.Fatalf("Register: %v", err)
		}
		prov := &scriptedProvider{
			responses: []protocol.ProviderResponse{{Message: protocol.Message{Role: "assistant", Content: "Done with Stop hook."}}},
		}
		loop := &Loop{
			Models: testModels(prov),
			Tools:  fakeTools{},
			Store:  store,
			Hooks:  reg,
			Emit: func(e Event) {
				if e.Type == "checks.gate_entered" {
					order = append(order, "gate_entered")
				}
			},
		}
		if _, err := loop.Run(ctx, "sess_comp_hook_01", Options{Session: testRef, RunID: "run_comp_hook_01", MaxSteps: 3}); err != nil {
			t.Fatalf("Loop.Run: %v", err)
		}
		if len(order) != 2 || order[0] != "gate_entered" || order[1] != "stop_hook" {
			t.Fatalf("expected [gate_entered stop_hook], got %v", order)
		}
	})
}
