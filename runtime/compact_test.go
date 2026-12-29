package runtime

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// One unambiguous marker per turn proves both sides of a persisted cut.
func compactHistory(t *testing.T, e *Engine, id string, n int) {
	t.Helper()
	for i := range n {
		for _, m := range []protocol.Message{{Role: "user", Content: fmt.Sprintf("history-turn-%02d ", i) + strings.Repeat("ab ", 1000)}, {Role: "assistant", Content: "ack"}} {
			if _, err := e.store.AppendMessage(t.Context(), id, m.Role, m); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestEstimateContextWindowSampleGuards(t *testing.T) {
	e := openTestEngine(t)
	for _, tc := range []struct {
		name                   string
		working, history       int
		tools                  bool
		descriptions, feedback string
		wantCut                bool
	}{
		{"soft empty", 16000, 14600, false, "", "", false},
		{"soft with tool", 16000, 14600, true, "", "", true},
		{"physical empty", 0, 51000, false, "", "", false},
		{"physical with tool", 0, 51000, true, "", "", true},
		{"full sample compact target", 0, 54000, false, config.ProfileCompact, "", false},
		{"explicit feedback wins", 0, 54000, false, config.ProfileCompact, config.ProfileDetailed, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestSession(t, e, "estimate")
			for _, m := range []protocol.Message{{Role: "user", Content: strings.Repeat("ab ", tc.history)}, {Role: "assistant", Content: "ack"}} {
				if _, err := e.store.AppendMessage(t.Context(), h.ID, m.Role, m); err != nil {
					t.Fatal(err)
				}
			}
			tools := []protocol.ToolSpec{}
			if tc.tools {
				tools = append(tools, protocol.ToolSpec{Name: "read_file"})
			}
			view := ContextWindowObservation{SampleStatus: "available", ProjectionMode: "full", Segments: []ContextSegment{
				{"system", contextQuantity(10, "estimated")}, {}, {"tools", contextQuantity(window.Estimate(tools), "estimated")},
			}}
			model := config.ResolvedModel{Package: config.PackageAnthropicMessages, Context: 64000, Output: 1000,
				Profile: &config.ModelProfile{ToolDescriptions: tc.descriptions, Feedback: tc.feedback}}
			prefix, budget := maintenanceInputs(model, view)
			state := taskstate.State{WorkingTokens: tc.working}
			opts := agent.Options{Presentation: agent.PresentationOptions{Feedback: model.Profile.Feedback}}
			report, err := agent.PlanMaintenance(t.Context(), agentStore{store: e.store}, h.ID, &state, "estimate", budget, window.Calibration{}, prefix, 0, opts, "estimate", "")
			if err != nil || (report.Before < tc.history) != tc.wantCut {
				t.Fatalf("estimate=%+v, budget=%+v, prefix=%+v, err=%v", report, budget, prefix, err)
			}
		})
	}
}

func TestEstimateContextWindowKeepsHoldOnIdenticalQueuedSpace(t *testing.T) {
	ctx := t.Context()
	useGlobalConfig(t, modelConfig(`"title":{"enabled":false},"compaction":{"thresholdPercent":70,"keepRecentTokens":900,"methodOrder":["trim"]}`))
	e := openTestEngine(t)
	h := newTestSession(t, e, "stable auto window")
	compactHistory(t, e, h.ID, 22)
	p := &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 {
			resp := toolCalls(tc("read", "read_file", `{"path":"missing"}`))
			resp.Echo = protocol.NewEcho("reasoning_content", []byte("live-only"), 20000)
			return resp, nil
		}
		if n == 3 && len(req.Echo) != 0 {
			t.Fatal("reopened request restored the previous Echo")
		}
		return finalResponse("done"), nil
	}}
	ref := bindRef(e, "c", p)
	opts := AgentOptions{ModelRef: ref, Input: "continue", Interactive: true, ToolAllowlist: []string{"read_file"}}
	if r := run(t, e, h.ID, opts); r.Status != "completed" || p.n != 2 {
		t.Fatalf("setup: %s, calls=%d", r.Status, p.n)
	}
	before, err := e.contextPlan(ctx, h.ID, ref, false, "", "")
	if err != nil || before.FirstSeq <= 0 {
		t.Fatalf("missing answered hold: %+v %v", before, err)
	}
	if _, err := e.SetContextSpace(ctx, h.ID, 0); err != nil {
		t.Fatal(err)
	}
	after, err := e.contextPlan(ctx, h.ID, ref, false, "", "")
	if err != nil || after.Before != before.Before || after.FirstSeq != before.FirstSeq {
		t.Fatalf("identical aperture rebounded: %+v -> %+v %v", before, after, err)
	}
	if r := run(t, e, h.ID, opts); r.Status != "completed" || p.n != 3 {
		t.Fatalf("reopen: %s, calls=%d", r.Status, p.n)
	}
	sample, err := e.store.ReadContextWindowSample(ctx, h.ID)
	if err != nil || !sample.FirstSeq.Valid || sample.FirstSeq.Int64 != after.FirstSeq {
		t.Fatalf("dispatch first=%v vs estimate=%d: %v", sample.FirstSeq, after.FirstSeq, err)
	}
}

