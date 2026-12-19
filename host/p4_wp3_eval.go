package host

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/evalruntime"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/ipynb"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// Scope, required fields, attachment and explicitly empty optional IDs are
// checked centrally. No lookup (including executable discovery) belongs here.
func validP4EvalRequest(v any) bool {
	id := func(s string) bool { return s != "." && s != ".." && p3ID.MatchString(s) }
	switch r := v.(type) {
	case *hostapi.EvalConfigRequest:
		return r != nil
	case *hostapi.EvalKernelsListRequest:
		return r != nil
	case *hostapi.EvalKernelCreateRequest:
		return r != nil && id(r.RuntimeID)
	case *hostapi.EvalKernelExecuteRequest:
		if r == nil || !id(r.KernelID) || r.CellID != "" && !id(r.CellID) || r.ExpectedGeneration != "" && !hostapi.ValidP4Pos(r.ExpectedGeneration) || len(r.Inputs) > 64 {
			return false
		}
		// One explicitly executed cell has the same source budget as a notebook cell.
		if len(r.Code) > ipynb.MaxCellSourceBytes || !utf8.ValidString(r.Code) || strings.TrimSpace(r.Code) == "" || strings.ContainsRune(r.Code, 0) {
			return false
		}
		for _, in := range r.Inputs {
			// A single portable file name, never a path or a drive-qualified name.
			if !id(in.EvalSessionID) || !id(in.ArtifactID) || len(in.Name) > 120 || !utf8.ValidString(in.Name) || strings.TrimSpace(in.Name) == "" || in.Name == "." || in.Name == ".." || strings.ContainsAny(in.Name, "/\\:") || strings.IndexFunc(in.Name, unicode.IsControl) >= 0 {
				return false
			}
		}
		return true
	case *hostapi.EvalKernelInspectRequest:
		if r == nil || !id(r.KernelID) || r.Limit < 0 || r.Limit > 1000 || len(r.Names) > 1000 {
			return false
		}
		for _, name := range r.Names {
			if len(name) > 128 || !utf8.ValidString(name) || strings.TrimSpace(name) == "" || strings.IndexFunc(name, unicode.IsControl) >= 0 {
				return false
			}
		}
		return true
	case *hostapi.EvalKernelInterruptRequest:
		return r != nil && id(r.KernelID) && id(r.RequestID) && hostapi.ValidP4Pos(r.Generation)
	case *hostapi.EvalKernelRestartRequest:
		return r != nil && id(r.KernelID)
	case *hostapi.EvalKernelLifecycleRequest:
		return r != nil && id(r.KernelID) && (r.Action == hostapi.KernelActionReset || r.Action == hostapi.KernelActionClose)
	}
	return false
}

// P4EvalConfig projects only opt-in, explicit language selections and built-in
// summaries. A broker owns its own registry: never dial it or substitute local
// interpreters for an administrator's configuration.
func P4EvalConfig(opts *runtime.EvalOptions) hostapi.EvalConfigView {
	out := hostapi.EvalConfigView{Enabled: opts != nil, Runtimes: []hostapi.ExecutionRuntimeView{}}
	if opts == nil {
		return out
	}
	out.PythonExplicit = strings.TrimSpace(opts.Python) != ""
	out.JavaScriptExplicit = strings.TrimSpace(opts.JavaScript) != ""
	if opts.Broker == nil {
		for _, m := range evalruntime.ConfiguredRuntimes(opts.Python, opts.JavaScript) {
			out.Runtimes = append(out.Runtimes, hostapi.ExecutionRuntimeView{RuntimeID: m.ID, Language: m.Language, Version: m.Version, RuntimeVersion: m.RuntimeVersion})
		}
	}
	return out
}

func p4EvalError(err error) error {
	var api *hostapi.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &api):
		return hostapi.NewError(api.Code, "")
	case errors.Is(err, evalapi.ErrNotFound), errors.Is(err, evalapi.ErrDenied), errors.Is(err, session.ErrFenced), errors.Is(err, session.ErrNotFound), errors.Is(err, runtime.ErrNotebookWithdrawn):
		return hostapi.NewError(hostapi.CodeNotFound, "")
	case errors.Is(err, runtime.ErrEvalDisabled), errors.Is(err, evalapi.ErrUnsupportedCapability), errors.Is(err, evalapi.ErrSandboxUnsupported):
		return hostapi.NewError(hostapi.CodeNotSupported, "")
	case errors.Is(err, evalruntime.ErrEvalStaleGeneration):
		return hostapi.NewError(hostapi.CodeStaleEpoch, "")
	case errors.Is(err, evalapi.ErrLimit):
		return hostapi.NewError(hostapi.CodeCapacityExceeded, "")
	case errors.Is(err, context.Canceled):
		return hostapi.NewError(hostapi.CodeCancelled, "")
	case errors.Is(err, context.DeadlineExceeded):
		return hostapi.NewError(hostapi.CodeDeadlineExceeded, "")
	default:
		return hostapi.NewError(hostapi.CodePreconditionFailed, "")
	}
}

// Do not pin a grant across an unbounded cell. Reacquire it at the point of
// admission, including after a queued execution obtains its kernel slot.
func p4EvalBefore(ctx context.Context, h *callEnv) error {
	release, err := h.p4EffectBarrier(ctx)
	if err != nil {
		return err
	}
	release()
	return nil
}

func handleP4EvalConfig(_ context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	return P4EvalConfig(h.engine.EvalConfiguration()), nil
}

func handleP4EvalKernelsList(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	kernels, err := h.engine.EvalSessions(ctx, h.p4.sessionID)
	if err != nil {
		return nil, p4EvalError(err)
	}
	out := hostapi.EvalKernelsListView{Kernels: make([]hostapi.EvalKernelView, len(kernels))}
	for i, k := range kernels {
		out.Kernels[i] = p4EvalKernel(k)
	}
	return out, nil
}

