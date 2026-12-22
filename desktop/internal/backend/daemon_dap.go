package backend

import (
	"context"
	"errors"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// ReadProgramDebugHost reads the daemon's global preference even with no project open, and includes
// the effective workspace configuration when attached.
func (r *Runtime) ReadProgramDebugHost(ctx context.Context) (ProgramDebugHost, error) {
	h, attachment, err := r.dapAttachment()
	if err == nil {
		scope := h.client.Workspace()
		view, err := h.client.DebugDAPHost(ctx, hostapi.DebugDAPHostRequest{Scope: &scope, AttachmentID: attachment})
		return dapHostView(view), err
	}
	if !errors.Is(err, ErrNoWorkspace) {
		return ProgramDebugHost{}, err
	}
	c, _, err := r.daemon.client(ctx)
	if err != nil {
		return ProgramDebugHost{}, err
	}
	view, err := c.DebugDAPHost(ctx, hostapi.DebugDAPHostRequest{})
	return dapHostView(view), err
}

// SetDaemonProgramDebugDiscovery compares against exactly the revision Settings displayed. An
// unsuccessful or uncertain mutation is never resent, and does not fall back to the local setting.
func (r *Runtime) SetDaemonProgramDebugDiscovery(ctx context.Context, on bool, expectedRevision string) (ProgramDebugHost, error) {
	c, _, err := r.daemon.client(ctx)
	if err != nil {
		return ProgramDebugHost{}, err
	}
	_, _, err = c.DebugDAPDiscoverySet(ctx, newCommandMeta(c, "dap-discovery"), hostapi.DebugDAPDiscoverySetRequest{
		Discover: on, ExpectedRevision: expectedRevision,
	})
	if err != nil {
		return ProgramDebugHost{}, err
	}
	return r.ReadProgramDebugHost(ctx)
}

func dapHostView(v hostapi.DebugDAPHostView) ProgramDebugHost {
	var source string
	switch v.EffectiveSource {
	case "environment":
		source = DebugSourceEnvironment
	case "preference":
		source = DebugSourceSetting
	}
	return ProgramDebugHost{
		Environment: v.Environment, Discover: v.DiscoverPreference, Source: source,
		Adapters: dapAdapters(v.Adapters), Revision: &v.Revision, DiscoveryFailed: v.DiscoveryFailed,
	}
}

func dapAdapters(adapters []hostapi.DebugDAPAdapterView) []ProgramDebugAdapter {
	result := make([]ProgramDebugAdapter, len(adapters))
	for i, a := range adapters {
		result[i] = ProgramDebugAdapter(a)
	}
	return result
}

func (r *Runtime) dapAttachment() (*hostAdapter, string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, a, err := r.daemonHostLocked()
	return h, a.AttachmentID, err
}

// dapTarget never recovers a ref from the active attachment or a state read. The Host must decide
// whether the exact ref the user acted on is still valid, including after a change of daemon.
func (c ProgramDebugControl) dapTarget() hostapi.DebugDAPRef {
	if c.Target == nil {
		return hostapi.DebugDAPRef{}
	}
	return hostapi.DebugDAPRef(*c.Target)
}

// dapWorkspaceRelativePath converts a program or source path into the slash-separated
// workspace-relative path Core's debug.dap.* wire format requires: a relative path is cleaned, an
// absolute one must lie inside the attached workspace (compared as given and with symlinks resolved).
func dapWorkspaceRelativePath(h *hostAdapter, p string) (string, error) {
	refused := hostapi.NewError(hostapi.CodeInvalidArgument, "debug path must be inside the workspace")
	if !filepath.IsAbs(p) {
		return path.Clean(filepath.ToSlash(p)), nil
	}
	root := h.client.Handshake().Workspace.Path
	if root == "" {
		return "", refused
	}
	inside := func(root, p string) (string, bool) {
		rel, err := filepath.Rel(root, p)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", false
		}
		return filepath.ToSlash(rel), true
	}
	if rel, ok := inside(root, p); ok {
		return rel, nil
	}
	realRoot, err1 := filepath.EvalSymlinks(root)
	realPath, err2 := filepath.EvalSymlinks(p)
	if err1 == nil && err2 == nil {
		if rel, ok := inside(realRoot, realPath); ok {
			return rel, nil
		}
	}
	return "", refused
}

