package agent

import (
	"context"
	"encoding/json"
	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestR3MismatchedPairedNoteKeepsState(t *testing.T) {
	for _, field := range []string{"text", "timestamp"} {
		const ref200 = config.ModelRef("test/m-200k")
		m200 := Model{Ref: ref200, Context: 200000, Output: 8000, ToolCalling: true}
		cand200 := Candidate{Ref: ref200, Context: 200000, Output: 8000, ToolCalling: true}
		note := taskstate.Note{
			ID: "n1", Text: "retry root cause", By: taskstate.ByAgent,
			At: time.Date(2026, time.November, 24, 10, 0, 0, 0, time.UTC),
		}
		earlier := note
		earlier.Text = "old observation"
		if field == "timestamp" {
			earlier = note
			earlier.At = note.At.Add(-time.Second)
		}
		rendered := taskstate.RenderBlock("goal", taskstate.State{Notes: []taskstate.Note{note}}, nil)
		canonical := canonicalStepInput{
			SystemPrompt:  "You are an agent.",
			State:         protocol.Message{Role: "user", Content: rendered.Text},
			ReceiptBase:   rendered.ReceiptBase,
			StateRefs:     rendered.ItemRefs,
			IncludedTools: []StepTool{{Source: "task", Spec: protocol.ToolSpec{Name: toolNoteWrite}}},
		}
		r := &run{ts: taskstate.State{Notes: []taskstate.Note{note}, NoteSeq: 1}}
		transcript := []window.Entry{
			{Seq: 0, Msg: protocol.Message{Role: "user", Content: "goal"}},
			{Seq: 1, Msg: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("c1", toolNoteWrite, `{}`)}}},
			{Seq: 2, Msg: protocol.Message{Role: "tool", ToolCallID: "c1", Name: toolNoteWrite, Content: noteReceiptForTest(t, earlier)}},
		}
		proj, _, err := projectCandidate(r, cand200, m200, Options{}, canonical, transcript, deriveRepairContext(transcript, nil), -1)
		if err != nil || proj.Mode != ModeFull || proj.ReceiptNotes || proj.Window.FirstSeq != 0 || proj.Window.Dropped != 0 {
			t.Fatalf("paired note with unequal %s: expected full non-projected state", field)
		}
		if got := proj.Window.Messages[len(proj.System)].Content; got != rendered.Text || !strings.Contains(got, note.Text) {
			t.Fatalf("%s: current note not retained verbatim", field)
		}
	}
}