func handleP4EvalKernelCreate(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var r hostapi.EvalKernelCreateRequest
	if err := decode(raw, &r); err != nil {
		return nil, err
	}
	k, err := h.engine.HostCreateEvalSession(ctx, h.p4.sessionID, r.RuntimeID, func(ctx context.Context) error { return p4EvalBefore(ctx, h) })
	if err != nil {
		return nil, p4EvalError(err)
	}
	return p4EvalKernel(k), nil
}

func handleP4EvalKernelExecute(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var r hostapi.EvalKernelExecuteRequest
	if err := decode(raw, &r); err != nil {
		return nil, err
	}
	req := evalapi.Request{SessionID: r.KernelID, CellID: r.CellID, Code: r.Code, Inputs: make([]evalapi.Input, len(r.Inputs))}
	for i, in := range r.Inputs {
		req.Inputs[i] = evalapi.Input{SessionID: in.EvalSessionID, ArtifactID: in.ArtifactID, Name: in.Name}
	}
	result, err := h.engine.HostExecuteEval(ctx, h.p4.sessionID, req, parseP4Pos(r.ExpectedGeneration), func(ctx context.Context) error { return p4EvalBefore(ctx, h) })
	if err != nil {
		return nil, p4EvalError(err)
	}
	return p4EvalResult(result), nil
}

func handleP4EvalKernelInspect(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var r hostapi.EvalKernelInspectRequest
	if err := decode(raw, &r); err != nil {
		return nil, err
	}
	if _, err := h.engine.HostEvalSession(ctx, h.p4.sessionID, r.KernelID); err != nil {
		return nil, p4EvalError(err)
	}
	v, err := h.engine.EvalInspect(ctx, h.p4.sessionID, r.KernelID, evalapi.InspectOptions{Names: r.Names, Limit: r.Limit})
	if err != nil {
		return nil, p4EvalError(err)
	}
	out := hostapi.EvalKernelInspectView{KernelID: v.SessionID, RuntimeID: v.RuntimeID, Language: v.Language, Alive: v.Alive, Generation: p4EvalGeneration(v.Generation), Enforcement: p4EvalEnforcement(v.Enforcement), Total: v.Total, Truncated: v.Truncated, Entries: make([]hostapi.EvalInspectEntry, len(v.Entries))}
	for i, e := range v.Entries {
		out.Entries[i] = hostapi.EvalInspectEntry{Name: e.Name, Type: e.Type}
	}
	return out, nil
}

func p4EvalControlTarget(ctx context.Context, h *callEnv, id string) error {
	if _, err := h.engine.HostEvalSession(ctx, h.p4.sessionID, id); err != nil {
		return p4EvalError(err)
	}
	return p4EvalBefore(ctx, h)
}

func handleP4EvalKernelInterrupt(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var r hostapi.EvalKernelInterruptRequest
	if err := decode(raw, &r); err != nil {
		return nil, err
	}
	if err := p4EvalControlTarget(ctx, h, r.KernelID); err != nil {
		return nil, err
	}
	v, err := h.engine.EvalInterrupt(ctx, h.p4.sessionID, r.KernelID, evalapi.InterruptTarget{RequestID: r.RequestID, Generation: parseP4Pos(r.Generation)})
	if err != nil {
		return nil, p4EvalError(err)
	}
	out := hostapi.EvalKernelInterruptOutcome{Status: v.Status, RequestID: v.RequestID, ResultStatus: v.ResultStatus, StateStatus: v.StateStatus, ActiveRequestID: v.ActiveRequestID}
	if v.Generation != 0 {
		out.Generation = p4EvalGeneration(v.Generation)
	}
	return out, nil
}

func handleP4EvalKernelRestart(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var r hostapi.EvalKernelRestartRequest
	if err := decode(raw, &r); err != nil {
		return nil, err
	}
	if err := p4EvalControlTarget(ctx, h, r.KernelID); err != nil {
		return nil, err
	}
	if err := h.engine.EvalRestart(ctx, h.p4.sessionID, r.KernelID); err != nil {
		return nil, p4EvalError(err)
	}
	next, err := h.engine.HostEvalSession(ctx, h.p4.sessionID, r.KernelID)
	if err != nil {
		return nil, p4EvalError(err)
	}
	return hostapi.EvalKernelRestartResult{Kernel: p4EvalKernel(next), WorkspacePreserved: true}, nil
}

func handleP4EvalKernelLifecycle(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var r hostapi.EvalKernelLifecycleRequest
	if err := decode(raw, &r); err != nil {
		return nil, err
	}
	if err := p4EvalControlTarget(ctx, h, r.KernelID); err != nil {
		return nil, err
	}
	out := hostapi.EvalKernelLifecycleResult{KernelID: r.KernelID, Action: r.Action}
	switch r.Action {
	case hostapi.KernelActionClose:
		if err := h.engine.EvalClose(ctx, h.p4.sessionID, r.KernelID); err != nil {
			return nil, p4EvalError(err)
		}
		out.Closed = true
	case hostapi.KernelActionReset:
		if err := h.engine.EvalReset(ctx, h.p4.sessionID, r.KernelID); err != nil {
			return nil, p4EvalError(err)
		}
		next, err := h.engine.HostEvalSession(ctx, h.p4.sessionID, r.KernelID)
		if err != nil {
			return nil, p4EvalError(err)
		}
		kernel := p4EvalKernel(next)
		out.Kernel = &kernel
		out.WorkspaceCleared = true
	default:
		return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "")
	}
	return out, nil
}
