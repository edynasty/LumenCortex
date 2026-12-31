package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// Charge admission, the selected candidate and its receipt to the same step.
// Only the immutable catalog and the run's already-priced history outlive it.
func BenchmarkStepProjection(b *testing.B) {
	_, m := epochModel(128000)
	opts := Options{Session: m.Ref, Failover: []config.ModelRef{"test/second", "test/third"}}
	l := Loop{Health: NewHealth(nil), Models: map[config.ModelRef]Model{m.Ref: m, opts.Failover[0]: m, opts.Failover[1]: m}}
	seed := canonicalStepInput{SystemPrompt: strings.Repeat("project instructions\n", 400), State: protocol.Message{Role: "user", Content: strings.Repeat("task item\n", 200)}}
	for i := range 32 {
		spec := probeSpec()
		spec.Name = fmt.Sprint("tool_", i)
		seed.IncludedTools = append(seed.IncludedTools, StepTool{Spec: spec, Source: "builtin", Included: true})
	}
	r := &run{}
	for i := range 128 {
		id := fmt.Sprint(i)
		r.appendRow(int64(2*i), protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call(id, "tool_0", `{}`)}})
		r.appendRow(int64(2*i+1), protocol.Message{Role: "tool", ToolCallID: id, Content: "result"})
	}
	b.ReportAllocs()
	for b.Loop() {
		c := seed
		c.prefix = c.stepPrefix()
		cands, _ := l.candidatesByStaticPrefix(opts, c)
		p, _, err := projectCandidateForSend(r, cands[0], m, opts, c, r.transcript, noRepair, -1, -1, false)
		if err != nil || p.contextBudget(false, 0, 0) == nil {
			b.Fatalf("projection: %v", err)
		}
	}
}

func TestStepProjectionPricesFollowPresentationAndState(t *testing.T) {
	_, large := epochModel(128000)
	_, small := epochModel(8000)
	small.Ref = "test/small"
	short := large
	short.Ref, short.Presentation.ToolDescriptions = "test/short", config.ProfileCompact
	opts := Options{Session: small.Ref, Failover: []config.ModelRef{large.Ref, short.Ref}}
	l := Loop{Health: NewHealth(nil), Models: map[config.ModelRef]Model{small.Ref: small, large.Ref: large, short.Ref: short}}
	c := canonicalStepInput{
		Layers:        []SystemLayer{{Text: "full project rules", CompactText: "rules"}},
		State:         protocol.Message{Role: "user", Content: "state"},
		retiredSteers: []protocol.Message{{Role: "user", Origin: protocol.OriginSteer, Content: "pinned"}},
		IncludedTools: []StepTool{
			{Spec: protocol.ToolSpec{Name: "read_file", Description: strings.Repeat("read ", 4200)}},
			{Spec: protocol.ToolSpec{Name: "mcp__ops__list", Permission: "read", Description: "List.\n### Example:\n```json\n{\"namespace\":\"prod\"}\n```\nReturns pod names. (MCP server: ops)"}},
		},
	}
	c.prefix = c.stepPrefix()
	cands, decision := l.candidatesByStaticPrefix(opts, c)
	var inputs candidatesInputs
	if err := json.Unmarshal(decision.Inputs, &inputs); err != nil || len(cands) != 3 || cands[0].Ref != small.Ref || cands[1].Ref != large.Ref || cands[2].Ref != short.Ref {
		t.Fatalf("admission: %v, %v", cands, err)
	}
	r := &run{}
	r.appendRow(0, protocol.Message{Role: "user", Content: "goal"})
	for _, cand := range cands {
		pref, mode := config.ProfileCompact, ModeCompact
		if cand.Ref == large.Ref {
			pref, mode = "", ModeFull
		}
		compactSystem := buildSystemMessages("", projectLayers(c.Layers, ModeCompact), "")
		compact := window.Input{System: compactSystem, State: c.State, Pinned: c.retiredSteers, ToolTokens: window.Estimate(presentStepTools(c.IncludedTools, pref, ModeCompact))}
		if got, want := inputs.CompactFixedByModel[cand.Ref], window.Fixed(compact); got != want {
			t.Fatalf("%s admission cost %d, want %d", cand.Ref, got, want)
		}
		updated := c
		updated.State.Content += strings.Repeat(" inbox edit", 20)
		p, d, err := projectCandidate(r, cand, l.Models[cand.Ref], opts, updated, r.transcript, noRepair, -1)
		if err != nil || p.Mode != mode || ReplayDecision(d) != nil {
			t.Fatalf("%s mode %s, error %v", cand.Ref, p.Mode, err)
		}
		b := p.contextBudget(false, 0, 0)
		if b == nil || b.Tools != window.Estimate(presentStepTools(c.IncludedTools, pref, mode)) || b.System != window.Estimate(p.System[0])+window.Estimate(p.System[1]) || b.State != window.Estimate(updated.State) || b.History != window.Estimate(c.retiredSteers[0])+window.GroupTokens(r.transcript) || b.System+b.Tools+b.State+b.History != p.Window.Tokens {
			t.Fatalf("%s budget does not describe the projection: %+v", cand.Ref, b)
		}
	}
}

