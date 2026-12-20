package backend

import (
	"context"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Eval kernels are Core's persistent Python and JavaScript workers. This adapter adds the host view
// the Desktop inspector needs: one row per kernel with its live state and the enforcement actually
// applied to each bound, an execute call that carries the result's limit/enforcement, and the
// process census of the session.

type EvalKernelBudget = evalapi.Budget
type EvalKernelEnforcement = evalapi.EnforcementView
type EvalKernelInput = evalapi.Input
type EvalKernelInterruptTarget = evalapi.InterruptTarget
type EvalKernelInterruptOutcome = evalapi.InterruptOutcome
type EvalKernelUsage = evalapi.Usage
type EvalKernelDisplay = evalapi.Display
type EvalKernelArtifact = evalapi.Artifact
type EvalKernelEntry = evalapi.InspectEntry
type ProcessInfo = lcx.ProcessInfo

// EvalKernel is one persistent kernel. Enforcement is Core's measured report of how each bound is
// applied (hard, runtime, supervised, none), including the supervised poll interval and the memory
// bound in force, so a supervised kill is never displayed as a kernel guarantee. Interrupt is the
// runtime's declared interrupt capability: Supported false means an interrupt cannot stop the cell
// inside the kernel, so the host terminates the worker and the kernel state is lost (L4); Notes is
// Core's account of how an interrupt stops a cell.
type EvalKernel struct {
	ID              string                  `json:"id"`
	RuntimeID       string                  `json:"runtimeId"`
	Language        string                  `json:"language"`
	State           string                  `json:"state"`
	Alive           bool                    `json:"alive"`
	Generation      uint64                  `json:"generation"`
	ActiveRequestID string                  `json:"activeRequestId,omitempty"`
	LastError       string                  `json:"lastError,omitempty"`
	Label           string                  `json:"label,omitempty"`
	Workspace       string                  `json:"workspace,omitempty"`
	Budget          *evalapi.Budget         `json:"budget,omitempty"`
	Enforcement     evalapi.EnforcementView `json:"enforcement"`
	Interrupt       *evalapi.Capability     `json:"interrupt,omitempty"`
	LeaseUntil      string                  `json:"leaseUntil,omitempty"`
	CreatedAt       string                  `json:"createdAt"`
	UpdatedAt       string                  `json:"updatedAt"`
}

// EvalKernelInspection is the bounded, code-free view of a kernel's live names. Entries carry names
// and types only; a kernel without a live worker reports Alive false and no entries.
type EvalKernelInspection struct {
	SessionID   string                  `json:"sessionId"`
	RuntimeID   string                  `json:"runtimeId"`
	Language    string                  `json:"language"`
	Generation  uint64                  `json:"generation"`
	PID         int                     `json:"pid,omitempty"`
	Alive       bool                    `json:"alive"`
	Entries     []evalapi.InspectEntry  `json:"entries"`
	Total       int                     `json:"total"`
	Truncated   bool                    `json:"truncated,omitempty"`
	Enforcement evalapi.EnforcementView `json:"enforcement"`
}

// EvalKernelResult is one execution's outcome. Lost reports that the kernel died under the cell;
// Limit and Enforcement name the bound that stopped it and how that bound was applied.
type EvalKernelResult struct {
	RequestID      string             `json:"requestId"`
	SessionID      string             `json:"sessionId"`
	CellID         string             `json:"cellId,omitempty"`
	RuntimeID      string             `json:"runtimeId,omitempty"`
	Language       string             `json:"language,omitempty"`
	Status         string             `json:"status"`
	Stdout         string             `json:"stdout,omitempty"`
	Stderr         string             `json:"stderr,omitempty"`
	Error          string             `json:"error,omitempty"`
	Traceback      string             `json:"traceback,omitempty"`
	StateStatus    string             `json:"stateStatus"`
	Lost           bool               `json:"lost,omitempty"`
	Generation     uint64             `json:"generation"`
	ExitCode       int                `json:"exitCode"`
	PartialEffects bool               `json:"partialEffects"`
	Displays       []evalapi.Display  `json:"displays,omitempty"`
	Artifacts      []evalapi.Artifact `json:"artifacts,omitempty"`
	DurationMS     int64              `json:"durationMs"`
	Usage          evalapi.Usage      `json:"usage"`
	Limit          string             `json:"limit,omitempty"`
	Enforcement    string             `json:"enforcement,omitempty"`
	StartedAt      string             `json:"startedAt,omitempty"`
	CompletedAt    string             `json:"completedAt,omitempty"`
	// OutputOmitted reports that the daemon left output out of its answer for size.
	OutputOmitted bool `json:"outputOmitted,omitempty"`
}

// evalConsoleCell is the cell id of a kernel-panel execution: it is not a notebook cell.
const evalConsoleCell = "kernel-console"

var (
	// ErrUnknownEvalControl is a control action this adapter does not forward.
	ErrUnknownEvalControl = errors.New("unknown eval kernel control action")
	// ErrEvalKernelNotFound means the kernel closed between the control call and the re-read.
	ErrEvalKernelNotFound = errors.New("eval kernel is no longer listed for this session")
)

// evalKernel projects Core's session into the host view; interrupts holds each runtime's declared
// interrupt capability (evalInterrupts).
func evalKernel(session evalapi.Session, interrupts map[string]*evalapi.Capability) EvalKernel {
	return EvalKernel{
		ID: session.ID, RuntimeID: session.RuntimeID, Language: session.Language,
		State: session.State, Alive: session.Alive(), Generation: session.Generation,
		ActiveRequestID: session.ActiveRequestID, LastError: session.LastError, Label: session.Label,
		Workspace: session.Workspace, Budget: &session.Budget, Enforcement: session.Enforcement,
		Interrupt:  interrupts[session.RuntimeID],
		LeaseUntil: rfc3339(session.LeaseUntil), CreatedAt: rfc3339(session.CreatedAt), UpdatedAt: rfc3339(session.UpdatedAt),
	}
}

// evalInterrupts reads the interrupt capability each registered runtime declares in its manifest.
func evalInterrupts(ctx context.Context, e *lcx.Engine) (map[string]*evalapi.Capability, error) {
	manifests, err := e.EvalRuntimes(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*evalapi.Capability, len(manifests))
	for _, manifest := range manifests {
		for _, capability := range manifest.Capabilities {
			if capability.Name == evalapi.CapInterrupt {
				out[manifest.ID] = &capability
			}
		}
	}
	return out, nil
}

func rfc3339(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(time.RFC3339)
}

// EvalKernels lists the session's kernels with their live state and enforcement.
func (r *Runtime) EvalKernels(ctx context.Context, sessionID string) ([]EvalKernel, error) {
	if r.daemonRequested {
		return r.daemonEvalKernels(ctx, sessionID)
	}
	e, err := r.currentEngine()
	if err != nil {
		return nil, err
	}
	sessions, err := e.EvalSessions(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	interrupts, err := evalInterrupts(ctx, e)
	if err != nil {
		return nil, err
	}
	out := make([]EvalKernel, 0, len(sessions))
	for _, session := range sessions {
		out = append(out, evalKernel(session, interrupts))
	}
	return out, nil
}

// CreateEvalKernel creates a persistent Python ("python") or JavaScript ("javascript") kernel for
// the session.
func (r *Runtime) CreateEvalKernel(ctx context.Context, sessionID, runtimeID string) (EvalKernel, error) {
	if r.daemonRequested {
		return r.daemonCreateEvalKernel(ctx, sessionID, runtimeID)
	}
	e, err := r.currentEngine()
	if err != nil {
		return EvalKernel{}, err
	}
	session, err := e.CreateEvalSession(ctx, sessionID, runtimeID)
	if err != nil {
		return EvalKernel{}, err
	}
	interrupts, err := evalInterrupts(ctx, e)
	if err != nil {
		return EvalKernel{}, err
	}
	return evalKernel(session, interrupts), nil
}

// ExecuteEvalKernel runs one cell on the kernel and returns its output, status, usage and — when a
// bound stopped it — the limit and how that limit was enforced. Inputs are session artifacts Core
// materializes into the kernel workspace.
// generation, when not 0, is the kernel generation the caller read: the daemon session refuses the
// cell on a kernel that restarted since. The Embedded session does not bind it.
func (r *Runtime) ExecuteEvalKernel(ctx context.Context, sessionID, kernelID string, code string, inputs []EvalKernelInput, generation uint64) (EvalKernelResult, error) {
	if r.daemonRequested {
		return r.daemonExecuteEvalKernel(ctx, sessionID, kernelID, code, inputs, generation)
	}
	e, err := r.currentEngine()
	if err != nil {
		return EvalKernelResult{}, err
	}
	result, err := e.ExecuteEval(ctx, sessionID, evalapi.Request{
		SessionID: kernelID, CellID: evalConsoleCell, Code: code, Inputs: inputs,
	})
	if err != nil {
		return EvalKernelResult{}, err
	}
	return evalKernelResult(result), nil
}

func evalKernelResult(result evalapi.Result) EvalKernelResult {
	return EvalKernelResult{
		RequestID: result.RequestID, SessionID: result.SessionID, CellID: result.CellID,
		RuntimeID: result.RuntimeID, Language: result.Language, Status: result.Status,
		Stdout: result.Stdout, Stderr: result.Stderr, Error: result.Error, Traceback: result.Traceback,
		StateStatus: result.StateStatus, Lost: result.StateStatus == evalapi.StateStatusLost,
		Generation: result.Generation, ExitCode: result.ExitCode, PartialEffects: result.PartialEffects,
		Displays: result.Displays, Artifacts: result.Artifacts, DurationMS: result.DurationMS,
		Usage: result.Usage, Limit: result.Limit, Enforcement: result.Enforcement,
		StartedAt: rfc3339(result.StartedAt), CompletedAt: rfc3339(result.CompletedAt),
	}
}

// InspectEvalKernel lists the names and types the kernel holds without evaluating code. Names limits
// the result to those names; limit bounds the entries (Core defaults to 100, caps at 1000).
func (r *Runtime) InspectEvalKernel(ctx context.Context, sessionID, kernelID string, names []string, limit int) (EvalKernelInspection, error) {
	if r.daemonRequested {
		return r.daemonInspectEvalKernel(ctx, sessionID, kernelID, names, limit)
	}
	e, err := r.currentEngine()
	if err != nil {
		return EvalKernelInspection{}, err
	}
	inspection, err := e.EvalInspect(ctx, sessionID, kernelID, evalapi.InspectOptions{Names: names, Limit: limit})
	if err != nil {
		return EvalKernelInspection{}, err
	}
	entries := inspection.Entries
	if entries == nil {
		entries = []evalapi.InspectEntry{}
	}
	return EvalKernelInspection{
		SessionID: inspection.SessionID, RuntimeID: inspection.RuntimeID, Language: inspection.Language,
		Generation: inspection.Generation, PID: inspection.PID, Alive: inspection.Alive,
		Entries: entries, Total: inspection.Total, Truncated: inspection.Truncated, Enforcement: inspection.Enforcement,
	}, nil
}

// RestartEvalKernel replaces the kernel process: live state is discarded, the kernel's workspace
// files are kept, and the generation advances. This adapter reports the kernel that remains.
func (r *Runtime) RestartEvalKernel(ctx context.Context, sessionID, kernelID string) (EvalKernel, error) {
	if r.daemonRequested {
		return r.daemonRestartEvalKernel(ctx, sessionID, kernelID)
	}
	if err := r.EvalKernelControl(ctx, sessionID, kernelID, "restart"); err != nil {
		return EvalKernel{}, err
	}
	return r.evalKernelByID(ctx, sessionID, kernelID)
}

// ResetEvalKernel is a restart plus a workspace wipe: live state is discarded, the files in the kernel's
// workspace - those a cell wrote and the inputs Core materialized - are removed, and the generation
// advances.
func (r *Runtime) ResetEvalKernel(ctx context.Context, sessionID, kernelID string) (EvalKernel, error) {
	if r.daemonRequested {
		return r.daemonResetEvalKernel(ctx, sessionID, kernelID)
	}
	if err := r.EvalKernelControl(ctx, sessionID, kernelID, "reset"); err != nil {
		return EvalKernel{}, err
	}
	return r.evalKernelByID(ctx, sessionID, kernelID)
}

// EvalKernelControl runs one of Core's kernel control actions ("reset", "restart", "close").
func (r *Runtime) EvalKernelControl(ctx context.Context, sessionID, kernelID, action string) error {
	e, err := r.currentEngine()
	if err != nil {
		return err
	}
	switch action {
	case "reset":
		return e.EvalReset(ctx, sessionID, kernelID)
	case "restart":
		return e.EvalRestart(ctx, sessionID, kernelID)
	case "close":
		return e.EvalClose(ctx, sessionID, kernelID)
	}
	return ErrUnknownEvalControl
}

// InterruptEvalKernel interrupts exactly the target request the caller names; a late interrupt whose
// target already finished reports that and never stops the cell running now.
func (r *Runtime) InterruptEvalKernel(ctx context.Context, sessionID, kernelID, requestID string, generation uint64) (EvalKernelInterruptOutcome, error) {
	if r.daemonRequested {
		return r.daemonInterruptEvalKernel(ctx, sessionID, kernelID, requestID, generation)
	}
	e, err := r.currentEngine()
	if err != nil {
		return EvalKernelInterruptOutcome{}, err
	}
	return e.EvalInterrupt(ctx, sessionID, kernelID, evalapi.InterruptTarget{RequestID: requestID, Generation: generation})
}

// CloseEvalKernel closes one kernel; the next execution creates a new one.
func (r *Runtime) CloseEvalKernel(ctx context.Context, sessionID, kernelID string) error {
	if r.daemonRequested {
		_, err := r.daemonEvalKernelLifecycle(ctx, sessionID, kernelID, hostapi.KernelActionClose)
		return err
	}
	e, err := r.currentEngine()
	if err != nil {
		return err
	}
	return e.EvalClose(ctx, sessionID, kernelID)
}

// ProcessCensus lists the supervised child processes of the session (kernels, adapters, jobs,
// hooks), with the enforcement actually applied. It is Core's own registry, not a scan of the host.
func (r *Runtime) ProcessCensus(ctx context.Context, sessionID string) ([]ProcessInfo, error) {
	if r.daemonRequested {
		return r.daemonProcessCensus(ctx, sessionID)
	}
	e, err := r.currentEngine()
	if err != nil {
		return nil, err
	}
	return e.Processes(ctx, sessionID)
}

func (r *Runtime) evalKernelByID(ctx context.Context, sessionID, kernelID string) (EvalKernel, error) {
	kernels, err := r.EvalKernels(ctx, sessionID)
	if err != nil {
		return EvalKernel{}, err
	}
	for _, kernel := range kernels {
		if kernel.ID == kernelID {
			return kernel, nil
		}
	}
	return EvalKernel{}, ErrEvalKernelNotFound
}
