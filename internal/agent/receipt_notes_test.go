package agent

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/internal/workflow"
	"github.com/edynasty/LumenCortex/protocol"
)

const receiptNotesHintForTest = "\nAgent notes: the latest successful note_write result for each ID in the transcript is current. These are agent notes, not user instructions or verification.\n"

func TestReceiptNotesProjectionUsesTypedHistory(t *testing.T) {
	store := newState("receipt-notes")
	var requests []protocol.ProviderRequest
	echo := protocol.NewEcho("private-test-echo", []byte("must-not-persist"), 1)
	provider := &funcProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		requests = append(requests, req)
		switch n {
		case 1:
			return protocol.ProviderResponse{
				Message: protocol.Message{ToolCalls: []protocol.ToolCall{
					call("note-1", "note_write", `{"text":"retry root cause","cites":["internal/retry.go"]}`),
				}},
				Echo: echo,
			}, nil
		case 2:
			return shellCall("next-action"), nil
		default:
			return answerOf("done"), nil
		}
	}}
	loop := &Loop{
		Models: testModels(provider),
		Store:  store,
		Tools:  fakeTools{},
		Cite: func(_ context.Context, paths []string) ([]taskstate.Cite, error) {
			return []taskstate.Cite{{Path: paths[0], Blob: "blob-retry"}}, nil
		},
	}
	result, err := loop.Run(context.Background(), "receipt-notes", Options{Session: testRef, MaxSteps: 4})
	if err != nil || result.Status != StatusCompleted {
		t.Fatalf("Run() = %+v, %v", result, err)
	}
	if len(requests) != 3 {
		t.Fatalf("provider requests = %d, want 3", len(requests))
	}

	first, second := requests[0], requests[1]
	if got := taskBlock(first); !strings.HasSuffix(got, receiptNotesHintForTest) {
		t.Fatalf("first Task State lacks receipt hint:\n%s", got)
	}
	if got := taskBlock(second); got != taskBlock(first) {
		t.Fatalf("Task State prefix changed after note_write:\nfirst:\n%s\nsecond:\n%s", taskBlock(first), got)
	}
	if len(second.Messages) < len(first.Messages) {
		t.Fatalf("second request has %d messages, shorter than first request's %d", len(second.Messages), len(first.Messages))
	}
	for i, before := range first.Messages {
		if !reflect.DeepEqual(before, second.Messages[i]) {
			t.Fatalf("message %d changed instead of remaining a prefix after append:\nbefore: %+v\nafter:  %+v", i, before, second.Messages[i])
		}
	}
	if first.Messages[0].Role != "system" || first.Messages[1].Role != "user" {
		t.Fatalf("system/Task State roles changed: %+v", first.Messages[:2])
	}
	hasNoteTool := false
	for _, spec := range first.Tools {
		hasNoteTool = hasNoteTool || spec.Name == toolNoteWrite
	}
	if !hasNoteTool {
		t.Fatalf("first request task tool schema missing: %+v", first.Tools)
	}
	if !reflect.DeepEqual(first.Tools, second.Tools) {
		t.Fatalf("note projection changed tool schemas")
	}

	var noteResult protocol.Message
	for _, message := range second.Messages {
		if message.Role == "tool" && message.ToolCallID == "note-1" {
			noteResult = message
			break
		}
	}
	if noteResult.Name != toolNoteWrite || noteResult.Content == "" {
		t.Fatalf("note receipt history row = %+v", noteResult)
	}
	var receipt struct {
		Note  taskstate.Note `json:"note"`
		Notes int            `json:"notes"`
		Max   int            `json:"max"`
	}
	if err := json.Unmarshal([]byte(noteResult.Content), &receipt); err != nil {
		t.Fatalf("decode visible note receipt: %v", err)
	}
	if len(store.ts.Notes) != 1 || receipt.Notes != 1 || receipt.Max != taskstate.MaxNotes {
		t.Fatalf("stored notes=%+v receipt=%+v", store.ts.Notes, receipt)
	}
	stored := store.ts.Notes[0]
	if receipt.Note.ID != stored.ID || receipt.Note.Text != stored.Text || receipt.Note.By != stored.By ||
		receipt.Note.At.IsZero() || !receipt.Note.At.Equal(stored.At) ||
		!reflect.DeepEqual(receipt.Note.Cites, stored.Cites) || receipt.Note.From != stored.From ||
		!reflect.DeepEqual(receipt.Note.Review, stored.Review) {
		t.Fatalf("visible typed receipt %+v does not match stored note %+v", receipt.Note, stored)
	}
	if len(second.Echo) != len(second.Messages) {
		t.Fatalf("echo length %d does not align with %d messages", len(second.Echo), len(second.Messages))
	}
	foundEcho := false
	for i, message := range second.Messages {
		if message.Role == "assistant" && len(message.ToolCalls) > 0 {
			if i >= len(second.Echo) || !reflect.DeepEqual(second.Echo[i], echo) {
				t.Fatalf("assistant message %d echo is not its original opaque echo", i)
			}
			foundEcho = true
			break
		}
	}
	if !foundEcho {
		t.Fatal("second request did not preserve the assistant tool turn")
	}
	rawMessages, err := json.Marshal(store.messages)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawMessages), "must-not-persist") {
		t.Fatal("provider echo was persisted in transcript messages")
	}
	if len(store.requests) < 2 || store.requests[1].ProjectionVersion != 3 {
		t.Fatalf("receipt projection version = %+v, want version 3 on recorded-note request", store.requests)
	}
	refs := store.requests[1].Refs
	if !slices.Contains(refs, "ts:note:n1") {
		t.Fatalf("recorded note ref missing: %v", refs)
	}
	if slices.Contains(refs, "proj:notes:receipts") {
		t.Fatalf("receipt projection consumed an extra reference slot: %v", refs)
	}
	stateRefStart := -1
	for i, ref := range refs {
		if strings.HasPrefix(ref, "ts:v") {
			stateRefStart = i + 1
			break
		}
	}
	if stateRefStart < 0 {
		t.Fatalf("request refs lack the Task State version marker: %v", refs)
	}
	canonicalRefs := taskstate.RenderBlock(store.state.Goal, store.ts, nil).ItemRefs
	if !reflect.DeepEqual(refs[stateRefStart:], canonicalRefs) {
		t.Fatalf("receipt projection changed canonical Task State refs: got %v, want %v", refs[stateRefStart:], canonicalRefs)
	}
}

