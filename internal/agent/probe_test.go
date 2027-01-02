package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// A canonical transcript and a separately switchable committed mark boundary.
// No fold is present in the raw rows used by the reference repair machine.
type probeHistory struct {
	*memoryStore
	marks   session.ContextState
	records []session.AnsweredExecutionSummary
}

func (s *probeHistory) ContextMarks(context.Context, string) (session.ContextState, error) {
	return s.marks, nil
}
func (s *probeHistory) AppendContextMarks(_ context.Context, _ session.RunOwner, c session.ContextChange) error {
	if c.Expected != s.marks.Revision {
		return session.ErrContextConflict
	}
	for _, m := range c.Marks {
		s.marks.Revision++
		m.Revision = s.marks.Revision
		if m.Kind == "fold" {
			s.marks.Folds = append(s.marks.Folds, m)
			s.marks.Pending = slices.DeleteFunc(s.marks.Pending, func(p session.ContextMark) bool { return p.From == m.From })
		}
	}
	return nil
}
func (s *probeHistory) ListAnsweredExecutions(_ context.Context, _ string, from int64) ([]session.AnsweredExecutionSummary, error) {
	for i, rec := range s.records {
		if rec.AnsweredSeq >= from {
			return s.records[i:], nil
		}
	}
	return nil, nil
}
func (s *probeHistory) ProbeFilePaths(context.Context, []string) ([]string, error) {
	return []string{"main.go"}, nil
}
func (s *probeHistory) exchange(tool, text string) int64 {
	seq := int64(len(s.messages))
	id := fmt.Sprintf("c%d", seq)
	s.messages = append(s.messages,
		protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call(id, tool, `{}`)}},
		protocol.Message{Role: "tool", ToolCallID: id, Name: tool, Content: text})
	if tool == "bash" || tool == "write_file" || tool == toolProbe {
		rec := session.AnsweredExecutionSummary{AnsweredSeq: seq, RequestID: "r" + id, ToolCallID: id, ToolName: tool, ExecutionID: fmt.Sprintf("%032x", seq), Outcome: session.OutcomeComplete, Coverage: session.CoverageComplete}
		if tool == "write_file" {
			rec.PreRef = "files:1:sha256:" + strings.Repeat("1", 64)
			rec.PostRef = "files:1:sha256:" + strings.Repeat("2", 64) + ";cm=proven"
			rec.FileEdgeCount = 1
		}
		s.records = append(s.records, rec)
	}
	return seq
}

