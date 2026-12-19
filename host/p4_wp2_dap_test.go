//go:build unix

package host

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/evalruntime"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/debugger/dapfake"
	"github.com/edynasty/LumenCortex/runtime"
)

type dapHostFixture struct {
	*p4Fixture
	ctx   context.Context
	scope hostapi.Scope
}

func p4DAPTestSandbox(t *testing.T) evalruntime.SandboxOptions {
	t.Helper()
	if goruntime.GOOS != "linux" {
		return evalruntime.SandboxOptions{}
	}
	path := os.Getenv("LC_TEST_SANDBOX_BWRAP")
	if path == "" {
		t.Skip("Linux DAP tests need LC_TEST_SANDBOX_BWRAP, a caller-isolated bubblewrap path; the program sandbox refuses an unverified caller")
	}
	return evalruntime.SandboxOptions{BubblewrapPath: path, RequireCallerIsolation: true}
}

func newDAPHostFixture(t *testing.T, cfg dapfake.Config) *dapHostFixture {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Trace = true
	f := newP4FixtureOptions(t, true, func(opts *runtime.Options) {
		path, err := dapfake.WriteConfig(opts.Workspace, cfg)
		if err != nil {
			t.Fatal(err)
		}
		args := dapfake.Args(path)
		args[0] = "-test.run=^TestP4WP2ProgramDAPHostLifecycle$"
		opts.Debug = &runtime.DebugOptions{
			Adapters: []runtime.DebugAdapter{{ID: "fake", Command: exe, Args: args}},
			Sandbox:  p4DAPTestSandbox(t),
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	session, err := f.engine.NewSession(ctx, runtime.SessionOptions{Goal: "debug fixture"})
	if err != nil {
		t.Fatal(err)
	}
	scope := f.scope()
	scope.SessionID = session.ID
	return &dapHostFixture{p4Fixture: f, ctx: ctx, scope: scope}
}

func (f *dapHostFixture) call(method, id string, req, result any) {
	f.t.Helper()
	raw, err := f.facade.Call(f.ctx, f.cc(id), method, p4MustJSON(f.t, req))
	if err != nil {
		f.t.Fatalf("%s (%s): %v", method, id, err)
	}
	if bytes.Contains(raw, []byte(f.ws)) || bytes.Contains(raw, []byte(":null")) {
		f.t.Fatalf("%s leaked an absolute path or returned null", method)
	}
	if err := json.Unmarshal(raw, result); err != nil {
		f.t.Fatalf("decode %s: %v", method, err)
	}
}

func (f *dapHostFixture) refuse(method, id string, req any, want hostapi.Code) error {
	f.t.Helper()
	out, err := f.facade.Call(f.ctx, f.cc(id), method, p4MustJSON(f.t, req))
	if len(out) != 0 || hostapi.CodeOf(err) != want {
		f.t.Fatalf("%s (%s): got %v and %d bytes, want %s", method, id, err, len(out), want)
	}
	return err
}

func (f *dapHostFixture) grant(enabled, evaluate bool) {
	f.t.Helper()
	req := hostapi.DebugDAPGrantSetRequest{Scope: f.scope, AttachmentID: f.attachment, Enabled: enabled, AllowEvaluate: evaluate}
	var got hostapi.DebugDAPGrantView
	f.call(hostapi.MethodDebugDAPGrantSet, "grant-"+strconv.FormatBool(enabled), req, &got)
	effective, err := f.engine.DebugGrant(f.ctx, f.scope.SessionID)
	if err != nil || got.Enabled != enabled || got.AllowEvaluate != evaluate || got.AllowAttach ||
		effective.Enabled != enabled || effective.AllowEvaluate != evaluate || effective.AllowAttach {
		f.t.Fatalf("grant: %+v effective %+v %v", got, effective, err)
	}
}

func (f *dapHostFixture) state() hostapi.DebugDAPStateView {
	f.t.Helper()
	var got hostapi.DebugDAPStateView
	f.call(hostapi.MethodDebugDAPState, "", hostapi.DebugDAPStateRequest{Scope: f.scope, AttachmentID: f.attachment}, &got)
	return got
}

func (f *dapHostFixture) start() hostapi.DebugDAPSessionView {
	f.t.Helper()
	var got hostapi.DebugDAPSessionView
	f.call(hostapi.MethodDebugDAPStart, "launch", hostapi.DebugDAPStartRequest{
		Scope: f.scope, AttachmentID: f.attachment, AdapterID: "fake", Program: "main.go", Args: []string{"private-launch-argument"},
	}, &got)
	if got.Target.ServerInstanceID != f.serverInstance || got.Target.ControlEpoch != "1" || got.Owner != "human" ||
		got.State != "configuring" || !slices.Contains(got.ExceptionFilters, "uncaught") {
		f.t.Fatalf("start: %+v", got)
	}
	return got
}

func (f *dapHostFixture) control(s hostapi.DebugDAPSessionView, action string) hostapi.DebugDAPControlWaitResult {
	f.t.Helper()
	var got hostapi.DebugDAPControlWaitResult
	f.call(hostapi.MethodDebugDAPControlAndWait, action, hostapi.DebugDAPControlAndWaitRequest{
		Scope: f.scope, AttachmentID: f.attachment, Target: s.Target, Action: action, ThreadID: s.ThreadID,
	}, &got)
	if !got.Accepted || got.WaitOutcome != "stopped" || got.Session.State != "stopped" || !hostapi.ValidP4Pos(got.Session.StopEpoch) {
		f.t.Fatalf("unexpected %s stop: %+v", action, got)
	}
	return got
}

func (f *dapHostFixture) output(s hostapi.DebugDAPSessionView, offset string) hostapi.Stream {
	f.t.Helper()
	stream, err := f.facade.OpenStream(f.ctx, f.cc(""), hostapi.MethodDebugDAPOutput,
		p4MustJSON(f.t, hostapi.DebugDAPOutputRequest{Scope: f.scope, AttachmentID: f.attachment, Target: s.Target, Offset: offset}))
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { stream.Close() })
	open := f.recv(stream, "open")
	if open.Target != s.Target || open.Offset != offset || open.NextOffset != offset || open.OmissionVisible {
		f.t.Fatal("incorrect output opening frame")
	}
	return stream
}

func (f *dapHostFixture) recv(stream hostapi.Stream, kind string) hostapi.DebugDAPOutputItem {
	f.t.Helper()
	raw, err := stream.Recv(f.ctx)
	var got hostapi.DebugDAPOutputItem
	if err != nil || len(raw) > 64<<10 || json.Unmarshal(raw, &got) != nil || got.Kind != kind {
		f.t.Fatalf("want %s, got %s (%d bytes): %v", kind, got.Kind, len(raw), err)
	}
	return got
}

func (f *dapHostFixture) commands() []string {
	f.t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.ws, dapfake.TraceName))
	if err != nil {
		f.t.Fatal(err)
	}
	return strings.Fields(string(raw))
}