func TestWorkingTokensProjection(t *testing.T) {
	cand, m := epochModel(1000000)
	c := canonicalStepInput{State: protocol.Message{Role: "user", Content: "task"}, IncludedTools: []StepTool{{Spec: protocol.ToolSpec{Name: "read_file"}}}}
	for _, tc := range []struct {
		name    string
		working int
		pkg     string
		compact bool
		cal     window.Calibration
		want    int
	}{
		{"daily", 272000, "", false, window.Calibration{}, 255000},
		{"compact", 272000, config.PackageAnthropicMessages, true, window.Calibration{}, 254488},
		{"calibrated", 320000, "", false, window.Calibration{Estimated: 2, Observed: 3}, 199999},
		{"maximum calibration", 320000, "", true, window.Calibration{Estimated: 1, Observed: 4}, 119999},
		{"catalog ceiling", 1000000, "", false, window.Calibration{}, 1000000 - 1000 - 62500 - 7718},
		{"auto", 0, "", false, window.Calibration{}, 1000000 - 1000 - 62500 - 7718},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &run{ts: taskstate.State{WorkingTokens: tc.working}}
			r.calibration = map[config.ModelRef]window.Calibration{cand.Ref: tc.cal}
			r.appendRow(0, protocol.Message{Role: "user", Content: "goal"})
			model := m
			model.ProviderPkg = tc.pkg
			if tc.compact {
				model.Presentation.ToolDescriptions = config.ProfileCompact
			}
			p, _, err := projectCandidate(r, cand, model, Options{}, c, r.transcript, noRepair, -1)
			if err != nil {
				t.Fatal(err)
			}
			b := p.contextBudget(false, 0, 0)
			if (p.Mode == ModeCompact) != tc.compact || b == nil || b.UsableLimit != tc.want || b.ContextLimit != 1000000 || b.ContextLimit-b.OutputReserve-b.EffectiveMargin != tc.want || b.System+b.State+b.Tools+b.History != p.Window.Tokens || p.Window.Tokens > b.UsableLimit {
				t.Fatalf("mode=%s, budget=%+v, want U=%d", p.Mode, b, tc.want)
			}
			r.transcriptCap = map[config.ModelRef]int{cand.Ref: 512}
			p, _, err = projectCandidate(r, cand, model, Options{}, c, r.transcript, noRepair, -1)
			if err != nil || p.Window.Available != 512 {
				t.Fatalf("retry allowance=%d, err=%v", p.Window.Available, err)
			}
		})
	}
}

