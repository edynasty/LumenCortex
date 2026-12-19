package host

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

type p4AgentProvider struct {
	calls     atomic.Int32
	withTool  bool
	maxTokens atomic.Int64
}

func (*p4AgentProvider) Model() string { return "m0" }

func (p *p4AgentProvider) Complete(_ context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.maxTokens.Store(int64(req.MaxTokens))
	if p.calls.Add(1) == 1 && p.withTool {
		return protocol.ProviderResponse{
			Message: protocol.Message{ToolCalls: []protocol.ToolCall{{
				ID: "read-one", Name: "read_file", Arguments: json.RawMessage(`{"path":"main.go"}`),
			}}},
			Echo: protocol.NewEcho("reasoning_content", []byte("agent-private-sentinel"), 8), FinishReason: "tool_calls",
		}, nil
	}
	return protocol.ProviderResponse{Message: protocol.Message{Content: "agent-answer-sentinel"}, FinishReason: "stop"}, nil
}

type p4AgentCase struct {
	*p4Fixture
	ctx    context.Context
	scope  hostapi.Scope
	handle *runtime.SessionHandle
	model  *p4AgentProvider
	stops  <-chan runtime.Event
}

func newP4AgentCase(t *testing.T, withTool bool) *p4AgentCase {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	p := &p4AgentProvider{withTool: withTool}
	f := newP4FixtureOptions(t, true, func(opts *runtime.Options) {
		opts.ProviderFactory = func(config.ResolvedModel) (protocol.Provider, error) { return p, nil }
	})
	handle, err := f.engine.NewSession(ctx, runtime.SessionOptions{Goal: "agent-goal-sentinel"})
	if err != nil {
		t.Fatal(err)
	}
	scope := f.scope()
	scope.SessionID = handle.ID
	stops, unsubscribe, err := f.engine.SubscribeRuntimeEventsFiltered(ctx, handle.ID, "run.stopped", 8)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(unsubscribe)
	return &p4AgentCase{p4Fixture: f, ctx: ctx, scope: scope, handle: handle, model: p, stops: stops}
}

func p4AgentNoPayload(t *testing.T, raw []byte) {
	t.Helper()
	for _, forbidden := range []string{
		"agent-goal-sentinel", "agent-input-sentinel", "agent-answer-sentinel", "agent-private-sentinel",
		"agent-label-sentinel", "main.go", "breakpoints", "conditions", "reasoning_content",
	} {
		if bytes.Contains(raw, []byte(forbidden)) {
			t.Fatal("non-metadata payload in debugger output")
		}
	}
}

func (a *p4AgentCase) call(method, cmd string, req, dst any) {
	a.t.Helper()
	raw, err := a.facade.Call(a.ctx, a.cc(cmd), method, p4MustJSON(a.t, req))
	if err != nil {
		a.t.Fatalf("%s %s: %v", method, cmd, err)
	}
	p4AgentNoPayload(a.t, raw)
	if err := json.Unmarshal(raw, dst); err != nil {
		a.t.Fatal(err)
	}
}

