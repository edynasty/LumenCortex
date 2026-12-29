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
	"github.com/edynasty/LumenCortex/internal/validity"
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

func TestVoluntaryCutNeedsNetHeadroom(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		size, prefix, retained int
		wantCut, wantSummary   bool
	}{
		{"pinned 210k", 270000, 2000, 210000, false, false},
		{"still above watermark", 270000, 18000, 210000, false, false},
		{"too little saved", 270000, 2000, 205000, false, false},
		{"large profitable cut", 270000, 22000, 200000, true, true},
		{"small trim only", 8000, 1300, 1700, true, false},
		{"forced overflow", 8000, 3000, 3000, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newState("near-floor")
			s.messages[0].Content = strings.Repeat("ab ", tc.prefix)
			s.messages = append(s.messages,
				protocol.Message{Role: "assistant", Content: "ready"},
				protocol.Message{Role: "user", Content: "edit"},
				protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("edit", "bash", `{}`)}},
				protocol.Message{Role: "tool", Name: "bash", ToolCallID: "edit", Content: strings.Repeat("xy ", tc.retained)})
			p := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("done")}}
			m := testModel(testRef, p)
			m.Context, m.Output = tc.size, 1000
			l := Loop{Store: s, Models: map[config.ModelRef]Model{testRef: m}, Tools: fakeTools{}}
			calls := 0
			opts := Options{Session: testRef, Interactive: true, Compaction: config.Compaction{
				ThresholdPercent: 85, KeepRecentTokens: 900, MethodOrder: []string{"summary", "trim"}},
				Summarize: func(context.Context, int64, int64, string, string) (string, error) {
					calls++
					return "earlier turn", nil
				}}
			if _, err := l.Run(t.Context(), s.state.ID, opts); err != nil {
				t.Fatal(err)
			}
			step := s.steps[1].(stepRecord)
			if (step.Window.FirstSeq == 3) != tc.wantCut || !tc.wantCut && step.Window.FirstSeq != 0 || (calls == 1) != tc.wantSummary || calls > 1 {
				t.Fatalf("start=%d, summary calls=%d, budget=%+v", step.Window.FirstSeq, calls, step.ContextBudget)
			}
		})
	}
}

func TestVoluntaryCutPricesFinalObservation(t *testing.T) {
	for _, method := range []string{"trim", "summary"} {
		for _, size := range []int{10, 1200} {
			t.Run(fmt.Sprintf("%s/%d", method, size), func(t *testing.T) {
				s := newState("cut-view")
				s.messages[0].Content = strings.Repeat("ab ", 5200)
				s.messages = append(s.messages, protocol.Message{Role: "assistant", Content: "ack"},
					protocol.Message{Role: "user", Content: strings.Repeat("xy ", 12600)})
				p := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("done")}}
				m := testModel(testRef, p)
				m.Context, m.Output = 32000, 2000
				reads := 0
				l := Loop{Store: s, Models: map[config.ModelRef]Model{testRef: m}, Tools: fakeTools{},
					ObserveValidity: func(context.Context, string, int64) (validity.Observation, error) {
						reads++
						return validity.Observation{Text: strings.Repeat("ab ", size)}, nil
					}}
				opts := Options{Session: testRef, Interactive: true,
					Compaction: config.Compaction{ThresholdPercent: 70, KeepRecentTokens: 900, MethodOrder: []string{method}},
					Summarize:  func(context.Context, int64, int64, string, string) (string, error) { return "prior result", nil }}
				if _, err := l.Run(t.Context(), s.state.ID, opts); err != nil {
					t.Fatal(err)
				}
				step := s.steps[1].(stepRecord)
				sent := slices.ContainsFunc(p.seen[0].Messages, func(m protocol.Message) bool { return m.Origin == protocol.OriginContextView })
				if reads != 1 || sent != (size == 10) || step.Window.FirstSeq <= 0 || (s.ts.Handoff != nil) != (method == "summary") ||
					step.Window.Tokens*100 >= step.ContextBudget.UsableLimit*opts.Compaction.ThresholdPercent {
					t.Fatalf("reads=%d view=%v handoff=%v first=%d used=%d U=%d", reads, sent, s.ts.Handoff, step.Window.FirstSeq, step.Window.Tokens, step.ContextBudget.UsableLimit)
				}
			})
		}
	}
}

