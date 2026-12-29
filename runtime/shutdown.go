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

// CanShutdownIdle observes the same barrier as ShutdownIdle without starting or
// joining teardown. Hosts must fence their own admissions across check and stop.
func (e *Engine) CanShutdownIdle(ctx context.Context) bool {
	bounded, cancel := context.WithTimeout(ctx, shutdownBound)
	defer cancel()
	d, err := e.decideShutdown(bounded, ShutdownOptions{}, e.ownedShutdownJobs, false)
	return err == nil && d.idle && bounded.Err() == nil
}

// ShutdownIdle and unconfirmed Shutdown share one irreversible decision point.
func (e *Engine) ShutdownIdle(ctx context.Context) (ShutdownResult, error) {
	return e.Shutdown(ctx, ShutdownOptions{})
}

// shutdown is Shutdown with the job read injected, so a test can change the owned work while it is read.
func (e *Engine) shutdown(ctx context.Context, opts ShutdownOptions, readJobs func(context.Context) ([]ShutdownJob, error)) (ShutdownResult, error) {
	bounded, cancel := context.WithTimeout(ctx, shutdownBound)
	defer cancel()
	d, err := e.decideShutdown(bounded, opts, readJobs, true)
	if err != nil {
		return ShutdownResult{}, err
	}
	if d.done == nil {
		return ShutdownResult{State: ShutdownConfirmationRequired, Inventory: d.inventory}, nil
	}
	return e.awaitShutdown(bounded, d.done, d.inventory)
}

type shutdownDecision struct {
	inventory ShutdownInventory
	done      <-chan struct{}
	idle      bool
}