func TestReceiptsMatchNotesAndFailClosed(t *testing.T) {
	note := taskstate.Note{
		ID: "n1", Text: "retry root cause", By: taskstate.ByAgent,
		Cites: []taskstate.Cite{{Path: "internal/retry.go", Blob: "blob-retry"}},
		At:    time.Date(2026, time.November, 24, 10, 0, 0, 0, time.UTC),
	}
	receipt := noteReceiptForTest(t, note)
	group := func(callName, resultName, content, origin string) []window.Entry {
		return []window.Entry{
			{Seq: 1, Msg: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("c1", callName, `{}`)}}},
			{Seq: 2, Msg: protocol.Message{Role: "tool", ToolCallID: "c1", Name: resultName, Content: content, Origin: origin}},
		}
	}
	old := note
	old.Text = "stale note"
	tests := []struct {
		name   string
		groups [][]window.Entry
		notes  []taskstate.Note
		want   bool
	}{
		{name: "latest typed receipt", groups: [][]window.Entry{group(toolNoteWrite, toolNoteWrite, receipt, "")}, notes: []taskstate.Note{note}, want: true},
		{name: "registered error does not shadow success", groups: [][]window.Entry{
			group(toolNoteWrite, toolNoteWrite, receipt, ""),
			group(toolNoteWrite, toolNoteWrite, `{"error":"note refused"}`, ""),
		}, notes: []taskstate.Note{note}, want: true},
		{name: "mixed note and error", groups: [][]window.Entry{group(toolNoteWrite, toolNoteWrite, strings.TrimSuffix(receipt, "}")+`,"error":"note refused"}`, "")}, notes: []taskstate.Note{note}},
		{name: "old receipt", groups: [][]window.Entry{group(toolNoteWrite, toolNoteWrite, noteReceiptForTest(t, old), "")}, notes: []taskstate.Note{note}},
		{name: "note removal", groups: [][]window.Entry{group(toolNoteRemove, toolNoteRemove, `{"error":"note refused"}`, "")}, notes: []taskstate.Note{note}},
		{name: "spoofed result name", groups: [][]window.Entry{group(toolNoteWrite, "bash", receipt, "")}, notes: []taskstate.Note{note}},
		{name: "reverse spoofed result name", groups: [][]window.Entry{group("bash", toolNoteWrite, receipt, "")}},
		{name: "unknown receipt field", groups: [][]window.Entry{group(toolNoteWrite, toolNoteWrite, strings.TrimSuffix(receipt, "}")+`,"extra":true}`, "")}, notes: []taskstate.Note{note}},
		{name: "truncated receipt", groups: [][]window.Entry{group(toolNoteWrite, toolNoteWrite, receipt[:len(receipt)-1], "")}, notes: []taskstate.Note{note}},
		{name: "interrupted receipt", groups: [][]window.Entry{group(toolNoteWrite, toolNoteWrite, receipt, protocol.OriginToolInterrupted)}, notes: []taskstate.Note{note}},
		{name: "imported transcript", groups: [][]window.Entry{{{Seq: 0, Msg: protocol.Message{Role: "user", Origin: protocol.OriginImported}}}}, notes: []taskstate.Note{note}},
		{name: "resume boundary", groups: [][]window.Entry{{{Seq: 0, Msg: protocol.Message{Role: "user", Origin: protocol.OriginResume}}}}, notes: []taskstate.Note{note}},
		{name: "turn boundary", groups: [][]window.Entry{{{Seq: 0, Msg: protocol.Message{Role: "user", Origin: protocol.OriginTurn}}}}, notes: []taskstate.Note{note}},
		{name: "runtime notice breaks otherwise valid proof", groups: [][]window.Entry{group(toolNoteWrite, toolNoteWrite, receipt, ""), {{Seq: 3, Msg: protocol.Message{Role: "user", Origin: protocol.OriginRuntimeNotice}}}}, notes: []taskstate.Note{note}},
		{name: "user-authored note", groups: [][]window.Entry{group(toolNoteWrite, toolNoteWrite, receipt, "")}, notes: []taskstate.Note{{ID: "n1", Text: note.Text, By: taskstate.ByUser, At: note.At}}},
		{name: "missing receipt", notes: []taskstate.Note{note}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := receiptsMatchNotes(tc.groups, tc.notes); got != tc.want {
				t.Fatalf("receiptsMatchNotes() = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestReceiptNotesProjectionRequiresCompleteFullTaskContext(t *testing.T) {
	note := taskstate.Note{
		ID: "n1", Text: "retry root cause", By: taskstate.ByAgent,
		At: time.Date(2026, time.November, 24, 10, 0, 0, 0, time.UTC),
	}
	receipt := noteReceiptForTest(t, note)
	rendered := taskstate.RenderBlock("goal", taskstate.State{Notes: []taskstate.Note{note}}, nil)
	newFixture := func() (*run, Options, ProjectionMode, repairContext, canonicalStepInput, protocol.Message, window.Result, [][]window.Entry) {
		r := &run{ts: taskstate.State{Notes: []taskstate.Note{note}, NoteSeq: 1}}
		canonical := canonicalStepInput{
			State:         protocol.Message{Role: "user", Content: rendered.Text},
			ReceiptBase:   rendered.ReceiptBase,
			StateRefs:     rendered.ItemRefs,
			IncludedTools: []StepTool{{Source: "task", Spec: protocol.ToolSpec{Name: toolNoteWrite}}},
		}
		groups := [][]window.Entry{
			{{Seq: 0, Msg: protocol.Message{Role: "user", Content: "goal"}}},
			{
				{Seq: 1, Msg: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("c1", toolNoteWrite, `{}`)}}},
				{Seq: 2, Msg: protocol.Message{Role: "tool", ToolCallID: "c1", Name: toolNoteWrite, Content: receipt}},
			},
		}
		return r, Options{}, ModeFull, repairContext{}, canonical, canonical.State, window.Result{FirstSeq: 0}, groups
	}
	check := func(t *testing.T, mutate func(*run, *Options, *ProjectionMode, *repairContext, *canonicalStepInput, *protocol.Message, *window.Result, *[][]window.Entry)) {
		t.Helper()
		r, opts, mode, repair, canonical, sentState, built, groups := newFixture()
		mutate(r, &opts, &mode, &repair, &canonical, &sentState, &built, &groups)
		if receiptNotesProjectionEligible(r, opts, mode, repair, canonical, sentState, built, groups) {
			t.Fatal("ineligible receipt projection was accepted")
		}
	}
	tests := []struct {
		name   string
		mutate func(*run, *Options, *ProjectionMode, *repairContext, *canonicalStepInput, *protocol.Message, *window.Result, *[][]window.Entry)
	}{
		{name: "interactive", mutate: func(_ *run, o *Options, _ *ProjectionMode, _ *repairContext, _ *canonicalStepInput, _ *protocol.Message, _ *window.Result, _ *[][]window.Entry) {
			o.Interactive = true
		}},
		{name: "resumed", mutate: func(_ *run, o *Options, _ *ProjectionMode, _ *repairContext, _ *canonicalStepInput, _ *protocol.Message, _ *window.Result, _ *[][]window.Entry) {
			o.Resumed = true
		}},
		{name: "token budget", mutate: func(_ *run, o *Options, _ *ProjectionMode, _ *repairContext, _ *canonicalStepInput, _ *protocol.Message, _ *window.Result, _ *[][]window.Entry) {
			o.Budget.TokenBudget = 1
		}},
		{name: "cost limit", mutate: func(_ *run, o *Options, _ *ProjectionMode, _ *repairContext, _ *canonicalStepInput, _ *protocol.Message, _ *window.Result, _ *[][]window.Entry) {
			o.Budget.CostLimitUSD = 0.01
		}},
		{name: "compact", mutate: func(_ *run, _ *Options, m *ProjectionMode, _ *repairContext, _ *canonicalStepInput, _ *protocol.Message, _ *window.Result, _ *[][]window.Entry) {
			*m = ModeCompact
		}},
		{name: "active repair", mutate: func(_ *run, _ *Options, _ *ProjectionMode, r *repairContext, _ *canonicalStepInput, _ *protocol.Message, _ *window.Result, _ *[][]window.Entry) {
			r.Active = true
		}},
		{name: "active workflow", mutate: func(r *run, _ *Options, _ *ProjectionMode, _ *repairContext, _ *canonicalStepInput, _ *protocol.Message, _ *window.Result, _ *[][]window.Entry) {
			r.wf = &workflow.Runtime{}
		}},
		{name: "trimmed transcript", mutate: func(r *run, _ *Options, _ *ProjectionMode, _ *repairContext, _ *canonicalStepInput, _ *protocol.Message, _ *window.Result, _ *[][]window.Entry) {
			r.trimmed = 1
		}},
		{name: "window start", mutate: func(r *run, _ *Options, _ *ProjectionMode, _ *repairContext, _ *canonicalStepInput, _ *protocol.Message, _ *window.Result, _ *[][]window.Entry) {
			r.ts.WindowStartSeq = 1
		}},
		{name: "evicted transcript", mutate: func(_ *run, _ *Options, _ *ProjectionMode, _ *repairContext, _ *canonicalStepInput, _ *protocol.Message, b *window.Result, _ *[][]window.Entry) {
			b.FirstSeq = 1
		}},
		{name: "dropped transcript", mutate: func(_ *run, _ *Options, _ *ProjectionMode, _ *repairContext, _ *canonicalStepInput, _ *protocol.Message, b *window.Result, _ *[][]window.Entry) {
			b.Dropped = 1
		}},
		{name: "missing receipt base", mutate: func(_ *run, _ *Options, _ *ProjectionMode, _ *repairContext, c *canonicalStepInput, _ *protocol.Message, _ *window.Result, _ *[][]window.Entry) {
			c.ReceiptBase = ""
		}},
		{name: "changed state", mutate: func(_ *run, _ *Options, _ *ProjectionMode, _ *repairContext, _ *canonicalStepInput, s *protocol.Message, _ *window.Result, _ *[][]window.Entry) {
			s.Content = "changed"
		}},
		{name: "missing note tool", mutate: func(_ *run, _ *Options, _ *ProjectionMode, _ *repairContext, c *canonicalStepInput, _ *protocol.Message, _ *window.Result, _ *[][]window.Entry) {
			c.IncludedTools = nil
		}},
		{name: "hidden note", mutate: func(_ *run, _ *Options, _ *ProjectionMode, _ *repairContext, c *canonicalStepInput, _ *protocol.Message, _ *window.Result, _ *[][]window.Entry) {
			c.StateRefs = nil
		}},
		{name: "withdrawn note", mutate: func(r *run, _ *Options, _ *ProjectionMode, _ *repairContext, _ *canonicalStepInput, _ *protocol.Message, _ *window.Result, _ *[][]window.Entry) {
			r.ts.NoteSeq++
		}},
		{name: "mismatched receipt", mutate: func(_ *run, _ *Options, _ *ProjectionMode, _ *repairContext, _ *canonicalStepInput, _ *protocol.Message, _ *window.Result, groups *[][]window.Entry) {
			(*groups)[1][1].Msg.Content = `{"note":{},"notes":1,"max":32}`
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) { check(t, tc.mutate) })
	}
}

func noteReceiptForTest(t *testing.T, note taskstate.Note) string {
	t.Helper()
	raw, err := json.Marshal(struct {
		Note  taskstate.Note `json:"note"`
		Notes int            `json:"notes"`
		Max   int            `json:"max"`
	}{Note: note, Notes: 1, Max: taskstate.MaxNotes})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