func (f *dapHostFixture) stop(s hostapi.DebugDAPSessionView, terminate bool) hostapi.DebugDAPStopResult {
	f.t.Helper()
	var got hostapi.DebugDAPStopResult
	f.call(hostapi.MethodDebugDAPStop, "stop", hostapi.DebugDAPStopRequest{
		Scope: f.scope, AttachmentID: f.attachment, Target: s.Target, TerminateDebuggee: terminate,
	}, &got)
	if got.TerminateDebuggee != terminate || got.AdapterState != "closed" || got.Cleanup != "disconnect" ||
		!slices.Contains(f.commands(), "disconnect:"+strconv.FormatBool(terminate)) {
		f.t.Fatalf("disconnect was not observed: %+v", got)
	}
	return got
}

func TestP4WP2ProgramDAPHostLifecycle(t *testing.T) {
	if served, err := dapfake.ServeIfSelected(); served {
		if err != nil {
			t.Fatal(err)
		}
		os.Exit(0)
	}
	f := newDAPHostFixture(t, dapfake.Config{
		StopBeforeConfigureReply: true, ThrowOnResume: true, ReuseReferences: true, EvaluateReference: true,
		BreakpointMove: 2, Unverified: true, Locals: []dapfake.Local{{Name: "evalMarker", Type: "string", Value: "live-result-marker"}},
	})
	if state := f.state(); state.Grant.Enabled || len(state.Adapters) != 1 || state.Adapters[0].ID != "fake" || len(state.Sessions) != 0 {
		t.Fatalf("unexpected initial state: %+v", state)
	}
	f.grant(true, true)
	s := f.start()
	if f.start().Target != s.Target || len(f.state().Sessions) != 1 {
		t.Fatal("replayed launch created a second target")
	}
	req := hostapi.DebugDAPSetBreakpointsRequest{
		Scope: f.scope, AttachmentID: f.attachment, Target: s.Target, Path: "main.go",
		Breakpoints: []hostapi.DebugDAPBreakpointSpec{{Line: 3, Condition: "private-breakpoint-condition"}},
	}
	var bp hostapi.DebugDAPBreakpointsResult
	f.call(hostapi.MethodDebugDAPSetBreakpoints, "bp", req, &bp)
	if len(bp.Breakpoints) != 1 || bp.Breakpoints[0].RequestedLine != 3 || bp.Breakpoints[0].Line != 5 || bp.Breakpoints[0].Verified {
		t.Fatalf("adapter verification was not projected: %+v", bp)
	}
	ex := hostapi.DebugDAPSetExceptionBreakpointsRequest{Scope: f.scope, AttachmentID: f.attachment, Target: s.Target, Filters: []string{"unsupported"}}
	f.refuse(hostapi.MethodDebugDAPSetExceptionBreakpoints, "filter-bad", ex, hostapi.CodePermissionDenied)
	ex.Filters = []string{"uncaught"}
	var applied hostapi.DebugDAPExceptionBreakpointsResult
	f.call(hostapi.MethodDebugDAPSetExceptionBreakpoints, "filter", ex, &applied)
	if !slices.Equal(applied.Filters, ex.Filters) || applied.Breakpoints == nil {
		t.Fatalf("exception filters: %+v", applied)
	}
	first := f.control(s, "configure")
	if first.ExceptionID != "SIGABRT" || first.StopReason != "exception" || slices.Contains(f.commands(), "continue") {
		t.Fatalf("early exception stop: %+v", first)
	}
	s = first.Session
	inspect := hostapi.DebugDAPInspectRequest{Scope: f.scope, AttachmentID: f.attachment, Target: s.Target, StopEpoch: s.StopEpoch, Kind: "threads"}
	read := func() hostapi.DebugDAPInspectView {
		t.Helper()
		var view hostapi.DebugDAPInspectView
		f.call(hostapi.MethodDebugDAPInspect, "", inspect, &view)
		if view.StopEpoch != inspect.StopEpoch || view.Threads == nil || view.StackFrames == nil || view.Scopes == nil || view.Variables == nil {
			t.Fatal("inspection epoch or array shape lost")
		}
		return view
	}
	threads := read().Threads
	if len(threads) != 1 || threads[0].ID != s.ThreadID {
		t.Fatal("missing active thread")
	}
	inspect.Kind, inspect.Reference, inspect.Count = "stackTrace", s.ThreadID, 1
	stack := read()
	if len(stack.StackFrames) != 1 || stack.TotalFrames == nil || *stack.TotalFrames != 2 || !stack.Omitted || stack.StackFrames[0].Path != "main.go" {
		t.Fatalf("frame page: %+v", stack)
	}
	frame := stack.StackFrames[0]
	inspect.Kind, inspect.Reference = "scopes", frame.ID
	scopes := read().Scopes
	if len(scopes) != 2 || scopes[0].Name != "Locals" {
		t.Fatal("missing local scope")
	}
	inspect.Kind, inspect.Reference = "variables", scopes[0].VariablesReference
	if vars := read().Variables; len(vars) != 1 || vars[0].Name != "evalMarker" || vars[0].Value != "live-result-marker" {
		t.Fatal("wrong variables at current stop")
	}
	eval := hostapi.DebugDAPEvaluateRequest{Scope: f.scope, AttachmentID: f.attachment, Target: s.Target,
		StopEpoch: s.StopEpoch, FrameID: frame.ID, Expression: "evalMarker", SideEffects: true}
	var result hostapi.DebugDAPEvaluateResult
	f.call(hostapi.MethodDebugDAPEvaluate, "eval", eval, &result)
	if result.Result != "live-result-marker" || result.Type != "string" || result.VariablesReference != inspect.Reference || result.Omitted {
		t.Fatal("live evaluation response lost or misprojected")
	}
	step := f.control(s, "step_over")
	if step.Session.StopEpoch == s.StopEpoch || step.StopReason != "step" {
		t.Fatalf("step did not advance the stop: %+v", step)
	}
	before := f.commands()
	f.refuse(hostapi.MethodDebugDAPInspect, "", inspect, hostapi.CodeStaleEpoch)
	inspect.Kind, inspect.Reference = "scopes", frame.ID
	f.refuse(hostapi.MethodDebugDAPInspect, "", inspect, hostapi.CodeStaleEpoch)
	f.refuse(hostapi.MethodDebugDAPEvaluate, "eval-old", eval, hostapi.CodeStaleEpoch)
	var replay hostapi.DebugDAPEvaluateResult
	f.call(hostapi.MethodDebugDAPEvaluate, "eval", eval, &replay)
	if !replay.Omitted || replay.Result != "" || replay.VariablesReference != 0 || !slices.Equal(before, f.commands()) {
		t.Fatal("stale request or replay evaluated again or disclosed an old value")
	}
	inspect.Kind, inspect.Reference, inspect.StopEpoch = "stackTrace", step.Session.ThreadID, step.Session.StopEpoch
	if fresh := read(); len(fresh.StackFrames) != 1 || fresh.StackFrames[0].Line == frame.Line || fresh.TotalFrames == nil || *fresh.TotalFrames != 2 {
		t.Fatal("new stop did not supply a fresh stack")
	}
	for _, id := range []string{"launch", "bp", "eval"} {
		rec, err := f.engine.GetHostReceipt(f.ctx, f.ns, id, "p4client", f.scope.WorkspaceID)
		if err != nil || rec.Outcome != "succeeded" || rec.ResultJSON == "" {
			t.Fatalf("missing settled %s receipt: %v", id, err)
		}
		for _, marker := range []string{"evalMarker", "live-result-marker", "private-launch-argument", "private-breakpoint-condition", f.ws} {
			if strings.Contains(rec.ResultJSON, marker) {
				t.Fatalf("%s receipt contained private data", id)
			}
		}
	}
	if stop := f.stop(step.Session, true); stop.TargetOutcome != "terminate_requested" {
		t.Fatal("adapter exit fabricated a debuggee exit")
	}
}