func TestR3FullRequestMatchesEnvelope(t *testing.T)    { r3Wire(t, ModeFull, 200000) }
func TestR3CompactRequestMatchesEnvelope(t *testing.T) { r3Wire(t, ModeCompact, 32768) }
func r3Wire(t *testing.T, want ProjectionMode, contextSize int) {
	t.Helper()
	store := envStore("r3-wire")
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("accepted")}}
	models := testModels(provider)
	model := models[testRef]
	model.Context = contextSize
	model.Output = 4096
	models[testRef] = model
	loop := Loop{Models: models, Store: store, Tools: fakeTools{}}
	full := strings.Repeat("The widget contains a round dial and a blue screw.\n", 2400)
	compact := "A dial and screw."
	opts := Options{Session: testRef, RunID: "r3-run", MaxSteps: 2, Interactive: true, SystemLayers: []SystemLayer{{Kind: "project-instructions", Source: "AGENTS.md", Text: full, CompactText: compact}}}
	result, err := loop.Run(context.Background(), "r3-wire", opts)
	if err != nil || result.Status != StatusCompleted || len(provider.seen) != 1 || len(store.steps) != 1 || len(store.envelopes()) != 1 {
		t.Fatalf("%s: not a single answered request", want)
	}
	req := provider.seen[0]
	env := store.envelopes()[0]
	step, ok := store.steps[1].(stepRecord)
	if !ok || step.Window == nil || step.Projection == nil || step.ModelRef != testRef {
		t.Fatal("step lacks matching receipt or window")
	}
	receipt := step.Projection
	if receipt.Mode != want || receipt.RequestID == "" || receipt.RequestID != env.RequestID || env.RunID != opts.RunID || env.Step != 1 || env.Attempt != 0 || env.State != session.RequestAnswered || env.AnsweredSeq == nil || *env.AnsweredSeq != 1 {
		t.Fatalf("%s: wrong projection or identity", want)
	}
	if env.FirstSeq == nil || env.LastSeq == nil || *env.FirstSeq != 0 || *env.LastSeq != 0 || step.Window.FirstSeq != 0 || step.Window.Dropped != 0 {
		t.Fatal("transcript window diverged")
	}
	if len(req.Messages) != 4 || len(req.Tools) == 0 || req.Messages[0].Role != "system" || req.Messages[1].Role != "system" || req.Messages[2].Role != "user" || req.Messages[3].Role != "user" {
		t.Fatal("wrong system/state/transcript structure")
	}
	layer := full
	if want == ModeCompact {
		layer = compact
	}
	if req.Messages[1].Content != layer || !strings.Contains(req.Messages[2].Content, store.state.Goal) || req.Messages[3].Content != store.state.Goal {
		t.Fatal("candidate layer, state or transcript mismatch")
	}
	var digests []string
	tokens := window.Estimate(req.Tools)
	for i, msg := range req.Messages {
		tokens += window.Estimate(msg)
		if i < 3 {
			digests = append(digests, digestOf([]byte(msg.Content)))
		}
	}
	var bounds windowPrefixInputs
	var decision windowPrefixOutput
	hits := 0
	for _, d := range step.Decisions {
		if d.Rule == RuleWindowPrefix {
			hits++
			if json.Unmarshal(d.Inputs, &bounds) != nil || json.Unmarshal(d.Output, &decision) != nil {
				t.Fatal("bad window decision")
			}
		}
	}
	if hits != 1 || bounds.Ref != testRef || decision.Mode != want || bounds.RequiredTranscript != window.Estimate(req.Messages[3]) {
		t.Fatal("window target, mode or transcript cost")
	}
	fixed, usable := bounds.FullFixed, bounds.UsableFull
	if want == ModeCompact {
		fixed, usable = bounds.CompactFixed, bounds.UsableCompact
	}
	pool := contextSize - OutputBudget(opts.MaxTokens, Candidate{Ref: testRef, Context: contextSize, Output: model.Output, ToolCalling: true}) - GuardTokens(contextSize, model.ProviderPkg, len(req.Tools))
	effective := EffectiveGateSlack(pool, fixed, BaseGateSlack(model, opts.Presentation, want), 0, repairContext{})
	if usable != pool-effective || tokens > usable || tokens != fixed+bounds.RequiredTranscript || window.Estimate(req.Tools) <= 0 {
		t.Fatal("output, tool, guard, slack or candidate budget mismatch")
	}
	gotTools := toolSpecsDigest(req.Tools)
	if !slices.Equal(receipt.PrefixDigests, digests) || receipt.ToolsDigest != gotTools || env.ToolSpecsDigest != gotTools || step.Window.Tokens != tokens || tokens > contextSize || !slices.Contains(env.Refs, "proj:mode:"+string(want)) {
		t.Fatal("wire accounting, mode or digests do not match request")
	}
}
func TestR3TurnEndPreservesOpenObligations(t *testing.T) {
	ctx := context.Background()
	for _, gated := range []bool{false, true} {
		store := newState("r3-turn")
		var wf []byte
		if gated {
			wf = []byte(`{"id":"draft","facts":{"ready":false},"actions":{"done":{"terminal":true,"completeWhen":{"fact":"ready","equals":true}}}}`)
		}
		store.seed(t, wf, []byte(`{"workUnits":[{"id":"draft","goal":"draft the memo"}]}`))
		if gated {
			wfBefore, werr := store.ts.RestoreWorkflow()
			if werr != nil || wfBefore == nil || wfBefore.CanFinish() {
				t.Fatal("missing unfinished workflow before text")
			}
		}
		before := store.ts.Units().Incomplete()
		if len(before) != 1 || before[0].ID != "draft" {
			t.Fatal("missing open precondition")
		}
		provider := &scriptedProvider{responses: []protocol.ProviderResponse{answer("ready to discuss"), answer("not finished")}}
		result, err := (&Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}).Run(ctx, "r3-turn", Options{Session: testRef, Interactive: true, MaxSteps: 2})
		if gated {
			wfAfter, werr := store.ts.RestoreWorkflow()
			if werr != nil || wfAfter == nil || wfAfter.CanFinish() || store.cause["kind"] != KindMaxSteps {
				t.Fatal("lost unfinished workflow or unexpected last stop")
			}
			rows := blockedRows(store)
			if err == nil || result.Status != StatusInterrupted || store.state.Status != StatusInterrupted || len(provider.seen) != 2 || len(rows) < 1 || !strings.HasPrefix(rows[0], "Workflow contract rejected completion") {
				t.Fatal("unfinished workflow did not continue after text response")
			}
			found := false
			for _, m := range provider.seen[1].Messages {
				if m.Content == rows[0] {
					found = true
				}
			}
			if !found {
				t.Fatal("missing continuation in actual second call")
			}
		} else if err != nil || result.Status != StatusCompleted || result.Final != "ready to discuss" || len(provider.seen) != 1 || len(blockedRows(store)) != 0 {
			t.Fatal("conversation did not end normally")
		}
		remaining := store.ts.Units().Incomplete()
		if len(remaining) != 1 || remaining[0].ID != "draft" || store.ts.Resolution.State != taskstate.ResolutionOpen {
			t.Fatal("turn ended the outstanding work")
		}
	}
}