func TestManualMaintenanceSummaryAndFallbacks(t *testing.T) {
	for _, method := range []string{"summary", "withheld", "budget", "failed", "oversize", "cancelled", "remote", "shake", "trim", ""} {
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
			if method == "remote" || method == "shake" || method == "trim" || method == "" {
				strategy = method
			}
			report, err := PlanMaintenance(ctx, s, s.state.ID, &state, "goal", window.Budget{Context: 24000, Output: 2000}, window.Calibration{}, MaintenancePrefix{}, 0, opts, strategy, "api")
			if method == "cancelled" {
				if !errors.Is(err, context.Canceled) || state.WindowStartSeq != 0 || state.Handoff != nil {
					t.Fatalf("cancel changed state: %+v, %v", report, err)
				}
				return
			}
			if method != "summary" && method != "trim" && method != "" {
				want := 0
				if method == "failed" || method == "oversize" {
					want = 1
				}
				if err != nil || report.Method != "" || report.Before <= 0 || report.After != report.Before || report.FirstSeq != 0 || !taskstate.SameContent(state, taskstate.State{}) || calls != want {
					t.Fatalf("failed explicit action changed state: %+v, calls %d, err %v", report, calls, err)
				}
				return
			}
			if err != nil || report.After >= report.Before || report.FirstSeq != state.WindowStartSeq || report.FirstSeq < 1 || report.FirstSeq > int64(len(s.messages)-3) {
				t.Fatalf("bad suffix: %+v, %v", report, err)
			}
			if method == "summary" {
				if calls != 1 || report.Method != "summary" || state.Handoff == nil || state.Handoff.LastSeq != state.WindowStartSeq-1 {
					t.Fatalf("missing summary or invalid source: %+v, calls %d", report, calls)
				}
			} else if report.Method != "trim" || state.Handoff != nil || calls != 0 {
				t.Fatalf("bad trim: %+v, calls %d", report, calls)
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
	if s.ts.Handoff.LastSeq != s.ts.WindowStartSeq-1 {
		t.Fatalf("handoff ends at %d but retained suffix starts at %d", s.ts.Handoff.LastSeq, s.ts.WindowStartSeq)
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

func TestAutoHandoffKeepsWriteBeforeFirstGateRejection(t *testing.T) {
	s := compactRepairStore{newState("pending-gate")}
	s.seed(t, nil, []byte(openUnits))
	s.messages = append(s.messages,
		protocol.Message{Role: "assistant", Content: "ack"},
		protocol.Message{Role: "user", Content: strings.Repeat("ab ", 8000)},
		protocol.Message{Role: "assistant", Content: "ack"},
		protocol.Message{Role: "user", Content: "fix the file"},
		protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("fix", "write_file", `{}`)}},
		protocol.Message{Role: "tool", ToolCallID: "fix", Name: "write_file", Content: "written file"})
	for i := range 3 {
		id := fmt.Sprint("read", i)
		s.messages = append(s.messages,
			protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call(id, "read_file", `{}`)}},
			protocol.Message{Role: "tool", ToolCallID: id, Name: "read_file", Content: strings.Repeat("ab ", 700)})
	}
	p := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("done")}}
	m := testModel(testRef, p)
	m.Context, m.Output = 24000, 2000
	l := Loop{Store: s, Models: map[config.ModelRef]Model{testRef: m}, Tools: fakeTools{}}
	opts := Options{Session: testRef, MaxSteps: 1,
		Compaction: config.Compaction{ThresholdPercent: 30, KeepRecentTokens: 900, MethodOrder: []string{"summary", "trim"}},
		Summarize: func(_ context.Context, first, last int64, text, _ string) (string, error) {
			if first != 0 || last >= 5 || strings.Contains(text, "written file") {
				t.Errorf("pending write included in handoff %d..%d", first, last)
			}
			return "old conversation", nil
		},
	}
	res, err := l.Run(t.Context(), s.state.ID, opts)
	if res.Status != StatusInterrupted || len(blockedRows(s.memoryStore)) != 1 || s.ts.Handoff == nil || s.ts.WindowStartSeq > 5 {
		t.Fatalf("expected a cut before the write and one rejection: %v, %v, start %d, handoff %+v", res.Status, err, s.ts.WindowStartSeq, s.ts.Handoff)
	}
	r := &run{ts: s.ts}
	if err := r.load(t.Context(), s, s.state.ID, nil, m.Context); err != nil {
		t.Fatal(err)
	}
	repair, err := r.deriveRepairContext(t.Context(), s, s.state.ID)
	if err != nil || !repair.Active || repair.OriginalMinRequiredSeq != 5 || repair.OriginalEvidence.ToolCallID != "fix" {
		t.Fatalf("cold repair lost the write: %+v, %v", repair, err)
	}
}