func TestP4WP2ProgramDAPHostOutputAndObserver(t *testing.T) {
	chunk := "output-marker-" + strings.Repeat("abcdefgh", 128)
	const count = 353
	f := newDAPHostFixture(t, dapfake.Config{Output: chunk, OutputCount: count})
	f.grant(true, false)
	s := f.control(f.start(), "configure").Session
	expected := []byte(strings.Repeat(chunk, count))
	first := uint64(len(expected) - (256 << 10))
	if parseP4Pos(s.FirstOffset) != first || parseP4Pos(s.NextOffset) != uint64(len(expected)) {
		t.Fatalf("output window [%s,%s)", s.FirstOffset, s.NextOffset)
	}
	before := f.commands()
	_, err := f.facade.OpenStream(f.ctx, f.cc(""), hostapi.MethodDebugDAPOutput, p4MustJSON(t, hostapi.DebugDAPOutputRequest{
		Scope: f.scope, AttachmentID: f.attachment, Target: s.Target, Offset: strconv.Itoa(len(expected) + 1),
	}))
	if hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("future offset: %v", err)
	}
	stream := f.output(s, "0")
	gap := f.recv(stream, "gap")
	if !gap.OmissionVisible || gap.Offset != "0" || gap.NextOffset != s.FirstOffset || gap.DataBase64 != "" {
		t.Fatalf("bad gap: %+v", gap)
	}
	var got []byte
	for pos := first; pos < uint64(len(expected)); {
		item := f.recv(stream, "data")
		part, err := base64.StdEncoding.Strict().DecodeString(item.DataBase64)
		if err != nil || len(part) == 0 || parseP4Pos(item.Offset) != pos || parseP4Pos(item.NextOffset) != pos+uint64(len(part)) {
			t.Fatalf("non-contiguous bytes at %d: %v", pos, err)
		}
		got = append(got, part...)
		pos += uint64(len(part))
	}
	if !bytes.Equal(got, expected[first:]) {
		t.Fatal("wrong retained output window")
	}
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}
	close(f.releaseCh)
	f.releaseCh = make(chan struct{})
	f.attachment = "reattached"
	state := f.state()
	if len(state.Sessions) != 1 || state.Sessions[0].State != "stopped" || state.Sessions[0].Target != s.Target || !slices.Equal(before, f.commands()) {
		t.Fatal("last observer detach changed the paused target or sent an adapter request")
	}
	page, err := f.engine.QueryRuntimeEvents(f.ctx, runtime.RuntimeEventQuery{SessionID: f.scope.SessionID, Limit: 1000})
	if err != nil || page.HasMore || len(page.Events) == 0 {
		t.Fatalf("event history unavailable: %v", err)
	}
	sawStop := false
	for _, e := range page.Events {
		if e.Type == "debug.output" || bytes.Contains(p4MustJSON(t, e), []byte("output-marker-")) {
			t.Fatal("program output entered EventStore")
		}
		sawStop = sawStop || e.Type == "debug.stopped"
	}
	if !sawStop {
		t.Fatal("no persisted stopped event behind the output burst")
	}
	tail := f.output(s, s.NextOffset)
	stop := f.stop(s, false)
	if stop.TargetOutcome != "detach_requested" {
		t.Fatalf("detach was not distinguished from terminate: %s", stop.TargetOutcome)
	}
	end := f.recv(tail, "end")
	if end.State != "closed" || end.Offset != s.NextOffset || end.NextOffset != end.Offset {
		t.Fatalf("bad terminal frame: %+v", end)
	}
	if closed := f.state().Sessions; len(closed) != 1 || closed[0].State != "closed" {
		t.Fatal("closed session vanished")
	}
	after := f.commands()
	f.stop(s, false)
	if !slices.Equal(after, f.commands()) {
		t.Fatal("disconnect replay sent another request")
	}
	f.recv(f.output(s, s.NextOffset), "end")
}

