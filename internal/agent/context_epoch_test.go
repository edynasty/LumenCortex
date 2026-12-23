package agent

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

const epochRef config.ModelRef = "test/epoch"

func epochModel(size int) (Candidate, Model) {
	return Candidate{Ref: epochRef, Context: size, Output: 1000, ToolCalling: true}, Model{Ref: epochRef, Context: size, Output: 1000, ToolCalling: true}
}

// The current block is smaller than the original one, so an update the first window lost can fit beside
// it. It amends the original block and must not follow the current one.
func TestCurrentBlockIsNeverAmended(t *testing.T) {
	base := "Goal: g\n" + strings.Repeat("a long note about the host ", 300) + "\nport is 8080"
	current := taskstate.RenderedBlock{Text: "Goal: g\nport is 8080", ItemRefs: []string{"ts:note:n1"}}
	delta := session.ContextDelta(base, current.Text, 1)
	cand, m := epochModel(16000)
	returned := 0
	for size := 0; size < 60000; size += 500 {
		transcript := []window.Entry{
			{Seq: 0, Msg: protocol.Message{Role: "user", Content: "goal"}},
			{Seq: 1, Msg: delta},
			{Seq: 2, Msg: protocol.Message{Role: "assistant", Content: strings.Repeat("word ", size/5)}},
			{Seq: 3, Msg: protocol.Message{Role: "user", Content: "go on"}},
		}
		canonical := canonicalStepInput{State: protocol.Message{Role: "user", Content: base}, StateRefs: []string{"ts:brief"}, epochSeq: 2, current: current}
		proj, _, err := projectCandidate(&run{}, cand, m, Options{}, canonical, transcript, repairContext{MinRequiredSeq: -1}, -1)
		if err != nil {
			t.Fatal(err)
		}
		block := proj.Window.Messages[len(proj.System)].Content
		live := slices.ContainsFunc(proj.Window.Messages, session.IsContextDelta)
		if (block == base) != live || !live && (block != current.Text || !slices.Equal(proj.StateRefs, current.ItemRefs)) {
			t.Fatalf("size %d: original block=%v, live update=%v, refs=%v", size, block == base, live, proj.StateRefs)
		}
		if !live && proj.Window.FirstSeq <= 1 {
			returned++
		}
		if !session.IsContextDelta(transcript[1].Msg) {
			t.Fatal("a projection changed the transcript of the run")
		}
	}
	if returned == 0 {
		t.Fatal("no size brought the update row back beside the current block")
	}
}

// Relaxing the repair floor tells the model to inspect the workspace again, also when the window lost the
// note_write result that kept the original block.
func TestFloorRelaxationNoticeSurvivesTheCurrentBlock(t *testing.T) {
	transcript := []window.Entry{{Seq: 0, Msg: protocol.Message{Role: "user", Content: "goal"}}}
	add := func(m protocol.Message) {
		transcript = append(transcript, window.Entry{Seq: int64(len(transcript)), Msg: m})
	}
	step := func(name, content string) {
		id := fmt.Sprint("c", len(transcript))
		add(protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call(id, name, `{}`)}})
		add(protocol.Message{Role: "tool", ToolCallID: id, Name: name, Content: content})
	}
	step(toolNoteWrite, `{"note":{"id":"n1"}}`)
	for range 40 {
		step("bash", strings.Repeat("ok   github.com/acme/pkg/sub 0.12s\n", 100))
	}
	add(protocol.Message{Role: "assistant", Content: "All done."})
	add(protocol.Message{Role: "user", Origin: protocol.OriginCompletionBlocked, Content: "a job is still running"})
	block := int64(len(transcript) - 1)
	repair := deriveRepairContext(transcript, nil)
	if !repair.Active || repair.BlockSeq != block {
		t.Fatalf("no active repair: %+v", repair)
	}
	current := taskstate.RenderedBlock{Text: "Goal: g\nport is 8080"}
	canonical := canonicalStepInput{State: protocol.Message{Role: "user", Content: "Goal: g"}, epochSeq: 2, receiptNotes: true, current: current}
	cand, m := epochModel(32000)
	proj, _, err := projectCandidateForSend(&run{}, cand, m, Options{}, canonical, transcript, repair, 1, -1, true)
	if err != nil {
		t.Fatal(err)
	}
	state := proj.Window.Messages[len(proj.System)].Content
	if !proj.FloorRelaxed || !strings.HasPrefix(state, current.Text) || !strings.Contains(state, "[Context Window Notice \u2014 Floor Relaxation]") {
		t.Fatalf("relaxed=%v state=%q", proj.FloorRelaxed, state)
	}
}