func TestEstimateContextWindowUsesPendingSpaceWithoutConsumingIt(t *testing.T) {
	ctx := t.Context()
	useGlobalConfig(t, strings.ReplaceAll(modelConfig(`"title":{"enabled":false}`), `"context": 8000`, `"context": 1000000`))
	e := openTestEngine(t)
	h := newTestSession(t, e, "estimate")
	compactHistory(t, e, h.ID, 32)
	original, err := e.EstimateContextWindow(ctx, h.ID, "test/a")
	if err != nil || original < 32000 {
		t.Fatalf("initial estimate %d: %v", original, err)
	}
	if _, err = e.SetContextSpace(ctx, h.ID, 16000); err != nil {
		t.Fatal(err)
	}
	small, err := e.EstimateContextWindow(ctx, h.ID, "test/a")
	if err != nil || small <= 0 || small > 15000 {
		t.Fatalf("working estimate=%d err=%v", small, err)
	}
	if status, err := e.ContextSpace(ctx, h.ID); err != nil || !status.Pending || status.WindowStartSeq != 0 || status.ShakeBeforeSeq != 0 {
		t.Fatalf("estimate committed maintenance or consumed edit: %+v %v", status, err)
	}
	if _, err = e.SetContextSpace(ctx, h.ID, 0); err != nil {
		t.Fatal(err)
	}
	if got, err := e.EstimateContextWindow(ctx, h.ID, "test/a"); err != nil || got != original {
		t.Fatalf("auto=%d, want %d: %v", got, original, err)
	}
	ref := bindRef(e, "a", &threadProvider{})
	if _, err = e.SetContextSpace(ctx, h.ID, 16000); err != nil {
		t.Fatal(err)
	}
	if result := run(t, e, h.ID, AgentOptions{ModelRef: ref, Input: "continue", Interactive: true}); result.Status != "completed" {
		t.Fatal(result.Status)
	}
	view, err := e.ObserveContextWindow(ctx, h.ID)
	if err != nil || view.SampleStatus != "available" || *view.ModelContextLimit.Tokens != 1000000 || *view.UsableLimit.Tokens != 15000 ||
		*view.ModelContextLimit.Tokens-*view.OutputReserve.Tokens-*view.EffectiveMargin.Tokens != *view.UsableLimit.Tokens || *view.Used.Tokens > *view.UsableLimit.Tokens {
		t.Fatalf("invalid soft budget: %+v %v", view, err)
	}
}