func TestProbeDelayedGateRawCausalityAndBatchedResume(t *testing.T) {
	for _, first := range []string{"edit before B1", "first bash in B1", "first edit in B1"} {
		t.Run(first, func(t *testing.T) {
			ctx := t.Context()
			s := &probeHistory{memoryStore: newState("delayed")}
			id := s.state.ID
			var floor int64
			for step := 1; step < 20; step++ {
				if step == 15 && first == "edit before B1" {
					floor = s.exchange("write_file", "edited")
					continue
				}
				s.exchange("read_file", strings.Repeat("a1 ", 1700))
			}
			from := s.exchange(toolProbe, "opened")
			body := "refuted-trace " + strings.Repeat("b1 ", 3700)
			for step := 21; step <= 60; step++ {
				tool := "bash"
				if step == 21 && first == "first edit in B1" {
					tool = "write_file"
				}
				seq := s.exchange(tool, body)
				if step == 21 && first != "edit before B1" {
					floor = seq
				}
			}
			closeSeq := s.exchange(toolProbe, "closed")
			s.messages[closeSeq].ToolCalls = append(s.messages[closeSeq].ToolCalls, call("b2", "read_file", `{"path":"b2.go"}`))
			s.messages = append(s.messages, protocol.Message{Role: "tool", ToolCallID: "b2", Name: "read_file", Content: "B2 survives"})
			cand, model := epochModel(64000)
			repo, _ := probeAnchorWorkspace(t)
			l := Loop{Store: s, Snapshots: repo, Models: map[config.ModelRef]Model{epochRef: model}}
			r := &run{}
			if err := r.loadBatch(ctx, s, id, nil, cand.Context, 7); err != nil {
				t.Fatal(err)
			}
			if r.trimmed == 0 {
				t.Fatal("test must reclaim trimmed A from durable history")
			}
			before, err := r.deriveRepairContext(ctx, s, id)
			if err != nil || before.Active {
				t.Fatalf("premature repair: %+v %v", before, err)
			}
			var close session.ContextChange
			if err := l.closeProbe(ctx, id, Options{}, r, &close, session.ContextMark{Kind: "open", OpenSeq: from, Goal: "B1"}, closeSeq, closeSeq-1, "refuted", "failed"); err != nil || len(close.Marks) != 2 {
				t.Fatalf("expected certified fold at the commit boundary, got %d marks: %v", len(close.Marks), err)
			}
			fold := close.Marks[1]
			fold.Revision = 3
			anchor := fold.Anchor
			if fold.From != from || fold.Through != closeSeq-1 || !strings.Contains(anchor, "unknown=") || !strings.Contains(anchor, "/bash/") {
				t.Fatalf("wrong B1 certificate: %s", anchor)
			}
			s.marks = session.ContextState{Revision: 3, Folds: []session.ContextMark{fold}}
			if err := l.refreshMarks(ctx, id, Options{}, r); err != nil {
				t.Fatal(err)
			}
			if r.trimmed != 0 || r.transcript[0].Seq != 0 {
				t.Fatalf("prefix not reclaimed: trimmed=%d first=%d", r.trimmed, r.transcript[0].Seq)
			}
			for step := 62; step <= 94; step++ {
				seq := s.exchange("read_file", fmt.Sprintf("B2 step %d", step))
				r.appendRow(seq, s.messages[seq])
				r.appendRow(seq+1, s.messages[seq+1])
				if err := r.refreshGroupMutation(ctx, s, id, seq); err != nil {
					t.Fatal(err)
				}
			}
			for _, m := range []protocol.Message{{Role: "assistant", Content: "propose"}, {Role: "user", Origin: protocol.OriginCompletionBlocked, Content: "verify foo.go"}} {
				r.appendRow(int64(len(s.messages)), m)
				s.messages = append(s.messages, m)
			}
			raw, err := StreamRepairContextFromStore(ctx, s, id, 0)
			if err != nil || !raw.Active || raw.MinRequiredSeq != floor || raw.OriginalMinRequiredSeq != floor {
				t.Fatalf("raw repair %+v err=%v, want %d", raw, err, floor)
			}
			project := func(q *run) []byte {
				t.Helper()
				got, err := q.deriveRepairContext(ctx, s, id)
				if err != nil || got != raw {
					t.Fatalf("live/resume repair=%+v; raw=%+v err=%v", got, raw, err)
				}
				p, _, err := projectCandidateForSend(q, cand, model, Options{}, canonicalStepInput{State: protocol.Message{Role: "user", Content: "state"}}, q.transcript, got, got.MinRequiredSeq, -1, true)
				if err != nil || p.FloorRelaxed || p.Window.FirstSeq != 0 || p.MinRequiredSeq != floor || p.Window.LastSeq != int64(len(s.messages)-1) {
					t.Fatalf("strict repair: %v relaxed=%v first=%d min=%d last=%d", err, p.FloorRelaxed, p.Window.FirstSeq, p.MinRequiredSeq, p.Window.LastSeq)
				}
				if p.Window.Messages[p.Window.IndexAfter(from)-1].Content != anchor || p.Window.Messages[p.Window.IndexAfter(closeSeq-1)].ToolCalls[1].Name != "read_file" {
					t.Fatal("close siblings were folded")
				}
				wire, err := json.Marshal(protocol.ProviderRequest{Messages: p.Window.Messages, Tools: p.Tools})
				if err != nil || bytes.Contains(wire, []byte("refuted-trace")) || !bytes.Contains(wire, []byte("B2 survives")) {
					t.Fatalf("unsound fold, marshal error=%v", err)
				}
				return wire
			}
			live := project(r)
			for _, batch := range []int{1, 3, 17, 64, 128, 257} {
				cold := &run{}
				if err := cold.loadBatch(ctx, s, id, nil, cand.Context, batch); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(live, project(cold)) {
					t.Fatalf("cold projection differs at batch %d", batch)
				}
			}
			// A new probe in the protected suffix must not use the exception.
			change := session.ContextChange{}
			if err := l.closeProbe(ctx, id, Options{}, r, &change, session.ContextMark{Kind: "open", OpenSeq: floor, Goal: "late"}, int64(len(s.messages)), int64(len(s.messages)-1), "refuted", ""); err != nil || len(change.Marks) != 1 || change.Marks[0].Kind != "close" {
				t.Fatalf("new repair fold: %+v err=%v", change, err)
			}
		})
	}
}