func TestManualHandoffCoversWholeGroupsOutsideAndInsideHold(t *testing.T) {
	s := newState("coverage")
	for i := range 9 {
		s.messages = append(s.messages, protocol.Message{Role: "user", Content: fmt.Sprintf("row-%d ", i) + strings.Repeat("界", 1600)})
	}
	s.messages = append(s.messages,
		protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("a", "read_file", `{"path":"private-argument"}`), call("b", "bash", `{"command":"go test ./pkg","token":"secret-value","reasoning":"private-thought","nested":[{"signature":"private-signature","encrypted_content":"private-cipher","command":"deploy --token private-flag"}]}`)}},
		protocol.Message{Role: "tool", ToolCallID: "a", Content: "result-A " + strings.Repeat("界", 1600)},
		protocol.Message{Role: "tool", ToolCallID: "b", Content: "result-B"},
		protocol.Message{Role: "user", Content: "late instruction"},
		protocol.Message{Role: "assistant", Content: "ack"},
		protocol.Message{Role: "user", Content: "unread"})
	opts := Options{Compaction: config.Compaction{KeepRecentTokens: 1}, Summarize: func(_ context.Context, first, last int64, text, _ string) (string, error) {
		if first != 0 || last != 13 || len(text) > 24<<10 || !utf8.ValidString(text) || !strings.Contains(text, `read_file {"path":"private-argument"}`) || strings.Contains(text, "unread") {
			t.Fatalf("bad handoff source %d..%d, %d bytes", first, last, len(text))
		}
		if !strings.Contains(text, `"command":"go test ./pkg"`) || strings.Contains(text, "secret-value") || strings.Contains(text, "private-thought") ||
			strings.Contains(text, "private-signature") || strings.Contains(text, "private-cipher") || strings.Contains(text, "private-flag") {
			t.Fatal("handoff dropped the public command or leaked a private argument field")
		}
		for i, m := range s.messages[:14] {
			marker, _, _ := strings.Cut(m.Content, " ")
			if !strings.Contains(text, fmt.Sprintf("%d %s: %s", i, m.Role, marker)) {
				t.Errorf("missing source row %d (%s)", i, m.Role)
			}
		}
		return "covered", nil
	}}
	report, err := PlanMaintenance(t.Context(), s, s.state.ID, &s.ts, "goal", window.Budget{Context: 100000}, window.Calibration{}, MaintenancePrefix{}, 2, opts, "summary", "")
	if err != nil || report.Method != "summary" || report.FirstSeq != 14 || s.ts.Handoff == nil || s.ts.Handoff.LastSeq != 13 {
		t.Fatalf("expected full coverage up to retained assistant: %+v, %v", report, err)
	}
}

