package runtime

import (
	"context"
	"errors"
	"fmt"

	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
)

// ErrUnsupportedSource rejects unsupported source granularities.
var ErrUnsupportedSource = errors.New("only sessions and attachments can be revoked")

// ErrNoRevocation reports an epoch no revocation was committed with.
var ErrNoRevocation = session.ErrNoRevocation

const SourceAttachment = session.SourceAttachment

// SourceSession revokes a whole session.
const SourceSession = session.SourceSession

// ExposureReport is a revocation's report: what it fenced and the exposure it found at its commit
// (session.Revocation), with the state each in-flight request has now. A request in InFlight was
// admitted before the revocation and may have been sent, even after it: InFlightNow says whether it
// was answered, became unknown or failed since, or is still admitted (its run is in another process,
// or not settled yet). Nothing in the report is content.
type ExposureReport struct {
	session.Revocation
	InFlightNow map[string]string `json:"inFlightNow"`
}

// RevokeSource revokes a source: the session ref (kind SourceSession), every session derived from it
// through recorded edges, and the children they started (session.Store.RevokeSession). The commit is
// the linearization point: after it no new request or side-effect tool call of a fenced session is
// admitted, and no new edge citing one is stored. Then the runs of fenced sessions executing in this
// Engine are cancelled and waited for. A run in another process is not cancelled: its next admission
// is refused, and what it admitted before is in the report. reason is a short machine code. A non-nil
// error after the commit means the fence stands, and some cleanup is not confirmed; it is not a
// rollback of the revocation.
func (e *Engine) RevokeSource(ctx context.Context, kind, ref, reason string) (ExposureReport, error) {
	if kind == SourceAttachment {
		rev, err := e.store.RevokeAttachment(ctx, ref, reason)
		if err != nil {
			return ExposureReport{}, err
		}
		if len(rev.Sessions) != 1 {
			return ExposureReport{}, session.ErrFenced
		}
		id := rev.Sessions[0]
		err = errors.Join(e.cancelRuns(ctx, func(s string) bool { return s == id }), e.forgetHarness(id))
		report, readErr := e.ExposureReport(ctx, rev.Epoch)
		return report, errors.Join(err, readErr)
	}
	if kind != SourceSession {
		return ExposureReport{}, fmt.Errorf("%w: %q", ErrUnsupportedSource, kind)
	}
	rev, jobsToSettle, err := e.store.RevokeSessionAndStopJobs(ctx, ref, reason)
	if err != nil {
		return ExposureReport{}, err
	}
	fenced := make(map[string]bool, len(rev.Sessions))
	for _, id := range rev.Sessions {
		fenced[id] = true
	}
	// The fence and the job requests are committed. Every cleanup below runs, even after an earlier one failed, and
	// every failure is joined into the returned error. Sessions holds every fenced session unless the walk expanded;
	// then every run is fenced.
	cleanupErr := e.cancelRuns(ctx, func(id string) bool { return rev.Expanded || fenced[id] })
	if rev.Expanded {
		e.InvalidateHarnesses()
	} else {
		for _, id := range rev.Sessions {
			cleanupErr = errors.Join(cleanupErr, e.forgetHarness(id))
		}
	}
	if len(jobsToSettle) > 0 {
		if e.jobs == nil {
			cleanupErr = errors.Join(cleanupErr, ErrJobsUnavailable)
		} else {
			cleanupErr = errors.Join(cleanupErr, e.jobs.WaitRevoked(ctx, jobsToSettle))
		}
	}
	if e.dapManager != nil {
		if rev.Expanded {
			cleanupErr = errors.Join(cleanupErr, e.dapManager.Close())
		} else {
			for _, id := range rev.Sessions {
				cleanupErr = errors.Join(cleanupErr, e.dapManager.CloseOwner(id))
			}
		}
	}
	if rev.Expanded {
		cleanupErr = errors.Join(cleanupErr, e.closeEval())
	} else {
		for _, id := range rev.Sessions {
			cleanupErr = errors.Join(cleanupErr, e.closeEvalOwner(id))
		}
	}
	e.events.publish("source.revoked", ref, map[string]any{"epoch": rev.Epoch, "sessions": rev.SessionCount, "expanded": rev.Expanded})
	report, readErr := e.ExposureReport(ctx, rev.Epoch)
	if readErr != nil {
		report = ExposureReport{Revocation: rev}
	}
	return report, errors.Join(cleanupErr, readErr)
}

// ExposureReport reads the report of the revocation committed with epoch.
func (e *Engine) ExposureReport(ctx context.Context, epoch int64) (ExposureReport, error) {
	rev, err := e.store.Revocation(ctx, epoch)
	if err != nil {
		return ExposureReport{}, err
	}
	states, err := e.store.RequestStates(ctx, rev.InFlight)
	if err != nil {
		return ExposureReport{}, err
	}
	now := make(map[string]string, len(states))
	for id, st := range states {
		now[id] = string(st)
	}
	return ExposureReport{Revocation: rev, InFlightNow: now}, nil
}

// trackedRun is one loop executing in this Engine.
type trackedRun struct {
	watchdogRun string // set after admission only for runs without hard model budgets
	cancel      context.CancelFunc
	done        chan struct{}
	debug       *agent.DebugControl
	harness     *harnessTurn // run-local display and single-use decisions, never a recovery input
	// shutdown marks a run its host ended by shutting down (RunSupervisor.Close), not by a decision
	// about the run: its durable pause outlives it, as when the Engine itself closes.
	shutdown bool
}

// trackRun registers preparation through final cleanup. The caller holds the session run lock,
// so there is at most one entry per session. Closing cancels a late arrival before it does work.
func (e *Engine) trackRun(ctx context.Context, sessionID string) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	run := &trackedRun{cancel: cancel, done: make(chan struct{})}
	e.runsMu.Lock()
	if e.closing {
		// A run that arrives after shutdown started is never registered as active.
		e.runsMu.Unlock()
		cancel()
		return ctx, func() {}
	}
	if e.runs == nil {
		e.runs = map[string]*trackedRun{}
	}
	e.runs[sessionID] = run
	e.runsMu.Unlock()
	return ctx, func() {
		// The DebugControl closes while the run is still tracked, so the pause projection can tell a
		// shutdown (pause kept) from the run's own end (pause cleared).
		if run.debug != nil {
			run.debug.Close()
		}
		e.runsMu.Lock()
		if e.runs[sessionID] == run {
			delete(e.runs, sessionID)
			// A completed Run (including a host Eval request) can leave a
			// live resource that an in-flight inventory read did not see.
			e.admissionRevision++
		}
		e.runsMu.Unlock()
		cancel()
		close(run.done)
	}
}

// markRunShutdown records that the session's tracked run ends because its host is shutting down.
func (e *Engine) markRunShutdown(sessionID string) {
	e.runsMu.Lock()
	defer e.runsMu.Unlock()
	if run := e.runs[sessionID]; run != nil {
		run.shutdown = true
	}
}

// cancelRuns cancels every tracked run whose session match selects and waits until each has ended,
// or until ctx is done.
func (e *Engine) cancelRuns(ctx context.Context, match func(sessionID string) bool) error {
	e.runsMu.Lock()
	var runs []*trackedRun
	for id, run := range e.runs {
		if match(evalRunOwner(id)) {
			runs = append(runs, run)
		}
	}
	for id, job := range e.titles {
		if match(id) {
			runs = append(runs, job)
		}
	}
	e.runsMu.Unlock()
	for _, run := range runs {
		run.cancel()
	}
	for _, run := range runs {
		select {
		case <-run.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}
