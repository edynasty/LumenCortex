package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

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