func TestManualHandoffDeclinesIncompleteSources(t *testing.T) {
	for _, tc := range []struct {
		name    string
		rows    int
		context int
	}{
		{"too many rows for labels", 3000, 200000},
		{"older groups no longer in memory", 150, 1000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newState("incomplete")
			for range tc.rows {
				s.messages = append(s.messages, protocol.Message{Role: "user", Content: "row"})
			}
			s.messages = append(s.messages, protocol.Message{Role: "assistant", Content: "ack"}, protocol.Message{Role: "user", Content: "unread"})
			opts := Options{Compaction: config.Compaction{KeepRecentTokens: 1}, Summarize: func(context.Context, int64, int64, string, string) (string, error) {
				t.Fatal("must not ask for a partial handoff")
				return "", nil
			}}
			report, err := PlanMaintenance(t.Context(), s, s.state.ID, &s.ts, "goal", window.Budget{Context: tc.context}, window.Calibration{}, MaintenancePrefix{}, 0, opts, "summary", "")
			if err != nil || report.Method != "" || report.FirstSeq != 0 || report.After != report.Before || s.ts.Handoff != nil || s.ts.WindowStartSeq != 0 {
				t.Fatalf("incomplete source changed the durable window: %+v, %v", report, err)
			}
		})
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
			report, err := PlanMaintenance(t.Context(), s, "shake", &s.ts, "g", window.Budget{Context: 32000, Output: 1000}, window.Calibration{}, MaintenancePrefix{}, 0, opts, "shake", "")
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

func shakeHistory() *memoryStore {
	s := newState("stable-shake")
	s.messages[0].Content = "initial-obligation"
	s.messages = append(s.messages,
		protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("old", "read_file", `{"path":"original.go"}`)}},
		protocol.Message{Role: "tool", Name: "read_file", ToolCallID: "old", Content: `{"path":"original.go","content":"` + strings.Repeat("original-body ", 3100) + `"}`},
		protocol.Message{Role: "user", Content: "recent instruction"},
		protocol.Message{Role: "assistant", Content: "ack"},
		protocol.Message{Role: "user", Content: "continue"})
	return s
}

func TestAutomaticMaintenanceUsesCandidateCachePolicy(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	policy := cfg.Effective().Compaction
	policy.ThresholdPercent, policy.KeepRecentTokens = 30, 900
	for _, tc := range []struct {
		pkg, ttl string
		shake    bool
	}{
		{config.PackageOpenAICompatible, "5m", false},
		{config.PackageOpenAICompatible, "", true},
		{config.PackageOpenAIResponses, "", false},
		{config.PackageOpenAIResponses, "off", true},
	} {
		s := shakeHistory()
		p := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("done")}}
		m := testModel(testRef, p)
		m.Context, m.Output, m.CacheTTL, m.ProviderPkg = 32000, 1000, tc.ttl, tc.pkg
		l := Loop{Store: s, Models: map[config.ModelRef]Model{testRef: m}, Tools: fakeTools{}}
		res, err := l.Run(t.Context(), s.state.ID, Options{Session: testRef, Interactive: true, Compaction: policy})
		if err != nil || res.Status != StatusCompleted || len(p.seen) != 1 {
			t.Fatalf("%+v: %s %v", tc, res.Status, err)
		}
		wire, _ := json.Marshal(p.seen[0].Messages)
		step := s.steps[1].(stepRecord)
		if strings.Contains(string(wire), "omittedBytes") != tc.shake || (s.ts.ShakeBeforeSeq > 0) != tc.shake || (step.Window.FirstSeq > 0) == tc.shake {
			t.Fatalf("%+v: shake=%d first=%d", tc, s.ts.ShakeBeforeSeq, step.Window.FirstSeq)
		}
	}
}