// Exercise the live inbox rather than constructing a fresh run for each W.
func TestWorkingTokensReversible(t *testing.T) {
	s := newState("aperture")
	s.ts.WorkingTokens = 1000000
	s.messages[0].Content = "original instruction"
	for i := range 10 {
		id := fmt.Sprint("old", i)
		s.messages = append(s.messages, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call(id, "read_file", `{}`)}},
			protocol.Message{Role: "tool", Name: "read_file", ToolCallID: id, Content: strings.Repeat("xy ", 36000)})
	}
	s.messages = append(s.messages, protocol.Message{Role: "assistant", Content: "reviewed"}, protocol.Message{Role: "user", Content: "continue"})
	s.thoughts = map[int64]string{1: "display-only-private-thought"}
	settings := []int{272000, 640000, 0}
	p := &funcProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		raw, err := json.Marshal(req.Messages)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "original instruction") != (n != 2) || strings.Contains(string(raw), "display-only-private-thought") || strings.Contains(string(raw), "workingTokens") {
			t.Fatalf("step %d: wrong history or leaked private state", n)
		}
		if n > len(settings) {
			return answerOf("done"), nil
		}
		edit, err := taskstate.DecodeEdit([]byte(fmt.Sprintf(`{"workingTokens":%d}`, settings[n-1])))
		if err != nil {
			t.Fatal(err)
		}
		s.inbox = append(s.inbox, taskstate.QueuedEdit{Seq: int64(n), Edit: edit})
		return toolStep(call(fmt.Sprint("read", n), "read_file", `{"path":"f"}`)), nil
	}}
	m := testModel(testRef, p)
	m.Context, m.Output = 1000000, 1000
	l := Loop{Models: map[config.ModelRef]Model{testRef: m}, Store: s, Tools: &sizedTools{sizes: []int{100}}}
	opts := Options{Session: testRef, Interactive: true, MaxSteps: 4, Compaction: config.Compaction{ThresholdPercent: 85, MethodOrder: []string{"shake", "summary", "trim"}},
		Summarize: func(context.Context, int64, int64, string, string) (string, error) {
			t.Fatal("soft shrink paid for a handoff")
			return "", nil
		}}
	res, err := l.Run(t.Context(), s.state.ID, opts)
	if err != nil || res.Final != "done" || p.n != 4 || s.ts.WindowStartSeq != 0 || s.ts.ShakeBeforeSeq != 0 || s.ts.Handoff != nil || s.ts.WorkingTokens != 0 || l.Models[testRef].Context != 1000000 {
		t.Fatalf("non-reversible shrink: calls=%d state=%+v err=%v", p.n, s.ts, err)
	}
	var steps []json.RawMessage
	for i, want := range []int{928782, 255000, 600000, 928782} {
		record := s.steps[int64(i+1)].(stepRecord)
		if record.ContextBudget.UsableLimit != want || (record.Window.FirstSeq > 0) != (i == 1) || record.ContextBudget.ContextLimit != 1000000 {
			t.Fatalf("step %d first=%d budget=%+v", i, record.Window.FirstSeq, record.ContextBudget)
		}
		b, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		steps = append(steps, b)
	}
	assertAllStepsVerify(t, steps)
}

