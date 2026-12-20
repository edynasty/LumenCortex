package backend

import (
	"context"
	"strconv"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/hostapi"
)

// Eval kernels and the process census in the daemon session (Host API 1.6 eval.*, processes.census).
// The daemon's own opt-in and runtimes answer every question here: the Desktop process environment,
// a local Engine and a host process scan are never consulted. Reads never start a kernel.

// daemonEvalConfig reports the daemon's execution opt-in and the runtimes it resolved. Enabled false is
// "the daemon did not opt in"; Enabled true with no runtimes is "opted in, nothing to run on". The
// executable paths stay the daemon's: only whether each was explicit crosses.
func (r *Runtime) daemonEvalConfig(ctx context.Context) (EvalConfig, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return EvalConfig{}, err
	}
	scope := h.client.Workspace()
	view, err := h.client.EvalConfig(ctx, hostapi.EvalConfigRequest{Scope: &scope, AttachmentID: att.AttachmentID})
	if err != nil {
		return EvalConfig{}, err
	}
	return EvalConfig{
		Enabled: view.Enabled, PythonExplicit: view.PythonExplicit, JavaScriptExplicit: view.JavaScriptExplicit,
		Runtimes: executionRuntimes(view.Runtimes), Daemon: true,
	}, nil
}

func evalEnforcement(e hostapi.EvalEnforcement) evalapi.EnforcementView {
	return evalapi.EnforcementView{
		Memory: e.Memory, CPU: e.CPU, Disk: e.Disk,
		MemoryLimitBytes: e.MemoryLimitBytes, MemoryRuntimeCapBytes: e.MemoryRuntimeCapBytes, MemoryPollMS: e.MemoryPollMS,
	}
}

// daemonEvalKernel is the daemon's kernel view. The daemon reports no budget, label, workspace or
// interrupt capability, so those stay absent instead of zero.
func daemonEvalKernel(k hostapi.EvalKernelView) (EvalKernel, error) {
	gen, err := parseGeneration(k.Generation)
	if err != nil {
		return EvalKernel{}, err
	}
	return EvalKernel{
		ID: k.KernelID, RuntimeID: k.RuntimeID, Language: k.Language, State: k.State, Alive: k.Alive,
		Generation: gen, ActiveRequestID: k.ActiveRequestID, Enforcement: evalEnforcement(k.Enforcement),
		CreatedAt: k.CreatedAt, UpdatedAt: k.UpdatedAt,
	}, nil
}

func (r *Runtime) daemonEvalKernels(ctx context.Context, sessionID string) ([]EvalKernel, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return nil, err
	}
	view, err := h.client.EvalKernelsList(ctx, hostapi.EvalKernelsListRequest{Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID})
	if err != nil {
		return nil, err
	}
	out := make([]EvalKernel, 0, len(view.Kernels))
	for _, k := range view.Kernels {
		kernel, err := daemonEvalKernel(k)
		if err != nil {
			return nil, err
		}
		out = append(out, kernel)
	}
	return out, nil
}

// daemonCreateEvalKernel creates exactly one kernel; the accepted kernel is the command's own answer,
// so no later status read can lose it.
func (r *Runtime) daemonCreateEvalKernel(ctx context.Context, sessionID, runtimeID string) (EvalKernel, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return EvalKernel{}, err
	}
	view, _, err := h.client.EvalKernelCreate(ctx, h.command("eval-create"), hostapi.EvalKernelCreateRequest{
		Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID, RuntimeID: runtimeID,
	})
	if err != nil {
		return EvalKernel{}, err
	}
	return daemonEvalKernel(view)
}

// daemonExecuteEvalKernel runs one cell bound to (session, kernel, inputs, generation): a kernel that
// restarted since the caller read generation refuses the cell. generation 0 binds no generation.
func (r *Runtime) daemonExecuteEvalKernel(ctx context.Context, sessionID, kernelID, code string, inputs []EvalKernelInput, generation uint64) (EvalKernelResult, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return EvalKernelResult{}, err
	}
	req := hostapi.EvalKernelExecuteRequest{
		Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID, KernelID: kernelID, Code: code,
		CellID: evalConsoleCell, Inputs: make([]hostapi.EvalInput, len(inputs)),
	}
	if generation > 0 {
		req.ExpectedGeneration = strconv.FormatUint(generation, 10)
	}
	for i, in := range inputs {
		req.Inputs[i] = hostapi.EvalInput{EvalSessionID: in.SessionID, ArtifactID: in.ArtifactID, Name: in.Name}
	}
	res, _, err := h.client.EvalKernelExecute(ctx, h.command("eval-execute"), req)
	if err != nil {
		return EvalKernelResult{}, err
	}
	gen, err := parseGeneration(res.Generation)
	if err != nil {
		return EvalKernelResult{}, err
	}
	out := EvalKernelResult{
		RequestID: res.RequestID, SessionID: res.KernelID, CellID: res.CellID, RuntimeID: res.RuntimeID, Language: res.Language,
		Status: res.Status, Stdout: res.Stdout, Stderr: res.Stderr, Error: res.Error, Traceback: res.Traceback,
		StateStatus: res.StateStatus, Lost: res.Lost, Generation: gen, ExitCode: res.ExitCode, PartialEffects: res.PartialEffects,
		Usage: evalUsage(res.Usage), Limit: res.Limit, Enforcement: res.Enforcement,
		DurationMS: res.Usage.WallMS, OutputOmitted: res.Omitted,
	}
	out.Usage.OutputTruncated = out.Usage.OutputTruncated || res.OutputTruncated
	for _, d := range res.Displays {
		out.Displays = append(out.Displays, evalapi.Display{MIME: d.MIME, Encoding: d.Encoding, Text: d.Text, ArtifactID: d.ArtifactID, Size: d.Size})
		out.OutputOmitted = out.OutputOmitted || d.Omitted
	}
	for _, a := range res.Artifacts {
		out.Artifacts = append(out.Artifacts, evalapi.Artifact{ID: a.ArtifactID, SessionID: a.EvalSessionID, CellID: a.CellID, RuntimeID: a.RuntimeID, Name: a.Name, MIME: a.MIME, SHA256: a.SHA256, Size: a.Size})
	}
	return out, nil
}