func dapSession(id string, s hostapi.DebugDAPSessionView) ProgramDebugSnapshot {
	target := ProgramDebugRef(s.Target)
	return ProgramDebugSnapshot{
		DebugSnapshot: lcx.DebugSnapshot{
			ID: s.Target.DebugID, SessionID: id, RunID: s.RunID, AdapterID: s.AdapterID,
			State: s.State, Owner: s.Owner, ThreadID: s.ThreadID, StopReason: s.StopReason, ExceptionFilters: s.ExceptionFilters,
		},
		Target: &target, HostStopEpoch: s.StopEpoch, FirstOffset: s.FirstOffset, NextOffset: s.NextOffset,
	}
}

func (r *Runtime) daemonProgramDebugState(ctx context.Context, id string) (ProgramDebugState, error) {
	h, attachment, err := r.dapAttachment()
	if err != nil {
		return ProgramDebugState{}, err
	}
	v, err := h.client.DebugDAPState(ctx, hostapi.DebugDAPStateRequest{Scope: h.client.Session(id), AttachmentID: attachment})
	if err != nil {
		return ProgramDebugState{}, err
	}
	result := ProgramDebugState{Adapters: dapAdapters(v.Adapters), Grant: lcx.DebugGrant(v.Grant), Sessions: make([]ProgramDebugSnapshot, len(v.Sessions))}
	for i, s := range v.Sessions {
		result.Sessions[i] = dapSession(id, s)
	}
	return result, nil
}

func (r *Runtime) daemonProgramDebugGrant(ctx context.Context, id string, g ProgramDebugGrant) error {
	h, attachment, err := r.dapAttachment()
	if err != nil {
		return err
	}
	_, _, err = h.client.DebugDAPGrantSet(ctx, h.command("dap-grant"), hostapi.DebugDAPGrantSetRequest{
		Scope: h.client.Session(id), AttachmentID: attachment, Enabled: g.Enabled, AllowAttach: g.AllowAttach, AllowEvaluate: g.AllowEvaluate,
	})
	return err
}

func (r *Runtime) daemonProgramDebugStart(ctx context.Context, o ProgramDebugStart) (ProgramDebugSnapshot, error) {
	h, attachment, err := r.dapAttachment()
	if err != nil {
		return ProgramDebugSnapshot{}, err
	}
	program, err := dapWorkspaceRelativePath(h, o.Program)
	if err != nil {
		return ProgramDebugSnapshot{}, err
	}
	v, _, err := h.client.DebugDAPStart(ctx, h.command("dap-start"), hostapi.DebugDAPStartRequest{
		Scope: h.client.Session(o.SessionID), AttachmentID: attachment, RunID: o.RunID,
		AdapterID: o.AdapterID, Program: program, Args: o.Args, PrepareForAttach: o.PrepareForAttach,
	})
	if err != nil {
		return ProgramDebugSnapshot{}, err
	}
	return dapSession(o.SessionID, v), nil
}

func (r *Runtime) daemonProgramDebugControlWait(ctx context.Context, c ProgramDebugControl, w ProgramDebugWait, terminate bool) (ProgramDebugStop, error) {
	h, attachment, err := r.dapAttachment()
	if err != nil {
		return ProgramDebugStop{}, err
	}
	req := hostapi.DebugDAPControlAndWaitRequest{
		Scope: h.client.Session(c.SessionID), AttachmentID: attachment, Target: c.dapTarget(),
		Action: c.Action, ThreadID: c.ThreadID, TimeoutMS: int(w.Timeout.Milliseconds()), Async: w.Async,
	}
	if c.Action == "stop" {
		req.TerminateDebuggee = &terminate
	}
	v, _, err := h.client.DebugDAPControlAndWait(ctx, h.command("dap-control"), req)
	if err != nil {
		return ProgramDebugStop{}, err
	}
	stop := lcx.DebugStopInfo{Reason: v.StopReason, State: v.Session.State, ThreadID: v.Session.ThreadID}
	if v.WaitOutcome != "stopped" || stop.Reason == "" {
		stop.Reason = v.WaitOutcome
	}
	if v.ExceptionID != "" {
		stop.Exception = &lcx.DebugExceptionInfo{ID: v.ExceptionID}
	}
	return ProgramDebugStop{Session: dapSession(c.SessionID, v.Session), Stop: stop, Accepted: &v.Accepted, WaitOutcome: v.WaitOutcome}, nil
}