func (a *p4AgentCase) start(cmd string, cont bool) hostapi.CommandReceipt {
	a.t.Helper()
	limit := 73
	req := hostapi.DebugAgentStartRequest{
		Scope: a.scope, AttachmentID: a.attachment,
		Intent: hostapi.AgentDebugStartIntent{
			Mode: hostapi.ModeInteractive, Model: "test/m0", ContinueFlag: cont, DeniedToolIDs: []string{"write_file"},
			Limits: &hostapi.ExecutionLimits{MaxTokens: &limit},
		},
		Debug: hostapi.AgentDebugStartOptions{PauseOnStart: !cont},
	}
	if cont {
		req.Debug.Breakpoints = []hostapi.AgentDebugBreakpointSpec{
			{ID: "agent-label-sentinel", Event: "BeforeModelCall", Enabled: true, Once: true},
		}
	} else {
		req.Intent.Input = "agent-input-sentinel"
	}
	var out hostapi.CommandReceipt
	a.call(hostapi.MethodDebugAgentStart, cmd, req, &out)
	if out.Phase != hostapi.PhaseAdmitted || out.SessionID != a.scope.SessionID || out.RunID == "" ||
		out.EffectiveIntent == nil || out.EffectiveIntent.Mode != req.Intent.Mode || out.EffectiveIntent.ModelRef != req.Intent.Model ||
		!slices.Contains(out.EffectiveIntent.DeniedToolIDs, "write_file") {
		a.t.Fatal("debug start did not return a live, bounded Core intent")
	}
	var replay hostapi.CommandReceipt
	a.call(hostapi.MethodDebugAgentStart, cmd, req, &replay)
	if replay.RunID != out.RunID {
		a.t.Fatal("replayed start changed the run")
	}
	req.Intent.ContinueFlag = !cont
	if req.Intent.ContinueFlag {
		req.Intent.Input = ""
	}
	if _, err := a.facade.Call(a.ctx, a.cc(cmd), hostapi.MethodDebugAgentStart, p4MustJSON(a.t, req)); hostapi.CodeOf(err) != hostapi.CodeIdempotencyConflict {
		a.t.Fatalf("continueFlag not bound to start identity: %q", hostapi.CodeOf(err))
	}
	return out
}

func (a *p4AgentCase) snapshot() hostapi.AgentDebugSnapshotView {
	a.t.Helper()
	var s hostapi.AgentDebugSnapshotView
	a.call(hostapi.MethodDebugAgentSnapshot, "", hostapi.DebugAgentSnapshotRequest{Scope: a.scope, AttachmentID: a.attachment}, &s)
	return s
}

func (a *p4AgentCase) watch(runID string) hostapi.Stream {
	a.t.Helper()
	stream, err := a.facade.OpenStream(a.ctx, a.cc(""), hostapi.MethodDebugAgentWatch, p4MustJSON(a.t, hostapi.DebugAgentWatchRequest{
		Scope: a.scope, AttachmentID: a.attachment, RunID: runID,
	}))
	if err != nil {
		a.t.Fatal(err)
	}
	a.t.Cleanup(func() { stream.Close() })
	return stream
}

func (a *p4AgentCase) frame(stream hostapi.Stream, kind, runID string, seq int) hostapi.AgentDebugSnapshotView {
	a.t.Helper()
	raw, err := stream.Recv(a.ctx)
	if err != nil {
		a.t.Fatalf("watch %s: %v", kind, err)
	}
	p4AgentNoPayload(a.t, raw)
	var frame hostapi.AgentDebugWatchItem
	if err := json.Unmarshal(raw, &frame); err != nil {
		a.t.Fatal(err)
	}
	if frame.Kind != kind || frame.Sequence != strconv.Itoa(seq) || frame.Snapshot.RunID != runID || len(frame.Snapshot.Events) != 10 {
		a.t.Fatalf("expected %s[%d] on pinned run, received %s[%s]", kind, seq, frame.Kind, frame.Sequence)
	}
	return frame.Snapshot
}

func (a *p4AgentCase) pause(runID, event string) hostapi.AgentDebugSnapshotView {
	a.t.Helper()
	watch, err := a.engine.WatchAgentDebug(a.ctx, a.scope.SessionID)
	if err != nil {
		a.t.Fatal(err)
	}
	for {
		live, changed, err := watch.Snapshot(a.ctx)
		if err != nil || live.RunID != runID || changed == nil {
			a.t.Fatalf("lost paused run: state=%s error=%v", live.State, err)
		}
		if live.State == "paused" {
			s := a.snapshot()
			if s.State != "paused" || s.RunID != runID || s.Boundary.Event != event ||
				!hostapi.ValidP4Pos(s.Revision) || parseP4Pos(s.Revision) != live.Revision {
				a.t.Fatalf("refresh: expected pause at %s, got %s/%s", event, s.State, s.Boundary.Event)
			}
			return s
		}
		select {
		case <-changed:
		case <-a.ctx.Done():
			a.t.Fatalf("pause at %s never reached", event)
		}
	}
}

func (a *p4AgentCase) request(s hostapi.AgentDebugSnapshotView, action string) hostapi.DebugAgentControlRequest {
	return hostapi.DebugAgentControlRequest{
		Scope: a.scope, AttachmentID: a.attachment, RunID: s.RunID, Revision: s.Revision, Action: action,
	}
}

