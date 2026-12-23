package agent

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// assertReceiptDescribesSent checks the projection's facts against the messages and tools projectCandidate
// sends: digests in order of the system messages and the visible State message, and the offered tools.
func assertReceiptDescribesSent(t *testing.T, proj candidateProjection, receipt *PromptProjection) {
	t.Helper()
	if receipt == nil {
		t.Fatal("receipt is nil for a non-empty request id")
	}
	if receipt.Mode != proj.Mode || receipt.ReceiptNotes != proj.ReceiptNotes || receipt.FloorRelaxed != proj.FloorRelaxed {
		t.Fatalf("receipt flags %+v disagree with the sent projection (mode %s, receiptNotes %v, floorRelaxed %v)", receipt, proj.Mode, proj.ReceiptNotes, proj.FloorRelaxed)
	}
	sent := proj.Window.Messages
	if len(sent) < len(proj.System)+1 {
		t.Fatalf("sent window has %d messages for %d system messages", len(sent), len(proj.System))
	}
	var want []string
	for i, msg := range proj.System {
		if sent[i].Content != msg.Content {
			t.Fatalf("system message %d is not the sent message", i)
		}
		want = append(want, digestOf([]byte(msg.Content)))
	}
	want = append(want, digestOf([]byte(sent[len(proj.System)].Content)))
	if !reflect.DeepEqual(receipt.PrefixDigests, want) {
		t.Fatalf("prefix digests = %v, want %v", receipt.PrefixDigests, want)
	}
	if receipt.ToolsDigest != toolSpecsDigest(proj.Tools) {
		t.Fatalf("tools digest %s does not describe the offered tools", receipt.ToolsDigest)
	}
}

func TestCandidateProjectionReceiptDescribesEachSentMode(t *testing.T) {
	t.Run("compact", func(t *testing.T) {
		const ref8k = config.ModelRef("test/m-8k")
		m8 := Model{Ref: ref8k, Context: 8000, Output: 1000, ToolCalling: true}
		cand8 := Candidate{Ref: ref8k, Context: 8000, Output: 1000, ToolCalling: true}
		canonical := canonicalStepInput{
			SystemPrompt: strings.Repeat("word ", 2700),
			State:        protocol.Message{Role: "user", Content: "Goal: stay read-only"},
		}
		r := &run{}
		r.appendRow(0, protocol.Message{Role: "user", Content: strings.Repeat("older optional row ", 80)})
		r.appendRow(1, protocol.Message{Role: "user", Content: "newest user prompt"})
		proj, _, err := projectCandidate(r, cand8, m8, Options{}, canonical, r.transcript, deriveRepairContext(r.transcript, nil), -1)
		if err != nil {
			t.Fatal(err)
		}
		if proj.Mode != ModeCompact || proj.ReceiptNotes || proj.FloorRelaxed {
			t.Fatalf("proj = {Mode:%s ReceiptNotes:%v FloorRelaxed:%v}, want compact without receipt notes", proj.Mode, proj.ReceiptNotes, proj.FloorRelaxed)
		}
		assertReceiptDescribesSent(t, proj, proj.receipt("req-compact"))
	})

	t.Run("receipt", func(t *testing.T) {
		const ref200 = config.ModelRef("test/m-200k")
		m200 := Model{Ref: ref200, Context: 200000, Output: 8000, ToolCalling: true}
		cand200 := Candidate{Ref: ref200, Context: 200000, Output: 8000, ToolCalling: true}
		note := taskstate.Note{
			ID: "n1", Text: "retry root cause", By: taskstate.ByAgent,
			At: time.Date(2026, time.November, 24, 10, 0, 0, 0, time.UTC),
		}
		rendered := taskstate.RenderBlock("goal", taskstate.State{Notes: []taskstate.Note{note}}, nil)
		canonical := canonicalStepInput{
			SystemPrompt: "You are an agent.",
			State:        protocol.Message{Role: "user", Content: taskstate.RenderBlock("goal", taskstate.State{}, nil).Text},
			StateRefs:    rendered.ItemRefs,
			epochSeq:     2,
			receiptNotes: true,
			current:      rendered,
		}
		r := &run{ts: taskstate.State{Notes: []taskstate.Note{note}, NoteSeq: 1}}
		transcript := []window.Entry{
			{Seq: 0, Msg: protocol.Message{Role: "user", Content: "goal"}},
			{Seq: 1, Msg: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("c1", toolNoteWrite, `{}`)}}},
			{Seq: 2, Msg: protocol.Message{Role: "tool", ToolCallID: "c1", Name: toolNoteWrite, Content: `{"note":{"id":"n1"}}`}},
			{Seq: 3, Msg: protocol.Message{Role: "assistant", Content: "noted"}},
		}
		proj, _, err := projectCandidate(r, cand200, m200, Options{}, canonical, transcript, deriveRepairContext(transcript, nil), -1)
		if err != nil {
			t.Fatal(err)
		}
		if got := proj.Window.Messages[len(proj.System)].Content; !proj.ReceiptNotes || got != canonical.State.Content {
			t.Fatalf("ReceiptNotes=%v; the State message changed although the window shows the note: %q", proj.ReceiptNotes, got)
		}
		// Without the row that wrote it, the note goes back into the State message.
		evicted, _, err := projectCandidate(r, cand200, m200, Options{}, canonical, transcript[3:], deriveRepairContext(transcript, nil), -1)
		if err != nil {
			t.Fatal(err)
		}
		if got := evicted.Window.Messages[len(evicted.System)].Content; evicted.ReceiptNotes || got != rendered.Text {
			t.Fatalf("ReceiptNotes=%v; the evicted note is not in the State message: %q", evicted.ReceiptNotes, got)
		}
		assertReceiptDescribesSent(t, proj, proj.receipt("req-receipt"))
	})

	t.Run("private echo never reaches the record", func(t *testing.T) {
		const sentinel = "SENTINEL-PRIVATE-ECHO-7f3a"
		const ref200 = config.ModelRef("test/m-200k")
		m200 := Model{Ref: ref200, Context: 200000, Output: 8000, ToolCalling: true}
		cand200 := Candidate{Ref: ref200, Context: 200000, Output: 8000, ToolCalling: true}
		canonical := canonicalStepInput{SystemPrompt: "You are an agent.", State: protocol.Message{Role: "user", Content: "Goal: echo"}}
		r := &run{}
		r.appendRow(0, protocol.Message{Role: "user", Content: "question"})
		proj, _, err := projectCandidate(r, cand200, m200, Options{}, canonical, r.transcript, deriveRepairContext(r.transcript, nil), -1)
		if err != nil {
			t.Fatal(err)
		}
		proj.Echo = []protocol.Echo{protocol.NewEcho("thinking", []byte(sentinel), 4)}
		receipt := proj.receipt("req-echo")
		raw, err := json.Marshal(struct {
			Receipt *PromptProjection `json:"receipt"`
			Record  stepRecord        `json:"record"`
		}{receipt, stepRecord{Step: 1, Projection: receipt}})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), sentinel) {
			t.Fatalf("private echo was persisted in the step record: %s", raw)
		}
	})

	t.Run("no request id", func(t *testing.T) {
		if (candidateProjection{}).receipt("") != nil {
			t.Fatal("a projection without a request id must not describe a request")
		}
	})
}
