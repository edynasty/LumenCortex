package runtime

import (
	"context"
	"errors"
	"slices"
	"sort"
	"time"

	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/jobs"
	"github.com/edynasty/LumenCortex/internal/session"
)

// Shutdown states. confirmation_required changes nothing; draining means the teardown started and has not finished
// within the caller's bound; closed means it finished with no error; unconfirmed means it finished with a cleanup
// error that the caller must not read as a clean shutdown.
const (
	ShutdownConfirmationRequired = "confirmation_required"
	ShutdownDraining             = "draining"
	ShutdownClosed               = "closed"
	ShutdownUnconfirmed          = "unconfirmed"
)

// shutdownBound bounds one Shutdown call. The teardown itself continues past it.
const shutdownBound = 15 * time.Second

// ShutdownOptions asks for a normal shutdown. Confirm acknowledges the inventory of work this Engine owns; without
// it an Engine with active work changes nothing and reports that work.
type ShutdownOptions struct {
	Confirm bool `json:"confirm,omitempty"`
}

// ShutdownJob is one job this Engine's manager owns that is queued or running. It carries no command, output or pid.
type ShutdownJob struct {
	ID        string `json:"jobId"`
	SessionID string `json:"sessionId,omitempty"`
	RunID     string `json:"runId,omitempty"`
	State     string `json:"state"`
}

// ShutdownInventory is the owned work a shutdown would end: sessions with a tracked run, jobs of this Engine's
// manager that are queued or running, and job submissions this Engine is admitting now. It never covers another
// Engine's work.
type ShutdownInventory struct {
	SessionIDs    []string      `json:"sessionIds,omitempty"`
	Jobs          []ShutdownJob `json:"jobs,omitempty"`
	AdmittingJobs int           `json:"admittingJobs,omitempty"`
}

func (inv ShutdownInventory) empty() bool {
	return len(inv.SessionIDs) == 0 && len(inv.Jobs) == 0 && inv.AdmittingJobs == 0
}

// ShutdownResult is the outcome of a Shutdown call and the inventory it acted on.
type ShutdownResult struct {
	State     string            `json:"state"`
	Inventory ShutdownInventory `json:"inventory"`
}

// Shutdown is the user-facing normal close. With owned work and no confirmation it returns confirmation_required and
// changes nothing. Otherwise it starts the same teardown Close runs (TERM first for Unix jobs), and waits
// up to a bound. A shutdown still draining at the bound reports draining with the context error; it is never reported
// as closed, and a later call joins the same teardown. A context that is already done before anything started returns
// its error with no state.
func (e *Engine) Shutdown(ctx context.Context, opts ShutdownOptions) (ShutdownResult, error) {
	return e.shutdown(ctx, opts, e.ownedShutdownJobs)
}

// ShutdownIdle uses the same linearization point as Run and Job admission.
// Missing inventory or pending durable cleanup is not proof of idleness.
func (e *Engine) ShutdownIdle(ctx context.Context) (ShutdownResult, error) {
	return e.shutdown(ctx, ShutdownOptions{}, func(ctx context.Context) ([]ShutdownJob, error) {
		pending, err := e.store.PendingPrivacyDeletions(ctx)
		if err != nil {
			return nil, err
		}
		if len(pending) != 0 {
			return nil, errors.New("workspace has pending privacy cleanup")
		}
		return e.ownedShutdownJobs(ctx)
	})
}

// shutdown is Shutdown with the job read injected, so a test can change the owned work while it is read.
func (e *Engine) shutdown(ctx context.Context, opts ShutdownOptions, readJobs func(context.Context) ([]ShutdownJob, error)) (ShutdownResult, error) {
	bounded, cancel := context.WithTimeout(ctx, shutdownBound)
	defer cancel()
	for {
		// The job rows are read outside runsMu. Only the revision is captured under the first lock.
		e.runsMu.Lock()
		if e.shutdownDone != nil {
			done, inv := e.shutdownDone, e.shutdownInv
			e.runsMu.Unlock()
			return e.awaitShutdown(bounded, done, inv)
		}
		if err := bounded.Err(); err != nil {
			e.runsMu.Unlock()
			return ShutdownResult{}, err
		}
		revision := e.jobAdmissionRevision
		e.runsMu.Unlock()

		rows, err := readJobs(bounded)

		e.runsMu.Lock()
		if e.shutdownDone != nil {
			// A concurrent Close or Shutdown started the teardown while the rows were read: join it.
			done, inv := e.shutdownDone, e.shutdownInv
			e.runsMu.Unlock()
			return e.awaitShutdown(bounded, done, inv)
		}
		if err != nil {
			e.runsMu.Unlock()
			return ShutdownResult{}, err
		}
		if err := bounded.Err(); err != nil {
			e.runsMu.Unlock()
			return ShutdownResult{}, err
		}
		if revision != e.jobAdmissionRevision {
			// An admission started or finished while the rows were read: read again so none slips past the check.
			e.runsMu.Unlock()
			continue
		}
		// The sessions are gathered at this lock, after the read, so a Run that registered during the read is seen.
		inv := ShutdownInventory{SessionIDs: e.trackedSessionsLocked(), Jobs: rows, AdmittingJobs: e.jobAdmissions}
		if !opts.Confirm && (!inv.empty() || e.workspaceEffects != 0) {
			e.runsMu.Unlock()
			return ShutdownResult{State: ShutdownConfirmationRequired, Inventory: inv}, nil
		}
		e.shutdownInv = inv
		done := e.beginShutdownLocked()
		e.runsMu.Unlock()
		return e.awaitShutdown(bounded, done, inv)
	}
}