func (a *p4AgentCase) control(cmd string, req hostapi.DebugAgentControlRequest) hostapi.AgentDebugSnapshotView {
	a.t.Helper()
	var out hostapi.AgentDebugSnapshotView
	a.call(hostapi.MethodDebugAgentControl, cmd, req, &out)
	if out.RunID != req.RunID || parseP4Pos(out.Revision) != parseP4Pos(req.Revision)+1 {
		a.t.Fatalf("control %s did not return the committed revision", req.Action)
	}
	return out
}

func (a *p4AgentCase) refused(cmd string, req hostapi.DebugAgentControlRequest, code hostapi.Code) {
	a.t.Helper()
	raw, err := a.facade.Call(a.ctx, a.cc(cmd), hostapi.MethodDebugAgentControl, p4MustJSON(a.t, req))
	if hostapi.CodeOf(err) != code || len(raw) != 0 {
		a.t.Fatalf("control %s: want %v, got %v", req.Action, code, err)
	}
}

func (a *p4AgentCase) stopped(runID, status string) {
	a.t.Helper()
	select {
	case event := <-a.stops:
		if event.RunID != runID {
			a.t.Fatal("wrong run ended")
		}
	case <-a.ctx.Done():
		a.t.Fatal("run did not end")
	}
	id, err := a.engine.RunIdentity(a.ctx, a.scope.SessionID)
	if err != nil || id.RunID != runID || id.Status != status {
		a.t.Fatalf("terminal status=%s, want %s: %v", id.Status, status, err)
	}
	if status == "interrupted" {
		var cause struct{ Kind string }
		if json.Unmarshal(id.Error, &cause) != nil || cause.Kind != "cancelled" {
			a.t.Fatal("interruption was not cancellation")
		}
	}
}