func TestMeasuredOverestimateDoesNotDelayRequiredCuts(t *testing.T) {
	s := maintenanceHistory()
	s.messages[0].Content = strings.Repeat("input ", 32000)
	r := &run{}
	r.calibration = map[config.ModelRef]window.Calibration{testRef: {Estimated: 138997, Observed: 95832}}
	for i, msg := range s.messages {
		r.appendRow(int64(i), msg)
	}
	in := window.Input{Transcript: r.transcript, Hold: &window.Hold{Start: -1, Floor: unreadSeq(r.transcript)}}
	groups, err := window.Groups(r.transcript)
	if err != nil {
		t.Fatal(err)
	}
	n := window.Fixed(in) + window.GroupTokens(r.transcript)
	budget := window.Budget{Context: n * 100 / 89}
	opts := Options{Compaction: config.Compaction{ThresholdPercent: 85, KeepRecentTokens: 1800, MethodOrder: []string{"trim"}}}
	check := func(ref config.ModelRef, wantCut bool) {
		t.Helper()
		raw, err := window.Build(in, budget)
		if err != nil {
			t.Fatal(err)
		}
		w, _, err := r.maintainWindow(in, budget, raw, groups, noRepair, ref, opts)
		if err != nil || (w.FirstSeq > 0) != wantCut || w.Tokens > budget.Context || w.FirstSeq > in.Hold.Floor {
			t.Fatalf("%s: first=%d tokens=%d/%d wantCut=%t err=%v", ref, w.FirstSeq, w.Tokens, budget.Context, wantCut, err)
		}
	}
	check(testRef, false)
	check("test/unsampled", true)
	r.transcriptCap = map[config.ModelRef]int{testRef: budget.Context}
	check(testRef, true)
	r.transcriptCap = nil
	r.ts.WorkingTokens = budget.Context - 1
	check(testRef, true)
	r.ts.WorkingTokens = 0
	budget.Context = n - 1
	check(testRef, true)
}