func TestProbeEchoUsesPhysicalIdentityAndWirePrefix(t *testing.T) {
	r := &run{}
	r.appendRow(0, protocol.Message{Role: "user", Content: "question"})
	add := func(seq int64, id, text string) {
		r.appendAssistant(seq, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call(id, "read_file", `{}`)}}, epochRef, protocol.NewEcho("bound", []byte(id), 5).BoundToPrefix())
		r.appendRow(seq+1, protocol.Message{Role: "tool", Name: "read_file", ToolCallID: id, Content: text})
	}
	add(1, "A", strings.Repeat("aa ", 32000))
	for i := range 40 {
		add(3+int64(2*i), fmt.Sprintf("B1-%d", i), strings.Repeat("b1 ", 3750))
	}
	r.appendRow(83, protocol.Message{Role: "user", Origin: protocol.OriginRuntimeNotice, Content: "notice"})
	add(84, "B2", "b2.go")
	in := window.Input{State: protocol.Message{Role: "user", Content: "State"}, Transcript: r.transcript}
	build := func() window.Result {
		w, err := window.Build(in, window.Budget{Context: 300000})
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	v := runView{first: 0, items: []viewItem{{after: 0, msg: contextView("before A")}, {after: 40, msg: contextView("discard")}, {after: 83, msg: contextView("before B2")}}}
	prior := build()
	wire, _ := v.wire(prior, nil)
	prefix := prefixChain(nil, wire)[3]
	r.bindEcho(1, prefix, 0, nil)
	var err error
	in.Transcript, err = window.ApplyFolds(in.Transcript, []window.Fold{{From: 3, Through: 82, Revision: 3, Anchor: "frozen"}})
	if err != nil {
		t.Fatal(err)
	}
	w := build()
	v = v.forWindow(w)
	wire, _ = v.wire(w, nil)
	chain := prefixChain(nil, wire)
	if len(wire) != 10 || chain[3] != prefix || wire[5].Content != "frozen" || wire[7].Content != "before B2" {
		t.Fatalf("bad wire layout or changed A: %d messages", len(wire))
	}
	r.bindEcho(84, chain[8], 0, nil)
	// Deliberately leave B1's original turn map populated. Even a matching
	// prefix for From must never move an encrypted item onto its anchor.
	r.bindEcho(3, chain[5], 0, nil)
	for _, rows := range [][]window.Entry{r.transcript, in.Transcript} {
		echo, stale := r.requestEchoFrom(rows, w, nil, epochRef, v)
		_, aligned := v.wire(w, echo)
		if len(stale) != 0 || len(aligned) != 10 || string(aligned[3].Data()) != "A" || !aligned[5].IsZero() || string(aligned[8].Data()) != "B2" {
			t.Fatalf("bad echoes: len=%d stale=%v", len(aligned), stale)
		}
	}
	var basis session.NoticeBasis
	runtimeNoticeRefs(nil, w, &basis)
	if len(basis.Visible) != 1 || basis.Visible[0].Seq != 83 {
		t.Fatalf("bad notice ACK: %+v", basis)
	}
}