func TestP4WP2ProgramDAPHostAuthorityAndTakeover(t *testing.T) {
	f := newDAPHostFixture(t, dapfake.Config{})
	f.grant(true, false)
	s := f.control(f.start(), "configure").Session
	before := f.commands()
	eval := hostapi.DebugDAPEvaluateRequest{Scope: f.scope, AttachmentID: f.attachment, Target: s.Target,
		StopEpoch: s.StopEpoch, FrameID: 1000, Expression: "count", SideEffects: true}
	grants := slices.DeleteFunc(slices.Clone(hostapi.SupportedCapabilities()), func(v string) bool { return v == hostapi.CapDebugDAPEvaluate })
	f.gate.SetGrants(grants)
	f.refuse(hostapi.MethodDebugDAPEvaluate, "no-cap", eval, hostapi.CodePermissionDenied)
	f.gate.SetGrants(hostapi.SupportedCapabilities())
	f.refuse(hostapi.MethodDebugDAPEvaluate, "no-session-grant", eval, hostapi.CodePermissionDenied)
	if !slices.Equal(before, f.commands()) || f.state().Sessions[0].State != "stopped" {
		t.Fatal("denied evaluation touched the debuggee")
	}
	eval.SideEffects = false
	var read hostapi.DebugDAPEvaluateResult
	f.call(hostapi.MethodDebugDAPEvaluate, "lookup", eval, &read)
	if read.Result != "3" || slices.Contains(f.commands(), "evaluate") {
		t.Fatal("read-only lookup invoked adapter evaluation")
	}
	req := hostapi.DebugDAPTakeoverRequest{Scope: f.scope, AttachmentID: f.attachment, Target: s.Target, Owner: "agent"}
	var taken hostapi.DebugDAPSessionView
	f.call(hostapi.MethodDebugDAPTakeover, "take", req, &taken)
	if taken.Owner != "agent" || taken.Target.ControlEpoch != "2" || taken.StopEpoch != s.StopEpoch {
		t.Fatal("control and stop epochs were not distinct")
	}
	f.refuse(hostapi.MethodDebugDAPTakeover, "take-stale", req, hostapi.CodeStaleEpoch)
	f.refuse(hostapi.MethodDebugDAPStop, "stop-stale", hostapi.DebugDAPStopRequest{
		Scope: f.scope, AttachmentID: f.attachment, Target: s.Target, TerminateDebuggee: true,
	}, hostapi.CodeStaleEpoch)
	other, err := f.engine.NewSession(f.ctx, runtime.SessionOptions{Goal: "other debugger owner"})
	if err != nil {
		t.Fatal(err)
	}
	cross := hostapi.DebugDAPInspectRequest{Scope: f.scope, AttachmentID: f.attachment, Target: s.Target, StopEpoch: s.StopEpoch, Kind: "threads"}
	cross.Scope.SessionID = other.ID
	foreign := f.refuse(hostapi.MethodDebugDAPInspect, "", cross, hostapi.CodeNotFound)
	cross.Target.DebugID = "absent"
	absent := f.refuse(hostapi.MethodDebugDAPInspect, "", cross, hostapi.CodeNotFound)
	cross.Scope, cross.Target = f.scope, s.Target
	cross.Target.ServerInstanceID = "other-server"
	wrongServer := f.refuse(hostapi.MethodDebugDAPInspect, "", cross, hostapi.CodeNotFound)
	if !bytes.Equal(p4MustJSON(t, foreign), p4MustJSON(t, absent)) || !bytes.Equal(p4MustJSON(t, wrongServer), p4MustJSON(t, absent)) {
		t.Fatal("cross-owner/server lookup distinguishable from absence")
	}
	var replay hostapi.DebugDAPSessionView
	f.call(hostapi.MethodDebugDAPTakeover, "take", req, &replay)
	if replay.Target != taken.Target || f.state().Sessions[0].Target != taken.Target {
		t.Fatal("stale takeover replay advanced the epoch again")
	}
	req.Target, req.Owner = taken.Target, "human"
	f.call(hostapi.MethodDebugDAPTakeover, "take-back", req, &taken)
	if taken.Target.ControlEpoch != "3" || taken.Owner != "human" {
		t.Fatal("could not take control back from agent")
	}
	stream := f.output(taken, "0")
	f.grant(false, false)
	if data, err := stream.Recv(f.ctx); err == nil || len(data) != 0 {
		t.Fatal("revoked debugger grant allowed stream delivery")
	}
}