func TestP4WP2R2AgentStartHistory(t *testing.T) {
	type startCase struct {
		name             string
		cont             bool
		input            string
		created, history hostapi.Code
	}
	cases := []startCase{
		{"first-empty", false, "", "", hostapi.CodePreconditionFailed},
		{"resume", true, "", hostapi.CodePreconditionFailed, ""},
		{"input", false, "fixture-input", "", ""},
		{"contradiction", true, "fixture-input", hostapi.CodeInvalidArgument, hostapi.CodeInvalidArgument},
		{"white", false, " \t\n", hostapi.CodeInvalidArgument, hostapi.CodeInvalidArgument},
	}
	run := func(t *testing.T, history bool, tc startCase) {
		a := newP4AgentCase(t, false)
		// An unexpected admission can leave a negative case paused. The fixture joins the run on close.
		t.Cleanup(func() { a.facade.supervisor.Cancel(a.scope.SessionID) })
		want := tc.created
		if history {
			seed := a.start("seed-start", false)
			s := a.pause(seed.RunID, "BeforeModelCall")
			a.control("seed-continue", a.request(s, "continue"))
			a.stopped(seed.RunID, "completed")
			want = tc.history
		}

		observe := func() (runtime.RunIdentity, []runtime.Message) {
			t.Helper()
			id, err := a.engine.RunIdentity(a.ctx, a.scope.SessionID)
			if err != nil {
				t.Fatalf("run identity: %s", hostapi.CodeOf(err))
			}
			rows, err := a.handle.RecentMessages(a.ctx, 64)
			if err != nil {
				t.Fatalf("recent messages: %s", hostapi.CodeOf(err))
			}
			return id, rows
		}
		before, prior := observe()
		calls := a.model.calls.Load()
		unchanged := func(id runtime.RunIdentity, rows []runtime.Message) {
			t.Helper()
			now, current := observe()
			if now.RunID != id.RunID || now.Epoch != id.Epoch {
				t.Error("refusal or replay changed run identity")
			}
			if len(current) != len(rows) {
				t.Error("refusal or replay changed message count")
			}
			if a.model.calls.Load() != calls {
				t.Error("provider called before continue")
			}
		}

		req := hostapi.DebugAgentStartRequest{
			Scope: a.scope, AttachmentID: a.attachment,
			Intent: hostapi.AgentDebugStartIntent{
				Mode: hostapi.ModeInteractive, Model: "test/m0", ContinueFlag: tc.cont, Input: tc.input,
			},
			Debug: hostapi.AgentDebugStartOptions{PauseOnStart: true},
		}
		start := func(expected hostapi.Code) hostapi.CommandReceipt {
			t.Helper()
			raw, err := a.facade.Call(a.ctx, a.cc("r2-start"), hostapi.MethodDebugAgentStart, p4MustJSON(t, req))
			if expected != "" {
				if code := hostapi.CodeOf(err); code != expected || len(raw) != 0 {
					t.Errorf("start code = %q, want %q with no result", code, expected)
				}
				return hostapi.CommandReceipt{}
			}
			if err != nil {
				t.Fatalf("start: %s", hostapi.CodeOf(err))
			}
			p4AgentNoPayload(t, raw)
			var r hostapi.CommandReceipt
			if json.Unmarshal(raw, &r) != nil || r.Phase != hostapi.PhaseAdmitted || r.SessionID != a.scope.SessionID ||
				r.RunID == "" || r.RunID == before.RunID || r.SessionEpoch != strconv.FormatInt(before.Epoch+1, 10) {
				t.Fatal("expected admission for the next run epoch")
			}
			return r
		}

		r := start(want)
		if want != "" {
			unchanged(before, prior)
			return
		}
		paused := a.pause(r.RunID, "BeforeModelCall")
		id, rows := observe()
		if id.RunID != r.RunID || id.Epoch != before.Epoch+1 {
			t.Error("paused run does not match the admitted run and epoch")
		}
		if !history && tc.name == "first-empty" {
			if len(rows) != len(prior) {
				t.Error("empty first start appended a message")
			}
			req.Intent.ContinueFlag = true
			start(hostapi.CodeIdempotencyConflict)
			req.Intent.ContinueFlag = false
		} else {
			content, origin := tc.input, ""
			if tc.cont {
				content, origin = protocol.ResumeContent, protocol.OriginResume
			}
			var msg protocol.Message
			if len(rows) != len(prior)+1 || json.Unmarshal(rows[len(prior)].JSON, &msg) != nil ||
				msg.Role != "user" || msg.Content != content || msg.Origin != origin {
				t.Error("start did not append exactly one matching user message")
			}
		}
		if replay := start(""); replay.RunID != r.RunID {
			t.Error("replay changed the admitted run")
		}
		unchanged(id, rows)
		a.control("r2-continue", a.request(paused, "continue"))
		a.stopped(r.RunID, "completed")
	}
	for _, state := range []string{"created", "history"} {
		t.Run(state, func(t *testing.T) {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) { run(t, state == "history", tc) })
			}
		})
	}
}