func TestWorkingTokensRepairRoom(t *testing.T) {
	cand, m := epochModel(1000000)
	r := &run{ts: taskstate.State{WorkingTokens: 272000}}
	rows := []window.Entry{
		{Seq: 0, Msg: protocol.Message{Role: "user", Content: "repair"}},
		{Seq: 1, Msg: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("fix", "write_file", `{}`)}}},
		{Seq: 2, Msg: protocol.Message{Role: "tool", Name: "write_file", ToolCallID: "fix", Content: strings.Repeat("ab ", 500000)}},
		{Seq: 3, Msg: protocol.Message{Role: "assistant", Content: "proposal"}},
		{Seq: 4, Msg: protocol.Message{Role: "user", Origin: protocol.OriginCompletionBlocked, Content: "verify"}},
	}
	c := canonicalStepInput{State: protocol.Message{Role: "user", Content: "goal"}}
	repair := deriveRepairContext(rows, map[int64]MutationEvidence{1: MutationProven})
	if !repair.NewestIsBlock || repair.MinRequiredSeq != 1 {
		t.Fatalf("no causal floor: %+v", repair)
	}
	p, _, err := projectCandidateForSend(r, cand, m, Options{}, c, rows, repair, 1, -1, false)
	if err != nil || p.FloorRelaxed || p.Window.FirstSeq != 1 || p.UsableInput != p.Fixed+window.GroupTokens(rows[1:]) || p.UsableInput < 450000 || p.UsableInput > 600000 {
		t.Fatalf("repair window %d U=%d err=%v", p.Window.FirstSeq, p.UsableInput, err)
	}
	a := attempt{Model: m, Window: p.Window, aperture: p.aperture, ContextBudget: p.contextBudget(false, 0, 0), unscaledInput: cand.Context - p.GuardTokens - cand.Output, gateSlack: p.EffectiveGateSlack}
	if room := r.stepRoom(a); room != 255000-p.Fixed || room >= a.Window.Available {
		t.Fatalf("preview borrowed repair capacity: %d", room)
	}
	// Without a gate the last unanswered tool result independently needs the same loan.
	unread, _, err := projectCandidate(r, cand, m, Options{}, c, rows[:3], noRepair, -1)
	if err != nil || unread.Window.FirstSeq != 1 || unread.UsableInput != unread.Fixed+window.GroupTokens(rows[1:3]) {
		t.Fatalf("unread tool truncated: first=%d U=%d err=%v", unread.Window.FirstSeq, unread.UsableInput, err)
	}
}

func TestWorkingTokensEarlyNote(t *testing.T) {
	cand, m := epochModel(1000000)
	r := &run{ts: taskstate.State{WorkingTokens: 272000}}
	for i := range 5 {
		r.appendRow(int64(i), protocol.Message{Role: "user", Content: "begin"})
	}
	r.appendRow(5, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("n", "note_write", `{"text":"remember this"}`)}})
	r.appendRow(6, protocol.Message{Role: "tool", ToolCallID: "n", Name: "note_write", Content: "remember this"})
	r.appendRow(7, protocol.Message{Role: "user", Content: strings.Repeat("ab ", 300000)})
	r.appendRow(8, protocol.Message{Role: "assistant", Content: "ack"})
	r.appendRow(9, protocol.Message{Role: "user", Content: "continue"})
	current := taskstate.RenderedBlock{Text: "Goal: g\nNote: remember this", ItemRefs: []string{"ts:note:n1"}}
	c := canonicalStepInput{State: protocol.Message{Role: "user", Content: "Goal: g"}, epochSeq: 6, receiptNotes: true, current: current}
	p, _, err := projectCandidate(r, cand, m, Options{}, c, r.transcript, noRepair, -1)
	if err != nil || p.UsableInput != 255000 || p.Window.FirstSeq <= 5 || p.ReceiptNotes || p.Window.Messages[len(p.System)].Content != current.Text {
		t.Fatalf("note pinned old history: first=%d U=%d err=%v", p.Window.FirstSeq, p.UsableInput, err)
	}
}

func TestWorkingTokensAdaptiveRetention(t *testing.T) {
	for _, tc := range []struct{ w, usable, fixed, configured, want int }{
		{0, 800000, 4000, 0, 338000}, {0, 800000, 4000, 64000, 64000},
		{272000, 255000, 4000, 0, 64000},
		{640000, 600000, 4000, 0, 126500}, {1000000, 980000, 4000, 0, 200000},
		{640000, 600000, 4000, 64000, 64000}, {8000, 7000, 1000, 0, 2475},
	} {
		m := maintenanceWatermark(tc.usable, 85)
		if got := keepRecentTokens(config.Compaction{KeepRecentTokens: tc.configured}, window.Calibration{}, tc.w, m, tc.fixed, tc.usable-tc.fixed); got != tc.want {
			t.Errorf("%+v: got %d", tc, got)
		}
	}
}