// awaitShutdown waits for the teardown to finish or the bound to pass. The teardown is never abandoned here. A
// teardown that already finished is reported as finished even when this caller's context is done too.
func (e *Engine) awaitShutdown(ctx context.Context, done <-chan struct{}, inv ShutdownInventory) (ShutdownResult, error) {
	select {
	case <-done:
	case <-ctx.Done():
		select {
		case <-done:
		default:
			return ShutdownResult{State: ShutdownDraining, Inventory: inv.clone()}, ctx.Err()
		}
	}
	// closeErr is written before done closes, so reading it after the receive is race-free.
	if err := e.closeErr; err != nil {
		return ShutdownResult{State: ShutdownUnconfirmed, Inventory: inv.clone()}, err
	}
	return ShutdownResult{State: ShutdownClosed, Inventory: inv.clone()}, nil
}

// clone returns a copy whose slices no caller shares with the stored snapshot.
func (inv ShutdownInventory) clone() ShutdownInventory {
	inv.SessionIDs = slices.Clone(inv.SessionIDs)
	inv.Jobs = slices.Clone(inv.Jobs)
	return inv
}

// trackedSessionsLocked names the sessions this Engine has a tracked run for, sorted and without duplicates. The
// caller holds runsMu.
func (e *Engine) trackedSessionsLocked() []string {
	var ids []string
	seen := map[string]bool{}
	for id := range e.runs {
		owner := evalRunOwner(id)
		if !seen[owner] {
			seen[owner] = true
			ids = append(ids, owner)
		}
	}
	sort.Strings(ids)
	return ids
}