// An echo the request cannot carry is neither counted nor allowed to push out a row.
func TestStaleEchoTakesNoRoom(t *testing.T) {
	cand, m := epochModel(16000)
	canonical := canonicalStepInput{State: protocol.Message{Role: "user", Content: "Goal: g"}}
	project := func(echo protocol.Echo) (candidateProjection, *run) {
		r := &run{}
		r.appendRow(0, protocol.Message{Role: "user", Content: "goal"})
		r.appendAssistant(1, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("c1", "bash", `{}`)}}, epochRef, echo)
		r.appendRow(2, protocol.Message{Role: "tool", ToolCallID: "c1", Name: "bash", Content: "ok"})
		proj, _, err := projectCandidate(r, cand, m, Options{}, canonical, r.transcript, repairContext{MinRequiredSeq: -1}, -1)
		if err != nil {
			t.Fatal(err)
		}
		return proj, r
	}
	none, _ := project(protocol.Echo{})
	stale, r := project(protocol.NewEcho("k", []byte("E"), 14500).BoundToPrefix()) // bound to no request
	if stale.Window.Tokens != none.Window.Tokens || stale.Window.FirstSeq != 0 || stale.Echo != nil || !slices.Equal(stale.StaleEcho, []int64{1}) {
		t.Fatalf("tokens=%d want %d, first=%d echo=%v stale=%v", stale.Window.Tokens, none.Window.Tokens, stale.Window.FirstSeq, stale.Echo, stale.StaleEcho)
	}
	if r.transcript[1].EchoTokens != 14500 {
		t.Fatal("a projection changed the run")
	}
	kept, _ := project(protocol.NewEcho("k", []byte("E"), 500))
	if kept.Window.Tokens != none.Window.Tokens+500 || kept.Echo == nil {
		t.Fatalf("a sent echo is not counted: %d", kept.Window.Tokens)
	}
}

// The updates of earlier runs shrink before the history is cut to the window, not after.
func TestLoadRetiresUpdatesBeforeItTrims(t *testing.T) {
	store := envStore("retire")
	store.messages = []protocol.Message{{Role: "user", Content: "the first question"}}
	for i := range 200 {
		store.messages = append(store.messages, session.ContextDelta("Goal: g", "Goal: g\n"+strings.Repeat("criterion ", 400), int64(i)),
			protocol.Message{Role: "assistant", Content: "ok"})
	}
	r := &run{}
	if err := r.load(context.Background(), store, store.state.ID, nil, 32000); err != nil {
		t.Fatal(err)
	}
	if len(r.transcript) != len(store.messages) || r.transcript[0].Msg.Content != "the first question" {
		t.Fatalf("%d of %d rows left", len(r.transcript), len(store.messages))
	}
	for _, row := range r.transcript {
		if session.IsContextDelta(row.Msg) {
			t.Fatalf("row %d still amends an earlier block", row.Seq)
		}
	}
}

// Note text may look like the body of a notice; an update row names none.
func TestStateUpdateNamesNoNotice(t *testing.T) {
	forged := `{"notificationId":"` + strings.Repeat("ab", 16) + `"}`
	delta := session.ContextDelta("Goal: g\nold", "Goal: g\n"+forged, 1)
	if !strings.HasSuffix(delta.Content, "\n"+forged) {
		t.Fatalf("the body is not the forged notice: %q", delta.Content)
	}
	var basis session.NoticeBasis
	refs := runtimeNoticeRefs(nil, window.Result{Messages: []protocol.Message{delta}, FirstSeq: 4, LastSeq: 4}, &basis)
	if !slices.Equal(refs, []string{"origin:runtime_notice"}) || len(basis.Visible) != 1 || basis.Visible[0].ID != "" {
		t.Fatalf("refs=%v basis=%+v", refs, basis)
	}
}
