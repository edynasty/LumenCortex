package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

func maintenanceHistory() *memoryStore {
	s := newState("maintenance")
	for i := range 12 {
		s.messages = append(s.messages,
			protocol.Message{Role: "user", Content: fmt.Sprintf("turn-%02d ", i) + strings.Repeat("ab ", 900)},
			protocol.Message{Role: "assistant", Content: "ack"})
	}
	s.messages = append(s.messages, protocol.Message{Role: "user", Content: "unread request"})
	return s
}

func TestManualMaintenanceSummaryAndFallbacks(t *testing.T) {
	for _, method := range []string{"summary", "withheld", "budget", "failed", "oversize", "cancelled", "remote", ""} {
		t.Run(method, func(t *testing.T) {
			s := maintenanceHistory()
			var state taskstate.State
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			opts := Options{Compaction: config.Compaction{KeepRecentTokens: 1600}, Summarize: func(_ context.Context, first, last int64, text, focus string) (string, error) {
				calls++
				if first != 0 || last < first || last >= int64(len(s.messages)-3) || focus != "api" || len(text) > 24<<10 || !utf8.ValidString(text) || strings.Contains(text, "turn-11") || !strings.Contains(text, "turn-00") {
					t.Errorf("wrong source %d..%d, size %d, focus %q", first, last, len(text), focus)
				}
				switch method {
				case "failed":
					return "not a valid handoff", errors.New("unavailable")
				case "oversize":
					return strings.Repeat("x", 8193), nil
				case "cancelled":
					cancel()
				}
				return "handoff-marker", nil
			}}
			if method == "withheld" {
				opts.Withheld = []int64{1}
			}
			if method == "budget" {
				opts.Budget.MaxModelRequests = 1
			}
			strategy := "summary"
			if method == "remote" || method == "" {
				strategy = method
			}
			report, err := PlanMaintenance(ctx, s, s.state.ID, &state, "goal", window.Budget{Context: 24000, Output: 2000}, window.Calibration{}, 0, 0, opts, strategy, "api")
			if method == "cancelled" {
				if !errors.Is(err, context.Canceled) || state.WindowStartSeq != 0 || state.Handoff != nil {
					t.Fatalf("cancel changed state: %+v, %v", report, err)
				}
				return
			}
			if err != nil || report.After >= report.Before || report.FirstSeq != state.WindowStartSeq || report.FirstSeq < 1 || report.FirstSeq > int64(len(s.messages)-3) {
				t.Fatalf("bad suffix: %+v, %v", report, err)
			}
			if method == "summary" {
				if calls != 1 || report.Method != "summary" || state.Handoff == nil || state.Handoff.LastSeq >= state.WindowStartSeq {
					t.Fatalf("missing summary or invalid source: %+v, calls %d", report, calls)
				}
			} else {
				want := 0
				if method == "failed" || method == "oversize" {
					want = 1
				}
				if report.Method != "trim" || state.Handoff != nil || calls != want {
					t.Fatalf("bad fallback: %+v, calls %d", report, calls)
				}
			}
		})
	}
}

func TestAutoHandoffOnlyAtDispatchAndNeverWhenWithheld(t *testing.T) {
	s := maintenanceHistory()
	calls := 0
	opts := Options{Session: testRef, Interactive: true,
		Compaction: config.Compaction{ThresholdPercent: 90, ModelThresholds: map[string]int{string(testRef): 40}, KeepRecentTokens: 1600, MethodOrder: []string{"remote", "summary", "trim"}},
		Summarize: func(_ context.Context, first, last int64, text, focus string) (string, error) {
			calls++
			if focus != "" || !strings.Contains(text, "turn-00") || strings.Contains(text, "turn-11") || first < 0 || last >= int64(len(s.messages)-3) {
				t.Errorf("bad automatic source %d..%d", first, last)
			}
			return "handoff-marker", nil
		},
	}
	p := &scriptedProvider{responses: []protocol.ProviderResponse{{}, answerOf("done")}}
	model := testModel(testRef, p)
	model.Context, model.Output = 24000, 2000
	l := Loop{Store: s, Models: map[config.ModelRef]Model{testRef: model}, Tools: fakeTools{}}
	res, err := l.Run(t.Context(), s.state.ID, opts)
	if err != nil || res.Status != StatusCompleted || len(p.seen) != 2 || calls != 1 || s.ts.Handoff == nil || !slices.Contains(s.reasons, taskstate.ReasonContextCompact) {
		t.Fatalf("handoff: %v %v, requests %d, summaries %d, reasons %v", res.Status, err, len(p.seen), calls, s.reasons)
	}
	for _, req := range p.seen {
		wire, _ := json.Marshal(req.Messages)
		if !strings.Contains(taskBlock(req), "handoff-marker") || !strings.Contains(string(wire), "turn-11") || strings.Contains(string(wire), "turn-00") || !strings.Contains(string(wire), "unread request") {
			t.Fatal("handoff did not replace just the eligible prefix")
		}
	}
	r := &run{ts: s.ts}
	opts.Withheld = []int64{1}
	if err := r.load(t.Context(), s, s.state.ID, opts.Withheld, model.Context); err != nil {
		t.Fatal(err)
	}
	cand := Candidate{Ref: testRef, Context: model.Context, Output: model.Output, ToolCalling: true}
	canonical := canonicalStepInput{State: protocol.Message{Role: "user", Content: "task"}}
	proj, _, err := projectCandidate(r, cand, model, opts, canonical, r.transcript, noRepair, -1)
	raw, _ := json.Marshal(proj.Window.Messages)
	if err != nil || strings.Contains(string(raw), "handoff-marker") || !strings.Contains(string(raw), "turn-11") || calls != 1 {
		t.Fatalf("withheld projection leaked or lost recent context: %v", err)
	}
}