func TestCompactContextPreservesStateEvidenceAndHistory(t *testing.T) {
	ctx := t.Context()
	useGlobalConfig(t, strings.ReplaceAll(modelConfig(""), `"context": 8000`, `"context": 64000`))
	e, root := gitEngine(t)
	put(t, filepath.Join(root, "cited.go"), "package a\n")
	ref := bindRef(e, "a", &threadProvider{responses: []protocol.ProviderResponse{
		toolCalls(tc("n", "note_write", `{"text":"keep it","cites":["cited.go"]}`)),
		{Message: protocol.Message{Role: "assistant", Content: "ok"}, FinishReason: "stop"},
	}})
	h := newTestSession(t, e, "keep my state")
	if r := run(t, e, h.ID, AgentOptions{}); r.Status != "completed" {
		t.Fatal(r.Status)
	}
	compactHistory(t, e, h.ID, 31)
	state := taskStateOf(t, e, h.ID)
	node := "note:" + state.Notes[0].ID
	evidence := indexNode(t, indexOf(t, e, h.ID), node)
	oldCount := rowCount(t, h)
	lock, err := e.acquireRun(ctx, h.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.CompactContext(ctx, h.ID, ref)
	lock.Release()
	if !errors.Is(err, ErrRunHeld) {
		t.Fatalf("concurrent compact: %v", err)
	}
	report, err := e.CompactContext(ctx, h.ID, ref)
	if err != nil || report.Context != 64000 || report.After >= report.Before || report.After < 12000 || report.After > 19200 || report.FirstSeq <= state.WindowStartSeq {
		t.Fatalf("manual window: %+v, %v", report, err)
	}
	newState := taskStateOf(t, e, h.ID)
	if newState.Version != state.Version+1 || newState.WindowStartSeq != report.FirstSeq || rowCount(t, h) != oldCount {
		t.Fatalf("window transition: v%d seq %d", newState.Version, newState.WindowStartSeq)
	}
	state.Version, state.WindowStartSeq = newState.Version, newState.WindowStartSeq
	if !reflect.DeepEqual(state, newState) || !reflect.DeepEqual(evidence, indexNode(t, indexOf(t, e, h.ID), node)) {
		t.Fatal("manual cut changed Task State or validity evidence")
	}
	view, err := e.ObserveContextWindow(ctx, h.ID)
	if err != nil || view.LastCompaction == nil || view.LastCompaction.Sequence != strconv.FormatInt(report.FirstSeq, 10) {
		t.Fatalf("missing context transition: %+v %v", view.LastCompaction, err)
	}
	again, err := e.CompactContext(ctx, h.ID, ref)
	if err != nil || again.Before != again.After || again.FirstSeq != report.FirstSeq || taskStateOf(t, e, h.ID).Version != newState.Version {
		t.Fatalf("repeat cut: %+v %v", again, err)
	}
	other := openEngineAt(t, root)
	var sent strings.Builder
	bindRef(other, "a", &exitProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		for _, m := range req.Messages {
			sent.WriteString(m.Content)
		}
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "resumed"}, FinishReason: "stop"}, nil
	}})
	if r := run(t, other, h.ID, AgentOptions{Interactive: true, Input: "resume"}); r.Status != "completed" || strings.Contains(sent.String(), "history-turn-00") || !strings.Contains(sent.String(), "history-turn-30") || !strings.Contains(sent.String(), "keep it") {
		t.Fatalf("restart after compact: status=%s history/state not respected", r.Status)
	}
	fenceSession(t, e, h.ID)
	if _, err := e.CompactContext(ctx, h.ID, ref); !errors.Is(err, session.ErrFenced) {
		t.Fatalf("fence: %v", err)
	}
}

func TestManualShakeInvalidatesWindowUntilNextAnswer(t *testing.T) {
	ctx := t.Context()
	useGlobalConfig(t, strings.ReplaceAll(modelConfig(`"compaction":{"keepRecentTokens":1024}`), `"context": 8000`, `"context": 64000`))
	e, root := gitEngine(t)
	put(t, filepath.Join(root, "history.txt"), strings.Repeat("large receipt line with many words and details about the previous task\n", 160))
	ref := bindRef(e, "a", &threadProvider{responses: []protocol.ProviderResponse{
		toolCalls(tc("history", "read_file", `{"path":"history.txt"}`)),
	}})
	h := newTestSession(t, e, "read history")
	if _, err := e.putTaskState(ctx, h.ID, taskstate.ReasonUser, taskstate.State{}, 0, nil); err != nil {
		t.Fatal(err)
	}
	if r := run(t, e, h.ID, AgentOptions{}); r.Status != "completed" {
		t.Fatal(r.Status)
	}
	before, err := e.ObserveContextWindow(ctx, h.ID)
	if err != nil || before.SampleRelation != "current_window" || before.Occupancy == nil {
		t.Fatalf("initial window: %+v %v", before, err)
	}
	report, err := e.CompactContextWith(ctx, h.ID, ref, "shake", "")
	if err != nil || report.Method != "shake" || report.After >= report.Before {
		t.Fatalf("manual shake: %+v %v", report, err)
	}
	other := openEngineAt(t, root)
	stale, err := other.ObserveContextWindow(ctx, h.ID)
	if err != nil || stale.WindowStartSeq != before.WindowStartSeq || stale.SampleRelation != "prior_window" || stale.Occupancy != nil {
		t.Fatalf("pre-shake sample on restart: %+v %v", stale, err)
	}
	if used, err := other.EstimateContextWindow(ctx, h.ID, ref); err != nil || used != report.After {
		t.Fatalf("resumed estimate: %d, want %d, err=%v", used, report.After, err)
	}
	bindRef(other, "a", &threadProvider{})
	if r := run(t, other, h.ID, AgentOptions{Interactive: true, Input: "resume"}); r.Status != "completed" {
		t.Fatal(r.Status)
	}
	current, err := other.ObserveContextWindow(ctx, h.ID)
	if err != nil || current.SampleRelation != "current_window" || current.Occupancy == nil || current.AnsweredSeq == before.AnsweredSeq {
		t.Fatalf("post-shake sample: %+v %v", current, err)
	}
}