func TestAutomaticShakeKeepsBoundEchoAndOriginalHandoffSource(t *testing.T) {
	s := shakeHistory()
	step := toolStep(call("new", "read_file", `{"path":"recent.go"}`))
	step.Echo = protocol.NewEcho("k", []byte("hidden-echo"), 50).BoundToPrefix()
	p := &scriptedProvider{responses: []protocol.ProviderResponse{step, answerOf("done")}}
	m := testModel(testRef, p)
	m.Context, m.Output = 20000, 1000
	l := Loop{Store: s, Models: map[config.ModelRef]Model{testRef: m}, Tools: &sizedTools{sizes: []int{6500}}}
	opts := Options{Session: testRef, Interactive: true, Compaction: config.Compaction{ThresholdPercent: 75, KeepRecentTokens: 900, MethodOrder: []string{"shake", "trim"}}}
	res, err := l.Run(t.Context(), s.state.ID, opts)
	if err != nil || res.Status != StatusCompleted || len(p.seen) != 2 || s.ts.WindowStartSeq != 0 || s.ts.ShakeBeforeSeq <= 2 {
		t.Fatalf("shake not committed: %s, %v, sends %d, boundary %d/%d", res.Status, err, len(p.seen), s.ts.WindowStartSeq, s.ts.ShakeBeforeSeq)
	}
	first, second := p.seen[0], p.seen[1]
	if len(second.Echo) != len(second.Messages) || len(second.Messages) < len(first.Messages)+2 || second.Echo[len(first.Messages)].IsZero() {
		t.Fatal("the answered shake lost its bound echo as raw history crossed maxContext")
	}
	for i, req := range p.seen {
		record := s.steps[int64(i+1)].(stepRecord)
		if record.Window.FirstSeq != 0 || record.Window.Dropped != 0 || record.ContextBudget == nil || record.ContextBudget.ShakeBeforeSeq != s.ts.ShakeBeforeSeq {
			t.Fatalf("step %d window=%+v budget=%+v", i+1, record.Window, record.ContextBudget)
		}
		wire, _ := json.Marshal(req.Messages[:len(first.Messages)])
		original, _ := json.Marshal(first.Messages)
		if string(wire) != string(original) || !strings.Contains(string(wire), "initial-obligation") || !strings.Contains(string(wire), "omittedBytes") || strings.Contains(string(wire), "original-body") {
			t.Fatalf("step %d changed the shared prefix", i+1)
		}
	}
	if !strings.Contains(s.messages[2].Content, "original-body") {
		t.Fatal("shake rewrote the stored receipt")
	}
	cold := &run{ts: s.ts}
	if err := cold.load(t.Context(), s, s.state.ID, nil, m.Context); err != nil || cold.trimmed != 0 || cold.transcript[0].Seq != 0 || window.GroupTokens(cold.transcript) > m.Context {
		t.Fatalf("cold suffix lost a projected group or retained unbounded bodies: %v, dropped=%d", err, cold.trimmed)
	}
	s.thoughts = map[int64]string{1: "display-only-thought"}
	opts.Summarize = func(_ context.Context, first, last int64, text, _ string) (string, error) {
		if first != 0 || last < 2 || !strings.Contains(text, "original-body") || !strings.Contains(text, `read_file {"path":"original.go"}`) || strings.Contains(text, "omittedBytes") || strings.Contains(text, "hidden-echo") || strings.Contains(text, "display-only-thought") {
			t.Fatalf("bad cold handoff source %d..%d", first, last)
		}
		return "retain the obligation", nil
	}
	report, err := PlanMaintenance(t.Context(), s, s.state.ID, &s.ts, "goal", window.Budget{Context: m.Context}, window.Calibration{}, MaintenancePrefix{}, 0, opts, "summary", "")
	if err != nil || report.Method != "summary" || s.ts.Handoff == nil || s.ts.Handoff.LastSeq+1 != report.FirstSeq {
		t.Fatalf("cold handoff: %+v, %v", report, err)
	}
}

func TestAutomaticMaintenanceOrderAndAnswerFence(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		order                  []string
		pressure, fail, fenced bool
		want                   string
	}{
		{"shake insufficient", []string{"shake", "remote", "summary", "trim"}, true, false, false, "summary"},
		{"summary first", []string{"summary", "shake", "trim"}, false, false, false, "summary"},
		{"summary failed", []string{"summary", "shake", "trim"}, false, true, false, "shake"},
		{"trim fallback", []string{"shake", "remote", "summary", "trim"}, true, true, false, "trim"},
		{"fence after shake", []string{"shake", "summary", "trim"}, false, false, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := shakeHistory()
			s.fenceAnswer = tc.fenced
			if tc.pressure {
				s.messages[3].Content += strings.Repeat("abc", 9000)
			}
			calls := 0
			opts := Options{Session: testRef, Interactive: true, Compaction: config.Compaction{ThresholdPercent: 30, KeepRecentTokens: 900, MethodOrder: tc.order}, Summarize: func(_ context.Context, first, last int64, text, _ string) (string, error) {
				calls++
				if first != 0 || last < 2 || !strings.Contains(text, "original-body") || strings.Contains(text, "omittedBytes") {
					t.Fatalf("trial shake blinded summary of %d..%d", first, last)
				}
				if tc.fail {
					return "", errors.New("unavailable")
				}
				return "handoff-result", nil
			}}
			p := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("done")}}
			m := testModel(testRef, p)
			m.Context, m.Output = 32000, 1000
			l := Loop{Store: s, Models: map[config.ModelRef]Model{testRef: m}, Tools: fakeTools{}}
			res, err := l.Run(t.Context(), s.state.ID, opts)
			if tc.fenced {
				if err == nil || res.Status != StatusFailed || len(p.seen) != 1 || calls != 0 || s.ts.ShakeBeforeSeq != 0 || slices.Contains(s.reasons, taskstate.ReasonContextCompact) {
					t.Fatal("unanswered shake changed durable state or fence did not stop execution")
				}
				return
			}
			if err != nil || res.Status != StatusCompleted || len(p.seen) != 1 || calls != 1 {
				t.Fatalf("run %s, %v, sends %d, summary calls %d", res.Status, err, len(p.seen), calls)
			}
			wire, _ := json.Marshal(p.seen[0].Messages)
			if (s.ts.Handoff != nil) != (tc.want == "summary") || (s.ts.WindowStartSeq != 0) != (tc.want == "summary") || (s.ts.ShakeBeforeSeq != 0) != (tc.want == "shake") || strings.Contains(string(wire), "handoff-result") != (tc.want == "summary") || strings.Contains(string(wire), "omittedBytes") != (tc.want == "shake") || strings.Contains(string(wire), "original-body") {
				t.Fatalf("want %s, got floor %d, shake %d, handoff=%v", tc.want, s.ts.WindowStartSeq, s.ts.ShakeBeforeSeq, s.ts.Handoff != nil)
			}
		})
	}
}