func TestProbeCanonicalHandoffAndRetraction(t *testing.T) {
	s := &probeHistory{memoryStore: newState("source")}
	a := s.exchange("read_file", "source-body")
	b := s.exchange("read_file", "second-body") + 1
	s.marks.Folds = []session.ContextMark{{Kind: "fold", From: a, Through: b, Revision: 3, Anchor: "private goal and finding"}}
	for _, withheld := range [][]int64{nil, {a + 1}, {b}} {
		r := &run{}
		if err := r.load(t.Context(), s, s.state.ID, withheld, 64000); err != nil {
			t.Fatal(err)
		}
		if len(r.transcript) != 2 {
			t.Fatal("raw interval was resurrected")
		}
		if withheld != nil && (r.transcript[1].Msg.Content != window.WithheldContent || r.transcript[1].FoldRevision != 0) {
			t.Fatal("revocation exposed anchor")
		}
		opts := Options{Summarize: func(_ context.Context, first, last int64, text, _ string) (string, error) {
			if withheld != nil || first != 0 || last != b || !strings.Contains(text, "source-body") || !strings.Contains(text, "second-body") || strings.Contains(text, "private goal") {
				t.Fatalf("wrong summary source %d..%d: %s", first, last, text)
			}
			return "summary", nil
		}}
		h, err := summarizePrefix(t.Context(), s, s.state.ID, opts, r.ts, r.transcript, "")
		if err != nil || (h != nil) != (withheld == nil) {
			t.Fatalf("handoff %v err=%v", h, err)
		}
	}
}

func TestProbeDisjointSplitAndUnsettledBarriers(t *testing.T) {
	s := &probeHistory{memoryStore: newState("segments")}
	repo, _ := probeAnchorWorkspace(t)
	l := Loop{Store: s, Snapshots: repo}
	body := strings.Repeat("ab ", 10000)
	start := s.exchange(toolProbe, "opened")
	s.exchange("bash", body)
	var barriers []int64
	for _, origin := range []string{protocol.OriginSteer, protocol.OriginRuntimeNotice, protocol.OriginTaskResult, protocol.OriginImported, protocol.OriginResume, protocol.OriginTurn} {
		barriers = append(barriers, int64(len(s.messages)))
		s.messages = append(s.messages, protocol.Message{Role: "user", Origin: origin, Content: "keep " + origin})
		s.exchange("read_file", body)
	}
	last := s.exchange("read_file", body)
	closeSeq := s.exchange(toolProbe, "closed")
	r := &run{}
	if err := r.load(t.Context(), s, s.state.ID, nil, 300000); err != nil {
		t.Fatal(err)
	}
	open := session.ContextMark{Kind: "open", OpenSeq: start, Goal: "try it"}
	plan := func(readThrough int64) []session.ContextMark {
		t.Helper()
		var c session.ContextChange
		if err := l.closeProbe(t.Context(), s.state.ID, Options{}, r, &c, open, closeSeq, readThrough, "refuted", "not it"); err != nil {
			t.Fatal(err)
		}
		return c.Marks[1:]
	}
	folds := plan(last - 1)
	if len(folds) != len(barriers)+1 || folds[len(folds)-1].Through != last-1 {
		t.Fatalf("bad split or consumed unread rows: %+v", folds)
	}
	for i, seq := range barriers {
		if folds[i].Through != seq-1 || folds[i+1].From != seq+1 {
			t.Fatalf("swallowed barrier %d", seq)
		}
	}
	r.marks.Pending = []session.ContextMark{folds[1]}
	r.marks.Folds = []session.ContextMark{folds[2]}
	if nested := plan(closeSeq - 1); len(nested) != len(folds)-2 || nested[1].From != folds[3].From {
		t.Fatalf("nested overlap: %+v", nested)
	}
	r.transcript[last+1].Msg.Images = []protocol.Image{{}}
	if segments := plan(closeSeq - 1); segments[len(segments)-1].Through != last-1 {
		t.Fatal("folded image group")
	}
	l.Jobs = &scriptedJobs{answers: [][]ActiveJob{{{ID: "running"}}}}
	if jobs := plan(closeSeq - 1); len(jobs) > 0 {
		t.Fatal("folded while job unsettled")
	}
}