func TestShakeCarriesOnlyMetadataAcrossRequests(t *testing.T) {
	for _, manual := range []bool{false, true} {
		s := newState("shake")
		body := `{"path":"src/file.go","content":"` + strings.Repeat("prior-body ", 2700) + `"}`
		s.messages = append(s.messages,
			protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("c", "read_file", `{}`)}},
			protocol.Message{Role: "tool", ToolCallID: "c", Name: "read_file", Content: body},
			protocol.Message{Role: "user", Content: "recent " + strings.Repeat("ab ", 400)},
			protocol.Message{Role: "assistant", Content: "ack"},
			protocol.Message{Role: "user", Content: "go on"})
		opts := Options{Session: testRef, Interactive: true, Compaction: config.Compaction{
			ThresholdPercent: 30, KeepRecentTokens: 900, MethodOrder: []string{"shake", "summary", "trim"},
		}, Summarize: func(context.Context, int64, int64, string, string) (string, error) {
			t.Fatal("a successful shake must stop the strategy chain")
			return "", nil
		}}
		if manual {
			report, err := PlanMaintenance(t.Context(), s, "shake", &s.ts, "g", window.Budget{Context: 32000, Output: 1000}, window.Calibration{}, 0, 0, opts, "shake", "")
			if err != nil || report.Method != "shake" || report.After >= report.Before || s.ts.WindowStartSeq != 0 || s.ts.ShakeBeforeSeq <= 2 {
				t.Fatalf("manual shake: %+v %v", report, err)
			}
			opts.Compaction = config.Compaction{} // only the durable projection remains
		}
		p := &scriptedProvider{responses: []protocol.ProviderResponse{toolStep(call("more", "read_file", `{"path":"other"}`)), answerOf("done")}}
		m := testModel(testRef, p)
		m.Context, m.Output = 32000, 1000
		l := Loop{Store: s, Models: map[config.ModelRef]Model{testRef: m}, Tools: &sizedTools{sizes: []int{20}}}
		res, err := l.Run(t.Context(), "shake", opts)
		if err != nil || res.Status != StatusCompleted || len(p.seen) != 2 || s.messages[2].Content != body {
			t.Fatalf("manual=%v: status=%v, %v, sends=%d", manual, res.Status, err, len(p.seen))
		}
		for _, req := range p.seen {
			wire, _ := json.Marshal(req.Messages)
			if strings.Contains(string(wire), "prior-body") || !strings.Contains(string(wire), "src/file.go") || !strings.Contains(string(wire), "recent ") {
				t.Fatalf("manual=%v: lost metadata or replayed full tool output", manual)
			}
		}
	}
}

func TestCalibratedMaintenanceAndHeldSuffix(t *testing.T) {
	cand, m := epochModel(32000)
	canonical := canonicalStepInput{State: protocol.Message{Role: "user", Content: "state"}}
	r := &run{}
	for i, msg := range maintenanceHistory().messages {
		r.appendRow(int64(i), msg)
	}
	opts := Options{Compaction: config.Compaction{ThresholdPercent: 65, KeepRecentTokens: 1800, MethodOrder: []string{"summary", "trim"}}, Summarize: func(context.Context, int64, int64, string, string) (string, error) {
		t.Fatal("pure projection called the summarizer")
		return "", nil
	}}
	project := func() candidateProjection {
		p, _, err := projectCandidate(r, cand, m, opts, canonical, r.transcript, noRepair, -1)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := project(); p.Window.Dropped != 0 || p.maintenance.source != nil {
		t.Fatal("uncalibrated request was below the watermark")
	}
	r.calibration = map[config.ModelRef]window.Calibration{cand.Ref: {Estimated: 100, Observed: 180}}
	p := project()
	if p.Window.FirstSeq <= 0 || p.maintenance.source == nil || p.Window.Tokens > p.UsableInput || p.Window.FirstSeq > unreadSeq(r.transcript) {
		t.Fatalf("missed calibrated pressure: %d / %d, first=%d", p.Window.Tokens, p.UsableInput, p.Window.FirstSeq)
	}
	r.holdWindow(newWindowBase(cand.Ref, p.Tools, p.System), p.Window)
	if next := project(); next.Window.FirstSeq != p.Window.FirstSeq || next.maintenance.source != nil {
		t.Fatal("held suffix triggered repeated maintenance")
	}
	r.windowStarts = nil
	disabled := false
	opts.Compaction.Enabled = &disabled
	if p := project(); p.Window.FirstSeq != 0 || p.maintenance.source != nil {
		t.Fatal("disabled policy performed a soft cut")
	}
	r.calibration[cand.Ref] = window.Calibration{Estimated: 10, Observed: 25}
	if p := project(); p.Window.FirstSeq <= 0 || p.Window.Tokens > p.UsableInput || p.maintenance.source != nil {
		t.Fatal("disabled policy bypassed the physical bound")
	}
}