func (r *Runtime) daemonProgramDebugStop(ctx context.Context, c ProgramDebugControl, terminate bool) (ProgramDebugStopResult, error) {
	h, attachment, err := r.dapAttachment()
	if err != nil {
		return ProgramDebugStopResult{}, err
	}
	v, _, err := h.client.DebugDAPStop(ctx, h.command("dap-stop"), hostapi.DebugDAPStopRequest{
		Scope: h.client.Session(c.SessionID), AttachmentID: attachment, Target: c.dapTarget(), TerminateDebuggee: terminate,
	})
	if err != nil {
		return ProgramDebugStopResult{}, err
	}
	return ProgramDebugStopResult{Session: dapSession(c.SessionID, v.Session), Cleanup: v.Cleanup, TargetOutcome: v.TargetOutcome}, nil
}

func (r *Runtime) daemonProgramDebugTakeover(ctx context.Context, c ProgramDebugControl, owner string) (ProgramDebugSnapshot, error) {
	h, attachment, err := r.dapAttachment()
	if err != nil {
		return ProgramDebugSnapshot{}, err
	}
	v, _, err := h.client.DebugDAPTakeover(ctx, h.command("dap-takeover"), hostapi.DebugDAPTakeoverRequest{
		Scope: h.client.Session(c.SessionID), AttachmentID: attachment, Target: c.dapTarget(), Owner: owner,
	})
	if err != nil {
		return ProgramDebugSnapshot{}, err
	}
	return dapSession(c.SessionID, v), nil
}

func (r *Runtime) daemonProgramDebugBreakpoints(ctx context.Context, c ProgramDebugControl, path string, points []ProgramDebugBreakpoint) (ProgramDebugBreakpointResult, error) {
	h, attachment, err := r.dapAttachment()
	if err != nil {
		return ProgramDebugBreakpointResult{}, err
	}
	specs := make([]hostapi.DebugDAPBreakpointSpec, len(points))
	for i, p := range points {
		specs[i] = hostapi.DebugDAPBreakpointSpec(p)
	}
	rel, err := dapWorkspaceRelativePath(h, path)
	if err != nil {
		return ProgramDebugBreakpointResult{}, err
	}
	v, _, err := h.client.DebugDAPSetBreakpoints(ctx, h.command("dap-breakpoints"), hostapi.DebugDAPSetBreakpointsRequest{
		Scope: h.client.Session(c.SessionID), AttachmentID: attachment, Target: c.dapTarget(), Path: rel, Breakpoints: specs,
	})
	if err != nil {
		return ProgramDebugBreakpointResult{}, err
	}
	result := ProgramDebugBreakpointResult{Path: path, Breakpoints: make([]ProgramDebugBreakpointState, len(v.Breakpoints)), ExceptionFilters: []string{}}
	for i, p := range v.Breakpoints {
		result.Breakpoints[i] = ProgramDebugBreakpointState{Line: p.Line, Verified: p.Verified}
	}
	return result, nil
}

func (r *Runtime) daemonProgramDebugExceptionFilters(ctx context.Context, c ProgramDebugControl, filters []string) (ProgramDebugExceptionResult, error) {
	h, attachment, err := r.dapAttachment()
	if err != nil {
		return ProgramDebugExceptionResult{}, err
	}
	v, _, err := h.client.DebugDAPSetExceptionBreakpoints(ctx, h.command("dap-exceptions"), hostapi.DebugDAPSetExceptionBreakpointsRequest{
		Scope: h.client.Session(c.SessionID), AttachmentID: attachment, Target: c.dapTarget(), Filters: filters,
	})
	if err != nil {
		return ProgramDebugExceptionResult{}, err
	}
	return ProgramDebugExceptionResult{Selected: v.Filters, Supported: []string{}}, nil
}