func TestProbeMinimumNetSavings(t *testing.T) {
	s := &probeHistory{memoryStore: newState("threshold")}
	repo, _ := probeAnchorWorkspace(t)
	l := Loop{Store: s, Snapshots: repo}
	a := s.exchange(toolProbe, "opened")
	b := s.exchange("read_file", strings.Repeat("ab ", 10000)) + 1
	open := session.ContextMark{Kind: "open", OpenSeq: a, Goal: "test boundary"}
	plan := func() []session.ContextMark {
		t.Helper()
		var c session.ContextChange
		if err := l.closeProbe(t.Context(), s.state.ID, Options{}, &run{}, &c, open, b+1, b, "abandoned", ""); err != nil {
			t.Fatal(err)
		}
		return c.Marks
	}
	large := plan()
	if len(large) != 2 {
		t.Fatal("large probe not eligible")
	}
	fixed := -window.Estimate(contextView(large[1].Anchor))
	for _, m := range s.messages[a:b] {
		fixed += window.Estimate(m)
	}
	for _, want := range []int{8191, 8192} {
		n := sort.Search(64<<10, func(n int) bool {
			s.messages[b].Content = strings.Repeat("a", n)
			return fixed+window.Estimate(s.messages[b]) >= want
		})
		s.messages[b].Content = strings.Repeat("a", n)
		if fixed+window.Estimate(s.messages[b]) != want || (len(plan()) == 2) != (want == 8192) {
			t.Fatalf("net=%d eligibility wrong", want)
		}
	}
}

// Preserve physical sequence numbers while simulating a missing persisted pair.
type missingProbePair struct{ *probeHistory }

func (s missingProbePair) Transcript(ctx context.Context, id string, from int64, visit func(int64, protocol.Message) error) error {
	return s.memoryStore.Transcript(ctx, id, from, func(seq int64, m protocol.Message) error {
		if seq == 3 || seq == 4 {
			return nil
		}
		return visit(seq, m)
	})
}

func TestProbeResumeRequiresIntactRawInterior(t *testing.T) {
	s := &probeHistory{memoryStore: newState("integrity")}
	for range 3 {
		s.exchange("read_file", "receipt")
	}
	s.marks.Folds = []session.ContextMark{{Kind: "fold", From: 1, Through: 6, Revision: 3, Anchor: "frozen"}}
	for _, batch := range []int{1, 128} {
		if err := (&run{}).loadBatch(t.Context(), missingProbePair{s}, s.state.ID, nil, 64000, batch); !errors.Is(err, window.ErrUnpaired) {
			t.Fatalf("missing raw pair hidden by anchor, batch=%d: %v", batch, err)
		}
	}
	s.messages[4].ToolCallID = "different"
	if err := (&run{}).load(t.Context(), s, s.state.ID, nil, 64000); !errors.Is(err, window.ErrUnpaired) {
		t.Fatalf("mismatched receipt accepted: %v", err)
	}
}

func TestProbeReclaimsActiveEpochDelta(t *testing.T) {
	for _, outcome := range []string{"confirmed", "refuted"} {
		t.Run(outcome, func(t *testing.T) {
			ctx := t.Context()
			s := &probeHistory{memoryStore: newState("host-edit")}
			base, current := "Goal: inspect", "Goal: inspect\nHost note: use offline fixtures"
			delta := session.ContextDelta(base, current, 7)
			s.messages = append(s.messages, delta)
			from := s.exchange(toolProbe, "opened")
			for range 6 {
				s.exchange("read_file", strings.Repeat("ab ", 10000))
			}
			through := s.exchange(toolProbe, "closed") - 1
			cand, m := epochModel(32000)
			l := Loop{Store: s, Models: map[config.ModelRef]Model{epochRef: m}}
			r := &run{epoch: &runContextEpoch{baseline: taskstate.RenderedBlock{Text: base}, latestText: current, deltaSeq: 1, number: 7}}
			if err := r.load(ctx, s, s.state.ID, nil, cand.Context); err != nil {
				t.Fatal(err)
			}
			if r.trimmed == 0 || r.transcript[0].Seq <= 1 {
				t.Fatal("fixture must evict the live update")
			}
			canonical := canonicalStepInput{State: protocol.Message{Role: "user", Content: base}, epochSeq: 2, current: taskstate.RenderedBlock{Text: current}}
			mark := session.ContextMark{Kind: "fold", Revision: 3, OpenSeq: from, From: from, Through: through, Outcome: outcome, Anchor: "frozen"}
			repair := repairContext{MinRequiredSeq: -1}
			if outcome == "confirmed" {
				mark.Kind = "candidate"
				r.marks = session.ContextState{Revision: 3, Pending: []session.ContextMark{mark}}
				s.marks = r.marks
				groups := 0
				if err := l.activateConfirmed(ctx, s.state.ID, "goal", r, Options{Compaction: config.Compaction{ThresholdPercent: 40}}, cand, m, &canonical, repair, -1, &groups); err != nil {
					t.Fatal(err)
				}
			} else {
				s.marks = session.ContextState{Revision: 3, Folds: []session.ContextMark{mark}}
				if err := l.refreshMarks(ctx, s.state.ID, Options{}, r); err != nil {
					t.Fatal(err)
				}
			}
			p, _, err := projectCandidate(r, cand, m, Options{}, canonical, r.transcript, repair, -1)
			if err != nil || p.Window.FirstSeq != 0 || len(p.Window.FoldRevisions) != 1 || p.Window.Messages[p.Window.IndexAfter(1)-1].Content != delta.Content {
				t.Fatalf("reclaimed a retired update in the active epoch: first=%d err=%v", p.Window.FirstSeq, err)
			}
		})
	}
}