func (e *Engine) decideShutdown(ctx context.Context, opts ShutdownOptions, readJobs func(context.Context) ([]ShutdownJob, error), start bool) (shutdownDecision, error) {
	for {
		e.runsMu.Lock()
		if e.shutdownDone != nil {
			d := shutdownDecision{inventory: e.shutdownInv, done: e.shutdownDone}
			e.runsMu.Unlock()
			return d, nil
		}
		revision := e.admissionRevision
		e.runsMu.Unlock()
		if err := ctx.Err(); err != nil {
			return shutdownDecision{}, err
		}

		// No SQL, eval broker, controller or manager lock under runsMu. An
		// explicit confirmation keeps the existing job-only receipt and never
		// waits for a broker to authorize teardown.
		rows, err := readJobs(ctx)
		var resources HostResourceInventory
		if err == nil && !opts.Confirm {
			resources, err = e.shutdownResources(ctx)
		}

		e.runsMu.Lock()
		if e.shutdownDone != nil {
			// A concurrent close wins even if its teardown caused the read to fail.
			d := shutdownDecision{inventory: e.shutdownInv, done: e.shutdownDone}
			e.runsMu.Unlock()
			return d, nil
		}
		if err == nil {
			err = ctx.Err()
		}
		if err != nil {
			e.runsMu.Unlock()
			return shutdownDecision{}, err
		}
		if revision != e.admissionRevision {
			e.runsMu.Unlock()
			continue
		}
		// A Run admitted during the reads is either still here (including
		// its debug controller), or its exit invalidated the sample above.
		e.finishInventoryLocked(&resources, len(rows))
		d := shutdownDecision{inventory: ShutdownInventory{
			SessionIDs: resources.ActiveRunSessions, Jobs: rows, AdmittingJobs: resources.AdmittingJobs,
		}, idle: !opts.Confirm && resources.canShutdownIdle()}
		if start && (opts.Confirm || d.idle) {
			e.shutdownInv = d.inventory
			d.done = e.beginShutdownLocked()
		}
		e.runsMu.Unlock()
		return d, nil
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

// SetSchedulerQuiescing reversibly fences new scheduled occurrences before
// their durable claim. Existing occurrences keep their settlement path, and
// pre-admitted Runs can still submit jobs or provision children.
func (e *Engine) SetSchedulerQuiescing(quiescing bool) {
	e.runsMu.Lock()
	wake := e.schedulerQuiescing && !quiescing && !e.closing
	e.schedulerQuiescing = quiescing
	e.runsMu.Unlock()
	if wake && e.schedules != nil {
		e.schedules.Wake()
	}
}

func (e *Engine) beginScheduleEffect() (func(), bool) {
	e.runsMu.Lock()
	defer e.runsMu.Unlock()
	if e.schedulerQuiescing {
		return nil, false
	}
	return e.beginWorkspaceEffectLocked()
}

// beginWorkspaceEffect fences idle shutdown from before a durable effect through settlement.
func (e *Engine) beginWorkspaceEffect() (func(), bool) {
	e.runsMu.Lock()
	defer e.runsMu.Unlock()
	return e.beginWorkspaceEffectLocked()
}

func (e *Engine) beginWorkspaceEffectLocked() (func(), bool) {
	if e.closing {
		return nil, false
	}
	e.workspaceEffects++
	e.admissionRevision++
	return func() {
		e.runsMu.Lock()
		e.workspaceEffects--
		e.admissionRevision++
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
	// Live, idle conversations that cannot be reconstructed after closing.
	NonRestorableHarnesses int `json:"-"`
	workspaceEffects       int
	idleBuiltins           int
	incomplete             bool
}

// HasActiveExecutionWork reports whether the Engine currently owns active runs, queued/running
// jobs, or in-flight job admissions that require confirmation before an irreversible close.
func (inv HostResourceInventory) HasActiveExecutionWork() bool {
	return len(inv.ActiveRunSessions) > 0 || inv.ActiveJobs > 0 || inv.AdmittingJobs > 0 ||
		inv.LiveTerminals > 0 || inv.PendingTerminals > 0 || inv.HostLSPActive > 0
}

// SafeToReplace requires an empty, complete inventory, even for resources
// which an idle shutdown could reap. This observation never fences admissions.
func (inv HostResourceInventory) SafeToReplace() bool {
	return inv.canShutdownIdle() && inv.LSPServers == 0 && inv.RunningPlugins == 0
}

// The on-demand language cache and unleased, worker-free built-ins are
// automatic services, not user sessions. Host-managed LSP is never exempt.
func (inv HostResourceInventory) canShutdownIdle() bool {
	return !inv.incomplete && inv.workspaceEffects == 0 && inv.NonRestorableHarnesses == 0 && !inv.HasActiveExecutionWork() &&
		inv.MCPServers == 0 && inv.RunningPlugins == inv.idleBuiltins && inv.DisablingPlugins == 0 &&
		inv.ActiveDebugSessions == 0 && inv.PausedDebugSessions == 0 &&
		inv.ActiveAgentDebugSessions == 0 && inv.ActiveEvalKernels == 0 && inv.ActiveNotebookRuns == 0
}

func (e *Engine) finishInventoryLocked(inv *HostResourceInventory, jobs int) {
	inv.ActiveRunSessions = e.trackedSessionsLocked()
	inv.ActiveJobs = jobs
	inv.AdmittingJobs = e.jobAdmissions
	inv.workspaceEffects = e.workspaceEffects
	now := time.Now()
	for _, p := range e.harnesses.idle {
		if now.Sub(p.idleSince) < harnessIdleTimeout && p.Alive() && !p.Restorable() {
			inv.NonRestorableHarnesses++
		}
	}
}

// ResourceInventory samples the Engine's existing registries. Each manager
// provides a consistent snapshot; no Engine lock spans database or broker I/O.
func (e *Engine) ResourceInventory(ctx context.Context) HostResourceInventory {
	e.runsMu.Lock()
	revision := e.admissionRevision
	e.runsMu.Unlock()
	rows, jobsErr := e.ownedShutdownJobs(ctx)
	inv, err := e.shutdownResources(ctx)
	var controls []*agent.DebugControl
	e.runsMu.Lock()
	e.finishInventoryLocked(&inv, len(rows))
	inv.incomplete = inv.incomplete || err != nil || jobsErr != nil || revision != e.admissionRevision || e.closing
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
	inv.incomplete = inv.incomplete || ctx.Err() != nil
	return inv
}

// Sample the potentially slow sources first, then the in-memory registries.
// Revalidate the admission revision and active owners after all these reads.
func (e *Engine) shutdownResources(ctx context.Context) (HostResourceInventory, error) {
	var inv HostResourceInventory
	if e.store == nil || e.jobs == nil {
		return inv, ErrJobsUnavailable
	}
	kernels, err := e.activeEvalKernels(ctx)
	inv.ActiveEvalKernels = kernels
	pending, cleanupErr := e.store.PendingPrivacyDeletions(ctx)
	if len(pending) != 0 {
		cleanupErr = errors.New("workspace has pending privacy cleanup")
	}
	e.lspMu.Lock()
	for _, mgr := range e.lspManagers {
		servers, hostActive := mgr.InventoryCounts()
		inv.LSPServers += servers
		inv.HostLSPActive += hostActive
	}
	inv.incomplete = e.lspRetireErr != nil
	e.lspMu.Unlock()
	if e.mcpRegistry != nil {
		inv.MCPServers = e.mcpRegistry.RunningCount()
	}
	if r := e.plugins; r != nil {
		r.mu.RLock()
		inv.incomplete = inv.incomplete || r.stateErr != nil
		for _, p := range r.plugins {
			busy := p.drain != nil || p.leasedHandles != 0 || p.workers != 0
			if p.state == PluginRunning {
				inv.RunningPlugins++
				if p.builtin && !busy {
					inv.idleBuiltins++
				}
			} else if p.state == PluginDraining || busy {
				// A timed-out drain can leave a failed instance with a live worker.
				inv.DisablingPlugins++
			} else if p.state == PluginDisabled {
				// Re-enable may already be owed by an asynchronous drain owner.
				inv.incomplete = inv.incomplete || !r.disabled[p.manifest.ID]
			} else if p.state != PluginStopped && p.state != PluginFailed {
				inv.incomplete = true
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
	return inv, errors.Join(err, cleanupErr)
}
