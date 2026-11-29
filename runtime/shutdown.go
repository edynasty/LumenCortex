package runtime

import (
	"context"
	"slices"
	"sort"
	"time"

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
		if !inv.empty() && !opts.Confirm {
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