func TestProbeConfirmedPressureRefreshesReceiptNote(t *testing.T) {
	s := &probeHistory{memoryStore: newState("note")}
	from := s.exchange(toolNoteWrite, "preserve this constraint")
	through := s.exchange("read_file", strings.Repeat("hi ", 33000)) + 1
	s.exchange(toolProbe, "closed")
	s.marks = session.ContextState{Revision: 3, Pending: []session.ContextMark{{Kind: "candidate", Revision: 3, From: from, Through: through, Outcome: "confirmed", Anchor: "confirmed"}}}
	cand, m := epochModel(64000)
	l := Loop{Store: s, Models: map[config.ModelRef]Model{epochRef: m}}
	r := &run{}
	ctx := t.Context()
	if err := r.load(ctx, s, s.state.ID, nil, cand.Context); err != nil {
		t.Fatal(err)
	}
	base := taskstate.RenderBlock("goal", r.ts, nil)
	r.epoch = &runContextEpoch{latestText: base.Text, baseline: base, deltaSeq: from, number: 1}
	if _, err := l.writeNote(ctx, r, map[string]any{"text": "preserve this constraint"}, time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	canonical := canonicalStepInput{State: protocol.Message{Role: "user", Content: base.Text}, receiptNotes: true, epochSeq: from + 1}
	count := 4
	activate := func(theta int, repair repairContext) {
		t.Helper()
		opts := Options{Compaction: config.Compaction{ThresholdPercent: theta}}
		if err := l.activateConfirmed(ctx, s.state.ID, "goal", r, opts, cand, m, &canonical, repair, -1, &count); err != nil {
			t.Fatal(err)
		}
	}
	activate(95, repairContext{MinRequiredSeq: -1})
	activate(40, repairContext{Active: true, MinRequiredSeq: from})
	if len(s.marks.Folds) != 0 || len(s.marks.Pending) != 1 {
		t.Fatal("activated early or during protected repair")
	}
	activate(40, repairContext{MinRequiredSeq: -1})
	if len(s.marks.Folds) != 1 || len(r.transcript) != 4 || count != 3 || r.transcript[1].Through != through || r.ts.WindowStartSeq != 0 {
		t.Fatalf("wrong folded range or prefix: %d entries, %d groups", len(r.transcript), count)
	}
	p, _, err := projectCandidate(r, cand, m, Options{}, canonical, r.transcript, noRepair, -1)
	if err != nil || len(p.tail) != 1 || p.tail[0].Seq != int64(len(s.messages)) || p.Window.LastSeq != p.tail[0].Seq || p.ReceiptNotes ||
		p.Window.Messages[len(p.System)].Content != base.Text || !session.MatchesContextDelta(p.Window.Messages[len(p.Window.Messages)-1], base.Text, taskstate.Render("goal", r.ts, nil)) ||
		!strings.Contains(p.tail[0].Message.Content, "preserve this constraint") || slices.ContainsFunc(s.messages, session.IsContextDelta) {
		t.Fatalf("receipt note not corrected by exactly one pending update: %v", err)
	}
}