func TestP4WP2AgentDebugStartStepContinue(t *testing.T) {
	a := newP4AgentCase(t, true)
	catalog := []string{"BeforeModelCall", "AfterModelCall", "BeforeToolCall", "AfterToolCall", "ToolFailure",
		"PermissionDenied", "BeforeSubagentStart", "AfterSubagentEnd", "WorkflowTransition", "BeforeDelivery"}
	idle := a.snapshot()
	if idle.State != "inactive" || idle.RunID != "" || idle.Revision != "0" || !slices.Equal(idle.Events, catalog) {
		t.Fatal("idle snapshot changed run state or boundary order")
	}
	r := a.start("debug-start", false)
	s := a.pause(r.RunID, "BeforeModelCall")
	if s.Reason != "pause" || a.model.calls.Load() != 0 {
		t.Fatal("ordinary run dispatched before initial pause")
	}
	w := a.watch("")
	if a.frame(w, "open", r.RunID, 0).Revision != s.Revision {
		t.Fatal("watch opened on wrong revision")
	}
	for _, step := range []struct {
		action, event string
		models        int32
	}{
		{"step_model", "AfterModelCall", 1},
		{"step_agent", "BeforeToolCall", 1},
		{"step_tool", "AfterToolCall", 1},
		{"step_turn", "BeforeModelCall", 1},
	} {
		req := a.request(s, step.action)
		result := a.control(step.action, req)
		s = a.pause(r.RunID, step.event)
		if result.State != "running" || s.Reason != step.action || a.model.calls.Load() != step.models || a.model.maxTokens.Load() != 73 {
			t.Fatalf("incorrect %s behavior", step.action)
		}
		if step.event == "AfterToolCall" && (s.Boundary.Tool != "read_file" || s.Boundary.ToolCallID != "read-one" || s.Boundary.Failed || s.Boundary.Denied) {
			t.Fatal("tool metadata missing or tool not executed")
		}
		if replay := a.control(step.action, req); replay.Revision != result.Revision {
			t.Fatal("replay did not return original revision")
		}
		a.refused("stale-"+step.action, req, hostapi.CodeStaleEpoch)
		if got := a.snapshot(); got.Revision != s.Revision || got.State != "paused" {
			t.Fatal("stale step or replay consumed another pause")
		}
	}
	a.frame(w, "gap", r.RunID, 1)
	if a.frame(w, "status", r.RunID, 2).Revision != s.Revision {
		t.Fatal("gap did not resynchronize to the latest pause")
	}
	bp := a.request(s, "breakpoints")
	bp.Breakpoints = []hostapi.AgentDebugBreakpointSpec{{
		ID: "agent-label-sentinel", Event: "BeforeDelivery", Enabled: true, Once: true, Conditions: map[string]string{"failed": "false"},
	}}
	s = a.control("debug-points", bp)
	if got := a.frame(w, "status", r.RunID, 3); got.State != "paused" || got.Revision != s.Revision {
		t.Fatal("breakpoint update lost its notification or resumed execution")
	}
	a.control("debug-continue", a.request(s, "continue"))
	s = a.pause(r.RunID, "BeforeDelivery")
	if s.Reason != "breakpoint" || a.model.calls.Load() != 2 {
		t.Fatal("new delivery breakpoint not applied")
	}
	a.control("debug-deliver", a.request(s, "continue"))
	a.stopped(r.RunID, "completed")
	continued := a.start("debug-resume", true)
	if continued.RunID == r.RunID || continued.SessionEpoch == r.SessionEpoch {
		t.Fatal("continuation did not admit a new run")
	}
	s = a.pause(continued.RunID, "BeforeModelCall")
	if s.Reason != "breakpoint" || a.model.calls.Load() != 2 {
		t.Fatal("continuation silently dropped its breakpoint")
	}
	rows, err := a.handle.RecentMessages(a.ctx, 64)
	if err != nil {
		t.Fatal(err)
	}
	inputs, resumes := 0, 0
	for _, row := range rows {
		var m protocol.Message
		if err := json.Unmarshal(row.JSON, &m); err != nil {
			t.Fatal(err)
		}
		if m.Role == "user" && m.Content == "agent-input-sentinel" {
			inputs++
		}
		if m.Origin == protocol.OriginResume && m.Content == protocol.ResumeContent {
			resumes++
		}
	}
	if inputs != 1 || resumes != 1 {
		t.Fatalf("input rows=%d, native resume rows=%d", inputs, resumes)
	}
	a.control("debug-finish", a.request(s, "continue"))
	a.stopped(continued.RunID, "completed")
	if a.model.calls.Load() != 3 {
		t.Fatal("model call replayed or lost")
	}
	for _, cmd := range []string{"debug-start", "debug-resume", "debug-points", "step_agent", "debug-deliver"} {
		rec, err := a.engine.GetHostReceipt(a.ctx, a.ns, cmd, "p4client", a.scope.WorkspaceID)
		if err != nil || rec.ResultJSON == "" {
			t.Fatalf("%s receipt unavailable: %v", cmd, err)
		}
		p4AgentNoPayload(t, []byte(rec.ResultJSON))
	}
	page, err := a.engine.QueryRuntimeEvents(a.ctx, runtime.RuntimeEventQuery{SessionID: a.scope.SessionID, Type: "debug.agent.state"})
	if err != nil || len(page.Events) == 0 {
		t.Fatal("missing Core debugger events")
	}
	for _, event := range page.Events {
		p4AgentNoPayload(t, event.Data)
	}
}

