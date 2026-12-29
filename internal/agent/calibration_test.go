package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestObservedPromptCutsOnceBeforeNextDispatch(t *testing.T) {
	const id = "token-pressure"
	store := newState(id)
	for i := range 36 {
		store.messages = append(store.messages, protocol.Message{Role: "user", Content: fmt.Sprint(i) + strings.Repeat("aa ", 1000)}, protocol.Message{Role: "assistant", Content: "ok"})
	}
	store.messages = append(store.messages, protocol.Message{Role: "user", Content: "continue"})
	const limit = 64000
	var observed []int64
	p := &funcProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		size := window.Estimate(req.Tools)
		for _, m := range req.Messages {
			size += window.Estimate(m)
		}
		prompt := int64((size*8 + 4) / 5)
		observed = append(observed, prompt)
		resp := answerOf("done")
		if n <= 2 {
			resp = toolStep(call(fmt.Sprint("read", n), "read_file", fmt.Sprintf(`{"path":"f%d"}`, n)))
		}
		resp.Usage = protocol.Usage{PromptTokens: prompt, CompletionTokens: 5}
		return resp, nil
	}}
	models := testModels(p)
	m := models[testRef]
	m.Context = limit
	m.Output = 2048
	models[testRef] = m
	// The uncut second request would exceed physical context at this tokenizer's rate.
	const added = 5500
	l := Loop{Models: models, Store: store, Tools: &sizedTools{sizes: []int{added, 500}}}
	res, err := l.Run(t.Context(), id, Options{Session: testRef, Interactive: true, MaxSteps: 4})
	if err != nil || res.Status != StatusCompleted || len(observed) != 3 {
		t.Fatalf("%v: %v, prompts=%v", res.Status, err, observed)
	}
	if observed[0] >= limit || observed[0]+added*8/5 <= limit {
		t.Fatalf("fixture cannot prove where a cut is required: %v", observed)
	}
	var raw []json.RawMessage
	var first int64
	for i, tokens := range observed {
		b, err := json.Marshal(store.steps[int64(i+1)])
		var step stepRecord
		if err != nil || json.Unmarshal(b, &step) != nil || step.Window == nil || step.ContextBudget == nil || step.PromptTokens != tokens {
			t.Fatalf("step %d missing request observation", i+1)
		}
		raw = append(raw, b)
		if i == 0 {
			if step.Window.FirstSeq != 0 {
				t.Fatal("first prompt cut before observation")
			}
			continue
		}
		if tokens >= int64(limit-2048-GuardTokens(limit, "", 1)) || step.Window.FirstSeq <= 0 {
			t.Fatalf("step %d not within calibrated limit: %v, %+v", i+1, observed, step.Window)
		}
		if i == 1 {
			in, _, ok := droppedInputs(t, step)
			if !ok || in.Held == nil || step.ContextBudget.History > (step.ContextBudget.UsableLimit-in.Fixed)/2 {
				t.Fatalf("expected half-window hold: %+v", step.ContextBudget)
			}
			first = step.Window.FirstSeq
		} else if step.Window.FirstSeq != first {
			t.Fatalf("under budget prefix moved: %d -> %d", first, step.Window.FirstSeq)
		}
	}
	assertAllStepsVerify(t, raw)
}

// A metered but discarded empty attempt must not shrink its own retry. A
// successful answer still accounts for the discarded attempt's spend.
func TestDiscardedPromptDoesNotSeedCalibration(t *testing.T) {
	s := newState("discarded-meter")
	s.messages[0].Content = strings.Repeat("ab ", 4000)
	p := &scriptedProvider{responses: []protocol.ProviderResponse{
		{Usage: protocol.Usage{PromptTokens: 18000}}, answerOf("accepted"),
	}}
	m := testModel(testRef, p)
	m.Context, m.Output = 10000, 1000
	loop := Loop{Store: s, Models: map[config.ModelRef]Model{testRef: m}, Tools: fakeTools{}}
	res, err := loop.Run(t.Context(), s.state.ID, Options{Session: testRef, Interactive: true})
	if err != nil || res.Final != "accepted" || len(p.seen) != 2 || res.Usage.PromptTokens != 18000 {
		t.Fatalf("retry after discarded meter: %s, %d requests, %d prompt tokens: %v", res.Status, len(p.seen), res.Usage.PromptTokens, err)
	}
}

type measuredStore struct{ *memoryStore }

func (s measuredStore) LatestPromptSample(_ context.Context, _ string, route string) (window.Calibration, error) {
	if route == "expensive" {
		return window.Calibration{Estimated: 100, Observed: 160}, nil
	}
	return window.Calibration{}, nil
}