func (r *Runtime) daemonProgramDebugView(ctx context.Context, c ProgramDebugControl, kind string, reference, start, count int) (ProgramDebugInspection, error) {
	h, attachment, err := r.dapAttachment()
	if err != nil {
		return ProgramDebugInspection{}, err
	}
	v, err := h.client.DebugDAPInspect(ctx, hostapi.DebugDAPInspectRequest{
		Scope: h.client.Session(c.SessionID), AttachmentID: attachment, Target: c.dapTarget(), StopEpoch: c.HostStopEpoch,
		Kind: kind, Reference: reference, Start: start, Count: count,
	})
	if err != nil {
		return ProgramDebugInspection{}, err
	}
	result := ProgramDebugInspection{HostStopEpoch: v.StopEpoch, Truncated: v.Omitted, TotalFrames: v.TotalFrames}
	if len(v.Threads) != 0 {
		result.Threads = make([]lcx.DebugThread, len(v.Threads))
		for i, t := range v.Threads {
			result.Threads[i] = lcx.DebugThread(t)
		}
	}
	if len(v.StackFrames) != 0 {
		result.StackFrames = make([]ProgramDebugFrame, len(v.StackFrames))
		for i, f := range v.StackFrames {
			source := ProgramDebugFrameSource{Path: f.Path, OutsideCheckout: f.Path == ""}
			if f.Path != "" {
				source.Name = path.Base(f.Path)
			}
			result.StackFrames[i] = ProgramDebugFrame{ID: f.ID, Name: f.Name, Line: f.Line, Source: source}
		}
	}
	if len(v.Scopes) != 0 {
		result.Scopes = make([]lcx.DebugScope, len(v.Scopes))
		for i, s := range v.Scopes {
			result.Scopes[i] = lcx.DebugScope(s)
		}
	}
	if len(v.Variables) != 0 {
		result.Variables = make([]lcx.DebugVariable, len(v.Variables))
		for i, item := range v.Variables {
			result.Variables[i] = lcx.DebugVariable(item)
		}
	}
	return result, nil
}

func (r *Runtime) daemonProgramDebugEvaluate(ctx context.Context, c ProgramDebugControl, frame int, expr string, sideEffects bool) (ProgramDebugEvaluation, error) {
	h, attachment, err := r.dapAttachment()
	if err != nil {
		return ProgramDebugEvaluation{}, err
	}
	v, _, err := h.client.DebugDAPEvaluate(ctx, h.command("dap-evaluate"), hostapi.DebugDAPEvaluateRequest{
		Scope: h.client.Session(c.SessionID), AttachmentID: attachment, Target: c.dapTarget(), StopEpoch: c.HostStopEpoch,
		FrameID: frame, Expression: expr, SideEffects: sideEffects,
	})
	if err != nil {
		return ProgramDebugEvaluation{}, err
	}
	return ProgramDebugEvaluation{Expression: expr, Value: v.Result, HostStopEpoch: v.StopEpoch, Omitted: v.Omitted}, nil
}

// ProgramDebugOutputBatch carries Host frames unchanged, including gap and end. An empty batch
// means only that the local read reached the tail; it never implies the debuggee ended.
type ProgramDebugOutputBatch struct {
	Items []hostapi.DebugDAPOutputItem `json:"items"`
}

// ReadProgramDebugOutput consumes the Host stream for one bounded read. Cancelling or closing it
// only closes the stream; this path has no authority to send a control command.
func (r *Runtime) ReadProgramDebugOutput(ctx context.Context, c ProgramDebugControl, offset string) (ProgramDebugOutputBatch, error) {
	h, attachment, err := r.dapAttachment()
	if err != nil {
		return ProgramDebugOutputBatch{}, err
	}
	stream, err := h.client.DebugDAPOutput(ctx, hostapi.DebugDAPOutputRequest{
		Scope: h.client.Session(c.SessionID), AttachmentID: attachment, Target: c.dapTarget(), Offset: offset,
	})
	if err != nil {
		return ProgramDebugOutputBatch{}, err
	}
	defer stream.Close()
	// Eight 32 KiB data frames fit the daemon's 256 KiB output window. Count all frames as well
	// to bound repeated gaps even when the producer outruns the reader throughout this batch.
	const maxFrames = 10
	read, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var batch ProgramDebugOutputBatch
	for dataFrames, n := 0, 0; dataFrames < 8 && n < maxFrames; n++ {
		item, err := stream.Next(read)
		if err != nil {
			if ctx.Err() == nil && read.Err() == context.DeadlineExceeded && hostapi.CodeOf(err) == hostapi.CodeDeadlineExceeded {
				return batch, nil
			}
			return ProgramDebugOutputBatch{}, err
		}
		if item.Kind == "open" {
			continue
		}
		batch.Items = append(batch.Items, item)
		if item.Kind == "end" {
			break
		}
		if item.Kind == "data" {
			dataFrames++
		}
	}
	return batch, nil
}