func TestAutomaticShakeObservedAcrossColdTurnAndHandoff(t *testing.T) {
	ctx := t.Context()
	useGlobalConfig(t, strings.ReplaceAll(modelConfig(`"title":{"enabled":false},"compaction":{"thresholdPercent":45,"keepRecentTokens":1024,"model":"test/b"}`), `"context": 8000`, `"context": 64000`))
	e, root := gitEngine(t)
	h := newTestSession(t, e, "keep the initial contract")
	body := `{"path":"record.go","content":"` + strings.Repeat("original-record ", 5300) + `"}`
	for _, msg := range []protocol.Message{
		{Role: "assistant", ToolCalls: []protocol.ToolCall{tc("previous", "read_file", `{"path":"record.go"}`)}},
		{Role: "tool", Name: "read_file", ToolCallID: "previous", Content: body},
		{Role: "assistant", Content: "ack"},
	} {
		if _, err := e.store.AppendMessage(ctx, h.ID, msg.Role, msg); err != nil {
			t.Fatal(err)
		}
	}
	var previous string
	for i, input := range []string{"continue", "one more turn"} {
		if i > 0 {
			e = openEngineAt(t, root)
		}
		p := &threadProvider{}
		bindRef(e, "a", p)
		if res := run(t, e, h.ID, AgentOptions{Interactive: true, Input: input}); res.Status != "completed" || len(p.requests) != 1 {
			t.Fatalf("turn %d: status=%s, requests=%d", i, res.Status, len(p.requests))
		}
		receipt := lastToolResult(p.requests[0], "previous")
		if !strings.Contains(receipt, "omittedBytes") || strings.Contains(receipt, "original-record") || i > 0 && receipt != previous {
			t.Fatalf("turn %d: projected receipt missing or changed", i)
		}
		previous = receipt
		state := taskStateOf(t, e, h.ID)
		view, err := e.ObserveContextWindow(ctx, h.ID)
		if err != nil || view.SampleRelation != "current_window" || view.Occupancy == nil || state.WindowStartSeq != 0 || state.ShakeBeforeSeq <= 2 || view.FirstIncludedSeq != "0" {
			t.Fatalf("turn %d: window=%+v, shake=%d, err=%v", i, view, state.ShakeBeforeSeq, err)
		}
	}
	before := taskStateOf(t, e, h.ID)
	count := rowCount(t, h)
	for _, method := range []string{"remote", "shake"} {
		report, err := e.CompactContextWith(ctx, h.ID, "test/a", method, "")
		if err != nil || report.Method != "" || report.Before != report.After || taskStateOf(t, e, h.ID).Version != before.Version {
			t.Fatalf("explicit %s changed the window: %+v %v", method, report, err)
		}
	}
	compactHistory(t, e, h.ID, 5)
	judge := &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if len(req.Messages) != 2 || !strings.Contains(req.Messages[1].Content, "original-record") || strings.Contains(req.Messages[1].Content, "omittedBytes") || !strings.Contains(req.Messages[1].Content, "read_file") || len(req.Echo) != 0 {
			t.Error("summary did not use the original public exchange")
		}
		if n == 1 {
			return finalResponse(`{"goal":"incomplete"}`), nil
		}
		return finalResponse(`{"goal":"preserve contract","decisions":"","changes":"","pending":""}`), nil
	}}
	bindRef(e, "b", judge)
	if report, err := e.CompactContextWith(ctx, h.ID, "test/a", "summary", ""); err != nil || report.Method != "" || report.After != report.Before || taskStateOf(t, e, h.ID).Version != before.Version {
		t.Fatalf("invalid summary advanced the window: %+v %v", report, err)
	}
	report, err := e.CompactContextWith(ctx, h.ID, "test/a", "summary", "")
	after, loadErr := e.loadTaskState(ctx, h.ID)
	if loadErr != nil || taskStateOf(t, e, h.ID).Handoff != nil {
		t.Fatalf("cannot load private state or leaked handoff into host state: %v", loadErr)
	}
	if err != nil || judge.n != 2 || report.Method != "summary" || after.Handoff == nil || after.Handoff.LastSeq+1 != after.WindowStartSeq || rowCount(t, h) != count+10 {
		t.Fatalf("cold handoff: %+v, err=%v, calls=%d", report, err, judge.n)
	}
}