func TestLocalCalibrationDoesNotRuleOutEqualContextFallback(t *testing.T) {
	const id = "same-window"
	store := measuredStore{newState(id)}
	// Above the discounted route's room, below the peer's 3368-token room.
	store.messages[0].Content = strings.Repeat("ab ", 2800)
	const other config.ModelRef = "test/fallback"
	a, b := &scriptedProvider{}, &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("fits")}}
	primary, backup := testModel(testRef, a), testModel(other, b)
	primary.Context, primary.Output, primary.RouteDigest = 8000, 1000, "expensive"
	backup.Context, backup.Output, backup.RouteDigest = 8000, 1000, "alternative"
	l := Loop{Models: map[config.ModelRef]Model{testRef: primary, other: backup}, Store: store, Tools: &tierTools{}}
	result, err := l.Run(t.Context(), id, Options{Session: testRef, Failover: []config.ModelRef{other}, Interactive: true})
	if err != nil || result.Final != "fits" || len(a.seen) != 0 || len(b.seen) != 1 || b.seen[0].Messages[len(b.seen[0].Messages)-1].Content != store.messages[0].Content {
		t.Fatalf("local routing: %s %v (%d/%d requests)", result.Status, err, len(a.seen), len(b.seen))
	}
	raw, _ := json.Marshal(store.steps[1])
	assertAllStepsVerify(t, []json.RawMessage{raw})
}

func TestCalibratedGateLeavesRoomForRequiredGroup(t *testing.T) {
	cand, m := holdModel(testRef, 8000)
	sample := window.Calibration{Estimated: 100, Observed: 135}
	r := &run{}
	r.calibration = map[config.ModelRef]window.Calibration{testRef: sample}
	canonical := canonicalStepInput{State: protocol.Message{Role: "user", Content: strings.Repeat("ab ", 4540)}}
	rows := []window.Entry{{Seq: 5, Msg: protocol.Message{Role: "user", Content: strings.Repeat("xy ", 55)}}}
	for _, repair := range []repairContext{noRepair, {Active: true, MinRequiredSeq: 5}} {
		p, _, err := projectCandidate(r, cand, m, Options{}, canonical, rows, repair, 5)
		if err != nil || p.Window.FirstSeq != 5 || p.Window.Tokens+p.EffectiveGateSlack > sample.Limit(8000-1000-512) {
			t.Fatalf("gate reserved from nominal instead of calibrated pool: %v; %+v", err, p.Budget)
		}
	}
}

type compactRepairStore struct{ *memoryStore }

func (compactRepairStore) ListAnsweredExecutions(context.Context, string, int64) ([]session.AnsweredExecutionSummary, error) {
	return []session.AnsweredExecutionSummary{{AnsweredSeq: 5, ExecutionID: "fix", ToolCallID: "fix", ToolName: "write_file", PreRef: "files:1:sha256:" + strings.Repeat("a", 64), PostRef: "files:1:sha256:" + strings.Repeat("b", 64) + ";cm=proven", Outcome: session.OutcomeComplete, Coverage: session.CoverageComplete}}, nil
}

func TestManualCutKeepsOriginalRepairAnchorAfterProvenFix(t *testing.T) {
	s := compactRepairStore{newState("repair")}
	s.messages = append(s.messages,
		protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("before", "write_file", `{}`)}},
		protocol.Message{Role: "tool", ToolCallID: "before", Name: "write_file", Content: strings.Repeat("ab ", 3300)},
		protocol.Message{Role: "assistant", Content: "proposal"},
		protocol.Message{Role: "user", Origin: protocol.OriginCompletionBlocked, Content: "still broken"},
		protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("fix", "write_file", `{}`)}},
		protocol.Message{Role: "tool", ToolCallID: "fix", Name: "write_file", Content: "ok"})
	ctx := t.Context()
	before, err := StreamRepairContextFromStore(ctx, s, "repair", 0)
	if err != nil || before.Stage != RepairStageProvenProgress || before.OriginalMinRequiredSeq != 1 || before.MinRequiredSeq != 4 {
		t.Fatalf("repair fixture: %+v %v", before, err)
	}
	cut, err := PlanCompaction(ctx, s, "repair", taskstate.State{}, "repair", window.Budget{Context: 8000, Output: 1000}, window.Calibration{}, 500, 4)
	if err != nil || cut.FirstSeq != 1 {
		t.Fatalf("cut broke original gate anchor: %+v %v", cut, err)
	}
}

func TestLiveImageMemoryBoundDoesNotDiscardUserInput(t *testing.T) {
	var r run
	img := []protocol.Image{{Data: strings.Repeat("A", 9<<20)}}
	r.appendRow(0, protocol.Message{Role: "user", Images: img})
	for i := 1; i <= 8; i++ {
		r.appendRow(int64(i), protocol.Message{Role: "tool", Content: "summary"})
		r.attachToolImages(img)
	}
	for i, e := range r.transcript {
		if (len(e.Msg.Images) != 0) != (i != 1) || i > 0 && e.Msg.Content != "summary" {
			t.Fatalf("lost user, summary or recent images at %d", i)
		}
	}
}