func TestP4WP2AgentDebugDetachCancelReplacement(t *testing.T) {
	a := newP4AgentCase(t, false)
	r := a.start("original", false)
	first := a.pause(r.RunID, "BeforeModelCall")
	observer := *a.p4Fixture
	observer.attachment = "view-attachment"
	observer.releaseCh = make(chan struct{})
	otherView := func() hostapi.Stream {
		t.Helper()
		cc := observer.cc("")
		cc.ClientID = "p4-second"
		stream, err := a.facade.OpenStream(a.ctx, cc, hostapi.MethodDebugAgentWatch, p4MustJSON(t, hostapi.DebugAgentWatchRequest{
			Scope: a.scope, AttachmentID: observer.attachment, RunID: r.RunID,
		}))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { stream.Close() })
		a.frame(stream, "open", r.RunID, 0)
		return stream
	}
	for _, reason := range []string{"close", "revoke", "release"} {
		w := otherView()
		switch reason {
		case "close":
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
		case "revoke":
			a.gate.SetGrants(nil)
		case "release":
			close(observer.releaseCh)
		}
		probe, cancel := context.WithTimeout(a.ctx, 3*time.Second)
		frame, err := w.Recv(probe)
		timedOut := probe.Err() != nil
		cancel()
		if err == nil || timedOut || len(frame) != 0 {
			t.Fatalf("%s left a readable or hanging watch", reason)
		}
		if reason == "revoke" {
			a.gate.SetGrants(hostapi.SupportedCapabilities())
		}
		if s := a.snapshot(); s.State != "paused" || s.RunID != first.RunID || s.Revision != first.Revision || a.model.calls.Load() != 0 {
			t.Fatalf("%s mutated the paused run", reason)
		}
	}
	a.refused("reject-close", a.request(first, "close"), hostapi.CodeInvalidArgument)
	missing := a.request(first, "cancel")
	missing.RunID = "missing"
	a.refused("absent", missing, hostapi.CodeNotFound)
	other, err := a.engine.NewSession(a.ctx, runtime.SessionOptions{Goal: "other session"})
	if err != nil {
		t.Fatal(err)
	}
	foreign := a.request(first, "cancel")
	foreign.Scope.SessionID = other.ID
	a.refused("foreign", foreign, hostapi.CodeNotFound)
	w := a.watch("")
	a.frame(w, "open", r.RunID, 0)
	observer.attachment = "attached-again"
	observer.releaseCh = make(chan struct{})
	second := otherView()
	cancel := a.request(first, "cancel")
	if got := a.control("explicit", cancel); got.State != "cancel_requested" {
		t.Fatal("cancel was presented as a resume or final state")
	}
	a.stopped(r.RunID, "interrupted")
	if a.model.calls.Load() != 0 {
		t.Fatal("observer detach or cancel ran the model")
	}
	replacement := a.start("replacement", true)
	pause := a.pause(replacement.RunID, "BeforeModelCall")
	for _, stream := range []hostapi.Stream{w, second} {
		a.frame(stream, "gap", r.RunID, 1)
		if end := a.frame(stream, "end", r.RunID, 2); end.State != "closed" {
			t.Fatal("original watch did not end on its pinned run")
		}
		if frame, err := stream.Recv(a.ctx); err == nil || len(frame) > 0 {
			t.Fatal("watch followed replacement")
		}
	}
	if replay := a.control("explicit", cancel); replay.RunID != r.RunID {
		t.Fatal("cancel replay retargeted the new run")
	}
	cancel.Revision = pause.Revision
	a.refused("delayed", cancel, hostapi.CodeStaleEpoch)
	if s := a.snapshot(); s.State != "paused" || s.RunID != replacement.RunID || s.Revision != pause.Revision {
		t.Fatal("delayed cancellation reached replacement")
	}
	a.control("finish-new", a.request(pause, "continue"))
	a.stopped(replacement.RunID, "completed")
	if a.model.calls.Load() != 1 {
		t.Fatal("replacement cancelled or model call duplicated")
	}
}