// daemonInspectEvalKernel lists bounded names and types; it evaluates no code.
func (r *Runtime) daemonInspectEvalKernel(ctx context.Context, sessionID, kernelID string, names []string, limit int) (EvalKernelInspection, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return EvalKernelInspection{}, err
	}
	v, err := h.client.EvalKernelInspect(ctx, hostapi.EvalKernelInspectRequest{
		Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID, KernelID: kernelID, Names: names, Limit: limit,
	})
	if err != nil {
		return EvalKernelInspection{}, err
	}
	gen, err := parseGeneration(v.Generation)
	if err != nil {
		return EvalKernelInspection{}, err
	}
	out := EvalKernelInspection{
		SessionID: v.KernelID, RuntimeID: v.RuntimeID, Language: v.Language, Generation: gen, Alive: v.Alive,
		Entries: make([]EvalKernelEntry, len(v.Entries)), Total: v.Total, Truncated: v.Truncated, Enforcement: evalEnforcement(v.Enforcement),
	}
	for i, e := range v.Entries {
		out.Entries[i] = EvalKernelEntry{Name: e.Name, Type: e.Type}
	}
	return out, nil
}

// daemonInterruptEvalKernel interrupts exactly (requestID, generation): a late interrupt never stops
// the cell running now.
func (r *Runtime) daemonInterruptEvalKernel(ctx context.Context, sessionID, kernelID, requestID string, generation uint64) (EvalKernelInterruptOutcome, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return EvalKernelInterruptOutcome{}, err
	}
	v, _, err := h.client.EvalKernelInterrupt(ctx, h.command("eval-interrupt"), hostapi.EvalKernelInterruptRequest{
		Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID, KernelID: kernelID,
		RequestID: requestID, Generation: strconv.FormatUint(generation, 10),
	})
	if err != nil {
		return EvalKernelInterruptOutcome{}, err
	}
	gen, err := parseGeneration(v.Generation)
	if err != nil {
		return EvalKernelInterruptOutcome{}, err
	}
	return EvalKernelInterruptOutcome{Status: v.Status, RequestID: v.RequestID, Generation: gen, ResultStatus: v.ResultStatus, StateStatus: v.StateStatus, ActiveRequestID: v.ActiveRequestID}, nil
}

// daemonRestartEvalKernel replaces the kernel process and keeps its workspace files.
func (r *Runtime) daemonRestartEvalKernel(ctx context.Context, sessionID, kernelID string) (EvalKernel, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return EvalKernel{}, err
	}
	v, _, err := h.client.EvalKernelRestart(ctx, h.command("eval-restart"), hostapi.EvalKernelRestartRequest{
		Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID, KernelID: kernelID,
	})
	if err != nil {
		return EvalKernel{}, err
	}
	return daemonEvalKernel(v.Kernel)
}

// daemonEvalKernelLifecycle resets (clears live state and the workspace) or closes one kernel.
func (r *Runtime) daemonEvalKernelLifecycle(ctx context.Context, sessionID, kernelID string, action hostapi.KernelAction) (hostapi.EvalKernelLifecycleResult, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return hostapi.EvalKernelLifecycleResult{}, err
	}
	v, _, err := h.client.EvalKernelLifecycle(ctx, h.command("eval-"+string(action)), hostapi.EvalKernelLifecycleRequest{
		Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID, KernelID: kernelID, Action: action,
	})
	return v, err
}

func (r *Runtime) daemonResetEvalKernel(ctx context.Context, sessionID, kernelID string) (EvalKernel, error) {
	v, err := r.daemonEvalKernelLifecycle(ctx, sessionID, kernelID, hostapi.KernelActionReset)
	if err != nil {
		return EvalKernel{}, err
	}
	if v.Kernel == nil {
		return EvalKernel{}, ErrEvalKernelNotFound
	}
	return daemonEvalKernel(*v.Kernel)
}

// daemonProcessCensus is the daemon's registry of the session's supervised processes: never a host
// scan, and never proof that the daemon drained.
func (r *Runtime) daemonProcessCensus(ctx context.Context, sessionID string) ([]ProcessInfo, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return nil, err
	}
	view, err := h.client.ProcessesCensus(ctx, hostapi.ProcessesCensusRequest{Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID})
	if err != nil {
		return nil, err
	}
	out := make([]ProcessInfo, len(view.Processes))
	for i, p := range view.Processes {
		info := ProcessInfo{
			PID: p.PID, TreePIDs: p.TreePIDs, State: p.State, StartedAt: p.StartedAt,
			CPUMS: p.CPUMS, RSSBytes: p.RSSBytes, MemoryPeakBytes: p.MemoryPeakBytes,
			MemoryEnforcement: p.MemoryEnforcement, CPUEnforcement: p.CPUEnforcement, DiskEnforcement: p.DiskEnforcement,
			MemoryLimitBytes: p.MemoryLimitBytes, MemoryRuntimeCapBytes: p.MemoryRuntimeCapBytes, MemoryPollMS: p.MemoryPollMS,
		}
		info.Owner.SessionID, info.Owner.RunID, info.Owner.Component, info.Owner.ObjectID = p.Owner.SessionID, p.Owner.RunID, p.Owner.Component, p.Owner.ObjectID
		out[i] = info
	}
	return out, nil
}