func TestPromptCalibrationResumesOnlyFromLinkedRoute(t *testing.T) {
	ctx := t.Context()
	// Measure only main requests; a handoff has a different prompt and budget.
	useGlobalConfig(t, strings.ReplaceAll(modelConfig(`"compaction":{"methodOrder":["trim"]}`), `"context": 8000`, `"context": 64000`))
	e, root := gitEngine(t)
	h := newTestSession(t, e, "calibration")
	compactHistory(t, e, h.ID, 30)
	var inputs []int64
	provider := &exitProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		cost := window.Estimate(req.Tools)
		for _, m := range req.Messages {
			cost += window.Estimate(m)
		}
		measured := int64((cost*8 + 4) / 5)
		inputs = append(inputs, measured)
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "ok"}, FinishReason: "stop", Usage: protocol.Usage{PromptTokens: measured, CompletionTokens: 2}}, nil
	}}
	ref := bindRef(e, "a", provider)
	if r := run(t, e, h.ID, AgentOptions{Interactive: true, Input: "start"}); r.Status != "completed" {
		t.Fatal(r.Status)
	}
	other := openEngineAt(t, root)
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	m, err := cfg.Resolve(ref)
	if err != nil {
		t.Fatal(err)
	}
	route := modelRouteDigest(m)
	sample, err := other.store.LatestPromptSample(ctx, h.ID, route)
	if err != nil || sample.Estimated <= 0 || sample.Observed != inputs[0] || sample.Observed <= sample.Estimated {
		t.Fatalf("missing linked request: %+v %v; measured=%v", sample, err, inputs)
	}
	m.BaseURL = "https://other.invalid/"
	if cross, err := other.store.LatestPromptSample(ctx, h.ID, modelRouteDigest(m)); err != nil || cross != (window.Calibration{}) {
		t.Fatalf("sample from another route: %+v %v", cross, err)
	}
	bindRef(other, "a", provider)
	if r := run(t, other, h.ID, AgentOptions{Interactive: true, Input: strings.Repeat("ab ", 7000)}); r.Status != "completed" || len(inputs) != 2 || inputs[1] >= 58000 || inputs[1] >= inputs[0] || inputs[0]+7000*8/5 <= 64000 {
		t.Fatalf("restart: %s, inputs=%v", r.Status, inputs)
	}
	// A migrated database with no usable per-request samples must not fall
	// back to the lifetime Usage or to a mismatched request on the same step.
	engineSQL(t, other, `UPDATE agent_steps SET json=CASE WHEN step=1 THEN json_remove(json,'$.promptTokens') ELSE json_set(json,'$.projection.requestId','other') END WHERE session_id=?`, h.ID)
	if invalid, err := other.store.LatestPromptSample(ctx, h.ID, route); err != nil || invalid != (window.Calibration{}) {
		t.Fatalf("unlinked observation: %+v %v", invalid, err)
	}
}
