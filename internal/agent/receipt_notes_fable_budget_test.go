package agent

// Independent review probes (fix/r5-cache-fable-review-20261124): the receipt block and the budgets.
// projectCandidate substitutes the receipt block after the window is built, so the block bound, the
// candidate's usable input and the window accounting are checked on its result.

import (
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// fableProject projects one candidate of the given context size for a run whose transcript is one
// user row. Without receipts the receipt base is withheld, which leaves the canonical projection of
// the same inputs.
func fableProject(state taskstate.State, row string, context int, receipts bool) (candidateProjection, error) {
	const ref = config.ModelRef("test/budget")
	rendered := taskstate.RenderBlock("goal", state, nil)
	canonical := canonicalStepInput{
		SystemPrompt:  "system",
		State:         protocol.Message{Role: "user", Content: rendered.Text},
		StateRefs:     rendered.ItemRefs,
		IncludedTools: []StepTool{{Source: "task", Spec: protocol.ToolSpec{Name: toolNoteWrite}}},
	}
	if receipts {
		canonical.ReceiptBase = rendered.ReceiptBase
	}
	r := &run{ts: state}
	r.appendRow(0, protocol.Message{Role: "user", Content: row})
	m := Model{Ref: ref, Context: context, Output: 1000, ToolCalling: true}
	cand := Candidate{Ref: ref, Context: context, Output: 1000, ToolCalling: true}
	proj, _, err := projectCandidate(r, cand, m, Options{}, canonical, r.transcript, deriveRepairContext(r.transcript, nil), -1)
	return proj, err
}

// With no notes the receipt block is the canonical block plus the hint, so it is the larger of the
// two. Over context sizes down to the one where the canonical window stops fitting, the request
// never exceeds the candidate's usable input: the canonical block is kept exactly where the hint
// does not fit, and the window accounting is that of the block that was sent.
func TestFableProbeReceiptBlockStaysWithinTheUsableInput(t *testing.T) {
	state := taskstate.State{}
	row := strings.Repeat("word ", 400)
	rendered := taskstate.RenderBlock("goal", state, nil)
	hintTokens := window.Estimate(protocol.Message{Role: "user", Content: rendered.ReceiptBase + receiptNotesHint}) -
		window.Estimate(protocol.Message{Role: "user", Content: rendered.Text})
	if hintTokens <= 0 {
		t.Fatalf("hint tokens = %d, want the receipt block to be the larger one", hintTokens)
	}
	var receipt, keptForHeadroom int
	crossed := false
	for context := 6000; context > 1000; context-- {
		canonicalProj, err := fableProject(state, row, context, false)
		if err != nil || canonicalProj.Mode != ModeFull {
			crossed = true
			break
		}
		proj, err := fableProject(state, row, context, true)
		if err != nil {
			t.Fatalf("context %d: %v", context, err)
		}
		if proj.Window.Tokens > proj.UsableInput {
			t.Fatalf("context %d: the window has %d tokens, the usable input is %d", context, proj.Window.Tokens, proj.UsableInput)
		}
		sent := proj.Window.Messages[len(proj.System)]
		fits := canonicalProj.Window.Tokens+hintTokens <= canonicalProj.UsableInput
		delta := 0
		want := rendered.Text
		if fits {
			delta, want = hintTokens, rendered.ReceiptBase+receiptNotesHint
			receipt++
		} else {
			keptForHeadroom++
		}
		if proj.ReceiptNotes != fits || sent.Content != want {
			t.Fatalf("context %d: receipt projection = %t with the hint fitting = %t; block:\n%s", context, proj.ReceiptNotes, fits, sent.Content)
		}
		if proj.Window.Tokens != canonicalProj.Window.Tokens+delta ||
			proj.Window.Available != canonicalProj.Window.Available-delta ||
			proj.Fixed != canonicalProj.Fixed+delta {
			t.Fatalf("context %d: tokens/available/fixed = %d/%d/%d, canonical %d/%d/%d, block delta %d", context,
				proj.Window.Tokens, proj.Window.Available, proj.Fixed,
				canonicalProj.Window.Tokens, canonicalProj.Window.Available, canonicalProj.Fixed, delta)
		}
	}
	if !crossed || receipt == 0 || keptForHeadroom == 0 {
		t.Fatalf("sweep crossed the fit boundary = %t with %d receipt and %d headroom-kept projections", crossed, receipt, keptForHeadroom)
	}
}

// The receipt block is bounded like the canonical block: a block the hint would push past
// MaxBlockBytes stays canonical.
func TestFableProbeReceiptBlockStaysWithinTheBlockBound(t *testing.T) {
	// stateOf returns a state without notes whose block is exactly size bytes: the note of one
	// included reference pads it.
	stateOf := func(size int) taskstate.State {
		state := taskstate.State{References: []taskstate.Reference{{
			ID: "r1", Kind: taskstate.RefPath, Target: "docs/pad.md", State: taskstate.RefIncluded, Note: "x",
		}}}
		pad := size - len(taskstate.RenderBlock("goal", state, nil).Text) + 1
		state.References[0].Note = strings.Repeat("x", pad)
		return state
	}
	for _, tc := range []struct {
		name    string
		size    int
		receipt bool
	}{
		{"the hint fits", taskstate.MaxBlockBytes - len(receiptNotesHint), true},
		{"the hint is one byte too long", taskstate.MaxBlockBytes - len(receiptNotesHint) + 1, false},
		{"the block is full", taskstate.MaxBlockBytes, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := stateOf(tc.size)
			rendered := taskstate.RenderBlock("goal", state, nil)
			if len(rendered.Text) != tc.size || rendered.ReceiptBase != rendered.Text {
				t.Fatalf("block = %d bytes with a receipt base of %d, want %d for both", len(rendered.Text), len(rendered.ReceiptBase), tc.size)
			}
			proj, err := fableProject(state, "goal", 64000, true)
			if err != nil {
				t.Fatal(err)
			}
			sent := proj.Window.Messages[len(proj.System)].Content
			want := rendered.Text
			if tc.receipt {
				want = rendered.ReceiptBase + receiptNotesHint
			}
			if len(sent) > taskstate.MaxBlockBytes || proj.ReceiptNotes != tc.receipt || sent != want {
				t.Fatalf("receipt projection = %t, block of %d bytes, want %t within %d", proj.ReceiptNotes, len(sent), tc.receipt, taskstate.MaxBlockBytes)
			}
		})
	}
}
