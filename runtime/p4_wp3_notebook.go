package runtime

import (
	"cmp"
	"context"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/internal/ipynb"
)

// HostNotebookCellOutcome describes this invocation, not the last result stored on the cell.
type HostNotebookCellOutcome struct {
	CellID, Language, RuntimeID, KernelID, RequestID, Status string
	Generation                                               uint64
	PartialEffects                                           bool
}

type HostNotebookRunResult struct {
	Notebook ExecutionNotebook
	Cells    []HostNotebookCellOutcome
	Partial  bool
}

// The observer belongs to one short-lived host, never to an Engine or a stored notebook.
type notebookRunObserver struct {
	before     func(context.Context) error
	cells      []HostNotebookCellOutcome
	controlled bool
}

func (o *notebookRunObserver) check(ctx context.Context) error {
	if o == nil {
		return nil
	}
	if o.before != nil {
		if err := o.before(ctx); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (o *notebookRunObserver) failed(index int, language string) {
	if o != nil {
		o.cells[index] = HostNotebookCellOutcome{CellID: o.cells[index].CellID, Language: language, Status: ipynb.StatusError}
	}
}

func (o *notebookRunObserver) executed(index int, kernel evalapi.Session, req evalapi.Request, result evalapi.Result, status string) {
	if o == nil {
		return
	}
	o.cells[index] = HostNotebookCellOutcome{
		CellID: req.CellID, Language: cmp.Or(result.Language, req.Language), Status: status,
		RuntimeID: cmp.Or(result.RuntimeID, kernel.RuntimeID), KernelID: cmp.Or(result.SessionID, kernel.ID),
		RequestID: cmp.Or(result.RequestID, req.ID), Generation: cmp.Or(result.Generation, kernel.Generation),
		PartialEffects: result.PartialEffects,
	}
}

// HostRunExecutionNotebook uses the regular runner. Each authorization check ends before
// the corresponding operation starts; a blocking kernel never holds the caller's grant.
func (e *Engine) HostRunExecutionNotebook(ctx context.Context, sessionID, notebookID, cellID string, replay bool, before func(context.Context) error) (HostNotebookRunResult, error) {
	return e.executionNotebooks().hostRun(ctx, sessionID, notebookID, cellID, replay, before)
}

func (h *executionNotebookHost) hostRun(ctx context.Context, sessionID, notebookID, cellID string, replay bool, before func(context.Context) error) (HostNotebookRunResult, error) {
	h.observer = &notebookRunObserver{before: before}
	if err := h.observer.check(ctx); err != nil {
		return HostNotebookRunResult{Partial: true}, err
	}
	if err := h.engine.HostSessionAccess(ctx, sessionID); err != nil {
		return HostNotebookRunResult{Partial: true}, err
	}
	notebook, err := h.run(ctx, sessionID, notebookID, cellID, replay)
	run := HostNotebookRunResult{Notebook: notebook, Cells: h.observer.cells, Partial: err != nil}
	for _, cell := range run.Cells {
		if cell.Status != ipynb.StatusOK || cell.PartialEffects {
			run.Partial = true
			break
		}
	}
	return run, err
}

// HostInterruptExecutionNotebook reports the actual disposition of the exact execution.
func (e *Engine) HostInterruptExecutionNotebook(ctx context.Context, sessionID, notebookID string, before func(context.Context) error) (evalapi.InterruptOutcome, error) {
	if err := e.HostSessionAccess(ctx, sessionID); err != nil {
		return evalapi.InterruptOutcome{}, err
	}
	h := e.executionNotebooks()
	h.observer = &notebookRunObserver{before: before}
	return h.interruptOutcome(ctx, sessionID, notebookID)
}

// HostControlExecutionKernel reports a no-op separately from an applied action.
func (e *Engine) HostControlExecutionKernel(ctx context.Context, sessionID, language, action string, before func(context.Context) error) (bool, error) {
	if action != "reset" && action != "close" {
		return false, evalapi.ErrInvalid
	}
	if err := e.HostSessionAccess(ctx, sessionID); err != nil {
		return false, err
	}
	h := e.executionNotebooks()
	h.observer = &notebookRunObserver{before: before}
	err := h.controlLanguage(ctx, sessionID, language, action)
	return h.observer.controlled, err
}

// Terminal recording belongs to an already-started execution. It may finish
// after a caller disconnects, but must not start another cell or bypass a fence.
func (h *executionNotebookHost) recordAfterExecution(ctx context.Context, sessionID, notebookID string, apply func(*ipynb.Document) error) (ExecutionNotebook, error) {
	if h.observer != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := h.engine.HostSessionAccess(ctx, sessionID); err != nil {
			return ExecutionNotebook{}, err
		}
	}
	return h.mutate(ctx, sessionID, notebookID, -1, apply)
}

func (h *executionNotebookHost) executionFailure(err error) string {
	if h.observer == nil {
		return err.Error()
	}
	// Interpreter/broker errors may contain private paths. Persist only a
	// generic reason for host operations. A cell's own output stays intact.
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "execution cancelled"
	}
	return "execution failed"
}

func (e *Engine) hostActiveNotebookRuns() int {
	executionRuns.mu.Lock()
	defer executionRuns.mu.Unlock()
	count := 0
	for key := range executionRuns.held {
		if key.engine == e {
			count++
		}
	}
	return count
}