// ownedShutdownJobs reads the queued and running jobs this Engine's manager owns, by ID. It holds no lock: the
// caller re-checks the admission revision before trusting the result.
func (e *Engine) ownedShutdownJobs(ctx context.Context) ([]ShutdownJob, error) {
	if e.jobs == nil {
		return nil, nil
	}
	active, err := e.jobs.List(ctx, jobs.Filter{RunnerID: e.jobs.RunnerID(), States: session.JobActiveStates, AllActive: true})
	if err != nil {
		return nil, err
	}
	out := make([]ShutdownJob, 0, len(active))
	for _, job := range active {
		out = append(out, ShutdownJob{ID: job.ID, SessionID: job.SessionID, RunID: job.RunID, State: job.State})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// beginWorkspaceEffect fences idle shutdown from before a durable effect through settlement.
func (e *Engine) beginWorkspaceEffect() (func(), bool) {
	e.runsMu.Lock()
	defer e.runsMu.Unlock()
	if e.closing {
		return nil, false
	}
	e.workspaceEffects++
	e.jobAdmissionRevision++
	return func() {
		e.runsMu.Lock()
		e.workspaceEffects--
		e.jobAdmissionRevision++
		e.runsMu.Unlock()
	}, true
}

// HostResourceInventory summarizes every live resource currently owned by this Engine so a host
// (such as the local daemon) can make informed quiesce/close decisions without duplicating tracking
// state (HP-19).
type HostResourceInventory struct {
	ActiveRunSessions   []string
	ActiveJobs          int
	AdmittingJobs       int
	LSPServers          int
	MCPServers          int
	RunningPlugins      int
	ActiveDebugSessions int
	// P4 hosted resources: live (unreaped) PTY terminals, pending (starting or ambiguously
	// reaping) terminals, and host-tracked language servers including starting/stopping ones.
	// They are real owned processes and descriptors: close/idle barriers must not treat the
	// engine as quiescent while any of them exists.
	LiveTerminals    int
	PendingTerminals int
	HostLSPActive    int

	// Paused DAP sessions are a subset of ActiveDebugSessions. Agent debug
	// controllers, including paused ones, belong to tracked runs.
	PausedDebugSessions      int
	ActiveAgentDebugSessions int
	DisablingPlugins         int
	ActiveEvalKernels        int
	ActiveNotebookRuns       int
	incomplete               bool
}

// HasActiveExecutionWork reports whether the Engine currently owns active runs, queued/running
// jobs, or in-flight job admissions that require confirmation before an irreversible close.
func (inv HostResourceInventory) HasActiveExecutionWork() bool {
	return len(inv.ActiveRunSessions) > 0 || inv.ActiveJobs > 0 || inv.AdmittingJobs > 0 ||
		inv.LiveTerminals > 0 || inv.PendingTerminals > 0 || inv.HostLSPActive > 0
}

// SafeToReplace is stricter than the existing close-confirmation policy. A
// failed inventory read is not evidence of idleness. This observation does
// not fence new admissions or initiate shutdown.
func (inv HostResourceInventory) SafeToReplace() bool {
	return !inv.incomplete && !inv.HasActiveExecutionWork() &&
		inv.LSPServers == 0 && inv.MCPServers == 0 &&
		inv.RunningPlugins == 0 && inv.DisablingPlugins == 0 &&
		inv.ActiveDebugSessions == 0 && inv.PausedDebugSessions == 0 &&
		inv.ActiveAgentDebugSessions == 0 && inv.ActiveEvalKernels == 0 && inv.ActiveNotebookRuns == 0
}

// ResourceInventory samples the Engine's existing registries. Each manager
// provides a consistent snapshot; no Engine lock spans database or broker I/O.
func (e *Engine) ResourceInventory(ctx context.Context) HostResourceInventory {
	var inv HostResourceInventory
	var controls []*agent.DebugControl
	e.runsMu.Lock()
	inv.ActiveRunSessions = e.trackedSessionsLocked()
	inv.AdmittingJobs = e.jobAdmissions
	revision := e.jobAdmissionRevision
	for _, run := range e.runs {
		if run.debug != nil {
			controls = append(controls, run.debug)
		}
	}
	e.runsMu.Unlock()
	// A debug transition can persist under the control lock. Never nest it
	// inside runsMu or ask the controller for breakpoints and payloads.
	for _, control := range controls {
		if _, live := control.WatchSnapshot(); live != nil {
			inv.ActiveAgentDebugSessions++
		}
	}
	if inv.ActiveRunSessions == nil {
		inv.ActiveRunSessions = []string{}
	}
	rows, err := e.ownedShutdownJobs(ctx)
	inv.ActiveJobs = len(rows)
	e.runsMu.Lock()
	inv.incomplete = err != nil || revision != e.jobAdmissionRevision
	e.runsMu.Unlock()
	e.lspMu.Lock()
	for _, mgr := range e.lspManagers {
		servers, hostActive := mgr.InventoryCounts()
		inv.LSPServers += servers
		inv.HostLSPActive += hostActive
	}
	e.lspMu.Unlock()
	if e.mcpRegistry != nil {
		inv.MCPServers = e.mcpRegistry.RunningCount()
	}
	if r := e.plugins; r != nil {
		r.mu.RLock()
		for _, p := range r.plugins {
			if p.state == PluginRunning {
				inv.RunningPlugins++
			} else if p.state == PluginDraining || p.drain != nil ||
				p.leasedHandles != 0 || (p.state == PluginFailed && p.workers != 0) {
				// A timed-out drain can leave a failed instance with a live worker.
				inv.DisablingPlugins++
			}
		}
		r.mu.RUnlock()
	}
	// P4 hosted terminals: the manager snapshot counts live and pending terminals without
	// creating the manager as a side effect of the inventory itself.
	e.terminalsMu.Lock()
	termMgr := e.terminals
	e.terminalsMu.Unlock()
	if termMgr != nil {
		live, pending := termMgr.Snapshot()
		inv.LiveTerminals = live
		inv.PendingTerminals = pending
	}
	if e.dapManager != nil {
		inv.ActiveDebugSessions, inv.PausedDebugSessions = e.dapManager.InventoryCounts()
	}
	inv.ActiveNotebookRuns = e.hostActiveNotebookRuns()
	inv.ActiveEvalKernels, err = e.activeEvalKernels(ctx)
	inv.incomplete = inv.incomplete || err != nil
	return inv
}