func TestAutomaticShakeWriteFailureDoesNotRetryAcceptedAnswer(t *testing.T) {
	s := shakeHistory()
	failure := errors.New("disk full")
	s.putErr = failure
	p := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("accepted")}}
	m := testModel(testRef, p)
	m.Context, m.Output = 32000, 1000
	l := Loop{Store: s, Models: map[config.ModelRef]Model{testRef: m}, Tools: fakeTools{}}
	res, err := l.Run(t.Context(), s.state.ID, Options{Session: testRef, Interactive: true, Compaction: config.Compaction{ThresholdPercent: 30, KeepRecentTokens: 900, MethodOrder: []string{"shake"}}})
	if !errors.Is(err, failure) || res.Status != StatusFailed || len(p.seen) != 1 || len(s.requests) != 1 || s.requests[0].AnsweredSeq == nil || s.messages[*s.requests[0].AnsweredSeq].Content != "accepted" || s.ts.ShakeBeforeSeq != 0 {
		t.Fatalf("bad post-answer failure: %s, %v, requests %d", res.Status, err, len(p.seen))
	}
}

func TestHandoffSharesBytesAcrossHundredsOfToolRows(t *testing.T) {
	s := newState("long-handoff")
	for i := range 450 {
		id := fmt.Sprint(i)
		s.messages = append(s.messages, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call(id, "read_file", `{"path":"large.go"}`)}}, protocol.Message{Role: "tool", ToolCallID: id, Content: "界" + strings.Repeat("x", 100)})
	}
	s.messages = append(s.messages, protocol.Message{Role: "assistant", Content: "ack"}, protocol.Message{Role: "user", Content: "unread"})
	opts := Options{Compaction: config.Compaction{KeepRecentTokens: 1}, Summarize: func(_ context.Context, first, last int64, text, _ string) (string, error) {
		if first != 0 || last != 900 || len(text) > 24<<10 || !utf8.ValidString(text) || strings.Count(text, "read_file ") != 450 || strings.Count(text, "界") != 450 || strings.Contains(text, "unread") {
			t.Fatalf("incomplete long handoff %d..%d, %d bytes", first, last, len(text))
		}
		return "long-handoff", nil
	}}
	report, err := PlanMaintenance(t.Context(), s, s.state.ID, &s.ts, "goal", window.Budget{Context: 200000}, window.Calibration{}, MaintenancePrefix{}, 0, opts, "summary", "")
	if err != nil || report.Method != "summary" || report.FirstSeq != 901 || s.ts.Handoff == nil || s.ts.Handoff.LastSeq != 900 {
		t.Fatalf("long handoff declined: %+v %v", report, err)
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
