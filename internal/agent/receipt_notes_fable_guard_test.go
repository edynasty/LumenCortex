package agent

// Independent review probes (fix/r5-cache-fable-review-20261124): conditions that keep the canonical
// block although every note has its receipt. Each case differs from the first one, which uses the
// receipt projection, in one thing only, so the condition it names is what keeps the block.

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

// fableProjectWithReceipts projects a Full candidate for a run whose transcript is the leading rows
// followed by the successful note_write row of every note of the state.
func fableProjectWithReceipts(t *testing.T, state taskstate.State, leading []protocol.Message) (candidateProjection, taskstate.RenderedBlock) {
	t.Helper()
	const ref = config.ModelRef("test/guard")
	rendered := taskstate.RenderBlock("goal", state, nil)
	canonical := canonicalStepInput{
		SystemPrompt:  "system",
		State:         protocol.Message{Role: "user", Content: rendered.Text},
		ReceiptBase:   rendered.ReceiptBase,
		StateRefs:     rendered.ItemRefs,
		IncludedTools: []StepTool{{Source: "task", Spec: protocol.ToolSpec{Name: toolNoteWrite}}},
	}
	r := &run{ts: state}
	rows := slices.Clone(leading)
	for i, note := range state.Notes {
		id := fmt.Sprintf("w%d", i+1)
		rows = append(rows,
			protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call(id, toolNoteWrite, `{}`)}},
			protocol.Message{Role: "tool", ToolCallID: id, Name: toolNoteWrite, Content: noteReceiptForTest(t, note)},
		)
	}
	for seq, row := range rows {
		r.appendRow(int64(seq), row)
	}
	m := Model{Ref: ref, Context: 64000, Output: 1000, ToolCalling: true}
	cand := Candidate{Ref: ref, Context: 64000, Output: 1000, ToolCalling: true}
	proj, _, err := projectCandidate(r, cand, m, Options{}, canonical, r.transcript, deriveRepairContext(r.transcript, nil), -1)
	if err != nil {
		t.Fatal(err)
	}
	return proj, rendered
}

func TestFableProbeConditionsThatKeepTheCanonicalBlock(t *testing.T) {
	at := time.Date(2026, time.November, 24, 10, 0, 0, 0, time.UTC)
	note := taskstate.Note{ID: "n1", Text: "verified fact", By: taskstate.ByAgent, At: at}
	state := taskstate.State{Notes: []taskstate.Note{note}, NoteSeq: 1}
	task := protocol.Message{Role: "user", Content: "task"}
	boundary := func(origin string) []protocol.Message {
		return []protocol.Message{task, {Role: "user", Origin: origin, Content: origin}}
	}
	answered := func(name, content string) []protocol.Message {
		return []protocol.Message{
			task,
			{Role: "assistant", ToolCalls: []protocol.ToolCall{call("x1", name, `{}`)}},
			{Role: "tool", ToolCallID: "x1", Name: name, Content: content},
		}
	}

	// cut is a state whose block is cut inside the line of its only note: the line starts before the
	// cut, so the note is still a rendered item, and the receipt block would fit the block bound.
	long := taskstate.Note{ID: "n1", Text: strings.Repeat("n", 300), By: taskstate.ByAgent, At: at}
	cut := taskstate.State{Notes: []taskstate.Note{long}, NoteSeq: 1, References: []taskstate.Reference{{
		ID: "r1", Kind: taskstate.RefPath, Target: "docs/pad.md", State: taskstate.RefIncluded, Note: "x",
	}}}
	pad := taskstate.MaxBlockBytes - len(receiptNotesHint) - 32 - len(taskstate.RenderBlock("goal", cut, nil).ReceiptBase)
	cut.References[0].Note = strings.Repeat("x", pad+1)
	cutBlock := taskstate.RenderBlock("goal", cut, nil).Text
	notesStart := strings.Index(cutBlock, "\nNotes (")
	if len(cutBlock) != taskstate.MaxBlockBytes || !strings.HasSuffix(cutBlock, "…[truncated]") ||
		!strings.Contains(cutBlock, "- n1 [agent]: n") || strings.Contains(cutBlock, long.Text) ||
		notesStart < 0 || notesStart+len(receiptNotesHint) > taskstate.MaxBlockBytes {
		t.Fatalf("setup: the block is not cut inside its note line with room for the hint (notes at %d of %d bytes)", notesStart, len(cutBlock))
	}

	for _, tc := range []struct {
		name    string
		state   taskstate.State
		leading []protocol.Message
		receipt bool
	}{
		{"every note has its receipt", state, []protocol.Message{task}, true},
		{"an imported transcript", state, boundary(protocol.OriginImported), false},
		{"a resumed thread", state, boundary(protocol.OriginResume), false},
		{"a turn boundary", state, boundary(protocol.OriginTurn), false},
		{"a refused note_remove call", state, answered(toolNoteRemove, `{"error":"note not found"}`), false},
		{"a note_write result that is not a receipt", state, answered(toolNoteWrite, noteReceiptForTest(t, note)+"\n[hook] checked"), false},
		{"a block cut inside its notes", cut, []protocol.Message{task}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proj, rendered := fableProjectWithReceipts(t, tc.state, tc.leading)
			if !slices.Contains(rendered.ItemRefs, "ts:note:n1") {
				t.Fatalf("setup: the note is not a rendered item: %v", rendered.ItemRefs)
			}
			sent := proj.Window.Messages[len(proj.System)].Content
			want := rendered.Text
			if tc.receipt {
				base, _, _ := strings.Cut(rendered.Text, "\nNotes (")
				want = base + receiptNotesHint
			}
			if proj.ReceiptNotes != tc.receipt || sent != want {
				t.Fatalf("receipt projection = %t, want %t; block sent:\n%s", proj.ReceiptNotes, tc.receipt, sent)
			}
		})
	}
}