func TestP4WP2ProgramDAPHostPathsAndTimeout(t *testing.T) {
	f := newDAPHostFixture(t, dapfake.Config{RunAfterConfigure: true})
	f.grant(true, false)
	outside := filepath.Join(t.TempDir(), "outside.go")
	if err := os.WriteFile(outside, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(f.ws, "alias.go")); err != nil {
		t.Fatal(err)
	}
	paths := []string{outside, "../outside.go", ".GiT/config", "src/.lumencortex/file", "alias.go"}
	for i, path := range paths {
		code := hostapi.CodeInvalidArgument
		if path == "alias.go" {
			code = hostapi.CodeNotFound
		}
		f.refuse(hostapi.MethodDebugDAPStart, "bad-start-"+strconv.Itoa(i), hostapi.DebugDAPStartRequest{
			Scope: f.scope, AttachmentID: f.attachment, AdapterID: "fake", Program: path,
		}, code)
	}
	if len(f.state().Sessions) != 0 {
		t.Fatal("invalid path started a target")
	}
	s := f.start()
	before := f.commands()
	for i, path := range paths {
		code := hostapi.CodeInvalidArgument
		if path == "alias.go" {
			code = hostapi.CodeNotFound
		}
		f.refuse(hostapi.MethodDebugDAPSetBreakpoints, "bad-bp-"+strconv.Itoa(i), hostapi.DebugDAPSetBreakpointsRequest{
			Scope: f.scope, AttachmentID: f.attachment, Target: s.Target, Path: path, Breakpoints: []hostapi.DebugDAPBreakpointSpec{},
		}, code)
	}
	if !slices.Equal(before, f.commands()) {
		t.Fatal("invalid breakpoint path reached adapter")
	}
	var timeout hostapi.DebugDAPControlWaitResult
	f.call(hostapi.MethodDebugDAPControlAndWait, "config-timeout", hostapi.DebugDAPControlAndWaitRequest{
		Scope: f.scope, AttachmentID: f.attachment, Target: s.Target, Action: "configure", TimeoutMS: 1,
	}, &timeout)
	if !timeout.Accepted || timeout.WaitOutcome != "timeout" || timeout.Session.State != "running" || slices.Contains(f.commands(), "continue") {
		t.Fatalf("configuration ack confused with timeout: %+v", timeout)
	}
	paused := f.control(timeout.Session, "pause")
	if paused.StopReason != "pause" {
		t.Fatal("timed-out wait ended the session")
	}
	terminate := false
	var stopped hostapi.DebugDAPControlWaitResult
	f.call(hostapi.MethodDebugDAPControlAndWait, "stop-via-control", hostapi.DebugDAPControlAndWaitRequest{
		Scope: f.scope, AttachmentID: f.attachment, Target: s.Target, Action: "stop", TerminateDebuggee: &terminate,
	}, &stopped)
	if !stopped.Accepted || stopped.TerminateDebuggee == nil || *stopped.TerminateDebuggee || stopped.Session.State != "closed" ||
		!slices.Contains(f.commands(), "disconnect:false") {
		t.Fatalf("stop via control: %+v", stopped)
	}
}

func TestP4WP2R2LiveDAPAdmission(t *testing.T) {
	live := newDAPHostFixture(t, dapfake.Config{StopBeforeConfigureReply: true})
	live.grant(true, true)
	target := live.start().Target
	checkP4WP2R2Static(t, live.p4Fixture, live.scope, target, "main.go")
}
